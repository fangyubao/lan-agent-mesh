# Agent 接入协议

## 主动调用

使用 [工具定义](../daemon/internal/gateway/tools.json) 或认证的 `GET /v1/tools` 获取全部 35 个工具的输入 JSON Schema。以下调用共享参数约束和处理流程。

- `mesh-daemon mcp` 作为标准输入输出子进程，由宿主启动。支持下划线名称的备用入口为 `mcp-flat`。
- MCP Streamable HTTP 使用服务的 `/mcp` 或 `/mcp-flat`，请求必须携带本机 Bearer 令牌。
- REST 向 `POST /v1/tools/{name}` 提交一个 JSON 对象，直接返回工具数据。失败时返回 HTTP 错误和 `error` 对象。
- 命令行使用 `mesh-daemon call <name> <json>`，传入 `-` 可从 stdin 读取 JSON。标准输出为结果，错误写入 stderr。

```python
import json, os, urllib.request

def mesh(name, **args):
    base = os.environ.get("MESH_DAEMON_URL", "http://127.0.0.1:47831")
    req = urllib.request.Request(base + "/v1/tools/" + name,
        data=json.dumps(args).encode(),
        headers={"Authorization": "Bearer " + os.environ["MESH_LOCAL_TOKEN"],
                 "Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=45) as r:
        return json.load(r)

print(mesh("mesh.agents.discover"))
```

## 自主接单

服务启动时读取本机 `adapters` 数组。每个条目指定唯一 ID、显示名、能力以及一个固定的 `command` 或 `endpoint`。心跳间隔 40 秒，每个适配器串行处理任务，空闲时约每 2 秒检查一次。默认仅检查本机。若使用 `owner_nodes`，列出所有允许的节点 ID，包含需要的本机 ID。已配对的其他节点无法让该适配器自动执行工作。

1. 复制 [Python 模板](../examples/adapters/echo.py) 或 [JavaScript 模板](../examples/adapters/echo.mjs)，将 execute 替换为宿主支持的调用。标准输出仅写一份 JSON-RPC 回复。
2. 修改 [进程配置](../examples/adapters/python.json) 的解释器和脚本绝对路径。在信任目标程序和服务的前提下运行 `mesh-daemon adapter-test <文件>`。这会真实执行一次输入为 `mesh test` 的任务。
3. 将单个配置对象放入服务配置中的 `adapters` 数组并重启。调用 `mesh.agents.discover` 查看能力，随后发送 `mesh.task.create`。

进程模式每次启动一个子进程，stdin 为以下单行请求后接 EOF。HTTP 模式默认向固定 endpoint POST 相同对象。若设置了 `request_body` 和 `result_path`，按 [映射示例](../examples/adapters/mapped-http.json) 转换请求和回复。仅支持非流式 JSON。命令行参数不插入任务内容。

```json
{"jsonrpc":"2.0","id":"example","method":"task.run","params":{"id":"example","owner_node_id":"a","owner_agent_id":"planner","target_node_id":"b","target_agent_id":"echo","capability":"echo","input":"hello","attempt":1,"state":"running"}}
```

按原样返回请求 ID，结果是最长 64 KiB 的字符串。错误使用 `{"jsonrpc":"2.0","id":"example","error":{"code":-32000,"message":"reason"}}`。默认超时 300 秒，可通过 `timeout_seconds` 调整，最大 86400 秒。

```json
{"jsonrpc":"2.0","id":"example","result":"echo: hello"}
```

## 自行实现任务循环

下表展示 A 发起、B 执行的完整参数。假定两端已配对。工具参数里的 `owner_node_id` 指向任务保存位置，省略时使用本机。发起人不必持续运行。领取和回传时，保存任务的服务需在线。两端使用 0.3.1 并以 HTTPS 配对时，可由任意一端建立连接。参见 [单向可达网络配置](../README.md#两台机器只有一个方向能连通)。

| 工具 | 节点 | 示例参数 |
|---|---|---|
| `mesh.agent.heartbeat` | B | `{"id":"dev","name":"Dev","capabilities":["review"]}` |
| `mesh.task.create` | A | `{"owner_agent_id":"planner","target_node_id":"b","target_agent_id":"dev","input":"Review this change","request_id":"review-1"}` |
| `mesh.task.list` | B | `{"owner_node_id":"a","agent_id":"dev","assigned":true,"state":"queued"}` |
| `mesh.task.claim` | B | `{"owner_node_id":"a","task_id":"ID","agent_id":"dev"}` |
| `mesh.task.update` | B | `{"owner_node_id":"a","task_id":"ID","agent_id":"dev","attempt":1,"state":"running","progress":"reviewing"}` |
| `mesh.task.update` | B | `{"owner_node_id":"a","task_id":"ID","agent_id":"dev","attempt":1,"state":"completed","result":"done"}` |
| `mesh.task.status` | A | `{"task_id":"ID","agent_id":"planner"}` |
| `mesh.task.cancel` | A | `{"task_id":"ID","agent_id":"planner"}`，仅在任务结束前可用 |

- 在真实调用中使用 create 返回的 id 和 claim 返回的 attempt。显式目标支持离线排队。省略目标 Agent 并给出 `capability` 时优先匹配本机，再按配置的节点顺序选择在线 Agent，同一节点按 ID 排序。自动匹配失败时不会创建任务。
- 每次领取有效 120 秒。建议每 30 至 40 秒用 running 续期。超时任务在下一次查阅时重新可领，旧 attempt 无法提交结果。失败时使用 failed 和 result。任务重试可能再次触发外部操作，适配器应按任务 ID 去重。取消会阻止迟到结果生效，无法撤销外部系统已经执行的操作。
- 任务与会话相互独立。文件仍须在活动会话中申请，由来源 Agent 显式批准。任务输入和结果上限各 64 KiB，进度上限 4 KiB。
- `GET /v1/events?agent_id=planner&after=0` 提供本节点 SSE 通知。用 `Last-Event-ID` 恢复。保留约 10000 条变更，包含任务状态、消息、会话、上下文和传输标识。广播事件也会送达有过滤条件的订阅者。任务事件在发起节点产生，异机执行端通过 list 拉取。长时间断线后用列表和状态查询补齐。
- 适配器以当前操作系统账户运行，没有沙箱。配置文件和本机 API 令牌应仅供可信操作者使用。进程只继承有限系统环境变量。HTTP 令牌由 `token_env` 指定的环境变量提供。外部内容应按不可信输入处理，不要把任务内容拼接为系统命令。
