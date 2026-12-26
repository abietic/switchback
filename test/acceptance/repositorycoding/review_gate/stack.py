"""Transport for an operator-owned, single-Task subscription acceptance stack."""
from contextlib import nullcontext
import json
import os
from pathlib import Path
import re
import sys

from subscription import Run, docker, h
from review_gate.policy import require


def bind_stack(run, task, destination):
    """Write an operator-only binding while the creator still owns this stack."""
    require(re.fullmatch(r"task-[a-z0-9]+", task), "invalid task")
    data = dict(schema="switchback.review-stack.v1", task=task, engine=run.args.engine_id,
                network=run.network, manifest=run.manifest, worker_image=run.worker_image,
                services={role: run.services[getattr(run, role)]
                          for role in ("postgres", "backend", "web")})
    with os.fdopen(os.open(destination, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "w") as out:
        json.dump(data, out)


class BoundStack(Run):
    """Restrict the transport to the original container IDs, Engine and repository."""

    def __init__(self, binding):
        require(binding["schema"] == "switchback.review-stack.v1" and
                docker("info", "--format", "{{.ID}}") == binding["engine"], "wrong engine")
        self.network = binding["network"]
        self.manifest = binding["manifest"]
        self.worker_image = binding["worker_image"]
        require(re.fullmatch(r"[a-zA-Z0-9_-]+", self.network)
                and re.fullmatch(r"sha256:[0-9a-f]{64}", self.worker_image), "invalid binding")
        for role in ("postgres", "backend", "web"):
            cid = binding["services"][role]
            require(re.fullmatch("[0-9a-f]{64}", cid), "invalid service id")
            info, = json.loads(docker("inspect", cid))
            require(info["Id"] == cid and info["State"]["Running"]
                    and info["Config"]["Labels"].get(h["OWNER"]) == self.network
                    and self.network in info["NetworkSettings"]["Networks"], "wrong service")
            setattr(self, role, cid)
            if role == "web":
                self.web_ip = info["NetworkSettings"]["Networks"][self.network]["IPAddress"]
            if role == "backend":
                mount, = [m for m in info["Mounts"] if m["Destination"] == "/opt/fixture"]
                require(not mount["RW"] and
                        json.loads((Path(mount["Source"]) / "manifest.json").read_bytes()) == self.manifest,
                        "unexpected snapshot")


def main():
    file = Path(os.environ["SWITCHBACK_REVIEW_BINDING"])
    require(file.is_file() and not file.is_symlink() and file.stat().st_uid == os.geteuid()
            and file.stat().st_mode & 0o077 == 0, "private binding required")
    binding = json.loads(file.read_bytes())
    task = binding["task"]
    require(re.fullmatch(r"task-[a-z0-9]+", task), "invalid task")
    request = json.load(sys.stdin)
    with h["engine_lock"]() if "command" in request else nullcontext():
        stack = BoundStack(binding)
        print(json.dumps(stack.review_exchange(task, "/api/v1/views/task_summary/" + task, request)))
