#!/usr/bin/env node
// Compatibility entry point for hosts configured with node dist/index.js.
import { spawn } from "node:child_process";
import { binary } from "./client.js";
const proc = spawn(binary(), [process.argv.includes("--flat") ? "mcp-flat" : "mcp"], {
  stdio: "inherit",
  windowsHide: true,
});
proc.on("error", (error) => {
  console.error(error.message);
  process.exitCode = 1;
});
proc.on("exit", (code) => {
  process.exitCode = code ?? 1;
});
for (const signal of ["SIGINT", "SIGTERM"] as const) process.on(signal, () => proc.kill(signal));
