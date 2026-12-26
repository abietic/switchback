"""An operator's private catalog of immutable repository review profiles."""
import argparse
from dataclasses import asdict, dataclass
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile

from .guards import Guards, register_rules
from .policy import require, sha, tree, unique_keys, verify


def project_path(catalog, name):
    require(re.fullmatch(r"[a-z0-9][a-z0-9_-]{0,79}", name), "invalid project key")
    require(not catalog.is_symlink(), "catalog cannot be a symlink")
    root = catalog.resolve()
    require(not (root / name).is_symlink(), "project cannot be a symlink")
    return root / name


@dataclass(frozen=True)
class Profile:
    project: str
    repo: str
    commit: str
    digest: str
    verifier: str
    verifier_sha256: str
    required: list
    max_checks: int
    schema: str = "switchback.review-project.v1"
    guard: dict = None

    def guards(self, directory):
        if self.guard is not None:
            return Guards(directory / "base" / "source", self.digest, self.guard)

    def validate(self, directory):
        schema = "switchback.review-project.v1" if self.guard is None else "switchback.review-project.v2"
        require(self.schema == schema and self.project == directory.name,
                "wrong project")
        repo, entry = Path(self.repo), Path(self.verifier)
        require(repo.is_dir() and repo.resolve() == repo, "wrong repository")
        require(entry.is_file() and entry.resolve() == entry and not entry.is_relative_to(repo)
                and not entry.is_relative_to(directory)
                and sha(entry.read_bytes()) == self.verifier_sha256, "unexpected verifier")
        require(not directory.is_relative_to(repo), "catalog inside source repository")
        require(type(self.max_checks) is int and 1 <= self.max_checks <= 100, "invalid check budget")
        require(isinstance(self.required, list) and self.required and
                all(re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]{0,79}", k) for k in self.required)
                and len(set(self.required)) == len(self.required), "invalid required checks")
        require(re.fullmatch(r"(?:[0-9a-f]{40}|[0-9a-f]{64})", self.commit), "invalid commit")
        if self.guard is not None:
            require(isinstance(self.guard, dict) and self.guard.get("fault_verifier") != self.verifier,
                    "separate fault verifier required")
            self.guards(directory).validate(self.required, repo, directory)

        base = directory / "base"
        manifest = base / "manifest.json"
        source = base / "source"
        require(base.resolve() == base and source.resolve() == source and source.is_dir()
                and not manifest.is_symlink() and json.loads(manifest.read_bytes()) == {
                    "schema": "switchback.repository-snapshot.v1", "commit": self.commit,
                    "source_sha256": self.digest} and tree(source) == self.digest, "snapshot mismatch")

    def summary(self, directory):
        return dict(project=self.project, commit=self.commit, source_sha256=self.digest,
                    bundle=str(directory / "base"), verifier_sha256=self.verifier_sha256,
                    required=self.required, max_checks=self.max_checks, **self.guard_summary(directory))

    def guard_summary(self, directory):
        if self.guard is None:
            return {}
        return dict(guards=self.guards(directory).binding(), faults=self.guard["rules"]["faults"])


def load(directory):
    path = directory / "profile.json"
    require(not path.is_symlink(), "unsafe profile")
    profile = Profile(**json.loads(path.read_bytes(), object_pairs_hook=unique_keys))
    profile.validate(directory)
    return profile


def register(args, directory):
    repo = args.repo.resolve(strict=True)
    entry = args.verifier.resolve(strict=True)
    require(not directory.is_relative_to(repo) and not entry.is_relative_to(repo),
            "operator files must be outside the candidate repository")
    guard = register_rules(args.rules, args.fault_verifier, repo, directory, args.required.split(","))
    directory.mkdir(mode=0o700, parents=True)
    try:
        script = Path(__file__).resolve().parents[4] / "scripts" / "repository_workspace.py"
        prepared = subprocess.run([sys.executable, "-IB", script, "prepare", "--repo", repo,
                                   "--commit", args.commit, "--output", directory / "base"],
                                  check=True, stdout=subprocess.PIPE, timeout=120)
        digest = json.loads(prepared.stdout)["source_sha256"]
        profile = Profile(args.project, str(repo), args.commit, digest, str(entry),
                          sha(entry.read_bytes()), args.required.split(","), args.max_checks,
                          **({"schema": "switchback.review-project.v2", "guard": guard} if guard else {}))
        profile.validate(directory)
        tmp = directory / ".profile.tmp"
        record = asdict(profile)
        if guard is None:
            del record["guard"]
        tmp.write_text(json.dumps(record, indent=2) + "\n")
        tmp.rename(directory / "profile.json")
        return profile
    except BaseException:
        shutil.rmtree(directory)
        raise


def check(directory, profile, mode):
    """Run the operator program on a disposable export, never on the registered source."""
    with tempfile.TemporaryDirectory() as temp:
        source = Path(temp) / "source"
        shutil.copytree(directory / "base" / "source", source)
        require(tree(source) == profile.digest, "check input changed")
        result = verify(source, Path(profile.verifier), mode, set(profile.required),
                        expected=profile.verifier_sha256, guards=profile.guards(directory))
    profile.validate(directory)
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--catalog", type=Path, required=True)
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("list")
    for action in ["register", "verify", "check", "run"]:
        cmd = commands.add_parser(action)
        cmd.add_argument("project")
        if action == "register":
            cmd.add_argument("--repo", type=Path, required=True)
            cmd.add_argument("--commit", required=True)
            cmd.add_argument("--verifier", type=Path, required=True)
            cmd.add_argument("--required", required=True)
            cmd.add_argument("--rules", type=Path)
            cmd.add_argument("--fault-verifier", type=Path)
            cmd.add_argument("--max-checks", type=int, default=12)
        if action == "check":
            cmd.add_argument("--mode", choices=["build", "test"], default="test")
        if action == "run":
            cmd.add_argument("--task", required=True)
            cmd.add_argument("--transport", type=Path, required=True)
            cmd.add_argument("--one-rework", action="store_true")
            cmd.add_argument("--deadline", type=int, default=4500)
    args = parser.parse_args()
    if args.command == "list":
        require(not args.catalog.is_symlink() and args.catalog.is_dir(), "invalid catalog")
        for f in sorted(args.catalog.glob("*/profile.json")):
            folder = project_path(args.catalog, f.parent.name)
            print(json.dumps(load(folder).summary(folder)))
        return 0
    folder = project_path(args.catalog, args.project)
    p = register(args, folder) if args.command == "register" else load(folder)
    if args.command == "check":
        result = check(folder, p, args.mode)
        print(json.dumps(result, ensure_ascii=False))
        return 0 if result["status"] == "pass" else 1
    if args.command == "run":
        from .runner import run
        require(re.fullmatch(r"[A-Za-z0-9_-]{1,180}", args.task), "invalid task key")
        args.output = folder / "runs" / args.task
        require(args.output.resolve() == args.output, "unsafe evidence path")
        args.repo, args.verifier = Path(p.repo), Path(p.verifier)
        args.digest, args.commit, args.max_checks = p.digest, p.commit, p.max_checks
        args.required, args.verifier_sha256 = set(p.required), p.verifier_sha256
        args.guards = p.guards(folder)
        return run(args)
    print(json.dumps(p.summary(folder)))
    return 0
