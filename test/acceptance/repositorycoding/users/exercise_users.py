"""Run on the dedicated Linux Engine. All platform and model credentials are generated here."""
import argparse
import base64
import datetime
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import secrets
import socket
import ssl
import sys
from urllib.error import HTTPError, URLError

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE.parent / "faults"))
from exercise import FaultRun, OWNER, ROOT, Run, bind, docker, h, require, wait_for


def encode(obj):
    return base64.urlsafe_b64encode(json.dumps(obj).encode()).rstrip(b"=").decode()


def fixture_login(actor):
    # Non-provider JWTs, readable only by the fixture holder. No real issuer or signing key.
    claims = {"sub": actor, "exp": 4102444800, "email": actor + "@example.invalid",
              "https://api.openai.com/auth": {"chatgpt_account_id": actor, "chatgpt_plan_type": "plus"}}
    token = encode({"alg": "HS256", "typ": "JWT"}) + "." + encode(claims) + "." + secrets.token_urlsafe(32)
    return {"auth_mode": "chatgpt", "tokens": {"id_token": token, "access_token": token, "account_id": actor,
            "refresh_token": secrets.token_urlsafe(32)}, "last_refresh": datetime.datetime.now(datetime.timezone.utc).isoformat()}


class UsersRun(FaultRun):
    run_prefix = "sb-users-"
    keys = ("a1", "b1", "a2", "b2")

    def __init__(self, args):
        super().__init__(args)
        self.accounts = {}
        self.passwords = {}
        self.refresh_fingerprints = {}
        self.tenant = "tenant-" + self.network
        self.actor = "a"
        self.model = self.network + "-model"
        self.model_mounts = []

    def user(self, actor):
        return "user-" + actor + "-" + self.network

    def make_accounts(self):
        expected = {key: key[0] for key in self.keys}
        fingerprints = {}
        users = []
        for actor in ("a", "b"):
            user = self.user(actor)
            scope = hashlib.sha256(json.dumps(["codex", self.tenant, user]).encode()).hexdigest()
            volume = "switchback-codex-account-" + scope
            require(not docker("volume", "ls", "-q", "--filter", "name=^" + volume + "$"), "expected a fresh account")
            docker("volume", "create", "--label", "com.switchback.codex-account=" + scope,
                   "--label", OWNER + "=" + self.network, volume)
            self.accounts[actor] = volume
            self.passwords[actor] = secrets.token_urlsafe(32)
            login = fixture_login(actor)
            self.refresh_fingerprints[hashlib.sha256(login["tokens"]["refresh_token"].encode()).hexdigest()] = actor
            if actor == "a":
                self.probe_token = login["tokens"]["access_token"]
            fingerprints[hashlib.sha256(login["tokens"]["access_token"].encode()).hexdigest()] = actor
            users.append({"user_id": user, "token_sha256": hashlib.sha256(self.passwords[actor].encode()).hexdigest()})
            config = ('model="gpt-5.4"\nmodel_provider="fixture"\n'
                      'chatgpt_base_url="http://users-model:8081"\n'
                      '[model_providers.fixture]\nname="Fixture"\nwire_api="responses"\n'
                      'base_url="http://users-model:8081/v1"\nrequires_openai_auth=true\n'
                      'request_max_retries=0\nstream_max_retries=0\n')
            init = ('from pathlib import Path; import json,sys,os; os.umask(0o077); '
                    'p=Path("/fixture/accounts")/sys.argv[1]; c=p/"codex"; c.mkdir(parents=True); '
                    'auth,config=json.load(sys.stdin); (c/"auth.json").write_text(json.dumps(auth)); '
                    '(c/"config.toml").write_text(config); '
                    '[os.chown(x,10002,10002) for x in [*c.iterdir(),c,p,p.parent]]')
            docker("run", "--rm", "-i", "--user", "0:0", "--network", "none", "--pull=never", "--read-only", "--cap-drop", "ALL",
                   "--cap-add", "CHOWN", "--mount", "type=volume,src="+volume+",dst=/fixture", "--entrypoint", "python3",
                   self.worker_image, "-c", init, scope, stdin=json.dumps([login, config]))
        (self.path / "users.json").write_text(json.dumps({"tenant_id": self.tenant, "workspace_id": "workspace-local", "users": users}))
        (self.path / "model.json").write_text(json.dumps({"accounts": fingerprints, "expected": expected}))

    def setup_fixture(self):
        self.prepare_source()
        self.make_accounts()
        self.tls = self.path / "tls"
        self.tls.mkdir()
        h["command"]("openssl", "req", "-x509", "-nodes", "-newkey", "rsa:2048", "-days", "1",
                     "-subj", "/CN=switchback-backend", "-addext", "subjectAltName=DNS:switchback-backend,DNS:switchback-web",
                     "-keyout", str(self.tls / "key"), "-out", str(self.tls / "cert"))
        self.extra_backend_env.update(SWITCHBACK_LOCAL_TENANT_ID=self.tenant,
                  SWITCHBACK_SUBSCRIPTION_USERS_FILE="/run/subscription-users.json",
                  SWITCHBACK_SUBSCRIPTION_TLS_CERT="/run/users.crt", SWITCHBACK_SUBSCRIPTION_TLS_KEY="/run/users.key")
        return Run.setup(self)

    def launch(self, name, *options):
        if name == self.backend:
            if self.model not in self.services:
                super().launch(self.model, "--network-alias", "users-model", "--read-only", "--cap-drop", "ALL",
                               *self.model_mounts, *bind(HERE / "model.py", "/fixture/model.py"), *bind(self.path / "model.json", "/fixture/accounts.json"),
                               "--user", "0:0", "--entrypoint", "python3", self.worker_image, "-Bu", "/fixture/model.py")
            options = (*bind(self.path / "users.json", "/run/subscription-users.json"), *bind(self.tls/"key", "/run/users.key"),
                       *bind(self.tls/"cert", "/run/users.crt"), *options)
        if name == self.web:
            # Separate mounted paths ensure Nginx can read its TLS key as UID 101.
            webkey = self.tls / "web.key"
            webkey.write_bytes((self.tls / "key").read_bytes())
            os.chown(webkey, 101, 101)
            (self.tls / "cert").chmod(0o444)
            options = (*bind(webkey, "/run/subscription-tls/web.key"), *bind(self.tls/"cert", "/run/subscription-tls/web.crt"),
                       *bind(self.tls/"cert", "/run/subscription-tls/ca.crt"),
                       *bind(ROOT / "deploy/local/nginx.subscription-users.conf", "/etc/nginx/nginx.conf"), *options)
        super().launch(name, *options)

    def request(self, path, body=None, expected=200, *, actor=None):
        actor = self.actor if actor is None else actor
        ctx = ssl.create_default_context(cafile=str(self.tls / "cert"))
        conn = http.client.HTTPSConnection("switchback-web", 8080, context=ctx, timeout=6)
        headers = {"Content-Type": "application/json"}
        if actor:
            raw = self.user(actor) + ":" + self.passwords[actor]
            headers["Authorization"] = "Basic " + base64.b64encode(raw.encode()).decode()
        try:
            conn.sock = ctx.wrap_socket(socket.create_connection((self.web_ip, 8080), 6), server_hostname="switchback-web")
            conn.request("POST" if body is not None else "GET", path, json.dumps(body) if body is not None else None, headers)
            response = conn.getresponse()
            data = response.read(4 << 20)
            if response.status == 404 and expected == 200 and "/views/" in path:
                raise HTTPError(path,404,"projection not ready",{},None)
            require(response.status == expected, f"{path}: expected {expected}, got {response.status}")
            return data
        except (ConnectionError, TimeoutError) as error:
            raise URLError(error) from error
        finally:
            conn.close()

    def submit(self, key):
        self.actor = key[0]
        return self.create_task(key, "Write the case name for SBCASE_" + key + " into proof.txt and check it.")

    def verify_task(self, key, submitted=None, resident=0):
        self.actor = key[0]
        peer = "b" if self.actor == "a" else "a"
        task, view = submitted or self.submit(key)
        data = self.await_state(task, "delivered")
        record = self.settlement(task,key)
        record["native_turn"] = self.native_turn(record,key)
        session = record["session"]
        require(self.sql(f"SELECT initiator_user_id FROM tasks WHERE task_id='{task}'") == self.user(self.actor), "wrong Task owner")
        artifact = self.patch(key,record)
        events_path = view + "/events?cursor=1:0&once=1"
        self.request(events_path)
        for path in (view,events_path,"/api/v1/views/worker_detail/"+session,"/api/v1/artifacts/"+artifact["artifact"]+"/content"):
            self.request(path,expected=404,actor=peer)
        index = self.request("/api/v1/views/task_summary/index",actor=peer)
        require(task.encode() not in index, "foreign Task appeared in index")
        cmd = dict(schema_version="gateway.task_command.v1",expected_task_revision=data["revision"],
                   idempotency_key="accept-"+task,message="Independently replayed")
        for action in ("accept","cancel","rework"):
            self.request(f"/api/v1/tasks/{task}/{action}",cmd,expected=404,actor=peer)
        self.request(f"/api/v1/tasks/{task}/accept",cmd,expected=202)
        revision = self.await_state(task,"completed")["revision"]
        row = self.sql(f"SELECT s.session_revision,i.runtime_instance_id,i.container_id FROM worker_sessions s JOIN runtime_instances i ON s.active_runtime_instance_id=i.runtime_instance_id WHERE s.worker_session_id='{session}'")
        rev, runtime, worker = row.split("|")
        require(self.capacity_counts() == f"{resident+1}|{resident+1}", "unexpected capacity before close")
        volume = self.check_mounts(self.actor, runtime, worker)
        close=dict(expected_session_revision=int(rev),idempotency_key="close-"+session)
        path = f"/api/v1/worker-sessions/{session}/close"
        self.request(path, expected=404, actor=peer)
        self.request(path, close, expected=404, actor=peer)
        target = json.loads(self.request(path))
        require(target == dict(worker_session_id=session, session_revision=int(rev), can_close=True), "incorrect owner close eligibility")
        self.request(path, close)
        require(self.capacity_counts() == f"{resident}|{resident}", "closed Session still owns the slot")
        self.completed[key]=dict(**record,**artifact,final_revision=revision,actor=self.actor,volume=volume)

    def check_mounts(self, actor, runtime, worker):
        holder, = docker("ps","-q","--filter","label="+h["RUNTIME_ID"]+"="+runtime,"--filter","label=com.switchback.managed=native-account-holder").splitlines()
        held, ran = json.loads(docker("inspect",holder,worker))
        mounts = [m.get("Name") for m in held["Mounts"] if m["Destination"]=="/home/switchback-agent"]
        require(mounts==[self.accounts[actor]] and held["HostConfig"]["NetworkMode"]=="container:"+worker
                and all(m.get("Name") not in self.accounts.values() for m in ran["Mounts"]), "account holder scope mismatch")
        return mounts[0]

    def verify_cases(self):
        # Present A's generated bearer for a marker assigned to B, through the same model endpoint.
        probe = ('import http.client,json,sys; c=http.client.HTTPConnection("localhost",8081); '
                 'c.request("POST","/v1/responses",json.dumps({"input":"SBCASE_b1"}),'
                 '{"Authorization":"Bearer "+sys.stdin.read()}); print(c.getresponse().status)')
        status = docker("exec", "-i", self.model, "python3", "-c", probe, stdin=self.probe_token)
        del self.probe_token
        require(status == "401", "model accepted a different user's credential")
        self.request("/api/v1/tasks/create-options",actor="",expected=401)
        for key in self.keys:
            if key == "a2":
                before = docker("inspect","--format","{{.Id}} {{.State.StartedAt}}",self.backend).split()
                docker("restart",self.backend)
                after = docker("inspect","--format","{{.Id}} {{.State.StartedAt}}",self.backend).split()
                require(before[0]==after[0] and before[1]!=after[1],"Backend restart not observed")
                restart = dict(container=after[0],before=before[1],after=after[1])
                def ready():
                    try:
                        return bool(self.request("/api/v1/tasks/create-options"))
                    except (OSError, http.client.HTTPException, RuntimeError):
                        return False
                wait_for(ready,"Backend did not restart")
            self.verify_task(key)
        for key,record in self.completed.items():
            self.actor=key[0]
            require(self.task_projection("/api/v1/views/task_summary/"+record["task"])["data"]["revision"]==record["final_revision"],"historical revision mismatch")
            require(self.request("/api/v1/artifacts/"+record["artifact"]+"/content")==(self.path/(key+".patch")).read_bytes(),"historical patch changed")
        events=[json.loads(line) for line in docker("logs",self.model).splitlines()]
        require(events[:1] == [{"event": "rejected", "case": "b1"}], "missing mismatched credential control")
        events = events[1:]
        require(events and all(e["event"]=="authorized" and e["actor"]==e["case"][0] for e in events)
                and all(sum(e["case"]==k for e in events)>=2 for k in self.keys),"model credential evidence mismatch")
        for actor in ("a","b"):
            require(self.completed[actor+"1"]["volume"]==self.completed[actor+"2"]["volume"],"restart changed the account volume")
        return dict(engine=self.args.engine_id,backend_image=self.backend_image,worker_image=self.worker_image,
                    restart=restart,tasks=self.completed,model=events,final_capacity=self.capacity_counts())

    def cleanup(self):
        try:
            Run.cleanup(self)
        finally:
            for volume in self.accounts.values():
                owner = docker("volume","inspect","--format",'{{index .Labels "'+OWNER+'"}}',volume)
                require(owner==self.network,"refusing to remove a foreign account")
                docker("volume","rm",volume)
            for name in ("tls/web.key","tls/key","users.json","model.json"):
                (self.path/name).unlink(missing_ok=True)


def main(run_type=UsersRun):
    parser=argparse.ArgumentParser()
    parser.add_argument("config",type=Path)
    args=parser.parse_args()
    require(sys.platform=="linux" and os.geteuid()==0,"dedicated Linux Engine required")
    os.umask(0o077)
    cfg=json.loads(args.config.read_bytes())
    args.engine_id, args.output_parent=cfg["engine_id"], args.config.parent
    for role in ("postgres","backend","worker","web"):
        image=cfg[role+"_image"]
        require(re.fullmatch("sha256:[0-9a-f]{64}",image),"immutable image ID required")
        setattr(args,role+"_image",image)
    with h["engine_lock"]():
        run=run_type(args)
        try:
            run.preflight()
            run.setup_fixture()
            result=run.verify_cases()
        except Exception:
            for name in (run.backend, run.web, run.model):
                if name in run.services:
                    (run.path / (name + ".log")).write_text(h["container_log"](run.services[name]))
            raise
        finally:
            run.cleanup()
        run.save("summary.json",result)
        print(json.dumps({"event":"complete","engine_evidence":str(run.path),"summary":result}),flush=True)


if __name__=="__main__":
    main()
