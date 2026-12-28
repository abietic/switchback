"""Host adapter for the reviewed, explicitly addressed Docker command on a dedicated Engine."""
import json

from .common import digest, full_id, image_id, require
from .inventory import MANAGED, admit
from .release import select_release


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
