"""Trusted side only. A preview can never satisfy a delivery review."""
from dataclasses import asdict, dataclass
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys


def require(test, reason):
    if not test:
        raise ValueError(reason)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def tree(root, *, expected=None, copy_label="source copy", exact_modes=False):
    root = Path(root)
    digest = hashlib.sha256()
    records = []
    try:
        paths = sorted(root.rglob("*"), key=lambda p: os.fsencode(p.relative_to(root)))
    except OSError:
        raise ValueError(f"{copy_label}: cannot traverse source tree") from None
    for path in paths:
        name = os.fsencode(path.relative_to(root))
        relative = json.dumps(os.fsdecode(name), ensure_ascii=True)
        try:
            require(not path.is_symlink(), "symlink in source")
            if path.is_dir():
                continue
            info = path.stat()
            require(path.is_file() and info.st_nlink == 1, "non-regular file")
        except OSError:
            raise ValueError(f"{copy_label}: cannot inspect file {relative}") from None
        permissions = info.st_mode & 0o777
        mode = (f"{permissions:o}" if exact_modes else
                ("755" if permissions & 0o111 else "644")).encode()
        try:
            content = sha(path.read_bytes()).encode()
        except OSError:
            raise ValueError(f"{copy_label}: cannot read file {relative}") from None
        records.append((name, mode, content))
        digest.update(name + b"\0" + mode + b"\0" + content + b"\n")
    actual = digest.hexdigest()
    if expected is not None and actual != expected:
        # A trusted tree digest has no per-file manifest. Diagnose a single mode-only
        # transfer change only when substituting a Git mode proves the exact digest.
        for index, (name, mode, content) in enumerate(records):
            for wanted in (b"644", b"755"):
                if wanted == mode:
                    continue
                trial = hashlib.sha256()
                for current, record in enumerate(records):
                    n, m, c = record
                    trial.update(n + b"\0" + (wanted if current == index else m) +
                                 b"\0" + c + b"\n")
                if trial.hexdigest() == expected:
                    relative = json.dumps(os.fsdecode(name), ensure_ascii=True)
                    raise ValueError(f"{copy_label}: file {relative} has mode {mode.decode()}; "
                                     "retransmit while preserving original permissions")
        raise ValueError(f"{copy_label}: source digest mismatch")
    return actual


@dataclass(frozen=True)
class Delivery:
    task: str
    revision: int
    run: str
    session: str
    artifact: str
    digest: str
    base: str
    source: str

    def check(self, patch):
        for name in (self.task, self.run, self.session, self.artifact):
            require(re.fullmatch(r"[A-Za-z0-9_-]{1,180}", name), "missing or invalid binding")
        require(self.revision > 0 and re.fullmatch(r"(?:[0-9a-f]{40}|[0-9a-f]{64})", self.base)
                and re.fullmatch("[0-9a-f]{64}", self.source), "invalid revision")
        require(patch and sha(patch) == self.digest, "artifact mismatch")

    def replay(self, repo, patch, dest):
        self.check(Path(patch).read_bytes())
        tool = Path(__file__).resolve().parents[4] / "scripts/repository_workspace.py"
        subprocess.run([sys.executable, "-IB", str(tool), "replay", "--repo", str(repo),
                        "--commit", self.base, "--expect-source-sha256", self.source,
                        "--patch", str(patch), "--sha256", self.digest, "--output", str(dest)],
                       check=True, capture_output=True, timeout=60)
        record = json.loads((dest / "manifest.json").read_bytes())
        require((record["commit"], record["source_sha256"], record["patch_sha256"])
                == (self.base, self.source, self.digest), "replay identity mismatch")
        return dest / "source"


def verify(root, verifier, mode, required, *, expected=None, guards=None):
    """Only operator programs run here. They own isolation of all candidate builds."""
    require(mode in {"build", "test", "accept"} and required, "unconfigured check")
    if guards:
        return guards.verify(root, verifier, mode, required, expected)
    result = invoke(root, verifier, mode, required, expected, tree(root))
    if result["status"] == "fail":
        require(result.get("feedback"), "missing failure evidence")
        safe_feedback(result["feedback"])
    return result


def unique_keys(pairs):
    result = dict(pairs)
    require(len(result) == len(pairs), "duplicate field")
    return result


def invoke(root, verifier, mode, required, expected, digest):
    if expected:
        require(not verifier.is_symlink() and sha(verifier.read_bytes()) == expected, "verifier changed")
    process = subprocess.run([sys.executable, "-IB", str(verifier), "--source", str(root),
                              "--mode", mode], timeout=420, capture_output=True)
    require(process.returncode in (0, 1) and len(process.stdout) <= 65536, "verifier unavailable")
    if expected:
        require(sha(verifier.read_bytes()) == expected, "verifier changed")
    result = json.loads(process.stdout, object_pairs_hook=unique_keys)
    require(result["source"] == digest == tree(root) and result["mode"] == mode, "stale result")
    require(result["status"] == ("pass" if not process.returncode else "fail"), "inconsistent result")
    checks = result["checks"]
    require(isinstance(checks, dict) and checks and all(type(v) is bool for v in checks.values()),
            "invalid check result")
    if process.returncode == 0:
        require((mode == "build" or set(required) <= checks.keys()) and all(checks.values()),
                "incomplete pass")
    else:
        require(not all(checks.values()), "missing failure evidence")
    return result


def safe_feedback(feedback):
    require(isinstance(feedback, str) and 0 < len(feedback) <= 1600 and
            not any(ord(c) < 32 for c in feedback), "unsafe feedback")


def review(delivery, root, verifier, required, artifact_dir, *, allow_rework, expected=None, guards=None):
    result = verify(root, verifier, "accept", required, expected=expected, guards=guards)
    if result["status"] == "pass":
        decision = "ready_for_acceptance"
    else:
        decision = "rework" if allow_rework else "not_accepted"
    report = dict(delivery=asdict(delivery), result=result, decision=decision)
    with (artifact_dir / "review.json").open("x") as f:
        json.dump(report, f, ensure_ascii=False, indent=2)
    return report


def rework_request(report, current):
    require(report["decision"] == "rework" and report["delivery"] == asdict(current), "stale target")
    feedback = report["result"]["feedback"]
    safe_feedback(feedback)
    key = sha(json.dumps(report["delivery"], sort_keys=True).encode())
    return dict(schema_version="gateway.task_command.v1", idempotency_key="gate-" + key[:32],
                target_artifact_id=current.artifact, expected_task_revision=current.revision,
                message=feedback)
