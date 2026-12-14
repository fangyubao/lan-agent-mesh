"""Windows integration check for the actual prompt exported by MeshDesk (Python >= 3.11)."""
import json, os, socket, subprocess, sys, tempfile, time, tomllib
from pathlib import Path

DIST = Path(__file__).resolve().parents[1] / "dist"
if "--installed" in sys.argv:
    DIST = Path(os.environ["LOCALAPPDATA"]) / "Programs" / "LAN Agent Mesh"
CLI = DIST / "mesh-daemon-windows-amd64.exe"
DESK = DIST / "MeshDesk.exe"
HELPER = DIST / "MeshConnect.exe"


def check(root):
    config = root / "profile's 测试.json"
    env = {k: v for k, v in os.environ.items() if not k.startswith("MESH_")}
    env["MESH_CONFIG"] = str(config)
    def cli(*args):
        return subprocess.check_output([CLI, *args], env=env, timeout=10, stderr=subprocess.PIPE)
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        address = str(s.getsockname()[1])
    cli("setup", "-ip", "127.0.0.1", "-port", address, "-name", "local-test")
    node = json.loads(config.read_text(encoding="utf8"))
    server = subprocess.Popen([CLI, "daemon"], env=env)
    def fresh_project(name):
        p = root / name
        p.mkdir()
        return p
    try:
        for _ in range(150):
            try:
                if json.loads(cli("topology", "-json"))["self"] == node["node_id"]:
                    break
            except subprocess.CalledProcessError:
                time.sleep(.1)
        else:
            raise TimeoutError("daemon did not start")
        prompt = root / "prompt.txt"
        subprocess.run([DESK, "--prompt", prompt], env=env, check=True, timeout=20)
        text = prompt.read_text(encoding="utf8")
        assert node["local_api_token"] not in text and "mesh1." not in text
        assert node["node_id"] in text and "mesh_agents_list" in text
        line, = [s for s in text.splitlines() if s.startswith("& ")]
        assert "profile''s" in line
        def execute(project, host, fail=False):
            cmd = line.replace("-client HOST", "-client " + host)
            if fail:
                cmd = cmd.replace(node["node_id"], "other-node")
            # Use a script file to avoid command-line quoting differences.
            script = root / "run.ps1"
            script.write_text(cmd + "\nexit $LASTEXITCODE\n", encoding="utf-8-sig")
            p = subprocess.run(["pwsh", "-NoProfile", "-File", script],
                               env=env, cwd=project, capture_output=True, timeout=30)
            assert (p.returncode != 0) == fail, p.stderr.decode(errors="replace")
            return None if fail else json.loads(p.stdout)
        project = fresh_project("项目 One")
        execute(project, "codex", fail=True)
        assert not (project / ".codex").exists()
        result = execute(project, "codex")
        assert result["binding"] == "created" and result["runtime_source"] == "local"
        toml = Path(result["project_file"])
        entry = tomllib.loads(toml.read_text(encoding="utf8"))["mcp_servers"]["lan_mesh"]
        assert entry == result["mcpServers"]["lan_mesh"]
        assert entry["env"]["MESH_CONFIG"] == str(config)
        again = execute(project, "codex")
        assert again["binding"] == "unchanged" and again["agent_id"] == result["agent_id"]
        assert not json.loads(cli("call", "mesh.agents.list"))["agents"]
        child = subprocess.Popen([entry["command"], *entry["args"]], cwd=project,
                                 env={**env, **entry["env"]}, stdin=subprocess.PIPE, stdout=subprocess.PIPE)
        try:
            def rpc(i, method, params):
                msg = {"jsonrpc":"2.0","method":method,"params":params}
                if i: msg["id"] = i
                child.stdin.write(json.dumps(msg).encode() + b"\n")
                child.stdin.flush()
                if i:
                    while True:
                        response = json.loads(child.stdout.readline())
                        if response.get("id") == i:
                            return response["result"]
            rpc(1,"initialize",dict(protocolVersion="2025-06-18",capabilities={},clientInfo=dict(name="onboarding",version="1")))
            rpc(None,"notifications/initialized",{})
            def call(i, key):
                reply = rpc(i,"tools/call",dict(name="mesh_"+key,arguments={}))
                return json.loads(reply["content"][0]["text"])
            assert call(2,"node_info")["node_id"] == result["node_id"]
            for i in range(3, 53):
                if any(a["id"] == result["agent_id"] and a["online"] for a in call(i,"agents_list")["agents"]):
                    break
                time.sleep(.1)
            else:
                raise AssertionError("no MCP heartbeat")
        finally:
            child.stdin.close()
            child.wait(timeout=6)
        print("PASS exported prompt, target check, idempotent Codex config, real MCP tools and heartbeat")
        toml.write_text('# existing configuration\nmodel = "demo"\n', encoding="utf8")
        original = toml.read_bytes()
        assert execute(project, "codex")["binding"] == "merge_required" and toml.read_bytes() == original
        assert execute(project, "workbuddy")["binding"] == "host_setup_required"
        for host in ("cursor","claude"):
            other = execute(project, host)
            assert json.loads(Path(other["project_file"]).read_text(encoding="utf8"))["mcpServers"] == other["mcpServers"]
            assert other["agent_id"] != result["agent_id"]
        assert execute(fresh_project("Two"), "codex")["agent_id"] != result["agent_id"]
        print("PASS preserving existing files, generic host, JSON formats and separate project identities")
        if "--download" in sys.argv:
            import shutil
            other = fresh_project("isolated-client")
            tool = other / HELPER.name
            shutil.copy2(HELPER, tool)
            def fetch():
                return json.loads(subprocess.check_output([tool, "-client","workbuddy","-node",node["node_id"],
                    "-config",config], env={**env,"LOCALAPPDATA":str(other)}, cwd=other,timeout=145))
            assert fetch()["runtime_source"] == "downloaded"
            assert fetch()["runtime_source"] == "cached"
            print("PASS verified private GitHub download and subsequent offline reuse")
    finally:
        server.terminate()
        server.wait(timeout=8)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="mesh-prompt-") as temp:
        check(Path(temp))
