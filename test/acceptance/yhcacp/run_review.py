"""Exercise production delivery paths against generated offline evidence."""
from argparse import ArgumentParser
from hashlib import sha256
import importlib.util
import json
import os
from pathlib import Path
import re
import runpy
import signal
import subprocess
import sys
from urllib.error import HTTPError

root = Path(__file__).resolve().parent
harness = runpy.run_path(str(root.parents[2] / "scripts/run-first-report-stub-acceptance"))
spec = importlib.util.spec_from_file_location("review_fixture", root / "fixture.py")
fixture = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fixture)
docker = harness["docker"]
require = harness["require"]
wait = harness["wait_for"]
bind = harness["bind"]
PROFILE = "deepseek-yhc-first-report-v1"
EVIDENCE = ("facts.json", "configured-costs.csv", "high-friction.csv", "delayed-execution.csv")

DUPLICATE_REQUEST = """\
from http.client import HTTPConnection
import json
from pathlib import Path
credential = Path("/run/fixture/relay-credential").read_text()
with_connection = HTTPConnection("127.0.0.1", 8080, timeout=5)
try:
    with_connection.request("POST", "/responses", json.dumps({"model": "deepseek-v4-pro"}),
                            {"Authorization": "Bearer " + credential})
    response = with_connection.getresponse()
    print(response.status)
    if b"permit already consumed" not in response.read().lower():
        raise SystemExit("expected the relay's consumed permit response")
finally:
    with_connection.close()
"""


class YHCReviewAcceptance(harness["Acceptance"]):
    def setup(self):
        self.fixture = self.path / "fixture"
        self.fixture.mkdir(mode=0o700)
        self.review_profile = "lets-quant-market-report.v1" if self.args.market_fixture else "lets-quant-report.v1"
        self.evidence_names = EVIDENCE
        self.task_title = "lets-quant 研究报告"
        self.initial_marker = "OFFLINE-LETS-QUANT-INITIAL-REPORT"
        if self.args.api_migration:
            self.review_profile = "api-migration-checks.v1"
            self.evidence_names = ("facts.json", "checks.csv")
            self.task_title = "接口迁移检查报告"
            self.initial_marker = "OFFLINE-API-MIGRATION-INITIAL-REPORT"
            fixture.stage_api_migration(self.fixture)
            for version in (1, 2):
                require(fixture.expected_metric_table((self.fixture / f"report-v{version}.md").read_bytes()),
                        "API migration report requires its frozen CSV table")
        elif self.args.market_fixture:
            for name in (*EVIDENCE, "report-v1.md", "report-v2.md"):
                source = self.args.market_fixture / name
                require(source.is_file() and not source.is_symlink(), "missing pinned market fixture member")
                (self.fixture / name).write_bytes(source.read_bytes())
        else:
            fixture.stage(self.fixture, include_table=self.args.named_reports)
        self.first_bodies = {"": (self.fixture / "report-v1.md").read_bytes().strip()}
        if self.args.named_reports:
            self.first_bodies = fixture.stage_named_reports(self.fixture)
            if not self.args.market_fixture:
                require(all(fixture.expected_metric_table(body) for body in self.first_bodies.values()),
                        "synthetic named reports require frozen metric tables")
        binary = self.args.argus_binary
        require(binary.is_absolute() and binary.is_file() and not binary.is_symlink(),
                "provide the absolute path to a pinned Argus executable")
        self.argus = self.path / "argus"
        argus = binary.read_bytes()
        require(sha256(argus).hexdigest() == self.args.argus_sha256, "Argus executable digest mismatch")
        self.argus.write_bytes(argus)
        self.argus.chmod(0o500)
        if self.args.recover_worker:
            self.postgres_ready_seconds = 240
            self.extra_backend_env["SWITCHBACK_SINGLE_RUNTIME_RECOVERY_ENABLED"] = "1"
        return super().setup()

    def launch(self, name, *options):
        if name == self.relay:
            old = bind(harness["FIXTURES"] / "stub_upstream.py", "/run/fixture/stub_upstream.py")[1]
            new = bind(root / "fake_responses.py", "/run/fixture/stub_upstream.py")[1]
            require(options.count(old) == 1, "could not select the local Responses fixture")
            reports = [arg for version in (1, 2) for arg in bind(
                self.fixture / f"report-v{version}.md", f"/run/fixture/report-v{version}.md")]
            options = ("-e", f"SWITCHBACK_TEST_INITIAL_MARKER={self.initial_marker}",
                       *reports, *(new if item == old else item for item in options))
        if name in (self.backend, self.postgres):
            options = ("-e", "TZ=Asia/Shanghai", *options)
        if name == self.backend:
            review_config = self.path / "argus-review.json"
            review_config.write_text(json.dumps({
                "executable": "/opt/argus-review/argus",
                "executable_sha256": self.args.argus_sha256,
                "evidence_dir": "/opt/argus-review/evidence",
                "evidence_sha256": {name: sha256((self.fixture / name).read_bytes()).hexdigest()
                                    for name in self.evidence_names},
                "profile": self.review_profile,
            }) + "\n")
            options = ("-e", "SWITCHBACK_YHC_AGENT_PROFILE_ENABLED=1",
                       "-e", "SWITCHBACK_ARGUS_REPORT_REVIEW_CONFIG=/run/fixture/argus-review.json",
                       *bind(review_config, "/run/fixture/argus-review.json"),
                       *bind(self.argus, "/opt/argus-review/argus"),
                       *bind(self.fixture, "/opt/argus-review/evidence"), *options)
        super().launch(name, *options)

    def require_consumed_permit(self):
        require(docker("exec", self.relay, "python3", "-c", DUPLICATE_REQUEST) == "409",
                "production relay did not refuse a duplicate request")

    def persisted_result(self, task, revision, artifact):
        for pointer in (self.path / "data" / "argus-report-review").glob("*/*/store/immutable/*-result.json"):
            ref = json.loads(pointer.read_bytes())
            digest = ref["sha256"]
            require(re.fullmatch(r"[0-9a-f]{64}", digest), "result digest is invalid")
            obj = pointer.parent.parent / "artifacts" / "sha256" / digest[:2] / digest
            raw = obj.read_bytes()
            require(len(raw) == ref["size_bytes"] and sha256(raw).hexdigest() == digest and raw.endswith(b"\n"),
                    "durable Argus result bytes failed integrity")
            result = json.loads(raw)
            if (result["task_id"], result["task_revision"], result["artifact_id"]) == (task, revision, artifact):
                return {"raw": raw, "result": result, "digest": digest}
        return None

    def review_receipt(self, task, artifact):
        return self.request(f"/api/v1/tasks/{task}/artifacts/{artifact}/delivery-review")

    def automatic_review(self, task, artifact):
        def ready():
            if self.args.browser:
                self.require_browser_running()
            try:
                return self.review_receipt(task, artifact)
            except HTTPError as error:
                if error.code != 404:
                    raise
                return None
        return wait(ready, "automatic review did not write a per-artifact receipt", 55)

    def worker_control_state(self, worker):
        require(re.fullmatch(r"[0-9a-f]{64}", worker), "unexpected Worker container identity")
        inspect = json.loads(docker("inspect", worker))[0]
        state = inspect["State"]
        db = json.loads(self.sql(f"""
SELECT jsonb_build_object('runtime',r.runtime_instance_id,'generation',r.generation,
 'status',r.status,'epoch',r.control_channel_epoch,'session_id',s.worker_session_id,
 'active_worker_run',s.active_worker_run_id,'current_runtime_run',r.worker_run_id,
 'stream_attempt',c.stream_attempt,'owner_fence',c.owner_fence,'owner_id',c.owner_id,
 'channel_status',c.status,'process_nonce',c.process_nonce,'terminal_phase',c.active_effect_phase,
 'terminal_turn',c.active_effect_agent_turn_id,'turn_status',t.status,
 'resume_completed_at',extract(epoch FROM c.resume_completed_at),
 'heartbeat_at',extract(epoch FROM h.last_received_at))
FROM runtime_instances r
JOIN worker_sessions s ON s.worker_session_id=r.worker_session_id
JOIN runtime_control_channels c ON c.runtime_instance_id=r.runtime_instance_id
LEFT JOIN agent_turns t ON t.agent_turn_id=c.active_effect_agent_turn_id
LEFT JOIN runtime_heartbeat_observations h ON h.runtime_instance_id=r.runtime_instance_id
 AND h.runtime_generation=r.generation AND h.channel_epoch=r.control_channel_epoch
WHERE r.container_id='{worker}'"""))
        db.update(container=inspect["Id"], pid=state["Pid"], started_at=state["StartedAt"],
                  running=state["Running"], restart_count=inspect["RestartCount"])
        return db

    def delivered(self, view, previous_revision=0):
        def read():
            if self.args.browser:
                self.require_browser_running()
            projection = self.task_projection(view)
            if projection is None:
                return None
            data = projection["data"]
            require(data["status"] not in ("failed", "cancelled", "waiting_user"),
                    "Task failed before delivering a revision")
            if data["status"] == "delivered" and data["revision"] > previous_revision:
                return data
        return wait(read, "new delivery revision timed out", 85)

    def current_reports(self, task, keys):
        evidence = json.loads(self.sql(f"""
SELECT coalesce(jsonb_agg(jsonb_build_object('run',a.worker_run_id,'turn',a.agent_turn_id,'artifact',a.artifact_id,
 'key',coalesce(a.artifact_ref->>'report_key',''),
 'checksum',a.object_checksum,'trace_checksum',tr.manifest_checksum,'trace_key',tr.manifest_object_key,
 'previous_run',wr.previous_worker_run_id,'trigger',wr.trigger_type)
 ORDER BY a.artifact_ref->>'report_key'), '[]'::jsonb)
FROM artifact_refs a JOIN tasks t ON t.task_id=a.task_id AND t.current_worker_run_id=a.worker_run_id
JOIN worker_runs wr ON wr.worker_run_id=a.worker_run_id
JOIN trace_manifests tr ON tr.trace_stream_id=a.trace_stream_id AND tr.worker_run_id=a.worker_run_id
 AND tr.agent_turn_id=a.agent_turn_id
WHERE t.task_id='{task}' AND a.artifact_type='report'"""))
        require([row["key"] for row in evidence] == keys, "delivery has unexpected report slots")
        for row in evidence:
            require(re.fullmatch(r"[a-zA-Z0-9_-]+", row["artifact"]), "unexpected report artifact identity")
        return evidence

    def report_content(self, artifact):
        return self.request(f"/api/v1/artifacts/{artifact}/content")

    def verify_report(self, task, revision, evidence, want, label, verdict):
        artifact = evidence["artifact"]
        payload = self.report_content(artifact)
        appendix = (b"\n\nNo files changed.\n\n## Verification Appendix\n"
                    b"- No commands or tests were observed in ACP updates.\n")
        require(payload == want + appendix,
                "production report body differs from frozen fixture")
        require("sha256:" + sha256(payload).hexdigest() == evidence["checksum"], "Artifact SHA-256 mismatch")
        receipt_raw = self.automatic_review(task, artifact)
        receipt = json.loads(receipt_raw)
        stored = self.persisted_result(task, revision, artifact)
        require(stored and receipt["review_result_sha256"] == stored["digest"] and
                receipt["artifact_id"] == artifact and receipt["worker_run_id"] == evidence["run"] and
                receipt["expected_task_revision"] == revision and receipt["verdict"] == verdict and
                receipt["artifact_sha256"] == sha256(payload).hexdigest() and
                receipt["review_run_id"] == stored["result"]["review_run_id"] and
                stored["result"]["profile"] == self.review_profile, "review receipt binding differs")
        job = self.sql(f"""SELECT status,attempt FROM argus_report_review_jobs
WHERE task_id='{task}' AND task_revision={revision} AND artifact_id='{artifact}'""")
        require(job == "recorded|1", "automatic review was not recorded once")
        (self.path / f"formal-report-{label}.md").write_bytes(payload)
        self.save(f"formal-report-{label}.json", evidence)
        (self.path / f"switchback-review-{label}.json").write_bytes(receipt_raw)
        (self.path / f"argus-result-{label}.json").write_bytes(stored["raw"])
        return payload, receipt_raw, receipt

    def verify_unchanged(self, task, frozen):
        for content, raw_receipt, receipt in frozen:
            artifact = receipt["artifact_id"]
            require(self.report_content(artifact) == content, "frozen report content changed")
            require(self.review_receipt(task, artifact) == raw_receipt, "original Argus receipt bytes changed")

    def verify_turn(self, evidence, version):
        def object_bytes(key, digest):
            data = (self.path / "data").resolve(strict=True)
            path = (data / key).resolve(strict=True)
            require(path.is_relative_to(data / "objects"), "Trace object escaped storage")
            raw = path.read_bytes()
            require(sha256(raw).hexdigest() == digest.removeprefix("sha256:"), "Trace digest mismatch")
            return raw
        trace = json.loads(object_bytes(evidence["trace_key"], evidence["trace_checksum"]))
        require(trace["agent_turn_id"] == evidence["turn"] and trace["worker_run_id"] == evidence["run"],
                "Trace identity differs from report")
        for segment in trace["segments"]:
            object_bytes(segment["uri"].removeprefix("object://"), segment["sha256"])
        turn = json.loads(self.sql(f"""
SELECT jsonb_build_object('session',t.agent_session_id,'status',t.status,
 'observation_count',(SELECT count(*) FROM runtime_control_messages m
  WHERE m.direction='event' AND m.effect_status='applied' AND m.envelope->>'message_type'='model.observation'
  AND m.envelope->>'agent_turn_id'=t.agent_turn_id AND m.envelope->>'worker_run_id'=t.worker_run_id))
FROM agent_turns t WHERE t.agent_turn_id='{evidence['turn']}' AND t.worker_run_id='{evidence['run']}'
"""))
        require(turn["status"] == "completed" and turn["observation_count"] == 1,
                "expected a completed report Turn with one applied model observation")
        self.save(f"turn-v{version}.json", turn)
        return turn

    def verify_worker(self, worker, version):
        self.quota(worker)
        require(docker("exec", worker, "sha256sum", "/opt/switchback/yhc").split()[0] == self.args.yhc_sha256,
                "actual Worker YHC digest does not match the approved artifact")
        inspected, = json.loads(docker("inspect", worker))
        require(inspected["Config"]["Labels"]["com.switchback.agent-profile"].startswith(PROFILE + "@1:"),
                "unexpected AgentProfile on the actual Worker")
        private, = [mount for mount in inspected["Mounts"] if mount["Destination"] == "/workspace/.yhc"]
        agent_state, = [mount for mount in inspected["Mounts"] if mount["Destination"] == "/var/lib/switchback/agent-state"]
        require(private["Source"] == agent_state["Source"], "YHC private state is outside the AgentState mount")
        routes = docker("exec", worker, "cat", "/proc/net/ipv6_route").splitlines()
        require(not any(line.split()[0:2] == ["0" * 32, "00"] and line.split()[-1] != "lo" for line in routes),
                "Worker has a default IPv6 route")
        processes = [line.split(None, 1) for line in docker("top", worker, "-eo", "pid,comm").splitlines()[1:]]
        yhc, = [int(pid) for pid, name in processes if name == "yhc"]
        state = self.worker_control_state(worker)
        state["yhc_pid"] = yhc
        self.save(f"worker-v{version}.json", state)
        return state

    def arm_settlement_fault(self):
        # Only the disposable PostgreSQL created by this fixture is reachable via self.sql.
        # A sequence survives the rollback and proves the exact statement was reached.
        self.sql("""
CREATE SEQUENCE fixture_refusals;
CREATE FUNCTION fixture_refuse_interrupt() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM nextval('fixture_refusals');
    RAISE EXCEPTION 'offline settlement interruption' USING ERRCODE='42501';
END $$;
CREATE TRIGGER fixture_interrupt BEFORE UPDATE ON worker_user_commands
    FOR EACH STATEMENT EXECUTE FUNCTION fixture_refuse_interrupt()""")

    def verify_resume(self, session):
        require(re.fullmatch(r"worker-session-[a-z0-9]+", session), "invalid recovery Session")
        spool = self.path / "data" / "sessions" / session / "trace-spool" / "acp.raw.jsonl"
        require(spool.resolve(strict=True) == spool, "unexpected ACP trace location")
        calls = []
        with spool.open() as trace:
            for line in trace:
                event = json.loads(line)
                if event.get("direction") != "client_to_agent" or event.get("type") != "acp.raw_frame":
                    continue
                frame = json.loads(event["frame"])
                method = frame.get("method")
                if method in ("session/new", "session/resume", "session/load", "session/prompt"):
                    calls.append((method, frame.get("params", {}).get("sessionId")))
        agent = self.sql("SELECT agent_session_id FROM worker_turn_settlements WHERE phase='completed'")
        require(agent and calls == [("session/new", None), ("session/prompt", agent), ("session/resume", agent)],
                "expected one original prompt and an exact ACP resume without prompt replay")
        return [method for method, _ in calls]

    def recover_worker(self, worker, task):
        def interrupted():
            self.require_browser_running()
            return self.sql("""SELECT is_called AND
                (SELECT phase='accepted' FROM worker_turn_settlements)
                FROM fixture_refusals""") == "t"

        wait(interrupted, "Worker did not reach the interrupted settlement", 60)
        require(self.workers() == [worker], "unexpected Worker before interruption")
        before = self.verify_worker(worker, 1)
        require(before["generation"] == 1 and before["channel_status"] == "connected",
                "expected the original connected Worker")
        self.require_consumed_permit()
        # Stop the Backend first, preserving the accepted terminal event and its owner.
        docker("kill", "--signal=KILL", self.backend)
        docker("kill", "--signal=KILL", worker)
        for name in (self.backend, worker):
            require(docker("inspect", "--format", "{{.State.ExitCode}}", name) == "137", "SIGKILL not observed")
        snapshot = self.sql("""SELECT t.status,t.revision,s.phase,c.status,q.reserved_count,
            (SELECT count(*) FROM artifact_refs WHERE artifact_type='report')
            FROM tasks t CROSS JOIN worker_turn_settlements s CROSS JOIN runtime_control_channels c
            CROSS JOIN worker_session_continuity_quotas q""")
        require(snapshot == "running|3|accepted|connected|1|0", "wrong interruption boundary: " + snapshot)
        permit = self.sql("SELECT permit_id FROM first_report_capacity_reservations")
        require(permit, "missing first-report reservation")
        require(self.sql("SELECT task_id FROM tasks") == task, "interrupted a different Task")
        print("checkpoint: Backend and Worker killed at accepted settlement", flush=True)
        self.sql("""DROP TRIGGER fixture_interrupt ON worker_user_commands;
                    DROP FUNCTION fixture_refuse_interrupt(); DROP SEQUENCE fixture_refusals""")
        docker("start", self.backend)

        def recovery():
            self.require_browser_running()
            self.service_ready(self.backend)
            row = self.sql("""SELECT jsonb_build_object('phase',phase,'attempts',attempt_count,
                'continuity',continuity_status,'fence',fence_status,'outcome',outcome,'reason',outcome_reason,
                'previous',failed_runtime_instance_id,'replacement',replacement_runtime_instance_id)
                FROM runtime_recovery_incidents""")
            if row:
                incident = json.loads(row)
                self.save("recovery.json", incident)
                require(incident["phase"] != "exhausted", "recovery exhausted: " + str(incident))
                if incident["phase"] == "recovered":
                    return incident

        incident = wait(recovery, "Runtime recovery did not complete", 100)
        replacement, = self.workers()
        resumed = self.verify_worker(replacement, "recovered")
        require(incident["attempts"] == 1 and incident["fence"] == "confirmed" and
                incident["continuity"] == "proven" and incident["previous"] == before["runtime"] and
                incident["replacement"] == resumed["runtime"], "missing single fenced replacement")
        require(replacement != worker and resumed["generation"] == 2 and resumed["epoch"] > before["epoch"]
                and resumed["session_id"] == before["session_id"] and resumed["heartbeat_at"]
                and resumed["channel_status"] == "connected" and resumed["status"] == "active"
                and resumed["current_runtime_run"] == before["current_runtime_run"],
                "replacement did not preserve the settled WorkerRun")
        require(not docker("ps", "-aq", "--no-trunc", "--filter", f"id={worker}") and
                not docker("volume", "ls", "-q", "--filter", f"label={harness['RUNTIME_ID']}={before['runtime']}",
                           "--filter", "label=com.switchback.managed=runtime-secret-volume"),
                "original Worker or its secret volume still exists")
        calls = self.verify_resume(before["session_id"])
        proof = self.sql("""SELECT t.status,t.revision,q.reserved_count,r.status,r.cleanup_confirmed,
            c.status,c.credential_digest<>n.credential_digest,(SELECT count(*) FROM worker_runs),
            (SELECT count(*) FROM agent_turns),(SELECT phase FROM worker_turn_settlements)
            FROM tasks t CROSS JOIN worker_session_continuity_quotas q
            CROSS JOIN runtime_instances r JOIN runtime_control_channels c USING(runtime_instance_id)
            CROSS JOIN runtime_control_channels n WHERE r.generation=1 AND n.runtime_instance_id<>r.runtime_instance_id""")
        require(proof == "delivered|4|1|lost|t|fenced|t|1|1|completed", "wrong replay outcome: " + proof)
        require(self.sql("SELECT permit_id FROM first_report_capacity_reservations") == permit,
                "Engine reservation changed during recovery")
        require([line for line in harness["container_log"](self.relay).splitlines()
                 if line.startswith("fixture-upstream-request")] == ["fixture-upstream-request v1 /responses"],
                "recovery repeated a model request")
        print("checkpoint: one recovered Worker, one settled Turn, one fake request", flush=True)
        return replacement, resumed, dict(incident, interruption=snapshot, replay=proof, generations=[1, 2], acp=calls)

    def browser_gate(self, stage, **fields):
        print("browser-gate " + json.dumps({"stage": stage, **fields}, separators=(",", ":")), flush=True)

    def require_browser_running(self):
        require(not (self.path / "control" / "browser-aborted").is_file(), "Browser acceptance was aborted")

    def wait_for_browser_task(self):
        def read():
            self.require_browser_running()
            index = self.task_projection("/api/v1/views/task_summary/index")
            if index and index["data"]["tasks"]:
                task, = index["data"]["tasks"]
                require(task["title"] == self.task_title, "unexpected Task in isolated browser run")
                return "/api/v1/views/task_summary/" + task["task_id"]
        return wait(read, "Browser did not submit the Task", 120)

    def check_loop(self, schema):
        require(not self.args.named_reports or int(schema) >= 30, "named reports require migration 000030")
        command = {"schema_version": "gateway.direct_task_input.v1", "idempotency_key": "offline-yhc-lets-quant",
                   "project_id": "project-local", "workspace_id": "workspace-local",
                   "workspace_revision_id": "workspace-revision-local-v1", "title": "lets-quant independent review with YHC",
                   "goal": "OFFLINE-LETS-QUANT-INITIAL-REPORT. Deliver the first frozen research report.",
                   "target": {"kind": "workspace", "ref": "workspace-revision-local-v1"},
                   "constraints": ["Offline fixture. Return report text only."],
                   "acceptance_criteria": ["Review the report against frozen experiment evidence."],
                   "agent_profile_id": PROFILE, "acceptance_mode": "manual", "user_visible_types": ["report"]}
        if self.args.recover_worker:
            self.arm_settlement_fault()
        if self.args.browser:
            self.browser_gate("listen", recover_worker=self.args.recover_worker, web_ip=self.web_ip, guest_evidence=str(self.path),
                              named_reports=self.args.named_reports, api_migration=self.args.api_migration, close_session=self.args.close_session)
            view = self.wait_for_browser_task()
        else:
            view = json.loads(self.request("/api/v1/tasks", command, expected=202))["view_ref"]
        require(re.fullmatch(r"/api/v1/views/task_summary/task-[a-z0-9]+", view), "unexpected Task reference")
        task = view.rsplit("/", 1)[1]
        backend_offset = docker("exec", self.backend, "date", "+%z")
        db_zone = self.sql("SHOW TimeZone")
        require(backend_offset == "+0800" and db_zone == "Asia/Shanghai", "UTC+8 fixture timezone mismatch")
        self.save("submitted-task.json", {"task_id": task, "view": view})
        worker, = wait(self.workers, "Backend did not create the authorized Worker", 40)
        wait(lambda: self.service_ready(worker) and f"worker runtime ready profile={PROFILE}" in harness["container_log"](worker),
             "YHC Worker did not become ready", 75)
        recovery = None
        if self.args.recover_worker:
            worker, before, recovery = self.recover_worker(worker, task)
        first = self.delivered(view)
        if not recovery:
            before = self.verify_worker(worker, 1)
        *siblings, v1 = self.current_reports(task, sorted(self.first_bodies))
        frozen1 = self.verify_report(task, first["revision"], v1, self.first_bodies[v1["key"]], "v1", "rework_required")
        body, _, receipt1 = frozen1
        turn1 = self.verify_turn(v1, 1)
        frozen = [frozen1]
        sibling_gate = {}
        if siblings:
            a1, = siblings
            require((a1["run"], a1["turn"]) == (v1["run"], v1["turn"]) and a1["artifact"] != v1["artifact"],
                    "A1 and B1 must be distinct reports from the same Turn")
            frozen_a1 = self.verify_report(task, first["revision"], a1, self.first_bodies["A"], "a1", "passed")
            require(not frozen_a1[2]["findings"], "A1 should pass without findings")
            frozen.append(frozen_a1)
            sibling_gate = {"sibling": {"task_id": task, "revision": first["revision"],
                                        "artifact_id": a1["artifact"], "run_id": a1["run"],
                                        "turn_id": a1["turn"], "checksum": a1["checksum"],
                                        "metric_table": fixture.expected_metric_table(self.first_bodies["A"])}}
        target = {"artifact_id": v1["artifact"], "source_worker_run_id": v1["run"],
                  "artifact_sha256": v1["checksum"].removeprefix("sha256:")}
        if v1["key"]:
            target["report_key"] = v1["key"]
        (self.path / "control" / "rework-target.json").write_text(json.dumps(target))
        summaries = [finding["summary"] for finding in receipt1["findings"]]
        if self.args.api_migration:
            require([finding["code"] for finding in receipt1["findings"]] == ["check-missing", "check-value-mismatch"],
                    "expected one omitted check and one mismatched value in the first migration report")
        else:
            require(len(summaries) == 3, "expected three independent findings on report one")
        (self.path / "control" / "review-findings.json").write_text(json.dumps(summaries) + "\n")
        print(f"checkpoint: first frozen report and {len(summaries)} Argus findings verified", flush=True)

        self.require_consumed_permit()
        permits = self.path / "permit"
        (permits / "current").rename(permits / "first")
        (permits / "current").mkdir(mode=0o700)

        rework = {"schema_version": "gateway.task_command.v1", "idempotency_key": "offline-yhc-one-rework",
                  "target_artifact_id": v1["artifact"],
                  "expected_task_revision": first["revision"], "message": "REWORK-RESEARCH-REPORT\n" + "\n".join(summaries)}
        if self.args.browser:
            self.browser_gate("first", task_id=task, worker_session_id=first["worker_session_id"],
                              revision=first["revision"], artifact_id=v1["artifact"],
                              run_id=v1["run"], turn_id=v1["turn"], checksum=v1["checksum"],
                              metric_table=fixture.expected_metric_table(self.first_bodies[v1["key"]]),
                              findings=[finding["code"] for finding in receipt1["findings"]], **sibling_gate)
        else:
            self.request(f"/api/v1/tasks/{task}/rework", rework, expected=202)
        second = self.delivered(view, first["revision"])
        v2, = self.current_reports(task, [v1["key"]])
        wanted = (self.fixture / "report-v2.md").read_bytes().strip()
        frozen2 = self.verify_report(task, second["revision"], v2, wanted, "v2", "passed")
        revised, _, receipt2 = frozen2
        turn2 = self.verify_turn(v2, 2)
        saved_target = json.loads(self.sql(f"""
SELECT content->'rework_target' FROM agent_turns
WHERE agent_turn_id='{v2["turn"]}' AND worker_run_id='{v2["run"]}'"""))
        require(saved_target == target, "persisted rework Turn points at a different frozen artifact")
        after = self.verify_worker(worker, 2)
        require(self.workers() == [worker], "another Worker was allocated")
        for key in ("container", "pid", "started_at", "restart_count", "session_id", "runtime", "generation", "epoch", "process_nonce", "yhc_pid"):
            require(before[key] == after[key], f"resident Worker identity changed: {key}")
        require(turn1["session"] == turn2["session"], "YHC ACP Session changed on Rework")
        require(v2["previous_run"] == v1["run"] and v2["run"] != v1["run"] and v2["trigger"] == "task_rework",
                "rework did not preserve WorkerRun lineage")
        require(v2["artifact"] != v1["artifact"] and revised != body and not receipt2["findings"], "revised report or review differs")
        self.verify_unchanged(task, frozen)

        refreshed = self.task_projection(view)
        require(refreshed["view_id"] == task and refreshed["data"]["status"] == "delivered" and
                refreshed["data"]["revision"] == second["revision"], "fresh Task view did not point at the reviewed delivery")
        self.save("task-reviewed.json", refreshed)
        if self.args.browser:
            self.browser_gate("second", task_id=task, worker_session_id=second["worker_session_id"],
                              revision=second["revision"], artifact_id=v2["artifact"],
                              run_id=v2["run"], turn_id=v2["turn"], checksum=v2["checksum"],
                              metric_table=fixture.expected_metric_table(wanted))
        else:
            self.request(f"/api/v1/tasks/{task}/accept", {
                "schema_version": "gateway.task_command.v1", "idempotency_key": "offline-yhc-accept",
                "expected_task_revision": second["revision"], "message": "Accept the revised report.",
            }, expected=202)

        def completed():
            if self.args.browser:
                self.require_browser_running()
            projection = self.task_projection(view)
            if projection and projection["view_id"] == task and projection["data"]["status"] == "completed":
                return projection

        after_accept = wait(completed, "fresh Task projection did not show completed")
        fresh = completed()
        require(after_accept["data"]["revision"] > second["revision"] and fresh and
                fresh["data"]["revision"] == after_accept["data"]["revision"],
                "Accept did not persist in the fresh projection")
        require(self.sql(f"SELECT status FROM tasks WHERE task_id='{task}'") == "completed",
                "Accept did not persist in PostgreSQL")
        self.verify_unchanged(task, [*frozen, frozen2])

        def compact(receipt):
            return {key: receipt[key] for key in ("artifact_id", "artifact_sha256", "worker_run_id",
                                                  "expected_task_revision", "review_run_id", "verdict")}

        history = [compact(receipt1), compact(receipt2)]
        self.save("task-completed.json", after_accept)
        self.require_consumed_permit()

        counts = self.sql("SELECT (SELECT count(*) FROM tasks),(SELECT count(*) FROM worker_runs),"
                          "(SELECT count(*) FROM runtime_instances),(SELECT count(*) FROM delivery_reviews),"
                          "(SELECT count(*) FROM argus_report_review_jobs WHERE status='recorded'),"
                          "(SELECT count(*) FROM artifact_refs WHERE artifact_type='report')")
        report_count = len(frozen) + 1
        require(counts == f"1|2|{2 if recovery else 1}|{report_count}|{report_count}|{report_count}",
                "unexpected Task, WorkerRun, Runtime, report or Argus job counts")
        named_proof = {}
        if self.args.named_reports:
            require(self.sql("SELECT artifact_ref->>'report_key',count(*) FROM artifact_refs "
                             "WHERE artifact_type='report' GROUP BY 1 ORDER BY 1") == "A|1\nB|2",
                    "expected exactly one A and two B versions")
            named_proof = {"a1_receipt": compact(frozen_a1[2]), "a1_immutable": True, "report_series_counts": {"A": 1, "B": 2}}
        log = harness["container_log"](self.relay).splitlines()
        require([line for line in log if line.startswith("fixture-upstream-request")] ==
                ["fixture-upstream-request v1 /responses", "fixture-upstream-request v2 /responses"] and
                not any(line.startswith("fixture-refusal") for line in log) and
                all((self.path / "permit" / f"v{version}" / "permit.used").is_file() for version in (1, 2)),
                "expected exactly one fake Responses request per delivery and no other requests")

        close_proof = {}
        if self.args.close_session:
            session = first["worker_session_id"]
            require(re.fullmatch(r"worker-session-[a-z0-9]+", session), "unexpected Session identity")
            state_sql = f"""SELECT s.status,s.session_revision,q.reserved_count,r.status,r.cleanup_confirmed
                FROM worker_sessions s JOIN worker_session_continuity_quotas q USING(tenant_id,user_id)
                JOIN runtime_instances r USING(worker_session_id) WHERE s.worker_session_id='{session}' AND r.generation=s.runtime_generation"""
            effects_sql = f"""SELECT jsonb_build_object(
                'quota_revision',q.revision,
                'receipts',(SELECT count(*) FROM idempotency_results
                    WHERE operation='close_worker_session' AND resource_id=s.worker_session_id),
                'close_events',(SELECT count(*) FROM outbox_events
                    WHERE aggregate_id=s.worker_session_id AND event_type='WorkerSessionClosed.v1'),
                'release_events',(SELECT count(*) FROM outbox_events
                    WHERE aggregate_id=s.worker_session_id AND event_type='WorkerSessionRuntimeReleased.v1'))
                FROM worker_sessions s JOIN worker_session_continuity_quotas q USING(tenant_id,user_id)
                WHERE s.worker_session_id='{session}'"""
            before = self.sql(state_sql).split("|")
            require(before[0] in ("interactive","idle") and before[2:] == ["1","active","f"], "new session is not occupying one slot")
            before_effects = json.loads(self.sql(effects_sql))
            require(all(before_effects[key] == 0 for key in ("receipts", "close_events", "release_events")),
                    "unclosed Session already has close effects")
            self.browser_gate("close-ready", session=session, revision=int(before[1]))
            def released():
                self.require_browser_running()
                state = self.sql(state_sql).split("|")
                return state if state[0]=="closed" and state[2:]==["0","terminated","t"] else None
            after = wait(released, "web close did not release the slot and clean up the Runtime")
            require(not self.workers(), "closed Worker container still present")
            records = self.sql(f"""SELECT idempotency_key,response_body::text FROM idempotency_results
                WHERE operation='close_worker_session' AND resource_id='{session}'""").split("|",1)
            require(len(records)==2 and records[0].startswith("web-"), "missing browser close receipt")
            effects = json.loads(self.sql(effects_sql))
            require(effects == {"quota_revision": before_effects["quota_revision"] + 1,
                                "receipts": 1, "close_events": 1, "release_events": 1},
                    "first close must apply exactly one quota release and one set of effects")
            close_proof = {"session":session,"before":before,"after":after,"key":records[0],"receipt":json.loads(records[1])}
            self.browser_gate("closed", **close_proof)

            def browser_retried_close():
                self.require_browser_running()
                return (self.path / "control" / "browser-close-retried").is_file()

            wait(browser_retried_close, "browser did not retry the committed close after losing its response")
            after_retry = self.sql(state_sql).split("|")
            retry_effects = json.loads(self.sql(effects_sql))
            require(after_retry == after and retry_effects == effects and not self.workers(),
                    "replaying the same close changed a settled Session, quota or event count")
            close_proof.update(after_retry=after_retry, before_effects=before_effects, effects=effects, retry_effects=retry_effects)
            self.verify_unchanged(task, [*frozen, frozen2])
            self.browser_gate("close-retried", **close_proof)
        if self.args.browser:
            def browser_completed():
                self.require_browser_running()
                return (self.path / "control" / "browser-completed").is_file()
            wait(browser_completed, "Browser did not verify completed after refresh")
        return {"schema": schema, "task_id": task, "task_state": "completed", "accepted_revision": after_accept["data"]["revision"],
                "argus_binary_sha256": self.args.argus_sha256, "argus_profile": self.review_profile, "session_close": close_proof,
                "duplicate_relay_status": 409, "agent_profile": PROFILE,
                "yhc_binary_sha256": self.args.yhc_sha256, "same_resident_worker": not recovery,
                "same_yhc_process": not recovery, "recovery": recovery,
                "same_acp_session": True, "first_delivery_revision": first["revision"], "second_delivery_revision": second["revision"],
                "first_verdict": receipt1["verdict"], "first_findings": len(summaries),
                "second_verdict": receipt2["verdict"], "second_findings": len(receipt2["findings"]),
                "persisted_rework_target": saved_target, "historical_receipts": history,
                "backend_offset": backend_offset, "database_timezone": db_zone,
                "artifact_v1": v1["checksum"], "artifact_v2": v2["checksum"], "v1_immutable_after_rework": True,
                "trace_v1": v1["trace_checksum"], "trace_v2": v2["trace_checksum"],
                "model_observations": [turn1["observation_count"], turn2["observation_count"]],
                "fake_model_requests": 2, "real_model_requests": 0, "argus_review_jobs": report_count,
                "worker_xfs_limit_gib": 10, **named_proof}


def main():
    parser = ArgumentParser()
    for option in ("engine-id", "worker-image", "backend-image", "postgres-image", "web-image"):
        parser.add_argument("--" + option, required=True)
    parser.add_argument("--output-parent", type=Path, required=True)
    parser.add_argument("--argus-binary", type=Path, required=True)
    parser.add_argument("--recover-worker", action="store_true", help="kill Backend and Worker at accepted settlement")
    parser.add_argument("--browser", action="store_true", help="require all Task writes from the companion browser")
    parser.add_argument("--named-reports", action="store_true", help="browser acceptance for A1 and B1, reworking only B")
    parser.add_argument("--market-fixture", type=Path, help="frozen market-profile input and two reports")
    parser.add_argument("--api-migration", action="store_true", help="browser acceptance with synthetic API migration checks")
    for name in ("argus", "yhc"):
        parser.add_argument(f"--{name}-sha256", required=True)
    parser.add_argument("--close-session", action="store_true", help="close the accepted session from its workbench")
    args = parser.parse_args()
    recovery_fixture = args.api_migration or (args.named_reports and not args.market_fixture)
    if args.recover_worker and not (recovery_fixture and args.close_session):
        parser.error("--recover-worker requires --close-session with --api-migration or synthetic --named-reports")
    if args.close_session and not args.browser:
        parser.error("--close-session requires --browser")
    if args.named_reports and not args.browser:
        parser.error("--named-reports requires --browser")
    if args.api_migration and (not args.browser or args.named_reports or args.market_fixture):
        parser.error("--api-migration requires --browser and its own single-report fixture")
    require(sys.platform == "linux" and os.geteuid() == 0, "requires dedicated Linux host")
    for digest in (args.argus_sha256, args.yhc_sha256):
        require(re.fullmatch(r"[0-9a-f]{64}", digest), "provide lowercase SHA-256 without a prefix")
    os.umask(0o077)
    with harness["engine_lock"]():
        runner = YHCReviewAcceptance(args)
        try:
            runner.preflight()
            result = runner.check_loop(runner.setup())
        except BaseException:
            print("acceptance aborted by runner", flush=True)
            raise
        finally:
            runner.cleanup()
        runner.save("summary.json", result)
        mode = "recovered YHC" if args.recover_worker else "resident YHC"
        print(f"PASS: one completed Task, {mode}, Argus findings {result['first_findings']} -> 0, "
              "duplicate 409, fake=2 real=0", flush=True)


if __name__ == "__main__":
    def terminate(*_):
        raise KeyboardInterrupt

    signal.signal(signal.SIGTERM, terminate)
    try:
        main()
    except KeyboardInterrupt:
        sys.exit(130)
    except (RuntimeError, OSError, ValueError, subprocess.SubprocessError) as error:
        sys.exit(str(error))
