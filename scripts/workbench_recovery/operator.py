"""Host adapter for the reviewed, explicitly addressed Docker command on a dedicated Engine."""
import json

from .common import digest, full_id, image_id, require
from .inventory import MANAGED, admit
from .release import select_release


# Optional scalar expression for a read-only SELECT in the pinned, single-session
# database. Collect it in the same statement as the lifecycle and pending rows.
EXPIRY_EVIDENCE_SQL = """(
 SELECT json_agg(json_build_object(
   'kind', c.command_type, 'state', c.status, 'expected', c.expected_revision,
   'attempts', c.attempt_count, 'token', c.fencing_token,
   'session', encode(sha256(convert_to(c.target_id, 'UTF8')), 'hex'),
   'bound', c.target_type = 'WorkerSession' AND c.tenant_id = s.tenant_id
     AND s.status = 'lost' AND s.session_revision > c.expected_revision
     AND c.created_at = s.created_at AND c.due_at = CASE c.command_type
       WHEN 'worker_session_idle_expiry' THEN s.idle_expires_at ELSE s.absolute_expires_at END,
   'clear', c.lease_owner IS NULL AND c.lease_expires_at IS NULL AND c.last_error_code IS NULL,
   'ordered', c.created_at < c.due_at AND CASE c.status
       WHEN 'applied' THEN c.due_at <= c.updated_at AND c.updated_at <= CURRENT_TIMESTAMP
       WHEN 'pending' THEN c.created_at = c.updated_at AND CURRENT_TIMESTAMP < c.due_at
       ELSE false END,
   'witness', encode(sha256(convert_to(json_build_array(
     c.scheduled_command_id, c.command_type, c.target_id, c.created_at, c.due_at, c.updated_at
   )::text, 'UTF8')), 'hex')
 ) ORDER BY c.command_type, c.scheduled_command_id)
 FROM scheduled_commands c LEFT JOIN worker_sessions s ON s.worker_session_id = c.target_id
 WHERE c.command_type IN ('worker_session_absolute_expiry', 'worker_session_idle_expiry')
)"""


def containers(docker, ids):
    # Never inspect environment variables, account contents or command lines.
    if not ids:
        return []
    fields = ("Id", "Name", "State", "HostConfig.RestartPolicy", "Mounts", "Image", "Config.Labels")
    template = "[" + ",".join("{{json ." + field + "}}" for field in fields) + "]"
    data = docker("inspect", "--type", "container", "--format", template, *sorted(ids))
    items = []
    for line in data.splitlines():
        cid, name, state, restart, mounts, image, labels = json.loads(line)
        items.append(dict(Id=cid, Name=name, State=state, HostConfig={"RestartPolicy": restart},
                          Mounts=mounts, Image=image, Labels=labels or {}))
    require(len(items) == len(ids) and {item["Id"] for item in items} == ids, "changed_inventory")
    return items


def prepare(*, docker, engine, account, volume_digest, before, exits, retained, own, pins,
            read_counts, read_record, revision, architecture, target, launcher, releases, previous=None):
    """Call under the Engine lock after normal admission. Return the effective launch plan.

    docker(*argv) is bound to one explicit endpoint. It returns stripped stdout and must
    fail on any nonzero exit. SQL callbacks take a verified database container ID.
    """
    require(isinstance(account, str) and account.startswith("switchback-codex-account-")
            and full_id(account[len("switchback-codex-account-"):]), "invalid_volume")
    require(not own or previous is not None, "missing_start_plan")

    def identity():
        require(docker("info", "-f", "{{.ID}} {{.OSType}} {{.Driver}}") == f"{engine} linux overlay2",
                "wrong_engine")

    def ids(*args):
        rows = docker("ps", "--no-trunc", "-aq", *args).splitlines()
        require(all(full_id(i) for i in rows) and len(rows) == len(set(rows)), "invalid_inventory")
        return set(rows)

    def observe():
        identity()
        volume, = json.loads(docker("volume", "inspect", account))
        require(volume["Name"] == account and volume["Driver"] == "local" and not volume["Options"]
                and volume["Labels"]["com.switchback.codex-account"] == account.split("-")[-1],
                "wrong_account_volume")
        holders = ids("--filter", "label=" + MANAGED + "=native-account-holder")
        mounted = ids("--filter", "volume=" + account)
        return dict(engine=engine, volume_metadata=digest(volume), holders=len(holders), mounts=len(mounted),
                    containers=containers(docker, ids()))

    def image(ref):
        require(image_id(ref), "image_digest")
        fmt = '{{.Id}} {{.Os}} {{.Architecture}} {{with index .Config "Labels"}}' \
              '{{index . "org.opencontainers.image.revision"}}{{end}}'
        ident, system, arch, *labels = docker("image", "inspect", "-f", fmt, ref).split()
        return dict(id=ident, os=system, arch=arch, revision=labels[0] if len(labels) == 1 else "")

    identity()
    plan = select_release(revision=revision, architecture=architecture, target=target,
                          launcher=launcher, releases=releases, inspect_image=image)
    current = admit(engine=engine, account=account, volume_digest=volume_digest, before=before,
                    exits=exits, retained=retained, own=own, pins=pins, observe=observe,
                    read_counts=read_counts, read_record=read_record)
    current["selection"] = plan
    for name in own:
        role = name.rsplit("-", 1)[-1]
        key = "postgres_image" if role == "db" else role + "_image"
        require(current["preserve"][name][3] == plan["release"]["images"][key], "wrong_service_image")
    if previous is not None:
        for key in ("engine", "volume_metadata", "selection", "retired_services", "historical_exited", "ledger"):
            require(current[key] == previous[key], "startup_evidence_changed")
        other = {k: v for k, v in current["preserve"].items() if k not in own}
        require(other == previous["preserve"], "retained_service_changed")
    identity()
    return current
