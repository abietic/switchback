import json
from pathlib import Path
from tempfile import TemporaryDirectory
from unittest import TestCase
from unittest.mock import Mock

from faults.exercise import FaultRun, digest


class FaultAcceptanceTest(TestCase):
    def setUp(self):
        self.run = FaultRun.__new__(FaultRun)
        self.tmp = TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.run.path = Path(self.tmp.name)

    def test_extra_settlement_fails_even_when_terminal_record_looks_valid(self):
        row = "session|run|turn|failed|failed|subscription_login_required|3|3|now|now|settlement|message"
        self.run.sql = Mock(side_effect=[row, "1|1|2|1|1|1"])
        with self.assertRaisesRegex(RuntimeError, "unexpected outcome counts"):
            self.run.settlement("task", "expired")

    def test_changed_historical_patch_fails_with_unchanged_task_revision(self):
        original = b"original patch"
        (self.run.path / "seed.patch").write_bytes(original)
        self.run.completed = {"seed": {"task": "task", "final_revision": 5,
                                       "artifact": "artifact", "sha256": digest(original)}}
        self.run.task_projection = Mock(return_value={"data": {"status": "completed", "revision": 5}})
        self.run.request = Mock(return_value=b"changed patch")
        with self.assertRaisesRegex(RuntimeError, "historical patch changed"):
            self.run.history("after-crash")

    def test_crash_requires_started_native_turn_without_completion(self):
        path = self.run.path / "data/session/acp.raw.jsonl"
        path.parent.mkdir(parents=True)
        frames = [
            {"method": "turn/start", "params": {"_meta": {"switchback": {"agent_turn_id": "turn"}}}},
            {"method": "native/started", "params": {"agentTurnId": "turn", "native": {"kind": "started", "turn": "native"}}},
            {"method": "native/terminal", "params": {"agentTurnId": "turn", "native": {"kind": "terminal", "status": "failed"}}},
        ]
        path.write_text("".join(json.dumps({"type": "codex.native_projection", "frame": json.dumps(f)}) + "\n" for f in frames))
        with self.assertRaisesRegex(RuntimeError, "crashed process supplied a terminal response"):
            self.run.native_turn({"session": "session", "turn": "turn"}, "crash")
