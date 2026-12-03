import asyncio
import contextlib
import io
import json
from pathlib import Path
import runpy
import tempfile
import unittest
from unittest.mock import patch


account = runpy.run_path(str(Path(__file__).resolve().parents[3] / "scripts/codex_account.py"))

FAKE_CODEX = '''#!/usr/bin/env python3
import json, os, sys
from pathlib import Path
if sys.argv[1] == "--version":
    print("codex-cli 0.144.1")
    sys.exit()
assert set(os.environ).isdisjoint({"OPENAI_API_KEY", "CHATGPT_AUTH_TOKEN"})
assert Path.cwd() == Path(os.environ["HOME"])
state = Path(os.environ["CODEX_HOME"]) / "fixture-login"
def emit(data):
    print(json.dumps(data), flush=True)
for line in sys.stdin:
    request = json.loads(line)
    method = request["method"]
    if method == "initialized":
        continue
    result = {}
    if method == "account/read":
        result["account"] = {"type": "chatgpt", "email": "private@example.invalid"} if state.exists() else None
    elif method == "account/login/start":
        assert request["params"]["type"] == "chatgptDeviceCode"
        result = {"type": "chatgptDeviceCode", "verificationUrl": "https://auth.openai.com/codex/device",
                  "userCode": "ABCD-1234", "loginId": "fixture"}
        state.touch()
        # The transport may interleave notifications and responses.
        emit({"method": "account/login/completed", "params": {"loginId":"other","success":False}})
        emit({"method": "account/login/completed", "params": {"loginId":"fixture","success":True}})
    elif method == "account/logout":
        state.unlink(missing_ok=True)
    elif method == "account/rateLimits/read":
        result = {"rateLimits": {"primary": {"usedPercent": 17, "resetsAt": 200, "extra": "private"},
                                 "secondary": {"usedPercent": 83, "windowDurationMins": 300},
                                 "credits": {"balance": "private"}}}
    else:
        assert method == "initialize"
    emit({"id":request["id"], "result":result})
'''


class AccountTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        base = Path(tmp.name).resolve()
        self.root = base / "accounts"
        self.binary = base / "codex"
        self.binary.write_text(FAKE_CODEX)
        self.binary.chmod(0o755)
        self.codes = []

    def invoke(self, action, actor="local"):
        with account["account_home"](self.root, "tenant", actor) as home:
            return asyncio.run(account["execute"](self.binary, home, action,
                               lambda url, code: self.codes.append((url, code))))

    def test_persistence_logout_and_actor_isolation(self):
        with patch.dict("os.environ", {"OPENAI_API_KEY": "fixture", "CHATGPT_AUTH_TOKEN": "fixture"}):
            self.assertEqual(self.invoke("status"), "disconnected")
            self.assertEqual(self.invoke("connect"), "connected")
            self.assertEqual(self.invoke("connect"), "connected")
            self.assertEqual(self.codes, [(account["DEVICE_URL"], "ABCD-1234")])
            self.assertEqual(json.loads(self.invoke("limits")), {"state": "connected",
                "windows": {"primary": {"usedPercent": 17, "remainingPercent": 83, "resetsAt": 200},
                            "secondary": {"usedPercent": 83, "remainingPercent": 17,
                                          "windowDurationMins": 300}}})
            self.assertEqual(self.invoke("status", "another"), "disconnected")
            self.assertEqual(self.invoke("disconnect"), "disconnected")
            self.assertEqual(self.invoke("status"), "disconnected")
            self.assertEqual(json.loads(self.invoke("limits")), {"state": "disconnected"})

    def test_limits_remaining_percent_boundaries(self):
        self.binary.write_text(FAKE_CODEX.replace('"usedPercent": 17', '"usedPercent": 0').replace(
            '"usedPercent": 83', '"usedPercent": 100'))
        self.assertEqual(self.invoke("connect"), "connected")
        self.assertEqual(json.loads(self.invoke("limits"))["windows"], {
            "primary": {"usedPercent": 0, "remainingPercent": 100, "resetsAt": 200},
            "secondary": {"usedPercent": 100, "remainingPercent": 0, "windowDurationMins": 300},
        })

    def test_rejects_shared_directory_symlink_and_concurrent_owner(self):
        home = account["account_home"]
        with home(self.root, "tenant", "user"):
            with self.assertRaisesRegex(account["AccountError"], "busy"):
                with home(self.root, "tenant", "user"):
                    self.fail("acquired twice")
        alias = self.root.parent / "alias"
        alias.symlink_to(self.root)
        with self.assertRaises(account["AccountError"]), home(alias, "tenant", "user"):
            pass
        self.root.chmod(0o755)
        with self.assertRaises(account["AccountError"]), home(self.root, "tenant", "user"):
            pass

    def test_rejects_unexpected_login_destination_and_private_diagnostics(self):
        self.binary.write_text(FAKE_CODEX.replace("auth.openai.com", "example.invalid"))
        with self.assertRaisesRegex(account["AccountError"], "invalid device"):
            self.invoke("connect")
        self.assertEqual(self.codes, [])
        output = io.StringIO()
        self.binary.write_text(FAKE_CODEX.replace('emit({"id":request["id"], "result":result})',
            'print("private-error-text", file=sys.stderr); emit({"id":999, "error":{"message":"private-error-text"}})'))
        with contextlib.redirect_stderr(output), self.assertRaises(account["AccountError"]) as error:
            self.invoke("status")
        self.assertNotIn("private-error-text", str(error.exception) + output.getvalue())
