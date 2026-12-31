#!/bin/sh
# Rebuild and (re)start dstask-web, stopping any instance this script started.
# Usage: ./run.sh [--stop]   (DSTASK_REPO, HOST, PORT env vars override defaults)
set -eu

# Go may not be on PATH (e.g. Homebrew Cellar install); see AGENT.md.
if ! command -v go >/dev/null 2>&1 && [ -x /opt/homebrew/Cellar/go/1.27.5/bin/go ]; then
  export PATH="/opt/homebrew/Cellar/go/1.27.5/bin:$PATH"
fi

CDPATH='' cd -- "$(dirname -- "$0")"
mkdir -p bin
PID_FILE=bin/dstask-web.pid
LOG_FILE=bin/dstask-web.log
REPO=${DSTASK_REPO:-$HOME/.dstask}
HOST=${HOST:-localhost}
PORT=${PORT:-8081}

stop_existing() {
  [ -f "$PID_FILE" ] || return 0
  pid=$(cat "$PID_FILE" 2>/dev/null || true)
  case $pid in ''|*[!0-9]*) ;; *) kill "$pid" 2>/dev/null || true ;;
  esac
  i=0
  while [ -n "${pid:-}" ] && kill -0 "$pid" 2>/dev/null && [ "$i" -lt 50 ]; do
    sleep 0.1; i=$((i + 1))
  done
  rm -f "$PID_FILE"
}

if [ "${1:-}" = "--stop" ]; then
  stop_existing
  echo "dstask-web stopped"
  exit 0
fi

stop_existing

echo "Building..."
go build -o bin/dstask-web .

echo "Starting on http://$HOST:$PORT (repo $REPO)..."
nohup bin/dstask-web -repo "$REPO" -host "$HOST" -port "$PORT" >>"$LOG_FILE" 2>&1 &
echo $! > "$PID_FILE"

sleep 0.2
if ! kill -0 "$(cat "$PID_FILE")" 2>/dev/null; then
  echo "Failed to start; see $LOG_FILE" >&2
  exit 1
fi
echo "Running (pid $(cat "$PID_FILE"), log $LOG_FILE)"
