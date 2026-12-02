"""Exercise isolated native editing, app-server restart, resume and cancellation offline."""
import argparse
import asyncio
from contextlib import asynccontextmanager, contextmanager
import json
from pathlib import Path
import subprocess
import uuid


def docker(*args):
    return subprocess.check_output(["docker", *args], text=True, timeout=30).strip()


@contextmanager
def container(role, network, image, command):
    identity = docker("create", "--name", "sb-native-" + role + "-" + uuid.uuid4().hex,
        "--network", network, "--pull=never", "--read-only", "--cap-drop", "ALL",
        "--security-opt", "no-new-privileges", "--user", "10002:10002",
        "--tmpfs", "/tmp:rw,exec,mode=1777", "-e", "HOME=/tmp", "--entrypoint", "/bin/sh",
        image, "-ec", command)
    try:
        docker("start", identity)
        yield identity
    finally:
        docker("rm", "-f", identity)


class FixtureClient:
    def __init__(self, process):
        self.process = process
        self.sequence = 0
        self.turns = {}
        self.started = set()

    async def send(self, frame):
        self.process.stdin.write(json.dumps(frame).encode() + b"\n")
        await self.process.stdin.drain()

    async def receive(self):
        line = await self.process.stdout.readline()
        if not line:
            raise RuntimeError("native fixture process stopped")
        frame = json.loads(line)
        if frame.get("method") == "turn/started":
            self.started.add(frame["params"]["turn"]["id"])
        if frame.get("method") == "turn/completed":
            turn = frame["params"]["turn"]
            self.turns[turn["id"]] = turn["status"]
        return frame

    async def call(self, method, params):
        self.sequence += 1
        await self.send({"id": self.sequence, "method": method, "params": params})
        while True:
            frame = await self.receive()
            if "id" in frame:
                if frame["id"] != self.sequence or "result" not in frame:
                    raise RuntimeError(f"native fixture request failed: {method}: {frame.get('error')}")
                return frame["result"]

    async def start_turn(self, thread_id):
        response = await self.call("turn/start", {"threadId": thread_id,
            "environments": [{"environmentId": "worker", "cwd": "/tmp"}],
            "input": [{"type": "text", "text": "Run the synthetic Worker check."}]})
        return response["turn"]["id"]

    async def expect_terminal(self, turn_id, expected):
        while turn_id not in self.turns:
            await self.receive()
        status = self.turns.pop(turn_id)
        if status != expected:
            raise RuntimeError(f"native fixture turn ended with {status}, expected {expected}")


@asynccontextmanager
async def client(holder):
    options = ['model_provider="fixture"', 'model="gpt-5.4"', 'model_providers.fixture.name="Fixture"',
               'model_providers.fixture.base_url="http://127.0.0.1:7433/v1"',
               'model_providers.fixture.wire_api="responses"', 'model_providers.fixture.requires_openai_auth=false']
    args = [value for option in options for value in ("-c", option)]
    run = 'echo "$$" > /tmp/native-app-server.pid; exec codex app-server "$@"'
    process = await asyncio.create_subprocess_exec("docker", "exec", "-i", holder, "/bin/sh", "-ec", run, "codex", *args,
        stdin=asyncio.subprocess.PIPE, stdout=asyncio.subprocess.PIPE, stderr=asyncio.subprocess.DEVNULL, limit=1 << 20)
    try:
        rpc = FixtureClient(process)
        await rpc.call("initialize", {"clientInfo": {"name": "switchback_probe", "version": "1"},
                                      "capabilities": {"experimentalApi": True}})
        await rpc.send({"method": "initialized"})
        await rpc.call("environment/add", {"environmentId": "worker", "execServerUrl": "ws://127.0.0.1:7432",
                                           "connectTimeoutMs": 5000})
        yield rpc
    finally:
        process.stdin.close()
        docker("exec", holder, "/bin/sh", "-ec", 'kill -TERM "$(cat /tmp/native-app-server.pid)" || true')
        try:
            await asyncio.wait_for(process.wait(), 4)
        except asyncio.TimeoutError:
            process.kill()
            await process.wait()
            raise RuntimeError("native fixture process did not stop after termination") from None


async def prove(image):
    start_worker = "touch /tmp/worker-marker; exec codex exec-server --listen ws://127.0.0.1:7432"
    start_holder = "touch /tmp/holder-marker; exec sleep 120"
    # Only the loopback network namespace is shared. Mounts and PIDs remain separate.
    with container("exec", "none", image, start_worker) as worker:
        fixture = Path(__file__).with_name("native_fixture.py").read_text()
        docker("exec", "-d", worker, "python3", "-c", fixture)
        with container("control", "container:" + worker, image, start_holder) as holder:
            async with client(holder) as first:
                result = await first.call("thread/start", {"cwd": "/tmp", "approvalPolicy": "never",
                    "sandbox": "danger-full-access", "environments": [{"environmentId": "worker", "cwd": "/tmp"}]})
                thread = result["thread"]["id"]
                await first.expect_terminal(await first.start_turn(thread), "completed")
            docker("exec", worker, "test", "-f", "/tmp/proved")
            if docker("exec", worker, "cat", "/tmp/native-patch.txt") != "worker-only":
                raise RuntimeError("native patch did not reach the Worker")
            docker("exec", holder, "test", "!", "-e", "/tmp/shell-started")
            docker("exec", holder, "test", "!", "-e", "/tmp/native-patch.txt")

            async with client(holder) as resumed:
                result = await resumed.call("thread/resume", {"threadId": thread, "cwd": "/tmp",
                    "approvalPolicy": "never", "sandbox": "danger-full-access"})
                if result["thread"]["id"] != thread:
                    raise RuntimeError("app-server resumed a different thread")
                await resumed.expect_terminal(await resumed.start_turn(thread), "completed")
                docker("exec", worker, "test", "-f", "/tmp/native-resumed")
                docker("exec", holder, "test", "!", "-e", "/tmp/resume-attempt")
                turn = await resumed.start_turn(thread)
                while turn not in resumed.started:
                    await resumed.receive()
                await resumed.call("turn/interrupt", {"threadId": thread, "turnId": turn})
                await resumed.expect_terminal(turn, "interrupted")
            print("native Worker shell, patch, resumed execution and interruption passed; real model calls: 0")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--worker-image", required=True)
    args = parser.parse_args()
    image = docker("image", "inspect", "--format", "{{.Id}}", "--", args.worker_image)
    asyncio.run(asyncio.wait_for(prove(image), 60))
