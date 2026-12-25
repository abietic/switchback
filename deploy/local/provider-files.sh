#!/usr/bin/env bash
# Resolve the same two interpolation variables as the local Compose stack.
# Filter inside the pipe: the rest of the environment can contain secrets.
set -euo pipefail
CDPATH= cd -- "$(dirname "$0")/../.."

provider_file() {
  local name=$1 path
  case "$name" in
    SWITCHBACK_KIMI_KEY_FILE|SWITCHBACK_DEEPSEEK_KEY_FILE) ;;
    *) return 2 ;;
  esac
  if ! path=$(docker compose --env-file deploy/local/.env -f deploy/local/compose.yaml config --environment 2>/dev/null |
      awk -v name="$name" '
        index($0, name "=") == 1 { value = substr($0, length(name) + 2); count++ }
        END { if (count != 1 || value !~ /^\// || value ~ /\r/) exit 1; print value }
      '); then
    echo "Cannot resolve $name. Check the absolute path in deploy/local/.env, shell overrides and Compose --environment support." >&2
    return 1
  fi
  if [[ -L "$path" || ! -f "$path" || ! -s "$path" ]]; then
    echo "$name requires a non-empty regular file (no symlink). Check deploy/local/.env and shell overrides." >&2
    return 1
  fi
  printf '%s\n' "$path"
}

if [[ $# == 0 ]]; then
  provider_file SWITCHBACK_KIMI_KEY_FILE >/dev/null
  provider_file SWITCHBACK_DEEPSEEK_KEY_FILE >/dev/null
elif [[ $# == 2 && $1 == --source ]]; then
  provider_file "$2"
else
  exit 2
fi
