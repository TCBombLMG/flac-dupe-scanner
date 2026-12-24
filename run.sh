#!/usr/bin/env bash
# FLAC duplicate scanner — Linux runner.
#
# Builds the scanner with Go if needed, then runs it.
# Usage:
#   ./run.sh [--dir /path/to/music] [--remove] [--report duplicates.json]
#   ./run.sh /path/to/music            (shorthand for --dir)
set -euo pipefail

cd "$(dirname "$0")"
BIN="./flac-dedupe-scanner"

# Build if the binary is missing or stale.
needs_build=1
if [ -x "$BIN" ]; then
  needs_build=0
  for src in main.go duplicates.go go.mod; do
    if [ "$src" -newer "$BIN" ]; then
      needs_build=1
    fi
  done
fi

if [ "$needs_build" = "1" ]; then
  if ! command -v go >/dev/null 2>&1; then
    echo "error: go not found on PATH." >&2
    echo "Install Go (e.g. sudo apt install golang-go, or https://go.dev/dl/) then re-run." >&2
    exit 1
  fi
  echo "Building flac-dedupe-scanner..." >&2
  CGO_ENABLED=0 go build -trimpath -o "$BIN" .
fi

# Shorthand: ./run.sh /path/to/music  ->  --dir /path/to/music
if [ $# -eq 1 ] && [ -d "$1" ]; then
  exec "$BIN" --dir "$1"
fi

exec "$BIN" "$@"
