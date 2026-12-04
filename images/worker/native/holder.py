"""Trusted per-runtime Codex app-server holder. The Worker can submit scoped turns only."""
import asyncio
import contextlib
import json
import os
from pathlib import Path
import re
import socket
import struct
import sys

from codex_account import account_home, AccountError

SOCKET = "/run/switchback-secrets/native.sock"
CODEX = "/opt/switchback/node_modules/.bin/codex"
ENVIRONMENT = [{"cwd": "/workspace", "environmentId": "worker"}]
POLICY = {"cwd": "/workspace", "approvalPolicy": "never", "sandbox": "danger-full-access"}
MAX_LINE = 4 << 20


async def send(writer, value):
    writer.write(json.dumps(value, separators=(",", ":")).encode() + b"\n")
    await writer.drain()


async def read(reader):
    line = await reader.readline()
    if not line:
        raise EOFError()
    frame = json.loads(line)
    if not isinstance(frame, dict):
        raise ValueError("invalid frame")
    return frame


class Native:
    def __init__(self, process):
        self.process = process
        self.seq = 0
        self.pending = {}
        self.events = asyncio.Queue(256)

    async def pump(self):
        try:
            while True:
                frame = await read(self.process.stdout)
                if "id" in frame and "method" in frame:
                    # Never accept a provider callback requesting credentials, approvals or user input.
                    await send(self.process.stdin, {"id": frame["id"], "error": {"code": -32601, "message": "unsupported"}})
                elif "id" in frame:
                    future = self.pending.pop(frame["id"], None)
                    if future is None:
                        raise ValueError("unmatched response")
                    if future.done():
                        continue
                    if "result" in frame:
                        future.set_result(frame["result"])
                    else:
                        future.set_exception(AccountError("native_request_rejected"))
                elif frame.get("method") in {"item/completed", "turn/started", "turn/completed", "thread/tokenUsage/updated"}:
                    await self.events.put(frame)
        finally:
            for future in self.pending.values():
                if not future.done():
                    future.set_exception(AccountError("native_connection_closed"))
            await self.events.put(None)

    async def call(self, method, params):
        self.seq += 1
        current = self.seq
        future = asyncio.get_running_loop().create_future()
        self.pending[current] = future
        await send(self.process.stdin, {"id": current, "method": method, "params": params})
        return await asyncio.wait_for(future, 60)


async def native_turn(rpc, reader, writer, thread, prompt):
    result = await rpc.call("turn/start", {"threadId": thread, "environments": ENVIRONMENT,
                            "input": [{"type": "text", "text": prompt}]})
    turn = result["turn"]["id"]
    await send(writer, {"kind": "started", "turn": turn})
    cancel = asyncio.create_task(read(reader))
    started = interrupt = False
    try:
        while True:
            event_task = asyncio.create_task(rpc.events.get())
            try:
                waiting = {event_task, cancel} if cancel is not None else {event_task}
                done, _ = await asyncio.wait(waiting, return_when=asyncio.FIRST_COMPLETED)
                if cancel in done:
                    if cancel.result() != {"op": "cancel"}:
                        raise ValueError("invalid control request")
                    cancel = None
                    interrupt = True
                if started and interrupt:
                    await rpc.call("turn/interrupt", {"threadId": thread, "turnId": turn})
                    interrupt = False
                if event_task not in done:
                    continue
                event = event_task.result()
                if not event:
                    raise AccountError("native_connection_lost")
                method, params = event["method"], event["params"]
                if params.get("threadId") != thread:
                    continue
                if method in ("turn/started", "turn/completed"):
                    if params["turn"]["id"] != turn:
                        continue
                    if method == "turn/started":
                        started = True
                        if interrupt:
                            await rpc.call("turn/interrupt", {"threadId": thread, "turnId": turn})
                            interrupt = False
                    else:
                        status = params["turn"]["status"]
                        failure = params["turn"].get("error") or {}
                        error = failure.get("codexErrorInfo")
                        code = next(iter(error), "") if isinstance(error, dict) else error
                        # Codex 0.144 tags a transport 401 as "other" on some provider routes.
                        # Only classify its fixed status prefix. Never forward the response body.
                        if code == "other" and str(failure.get("message", "")).startswith("unexpected status 401 Unauthorized:"):
                            code = "unauthorized"
                        allowed = {"usageLimitExceeded", "unauthorized", "contextWindowExceeded", "httpConnectionFailed",
                                   "responseStreamConnectionFailed", "serverOverloaded", "responseTooManyFailedAttempts"}
                        return {"kind": "terminal", "status": status, "turn": turn,
                                "error": code if code in allowed else ""}
                elif params.get("turnId") == turn:
                    if method == "thread/tokenUsage/updated":
                        usage = params.get("tokenUsage", {}).get("total", {})
                        await send(writer, {"kind": "usage", "turn": turn,
                                   "tokens": {k: v for k, v in usage.items() if k in ("inputTokens","outputTokens","totalTokens") and type(v) is int}})
                    elif method == "item/completed":
                        item = params["item"]
                        kind = item["type"]
                        if kind == "agentMessage":
                            await send(writer, {"kind": "message", "turn": turn, "text": item["text"][:262144]})
                        elif kind in ("commandExecution", "fileChange"):
                            await send(writer, {"kind": "tool", "turn": turn, "tool": kind, "id": item["id"],
                                "status": item.get("status"), "command": item.get("command", "")[:8192],
                                "exitCode": item.get("exitCode")})
            finally:
                if not event_task.done():
                    event_task.cancel()
                await asyncio.gather(event_task, return_exceptions=True)
    finally:
        if cancel is not None:
            cancel.cancel()
            await asyncio.gather(cancel, return_exceptions=True)


async def handle(reader, writer, tenant, actor, session):
    process = pump = None
    try:
        peer = writer.get_extra_info("socket").getsockopt(socket.SOL_SOCKET, socket.SO_PEERCRED, 12)
        if struct.unpack("3i", peer)[1] != 0:
            return
        req = await asyncio.wait_for(read(reader), 15)
        if req.get("op") != "open" or not isinstance(req.get("thread"), str):
            raise ValueError("invalid open")
        with account_home(Path("/home/switchback-agent/accounts"), tenant, actor) as home:
            owner = home / ("thread-" + session)
            previous = req["thread"]
            if previous and (not owner.exists() or owner.read_text() != previous):
                raise AccountError("thread_ownership_mismatch")
            if not previous and owner.exists():
                raise AccountError("existing_session_requires_resume")
            env = {"HOME": str(home), "CODEX_HOME": str(home / "codex"), "PATH": "/usr/local/bin:/usr/bin:/bin"}
            command = [CODEX, "app-server", "-c", 'cli_auth_credentials_store="file"', "-c", 'web_search="disabled"',
                       "-c", "features.multi_agent=false", "-c", "features.memories=false", "-c", "features.plugins=false"]
            process = await asyncio.create_subprocess_exec(*command, env=env, cwd=home, stdin=asyncio.subprocess.PIPE,
                stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.DEVNULL, limit=MAX_LINE)
            rpc = Native(process)
            pump = asyncio.create_task(rpc.pump())
            try:
                await rpc.call("initialize", {"clientInfo": {"name": "switchback_native", "version": "1"},
                               "capabilities": {"experimentalApi": True}})
                await send(process.stdin, {"method": "initialized"})
                status = await rpc.call("account/read", {"refreshToken": False})
                if (status.get("account") or {}).get("type") != "chatgpt":
                    raise AccountError("subscription_login_required")
                await rpc.call("environment/add", {"environmentId": "worker",
                               "execServerUrl": "ws://127.0.0.1:7432", "connectTimeoutMs": 10000})
                if previous:
                    response = await rpc.call("thread/resume", dict(POLICY, threadId=previous))
                else:
                    response = await rpc.call("thread/start", dict(POLICY, environments=ENVIRONMENT))
                thread = response["thread"]["id"]
                if not re.fullmatch(r"[a-zA-Z0-9_-]{1,128}", thread) or (previous and thread != previous):
                    raise AccountError("invalid_thread_identity")
                if not previous:
                    with owner.open("x") as out:
                        out.write(thread)
                await send(writer, {"kind": "ready", "thread": thread, "model": response.get("model", "")})
                req = await read(reader)
                if req.get("op") != "prompt" or not isinstance(req.get("text"), str) or not req["text"]:
                    raise ValueError("invalid prompt")
                terminal = await native_turn(rpc, reader, writer, thread, req["text"])
            finally:
                if process.returncode is None:
                    with contextlib.suppress(ProcessLookupError):
                        process.terminate()
                    try:
                        await asyncio.wait_for(process.wait(), 3)
                    except asyncio.TimeoutError:
                        process.kill()
                        await process.wait()
                pump.cancel()
                await asyncio.gather(pump, return_exceptions=True)
        # Accept the next Turn only after the previous process has relinquished the account.
        await send(writer, terminal)
    except AccountError as exc:
        with contextlib.suppress(OSError):
            await send(writer, {"kind": "error", "error": str(exc)})
    except (EOFError, ValueError, OSError, KeyError, TypeError, asyncio.TimeoutError):
        with contextlib.suppress(OSError):
            await send(writer, {"kind": "error", "error": "native_service_unavailable"})
    finally:
        writer.close()


async def main():
    tenant, actor, session = sys.argv[1:]
    if not re.fullmatch(r"[A-Za-z0-9_-]{1,128}", session):
        raise ValueError("invalid session identity")
    os.umask(0o177)
    with contextlib.suppress(FileNotFoundError):
        os.unlink(SOCKET)
    server = await asyncio.start_unix_server(lambda r,w: handle(r,w,tenant,actor,session), SOCKET, limit=MAX_LINE)
    os.chmod(SOCKET, 0o600)
    os.setgroups([])
    os.setgid(10002)
    os.setuid(10002)
    os.umask(0o077)
    async with server:
        await server.serve_forever()


if __name__ == "__main__":
    asyncio.run(main())
