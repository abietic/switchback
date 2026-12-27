import copy
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[3]
CLI = ROOT / "scripts/subscription-workbench-preflight"
HEX = "a" * 64


class PreflightTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        (self.root / "release/migrations").mkdir(parents=True)
        (self.root / "release/migrations/000041_one.sql").write_text("-- synthetic\n")
        self.target = self.write("target.json", {
            "schema": "switchback.subscription-workbench-target.v1", "target_id": "desk-a",
            "engine_kind": "linux", "docker_context": "desk-a", "engine_id": "engine-a"})
        self.release = self.write("release.json", {
            "schema": "switchback.subscription-workbench-release.v1", "target_id": "desk-a",
            "images": {name: {"id": "sha256:" + HEX, "revision": "rev-41"}
                       for name in ("backend", "worker", "web")}})
        self.base = {
            "schema": "switchback.subscription-workbench-observation.v1", "target_id": "desk-a",
            "phase": "before-start",
            "connection": {"context_state": "selected", "context": "desk-a", "command_status": "ok",
                           "engine_id": "engine-a", "os": "linux", "ready": True,
                           "dedicated_engine_admission": "pass"},
            "occupancy": {"history": [{"kind": "worker", "state": "exited"}], "live": [
                {"target_id": "desk-a", "identity_complete": True, "kind": "worker", "state": "exited",
                 "pid": 0, "restart": "no", "residual": False}]},
            "release": {"launcher_migration": "000041", "migration_check": "pass", "snapshot_check": "pass", "images": {
                name: {"id": "sha256:" + HEX, "revision": "rev-41"}
                for name in ("backend", "worker", "web")}}}

    def tearDown(self):
        self.temp.cleanup()

    def write(self, name, value):
        path = self.root / name
        path.write_text(json.dumps(value))
        return path

    def run_cli(self, observation, phase="before-start", observer_args=(), call_log=None):
        observation = copy.deepcopy(observation)
        observation["phase"] = phase
        connection = {key: observation[key] for key in ("schema", "target_id", "phase", "connection")}
        connection["scope"] = "connection"
        evidence = {key: value for key, value in observation.items() if key != "connection"}
        evidence["scope"] = "evidence"
        connection_sample = self.write("connection.json", connection)
        evidence_sample = self.write("evidence.json", evidence)
        probe = self.root / "probe"
        probe.write_text("""#!/bin/sh
scope=
while test "$#" -gt 0; do
  if test "$1" = --scope; then scope=$2; shift 2; else shift; fi
done
test -z "$CALL_LOG" || printf '%s\\n' "$scope" >>"$CALL_LOG"
case "$scope" in connection) cat "$CONNECTION";; evidence) cat "$EVIDENCE";; *) exit 64;; esac
""")
        probe.chmod(0o755)
        ignored = {str(call_log.relative_to(self.root))} if call_log else set()
        before = sorted(str(p.relative_to(self.root)) for p in self.root.rglob("*")
                        if str(p.relative_to(self.root)) not in ignored)
        result = subprocess.run([str(CLI), phase, "--target", str(self.target),
                                 "--release-root", str(self.root / "release"), "--release", str(self.release),
                                 "--observer", str(probe), *observer_args], text=True, capture_output=True,
                                env={**os.environ, "CONNECTION": str(connection_sample),
                                     "EVIDENCE": str(evidence_sample), "CALL_LOG": str(call_log or "")}, check=False)
        after = sorted(str(p.relative_to(self.root)) for p in self.root.rglob("*")
                       if str(p.relative_to(self.root)) not in ignored)
        self.assertEqual(after, before, "preflight wrote into its inputs")
        self.assertEqual(result.stderr, "")
        return result

    def test_before_start_passes_with_confirmed_old_exit(self):
        result = self.run_cli(self.base)
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn("PASS    occupancy.live: actual=free", result.stdout)

    def test_identity_failures_stop_later_checks(self):
        cases = [
            ("missing", {"context_state": "missing"}, "context missing"),
            ("wrong context", {"context": "other"}, "selected context differs"),
            ("wrong engine", {"engine_id": "engine-b"}, "different Engine ID"),
            ("initializing", {"ready": False}, "initialization evidence differs"),
        ]
        for name, change, text in cases:
            with self.subTest(name=name):
                observation = copy.deepcopy(self.base)
                observation["connection"].update(change)
                result = self.run_cli(observation)
                self.assertEqual(result.returncode, 2)
                self.assertIn(text, result.stdout)
                self.assertIn("SKIPPED occupancy.live", result.stdout)

    def test_invalid_target_never_calls_observer_and_identity_failure_only_calls_connection(self):
        calls = self.root / "calls"
        target = json.loads(self.target.read_text())
        target["docker_context"] = ""
        self.target.write_text(json.dumps(target))
        result = self.run_cli(self.base, call_log=calls)
        self.assertEqual(result.returncode, 2)
        self.assertFalse(calls.exists())

        target["docker_context"] = "desk-a"
        self.target.write_text(json.dumps(target))
        failed = copy.deepcopy(self.base)
        failed["connection"]["engine_id"] = "different-engine"
        result = self.run_cli(failed, call_log=calls)
        self.assertEqual(result.returncode, 2)
        self.assertEqual(calls.read_text().splitlines(), ["connection"])

    def test_colima_running_does_not_override_engine_timeout(self):
        target = json.loads(self.target.read_text())
        target.update(engine_kind="colima", colima_profile="dedicated")
        self.target.write_text(json.dumps(target))
        observation = copy.deepcopy(self.base)
        observation["connection"].update(colima_profile="dedicated", vm_state="Running", command_status="timeout")
        result = self.run_cli(observation)
        self.assertEqual(result.returncode, 2)
        self.assertIn("Engine query timed out, VM Running", result.stdout)
        self.assertIn("SKIPPED occupancy.history", result.stdout)

    def test_live_use_and_incomplete_identity_block(self):
        for live, text in [
            ([{"target_id": "desk-a", "identity_complete": True, "kind": "holder", "state": "running"}], "holder:running"),
            ([{"target_id": "desk-a", "kind": "account-volume", "state": "free"}], "incomplete identity"),
            ([{"target_id": "desk-a", "identity_complete": True, "kind": "capacity", "state": "residual"}], "capacity:residual"),
        ]:
            with self.subTest(text=text):
                observation = copy.deepcopy(self.base)
                observation["occupancy"]["live"] = live
                result = self.run_cli(observation)
                self.assertEqual(result.returncode, 2)
                self.assertIn(text, result.stdout)

    def test_all_ambiguous_or_foreign_live_use_fails_closed(self):
        cases = [
            ([{"target_id": "desk-a", "identity_complete": True, "kind": "worker"}], "unknown resource kind or state"),
            ([{"target_id": "desk-a", "identity_complete": True, "kind": "worker", "state": "paused", "pid": 9}], "worker:paused"),
            ([{"target_id": "desk-a", "identity_complete": True, "kind": "worker", "state": "mystery"}], "worker:unrecognized-state"),
            ([{"identity_complete": True, "kind": "worker", "state": "running"}], "missing target ownership"),
            ([{"target_id": "desk-b", "identity_complete": True, "kind": "backend", "state": "running"}], "foreign backend is not idle"),
            ([{"target_id": "desk-b", "identity_complete": True, "kind": "holder", "state": "running"}], "foreign holder is not idle"),
        ]
        for live, diagnostic in cases:
            with self.subTest(diagnostic=diagnostic):
                observation = copy.deepcopy(self.base)
                observation["occupancy"]["live"] = live
                result = self.run_cli(observation)
                self.assertEqual(result.returncode, 2, result.stdout)
                self.assertIn(diagnostic, result.stdout)

    def test_before_create_resamples_versions_images_and_readiness(self):
        good = copy.deepcopy(self.base)
        good["occupancy"]["live"] = [
            {"target_id": "desk-a", "identity_complete": True, "kind": name, "state": "running"}
            for name in ("backend", "web", "postgres")]
        good["database"] = {"version": "000041"}
        good["services"] = {name: "ready" for name in ("backend", "worker", "web")}
        result = self.run_cli(good, "before-create")
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn("normal stack=backend,postgres,web", result.stdout)

        stale = copy.deepcopy(good)
        stale["release"]["launcher_migration"] = "000040"
        result = self.run_cli(stale, "before-create")
        self.assertEqual(result.returncode, 2)
        self.assertIn("update the stale launcher declaration", result.stdout)
        self.assertIn("PASS    database.version", result.stdout)

        old = copy.deepcopy(good)
        old["release"]["images"]["worker"]["id"] = "sha256:" + "b" * 64
        old["database"]["version"] = "000040"
        result = self.run_cli(old, "before-create")
        self.assertEqual(result.returncode, 2)
        self.assertIn("BLOCKED release.image.worker", result.stdout)
        self.assertIn("BLOCKED database.version", result.stdout)

        contradictory = copy.deepcopy(good)
        contradictory["occupancy"]["live"] = []
        result = self.run_cli(contradictory, "before-create")
        self.assertEqual(result.returncode, 2)
        self.assertIn("missing live target services backend,postgres,web", result.stdout)

    def test_observer_options_are_passed_without_a_shell_in_both_phases(self):
        for phase in ("before-start", "before-create"):
            observation = copy.deepcopy(self.base)
            if phase == "before-create":
                observation["occupancy"]["live"] = [
                    {"target_id": "desk-a", "identity_complete": True, "kind": name, "state": "running"}
                    for name in ("backend", "web", "postgres")]
                observation["database"] = {"version": "000041"}
                observation["services"] = {name: "ready" for name in ("backend", "worker", "web")}
            result = self.run_cli(observation, phase, observer_args=("--read-only",))
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_stale_launcher_displays_only_valid_six_digit_ascii_versions(self):
        good = copy.deepcopy(self.base)
        good["occupancy"]["live"] = [
            {"target_id": "desk-a", "identity_complete": True, "kind": name, "state": "running"}
            for name in ("backend", "web", "postgres")]
        good["services"] = {name: "ready" for name in ("backend", "worker", "web")}

        migrations = self.root / "release/migrations"
        for entry in migrations.iterdir():
            entry.unlink()
        for expected, actual in (("000033", "000031"), ("000079", "000033")):
            for entry in migrations.iterdir():
                entry.unlink()
            (migrations / f"{expected}_synthetic.sql").write_text("-- synthetic\n")
            observation = copy.deepcopy(good)
            observation["release"]["launcher_migration"] = actual
            observation["database"] = {"version": expected}
            result = self.run_cli(observation, "before-create")
            self.assertEqual(result.returncode, 2, result.stdout)
            self.assertIn(
                f"BLOCKED release.launcher: actual={actual}; expected={expected}", result.stdout)
            self.assertIn(
                f"PASS    database.version: actual={expected}; expected={expected}", result.stdout)

    def test_invalid_launcher_versions_are_blocked_without_echo_or_exception(self):
        unsafe = [None, 31, True, "００００３１", "00031", "0000031",
                  "/private/000031", "SENSITIVE-LAUNCHER", "000031\nSECRET"]
        for value in unsafe:
            with self.subTest(value=repr(value)):
                observation = copy.deepcopy(self.base)
                observation["release"]["launcher_migration"] = value
                result = self.run_cli(observation)
                self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
                self.assertEqual(result.stderr, "")
                self.assertIn("BLOCKED release.launcher", result.stdout)
                if isinstance(value, str):
                    self.assertNotIn(value, result.stdout)
                self.assertNotIn("/private", result.stdout)
                self.assertNotIn("SENSITIVE", result.stdout)
                self.assertNotIn("SECRET", result.stdout)

    def test_two_release_versions_and_recheck_after_fix(self):
        first = copy.deepcopy(self.base)
        first["occupancy"]["live"][0]["state"] = "restarting"
        self.assertEqual(self.run_cli(first).returncode, 2)
        self.assertEqual(self.run_cli(self.base).returncode, 0)
        (self.root / "release/migrations/000042_two.sql").write_text("-- synthetic\n")
        release = json.loads(self.release.read_text())
        for image in release["images"].values():
            image.update(id="sha256:" + "c" * 64, revision="rev-42")
        self.release.write_text(json.dumps(release))
        second = copy.deepcopy(self.base)
        second["release"]["launcher_migration"] = "000042"
        for image in second["release"]["images"].values():
            image.update(id="sha256:" + "c" * 64, revision="rev-42")
        result = self.run_cli(second)
        self.assertEqual(result.returncode, 0, result.stdout)
        self.assertIn("actual=000042; expected=000042", result.stdout)

    def test_missing_input_does_not_disclose_absolute_path(self):
        missing = self.root / "private/operator/target.json"
        result = subprocess.run([str(CLI), "before-start", "--target", str(missing),
                                 "--release-root", str(self.root / "release"), "--release", str(self.release),
                                 "--observer", "/does/not/run"], text=True, capture_output=True, check=False)
        self.assertEqual(result.returncode, 2)
        self.assertIn("target input is unavailable", result.stdout)
        self.assertNotIn(str(self.root), result.stdout + result.stderr)

    def test_unreadable_migrations_and_untrusted_context_are_redacted(self):
        migrations = self.root / "release/migrations"
        migrations.chmod(0)
        try:
            result = subprocess.run([str(CLI), "before-start", "--target", str(self.target),
                                     "--release-root", str(self.root / "release"), "--release", str(self.release),
                                     "--observer", "/does/not/run"], text=True, capture_output=True, check=False)
        finally:
            migrations.chmod(0o755)
        self.assertEqual(result.returncode, 2)
        self.assertEqual(result.stderr, "")
        self.assertIn("release migrations cannot be inspected", result.stdout)
        self.assertNotIn(str(self.root), result.stdout)

        observation = copy.deepcopy(self.base)
        observation["connection"]["context"] = "/private/TOKEN-sensitive.sock"
        result = self.run_cli(observation)
        self.assertEqual(result.returncode, 2)
        self.assertNotIn("/private", result.stdout + result.stderr)
        self.assertNotIn("TOKEN-sensitive", result.stdout + result.stderr)


if __name__ == "__main__":
    unittest.main()
