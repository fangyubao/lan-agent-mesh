import { fileURLToPath } from "node:url";
export function binary(): string {
  const name = process.platform === "win32" ? "mesh-daemon-windows-amd64.exe" : "mesh-daemon-linux-amd64";
  return process.env.MESH_BINARY || fileURLToPath(new URL("../../dist/" + name, import.meta.url));
}
