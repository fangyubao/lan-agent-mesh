# 0.2.0-beta.1 delivery verification

> Historical verification of the original build. See [0.3.0 verification](VERIFICATION-0.3.0.md) for the updated build.

## Automated checks executed in the build environment

| Check | Result | Notes |
|---|---|---|
| `go test ./...` | PASS | All daemon packages and integration tests |
| `go test -race ./...` | PASS | Race detector enabled across all packages |
| `go vet ./...` | PASS | No reported issues |
| `go test -count=10 ./internal/server` | PASS | Repeated network integration tests |
| `python3 scripts/smoke-three-nodes.py` | PASS | Three independent daemon OS processes on loopback; A↔B multi-turn, remote long-poll, C invitation, pause/resume/intervention, resolve and owner restart persistence |
| TypeScript strict static check | PASS (stubbed external types) | Validates source syntax and internal TypeScript structure; official SDK package installation was blocked by network timeout |
| MCP JavaScript transpilation and `node --check` | PASS | Prebuilt `mcp/dist` output parses correctly; external SDK runtime import not exercised |
| Official MCP SDK install/build | NOT VERIFIED | `npm install` could not complete because package registry access timed out in this environment |
| Windows x64 daemon build | PASS | Cross-compiled from the same source |
| Linux x64 daemon build | PASS | Cross-compiled from the same source |

## Conversation integration coverage

`TestPersistentMultiAgentConversationLoopAcrossNodes` runs three independent HTTP daemon instances with separate state directories and paired peer credentials. It verifies:

1. A creates a thread and invites B.
2. B receives the goal through its local daemon and replies.
3. A receives the reply and appends a follow-up to the same thread.
4. B receives the follow-up through remote long-poll and responds again.
5. A invites C into the existing thread; C sees the canonical history and contributes.
6. A pauses the thread; ordinary messages are rejected while a user-intervention event is accepted.
7. A resumes and resolves the thread with a summary.
8. A's daemon restarts; B and C still retrieve the canonical status/history.
9. A non-owner Agent cannot resolve the thread.

`TestThreadCannotBeSpoofedByUninvitedPeerAgent` verifies that a remote node cannot claim another node's Agent ID and that an uninvited local Agent cannot append to the thread.

`TestThreadMessageIdempotencyAndAckCursor` verifies retry idempotency and that ACKed messages are not redelivered. `TestThreadInviteSummaryAndFullHistoryModes` verifies late participants can join from a compact summary without loading old turns, or explicitly request the full transcript. The process-level script `scripts/smoke-three-nodes.py` repeats the key flow using three separately launched daemon processes and ephemeral loopback ports.

## Run checks locally

```bash
cd daemon
go test ./...
go test -race ./...
go vet ./...
cd ..
python3 scripts/smoke-three-nodes.py
```

Build the MCP adapter after installing its official dependencies:

```bash
cd mcp
npm ci   # if package-lock.json is present; otherwise npm install
npm run build
```

## Acceptance boundary

The tests above validate the daemon protocol and multi-node conversation persistence. They do not prove automatic wake-up of a closed Claude Code/Codex/Pi session. MCP itself cannot inject a new prompt into every host runtime. Each host needs a supported Runtime Adapter or must keep a participant execution loop active and call `mesh.chat.next` (long-poll). Physical-device LAN testing, TLS certificate deployment, firewall rules, and official MCP SDK runtime testing remain deployment acceptance tests.
