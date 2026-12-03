"""Offline Responses fixture for the native remote-environment contract test."""
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import time


class Responses(BaseHTTPRequestHandler):
    def do_POST(self):
        # Results are verified in both independent filesystems by the test driver.
        self.rfile.read(int(self.headers.get("Content-Length", "0")))
        self.server.count += 1
        number = self.server.count
        if number == 6:
            # Keep the model response pending until the native client interrupts its Turn.
            time.sleep(20)
            return
        if number > 6:
            self.send_error(409)
            return
        if number == 1:
            command = "touch /tmp/shell-started && test -f /tmp/worker-marker && test ! -e /tmp/holder-marker && touch /tmp/proved"
            item = {"type": "function_call", "call_id": "call_worker", "name": "exec_command",
                    "arguments": json.dumps({"cmd": command})}
        elif number == 2:
            item = {"type": "custom_tool_call", "call_id": "call_patch", "name": "apply_patch",
                    "input": "*** Begin Patch\n*** Add File: /tmp/native-patch.txt\n+worker-only\n*** End Patch"}
        elif number == 4:
            item = {"type": "function_call", "call_id": "call_resume", "name": "exec_command",
                    "arguments": json.dumps({"cmd": "touch /tmp/resume-attempt; test -f /tmp/proved && touch /tmp/native-resumed"})}
        else:
            item = {"type": "message", "id": "msg", "role": "assistant",
                    "content": [{"type": "output_text", "text": "Done"}]}
        response = {"id": f"resp-{number}"}
        events = [{"type": "response.created", "response": response},
                  {"type": "response.output_item.done", "item": item},
                  {"type": "response.completed", "response": response}]
        body = "".join("data: " + json.dumps(e) + "\n\n" for e in events).encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *_):
        pass


with HTTPServer(("127.0.0.1", 7433), Responses) as server:
    server.count = 0
    server.serve_forever()
