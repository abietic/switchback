import base64
from dataclasses import replace
import json
from pathlib import Path
import subprocess
import sys
import tempfile
from types import SimpleNamespace
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))
from review_gate.policy import Delivery, rework_request, review, sha, tree
from review_gate.runner import check_continuity, drive, unpack


class ReviewTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.repo = self.root / "repo"
        self.repo.mkdir()

        def git(*args):
            return subprocess.check_output(
                ["git", "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid",
                 "-c", "commit.gpgSign=false", "-c", "core.hooksPath=/dev/null", *args],
                cwd=self.repo)
        git("init", "-q", "--template=")
        self.base = self.root / "input"
        self.base.mkdir()
        for directory in (self.repo, self.base):
            (directory / "sample").write_text("base\n")
        git("add", "sample")
        git("commit", "-qm", "base")
        self.commit = git("rev-parse", "HEAD").decode().strip()
        self.deliveries = []
        for n, text in enumerate(("broken", "fixed")):
            (self.repo / "sample").write_text(text + "\n")
            patch = git("diff", "--", "sample")
            d = Delivery("task", 4 + n * 2, "run-" + str(n), "session", "patch-" + str(n),
                         sha(patch), self.commit, tree(self.base))
            self.deliveries.append(dict(task=d.task, run=d.run, revision=d.revision, state="delivered",
                                        session=d.session, delivery=vars(d),
                                        patch=base64.b64encode(patch).decode()))
        self.verifier = self.root / "verify.py"
        self.verifier.write_text("""
import hashlib, json, sys
from pathlib import Path
data = (Path(sys.argv[sys.argv.index('--source')+1]) / 'sample').read_bytes()
sha = hashlib.sha256
digest = sha(b'sample'+bytes([0])+b'644'+bytes([0])+sha(data).hexdigest().encode()+bytes([10])).hexdigest()
ok = data.strip()==b'fixed'
print(json.dumps(dict(mode=sys.argv[sys.argv.index('--mode')+1], status='pass' if ok else 'fail', source=digest,
                      checks=dict(build=True,rpc=ok), feedback='RPC mismatch')))
sys.exit(0 if ok else 1)
""")
        self.config = SimpleNamespace(output=self.root / "results", repo=self.repo, deadline=20,
                                      commit=self.commit, digest=tree(self.base), task="task",
                                      verifier=self.verifier, required={"build", "rpc"}, max_checks=1,
                                      one_rework=True)
        self.d = Delivery(**self.deliveries[0]["delivery"])
        self.deliveries[1]["rework_target"] = dict(
            source_worker_run_id=self.d.run, artifact_id=self.d.artifact, artifact_sha256=self.d.digest)

    def test_previous_feedback_cannot_be_replaced(self):
        item = self.deliveries[1]
        for key in item["rework_target"]:
            target = dict(item["rework_target"], **{key: "wrong"})
            with self.assertRaisesRegex(ValueError, "reconcile"):
                check_continuity(dict(item, rework_target=target), {"delivery": vars(self.d)})
        with self.assertRaisesRegex(ValueError, "reconcile"):
            drive(lambda _: item, self.config)

    def test_budget_or_task_change_cannot_reuse_receipts(self):
        self.config.one_rework = False
        self.assertEqual(drive(lambda _: self.deliveries[0], self.config), "not_accepted")
        self.config.max_checks += 1
        with self.assertRaisesRegex(ValueError, "wrong evidence"):
            drive(lambda _: self.fail("must not send"), self.config)

    def test_successful_preview_never_replaces_frozen_failure(self):
        preview = dict(state="running", task="task", run="run-0", session="session", revision=3,
                       worker="box", preview={"mode":"test","job":"d"*32, "files":{"sample":"Zml4ZWQ="}})
        events = iter([preview, {"sent": True}, self.deliveries[0]])
        self.config.one_rework = False
        self.assertEqual(drive(lambda _: next(events), self.config), "not_accepted")
        receipt = next(self.config.output.glob("preview-*.json"))
        self.assertEqual(json.loads(receipt.read_bytes())["result"]["status"], "pass")

    def test_frozen_replay_and_one_targeted_rework(self):
        requests = []

        def exchange(payload):
            if payload:
                requests.append(payload)
                return dict(sent=True, task="task", run="run-0")
            return self.deliveries[len(requests)]
        self.assertEqual(drive(exchange, self.config), "ready_for_acceptance")
        self.assertEqual(len(requests), 1)
        msg = requests[0]["command"]
        self.assertEqual(msg["target_artifact_id"], self.d.artifact)
        self.assertEqual(msg["expected_task_revision"], self.d.revision)
        self.assertEqual(msg["message"], "RPC mismatch")
        self.assertTrue((self.config.output / "revision-6" / "review.json").exists())

    def test_second_failure_stops(self):
        self.deliveries[1]["patch"] = self.deliveries[0]["patch"]
        self.deliveries[1]["delivery"]["digest"] = self.d.digest
        calls = iter([self.deliveries[0], dict(sent=True, task="task", run="run-0"), self.deliveries[1]])
        self.assertEqual(drive(lambda _: next(calls), self.config), "not_accepted")

    def test_explicit_opt_in(self):
        self.config.one_rework = False
        self.assertEqual(drive(lambda _: self.deliveries[0], self.config), "not_accepted")
        self.assertFalse(list(self.config.output.glob("rework-*.json")))

    def test_stale_artifact_and_baseline_rejected(self):
        for field in ["digest", "source", "task", "base", "session"]:
            item = dict(self.deliveries[0], delivery={**vars(self.d), field: "b" * 64})
            self.config.output = self.root / field
            with self.assertRaises(ValueError):
                drive(lambda _: item, self.config)

    def test_lost_ack_cannot_resubmit(self):
        def exchange(payload):
            if payload:
                raise TimeoutError("lost")
            return self.deliveries[0]
        with self.assertRaises(TimeoutError):
            drive(exchange, self.config)
        with self.assertRaisesRegex(ValueError, "reconcile"):
            drive(exchange, self.config)
        self.assertEqual(len(list(self.config.output.glob("rework-*.json"))), 1)

    def test_stale_run_or_changed_session(self):
        for field, value in [("session", "other"), ("revision", 4), ("run", self.d.run)]:
            with self.assertRaises(ValueError):
                check_continuity({**self.deliveries[1], field:value}, {"delivery":vars(self.d)})

    def test_rework_key_and_binding(self):
        report = dict(delivery=vars(self.d), result={"feedback":"missing field"}, decision="rework")
        self.assertEqual(rework_request(report,self.d), rework_request(report,self.d))
        with self.assertRaises(ValueError):
            rework_request(report, replace(self.d, artifact="new"))

    def test_rejects_missing_check_heartbeat_and_stale_preview(self):
        for payload, status in [
            (dict(source=tree(self.base), mode="accept", status="pass", checks={"build":True}),0),
            (dict(source=tree(self.base), mode="test", status="pass", checks={"build":True,"rpc":True}),0),
            (dict(source="old",mode="accept", status="pass",checks={"build":True,"rpc":True}),0),
            (dict(source=tree(self.base),mode="accept",status="pass",checks={"build":True,"rpc":1}),0),
            ({},2),
        ]:
            self.verifier.write_text("print("+repr(json.dumps(payload))+")\nraise SystemExit("+str(status)+")")
            with self.assertRaises(ValueError):
                review(self.d,self.base,self.verifier,self.config.required,self.root,allow_rework=True)

    def test_untrusted_paths_fail_closed(self):
        for i,name in enumerate(["../escape","/tmp/escape","a/.git/config","a//b","a/../b"]):
            with self.assertRaises(ValueError):
                unpack({name:""}, self.root / str(i))
        self.assertFalse((self.root / "escape").exists())


    def test_worker_preview_delivered_only_to_requester(self):
        files = {"sample":base64.b64encode(b"broken\n").decode()}
        preview = dict(state="running", task="task", run="run-0", session="session", revision=3,
                       worker="box", preview={"mode":"test","job":"e"*32,"files":files})
        item = self.deliveries[1].copy()
        del item["rework_target"]
        events = iter([preview, {"sent":True}, item])
        requests = []

        def exchange(payload):
            if payload:
                requests.append(payload)
            return next(events)
        self.assertEqual(drive(exchange, self.config), "ready_for_acceptance")
        self.assertEqual(len(requests),1)
        self.assertEqual(requests[0]["job"], "e"*32)
        self.assertEqual(requests[0]["result"]["status"], "fail")
        self.assertEqual(requests[0]["worker"], "box")
        self.assertEqual(requests[0]["session"], "session")
        self.assertEqual(requests[0]["run"], "run-0")

    def test_dedicated_stack_checks_instance_and_replay(self):
        from unittest.mock import patch
        from review_gate.bridge import exchange
        item = self.deliveries[0]
        raw = base64.b64decode(item["patch"])
        stack = SimpleNamespace(
            network="review", manifest={"commit":self.commit, "source_sha256":self.d.source},
            workers=lambda: ["w"], task_projection=lambda _:{"data":{"status":"delivered","revision":4}},
            request=lambda *a, **k: raw)
        base = "task|delivered|4|run-0|session|git-"+self.commit+"|manual"
        artifact = "artifact-patch-0123|sha256:"+self.d.digest+"|run-0|turn|session|profile|"+str(len(raw))+"|patch"
        stack.sql = lambda sql: "" if "task_transitions" in sql else artifact if "artifact_refs" in sql else base
        obj = dict(Id="w", Image="image", State={"Running":True}, NetworkSettings={"Networks":{"review":{}}},
                   HostConfig={"Privileged":False,"PortBindings":{}}, Mounts=[])
        task = dict(task="task", view="view")
        with patch("review_gate.bridge.subprocess.check_output", side_effect=lambda *a: json.dumps([obj])):
            result = exchange(stack, task, {}, "profile", "image")
            self.assertEqual(result["patch"],item["patch"])
            with self.assertRaisesRegex(ValueError, "stale review"):
                exchange(stack, task, {"delivery":vars(self.d)},"profile","image")
            with self.assertRaisesRegex(ValueError, "binding mismatch"):
                exchange(stack, task, {}, "other","image")
            obj["Mounts"].append({"Source":"/var/run/docker.sock"})
            with self.assertRaisesRegex(ValueError, "unexpected Worker"):
                exchange(stack, task, {}, "profile","image")
