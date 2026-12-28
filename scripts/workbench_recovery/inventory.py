"""Evaluate complete, read-only Engine observations while the operator holds the Engine lock."""
import datetime as dt
import hashlib
import re

from .common import count, digest, full_id, image_id, require

OWNER = "com.switchback.first-report-acceptance"
MANAGED = "com.switchback.managed"
RUNTIME = "com.switchback.runtime-instance-id"
SERVICES = {"web", "backend", "db"}


def exit_time(stamp):
    # Docker can return nine fractional digits. Round down only for the time check.
    match = re.fullmatch(r"([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2})(?:\.([0-9]{1,9}))?Z",
                         stamp if isinstance(stamp, str) else "")
    require(match, "exit_time")
    return dt.datetime.fromisoformat(match[1] + "." + (match[2] or "").ljust(6, "0")[:6] + "+00:00")


def inactive(item, before):
    state = item["State"]
    require(state.get("Status") == "exited" and count(state.get("Pid")) and state["Pid"] == 0
            and all(state.get(k) is False for k in ("Running", "Restarting", "Paused", "Dead"))
            and item.get("HostConfig", {}).get("RestartPolicy", {}).get("Name") == "no", "not_passive")
    stamp = state.get("FinishedAt")
    require(exit_time(stamp) < before, "unverified_exit")
    return stamp


def check_mounts(item, account):
    mounts = item.get("Mounts")
    require(isinstance(mounts, list), "unknown_mounts")
    for mount in mounts:
        require(isinstance(mount, dict) and mount.get("Type") in ("volume", "bind", "tmpfs")
                and isinstance(mount.get("Source"), str) and isinstance(mount.get("Destination"), str),
                "unknown_mounts")
        for key in ("Source", "Name", "Destination"):
            value = mount.get(key, "")
            require(isinstance(value, str) and account not in value and "codex-account" not in value,
                    "account_mount")


def inventory(rows, *, before, account, exits, retained, own):
    """Only retained exact services, pinned Workers and complete inert service groups are admissible."""
    require(isinstance(rows, list) and isinstance(account, str) and account and before.tzinfo is not None,
            "inventory_inputs")
    require(not set(retained).intersection(own), "overlapping_services")
    live, stopped, history = {}, {}, {}
    ids, names = set(), set()
    for item in rows:
        cid, name, image = item["Id"], item["Name"], item["Image"]
        labels, state = item["Labels"], item["State"]
        require(full_id(cid) and image_id(image) and isinstance(name, str) and name.startswith("/")
                and isinstance(labels, dict) and isinstance(state, dict)
                and cid not in ids and name not in names, "container_identity")
        ids.add(cid)
        names.add(name)
        check_mounts(item, account)
        name = name[1:]
        managed = labels.get(MANAGED)
        require(managed != "native-account-holder", "holder_present")
        if managed == "worker-runtime" or RUNTIME in labels or name.startswith("switchback-runtime-"):
            require(re.fullmatch(r"switchback-runtime-[a-zA-Z0-9_-]+", name)
                    and managed in (None, "worker-runtime"), "runtime_owner")
            key = hashlib.sha256(cid.encode()).hexdigest()
            stamp = inactive(item, before)
            require(exits.get(key) == stamp, "unrecognized_exit")
            history[key] = stamp
            continue
        owner = labels.get(OWNER)
        require(MANAGED not in labels and isinstance(owner, str) and re.fullmatch("[a-z0-9_-]+", owner)
                and name.startswith(owner + "-"), "service_owner")
        role = name[len(owner) + 1:]
        if state.get("Status") == "exited":
            stamp = inactive(item, before)
            require(role in SERVICES | {"relay", "candidate"}, "unknown_stopped_service")
            stopped.setdefault(owner, {})[role] = digest(
                [cid, name, image, labels, stamp, sorted(digest(m) for m in item["Mounts"])])
            continue
        require(role in SERVICES and state.get("Status") == "running" and state.get("Running") is True
                and all(state.get(k) is False for k in ("Paused", "Restarting", "Dead"))
                and count(state.get("Pid")) and state["Pid"] > 0 and state.get("StartedAt"), "service_not_stable")
        live[name] = [cid, state["StartedAt"], state["Pid"], image]
    require(history == exits, "missing_history")
    require(set(live) == set(retained) | set(own), "foreign_or_missing_service")
    for name, pin in retained.items():
        require(pin == dict(id=live[name][0], image=live[name][3]), "retained_service_changed")
    require(all(live[name][0] == cid for name, cid in own.items()), "own_service_changed")
    groups = {name.rsplit("-", 1)[0] for name in live}
    require(not groups.intersection(stopped) and all(
        all(group + "-" + role in live for role in SERVICES) for group in groups), "partial_stack")
    if own:
        group = next(iter(own)).rsplit("-", 1)[0]
        require(set(own) == {group + "-" + role for role in SERVICES}, "partial_ownership")
    require(all(set(members) in (SERVICES, SERVICES | {"relay"}, SERVICES | {"candidate"})
                for members in stopped.values()), "partial_stopped_stack")
    retired = dict(groups=len(stopped), services=sum(map(len, stopped.values())), digest=digest(stopped))
    return live, retired, len(history)


def pinned_view(row, pin):
    """Explain one stale idle command without accepting a newly issued pin."""
    if "expiry_evidence" not in row:
        return row
    timers = row["expiry_evidence"]
    absolute, idle = "worker_session_absolute_expiry", "worker_session_idle_expiry"
    require(pin["kind"] == "lost_before_start" and row.get("timers") == [[absolute, "pending"]]
            and isinstance(timers, list) and len(timers) == 2, "unproven_expiry")
    sessions = row.get("sessions")
    require(isinstance(sessions, list) and len(sessions) == 1 and isinstance(sessions[0], list)
            and len(sessions[0]) == 2 and sessions[0][0] == "lost"
            and count(sessions[0][1]) and sessions[0][1] > 1, "expiry_session")
    for i, (kind, state) in enumerate(((absolute, "pending"), (idle, "applied"))):
        entry = timers[i]
        require(isinstance(entry, dict) and entry.get("kind") == kind and entry.get("state") == state
                and entry.get("session") == row["session_hash"] and full_id(entry.get("witness"))
                and all(entry.get(k) is True for k in ("bound", "clear", "ordered"))
                and all(count(entry.get(k)) and entry[k] == v for k, v in
                        (("expected", 1), ("attempts", i), ("token", i))), "expiry_evidence")
    require(timers[0]["witness"] != timers[1]["witness"], "expiry_identity")
    # The old receipt covered pending commands only. Reconstruct just that field
    # for the comparison, preserving the independently read evidence below.
    prior = dict(row, timers=[[absolute, "pending"], [idle, "pending"]])
    del prior["expiry_evidence"]
    return prior


def historical_record(row, pin, raw):
    """Audit-only exception for a pinned record in a separate deployment. Never change a counter."""
    row = pinned_view(row, pin)
    require(digest(row) == pin["receipt"] and full_id(row["session_hash"])
            and len(row["rowproof"]) == 1 and full_id(row["rowproof"][0]), "changed_old_reservation")
    require(all(count(row[k]) for k in ("quota", "reservations", "active_permits", "active_nonterminal"))
            and raw == (row["reservations"], row["quota"]) and raw[0] == 1
            and row["active_permits"] == row["active_nonterminal"] == 0, "ambiguous_ledger")
    require(isinstance(row["cleanup"], list) and len(row["cleanup"]) == 1, "cleanup_evidence")
    cleanup, = row["cleanup"]
    require(cleanup[0] == "terminated" and cleanup[1] is True and cleanup[2] == "confirmed"
            and len(cleanup) == 4 and (cleanup[3] is True or cleanup[3] is None), "unconfirmed_cleanup")
    require(len(row["tasks"]) == len(row["sessions"]) == 1, "ambiguous_ownership")
    task, = row["tasks"]
    session, = row["sessions"]
    runs, turns = row["runs"], row["turns"]
    require(count(task[1]) and count(session[1]) and runs and len(runs) == len(turns), "missing_history")
    if pin["kind"] == "closed":
        require(task[0] == "completed" and session[0] == "closed" and raw[1] == 0 and row["timers"] == []
                and all(s == "completed" and ended is True and started is True for s, ended, started in runs)
                and all(s == "completed" for s in turns), "unfinished_work")
    else:
        require(pin["kind"] == "lost_before_start" and task[0] == "waiting_user" and session[0] == "lost"
                and raw[1] == 1 and turns == ["failed"] and len(runs) == 1 and runs[0][0] == "failed"
                and runs[0][1] is True and runs[0][2] is False and row["timers"] == [
                    ["worker_session_absolute_expiry", "pending"], ["worker_session_idle_expiry", "pending"]],
                "unfinished_work")
    return pin["kind"]


def capacity(live, own, pins, read_counts, read_record):
    databases = {k: v for k, v in live.items() if k.endswith("-db")}
    require(set(pins) <= set(databases) - set(own), "unbound_database")
    retained, receipts = [], []
    engine = session = 0
    for name, (cid, _, _, image) in sorted(databases.items()):
        raw = read_counts(cid)
        require(isinstance(raw, tuple) and len(raw) == 2 and all(count(x) for x in raw), "capacity_unknown")
        engine += raw[0]
        session += raw[1]
        if name not in pins:
            require(raw == (0, 0), "capacity_busy")
            continue
        pin = pins[name]
        require(pin["id"] == cid and pin["image"] == image, "different_database")
        row = read_record(cid)
        retained.append(historical_record(row, pin, raw))
        if "expiry_evidence" in row:
            receipts.append(digest(row["expiry_evidence"]))
    ledger = dict(raw_engine=engine, raw_session=session, retained=sorted(retained), pinned=digest(pins),
                  conflicting_engine=0, conflicting_session=0)
    if receipts:
        ledger["timer_receipts"] = sorted(receipts)
    return ledger


def admit(*, engine, account, volume_digest, before, exits, retained, own, pins,
          observe, read_counts, read_record):
    """All callbacks run under the caller's lock. Observe must verify identity before listing resources."""
    def sample():
        data = observe()
        require(engine and data["engine"] == engine and full_id(volume_digest)
                and data["volume_metadata"] == volume_digest, "different_engine_or_volume")
        require(all(count(data[k]) and data[k] == 0 for k in ("holders", "mounts")), "account_busy")
        live, retired, old = inventory(data["containers"], account=account, before=before, exits=exits,
                                       retained=retained, own=own)
        ledger = capacity(live, own, pins, read_counts, read_record)
        return dict(engine=engine, preserve=live, retired_services=retired, historical_exited=old,
                    ledger=ledger, volume_metadata=volume_digest, checked_databases=len(live) // 3,
                    preexisting=len(live), workers=0, holders=0, mounts=0,
                    engine_reservations=ledger["conflicting_engine"], session_reservations=ledger["conflicting_session"])
    first = sample()
    require(sample() == first, "changed_during_probe")
    return first
