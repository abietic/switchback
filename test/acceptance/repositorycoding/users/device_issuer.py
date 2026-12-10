"""Disposable, internal-only issuer. Only a test harness can approve this device."""

import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import secrets
from urllib.parse import parse_qs


class Issuer(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def reply(self, code, body):
        data = json.dumps(body).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        if not 0 < length < 8192:
            self.reply(400, {})
            return
        payload = self.rfile.read(length)
        if self.path == "/api/accounts/deviceauth/usercode":
            self.reply(200, dict(device_auth_id=self.server.device, user_code=self.server.code, interval="1"))
        elif self.path == "/api/accounts/deviceauth/token":
            req = json.loads(payload)
            if req.get("device_auth_id") != self.server.device or req.get("user_code") != self.server.code:
                self.reply(403, {})
            elif not self.server.gate.exists():
                self.reply(403, {})
            else:
                self.reply(
                    200,
                    dict(
                        authorization_code=self.server.grant,
                        code_challenge="fixture-challenge",
                        code_verifier="fixture-verifier",
                    ),
                )
        elif self.path == "/oauth/token":
            req = (
                json.loads(payload)
                if self.headers.get_content_type() == "application/json"
                else {k: v[0] for k, v in parse_qs(payload.decode()).items()}
            )
            if req.get("code") == self.server.grant and req.get("grant_type") == "authorization_code":
                self.reply(200, {**self.server.tokens, "token_type": "Bearer", "expires_in": 3600})
            else:
                self.reply(400, dict(error="invalid_grant"))
        else:
            self.reply(404, {})


if __name__ == "__main__":
    with ThreadingHTTPServer(("0.0.0.0", 8082), Issuer) as server:
        server.gate = Path("/gates/authorize-a")
        server.device = secrets.token_hex(16)
        server.code = secrets.token_hex(4).upper()
        server.grant = secrets.token_urlsafe(32)
        server.tokens = json.loads(Path("/fixture-grant").read_bytes())
        server.serve_forever()
