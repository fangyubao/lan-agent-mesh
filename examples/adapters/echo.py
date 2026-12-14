"""A single task.run call on stdin. Replace execute with a host API call."""
import json
import sys


def execute(task):
    return "echo: " + task["input"]


if __name__ == "__main__":
    req = json.loads(sys.stdin.buffer.readline())
    response = {"jsonrpc": "2.0", "id": req["id"]}
    try:
        if req["method"] != "task.run":
            raise ValueError("unsupported method")
        response["result"] = execute(req["params"])
    except Exception as exc:
        response["error"] = {"code": -32000, "message": str(exc)}
    print(json.dumps(response))
