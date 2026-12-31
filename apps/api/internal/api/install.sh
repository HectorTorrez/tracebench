#!/bin/sh
set -eu

fail() {
  echo "tracebench: $*" >&2
  exit 1
}

main() {
  server="${1:-}"
  server="${server%/}"
  case "$server" in
    https://* | http://localhost | http://localhost:* | http://127.0.0.1 | http://127.0.0.1:*) ;;
    *) fail "say which server, with https://. Copy the whole command from Account" ;;
  esac

  case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    *) fail "this installer is for macOS and Linux. On Windows, run it inside WSL" ;;
  esac
  case "$(uname -m)" in
    arm64 | aarch64) arch=arm64 ;;
    x86_64 | amd64) arch=amd64 ;;
    *) fail "there is no version for $(uname -m)" ;;
  esac
  if [ "$os" = darwin ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || true)" = 1 ]; then
    arch=arm64
  fi

  dir="${TRACEBENCH_BIN:-$HOME/.local/bin}"
  mkdir -p "$dir"
  tmp="$(mktemp -d "$dir/.tracebench.XXXXXX")"
  trap 'rm -rf "$tmp"' EXIT
  trap 'exit 130' INT TERM

  url="$server/download/tracebench_${os}_$arch.gz"
  echo "Downloading $url"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$url" -o "$tmp/tracebench.gz" || fail "the download failed"
  elif command -v wget >/dev/null 2>&1; then
    wget -q "$url" -O "$tmp/tracebench.gz" || fail "the download failed"
  else
    fail "it needs curl or wget"
  fi
  gunzip "$tmp/tracebench.gz" || fail "the download is damaged: try again"
  chmod 755 "$tmp/tracebench"
  "$tmp/tracebench" version >/dev/null || fail "the command doesn't run on this computer"
  mv -f "$tmp/tracebench" "$dir/tracebench"
  rm -rf "$tmp"
  trap - EXIT INT TERM
  echo "Installed $dir/tracebench"

  if [ "$(command -v tracebench || true)" != "$dir/tracebench" ]; then
    echo "To write just \"tracebench\" the next time, add this line to your shell's profile, such as ~/.zshrc or ~/.bashrc:"
    echo "  export PATH=\"$dir:\$PATH\""
  fi
  echo

  if (exec </dev/tty) 2>/dev/null; then
    exec "$dir/tracebench" connect "$server" </dev/tty
  fi
  echo "Now connect this computer: $dir/tracebench connect $server"
}

main "$@"
