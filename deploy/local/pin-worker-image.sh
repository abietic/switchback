#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname "$0")/../.." && pwd)
env_file="$root/deploy/local/.env"
image_id=$(docker image inspect switchback-worker:local --format '{{.Id}}')
if [ "${#image_id}" -ne 71 ] || ! printf '%s\n' "$image_id" | grep -Eq '^sha256:[0-9a-f]{64}$'; then
  printf '%s\n' "Worker build returned an invalid immutable image ID" >&2
  exit 1
fi
umask 077
temporary=$(mktemp "$env_file.XXXXXX")
trap 'rm -f "$temporary"' EXIT
awk -v image="$image_id" '
  /^[[:space:]]*(export[[:space:]]+)?SWITCHBACK_WORKER_IMAGE[[:space:]]*[:=]/ {
    print "SWITCHBACK_WORKER_IMAGE=" image; replaced=1; next
  }
  { print }
  END { if (!replaced) print "SWITCHBACK_WORKER_IMAGE=" image }
' "$env_file" > "$temporary"
mv "$temporary" "$env_file"
printf '%s\n' "Pinned local Worker image: $image_id"
