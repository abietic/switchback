#!/bin/sh
set -eu

kimi_code_key_file=${SWITCHBACK_ASSISTANT_KIMI_CODE_API_KEY_FILE:?Assistant Kimi Code key file is required}
deepseek_key_file=${SWITCHBACK_ASSISTANT_DEEPSEEK_API_KEY_FILE:?Assistant DeepSeek key file is required}
reject_key() {
  printf 'Assistant %s requires a readable, non-blank regular key file (no symlink)\n' "$1" >&2
  exit 1
}
test -f "$kimi_code_key_file" && test ! -L "$kimi_code_key_file" && test -r "$kimi_code_key_file" || reject_key Kimi
test -f "$deepseek_key_file" && test ! -L "$deepseek_key_file" && test -r "$deepseek_key_file" || reject_key DeepSeek
SWITCHBACK_ASSISTANT_KIMI_CODE_API_KEY=$(cat "$kimi_code_key_file")
SWITCHBACK_ASSISTANT_DEEPSEEK_API_KEY=$(cat "$deepseek_key_file")
case "$SWITCHBACK_ASSISTANT_KIMI_CODE_API_KEY" in *[![:space:]]*) ;; *) reject_key Kimi ;; esac
case "$SWITCHBACK_ASSISTANT_DEEPSEEK_API_KEY" in *[![:space:]]*) ;; *) reject_key DeepSeek ;; esac
export SWITCHBACK_ASSISTANT_KIMI_CODE_API_KEY SWITCHBACK_ASSISTANT_DEEPSEEK_API_KEY

exec litellm --config /opt/switchback/assistant-litellm/config.yaml --host 0.0.0.0 --port 4000
