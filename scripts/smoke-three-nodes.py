#!/usr/bin/env python3
"""Run a three-process LAN Agent Mesh conversation smoke test on loopback."""
from __future__ import annotations

import argparse
import json
import os
import secrets
import socket
import subprocess
import tempfile
import time
import urllib.error
import urllib.request
from pathlib import Path


def free_port() -> int:
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def request(base: str, token: str, method: str, path: str, body=None, timeout=8):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(base + path, data=data, method=method)
    req.add_header("Authorization", "Bearer " + token)
    if data is not None:
        req.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read()
            return resp.status, json.loads(raw) if raw else None
    except urllib.error.HTTPError as exc:
        raw = exc.read()
        try:
            payload = json.loads(raw)
        except Exception:
            payload = raw.decode(errors="replace")
        return exc.code, payload


def expect(condition: bool, message: str):
    if not condition:
        raise RuntimeError(message)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--binary", help="path to mesh-daemon binary; defaults to this repository's platform build")
    args = parser.parse_args()
    repo = Path(__file__).resolve().parents[1]
    if args.binary:
        binary = Path(args.binary).resolve()
    else:
        binary_name = "mesh-daemon-windows-amd64.exe" if os.name == "nt" else "mesh-daemon-linux-amd64"
        binary = repo / "dist" / binary_name
    if not binary.is_file():
        raise SystemExit(f"Daemon binary not found: {binary}. Build it first or pass --binary.")

    nodes = ["node-a", "node-b", "node-c"]
    ports = {node: free_port() for node in nodes}
    bases = {node: f"http://127.0.0.1:{ports[node]}" for node in nodes}
    local_tokens = {node: secrets.token_hex(32) for node in nodes}
    pair_tokens = {
        frozenset(("node-a", "node-b")): secrets.token_hex(32),
        frozenset(("node-a", "node-c")): secrets.token_hex(32),
    }
    peer_map = {
        "node-a": ["node-b", "node-c"],
        "node-b": ["node-a"],
        "node-c": ["node-a"],
    }

    processes: dict[str, subprocess.Popen] = {}
    with tempfile.TemporaryDirectory(prefix="lan-agent-mesh-smoke-") as temp:
        root = Path(temp)
        config_paths = {}
        for node in nodes:
            peers = []
            for peer_id in peer_map[node]:
                peers.append({
                    "node_id": peer_id,
                    "name": peer_id.upper().replace("NODE-", ""),
                    "base_url": bases[peer_id],
                    "token": pair_tokens[frozenset((node, peer_id))],
                })
            config = {
                "node_id": node,
                "node_name": node.upper(),
                "listen_addr": f"127.0.0.1:{ports[node]}",
                "local_api_token": local_tokens[node],
                "state_dir": str(root / node),
                "peers": peers,
                "shares": [],
                "allow_insecure_peer_http": True,
            }
            config_path = root / f"{node}.json"
            config_path.write_text(json.dumps(config, indent=2), encoding="utf-8")
            config_paths[node] = config_path

        def call(node, method, path, body=None, timeout=8):
            return request(bases[node], local_tokens[node], method, path, body, timeout)

        def wait_health(node):
            for _ in range(100):
                try:
                    code, _ = request(bases[node], local_tokens[node], "GET", "/health", timeout=1)
                    if code == 200:
                        return
                except Exception:
                    pass
                time.sleep(0.1)
            raise RuntimeError(f"{node} did not become healthy")

        try:
            for node in nodes:
                processes[node] = subprocess.Popen(
                    [str(binary), "-config", str(config_paths[node])],
                    stdout=subprocess.DEVNULL,
                    stderr=subprocess.DEVNULL,
                )
            for node in nodes:
                wait_health(node)

            code, created = call("node-a", "POST", "/v1/threads/start", {
                "project_id": "smoke-project",
                "owner_agent_id": "agent-a",
                "goal": "Agree the API contract and refresh-token behavior",
                "participants": [{"node_id": "node-b", "agent_id": "agent-b", "role": "backend"}],
            })
            expect(code == 201, f"thread creation failed: {code} {created}")
            thread_id = created["thread"]["id"]
            expect(not created.get("invite_failures"), f"B invite failed: {created.get('invite_failures')}")

            code, received = call("node-b", "GET", f"/v1/threads/{thread_id}/next?agent_id=agent-b&wait_ms=1000")
            expect(code == 200 and len(received["messages"]) == 1, f"B did not receive goal: {received}")
            code, _ = call("node-b", "POST", f"/v1/threads/{thread_id}/ack", {"agent_id": "agent-b", "sequence": received["next_sequence"]})
            expect(code == 200, "B goal ACK failed")

            code, _ = call("node-b", "POST", f"/v1/threads/{thread_id}/messages", {"from_agent_id": "agent-b", "body": "Access tokens expire after 15 minutes."})
            expect(code == 201, "B first reply failed")
            code, received = call("node-a", "GET", f"/v1/threads/{thread_id}/next?agent_id=agent-a")
            expect(code == 200 and len(received["messages"]) == 1, f"A did not receive B reply: {received}")
            code, _ = call("node-a", "POST", f"/v1/threads/{thread_id}/ack", {"agent_id": "agent-a", "sequence": received["next_sequence"]})
            expect(code == 200, "A reply ACK failed")
            code, _ = call("node-a", "POST", f"/v1/threads/{thread_id}/messages", {"from_agent_id": "agent-a", "body": "How are refresh tokens rotated and replay detected?"})
            expect(code == 201, "A follow-up failed")
            code, received = call("node-b", "GET", f"/v1/threads/{thread_id}/next?agent_id=agent-b")
            expect(code == 200 and len(received["messages"]) == 1, f"B did not receive follow-up: {received}")
            code, _ = call("node-b", "POST", f"/v1/threads/{thread_id}/ack", {"agent_id": "agent-b", "sequence": received["next_sequence"]})
            expect(code == 200, "B follow-up ACK failed")

            # Verify remote long-poll: B blocks on its own daemon while A sends another turn.
            import threading
            result = {}
            def wait_for_turn():
                result["response"] = call("node-b", "GET", f"/v1/threads/{thread_id}/next?agent_id=agent-b&wait_ms=5000", timeout=8)
            waiter = threading.Thread(target=wait_for_turn, daemon=True)
            waiter.start()
            time.sleep(0.25)
            code, _ = call("node-a", "POST", f"/v1/threads/{thread_id}/messages", {"from_agent_id": "agent-a", "body": "What happens if a rotated refresh token is replayed?"})
            expect(code == 201, "A second follow-up failed")
            waiter.join(timeout=7)
            expect("response" in result, "remote long-poll did not wake")
            code, received = result["response"]
            expect(code == 200 and len(received["messages"]) == 1, f"remote long-poll response invalid: {received}")
            code, _ = call("node-b", "POST", f"/v1/threads/{thread_id}/ack", {"agent_id": "agent-b", "sequence": received["next_sequence"]})
            expect(code == 200, "B second follow-up ACK failed")
            code, _ = call("node-b", "POST", f"/v1/threads/{thread_id}/messages", {"from_agent_id": "agent-b", "body": "Use one-time rotation; replay revokes the token family."})
            expect(code == 201, "B second reply failed")

            code, invited = call("node-a", "POST", f"/v1/threads/{thread_id}/invite", {
                "owner_agent_id": "agent-a",
                "participant": {"node_id": "node-c", "agent_id": "agent-c", "role": "reviewer"},
            })
            expect(code == 200 and not invited.get("invite_failures"), f"C invite failed: {invited}")
            code, c_history = call("node-c", "GET", f"/v1/threads/{thread_id}/next?agent_id=agent-c")
            expect(code == 200 and len(c_history["messages"]) >= 4, f"C did not see shared transcript: {c_history}")
            code, _ = call("node-c", "POST", f"/v1/threads/{thread_id}/messages", {"from_agent_id": "agent-c", "body": "Security review: use atomic token rotation and revoke on replay."})
            expect(code == 201, "C reply failed")

            code, _ = call("node-a", "POST", f"/v1/threads/{thread_id}/control", {"agent_id": "agent-a", "action": "pause"})
            expect(code == 200, "pause failed")
            code, _ = call("node-c", "POST", f"/v1/threads/{thread_id}/control", {"agent_id": "agent-c", "action": "intervene", "body": "User intervention: prioritize replay protection."})
            expect(code == 200, "user intervention failed")
            code, _ = call("node-a", "POST", f"/v1/threads/{thread_id}/control", {"agent_id": "agent-a", "action": "resume"})
            expect(code == 200, "resume failed")
            code, resolved = call("node-a", "POST", f"/v1/threads/{thread_id}/control", {"agent_id": "agent-a", "action": "resolve", "summary": "One-time refresh rotation with token-family revocation on replay."})
            expect(code == 200 and resolved["thread"]["status"] == "resolved", f"resolve failed: {resolved}")

            # Restart the canonical owner; all history and status must remain available.
            processes["node-a"].terminate()
            processes["node-a"].wait(timeout=5)
            processes["node-a"] = subprocess.Popen(
                [str(binary), "-config", str(config_paths["node-a"])],
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )
            wait_health("node-a")
            code, status = call("node-b", "GET", f"/v1/threads/{thread_id}?agent_id=agent-b")
            expect(code == 200 and status["thread"]["status"] == "resolved", f"thread did not survive restart: {status}")
            code, history = call("node-c", "GET", f"/v1/threads/{thread_id}/history?agent_id=agent-c&after_sequence=0&limit=100")
            expect(code == 200 and len(history["messages"]) >= 6, f"history missing after restart: {history}")

            print(json.dumps({
                "result": "PASS",
                "nodes": 3,
                "thread_id": thread_id,
                "checks": [
                    "three independent daemon processes",
                    "persistent A-B multi-turn loop",
                    "remote long-poll delivery",
                    "A invites C into existing thread",
                    "multi-Agent canonical transcript",
                    "pause/resume/user intervention",
                    "thread resolution and replica state update",
                    "owner daemon restart persistence",
                ],
            }, indent=2))
        finally:
            for process in processes.values():
                if process.poll() is None:
                    process.terminate()
            for process in processes.values():
                try:
                    process.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait(timeout=5)


if __name__ == "__main__":
    main()
