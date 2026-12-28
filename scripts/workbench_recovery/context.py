"""Recover only an operator-owned Docker CLI context after a single Colima start."""
import os
from pathlib import Path
import re
import subprocess
import time

from .common import Blocked, require


class Initializing(Exception):
    """Only a transient lack of guest readiness. Wrong identity must never be retried."""


def await_engine(probe, *, timeout=90, interval=2):
    """probe must bound its own I/O and verify guest ownership, mounts and socket identity."""
    require(0 < timeout <= 900 and 0 < interval <= timeout, "invalid_deadline")
    deadline = time.monotonic() + timeout
    while True:
        try:
            value = probe()
        except Initializing:
            remaining = deadline - time.monotonic()
            require(remaining > 0, "guest_timeout")
            time.sleep(min(interval, remaining))
            continue
        require(time.monotonic() <= deadline, "guest_timeout")
        require(isinstance(value, str) and value, "guest_identity")
        return value


def _docker(config, *args):
    env = {k: v for k, v in os.environ.items() if not k.startswith("DOCKER_")}
    result = subprocess.run(["docker", "--config", str(config), *args], stdin=subprocess.DEVNULL,
                            capture_output=True, env=env, timeout=20)
    require(result.returncode == 0, "context_command")
    return result.stdout.decode().strip()


def private_context(*, profile, config, socket, expected, guest, forbidden, repair=False):
    """Use only a private per-run config. Never activate a context or fall back to a default endpoint."""
    root, path = Path(config), Path(socket)
    require(isinstance(profile, str) and re.fullmatch("[a-z0-9][a-z0-9-]{0,62}", profile)
            and profile != "default" and path.parts[-2:] == (profile, "docker.sock")
            and not any(c in str(path) for c in (",", "?", "#", "\n", "\r", "%")), "profile_scope")
    require(type(repair) is bool and isinstance(expected, str) and expected
            and expected not in forbidden, "forbidden_engine")
    name, endpoint = "colima-" + profile, "unix://" + str(path)

    def verify_owner():
        require(root.resolve(strict=True) == root and root.is_dir() and root.stat().st_uid == os.getuid()
                and root != Path(os.environ.get("DOCKER_CONFIG") or Path.home() / ".docker").resolve()
                and root.stat().st_mode & 0o777 == 0o700 and root != (Path.home() / ".docker").resolve()
                and all(p.name == "contexts" and p.is_dir() for p in root.iterdir())
                and not any(p.is_symlink() for p in root.rglob("*")), "private_config")
        require(path.resolve(strict=True) == path and path.is_socket() and path.stat().st_uid == os.getuid(),
                "socket_owner")
        require(guest() == expected, "guest_changed")
        require(_docker(root, "--host", endpoint, "info", "-f", "{{.ID}}") == expected, "socket_identity")

    def inspect():
        verify_owner()
        names = _docker(root, "context", "ls", "--format", "{{.Name}}").splitlines()
        require(sorted(names) in (["default"], sorted(["default", name])), "foreign_context")
        if name not in names:
            return False
        host = _docker(root, "context", "inspect", name, "--format", "{{.Endpoints.docker.Host}}")
        require(host == endpoint, "wrong_context_endpoint")
        require(_docker(root, "--context", name, "info", "-f", "{{.ID}}") == expected, "wrong_context_engine")
        return True

    if inspect():
        return "use_verified_context"
    require(repair, "missing_context")
    # Recheck immediately before the only write. A concurrent change gets no overwrite.
    require(not inspect(), "changed_before_repair")
    try:
        _docker(root, "context", "create", name, "--docker", "host=" + endpoint)
    except (Blocked, subprocess.TimeoutExpired):
        # A completed write may have lost the client response. Reconcile, never repeat it.
        require(inspect(), "unconfirmed_context")
        return "recovered_context_response"
    require(inspect(), "context_readback")
    return "create_private_context"
