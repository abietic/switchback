"""Run the Codex account manager on an explicitly selected local Docker Engine."""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess
import sys


def docker(*args):
    return subprocess.check_output(["docker", *args], text=True).strip()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("connect", "status", "disconnect", "limits"))
    parser.add_argument("--engine-id", required=True)
    parser.add_argument("--image", required=True, help="trusted immutable Worker image ID")
    parser.add_argument("--tenant", default="tenant-local")
    parser.add_argument("--actor", default="user-local")
    args = parser.parse_args()
    if args.action == "connect" and not (sys.stdin.isatty() and sys.stderr.isatty()):
        parser.error("connect needs a private interactive terminal")
    if docker("info", "--format", "{{.ID}}") != args.engine_id:
        parser.error("Docker Engine identity mismatch")
    image = docker("image", "inspect", "--format", "{{.Id}}", "--", args.image)
    if image != args.image:
        parser.error("supply the full trusted image ID")
    scope = hashlib.sha256(json.dumps(["codex", args.tenant, args.actor]).encode()).hexdigest()
    volume = "switchback-codex-account-" + scope
    label = "com.switchback.codex-account"
    docker("volume", "create", "--driver", "local", "--label", f"{label}={scope}", volume)
    info, = json.loads(docker("volume", "inspect", volume))
    if (info.get("Driver") != "local" or info.get("Options") or
            (info.get("Labels") or {}).get(label) != scope):
        parser.error("account volume identity mismatch")
    program = Path(__file__).with_name("codex_account.py").read_text()
    args_docker = ["docker", "run", "--rm", "--pull=never", "--log-driver", "none", "--read-only",
                   "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
                   "--user", "10002:10002", "--tmpfs", "/tmp:rw,mode=1777",
                   "--mount", f"type=volume,source={volume},target=/home/switchback-agent",
                   "--entrypoint", "python3"]
    if args.action == "connect":
        args_docker.append("-it")
    command = [image, "-B", "-c", program, args.action, "--account-root", "/home/switchback-agent/accounts",
               "--tenant", args.tenant, "--actor", args.actor, "--codex", "/opt/switchback/node_modules/.bin/codex"]
    return subprocess.run(args_docker + command).returncode


if __name__ == "__main__":
    sys.exit(main())
