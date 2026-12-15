# 验证记录

## MeshDesk 0.4.1 剪贴板

运行 `.\scripts\test-clipboard.ps1`。测试线程短暂占用 Windows 剪贴板，在锁定期间复现旧版 WPF 报错 0x800401D0。验证 0.4.1 的邀请窗口在失败时保持打开，原文完整且已选中，可继续重试。用模拟写入验证短暂占用后恢复、持续占用超时、窗口关闭时取消重试及界面响应。测试不读取剪贴板内容。检查安装程序内的三个 Windows 程序与测试构建一致。服务和 MCP 版本保持 0.4.0。

## 0.4.0 窗口和进程

在 Windows 使用 `python scripts/test-window.py` 启动独立的临时节点，向真实窗口发送关闭消息。确认窗口保持可见并最小化、节点仍响应查询。恢复后通过 Windows UI 自动化调用「彻底退出」，验证自启服务释放端口、独立启动的服务仍可用。强制结束测试窗口时，自启服务也会随控制管道关闭。未将任务管理器中的具体分组作为自动化断言。

## 0.4.0 文件浏览器

Windows x64，Go 1.24.4。运行 `go test -count=1 ./...`、`go vet ./...` 和 `python scripts/test-topology.py`。同机三个 HTTPS 节点、六个 MCP 测试身份、两场聊天。覆盖设备与聊天目录隔离、第三台设备无权访问、非参与 Agent、中文子目录和文本、越界路径、二进制与超限文件拒绝、暂停与恢复、取消共享后拒绝读取及保留原文件。通过 WPF 离屏渲染检查了本机和远端界面。未逐项手工点击文件选择器。Linux x64 交叉编译，未在独立 Linux 主机实跑此版本。

## Windows x64 安装程序

使用 NSIS 3.13 将 0.4.0 的三个 Windows 程序封装为离线安装包。通过 `scripts/test-installer.ps1` 实测静默安装、程序哈希、开始菜单、卸载登记、模拟文件被占用、同版本原位重装、已安装客户端的 MCP 调用和心跳、卸载及快捷方式清理。未测试跨版本升级或手工点击安装向导。

## MeshDesk Preview 2 项目接入

2026-12-14，Windows x64，配套服务版本 0.4.0-preview.1。测试使用临时节点和独立配置，未改用户真实项目与已有宿主设置。

| 测试 | 结果 |
|---|---|
| 从 MeshDesk 导出同一份接入提示词，实际执行其中命令 | 通过，中文、空格和英文单引号路径均可用，提示词没有配置令牌 |
| 节点不匹配 | 拒绝写入项目 |
| Codex 首次安装、再次执行 | 创建项目配置，重复执行内容和身份不变 |
| 复用已有用户配置 | 保留原文件，返回 merge_required |
| 创建配置但未运行 MCP | 无代理身份误报在线 |
| 隔离的 Codex app-server 加载可信测试项目 | 发现 35 个工具，mesh_node_info 和 mesh_agents_list 核对通过 |
| Claude Code、Cursor | 只验证项目 JSON 文件结构，未运行真实宿主 |
| WorkBuddy | 验证通用配置返回值，未安装到真实宿主 |
| 没有同目录客户端 | 已授权的 GitHub CLI 下载发布包，二次哈希校验后安装。第二次复用缓存 |
| Go 单元与集成测试、go vet | 通过 |

可复现步骤为 `python scripts/test-connect.py`。在正式版使用随包助手追加 `--download`，可验证通过 HTTPS 下载独立客户端及缓存复用，无需 GitHub CLI。测试运行的是同一份导出提示词的命令，未直接操作用户剪贴板，也未让大模型自行决定如何执行提示词。项目设置生效取决于宿主是否信任该项目及是否支持热重载。

## 配套服务 0.4.0-preview.1 与设备拓扑

2026-12-14。Windows x64 使用 Go 1.24.4 和 .NET Framework 编译。Linux x64 程序交叉编译后上传至 lg（Rocky Linux 8.10）实跑。

- `go test -count=1 ./...`、`go vet ./...`、`go test -race -count=1 ./...` 通过。原有 Node SDK 回归套件对新 Windows 程序调用全部 35 个 MCP 工具通过。设备管理使用独立的本机管理 API，未新增 MCP 管理权限。
- `python scripts/test-topology.py` 验证三台回环 HTTPS 服务，六个 stdio 客户端身份。覆盖邀请作废、重复配对、自己配对、一次性邀请、同名跨节点身份、间接可见、无配对拒绝、离线收敛、重启恢复和 3 × 2 通信。Windows 可附加截图输出路径作为参数。
- Windows 实机运行两个节点，lg 实机运行一个节点。lg 执行 `setup`、`daemon`、`device invite` 和 `topology`，Windows 使用 `device add` 加入。Lab 和 lg 分别通过 Workstation 看到彼此。lg 显示 peer_poll。Workstation 的三个测试身份向 lg 的两个测试身份各发送一条消息，远程收件箱断言各三条，反向发消息成功。配对、拓扑、收件箱和临时环境清理命令均退出 0。远端测试服务已停止，临时目录和邀请已清理。
- [实测拓扑画面](topology.png) 通过真实 WPF 界面渲染。配对通过 CLI 完成，未逐项手工点击桌面弹窗。六个身份用于验证路由，没有调用 WorkBuddy 或豆包模型，没有安装生产服务。没有验证其他系统桌面端、自动穿透多跳执行或大规模并发。
