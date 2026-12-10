"""Manage the M1 operator's personal Codex sign-in outside all Worker mounts."""
import argparse
import asyncio
from contextlib import contextmanager
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import sys


VERSION = "codex-cli 0.144.1"
DEVICE_URL = "https://auth.openai.com/codex/device"


class AccountError(Exception):
    """Only fixed, operator-safe messages may leave this boundary."""


def private_directory(path):
    path.mkdir(mode=0o700, exist_ok=True)
    info = path.lstat()
    if (not stat.S_ISDIR(info.st_mode) or info.st_uid != os.geteuid()
            or info.st_mode & 0o077 or path.resolve() != path):
        raise AccountError("account directory must be private, owned and free of symlinks")


@contextmanager
def account_home(root, tenant, actor):
    if not root.is_absolute() or not tenant or not actor:
        raise AccountError("absolute account root and operator identities are required")
    private_directory(root)
    scope = json.dumps(["codex", tenant, actor], ensure_ascii=False).encode()
    home = root / hashlib.sha256(scope).hexdigest()
    private_directory(home)
    # A directory lock lasts until all native account operations have stopped.
    lock = os.open(home, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise AccountError("account connection is busy") from None
        private_directory(home / "codex")
        yield home
    finally:
        os.close(lock)


class AccountRPC:
    def __init__(self, process):
        self.process = process
        self.sequence = 0
        self.login_events = {}

    async def send(self, frame):
        self.process.stdin.write(json.dumps(frame).encode() + b"\n")
        await self.process.stdin.drain()

    async def read(self):
        line = await self.process.stdout.readline()
        if not line:
            raise AccountError("Codex account service stopped")
        frame = json.loads(line)
        if not isinstance(frame, dict):
            raise AccountError("unexpected account protocol response")
        if frame.get("method") == "account/login/completed" and "id" not in frame:
            event = frame.get("params", {})
            login = event.get("loginId")
            if isinstance(login, str) and len(self.login_events) < 8:
                self.login_events[login] = event.get("success") is True
        return frame

    async def request(self, method, params=None):
        self.sequence += 1
        request = {"id": self.sequence, "method": method}
        if params is not None:
            request["params"] = params
        await self.send(request)
        while True:
            frame = await self.read()
            if "id" not in frame:
                continue
            if (frame.get("id") != self.sequence or "method" in frame
                    or "error" in frame or not isinstance(frame.get("result"), dict)):
                raise AccountError("Codex rejected the account operation or returned an unexpected response")
            return frame["result"]

    async def status(self):
        result = await self.request("account/read", {"refreshToken": False})
        if "account" in result and result["account"] is None:
            return "disconnected"
        if isinstance(result.get("account"), dict) and result["account"].get("type") == "chatgpt":
            return "connected"
        raise AccountError("unexpected account type in this subscription connection")

    async def limits(self):
        result = await self.request("account/rateLimits/read")
        snapshot = result.get("rateLimits")
        if not isinstance(snapshot, dict):
            raise AccountError("Codex returned an invalid usage window")
        windows = {}
        for name in ("primary", "secondary"):
            entry = snapshot.get(name)
            if entry is None:
                continue
            if not isinstance(entry, dict):
                raise AccountError("Codex returned an invalid usage window")
            used = entry.get("usedPercent")
            if type(used) is not int or not 0 <= used <= 100:
                raise AccountError("Codex returned an invalid usage percentage")
            window = {"usedPercent": used, "remainingPercent": 100 - used}
            for field in ("windowDurationMins", "resetsAt"):
                value = entry.get(field)
                if value is not None:
                    if type(value) is not int or value < 0:
                        raise AccountError("Codex returned an invalid usage window")
                    window[field] = value
            windows[name] = window
        return json.dumps({"state": "connected", "windows": windows})

    async def manage(self, action, show_device):
        await self.request("initialize", {"clientInfo": {"name": "switchback_account", "version": "1"}})
        await self.send({"method": "initialized"})
        if action == "disconnect":
            await self.request("account/logout")
            if await self.status() != "disconnected":
                raise AccountError("Codex did not confirm logout")
            return "disconnected"
        state = await self.status()
        if action == "limits":
            return await self.limits() if state == "connected" else json.dumps({"state": state})
        if action == "status" or state == "connected" and action != "reconnect":
            return state
        login = await self.request("account/login/start", {"type": "chatgptDeviceCode"})
        code = login.get("userCode")
        login_id = login.get("loginId")
        if (login.get("type") != "chatgptDeviceCode" or login.get("verificationUrl") != DEVICE_URL
                or not isinstance(code, str) or not re.fullmatch(r"[A-Z0-9-]{6,24}", code)
                or not isinstance(login_id, str) or not login_id):
            raise AccountError("invalid device authorization response")
        show_device(DEVICE_URL, code)
        while login_id not in self.login_events:
            frame = await self.read()
            if "id" in frame:
                raise AccountError("unexpected request during device authorization")
        if not self.login_events[login_id] or await self.status() != "connected":
            raise AccountError("device authorization did not complete")
        return "connected"


async def execute(binary, home, action, show_device):
    env = {"HOME": str(home), "CODEX_HOME": str(home / "codex"), "PATH": "/usr/local/bin:/usr/bin:/bin"}
    options = {"env": env, "cwd": home, "stderr": asyncio.subprocess.DEVNULL,
               "stdout": asyncio.subprocess.PIPE}
    check = await asyncio.create_subprocess_exec(binary, "--version", **options)
    try:
        output, _ = await asyncio.wait_for(check.communicate(), 10)
        if check.returncode or output.strip() != VERSION.encode():
            raise AccountError("expected the pinned Codex CLI version 0.144.1")
    finally:
        if check.returncode is None:
            check.kill()
            await check.wait()
    process = await asyncio.create_subprocess_exec(
        binary, "app-server", "-c", 'cli_auth_credentials_store="file"',
        stdin=asyncio.subprocess.PIPE, **options)
    try:
        timeout = 900 if action in ("connect", "reconnect") else 30
        return await asyncio.wait_for(AccountRPC(process).manage(action, show_device), timeout)
    finally:
        if process.returncode is None:
            process.terminate()
            try:
                await asyncio.wait_for(process.wait(), 3)
            except asyncio.TimeoutError:
                process.kill()
                await process.wait()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("status", "connect", "disconnect", "limits"))
    parser.add_argument("--account-root", type=Path, required=True)
    parser.add_argument("--tenant", required=True)
    parser.add_argument("--actor", required=True)
    parser.add_argument("--codex", type=Path, required=True)
    args = parser.parse_args()
    os.umask(0o077)
    if not args.codex.is_absolute():
        parser.error("supply the absolute path of the operator-installed Codex binary")
    if args.action == "connect" and not sys.stderr.isatty():
        parser.error("connect requires a private interactive terminal for the device code")
    def show_device(url, code):
        print(f"Open {url} and enter {code}", file=sys.stderr, flush=True)
    try:
        with account_home(args.account_root, args.tenant, args.actor) as home:
            print(asyncio.run(execute(args.codex, home, args.action, show_device)))
    except AccountError as error:
        parser.exit(1, f"{error}\n")
    except (OSError, ValueError, TypeError, AttributeError, asyncio.TimeoutError):
        parser.exit(1, "Codex account operation failed or timed out\n")


if __name__ == "__main__":
    main()
