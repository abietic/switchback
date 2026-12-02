"""Exercise a pinned repository through a real Codex Worker and a deterministic upstream."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import runpy
import shlex
import signal
import tempfile

ROOT = Path(__file__).resolve().parents[3]
harness = runpy.run_path(str(ROOT / "scripts/run-first-report-stub-acceptance"))
require, wait_for, docker = (harness[k] for k in ("require", "wait_for", "docker"))
CASES = {
    "switchback": ("internal/taskorchestration/domain", "domain", """
r, err := DecideStageResult(StageResult{CurrentStatus: TaskRunning, AcceptanceMode: AcceptanceManual,
    Artifacts: []ArtifactKind{ArtifactPatch}, DeterministicEvidence: true})
if err != nil || r.TargetStatus != TaskDelivered { t.Fatalf("manual patch: %v %v", r, err) }
""", "go1.26.4"),
    "yhc": ("internal/identity", "identity", """
if ProjectDirName != "." + CommandName { t.Fatalf("workspace config name %q", ProjectDirName) }
""", "go1.27.0"),
}


class RepositoryCoding(harness["Acceptance"]):
    def preflight(self):
        super().preflight()
        version = docker("run", "--pull=never", "--rm", "--network", "none", "--read-only",
                         "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
                         "--entrypoint", "/opt/switchback/node_modules/.bin/codex-acp",
                         self.worker_image, "--version")
        require(version == "@agentclientprotocol/codex-acp 1.1.2", "expected the pinned Codex ACP executable")

    def setup(self):
        self.workspace_source = self.args.snapshot.resolve(strict=True)
        self.manifest = json.loads((self.workspace_source / "manifest.json").read_bytes())
        require(self.manifest["schema"] == "switchback.repository-snapshot.v1", "expected a prepared snapshot")
        self.stub_program = Path(__file__).with_name("stub_upstream.py")
        self.extra_backend_env = {"SWITCHBACK_REPOSITORY_SNAPSHOT": "/opt/fixture"}
        return super().setup()

    def verify(self, schema):
        pkg, package_name, check, version = CASES[self.args.target]
        filename = f"{pkg}/switchback_delivery_test.go"
        require(not (self.workspace_source / "source" / filename).exists(), "fixture test already exists")
        source = f'package {package_name}\nimport "testing"\nfunc TestSwitchbackRepositoryDelivery(t *testing.T) {{\n{check}}}\n'
        test = f"go test -count=1 -run '^TestSwitchbackRepositoryDelivery$' ./{pkg}"
        command = (f"set -eu; cd /workspace; export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=local GOPROXY=off; "
                   f"export GOCACHE=$HOME/go-build; test \"$(go env GOVERSION)\" = {version}; "
                   f"printf %s {shlex.quote(source)} > {shlex.quote(filename)}; {test}; echo SB_REPOSITORY_TEST_PASSED")
        (self.path / "control/test-command").write_text(command)
        rev = "git-" + self.manifest["commit"]
        req = {"schema_version": "gateway.direct_task_input.v1", "idempotency_key": "coding-fixture",
               "project_id": "project-local", "workspace_id": "workspace-local", "workspace_revision_id": rev,
               "target": {"kind": "workspace", "ref": rev}, "title": "Repository coding fixture",
               "goal": f"Add the scoped regression test for {pkg} and run it with the Go toolchain.",
               "constraints": ["Only edit the scoped test."], "acceptance_criteria": ["Return a verified patch."],
               "agent_profile_id": harness["PROFILE"], "acceptance_mode": "manual", "user_visible_types": ["report", "patch"]}
        view = json.loads(self.request("/api/v1/tasks", req, expected=202))["view_ref"]
        require(re.fullmatch(r"/api/v1/views/task_summary/task-[a-z0-9]+", view), "invalid task link")
        task = view.split("/")[-1]
        def delivered():
            projection = self.task_projection(view)
            if projection:
                status = projection["data"]["status"]
                require(status not in ("waiting_user", "failed", "cancelled"), f"coding Task stopped: {status}")
                if status == "delivered":
                    return projection
        before = wait_for(delivered, "coding Task did not deliver", 240)
        worker, = self.workers()
        self.quota(worker)
        relay_log = docker("logs", self.relay)
        require(relay_log.count("fixture-response-tool_calls") == 1 and relay_log.count("fixture-response-stop") == 1,
                "expected one real tool invocation and its successful result at the deterministic upstream")
        row = self.sql(f"""SELECT a.artifact_id,a.object_checksum,a.worker_run_id,a.agent_turn_id
            FROM artifact_refs a JOIN tasks t ON t.task_id=a.task_id AND t.current_worker_run_id=a.worker_run_id
            WHERE a.task_id='{task}' AND a.artifact_type='patch'""")
        artifact, checksum, run, turn = row.split("|")
        require(re.fullmatch(r"artifact-patch-[a-z0-9]+",artifact), "invalid patch identity")
        patch = self.request(f"/api/v1/artifacts/{artifact}/content")
        require(patch and "sha256:"+hashlib.sha256(patch).hexdigest()==checksum, "frozen patch checksum mismatch")
        (self.path / "delivery.patch").write_bytes(patch)
        (self.path / "delivery.patch").chmod(0o444)
        # Independent replay in a fresh container, without model credentials or external networking.
        script = (f"set -eu; cp -R /base/. /tmp/replay; cd /tmp/replay; git apply --check /delivery.patch; "
                  f"git apply /delivery.patch; test \"$(go env GOVERSION)\" = {version}; {test}")
        log = docker("run","--rm","--network","none","--read-only","--cap-drop","ALL","--security-opt","no-new-privileges",
                     "--user","10002:10002","--tmpfs","/tmp:rw,exec,mode=1777,size=1g","-e","HOME=/tmp","-e","GOCACHE=/tmp/cache",
                     "-e","GOPROXY=off","-e","GOTOOLCHAIN=local",*harness["bind"](self.workspace_source/"source","/base"),
                     *harness["bind"](self.path/"delivery.patch","/delivery.patch"),"--entrypoint","/bin/sh",self.worker_image,
                     "-c",script,timeout=180)
        require("ok" in log, "independent package test missing")
        self.request(f"/api/v1/tasks/{task}/accept", {"schema_version":"gateway.task_command.v1",
                     "idempotency_key":"accept-repository-fixture","expected_task_revision":before["data"]["revision"],
                     "message":"Verified frozen patch in a fresh isolated container."}, expected=202)
        wait_for(lambda: self.task_projection(view)["data"]["status"]=="completed", "accept did not persist")
        return {"task":task,"worker_run":run,"agent_turn":turn,"artifact":artifact,"patch_sha256":checksum,"base":rev,
                "schema":schema,"worker_image":self.worker_image,"go":version,"test":test,"replay":log,"state":"completed",
                "model_source":"deterministic tool-calling fixture","real_model_calls":0}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--target", choices=CASES, required=True)
    parser.add_argument("--snapshot", type=Path, required=True)
    parser.add_argument("--output-parent", type=Path, default=Path(tempfile.gettempdir()))
    for key in ("engine-id", "backend-image", "web-image", "worker-image", "postgres-image"):
        parser.add_argument("--"+key, required=True)
    args = parser.parse_args()
    require(os.geteuid()==0, "run on the isolated Linux Engine host")
    os.umask(0o077)
    with harness["engine_lock"]():
        run = RepositoryCoding(args)
        try:
            run.preflight()
            result = run.verify(run.setup())
        finally:
            run.cleanup()
        run.save("summary.json",result)
        print(json.dumps(result))


if __name__ == "__main__":
    def stop(*_):
        raise KeyboardInterrupt
    signal.signal(signal.SIGTERM, stop)
    main()
