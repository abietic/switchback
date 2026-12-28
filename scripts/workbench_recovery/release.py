"""Resolve in memory. No edits to a launcher, image tags or database."""
from copy import deepcopy
import hashlib
from pathlib import Path
import re

from .common import count, digest, full_id, image_id, require

ROLES = ("backend_image", "web_image", "worker_image", "postgres_image")


def migration_set(directory):
    root = Path(directory)
    require(root.is_dir() and not root.is_symlink(), "migration_directory")
    entries = []
    for index, path in enumerate(sorted(root.glob("*.sql")), 1):
        match = re.fullmatch(r"([0-9]{6})_[a-zA-Z0-9_]+\.sql", path.name)
        require(match and int(match[1]) == index and not path.is_symlink() and path.is_file(),
                "migration_order")
        data = path.read_bytes()
        lines = data.splitlines()
        require(lines.count(b"-- migrate:up") == lines.count(b"-- migrate:down") == 1
                and lines.index(b"-- migrate:up") < lines.index(b"-- migrate:down"), "migration_markers")
        entries.append([path.name, hashlib.sha256(data).hexdigest()])
    require(entries, "missing_migrations")
    return dict(schema=entries[-1][0][:6], count=len(entries), digest=digest(entries))


def validate_set(target):
    require(isinstance(target, dict) and count(target.get("count")) and 0 < target["count"] < 1000000
            and target.get("schema") == f"{target['count']:06d}" and full_id(target.get("digest")),
            "invalid_migration_set")


def select_release(*, revision, architecture, target, launcher, releases, inspect_image):
    """Use reviewed candidates only. A local launcher hint never supplies an image for inspection."""
    validate_set(target)
    require(isinstance(revision, str) and re.fullmatch("[a-f0-9]{40}", revision), "revision")
    require(architecture in ("arm64", "amd64"), "architecture")
    require(isinstance(launcher, dict) and set(launcher) == {"schema", "images"}, "launcher_metadata")
    require(isinstance(releases, list) and all(isinstance(r, dict) for r in releases), "releases")
    matches, rejected = [], []
    for candidate in releases:
        if candidate.get("migrations") != target:
            rejected.append("wrong_migration_set")
        elif candidate.get("revision") != revision:
            rejected.append("wrong_revision")
        else:
            matches.append(candidate)
    require(len(matches) == 1, "no_unique_release")
    release = deepcopy(matches[0])
    validate_set(release["migrations"])
    images = release.get("images")
    require(isinstance(images, dict) and set(images) == set(ROLES)
            and all(image_id(v) for v in images.values()) and len(set(images.values())) == len(ROLES),
            "image_roles")
    for role, ref in images.items():
        info = inspect_image(ref)
        require(isinstance(info, dict) and info.get("id") == ref and info.get("os") == "linux"
                and info.get("arch") == architecture, role + "_identity")
        # The upstream database is pinned independently of the application Git revision.
        if role != "postgres_image":
            require(info.get("revision") == revision, role + "_revision")
    actions = []
    if launcher["schema"] != target["schema"]:
        actions.append("replace_stale_schema_declaration")
    if launcher["images"] != images:
        actions.append("select_complete_pinned_image_set")
    return dict(release=release, actions=actions, rejected=rejected)


def verify_new_stack(*, target, staged, versions, ready, owned, tasks):
    validate_set(target)
    validate_set(staged)
    require(staged == target, "staged_migrations")
    require(versions == [f"{i:06d}" for i in range(1, target["count"] + 1)], "database_ledger")
    require(owned is True and ready is True, "stack_not_ready")
    require(count(tasks) and tasks == 0, "not_a_fresh_workbench")


def resolve_creation(*, key, workspace_revision, receipts, tasks):
    """Resolve an uncertain response from the original locked stack, never by resending."""
    require(count(tasks) and tasks == 1 and isinstance(receipts, list) and len(receipts) == 1,
            "ambiguous_creation")
    row = receipts[0]
    require(isinstance(row, dict) and isinstance(key, str) and key and isinstance(workspace_revision, str)
            and workspace_revision and row.get("operation") == "create_task"
            and row.get("resource_type") == "Task" and type(row.get("response_status")) is int
            and row["response_status"] == 202 and row.get("idempotency_key") == key
            and row.get("workspace_revision_id") == workspace_revision
            and row.get("acceptance_mode") == "manual", "different_creation")
    task = row.get("resource_id")
    require(isinstance(task, str) and re.fullmatch("task-[a-z0-9]+", task), "invalid_task")
    return dict(task=task, view="/api/v1/views/task_summary/" + task)
