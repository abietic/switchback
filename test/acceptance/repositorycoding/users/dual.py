"""Two overlapping real native Turns, and independent recovery on a single Backend."""
import base64
import hashlib
import json
import select
import subprocess
import sys

from exercise_users import HERE, UsersRun, bind, docker, fixture_login, main, require, wait_for
from exercise import CASES


class DualRun(UsersRun):
    # Each round has a fault, a concurrent healthy task, its successor, and a recovered task.
    keys = ("a1", "b1", "b2", "a2", "b3", "a3", "a4", "b4")
    gated = ("a1", "b1", "b3", "a3")

    def setup_fixture(self):
        original, candidate = ("switchback-dual:" + self.network + suffix for suffix in ("-input", "-issuer"))
        for tag in (original, candidate):
            require(not docker("image", "ls", "-q", "--filter", "reference="+tag), "fixture tag collision")
        docker("tag", self.worker_image, original)
        self.tags.append(original)
        self.tags.append(candidate)
        docker("build", "--pull=false", "--network", "none", "--build-arg", "WORKER_IMAGE="+original,
               "-t", candidate, str(HERE), timeout=180)
        self.worker_image = docker("image", "inspect", "--format", "{{.Id}}", candidate)
        return super().setup_fixture()

    def cleanup(self):
        try:
            super().cleanup()
        finally:
            for tag in reversed(self.tags):
                docker("image", "rm", tag, check=False)

    def make_accounts(self):
        super().make_accounts()
        self.gates = self.path / "gates"
        self.gates.mkdir()
        self.model_mounts = bind(self.gates, "/fixture/gates")
        p = self.path / "model.json"
        cfg = json.loads(p.read_bytes())
        self.renewed = fixture_login("a")
        renewed = hashlib.sha256(self.renewed["tokens"]["access_token"].encode()).hexdigest()
        cfg["accounts"][renewed] = "a"
        cfg.update(refresh=self.refresh_fingerprints, renewed=renewed, gated=self.gated, faults={"a1": 401, "b3": 429})
        p.write_text(json.dumps(cfg))
        self.extra_backend_env["SWITCHBACK_SUBSCRIPTION_SLOTS"] = "2"

    def events(self):
        return [json.loads(line) for line in docker("logs", self.model).splitlines()]

    def page(self, mode, record, peer_task):
        _, hint = CASES[mode]
        fault_actor = self.actor
        healthy_actor = "b" if fault_actor == "a" else "a"
        pub = subprocess.check_output(["openssl", "x509", "-in", str(self.tls/"cert"), "-pubkey", "-noout"])
        der = subprocess.check_output(["openssl", "pkey", "-pubin", "-outform", "DER"], input=pub)
        # The launcher passes short-lived platform passwords through pipes only.
        healthy_session = self.sql(f"SELECT worker_session_id FROM tasks WHERE task_id='{peer_task}'")
        msg = dict(event="pages", mode=mode, ip=self.web_ip, session=record["session"], healthy_session=healthy_session,
                   hint=hint, pin=base64.b64encode(hashlib.sha256(der).digest()).decode(),
                   users=[dict(username=self.user(a), password=self.passwords[a]) for a in (fault_actor, healthy_actor)])
        print(json.dumps(msg), flush=True)
        require(select.select([sys.stdin], [], [], 90)[0] and sys.stdin.readline().strip() == record["session"],
                "two browser contexts did not verify the fault")

    def round(self, fault, healthy, next_healthy, recovered, mode):
        bad = self.submit(fault)
        good = self.submit(healthy)
        def arrived():
            rows = self.events()
            require(all(row["event"] != "rejected" for row in rows), "model credential mismatch")
            return {fault, healthy}.issubset({e["case"] for e in rows if e["event"] == "authorized"})
        wait_for(arrived, "two authenticated model requests did not overlap", 100)
        overlap = self.sql(f"""SELECT r.task_id,r.worker_run_id,i.runtime_instance_id,i.container_id,c.slot
            FROM worker_runs r JOIN worker_sessions s USING(worker_session_id)
            JOIN runtime_instances i ON i.runtime_instance_id=s.active_runtime_instance_id
            JOIN first_report_capacity_reservations c ON c.task_id=r.task_id
            WHERE r.task_id IN ('{bad[0]}','{good[0]}') AND r.status='running' AND i.status='active' ORDER BY c.slot""").splitlines()
        require(len(overlap) == 2 and [x.split("|")[-1] for x in overlap] == ["1", "2"]
                and self.capacity_counts() == "2|2", "both active Runs must own distinct slots")
        holder_volumes = {}
        for row in overlap:
            task, _, runtime, worker, _ = row.split("|")
            actor = fault[0] if task == bad[0] else healthy[0]
            holder_volumes[actor] = self.check_mounts(actor, runtime, worker)
        require(len(set(holder_volumes.values())) == 2, "overlapping holders share an account volume")
        (self.gates / fault).touch()
        self.actor = fault[0]
        current = self.await_state(bad[0], "waiting_user")
        record = self.settlement(bad[0], mode)
        turn = self.native_turn(record, mode)
        view = self.task_projection("/api/v1/views/worker_detail/" + record["session"])
        require(view["data"]["waiting_user"]["reason"] == CASES[mode][0], "wrong fault owner or guidance")
        self.page(mode, record, good[0])
        (self.gates / healthy).touch()
        self.verify_task(healthy, good, resident=1)
        self.verify_task(next_healthy, resident=1)
        self.actor = fault[0]
        require(self.await_state(bad[0], "waiting_user")["revision"] == current["revision"]
                and self.settlement(bad[0], mode) == record, "fault changed while peer accepted two tasks")
        cmd = dict(schema_version="gateway.task_command.v1", expected_task_revision=current["revision"],
                   idempotency_key="cancel-"+bad[0], message="Cancel this fixture task")
        for _ in range(2):
            self.request("/api/v1/tasks/"+bad[0]+"/cancel", cmd, expected=202)
        self.await_state(bad[0], "cancelled")
        count = self.sql(f"SELECT count(*) FROM task_transitions WHERE task_id='{bad[0]}' AND to_state='cancelled'")
        require(count == "1", "cancel settled a second time")
        rev = self.sql(f"SELECT session_revision FROM worker_sessions WHERE worker_session_id='{record['session']}'")
        close = dict(expected_session_revision=int(rev), idempotency_key="close-"+record["session"])
        for _ in range(2):
            self.request("/api/v1/worker-sessions/"+record["session"]+"/close", close)
        require(self.capacity_counts() == "0|0", "fault Session capacity was not released")
        if mode == "expired":
            volume = self.accounts[fault[0]]
            scope = volume.removeprefix("switchback-codex-account-")
            write = ('from pathlib import Path; import os,sys; os.umask(0o077); '
                     'p=Path("/fixture/accounts")/sys.argv[1]/"codex"; '
                     'tmp=p/"auth.test-new"; tmp.write_bytes(sys.stdin.buffer.read()); tmp.replace(p/"auth.json")')
            docker("run", "--rm", "-i", "--pull=never", "--network", "none", "--read-only", "--cap-drop", "ALL",
                   "--user", "10002:10002", "--mount", "type=volume,src="+volume+",dst=/fixture",
                   "--entrypoint", "python3", self.worker_image, "-c", write, scope, stdin=json.dumps(self.renewed))
            del self.renewed
        self.verify_task(recovered)
        require(self.settlement(bad[0],mode) == record, "recovery duplicated the failed settlement")
        return dict(outcome=record, native_turn=turn, overlap=overlap, holder_volumes=holder_volumes, healthy=[healthy,next_healthy], recovered=recovered)

    def verify_cases(self):
        self.request("/api/v1/tasks/create-options", actor="", expected=401)
        rounds = [self.round("a1","b1","b2","a2","expired"), self.round("b3","a3","a4","b4","quota")]
        for key, item in self.completed.items():
            self.actor = key[0]
            path = "/api/v1/artifacts/"+item["artifact"]+"/content"
            require(self.request(path) == (self.path/(key+".patch")).read_bytes(), "history patch changed")
            require(self.await_state(item["task"],"completed")["revision"] == item["final_revision"], "history Task changed")
            self.request(path,actor="b" if self.actor=="a" else "a",expected=404)
        events=self.events()
        require(all(e.get("actor")==e["case"][0] for e in events) and
                any(e["event"]=="refresh_expired" for e in events) and
                {(e["case"], e["status"]) for e in events if e["event"]=="fault"} == {("a1",401),("b3",429)} and
                all(any(e["case"]==key and e["event"]=="authorized" for e in events) for key in self.keys),
                "missing credential or fault evidence")
        require(len(self.completed)==6 and self.capacity_counts()=="0|0", "incomplete dual-slot recovery")
        return dict(engine=self.args.engine_id,backend_image=self.backend_image,worker_image=self.worker_image,
                    rounds=rounds,tasks=self.completed,model=events,final_capacity=self.capacity_counts())


if __name__ == "__main__":
    main(DualRun)
