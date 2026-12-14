#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
mkdir -p "$ROOT/dist"
cd "$ROOT/daemon"
go test ./...
GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$ROOT/dist/mesh-daemon-linux-amd64" ./cmd/mesh-daemon
