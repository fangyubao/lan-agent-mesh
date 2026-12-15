# 设备和 Agent 管理

Windows x64 可[下载离线安装程序](https://github.com/fangyubao/lan-agent-mesh/releases/download/v0.4.1/LAN-Agent-Mesh-0.4.1-win-x64-Setup.exe)，或使用便携版的 `dist/MeshDesk.exe`。它是本机 WPF 程序，与旁边的 `mesh-daemon-windows-amd64.exe` 配套使用，依赖系统的 .NET Framework 4.8。Linux x64 使用 `dist/mesh-daemon-linux-amd64`。设备管理、MCP 和原有 REST/CLI 都连接本机服务。

![实测拓扑](topology.png)

截图来自同一台 Windows 主机上独立运行的三个测试节点，Agent 名称为测试身份。

[按设备和聊天浏览共享文件夹](FILES.md)

如果出现「剪贴板暂时不可用」，请保留当前邀请窗口，等待其他应用释放剪贴板后点击「重试复制」或按 Ctrl+C。复制失败不会重新签发邀请。邀请过期时才需要再次生成。

## 1. 在第一台机器上创建节点

**Windows 桌面**。从开始菜单打开 LAN Agent Mesh。便携版用户解压整个目录后双击 `dist/MeshDesk.exe`。没有配置时选择本机实际的局域网 IP，填设备名和未被占用的端口。程序生成 HTTPS 证书并启动本机服务。127.0.0.1 仅适合本机测试。不要选择 VPN 虚拟地址或容器网卡。创建后点击「邀请设备」，通过可信渠道传给第二台设备。邀请串包含临时授权信息，十分钟有效，限一台设备。重新生成后前一串失效。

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
# 便携版使用 .\dist\mesh-daemon-windows-amd64.exe
$mesh = "$env:LOCALAPPDATA\Programs\LAN Agent Mesh\mesh-daemon-windows-amd64.exe"
$env:MESH_CONFIG = "$env:APPDATA\LANAgentMesh\mesh04.json"
& $mesh setup -ip 192.168.3.74 -name Workstation -port 47831
& $mesh daemon
```

第二个终端执行以下命令。运行 `device add` 后粘贴邀请串，再按回车。命令行参数中不用填写密钥。

```powershell
# 便携版使用 .\dist\mesh-daemon-windows-amd64.exe
$mesh = "$env:LOCALAPPDATA\Programs\LAN Agent Mesh\mesh-daemon-windows-amd64.exe"
$env:MESH_CONFIG = "$env:APPDATA\LANAgentMesh\mesh04.json"
& $mesh device add
& $mesh topology
& $mesh topology -json
.\dist\MeshDesk.exe
```

Linux 同样提供 `device add`、`topology` 和 `topology -json`。添加成功后两端自动更新配置文件，无需重启。首轮同步一般需要几秒。接入第三台电脑时重新生成邀请，选择任意已配对且可访问的节点。网络内每一跳都需要支持并启用拓扑共享。节点每 3 秒交换视图，直接邻居约 12 秒无更新会显示离线，更远的路径逐跳收敛。图中连接线显示已学习的邻接关系，CLI 显示从本机选取的路径。间接可见仅用于发现，任务、消息、文件操作仍需直接配对。群聊由发起节点与各参与节点配对即可。

## 3. 在一台设备接入三个 Agent

### 把一段提示词发到目标项目

1. 保持本机节点运行。在拓扑里单击本机，点击「接入本机 Agent」。桌面会自动复制一段提示词。若剪贴板被其他程序占用，可在预览中再次复制。无需事先填 ID 或选择模型。
2. 将整段提示词发到**这台 Windows 电脑上需要联通的项目聊天**。目标 Agent 需要能够运行本机命令、配置项目 MCP。它先复用现有连接。若项目尚未接入，执行提示词内的 `MeshConnect.exe` 命令，将 HOST 换成实际宿主短名。
3. 宿主加载 MCP 后，要求它调用 `mesh_node_info` 核对节点、`mesh_agents_list` 确认本项目的身份在线。桌面会在下次刷新时显示。只生成文件不会产生心跳。需要重新载入的客户端要在载入后才能通过验证。

每个宿主复用本机服务。接入助手根据节点、项目绝对路径和宿主短名生成稳定 ID。同一项目、同一宿主的多个窗口会共用身份。不同项目使用不同身份。默认显示名包含宿主短名和项目文件夹名，配对网络能看到这个名称。提示词包含本机程序路径、配置路径和节点 ID，不含令牌和私钥。仅发送到可信的本机项目，切勿将本机 MCP 配置提交到共享仓库。

| 目标 | 首次连接 | 重复接入 |
|---|---|---|
| Codex | 在项目下创建 `.codex/config.toml`，宿主需信任该项目 | 相同文件保留原样 |
| Claude Code | 创建项目 `.mcp.json` | 已有配置由目标 Agent 合并 |
| Cursor | 创建项目 `.cursor/mcp.json` | 已有配置由目标 Agent 合并 |
| WorkBuddy 等 | 用输出的 `mcpServers.lan_mesh` 配置[自定义连接器](https://www.workbuddy.cn/docs/workbuddy/From-Beginner-to-Expert-Guide/Function-Description/Connector) | 由宿主管理，取决于其项目配置权限 |
| 豆包模型 | 使用 [火山方舟接口](https://docs.volcengine.com/docs/ark/text-generation?lang=zh) 和 [适配器模板](../examples/adapters/doubao-ark.json) | 需要模型 API 权限，可能收费 |

接入助手只创建缺失的配置。已有文件内容不同时返回 `merge_required`，由收到提示词的 Agent 保留现有内容并合并。通用宿主返回 `host_setup_required`。若缺少命令执行权限、仅能全局安装或宿主不支持 MCP，请以实际反馈为准。

### 安装与校验

安装程序会把三个程序安装到 `%LOCALAPPDATA%\Programs\LAN Agent Mesh`，并创建开始菜单入口。安装时无需联网。首次启动后再配置设备。安装版不会移动便携版文件，已指向便携版的 MCP 项目如要切换，请更新客户端路径。

重装或卸载前，请确认任务已结束，点击「彻底退出」并关闭使用该客户端的 Agent。如果使用独立服务或旧版桌面端，请另外停止安装目录下的 `mesh-daemon-windows-amd64.exe`。在 Windows 设置的“已安装的应用”中卸载 LAN Agent Mesh 会保留节点数据及项目 MCP 配置。自动部署可使用安装程序的 `/S` 参数，静默安装不会自动启动程序。

便携版请将 `MeshDesk.exe`、`MeshConnect.exe` 和 `mesh-daemon-windows-amd64.exe` 保持在同一目录。优先复用本机客户端，无需联网。若执行提示词时客户端已缺失，接入助手会检查用户缓存，再通过 HTTPS 从 GitHub 的 `v0.4.1` 发布页获取独立的 `mesh-daemon-windows-amd64.exe`。只有 SHA-256 与构建助手时固定的客户端摘要一致，才会安装到当前用户缓存。无需 GitHub CLI。下载失败时可重新运行离线安装程序或恢复完整便携包。不要把访问凭据粘贴到聊天。

接入助手不创建第二个节点，必须能够访问发出提示词的本机配置和正在运行的服务。若换到另一台电脑，请用「邀请设备」和「添加设备」。宿主程序本身需已安装，提示词安装的是项目的 Mesh 接入能力。

豆包模型接口是独立的执行端。个人豆包客户端已有聊天窗口不会自动出现在拓扑。若使用[豆包开放平台插件](https://open.doubao.com/document)，需单独适配其远程服务、鉴权与可达性要求。不要直接把 Mesh 共享管理令牌放到公网。

`MESH_AGENT_ID` 在 stdio 启动后自动发心跳，`MESH_AGENT_NAME` 可设置显示名，`MESH_AGENT_CAPABILITIES` 可用逗号分隔。心跳默认每 40 秒一次，超过两分钟无更新标为离线。未设置 ID 时可主动调用 `mesh_agent_heartbeat`。启用 MCP 只表示客户端在线，不能保证其自动读取任务。自动执行仍需领取循环或受信任的适配器。新装适配器默认只接本机任务，按需在 `owner_nodes` 列出允许的发起节点 ID，包括本机 ID（如果需要）。

## 4. 如何互发消息

点击设备右侧的 Agent 行复制 `node_id` 和 `agent_id`。例如要求本机 Codex 以 `codex` 身份，向已配对机器上的 Pi 发消息。在 `mcp-flat` 中调用 `mesh_message_send`，把复制出的节点 ID 用作 `peer_id`。

```json
{"peer_id":"目标设备的 node_id","from_agent_id":"codex","to_agent_id":"pi","body":"请确认收到"}
```

收件方以 `pi` 调用 `mesh_message_inbox` 和 `mesh_message_ack`。若希望 Pi 自动执行则使用 `mesh_task_create`，填写 `owner_agent_id`、`target_node_id`、`target_agent_id` 和 `input`。同一节点内身份必须互异。不同节点可重名。共享本机凭据的 Agent 不是独立权限主体。服务端以节点配对和适配器来源白名单控制跨机访问。

## 5. 兼容性与边界

- 升级时请为旧版本保留配置备份。建议先新建独立配置。`setup` 不会覆盖已有文件。未配置环境变量时沿用旧版默认路径。桌面右上角「节点配置」可以另选或新建文件。已有服务运行时，另一个本机节点必须使用不同端口。点击 × 将窗口最小化到任务栏。点击「彻底退出」会关闭当前窗口并停止它启动的服务。需要独立运行服务时，请先从终端运行 daemon，再启动桌面端。
- 新节点启用 `share_topology`，与可信网络共享设备名和 ID、连接关系以及 Agent 的 ID、名称、运行时、在线状态和能力。拓扑接口不返回本地令牌、配对令牌、证书、任务内容或文件。来自间接节点的元数据仅用于展示，不是身份凭证。配对本身会授予现有 Mesh 节点权限，请只接受可信设备的邀请。旧配置默认未开启拓扑共享，旧节点可能显示离线。
- 本版本使用绑定 IP 的独立自签名证书，有效期三年，邀请时固定对方证书。请使用稳定的局域网 IP。证书或地址更换后需要重新配对。当前没有一键撤销入口，解除配对需停服后在双方配置的 peers 中移除对方，检查相关 owner_nodes 并重启。通过受信任的机器管理配置文件。
- 适用于小型可信局域网。单份拓扑报告最多 1024 个节点、每节点最多 1024 条身份记录，最大 4 MiB。未做大规模或长期在线测试。两台机器的防火墙和路由设置不会被本程序修改。
