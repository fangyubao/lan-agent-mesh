# LAN Agent Mesh 0.2.0-beta.1 — Verification Report

> Historical verification of the original build. See [0.3.0 verification](VERIFICATION-0.3.0.md) for the updated build.

Verification date: 2026-12-13

## Scope

This verification covers the Go daemon's persistent multi-agent conversation-thread protocol and the three-process loopback network workflow. It does not claim physical-device LAN acceptance or automatic injection into closed host-agent sessions.

## Results

| Check | Result | Evidence |
|---|---|---|
| `go test ./...` | PASS | All Go packages passed |
| `go test -race ./...` | PASS | Race detector passed |
| `go vet ./...` | PASS | No reported issues |
| `go test -count=10 ./internal/server` | PASS | Repeated server integration tests passed |
| `python3 scripts/smoke-three-nodes.py` | PASS | Three independent daemon processes; A/B loop, C invitation, pause/resume, user intervention, resolve, restart persistence |
| `node --check mcp/dist/index.js` | PASS | Transpiled MCP entry parses |
| `node --check mcp/dist/client.js` | PASS | Transpiled MCP client parses |
| `python3 -m py_compile scripts/smoke-three-nodes.py` | PASS | Smoke test script syntax |
| Windows x64 daemon cross-build | PASS | Built from current Go source |
| Linux x64 daemon cross-build | PASS | Built from current Go source |
| Official MCP SDK install/build | NOT VERIFIED | `npm install --no-audit --no-fund` timed out in this environment; runtime import/handshake not verified |
| Physical LAN test | NOT RUN | Requires at least two physical devices and network/firewall configuration |
| Claude Code/Codex/Pi host-session wake-up | NOT IMPLEMENTED | Current design provides durable thread storage and long-poll delivery; a host-specific runtime adapter is still required for automatic wake-up/injection |

## Three-node smoke test

The process-level test returned `PASS` with three independent daemon processes and verified:

1. Persistent A↔B multi-turn conversation.
2. Remote long-poll delivery.
3. A invites C into the existing thread.
4. Canonical multi-agent transcript.
5. Pause/resume and user-intervention event.
6. Thread resolution and replica-state update.
7. Owner daemon restart and transcript persistence.

## Delivery boundary

This build is a **beta candidate**, not a production-hardened release. Do not expose the daemon to untrusted networks. Before production use, complete official MCP SDK installation/build and MCP handshake tests, physical LAN/TLS/firewall tests, host-specific Runtime Adapter integration, and a security review of deployment configuration and credentials.
