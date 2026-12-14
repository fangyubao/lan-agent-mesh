# 设备和 Agent 管理

Windows x64 可用 `dist/MeshDesk.exe`。它是本机 WPF 程序，与旁边的 `mesh-daemon-windows-amd64.exe` 配套使用，依赖系统的 .NET Framework 4.8。Linux x64 使用 `dist/mesh-daemon-linux-amd64`。设备管理、MCP 和原有 REST/CLI 都连接本机服务。

![实测拓扑](topology.png)

截图来自两个 Windows 测试节点和一台 Linux 主机，Agent 名称为测试身份。

## 1. 在第一台机器上创建节点

**Windows 桌面**。解压整个目录，双击 `dist/MeshDesk.exe`。没有配置时选择本机实际的局域网 IP，填设备名和未被占用的端口。程序生成 HTTPS 证书并启动本机服务。127.0.0.1 仅适合本机测试。不要选择 VPN 虚拟地址或容器网卡。创建后点击「邀请设备」，通过可信渠道传给第二台设备。邀请串包含临时授权信息，十分钟有效，限一台设备。重新生成后前一串失效。

**Linux CLI**。以下在解压后的目录执行。把示例 IP 换成本机真实地址。

```bash
chmod +x dist/mesh-daemon-linux-amd64
export MESH_CONFIG="$HOME/.config/lan-agent-mesh/mesh04.json"
./dist/mesh-daemon-linux-amd64 setup -ip 192.168.1.126 -name lg -port 47831
./dist/mesh-daemon-linux-amd64 daemon
```

服务保持运行。第二个终端也要设置相同的 `MESH_CONFIG`，然后执行 `./dist/mesh-daemon-linux-amd64 device invite`。如果网络只有 Windows 能访问 Linux，应该让 Linux 生成邀请，Windows 加入。

## 2. 从另一台机器加入

Windows 在已启动的桌面程序里点击「添加设备」，粘贴对方邀请串并配对。也可用 PowerShell，先启动自己的节点。示例中的 IP 需要更换。

```powershell
$mesh = ".\dist\mesh-daemon-windows-amd64.exe"
$env:MESH_CONFIG = "$env:APPDATA\LANAgentMesh\mesh04.json"
& $mesh setup -ip 192.168.3.74 -name Workstation -port 47831
& $mesh daemon
```

第二个终端执行以下命令。运行 `device add` 后粘贴邀请串，再按回车。命令行参数中不用填写密钥。

```powershell
$mesh = ".\dist\mesh-daemon-windows-amd64.exe"
$env:MESH_CONFIG = "$env:APPDATA\LANAgentMesh\mesh04.json"
& $mesh device add
& $mesh topology
& $mesh topology -json
.\dist\MeshDesk.exe
```

Linux 同样提供 `device add`、`topology` 和 `topology -json`。添加成功后两端自动更新配置文件，无需重启。首轮同步一般需要几秒。接入第三台电脑时重新生成邀请，选择任意已配对且可访问的节点。网络内每一跳都需要支持并启用拓扑共享。节点每 3 秒交换视图，直接邻居约 12 秒无更新会显示离线，更远的路径逐跳收敛。图中连接线显示已学习的邻接关系，CLI 显示从本机选取的路径。间接可见仅用于发现，任务、消息、文件操作仍需直接配对。群聊由发起节点与各参与节点配对即可。

## 3. 在一台设备接入三个 Agent

三个宿主共用同一个 `MESH_CONFIG`。在桌面图中点击本机卡片，在右侧选择「接入本机 Agent」，每次生成一个独立 ID 的配置。把生成的 MCP 片段合并到对应客户端并重新加载。不要把本机令牌发给对方。下列是接入建议，示例宿主并未全部实测。

| 本机身份 | 接法 | 如何上线 |
|---|---|---|
| codex | 参考 [Codex 配置](../examples/codex-config.example.toml)，将 `args` 设为 `["mcp-flat"]` | 在服务的 env 表里设置 `MESH_AGENT_ID` 为 `codex`，再填本机 `MESH_CONFIG` |
| workbuddy | 在 [WorkBuddy 连接器](https://www.workbuddy.cn/docs/workbuddy/From-Beginner-to-Expert-Guide/Function-Description/Connector) 中添加自定义 MCP 服务 | 使用桌面生成的配置，确认客户端支持本地 stdio 并传递 env，设置 `MESH_AGENT_ID` 为 `workbuddy` |
| doubao | 用 [火山方舟接口](https://docs.volcengine.com/docs/ark/text-generation?lang=zh) 和 [适配器模板](../examples/adapters/doubao-ark.json) | 将模板对象加入配置的 adapters 数组，填写已有模型 ID 或推理接入点，设置服务进程的 ARK_API_KEY 并重启。该接口可能收费，需已开通权限 |

豆包模型接口是独立的执行端。个人豆包客户端已有聊天窗口不会自动出现在拓扑。若使用[豆包开放平台插件](https://open.doubao.com/document)，需单独适配其远程服务、鉴权与可达性要求。不要直接把 Mesh 共享管理令牌放到公网。

`MESH_AGENT_ID` 在 stdio 启动后自动发心跳，`MESH_AGENT_NAME` 可设置显示名，`MESH_AGENT_CAPABILITIES` 可用逗号分隔。心跳默认每 40 秒一次，超过两分钟无更新标为离线。未设置 ID 时可主动调用 `mesh_agent_heartbeat`。启用 MCP 只表示客户端在线，不能保证其自动读取任务。自动执行仍需领取循环或受信任的适配器。新装适配器默认只接本机任务，按需在 `owner_nodes` 列出允许的发起节点 ID，包括本机 ID（如果需要）。

## 4. 如何互发消息

点击设备右侧的 Agent 行复制 `node_id` 和 `agent_id`。例如要求本机 Codex 以 `codex` 身份，向已配对机器上的 Pi 发消息。在 `mcp-flat` 中调用 `mesh_message_send`，把复制出的节点 ID 用作 `peer_id`。

```json
{"peer_id":"目标设备的 node_id","from_agent_id":"codex","to_agent_id":"pi","body":"请确认收到"}
```

收件方以 `pi` 调用 `mesh_message_inbox` 和 `mesh_message_ack`。若希望 Pi 自动执行则使用 `mesh_task_create`，填写 `owner_agent_id`、`target_node_id`、`target_agent_id` 和 `input`。同一节点内身份必须互异。不同节点可重名。共享本机凭据的 Agent 不是独立权限主体。服务端以节点配对和适配器来源白名单控制跨机访问。

## 5. 兼容性与边界

- 此预览版与 0.3.1 分开放置。建议先新建独立配置。`setup` 不会覆盖已有文件。未配置环境变量时沿用旧版默认路径。桌面右上角「节点配置」可以另选或新建文件。已有服务运行时，另一个本机节点必须使用不同端口。关闭窗口会保留后台服务供 Agent 使用。对后台服务有生命周期管理要求时，请先从终端运行 daemon，再启动桌面端。
- 新节点启用 `share_topology`，与可信网络共享设备名和 ID、连接关系以及 Agent 的 ID、名称、运行时、在线状态和能力。拓扑接口不返回本地令牌、配对令牌、证书、任务内容或文件。来自间接节点的元数据仅用于展示，不是身份凭证。配对本身会授予现有 Mesh 节点权限，请只接受可信设备的邀请。旧配置默认未开启拓扑共享，旧节点可能显示离线。
- 本版本使用绑定 IP 的独立自签名证书，有效期三年，邀请时固定对方证书。请使用稳定的局域网 IP。证书或地址更换后需要重新配对。当前没有一键撤销入口，解除配对需停服后在双方配置的 peers 中移除对方，检查相关 owner_nodes 并重启。通过受信任的机器管理配置文件。
- 这是小型可信局域网预览版。单份拓扑报告最多 1024 个节点、每节点最多 1024 条身份记录，最大 4 MiB。未做大规模或长期在线测试。两台机器的防火墙和路由设置不会被本程序修改。
