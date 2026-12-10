"""Start the account UI backend for one enrolled user on the selected Linux Engine."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import sys


def docker(*args):
    return subprocess.check_output(
        ["docker", "--host", "unix:///var/run/docker.sock", *args], text=True
    ).strip()


def control_directory(base, scope):
    if not base.is_absolute() or base.resolve() != base:
        raise ValueError("control root requires a clean absolute path")
    base.mkdir(mode=0o700, exist_ok=True)
    owner = base.lstat()
    if not stat.S_ISDIR(owner.st_mode) or owner.st_uid != 0 or owner.st_mode & 0o077:
        raise ValueError("control root must be private and root owned")
    child = base / scope
    try:
        child.mkdir(mode=0o700)
    except FileExistsError:
        pass
    else:
        os.chown(child, 10002, 10002)
    owner = child.lstat()
    if not stat.S_ISDIR(owner.st_mode) or owner.st_uid != 10002 or owner.st_mode & 0o077:
        raise ValueError("invalid account control directory")
    return child


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    for opt in ("tenant", "actor", "image", "engine-id", "control-root", "users-file"):
        ap.add_argument("--" + opt, required=True)
    ap.add_argument("--network", default="bridge")
    args = ap.parse_args()
    if sys.platform != "linux" or os.geteuid() != 0:
        ap.error("run on the selected Engine host as root")
    if not all(re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,127}", v) for v in (args.tenant, args.actor)):
        ap.error("invalid enrollment identity")
    if docker("info", "--format", "{{.ID}}") != args.engine_id or not re.fullmatch(
        r"sha256:[0-9a-f]{64}", args.image
    ):
        ap.error("Engine or immutable Worker image mismatch")
    if docker("image", "inspect", "--format", "{{.Id}}", "--", args.image) != args.image:
        ap.error("Worker image missing")
    enrollment = Path(args.users_file)
    mode = enrollment.lstat()
    if not stat.S_ISREG(mode.st_mode) or mode.st_mode & 0o077 or enrollment.resolve() != enrollment:
        ap.error("private absolute enrollment file required")
    data = json.loads(enrollment.read_bytes())
    if data["tenant_id"] != args.tenant or args.actor not in {e["user_id"] for e in data["users"]}:
        ap.error("user not enrolled")
    scope = hashlib.sha256(json.dumps(["codex", args.tenant, args.actor]).encode()).hexdigest()
    volume = "switchback-codex-account-" + scope
    label = "com.switchback.codex-account"
    docker("volume", "create", "--driver", "local", "--label", label + "=" + scope, volume)
    (info,) = json.loads(docker("volume", "inspect", volume))
    if (
        info["Name"] != volume
        or info["Driver"] != "local"
        or info["Options"]
        or (info["Labels"] or {}).get(label) != scope
    ):
        ap.error("account volume mismatch")
    child = control_directory(Path(args.control_root), scope)
    print(
        docker(
            "run",
            "-d",
            "--name",
            "switchback-account-ui-" + scope,
            "--restart",
            "unless-stopped",
            "--network",
            args.network,
            "--log-driver",
            "none",
            "--read-only",
            "--cap-drop",
            "ALL",
            "--pids-limit",
            "64",
            "--memory",
            "256m",
            "--security-opt",
            "no-new-privileges",
            "--user",
            "10002:10002",
            "--tmpfs",
            "/tmp:rw,nosuid,nodev,mode=1777,size=32m",
            "--mount",
            "type=volume,src=" + volume + ",dst=/home/switchback-agent",
            "--mount",
            "type=bind,src=" + str(child) + ",dst=/run/sb-control",
            "--label",
            label + "=" + scope,
            "--entrypoint",
            "/usr/bin/tini",
            args.image,
            "--",
            "python3",
            "-B",
            "/opt/switchback/native/account_service.py",
            args.tenant,
            args.actor,
        )
    )


if __name__ == "__main__":
    main()
