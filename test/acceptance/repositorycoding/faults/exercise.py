"""Engine-side formal Task assertions for the disposable Codex connection."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import select
import signal
import sys

FIXTURE = Path(__file__).resolve().parent
sys.path.insert(0, str(FIXTURE.parent))
from subscription import ROOT, Run, bind, docker, h, require, wait_for

CASES = {
    "expired": ("subscription_login_required", "Sign in to this Codex account again before starting a new Task."),
    "quota": ("subscription_limit_reached", "Wait for this Codex account's usage limit to reset before starting a new Task."),
    "crash": ("subscription_connection_lost", "The Codex connection closed during the turn. Close this Worker Session after cancelling the Task, then start a new Task."),
}
OWNER = "com.switchback.subscription-faults"
OUTCOMES = ("runs", "turns", "settlements", "task_transitions", "task_events", "turn_evidence_events")


def digest(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


class FaultRun(Run):
    run_prefix = "sb-fault-"
    external_network = False

    def __init__(self, args):
        super().__init__(args)
        self.account = None
        self.tags = []
        self.completed = {}
        self.faults = {}
        self.history_checks = []

    def check_engine_occupancy(self):
        # Other idle deployments can retain their databases on this Engine.
        require(not docker("network", "ls", "-q", "--filter", "name=^" + self.network + "$"),
                "test network already exists")

    def prepare_source(self):
        repo = self.path / "repository"
        h["command"]("git", "init", "-q", str(repo))
        (repo / "README.txt").write_text("Disposable coding fixture.\n")
        h["command"]("git", "-C", str(repo), "add", "README.txt")
        h["command"]("git", "-C", str(repo), "-c", "user.name=Fixture", "-c",
                     "user.email=fixture@example.invalid", "-c", "commit.gpgSign=false",
                     "commit", "-qm", "Initialize coding fixture")
        commit = h["command"]("git", "-C", str(repo), "rev-parse", "HEAD").stdout.strip()
        self.args.snapshot = self.path / "snapshot"
        h["command"]("python3", str(ROOT / "scripts/repository_workspace.py"), "prepare",
                     "--repo", str(repo), "--commit", commit, "--output", str(self.args.snapshot))

        # Allow the replay UID to traverse the bind-mounted fixture. Exported file modes are hashed.
        (self.args.snapshot / "source").chmod(0o755)

    def build_fixture_worker(self, directory, prefix):
        source_tag = prefix + ":" + self.network + "-input"
        test_tag = prefix + ":" + self.network + "-fixture"
        for tag in (source_tag, test_tag):
            require(not docker("image", "ls", "-q", "--filter", "reference=" + tag), "fixture tag already exists")
        # Give BuildKit a named snapshot without tagging and later deleting the
        # operator's only reference to a trusted, possibly untagged input image.
        source = docker("create", "--pull=never", "--network", "none", "--name", self.network+"-input-snapshot",
                        self.worker_image)
        try:
            docker("commit", source, source_tag)
            self.tags.append(source_tag)
        finally:
            docker("rm", "-v", source)
        self.tags.append(test_tag)
        docker("build", "--pull=false", "--network", "none", "--build-arg", "WORKER_IMAGE="+source_tag,
               "-t", test_tag, str(directory), timeout=180)
        self.worker_image = docker("image", "inspect", "--format", "{{.Id}}", test_tag)

    def setup_fixture(self):
        self.prepare_source()
        self.build_fixture_worker(FIXTURE, "switchback-faults")
        tenant, actor = "tenant-" + self.network, "user-" + self.network
        scope = hashlib.sha256(json.dumps(["codex", tenant, actor]).encode()).hexdigest()
        volume = "switchback-codex-account-" + scope
        require(not docker("volume", "ls", "-q", "--filter", "name=^" + volume + "$"),
                "disposable account already exists")
        docker("volume", "create", "--label", "com.switchback.codex-account=" + scope,
               "--label", OWNER + "=" + self.network, volume)
        self.account = volume
        self.extra_backend_env.update(SWITCHBACK_LOCAL_TENANT_ID=tenant, SWITCHBACK_LOCAL_ACTOR_ID=actor)
        self.set_mode("seed")
        return super().setup()

    def account_command(self, script, *args, writable=False):
        label = docker("volume", "inspect", "--format", '{{index .Labels "' + OWNER + '"}}', self.account)
        require(label == self.network, "disposable account ownership changed")
        access = ["--cap-add", "CHOWN", "--cap-add", "FOWNER", "--cap-add", "DAC_OVERRIDE"] if writable else ["--user", "10002:10002"]
        return docker("run", "--rm", "--pull=never", "--network", "none", "--read-only", "--cap-drop", "ALL",
                      "--security-opt", "no-new-privileges", *access, "--mount",
                      "type=volume,src=" + self.account + ",dst=/fixture" + ("" if writable else ",readonly"),
                      "--entrypoint", "sh", self.worker_image, "-ec", script, "sh", *args)

    def set_mode(self, mode):
        self.account_command('mkdir -p /fixture/accounts; chown 10002:10002 /fixture/accounts; '
                             'chmod 700 /fixture/accounts; echo "$1" > /fixture/fixture-mode; chmod 444 /fixture/fixture-mode',
                             mode, writable=True)

    def capacity_counts(self):
        return self.sql("SELECT (SELECT count(*) FROM first_report_capacity_reservations),"
                        "(SELECT coalesce(sum(reserved_count),0) FROM worker_session_continuity_quotas)")

    def await_state(self, task, expected):
        def check():
            view = self.task_projection("/api/v1/views/task_summary/" + task)
            if view:
                data = view["data"]
                if data["status"] == expected:
                    return data
                if data["status"] in {"failed", "cancelled", "completed", "waiting_user", "delivered"}:
                    # The old projection may still be visible immediately after a command.
                    allowed = {"completed": "delivered", "cancelled": "waiting_user"}.get(expected)
                    require(data["status"] == allowed, f"{task}: expected {expected}, saw {data['status']}")
        return wait_for(check, f"{task}: timed out waiting for {expected}", 120)

    def settlement(self, task, mode):
        fault = mode in CASES
        expected = "failed" if fault else "completed"
        row = self.sql(f"""SELECT r.worker_session_id,r.worker_run_id,t.agent_turn_id,r.status,t.status,
            coalesce(r.terminal_reason,''),r.revision,t.revision,r.terminal_at,t.terminal_at,
            s.settlement_id,s.terminal_message_id FROM worker_runs r
            JOIN agent_turns t USING(worker_run_id)
            JOIN worker_turn_settlements s USING(worker_run_id,agent_turn_id)
            WHERE r.task_id='{task}' AND s.phase='completed' AND s.terminal_event_disposition='commit'""")
        require(len(row.splitlines()) == 1, f"{mode}: expected one committed settlement: {row}")
        session, run, turn, rs, ts, reason, rr, tr, rt, tt, settlement, terminal = row.split("|")
        require(rs == ts == expected and reason == (CASES[mode][0] if fault else "") and rt and tt,
                f"{mode}: unexpected Run/Turn outcome {rs}/{ts}/{reason}")
        transition, event = ("waiting_user", "TaskWaitingForUser.v1") if fault else ("delivered", "TaskStageDelivered.v1")
        counts = self.sql(f"""SELECT (SELECT count(*) FROM worker_runs WHERE task_id='{task}'),
            (SELECT count(*) FROM agent_turns WHERE worker_run_id='{run}'),
            (SELECT count(*) FROM worker_turn_settlements WHERE worker_run_id='{run}'),
            (SELECT count(*) FROM task_transitions WHERE task_id='{task}' AND to_state='{transition}'),
            (SELECT count(*) FROM outbox_events WHERE aggregate_id='{task}' AND event_type='{event}'),
            (SELECT count(*) FROM outbox_events WHERE event_type='WorkerTurnEvidencePublished.v1' AND payload->>'agent_turn_id'='{turn}')""")
        values = [int(value) for value in counts.split("|")]
        require(values == [1] * len(OUTCOMES), f"{mode}: unexpected outcome counts {counts}")
        return dict(task=task, session=session, run=run, turn=turn, reason=reason, settlement=settlement,
                    terminal_message=terminal, revisions=[rr, tr], terminal_times=[rt, tt], outcome_counts=dict(zip(OUTCOMES, values)))

    def native_turn(self, record, mode):
        traces = [p for p in (self.path / "data").rglob("acp.raw.jsonl") if record["session"] in p.parts]
        require(len(traces) == 1, f"{mode}: expected one Session trace")
        frames = [json.loads(row["frame"]) for row in map(json.loads, traces[0].read_bytes().splitlines())
                  if row["type"] == "codex.native_projection"]
        starts = [f for f in frames if f["method"] == "turn/start" and
                  f["params"]["_meta"]["switchback"]["agent_turn_id"] == record["turn"]]
        native = [f["params"]["native"] for f in frames if f["params"].get("agentTurnId") == record["turn"]]
        started = [e["turn"] for e in native if e["kind"] == "started"]
        require(len(starts) == len(started) == 1 and started[0], f"{mode}: missing or repeated native dispatch")
        terminal = [e for e in native if e["kind"] == "terminal"]
        if mode == "crash":
            require(not terminal, "crashed process supplied a terminal response")
        elif mode in CASES:
            code = {"expired": "unauthorized", "quota": "usageLimitExceeded"}[mode]
            require(len(terminal) == 1 and terminal[0]["status"] == "failed" and terminal[0]["error"] == code,
                    f"{mode}: wrong native error")
        else:
            require(len(terminal) == 1 and terminal[0]["status"] == "completed" and
                    any(e["kind"] == "tool" and e.get("exitCode") == 0 for e in native),
                    f"{mode}: missing successful native tool and completion")
        return started[0]

    def finish(self, mode, record, current, capacity):
        task, session = record["task"], record["session"]
        fault = mode in CASES
        action, final = ("cancel", "cancelled") if fault else ("accept", "completed")
        req = dict(schema_version="gateway.task_command.v1", idempotency_key=action + "-" + task,
                   expected_task_revision=current["revision"], message="Verified disposable connection exercise")
        for _ in range(2):
            self.request(f"/api/v1/tasks/{task}/{action}", req, expected=202)
        terminal = self.await_state(task, final)
        require(self.sql(f"SELECT count(*) FROM task_transitions WHERE task_id='{task}' AND to_state='{final}'") == "1",
                f"{mode}: duplicate {final} transition")
        rev, runtime, worker = self.sql(f"""SELECT s.session_revision,i.runtime_instance_id,i.container_id
            FROM worker_sessions s JOIN runtime_instances i ON i.runtime_instance_id=s.active_runtime_instance_id
            WHERE s.worker_session_id='{session}' AND s.bound_task_id IS NULL AND s.active_worker_run_id IS NULL""").split("|")
        capacity["after_command"] = self.capacity_counts()
        require(capacity["after_command"] == "1|1" and worker in self.workers(), f"{mode}: missing resident reservations")
        self.quota(worker)
        selector = "label=" + h["RUNTIME_ID"] + "=" + runtime
        holder, = docker("ps", "-q", "--filter", selector, "--filter", "label=com.switchback.managed=native-account-holder").splitlines()
        held, = json.loads(docker("inspect", holder))
        info, = json.loads(docker("inspect", worker))
        account_mounts = [m.get("Name") for m in held["Mounts"] if m["Destination"] == "/home/switchback-agent"]
        require(held["HostConfig"]["NetworkMode"] == "container:" + worker and account_mounts == [self.account] and
                self.account not in [m.get("Name") for m in info["Mounts"]], "account/Worker isolation differs")
        docker("exec", self.backend, "/usr/local/bin/switchback-backend", "close-worker-session", "--session", session,
               "--expected-revision", rev, "--idempotency-key", "close-" + session)
        state = self.sql(f"""SELECT s.status,i.status,i.cleanup_confirmed FROM worker_sessions s
            JOIN runtime_instances i USING(worker_session_id) WHERE i.runtime_instance_id='{runtime}'""")
        capacity["after_close"] = self.capacity_counts()
        require(state == "closed|terminated|t" and capacity["after_close"] == "0|0" and
                not docker("ps", "-aq", "--filter", selector) and not docker("volume", "ls", "-q", "--filter", selector),
                f"{mode}: capacity or runtime residue after close")
        require(self.settlement(task, mode) == record, f"{mode}: closing Session changed the settlement")
        return terminal["revision"]

    def patch(self, mode, record):
        task, run, turn = record["task"], record["run"], record["turn"]
        artifact, checksum = self.sql(f"""SELECT artifact_id,object_checksum FROM artifact_refs WHERE task_id='{task}'
            AND worker_run_id='{run}' AND agent_turn_id='{turn}' AND artifact_type='patch'""").split("|")
        body = self.request(f"/api/v1/artifacts/{artifact}/content")
        require(body and digest(body) == checksum, f"{mode}: frozen patch checksum mismatch")
        path = self.path / (mode + ".patch")
        path.write_bytes(body)
        path.chmod(0o444)
        replay = docker("run", "--rm", "--pull=never", "--network", "none", "--read-only", "--cap-drop", "ALL",
                        "--security-opt", "no-new-privileges", "--user", "10002:10002", "--tmpfs", "/tmp:mode=1777",
                        *bind(self.workspace_source / "source", "/base"), *bind(path, "/patch"),
                        "--entrypoint", "sh", self.worker_image, "-ec",
                        'mkdir /tmp/replay; cd /tmp/replay; cp -R /base/. .; git apply --check /patch; '
                        'git apply /patch; printf "%s\\n" "$1" | cmp - proof.txt; cat proof.txt', "sh", mode)
        require(replay == mode, f"{mode}: independent patch replay failed")
        return dict(artifact=artifact, sha256=checksum, bytes=len(body))

    def history(self, checkpoint):
        for mode, record in self.completed.items():
            view = self.task_projection("/api/v1/views/task_summary/" + record["task"])
            require(view and view["data"]["status"] == "completed" and view["data"]["revision"] == record["final_revision"],
                    f"{mode}: historical Task changed")
            body = self.request("/api/v1/artifacts/" + record["artifact"] + "/content")
            require(body == (self.path / (mode + ".patch")).read_bytes() and digest(body) == record["sha256"],
                    f"{mode}: historical patch changed")
        self.history_checks.append({"checkpoint": checkpoint, "tasks": list(self.completed)})

    def exercise_task(self, mode):
        capacity = {"before_dispatch": self.capacity_counts()}
        require(capacity["before_dispatch"] == "0|0", f"{mode}: previous Session still occupies capacity")
        self.set_mode(mode)
        task, _ = self.create_task(mode, f"Write {mode} into proof.txt and check the result.")
        fault = mode in CASES
        current = self.await_state(task, "waiting_user" if fault else "delivered")
        record = self.settlement(task, mode)
        native = self.native_turn(record, mode)
        capacity["at_outcome"] = self.capacity_counts()
        require(capacity["at_outcome"] == "1|1", f"{mode}: active capacity mismatch")
        if fault:
            reason, hint = CASES[mode]
            session = record["session"]
            view = self.task_projection("/api/v1/views/worker_detail/" + session)
            require(view and view["data"]["waiting_user"]["reason"] == reason, f"{mode}: wrong projection reason")
            # Freeze the real page at waiting_user until the launcher verifies its rendered text.
            print(json.dumps(dict(event="browser", mode=mode, ip=self.web_ip, session=session, hint=hint)), flush=True)
            require(select.select([sys.stdin], [], [], 90)[0] and sys.stdin.readline().strip() == session, f"{mode}: browser did not acknowledge this Session")
            final_revision = self.finish(mode, record, current, capacity)
            self.faults[mode] = dict(outcome=record, hint=hint, final_revision=final_revision, native_turn=native, capacity=capacity)
        else:
            artifact = self.patch(mode, record)
            rev = self.finish(mode, record, current, capacity)
            self.completed[mode] = dict(**record, **artifact, final_revision=rev, native_turn=native, capacity=capacity)

    def verify_cases(self):
        self.exercise_task("seed")
        for mode in CASES:
            self.exercise_task(mode)
            self.history(mode + "-before-next")
            self.exercise_task("after-" + mode)
            self.history(mode + "-after-next")
        events = [json.loads(row) for row in self.account_command("cat /fixture/accounts/*/fault-events.jsonl").splitlines()]
        for mode, injected in [("expired", "http 401"), ("quota", "http 429"), ("crash", "app-server exit -9")]:
            trace = [v["event"] for v in events if v["mode"] == mode]
            require("model request" in trace and injected in trace[trace.index("model request") + 1:],
                    f"{mode}: missing injected fault after model dispatch")
            outcome = self.faults[mode]["outcome"]
            final = self.task_projection("/api/v1/views/task_summary/" + outcome["task"])["data"]
            require(final["status"] == "cancelled" and final["revision"] == self.faults[mode]["final_revision"],
                    f"{mode}: cancelled Task changed after recovery")
            require(self.settlement(outcome["task"], mode) == outcome, f"{mode}: settlement changed after recovery")
        totals = self.sql("""SELECT (SELECT count(*) FROM tasks), (SELECT count(*) FROM worker_sessions WHERE status='closed'),
            (SELECT count(*) FROM worker_turn_settlements WHERE phase='completed' AND terminal_event_disposition='commit')""")
        require(totals == "7|7|7" and len(self.completed) == 4 and self.capacity_counts() == "0|0", "final ledger mismatch")
        return dict(engine=self.args.engine_id, network=self.network, schema=self.schema, input_images=self.args.images,
                    fixture_image=self.worker_image, faults=self.faults, accepted=self.completed,
                    history=self.history_checks, injections=events, final_capacity="0|0", closed_sessions=7)

    def cleanup(self):
        try:
            if self.backend in self.services:
                docker("stop", "-t", "5", self.services[self.backend], check=False)
            super().cleanup()
        finally:
            if self.account:
                owner = docker("volume", "inspect", "--format", '{{index .Labels "' + OWNER + '"}}', self.account)
                require(owner == self.network, "refusing to remove a foreign volume")
                docker("volume", "rm", self.account)
            for tag in reversed(self.tags):
                if docker("image", "ls", "-q", "--filter", "reference=" + tag):
                    docker("image", "rm", "--no-prune", tag)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("config", type=Path)
    args = parser.parse_args()
    config = json.loads(args.config.read_bytes())
    require(sys.platform == "linux" and os.geteuid() == 0, "run on the qualified Linux engine host")
    os.umask(0o077)
    args.engine_id, args.output_parent = config["engine_id"], args.config.parent
    args.images = {role: config[role + "_image"] for role in ("web", "worker", "backend", "postgres")}
    for role, image in args.images.items():
        require(re.fullmatch(r"sha256:[0-9a-f]{64}", image), f"use an immutable {role} image ID")
        setattr(args, role + "_image", image)
    with h["engine_lock"]():
        run = FaultRun(args)
        try:
            run.preflight()
            run.schema = run.setup_fixture()
            result = run.verify_cases()
        finally:
            run.cleanup()
        require(not docker("network", "ls", "-q", "--filter", "name=^" + run.network + "$") and
                not docker("volume", "ls", "-q", "--filter", "name=^" + run.account + "$") and
                not docker("ps", "-aq", "--filter", "label=" + h["OWNER"] + "=" + run.network),
                "test services, network or account volume survived cleanup")
        run.save("summary.json", result)
        print(json.dumps({"event": "complete", "summary": result, "engine_evidence": str(run.path)}), flush=True)


if __name__ == "__main__":
    def stop(*_):
        raise KeyboardInterrupt
    signal.signal(signal.SIGTERM, stop)
    main()
