"""Check local Compose mounts. Only the M2 scanner comparison needs file contents and an Engine."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[2]
TARGETS = {
    "SWITCHBACK_KIMI_KEY_FILE": "/run/switchback-provider/kimi.key",
    "SWITCHBACK_DEEPSEEK_KEY_FILE": "/run/switchback-provider/deepseek.key",
}
SCAN_FILES = {
    "SWITCHBACK_KIMI_KEY_FILE": "SWITCHBACK_M2_KIMI_SCAN_FILE",
    "SWITCHBACK_DEEPSEEK_KEY_FILE": "SWITCHBACK_M2_DEEPSEEK_SCAN_FILE",
}


def private_file(path):
    if not path.startswith("/") or "\n" in path or "\r" in path:
        raise ValueError
    info = os.lstat(path)
    if (not stat.S_ISREG(info.st_mode) or not 1 <= info.st_size <= 4096
            or not info.st_mode & stat.S_IRUSR or info.st_mode & 0o077):
        raise ValueError
    return path


def provider_file(services, name):
    # config renders literal dollars as $$ for reuse by Compose. Shell command
    # substitution would discard a trailing newline, so reject it before output.
    sources = []
    for service in ("assistant-litellm", "switchback-backend"):
        mount, = [m for m in services[service]["volumes"] if m["target"] == TARGETS[name]]
        if mount["type"] != "bind" or mount.get("read_only") is not True:
            raise ValueError
        sources.append(mount["source"].replace("$$", "$"))
    if sources[1] != sources[0]:
        raise ValueError
    return private_file(sources[0])


def scan_file(name, mounted, assistant):
    # On Linux the private bind can belong to UID 10001. The operator's original
    # must match the live Assistant file before it can be used by grep -f.
    variable = SCAN_FILES[name]
    try:
        path = private_file(os.environ.get(variable, mounted))
        if not re.fullmatch("[0-9a-f]{12,64}", assistant):
            raise ValueError
        digest = hashlib.sha256(Path(path).read_bytes()).digest()
        compare = (
            "import hashlib,sys; "
            "current=hashlib.sha256(open(sys.argv[1],'rb').read(4097)).digest(); "
            "sys.exit(current != sys.stdin.buffer.read())"
        )
        subprocess.run(["docker", "exec", "-i", assistant, "python3", "-I", "-B", "-c", compare, TARGETS[name]],
                       input=digest, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True, timeout=15)
    except (OSError, ValueError, subprocess.SubprocessError):
        sys.exit(f"M2 cannot verify the scan file for {name}. Check the running Assistant and set "
                 f"{variable} to the readable private original matching its mount.")
    return path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--source", choices=TARGETS, help="print only the requested path for the evidence scanner")
    mode.add_argument("--launch", choices=("local-up", "local-repository-up"))
    parser.add_argument("--verify-with", metavar="ASSISTANT_ID", help="match the M2 scan file against the live mount")
    args = parser.parse_args()
    if args.verify_with is not None and not args.source:
        parser.error("--verify-with requires --source")
    compose = ["docker", "compose", "--env-file", "deploy/local/.env", "-f", "deploy/local/compose.yaml"]
    if args.launch and "SWITCHBACK_WORKER_IMAGE" in os.environ:
        sys.exit("Unset SWITCHBACK_WORKER_IMAGE so the build can pin the Worker in deploy/local/.env.")
    if args.launch == "local-repository-up":
        compose.extend(["-f", "deploy/local/compose.repository.yaml"])
    try:
        config = subprocess.run(
            [*compose, "config", "--format", "json", "--no-path-resolution"],
            cwd=ROOT, check=True, capture_output=True,
        )
        project = json.loads(config.stdout)
        services = project["services"]
    except (OSError, subprocess.CalledProcessError, ValueError, KeyError, TypeError):
        sys.exit("Check deploy/local/.env and Compose support for config --format json --no-path-resolution.")
    if args.launch == "local-up" and ("SWITCHBACK_REPOSITORY_BUNDLE" in os.environ
                                     or project.get("x-switchback-repository-requested")):
        sys.exit("Use make local-repository-up for a snapshot or unset SWITCHBACK_REPOSITORY_BUNDLE "
                 "in the shell and deploy/local/.env for the test repository.")
    if args.launch == "local-repository-up":
        check_snapshot(services)
    paths = {}
    for name in TARGETS:
        try:
            paths[name] = provider_file(services, name)
        except (OSError, KeyError, TypeError, ValueError, AttributeError):
            sys.exit(f"{name} needs the same read-only mount from a private regular file "
                     "(1-4096 bytes, owner-readable, no group or other permissions) at an absolute, "
                     "single-line path. Check deploy/local/.env and shell overrides.")
    if args.source:
        path = paths[args.source]
        if args.verify_with is not None:
            path = scan_file(args.source, path, args.verify_with)
        print(path)


def check_snapshot(services):
    target = "/opt/switchback/workspace-source"
    try:
        backend = services["switchback-backend"]
        mount, = [v for v in backend["volumes"] if v["target"] == target]
        path = Path(mount["source"].replace("$$", "$"))
        if (backend["environment"].get("SWITCHBACK_REPOSITORY_SNAPSHOT") != target
                or mount["type"] != "bind" or mount.get("read_only") is not True
                or not path.is_absolute() or not stat.S_ISDIR(path.lstat().st_mode)
                or not stat.S_ISREG((path / "manifest.json").lstat().st_mode)
                or not stat.S_ISDIR((path / "source").lstat().st_mode)):
            raise ValueError
    except (OSError, KeyError, TypeError, ValueError, AttributeError):
        sys.exit("SWITCHBACK_REPOSITORY_BUNDLE must mount an absolute snapshot directory read-only. "
                 "Prepare manifest.json and source/ first. See docs/runbooks/repository-coding.md.")
    # A replay has the same layout. The Backend verifies the actual source digest.
    try:
        manifest = json.loads((path / "manifest.json").read_bytes())
        if (manifest["schema"] != "switchback.repository-snapshot.v1"
                or not re.fullmatch(r"(?:[0-9a-f]{40}|[0-9a-f]{64})", manifest["commit"])
                or not re.fullmatch(r"[0-9a-f]{64}", manifest["source_sha256"])):
            raise ValueError
    except (OSError, KeyError, TypeError, ValueError):
        sys.exit("Invalid repository snapshot manifest. Use the base from prepare, not the replay directory.")


if __name__ == "__main__":
    main()
