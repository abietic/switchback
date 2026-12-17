"""Exercise the 000030 -> 000031 -> 000030 transition on one disposable deployment."""

import hashlib
import json
import re
from urllib.error import URLError

from exercise_users import UsersRun, ROOT, bind, docker, main, require, wait_for


class RolloutRun(UsersRun):
    keys = ("a1", "b1", "a2", "b2", "a3", "b3")
    migration = "000031_subscription_capacity_slots.sql"

    def preflight(self):
        super().preflight()
        cfg = json.loads(self.args.config.read_bytes())
        self.current = self.backend_image
        prev = cfg["previous_backend_image"]
        require(
            re.fullmatch(r"sha256:[a-f0-9]{64}", prev) and prev != self.current,
            "supply two distinct immutable Backend images",
        )
        require(
            docker("image", "inspect", "--format", "{{.Id}}", prev) == prev, "previous Backend image missing"
        )
        self.backend_image = self.previous = prev

    def stage_postgres_inputs(self):
        # This fixture exercises only the capacity transition, including downgrade.
        require(super().stage_postgres_inputs() == "000032", "unexpected migration set")
        (self.path / "migrations" / "000032_argus_patch_review_jobs.sql").unlink()
        (self.path / "migrations" / self.migration).unlink()
        return "000030"

    def make_accounts(self):
        super().make_accounts()
        self.gates = self.path / "gates"
        self.gates.mkdir()
        self.model_mounts = bind(self.gates, "/fixture/gates")
        config = self.path / "model.json"
        model = json.loads(config.read_bytes())
        model["gated"] = ["a2", "b2"]
        config.write_text(json.dumps(model))

    def launch(self, name, *options):
        if name == self.backend and not hasattr(self, "backend_options"):
            self.backend_options = options[:-1]
        super().launch(name, *options)

    def schema(self, version):
        slots = "t" if version == "000031" else "f"
        shape = self.sql("""SELECT max(version),
            EXISTS (SELECT 1 FROM information_schema.columns
                WHERE table_name='first_report_capacity_reservations' AND column_name='slot')
            FROM switchback_schema_migrations""")
        require(shape == version + "|" + slots, "migration ledger and physical schema differ")
        return version

    def switch(self, upgrade):
        require(self.capacity_counts() == "0|0" and not self.workers(), "drain before switching")
        cid = self.services[self.backend]
        docker("stop", cid)
        require(
            docker("inspect", "--format", "{{.State.Status}}", cid) == "exited", "old process still running"
        )
        docker("rm", cid)
        del self.services[self.backend]
        source = ROOT / "migrations" / self.migration
        staged = self.path / "migrations" / self.migration
        if upgrade:
            staged.write_bytes(source.read_bytes())
            staged.chmod(0o644)
            docker(
                "exec",
                "-e",
                "PGUSER=switchback",
                "-e",
                "PGDATABASE=switchback",
                self.postgres,
                "/opt/switchback/migrate-postgres.sh",
            )
            self.schema("000031")
            image, slots = self.current, "2"
        else:
            down = source.read_text().split("-- migrate:down\n")[1]
            self.sql(
                "BEGIN;\n"
                + down
                + "\nDELETE FROM switchback_schema_migrations WHERE version='000031';\nCOMMIT;"
            )
            staged.unlink()
            self.schema("000030")
            image, slots = self.previous, "1"
        self.backend_image = image
        # Reuse the exact same database, working directory, user registry and account volumes.
        # Install the slot env before the image, preserving all original mounts and arguments.
        self.launch(
            self.backend, *self.backend_options, "-e", "SWITCHBACK_SUBSCRIPTION_SLOTS=" + slots, image
        )
        require(docker("inspect", "--format", "{{.Image}}", self.backend) == image, "wrong Backend running")
        docker("exec", self.web, "nginx", "-s", "reload")

        def ready():
            try:
                return bool(self.request("/api/v1/tasks/create-options"))
            except (URLError, OSError, RuntimeError):
                return False

        wait_for(ready, "replacement Backend did not become available")

    def history(self):
        checked = {}
        for key, item in self.completed.items():
            self.actor = key[0]
            view = "/api/v1/views/task_summary/" + item["task"]
            patch = "/api/v1/artifacts/" + item["artifact"] + "/content"
            data = self.request(patch)
            require(
                self.await_state(item["task"], "completed")["revision"] == item["final_revision"]
                and len(data) == item["bytes"]
                and "sha256:" + hashlib.sha256(data).hexdigest() == item["sha256"]
                and data == (self.path / (key + ".patch")).read_bytes(),
                "historical Task or patch changed",
            )
            for endpoint in (view, patch):
                self.request(endpoint, actor="b" if self.actor == "a" else "a", expected=404)
            checked[key] = item["sha256"]
        return checked

    def verify_cases(self):
        versions = [self.schema("000030")]
        require(
            docker("inspect", "--format", "{{.Image}}", self.backend) == self.previous,
            "wrong initial Backend",
        )
        self.verify_task("a1")
        self.verify_task("b1")
        baseline = self.history()
        self.switch(True)
        versions.append(self.schema("000031"))
        require(self.history() == baseline, "upgrade changed old history")
        a = self.submit("a2")
        b = self.submit("b2")

        def barred():
            events = [json.loads(line) for line in docker("logs", self.model).splitlines()]
            return {"a2", "b2"} <= {e["case"] for e in events if e["event"] == "authorized"}

        wait_for(barred, "both users must reach the model before releasing either Task", 100)
        reservations = self.sql(
            "SELECT task_id,slot FROM first_report_capacity_reservations ORDER BY slot"
        ).splitlines()
        require(
            len(reservations) == 2
            and {r.split("|")[0] for r in reservations} == {a[0], b[0]}
            and [r.split("|")[1] for r in reservations] == ["1", "2"]
            and self.capacity_counts() == "2|2",
            "two simultaneous reservations missing",
        )
        (self.gates / "a2").touch()
        self.verify_task("a2", a, resident=1)
        (self.gates / "b2").touch()
        self.verify_task("b2", b)
        upgraded = self.history()
        self.switch(False)
        versions.append(self.schema("000030"))
        require(self.history() == upgraded, "downgrade changed delivered history")
        self.verify_task("a3")
        self.verify_task("b3")
        final = self.history()
        events = [json.loads(line) for line in docker("logs", self.model).splitlines()]
        require(
            events
            and all(e["event"] == "authorized" and e["actor"] == e["case"][0] for e in events)
            and {e["case"] for e in events} == set(self.keys),
            "model credential evidence mismatch",
        )
        for label, item in self.completed.items():
            require(item["volume"] == self.accounts[label[0]], "account volume changed")
        capacity = self.capacity_counts()
        require(capacity == "0|0", "residual capacity after downgrade")
        return dict(
            engine=self.args.engine_id,
            previous=self.previous,
            current=self.current,
            schemas=versions,
            initial=baseline,
            dual=upgraded,
            after_rollback=final,
            tasks=self.completed,
            overlapping_tasks=reservations,
            final_capacity=capacity,
        )


if __name__ == "__main__":
    main(RolloutRun)
