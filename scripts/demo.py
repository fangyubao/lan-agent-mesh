"""Isolated one-command integration check. Uses the packaged daemon and Python only."""
import json
import os
import secrets
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
BIN = ROOT / "dist" / ("mesh-daemon-windows-amd64.exe" if os.name == "nt" else "mesh-daemon-linux-amd64")


def main():
    with tempfile.TemporaryDirectory(prefix="mesh-demo-") as folder:
        work = Path(folder)
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            addr = "127.0.0.1:" + str(sock.getsockname()[1])
        token = secrets.token_hex(32)
        adapter = {
            "id": "demo-worker", "name": "Python demo", "capabilities": ["echo"],
            "command": sys.executable, "args": [str(ROOT / "examples/adapters/echo.py")],
        }
        probe = work / "adapter.json"
        probe.write_text(json.dumps(adapter), encoding="utf8")
        flags = getattr(subprocess, "CREATE_NO_WINDOW", 0)
        check = subprocess.check_output([str(BIN), "adapter-test", str(probe)], creationflags=flags)
        assert json.loads(check)["result"] == "echo: mesh test"
        cfg = work / "config.json"
        cfg.write_text(json.dumps({
            "node_id": "sandbox", "node_name": "Demo", "listen_addr": addr,
            "local_api_token": token, "state_dir": str(work), "adapters": [adapter]
        }), encoding="utf8")
        proc = subprocess.Popen([str(BIN), "daemon", "-config", str(cfg)], creationflags=flags)
        try:
            def call(tool, **args):
                request = urllib.request.Request(
                    "http://" + addr + "/v1/tools/mesh." + tool,
                    data=json.dumps(args).encode(),
                    headers={"Authorization": "Bearer " + token, "Content-Type": "application/json"},
                )
                with urllib.request.urlopen(request, timeout=8) as res:
                    return json.load(res)

            for _ in range(160):
                if proc.poll() is not None:
                    raise RuntimeError("Daemon stopped")
                try:
                    if call("agents.list")["agents"]:
                        break
                except urllib.error.URLError:
                    pass
                time.sleep(.1)
            else:
                raise RuntimeError("Worker did not register")
            job = call("task.create", owner_agent_id="demo-client", capability="echo",
                       input="agent connected", request_id="demo")
            print("Queued for", job["target_agent_id"])
            for _ in range(100):
                state = call("task.status", agent_id="demo-client", task_id=job["id"])
                if state["state"] == "completed":
                    assert state["result"] == "echo: agent connected"
                    print("PASS", state["result"])
                    return
                if state["state"] == "failed":
                    raise RuntimeError(state["result"])
                time.sleep(.2)
            raise RuntimeError("Task timed out")
        finally:
            proc.terminate()
            proc.wait(timeout=8)


if __name__ == "__main__":
    main()
