import hashlib
from pathlib import Path
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[3]
SCRIPT = ROOT / "scripts/repository_workspace.py"


class RepositoryWorkspaceTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)
        self.repo = self.root / "repo"
        self.repo.mkdir()
        self.git("init", "-q")
        self.write("tracked.txt", "before\n")
        self.git("add", "tracked.txt")
        self.git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
                 "commit", "-qm", "base")
        self.commit = self.git("rev-parse", "HEAD")
        self.write("tracked.txt", "after\n")
        self.patch = self.root / "change.patch"
        self.patch.write_bytes(self.git_bytes("diff", "--binary"))
        self.digest = hashlib.sha256(self.patch.read_bytes()).hexdigest()

    def tearDown(self):
        self.tmp.cleanup()

    def git(self, *args):
        return self.git_bytes(*args).decode().strip()

    def git_bytes(self, *args):
        return subprocess.check_output(["git", "-C", str(self.repo), *args])

    def write(self, name, content):
        (self.repo / name).write_text(content)

    def run_tool(self, action, output, *extra):
        return subprocess.run(
            ["python3", str(SCRIPT), action, "--repo", str(self.repo),
             "--commit", self.commit, "--output", str(output), *extra],
            text=True, capture_output=True, check=False,
        )

    def prepare(self):
        output = self.root / "prepared"
        result = self.run_tool("prepare", output)
        self.assertEqual(result.returncode, 0, result.stderr)
        return output

    def test_prepare_and_replay_accept_artifact_and_legacy_digests(self):
        self.prepare()
        for label, digest in (("canonical", "sha256:" + self.digest), ("legacy", self.digest)):
            output = self.root / label
            result = self.run_tool("replay", output, "--patch", str(self.patch),
                                   "--sha256", digest)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual((output / "source/tracked.txt").read_text(), "after\n")
            self.assertEqual((output / "manifest.json").read_text().count(digest), 1)

    def test_replay_rejects_malformed_prefix_and_mismatch(self):
        self.prepare()
        for label, digest in (
            ("missing-colon", "sha256" + self.digest),
            ("wrong-prefix", "sha512:" + self.digest),
            ("uppercase-prefix", "SHA256:" + self.digest),
            ("uppercase-digest", "sha256:" + self.digest.upper()),
            ("mismatch", "sha256:" + "0" * 64),
        ):
            output = self.root / label
            result = self.run_tool("replay", output, "--patch", str(self.patch),
                                   "--sha256", digest)
            self.assertNotEqual(result.returncode, 0, (label, result.stdout, result.stderr))
            self.assertFalse(output.exists(), label)


if __name__ == "__main__":
    unittest.main()
