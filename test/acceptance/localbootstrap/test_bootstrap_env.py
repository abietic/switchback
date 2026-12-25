"""Exercise local initialization and the Assistant key checks without Docker or a model."""
import json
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
        shutil.copy(REPO / "deploy/local/provider-files.py", self.env.parent)
        shutil.copy(REPO / "Makefile", self.root)
        self.provider = self.root / ".switchback/local/provider"
        self.provider.mkdir(parents=True)
        self.kimi = self.provider / "kimi.key"
        self.deepseek = self.provider / "deepseek.key"
        docker = self.root / "docker"
        docker.write_text('#!/bin/sh\nif [ "$*" = "compose version" ]; then exit 0; fi\ntouch docker-ran\nexit 42\n')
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

    def assert_path(self, config, name, path):
        value, = [line.split("=", 1)[1] for line in config.splitlines() if line.startswith(name + "=")]
        if value.startswith('"'):
            value = json.loads(value).replace("$$", "$")
        self.assertEqual(value, str(path))

    def test_fresh_install_then_repeat_after_populating_keys(self):
        self.provider.rmdir()
        config = self.bootstrap()
        for name, path in [(KIMI, self.kimi), (DEEPSEEK, self.deepseek)]:
            self.assert_path(config, name, path)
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
            "PATH": str(self.root) + os.pathsep + os.environ["PATH"],
            "SWITCHBACK_ASSISTANT_KIMI_CODE_API_KEY_FILE": str(self.kimi),
            "SWITCHBACK_ASSISTANT_DEEPSEEK_API_KEY_FILE": str(self.deepseek),
        }
        entrypoint = REPO / "images/assistant-litellm/entrypoint.sh"
        for kimi, deepseek, rejected in (
                (b"", b"", b"Kimi"), (MARKER, b"", b"DeepSeek"), (b"", MARKER, b"Kimi"),
                (b" \t\n", MARKER, b"Kimi"), (MARKER, b"\n", b"DeepSeek"),
                (MARKER + b"\n", MARKER, b"Kimi"), (MARKER, MARKER + b"second", b"DeepSeek"),
                (MARKER, b"key\r\n", b"DeepSeek"), (b"key\x00", MARKER, b"Kimi"),
                (b" " + MARKER, MARKER, b"Kimi"), (MARKER, "\u3000".encode(), b"DeepSeek"),
                (b"x" * 4097, MARKER, b"Kimi"), (b"x" * 4096, MARKER, None), (MARKER, MARKER, None)):
            with self.subTest(kimi=repr(kimi[:32]), deepseek=repr(deepseek[:32])):
                called.unlink(missing_ok=True)
                self.kimi.write_bytes(kimi)
                self.deepseek.write_bytes(deepseek)
                check = subprocess.run(["sh", str(entrypoint), "--check-keys"], env=env, cwd=self.root,
                                       capture_output=True, timeout=10)
                self.assertEqual(check.returncode == 0, rejected is None)
                self.assertFalse(called.exists())
                self.assertEqual(check.stdout, b"")
                self.assertNotIn(MARKER.strip(), check.stderr)
                result = subprocess.run(["sh", str(entrypoint)], env=env, cwd=self.root,
                                        capture_output=True, timeout=10)
                self.assertNotIn(MARKER.strip(), result.stdout + result.stderr)
                self.assertEqual(result.returncode == 0, rejected is None)
                self.assertEqual(called.exists(), rejected is None)
                if rejected:
                    self.assertIn(rejected, result.stderr)
                    self.assertIn(rejected, check.stderr)

    def test_proxy_gets_distinct_file_values_instead_of_inherited_keys(self):
        self.bootstrap()
        self.kimi.write_bytes(b"kimi-test=$a\n")
        self.deepseek.write_bytes(b"deepseek-test=$b")
        proxy = self.root / "litellm"
        proxy.write_text("""#!/bin/sh
set -eu
test "$SWITCHBACK_ASSISTANT_KIMI_CODE_API_KEY" = 'kimi-test=$a'
test "$SWITCHBACK_ASSISTANT_DEEPSEEK_API_KEY" = 'deepseek-test=$b'
touch proxy-started
""")
        proxy.chmod(0o700)
        env = {
            "PATH": str(self.root) + os.pathsep + os.environ["PATH"],
            "SWITCHBACK_ASSISTANT_KIMI_CODE_API_KEY_FILE": str(self.kimi),
            "SWITCHBACK_ASSISTANT_DEEPSEEK_API_KEY_FILE": str(self.deepseek),
            "SWITCHBACK_ASSISTANT_KIMI_CODE_API_KEY": "inherited-kimi",
            "SWITCHBACK_ASSISTANT_DEEPSEEK_API_KEY": "inherited-deepseek",
        }
        result = subprocess.run(["sh", str(REPO / "images/assistant-litellm/entrypoint.sh")],
                                env=env, cwd=self.root, capture_output=True, timeout=10)
        self.assertEqual(result.returncode, 0)
        self.assertTrue((self.root / "proxy-started").is_file())
        self.assertFalse(result.stdout or result.stderr)

    def test_recording_preflight_stops_before_guest_or_evidence_creation(self):
        output = self.root / "recording"
        cmd = [REPO / "scripts/run-yhc-report-review-browser", output, self.root / "docker",
               "demo", "/guest/runner", self.root / "missing.mjs"]
        for args, reason in [(["--output-parent", "/tmp"], b"--output-parent"),
                             (["--output-parent=/var/lib/switchback-engine"], b"LIMA_HOME")]:
            result = subprocess.run(cmd + args, cwd=self.root, capture_output=True, timeout=10,
                                    env={"PATH": os.defpath, "HOME": str(self.root)})
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(reason, result.stderr)
            self.assertFalse(output.exists())
            self.assertFalse((self.root / "docker-ran").exists())

    def test_missing_compose_plugin_does_not_initialize_or_build(self):
        (self.root / "docker").write_text("#!/bin/sh\nexit 125\n")
        for target in ("local-config", "local-up", "local-repository-up"):
            with self.subTest(target=target):
                self.bootstrap(target, blocked="docker compose version")
                self.assertFalse(self.env.exists())
                self.assertFalse(self.kimi.exists())
                self.assertFalse(self.deepseek.exists())

    def test_compose_interpolation_characters_are_escaped_in_generated_paths(self):
        directory = self.root / 'checkout #1 $VAR "quoted"'
        shutil.copytree(self.env.parent, directory / "deploy/local")
        subprocess.run(["sh", "deploy/local/bootstrap-env.sh"], check=True, cwd=directory,
                       capture_output=True, timeout=15)
        config = (directory / "deploy/local/.env").read_text()
        data = directory / ".switchback/local"
        self.assertIn('checkout #1 $$VAR \\"quoted\\"/', config)
        self.assert_path(config, "SWITCHBACK_HOST_DATA_ROOT", data)
        self.assert_path(config, KIMI, data / "provider/kimi.key")
        self.assert_path(config, DEEPSEEK, data / "provider/deepseek.key")

    def test_local_up_checks_effective_files_before_building(self):
        self.bootstrap()
        self.kimi.write_bytes(MARKER)
        self.deepseek.write_bytes(MARKER)
        docker = self.root / "docker"
        docker.write_text(
            '#!/bin/sh\ncase "$*" in\n'
            '  "compose version"|*"config --quiet") exit 0 ;;\n'
            '  *"config --format json --no-path-resolution") cat overrides; exit "$(cat status)" ;;\n'
            '  *) touch docker-ran; exit 42 ;;\nesac\n'
        )
        override = self.root / "shell override = #1"
        settings = self.root / "overrides"
        def mount(provider, path):
            return {"target": f"/run/switchback-provider/{provider}.key", "type": "bind",
                    "read_only": True, "source": str(path).replace("$", "$$")}

        def configure(second):
            settings.write_text(json.dumps({"other": MARKER.decode(), "services": {
                "assistant-litellm": {"volumes": [mount("kimi", self.kimi), mount("deepseek", override)]},
                "switchback-backend": {"volumes": [mount("kimi", self.kimi), second]},
            }}))

        configure(mount("deepseek", override))
        status = self.root / "status"
        status.write_text("0")
        self.bootstrap("local-up", blocked=DEEPSEEK)
        override.touch()
        self.bootstrap("local-up", blocked=DEEPSEEK)
        override.unlink()
        override.symlink_to(self.deepseek)
        self.bootstrap("local-up", blocked=DEEPSEEK)
        override.unlink()
        override.write_bytes(MARKER)
        for mode in (0o000, 0o200, 0o640, 0o604):
            override.chmod(mode)
            self.bootstrap("local-up", blocked=DEEPSEEK)
        override.chmod(0o600)
        override.write_bytes(b"x" * 4097)
        self.bootstrap("local-up", blocked=DEEPSEEK)
        override.write_bytes(MARKER)
        override.chmod(0o400)
        self.bootstrap("local-key-check")
        result = subprocess.run(["python3", "-I", "-B", "deploy/local/provider-files.py", "--source", DEEPSEEK],
                                cwd=self.root, env={"PATH": str(self.root) + os.pathsep + os.environ["PATH"]},
                                capture_output=True, timeout=10, check=True)
        self.assertEqual(result.stdout, os.fsencode(override) + b"\n")
        self.assertNotIn(MARKER.strip(), result.stderr)
        self.assertNotIn(os.fsencode(override), result.stderr)
        configure(mount("deepseek", self.deepseek))
        self.bootstrap("local-up", blocked=DEEPSEEK)
        configure(dict(mount("deepseek", override), read_only=False))
        self.bootstrap("local-up", blocked=DEEPSEEK)
        # Even complete-looking output from a failed Compose process must block startup.
        configure(mount("deepseek", override))
        status.write_text("1")
        self.bootstrap("local-up", blocked="config --format json")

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

    def test_compose_assignment_syntax_does_not_duplicate_operator_settings(self):
        original = (f"export {KIMI}='/operator/kimi.key'\n"
                    f"  {DEEPSEEK} = '/operator/deepseek.key'\n"
                    "  SWITCHBACK_ASSISTANT_LITELLM_PROXY_KEY = keep\n"
                    "SWITCHBACK_GRAFANA_PASSWORD: preserve\n")
        self.env.write_text(original)
        self.assertTrue(self.bootstrap() == original, "operator settings changed")
        self.assertFalse(self.kimi.exists())
        self.assertFalse(self.deepseek.exists())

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
        self.assert_path(config, DEEPSEEK, self.deepseek)
        self.assertEqual(self.kimi.read_bytes(), MARKER)
        self.assertEqual(self.bootstrap(), config)

    def test_existing_empty_file_is_reused_without_opening_for_write(self):
        self.kimi.touch(mode=0o400)
        os.utime(self.kimi, (1000, 1000))
        self.assert_path(self.bootstrap(), KIMI, self.kimi)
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
