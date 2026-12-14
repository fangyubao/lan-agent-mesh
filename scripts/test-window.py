"""Windows integration test, isolated profiles and processes only."""
import ctypes
from ctypes import wintypes
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import time

DIST = Path(__file__).resolve().parents[1] / "dist"
CLI = DIST / "mesh-daemon-windows-amd64.exe"
user = ctypes.WinDLL("user32")
user.GetWindow.argtypes = [wintypes.HWND, wintypes.UINT]
user.GetWindow.restype = wintypes.HWND
user.IsIconic.argtypes = user.IsWindowVisible.argtypes = [wintypes.HWND]
user.ShowWindowAsync.argtypes = [wintypes.HWND, ctypes.c_int]
user.PostMessageW.argtypes = [wintypes.HWND, wintypes.UINT, wintypes.WPARAM, wintypes.LPARAM]


def main_window(pid):
    found = []
    @ctypes.WINFUNCTYPE(wintypes.BOOL, wintypes.HWND, wintypes.LPARAM)
    def visit(hwnd, unused):
        owner = wintypes.DWORD()
        user.GetWindowThreadProcessId(wintypes.HWND(hwnd), ctypes.byref(owner))
        if owner.value == pid and user.IsWindowVisible(hwnd) and not user.GetWindow(hwnd, 4):
            title = ctypes.create_unicode_buffer(512)
            user.GetWindowTextW(wintypes.HWND(hwnd), title, len(title))
            if title.value.startswith("LAN Agent Mesh"):
                found.append(hwnd)
        return True
    user.EnumWindows(visit, 0)
    return found[0] if found else None


def wait(check, seconds=30):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        result = check()
        if result:
            return result
        time.sleep(.15)
    raise TimeoutError(check)


def exercise(root, external=False, crash=False):
    env = {k:v for k,v in os.environ.items() if not k.startswith("MESH_")}
    config = root / f"window-{external}-{crash}.json"
    env["MESH_CONFIG"] = str(config)
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    subprocess.run([CLI, "setup", "-ip", "127.0.0.1", "-port", str(port), "-name", "window-test"],
                   env=env, check=True, stdout=subprocess.DEVNULL)
    node = json.loads(config.read_text(encoding="utf8"))["node_id"]
    def live():
        r = subprocess.run([CLI, "topology", "-json"], capture_output=True, env=env, timeout=15)
        return r.returncode == 0 and json.loads(r.stdout)["self"] == node
    child = window = None
    try:
        if external:
            child = subprocess.Popen([CLI, "daemon"], env=env)
            wait(live)
        window = subprocess.Popen([DIST / "MeshDesk.exe"], env=env)
        hwnd = wait(lambda: main_window(window.pid))
        wait(live)
        assert user.PostMessageW(hwnd, 0x0010, 0, 0)  # WM_CLOSE
        wait(lambda: user.IsIconic(hwnd))
        assert main_window(window.pid) == hwnd and live()
        print("PASS visible unowned main window minimized, node still live", flush=True)
        if crash:
            window.terminate()
        else:
            user.ShowWindowAsync(hwnd, 9)
            wait(lambda: not user.IsIconic(hwnd))
            # Invoke the actual WPF button only inside this test window.
            script = r"""
Add-Type -AssemblyName UIAutomationClient
$root=[Windows.Automation.AutomationElement]::FromHandle([IntPtr]::new(HANDLE))
$condition=New-Object Windows.Automation.PropertyCondition([Windows.Automation.AutomationElement]::NameProperty,'彻底退出')
$button=$root.FindFirst([Windows.Automation.TreeScope]::Descendants,$condition)
if (!$button) {throw 'Missing exit button'}
$button.GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke()
""".replace("HANDLE", str(hwnd))
            subprocess.run(["powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
                            "$ErrorActionPreference='Stop';"+script], check=True, timeout=20)
        window.wait(timeout=15)
        if not crash:
            assert window.returncode == 0
        if external:
            assert child.poll() is None and live()
        else:
            wait(lambda: not live())
            with socket.socket() as sock:
                sock.bind(("127.0.0.1", port))
        print(f"PASS exit external={external} crash={crash}", flush=True)
    finally:
        for p in (window, child):
            if p is not None and p.poll() is None:
                p.terminate()
                p.wait(timeout=10)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="mesh-window-") as temp:
        for options in ({}, {"external":True}, {"crash":True}):
            exercise(Path(temp), **options)
