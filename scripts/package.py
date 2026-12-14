"""Package committed sources and the runtime files needed by the desktop and CLI."""
import argparse
import hashlib
from pathlib import Path
import subprocess
import tempfile
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

ROOT = Path(__file__).resolve().parents[1]
PREFIX = "lan-agent-mesh/"
BINARIES = ("MeshDesk.exe", "MeshConnect.exe", "mesh-daemon-linux-amd64",
            "mesh-daemon-windows-amd64.exe")
LAUNCHER = ("mcp/dist/index.js", "mcp/dist/client.js")


def git(*args):
    return subprocess.check_output(["git", *args], cwd=ROOT)


def package(output):
    if output.suffix.lower() != ".zip" or output.exists():
        raise SystemExit("Choose a new .zip path to avoid replacing an existing release.")
    if git("status", "--porcelain", "--untracked-files=no"):
        raise SystemExit("Commit tracked changes before packaging.")
    ignored = git("ls-files", "-ci", "--exclude-per-directory=.gitignore")
    if ignored:
        raise SystemExit("Tracked files conflict with .gitignore:\n" + ignored.decode())

    with tempfile.TemporaryDirectory(dir=output.parent) as folder:
        archive = Path(folder) / "release.zip"
        git("archive", "--format=zip", "--prefix=" + PREFIX, "-o", str(archive), "HEAD")
        with ZipFile(archive, "a", ZIP_DEFLATED) as bundle:
            checksums = []
            for relative in [*("dist/" + name for name in BINARIES), *LAUNCHER]:
                path = ROOT / relative
                if path.resolve() != path or not path.is_file():
                    raise SystemExit(f"Missing or linked build output: {relative}")
                data = path.read_bytes()
                info = ZipInfo.from_file(path, PREFIX + relative)
                info.create_system = 3
                executable = path.name in BINARIES or path.name == "index.js"
                info.external_attr = (0o100755 if executable else 0o100644) << 16
                bundle.writestr(info, data, compress_type=ZIP_DEFLATED)
                if path.name in BINARIES:
                    checksums.append(f"{hashlib.sha256(data).hexdigest()}  {path.name}\n")
            bundle.writestr(PREFIX + "dist/SHA256SUMS", "".join(checksums))
        archive.rename(output)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path)
    package(parser.parse_args().output.absolute())
