#!/usr/bin/env python3
"""Retest a frozen Task patch offline and prepare the accepted candidate snapshot."""
import argparse
from contextlib import nullcontext
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile
import uuid

import repository_workspace as workspace


def read(path):
    return json.loads(path.read_bytes())


def record(path, value):
    with tempfile.NamedTemporaryFile(mode="w", dir=path.parent, delete=False) as output:
        json.dump(value, output, indent=2)
        output.write("\n")
    os.replace(output.name, path)


def identity(receipt):
    base = receipt["base"].removeprefix("git-")
    digest = workspace.patch_digest(receipt.get("patch_sha256") or receipt.get("sha256"))
    if not re.fullmatch(r"[0-9a-f]{40}|[0-9a-f]{64}", base) or not digest:
        raise ValueError("invalid base or patch digest in Task receipt")
    result = {"base": base, "patch_sha256": "sha256:" + digest}
    for key, prefix in (("task", "task"), ("artifact", "artifact-patch"), ("worker_run", "worker-run")):
        value = receipt[key]
        if not re.fullmatch(prefix + r"-[a-z0-9]+", value):
            raise ValueError("invalid receipt identity: " + key)
        result[key] = value
    return result


def snapshot(action, repo, commit, output, *args):
    subprocess.run([sys.executable, "-B", workspace.__file__, action, "--repo", str(repo),
                    "--commit", commit, "--output", str(output), *args], check=True)


def source_digest(source, archive=None):
    # Use the same path, Git permission and file digest ordering as prepare.
    tree = hashlib.sha256()
    if source.is_symlink() or not source.is_dir():
        raise ValueError("candidate source must be a plain directory")
    with (tarfile.open(fileobj=archive, mode="w") if archive is not None else nullcontext()) as tar:
        for path in sorted(source.rglob("*"), key=lambda p: os.fsencode(p.relative_to(source))):
            mode = path.lstat().st_mode
            if stat.S_ISDIR(mode):
                continue
            if not stat.S_ISREG(mode):
                raise ValueError("unsupported patched tree entry: " + str(path.relative_to(source)))
            name = os.fsencode(path.relative_to(source))
            perm = b"755" if mode & stat.S_IXUSR else b"644"
            content = hashlib.sha256()
            with path.open("rb") as file:
                while block := file.read(1 << 20):
                    content.update(block)
                if tar is not None:
                    file.seek(0)
                    info = tar.gettarinfo(str(path), arcname=os.fsdecode(name))
                    info.mode = int(perm, 8)
                    tar.addfile(info, file)
            workspace.update_source_digest(tree, name, perm, content.hexdigest())
    if archive is not None:
        archive.seek(0)
    return tree.hexdigest()


def offline_test(image, command, archive, log):
    name = "switchback-retest-" + uuid.uuid4().hex
    args = ["docker", "run", "--rm", "-i", "--name", name, "--pull=never", "--network", "none",
            "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
            "--user", "10002:10002", "--tmpfs", "/tmp:rw,exec,mode=1777,size=3g",
            "-e", "HOME=/tmp", "-e", "GOCACHE=/tmp/gocache", "-e", "GOPROXY=off",
            "-e", "GOTOOLCHAIN=local", "-e", "PYTHONDONTWRITEBYTECODE=1",
            "--entrypoint", "/bin/sh", image, "-ec",
            'mkdir /tmp/source; cd /tmp/source; tar -xf -; exec "$@"', "retest", *command]
    try:
        subprocess.run(args, stdin=archive, stdout=log, stderr=subprocess.STDOUT, check=True, timeout=900)
    except (subprocess.TimeoutExpired, KeyboardInterrupt):
        subprocess.run(["docker", "rm", "-f", name], stdout=subprocess.DEVNULL, check=False)
        raise


def retest(args):
    task = identity(read(args.receipt))
    command = args.command[1:] if args.command[:1] == ["--"] else args.command
    if not command or not re.fullmatch(r"sha256:[0-9a-f]{64}", args.image):
        raise ValueError("supply a local immutable image ID and a test command after --")
    args.output.mkdir(mode=0o700)
    with tempfile.TemporaryDirectory() as temporary:
        replay = Path(temporary) / "replay"
        snapshot("replay", args.repo, task["base"], replay, "--patch", str(args.patch),
                 "--sha256", task["patch_sha256"])
        with tempfile.TemporaryFile(dir=temporary) as archive, (args.output / "test.log").open("xb") as log:
            tree = source_digest(replay / "source", archive)
            offline_test(args.image, command, archive, log)
    record(args.output / "retest.json", {"schema": "switchback.candidate-retest.v1", **task,
           "source_sha256": tree, "test": command, "image": args.image, "network": "none", "exit_code": 0})


def promote(args):
    accepted = read(args.accepted)
    tested = read(args.retest)
    task = identity(accepted)
    if (accepted.get("state") != "completed" or tested.get("schema") != "switchback.candidate-retest.v1"
            or tested.get("exit_code") != 0 or tested.get("network") != "none" or identity(tested) != task):
        raise ValueError("promotion requires successful retest and completion of the same Task, Run and Artifact")
    if not re.fullmatch(r"[0-9a-f]{40}|[0-9a-f]{64}", args.commit):
        raise ValueError("supply the full candidate commit ID")
    parents = subprocess.check_output(workspace.git(args.repo, "show", "-s", "--format=%P", args.commit),
                                      env=workspace.git_environment(), text=True).strip().split()
    if parents != [task["base"]]:
        raise ValueError("candidate must be a direct child of the tested base")
    args.output.mkdir(mode=0o700)
    try:
        snapshot("prepare", args.repo, args.commit, args.output / "snapshot")
        tree = read(args.output / "snapshot/manifest.json")["source_sha256"]
        if tree != tested["source_sha256"]:
            raise ValueError("candidate tree differs from the independently tested patch")
        record(args.output / "promotion.json", {"schema": "switchback.candidate-promotion.v1", **task,
               "source_sha256": tree, "commit": args.commit, "test": tested["test"], "test_image": tested["image"]})
    except BaseException:
        shutil.rmtree(args.output)
        raise


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    actions = parser.add_subparsers(dest="action", required=True)
    check = actions.add_parser("retest")
    release = actions.add_parser("promote")
    for action in (check, release):
        action.add_argument("--repo", type=Path, required=True)
        action.add_argument("--output", type=Path, required=True)
    check.add_argument("--receipt", type=Path, required=True)
    check.add_argument("--patch", type=Path, required=True)
    check.add_argument("--image", required=True)
    check.add_argument("command", nargs=argparse.REMAINDER)
    release.add_argument("--accepted", type=Path, required=True)
    release.add_argument("--retest", type=Path, required=True)
    release.add_argument("--commit", required=True)
    args = parser.parse_args()
    if args.action == "retest":
        retest(args)
    else:
        promote(args)


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, KeyError, subprocess.SubprocessError) as error:
        sys.exit(str(error))
