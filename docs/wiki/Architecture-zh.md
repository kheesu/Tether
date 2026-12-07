# 架构总览

> 🌐 [English](Architecture.md) · **简体中文**

本页介绍 Tether 的进程划分、契约与路由机制、显示模型归一化、仓库目录布局、关键设计决策以及扩展接口与模块边界，适合准备阅读或修改 Tether 源码的开发者。

## 进程划分

Tether 由三类角色组成：常驻对外的 **hub（`tether-hub`）**、每台机器上的守护进程 **节点（`tether-node`）**，以及只与 hub 通信的 **三种客户端**。

![Tether 系统架构](../assets/arch-zh.svg)

```mermaid
flowchart TB
    subgraph Clients["客户端（只连 hub）"]
        Web["Web 浏览器 (web/)"]
        Desktop["桌面端：MyGo (desktop-go/)"]
        Android["Android 原生端 (android/)"]
    end

    subgraph Entry["常开入口机器"]
        Hub["hub: tether-hub (127.0.0.1:47900)"]
        AdminSock["管理通道 admin.sock"]
        LocalNode["本机节点: tether-node"]
        Hub -->|"LocalDialer: attach stdio (h2c)"| LocalNode
        Hub --- AdminSock
    end

    subgraph Remotes["远端机器"]
        SSHNode["SSH / WSL / Windows 节点: tether-node"]
        RevNode["反向节点: tether-node serve"]
    end

    Web -->|"HTTPS: Connect + 3 条 WS"| Hub
    Desktop -->|"47801 本地代理 → hub / 进程内 hub"| Hub
    Android -->|"HTTPS: Connect binary + WS"| Hub

    Hub -->|"RemoteDialer: ssh / wsl.exe → attach (h2c)"| SSHNode
    RevNode -->|"出站 WS /nodes-connect + 内层双向 TLS 1.3 + h2c"| Hub
```

- **hub（`tether-hub`）**：对外唯一入口，默认监听 `127.0.0.1:47900`（外网靠反向代理或隧道提供 HTTPS）。负责身份密钥、设备授权与票据、多入口名册、内嵌静态 Web、节点监督与代理、事件流转发、跨节点委派桥和用量汇总；hub 本身不直接运行编码智能体，纯入口部署可通过 `--no-local-node` 关闭本机节点。详见 [部署与运维](Deployment-zh.md) 与 [多入口与容灾](Multi-Entry-zh.md)。
- **节点（`tether-node`）**：每台运行智能体的机器一个守护进程，不对外监听 TCP 端口，只暴露本机属主通道 `run/node.sock` 与智能体编排通道 `orch/s.sock`。负责智能体进程、PTY/tmux/ConPTY 终端、文件、审阅基线、Git/worktree、端口与预览、托管浏览器和主机遥测。详见 [节点内部机制](Node-Internals-zh.md) 与 [节点工作台服务](Node-Services-zh.md)。
- **三种客户端**：
  - **Web（`web/`）**：React 19 + Vite + Tailwind v4 + zustand，构建产物 `server/hub/webui/dist` 通过 `-tags embedweb` 内嵌进 hub，也被桌面端复用。
  - **桌面端（`desktop-go/`，MyGo）**：在本地 `127.0.0.1:47801`（被占用时回退随机端口）起代理并加载同一份 Web 资源，standalone 模式在进程内直接运行 hub（仅附带 `tether-node` 二进制）。
  - **Android（`android/`）**：Kotlin + Jetpack Compose 原生客户端，无 GMS 依赖，后台由前台服务维持事件流并推送通知。详见 [客户端内部实现](Client-Internals-zh.md)。

## 契约与代码生成

所有跨进程接口以 `proto/` 下的 Protobuf 为单一事实来源，通过 Connect 协议承载，生成代码提交入库且禁止手改。

### 三个 Protobuf 包

| 包名 | 路径 | 职责与核心服务 |
|---|---|---|
| `tether.hub.v1` | `proto/tether/hub/v1/` | hub 自身 API：`AuthService`、`NodeEnrollmentService`、`DeviceService`、`NodeService`、`EntryService`、`EventService`、`OrchestrationService`、`UsageService` |
| `tether.node.v1` | `proto/tether/node/v1/` | 节点 API（13 个服务）及时间线归一化模型 `item.proto`，包括工作区、会话、智能体、终端、文件、审阅、Git、端口、预览、托管浏览器、系统、用量与节点事件流 |
| `tether.roster.v1` | `proto/tether/roster/v1/` | 多入口与节点共享的签名名册数据结构（`Signed`、`Statement`、`Epoch`/`Add`/`Remove`、`Member`、`Role`）与跨入口会话票据 `Ticket`（`tt1.`） |

### Connect 协议与三条 WebSocket 隧道

- **常规 RPC**：采用 Connect 协议（Go 端为 `connectrpc.com/connect/v2`），unary 与 server-streaming 在 HTTP/1.1 上即可工作，穿透隧道与反向代理无障碍。Web 默认 JSON 编码便于调试，Android 使用 Protobuf 二进制编码。
- **hub 到节点链路**：跑在 stdio 管道或出站 WebSocket 内层双向 TLS 1.3 之上的 HTTP/2（h2c），天然支持双向流。
- **浏览器到 hub 的双向流例外**：浏览器无法直接发 HTTP/2 双向流，因此 hub 在以下三个过程路径上接受 WebSocket 升级（每条二进制帧即为一条 Protobuf 消息，复用同一套 proto 定义），再桥接到节点的双向流：
  1. `/nodes/{node}/tether.node.v1.TerminalService/AttachTerminal`
  2. `/nodes/{node}/tether.node.v1.PreviewService/Dial`
  3. `/nodes/{node}/tether.node.v1.BrowserService/AttachTab`

### 代码生成与兼容性检查

- 执行 `make gen`（运行 `buf lint` + `buf generate`，配置文件为 `buf.yaml` 与 `buf.gen.yaml`）会生成：
  - Go 服务端/客户端与 Connect 桩代码：`server/gen/`（`protoc-gen-go` + `protoc-gen-connect-go`）
  - TypeScript 类型与服务描述符：`packages/proto-ts/src/gen/`（`protoc-gen-es`）
- Android 端不提交生成代码，由 `android/` 的 Gradle protobuf 插件在构建时直接从仓库根目录的 `proto/` 生成 `java-lite`、`kotlin-lite` 与 `connect-kotlin` 代码。
- `buf.yaml` 启用了 `STANDARD` lint 与 `FILE` 级 breaking 检查：修改契约只能编辑 `proto/` 并重新运行 `make gen`，不得破坏已有字段编号、类型或文件级 wire 兼容性。

## 按路径前缀路由

hub 对节点 API 采用无解码反向代理，因此向 `tether.node.v1` 新增 RPC 或字段时无需修改 hub 路由代码。

- **前缀剥离与透传**：`server/hub/nodes/registry.go` 挂载在 `/nodes/` 下，将 `/nodes/{node}/<procedure>` 中的 `/nodes/{node}` 剥离后，通过对应 `Node` 的 h2c `RoundTripper` 原样转发到节点（`FlushInterval: -1`，兼容流式响应）。节点的非 RPC HTTP 端点（`/raw`、`/media`、`/attachments`）也经同一前缀透传。
- **客户端寻址**：客户端为每个节点构造 base URL 为 `/nodes/{node}` 的 Connect transport（Web 见 `web/src/rpc/client.ts`），资源全局键为 `(节点 ID, 节点内资源名)`。
- **信任边界与 403 拦截**：代理层在 `isProxyForbidden` 中对外一律返回 `403 Forbidden`，禁止外部客户端触达：
  - `internal/*`（节点编排内部路由）
  - `SystemService/Shutdown`
  - `SystemService/OpenControlBridge`
  - `SystemService/SyncRoster`
  - `SystemService/InstallBuild`
- **凭据剥离与响应隔离**：转发到任意节点前，hub 强制删除请求头 `Authorization` 与 `Cookie`；节点响应返回前，hub 删除 `Set-Cookie` 与 `X-Tether-Token`，并强制覆写 `X-Content-Type-Options: nosniff`、`Content-Security-Policy: sandbox; ...` 与 `Cross-Origin-Resource-Policy: same-origin`。详见 [安全模型](Security-zh.md)。

## 显示模型在节点端归一化

各编码智能体的原始协议差异全部消化在节点驱动层，统一转换为 `proto/tether/node/v1/item.proto` 定义的时间线条目，客户端只做薄渲染。

- **单一时间线模型 `Item`**：每条记录带有会话内唯一 `id`、所属 `turn`、创建时间、可选的原生子代理归属 `parent_tool_id`，以及 11 种 `body` 之一：
  - 对话与思考：`UserMessage`（含附件与委派回调 `WatchCallback`）、`AssistantText`（流式标记与计划标记）、`Reasoning`（流式结束后节点补算思考时长 `duration`）。
  - 工具与决策：`ToolCall`（按 `ToolKind` 归类为 shell / read / edit / search / fetch / task / skill / other，可选 `ShellDetail`、`FileChangesDetail`、`SubagentDetail`）、`Prompt`（工具批准、提问卡片、计划确认）。
  - 辅助与轮次收口：`TodoList`、`Notice`、`TurnEnd`（轮次结果、耗时、token、费用与吞吐）。
  - 讨论室专用：`DiscussionEntry`、`DiscussionProgress`、`DiscussionGraph`。
- **增量合批与游标一致性**：
  - 节点对流式文本和工具输出先缓存 50 ms，按 item 合并为一条 `ItemDelta` 推送，遇到非 delta 事件或外部请求时立即刷出以保持与快照顺序一致。
  - 每个会话维护单调递增的 `rev`；节点维护节点级 `node_seq` 与每次启动随机生成的 `boot`。客户端发现会话 `rev` 断档时只重拉该会话，节点流续不上时只重拉该节点。详见 [事件与状态同步](Event-Sync-zh.md)。

## 仓库目录布局

本节按仓库实际目录结构列出各顶层目录与 `server/` 下核心包的职责。

### 顶层目录

| 目录 | 职责 |
|---|---|
| `proto/` | buf 模块根，定义 `tether.hub.v1`、`tether.node.v1`、`tether.roster.v1` 全部契约 |
| `server/` | Go 模块（`github.com/kheesu/tether/server`），包含 hub、node 守护进程、驱动层、共享内部包与生成的 Go 桩代码 |
| `web/` | React + Vite + Tailwind v4 Web 前端（fork 自 t3code `v0.0.22`，保留 UI 原语，重写全部业务），构建输出到 `server/hub/webui/dist` |
| `packages/proto-ts/` | `make gen` 生成的 TypeScript Protobuf / Connect 代码包 |
| `android/` | Kotlin + Jetpack Compose 原生安卓客户端（单 `app` 模块，包名 `io.github.kheesu.tether`，minSdk 31） |
| `desktop-go/` | 桌面端（MyGo，独立 Go 模块），提供 47801 本地代理、进程内 standalone hub 与系统托盘 |
| `deploy/` | macOS launchd、Linux systemd 用户级服务模板与反代/隧道部署说明 |
| `docs/` | 设计文档、专题规范与本套 wiki 源文件（`docs/wiki/`） |

### `server/` 核心包

| 包路径 | 职责 |
|---|---|
| `server/cmd/tether-hub/` | hub 入口与运维子命令（`approve`/`deny`/`pairings`/`devices`/`revoke`/`backup`/`restore`/`entry join`/`roster reset`） |
| `server/cmd/tether-node/` | 节点守护进程入口（`serve`/`join`/`attach`/`stop`/`admin`）、编排 CLI（`nodes`/`delegate`/`thread`/`discuss`）与内置 `mcp` server |
| `server/hub/` | hub 核心组装（`hub.go`）、事件转发（`events.go`）、节点注册入网（`enrollment.go`）、名册管理与入口间同步（`roster.go`、`entry.go`、`entry_sync.go`）、跨节点委派与交接（`orch.go`）、用量汇总（`usage.go`）、加密备份（`backup.go`）及端到端测试与假 CLI（`testdata/`） |
| `server/hub/auth/` | P-256 身份密钥、`Hello` 签名、配对审批、WebAuthn passkey、设备密钥登录与 `tt1.` 票据签发校验 |
| `server/hub/nodes/` | 节点注册表与 `/nodes/` 反向代理（`registry.go`）、连接监督与构建替换（`node.go`）、三类 `Dialer`（`dial.go`、`remote.go`、`reverse.go`）、Windows 探测与 SFTP 引导（`winprobe.go`、`windows.go`）以及三条 WS 桥（`terminal.go`、`preview.go`、`browser.go`） |
| `server/hub/sshx/` | 系统 OpenSSH 命令包装、POSIX/SFTP 引号转义与 ControlMaster 复用 |
| `server/hub/store/` | hub 的 SQLite 持久化层（`hub.db`） |
| `server/hub/webui/` | `-tags embedweb` 内嵌 Web 构建产物并提供静态服务 |
| `server/node/` | 节点守护进程生命周期（`daemon.go`、`node.go`、`builds.go`）、反向入网与连接器（`join.go`、`connect.go`、`roster.go`）、应急 CLI（`admin_cli.go`）、控制桥与编排 HTTP 端点（`bridge.go`、`orch_http.go`）、主机遥测（`health*.go`）、订阅额度（`rate_limits.go`）、脚本清单（`scripts.go`）及各 Connect 服务薄封装（`svc_*.go`） |
| `server/node/session/` | 会话 actor 与生命周期管理、原生会话导入、排队插话、fork/rewind、watch 订阅，以及 `discussion/` 多智能体讨论室 Starlark 引擎 |
| `server/node/driver/` | 驱动抽象与 `claude/`、`codex/`、`acp/` 实现，外加 `rpc/`、`proc/`、`diff/`、`elicitation/` 共享辅助包 |
| `server/node/terminal/` | Unix PTY（含 tmux 持久化）、Windows ConPTY、shell 探测、OSC 状态扫描与脚本变量展开 |
| `server/node/files/` | `os.Root` 沙箱文件读写、模糊搜索、内容检索、`ReadExternalFile`、`/raw`、`/media` 与 `/attachments` |
| `server/node/review/` | 独立于 git 暂存区的按目录审阅基线引擎（git 模式与快照模式）与内容寻址 blob 存储 |
| `server/node/git/` | 基于节点本机 git CLI 的状态、diff、日志、分支、暂存/提交/推送与 worktree 管理 |
| `server/node/ports/` | 跨平台开发服务器监听端口扫描、HTML 探测命名与进程终止 |
| `server/node/browser/` | 托管无头 Chromium 进程管理、单连接 CDP 客户端、帧串流与页内 DOM 批注脚本 |
| `server/node/store/` | 节点的 SQLite 持久化层（`state.db`） |
| `server/internal/` | 跨 hub/node 复用的无业务耦合基础设施：`buildid`、`eventlog`、`ids`、`nodeauth`（加密与内层双向 TLS）、`orch`（编排 JSON 协议）、`pricing`、`roster`（名册集合求值）、`shellro`（只读 shell 判定）、`sysproc`（文件锁、Unix 进程组与 Windows 作业对象）、`version` |
| `server/gen/` | `make gen` 生成的 Go Protobuf 与 Connect 代码 |

## 关键设计决策摘要

以下 10 条核心决策构成了 Tether 的架构基础：

1. **后端 Go、Web TypeScript、Android Kotlin**：hub 与 node 均为 `CGO_ENABLED=0` 静态二进制，远端机器零运行时依赖，一条命令交叉编译六平台产物（`linux`/`darwin`/`windows` × `amd64`/`arm64`）；只有 TS SDK 的智能体可通过轻量 ACP sidecar 接入。
2. **Protobuf 单一契约 + Connect 协议**：三端同源生成；常规接口走 Connect（HTTP/1.1 友好），浏览器侧的终端、预览端口隧道、托管浏览器三条双向流通过 hub WebSocket 承载原始 Protobuf 帧，不另造私有帧协议。
3. **按路径前缀路由**：hub 剥离 `/nodes/{node}` 后直接透传，不解包业务消息体，避免路由层随节点 RPC 膨胀；事件流由 hub 包装为 `NodeEvent` 分发。
4. **节点端归一化显示模型**：智能体协议版本细节留在节点驱动层，输出统一为 `item.proto`；客户端专注渲染与交互。
5. **统一 h2c 承载的节点连接**：本机（`LocalDialer`）与远端 SSH/WSL/原生 Windows（`RemoteDialer`）统一经 `tether-node attach` 的 stdio 跑 h2c（不要求远端开端口或端口转发）；NAT 后机器则通过 `ReverseDialer` 经出站 WebSocket `/nodes-connect` 内嵌钉住公钥的双向 TLS 1.3 承载同一套 h2c。详见 [网络拓扑](Network-Topology-zh.md)。
6. **不可变版本化构建与无感替换**：节点二进制按内容哈希安装到 `bin/<build>/`；发布版之间只升不降，开发构建按哈希替换；有进行中轮次时推迟到最后一条轮次结束再替换；本机/SSH 节点 `Shutdown` 后重新 `attach`，反向节点经 `InstallBuild` 推送并原地切换；旧构建由守护进程启动时自行清理。
7. **会话存活与恢复**：结构化驱动持久化 `native_handle`，节点重启后用各 CLI 原生恢复机制续接；Unix 节点安装 tmux 时，终端运行在专用 tmux socket 下，可跨守护进程升级存活。
8. **身份钉扎与跨入口票据授权**：hub 持有 P-256 身份密钥，浏览器用 passkey（依赖 HTTPS secure context），桌面与安卓用设备密钥并钉扎入口公钥；登录后颁发 `tt1.` 签名票据，同一名册内各入口通用。详见 [安全模型](Security-zh.md)。
9. **Web 前端复用 t3code 设计系统、重写业务层**：基于 t3code `v0.0.22` 保留 `components/ui` 原语与 CSS token 结构，彻底重写业务组件以直接消费 `packages/proto-ts` 契约，并替换全部品牌资源。
10. **桌面端采用 MyGo（`desktop-go/`）**：不捆绑 Chromium 以控制安装包体积；本地 `47801` 代理复用同一份 Web 前端与 `/_desktop/*` 控制接口。直接引用 `server` 模块在进程内运行 standalone hub（只需附带 `tether-node`），数据目录沿用 `io.github.kheesu.tether.desktop`（兼容早期桌面版本），支持全平台 `CGO_ENABLED=0` 交叉编译。

## 扩展接口与模块边界

Tether 在核心路径上保持了清晰的扩展边界，便于接入新智能体、新传输方式或其他客户端能力：

- **智能体驱动与可选能力接口（`server/node/driver/driver.go`）**：
  - 核心接口 `Driver`（`Agent`、`Probe`、`Start`、`Interactive`）与 `Conn`（`Events`、`Err`、`Send`、`Interrupt`、`Answer`、`Apply`、`Close`），目前由 `claude`、`codex`、`acp` 三种驱动实现，新增智能体只需实现接口或注册 ACP 项。
  - `Driver` 可选扩展接口：`Importer`（原生会话列举与导入）、`RateLimitReader`（账号订阅额度读取）。
  - `Conn` 可选能力接口（会话层按类型断言启用）：`Tasks`（后台任务控制与输出）、`Steerer`（轮次中插话）、`WatchReceiver`（运行中直收监控回调，供讨论室驱动参与者）、`Forker`（原生分叉）、`Rollbacker`（原生回退）。详见 [智能体驱动层](Agent-Drivers-zh.md)。
- **节点传输抽象（`server/hub/nodes/dial.go`）**：`Dialer` 接口（`Dial`、`Transport`、`Reset`）将连接方式与监督/代理/事件解耦，现有 `LocalDialer`、`RemoteDialer`、`ReverseDialer` 三种实现，预留未来接入其他传输通道的扩展位。
- **尚未抽象为独立接口、但保持清晰边界的模块**：登录认证方式（passkey / 设备密钥 / `admin.sock`）、客户端通知（完全从事件流状态派生）、终端持久化后端（当前为 tmux，保留扩展其他复用器的落点）以及 Web 侧命令面板、设置分区与多智能体选择器结构。
