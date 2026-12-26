"""Bounded bridge for a dedicated one-task subscription acceptance stack.

The Docker executable, engine, stack, account and expected source are operator inputs.
Do not expose this module through an HTTP endpoint or install it in the Worker.
"""
import base64
import hashlib
import json
import re
import subprocess

if __package__:
    from .policy import Delivery, require
else:
    from policy import Delivery, require


# Run in the tool container as its normal, unprivileged UID. No shell interpolation.
MAIL = r'''
import base64,json,os,re,stat,sys
from pathlib import Path
mail = Path("/tmp/sb-check")
req = mail / "request"
if not req.is_file() or req.is_symlink() or req.stat().st_size > 48:
    sys.exit()
job, mode = req.read_text().split()
if not re.fullmatch("[0-9a-f]{32}",job) or mode not in ("build","test"):
    sys.exit(1)
if (mail/job).exists():
    sys.exit()
if sys.argv[1]=="reply":
    if job!=sys.argv[2]:sys.exit(1)
    with (mail/(job+".tmp")).open("xb") as out:out.write(sys.stdin.buffer.read(32768))
    (mail/(job+".tmp")).replace(mail/job)
    print("sent")
else:
    root = Path("/workspace")
    files = {}
    executables = []
    size = 0
    for folder,dirs,items in os.walk(root,followlinks=False):
        parent = Path(folder)
        if parent == root and ".git" in dirs:dirs.remove(".git")
        if any((parent/d).is_symlink() for d in dirs):sys.exit(1)
        for name in items:
            p = parent/name
            meta = p.lstat()
            size += meta.st_size
            if (not stat.S_ISREG(meta.st_mode) or meta.st_nlink!=1 or
                len(files)>=2048 or size>16000000):sys.exit(1)
            name = p.relative_to(root).as_posix()
            if meta.st_mode & 0o111:executables.append(name)
            files[name]=base64.b64encode(p.read_bytes()).decode()
    print(json.dumps(dict(job=job,mode=mode,files=files,executables=executables)))
'''


def command(worker, args, data=b""):
    ret = subprocess.run(["docker", "--host", "unix:///var/run/docker.sock", "exec", "-i", "--user", "10002:10002", "-w", "/tmp", worker,
                          "/usr/local/bin/python3", "-IB", "-c", MAIL, *args],
                         timeout=30, input=data, capture_output=True, check=True)
    require(len(ret.stdout) < 24000000, "oversize response")
    return ret.stdout.strip()


def exchange(stack, task, request, profile, worker_image):
    rows = stack.sql("select task_id,status,revision,current_worker_run_id,worker_session_id,"
                     "workspace_revision_id,acceptance_mode from tasks").splitlines()
    require(len(rows) == 1, "dedicated stack required")
    tid, state, rev, run, session, version, mode = rows[0].split("|")
    manifest = stack.manifest
    require(tid == task["task"] and mode == "manual" and version == "git-" + manifest["commit"],
            "task binding mismatch")
    info = dict(task=tid, state=state, revision=int(rev), run=run, session=session)
    target = stack.sql("""select result->'rework_target' from task_transitions
        where result->'rework_target'->>'artifact_id' is not null
        order by result_revision desc limit 1""")
    if target:
        info["rework_target"] = json.loads(target)
    if state not in ("running", "delivered"):
        return info
    workers = stack.workers()
    if not workers and state == "running":
        return info
    require(len(workers) == 1, "unexpected number of Workers")
    worker = workers[0]
    obj, = json.loads(subprocess.check_output(["docker", "--host", "unix:///var/run/docker.sock", "inspect", worker]))
    require(obj["State"]["Running"] and obj["Image"] == worker_image and
            set(obj["NetworkSettings"]["Networks"]) == {stack.network} and
            not obj["HostConfig"]["Privileged"] and not obj["HostConfig"]["PortBindings"] and
            all("docker.sock" not in m["Source"] and "codex-account" not in m["Source"]
                for m in obj["Mounts"]), "unexpected Worker identity")
    info["worker"] = obj["Id"]
    if state == "running":
        if request:
            require(request["run"] == run and request["session"] == session
                    and request["worker"] == obj["Id"], "stale reply")
            reply = json.dumps(request["result"]).encode()
            require(len(reply) < 32000, "reply too large")
            info["sent"] = command(worker, ["reply", request["job"]], reply) == b"sent"
        else:
            raw = command(worker, ["poll"])
            if raw:
                info["preview"] = json.loads(raw)
        return info
    view = stack.task_projection(task["view"])["data"]
    require(view["status"] == state and view["revision"] == int(rev), "projection behind")
    raw = stack.sql("""select a.artifact_id,a.object_checksum,a.worker_run_id,a.agent_turn_id,
       a.worker_session_id,w.agent_profile_id,a.size_bytes,a.artifact_type
       from artifact_refs a join tasks t on t.task_id=a.task_id and t.current_worker_run_id=a.worker_run_id
       join worker_runs w on w.worker_run_id=a.worker_run_id where a.artifact_type='patch'""")
    aid, digest, origin, turn, sid, agent, size, _ = raw.split("|")
    require((origin, sid, agent) == (run, session, profile) and turn and int(size) <= 8*1024*1024,
            "artifact binding mismatch")
    require(re.fullmatch(r"artifact-patch-[0-9a-f]+", aid), "invalid artifact")
    patch = stack.request("/api/v1/artifacts/" + aid + "/content")
    require(len(patch) == int(size) and "sha256:" + hashlib.sha256(patch).hexdigest() == digest,
            "artifact checksum mismatch")
    meta = Delivery(tid, int(rev), run, sid, aid, digest[7:], manifest["commit"], manifest["source_sha256"])
    info.update(delivery=vars(meta), turn=turn, patch=base64.b64encode(patch).decode())
    if request:
        require(request.get("delivery") == vars(meta), "stale review")
        payload = request["command"]
        require(payload["expected_task_revision"] == int(rev) and payload["target_artifact_id"] == aid,
                "target mismatch")
        stack.request("/api/v1/tasks/" + tid + "/rework", payload, expected=202)
        return {"sent": True, "task": tid, "run": origin, "revision": int(rev)}
    return info
