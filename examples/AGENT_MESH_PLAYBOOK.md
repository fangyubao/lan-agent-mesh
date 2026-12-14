# Agent Mesh Conversation Playbook

Use this playbook in the project instructions for every Agent that participates in LAN Agent Mesh.

## Persistent conversation rule

A Mesh conversation is a persistent multi-turn thread, not a one-shot message exchange.

When starting or joining a Mesh session:

1. Register a stable Agent ID with `mesh.agent.heartbeat` (same ID across restarts for the same Agent/workspace; use a different ID for a distinct Agent role). Include project ID and runtime.
2. Discover invitations with `mesh.chat.list` using your Agent ID. For each active thread assigned to you, call `mesh.chat.next` with your Agent ID. Use `wait_ms: 25000` when waiting for the next turn.
3. Read the goal, current thread status, and newly delivered messages. Do not request the full history unless the incremental context is insufficient.
4. Acknowledge only after you have processed the messages, using `mesh.chat.ack` with the returned `next_sequence`.
5. If you are a responder, provide a direct answer, evidence, relevant file references, and unresolved assumptions. Send it with `mesh.chat.send`.
6. If you need clarification, ask a concise question in the same thread. Do not create a new thread for ordinary follow-up questions.
7. If you are the owner Agent, evaluate each response against the original goal. If anything is incomplete, ambiguous, contradictory, or unsupported, send a follow-up and continue the loop.
8. After meaningful decisions, keep the compact thread summary current with `mesh.chat.control` using `action: "summarize"`. When inviting a late participant, pass a concise current summary and use `history_mode: "summary"`; use `history_mode: "full"` only when the transcript is genuinely needed.
9. Resolve only when the goal is genuinely satisfied. Include a compact conclusion in `mesh.chat.control` with `action: "resolve"` and a summary.
10. If the user intervenes, pause the current reasoning loop, incorporate the instruction, and continue or cancel as directed.

## Multi-Agent collaboration

- Invite another Agent with `mesh.chat.invite` when a question requires a different specialty.
- Keep the same `thread_id` across all participants and follow-ups.
- Distinguish facts, assumptions, recommendations, and unresolved questions.
- Do not claim a file was read or changed unless the corresponding Mesh file operation succeeded.
- Ask for file access through `mesh.transfer.request` with the current `thread_id` and the designated source `target_agent_id`. Both Agents must belong to the active Thread; the source Agent must explicitly approve before any bytes move. Conversation membership alone does not grant filesystem access.

## Token and context discipline

- Do not copy the entire conversation transcript into every message.
- Send only new findings, the specific question, and references to earlier messages.
- Prefer `mesh.chat.next` incremental delivery over `mesh.chat.history`.
- Keep summaries concise and update them only when important decisions or understanding change.
- Never publish hidden chain-of-thought. Share concise conclusions, evidence, plans, and tool results only.

## Important runtime note

The daemon persists threads and provides long-poll delivery. MCP hosts do not all support unsolicited prompt injection or automatic wake-up of an idle Agent. For a host without a runtime event adapter, the Agent must call `mesh.chat.next` while participating or while its orchestration layer is monitoring active threads. A persistent thread survives process restarts, but a closed model session cannot be silently resumed by MCP alone.
