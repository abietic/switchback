"""Host-only startup cases. No VM, Docker daemon, model, account or network required."""
import copy
import datetime as dt
import hashlib
import json
from pathlib import Path
import socket
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import Mock, patch

ROOT = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT / "scripts"))
import workbench_recovery as w
from workbench_recovery import context, inventory
from workbench_recovery.common import digest


def image(n):
    return "sha256:" + f"{n:064x}"


class ReleaseTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.body = "-- migrate:up\nSELECT 1;\n-- migrate:down\n"
        for i in (1, 2):
            (self.root / f"{i:06d}_example.sql").write_text(self.body)
        self.target = w.migration_set(self.root)
        self.rev = "b" * 40
        self.images = dict(backend_image=image(1), web_image=image(2), worker_image=image(3), postgres_image=image(4))
        self.good = dict(migrations=self.target, revision=self.rev, images=self.images)
        self.old = dict(migrations=dict(self.target, count=1, schema="000001"), revision="a" * 40)
        self.hint = dict(schema="000001", images={"backend_image": "mutable:tag"})
        self.probes = []

    def lookup(self, ref):
        self.probes.append(ref)
        return dict(id=ref, os="linux", arch="arm64", revision="" if ref == image(4) else self.rev)

    def select(self, choices=None, probe=None):
        return w.select_release(revision=self.rev, architecture="arm64", target=self.target,
                                launcher=self.hint, releases=[self.old, self.good] if choices is None else choices,
                                inspect_image=probe or self.lookup)

    def test_replace_entire_set_without_editing_or_inspecting_old_hint(self):
        previous = copy.deepcopy(self.hint)
        result = self.select()
        self.assertEqual(result["release"], self.good)
        self.assertEqual(self.probes, list(self.images.values()))
        self.assertEqual(self.hint, previous)
        self.assertEqual(result["actions"], ["replace_stale_schema_declaration", "select_complete_pinned_image_set"])
        self.hint = dict(schema=self.target["schema"], images=self.images)
        self.assertEqual(self.select()["actions"], [])

    def test_same_number_different_bytes(self):
        (self.root / "000001_example.sql").write_text(self.body.replace("SELECT 1", "SELECT 2"))
        self.target = w.migration_set(self.root)
        with self.assertRaises(w.Blocked):
            self.select()
        self.assertEqual(self.probes, [])

    def test_corrupt_migrations(self):
        for name, text in (("000004_gap.sql", self.body), ("000002_dup.sql", self.body),
                           ("bad.sql", self.body), ("000003_empty.sql", ""),
                           ("000003_alt.sql", "-- migrate:down\n-- migrate:up\n")):
            path = self.root / name
            path.write_text(text)
            with self.subTest(name=name), self.assertRaises(w.Blocked):
                w.migration_set(self.root)
            path.unlink()
        (self.root / "000003_link.sql").symlink_to("000001_example.sql")
        with self.assertRaises(w.Blocked):
            w.migration_set(self.root)

    def test_no_cross_release_fallback(self):
        for choices in ([], [self.old], [self.good, self.good], [dict(self.good, revision="a" * 40)],
                        [dict(self.good, images={})], [dict(self.good, images=dict(self.images, web_image=image(3)))],
                        [dict(self.good, images=dict(self.images, worker_image="mutable:tag"))]):
            with self.subTest(choices=choices), self.assertRaises(w.Blocked):
                self.select(choices)
        self.assertEqual(self.probes, [])

    def test_all_image_proofs_required(self):
        for role in self.images:
            for update in (None, {"os": "other"}, {"arch": "other"}, {"id": image(9)}, {"revision": None}):
                if role == "postgres_image" and update == {"revision": None}:
                    continue

                def probe(ref):
                    if self.images[role] != ref:
                        return self.lookup(ref)
                    return None if update is None else dict(self.lookup(ref), **update)

                with self.subTest(role=role, change=update), self.assertRaises(w.Blocked):
                    self.select(probe=probe)

    def test_recheck_empty_stack(self):
        args = dict(target=self.target, staged=self.target, versions=["000001", "000002"],
                    owned=True, ready=True, tasks=0)
        w.verify_new_stack(**args)
        for update in (dict(staged=dict(self.target, digest="d" * 64)), dict(versions=["000002"]),
                       dict(versions=["000002", "000001"]), dict(owned=False), dict(ready=False),
                       dict(tasks=1), dict(tasks=False)):
            with self.subTest(change=update), self.assertRaises(w.Blocked):
                w.verify_new_stack(**dict(args, **update))

    def test_reconcile_only_the_exact_manual_creation(self):
        row = dict(operation="create_task", resource_type="Task", resource_id="task-example",
                   response_status=202, idempotency_key="attempt", acceptance_mode="manual",
                   workspace_revision_id="git-example")
        args = dict(key="attempt", workspace_revision="git-example", receipts=[row], tasks=1)
        self.assertEqual(w.resolve_creation(**args)["task"], "task-example")
        for update in ([dict(tasks=x) for x in (0, 2, True)] + [dict(receipts=[]), dict(receipts=[row, row])]
                       + [dict(receipts=[dict(row, **{k: "unexpected"})]) for k in row]):
            with self.subTest(change=update), self.assertRaises(w.Blocked):
                w.resolve_creation(**dict(args, **update))


class ContextTest(unittest.TestCase):
    def setUp(self):
        # Use a filesystem socket only. No VM or daemon listens here.
        temp = tempfile.TemporaryDirectory(dir="/tmp")
        self.addCleanup(temp.cleanup)
        root = Path(temp.name).resolve()
        self.config = root / "isolated"
        self.config.mkdir(mode=0o700)
        self.sock = root / "probe" / "docker.sock"
        self.sock.parent.mkdir()
        sock = socket.socket(socket.AF_UNIX)
        self.addCleanup(sock.close)
        sock.bind(str(self.sock))
        self.guest = Mock(return_value="lab")
        self.options = dict(profile="probe", config=self.config, socket=self.sock, expected="lab",
                            guest=self.guest, forbidden={"live"}, repair=True)
        self.created = False
        self.writes = 0
        self.endpoint = "unix://" + str(self.sock)
        self.binding = self.endpoint
        self.named = self.direct = "lab"
        self.timeout = False
        self.lose_write = False
        runner = patch.object(context, "_docker", side_effect=self.docker)
        self.command = runner.start()
        self.addCleanup(runner.stop)

    def docker(self, root, *args):
        self.assertEqual(root, self.config)
        if args[0] == "--host":
            self.assertEqual(args[1], self.endpoint)
            return self.direct
        if args[0] == "--context":
            self.assertEqual(args[1], "colima-probe")
            return self.named
        if args[:2] == ("context", "ls"):
            return "default\ncolima-probe" if self.created else "default"
        if args[:2] == ("context", "inspect"):
            return self.binding
        self.assertEqual(args, ("context", "create", "colima-probe", "--docker", "host=" + self.endpoint))
        self.writes += 1
        self.created = not self.lose_write
        if self.timeout:
            raise subprocess.TimeoutExpired("synthetic", 1)
        return ""

    def test_recover_once_then_only_read(self):
        self.assertEqual(w.private_context(**self.options), "create_private_context")
        self.assertEqual(w.private_context(**self.options), "use_verified_context")
        self.assertEqual(self.writes, 1)

    def test_uncertain_write_reconciles_once(self):
        self.timeout = True
        self.assertEqual(w.private_context(**self.options), "recovered_context_response")
        self.assertEqual(self.writes, 1)

    def test_uncertain_absence_or_wrong_binding_never_retries(self):
        self.timeout = self.lose_write = True
        with self.assertRaises(w.Blocked):
            w.private_context(**self.options)
        self.assertEqual(self.writes, 1)

    def test_verify_only_and_identity_conflicts_never_write(self):
        for override in (dict(repair=False), dict(profile="default"), dict(forbidden={"lab"}),
                         dict(guest=lambda: "other"), dict(expected="different")):
            with self.subTest(override=override), self.assertRaises(w.Blocked):
                w.private_context(**dict(self.options, **override))
        self.created = True
        for name in ("binding", "direct", "named"):
            with patch.object(self, name, "other"), self.assertRaises(w.Blocked):
                w.private_context(**self.options)
        self.assertEqual(self.writes, 0)

    def test_guest_changed_just_before_write(self):
        self.guest.side_effect = ["lab", "other"]
        with self.assertRaises(w.Blocked):
            w.private_context(**self.options)
        self.assertEqual(self.writes, 0)

    def test_config_scope(self):
        self.config.chmod(0o755)
        with self.assertRaises(w.Blocked):
            w.private_context(**self.options)
        self.config.chmod(0o700)
        (self.config / "contexts").symlink_to(self.config.parent)
        with self.assertRaises(w.Blocked):
            w.private_context(**self.options)
        self.command.assert_not_called()

    def test_readiness_deadline_and_hard_errors(self):
        with patch.object(context.time, "sleep") as wait:
            self.assertEqual(w.await_engine(Mock(side_effect=[w.Initializing(), "lab"])), "lab")
            wait.assert_called_once()
            with patch.object(context.time, "monotonic", side_effect=[0, 10]), self.assertRaises(w.Blocked):
                w.await_engine(Mock(side_effect=w.Initializing()), timeout=5)
            with self.assertRaisesRegex(w.Blocked, "different_guest"):
                w.await_engine(Mock(side_effect=w.Blocked("different_guest")))
            wait.assert_called_once()


class InventoryTest(unittest.TestCase):
    def setUp(self):
        self.rows = []
        self.stamp = "2024-02-01T00:00:00.123456789Z"
        self.worker = self.add("switchback-runtime-historical", {inventory.MANAGED: "worker-runtime"})
        self.fixture = self.stack("retired", stopped=True)
        self.retained = self.stack("retained")
        self.db = self.retained["retained-db"]
        self.sample = dict(engine="selected", volume_metadata="b" * 64, holders=0, mounts=0, containers=self.rows)
        self.options = dict(engine="selected", account="private-account", volume_digest="b" * 64,
                            before=dt.datetime(2024, 5, 1, tzinfo=dt.timezone.utc),
                            exits={hashlib.sha256(self.worker["Id"].encode()).hexdigest(): self.stamp},
                            retained=self.retained, own={}, pins={}, observe=lambda: self.sample,
                            read_counts=lambda cid: (0, 0), read_record=Mock(side_effect=AssertionError))
        self.record = dict(rowproof=["e" * 64], session_hash="c" * 64, quota=0, reservations=1,
                           active_permits=0, active_nonterminal=0, cleanup=[["terminated", True, "confirmed", True]],
                           tasks=[["completed", 6]], sessions=[["closed", 8]], timers=[],
                           turns=["completed"], runs=[["completed", True, True]])

    def add(self, name, labels, stopped=True):
        index = len(self.rows) + 1
        state = dict(Status="exited" if stopped else "running", Pid=0 if stopped else index, Running=not stopped,
                     Paused=False, Dead=False, Restarting=False, FinishedAt=self.stamp, StartedAt="initial")
        row = dict(Id=f"{index:064x}", Name="/" + name, State=state, Labels=labels,
                   HostConfig=dict(RestartPolicy=dict(Name="no")), Mounts=[], Image=image(index))
        self.rows.append(row)
        return row

    def stack(self, name, stopped=False):
        pins = {}
        for role in ("db", "backend", "web"):
            row = self.add(name + "-" + role, {inventory.OWNER: name}, stopped)
            pins[row["Name"][1:]] = dict(id=row["Id"], image=row["Image"])
        return pins

    def run_gate(self, **options):
        return w.admit(**dict(self.options, **options))

    def legacy(self, kind="closed", **changes):
        record = dict(self.record, **changes)
        return dict(read_record=lambda cid: record, read_counts=lambda cid: (1, record["quota"]),
                    pins={"retained-db": dict(self.db, kind=kind, receipt=digest(record))})

    def test_inactive_history_and_complete_new_stack(self):
        other = self.stack("fresh")
        original = copy.deepcopy(self.rows)
        result = self.run_gate(own={k: v["id"] for k, v in other.items()})
        self.assertEqual(result["checked_databases"], 2)
        self.assertEqual(result["historical_exited"], 1)
        self.assertEqual(result["retired_services"]["services"], 3)
        self.assertEqual(original, self.rows)

    def test_incomplete_inventory_and_foreign_services(self):
        for row in self.rows:
            with self.subTest(row=row["Name"]), self.assertRaises(w.Blocked):
                self.run_gate(observe=lambda: dict(self.sample, containers=[r for r in self.rows if r != row]))
        self.stack("foreign")
        with self.assertRaises(w.Blocked):
            self.run_gate()

    def test_known_exit_alone_is_insufficient(self):
        for field, value in (("Pid", False), ("Pid", 1), ("Status", "running"), ("Running", True),
                             ("Paused", True), ("Restarting", True), ("Dead", True), ("FinishedAt", "other")):
            with self.subTest(field=field), patch.dict(self.worker["State"], {field: value}), self.assertRaises(w.Blocked):
                self.run_gate()
        with patch.dict(self.worker["HostConfig"]["RestartPolicy"], Name="always"), self.assertRaises(w.Blocked):
            self.run_gate()
        with self.assertRaises(w.Blocked):
            self.run_gate(exits={})
        with self.assertRaises(w.Blocked):
            self.run_gate(before=dt.datetime(2023, 12, 1, tzinfo=dt.timezone.utc))

    def test_mount_on_any_container_and_holder_block(self):
        for row in self.rows:
            for mounts in (None, [dict(Type="volume", Source="private-account", Destination="/data")],
                           [dict(Type="bind", Source="source", Destination="codex-account")]):
                with self.subTest(row=row["Name"]), patch.dict(row, Mounts=mounts), self.assertRaises(w.Blocked):
                    self.run_gate()
        self.add("holder", {inventory.MANAGED: "native-account-holder"})
        with self.assertRaises(w.Blocked):
            self.run_gate()

    def test_identity_and_capacity_first(self):
        for field, value in (("engine", "other"), ("volume_metadata", "a" * 64),
                             ("holders", 1), ("mounts", 1), ("mounts", False)):
            sql = Mock(side_effect=AssertionError)
            with self.subTest(field=field), self.assertRaises(w.Blocked):
                self.run_gate(observe=lambda: dict(self.sample, **{field: value}), read_counts=sql)
            sql.assert_not_called()
        for usage in ((0, 1), (1, 0), (0, False), (None, 0), (-1, 0)):
            with self.subTest(usage=usage), self.assertRaises(w.Blocked):
                self.run_gate(read_counts=lambda cid: usage)

    def test_drift_at_second_observation(self):
        updated = copy.deepcopy(self.sample)
        updated["containers"][-1]["State"]["Pid"] += 1
        with self.assertRaisesRegex(w.Blocked, "changed_during_probe"):
            self.run_gate(observe=Mock(side_effect=[self.sample, updated]))
        with self.assertRaisesRegex(w.Blocked, "capacity_busy"):
            self.run_gate(read_counts=Mock(side_effect=[(0, 0), (1, 0)]))

    def test_retained_rows_are_reported_not_released(self):
        self.assertEqual(self.run_gate(**self.legacy())["ledger"]["raw_engine"], 1)
        args = self.legacy("lost_before_start", tasks=[["waiting_user", 4]], sessions=[["lost", 5]],
                           runs=[["failed", True, False]], turns=["failed"], quota=1,
                           timers=[["worker_session_absolute_expiry", "pending"], ["worker_session_idle_expiry", "pending"]])
        ledger = self.run_gate(**args)["ledger"]
        self.assertEqual((ledger["raw_engine"], ledger["raw_session"], ledger["retained"]),
                         (1, 1, ["lost_before_start"]))
        args["pins"]["retained-db"]["id"] = "f" * 64
        with self.assertRaises(w.Blocked):
            self.run_gate(**args)

    def test_mutated_or_unsafe_record_even_with_pin(self):
        for change in (dict(active_permits=1), dict(active_nonterminal=1), dict(turns=["running"]),
                       dict(quota=1), dict(cleanup=[["terminated", False, "confirmed", True]]),
                       dict(cleanup=[["terminated", True, "confirmed", False]]), dict(rowproof=[]),
                       dict(timers=[["dispatch", "pending"]]), dict(runs=[["failed", True, False]])):
            with self.subTest(change=change), self.assertRaises(w.Blocked):
                self.run_gate(**self.legacy(**change))
        args = self.legacy()
        args["pins"]["retained-db"]["receipt"] = "0" * 64
        with self.assertRaises(w.Blocked):
            self.run_gate(**args)

    def test_never_discount_rows_in_current_database(self):
        with self.assertRaisesRegex(w.Blocked, "unbound_database"):
            self.run_gate(own={k: v["id"] for k, v in self.retained.items()}, retained={}, **self.legacy())

    def idle_expired(self):
        timers = [["worker_session_absolute_expiry", "pending"], ["worker_session_idle_expiry", "pending"]]
        args = self.legacy("lost_before_start", tasks=[["waiting_user", 4]], sessions=[["lost", 5]],
                           runs=[["failed", True, False]], turns=["failed"], quota=1, timers=timers)
        original = args["read_record"]("db")
        evidence = [dict(kind=kind, state="applied" if i else "pending", expected=1,
                         session=original["session_hash"], bound=True, clear=True, ordered=True,
                         attempts=i, token=i, witness=str(i + 1) * 64)
                    for i, (kind, _) in enumerate(timers)]
        row = dict(original, timers=timers[:1], expiry_evidence=evidence)
        args["read_record"] = lambda cid: row
        return args, row

    def test_only_matching_applied_idle_timer_can_explain_missing_pending_row(self):
        args, row = self.idle_expired()
        before = copy.deepcopy(row)
        pin = copy.deepcopy(args["pins"])
        ledger = self.run_gate(**args)["ledger"]
        self.assertEqual((ledger["raw_engine"], ledger["raw_session"], ledger["retained"]),
                         (1, 1, ["lost_before_start"]))
        self.assertEqual(ledger["timer_receipts"], [digest(row["expiry_evidence"])])
        self.assertEqual((args["pins"], row), (pin, before))
        del row["expiry_evidence"]
        with self.assertRaises(w.Blocked):
            self.run_gate(**args)

    def test_idle_expiry_keeps_original_pin_and_other_capacity_checks(self):
        for changes in (dict(rowproof=["d" * 64]), dict(quota=0), dict(sessions=[["lost", 6]]),
                        dict(tasks=[["waiting_user", 5]]), dict(active_permits=1), dict(active_nonterminal=1),
                        dict(timers=[]), dict(timers=[["dispatch", "pending"]]),
                        dict(cleanup=[["terminated", False, "confirmed", True]])):
            args, row = self.idle_expired()
            row.update(changes)
            with self.subTest(changes=changes), self.assertRaises(w.Blocked):
                self.run_gate(**args)
        args, row = self.idle_expired()
        args["pins"]["retained-db"]["receipt"] = digest(row)
        with self.assertRaises(w.Blocked):
            self.run_gate(**args)

    def test_refuse_unproven_expiry_or_foreign_session(self):
        for i in (0, 1):
            for key, value in (("session", "d" * 64), ("state", "leased"), ("state", "cancelled"),
                               ("state", "dead_letter"), ("kind", "dispatch"), ("ordered", False),
                               ("expected", True), ("expected", 5), ("clear", 1), ("bound", False),
                               ("attempts", False), ("token", 3), ("witness", "")):
                args, row = self.idle_expired()
                row["expiry_evidence"][i][key] = value
                with self.subTest(index=i, field=key, value=value), self.assertRaises(w.Blocked):
                    self.run_gate(**args)
        for indices in ([], [0], [0, 0], [1, 0], [0, 1, 1]):
            args, row = self.idle_expired()
            row["expiry_evidence"] = [row["expiry_evidence"][i] for i in indices]
            with self.assertRaises(w.Blocked):
                self.run_gate(**args)

    def test_idle_expiry_cannot_change_between_samples(self):
        args, row = self.idle_expired()
        other = copy.deepcopy(row)
        other["expiry_evidence"][1]["witness"] = "f" * 64
        args["read_record"] = Mock(side_effect=[row, other])
        with self.assertRaisesRegex(w.Blocked, "changed_during_probe"):
            self.run_gate(**args)

    def test_other_history_cannot_use_expiry_receipts(self):
        proof = self.idle_expired()[1]["expiry_evidence"]
        with self.assertRaises(w.Blocked):
            self.run_gate(**self.legacy(expiry_evidence=proof))



    def test_only_inspected_release_reaches_creation(self):
        scope = "f" * 64
        account = "switchback-codex-account-" + scope
        volume = dict(Name=account, Driver="local", Options=None, Labels={"com.switchback.codex-account": scope})
        rev = "b" * 40
        images = dict(backend_image=image(11), web_image=image(12), worker_image=image(13), postgres_image=image(14))
        params = dict(schema="000002", count=2, digest="c" * 64)
        commands = []

        def docker(*args):
            commands.append(args)
            if args[0] == "info":
                return "selected linux overlay2"
            if args[:2] == ("image", "inspect"):
                label = rev if args[-1] != images["postgres_image"] else ""
                return f"{args[-1]} linux arm64 {label}".strip()
            if args[:2] == ("volume", "inspect"):
                self.assertEqual(args[-1], account)
                return json.dumps([volume])
            if args[:3] == ("ps", "--no-trunc", "-aq"):
                return "" if "--filter" in args else "\n".join(row["Id"] for row in self.rows)
            self.assertEqual(args[:4], ("inspect", "--type", "container", "--format"))
            self.assertNotIn(".Env", args[4])
            return "\n".join(json.dumps([r["Id"], r["Name"], r["State"], r["HostConfig"]["RestartPolicy"],
                                         r["Mounts"], r["Image"], r["Labels"]]) for r in self.rows)

        options = dict(self.options, docker=docker, engine="selected", account=account,
                       volume_digest=digest(volume), revision=rev, architecture="arm64", target=params,
                       launcher=dict(schema="000001", images={}),
                       releases=[dict(images=images, revision=rev, migrations=params)])
        del options["observe"]
        with self.assertRaisesRegex(w.Blocked, "wrong_engine"):
            w.prepare(**dict(options, engine="other"))
        self.assertEqual(len(commands), 1)
        initial = w.prepare(**options)
        self.assertEqual(initial["selection"]["release"]["images"], images)
        own = self.stack("fresh")
        options["own"] = {k: v["id"] for k, v in own.items()}
        with self.assertRaisesRegex(w.Blocked, "missing_start_plan"):
            w.prepare(**options)
        with self.assertRaisesRegex(w.Blocked, "wrong_service_image"):
            w.prepare(previous=initial, **options)
        for row, key in zip(self.rows[-3:], ("postgres_image", "backend_image", "web_image")):
            row["Image"] = images[key]
        self.assertEqual(w.prepare(previous=initial, **options)["checked_databases"], 2)
        self.rows[4]["State"]["Pid"] += 99
        with self.assertRaisesRegex(w.Blocked, "retained_service_changed"):
            w.prepare(previous=initial, **options)
        self.assertEqual({cmd[0] for cmd in commands}, {"info", "image", "volume", "ps", "inspect"})

    def test_reject_empty_second_inventory(self):
        with self.assertRaises(w.Blocked):
            self.run_gate(observe=Mock(side_effect=[self.sample, dict(self.sample, containers=[])]))


if __name__ == "__main__":
    unittest.main()
