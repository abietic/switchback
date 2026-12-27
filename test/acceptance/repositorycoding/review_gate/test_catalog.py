"""Exercise the installed command against independent Git repositories, offline."""
import base64
import json
import os
from pathlib import Path
import pwd
import shutil
import subprocess
import sys
import tempfile
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))
from review_gate.policy import sha, tree
from review_gate.runner import unpack

ROOT = Path(__file__).resolve().parents[4]
CLI = ROOT / "scripts" / "review-projects"
VERIFIER = """
import hashlib, json, os, sys
from pathlib import Path
mode = sys.argv[sys.argv.index('--mode') + 1]
root = Path(sys.argv[sys.argv.index('--source') + 1])
blob = root / 'sample'
data = blob.read_bytes()
digest = hashlib.sha256
source = digest(b'sample'+bytes([0])+b'644'+bytes([0])+digest(data).hexdigest().encode()+bytes([10]))
passed = data.startswith(b'pass')
print(json.dumps(dict(mode=mode, status='pass' if passed else 'fail', source=source.hexdigest(),
                 checks={'build': True, 'content': passed}, feedback='expected passing content')))
sys.exit(0 if passed else 1)
"""


class CatalogTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve()
        self.cat = self.root / "registry"
        self.project = self.cat / "alpha"
        self.checker = self.root / "checker.py"
        self.checker.write_text(VERIFIER)
        self.repo, self.commit = self.make_repo("alpha", "pass")

    def git(self, repo, *args):
        env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
        env.update(GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1")
        return subprocess.check_output(
            ["git", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
             "-C", repo, *args], env=env)

    def make_repo(self, name, value):
        folder = self.root / name
        folder.mkdir()
        self.git(folder, "init", "--quiet", "--template=")
        (folder / "sample").write_text(value)
        self.git(folder, "add", "sample")
        self.git(folder, "commit", "-qm", "input")
        return folder, self.git(folder, "rev-parse", "HEAD").decode().strip()

    def cli(self, *args, code=0):
        result = subprocess.run([CLI, "--catalog", self.cat, *args], cwd=self.root,
                                capture_output=True, text=True)
        self.assertEqual(result.returncode, code, result.stderr + result.stdout)
        return result.stdout if not code else result.stderr + result.stdout

    def register(self, name="alpha", repo=None, commit=None, code=0, required="build,content"):
        return self.cli("register", name, "--repo", repo or self.repo, "--commit", commit or self.commit,
                        "--verifier", self.checker, "--required", required, code=code)

    def non_privileged_verify_runner(self):
        """Prepare once, then run verify without changing any fixture input."""
        command = [CLI, "--catalog", self.cat, "verify", "alpha"]
        if os.geteuid() == 0:
            account = pwd.getpwnam("nobody")
            for path in [self.root, self.cat, self.project, self.project / "base",
                         self.project / "base/source", self.repo]:
                path.chmod(0o755)
            for path in [self.project / "profile.json", self.project / "base/manifest.json",
                         self.checker, self.repo / "sample"]:
                path.chmod(0o644)
            for path in self.root.rglob("*"):
                if not path.is_symlink():
                    os.chown(path, account.pw_uid, account.pw_gid)
            os.chown(self.root, account.pw_uid, account.pw_gid)
            package = Path(__file__).resolve().parent.parent
            launcher = (
                "import os,subprocess,sys;"
                f"sys.path.insert(0,{str(package)!r});"
                "from review_gate.catalog import main;"
                f"os.setgroups([]);os.setgid({account.pw_gid});os.setuid({account.pw_uid});"
                "\ntry:\n raise SystemExit(main())"
                "\nexcept (OSError,ValueError,KeyError,TypeError,subprocess.SubprocessError) as e:"
                "\n print('Project check stopped:',e,file=sys.stderr);raise SystemExit(2)"
            )
            command = [sys.executable, "-IB", "-c", launcher, "--catalog", str(self.cat),
                       "verify", "alpha"]
        return lambda: subprocess.run(command, cwd=self.root, capture_output=True)

    def test_two_projects_have_distinct_pins_and_checks(self):
        beta, head = self.make_repo("beta", "fail")
        (self.repo / "sample").write_text("uncommitted")
        (self.repo / "ignored").write_text("local")
        first = json.loads(self.register())
        self.register("beta", beta, head)
        records = [json.loads(line) for line in self.cli("list").splitlines()]
        self.assertEqual([x["project"] for x in records], ["alpha", "beta"])
        self.assertEqual(records[0], first)
        self.assertNotEqual(records[0]["source_sha256"], records[1]["source_sha256"])
        self.assertEqual(json.loads(self.cli("check", "alpha"))["status"], "pass")
        self.assertEqual(json.loads(self.cli("check", "beta", code=1))["status"], "fail")
        self.assertEqual((self.repo / "sample").read_text(), "uncommitted")
        self.assertFalse((Path(first["bundle"]) / "source" / "ignored").exists())
        self.assertIn("exists", self.register(code=2))
        self.assertEqual(json.loads(self.cli("verify", "alpha")), first)

    def test_profile_refuses_changed_verifier_or_snapshot(self):
        self.register()
        self.checker.write_text('raise SystemExit("must not run")')
        self.assertIn("unexpected verifier", self.cli("check", "alpha", code=2))
        self.checker.write_text(VERIFIER)
        (self.project / "base/source/sample").write_text("tampered")
        self.assertIn("snapshot mismatch", self.cli("verify", "alpha", code=2))

    def test_non_privileged_verify_redacts_unreadable_snapshot_path_and_recovers(self):
        self.register()
        note = self.project / "base/source/note.txt"
        note.write_text("synthetic only\n")
        note.chmod(0o644)
        manifest = self.project / "base/manifest.json"
        record = json.loads(manifest.read_bytes())
        record["source_sha256"] = tree(self.project / "base/source", exact_modes=True)
        manifest.write_text(json.dumps(record))
        profile = self.project / "profile.json"
        saved = json.loads(profile.read_bytes())
        saved["digest"] = record["source_sha256"]
        profile.write_text(json.dumps(saved))

        verify = self.non_privileged_verify_runner()
        baseline = verify()
        self.assertEqual(baseline.returncode, 0, baseline.stderr.decode())
        content = note.read_bytes()
        note.chmod(0o000)
        rejected = verify()
        self.assertEqual(rejected.returncode, 2)
        error = rejected.stderr.decode()
        self.assertIn('registered snapshot: cannot read file "note.txt"', error)
        self.assertNotIn(str(self.root), error)
        self.assertNotIn("PermissionError", error)
        self.assertNotIn("Traceback", error)
        self.assertEqual(note.stat().st_mode & 0o777, 0o000)
        note.chmod(0o644)
        self.assertEqual(note.read_bytes(), content)
        recovered = verify()
        self.assertEqual(recovered.returncode, 0, recovered.stderr.decode())
        self.assertEqual(recovered.stdout, baseline.stdout)

    def test_non_privileged_verify_redacts_unreadable_profile_and_verifier(self):
        self.register()
        verify = self.non_privileged_verify_runner()
        baseline = verify()
        self.assertEqual(baseline.returncode, 0, baseline.stderr.decode())
        self.assertEqual(baseline.stderr, b"")
        self.assertIn(b'"bundle"', baseline.stdout)

        for path, message in ((self.project / "profile.json",
                               "project configuration is unreadable"),
                              (self.checker, "review verifier is unreadable")):
            content = path.read_bytes()
            path.chmod(0o000)
            rejected = verify()
            self.assertEqual(rejected.returncode, 2)
            self.assertEqual(rejected.stdout, b"")
            error = rejected.stderr.decode()
            self.assertIn(message, error)
            self.assertNotIn(str(self.root), error)
            self.assertNotIn("PermissionError", error)
            self.assertNotIn("Traceback", error)
            self.assertNotIn("[Errno", error)
            self.assertEqual(path.stat().st_mode & 0o777, 0o000)
            path.chmod(0o644)
            self.assertEqual(path.read_bytes(), content)
            recovered = verify()
            self.assertEqual(recovered.returncode, 0, recovered.stderr.decode())
            self.assertEqual(recovered.stderr, b"")
            self.assertEqual(recovered.stdout, baseline.stdout)

    def test_preflight_checks_the_copy_with_trusted_identity_and_exact_modes(self):
        item = json.loads(self.register())
        original = Path(item["bundle"])
        bundle = self.root / "received"
        source = bundle / "source"
        source.mkdir(parents=True)
        regular, script = source / "plain\nfile", source / "run.sh"
        regular.write_text("same\n")
        script.write_text("#!/bin/sh\nexit 0\n")
        regular.chmod(0o644)
        script.chmod(0o755)
        digest = tree(source, exact_modes=True)
        (bundle / "manifest.json").write_text(json.dumps({
            "schema": "switchback.repository-snapshot.v1", "commit": self.commit,
            "source_sha256": digest}))

        def preflight(target=bundle, commit=self.commit, expected=digest, code=0):
            result = subprocess.run(
                [CLI, "preflight", "--snapshot", target, "--commit", commit,
                 "--source-sha256", expected, "--copy-label", "received-copy"],
                cwd=self.root, capture_output=True, text=True)
            self.assertEqual(result.returncode, code, result.stderr + result.stdout)
            return result.stdout if code == 0 else result.stderr + result.stdout

        receipt = json.loads(preflight())
        self.assertEqual(receipt["scope"], "supplied snapshot copy")
        self.assertEqual(receipt["copy"], "received-copy")

        def state():
            return ((bundle / "manifest.json").read_bytes(), regular.read_bytes(),
                    regular.stat().st_mode & 0o777, script.read_bytes(),
                    script.stat().st_mode & 0o777)

        for path, changed, displayed in ((regular, 0o600, "600"), (script, 0o700, "700"),
                                         (script, 0o644, "644")):
            original_mode = path.stat().st_mode & 0o777
            path.chmod(changed)
            before = state()
            failure = preflight(code=2)
            self.assertIn(f"has mode {displayed}", failure)
            self.assertIn(json.dumps(path.name), failure)
            self.assertIn("preserving original permissions", failure)
            self.assertEqual(state(), before)
            path.chmod(original_mode)
            self.assertEqual(json.loads(preflight())["source_sha256"], digest)

        original_bytes = regular.read_bytes()
        regular.write_text("changed")
        before = state()
        failure = preflight(code=2)
        self.assertIn("source digest mismatch", failure)
        self.assertNotIn(str(bundle), failure)
        self.assertEqual(state(), before)
        regular.write_bytes(original_bytes)

        replaced = json.loads((bundle / "manifest.json").read_bytes())
        replaced["source_sha256"] = "0" * 64
        (bundle / "manifest.json").write_text(json.dumps(replaced))
        self.assertIn("manifest differs from trusted identity", preflight(code=2))
        replaced["source_sha256"] = digest
        (bundle / "manifest.json").write_text(json.dumps(replaced))
        self.assertIn("manifest differs from trusted identity",
                      preflight(commit="f" * len(self.commit), code=2))
        replaced["schema"] = "switchback.repository-snapshot.v2"
        (bundle / "manifest.json").write_text(json.dumps(replaced))
        self.assertIn("manifest differs from trusted identity", preflight(code=2))
        replaced["schema"] = "switchback.repository-snapshot.v1"
        (bundle / "manifest.json").write_text(json.dumps(replaced))

        link = source / "link"
        link.symlink_to(regular.name)
        self.assertIn("symlink in source", preflight(code=2))
        link.unlink()

        # The registered original remains valid while the independently supplied copy fails.
        shutil.copy2(regular, source / "extra")
        self.assertIn("source digest mismatch", preflight(code=2))
        self.assertEqual(json.loads(self.cli("verify", "alpha"))["bundle"], str(original))

    def test_configuration_fails_closed_and_does_not_leave_a_registration(self):
        self.register("../escape", code=2)
        self.register(required="build,build", code=2)
        self.register(required="build,", code=2)
        self.checker = self.repo / "entry.py"
        self.checker.write_text(VERIFIER)
        self.register(code=2)
        self.assertFalse(self.project.exists())
        self.assertFalse((self.root / "escape").exists())

    def test_incomplete_success_is_an_error(self):
        self.register(required="build,missing")
        self.assertIn("incomplete pass", self.cli("check", "alpha", code=2))

    def test_operator_run_is_bound_to_project_and_preserves_patch(self):
        item = json.loads(self.register())
        (self.repo / "sample").write_text("pass again")
        raw = self.git(self.repo, "diff", "HEAD", "--", "sample")
        delivery = dict(task="task-x", revision=4, run="first", session="session",
                        artifact="artifact-patch-a", digest=sha(raw), base=self.commit,
                        source=item["source_sha256"])
        reply = dict(task="task-x", state="delivered", revision=4, run="first", session="session",
                     delivery=delivery, patch=base64.b64encode(raw).decode())
        transport = self.root / "transport"
        transport.write_text("#!/usr/bin/env python3\nprint(" + repr(json.dumps(reply)) + ")\n")
        transport.chmod(0o700)
        self.assertIn("ready_for_acceptance", self.cli("run", "alpha", "--task", "task-x",
                                                       "--transport", transport))
        path = self.project / "runs/task-x/revision-4"
        self.assertEqual((path / "delivery.patch").read_bytes(), raw)
        self.assertEqual(json.loads((path / "review.json").read_bytes())["delivery"], delivery)
        beta, head = self.make_repo("beta", "pass beta")
        self.register("beta", beta, head)
        self.assertIn("unexpected delivery", self.cli("run", "beta", "--task", "task-x",
                                                       "--transport", transport, code=2))
        self.assertFalse((self.cat / "beta/runs/task-x/revision-4").exists())

    def test_preview_preserves_modes_and_portable_paths(self):
        files = {".github/workflows/check.yml": "YQ==", "目录/a b": "Yg=="}
        dest = self.root / "mirror"
        unpack(files, dest, ["目录/a b"])
        self.assertTrue((dest / "目录/a b").stat().st_mode & 0o111)
        self.assertFalse((dest / ".github/workflows/check.yml").stat().st_mode & 0o111)
        first = tree(dest)
        (dest / "目录/a b").chmod(0o600)
        self.assertNotEqual(tree(dest), first)
        for index, path in enumerate([".Git/config", "a\\b", "line\nbreak", "../x"]):
            with self.assertRaises(ValueError):
                unpack({path: ""}, self.root / str(index))

    def test_subscription_transport_requires_original_engine_services_and_mount(self):
        from types import SimpleNamespace
        from unittest.mock import patch
        from review_gate.stack import bind_stack, BoundStack, h

        self.register()
        manifest = json.loads((self.project / "base/manifest.json").read_bytes())
        keys = {"db": "1" * 64, "backend": "2" * 64, "web": "3" * 64}
        stack = SimpleNamespace(args=SimpleNamespace(engine_id="engine"), network="isolated",
                                postgres="db", backend="backend", web="web", services=keys,
                                manifest=manifest, worker_image="sha256:" + "4" * 64)
        target = self.root / "stack.json"
        bind_stack(stack, "task-a", target)
        with self.assertRaises(FileExistsError):
            bind_stack(stack, "task-b", target)
        self.assertEqual(target.stat().st_mode & 0o077, 0)
        binding = json.loads(target.read_bytes())
        mount = dict(RW=False, Destination="/opt/fixture", Source=str(self.project / "base"))
        labels = {h["OWNER"]: "isolated"}

        def docker(*args):
            if args[0] == "info":
                return "engine"
            return json.dumps([dict(Id=args[1], State={"Running": True}, Config={"Labels": labels},
                                    NetworkSettings={"Networks": {"isolated": {"IPAddress": "127.0.0.1"}}},
                                    Mounts=[mount])])

        with patch("review_gate.stack.docker", side_effect=docker):
            self.assertEqual(BoundStack(binding).postgres, keys["db"])
            with self.assertRaisesRegex(ValueError, "wrong engine"):
                BoundStack(dict(binding, engine="other"))
            mount["RW"] = True
            with self.assertRaisesRegex(ValueError, "unexpected snapshot"):
                BoundStack(binding)
            labels[h["OWNER"]] = "other"
            with self.assertRaisesRegex(ValueError, "wrong service"):
                BoundStack(binding)
