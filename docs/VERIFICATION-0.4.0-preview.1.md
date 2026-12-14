# 0.4.0-preview.1 验证记录

2026-12-14。Windows x64 使用 Go 1.24.4 和 .NET Framework 编译。Linux x64 程序交叉编译后上传至 lg（Rocky Linux 8.10，192.168.1.126）实跑。

- `go test -count=1 ./...`、`go vet ./...`、`go test -race -count=1 ./...` 通过。原有 Node SDK 回归套件对新 Windows 程序调用全部 35 个 MCP 工具通过。设备管理使用独立的本机管理 API，未新增 MCP 管理权限。
- `python scripts/test-topology.py` 验证三台回环 HTTPS 服务，六个 stdio 客户端身份。覆盖邀请作废、重复配对、自己配对、一次性邀请、同名跨节点身份、间接可见、无配对拒绝、离线收敛、重启恢复和 3 × 2 通信。Windows 可附加截图输出路径作为参数。
- Windows 实机运行两个节点，lg 实机运行一个节点。lg 执行 `setup`、`daemon`、`device invite` 和 `topology`，Windows 使用 `device add` 加入。Lab 和 lg 分别通过 Workstation 看到彼此。lg 显示 peer_poll。Workstation 的三个测试身份向 lg 的两个测试身份各发送一条消息，远程收件箱断言各三条，反向发消息成功。配对、拓扑、收件箱和临时环境清理命令均退出 0。远端测试服务已停止，临时目录和邀请已清理。
- [实测拓扑画面](topology.png) 通过真实 WPF 界面渲染。配对通过 CLI 完成，未逐项手工点击桌面弹窗。六个身份用于验证路由，没有调用 WorkBuddy 或豆包模型，没有安装生产服务。没有验证其他系统桌面端、自动穿透多跳执行或大规模并发。
