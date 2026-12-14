// Replace execute with your host's supported API. Stdout is the JSON-RPC channel.
import { readFileSync } from "node:fs";
const req = JSON.parse(readFileSync(0, "utf8"));
async function execute(task) {
  return "echo: " + task.input;
}
const reply = { jsonrpc: "2.0", id: req.id };
try {
  if (req.method !== "task.run") throw new Error("unsupported method");
  reply.result = await execute(req.params);
} catch (error) {
  reply.error = {code: -32000, message: String(error)};
}
console.log(JSON.stringify(reply));
