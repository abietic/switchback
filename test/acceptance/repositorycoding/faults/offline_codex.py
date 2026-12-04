#!/usr/bin/env python3
"""Test-image entrypoint: native Codex with a loopback Responses fixture."""
import json
import os
import signal
import subprocess
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

CODEX = "/opt/switchback/node_modules/.bin/codex-original"
MODES = {"seed", "expired", "quota", "crash", "after-expired", "after-quota", "after-crash"}


def record(mode, event):
    with (Path.home() / "fault-events.jsonl").open("a") as stream:
        print(json.dumps({"mode": mode, "event": event}), file=stream)


class Responses(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        self.rfile.read(int(self.headers["Content-Length"]))
        mode = self.server.mode
        record(mode, "model request")
        if mode == "crash":
            os.killpg(self.server.process.pid, signal.SIGKILL)
            self.close_connection = True
            return
        if mode in ("expired", "quota"):
            if mode == "expired":
                status, error = 401, {"type": "invalid_request_error", "code": "invalid_api_key",
                                      "message": "Fixture credential expired"}
            else:
                status, error = 429, {"type": "usage_limit_reached", "message": "Fixture quota reached",
                                      "plan_type": "plus", "resets_in_seconds": 300}
            record(mode, f"http {status}")
            body = json.dumps({"error": error}).encode()
            media_type = "application/json"
        else:
            self.server.requests += 1
            if self.server.requests == 1:
                item = {"type": "function_call", "call_id": "call_edit", "name": "exec_command",
                        "arguments": json.dumps({"cmd": f"echo {mode} > proof.txt && cat proof.txt"})}
            else:
                item = {"type": "message", "id": "msg", "role": "assistant", "content": [
                    {"type": "output_text", "text": "Updated proof.txt and verified its content."}]}
            response = {"id": f"resp-{self.server.requests}"}
            events = [{"type": "response.created", "response": response},
                      {"type": "response.output_item.done", "item": item},
                      {"type": "response.completed", "response": response}]
            status, media_type = 200, "text/event-stream"
            body = "".join("data: " + json.dumps(e) + "\n\n" for e in events).encode()
        self.send_response(status)
        self.send_header("Content-Type", media_type)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def main():
    if sys.argv[1:2] != ["app-server"]:
        os.execv(CODEX, [CODEX, *sys.argv[1:]])
    mode = Path("/home/switchback-agent/fixture-mode").read_text().strip()
    if mode not in MODES:
        sys.exit("unknown fixture mode")
    with ThreadingHTTPServer(("127.0.0.1", 0), Responses) as server:
        options = ['model_provider="fixture"', 'model="gpt-5.4"', 'model_providers.fixture.name="Fixture"',
                   f'model_providers.fixture.base_url="http://127.0.0.1:{server.server_port}/v1"',
                   'model_providers.fixture.wire_api="responses"', 'model_providers.fixture.requires_openai_auth=false',
                   'model_providers.fixture.request_max_retries=0', 'model_providers.fixture.stream_max_retries=0']
        process = subprocess.Popen([CODEX, *sys.argv[1:], *[a for opt in options for a in ("-c", opt)]],
                                   stdin=subprocess.PIPE, start_new_session=True)
        server.process, server.mode, server.requests = process, mode, 0

        def forward():
            for line in sys.stdin.buffer:
                request = json.loads(line)
                if request.get("method") == "account/read":
                    account = {"type": "chatgpt", "email": "fixture@example.invalid", "planType": "plus"}
                    print(json.dumps({"id": request["id"], "result": {"account": account,
                                      "requiresOpenaiAuth": False}}), flush=True)
                else:
                    process.stdin.write(line)
                    process.stdin.flush()
            process.stdin.close()

        def terminate(*_):
            if process.poll() is None:
                os.killpg(process.pid, signal.SIGTERM)

        signal.signal(signal.SIGTERM, terminate)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        threading.Thread(target=forward, daemon=True).start()
        status = process.wait()
        record(mode, f"app-server exit {status}")
        # A daemon thread may still be waiting on the native holder's stdin.
        os._exit(int(status != 0))


if __name__ == "__main__":
    main()
