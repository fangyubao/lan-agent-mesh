# 文件浏览器

在 MeshDesk 的网络拓扑里单击一台设备，或点击顶部的「文件浏览器」。左侧切换文件来源。文件列表中单击目录进入，用「上一级」或「根目录」返回。单击文件可以只读预览不超过 256 KiB 的 UTF-8 文本。每页显示 250 项。

![三节点测试中从 A 查看 C 的聊天共享](files.png)

## 选择设备、Agent 和聊天

- **设备文件**。选本机时显示当前 Windows 用户可以访问的固定磁盘、可移动磁盘、本机可读的 MCP 目录和手动添加的文件夹。选远端时仅显示它单独授权给本机的设备级文件夹。
- **本机 Agent 标签**。选择 Agent 后，第二层列出它参与的 Mesh 聊天。聊天按 ID 区分，重名时可悬停查看。只有宿主中的私有聊天记录时，这里不会自动产生聊天标签。
- **聊天标签**。选择聊天后，左侧切换本机和对方设备，查看同一聊天在不同设备上的共享目录。新建聊天、修改共享或恢复在线后可点击「刷新」。间接可见的设备需先直接配对。

## 授权与撤销

1. 两端启动 Preview 3 服务并完成配对。升级时先停止旧后台服务，关闭 MeshDesk 窗口后服务可能仍在运行。
2. 选本机。要共享到某场聊天，先点本机 Agent 和聊天标签。要跨聊天共享，请选「设备文件」。
3. 点击「共享文件夹」，选择允许访问的设备及一个专用目录。默认「仅本机」。再授权另一台设备时重复添加。聊天共享只允许已配对的参与设备。
4. 在对方的浏览器中选来源设备，切到相应的设备或聊天标签。暂停或结束聊天会阻止远端继续访问该聊天目录。点击本机根目录中的「取消共享」可撤销对应授权，保留源文件。

每条授权包含该目录下的子目录、文件名和可预览文本。请避免选择包含隐私材料或密钥的目录。服务拒绝直接共享磁盘根目录、当前配置文件所在的祖先目录及与节点状态目录重叠的目录。授权记录保存在节点状态目录的 `browser-shares` 子目录，随节点数据一起备份。

配对凭据识别设备。Agent ID 与聊天用于限定共享范围，共用同一节点凭据的程序之间没有独立的用户权限隔离。撤销只影响后续访问。原有 MCP 共享、需审批的文件传输和浏览器授权相互独立。此版本没有远程执行、编辑、删除或任意文件下载功能。

## Linux 与命令行

Linux x64 下载 [服务程序](https://github.com/fangyubao/lan-agent-mesh/releases/download/v0.4.0-preview.3/mesh-daemon-linux-amd64)，执行 `chmod +x mesh-daemon-linux-amd64`。按照[配对指南](NETWORK.md)启动并配对。使用相同的 `MESH_CONFIG`，在另一个终端运行以下命令。请将示例节点、目录和 ID 换为实际值。

```bash
mesh=./mesh-daemon-linux-amd64
"$mesh" topology -json
"$mesh" files threads
echo '{"op":"add","root":"/home/me/share","peer_id":"node-b"}' | "$mesh" files
echo '{"op":"add","root":"/home/me/review","peer_id":"node-b","agent_id":"pi","thread_id":"thread-id"}' | "$mesh" files
echo '{"op":"list","node_id":"node-b"}' | "$mesh" files
echo '{"op":"list","node_id":"node-b","id":"share-id","path":"docs"}' | "$mesh" files
echo '{"op":"read","node_id":"node-b","id":"share-id","path":"docs/guide.md"}' | "$mesh" files
echo '{"op":"remove","id":"local-share-id"}' | "$mesh" files
```

列出本机共享时省略 `node_id`。查询聊天目录时每次同时携带本机 `agent_id` 和 `thread_id`。列表返回 `more` 时可将 `offset` 增加 250。添加或撤销只通过本机客户端写入本机授权记录。
