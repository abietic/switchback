"""Reauthorize the faulted owner through the authenticated Web route while its peer works."""

import json
import os

from dual import DualRun
from exercise_users import HERE, Run, bind, main, require, wait_for


class ConnectedRun(DualRun):
    manage_account = True
    keys = ("a1", "b1", "b2", "a2")
    gated = ("a1", "b1")

    def make_accounts(self):
        super().make_accounts()
        self.controls = self.path / "account-controls"
        self.controls.mkdir()
        self.grant = self.path / "issuer-grant.json"
        self.grant.write_text(json.dumps(self.renewed["tokens"]))
        del self.renewed
        self.grant.chmod(0o400)
        for volume in self.accounts.values():
            p = self.controls / volume.removeprefix("switchback-codex-account-")
            p.mkdir(mode=0o700)
            os.chown(p, 10002, 10002)

    def launch(self, name, *options):
        if name == self.backend:
            Run.launch(
                self,
                self.network + "-issuer",
                "--network-alias",
                "users-issuer",
                "--read-only",
                "--cap-drop",
                "ALL",
                *bind(HERE / "device_issuer.py", "/issuer.py"),
                *bind(self.grant, "/fixture-grant"),
                *bind(self.gates, "/gates"),
                "--user",
                "0:0",
                "--entrypoint",
                "python3",
                self.worker_image,
                "-B",
                "/issuer.py",
            )
            for actor, volume in self.accounts.items():
                scope = volume.removeprefix("switchback-codex-account-")
                # Only A receives the synthetic device-grant RPC. Status stays native.
                program = (
                    "import runpy,sys;sys.path.insert(0,'/opt/switchback/native'); import codex_account; "
                    "sys.path.insert(0,'/fixture');from pathlib import Path; "
                    "import device_rpc_fixture as fixture; "
                    "fixture.install(Path('/home/switchback-agent/accounts'),sys.argv[1],sys.argv[2],"
                    "'http://users-issuer:8082') if sys.argv[2].startswith('user-a-') else None; "
                    "runpy.run_path('/opt/switchback/native/account_service.py',run_name='__main__')"
                )
                Run.launch(
                    self,
                    self.network + "-account-" + actor,
                    "--read-only",
                    "--security-opt",
                    "no-new-privileges",
                    "--user",
                    "10002:10002",
                    "--cap-drop",
                    "ALL",
                    "--log-driver",
                    "none",
                    "--tmpfs",
                    "/tmp:rw,mode=1777,size=32m",
                    "--mount",
                    "type=volume,src=" + volume + ",dst=/home/switchback-agent",
                    *bind(self.controls / scope, "/run/sb-control", True),
                    *bind(HERE / "device_rpc_fixture.py", "/fixture/device_rpc_fixture.py"),
                    "--entrypoint",
                    "python3",
                    self.worker_image,
                    "-B",
                    "-c",
                    program,
                    self.tenant,
                    self.user(actor),
                )
            options = (*bind(self.controls, "/run/sb-accounts"), *options)
        super().launch(name, *options)

    def page(self, mode, record, peer):
        # The browser opens the owned connection link and starts a native device login.
        super().page(mode, record, peer)
        pending = json.loads(self.request("/api/v1/subscription", actor="a"))
        require(
            pending["state"] == "awaiting_authorization" and bool(pending["user_code"]),
            "no pending device authorization",
        )
        other = json.loads(self.request("/api/v1/subscription", actor="b"))
        require(
            other.get("state") in ("connected", "busy") and "user_code" not in other,
            "peer saw authorization challenge",
        )
        self.request("/api/v1/subscription/reconnect", {"actor": self.user("a")}, actor="b", expected=400)

    def recover_login(self, actor):
        require(
            actor == "a" and {"b1", "b2"} <= self.completed.keys(), "peer did not close and accept both Tasks"
        )
        require(
            json.loads(self.request("/api/v1/subscription", actor="a"))["state"] == "awaiting_authorization",
            "device login ended before peer finished",
        )
        (self.gates / "authorize-a").touch()
        wait_for(
            lambda: json.loads(self.request("/api/v1/subscription", actor="a")).get("state") == "connected",
            "native authorization did not persist to the owner's account",
            45,
        )

    def verify_cases(self):
        self.request("/api/v1/subscription", actor="", expected=401)
        result = self.round("a1", "b1", "b2", "a2", "expired")
        events = self.events()
        require(
            any(e["event"] == "refresh_expired" for e in events)
            and any(e["case"] == "a2" and e["event"] == "authorized" for e in events)
            and all(e["actor"] == e["case"][0] for e in events),
            "old or foreign credential used after reconnect",
        )
        require(self.capacity_counts() == "0|0", "account recovery retained a slot")
        for label, t in self.completed.items():
            path = "/api/v1/artifacts/" + t["artifact"] + "/content"
            require(
                self.request(path, actor=label[0]) == (self.path / (label + ".patch")).read_bytes(),
                "history changed",
            )
        return dict(
            engine=self.args.engine_id,
            round=result,
            tasks=self.completed,
            model=events,
            final_capacity=self.capacity_counts(),
        )

    def cleanup(self):
        try:
            super().cleanup()
        finally:
            (self.path / "issuer-grant.json").unlink(missing_ok=True)


if __name__ == "__main__":
    main(ConnectedRun)
