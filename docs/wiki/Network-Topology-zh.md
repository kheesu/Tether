# 网络拓扑与数据路径

> 🌐 [English](Network-Topology.md) · **简体中文**

本页展示 Tether 从客户端到各节点的端到端网络架构、各类连接的传输与认证方式、hub 反向代理与 WebSocket 桥接机制、桌面端本地代理和跨节点委派链路，适合需要规划网络防火墙、排查连接问题或理解内部通信的读者。

## 端到端拓扑

所有客户端都只和入口 hub 通信，节点不对外开放监听端口。无论节点位于本机、SSH 远端、WSL、Windows 还是 NAT 后的反向接入机器，最终都在 hub 与节点之间承载同一套 HTTP/2（h2c）通道。

```mermaid
flowchart LR
    subgraph Clients["客户端"]
        Web["浏览器 (Web UI)"]
        Android["安卓客户端"]
        Desktop["桌面端 (本地代理 127.0.0.1:47801)"]
    end

    Proxy["HTTPS 反代 / 隧道（Tailscale Serve · Cloudflare Tunnel · Caddy）"]
    Hub["入口 hub (tether-hub)：127.0.0.1:47900 · admin.sock"]

    subgraph Nodes["节点 (tether-node)"]
        Local["本机节点：attach ⇄ run/node.sock"]
        SSH["SSH 节点 (Linux/macOS)：ssh stdio ⇄ attach"]
        WSL["WSL 分发节点：[ssh] wsl.exe --exec attach"]
        Win["Windows 原生节点：ssh cmd/PS ⇄ attach"]
        Rev["反向节点 (NAT 后)：出站 WS /nodes-connect"]
    end

    Web -->|"HTTPS / WSS"| Proxy
    Android -->|"HTTPS / WSS"| Proxy
    Desktop -->|"HTTPS / WSS"| Proxy
    Proxy -->|"HTTP/1.1 · h2c · WS"| Hub

    Hub -->|"本机 stdio → h2c"| Local
    Hub -->|"OpenSSH stdio → h2c"| SSH
    Hub -->|"wsl.exe stdio → h2c"| WSL
    Hub -->|"OpenSSH stdio → h2c"| Win
    Rev -->|"WS → 双向 TLS 1.3 → h2c"| Hub
```

## 各类连接的传输与认证

Tether 按网络位置将连接分为客户端接入和五类节点接入，每条链路的发起方、底层传输与认证方式如下：

### 客户端 → 反代 → hub

由客户端主动发起。外网经 Tailscale Serve、Cloudflare Tunnel 或 Caddy 终结 TLS 后转发至 `127.0.0.1:47900`；本机访问也可直连 `http://localhost:47900`。常规 RPC 与服务端流使用 Connect 协议（HTTP/1.1 或 h2c 均可），双向流（终端、预览、浏览器）走 WebSocket。

- **认证**：浏览器通过 WebAuthn passkey 登录，后续携带 `tether_session` cookie（`HttpOnly; SameSite=Strict`）或 `Authorization: Bearer`；安卓与桌面端通过 P-256 设备密钥签名登录，配对时钉住 hub 公钥，每次进程首次向入口发 `tt1.` 票据前先验 `AuthService.Hello`。详细流程见 [安全模型](Security-zh.md)。

### hub → 本机节点

由 hub 主动发起（`LocalDialer`，`server/hub/nodes/dial.go`）。hub 直接拉起子进程 `tether-node attach`，`attach` 连接 `~/.tether/node/run/node.sock`（若守护进程未运行则先将其以分离进程拉起），把子进程的 stdin/stdout 桥接到该 Unix socket，hub 在这条 stdio 管道上运行 h2c 客户端。

- **认证**：依赖本机文件系统权限——节点目录为 `0700`，`run/node.sock` 权限为 `0600`，仅当前操作系统用户可连接，该通道同时带有“属主通道”标记。

### hub → SSH 节点（Linux / macOS）

由 hub 主动发起（`RemoteDialer`，`server/hub/nodes/remote.go`）。hub 调用系统 `ssh -T`（Unix 上启用 `ControlMaster=auto`、`ControlPersist=10m`，socket 位于 `<data>/ssh/<主机名哈希>`，见 `server/hub/sshx/sshx.go`）在远端执行 `<remote-dir>/bin/<build>/tether-node attach --root <remote-dir>/node`。hub 将 ssh 子进程的 stdin/stdout 封装为 `net.Conn` 并在上面跑 h2c。

- **认证**：完全复用 OpenSSH 的密钥、`ssh-agent`、`~/.ssh/config` 与远端文件权限。
- **保活与断线恢复**：h2c 空闲 10 秒发送 ping，5 秒无应答或写入超时即断开连接，hub 关闭该主机的 `ControlMaster` 后按 1 秒到 30 秒指数退避重连（连接稳定 1 分钟后重置退避，见 `server/hub/nodes/node.go`）。

### hub → WSL 分发节点

由 hub 主动发起，同样复用 `RemoteDialer` 的 stdio + h2c 链路：
- hub 在 Windows 本机时，直接运行 `wsl.exe -d <distro> --exec <remote-dir>/bin/<build>/tether-node attach --root <remote-dir>/node`（附带 `WSL_UTF8=1`）。
- 远端 Windows 机器上的 WSL，经 `ssh <host> wsl.exe -d <distro> --exec …` 启动。认证仍依赖本机权限或 OpenSSH。

### hub → Windows 原生节点

由 hub 主动发起（`server/hub/nodes/windows.go`）。安装和升级走 `sftp -b -`；运行期由 hub 经 OpenSSH 执行 `.\.tether\bin\<build>\tether-node.exe attach --root .\.tether\node`（支持 `cmd.exe`、Windows PowerShell、PowerShell 7），在 stdio 上跑 h2c。认证依赖 OpenSSH。

### 反向节点 → hub

由节点守护进程主动出站发起（`ReverseConnector`，`server/node/connect.go` 与 `server/hub/enrollment.go`），可穿透 NAT、反向代理和 Cloudflare Tunnel：

1. **握手取 challenge**：节点调用公开 RPC `NodeEnrollmentService.StartNodeConnect`，发送 `node_id`、32 字节 `client_nonce` 及本节点持有的名册声明；hub 返回一次性 `connect_id`、32 字节 `challenge`（30 秒有效）以及用 hub 私钥签名的证明。
2. **验签升级 WebSocket**：节点用钉住的入口公钥验签通过后，以节点私钥签名绑定 hub 公钥的 `tether-connect-node-v2` 消息，携带 `X-Tether-Connect-Id` 和 `X-Tether-Node-Signature` 请求 `GET /nodes-connect`；hub 原子消费 challenge 并验签通过后升级为标准 WebSocket。
3. **内层双向 TLS 1.3 + h2c**：在 WebSocket 二进制帧内再跑一层**钉住双方长期 P-256 公钥的双向 TLS 1.3**（ALPN `tether-node-h2`，15 秒握手超时），内层再承载 h2c 服务端，由 hub 的 `ReverseDialer` 作为 h2c 客户端复用所有节点 RPC。
4. **保活**：hub 侧 h2c 保持 10 秒空闲 ping / 5 秒超时，节点侧另加每 30 秒一次 `ws.Ping`（10 秒超时），可避免 Cloudflare 等代理约 100 秒空闲断连。

## 按路径前缀反向代理与三条 WebSocket 双向流

hub 不为节点 API 编写逐个方法转发代码，而是在 `server/hub/nodes/registry.go` 中将 `/nodes/{node}/<procedure>` 统一路由到目标节点。

### HTTP / Connect 反向代理

客户端为每个节点构造 base URL 为 `/nodes/{node}` 的 Connect transport。hub 收到请求后按 `{node}` 找到对应的在线 `Node`，剥掉 `/nodes/{node}` 前缀，直接经该节点的 h2c 连接原样转发，不解码消息体。节点上的普通 HTTP 端点（`/attachments` 上传附件、`/raw` 原始文件、`/media` 图片预览）也走同一前缀。

在代理边界，hub 会拒绝客户端访问内部和敏感系统过程（返回 `403`），并在请求转发前剥离 `Authorization` / `Cookie`、在响应侧添加安全隔离头，详见 [安全模型](Security-zh.md)。

### 三条 WebSocket 双向流桥接

浏览器（以及通过标准 WebSocket 接入的安卓/桌面端）无法直接发起 Connect HTTP/2 双向流，因此 hub 在 `/nodes/{node}/` 路由中截获三条带 `Upgrade: websocket` 的过程路径，将其桥接到节点的 h2c 双向流：

| 过程路径（位于 `/nodes/{node}` 下） | 消息类型 | 用途 | 源码 |
|---|---|---|---|
| `/tether.node.v1.TerminalService/AttachTerminal` | `AttachTerminalRequest` / `AttachTerminalResponse` | PTY 终端与智能体原生 TUI 的实时输入输出与 resize | `server/hub/nodes/terminal.go` |
| `/tether.node.v1.PreviewService/Dial` | `DialRequest` / `DialResponse` | 将远端节点 `127.0.0.1:<port>` 的开发服务器字节流隧道映射到客户端本机同号端口，支持 `close_write` 半关闭 | `server/hub/nodes/preview.go` |
| `/tether.node.v1.BrowserService/AttachTab` | `AttachTabRequest` / `AttachTabResponse` | 节点托管无头浏览器的画面帧串流与键鼠/触控输入 | `server/hub/nodes/browser.go` |

三条隧道共用同一套桥接约定：
- **Origin 校验与帧格式**：仅允许与请求 `Host` 同源或命中 hub `--origin` 列表的来源；取消默认 32 KiB 帧大小限制（`SetReadLimit(-1)`）；每条二进制 WebSocket 帧对应一条未加额外封包的 protobuf 消息。
- **关闭码约定**：`1000` 为正常结束；`1003` 为帧无法解成预期 protobuf 消息；`4400`（参数/前提错误，如端口未监听）、`4401`（未认证）、`4403`（无权限）、`4404`（终端或节点不存在）表示不可重试错误，客户端收到后停止重连；其余传输或瞬态错误返回 `1011`。

## 事件流

客户端全局只向 hub 打开一条服务端流 `tether.hub.v1.EventService/Watch`，随请求带上入口游标和各节点的 `{boot, seq}` 游标。hub 自身只缓存入口级事件（节点上下线、配对、注册请求、名册变动），同时为每个在线节点向节点侧另开一条 `node.v1.EventService/Watch`，把节点事件包装成 `node_event` 转发给客户端，空闲时每 10 秒发送一次 `heartbeat`。游标续传、回放窗口与分级重拉详见 [事件与同步](Event-Sync-zh.md)。

## 桌面端 47801 本地代理

桌面端（`desktop-go/internal/proxy/proxy.go`、`upstream.go`）内嵌同一份 Web 前端，并在 loopback 上启动本地 HTTP 服务，WebView 直接加载该本地地址：

- **端口策略**：优先绑定 `127.0.0.1:47801`（保持固定的 origin 以持久化 Web 端 `localStorage` 设置），若 `47801` 已被占用则自动退回随机可用端口，不会启动失败。
- **窗口隔离**：校验每个请求的 `Host` 必须等于自身监听地址，存在 `Origin` 头时必须等于自身 `http://127.0.0.1:<port>`，否则返回 `403`，阻断 DNS rebinding 与跨站访问。
- **三项职责**：
  1. 提供内嵌的 Web 静态资源。
  2. 提供 `/_desktop/*` 控制接口（模式切换、standalone 内置 hub 启停、设备密钥签名、原生通知与角标、本机预览端口转发等），所有调用必须携带每次启动随机生成的请求头 `X-Tether-Desktop-Secret`。
  3. 将 `/tether.*` 和 `/nodes/*`（含三条 WebSocket）反向代理到当前入口，自动注入本地保存的 `tt1.` 票据、剥离响应中的 `Set-Cookie` 与 `X-Tether-Token`（续期票据由代理拦截保存），并在多入口模式下负责 `Hello` 验签与故障切换。

桌面端还内置了预览端口转发器（`desktop-go/internal/forward`）：打开开发服务器预览时在客户端本机监听同号 `127.0.0.1:<port>`（占用即报错、不换端口，以保持 CORS / OAuth 回调一致），每条本地 TCP 连接打开一条到 hub 的 `PreviewService/Dial` WebSocket 隧道。

## 智能体跨节点委派数据路径

智能体会话可经节点注入的 CLI 或内置 MCP server 把子任务委派给另一台机器上的智能体。整条链路走节点私有的智能体编排 socket、节点与入口之间的控制桥（`SystemService.OpenControlBridge`）以及 hub 的桥接转发（`server/node/orch_http.go`、`server/node/bridge.go`、`server/hub/orch.go`）：

```mermaid
sequenceDiagram
    participant Agent as 源节点智能体进程
    participant SrcNode as 源节点 (tether-node)
    participant Hub as 入口 hub (tether-hub)
    participant DstNode as 目标节点 (tether-node)

    Note over SrcNode,Hub: 节点上线时 hub 已主动打开 SystemService.OpenControlBridge 双向流

    Agent->>SrcNode: POST /internal/orch/{method}（经 orch/s.sock，带 Bearer HMAC token）
    SrcNode->>SrcNode: 校验 HMAC token（会话 ID + 跳数）与跳数上限 MaxCrossNodeHops (1)
    SrcNode->>Hub: 在控制桥双向流发送 OpenControlBridgeResponse {call_id, method, payload}
    Note over SrcNode: 多入口时按最近 hello 顺序尝试；遇 Unavailable 自动换下一个入口
    Hub->>Hub: handleBridgeCall 路由方法并检查跳数上限
    Hub->>DstNode: 经目标节点 h2c 调用 Connect RPC（CreateSession / SendMessage / WatchSession 等）
    DstNode-->>Hub: RPC 响应
    Hub-->>SrcNode: 在控制桥流发回 BridgeReply {call_id, payload / error}
    SrcNode-->>Agent: 返回 JSON 响应
```

如果目标节点暂时不在当前入口的注册表中（如正在重连），hub 的 `bridgeNodeClient` 会把 `NotFound` 转为可重试的 `Unavailable`，使上层节点可以切换另一条入口控制桥，或让 watch 投递留在重试窗口内而不误判目标永久消失。委派协议、watch 回调与权限映射详见 [多智能体编排](Orchestration-zh.md)。

## 端口与 Socket 速查表

下表列出 Tether 运行期涉及的所有默认 TCP 端口与 Unix socket：

| 地址 / 路径 | 所属进程 | 监听方式 | 说明 |
|---|---|---|---|
| `127.0.0.1:47900` | `tether-hub`（hub） | TCP loopback | hub 默认 Web UI 与 API 端口，可通过 `--listen` 修改（`server/cmd/tether-hub/main.go`） |
| `127.0.0.1:47910` | 桌面端 standalone 内置 hub | TCP loopback（可选 `0.0.0.0`） | 桌面端单机模式内置 hub 默认端口，可在设置中调整，被占时顺延探测（`desktop-go/internal/store/store.go`） |
| `127.0.0.1:47801` | 桌面端本地代理 | TCP loopback | 桌面端 WebView 本地代理默认端口，被占时自动退回随机端口（`desktop-go/internal/desktop/desktop.go`） |
| `127.0.0.1:5733` | Vite 开发服务器 | TCP loopback | 仅开发期 `make dev-web` 使用，代理 `/tether.hub.v1.` 和 `/nodes/` 到 `47900`（`web/vite.config.ts`） |
| `127.0.0.1:<port>` | 桌面端 / 安卓预览转发器 | TCP loopback | 预览远端开发服务器时按需监听的同号端口，经 `PreviewService/Dial` 隧道转发 |
| `~/.tether/hub/admin.sock` | `tether-hub`（hub） | Unix socket | 属主管理通道，位于 `0700` 数据目录内，挂载 `DeviceService` 与 `NodeService`（`server/hub/hub.go`） |
| `~/.tether/hub/ssh/<主机名哈希>` | OpenSSH 客户端 | Unix socket | SSH `ControlMaster` 复用 socket，Windows 上不创建（`server/hub/sshx/sshx.go`） |
| `~/.tether/node/run/node.sock` | `tether-node` | Unix socket（`0600`） | 节点属主通道（h2c），供 `attach`、`stop`、`admin` 使用，`Shutdown` 仅认此通道（`server/node/daemon.go`） |
| `~/.tether/node/orch/s.sock` | `tether-node` | Unix socket（`0600`） | 智能体编排通道（h2c），仅挂载 `POST /internal/orch/{method}`，供沙箱内智能体使用（`server/node/daemon.go`） |
| `~/.tether/node/run/tmux.sock` | `tmux`（由节点管理） | Unix socket | 主机有 `tmux` 时用于持久化终端会话的专用 socket（`server/node/node.go`） |
