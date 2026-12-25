#!/bin/sh
set -eu

kimi_code_key_file=${SWITCHBACK_ASSISTANT_KIMI_CODE_API_KEY_FILE:?Assistant Kimi Code key file is required}
deepseek_key_file=${SWITCHBACK_ASSISTANT_DEEPSEEK_API_KEY_FILE:?Assistant DeepSeek key file is required}
read_key() {
  # Check bytes before shell substitution can strip trailing newlines or NULs.
  python3 -I -B - "$1" "$2" <<'PY'
import os
import stat
import sys

path, name = sys.argv[1:]
try:
    info = os.lstat(path)
    if not stat.S_ISREG(info.st_mode) or info.st_mode & 0o077 or not info.st_mode & stat.S_IRUSR:
        raise ValueError
    with open(path, "rb") as stream:
        data = stream.read(4097)
    key = data.removesuffix(b"\n")
    if len(data) > 4096 or not key or any(c.isspace() or not c.isprintable() for c in key.decode()):
        raise ValueError
except (OSError, ValueError):
    sys.exit(f"Assistant {name} requires a readable private single-line key file without whitespace "
             f"(UID {os.geteuid()}, 1-4096 bytes). See docs/guides/local-stack.md.")
sys.stdout.buffer.write(key)
PY
}
SWITCHBACK_ASSISTANT_KIMI_CODE_API_KEY=$(read_key "$kimi_code_key_file" Kimi)
SWITCHBACK_ASSISTANT_DEEPSEEK_API_KEY=$(read_key "$deepseek_key_file" DeepSeek)
if [ "${1:-}" = --check-keys ]; then
  exit 0
fi
export SWITCHBACK_ASSISTANT_KIMI_CODE_API_KEY SWITCHBACK_ASSISTANT_DEEPSEEK_API_KEY

exec litellm --config /opt/switchback/assistant-litellm/config.yaml --host 0.0.0.0 --port 4000
