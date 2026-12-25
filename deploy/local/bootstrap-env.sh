#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
env_file="$root/deploy/local/.env"
data_root="$root/.switchback/local"
provider_root="$data_root/provider"
command -v openssl >/dev/null 2>&1 || { printf '%s\n' "openssl is required" >&2; exit 1; }
umask 077
case "$root" in
  *'
'*|*"$(printf '\r')"*) printf '%s\n' 'Checkout path must be a single line' >&2; exit 1 ;;
esac
mkdir -p "$data_root" "$provider_root"
hex() { openssl rand -hex "$1"; }

# Compose expands dollars and treats a space before # as a comment.
setting() {
  case "$2" in
    *'$'*|*'#'*)
      escaped=$(printf '%s\n' "$2" | sed 's/\\/\\\\/g; s/"/\\"/g; s/\$/$$/g')
      printf '%s="%s"\n' "$1" "$escaped" ;;
    *) printf '%s=%s\n' "$1" "$2" ;;
  esac
}

if [ ! -f "$env_file" ]; then
  {
    setting SWITCHBACK_HOST_DATA_ROOT "$data_root"
    printf 'SWITCHBACK_DOCKER_SOCKET=/var/run/docker.sock\n'
    printf 'SWITCHBACK_WORKER_IMAGE=unbuilt\n'
    printf 'SWITCHBACK_POSTGRES_PASSWORD=%s\n' "$(hex 24)"
    printf 'LANGFUSE_SALT=%s\n' "$(hex 16)"
    printf 'LANGFUSE_ENCRYPTION_KEY=%s\n' "$(hex 32)"
    printf 'LANGFUSE_NEXTAUTH_SECRET=%s\n' "$(hex 32)"
    printf 'LANGFUSE_CLICKHOUSE_PASSWORD=%s\n' "$(hex 24)"
    printf 'LANGFUSE_MINIO_PASSWORD=%s\n' "$(hex 24)"
    printf 'LANGFUSE_REDIS_PASSWORD=%s\n' "$(hex 24)"
    printf 'LANGFUSE_INIT_PROJECT_PUBLIC_KEY=pk-lf-%s\n' "$(hex 16)"
    printf 'LANGFUSE_INIT_PROJECT_SECRET_KEY=sk-lf-%s\n' "$(hex 24)"
    printf 'LANGFUSE_INIT_USER_PASSWORD=%s\n' "$(hex 24)"
  } > "$env_file"
fi

append_setting() {
  # An operator-edited .env may not end in a newline.
  if [ -n "$(tail -c 1 "$env_file")" ]; then
    printf '\n' >> "$env_file"
  fi
  setting "$1" "$2" >> "$env_file"
}

has_setting() {
  # Detect Compose assignments without sourcing the operator's file.
  grep -Eq "^[[:space:]]*(export[[:space:]]+)?$1[[:space:]]*[:=]" "$env_file"
}

ensure_value() {
  if ! has_setting "$1"; then
    append_setting "$1" "$2"
  fi
}

configure_key() {
  phase=$1
  name=$2
  fallback=$3
  if has_setting "$name"; then
    return 0
  fi

  if [ -e "$fallback" ] || [ -L "$fallback" ]; then
    if [ -L "$fallback" ] || [ ! -f "$fallback" ] || [ -s "$fallback" ]; then
      printf 'Review %s before use. Set %s explicitly in deploy/local/.env.\n' "$fallback" "$name" >&2
      return 1
    fi
  elif [ "$phase" = write ]; then
    # Do not truncate a file created between the existence check and open.
    (set -C; : > "$fallback")
  fi

  if [ "$phase" = write ]; then
    append_setting "$name" "$fallback"
  fi
}

configure_keys() {
  configure_key "$1" SWITCHBACK_KIMI_KEY_FILE "$provider_root/kimi.key"
  configure_key "$1" SWITCHBACK_DEEPSEEK_KEY_FILE "$provider_root/deepseek.key"
}

# Validate both choices before appending settings, then check again at use.
configure_keys check
ensure_value SWITCHBACK_ASSISTANT_LITELLM_PROXY_KEY "sk-switchback-assistant-$(hex 24)"
ensure_value SWITCHBACK_GRAFANA_PASSWORD "$(hex 24)"
configure_keys write
printf '%s\n' "Local environment is ready: $env_file"
