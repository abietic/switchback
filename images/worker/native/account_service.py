"""One private Unix socket and one enrolled user's account volume."""

import argparse
import asyncio
import fcntl
import json
import os
from pathlib import Path
import signal
import stat

from codex_account import AccountError, account_home, execute


class AccountConnection:
    def __init__(self, root, tenant, actor, binary):
        self.root, self.tenant, self.actor, self.binary = root, tenant, actor, binary
        self.login = None
        self.snapshot = None
        self.status_lock = asyncio.Lock()

    def device(self, _url, code):
        self.snapshot = {"state": "awaiting_authorization", "user_code": code}

    async def native(self, action):
        with account_home(self.root, self.tenant, self.actor) as home:
            return await execute(self.binary, home, action, self.device)

    async def authorize(self, action):
        try:
            await self.native(action)
            self.snapshot = None
        except AccountError as exc:
            state = "busy" if str(exc) == "account connection is busy" else "failed"
            self.snapshot = {"state": state}
        except (OSError, ValueError, TypeError, AttributeError, asyncio.TimeoutError):
            self.snapshot = {"state": "failed"}

    async def handle(self, action):
        if action not in ("status", "connect", "reconnect"):
            return {"state": "unavailable"}
        if self.login is not None and not self.login.done():
            return self.snapshot or {"state": "starting"}
        if action != "status":
            if self.status_lock.locked():
                return {"state": "busy"}
            self.snapshot = {"state": "starting"}
            self.login = asyncio.create_task(self.authorize(action))
            return self.snapshot
        if self.snapshot is not None:
            result, self.snapshot = self.snapshot, None
            return result
        if self.status_lock.locked():
            return {"state": "busy"}
        async with self.status_lock:
            try:
                return {"state": await self.native("status")}
            except AccountError as exc:
                return {"state": "busy" if str(exc) == "account connection is busy" else "unavailable"}
            except (OSError, ValueError, TypeError, AttributeError, asyncio.TimeoutError):
                return {"state": "unavailable"}

    async def client(self, reader, writer):
        try:
            line = await asyncio.wait_for(reader.readline(), 3)
            message = await self.handle(line.decode("ascii").rstrip("\n"))
            writer.write(json.dumps(message).encode() + b"\n")
            await writer.drain()
        except (OSError, ValueError, asyncio.TimeoutError):
            pass
        finally:
            writer.close()
            await writer.wait_closed()


async def serve(conn, control):
    info = control.lstat()
    if (
        not stat.S_ISDIR(info.st_mode)
        or info.st_uid != os.geteuid()
        or info.st_mode & 0o077
        or control.resolve() != control
    ):
        raise AccountError("invalid private account control directory")
    lock = os.open(control, os.O_DIRECTORY | os.O_NOFOLLOW)
    p = control / "ctl"
    try:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        if p.is_symlink() or p.exists() and not p.is_socket():
            raise AccountError("invalid account control socket")
        p.unlink(missing_ok=True)
        server = await asyncio.start_unix_server(conn.client, str(p), limit=64)
        stopped = asyncio.Event()
        for sig in (signal.SIGINT, signal.SIGTERM):
            asyncio.get_running_loop().add_signal_handler(sig, stopped.set)
        async with server:
            await stopped.wait()
        if conn.login is not None:
            conn.login.cancel()
            await asyncio.gather(conn.login, return_exceptions=True)
        p.unlink(missing_ok=True)
    finally:
        os.close(lock)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("tenant")
    parser.add_argument("actor")
    args = parser.parse_args()
    os.umask(0o077)
    connection = AccountConnection(
        Path("/home/switchback-agent/accounts"),
        args.tenant,
        args.actor,
        Path("/opt/switchback/node_modules/.bin/codex"),
    )
    asyncio.run(serve(connection, Path("/run/sb-control")))
