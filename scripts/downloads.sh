#!/bin/sh
# Builds the commands that a server gives to its people, see DOWNLOADS in the README. The
# web app must be in place first, which "make build" does.
# Usage: scripts/downloads.sh VERSION [SOURCE] [OUT]
set -eu

root="$(cd "$(dirname "$0")/.." && pwd)"
version="$1"
source="${2:-$root/apps/api}"
out="${3:-$root/bin/downloads}"
[ -f "$source/static/dist/index.html" ] || { echo "Run make build first: the web app is missing" >&2; exit 1; }
mkdir -p "$out"

for target in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64; do
  file="$out/tracebench_${target%/*}_${target#*/}"
  CGO_ENABLED=0 GOOS="${target%/*}" GOARCH="${target#*/}" go build -C "$source" -trimpath \
    -ldflags "-s -w -X main.version=$version" -o "$file" .
  gzip -9 -f "$file"
done
