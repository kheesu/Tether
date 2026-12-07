# 常见问题与排错

> 🌐 [English](FAQ.md) · **简体中文**

本页汇总从入门到运维最常遇到的问题，按场景分成四个部分，可以直接按症状查找。

---

## 一、入门与隐私

### Tether 收费吗？需要填 API Key 吗？

**不收费，也不需要往 Tether 里填 API Key。**

- Tether 是自托管的开源软件（AGPL-3.0 协议），没有订阅费，也不提供任何中转代理或付费额度。
- 它直接调用你机器上已经装好的官方智能体 CLI（`claude`、`codex`、`agy`、`opencode`、`copilot`）。你在终端里用什么账号登录、配了什么订阅或 API Key，Tether 就沿用那一套，模型费用只由各家 AI 厂商按你自己的账号计费。

### 我的代码和对话会上传到第三方吗？

**Tether 本身没有任何官方云端服务器，也不做遥测上报。**

- **数据落盘位置**：你的代码留在各自节点机器的硬盘上；对话历史、附件、审阅基线和本地用量记录保存在节点本地数据库（`~/.tether/node/state.db`）；已配对设备和名册保存在你自己的 Hub（`~/.tether/hub/hub.db`）。
- **与外部模型厂商的通信**：真正把代码上下文和对话发往模型服务商的，是你选择的智能体 CLI 本身（例如 `claude` 连接 Anthropic、`codex` 连接 OpenAI 等），数据边界与你在终端里直接运行这些 CLI 完全一致。
- **远程访问链路**：如果通过 Tailscale Serve 访问 Hub，流量只在你自己的 Tailscale 私网内传输；如果通过 Cloudflare Tunnel，HTTPS 流量会经由 Cloudflare 边缘节点转发（如希望完全不经第三方边缘，优先使用 Tailscale Serve 或自备 VPS + Caddy）。

### 为什么新会话里找不到我已安装的 Claude / Codex 等智能体？

节点默认按命令名在 `PATH` 里查找 `claude`、`codex`、`agy`、`opencode`、`copilot`。启动时节点会自动读取一次你的交互式登录 shell 的 `PATH`（Windows 上读取系统与用户注册表 `Path`；WSL 里优先使用 Linux 侧路径而非 `/mnt/c/...`）。如果依然找不到，按下面四步逐一排查：

1. **装完 CLI 才打开节点**：打开 **设置 → 智能体**，选中对应机器后点 **「重新探测」**。这一步会重新读取登录 shell / 注册表里的 `PATH` 并重新扫描，不用重启节点。
2. **`PATH` 写在非标准配置里或 shell 启动太慢**：在 macOS / Linux 上，节点启动登录 shell 读取 `PATH` 有 5 秒超时限制。如果 `nvm`、`fnm`、`~/.local/bin` 或 Homebrew 的路径不在 `$SHELL` 的常规启动脚本里，或者 shell 启动耗时超过 5 秒，节点就扫不到。
3. **手动指定绝对路径（最稳妥）**：在终端执行 `which claude`（Windows 用 `where.exe claude`）查出完整路径，打开 **设置 → 智能体**，填到对应智能体的 **「可执行文件」** 输入框里并保存，节点会立即校验并重新探测。
4. **检查是否被停用**：确认该智能体在 **设置 → 智能体** 中没有被手动关闭开关。

---

## 二、登录、配对与多端

### 为什么用 `http://127.0.0.1:47900` 打开网页无法登录？

浏览器登录依赖 WebAuthn（passkey），而浏览器安全规范不允许把 passkey 绑定到纯 IP 地址上（包括 `127.0.0.1`、`[::1]` 和局域网 IP），只认域名或本机例外 `localhost`。

**解决方法**：
- **本机访问**：把地址栏里的 `127.0.0.1` 改成 `localhost`，打开 `http://localhost:47900`（桌面端单机衍生 Web 默认是 `http://localhost:47910`）。
- **远程或局域网访问**：不要用 `http://<IP>:47900`，请通过 Tailscale Serve、Cloudflare Tunnel 或 Caddy 配好 HTTPS 域名，并把该地址写进 `tether-hub --origin`，详见 [部署与运维](Deployment-zh.md)。
- 如果浏览器提示版本过旧，请升级到 Chrome 132+、Safari 18.4+ 或其他支持现代 WebAuthn JSON 接口的浏览器。

### 出门在外，手机怎么连回家里的电脑？

有两种常见做法，都不需要家里有公网 IP：

- **最推荐（Tailscale 私网）**：在家里常开的电脑（或云服务器）和手机上都装好 Tailscale 并登录同一账号，按 [快速开始](Getting-Started-zh.md) 的 Tailscale 最小步骤用 `tailscale serve --bg http://127.0.0.1:47900` 开启私网 HTTPS，把地址填进安卓端即可。
- **公网域名（Cloudflare Tunnel）**：在家里机器跑 `cloudflared` 把 `127.0.0.1:47900` 映射到自己的 HTTPS 域名，手机不用开 VPN 也能连。详见 [部署与运维](Deployment-zh.md)。

安卓端不依赖 Google 推送服务（GMS），通过前台服务保活连接，出门锁屏也能实时收到审批和完成通知。

### 配对码过期了，或者已配对的旧手机丢了怎么办？

- **配对码过期**：6 位验证码有效期为 3 分钟。过期后在新设备上重新点一次配对，生成新的 6 位码再批准即可。
- **移除丢失或不再使用的设备**：
  - 在任意已登录客户端打开 **设置 → 设备**，找到对应设备直接移除；
  - 或者在 Hub 所在机器终端运行：

```bash
tether-hub devices            # 查看已配对设备列表和 ID
tether-hub revoke <设备ID>     # 立即吊销该设备并使其在所有入口下线
```

如果是多入口部署，设备吊销会写入名册并自动同步到全部入口。详见 [安全模型](Security-zh.md) 和 [多入口与容灾](Multi-Entry-zh.md)。

---

## 三、节点与运行异常

### 节点显示离线怎么排查？

先打开左侧栏的 **「机器节点」** 或 **设置 → 机器**，节点卡片下方会直接显示 Hub 记录的最近一次连接错误信息。再按接入类型逐项排查：

1. **本机节点**：
   - 查看节点日志 `~/.tether/node/node.log`（桌面端单机模式在应用数据目录下的 `standalone-node/node.log`），看守护进程是否报错。
   - 确认启动 `tether-hub` 时没有加 `--no-local-node`，且同目录或 `--node-bin` 指定的 `tether-node` 文件存在并有执行权限。
2. **SSH / WSL 节点**：
   - 在运行 Hub 的机器上直接执行 `ssh <目标主机>`，验证能否免密登录且不会卡在交互提示（首次连接主机指纹确认、密码输入或双因素提示都会让自动连接失败）。
   - 检查 Hub 机器的 `dist/` 目录下是否有对应目标系统架构的 `tether-node_<os>_<arch>` 文件。
   - 登录到目标机器查看 `~/.tether/node/node.log`。
3. **反向节点（`tether-node join` / `serve`）**：
   - 登录到节点机器，检查 `tether-node serve` 进程是否在运行（Linux systemd 用户服务可执行 `systemctl --user status tether-node.service` 和 `journalctl --user -u tether-node.service -n 50`）。
   - 在节点机器上用 `curl -I <入口 HTTPS 地址>` 确认网络能到达入口（若入口走 Tailscale，节点也必须在同一个 tailnet 里）。
   - 确认这个节点没有在其他入口的名册里被移除——被名册移除的反向节点会自动停止所有反向连接。

### 节点旁边显示「待更新」是什么意思？需要我手动重启吗？

**不需要手动重启。**

每台节点连上 Hub 时会上报当前运行的 `tether-node` 版本号和构建哈希：
- 当 Hub 发现自己手里的节点程序更新（正式版之间**只升不降**，开发版则按哈希对比），但该节点上**此刻正有会话在运行轮次**，Hub 不会强行打断正在干活的智能体，而是先挂一个 **「待更新」** 徽章继续沿用旧程序。
- 一旦该节点最后一个运行中的轮次结束（或会话被删除），Hub 会立即自动替它升级替换，期间状态会短暂显示「更新节点程序 …」。

如果你想让它马上更新，只需要等当前对话答完，或者手动停止正在运行的轮次即可。

### OpenCode 探测超时（45 秒）是怎么回事？

节点探测 OpenCode、Antigravity、GitHub Copilot 等 ACP 智能体时，单次探测超时上限为 45 秒（OpenCode 会启动 `opencode acp` 打开临时会话拉取模型列表）。

在 Linux 机器上，OpenCode 探测卡住直到超时，常见原因是系统的 **inotify 实例数上限（`fs.inotify.max_user_instances`）被占满**——同一台机器同时跑多个编码智能体、开发服务器或文件监听工具时，默认 `128` 的上限很容易耗尽。

**排查与修复**：

```bash
# 1. 查看当前上限
sysctl fs.inotify.max_user_instances

# 2. 临时调大（立即生效）
sudo sysctl -w fs.inotify.max_user_instances=1024

# 3. 写入配置使其重启后依然生效
echo 'fs.inotify.max_user_instances=1024' | sudo tee /etc/sysctl.d/99-tether-inotify.conf
sudo sysctl --system
```

改完后，在 **设置 → 智能体** 点 **「重新探测」** 即可。另外，会话空闲（无运行中轮次、无后台任务且无活动）30 分钟后，节点会自动关闭闲置的智能体子进程以释放内存和 inotify 实例，下次发消息时再自动恢复。

---

## 四、桌面端与应急运维

### 桌面端 47801 端口被占用会起不来吗？有什么副作用？

**不会起不来，但会让本机界面偏好暂时重置。**

桌面端启动时，会在本机 `127.0.0.1:47801` 起一个本地代理服务给窗口里的 WebView 加载界面。如果 `47801` 已被别的程序占用，桌面端会自动退回到随机端口继续正常启动。

- **副作用**：界面来源从 `http://127.0.0.1:47801` 变成 `http://127.0.0.1:<随机端口>`。因为浏览器本地存储按来源隔离，存在里面的主题配色、分屏布局、窗格记忆等前端偏好会暂时读不到，看起来像被重置了。**登录状态和已保存的 Hub 列表不受影响**（它们存在应用数据目录的配置文件和设备密钥里）。
- **解决方法**：关闭占用 `47801` 端口的程序（例如另一个运行中的 Tether 桌面版），再彻底退出并重新打开桌面端，原有界面偏好就会自动回来。

### Hub 和节点的日志、数据目录分别在哪？

| 组件 / 部署方式 | 默认数据目录 | 日志位置 / 查看方式 |
|---|---|---|
| 独立部署 Hub（macOS `launchd`） | `~/.tether/hub` | `~/Library/Logs/tether-hub.log` |
| 独立部署 Hub（Linux `systemd`） | `~/.tether/hub` | `journalctl --user -u tether-hub.service -f` |
| 节点守护进程（本机 / SSH / 反向） | `~/.tether/node` | `~/.tether/node/node.log` |
| 反向节点（Linux `systemd`） | `~/.tether/node` | `journalctl --user -u tether-node.service -f`（同时参考 `~/.tether/node/node.log`） |
| 桌面端（macOS） | `~/Library/Application Support/io.github.kheesu.tether.desktop` | 单机模式节点日志：`.../standalone-node/node.log` |
| 桌面端（Windows） | `%APPDATA%\io.github.kheesu.tether.desktop` | 单机模式节点日志：`...\standalone-node\node.log` |
| 桌面端（Linux） | `$XDG_DATA_HOME/io.github.kheesu.tether.desktop`（默认 `~/.local/share/io.github.kheesu.tether.desktop`） | 单机模式节点日志：`.../standalone-node/node.log` |

> [!TIP]
> 桌面端单机模式的 Hub 数据放在应用数据目录下的 `standalone-hub/`，与独立命令行部署的 `~/.tether/hub` 彼此隔离。

### Hub 挂了连不上网页，怎么直接操作节点上正在跑的会话？

Hub 宕机或网络中断时，各台机器上的 `tether-node` 守护进程和里面的智能体依然在运行。你可以直接 SSH 登录到节点机器，用应急命令 `tether-node admin` 直连本机通道 `~/.tether/node/run/node.sock`，完全不经过 Hub 查看进度、批准卡住的操作、继续发消息或取消当前轮次：

```bash
# 1. 列出当前节点上的所有会话（ID、状态、智能体、标题）
tether-node admin sessions

# 2. 查看某个会话最近的 30 条记录（会话名可省略 sessions/ 前缀）
tether-node admin show --last 30 <session>

# 3. 列出所有正在等待批准或提问的条目（会打印会话名、条目 ID 和可用选项 ID）
tether-node admin prompts

# 4. 回答某条待处理请求（--option 省略时默认允许/提交，提问类可附 --text）
tether-node admin answer --option <选项ID> <session> <条目ID>
tether-node admin answer --text "同意，按方案 A 执行" <session> <条目ID>

# 5. 向会话发一条新消息
tether-node admin send --text "先跑一遍单元测试" <session>

# 6. 取消某个会话正在运行的当前轮次
tether-node admin cancel <session>
```

补充说明：
- 如果节点不是装在默认 `~/.tether/node`（例如桌面端单机模式的 `standalone-node`），在 `admin` 后面加 `--root <目录>`，如 `tether-node admin --root /path/to/node sessions`。
- `tether-node admin` 不会自动拉起未运行的守护进程；如果守护进程本身已经退出，请先查 `node.log`。
- 需要彻底停掉节点守护进程及其下所有智能体时，运行 `tether-node stop`（同样支持 `--root`）。
