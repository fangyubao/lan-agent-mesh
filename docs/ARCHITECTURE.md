# Architecture

## Core principle

MCP is the Agent-facing interface, not the network transport. A local daemon owns node identity, peer connections, authorization, message queues, filesystem access and bulk data movement.

## Planes

### Control plane

- Node identity and peer pairing.
- Agent heartbeat and capability registration.
- Structured Agent messages, one-to-one/one-to-many delivery and inboxes.
- Durable multi-turn conversation threads, canonical owner transcript, per-participant ACK cursors and long-poll delivery.
- Thread membership and owner-controlled lifecycle; multi-Agent invitation and user-intervention events.
- Explicit project context records and peer fan-out/search.
- Transfer request lifecycle and source-side approval.
- SQLite task queues, leased workers and local SSE change notifications. See [Gateway](GATEWAY.md).

### Data plane

- Share-root constrained filesystem access.
- Immutable snapshots created only after approval.
- Direct node-to-node byte streaming.
- SHA-256 integrity verification.
- Staged destination commit and an existing-path no-overwrite check.

## Node topology

Every device runs one `mesh-daemon`. Local runtimes can use MCP stdio, Streamable HTTP, the tool API or the CLI. Nodes connect directly to configured peers. A coordinator may be added for task scheduling, but it must not become a mandatory file relay.

## Persistent conversation lifecycle

```mermaid
sequenceDiagram
  participant A as Owner Agent A
  participant DA as Daemon A (thread owner)
  participant DB as Daemon B
  participant B as Participant Agent B
  A->>DA: mesh.chat.start(goal, participants)
  DA->>DA: persist Thread + goal event (sequence 1)
  DA->>DB: peer thread invite (metadata only)
  B->>DB: mesh.chat.next(wait_ms)
  DB->>DA: authenticated long-poll
  DA-->>DB: unacknowledged messages + cursor
  DB-->>B: goal and compact thread state
  B->>DB: mesh.chat.ack(sequence)
  B->>DB: mesh.chat.send(reply)
  DB->>DA: peer append (Agent bound to node)
  DA->>DA: append canonical event + sequence
  A->>DA: mesh.chat.next(wait_ms)
  DA-->>A: B's reply
  A->>DA: mesh.chat.send(follow-up)
  Note over A,B: Repeat until owner resolves or user intervenes
```

The owner daemon serializes all thread messages. Participant nodes retain only a remote reference and proxy reads/writes to the owner. This avoids transcript divergence and keeps MCP payloads incremental. Threads survive daemon restarts because metadata, messages and ACK cursors are stored in the local SQLite database.

## Transfer lifecycle

```mermaid
sequenceDiagram
  participant B as Requesting Agent B
  participant DB as Daemon B
  participant DA as Daemon A
  participant A as Source Agent A
  B->>DB: mesh.transfer.request
  DB->>DA: peer transfer request
  A->>DA: inspect inbox
  A->>DA: approve / deny
  DA->>DA: create immutable snapshot + token
  B->>DB: mesh.transfer.status
  DB->>DA: query approved status
  B->>DB: mesh.transfer.download
  DB->>DA: GET snapshot (peer auth + transfer token)
  DA-->>DB: direct file stream
  DB->>DB: verify SHA-256 + size
  DB->>DB: atomic destination commit
  DB-->>B: completed
```

## Consistency model

- A transfer reads an immutable snapshot, not a live mutable file handle.
- Source changes after approval do not alter the in-flight transfer.
- Destination writes use a staging file/directory and refuse to overwrite existing paths.
- Continuous synchronization and version-aware concurrent writes are future work.

## Current implementation choices

| Area | Current 0.3.1 | Planned evolution |
|---|---|---|
| Node runtime | Go HTTP daemon | Keep Go core |
| Agent interface | Go MCP SDK, CLI, REST, HTTP and process adapters | MCP resources |
| Agent-to-Agent protocol | Mesh message envelope + persistent Thread protocol | A2A compatibility layer |
| Peer transport | HTTPS with paired long polling for JSON operations and direct streaming for files | QUIC with TCP fallback |
| Discovery | Static paired peers | mDNS/DNS-SD discovery + explicit pairing |
| State | SQLite records, tasks and events | Retention controls |
| File transfer | Single streamed snapshot | Chunked, resumable, parallel transfer |
| Context | Explicit records + keyword search | Versioned event log and semantic retrieval |
