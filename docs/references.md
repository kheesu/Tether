# 参考仓库调研

> 调研日期：2026-11-28。仓库都克隆在 `references/` 下（已 gitignore）。其中 paseo、orca、t3code 是 blobless clone，保留完整历史。

## 总表

| 仓库 | 调研时 HEAD | 许可证 | 主要借鉴 | 不取 |
|---|---|---|---|---|
| [1tether/ccd-android](https://github.com/1tether/ccd-android)（私有） | `d9020e9`（2026-11-25） | 用户自有 | 授权模型、事件流续传、v1 API 形状、安卓客户端结构 | asar 补丁流水线（本项目无需给 Electron 打补丁） |
| [pingdotgg/t3code](https://github.com/pingdotgg/t3code) | `66c4b889e2` | MIT（`LICENSE` 自 `4916dad78e` / 2026-03-05 起）；`TRADEMARK.md` 自 2026-11-23 起 | fork `apps/web`（`v0.0.22`）；provider 抽象、Codex 类型生成思路 | Effect 后端、移动端、relay、Clerk、T3 品牌 |
| [getpaseo/paseo](https://github.com/getpaseo/paseo) | `6916ceee4` | 许可证有过变更，见下文 | 智能体接口与归一化事件模型、终端二进制帧、持久化思路 | AGPL 窗口内的代码、Expo 客户端 |
| [stablyai/orca](https://github.com/stablyai/orca) | `aa7691f73aa` | MIT（自 2026-03-28 起） | SSH 引导与不可变安装、stdio bridge、协议版本协商、TUI 智能体配置、ACP dialects | activation journal、fence、迁移层 |
| [BytePioneer-AI/codex-host](https://github.com/BytePioneer-AI/codex-host) | `695f8c4`（2026-11-29） | 根仓库 **LGPL-3.0**；`apps/web-ui` 基础（DSH）为 MIT | 只借鉴设计：CLI+SKILL 并行编排、`thread watch` 合并唤醒、按需 worktree、零 LLM 16 KB Context Handoff、侧边栏会话树与移动端手势/标签条/终端输入条 | 任何 LGPL 代码、官方 Codex Desktop CDP 劫持、DSH `remote.mux` 胶水层、Android 纯 WebView 壳 |
| Moshi Go 0.5.50（getmoshi.app） | 二进制 vcs `3d583e5f`（2026-11-27） | 闭源专有 | 只借鉴设计：transcript reducer、mux drivers、网关 API 划分 | 任何代码 |

## ccd-android（用户的 Claude Desktop 补丁）

**结构**
- `bridge/` 是注入 Electron 主进程的 JS。
- `app/` 是 Kotlin Multiplatform + Compose 写的 Android 客户端，另有一个 JVM target。
- `docs/` 下有 DESIGN、PROGRESS，以及 `analysis/ipc-contracts.md`。

**Web 暴露**（`bridge/src/bridge.js`）
- 监听口：
  - 公共口 `127.0.0.1:47800`，经 Cloudflare Tunnel 发布。
  - 管理口 `127.0.0.1:47809`，需要 `x-ccd-admin`。
  - 另有可选的 TLS 加 CIDR 白名单。
- 页面交互：
  - IPC 用批量 `POST /__ccd/ipc-batch` 发出，服务端回 202。
  - 应答经 SSE `/__ccd/ipc-events` 回传；大结果另取。
  - `bridge/src/ser.js` 补齐 JSON 表达不了的类型。
- 事件流（`bridge/src/webstream.js`）：
  - SSE 消息 id 为 `<instance>-<n>`。
  - 回放窗口：5 分钟、5000 条、24 MB。
  - 续不上时发 `resync`。
  - 每 5 秒一次 ping。

**v1 API**（`bridge/src/v1.js`）
- 路由：`meta`、`stream?since=`，`sessions` 的 CRUD 加 `/view`、`/messages`、`/interrupt`、`/queued`，以及 `prompts/answer`、`environments`、`dir`。
- 事件：`hello{seq,resumed}`、`items{rev,upsert,remove}`、`delta{rev,itemId,append}`、`turn`、`attention`。
- `seq` 起点是 `Date.now()`。
- 显示规则在服务端 `display.js` 里，item 类型有 user、text、thinking、tools、tool、run、notice、divider、wrapup。

**授权**（`bridge/src/auth.js`，安卓端 `AndroidPlatform.kt`）
- 身份：
  - P-256 身份密钥，`instanceId = sha256(spki)[:16]`。
  - hello 签名 `ccd-hello-v1\n${nonce}\n${ts}`；客户端钉住公钥后才发 token。
- 配对：
  - `pair/start` 返回 6 位码，由 Electron 弹窗审批。
  - 3 分钟 TTL；同时只能有一个待处理配对；每个 IP 10 分钟内最多 3 次。
  - 客户端签 `ccd-pair-v1\n${pairingId}\n${challenge}` 换 token。
- token：
  - 32 字节随机数，只存 sha，30 天滑动有效期。
  - 用 Bearer 或 cookie `ccd_s` 携带。
  - 吊销时一并关闭该设备的 SSE 流。
- 两端：浏览器用 WebAuthn passkey；安卓用 Keystore secp256r1 密钥，每次签名过 BiometricPrompt，token 用 Keystore 的 AES-GCM 加密保存。
- 补丁里没有浏览器指纹哈希。需求里的"设备指纹认证"，指的就是上面这套生物指纹门控的设备密钥加 passkey。

**安卓端**（`app/shared/src/commonMain/kotlin/…/`）
- 网络和数据：`net/BridgeApi.kt`（Ktor，SSE 带 25 秒 socket 超时）、`data/AppModel.kt`（单线程状态）。
- 渲染组件：`ui/components/{Parts,Prompts,Streaming,Trust}.kt`。
- 平台层：`SessionService.kt`（前台服务）、`PromptActionReceiver.kt`（在通知里批准/拒绝）。

**踩过的坑**（`docs/PROGRESS.md`）
- `EventSource` 收到非 200 应答就永久放弃。
- 浏览器对单个 host 只开 6 个 HTTP/1.1 连接。
- Cloudflare 会在边缘缓存 `public` 资源，导致免登录就能下载，所以必须用 `private`。
- 华为机没有 GMS，所以安卓端不用 passkey 和 FCM。

## t3code

**fork 基点候选**

| 候选 | 提交 | 日期 | 文件数 | 有什么 | 缺什么 |
|---|---|---|---|---|---|
| A `v0.0.13` | `2a237c2001` | 03-20 | 563 | Codex 和 Claude，ChatView、Sidebar、DiffPanel、终端抽屉 | 传输是自定义 ws push，无环境模型，auth 只有 `--auth-token` |
| B `v0.0.17` | `e3004ae806` | 04-10 | 779 | Effect RPC、环境模型、配对、`client-runtime` | `ProviderKind` 是封闭的两项，没有 ACP |
| **C `v0.0.22`（选用）** | `f4c9418d40` | 05-04 | 1088 | Driver 加多实例，Codex、Claude、Cursor（ACP）、OpenCode，`effect-acp`、`effect-codex-app-server` | 移动端、relay、HttpApi、DPoP、orchestration v2 |

`b440dd1812`（06-03）之后不要用：那次切换到 pnpm/Vite+，引入了 `.repos`，文件数从此暴涨。

**Web UI 的视觉身份文件**（以 `v0.0.22` 为准，HEAD 路径供对照）
- 组件配置：`apps/web/components.json`，shadcn 风格，zinc 基色，lucide 图标。
- 组件原语：`apps/web/src/components/ui/*`。
- token：`apps/web/src/index.css`。HEAD 版本里：
  - 大约 L91 是布局变量，L179 是 `@theme inline`，L1146 是 light/dark 的 `:root`。
  - 早期字体是 DM Sans 加 JetBrains Mono。
- 布局组件：`AppSidebarLayout.tsx`、`Sidebar.tsx`、`ChatView.tsx`、`chat/*`、`DiffPanel.tsx`、`ThreadTerminalDrawer.tsx`、`CommandPalette.tsx`。

**后端里值得移植的逻辑**
- Codex 类型生成：`packages/effect-codex-app-server/scripts/generate.ts`，从 `openai/codex` 的 `codex-rs/app-server-protocol` 拉取 JSON schema。
- 接口形状：
  - provider 抽象：`packages/provider-core/src/server/ProviderAdapter.ts`（HEAD）。
  - `v0.0.22` 里对应的位置是 `apps/server/src/provider/Drivers/` 和 `builtInDrivers.ts`。
- 概念文档：`docs/internals/00_glossary.md`、`03_providers.md`、`05_remote.md`。

**商标**：`TRADEMARK.md`（`0aeb7921c2`，2026-11-23）主张 T3 名称、logo、图标和 "visual trade dress"，要求 fork 改品牌。

## paseo

**许可证窗口**（决定哪些代码可以直接取用）

| 时段 | 许可证 | 变更提交 |
|---|---|---|
| ≤ 2026-02-04 | 无 LICENSE 文件，仅 `package.json` 写 MIT | — |
| 2026-02-05 至 02-24 | MIT | `ea5c94a51` |
| 2026-02-25 至 08-26 | **AGPL-3.0**（网络服务也要开源） | `c4523c70b` |
| ≥ 2026-08-27 | Apache-2.0（需保留 NOTICE，并注明修改） | `a8734a972` |

结论：只参考 MIT 窗口（≤ `a060ae125`）或 Apache-2.0 之后（≥ `a8734a972`）的代码。ACP 相关代码（`acp-agent.ts`）从 HEAD 取。

**值得借鉴的部分**（HEAD 路径）
- 智能体接口：`packages/server/src/server/agent/agent-sdk-types.ts`
  - `AgentClient`、`AgentSession`
  - `AgentStreamEvent`、`AgentTimelineItem`、`ToolCallDetail`、`AgentPermissionRequest`
  - `AgentCapabilityFlags`
- 生命周期：`agent/agent-manager.ts`，状态是 `initializing → idle ⇄ running → error → closed`。
- 适配器：`agent/providers/`，包括 `claude/agent.ts`、`codex-app-server-agent.ts`、`acp-agent.ts`、`generic-acp-agent.ts`。
- 终端二进制帧：`packages/protocol/src/binary-frames/`，opcode 有 Output、Input、Resize、Snapshot，加一个 slot 字节。
- 协议兼容规则：`docs/protocol-compatibility.md`（schema 只增不改，按 feature 门控）。
- 持久化与终端：
  - 存储文档：`docs/data-model.md`，记录用原子写，智能体原生 transcript 是持久事实。
  - 终端 worker：`docs/terminal-worker.md`，worker 进程比 daemon 活得久。
- Kotlin 原生终端视图：`packages/app/modules/paseo-terminal/android/.../PaseoTerminalView.kt`。

## orca

**远端 runtime**（重点看 Gen 2 的 orcad：`5cafefe726a`，2026-10-07；`2b4b60a87ea` 删除了旧 relay）

- 安装：`src/main/managed-server/install/`
  - 版本目录：`~/.orca-remote/orcad-<ver>+<sha12>`。
  - 流程：上传、hash 校验、`.install-complete` 标记、加锁、GC。
- 启动：`install/orcad-remote-launch.ts`，用 `nohup`/`setsid` 拉起，写 pidfile 和 readiness 文件。
- 隧道与 stdio 兜底：
  - 隧道：`lifecycle/orcad-managed-tunnel-transport.ts`，走 `ssh -L` 或 ssh2。
  - 兜底：`orcad-stdio-bridge*.ts`。
- 版本协商：`src/shared/remote-runtime/protocol/protocol-version.ts`，带协议版本区间和 capabilities。
- 更简单的参考：Gen 1 的 `git show cc66e120eb0:src/main/ssh/ssh-relay-deploy.ts`。

**智能体**
- TUI 模式：`src/shared/agent-launch/catalog/tui-agent-config.ts`，配置项有 `detectCmd`、`launchCmd`、`promptInjectionMode`。
- 结构化模式：
  - Claude：`src/main/claude/claude-stream-json-connection.ts`，经 Agent SDK 指向用户自己的 `claude`。
  - Codex：`src/main/codex/app-server/`。
  - ACP：`src/main/acp/`，包括生成的 schema v1.21.0、`launch/acp-launch-registry.ts`、`acp-dialects/*`。
  - Antigravity：`src/main/antigravity/antigravity-acp-launch-spec.ts`，执行 `agy acp`。
- 状态上报：智能体向 loopback hook server 上报，并在 PTY 里使用 OSC 7501（`src/main/agent-hooks/README.md`）。

**UI**：shadcn new-york-v4、Tailwind 4，token 在 `src/renderer/src/assets/main.css`，规范在 `docs/STYLEGUIDE.md`。

## Moshi Go（闭源，只做静态分析）

- **来源与处理**：来自 [getmoshi.app/desktop](https://getmoshi.app/desktop) 的 `moshi-go_amd64.deb`（0.5.50）。只做了 `dpkg-deb -x` 解包和 `strings` 分析，没有运行。
- **技术栈**：
  - 语言与框架：Go 编写，GUI 用 `github.com/egoist/mygo`（基于 purego，GPU 绘制）。
  - 终端仿真：`libghostty-vt.so`。
  - 依赖库：`coder/websocket`、`creack/pty`、`charmbracelet/x/{xpty,conpty}`、`goldmark`、`chroma`。
  - 内嵌模块：`github.com/rjyo/moshi/app-hook`，也就是 moshi-hook。
- **app-hook 的包划分**：
  - `gateway`：pty、events、diff、files、composer、socket、route
  - `transcript`：每种智能体一套 `Create*TranscriptReducerState` / `Reduce*TranscriptEntries`，覆盖 Claude、Codex、OpenCode、Cursor、Grok、Kimi、Hermes、Pi、OMP
  - `internal/mux/{herdr,tern,tuios,rex,…}`
  - `internal/hostproxy`、`localguard`、`desktopbridge`
- **网关路由**（从字符串中提取）：
  - `/v1/workspaces{,/create,/close,/rename,/panes,/worktree}`
  - `/v1/transcripts{,/blob,/file}`、`/v1/pty/…`、`/v1/mux/…`
  - `/v1/prompt`、`/v1/questions/answer`、`/v1/plans/answer`、`/v1/diff/start`、`/v1/files/…`
  - `/v1/hosts/{forward,forwards,unforward}`、`/v1/settings`、`/v1/update/check`
- **官方描述**：网关只绑 loopback（`127.0.0.1:24544`），远端主机全程走用户自己的 SSH，智能体跑在 tmux 或 herdr 里，不跑在 Moshi 内部。
- **对本项目的启发**：
  - `observe` 模式：读 transcript，加每种智能体各自的 reducer。
  - 给 tmux pane 注入提示词。
  - 回答 question 和 plan 的 API 单独成组。

## CodexHost（仅借鉴设计，不取 LGPL-3.0 代码）

- **结构**：Rust 原生启动器（`crates/`）+ Node 共享 Host（`packages/host-runtime`、`protocol-core`、`mapping-store`、`web-server`、`remote-relay`）+ Tauri v2 桌面壳（`apps/desktop-shell`）+ Kotlin 加固 WebView 安卓壳（`apps/android-shell`）+ 源自 DeepSeek Harness 的 React Web UI（`apps/web-ui`，MIT）。
- **许可证边界**：根仓库为 **LGPL-3.0**（自研编排、Tauri/Android 壳、Web 网关等均在 LGPL 下），仅上游导入的 DSH Web UI 基础为 MIT。本项目坚持只借鉴其架构与交互设计，不复制代码。
- **核心值得借鉴的设计**：
  - **多智能体编排**：把子任务跑成真实的一等公民会话，通过向子进程注入 CLI 路径 + 按会话签发的不可伪造 HMAC Token + 托管 `SKILL.md`（不污染各家 MCP 配置、不膨胀每轮上下文），配合显式一次性 `thread watch` 持久化合并唤醒与按需 `--worktree <branch>` 隔离（`<repo>.worktrees/<branch>`，禁用 hooks，失败保留现场）。
  - **零 LLM 跨智能体 Context Handoff**：16 KB 确定性打包（防注入头 + 原会话回查命令 + 最新 Plan + 第 1 轮锚点 + 倒序最近轮次非对称截断 + 中间省略目录），懒注入并在 UI 回放时按 SHA-256 剥离。
  - **UI 与移动端工艺**：超椭圆圆角 + 0.5px 细线、单层 SVG `mask` 父子会话树 + 折叠摘要/22px 状态环、左侧悬浮 Turn 刻度导览条、运行中 `ChangesDock` 变更胶囊、划词批注、手机端顶部多会话标签条 + 1:1 跟手左右抽屉 + 移动端终端专用输入条。
  - **统一用量计量与统计**：区分预填充与纯生成 TPS，离线读取各智能体日志聚合全局 Token / 缓存命中率 / 费用并支持 CSV 导出。
- **明确不取的部分**：非侵入劫持官方 Codex Desktop 的 CDP/DOM/React Fiber 注入体系、DSH `remote.mux` 8,600+ 行翻译胶水、以及用无后台通知/无指纹的 WebView 壳替代原生 Android 客户端。

## ACP 生态（截至 2026-11）

- **Antigravity**：
  - `agy` 自 1.5.0 起原生提供 `agy acp`（stdio ACP server）。
  - `agy acp --login` 可以在无浏览器的环境里登录。
  - 环境变量 `ANTIGRAVITY_TOKEN` 用于无人值守认证。
- **原生支持的命令**：`gemini --acp`、`opencode acp`、`copilot --acp`、`qwen --acp`、`kiro-cli acp`、`hermes acp`。
- **需要适配器**：Claude 用 `@agentclientprotocol/claude-agent-acp`，Codex 用 `codex-acp`。
- **官方注册表**：[agentclientprotocol/registry](https://github.com/agentclientprotocol/registry)，每个智能体一个目录。

## 来源

- [Moshi Desktop / Moshi Go 下载页](https://getmoshi.app/desktop)
- [Moshi 文档：Introduction](https://getmoshi.app/docs/introduction)
- [Antigravity CLI 1.5.0 发布说明](https://github.com/google-antigravity/antigravity-cli/releases/tag/1.5.0)
- [ACP 官方注册表](https://github.com/agentclientprotocol/registry)
- [OpenHands：ACP Agents 启动命令](https://docs.openhands.dev/openhands/usage/agent-canvas/acp-agents)
- [formulahendry/vscode-acp：预置智能体命令](https://github.com/formulahendry/vscode-acp)
