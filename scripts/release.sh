#!/usr/bin/env bash
# Builds the archives of a release into bin/release. The web app must be built and
# copied first, which "make build" does. Usage: scripts/release.sh v1.2.3
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."
version="$1"
out="$PWD/bin/release"
[ -f apps/api/static/dist/index.html ] || { echo "Run make build first: the web app is missing" >&2; exit 1; }
rm -rf "$out"
mkdir -p "$out"

for target in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64 windows/arm64; do
  os="${target%/*}" arch="${target#*/}"
  name="tracebench_${version#v}_${os}_${arch}"
  binary=tracebench
  [ "$os" = windows ] && binary=tracebench.exe
  mkdir "$out/$name"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -C apps/api -trimpath \
    -ldflags "-s -w -X main.version=$version" -o "$out/$name/$binary" .
  cp README.md CHANGELOG.md "$out/$name/"
  [ -f LICENSE ] && cp LICENSE "$out/$name/"
  if [ "$os" = windows ]; then
    (cd "$out" && zip -qr "$name.zip" "$name")
  else
    tar -C "$out" -czf "$out/$name.tar.gz" "$name"
  fi
  rm -r "${out:?}/$name"
done

cd "$out"
if command -v sha256sum >/dev/null; then sha256sum -- * >checksums.txt; else shasum -a 256 -- * >checksums.txt; fi
cat checksums.txt
