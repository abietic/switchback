"""Exercise two native subscription Tasks on one deployment and retain its rolled-back history."""
import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import sys
from types import SimpleNamespace
import urllib.error

from subscription import Run, PROFILE, ROOT, docker, h, require, wait_for

sys.path.insert(0, str(ROOT / "scripts"))
from repository_candidate import source_digest


CASES = {
    "first": (
        "Add an optional --expect-source-sha256 <bare lowercase 64-hex> to scripts/repository_workspace.py "
        "for prepare and replay. It refers to the clean source tree digest already reported in the manifest. "
        "Reject malformed input and mismatched source before applying any patch. Leave no partial output on "
        "failure and preserve existing invocations. Add CLI regression tests for matching, mismatched and "
        "malformed digests and exercise both actions in test_repository_workspace.py.",
        "scripts/repository_workspace.py", "test_repository_workspace.py"),
    "second": (
        "Add remainingPercent to each present usage window in the JSON emitted by the Codex account manager's "
        "limits action. Compute 100 minus the validated usedPercent. Preserve the existing usedPercent, optional "
        "duration and reset fields, disconnected response and whitelist of public data. Update and extend the "
        "offline tests in test_codex_account.py for primary, secondary and the 0 and 100 boundaries.",
        "scripts/codex_account.py", "test_codex_account.py"),
}


def load(path):
    return json.loads(path.read_bytes())


def save(path, record):
    tmp = path.with_suffix(".tmp")
    tmp.write_text(json.dumps(record, indent=2) + "\n")
    tmp.replace(path)


def timestamp():
    return datetime.now(timezone.utc).isoformat()


def inspect(identity):
    result, = json.loads(docker("inspect", identity))
    return result


class Pair(Run):
    run_prefix = "switchback-pair-"

    def launch(self, name, *options):
        if name == self.backend:
            self.previous_options = list(options)
        super().launch(name, *options)

    def read_release(self, expected_commit):
        def ready():
            try:
                opts = json.loads(self.request("/api/v1/tasks/create-options"))
                if opts.get("workspace_revision_id") == "git-" + expected_commit:
                    return opts
            except (OSError, urllib.error.URLError, ValueError):
                return None
        opts = wait_for(ready, "Web did not route to the selected release", 90)
        require([p["id"] for p in opts["agent_profiles"]] == [PROFILE], "unexpected model route")

    def database_identity(self):
        return {"container": inspect(self.postgres)["Id"],
                "system_id": self.sql("SELECT system_identifier FROM pg_control_system()"),
                "data_inode": (self.path / "data").stat().st_ino}

    def assert_deployment(self, which):
        require(docker("info", "--format", "{{.ID}}") == self.release["engine"], "wrong Engine")
        require(self.database_identity() == self.state["database"], "deployment storage changed")
        active = inspect(self.state[which]["container"])
        other = inspect(self.state["old" if which == "candidate" else "candidate"]["container"])
        require(active["State"]["Running"] and not other["State"]["Running"], "backend handoff incomplete")
        require(active["Image"] == self.state[which]["image"], "backend image mismatch")
        self.read_release(self.state[which]["commit"])

    def activate(self, which):
        other = "old" if which == "candidate" else "candidate"
        current = self.state[other]["container"]
        target = self.state[which]["container"]
        require(docker("info", "--format", "{{.ID}}") == self.release["engine"], "wrong Engine")
        require(self.database_identity() == self.state["database"], "deployment storage changed")
        current_info, target_info = inspect(current), inspect(target)
        require(current_info["Image"] == self.state[other]["image"] and
                target_info["Image"] == self.state[which]["image"], "release image mismatch")
        require(not (current_info["State"]["Running"] and target_info["State"]["Running"]),
                "both backends are active")
        if target_info["State"]["Running"]:
            try:
                options = json.loads(self.request("/api/v1/tasks/create-options"))
            except (OSError, ValueError):
                options = {}
            if options.get("workspace_revision_id") == "git-" + self.state[which]["commit"]:
                self.assert_deployment(which)
                return
        require(self.capacity() == {"capacity": 0, "continuity": 0}, "deployment has active reservations")
        if current_info["State"]["Running"]:
            docker("stop", "-t", "10", current)
        if not target_info["State"]["Running"]:
            docker("start", target)
        docker("restart", self.web)
        self.web_ip = inspect(self.web)["NetworkSettings"]["Networks"][self.network]["IPAddress"]
        self.assert_deployment(which)

    def promote(self):
        try:
            self.activate("candidate")
        except Exception:
            self.activate("old")
            raise

    def run_case(self, key):
        self.assert_deployment("candidate")
        if key == "second":
            first = load(self.path / "first/close.json")
            require(first["after"]["capacity"] == 0 and first["after"]["continuity"] == 0,
                    "first Session has not released capacity")
        output = self.path / key
        output.mkdir(exist_ok=True)
        if (output / "accepted.json").exists():
            return
        goal, implementation, filename = CASES[key]
        test = f"python3 -B -m unittest discover -s test/acceptance/repositorycoding -p {filename} -v"
        case = {"goal": goal + " Change only the two specified files. Run this exact test: " + test,
                "test": test, "files": {implementation, "test/acceptance/repositorycoding/" + filename}}
        receipt = self.verify(self.state["schema"], case=case, key="candidate-"+key, output=output,
                              objects=self.root / "objects")
        receipt["accepted_at"] = timestamp()
        data = self.task_projection("/api/v1/views/task_summary/" + receipt["task"])["data"]
        receipt["completed_revision"] = data["revision"]
        if key == "second":
            prior = load(self.path / "first/accepted.json")
            for identity in ("task", "worker_session", "worker_run", "artifact", "native_turn"):
                require(prior[identity] != receipt[identity], "reused identity: " + identity)
        save(output / "accepted.json", receipt)

    def capacity(self):
        values = self.sql("SELECT (SELECT count(*) FROM first_report_capacity_reservations),"
                          "(SELECT coalesce(sum(reserved_count),0) FROM worker_session_continuity_quotas)")
        slots, sessions = map(int, values.split("|"))
        return {"capacity": slots, "continuity": sessions}

    def close_session(self, key):
        self.assert_deployment("candidate")
        output = self.path / key
        receipt = load(output / "accepted.json")
        session = receipt["worker_session"]
        require(re.fullmatch(r"worker-session-[a-z0-9]+", session), "invalid Session ID")
        if (output / "close.json").exists():
            return
        if not (output / "close-request.json").exists():
            revision, runtime, worker = self.sql(
                "SELECT s.session_revision,r.runtime_instance_id,r.container_id FROM worker_sessions s "
                "JOIN runtime_instances r ON r.runtime_instance_id=s.active_runtime_instance_id "
                f"WHERE s.worker_session_id='{session}' AND s.status IN ('idle','interactive') "
                "AND s.bound_task_id IS NULL AND s.active_worker_run_id IS NULL").split("|")
            require(re.fullmatch(r"runtime-instance-[a-z0-9]+",runtime) and worker in self.workers(),
                    "unexpected resident Worker")
            holder, = docker("ps","-q","--no-trunc","--filter","label=com.switchback.managed=native-account-holder",
                             "--filter",f"label={h['RUNTIME_ID']}={runtime}").splitlines()
            held = inspect(holder)
            require(held["HostConfig"]["NetworkMode"] == "container:"+worker, "holder route differs")
            account, = [m["Name"] for m in held["Mounts"] if m["Type"] == "volume"
                        and m["Destination"] == "/home/switchback-agent"]
            require(re.fullmatch(r"switchback-codex-account-[a-f0-9]{64}", account), "account mount differs")
            worker_info = inspect(worker)
            require(worker_info["Image"] == self.worker_image and held["Image"] == self.worker_image and
                    all(m.get("Name") != account for m in worker_info["Mounts"]), "Worker or account scope differs")
            if key == "second":
                require(account == load(self.path/"first/close.json")["account_volume"],
                        "second Session used another account volume")
            before = self.capacity()
            require(before == {"capacity":1, "continuity":1}, "unproven active capacity")
            save(output / "close-request.json", {"revision":int(revision),"runtime":runtime,"worker":worker,
                                                "holder":holder,"account_volume":account,"before":before})
        request = load(output / "close-request.json")
        response = docker("exec", self.state["candidate"]["container"], "/usr/local/bin/switchback-backend",
                          "close-worker-session", "--session", session, "--expected-revision", str(request["revision"]),
                          "--idempotency-key","pair-close-"+session)
        runtime = request["runtime"]
        result = self.sql("SELECT s.status,r.status,r.cleanup_confirmed,"
                          "r.cleanup_diagnostic ? 'released_subscription_capacity' FROM worker_sessions s "
                          f"JOIN runtime_instances r USING(worker_session_id) WHERE s.worker_session_id='{session}' "
                          f"AND r.runtime_instance_id='{runtime}'")
        require(result == "closed|terminated|t|t", "cleanup and capacity archive not confirmed: "+result)
        residual = docker("ps","-aq","--no-trunc","--filter",f"label={h['RUNTIME_ID']}={runtime}")
        volumes = docker("volume","ls","-q","--filter",f"label={h['RUNTIME_ID']}={runtime}")
        after = self.capacity()
        require(not residual and not volumes and after == {"capacity":0,"continuity":0}, "runtime residue")
        save(output / "close.json", {**request, "session":session,"result":json.loads(response),
                                     "after":after,"confirmed_at":timestamp()})

    def history(self, which, keys=CASES):
        self.assert_deployment(which)
        checked = []
        for key in keys:
            receipt = load(self.path / key / "accepted.json")
            task, artifact = receipt["task"], receipt["artifact"]
            view = self.task_projection("/api/v1/views/task_summary/" + task)
            require(view and view["view_id"] == task, "historical Task identity differs")
            data = view["data"]
            require(data["status"] == "completed" and data["revision"] == receipt["completed_revision"],
                    "historical Task revision differs")
            body = self.request(f"/api/v1/artifacts/{artifact}/content")
            digest = "sha256:" + hashlib.sha256(body).hexdigest()
            require(digest == receipt["patch_sha256"] and body == (self.path/key/"delivery.patch").read_bytes(),
                    "historical artifact differs")
            require(re.fullmatch(r"task-[a-z0-9]+", task) and re.fullmatch(r"artifact-patch-[a-z0-9]+", artifact),
                    "invalid recorded identity")
            created, session, run = self.sql(
                "SELECT t.created_at,a.worker_session_id,a.worker_run_id FROM tasks t JOIN artifact_refs a "
                f"ON a.task_id=t.task_id WHERE t.task_id='{task}' AND a.artifact_id='{artifact}'").split("|")
            require((session, run) == (receipt["worker_session"], receipt["worker_run"]), "artifact owner changed")
            checked.append({"task":task, "state":"completed","revision":data["revision"],
                            "created_at":created,"session":session,"run":run,
                            "artifact":artifact,"sha256":digest,"bytes":len(body)})
        return checked

    def restore_previous(self):
        # Recovery can precede completion of the two-task acceptance exercise.
        keys = [key for key in CASES if (self.path / key / "accepted.json").is_file()]
        self.activate("old")
        return self.history("old", keys)

    def rollback(self):
        for key in CASES:
            require((self.path/key/"close.json").is_file(), "open candidate Session")
        before = self.path / "before-rollback.json"
        if inspect(self.state["candidate"]["container"])["State"]["Running"]:
            current = self.history("candidate")
            if before.exists():
                require(current == load(before), "candidate history changed since the accepted run")
            else:
                save(before, current)
        require(before.is_file(), "missing pre-rollback Task and Artifact history")
        released = load(self.path/"first/close.json")["runtime"]
        second = load(self.path/"second/accepted.json")["task"]
        require(re.fullmatch(r"runtime-instance-[a-z0-9]+", released) and re.fullmatch(r"task-[a-z0-9]+", second),
                "invalid handoff identities")
        ended, created, ordered = self.sql(
            "SELECT r.ended_at,t.created_at,r.cleanup_confirmed AND r.ended_at <= t.created_at "
            f"FROM runtime_instances r,tasks t WHERE r.runtime_instance_id='{released}' AND t.task_id='{second}'"
        ).split("|")
        require(ordered == "t", "second Task predates first runtime cleanup")
        self.activate("old")
        historical = self.history("old")
        require(historical == load(self.path/"before-rollback.json"), "rollback changed historical results")
        receipt = {"state": "rolled_back", "at": timestamp(), "release": self.state["old"],
                   "candidate": self.state["candidate"], "database": self.database_identity(),
                   "first_cleanup_at": ended, "second_created_at": created, "historical": historical}
        if not (self.path / "rollback.json").exists():
            save(self.path / "rollback.json", receipt)
        print(json.dumps(receipt))


def start(root, release):
    conf = SimpleNamespace(output_parent=root, snapshot=root/"previous", engine_id=release["engine"],
        worker_image=release["old_worker"], backend_image=release["old_backend"],
        web_image=release["web"], postgres_image=release["postgres"])
    pair = Pair(conf)
    pair.preflight()
    pair.root, pair.release = root, release
    schema = pair.setup()
    old_commit = pair.manifest["commit"]
    pair.read_release(old_commit)
    candidate_commit = load(root/"candidate/manifest.json")["commit"]
    for role in ("backend","worker"):
        image, = json.loads(docker("image","inspect",release[role]))
        require(image["Config"]["Labels"]["org.opencontainers.image.revision"] == candidate_commit,
                "candidate image provenance mismatch")
    # Retain the original container, exact mounts and configuration while the candidate runs.
    old_id = pair.services[pair.backend]
    options = list(pair.previous_options)
    options[options.index("SWITCHBACK_WORKER_IMAGE="+release["old_worker"])] = "SWITCHBACK_WORKER_IMAGE="+release["worker"]
    source = h["bind"](root/"previous","/opt/fixture")[1]
    options[options.index(source)] = h["bind"](root/"candidate","/opt/fixture")[1]
    options[-1] = release["backend"]
    new_name = pair.network+"-candidate"
    candidate_id = docker("create", "--pull=never", "--name", new_name, "--label",
                          f"{h['OWNER']}={pair.network}", "--network", pair.network, *options)
    pair.state = {"schema":schema,"name":pair.network,"database":pair.database_identity(),
                  "docker_root":str(pair.docker_root),
                  "old":{"container":old_id,"image":release["old_backend"],"commit":old_commit},
                  "candidate":{"container":candidate_id,"image":release["backend"],"commit":candidate_commit}}
    save(root/"deployment.json",pair.state)
    pair.promote()
    print(pair.path,flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action",choices=["start","first","close-first","second","close-second","promote","restore-previous","rollback","history"])
    parser.add_argument("--root",type=Path,required=True)
    parser.add_argument("--promotion", type=Path, help="candidate promotion.json from repository_candidate.py")
    args = parser.parse_args()
    if args.promotion and args.action not in ("start", "promote"):
        parser.error("--promotion applies to start or promote")
    os.umask(0o077)
    root = args.root.resolve(strict=True)
    release = load(root/"release.json")
    require(os.geteuid()==0 and docker("info","--format","{{.ID}}")==release["engine"], "wrong Engine host")
    with h["engine_lock"]():
        if args.promotion:
            promoted = load(args.promotion)
            snapshot = load(root / "candidate/manifest.json")
            require(promoted.get("schema") == "switchback.candidate-promotion.v1" and
                    (promoted["commit"], promoted["source_sha256"]) ==
                    (snapshot["commit"], snapshot["source_sha256"]) and
                    source_digest(root / "candidate/source") == promoted["source_sha256"],
                    "candidate differs from tested promotion")
        if args.action == "start":
            require(not (root/"deployment.json").exists(),"deployment already exists")
            return start(root,release)
        pair = Pair.__new__(Pair)
        pair.root, pair.release, pair.state = root, release, load(root/"deployment.json")
        pair.network = pair.state["name"]
        pair.path = root/pair.network
        pair.web, pair.postgres = pair.network+"-web", pair.network+"-db"
        pair.web_ip = inspect(pair.web)["NetworkSettings"]["Networks"][pair.network]["IPAddress"]
        pair.workspace_source = root/"candidate"
        pair.manifest = load(pair.workspace_source/"manifest.json")
        pair.docker_root = Path(pair.state["docker_root"])
        pair.worker_image, pair.backend_image = release["worker"], release["backend"]
        pair.args = SimpleNamespace(target="switchback")
        if args.action in CASES:
            pair.run_case(args.action)
        elif args.action.startswith("close-"):
            pair.close_session(args.action.removeprefix("close-"))
        elif args.action == "promote":
            pair.promote()
        elif args.action == "restore-previous":
            print(json.dumps(pair.restore_previous(), indent=2))
        elif args.action == "rollback":
            pair.rollback()
        else:
            print(json.dumps(pair.history("old"),indent=2))


if __name__ == "__main__":
    main()
