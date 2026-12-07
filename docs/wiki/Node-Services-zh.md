# 节点工作台服务

> 🌐 [English](Node-Services.md) · **简体中文**

本页列出 `proto/tether/node/v1/*.proto` 定义的全部节点服务，并逐一拆解节点为客户端提供的工作台能力——文件、项目知识、审阅基线、Git 与 worktree、端口发现、预览隧道、托管浏览器、主机遥测、用量与订阅额度、项目脚本，以及节点上的非 RPC HTTP 端点。适合查阅节点 API 契约或修改对应服务的开发者。

## 节点服务总览

节点 `n.Handler()`（`server/node/node.go`）在属主通道和反向连接上挂载以下全部 14 个 `tether.node.v1` 服务，客户端通过 `/nodes/{node}/<procedure>` 访问：

| 服务 | Proto 文件 | 核心职责 | 详述位置 |
|---|---|---|---|
| `FileService` | `file.proto` | 工作区目录浏览、读写、文件/内容搜索与工作区外智能体文件读写 | 本页下文 |
| `KnowledgeService` | `knowledge.proto` | 工作区笔记、项目待办、`.tether/plans/` 计划文件与原生智能体记忆发现 | 本页下文 |
| `ReviewService` | `review.proto` | 独立于 git 暂存区的按目录审阅基线与接受/拒绝 | 本页下文 |
| `GitService` | `git.proto` | Git 状态、diff、提交历史、分支、暂存提交推送与 worktree | 本页下文 |
| `PortService` | `port.proto` | 按需发现节点本机开发服务器监听端口与终止进程 | 本页下文 |
| `PreviewService` | `preview.proto` | 经 WebSocket 的本机回环端口 TCP 隧道与可选批注脚本注入 | 本页下文 |
| `BrowserService` | `browser.proto` | 节点托管无头 Chromium 标签、CDP 帧串流与 DOM 批注截图 | 本页下文 |
| `SystemService` | `system.proto` | 节点信息、配置、主机健康遥测、控制桥、名册同步、关停与热更 | 本页遥测节 / [节点内部机制](Node-Internals-zh.md) |
| `UsageService` | `usage.proto` | 每轮 token/费用记录查询与智能体订阅额度窗口 | 本页下文 |
| `WorkspaceService` | `workspace.proto` | 工作区增删改查、目录浏览建目录与三层项目脚本合并 | 本页脚本节 |
| `TerminalService` | `terminal.proto` | PTY/tmux/ConPTY 终端管理、shell 探测与双向附着 | [节点内部机制](Node-Internals-zh.md) |
| `SessionService` | `session.proto` | 会话生命周期、排队插话、任务、分叉回退、导入、编排与讨论室 | [节点内部机制](Node-Internals-zh.md) / [多智能体编排](Orchestration-zh.md) / [讨论室](Discussion-Rooms-zh.md) |
| `AgentService` | `agent.proto` | 列举节点上可用的编码智能体及探测到的模型、模式与选项 | [智能体驱动层](Agent-Drivers-zh.md) |
| `EventService` | `event.proto` | 节点级 `Watch` 实时事件流（带 `boot` 与 `node_seq` 游标） | [事件与状态同步](Event-Sync-zh.md) |

> **路径统一约定**：节点返回的所有绝对路径与相对路径均使用正斜杠（Windows 写作 `C:/Users/...`），入参同时兼容正反斜杠。

## 文件服务（`FileService`）

`FileService`（`server/node/svc_files.go`、`server/node/files/`）为工作台和内置编辑器提供安全的工作区文件访问，所有工作区路径均通过 Go `os.Root` 打开，符号链接也无法越出工作区边界。

| RPC | 作用与关键约束 |
|---|---|
| `ListDirectory` | 列出目录内容（目录在前、忽略大小写排序），单目录最多返回 5000 项（超出置 `truncated`），并标注符号链接与 git 忽略状态 |
| `ReadFile` | 读取文件内容与 MIME 类型；文本上限 1 MiB（超出置 `truncated`），非截断文本附带小写十六进制 `sha256`；二进制文件不返正文，由客户端走 `/raw` |
| `WriteFile` | 覆盖或新建 UTF-8 文本文件，经 `review.WriteFile` 与审阅基线联动；支持 `expected_sha256` 乐观锁（不匹配返回 `FAILED_PRECONDITION`，`force=true` 跳过），临时文件写完后原子改名并失效文件搜索索引 |
| `SearchFiles` | 模糊匹配工作区内文件与目录路径（跳过 git 忽略项），返回字符字节偏移供高亮，默认上限 50 条 |
| `SearchContent` | 全文内容搜索，支持正则、区分大小写、整词匹配与 `include_glob`/`exclude_glob` 过滤，跳过二进制、超过 1 MiB 及 git 忽略文件，默认上限 500 处匹配 |
| `ReadExternalFile` | 只读预览工作区外的文件（如智能体写进 `~/.claude/plans` 或 `/tmp` 的计划和报告），限 1 MiB，文本文件附带小写十六进制 `sha256` |
| `WriteExternalFile` | 覆盖或新建智能体目录（`~/.claude`、`~/.codex`、`~/.gemini`、`~/.agents`、`~/.config/opencode`）下的 UTF-8 文本文件，复用凭据黑名单与 `expected_sha256` 乐观锁（为空时要求文件尚不存在并自动建目录），临时文件原子改名 |

`ReadExternalFile` 与 `WriteExternalFile` 的安全边界在 `server/node/files/external.go` 与 `svc_files.go` 中严格把关：解析符号链接后，均拒绝位于 `.ssh`/`.gnupg`/`.aws`/`.kube`/`.docker` 目录、命中凭据文件名（如 `.env*`、`id_rsa*`、`.netrc`、`auth.json`、`oauth_creds.json` 等）或私钥扩展名（`.pem`/`.key`/`.p12`/`.pfx`/`.jks`/`.keystore`）的路径，并通过 `os.Root` 执行读写以防 TOCTOU 替换：

- `ReadExternalFile` 放行：
  1. 节点已注册的任一工作区或运行中/已记录会话的 `WorktreePath`；
  2. 智能体工作目录：`~/.claude`、`~/.codex`、`~/.gemini`、`~/.agents`、`~/.config/opencode`、`/tmp` 与 `os.TempDir()`；
  3. 若上述未命中，再通过 `git rev-parse --git-common-dir` 检查是否与某个已注册工作区共享仓库的关联 worktree。
- `WriteExternalFile` 仅放行 `~/.claude`、`~/.codex`、`~/.gemini`、`~/.agents` 与 `~/.config/opencode`。

## 项目知识（`KnowledgeService`）

`KnowledgeService`（`server/node/svc_knowledge.go`、`server/node/knowledge/`）管理按工作区归属的笔记、项目待办、Markdown 计划以及各智能体的原生指令与记忆文件列表。worktree 里的会话归属其所属工作区并共享同一份项目知识。每次变更均通过 `EventService.Watch` 广播 `KnowledgeChanged{workspace}`。

- **存储与计划解析**：
  - 笔记（`knowledge_notes`）和项目待办（`knowledge_todos`）存在节点 SQLite `state.db` 中，按工作区资源名隔离。`GetKnowledge` 按最新在前返回笔记和计划，待办按自定义顺序排列并将已完成项置底。
  - 计划正文以 Markdown 存在工作区 `.tether/plans/<slug>-<id>.md` 下，智能体可直接用自身文件工具编辑；SQLite（`knowledge_plans`）只存 ID、文件名、关联会话与创建时间。标题取文件首个 `# ` 标题，进度仅统计 `## Steps` 小节下的 `- [ ]` / `- [x]` 勾选框（忽略其他清单与代码块），读列表时按文件修改时间与大小做内存缓存。
- **待办依赖与计划解除**：
  - `depends_on` 仅允许指向同一计划下的待办，禁止自依赖与成环（违者返回 `INVALID_ARGUMENT`）。删除待办时自动从其余待办的 `depends_on` 中移除；删除计划时删除磁盘文件、解除关联笔记与待办并清空这些待办的依赖。
- **原生记忆发现（`ListAgentMemory`）**：
  - 仅列出节点上已探测到的智能体（按智能体分组，全局文件在前、项目文件在后），Tether 不存副本也不额外注入：
    - **Claude**：全局 `~/.claude/CLAUDE.md`；项目 `CLAUDE.md`、`CLAUDE.local.md`、`.claude/rules/*.md`；自动记忆 `~/.claude/projects/<编码后的工作区路径>/memory/*.md`。
    - **Codex**：全局 `~/.codex/AGENTS.md`、`~/.codex/AGENTS.override.md`；项目 `AGENTS.md`、`AGENTS.override.md`。
    - **Antigravity**：全局 `~/.gemini/GEMINI.md`；项目 `GEMINI.md`。
    - **OpenCode**：全局 `~/.config/opencode/AGENTS.md`。
    - **Copilot**：项目 `.github/copilot-instructions.md`、`.github/instructions/*.instructions.md`。
  - 各家主指令文件（`CLAUDE.md`、`AGENTS.md`、`GEMINI.md`、`.github/copilot-instructions.md`）不存在时也以 `exists=false` 列出便于新建；覆盖文件与通配文件仅列已存在的。客户端对工作区内文件走 `ReadFile`/`WriteFile`，工作区外走 `ReadExternalFile`/`WriteExternalFile`。
- **会话挂接（`Session.knowledge_pins`）**：
  - `SessionService.UpdateSession` 设置并持久化会话的 `knowledge_pins`（须为本工作区的笔记或计划）。
  - 发送用户消息（含排队消息真正发出及原生 steer）时，节点解析当前挂接项及正文并计算哈希；若与该会话上次附上的哈希（持久化在 `sessions.pinned_state`）不同，则在发给智能体的文本前插入 `<tether-pinned>` 块（含 `<note>`、`<plan title="..." path="...">` 以及取消挂接时的 `No longer attached: ... (stop relying on them)`）。时间线的 `UserMessage.text` 只保留用户原文，`UserMessage.pinned` 记录附上的条目（`attached=true`）和取消挂接条目（`attached=false`）；内容未变则不再重复附带。

| RPC | 作用 |
|---|---|
| `GetKnowledge` | 获取工作区的笔记（最新在前）、项目待办（已完成沉底）和计划列表（最新在前，含 `## Steps` 进度） |
| `CreateNote` / `UpdateNote` / `DeleteNote` | Markdown 笔记增删改（支持来源信息与可选计划关联） |
| `CreateTodo` / `UpdateTodo` / `DeleteTodo` / `ReorderTodos` / `ClearDoneTodos` | 项目待办增删改、排序、依赖校验与清除已完成 |
| `CreatePlan` / `ReadPlan` / `WritePlan` / `DeletePlan` / `SetPlanSession` | 管理 `.tether/plans/` 下的 Markdown 计划；`WritePlan` 用 `expected_sha256` 乐观锁（不符返回 `FAILED_PRECONDITION`）与临时文件原子改名 |
| `ListAgentMemory` | 列出节点上已探测智能体的全局与项目指令、规则和记忆文件 |

## 审阅基线（`ReviewService`）

![审阅基线与 Git 暂存区的区别](../assets/review-vs-git-zh.svg)

`ReviewService`（`server/node/svc_review.go`、`server/node/review/`）按工作区目录跟踪“当前磁盘相对上次接受基线”的全部变更，完全独立于 git 暂存区，且不区分变更来源（智能体编辑工具、shell 命令或外部编辑器）。

- **单目录 Actor 与基线推进**：`review.Manager` 为每个目录维护一个 `dirActor` goroutine 串行处理读写与 git 钩子。当某会话开始新一轮对话（`OnTurnStart`）且当前目录没有待审阅改动时，基线自动推进到当前磁盘状态；若已有待审阅改动，多轮修改会持续累积直到用户主动接受或重置。
- **双模式存储**：
  - **Git 模式**：在 git 工作树内，基线存为「基线提交号 + 建基线时已脏文件的覆盖表」（持久化在 SQLite `review_baselines`、`review_overrides`，内容寻址快照存于 `<root>/review/blobs/`），读取基线版本时调用 `git cat-file --filters` 以匹配工作区换行符过滤器。若期间切分支或变基导致 `HEAD` 偏离基线提交，响应会标记 `head_drifted=true`。
  - **快照模式**：非 git 目录或主机未装 git 时，由 Go 遍历目录建快照（跳过 `.git`/`node_modules`/`target`/`.venv`/`dist`/`build` 并解析 `.gitignore`）；目录文件数超过 5000 或单文件超过 1 MiB 时放弃追踪并返回 `REVIEW_AVAILABILITY_TOO_LARGE`。
- **事件联动**：带 `FileChange` 的工具调用完成后（同一目录 300 ms 防抖合并）、轮次结束、`WriteFile`、接受/拒绝/设基线及工作区级 `GitService` 写操作后都会复算指纹，列表有变才广播 `ReviewChanged`（仅含计数与 `rev`）。

| RPC | 作用 |
|---|---|
| `GetReview` | 获取工作区待审阅文件清单（变更类型、增删行数、二进制标记、`head_drifted` 与 `rev`） |
| `GetReviewFile` | 返回单个文件的基线文本/哈希与当前磁盘文本/哈希，供编辑器渲染 diff |
| `AcceptFiles` | 将指定文件（空列表表示全部）的当前磁盘状态写入基线，**不动磁盘，也不碰 git 暂存区** |
| `RejectFiles` | 将指定文件（或全部）的基线内容写回磁盘；基线中不存在的新建文件会被删除 |
| `SetReviewBase` | 按客户端计算后的结果更新单文件基线文本（用于逐块 hunk 接受），通过 `expected_base_sha256` 校验并发冲突 |
| `ResetReview` | 以当前磁盘状态重新建立目录基线，清空所有待审阅项 |

## Git 与 Worktree（`GitService`）

`GitService`（`server/node/svc_git.go`、`server/node/git/`）直接封装节点本机的 `git` CLI，覆盖日常代码审阅、分支提交与多 worktree 隔离管理。

- **多 Worktree 寻址与护栏**：除 `ListWorktrees` 与 `RemoveWorktree` 外，其余单树 RPC 均接受可选的 `worktree` 字段——为空表示工作区自身，非空时必须在入口通过 `git worktree list --porcelain -z` 精确命中同仓库的非 prunable 路径，否则返回 `INVALID_ARGUMENT`。对工作区本身的写操作会经 `review.RunGitOp` 执行，确保审阅基线同步。
- **全部 13 个 RPC**：
  - **只读查询**：`GetGitStatus`（分支、ahead/behind、暂存与未暂存状态、总增删行）、`GetGitDiff`（支持未暂存/暂存/对 HEAD 及 `GIT_DIFF_SCOPE_BRANCH` 按 `merge-base base_ref HEAD` 对比，支持指定 `commit` 与 `-w` 忽略空白，单次响应超过 4 MiB 时按整文件边界截断）、`GetGitDiffSummary`（与 `GetGitDiff` 分段同序的文件清单与行数，不受 4 MiB 限制）、`ListCommits`（支持 `all_refs` 全分支按 `--date-order` 拓扑图、`parents` 及 `skip`/`has_more` 分页）、`ListBranches`（本地在前、远端在后，按提交时间倒序）。
  - **写操作**：`SwitchBranch`（切分支或 `create=true` 建分支；若存在运行中会话正在目标 worktree 工作则以 `FAILED_PRECONDITION` 拒绝）、`StageFiles` 与 `UnstageFiles`（支持路径列表、`all=true` 全量以及传入 unified diff `patch` 做 hunk 级暂存/取消暂存）、`DiscardFiles`、`CommitChanges`（支持 `amend`）、`PushBranch`（支持 `set_upstream`）。
  - **Worktree 管理**：`ListWorktrees`（主工作树排第一，其余按路径排序，附带变更文件数、最长前缀归属的 `workspaces` 与 `default_base_ref`）、`RemoveWorktree`（支持 `force`、`delete_branch` 以及清理 prunable 残项；拒绝移除主工作树、锁定工作树或仍有未归档会话绑定的 worktree）。

## 端口发现、预览隧道与托管浏览器

节点提供“端口发现 → 本地转发预览”和“节点侧无头浏览器串流”两条互补的网页预览与批注链路：

```mermaid
flowchart LR
    DevSrv["节点开发服务器 (127.0.0.1:PORT)"]

    subgraph Path1["路径 A：桌面端 / 安卓本地端口转发"]
        PClient["客户端本地监听 127.0.0.1:PORT"]
        PHub["hub WS: PreviewService/Dial"]
        PNode["node previewService (annotate=true 时经 net.Pipe 注入 /__tether/annotate.js)"]
        PClient <-->|"WS 二进制 Protobuf"| PHub <-->|"h2c bidi"| PNode <-->|"TCP"| DevSrv
    end

    subgraph Path2["路径 B：Web / 外部 URL 节点托管浏览器"]
        BClient["客户端浏览器窗格"]
        BHub["hub WS: BrowserService/AttachTab"]
        BNode["node browser.Manager + cdpClient"]
        Chrome["无头 Chromium (--headless=new)"]
        BClient <-->|"WS 帧(seq/ack) + 输入/批注"| BHub <-->|"h2c bidi"| BNode <-->|"本地 CDP WS (flatten)"| Chrome --> DevSrv
    end
```

### 端口发现（`PortService`）

`PortService`（`server/node/svc_ports.go`、`server/node/ports/`）按需扫描节点本机监听中的开发服务器：

- **扫描与过滤**：Linux 读 `/proc/net/tcp{,6}` 与 `/proc/*/fd`，macOS 调 `lsof`，Windows 调 `netstat -ano` 结合进程表；自动排除节点守护进程自身及托管 Chromium 进程；仅保留归属某个工作区目录或向 `GET /` 探测返回 `text/html` 的端口（探测 1 秒超时、最多读 64 KiB，按 `(port, pid)` 缓存），并按 `<title>` → 工作区+框架 → 入口脚本/进程名 → `:port` 优先级生成展示名。
- **RPC**：
  - `WatchPorts`（server-stream）：仅在存在活跃订阅流时每 3 秒扫描一次，首帧发全量，此后列表变化才推送。
  - `KillPort`：向指定 PID 发送 `SIGTERM`（Windows 上终止进程），明确拒绝停止节点自身 PID。

### 预览隧道（`PreviewService`）

`PreviewService`（`server/node/svc_preview.go`）只包含一条双向流 RPC `Dial`，用于把远端节点 `127.0.0.1:<port>` 映射为桌面端或安卓本机同号端口，节点无需对外开放端口。

- **协议与半关闭**：客户端经 hub WebSocket（`/nodes/{node}/tether.node.v1.PreviewService/Dial`）建连，首帧必须发送 `DialOpen{port, annotate}`（端口限 `1–65535`，主机写死 `127.0.0.1` 不可指定）。后续收发 `data` 字节块，任意一端写完发送 `close_write` 实现 TCP 半关闭，双端均 EOF 后流才正常关闭，因此 HTTP keep-alive 与 WebSocket 升级可原样透传。
- **批注脚本注入（`annotate=true`）**：节点通过 `net.Pipe` 将流接到单连接 `http.Server` 跑 HTTP/1.1 反向代理；对文档/iframe 请求删除 `Accept-Encoding`，对未压缩的 `text/html` 响应在 `<head>` 标签后（无 `<head>` 则在开头）注入 `<script src="/__tether/annotate.js"></script>`，并移除 `Content-Length` 与 `Content-Security-Policy`；同时直接响应 `GET /__tether/annotate.js`，输出共享的 `annotate.js` 与 `server/node/preview_bridge.js`（在 iframe 中通过 `postMessage` 响应父窗口的点选/框选、导航与地址变化事件）。

### 托管浏览器（`BrowserService`）

`BrowserService`（`server/node/svc_browser.go`、`server/node/browser/`）让任意客户端（尤其是纯 Web 浏览器或访问外网 URL 时）直接操控运行在节点上的无头浏览器。

- **进程管理与生命周期**：`browser.Manager` 以单 owner actor 管理 Chromium 实例与标签页。按需探测系统已安装的 Chrome / Chromium / Edge（支持环境变量 `TETHER_BROWSER_BIN`，绝不自动下载，未安装时返回 `FAILED_PRECONDITION` 与平台安装指引），以 `--headless=new --remote-debugging-port=0` 在持久化目录 `<root>/browser/profile` 下拉起（root 运行自动加 `--no-sandbox`），纳入 `sysproc.Group` 托管进程树。无标签持续 60 秒或无观察者持续 10 分钟后自动关闭浏览器省资源（休眠时保留标签 URL）。
- **CDP 串流与批注**：内置基于 `coder/websocket` 的轻量 `cdpClient`，在单条浏览器 WebSocket 上使用 `flatten` 会话多路复用；通过 `Page.startScreencast` 串流画面，以递增 `seq` 与客户端 `frame_ack` 保持最多 2 帧在途背压，键鼠输入 16 ms 合批；内置 `annotate.js` 穿透 open Shadow DOM 定位源码与组件。标签变更经 `EventService.Watch` 广播 `BrowserTabChanged` / `BrowserTabRemoved`。
- **RPC**：`ListTabs`、`CreateTab`、`CloseTab`、`AttachTab`（双向流，经 hub WS 桥接，承载视口、导航、键鼠、文本输入、`hit_test` 与帧回执）、`CaptureAnnotation`（点选或框选返回 DOM/组件/源码信息，勾选 `with_screenshot` 时裁剪长边 ≤ 1024 px 的 PNG 并直接保存为 `/attachments` 附件）。

## 主机遥测（`SystemService.WatchHealth`）

节点主机遥测由 `healthSampler`（`server/node/health.go`）单 owner actor 驱动，Linux / macOS / Windows 均采用纯 Go 无 CGO 实现（`health_{linux,darwin,windows}.go`）。

- **按需采样与环形缓冲**：无订阅者时不启动定时器；有订阅者时每 2 秒采样一次，在内存中维护最近 5 分钟 / 最多 150 个采样点的环形缓冲；最后一位订阅者断开后保留 30 秒宽限期再停采。
- **分级采集**：基础快照含总 CPU、每核 CPU、内存与交换分区明细、根/家目录磁盘、非回环网卡总收发速率、进程数、运行时间与平均负载（Windows 上负载恒为 0）。仅当存在 `detail=true` 的订阅者时，才采集分网卡速率、各挂载点磁盘以及 Top 5 CPU / 内存聚合进程。
- **RPC**：
  - `SystemService.GetInfo`：返回节点静态信息（版本、主机名、OS/架构、内核、发行版名、CPU 型号与核数、节点公钥）并附带最新健康快照。
  - `SystemService.GetHealth`：按需返回单次健康快照（空闲时现采一次）。
  - `SystemService.WatchHealth`（server-stream）：首条消息附带环形缓冲内的完整 `history` 切片供客户端即刻绘出曲线，此后每 2 秒推送新点；慢消费者丢弃旧帧只保留最新值。

## 用量统计与订阅额度（`UsageService`）

token/费用统计与账号订阅额度分布在节点 `tether.node.v1.UsageService` 与 hub `tether.hub.v1.UsageService` 两层协作：

- **节点侧用量持久化（`QueryUsage`）**：每个普通会话轮次结束时，节点将 token、费用、耗时与生成吞吐写入 SQLite `usage_records`（讨论室本身不写，避免与参与者子会话重复统计）；`QueryUsage` 按 `since`/`until`/`agent` 返回原始记录。
- **节点侧订阅额度（`GetRateLimits`、`server/node/rate_limits.go`）**：`rateLimits` 单 owner actor 负责向实现 `driver.RateLimitReader` 的驱动读取订阅窗口，只在节点启动、每轮结束、运行中会话收到被动额度事件及 `GetRateLimits{refresh: true}` 时更新（单次超时 20 秒，从不定时轮询）；内容变化才发 `RateLimitsChanged` 事件。API 计费账号标为 `RATE_LIMIT_STATUS_USAGE_BILLED`；读取失败时保留上次有效窗口并置 `RATE_LIMIT_STATUS_ERROR`。
- **hub 侧汇总与定价（`server/hub/usage.go`）**：
  - `GetUsageSummary` 并发请求全部在线节点（或指定 `node_id`）的 `QueryUsage`，离线节点记入 `unavailable_nodes`；结合 `server/internal/pricing` 内置价目表与 hub 库里保存的自定义覆盖价格补算费用，按智能体、模型、节点与本地日期聚合总览、缓存命中率与平均吞吐。
  - `GetPricing` / `SetPricing` 读写 hub 上的自定义模型价格。

## 项目脚本（`WorkspaceService.ListScripts`）

项目脚本让用户在工作台一键将常用命令注入工作区终端执行，支持三层来源与文件级模板变量（`server/node/scripts.go`、`server/node/workspaces.go`、`server/node/terminal/script.go`）：

- **三层来源与合并顺序**：`WorkspaceService.ListScripts` 按顺序返回三类脚本：
  1. 工作区自身在应用内保存的脚本（通过 `UpdateWorkspace` 增删改，`SCRIPT_SOURCE_UNSPECIFIED`）；
  2. 仓库级清单 `<workspace>/.tether/scripts.json`（ID 自动加 `repo:` 前缀，`SCRIPT_SOURCE_REPOSITORY`）；
  3. 节点级清单 `<root>/scripts.json`（对本节点所有工作区生效，ID 自动加 `node:` 前缀，`SCRIPT_SOURCE_NODE`）。
- **校验规则**：清单文件不存在视为无脚本；存在但 JSON 非法，或条目缺少必填项 `id`/`name`/`command`、`id` 重复、`icon` 非法（允许 `play`/`test`/`lint`/`build`/`debug`/`configure`）、`extensions` 未以 `.` 开头时，直接返回带文件路径与行项说明的 `INVALID_ARGUMENT`。
- **变量展开**：经 `TerminalService.CreateTerminal` 运行脚本时，节点自动展开 `${workspaceFolder}`，并在带文件上下文时展开 `${file}`、`${relativeFile}`、`${fileDirname}`、`${fileBasenameNoExtension}` 与 `${lineNumber}`，按目标终端（POSIX shell 或 PowerShell）自动完成单引号转义；若脚本含文件变量却未传文件参数则直接报错。

## 非 RPC HTTP 端点

大文件字节流与媒体预览不走 Protobuf 编码，由节点 `n.Handler()`（`server/node/node.go`）直接挂载以下普通 HTTP 端点，客户端同样经 `/nodes/{node}/...` 访问（自动享有设备鉴权、凭据头剥离与 CSP 沙箱隔离）：

| 端点 | 方法与参数 | 实现与约束 |
|---|---|---|
| `/raw` | `GET /raw?workspace={ws}&path={path}[&download=1]` | `server/node/files/raw.go`：经 `os.Root` 读取工作区文件字节；仅 `image/*`、`video/*`、`audio/*`、`application/pdf`、`text/plain` 允许内联（未带 `download=1` 时），其余强制 `attachment` 下载；附带 `ETag` 与 `private, no-cache` |
| `/raw` | `POST /raw?workspace={ws}&dir={dir}&name={name}` | `server/node/files/upload.go`：流式写入工作区目标目录（上限 100 MiB，超限返回 413），使用临时文件原子替换，成功后返回 JSON 元数据并失效文件搜索索引 |
| `/media` | `GET /media?path={absPath}[&download=1]` | `server/node/files/raw.go`：预览工作区外绝对路径（支持 `~/`）的媒体文件，嗅探前 512 字节与扩展名后**仅放行** `image/*`、`video/*`、`audio/*`、`application/pdf`，其他类型一律返回 `403 Forbidden` |
| `/attachments` | `POST /attachments?name={filename}` | `server/node/files/attachments.go`：上传聊天或批注截图附件（上限 50 MiB），原子落盘于 `<root>/attachments/<id>/<name>`（工作区之外，不污染 git），返回 JSON 元数据 |
| `/attachments/{id}` | `GET /attachments/{id}[?download=1]` | `server/node/files/attachments.go`：校验 ID 格式后读取对应附件，响应附带 `private, max-age=31536000, immutable` 长期缓存；未随消息发出且超过 24 小时的孤立附件在节点重启时由 `Sweep` 清理 |
