import asyncio
import importlib.util
from pathlib import Path
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT / "scripts"))
spec = importlib.util.spec_from_file_location(
    "account_service", ROOT / "images/worker/native/account_service.py"
)
service = importlib.util.module_from_spec(spec)
spec.loader.exec_module(service)


class AccountServiceTests(unittest.IsolatedAsyncioTestCase):
    async def test_concurrent_reconnect_keeps_each_account_independent(self):
        with tempfile.TemporaryDirectory() as d:
            root = Path(d).resolve()
            a, b = [
                service.AccountConnection(root, "tenant", actor, Path("/fixture/codex"))
                for actor in ("a", "b")
            ]
            gate = asyncio.Event()
            calls = []

            async def fake(binary, home, action, device):
                calls.append((home, action))
                marker = home / "codex" / "logged-in"
                if action == "status":
                    return "connected" if marker.is_file() else "disconnected"
                device("https://auth.openai.com/codex/device", "ABCD-1234")
                await gate.wait()
                marker.touch()
                return "connected"

            from unittest.mock import patch

            with patch.object(service, "execute", fake):
                self.assertEqual(await b.handle("status"), {"state": "disconnected"})
                self.assertEqual(await a.handle("reconnect"), {"state": "starting"})
                await asyncio.sleep(0)
                pending = {"state": "awaiting_authorization", "user_code": "ABCD-1234"}
                self.assertEqual(await a.handle("status"), pending)
                self.assertEqual(await a.handle("reconnect"), pending)
                self.assertEqual(await b.handle("status"), {"state": "disconnected"})
                gate.set()
                await a.login
                self.assertEqual(await a.handle("status"), {"state": "connected"})
                self.assertEqual(await b.handle("status"), {"state": "disconnected"})
                self.assertEqual(sum(action == "reconnect" for _, action in calls), 1)
                self.assertEqual(len({home for home, _ in calls}), 2)
                with service.account_home(root, "tenant", "a"):
                    self.assertEqual(await a.handle("status"), {"state": "busy"})
                    self.assertEqual(await b.handle("status"), {"state": "disconnected"})
