"""Deterministic tool-calling model fixture. Runs only on the isolated acceptance network."""
import hmac
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path

CONTROL = Path("/run/fixture-control")
TOKEN = Path("/run/fixture/relay-credential")


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        if self.path not in ("/chat/completions", "/v1/chat/completions") or not hmac.compare_digest(
            self.headers.get("Authorization", ""), "Bearer " + TOKEN.read_text().strip()
        ):
            self.send_error(403)
            return
        data = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        tools = {tool["function"]["name"]: tool["function"] for tool in data.get("tools", []) if "function" in tool}
        previous = [m for m in data["messages"] if m.get("role") == "tool"]
        if previous:
            if "SB_REPOSITORY_TEST_PASSED" not in str(previous[-1].get("content")):
                self.send_error(422, "coding tool did not return the expected test result")
                print("fixture-test-result-missing", flush=True)
                return
            delta = {"role": "assistant", "content": "The regression test ran successfully in the Worker."}
            reason = "stop"
        else:
            tool = next((v for k, v in tools.items() if k.rsplit(".", 1)[-1] in ("exec_command", "shell_command", "shell")), None)
            if not tool:
                print("fixture-no-shell-tool", sorted(tools), flush=True)
                self.send_error(422, "missing shell tool")
                return
            command = (CONTROL / "test-command").read_text()
            keys = tool["parameters"].get("properties", {})
            if "cmd" in keys:
                args = {"cmd": command, "yield_time_ms": 1000 * 60}
            elif tool["name"].endswith("shell_command"):
                args = {"command": command, "timeout_ms": 120000}
            else:
                args = {"command": ["/bin/sh", "-c", command], "timeout_ms": 120000}
            delta = {"role": "assistant", "tool_calls": [{"index": 0, "id": "call_repository_test",
                     "type": "function", "function": {"name": tool["name"], "arguments": json.dumps(args)}}]}
            reason = "tool_calls"
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        for part, finish in ((delta, None), ({}, reason)):
            chunk = {"id": "chatcmpl-fixture", "object": "chat.completion.chunk", "created": 1,
                     "model": data["model"], "choices": [{"index": 0, "delta": part, "finish_reason": finish}]}
            self.wfile.write(("data: " + json.dumps(chunk) + "\n\n").encode())
        self.wfile.write(b"data: [DONE]\n\n")
        print("fixture-response-" + reason, flush=True)

    def log_message(self, *_):
        pass


if __name__ == "__main__":
    with ThreadingHTTPServer(("0.0.0.0", 8080), Handler) as server:
        print("stub-relay-ready", flush=True)
        server.serve_forever()
