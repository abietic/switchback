"""Test the device RPC against the isolated issuer; status and Task traffic stay native."""

import asyncio
import datetime
import hashlib
import json
import os
import tempfile
from urllib.error import HTTPError
from urllib.parse import urlsplit
from urllib.request import build_opener, ProxyHandler, Request

import codex_account


def install(root, tenant, actor, issuer):
    location = urlsplit(issuer)
    assert (
        location.scheme == "http" and location.hostname in ("users-issuer", "127.0.0.1") and not location.path
    )
    assert actor == "a" or actor.startswith("user-a-")
    # No real identity, provider token or external provider is accepted by this fixture.
    home = root / hashlib.sha256(json.dumps(["codex", tenant, actor]).encode()).hexdigest() / "codex"
    opener = build_opener(ProxyHandler({}))

    def post(path, data):
        req = Request(
            issuer + path, data=json.dumps(data).encode(), headers={"Content-Type": "application/json"}
        )
        with opener.open(req, timeout=3) as response:
            return json.load(response)

    class FixtureRPC(codex_account.AccountRPC):
        pending = None

        async def request(self, method, params=None):
            if method != "account/login/start":
                return await super().request(method, params)
            assert params == {"type": "chatgptDeviceCode"}
            self.pending = await asyncio.to_thread(
                post, "/api/accounts/deviceauth/usercode", {"client_id": "disposable"}
            )
            return {
                "type": "chatgptDeviceCode",
                "verificationUrl": codex_account.DEVICE_URL,
                "userCode": self.pending["user_code"],
                "loginId": self.pending["device_auth_id"],
            }

        async def read(self):
            if self.pending is None:
                return await super().read()
            await asyncio.sleep(0.3)
            try:
                grant = await asyncio.to_thread(post, "/api/accounts/deviceauth/token", self.pending)
            except HTTPError as error:
                if error.code == 403:
                    return {"method": "fixture/pending"}
                raise
            data = await asyncio.to_thread(
                post,
                "/oauth/token",
                {"grant_type": "authorization_code", "code": grant["authorization_code"]},
            )
            assert data["account_id"] == "a"
            tokens = {k: data[k] for k in ("access_token", "id_token", "refresh_token", "account_id")}
            login = {
                "auth_mode": "chatgpt",
                "tokens": tokens,
                "last_refresh": datetime.datetime.now(datetime.timezone.utc).isoformat(),
            }
            with tempfile.NamedTemporaryFile(mode="w", dir=home, delete=False) as f:
                json.dump(login, f)
                f.flush()
                os.fsync(f.fileno())
            os.replace(f.name, home / "auth.json")
            login_id = self.pending["device_auth_id"]
            self.pending = None
            self.login_events[login_id] = True
            return {"method": "account/login/completed", "params": {"loginId": login_id, "success": True}}

    codex_account.AccountRPC = FixtureRPC
