import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[3] / "scripts"))
import repository_candidate as candidate


class ReleaseTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.repo = self.root / "repo"
        self.repo.mkdir()
        self.git("init", "-q")
        self.git("config", "user.name", "Fixture")
        self.git("config", "user.email", "fixture@example.invalid")
        self.file = self.repo / "tool"
        self.file.write_text("before\n")
        self.git("add", "tool")
        self.git("commit", "-qm", "base")
        self.base = self.head()
        self.file.write_text("after\n")
        self.file.chmod(0o755)
        self.git("add", "tool")
        self.frozen = self.root / "delivery.patch"
        self.frozen.write_bytes(self.git("diff", "--cached", "--binary"))
        self.git("commit", "-qm", "candidate")
        self.commit = self.head()
        self.receipt = {"task": "task-a", "artifact": "artifact-patch-b", "worker_run": "worker-run-c",
                        "base": "git-" + self.base, "state": "completed",
                        "patch_sha256": "sha256:" + hashlib.sha256(self.frozen.read_bytes()).hexdigest()}
        self.accepted = self.root / "accepted.json"
        self.accepted.write_text(json.dumps(self.receipt))
        self.run = self.root / "run"
        self.output = self.root / "candidate"
        self.check_args = SimpleNamespace(receipt=self.accepted, command=["--", "test", "-x", "tool"],
                                          image="sha256:" + "a" * 64, output=self.run, repo=self.repo,
                                          patch=self.frozen)
        self.promote_args = SimpleNamespace(accepted=self.accepted, retest=self.run / "retest.json",
                                            output=self.output, repo=self.repo, commit=self.commit)

    def git(self, *args):
        return subprocess.check_output(["git", "-C", str(self.repo), *args], env=candidate.workspace.git_environment())

    def head(self):
        return self.git("rev-parse", "HEAD").decode().strip()

    def replay(self):
        def probe(_image, command, archive, _log):
            self.assertEqual(command, ["test", "-x", "tool"])
            with tarfile.open(fileobj=archive) as tar:
                tool = tar.getmember("tool")
                self.assertEqual(tool.mode, 0o755)
                self.assertEqual(tar.extractfile(tool).read(), b"after\n")
        with patch.object(candidate, "offline_test", side_effect=probe):
            candidate.retest(self.check_args)

    def test_promotes_exact_tree_and_preserves_existing_output(self):
        self.file.write_text("uncommitted content\n")
        self.replay()
        candidate.promote(self.promote_args)
        self.assertEqual((self.output / "snapshot/source/tool").read_text(), "after\n")
        self.assertEqual(candidate.read(self.output / "promotion.json")["commit"], self.commit)
        source = self.output / "snapshot/source"
        digest = candidate.read(self.output / "promotion.json")["source_sha256"]
        self.assertEqual(candidate.source_digest(source), digest)
        (source / "tool").chmod(0o644)
        self.assertNotEqual(candidate.source_digest(source), digest)
        with self.assertRaises(FileExistsError):
            candidate.promote(self.promote_args)

    def test_rejects_different_task_digest_and_unaccepted_delivery(self):
        self.replay()
        for changes in ({"task": "task-other"}, {"worker_run": "worker-run-other"},
                        {"artifact": "artifact-patch-other"}, {"patch_sha256": "b" * 64}, {"state": "delivered"}):
            with self.subTest(changes=changes):
                self.accepted.write_text(json.dumps({**self.receipt, **changes}))
                with self.assertRaises(ValueError):
                    candidate.promote(self.promote_args)
                self.assertFalse(self.output.exists())

    def test_rejects_extra_file_in_candidate_and_different_parent(self):
        self.replay()
        (self.repo / "extra").write_text("not in patch\n")
        self.git("add", "extra")
        self.git("commit", "--amend", "-qm", "unreviewed addition")
        self.promote_args.commit = self.head()
        with self.assertRaisesRegex(ValueError, "tree differs"):
            candidate.promote(self.promote_args)
        self.assertFalse(self.output.exists())
        self.git("commit", "--allow-empty", "-qm", "later commit")
        self.promote_args.commit = self.head()
        with self.assertRaisesRegex(ValueError, "direct child"):
            candidate.promote(self.promote_args)

    def test_failure_retains_log_without_creating_a_success_receipt(self):
        with patch.object(candidate, "offline_test", side_effect=subprocess.CalledProcessError(1, "test")):
            with self.assertRaises(subprocess.CalledProcessError):
                candidate.retest(self.check_args)
        self.assertTrue((self.run / "test.log").exists())
        self.assertFalse((self.run / "retest.json").exists())

    def test_corrupt_input_cannot_reach_test_execution(self):
        self.frozen.write_bytes(b"changed after delivery")
        with patch.object(candidate, "offline_test") as runner:
            with self.assertRaises(subprocess.CalledProcessError):
                candidate.retest(self.check_args)
            runner.assert_not_called()
        self.assertFalse((self.run / "retest.json").exists())


if __name__ == "__main__":
    unittest.main()
