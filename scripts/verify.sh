#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
(cd "$ROOT/daemon" && go test ./... && go test -race ./... && go vet ./...)
if [[ -d "$ROOT/mcp/node_modules" ]]; then
  (cd "$ROOT/mcp" && npm run build)
else
  echo "MCP SDK dependencies not installed; run: cd mcp && npm ci && npm run build" >&2
fi
