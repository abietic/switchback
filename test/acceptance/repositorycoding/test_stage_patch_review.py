import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


SCRIPT = Path(__file__).resolve().parents[3] / "scripts/stage-patch-review"


class StagePatchReviewTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.dest = self.root / "trusted"
        self.dest.mkdir()
        self.receipt = self.root / "result.json"
        self.output = self.dest / "patch-1.json"
        patch = b"offline fixture\n"
        sha = hashlib.sha256(patch).hexdigest()
        (self.root / "delivery.patch").write_bytes(patch)
        self.host = dict(task="task-1", worker_run="run-1", task_revision=4, artifact="patch-1",
                         patch_sha256="sha256:" + sha, base="git-" + "a" * 40,
                         state="delivered", post_apply_sha256="b" * 64)
        self.manifest = dict(schema="switchback.repository-replay.v1", commit="a" * 40,
                             source_sha256="c" * 64, patch_sha256="sha256:" + sha)
        req = dict(schema_version="argus.patch_review_request.v1alpha1", task_id="task-1",
                   task_revision=4, worker_run_id="run-1", artifact_id="patch-1",
                   artifact_sha256=sha, base_commit="a" * 40, base_source_sha256="c" * 64, source_sha256="b" * 64)
        self.result = dict(schema_version="argus.patch_review_result.v1alpha1", request=req, policy_sha256="d" * 64)
        self.encode()

    def encode(self):
        self.receipt.write_bytes(json.dumps(self.result, separators=(",", ":")).encode() + b"\n")

    def invoke(self, pin=None):
        (self.root / "review.json").write_text(json.dumps(self.host))
        (self.root / "manifest.json").write_text(json.dumps(self.manifest))
        sha = pin or hashlib.sha256(self.receipt.read_bytes()).hexdigest()
        return subprocess.run([sys.executable, str(SCRIPT), "--delivery", str(self.root),
                               "--result", str(self.receipt), "--directory", str(self.dest),
                               "--result-sha256", sha, "--policy-sha256", "d" * 64], capture_output=True)

    def test_exact_bytes_replay_and_no_replacement(self):
        self.assertEqual(self.invoke().returncode, 0)
        original = self.output.read_bytes()
        self.assertEqual(json.loads(original)["result"].encode(), self.receipt.read_bytes())
        self.assertEqual(self.invoke().returncode, 0)
        self.result["assessment"] = "inconclusive"
        self.encode()
        self.assertNotEqual(self.invoke().returncode, 0)
        self.assertEqual(self.output.read_bytes(), original)
        self.assertEqual(list(self.dest.iterdir()), [self.output])

    def test_pre_and_post_are_not_interchangeable(self):
        self.manifest["source_sha256"] = self.host["post_apply_sha256"]
        self.assertNotEqual(self.invoke().returncode, 0)
        self.manifest["source_sha256"] = "c" * 64
        self.host["post_apply_sha256"] = "c" * 64
        self.assertNotEqual(self.invoke().returncode, 0)
        self.assertFalse(self.output.exists())

    def test_wrong_pins_changed_patch_and_wrong_revision(self):
        self.assertNotEqual(self.invoke("f" * 64).returncode, 0)
        self.host["task_revision"] = 7
        self.assertNotEqual(self.invoke().returncode, 0)
        self.host["task_revision"] = 4
        (self.root / "delivery.patch").write_bytes(b"changed")
        self.assertNotEqual(self.invoke().returncode, 0)
        self.assertFalse(self.output.exists())

    def test_untrusted_target_and_missing_lf(self):
        self.receipt.write_bytes(self.receipt.read_bytes().rstrip())
        self.assertNotEqual(self.invoke().returncode, 0)
        self.result["request"]["artifact_id"] = self.host["artifact"] = "../outside"
        self.encode()
        self.assertNotEqual(self.invoke().returncode, 0)
        self.assertFalse((self.root / "outside.json").exists())
        self.assertEqual(list(self.dest.iterdir()), [])

    def test_refuses_symlinked_evidence(self):
        copy = self.root / "actual"
        self.receipt.rename(copy)
        self.receipt.symlink_to(copy)
        self.assertNotEqual(self.invoke().returncode, 0)
        self.assertEqual(list(self.dest.iterdir()), [])
