"""Offline Responses service. The request's bearer, never the Worker name, identifies the account."""
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import re
import time


class Model(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        if self.path not in ("/v1/responses", "/oauth/token"):
            self.send_error(404)
            return
        length = int(self.headers.get("Content-Length", 0))
        if not 0 < length <= 4 << 20:
            self.send_error(400)
            return
        payload = self.rfile.read(length)
        if self.path == "/oauth/token":
            refresh = json.loads(payload).get("refresh_token", "")
            actor = self.server.refresh.get(hashlib.sha256(refresh.encode()).hexdigest())
            print(json.dumps({"event": "refresh_expired" if actor == "a" else "rejected",
                              "case": "a1", "actor": actor}), flush=True)
            body = json.dumps({"error": {"code": "refresh_token_expired", "message": "Fixture token expired"}}).encode()
            self.send_response(401)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        token = self.headers.get("Authorization", "").removeprefix("Bearer ")
        actor = self.server.accounts.get(hashlib.sha256(token.encode()).hexdigest())
        cases = set(re.findall(rb"SBCASE_([a-z]+[0-9]+)", payload))
        case = cases.pop().decode() if len(cases) == 1 else ""
        stale = (self.server.renewed and case == "a2" and
                 hashlib.sha256(token.encode()).hexdigest() != self.server.renewed)
        if not actor or self.server.expected.get(case) != actor or stale:
            print(json.dumps({"event": "rejected", "case": case}), flush=True)
            self.send_error(401)
            return
        print(json.dumps({"event": "authorized", "actor": actor, "case": case}), flush=True)
        if case in self.server.gated:
            until = time.monotonic() + 120
            while not (Path("/fixture/gates") / case).exists():
                if time.monotonic() >= until:
                    self.send_error(504)
                    return
                time.sleep(0.1)
        if case in self.server.faults:
            status = self.server.faults[case]
            error = ({"type": "invalid_request_error", "code": "invalid_api_key", "message": "Fixture login expired"}
                     if status == 401 else {"type": "usage_limit_reached", "message": "Fixture quota reached",
                                             "plan_type": "plus", "resets_in_seconds": 300})
            print(json.dumps({"event": "fault", "case": case, "actor": actor, "status": status}), flush=True)
            body = json.dumps({"error": error}).encode()
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        if any(item.get("type") == "function_call_output" for item in json.loads(payload)["input"]):
            item = {"type": "message", "id": "msg", "role": "assistant", "content": [
                {"type": "output_text", "text": "Wrote and checked proof.txt."}]}
        else:
            item = {"type": "function_call", "call_id": "call_edit", "name": "exec_command",
                    "arguments": json.dumps({"cmd": f"echo {case} > proof.txt && cat proof.txt"})}
        response = {"id": "resp-" + case}
        frames = [{"type": "response.created", "response": response},
                  {"type": "response.output_item.done", "item": item},
                  {"type": "response.completed", "response": response}]
        body = "".join("data: " + json.dumps(frame) + "\n\n" for frame in frames).encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


if __name__ == "__main__":
    config = json.loads(Path("/fixture/accounts.json").read_bytes())
    with ThreadingHTTPServer(("0.0.0.0", 8081), Model) as server:
        server.refresh = config.get("refresh", {})
        server.renewed = config.get("renewed")
        server.gated = config.get("gated", [])
        server.faults = config.get("faults", {})
        server.accounts = config["accounts"]
        server.expected = config["expected"]
        server.serve_forever()
