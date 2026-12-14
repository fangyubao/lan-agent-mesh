# Persistent Conversation Threads

LAN Agent Mesh 0.2.0 introduces durable multi-turn conversations. A thread is owned by the node that creates it; all participants use their local daemon as a proxy to that owner. This gives the conversation one canonical append-only transcript and one monotonically increasing sequence, while each device retains only a compact thread reference.

## Design goals

- Keep the full transcript in the daemon's persistent state, not in every MCP response.
- Deliver only messages not yet acknowledged by a participant.
- Allow any number of turns; there is no hard-coded three- or five-turn limit.
- Support multiple participants across multiple paired nodes.
- Let the owner Agent decide whether a response satisfies the goal, needs a follow-up, or requires another specialist.
- Let late participants join with a compact summary and skip old transcript messages, or explicitly request the full history.
- Allow pause, resume, resolution, cancellation and user intervention.
- Keep file-transfer payloads separate from chat, but bind each transfer request to an active Thread and require both requester/source Agent membership plus explicit source approval.

## Thread lifecycle

`active` -> `paused` -> `active` -> `resolved` or `cancelled`.

`resolved` and `cancelled` are terminal. A new goal should create a new thread rather than reopening a terminal transcript. While paused, normal Agent messages are rejected; a `user_intervention` event is accepted so the user can redirect the discussion before the owner resumes it.

Only the owner Agent may pause, resume, update the compact summary, resolve or cancel. Any authenticated participant may add a user-intervention message. The owner may invite additional participants while the thread is active.

## Storage and routing

The owner daemon stores:

- thread metadata and participant bindings (`node_id` + `agent_id`),
- append-only messages with a global sequence,
- per-participant acknowledgement cursors,
- status and compact summary.

A participant node stores a small remote thread reference. It proxies `next`, `send`, `ack`, `status`, `history` and `control` calls to the owner over the already paired peer connection. The owner verifies that the authenticated peer node matches the sender participant's `node_id` and that the sender Agent belongs to the thread.

Message IDs are generated before forwarding and are idempotent at the owner. This prevents a retry after a transient network failure from appending the same turn twice.

## API

### Start

`POST /v1/threads/start`

```json
{
  "project_id": "project-x",
  "owner_agent_id": "agent-architect",
  "goal": "Confirm the API contract and edge cases",
  "summary": "Frontend and backend are implementing the same project.",
  "participants": [
    {"node_id": "node-b", "agent_id": "agent-backend", "runtime": "codex", "role": "backend"}
  ]
}
```

The daemon adds the owner as a participant, stores the thread, appends the goal as sequence 1, and invites the remote participant nodes.

### Receive incremental messages

`GET /v1/threads/{id}/next?agent_id=agent-backend&limit=50&wait_ms=25000`

The response includes the current thread state (including goal and compact summary), unacknowledged messages from other participants and `next_sequence`. `wait_ms` is a long-poll up to 25 seconds. A participant should ACK only after processing the messages.

`POST /v1/threads/{id}/ack`

```json
{"agent_id":"agent-backend","sequence":3}
```

### Send a turn

`POST /v1/threads/{id}/messages`

```json
{"from_agent_id":"agent-backend","body":"The endpoint uses one-time refresh tokens."}
```

An optional `message_id` supports idempotent retries. Message body limit is 64 KiB.

### Control

`POST /v1/threads/{id}/control`

```json
{"agent_id":"agent-architect","action":"resolve","summary":"The contract is agreed and edge cases are covered."}
```

Actions: `pause`, `resume`, `resolve`, `cancel`, `intervene`, `summarize`. `summarize` updates the compact Thread summary without appending another conversation turn.

### Invite

`POST /v1/threads/{id}/invite`

```json
{
  "owner_agent_id":"agent-architect",
  "participant":{"node_id":"node-c","agent_id":"agent-security","runtime":"pi","role":"security-reviewer"},
  "history_mode":"summary",
  "summary":"API contract agreed; review refresh-token replay and failure cases."
}
```

`history_mode` defaults to `summary` when a compact summary exists, otherwise `full`. In summary mode, the new participant receives the goal and current summary and starts after the current message sequence. In full mode, the participant receives the transcript from the beginning.

## MCP tools

- `mesh.chat.start`
- `mesh.chat.list`
- `mesh.chat.status`
- `mesh.chat.next`
- `mesh.chat.history`
- `mesh.chat.send`
- `mesh.chat.ack`
- `mesh.chat.control`
- `mesh.chat.invite`

See `examples/AGENT_MESH_PLAYBOOK.md` for the runtime behavior expected from participating Agents.

## Runtime wake-up limitation

MCP is a tool-call protocol; it does not by itself force a host model to start a new turn or inject a message into a closed conversation. The daemon therefore provides durable inbox state and long-poll delivery. A participating Agent can remain in its active execution loop and wait on `mesh.chat.next`. To wake an idle or closed host session automatically, a host-specific Runtime Adapter must connect the daemon's event stream to that host's supported session API or extension mechanism. The core thread protocol is independent of those adapters.
