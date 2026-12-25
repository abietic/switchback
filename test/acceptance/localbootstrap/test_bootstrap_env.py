"""Exercise local initialization and the Assistant key checks without Docker or a model."""
import os
from pathlib import Path
import shutil
import stat
import subprocess
import tempfile
import unittest


REPO = Path(__file__).resolve().parents[3]
KIMI = "SWITCHBACK_KIMI_KEY_FILE"
DEEPSEEK = "SWITCHBACK_DEEPSEEK_KEY_FILE"
MARKER = b"test-only-provider-content\n"


class BootstrapTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory(prefix="bootstrap test ")
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve()
        self.env = self.root / "deploy/local/.env"
        self.env.parent.mkdir(parents=True)
        shutil.copy(REPO / "deploy/local/bootstrap-env.sh", self.env.parent)
        shutil.copy(REPO / "Makefile", self.root)
        self.provider = self.root / ".switchback/local/provider"
        self.provider.mkdir(parents=True)
        self.kimi = self.provider / "kimi.key"
        self.deepseek = self.provider / "deepseek.key"
        docker = self.root / "docker"
        docker.write_text("#!/bin/sh\ntouch docker-ran\nexit 42\n")
        docker.chmod(0o700)

    def bootstrap(self, target="local-env", blocked=None):
        result = subprocess.run(
            ["make", target], cwd=self.root, capture_output=True, timeout=15,
            env={"PATH": str(self.root) + os.pathsep + os.environ["PATH"]},
        )
        output = result.stdout + result.stderr
        self.assertNotIn(MARKER.strip(), output)
        self.assertFalse((self.root / "docker-ran").exists())
        if blocked:
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(blocked.encode(), result.stderr)
            self.assertIn(b"deploy/local/.env", result.stderr)
        else:
            self.assertEqual(result.returncode, 0, output)
        return self.env.read_text() if self.env.exists() else ""

    def test_fresh_install_then_repeat_after_populating_keys(self):
        self.provider.rmdir()
        config = self.bootstrap()
        for name, path in [(KIMI, self.kimi), (DEEPSEEK, self.deepseek)]:
            self.assertIn(f"{name}={path}\n", config)
            self.assertEqual(path.read_bytes(), b"")
            self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o600)
            path.write_bytes(MARKER)
        self.assertEqual(self.bootstrap(), config)
        for path in (self.kimi, self.deepseek):
            self.assertEqual(path.read_bytes(), MARKER)

    def test_empty_placeholders_are_not_enough_to_launch_assistant(self):
        self.bootstrap()
        called = self.root / "proxy-started"
        proxy = self.root / "litellm"
        proxy.write_text("#!/bin/sh\ntouch proxy-started\n")
        proxy.chmod(0o700)
        env = {
            "PATH": str(self.root) + os.pathsep + os.defpath,
            "SWITCHBACK_ASSISTANT_KIMI_CODE_API_KEY_FILE": str(self.kimi),
            "SWITCHBACK_ASSISTANT_DEEPSEEK_API_KEY_FILE": str(self.deepseek),
        }
        entrypoint = REPO / "images/assistant-litellm/entrypoint.sh"
        for kimi, deepseek in ((b"", b""), (MARKER, b""), (b"", MARKER), (MARKER, MARKER)):
            with self.subTest(kimi_present=bool(kimi), deepseek_present=bool(deepseek)):
                self.kimi.write_bytes(kimi)
                self.deepseek.write_bytes(deepseek)
                result = subprocess.run(["sh", str(entrypoint)], env=env, cwd=self.root,
                                        capture_output=True, timeout=10)
                self.assertNotIn(MARKER.strip(), result.stdout + result.stderr)
                self.assertEqual(result.returncode == 0, bool(kimi and deepseek))
                self.assertEqual(called.exists(), bool(kimi and deepseek))

    def test_lost_env_does_not_erase_or_silently_adopt_existing_keys(self):
        for path in (self.kimi, self.deepseek):
            path.write_bytes(MARKER)
        config = self.bootstrap("local-config", blocked=KIMI)
        for path in (self.kimi, self.deepseek):
            self.assertEqual(path.read_bytes(), MARKER)
        self.assertNotIn(KIMI + "=", config)
        self.assertNotIn(DEEPSEEK + "=", config)
        # The operator can explicitly authorize these paths and retry.
        with self.env.open("a") as stream:
            stream.write(f"{KIMI}={self.kimi}\n{DEEPSEEK}={self.deepseek}\n")
        self.assertIn("SWITCHBACK_POSTGRES_PASSWORD=", self.bootstrap())

    def test_missing_second_setting_blocks_startup_without_partial_edits(self):
        self.deepseek.write_bytes(MARKER)
        self.env.write_text("EXISTING=unchanged\n")
        config = self.bootstrap("local-up", blocked=DEEPSEEK)
        self.assertEqual(self.deepseek.read_bytes(), MARKER)
        self.assertEqual(config, "EXISTING=unchanged\n")
        self.assertFalse(self.kimi.exists())

    def test_explicit_paths_win_without_adopting_other_files(self):
        for path in (self.kimi, self.deepseek):
            path.write_bytes(MARKER)
        self.env.write_text(f"{KIMI}=/operator/kimi.key\n{DEEPSEEK}=/operator/deepseek.key\n")
        config = self.bootstrap()
        self.assertIn(f"{KIMI}=/operator/kimi.key\n", config)
        self.assertIn(f"{DEEPSEEK}=/operator/deepseek.key\n", config)
        self.assertEqual(self.bootstrap(), config)
        for path in (self.kimi, self.deepseek):
            self.assertEqual(path.read_bytes(), MARKER)

    def test_real_provider_requires_explicit_keys_before_docker(self):
        scripts = self.root / "scripts"
        scripts.mkdir()
        driver = Path(shutil.copy(REPO / "scripts/run-real-provider-acceptance", scripts))
        fixture = self.root / "test/fixtures/m1/real-provider/fixture.txt"
        fixture.parent.mkdir(parents=True)
        fixture.write_text("test")
        for path in (self.kimi, self.deepseek):
            path.write_bytes(MARKER)
            path.chmod(0o600)
        for mode, keys, missing in (
            ("success", {}, KIMI),
            ("success", {KIMI: self.kimi}, DEEPSEEK),
            ("recovery", {}, DEEPSEEK),
            ("success", {KIMI: self.kimi, DEEPSEEK: self.deepseek}, None),
            ("recovery", {DEEPSEEK: self.deepseek}, None),
            ("invalid-credential", {}, None),
        ):
            with self.subTest(mode=mode, keys=list(keys)):
                called = self.root / "docker-ran"
                called.unlink(missing_ok=True)
                env = dict(keys, SWITCHBACK_REAL_PROVIDER_MODE=mode,
                           PATH=str(self.root) + os.pathsep + os.defpath)
                run = subprocess.run([driver], cwd=self.root, capture_output=True, env=env, timeout=10)
                self.assertNotIn(MARKER.strip(), run.stderr + run.stdout)
                if missing:
                    self.assertNotEqual(run.returncode, 0)
                    self.assertIn(missing.encode(), run.stderr)
                    self.assertFalse(called.exists())
                else:
                    self.assertEqual(run.returncode, 42, run.stderr)  # Stop at the Docker stub.
                    self.assertTrue(called.exists())

    def test_recovery_rejects_missing_key_before_starting_database(self):
        script = Path(shutil.copy(REPO / "scripts/run-runtime-recovery-acceptance", self.root))
        run = subprocess.run([script], cwd=self.root, capture_output=True, timeout=10,
                             env={"PATH": str(self.root) + os.pathsep + os.defpath})
        self.assertNotEqual(run.returncode, 0)
        self.assertIn(DEEPSEEK.encode(), run.stderr)
        self.assertFalse((self.root / "docker-ran").exists())
        self.assertFalse((self.root / "runtime-data").exists())

    def test_provider_rejects_invalid_key_files_without_echoing_paths(self):
        script = Path(shutil.copy(REPO / "scripts/run-real-provider-acceptance", self.root))
        self.kimi.touch(mode=0o600)
        self.deepseek.write_bytes(MARKER)
        self.deepseek.chmod(0o644)
        for path in (self.kimi, self.deepseek, self.root / "missing.key", "relative.key"):
            with self.subTest(filename=Path(path).name):
                env = {DEEPSEEK: str(path), "SWITCHBACK_REAL_PROVIDER_MODE": "recovery",
                       "PATH": str(self.root) + os.pathsep + os.defpath}
                run = subprocess.run([script], cwd=self.root, env=env, capture_output=True, timeout=10)
                self.assertNotEqual(run.returncode, 0)
                self.assertIn(DEEPSEEK.encode(), run.stderr)
                self.assertNotIn(str(path).encode(), run.stderr + run.stdout)
                self.assertNotIn(MARKER.strip(), run.stderr + run.stdout)
                self.assertFalse((self.root / "docker-ran").exists())

    def test_explicit_last_line_without_newline_survives_appends(self):
        self.kimi.write_bytes(MARKER)
        self.env.write_text(f"{KIMI}={self.kimi}")
        config = self.bootstrap()
        self.assertIn(f"{KIMI}={self.kimi}\n", config)
        self.assertIn(f"{DEEPSEEK}={self.deepseek}\n", config)
        self.assertEqual(self.kimi.read_bytes(), MARKER)
        self.assertEqual(self.bootstrap(), config)

    def test_existing_empty_file_is_reused_without_opening_for_write(self):
        self.kimi.touch(mode=0o400)
        os.utime(self.kimi, (1000, 1000))
        self.assertIn(f"{KIMI}={self.kimi}\n", self.bootstrap())
        self.assertEqual(self.kimi.stat().st_mtime, 1000)
        self.assertEqual(stat.S_IMODE(self.kimi.stat().st_mode), 0o400)

    def test_never_follow_a_fallback_symlink(self):
        outside = self.root / "outside"
        self.kimi.symlink_to(outside)
        self.bootstrap(blocked=KIMI)
        self.assertFalse(outside.exists())
        outside.write_bytes(MARKER)
        self.bootstrap(blocked=KIMI)
        self.assertEqual(outside.read_bytes(), MARKER)
        self.assertTrue(self.kimi.is_symlink())

    def test_late_file_is_not_taken_as_a_new_placeholder(self):
        self.env.write_text("EXISTING=unchanged\n")
        # Simulate a file appearing during the generation of other settings.
        openssl = self.root / "openssl"
        openssl.write_text(
            "#!/bin/sh\n"
            "printf 'test-only-provider-content\\n' > .switchback/local/provider/kimi.key\n"
            "printf 'generated-test-value\\n'\n"
        )
        openssl.chmod(0o700)
        config = self.bootstrap(blocked=KIMI)
        self.assertEqual(self.kimi.read_bytes(), MARKER)
        self.assertNotIn(KIMI + "=", config)

    def test_reject_non_regular_fallback(self):
        self.deepseek.mkdir()
        self.bootstrap(blocked=DEEPSEEK)
        self.assertTrue(self.deepseek.is_dir())
