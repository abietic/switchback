import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch


ROOT = Path(__file__).resolve().parents[3]
SCRIPT = ROOT / "scripts/repository_workspace.py"
sys.path.insert(0, str(SCRIPT.parent))
from repository_workspace import git_environment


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
        return subprocess.check_output(["git", "-C", str(self.repo), *args], env=git_environment())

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

    def test_export_and_replay_ignore_host_git_settings(self):
        home = self.root / "other home"
        home.mkdir()
        (home / ".gitconfig").write_text("[core]\n  abbrev = invalid\n")
        # Stripping GIT_* alone would re-enable the user's default config.
        with patch.dict(os.environ, HOME=str(home), GIT_CONFIG_GLOBAL=os.devnull,
                        GIT_DIR=str(home / "wrong-repo")):
            self.assertEqual((self.prepare() / "source/tracked.txt").read_text(), "before\n")
            output = self.root / "replay"
            result = self.run_tool("replay", output, "--patch", str(self.patch), "--sha256", self.digest)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual((output / "source/tracked.txt").read_text(), "after\n")

    def assert_snapshot_preflight(self, text, root, baseline):
        first_block = text.split("```sh\n", 1)[1].split("\n```", 1)[0]
        lines = re.findall(r"^[ \t]*python3 -IB scripts/review-projects (.+)$", first_block, re.M)
        self.assertEqual(len(lines), 1)
        command = shlex.split(lines[0])
        self.assertEqual(command, ["preflight", "--snapshot", "$RUN_DIR/base", "--commit", "$base",
                                   "--source-sha256", "$digest", "--copy-label", "backend-mount"])

        def check(digest):
            values = {"$RUN_DIR/base": str(root / "base"), "$base": self.commit, "$digest": digest}
            return subprocess.run([sys.executable, "-IB", str(ROOT / "scripts/review-projects"),
                                   *(values.get(word, word) for word in command)],
                                  cwd=root, text=True, capture_output=True)

        verified = check(baseline["source_sha256"])
        self.assertEqual(verified.returncode, 0, verified.stderr)
        receipt = json.loads(verified.stdout)
        self.assertEqual(receipt["schema"], "switchback.repository-preflight.v1")
        self.assertEqual(receipt["copy"], "backend-mount")
        self.assertEqual(receipt["commit"], baseline["commit"])
        self.assertEqual(receipt["source_sha256"], baseline["source_sha256"])
        rejected = check("0" * 64)
        self.assertNotEqual(rejected.returncode, 0)
        self.assertEqual(rejected.stdout, "")
        self.assertIn("manifest differs from trusted identity", rejected.stderr)

    def test_published_examples_use_the_correct_tree_and_artifact_digests(self):
        # Use the documented flags but never evaluate shell text or accept paths from Markdown.
        for guide in ("guides/first-run.md", "runbooks/repository-coding.md"):
            with self.subTest(guide=guide):
                text = (ROOT / "docs" / guide).read_text(encoding="utf-8").replace("\\\n", " ")
                commands = [shlex.split(line) for line in re.findall(
                    r"^[ \t]*python3 (?:-B )?scripts/repository_workspace\.py (.+)$", text, re.M)]
                if guide.startswith("runbooks/"):
                    # Retrying just the config command must not turn an unset RUN_DIR into /base.
                    self.assertRegex(text, r'(?m)^[ \t]*SWITCHBACK_REPOSITORY_BUNDLE="\$\{RUN_DIR:\?[^}\n]*\}/base"'
                                           r'[ \t]+docker compose\b')
                self.assertEqual([cmd[0] for cmd in commands], ["prepare", "replay"])
                root = self.root / guide.split("/")[0]
                root.mkdir()
                values = {
                    ".": self.repo, "$TARGET_REPO": self.repo, "$base": self.commit,
                    "$work/base": root / "base", "$RUN_DIR/base": root / "base",
                    "$work/replay": root / "replay", "$RUN_DIR/replay": root / "replay",
                    "$DOWNLOADED_PATCH": self.patch, "$work/add.patch": self.patch,
                    "$ARTIFACT_SHA256": "sha256:" + self.digest, "sha256:$digest": "sha256:" + self.digest,
                }

                def invoke(command):
                    args = [word if re.fullmatch(r"--[a-z0-9-]+", word) else str(values[word])
                            for word in command[1:]]
                    return subprocess.run(["python3", "-B", str(SCRIPT), command[0], *args],
                                          cwd=root, text=True, capture_output=True)

                prepared = invoke(commands[0])
                self.assertEqual(prepared.returncode, 0, prepared.stderr)
                baseline = json.loads((root / "base/manifest.json").read_text())
                self.assertEqual(json.loads(prepared.stdout), baseline)
                self.assertEqual(baseline["schema"], "switchback.repository-snapshot.v1")
                self.assertNotIn("patch_sha256", baseline)
                duplicate = invoke(commands[0])
                self.assertNotEqual(duplicate.returncode, 0)
                self.assertEqual(duplicate.stdout, "")
                self.assertEqual(json.loads((root / "base/manifest.json").read_text()), baseline)
                if guide.startswith("runbooks/"):
                    self.assert_snapshot_preflight(text, root, baseline)
                    values["$source_digest"] = "0" * 64
                    rejected = invoke(commands[1])
                    self.assertNotEqual(rejected.returncode, 0)
                    self.assertIn("source tree SHA-256 mismatch", rejected.stderr)
                    self.assertFalse((root / "replay").exists())
                values["$source_digest"] = baseline["source_sha256"]
                # stdout from prepare can still be present when replay fails.
                digest_arg = commands[1][commands[1].index("--sha256") + 1]
                expected = values[digest_arg]
                values[digest_arg] = "sha256:" + "0" * 64
                mismatch = invoke(commands[1])
                self.assertEqual(mismatch.returncode, 1)
                self.assertEqual(mismatch.stdout, "")
                self.assertIn("Artifact SHA-256 mismatch", mismatch.stderr)
                self.assertFalse((root / "replay").exists())
                values[digest_arg] = expected
                replayed = invoke(commands[1])
                self.assertEqual(replayed.returncode, 0, replayed.stderr)
                self.assertEqual((root / "base/source/tracked.txt").read_text(), "before\n")
                self.assertEqual((root / "replay/source/tracked.txt").read_text(), "after\n")
                replay = json.loads((root / "replay/manifest.json").read_text())
                self.assertEqual(json.loads(replayed.stdout), replay)
                self.assertEqual(replay["schema"], "switchback.repository-replay.v1")
                self.assertEqual(replay["commit"], baseline["commit"])
                self.assertEqual(replay["source_sha256"], baseline["source_sha256"])
                self.assertEqual(replay["patch_sha256"], values["$ARTIFACT_SHA256"])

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

    def test_expect_source_sha256_accepts_matching_digest_for_prepare_and_replay(self):
        prepared = self.prepare()
        source_digest = json.loads((prepared / "manifest.json").read_text())["source_sha256"]

        guarded_prepare = self.root / "guarded-prepared"
        result = self.run_tool("prepare", guarded_prepare,
                               "--expect-source-sha256", source_digest)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads((guarded_prepare / "manifest.json").read_text())["source_sha256"],
                         source_digest)

        replay = self.root / "guarded-replay"
        result = self.run_tool("replay", replay, "--patch", str(self.patch),
                               "--sha256", self.digest,
                               "--expect-source-sha256", source_digest)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((replay / "source/tracked.txt").read_text(), "after\n")

    def test_expect_source_sha256_rejects_mismatch_for_prepare_and_replay(self):
        self.prepare()
        for action, extra in (
            ("prepare", ()),
            ("replay", ("--patch", str(self.root / "missing.patch"), "--sha256", self.digest)),
        ):
            output = self.root / f"mismatched-{action}"
            result = self.run_tool(action, output, *extra,
                                   "--expect-source-sha256", "0" * 64)
            self.assertNotEqual(result.returncode, 0, (action, result.stdout, result.stderr))
            self.assertIn("source tree SHA-256 mismatch", result.stderr)
            self.assertFalse(output.exists(), action)

    def test_expect_source_sha256_rejects_malformed_digest_for_prepare_and_replay(self):
        self.prepare()
        for label, digest in (
            ("prefix", "sha256:" + "0" * 64),
            ("uppercase", "A" * 64),
            ("short", "0" * 63),
        ):
            for action, extra in (
                ("prepare", ()),
                ("replay", ("--patch", str(self.patch), "--sha256", self.digest)),
            ):
                output = self.root / f"malformed-{label}-{action}"
                result = self.run_tool(action, output, *extra,
                                       "--expect-source-sha256", digest)
                self.assertNotEqual(result.returncode, 0,
                                    (label, action, result.stdout, result.stderr))
                self.assertIn("bare lowercase 64-hex digest", result.stderr)
                self.assertFalse(output.exists(), (label, action))


if __name__ == "__main__":
    unittest.main()
