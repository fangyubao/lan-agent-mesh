# LAN Agent Mesh 0.3.1 验证记录

2026-12-14 · Windows x64 与 lg（Rocky Linux 8.10 x86_64） · 本地 Go 1.24.4，远端 Node.js 22.14 和 Python 3.11。通过 Remote Device Agent 的 SSH/SFTP 会话部署临时测试环境，使用独立令牌、临时证书、真实 Python 回显进程以及 MCP SDK。没有连接真实模型账户或执行生产任务。

## 两轮跨设备复测

Windows 可以主动连接 Linux。Linux 对 Windows 测试端口的直连探测分别在 4 秒和 3 秒超时。Linux 的 `mesh.peers.list` 显示 `peer_poll`。没有修改防火墙或网络设置。Windows 客户端通过 stdio 访问本机，通过 Streamable HTTP 访问 Linux。两端工具名称一致，未认证的 Linux MCP 请求返回 401。

| 操作 | 第一轮 | 第二轮 |
|---|---|---|
| Windows 离线时 Linux 创建会话 | 1.613 秒，返回会话和邀请失败节点 | 1.632 秒，返回会话和邀请失败节点 |
| Windows 重新上线后同步丢失的邀请 | 成功 | 成功 |
| Windows 保存任务，Linux 自动接单 | 完成，attempt 1 | 完成，attempt 1 |
| Linux 保存任务，Windows 自动接单 | 完成，attempt 1 | 完成，attempt 1 |
| Windows 创建及结束会话 | 155 / 119 毫秒 | 74 / 66 毫秒 |
| Linux 创建及结束会话 | 163 / 144 毫秒 | 134 / 96 毫秒 |
| 双向会话、确认、中文消息 | 通过 | 通过 |
| Windows 服务重启、轮询恢复并查到任务完成 | 通过 | 通过 |
| Windows 下载 Linux 文件，审批前拒绝、审批后校验 | 通过 | 通过 |

第二轮还在 Linux 等待会话新消息期间并发发起 5 次状态查询，收到消息并完成确认。两端 SQLite `PRAGMA quick_check` 均为 `ok`。文件为 17,408 字节，SHA-256 为 `17c12123341a97fb85c5ac6403fe5c860af2c9b574c917a43bd619b05fe942ec`。

旧版在同类网络下曾出现 60 秒客户端超时，以及 Windows 保存的任务等候 16.5 秒仍未领取。新版 1.5 秒上限针对通知阶段，表中的创建用时包括客户端、网络及存储。离线邀请恢复依赖重新连通后的列表同步。文件传输仍需要接收端直连来源端。以上为两轮功能验证，未做高并发、长时间断网和生产压力测试。

## 自动化验证

| 执行位置 | 命令 | 结果 |
|---|---|---|
| Windows · daemon | `go test -count=1 ./...`、`go vet ./...`、`go mod verify`、`go test -race -count=1 ./...` | 全部通过 |
| Windows · mcp | `npm run build`、`node test/mesh.mjs` | 构建通过。首次测试在节点 C 重启时 Windows 拒绝绑定临时端口，重新运行完整测试后 35 个工具全部通过，退出码 0 |
| Windows | `python scripts/demo.py`、`python scripts/smoke-three-nodes.py` | 通过 |
| lg | `./mesh -version`、`python3 scripts/demo.py`、`python3 scripts/smoke-three-nodes.py` | 0.3.1，全部退出码 0 |
| lg · mcp | `node test/mesh.mjs` | 全部 35 个工具通过，退出码 0 |

各端的 35 工具回归分别使用同机三进程。跨设备范围见上表。新增的 `daemon/internal/server/poll_test.go` 覆盖并发邀请、单向 HTTPS 配对、路由隔离、拒绝未认证轮询及越权读取、重复领取冲突和取消后禁止自动重发。两端临时服务均已停止，远端临时目录、测试令牌与私钥均已清理。远端执行的二进制与 `dist/SHA256SUMS` 一致。
