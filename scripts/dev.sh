#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
if [ -f "$ROOT_DIR/.env" ]; then
  set -a
  # shellcheck source=/dev/null
  . "$ROOT_DIR/.env"
  set +a
fi
export DB_PATH="${DB_PATH:-$ROOT_DIR/${GITHUB_CLIENT_ID:+accounts-}tracebench.db}"
export ADDR="${ADDR:-127.0.0.1:4680}"

if (exec 3<>"/dev/tcp/127.0.0.1/${ADDR##*:}") 2>/dev/null; then
  echo "Port ${ADDR##*:} is already in use, maybe by another TraceBench. Stop it, or use another one: ADDR=127.0.0.1:4690 $0" >&2
  exit 1
fi

pids=()

kill_tree() {
  local pid="$1"
  local child
  for child in $(pgrep -P "$pid" 2>/dev/null || true); do
    kill_tree "$child"
  done
  kill -TERM "$pid" 2>/dev/null || true
}

cleanup() {
  trap - INT TERM EXIT
  for pid in "${pids[@]:-}"; do
    kill_tree "$pid"
  done
  wait 2>/dev/null || true
}

trap cleanup EXIT
trap 'exit 130' INT TERM

prefix_stream() {
  local label="$1"
  while IFS= read -r line; do
    printf '[%s] %s\n' "$label" "$line"
  done
}

(
  cd "$ROOT_DIR/apps/api"
  exec go run .
) > >(prefix_stream "api") 2>&1 &
api=$!
pids+=("$api")

(
  cd "$ROOT_DIR/apps/web"
  exec pnpm dev
) > >(prefix_stream "web") 2>&1 &
web=$!
pids+=("$web")

while true; do
  for name in api web; do
    if ! kill -0 "${!name}" 2>/dev/null; then
      sleep 0.2
      echo "The $name process stopped, so the other one is stopping too." >&2
      exit 1
    fi
  done
  sleep 1
done
