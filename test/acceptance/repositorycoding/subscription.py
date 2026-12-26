"""Create an actual personal-subscription Task and accept only a reviewed, independently replayed Artifact."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import runpy
import signal

ROOT = Path(__file__).resolve().parents[3]
h = runpy.run_path(str(ROOT / "scripts/run-first-report-stub-acceptance"))
docker, bind, require, wait_for = [h[k] for k in ("docker", "bind", "require", "wait_for")]
PROFILE = "codex-native-subscription-v1"
CASES = {
    "switchback": {
        "files": {"scripts/repository_workspace.py", "test/acceptance/repositorycoding/test_repository_workspace.py"},
        "test": "python3 -B -m unittest discover -s test/acceptance/repositorycoding -p test_repository_workspace.py -v",
        "goal": "Fix repository_workspace.py replay so --sha256 accepts the canonical sha256:<64 lowercase hex> returned by the Switchback Artifact API, and still accepts the old bare lowercase hex digest. Reject malformed prefixes and mismatches. Use the real prepare and replay CLI in regression tests in test/acceptance/repositorycoding/test_repository_workspace.py. Run the new tests. Only change these two files. Finish with a short report of the change and actual test command.",
    },
    "yhc": {
        "files": {"internal/buildinfo/buildinfo.go", "internal/buildinfo/buildinfo_test.go"},
        "test": "go test -count=1 ./internal/buildinfo",
        "goal": "Fix internal/buildinfo.current so the version of a key dependency reflects debug.Module.Replace when the build uses a replacement. Keep the requested module path, use the replacement version if present, and use the literal (local replacement) for a local replacement without a version. Never include the local replacement filesystem path. Add tests for versioned and local replacements and preserve ordinary dependency output. Run the package tests. Only change internal/buildinfo/buildinfo.go and its existing buildinfo_test.go. Finish with your test command and outcome.",
    },
}


class Run(h["Acceptance"]):
    subscription = True
    external_network = True
    run_prefix = "switchback-repository-subscription-"

    def setup(self):
        self.workspace_source = self.args.snapshot.resolve(strict=True)
        self.manifest = json.loads((self.workspace_source / "manifest.json").read_bytes())
        require(self.manifest["schema"] == "switchback.repository-snapshot.v1", "invalid source snapshot")
        self.extra_backend_env.update({"SWITCHBACK_CODEX_SUBSCRIPTION_ENABLED":"1", "SWITCHBACK_REPOSITORY_SNAPSHOT":"/opt/fixture"})
        return super().setup()

    def cleanup(self):
        # Remove the scoped holder before its Worker's network namespace and control volume.
        if self.network_created:
            for worker in self.workers():
                c, = json.loads(docker("inspect", worker))
                rid = c["Config"]["Labels"][h["RUNTIME_ID"]]
                holders = docker("ps", "-aq", "--filter", "label=com.switchback.managed=native-account-holder",
                                 "--filter", f"label={h['RUNTIME_ID']}={rid}").splitlines()
                for cid in holders:
                    held, = json.loads(docker("inspect", cid))
                    require(held["HostConfig"]["NetworkMode"] == "container:" + worker, "holder ownership mismatch")
                    docker("rm", "-f", cid)
        super().cleanup()

    def create_task(self, key, goal):
        opts = json.loads(self.request("/api/v1/tasks/create-options"))
        rev = "git-" + self.manifest["commit"]
        require(opts["workspace_revision_id"] == rev and [p["id"] for p in opts["agent_profiles"]] == [PROFILE],
                "subscription profile not exclusively admitted")
        req = {"schema_version":"gateway.direct_task_input.v1","idempotency_key":"native-"+key,
               "project_id":opts["project_id"],"workspace_id":opts["workspace_id"],"workspace_revision_id":rev,
               "target":{"kind":"workspace","ref":rev},"title":"Repository coding · "+key,
               "goal":goal,"constraints":["Keep the change scoped. Use local dependencies."],
               "acceptance_criteria":["Deliver a nonempty patch with passing regression tests."],"agent_profile_id":PROFILE,
               "acceptance_mode":"manual","user_visible_types":["report","patch"]}
        view = json.loads(self.request("/api/v1/tasks",req,expected=202))["view_ref"]
        require(re.fullmatch(r"/api/v1/views/task_summary/task-[a-z0-9]+",view),"unexpected task view")
        task = view.split("/")[-1]
        print(f"Task {task} created", flush=True)
        return task, view

    def review_exchange(self, task, view, request):
        # The operator owns this single-task stack. Do not expose this to the Worker.
        from review_gate.bridge import exchange

        require(view == "/api/v1/views/task_summary/" + task, "unexpected review target")
        return exchange(self, dict(task=task, view=view), request, PROFILE, self.worker_image)

    def verify(self, schema, *, case=None, key=None, output=None, objects=None):
        case = case or CASES[self.args.target]
        key = key or self.args.target
        output = output or self.path
        task, view = self.create_task(key, case["goal"])
        rev = "git-" + self.manifest["commit"]
        def delivered():
            snap = self.task_projection(view)
            if snap:
                state=snap["data"]["status"]
                require(state not in ("waiting_user","failed","cancelled"), "native task ended in "+state)
                if state=="delivered":
                    return snap["data"]
        current=wait_for(delivered,"native Task delivery timed out",1200)
        worker,=self.workers()
        self.quota(worker)
        row=self.sql(f"""SELECT a.artifact_id,a.object_checksum,a.worker_run_id,a.agent_turn_id FROM artifact_refs a
                JOIN tasks t ON t.task_id=a.task_id AND t.current_worker_run_id=a.worker_run_id
                WHERE a.task_id='{task}' AND a.artifact_type='patch'""")
        artifact,checksum,run,turn=row.split("|")
        require(re.fullmatch(r"artifact-patch-[a-z0-9]+",artifact),"invalid patch identity")
        patch=self.request(f"/api/v1/artifacts/{artifact}/content")
        require(patch and checksum=="sha256:"+hashlib.sha256(patch).hexdigest(),"invalid frozen patch checksum")
        patch_file = output/"delivery.patch"
        if patch_file.exists():
            require(patch_file.read_bytes() == patch, "downloaded artifact changed")
        else:
            patch_file.write_bytes(patch)
            patch_file.chmod(0o444)
        stats = h["command"]("git", "-C", str(output), "apply", "--numstat", "-z", str(patch_file)).stdout
        paths = [entry.split("\t", 2)[-1] for entry in stats.split("\0") if entry]
        require(set(paths) == case["files"] and len(paths) == len(set(paths)), "frozen patch outside requested files")
        test=case["test"]
        mounts=bind(self.workspace_source/"source","/base")+bind(patch_file,"/delivery.patch")
        env=["-e","HOME=/tmp","-e","GOCACHE=/tmp/cache","-e","GOTOOLCHAIN=local","-e","GOPROXY=off","-e","PYTHONDONTWRITEBYTECODE=1"]
        script="exec 2>&1; set -eu; cp -R /base/. /tmp/replay; cd /tmp/replay; git apply --check /delivery.patch; git apply /delivery.patch; "+test
        if objects is not None:
            mounts = bind(objects, "/objects") + bind(patch_file, "/delivery.patch")
            env += ["-e", "CANDIDATE_COMMIT="+self.manifest["commit"], "-e", "ARTIFACT_SHA256="+checksum]
            script = ('exec 2>&1; set -eu; python3 -B /opt/switchback/repository_workspace.py replay '
                      '--repo /objects --commit "$CANDIDATE_COMMIT" --patch /delivery.patch '
                      '--sha256 "$ARTIFACT_SHA256" --output /tmp/replay; cd /tmp/replay/source; ' + test)
        if self.args.target=="yhc":
            mounts+=bind(self.args.module_proxy.resolve(strict=True),"/modules")
            env+=["-e","GOPROXY=file:///modules"]
            script+="; go build -mod=readonly -o /tmp/yhc ./cmd/yhc; /tmp/yhc version; sha256sum /tmp/yhc"
        replay=docker("run","--rm","--network","none","--read-only","--cap-drop","ALL","--security-opt","no-new-privileges",
                      "--user","10002:10002","--tmpfs","/tmp:rw,exec,mode=1777,size=3g",*mounts,*env,
                      "--entrypoint","/bin/sh",self.worker_image,"-c",script,timeout=900)
        session = self.sql(f"SELECT worker_session_id FROM worker_runs WHERE worker_run_id='{run}'")
        require(re.fullmatch(r"worker-session-[a-z0-9]+", session), "unexpected WorkerSession identity")
        trace_files=[p for p in (self.path/"data").rglob("acp.raw.jsonl") if session in p.parts]
        require(len(trace_files)==1,"expected one session trace")
        events=[json.loads(line) for line in trace_files[0].read_bytes().splitlines()]
        frames=[json.loads(e["frame"]) for e in events if e["type"]=="codex.native_projection"]
        starts=[f for f in frames if f["method"]=="turn/start" and f["params"]["_meta"]["switchback"]["agent_turn_id"]==turn]
        require(len(starts)==1,"missing exact native dispatch")
        native=[f["params"]["native"] for f in frames if f["params"].get("agentTurnId")==turn]
        tools=[e for e in native if e["kind"]=="tool"]
        require(any(e.get("exitCode")==0 and e["tool"]=="commandExecution" and
                    ("unittest" if self.args.target=="switchback" else "go test") in e.get("command","")
                    for e in tools),"native Worker did not execute the regression test")
        require(any(e["kind"]=="terminal" and e["status"]=="completed" for e in native),"missing native completion")
        result={"task":task,"worker_session":session,"worker_run":run,"agent_turn":turn,"artifact":artifact,"patch_sha256":checksum,"base":rev,
                "worker_image":self.worker_image,"backend_image":self.backend_image,"test":test,"replay":replay,
                "profile":PROFILE,"model":starts[0]["params"]["model"],"native_turn":native[-1]["turn"],
                "tool_calls":len(tools),"usage":[e.get("tokens",{}) for e in native if e["kind"]=="usage"],
                "schema":schema,"state":"delivered"}
        (output/"review.json").write_text(json.dumps(result, indent=2)+"\n")
        print(f"Review ready: {output} {checksum}",flush=True)
        def reviewed():
            path=output/"reviewed.sha256"
            return path.is_file() and path.read_text().strip()==checksum
        wait_for(reviewed,"awaiting operator review of exact patch",1200)
        require(self.task_projection(view)["data"]["revision"]==current["revision"],"task changed during review")
        self.request(f"/api/v1/tasks/{task}/accept",{"schema_version":"gateway.task_command.v1",
                     "idempotency_key":"native-accept-"+task,"expected_task_revision":current["revision"],
                     "message":"Reviewed the frozen patch and verified in a clean container."},expected=202)
        wait_for(lambda:self.task_projection(view)["data"]["status"]=="completed","accept was not committed")
        result["state"]="completed"
        return result


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--target",required=True,choices=CASES)
    for key in ("snapshot","output-parent","module-proxy"):
        parser.add_argument("--"+key,type=Path,required=key!="module-proxy")
    for key in ("engine-id","backend-image","web-image","worker-image","postgres-image"):
        parser.add_argument("--"+key,required=True)
    args=parser.parse_args()
    require(os.geteuid()==0 and (args.target!="yhc" or args.module_proxy),"dedicated Engine and appropriate module cache required")
    os.umask(0o077)
    with h["engine_lock"]():
        run=Run(args)
        try:
            run.preflight()
            result=run.verify(run.setup())
            run.save("summary.json",result)
        finally:
            run.cleanup()
        print(json.dumps(result),flush=True)


if __name__=="__main__":
    def stop(*_):
        raise KeyboardInterrupt
    signal.signal(signal.SIGTERM,stop)
    main()
