"""Operator policy tests using real CLI registration, temporary Git exports and two verifiers."""
import base64
from copy import deepcopy
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
from types import SimpleNamespace
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))
from review_gate import catalog, guards
from review_gate.policy import Delivery, sha, tree, verify
from review_gate.runner import drive

ROOT = Path(__file__).resolve().parents[4]
CLI = ROOT / "scripts/review-projects"
RULES = dict(schema="switchback.review-rules.v1", editable=["lib/*.py"], protected=["lib/test_*.py"],
             faults=["offline"], diagnostics={"offline": {"masked": "outage appeared successful"},
                                             "unit": {"decode": "invalid response encoding"}})
SCRIPT = """
from pathlib import Path
import hashlib, json, os, sys
mode = sys.argv[sys.argv.index('--mode')+1]
root = Path(sys.argv[sys.argv.index('--source')+1])
h = hashlib.sha256()
for p in sorted(root.rglob('*')):
 if p.is_file():
  h.update(os.fsencode(p.relative_to(root)) + bytes([0]) + b'644' + bytes([0]) +
           hashlib.sha256(p.read_bytes()).hexdigest().encode()+bytes([10]))
value = (root/'lib/main.py').read_text().strip()
is_probe = Path(__file__).name=='probe.py'
with Path(__file__).with_suffix('.log').open('a') as f: print(mode,value,file=f)
ok = (value=='fixed') if is_probe else value!='bad'
d = dict(source=h.hexdigest(), mode=mode, status='pass' if ok else 'fail',
         feedback='private response with /absolute/location', internal='do not forward',
         checks={'offline':ok} if is_probe else {'unit':ok})
if not ok:d['diagnostics']={'offline':'masked'} if is_probe else {'unit':'decode'}
if is_probe:
 d['faults']={'offline':dict(healthy=True,injected=True,during=ok,restored=True,recovered=True)}
# custom
print(json.dumps(d))
sys.exit(0 if ok else 1)
"""


class GuardTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.home = Path(self.temp.name).resolve()
        self.repo = self.home / "src"
        self.cat = self.home / "profiles"
        self.folder = self.cat / "example"
        self.repo.mkdir()
        (self.repo / "lib").mkdir()
        for name in ("lib/main.py", "lib/test_pin.py", "lock"):
            (self.repo / name).write_text("input\n")
        self.git("init", "-q", "--template=")
        self.git("add", ".")
        self.git("commit", "-qm", "baseline")
        self.commit = self.git("rev-parse", "HEAD").decode().strip()
        self.rules = self.home / "policy.json"
        self.rules.write_text(json.dumps(RULES))
        self.verify = self.home / "verify.py"
        self.probe = self.home / "probe.py"
        for script in (self.verify, self.probe):
            script.write_text(SCRIPT)
        self.args = ["register", "example", "--repo", self.repo, "--commit", self.commit,
                     "--verifier", self.verify, "--required", "unit",
                     "--rules", self.rules, "--fault-verifier", self.probe]

    def git(self, *args):
        return subprocess.check_output(["git", "-c", "user.name=Test", "-c", "user.email=test@example.invalid",
                                        "-c", "commit.gpgSign=false", "-c", "core.hooksPath=/dev/null", *args],
                                       cwd=self.repo)

    def cli(self, *args, code=0):
        p = subprocess.run([CLI, "--catalog", self.cat, *args], cwd=self.home, text=True,
                           capture_output=True)
        self.assertEqual(p.returncode, code, p.stdout + p.stderr)
        return json.loads(p.stdout) if p.stdout else {}

    def setup_profile(self):
        self.summary = self.cli(*self.args)
        profile = catalog.load(self.folder)
        self.guards = profile.guards(self.folder)
        self.config = SimpleNamespace(output=self.home / "results", repo=self.repo, deadline=40,
                                      commit=self.commit, digest=profile.digest, task="task",
                                      verifier=self.verify, verifier_sha256=profile.verifier_sha256,
                                      required={"unit"}, max_checks=3, one_rework=True, guards=self.guards)

    def candidate(self, mode="test"):
        return verify(self.repo_copy, self.verify, mode, {"unit"},
                      expected=sha(self.verify.read_bytes()), guards=self.guards)

    def test_registration_check_and_pins(self):
        self.setup_profile()
        self.assertEqual(self.summary["faults"], ["offline"])
        self.rules.unlink()
        self.assertEqual(self.cli("verify", "example"), self.summary)
        self.assertEqual(self.cli("check", "example", "--mode", "build")["status"], "pass")
        self.assertFalse(self.probe.with_suffix(".log").exists())
        result = self.cli("check", "example", code=1)
        self.assertEqual(result["feedback"], "offline (during): outage appeared successful")
        self.assertNotIn("private response", json.dumps(result))
        self.assertFalse(result["faults"]["offline"]["during"])
        self.probe.write_text("# replaced")
        self.cli("verify", "example", code=2)
        self.probe.write_text(SCRIPT)
        profile = self.folder / "profile.json"
        obj = json.loads(profile.read_bytes())
        obj["guard"]["rules"]["protected"] = []
        profile.write_text(json.dumps(obj))
        self.cli("check", "example", code=2)

    def test_unreadable_operator_inputs_never_disclose_paths(self):
        # Exercise the CLI as a non-root reader, including when the test runner is root.
        cli = CLI
        opts = {}
        if os.geteuid() == 0:
            import pwd
            account = pwd.getpwnam("nobody")
            opts = dict(user=account.pw_uid, group=account.pw_gid, extra_groups=[])
            cli = self.home / "scripts/review-projects"
            cli.parent.mkdir()
            shutil.copyfile(CLI, cli)
            target = self.home / "test/acceptance/repositorycoding/review_gate"
            shutil.copytree(Path(__file__).parent, target, ignore=shutil.ignore_patterns("__pycache__"))
            shutil.copyfile(ROOT / "scripts/repository_workspace.py", cli.parent / "repository_workspace.py")
            for path in [self.home, *self.home.rglob("*")]:
                os.chown(path, account.pw_uid, account.pw_gid)

        def run(*args):
            return subprocess.run([sys.executable, "-IB", cli, "--catalog", self.cat, *args],
                                  cwd=self.home, capture_output=True, **opts)

        def unreadable(path, label, *args):
            original = path.read_bytes()
            mode = path.stat().st_mode & 0o777
            path.chmod(0)
            try:
                failed = run(*args)
                self.assertEqual(failed.returncode, 2)
                self.assertEqual(failed.stdout, b"")
                self.assertEqual(failed.stderr, f"Project check stopped: {label} is unreadable\n".encode())
                self.assertEqual(path.stat().st_mode & 0o777, 0)
            finally:
                path.chmod(mode)
            self.assertEqual(path.read_bytes(), original)

        unreadable(self.rules, "review rules", *self.args)
        unreadable(self.probe, "fault verifier", *self.args)
        self.assertFalse(self.folder.exists())
        success = run(*self.args)
        self.assertEqual(success.returncode, 0, success.stderr)
        unreadable(self.probe, "fault verifier", "verify", "example")
        restored = run("verify", "example")
        self.assertEqual((restored.returncode, restored.stdout, restored.stderr), (0, success.stdout, b""))
        self.assertFalse(self.probe.with_suffix(".log").exists())

    def test_bad_policies_leave_no_profile(self):
        for args in (self.args[:-2], self.args[:-4] + self.args[-2:], self.args[:-1] + [self.verify],
                     self.args[:-1] + [self.repo / "lock"]):
            self.cli(*args, code=2)
            self.assertFalse(self.folder.exists())
        for key, value in [("editable", ["../*"]), ("editable", ["**"]), ("protected", ["/abs"]),
                           ("diagnostics", {"offline": {"masked": "do not forward /path"}}),
                           ("faults", ["unit"]), ("faults", ["offline", "offline"])]:
            with self.subTest(key=key, value=value), self.assertRaises(ValueError):
                guards.validate_rules({**RULES,key:value}, ["unit"])

    def test_change_removal_permissions_and_additions(self):
        self.setup_profile()
        self.repo_copy = self.home / "test"
        for name, action in [("lib/test_pin.py", "edit"),("lib/test_pin.py", "delete"),
                             ("lib/main.py", "chmod"),("lock", "edit"),("secret-new", "edit"),
                             ("lib/sub/injected.py", "edit")]:
            with self.subTest(name=name, action=action):
                shutil.copytree(self.guards.base, self.repo_copy)
                path = self.repo_copy / name
                path.parent.mkdir(exist_ok=True)
                if action == "edit":
                    path.write_text("changed")
                elif action == "delete":
                    path.unlink()
                else:
                    path.chmod(0o700)
                result = self.candidate("build")
                self.assertEqual(result["checks"], {"file_scope": False})
                self.assertNotIn("secret-new", json.dumps(result))
                shutil.rmtree(self.repo_copy)
        self.assertFalse(self.verify.with_suffix(".log").exists())
        shutil.copytree(self.guards.base, self.repo_copy)
        (self.repo_copy / "lib/test_added.py").write_text("added")
        (self.repo_copy / "lib/main.py").write_text("fixed")
        self.assertEqual(self.candidate()["status"], "pass")
        (self.repo_copy / "lib/main.py").write_text("bad")
        self.assertEqual(self.candidate()["feedback"], "unit: invalid response encoding")
        self.assertEqual(len(self.probe.with_suffix(".log").read_text().splitlines()), 1)

    def test_new_regression_and_diagnostic_location(self):
        rules = {**RULES, "require_new": ["lib/test_*.py"]}
        self.rules.write_text(json.dumps(rules))
        self.verify.write_text(SCRIPT.replace(
            "# custom", "if not ok: d['locations']={'unit':{'path':'lib/main.py','line':12}}"))
        self.setup_profile()
        self.repo_copy = self.home / "test"
        shutil.copytree(self.guards.base, self.repo_copy)
        self.assertTrue(self.candidate()["checks"]["file_scope"])
        self.assertFalse(self.candidate("accept")["checks"]["file_scope"])
        (self.repo_copy / "lib/main.py").write_text("bad")
        self.assertIn("lib/main.py:12", self.candidate("build")["feedback"])
        self.assertEqual(self.candidate()["checks"], {"file_scope": False})
        (self.repo_copy / "lib/test_added.py").write_text("ok")
        self.assertEqual(self.candidate()["feedback"], "unit at lib/main.py:12: invalid response encoding")
        (self.repo_copy / "lib/main.py").write_text("fixed")
        self.assertEqual(self.candidate("accept")["status"], "pass")

    def test_reject_ambiguous_evidence_and_unsafe_locations(self):
        self.rules.write_text(self.rules.read_text().replace(
            '"protected":', '"protected": [], "protected":'))
        self.cli(*self.args, code=2)
        self.rules.write_text(json.dumps(RULES))
        self.probe.write_text(SCRIPT.replace(
            "print(json.dumps(d))", """print('{"checks": {},' + json.dumps(d)[1:])"""))
        self.setup_profile()
        self.cli("check", "example", code=2)

        def locations(key="unit", path="new", line=1):
            return guards.safe_locations({"locations": {key: {"path": path, "line": line}}},
                                         {"unit"}, {"known"}, {"known", "new"})
        self.assertEqual(locations(), {"unit": "candidate file:1"})
        for kw in [{"key": "injected"}, {"path": "/private/file"}, {"line": True},
                   {"path": "../file"}, {"line": 0}, {"line": 1000001}]:
            with self.subTest(kw=kw), self.assertRaises(ValueError):
                locations(**kw)

    def test_malformed_faults_never_trigger_rework(self):
        self.setup_profile()
        normal = dict(source="source", mode="test", checks={"offline": True}, diagnostics={},
                      faults={"offline": {k:True for k in guards.PHASES}})
        for phase in guards.PHASES:
            for value in (False, 1, None):
                wrong = deepcopy(normal)
                wrong["faults"]["offline"][phase] = value
                with self.subTest(phase=phase, value=value), self.assertRaises(ValueError):
                    guards.safe_result(wrong, RULES, {"offline"}, probe=True)
        for key, value in [("faults", {}), ("checks", {"secret": True}),
                           ("diagnostics", {"offline": "masked"})]:
            with self.assertRaises(ValueError):
                guards.safe_result({**normal, key: value}, RULES, {"offline"}, probe=True)
        for code in ("", "raw private text", "../file"):
            with self.assertRaises(ValueError):
                guards.safe_result({"checks": {"unit": False}, "diagnostics": {"unit":code}},
                                   RULES, {"unit"})

    def delivery(self, n, body, name="lib/main.py"):
        (self.repo / name).write_text(body + "\n")
        raw = self.git("diff", "HEAD")
        self.git("restore", "--", name)
        d = Delivery("task", 4 + 2 * n, "run" + str(n), "session", "patch" + str(n), sha(raw),
                     self.commit, self.config.digest)
        return dict(task="task", revision=d.revision, run=d.run, session="session",
                    state="delivered", delivery=vars(d), patch=base64.b64encode(raw).decode())

    def test_fault_verifier_fails_closed_before_intent(self):
        self.setup_profile()
        item = self.delivery(0, "broken")
        for i, expr in enumerate(["d['source']='wrong'", "del d['faults']",
                                  "d['faults']['offline']['restored']=False",
                                  "d['faults']['offline']['injected']=False",
                                  "d['diagnostics']['offline']='unknown'", "sys.exit(2)"]):
            self.probe.write_text(SCRIPT.replace("# custom", expr))
            self.guards.spec["fault_sha256"] = sha(self.probe.read_bytes())
            self.config.output = self.home / str(i)

            def exchange(payload):
                self.assertFalse(payload)
                return item
            with self.subTest(expr=expr), self.assertRaises(ValueError):
                drive(exchange, self.config)
            self.assertFalse(list(self.config.output.glob("rework-*")))

    @staticmethod
    def preview():
        files = {"lib/main.py": "fixed\n", "lib/test_pin.py": "input\n", "lock": "input\n"}
        encoded = {k: base64.b64encode(v.encode()).decode() for k, v in files.items()}
        return dict(task="task", session="session", revision=3, run="run0", state="running", worker="box",
                    preview=dict(job="a" * 32, mode="test", files=encoded))

    def test_changed_preview_cannot_reuse_an_earlier_pass(self):
        self.setup_profile()
        old = self.preview()
        changed = self.preview()
        changed["preview"]["files"]["lock"] = base64.b64encode(b"changed").decode()
        events = iter([old, old, changed])
        replies = []

        def exchange(payload):
            if not payload:
                return next(events)
            replies.append(payload)
            return dict(sent=True)

        with self.assertRaisesRegex(ValueError, "preview source changed"):
            drive(exchange, self.config)
        self.assertEqual(len(replies), 2)
        self.assertEqual(replies[0], replies[1])
        self.assertEqual(self.probe.with_suffix(".log").read_text().splitlines(), ["test fixed"])

    def test_healthy_preview_then_fault_and_exactly_one_rework(self):
        self.setup_profile()
        preview = self.preview()
        events = [preview, self.delivery(0, "broken"), self.delivery(1, "fixed")]
        d = events[1]["delivery"]
        events[2]["rework_target"] = dict(source_worker_run_id="run0", artifact_id=d["artifact"],
                                          artifact_sha256=d["digest"])
        replies = []

        def exchange(payload):
            if payload:
                replies.append(payload)
                return dict(sent=True, task="task", run="run0")
            return events.pop(0)

        self.assertEqual(drive(exchange, self.config), "ready_for_acceptance")
        self.assertEqual(len(replies), 2)
        self.assertTrue(replies[0]["result"]["checks"]["offline"])
        self.assertEqual(replies[1]["command"]["message"], "offline (during): outage appeared successful")
        self.assertNotIn("private response", json.dumps(replies))
        self.assertEqual(self.probe.with_suffix(".log").read_text().splitlines(),
                         ["test fixed", "accept broken", "accept fixed"])
        self.guards.spec["rules"]["editable"].append("extra")
        self.guards.spec["rules_sha256"] = guards.fingerprint(self.guards.spec["rules"])
        with self.assertRaisesRegex(ValueError, "wrong evidence"):
            drive(lambda _: self.fail("unexpected transport"), self.config)

    def test_delivery_protected_change_targets_original_patch(self):
        self.setup_profile()
        rejected = self.delivery(0, "tampered", "lib/test_pin.py")
        fixed = self.delivery(1, "fixed")
        d = rejected["delivery"]
        fixed["rework_target"] = dict(source_worker_run_id=d["run"], artifact_id=d["artifact"],
                                      artifact_sha256=d["digest"])
        events = iter([rejected, fixed])

        def exchange(payload):
            if not payload:
                return next(events)
            self.assertEqual(payload["command"]["target_artifact_id"], "patch0")
            self.assertIn("protected lib/test_pin.py", payload["command"]["message"])
            return dict(sent=True, task="task", run="run0")

        self.assertEqual(drive(exchange, self.config), "ready_for_acceptance")
        self.assertEqual(self.verify.with_suffix(".log").read_text().splitlines(), ["accept fixed"])
