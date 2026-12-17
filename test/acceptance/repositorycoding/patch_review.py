"""Exercise the opt-in production Backend with a disposable DB and no Worker or model."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile


ROOT = Path(__file__).resolve().parents[3]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--argus", type=Path, required=True)
    parser.add_argument("--executable-sha256", required=True)
    parser.add_argument("--policy-sha256", required=True)
    args = parser.parse_args()
    executable = args.argus.resolve(strict=True)
    if hashlib.sha256(executable.read_bytes()).hexdigest() != args.executable_sha256:
        parser.error("Argus binary differs from approved digest")
    if not re.fullmatch("[a-f0-9]{64}", args.policy_sha256):
        parser.error("expected an approved patch-static.v1 policy digest")
    for tool in ("go", "git", "initdb", "pg_ctl"):
        if not shutil.which(tool):
            parser.error(f"{tool} is required")
    os.umask(0o077)
    with tempfile.TemporaryDirectory(prefix="sb-patch-", dir="/tmp") as directory:
        tmp = Path(directory).resolve()
        repo = tmp / "base"
        env = {k: os.environ[k] for k in ("HOME", "PATH", "GOCACHE", "GOMODCACHE") if k in os.environ}
        env.update(GOPROXY="off", GOTOOLCHAIN="local", GIT_CONFIG_NOSYSTEM="1", GIT_CONFIG_GLOBAL=os.devnull,
                   GIT_ALLOW_PROTOCOL="file", TZ="UTC", LC_ALL="C")

        def run(*cmd, **kwargs):
            return subprocess.run(cmd, env=env, cwd=ROOT, check=True, **kwargs)

        def git(*argv):
            return run("git", "-C", repo, *argv, stdout=subprocess.PIPE).stdout

        repo.mkdir()
        git("init", "-q")
        path = repo / "names.py"
        path.write_text("def label(name):\n    return name\n")
        git("add", "names.py")
        git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "baseline")
        commit = git("rev-parse", "HEAD").decode().strip()
        run(sys.executable, "-I", "-B", ROOT / "scripts/repository_workspace.py", "prepare",
            "--repo", repo, "--commit", commit, "--output", tmp / "snapshot")
        for n, code in enumerate(("name.strip()", "name.strip() or 'unnamed'"), 1):
            path.write_text(f"def label(name):\n    return {code}\n")
            stage = tmp / f"round-{n}"
            stage.mkdir()
            (stage / "delivery.patch").write_bytes(git("diff", "--binary", "HEAD"))
        git("restore", "names.py")
        profile = tmp / "profile.json"
        profile.write_text(json.dumps(dict(
            executable=str(executable), executable_sha256=args.executable_sha256,
            repository=str(repo), policy_sha256=args.policy_sha256, allowed_paths=["names.py"])))
        run("go", "build", "-trimpath", "-buildvcs=false", "-o", tmp / "backend", "./cmd/switchback-backend")
        env.update(SB_PATCH_BACKEND=str(tmp / "backend"), SB_PATCH_CONFIG=str(profile),
                   SB_PATCH_INPUTS=str(tmp), SB_PATCH_SNAPSHOT=str(tmp / "snapshot"),
                   SWITCHBACK_TEST_DATABASE_URL=f"postgres://localhost:55487/postgres?host={tmp}&sslmode=disable")
        db = tmp / "pg"
        run("initdb", "-D", db, "--locale=C", "-E", "UTF8", "-A", "trust", stdout=subprocess.DEVNULL)
        try:
            try:
                run("pg_ctl", "-D", db, "-o",
                    f"-k {tmp} -h '' -p 55487 -c timezone=UTC -c shared_buffers=16MB -c max_connections=30",
                    "-l", tmp / "postgres.log", "-w", "start")
            except subprocess.CalledProcessError:
                if (tmp / "postgres.log").exists():
                    print((tmp / "postgres.log").read_text()[-1500:], file=sys.stderr)
                raise
            run("go", "test", "-count=1", "-tags=integration,argusoffline", "-v", "-timeout=4m",
                "./internal/taskorchestration/adapter/postgres", "-run", "^TestOfflinePatchReviewRecovery$")
        finally:
            if (db / "postmaster.pid").exists():
                run("pg_ctl", "-D", db, "-m", "fast", "-w", "stop")
    if tmp.exists():
        raise RuntimeError("temporary acceptance root still exists")
    print("Isolated database stopped and acceptance root removed.")


if __name__ == "__main__":
    main()
