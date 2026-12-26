#!/usr/local/bin/python3 -I
"""Ask the operator's isolated verifier for a check. No socket or credentials."""
import json
import os
import secrets
import sys
import time
from pathlib import Path

MAIL = Path("/tmp/sb-check")


def main(args):
    os.umask(0o077)
    if args not in (["build"], ["test"], ["status"]):
        raise SystemExit("usage: sb-check build|test|status")
    MAIL.mkdir(mode=0o700, exist_ok=True)
    request = MAIL / "request"
    if args != ["status"]:
        if request.exists():
            old_id = request.read_text().split()[0]
            if not (MAIL / old_id).exists():
                raise SystemExit("A check is pending. Run sb-check status.")
        temp = MAIL / ("new-" + secrets.token_hex(8))
        temp.write_text(secrets.token_hex(16) + " " + args[0])
        temp.replace(request)
    if not request.is_file():
        raise SystemExit("No previous check. Run sb-check build or sb-check test.")
    job, mode = request.read_text().split()
    print(f"Check {mode} requested. If interrupted, run sb-check status.", flush=True)
    for _ in range(300 if args != ["status"] else 1):
        result = MAIL / job
        if result.exists():
            report = json.loads(result.read_bytes())
            print(json.dumps(report, ensure_ascii=False))
            return 0 if report["status"] == "pass" else 1
        time.sleep(1)
    print("Pending. Run sb-check status.")
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
