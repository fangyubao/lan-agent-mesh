import { tmpdir } from "node:os";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StdioClientTransport } from "@modelcontextprotocol/sdk/client/stdio.js";
import { StreamableHTTPClientTransport } from "@modelcontextprotocol/sdk/client/streamableHttp.js";
import { createServer as createHTTPServer } from "node:http";
import { spawn, execFileSync } from "node:child_process";
import { once } from "node:events";
import { createServer } from "node:net";
import { randomBytes } from "node:crypto";
import { resolve, join } from "node:path";
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, existsSync, rmSync } from "node:fs";
import { setTimeout as sleep } from "node:timers/promises";
import assert from "node:assert/strict";
const bin = resolve(
  process.argv[2] ??
    (process.platform === "win32"
      ? "../dist/mesh-daemon-windows-amd64.exe"
      : "../dist/mesh-daemon-linux-amd64"),
);
assert.ok(existsSync(bin), "Build the daemon before running npm test");
const root = mkdtempSync(join(tmpdir(), "mesh-regression-")),
  nodes = ["a", "b", "c"],
  keys = {},
  cfg = {},
  cli = {},
  procs = {},
  used = new Set(),
  secret = () => randomBytes(32).toString("hex");
const data = (n, p) => join(root, n, "share", p);
const child = async (n) => {
  procs[n] = spawn(bin, ["-config", join(root, n + ".json")], {
    windowsHide: true,
    stdio: ["ignore", "ignore", "inherit"],
  });
  for (let i = 0; i < 400; i++) {
    try {
      if ((await fetch(cfg[n].advertise_url + "/health")).ok) return;
    } catch {}
    await sleep(50);
  }
  throw Error("startup " + n);
};
const stop = async (n) => {
  let p = procs[n];
  if (p?.exitCode === null && !p.killed) {
    let wait = once(p, "exit");
    p.kill();
    await wait;
  }
};
const tool = async (n, name, args = {}) => {
  used.add(name);
  const r = await cli[n].callTool({ name: "mesh." + name, arguments: args });
  if (r.isError) return { failure: r.content[0].text };
  return JSON.parse(r.content[0].text);
};
const ok = async (...args) => {
  const r = await tool(...args);
  if (r.failure) throw Error(args[1] + " " + r.failure);
  return r;
};
const httpStub = createHTTPServer(async (req, res) => {
  let body = "";
  for await (const chunk of req) body += chunk;
  const rpc = JSON.parse(body);
  res.setHeader("Content-Type", "application/json");
  res.end(JSON.stringify({ jsonrpc: "2.0", id: rpc.id, result: "HTTP: " + rpc.params.input }));
});
try {
  httpStub.listen(0, "127.0.0.1");
  await once(httpStub, "listening");
  for (const n of nodes) {
    const s = createServer();
    s.listen(0, "127.0.0.1");
    await once(s, "listening");
    const addr = "127.0.0.1:" + s.address().port;
    s.close();
    mkdirSync(data(n, "dir"), { recursive: true });
    cfg[n] = {
      node_id: n,
      node_name: n,
      local_api_token: secret(),
      state_dir: join(root, n, "state"),
      listen_addr: addr,
      advertise_url: "http://" + addr,
      shares: [{ name: "test", path: data(n, ""), read: true, allow_send: n === "a", write: n !== "a" }],
      allow_insecure_peer_http: true,
    };
  }
  cfg.c.adapters = [
    {
      id: "echo-worker",
      name: "Echo",
      command: process.execPath,
      args: [resolve("../examples/adapters/echo.mjs")],
      capabilities: ["echo"],
      owner_nodes: ["a"],
    },
    {
      id: "http-worker",
      name: "HTTP",
      endpoint: "http://127.0.0.1:" + httpStub.address().port + "/task",
      capabilities: ["http-test"],
      owner_nodes: ["a"],
    },
  ];
  for (const n of nodes) {
    cfg[n].peers = nodes
      .filter((x) => x !== n)
      .map((x) => ({
        node_id: x,
        name: x,
        base_url: cfg[x].advertise_url,
        token: (keys[[x, n].sort().join("")] ??= secret()),
      }));
    writeFileSync(join(root, n + ".json"), JSON.stringify(cfg[n]));
  }
  await Promise.all(nodes.map(child));
  await Promise.all(
    nodes.map(async (n) => {
      const c = (cli[n] = new Client({ name: "review", version: "1.0.0" }));
      await c.connect(
        new StdioClientTransport({
          command: bin,
          args: ["mcp"],
          env: { MESH_DAEMON_URL: cfg[n].advertise_url, MESH_CONFIG: join(root, n + ".json") },
        }),
      );
    }),
  );
  const { tools } = await cli.a.listTools();
  assert.equal(tools.length, 35);
  const required = tools.find((t) => t.name === "mesh.transfer.request").inputSchema.required;
  for (const key of ["thread_id", "target_agent_id"]) assert.ok(required.includes(key));
  assert.equal((await ok("a", "node.info")).node_id, "a");
  assert.equal((await ok("a", "peers.list")).peers.length, 2);
  for (let n of nodes) await ok(n, "agent.heartbeat", { id: n, name: n, runtime: "codex" });
  assert.equal((await ok("a", "agents.list")).agents[0].id, "a");
  assert.equal((await ok("a", "agents.discover", { peer_id: "b" })).peers[0].agents[0].id, "b");
  console.log("PASS handshake, node, peer, agents");
  const inbox = (n) => ok(n, "message.inbox", { agent_id: n });
  const m = await ok("a", "message.send", {
    peer_id: "b",
    from_agent_id: "a",
    to_agent_id: "b",
    body: "one",
  });
  assert.equal((await inbox("b")).messages[0].body, "one");
  await ok("b", "message.ack", { agent_id: "b", message_id: m.message_id });
  assert.equal((await inbox("b")).messages.length, 0);
  await ok("a", "message.broadcast", { peer_ids: ["b", "c"], from_agent_id: "a", body: "two" });
  for (let n of ["b", "c"]) assert.equal((await inbox(n)).messages[0].body, "two");
  await ok("a", "context.publish", {
    peer_ids: ["b"],
    project_id: "p",
    agent_id: "a",
    kind: "note",
    content: "示例查询",
  });
  let ctx = await ok("b", "context.search", { project_id: "p", query: "查询", peer_ids: ["a"] });
  assert.equal(ctx.local_records[0].content, "示例查询");
  assert.equal(ctx.remote_results[0].records.length, 0);
  ctx = await ok("c", "context.search", { project_id: "p", query: "查询", peer_ids: ["a"] });
  assert.ok(JSON.stringify(ctx.remote_results).includes("示例查询"));
  console.log("PASS unicast, ACK, broadcast, context publish/local+remote search");
  const part = (n) => ({ node_id: n, agent_id: n });
  const start = async () =>
    (await ok("a", "chat.start", { owner_agent_id: "a", goal: "review", participants: [part("b")] })).thread
      .id;
  const thread_id = await start(),
    b = { thread_id, agent_id: "b" },
    a = { thread_id, agent_id: "a" };
  assert.equal((await ok("b", "chat.list", { agent_id: "b" })).threads[0].id, thread_id);
  assert.equal((await ok("b", "chat.status", b)).thread.status, "active");
  const first = await ok("b", "chat.next", b);
  assert.equal(first.messages[0].body, "review");
  await ok("b", "chat.ack", { ...b, sequence: first.next_sequence });
  assert.equal((await ok("b", "chat.next", b)).messages.length, 0);
  assert.equal((await ok("b", "chat.history", b)).messages[0].body, "review");
  console.log("PASS chat start, list, status, next, ACK, history");
  const turn = { thread_id, from_agent_id: "b", body: "reply", message_id: "stable" };
  const send = await ok("b", "chat.send", turn);
  assert.equal(send.message.id, "stable");
  assert.equal((await ok("b", "chat.send", turn)).message.sequence, send.message.sequence);
  const invite = await ok("a", "chat.invite", {
    thread_id,
    owner_agent_id: "a",
    participant: part("c"),
    summary: "brief",
  });
  const control = await ok("a", "chat.control", { ...a, action: "pause" });
  assert.equal(invite.thread.participants.length, 3);
  assert.equal(control.thread.status, "paused");
  await ok("a", "chat.control", { ...a, action: "resume" });
  assert.equal((await ok("c", "chat.next", { thread_id, agent_id: "c" })).messages.length, 0);
  await ok("a", "chat.send", { thread_id, from_agent_id: "a", body: "hello" });
  assert.equal(
    (await ok("b", "chat.list", { agent_id: "b" })).threads[0].last_sequence,
    (await ok("b", "chat.status", b)).thread.last_sequence,
  );

  writeFileSync(data("a", "test.txt"), "original");
  writeFileSync(data("a", "dir/中文.txt"), "new data");
  assert.equal((await ok("a", "fs.shares")).shares.length, 1);
  assert.equal((await ok("a", "fs.list", { share: "test" })).entries.length, 2);
  assert.equal((await ok("a", "fs.read", { share: "test", path: "test.txt" })).content, "original");
  const req = (source_path, destination_path) => ({
    thread_id,
    requester_agent_id: "b",
    target_agent_id: "a",
    peer_id: "a",
    source_share: "test",
    source_path,
    destination_share: "test",
    destination_path,
    purpose: "test",
  });
  const tx = async (s, d) => {
    const { transfer_id } = await ok("b", "transfer.request", req(s, d));
    return { transfer_id };
  };
  const t = await tx("test.txt", "copy.txt");
  const match = (await ok("a", "transfer.inbox", { agent_id: "a" })).requests.find(
    (x) => x.id === t.transfer_id,
  );
  assert.equal(match.thread_id, thread_id);
  assert.ok((await tool("b", "transfer.download", t)).failure);
  const approved = await ok("a", "transfer.approve", { ...t, agent_id: "a" });
  assert.equal(approved.state, "approved");
  writeFileSync(data("a", "test.txt"), "modified");
  const status = await ok("b", "transfer.status", t);
  assert.equal(approved.token, undefined);
  assert.equal(status.token, undefined);
  const done = await ok("b", "transfer.download", t);
  assert.equal(done.state, "completed");
  assert.equal(readFileSync(data("b", "copy.txt"), "utf8"), "original");
  const repeat1 = await ok("b", "transfer.download", t);
  const st = await ok("b", "transfer.status", t);
  const repeat2 = await tool("b", "transfer.download", t);
  for (const x of [repeat1, st, repeat2]) assert.equal(x.state, "completed");
  const d = await tx("dir", "copy-dir");
  await ok("a", "transfer.approve", { ...d, agent_id: "a" });
  await ok("b", "transfer.download", d);
  assert.equal(readFileSync(data("b", "copy-dir/中文.txt"), "utf8"), "new data");
  const denied = await tx("test.txt", "denied.txt");
  await ok("a", "transfer.deny", { ...denied, agent_id: "a", reason: "test" });
  assert.equal((await ok("b", "transfer.status", denied)).state, "denied");
  assert.ok((await tool("b", "transfer.download", denied)).failure);
  assert.ok(!existsSync(data("b", "denied.txt")));
  console.log("PASS fs, pending block, file snapshot, directory, denial. Tools invoked", used.size);
  const id2 = await start(),
    q = { thread_id: id2, agent_id: "b" };
  await ok("a", "chat.send", { thread_id: id2, from_agent_id: "a", body: "second" });
  const batch = await ok("b", "chat.next", { ...q, limit: 1 });
  const early = await tool("b", "chat.ack", { ...q, sequence: batch.thread.last_sequence });
  assert.match(early.failure, /next_sequence/);
  await ok("b", "chat.ack", { ...q, sequence: batch.next_sequence });
  const rest = await ok("b", "chat.next", q);
  assert.deepEqual(
    rest.messages.map((x) => x.body),
    ["second"],
  );

  for (const body of ["old", "recent", "latest"])
    await ok("a", "message.send", { peer_id: "b", from_agent_id: "a", to_agent_id: "b", body });
  assert.deepEqual(
    (await ok("b", "message.inbox", { agent_id: "b", limit: 2 })).messages.map((x) => x.body),
    ["two", "old"],
  );
  console.log("PASS pagination ACK bound and inbox order");
  {
    const wait = ok("a", "chat.next", { ...a, wait_ms: 3000 });
    const unread = await wait;
    assert.equal(unread.messages[0].body, "reply");
    await ok("a", "chat.ack", { ...a, sequence: unread.next_sequence });
    const poll = ok("a", "chat.next", { ...a, wait_ms: 3000 });
    await sleep(300);
    await ok("b", "chat.send", { thread_id, from_agent_id: "b", body: "followup" });
    assert.equal((await poll).messages[0].body, "followup");
    await ok("a", "chat.control", { ...a, action: "pause" });
    assert.ok((await tool("b", "chat.send", { thread_id, from_agent_id: "b", body: "paused" })).failure);
    await ok("b", "chat.control", { ...b, action: "intervene", body: "please review" });
    await ok("a", "chat.control", { ...a, action: "resume" });
    console.log("PASS MCP long poll, pause, block ordinary messages, intervene, resume");
    const t1 = await tx("test.txt", "later.txt");
    await ok("a", "chat.control", { ...a, action: "resolve", summary: "done" });
    assert.ok((await tool("a", "transfer.approve", { ...t1, agent_id: "a" })).failure);
    await stop("a");
    assert.equal((await ok("b", "transfer.status", t)).state, "completed");
    const cached = await ok("b", "chat.list", { agent_id: "b" });
    assert.ok(cached.sync_failures.a);
    assert.ok(cached.threads.some((x) => x.id === thread_id));
    await child("a");
    assert.equal((await ok("b", "chat.status", b)).thread.status, "resolved");
    console.log("PASS resolve, stale approval rejected, persistence");
  }
  await stop("c");
  const off = await ok("a", "chat.start", {
    owner_agent_id: "a",
    goal: "offline",
    participants: [part("c")],
  });
  assert.ok(off.invite_failures.c);
  await ok("a", "chat.send", { thread_id: off.thread.id, from_agent_id: "a", body: "while offline" });
  await child("c");
  const found = (await ok("c", "chat.list", { agent_id: "c" })).threads.find((x) => x.id === off.thread.id);
  assert.equal(found.last_sequence, 2);
  const caughtUp = await ok("c", "chat.next", { agent_id: "c", thread_id: found.id });
  assert.deepEqual(
    caughtUp.messages.map((x) => x.body),
    ["offline", "while offline"],
  );
  assert.ok(!(await ok("b", "chat.list", { agent_id: "b" })).threads.some((x) => x.id === off.thread.id));
  assert.equal(used.size, 29);
  console.log("PASS offline invitation and message recovery, legacy MCP tools exercised");
  // Verify the same gateway through HTTP, a flat tool-name client and a child process.
  const httpClient = async (n, path) => {
    const c = new Client({ name: "http-test", version: "1.0.0" });
    await c.connect(
      new StreamableHTTPClientTransport(new URL(cfg[n].advertise_url + path), {
        requestInit: { headers: { Authorization: "Bearer " + cfg[n].local_api_token } },
      }),
    );
    return c;
  };
  assert.equal((await fetch(cfg.a.advertise_url + "/mcp")).status, 401);
  cli.http = await httpClient("a", "/mcp");
  assert.equal((await cli.http.listTools()).tools.length, 35);
  cli.flat = await httpClient("b", "/mcp-flat");
  const flat = await cli.flat.callTool({ name: "mesh_node_info", arguments: {} });
  assert.equal(JSON.parse(flat.content[0].text).node_id, "b");
  const cliResult = execFileSync(bin, ["call", "mesh.node.info"], {
    env: { ...process.env, MESH_LOCAL_TOKEN: cfg.a.local_api_token, MESH_DAEMON_URL: cfg.a.advertise_url },
    windowsHide: true,
    encoding: "utf8",
  });
  assert.equal(JSON.parse(cliResult).node_id, "a");
  cli.compat = new Client({ name: "compat", version: "1.0.0" });
  await cli.compat.connect(
    new StdioClientTransport({
      command: process.execPath,
      args: [resolve("dist/index.js")],
      env: { MESH_CONFIG: join(root, "a.json"), MESH_BINARY: bin },
    }),
  );
  assert.equal((await ok("compat", "node.info")).node_id, "a");
  console.log("PASS Streamable HTTP, flat names, compatibility launcher and CLI");
  const stream = await fetch(cfg.a.advertise_url + "/v1/events?agent_id=a", {
    headers: { Authorization: "Bearer " + cfg.a.local_api_token },
    signal: AbortSignal.timeout(15000),
  });
  assert.equal(stream.status, 200);
  const create = {
    owner_agent_id: "a",
    target_node_id: "b",
    target_agent_id: "b",
    input: "manual",
    request_id: "job1",
  };
  const tsk = await ok("http", "task.create", create);
  assert.equal((await ok("a", "task.create", create)).id, tsk.id);
  assert.ok((await tool("a", "task.create", { ...create, input: "other" })).failure);
  const worker = { agent_id: "b", owner_node_id: "a" };
  const ref = { ...worker, task_id: tsk.id };
  const owner = { agent_id: "a", task_id: tsk.id };
  const queue = await ok("b", "task.list", { ...worker, assigned: true, state: "queued" });
  assert.equal(queue.tasks[0].id, tsk.id);
  assert.ok((await tool("c", "task.claim", ref)).failure);
  const claims = await Promise.all([tool("b", "task.claim", ref), tool("b", "task.claim", ref)]);
  assert.equal(claims.filter((x) => x.state === "running").length, 1);
  assert.ok(
    (await tool("b", "task.update", { ...ref, attempt: 2, state: "completed", result: "stale" })).failure,
  );
  await ok("b", "task.update", { ...ref, attempt: 1, state: "running", progress: "half" });
  assert.equal((await ok("http", "task.status", owner)).progress, "half");
  const finish = { ...ref, attempt: 1, state: "completed", result: "done" };
  await ok("b", "task.update", finish);
  await ok("b", "task.update", finish);
  assert.equal((await ok("a", "task.status", owner)).result, "done");
  const reader = stream.body.getReader();
  let frames = "";
  while (!frames.includes("event: task.completed")) {
    const chunk = await reader.read();
    assert.ok(!chunk.done);
    frames += new TextDecoder().decode(chunk.value);
  }
  await reader.cancel();
  const cancelled = await ok("a", "task.create", { ...create, request_id: "cancel-me" });
  await ok("b", "task.claim", { ...ref, task_id: cancelled.id });
  await ok("a", "task.cancel", { agent_id: "a", task_id: cancelled.id });
  assert.ok((await tool("b", "task.update", { ...finish, task_id: cancelled.id })).failure);
  console.log("PASS duplicate create, exclusive claims, progress, result, cancellation and SSE");
  const waitResult = async (job) => {
    for (let i = 0; i < 100; i++) {
      const current = await ok("a", "task.status", { agent_id: "a", task_id: job.id });
      if (current.state === "completed") return current.result;
      if (current.state === "failed") throw Error(current.result);
      await sleep(200);
    }
    throw Error("worker timeout");
  };
  const auto = await ok("http", "task.create", { owner_agent_id: "a", capability: "echo", input: "你好" });
  assert.equal(auto.target_node_id, "c");
  assert.equal(await waitResult(auto), "echo: 你好");
  const webhook = await ok("a", "task.create", {
    owner_agent_id: "a",
    capability: "http-test",
    input: "webhook",
  });
  assert.equal(await waitResult(webhook), "HTTP: webhook");
  await stop("c");
  const offline = await ok("a", "task.create", {
    owner_agent_id: "a",
    target_node_id: "c",
    target_agent_id: "echo-worker",
    input: "delayed",
  });
  await stop("a");
  await child("a");
  await child("c");
  assert.equal((await ok("a", "task.status", owner)).result, "done");
  assert.equal(await waitResult(offline), "echo: delayed");
  assert.equal(used.size, 35);
  console.log("PASS all 35 MCP tools, HTTP and subprocess adapters, offline queue and owner restart");
} finally {
  httpStub.close();
  await Promise.allSettled(Object.values(cli).map((c) => c.close()));
  await Promise.allSettled(nodes.map(stop));
  rmSync(root, { recursive: true, force: true, maxRetries: 4 });
}
