#!/bin/sh
set -eu

root="$(cd "$(dirname "$0")/.." && pwd)"
version="$1"
source="${2:-$root/apps/api}"
out="${3:-$root/bin/downloads}"
prebuilt="${4:-}"
prebuilt_target="${5:-}"
[ -f "$source/static/dist/index.html" ] || { echo "Run make build first: the web app is missing" >&2; exit 1; }
mkdir -p "$out"

pids=""
for target in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64; do
  (
    file="$out/tracebench_${target%/*}_${target#*/}"
    if [ -n "$prebuilt" ] && [ "$target" = "$prebuilt_target" ] && [ -f "$prebuilt" ]; then
      cp "$prebuilt" "$file"
    else
      CGO_ENABLED=0 GOOS="${target%/*}" GOARCH="${target#*/}" go build -C "$source" -trimpath \
        -ldflags "-s -w -X main.version=$version" -o "$file" .
    fi
    gzip -6 -f "$file"
  ) &
  pids="$pids $!"
done

for pid in $pids; do
  wait "$pid"
done
