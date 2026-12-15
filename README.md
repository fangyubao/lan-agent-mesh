# LAN Agent Mesh · MeshDesk 0.4.1

**[下载 Windows x64 离线安装程序（8.7 MB）](https://github.com/fangyubao/lan-agent-mesh/releases/download/v0.4.1/LAN-Agent-Mesh-0.4.1-win-x64-Setup.exe)** · [便携 ZIP、Linux x64 和校验值](https://github.com/fangyubao/lan-agent-mesh/releases/tag/v0.4.1)

双击安装程序，从开始菜单打开 LAN Agent Mesh。无需解压、管理员权限或 Go 环境。需要 .NET Framework 4.8 或更高版本。安装程序尚未签名，Windows 可能提示未知发布者。

**0.4.1 修复 Windows 复制失败**。复制邀请串、节点 ID、Agent 地址或接入提示词时，剪贴板被占用会自动重试。若仍不可用，窗口会保留并选中原文。稍后点击「重试复制」即可，无需重新生成邀请。配套服务与 MCP 保持 0.4.0。

**接入本机 Agent**。点击桌面端本机节点的「接入本机 Agent」，把自动复制的提示词发到目标项目聊天。已连接时直接验证，缺少客户端时按需安装。详见[项目接入流程](docs/NETWORK.md#把一段提示词发到目标项目)。

**[文件浏览器](docs/FILES.md)**。单击拓扑节点，选择「设备文件」或依次选择本机 Agent 和 Mesh 聊天。选中本机后点击「共享文件夹」指定授权设备，切换到对方节点可查看对方授权给本机的文件夹。支持只读预览 256 KiB 以内的 UTF-8 文本。

**窗口和服务**。点击右上角 × 将窗口最小化到任务栏，节点保持在线。点击「彻底退出」会关闭当前窗口，停止它启动的服务。顶部显示「独立服务」时，服务由其他进程启动，会继续运行。多个节点窗口各自独立。Agent 宿主启动的 stdio 客户端由宿主管理。

**升级旧版**。请先完成当前任务、点击「彻底退出」关闭桌面并退出使用该程序的 Agent 客户端，并停止旧版后台服务。旧版点 × 后可能留下服务。升级后从开始菜单打开 LAN Agent Mesh。跨设备浏览请将两端升级到 0.4.0。

![文件浏览器](docs/files.png)

**首次使用请看 [桌面端与 CLI 配对指南](docs/NETWORK.md)**。Windows 便携版解压后打开 `dist/MeshDesk.exe`。Linux 使用 `setup`、`daemon`、`device invite`、`device add` 和 `topology`。两种入口管理同一个节点，支持多设备的 Agent 拓扑共享。请在首次直接运行传统 daemon 前选择桌面向导或 setup，以生成支持局域网配对的 HTTPS 配置。

![Windows 实测拓扑](docs/topology.png)

[本次实测结果](docs/VERIFICATION.md) · [豆包模型适配器模板](examples/adapters/doubao-ark.json)


让不同电脑、不同运行环境中的 Agent 共享消息、任务和文件。每台设备运行一个 Go 服务，客户端通过 MCP、HTTP 或 CLI 接入。使用打包好的 Windows x64 或 Linux x64 程序不需要安装 Node.js、Go 或外部 SQLite 服务。

## 可选的本机演示

从本目录执行。演示需要 Python 3，使用临时配置、随机本地端口和独立数据目录，结束后自动停止测试进程。示例只回显文字，不会调用真实模型。

```powershell
python scripts/demo.py
```

看到 `PASS echo: agent connected` 表示注册、按能力派单、独立进程接单和回传已跑通。

## 接入 Agent

| 宿主提供的能力 | 入口 | 需要配置的内容 |
|---|---|---|
| 本地 MCP stdio | `mesh-daemon-windows-amd64.exe mcp` | 程序绝对路径和参数 |
| 仅接受下划线工具名 | `mcp-flat` 或 `/mcp-flat` | 例如 `mesh_task_create` |
| MCP Streamable HTTP | `http://127.0.0.1:47831/mcp` | Bearer 请求头 |
| 普通 HTTP | `POST /v1/tools/mesh.task.create` | Bearer 请求头和 JSON |
| 只能执行命令 | `call mesh.task.create -` | 通过标准输入传入 JSON |
| 希望自动接单 | [HTTP 字段映射](examples/adapters/mapped-http.json) 或 [进程适配器](examples/adapters/echo.py) | 在本机配置可信适配器和任务来源 |

### 传统的仅本机模式（已有节点不要重复启动）

```powershell
.\dist\mesh-daemon-windows-amd64.exe daemon
```

Linux x64 使用 `./dist/mesh-daemon-linux-amd64 daemon`。首次启动默认仅监听本机，Windows 配置在 `%APPDATA%\LANAgentMesh\config.json`，其他系统使用 `~/.config/lan-agent-mesh/config.json`。通过 `MESH_CONFIG` 指定其他路径时，让服务、命令行和 MCP 使用相同的环境设置。每个状态目录只运行一个服务。

打开第二个终端验证连接。

```powershell
$mesh = ".\dist\mesh-daemon-windows-amd64.exe"
& $mesh call mesh.node.info
& $mesh tools
& $mesh events
```

最后一条命令持续输出本地事件，可用 Ctrl+C 停止监听。服务进程应保持运行。

### MCP 配置

将 [通用 JSON 示例](examples/mcp-config.example.json) 或 [Codex TOML 示例](examples/codex-config.example.toml) 中的命令改成实际绝对路径。MCP 客户端启动 `mcp` 子进程。HTTP 客户端直接连接服务的 `/mcp`，使用 `Authorization: Bearer <local_api_token>`，不要使用节点配对令牌。原先的 Node 入口保留为转发程序，移动可执行文件后用 `MESH_BINARY` 指定其位置。

### 给一个现有 HTTP Agent 自动派单

假设目标服务在本机的 `/ask` 接口接收 `prompt`，返回 `{"data":{"answer":"..."}}`。将以下字段加入已有配置的顶层并重启服务。先确认地址、权限和响应格式。

```json
{
  "adapters": [{
    "id": "assistant",
    "name": "Local assistant",
    "capabilities": ["answer"],
    "endpoint": "http://127.0.0.1:8070/ask",
    "request_body": {"prompt": "$input", "request_id": "$task_id"},
    "result_path": "data.answer",
    "timeout_seconds": 120
  }]
}
```

只有整个值等于 `$input` 或 `$task_id` 时才替换。支持嵌套对象、数组和类似 `choices.0.message.content` 的响应路径。目标接口有 Bearer 认证时，把令牌存入本机环境变量并在适配器中指定 `token_env` 变量名。自定义异步协议或流式回复需要进程适配器做转换。

```powershell
$mesh = ".\dist\mesh-daemon-windows-amd64.exe"
& $mesh call mesh.agents.list
$job = '{"owner_agent_id":"planner","capability":"answer","input":"hello"}' | & $mesh call mesh.task.create - | ConvertFrom-Json
@{agent_id="planner";task_id=$job.id} | ConvertTo-Json -Compress | & $mesh call mesh.task.status -
```

该示例将任务发给已配置的接口。无需外部服务时用上面的 Python 演示。单纯注册 MCP 工具不会唤醒已关闭的宿主应用。自动接单需要宿主允许调用的入口，或宿主持续运行领取循环。

## 局域网和升级

- 先停止旧服务，备份配置和整个状态目录。首次启动会把同目录下的 `state.json` 导入 `mesh.sqlite`，保留原 JSON。导入完成后只使用 SQLite。旧版无法读取之后产生的新记录。
- 节点仍需手动配对。参考 [A 节点](examples/mesh.example.json) 和 [B 节点](examples/mesh-node-b.example.json) 设置唯一节点 ID、证书、地址、目录和双向配对密钥。客户端可用 `MESH_DAEMON_URL` 以及 `MESH_CA_FILE` 指定受信任的本地地址和 CA。跨设备使用 HTTPS，明文仅用于隔离测试。
- 自动适配器默认只接本机任务。要让节点 B 的适配器接受 A 发出的任务，给 B 的适配器配置 `"owner_nodes":["node-a"]`。该列表会替换默认值。只授权可信来源。A 上的工具调用可显式指定 `target_node_id` 和 `target_agent_id`，或按 `capability` 自动匹配。
- 完整接入协议见 [开发指南](docs/GATEWAY.md)。[工具目录](daemon/internal/gateway/tools.json) 包含全部工具名称、参数约束和 REST 路由。旧聊天及传输流程见 [会话](docs/CONVERSATION_LOOP.md) 和 [协议](docs/PROTOCOL.md)。

## 两台机器只有一个方向能连通

使用支持长轮询的版本（两端均需 0.3.1 或更高版本），按上面的步骤配置 HTTPS 配对。假设 Windows 能访问 Linux，Linux 无法主动访问 Windows。Windows 会向 Linux 发起长轮询，Linux 收到轮询后可以将给 Windows 的请求交给它处理。双方仍需配置对方的节点 ID、HTTPS 地址和配对令牌。无需开放新端口。

在 Linux 上调用 `mesh.peers.list`，找到 Windows 的 `request_route`。`peer_poll` 表示近期有可用的对端轮询，`direct` 表示当前使用直连。该字段只反映本机发送普通请求时的路径，不能判断文件传输是否可用。

- Windows 可以保存任务。要让 Linux 自动接单，在 Linux 对应适配器的 `owner_nodes` 中加入 Windows 的节点 ID。保留 Linux 自己的 ID 可同时接受本机任务。
- 会话创建、邀请和状态变更会并行通知各参与节点，通知阶段最多等 1.5 秒。返回了会话 ID 即表示已保存。查看 `invite_failures` 或 `replica_update_failures`，掉线的一端可在恢复后调用 `mesh.chat.list` 同步，避免重复创建。
- 任务、会话、消息、上下文和 Agent 发现支持轮询。文件申请和下载仍由接收端直连来源端。这个例子里 Windows 可主动下载 Linux 已批准的文件。
- 仅需直连时，在对应的 `peers` 条目中加入 `"disable_pull":true` 并重启。旧版本或明文 HTTP 继续使用直连。

## 开发与测试

```powershell
cd daemon
go test ./...
go vet ./...
go test -race ./...
cd ..
.\scripts\build-windows.ps1
python scripts/smoke-three-nodes.py
python scripts/demo.py
cd mcp
npm ci
npm run build
npm test
```

验证使用 Go 1.24.4、Node.js 24 和 Python 3.13。竞态检查需要可用的 C 编译器。Linux 可用 `bash scripts/build-linux.sh`。TypeScript 仅用于兼容入口，Node.js SDK 用于独立互操作测试。

Windows 编译桌面端和 MeshConnect 需要 Go 与 .NET Framework，先运行 `.\scripts\build-windows.ps1` 生成客户端，再运行 `.\scripts\build-desktop.ps1`。使用 Python 3.11+ 和 PowerShell 7 运行 `python scripts/test-connect.py` 测试项目接入。正式版发布后，使用相同的打包程序加 `--download` 实测客户端自动下载和哈希校验。运行 `python scripts/test-window.py` 实测窗口最小化和退出。运行 `python scripts/test-topology.py` 验证三节点配对。

构建 Windows x64 安装包时，先构建 Windows 服务和桌面端，再使用 NSIS 3.13 运行 `makensis /INPUTCHARSET UTF8 desktop\installer.nsi`。安装程序写入 `dist`。在未安装本软件的 Windows 测试账户中运行 `.\scripts\test-installer.ps1` 可验证静默安装、文件占用保护、原位重装、MCP 接入和卸载。

构建好两个平台的服务、Windows 桌面端和 Node 入口后，提交源码并运行 `python scripts/package.py ../lan-agent-mesh.zip`。压缩包只包含当前提交的文件、指定的运行程序和自动生成的 SHA-256 清单。输出文件名必须尚未使用。

[测试范围](docs/VERIFICATION.md) · [安全边界](docs/SECURITY.md) · [许可证](LICENSE) · [第三方依赖](THIRD_PARTY_NOTICES.txt)
