#!/usr/bin/env python3
"""Export an exact local Git commit for Switchback or replay a frozen patch on it."""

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


def git(repo, *args):
    # Repository selection belongs to the operator, including in a Git hook or CI job.
    return ["git", "--no-replace-objects", "-C", str(repo), *args]


def git_environment():
    # Removing GIT_* redirects alone would restore ~/.gitconfig and system policy.
    env = {key: value for key, value in os.environ.items() if not key.startswith("GIT_")}
    env.update(GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1")
    return env


def patch_digest(value):
    if not re.fullmatch(r"(?:sha256:)?[0-9a-f]{64}", value or ""):
        return None
    return value.removeprefix("sha256:")


def source_digest(value):
    if not re.fullmatch(r"[0-9a-f]{64}", value or ""):
        return None
    return value


def update_source_digest(tree, name, permissions, content_digest):
    tree.update(name + b"\0" + permissions + b"\0" + content_digest.encode() + b"\n")


def export(repo, commit, destination):
    env = git_environment()
    if not re.fullmatch(r"(?:[0-9a-f]{40}|[0-9a-f]{64})", commit):
        raise ValueError("supply a full lowercase Git commit ID")
    kind = subprocess.check_output(git(repo, "cat-file", "-t", commit), env=env)
    if kind != b"commit\n":
        raise ValueError("object must be a commit")
    table = subprocess.check_output(git(repo, "ls-tree", "-rz", "--full-tree", commit), env=env)
    files = []
    for row in table.split(b"\0"):
        if not row:
            continue
        metadata, name = row.split(b"\t", 1)
        mode, kind, oid = metadata.split()
        if mode not in (b"100644", b"100755") or kind != b"blob":
            raise ValueError(f"unsupported Git entry {os.fsdecode(name)!r} ({mode.decode()})")
        if any(part.lower() in (b"", b".", b"..", b".git") for part in name.split(b"/")):
            raise ValueError("invalid Git pathname")
        files.append((name, mode, oid))
    digest = hashlib.sha256()
    with subprocess.Popen(git(repo, "cat-file", "--batch"), env=env,
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE) as blobs:
        try:
            for name, mode, oid in sorted(files):
                blobs.stdin.write(oid + b"\n")
                blobs.stdin.flush()
                header = blobs.stdout.readline().split()
                if len(header) != 3 or header[:2] != [oid, b"blob"]:
                    raise ValueError("missing Git blob")
                path = destination / os.fsdecode(name)
                path.parent.mkdir(parents=True, exist_ok=True)
                remaining = int(header[2])
                file_digest = hashlib.sha256()
                with path.open("xb") as out:
                    while remaining:
                        block = blobs.stdout.read(min(remaining, 1 << 20))
                        if not block:
                            raise ValueError("truncated Git blob")
                        out.write(block)
                        file_digest.update(block)
                        remaining -= len(block)
                if blobs.stdout.read(1) != b"\n":
                    raise ValueError("invalid Git blob framing")
                perm = mode[-3:]
                path.chmod(int(perm, 8))
                update_source_digest(digest, name, perm, file_digest.hexdigest())
        finally:
            blobs.stdin.close()
        if blobs.wait():
            raise ValueError("git cat-file failed")
    return digest.hexdigest()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("prepare", "replay"))
    parser.add_argument("--repo", required=True, type=Path)
    parser.add_argument("--commit", required=True)
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--patch", type=Path)
    parser.add_argument("--sha256", help="expected SHA-256 from the frozen patch Artifact")
    parser.add_argument("--expect-source-sha256", help="expected SHA-256 of the clean source tree")
    args = parser.parse_args()
    expected_patch_digest = patch_digest(args.sha256)
    expected_source_digest = source_digest(args.expect_source_sha256)
    if args.expect_source_sha256 is not None and expected_source_digest is None:
        parser.error("--expect-source-sha256 requires a bare lowercase 64-hex digest")
    if args.action == "replay" and not (args.patch and expected_patch_digest):
        parser.error("replay requires --patch and --sha256")
    if args.action == "prepare" and (args.patch or args.sha256):
        parser.error("patch arguments belong to replay")
    output = args.output.absolute()
    # An exclusive output directory also fences concurrent prepare/replay invocations.
    output.mkdir(mode=0o700)
    try:
        source = output / "source"
        source.mkdir()
        tree = export(args.repo.resolve(strict=True), args.commit, source)
        if expected_source_digest is not None and tree != expected_source_digest:
            raise ValueError("source tree SHA-256 mismatch")
        record = {"schema": "switchback.repository-snapshot.v1", "commit": args.commit,
                  "source_sha256": tree}
        if args.action == "replay":
            with tempfile.TemporaryFile(dir=output) as staged, args.patch.open("rb") as patch:
                digest = hashlib.sha256()
                while block := patch.read(1 << 20):
                    staged.write(block)
                    digest.update(block)
                if staged.tell() == 0 or digest.hexdigest() != expected_patch_digest:
                    raise ValueError("empty patch or Artifact SHA-256 mismatch")
                for extra in (["--check"], []):
                    staged.seek(0)
                    # Keep apply outside any enclosing Git worktree, even when output is
                    # inside one. The clean export is the apply root.
                    env = dict(git_environment(), GIT_CEILING_DIRECTORIES=str(output))
                    subprocess.run(git(source, "apply", "--binary", *extra, "-"), stdin=staged,
                                   check=True, env=env)
            record.update(schema="switchback.repository-replay.v1", patch_sha256=args.sha256)
        with (output / ".receipt.tmp").open("x", encoding="utf-8") as receipt:
            json.dump(record, receipt, indent=2)
            receipt.write("\n")
        (output / ".receipt.tmp").rename(output / "manifest.json")
        print(json.dumps(record))
    except BaseException:
        shutil.rmtree(output)
        raise


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, subprocess.CalledProcessError) as exc:
        sys.exit(str(exc))
