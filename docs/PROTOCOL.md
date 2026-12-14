# Conversation and transfer protocol (0.3.1)

For task and adapter contracts see [Gateway](GATEWAY.md).

## Paired HTTPS polling

Both daemons start a long poll for each configured HTTPS peer by default. Set `disable_pull` on a peer to disable both accepting and initiating polls for that pair on this node. A failed poll retries with exponential backoff from 1 to 15 seconds. A peer without this feature uses direct requests.

- `GET /v1/peer/poll` waits up to 20 seconds. It returns 204 when idle, or a JSON object with `id`, `method`, `path` and optional `body`. A new poll can run while the previous operation completes. The polling node allows up to 16 concurrent operations per peer.
- `POST /v1/peer/replies/{id}` returns the JSON `status` and `body` using the same peer credentials. Only the original peer can reply to the pending request. Expired and duplicate replies return 404. Keep response bodies under 32 MiB.
- A node with a current or recent inbound poll offers a JSON operation for up to 400 ms. If no poll accepts the operation, it can use direct HTTPS. Once handed off, an operation is never automatically repeated over the direct route. After losing a response, read canonical state before retrying. Use stable request IDs for tasks and message IDs for chat.
- The task database remains on the owner. Polls are transient. A disconnect can interrupt an operation. Workers continue polling their configured owners, and the existing task lease controls reassignment.
- Thread creation, invitation and control fan out to distinct nodes concurrently with a shared 1.5 second notification deadline. The owner returns the saved thread and per-node failures. Replicas can refresh on list and during periodic maintenance.

## Identity

- `node_id`: stable identity for a device-level daemon.
- `agent_id`: identity supplied by an Agent runtime; scoped to its node.
- `project_id`: optional project/workspace scope.
- `peer_id`: remote `node_id` selected from the paired-peer table.

## Authentication

- Local MCP-to-daemon requests use `Authorization: Bearer <local_api_token>`.
- Node-to-node requests use `Authorization: Bearer <pairwise_peer_token>` and `X-Mesh-Node-ID: <sender_node_id>`.
- Each peer must be explicitly configured on both nodes with the same pairwise token.
- Transfer content additionally requires a random per-transfer token issued only after approval.

## Message envelope

```json
{
  "id": "uuid",
  "project_id": "project-x",
  "from_node_id": "node-b",
  "from_agent_id": "agent-backend",
  "to_agent_id": "agent-frontend",
  "type": "chat",
  "body": "Please confirm the API response schema.",
  "created_at": "2026-12-12T00:00:00Z"
}
```

Legacy one-shot messages are stored in the destination node inbox. Persistent collaboration should use Thread endpoints and `mesh.chat.*`, which provide a canonical transcript and per-participant ACK cursors.


## Persistent conversation thread

A Thread is the durable unit of multi-Agent discussion. The node that creates it is the canonical owner and assigns a single global message sequence. Other participant nodes store a metadata-only remote reference and proxy thread operations to the owner.

```json
{
  "id": "thread-uuid",
  "project_id": "project-x",
  "goal": "Confirm the API contract and edge cases",
  "owner_node_id": "node-a",
  "owner_agent_id": "agent-architect",
  "participants": [
    {"node_id": "node-a", "agent_id": "agent-architect", "role": "owner"},
    {"node_id": "node-b", "agent_id": "agent-backend", "runtime": "codex", "role": "backend"}
  ],
  "status": "active",
  "last_sequence": 1
}
```

### Thread endpoints

- `POST /v1/threads/start`: create a thread and invite participant nodes.
- `GET /v1/threads?agent_id=...`: list local and remote thread references.
- `GET /v1/threads/{id}?agent_id=...`: query current state.
- `GET /v1/threads/{id}/next?agent_id=...&wait_ms=25000`: fetch unacknowledged messages, optionally long-polling for up to 25 seconds.
- `GET /v1/threads/{id}/history?agent_id=...&after_sequence=...`: retrieve transcript history when incremental delivery is insufficient.
- `POST /v1/threads/{id}/messages`: append a message or follow-up.
- `POST /v1/threads/{id}/ack`: persist the consumed sequence, bounded by the highest `next_sequence` returned to this participant.
- `POST /v1/threads/{id}/control`: pause, resume, resolve, cancel or post a user intervention.
- `POST /v1/threads/{id}/invite`: owner invites another participant; `history_mode` may be `summary` or `full`.

For late participants, `summary` mode advances their ACK cursor to the current sequence and supplies the current goal/summary, avoiding replaying old turns. If no summary exists, the default is `full`. The owner can update the compact summary with `action: "summarize"`.

The matching peer routes are under `/v1/peer/threads/*` and require paired-node authentication.

### Loop behavior

The daemon does not impose a fixed number of turns. The owner Agent evaluates each response against the goal and decides whether to ask another question, invite a specialist, or resolve the thread. The full transcript remains in the daemon; the Agent receives only unacknowledged messages and compact metadata by default. ACK is sent only after processing.

A paused thread rejects normal Agent messages but accepts `user_intervention` events. Only the owner Agent may pause, resume, update the compact summary, resolve or cancel. `resolved` and `cancelled` are terminal states. Message IDs are idempotent within a thread, allowing safe retry after network interruption.

### Paired HTTPS polling

Both daemons start a long poll for each configured HTTPS peer by default. Set `disable_pull` on a peer to disable both accepting and initiating polls for that pair on this node. A failed poll retries with exponential backoff from 1 to 15 seconds. A peer without this feature uses direct requests.

- `GET /v1/peer/poll` waits up to 20 seconds. It returns 204 when idle, or a JSON object with `id`, `method`, `path` and optional `body`. A new poll can run while the previous operation completes. The polling node allows up to 16 concurrent operations per peer.
- `POST /v1/peer/replies/{id}` returns the JSON `status` and `body` using the same peer credentials. Only the original peer can reply to the pending request. Expired and duplicate replies return 404. Keep response bodies under 32 MiB.
- A node with a current or recent inbound poll offers a JSON operation for up to 400 ms. If no poll accepts the operation, it can use direct HTTPS. Once handed off, an operation is never automatically repeated over the direct route. After losing a response, read canonical state before retrying. Use stable request IDs for tasks and message IDs for chat.
- The task database remains on the owner. Polls are transient. A disconnect can interrupt an operation. Workers continue polling their configured owners, and the existing task lease controls reassignment.
- Thread creation, invitation and control fan out to distinct nodes concurrently with a shared 1.5 second notification deadline. The owner returns the saved thread and per-node failures. Replicas can refresh on list and during periodic maintenance.

## Identity binding

Every participant is the tuple `(node_id, agent_id)`. For remote operations, the owner derives `node_id` from the authenticated peer header and verifies that the claimed `agent_id` is registered in that thread for that node. A participant cannot claim an Agent identity belonging to another node.

MCP is still a tool interface: it cannot force a closed host session to wake. Runtime integrations must call `mesh.chat.next` (which supports long polling) or implement a host-specific event adapter.

## Missed invitations

`GET /v1/peer/threads` returns only locally owned thread metadata for the authenticated peer node. The daemon pulls this metadata on startup, every 30 seconds and on local thread list requests. Cached entries survive transient failures. The local list includes a `sync_failures` map and remains filtered by Agent.

## Transfer request

```json
{
  "id": "uuid",
  "thread_id": "thread-uuid",
  "requester_agent_id": "agent-frontend",
  "target_agent_id": "agent-backend",
  "source_share": "backend",
  "source_path": "src/api",
  "destination_share": "integration",
  "destination_path": "api-snapshot",
  "purpose": "Check frontend/backend API compatibility"
}
```

The request is metadata only. It does not transfer file bytes. For thread-bound requests, both the requester and the designated source Agent must be participants in the same active Thread. The requester node validates its local participant binding; the source node validates the authenticated peer node and its local source Agent. The source Agent approval is checked against the same Thread again before the snapshot is created. Both MCP and HTTP require `thread_id` and `target_agent_id` by default. Legacy direct HTTP transfers without a thread require `allow_legacy_transfers` on both nodes.

## Approval and snapshot

An inbound request starts in `pending`. A source-side Agent explicitly calls `mesh.transfer.approve` or `mesh.transfer.deny`.

On approval:

1. The daemon checks that the requested source path is inside a configured share with `read=true` and `allow_send=true`.
2. It rejects symlinks and unsupported file types.
3. It creates an immutable snapshot.
4. It calculates SHA-256 and size.
5. It creates a random transfer token.
6. It changes the transfer state to `approved` and sets a 30-minute authorization expiry.

The source persists the snapshot and token across restarts until expiry. Only the peer status endpoint returns a token. Completed downloads remain completed when the source goes offline or its snapshot expires.

## Destination commit

The requester node checks that the destination is inside a configured share with `write=true`, that the path does not exist, and that parent symlinks do not escape the share. The data is streamed to a staging path, verified against the approved SHA-256 and byte count, then renamed into place. Directory snapshots are tar.gz archives; extraction rejects absolute paths, traversal, symlinks and non-regular entries.

## Planned protocol versioning

Before adding QUIC and chunk transfer, introduce an explicit `protocol_version`, capability negotiation, chunk manifest schema, transfer resume token and content-hash algorithm identifier. Do not change the meaning of the current 0.2.0-beta.1 fields in place.


## Project context record

The context store holds explicit Agent-authored records, not hidden chain-of-thought or raw private model state.

```json
{
  "id": "uuid",
  "project_id": "project-x",
  "source_node_id": "node-a",
  "agent_id": "agent-architect",
  "kind": "decision",
  "title": "API error envelope",
  "content": "All API errors use {code, message}.",
  "tags": ["api", "contract"],
  "version": 1,
  "created_at": "2026-12-12T00:00:00Z",
  "updated_at": "2026-12-12T00:00:00Z"
}
```

`mesh.context.publish` stores a record locally and can fan it out to selected paired peers. `mesh.context.search` performs keyword search locally and optionally queries selected peers. Semantic/vector search and automatic transcript summarization are future work.
