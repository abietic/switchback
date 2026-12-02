"""Check where a native thread executes shell commands, using two disposable containers."""
import argparse
import asyncio
import json
from pathlib import Path
import subprocess
import uuid


def docker(*args):
    return subprocess.check_output(["docker", *args], text=True, timeout=30).strip()


def common(name):
    return ["--name", name, "--pull=never", "--read-only", "--cap-drop", "ALL",
            "--security-opt", "no-new-privileges", "--user", "10002:10002",
            "--tmpfs", "/tmp:rw,exec,mode=1777", "-e", "HOME=/tmp", "--entrypoint", "/bin/sh"]


async def prove(image):
    suffix = uuid.uuid4().hex
    worker = "sb-native-exec-" + suffix
    holder = "sb-native-control-" + suffix
    # Both loopbacks share a network namespace with no network devices except lo.
    # The processes keep distinct mount and PID namespaces.
    worker_id = docker("create", "--network", "none", *common(worker), image, "-ec",
                       "touch /tmp/worker-marker; exec codex exec-server --listen ws://127.0.0.1:7432")
    try:
        docker("start", worker_id)
        docker("exec", "-d", worker_id, "python3", "-c", Path(__file__).with_name("native_fixture.py").read_text())
        holder_id = docker("create", "-i", "--network", "container:" + worker_id, *common(holder),
                           image, "-ec", """touch /tmp/holder-marker
exec codex app-server -c 'model_provider="fixture"' -c 'model="gpt-5.4"' \
    -c 'model_providers.fixture.name="Fixture"' -c 'model_providers.fixture.base_url="http://127.0.0.1:7433/v1"' \
    -c 'model_providers.fixture.wire_api="responses"' -c 'model_providers.fixture.requires_openai_auth=false'""")
        try:
            process = await asyncio.create_subprocess_exec("docker", "start", "-ai", holder_id,
                stdin=asyncio.subprocess.PIPE, stdout=asyncio.subprocess.PIPE,
                stderr=asyncio.subprocess.DEVNULL, limit=1 << 20)
            try:
                seq = 0
                async def request(method, params):
                    nonlocal seq
                    seq += 1
                    msg = {"id": seq, "method": method, "params": params}
                    process.stdin.write(json.dumps(msg).encode() + b"\n")
                    await process.stdin.drain()
                    while line := await process.stdout.readline():
                        frame = json.loads(line)
                        if frame.get("id") == seq:
                            if "error" in frame:
                                # This probe uses synthetic state, no accounts or auth exchanges.
                                raise RuntimeError(f"{method} rejected: {frame['error']['message']}")
                            return frame["result"]
                    raise RuntimeError(f"{method}: app-server stopped")

                await request("initialize", {"clientInfo": {"name": "switchback_probe", "version": "1"},
                                             "capabilities": {"experimentalApi": True}})
                process.stdin.write(b'{"method":"initialized"}\n')
                await request("environment/add", {"environmentId": "worker", "execServerUrl": "ws://127.0.0.1:7432",
                                                  "connectTimeoutMs": 5000})
                thread = await request("thread/start", {"cwd": "/tmp", "ephemeral": True, "approvalPolicy": "never",
                    "sandbox": "danger-full-access",
                    "environments": [{"environmentId": "worker", "cwd": "/tmp"}]})
                await request("turn/start", {"threadId": thread["thread"]["id"],
                    "input": [{"type": "text", "text": "Run the synthetic Worker isolation check."}]})
                while line := await process.stdout.readline():
                    event = json.loads(line)
                    if event.get("method") == "turn/completed":
                        if event["params"]["turn"]["status"] != "completed":
                            raise RuntimeError(f"synthetic turn failed: {event['params']['turn']['error']}")
                        break
                else:
                    raise RuntimeError("app-server stopped before the native turn settled")
                docker("exec", worker_id, "test", "-f", "/tmp/proved")
                if docker("exec", worker_id, "cat", "/tmp/native-patch.txt") != "worker-only":
                    raise RuntimeError("native patch did not reach the Worker")
                docker("exec", holder_id, "test", "!", "-e", "/tmp/shell-started")
                docker("exec", holder_id, "test", "!", "-e", "/tmp/native-patch.txt")
                print("native turn executed exec_command and apply_patch in the isolated Worker; real model calls: 0")
            finally:
                process.stdin.close()
                docker("rm", "-f", holder_id)
                await process.wait()
        except BaseException:
            subprocess.run(["docker", "rm", "-f", holder_id], capture_output=True)
            raise
    finally:
        docker("rm", "-f", worker_id)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--worker-image", required=True)
    args = parser.parse_args()
    image = docker("image", "inspect", "--format", "{{.Id}}", "--", args.worker_image)
    asyncio.run(asyncio.wait_for(prove(image), 40))
