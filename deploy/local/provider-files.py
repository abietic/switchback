"""Check effective provider bind mounts without reading credentials or contacting an Engine."""
import argparse
import json
import os
from pathlib import Path
import stat
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[2]
TARGETS = {
    "SWITCHBACK_KIMI_KEY_FILE": "/run/switchback-provider/kimi.key",
    "SWITCHBACK_DEEPSEEK_KEY_FILE": "/run/switchback-provider/deepseek.key",
}


def provider_file(services, name):
    # config renders literal dollars as $$ for reuse by Compose. Shell command
    # substitution would discard a trailing newline, so reject it before output.
    sources = []
    for service in ("assistant-litellm", "switchback-backend"):
        mount, = [m for m in services[service]["volumes"] if m["target"] == TARGETS[name]]
        if mount["type"] != "bind" or mount.get("read_only") is not True:
            raise ValueError
        sources.append(mount["source"].replace("$$", "$"))
    path = sources[0]
    if sources[1] != path or not path.startswith("/") or "\n" in path or "\r" in path:
        raise ValueError
    info = os.lstat(path)
    if not stat.S_ISREG(info.st_mode) or not info.st_size:
        raise ValueError
    return path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", choices=TARGETS, help="print only the requested path for the evidence scanner")
    args = parser.parse_args()
    try:
        config = subprocess.run(
            ["docker", "compose", "--env-file", "deploy/local/.env", "-f", "deploy/local/compose.yaml",
             "config", "--format", "json", "--no-path-resolution"],
            cwd=ROOT, check=True, capture_output=True,
        )
        services = json.loads(config.stdout)["services"]
    except (OSError, subprocess.CalledProcessError, ValueError, KeyError, TypeError):
        sys.exit("Check deploy/local/.env and Compose support for config --format json --no-path-resolution.")
    paths = {}
    for name in TARGETS:
        try:
            paths[name] = provider_file(services, name)
        except (OSError, KeyError, TypeError, ValueError, AttributeError):
            sys.exit(f"{name} needs the same read-only mount from a non-empty regular file at an absolute, "
                     "single-line path. Check deploy/local/.env and shell overrides.")
    if args.source:
        print(paths[args.source])


if __name__ == "__main__":
    main()
