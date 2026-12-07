# 多智能体编排

> 🌐 [English](Orchestration.md) · **简体中文**

本文介绍 Tether 的多智能体委派与跨节点编排机制，包括注入环境与托管技能、`tether-node` 编排 CLI 与内置 MCP 服务、智能体编排通道鉴权与跳数控制、跨节点转发桥、watch 回调、worktree 隔离、跨节点交接与只读拦截策略，适合开发者与进阶用户阅读。

## 总体链路

会话里的智能体不直接连接 hub 或其他机器，而是通过本机隔离的编排 socket（`~/.tether/node/orch/s.sock`）向所在节点发起请求；同机操作由节点本地执行，跨机操作由节点经 hub 打开的 `SystemService.OpenControlBridge` 双向流转发给目标节点。

```mermaid
flowchart LR
    A["智能体子进程 ($TETHER_CLI / mcp)"] -->|"POST /internal/orch/{method} + Bearer Token"| S["orch/s.sock (node)"]
    S -->|"同节点"| LM["本机 session.Manager"]
    S -->|"跨节点 (hop < 1)"| CB["SystemService.OpenControlBridge"]
    CB <-->|"双向流"| H["hub (server/hub/orch.go)"]
    H -->|"Connect RPC"| RN["目标节点 (tether-node)"]
    RN -.->|"watch 回调 / 跨节点送达"| H
```

关于节点双 socket 隔离与 hub 代理限制，见 [安全模型](Security-zh.md) 与 [网络拓扑](Network-Topology-zh.md)；若需要多智能体按固定流程结构化协作，见 [讨论室](Discussion-Rooms-zh.md)。

## 环境变量注入与托管技能

节点在启动每个智能体子进程时自动注入编排所需的运行上下文，并向常用智能体技能目录写入托管的 `tether-delegation` 技能，使智能体开箱即可发现和使用委派命令。

### 注入的环境变量（`server/node/session/manager.go`）

| 环境变量 | 内容与来源 | 说明 |
|---|---|---|
| `TETHER_CLI` | `<node-root>/orch/tether-node`（Windows 为 `.exe`） | 守护进程启动时复制的独立 CLI 副本，沙箱只需挂载 `orch/` 目录即可执行 |
| `TETHER_SOCKET` | `<node-root>/orch/s.sock` | 权限 0600 的编排专用 unix socket，仅开放 `/internal/orch/*` |
| `TETHER_SESSION` | `sessions/<id>` | 当前会话的资源名 |
| `TETHER_SESSION_TOKEN` | `mc_<payload>.<mac>` | 绑定当前会话与跨节点跳数的 HMAC-SHA256 令牌（切勿打印泄露） |
| `TETHER_NODE` | 当前节点在 hub 上的 ID | 仅在节点已接入 hub 并获知自身节点 ID 后注入 |

### 托管技能（`server/node/skills.go`）

节点启动时调用 `ensureDelegationSkills()`，把内置的 `tether-delegation`（`SKILL.md`）原子写入以下两个目录：

- `~/.claude/skills/tether-delegation/SKILL.md`
- `~/.agents/skills/tether-delegation/SKILL.md`

同时在同目录写入 `.tether-sha256` 记录上次写入内容的哈希。节点升级后只有当现有 `SKILL.md` 哈希与 `.tether-sha256` 一致时才会覆盖更新；只要用户手动修改过该文件，节点永不覆盖。

此外，在输入框中键入 `#claude`、`#vps-1/codex` 或插入会话芯片时，节点会在发送前通过 `RewriteDelegationMentions()`（`server/node/session/policy.go`）改写为明确的 `$TETHER_CLI` 委派指引。

## 编排 CLI：`tether-node nodes|delegate|thread`

编排子命令实现在 `server/cmd/tether-node/orch_cli.go`，统一经 `$TETHER_SOCKET` 调用 `/internal/orch/{method}` 并以缩进 JSON 输出结果。会话引用 `<ref>` 支持 `sessions/<id>`、`<node>/sessions/<id>` 或 `tether-session://<node>/sessions/<id>`。

### 子命令与参数速查

| 命令 | 主要参数 | 作用 |
|---|---|---|
| `nodes` | 无 | 列出 hub 上所有在线机器、工作区与可用智能体（无 hub 时回退为本机） |
| `delegate start` | `--agent`（必填）、`--task`（必填，亦可作位置参数）、`--node`、`--workspace`、`--model`、`--mode`、`--task-name`、`--worktree <branch>`、`--base <ref>`、`--watch`、`--note` | 派生真实子会话并开始执行；成功后在父时间线记录一条 `TOOL_KIND_TASK` 子代理指针项 |
| `thread list` | `--node`、`--parent <sessions/...>` | 列出未归档会话，可按节点或父会话过滤 |
| `thread read <ref>` | `--messages`、`--from N`、`--to M` | 读取最新结果、待回答提示，或按 1-based 轮次范围读取历史消息 |
| `thread wait <ref>` | `--timeout`（默认 `5m`） | 轮询（250ms）直到目标离开 `running` 或出现待回答提示 |
| `thread send <ref>` | `--text`（或位置参数）、`--interrupt`、`--watch`、`--note` | 向子会话发送跟进消息，可选先中断当前轮次并挂载 watch |
| `thread answer <ref>` | `--item`（必填）、`--option`（缺省自动选主放行/提交项）、`--text`、`--answers-json` | 回应子会话的批准、计划或提问卡片 |
| `thread cancel <ref>` | 无 | 中断目标会话当前运行中的轮次 |
| `thread archive <ref>` | 无 | 归档**当前会话派生**且不在运行的子会话，释放空闲进程（并自动退订 watch） |
| `thread watch <ref>` | `--note` | 显式订阅正在运行的轮次直到结束 |
| `thread unwatch` | `<ref>` 或 `--id <watch-id> [--node <node-id>]` | 退订活跃或不可达的 watch |
| `thread watches` | 无 | 列出当前会话注册的全部 watch 记录 |

### 实用示例

```bash
# 1. 查看所有在线节点、工作区与可用智能体
"$TETHER_CLI" nodes

# 2. 在本机并行委派两个修改任务，各自使用独立 git worktree 并挂载 --watch
"$TETHER_CLI" delegate start \
  --agent claude --task-name "修复鉴权边界" \
  --worktree fix/auth-edge --watch \
  --task "检查并修复 server/hub/auth 的重放窗口边界问题，补齐单测。"

"$TETHER_CLI" delegate start \
  --agent codex --task-name "补充契约测试" \
  --worktree test/auth-contract --watch \
  --task "在 server/hub 下补充票据过期与吊销的集成测试。"

# 3. 跨节点委派到另一台机器（需在目标节点有多个工作区时指定 --workspace）
"$TETHER_CLI" delegate start \
  --node gpu-box --workspace workspaces/ml-app \
  --agent codex --watch \
  --task "运行基准测试并汇总显存占用。"

# 4. 读取子会话结果、回应批准并归档
"$TETHER_CLI" thread read gpu-box/sessions/abc123 --messages --from 1 --to 3
"$TETHER_CLI" thread answer gpu-box/sessions/abc123 --item perm-1 --option allow
"$TETHER_CLI" thread archive gpu-box/sessions/abc123
```

托管技能同时约定：父智能体向用户汇报结果时使用 `[任务名](tether-session://<node>/sessions/<id>)` 链接，客户端会渲染为带实时状态且可点击查看子会话时间线的胶囊。

## 内置 MCP Server：`tether-node mcp`

除命令行外，`tether-node mcp`（`server/cmd/tether-node/mcp.go`）在 stdio 上提供标准 MCP（JSON-RPC 2.0，协议版本 `2024-11-05`，服务名 `tether-orchestration`），与 CLI 共用底层 `callOrch()` 调用。`tools/call` 按请求并发派发，避免长阻塞的 `tether_thread_wait` 堵住 `ping` 或并行工具调用。

| MCP 工具名 | 对应编排方法 | 必填参数 |
|---|---|---|
| `tether_nodes` | `nodes.list` | 无 |
| `tether_delegate_start` | `delegate.start` | `agent`、`task` |
| `tether_thread_list` | `thread.list` | 无 |
| `tether_thread_read` | `thread.read` | `ref` |
| `tether_thread_wait` | 轮询 `thread.read` | `ref` |
| `tether_thread_send` | `thread.send` | `ref`、`text` |
| `tether_thread_answer` | `thread.answer` | `ref`、`item` |
| `tether_thread_cancel` | `thread.cancel` | `ref` |
| `tether_thread_archive` | `thread.archive` | `ref` |
| `tether_thread_watch` | `thread.watch` | `ref` |
| `tether_thread_unwatch` | `thread.unwatch` | 无（传 `ref` 或 `watchId`） |
| `tether_thread_watches` | `thread.watches` | 无 |
| `tether_discuss_start` | `discuss.start` | `topic`、`participants` |
| `tether_discuss_post` | `discuss.post` | `ref` |
| `tether_discuss_read` | `discuss.read` | `ref` |
| `tether_discuss_stop` | `discuss.stop` | `ref` |

四个 `tether_discuss_*` 工具的参数与用法详见 [讨论室](Discussion-Rooms-zh.md)。

## 通道隔离、HMAC 令牌与跨节点桥

编排接口与用户管理通道严格分离，所有请求与响应的 JSON 线缆结构统一定义在 `server/internal/orch/orch.go`（包含 16 个方法常量与对应结构体）。

### 隔离通道与身份校验（`server/node/orch_http.go`、`server/node/session/token.go`）

- **单通道暴露**：`POST /internal/orch/{method}`（请求体上限 2 MiB）只挂载在智能体编排 socket `<root>/orch/s.sock` 上，主属主通道 `run/node.sock` 和反向连接器均不提供该路由；hub 反向代理也会对外部访问 `/nodes/{node}/internal/*` 及 `SystemService/OpenControlBridge` 等敏感 RPC 返回 403。
- **HMAC 会话令牌**：`TokenIssuer` 在节点每次启动时生成 32 字节随机密钥，签发格式为 `mc_<base64url(sessionName|hopCount)>.<base64url(HMAC-SHA256)>` 的令牌，并以常量时间比对校验。智能体无法伪造调用方会话名或篡改跳数。
- **跨节点跳数上限**：`orch.MaxCrossNodeHops = 1`。发起节点和 hub 两侧均校验 `hopCount < MaxCrossNodeHops`：远程委派创建的子会话 `HopCount` 递增为 `1`，因此远程子会话不能再继续跨机委派，彻底杜绝跨机成环。
- **子会话默认模式与模型**（`server/node/session/policy.go`）：`ResolveDelegationMode` 按「显式 `--mode` > 目标节点设置的委派默认模式 > 目标智能体的 `auto` / `auto-edit` 级别模式 > 目标智能体默认模式」选取，绝不静默升级到 `full-access`；`ResolveDelegationModel` 按「显式 `--model` > 节点委派默认模型 > 智能体默认模型」选取。

### ControlBridge 跨节点转发（`server/node/bridge.go`、`server/hub/orch.go`）

节点接入入口后，入口会向节点打开一条 `SystemService.OpenControlBridge` 双向流。

- **多入口容错**：节点侧 `controlBridge` 按首帧 `BridgeHello.entry_id` 为每个入口保留最新一条控制桥；发起跨节点调用时按连接新旧顺序依次尝试，若某入口返回 `Unavailable` 自动切换下一个入口尝试（详见 [多入口与高可用](Multi-Entry-zh.md)）。
- **可重试的 `Unavailable`**：hub 在 `bridgeNodeClient()`（`server/hub/orch.go`）中查询目标节点，若目标节点暂时不在注册表（原本为 `NotFound`），会刻意改写为 `connect.CodeUnavailable`（`"节点 <id> 暂时不可用"`），让 watch 投递等调用方按瞬态离线持续重试，而非误判为永久消失。
- **跨节点归档校验**：`thread.archive` 跨节点转发时由 hub 根据控制桥的来源节点 `fromNodeID` 与 `callerSession` 核对目标子会话的 `parent`，防止越权归档他人会话。

## Watch 回调机制

`--watch` 让父会话可以在派发多个子会话后立即结束本轮，由节点在子会话触发关键状态时自动唤醒父会话，实现在 `server/node/session/watch.go`。

```mermaid
sequenceDiagram
    participant P as 父会话
    participant W as watchManager
    participant C as 子会话
    P->>C: SendMessage 返回 turn_seq
    P->>W: WatchSession (armed_turn = turn_seq)
    C-->>W: 状态变化 (needs_input / 15m 无进展)
    W->>P: DeliverWatchNotice (中间通知，保留订阅)
    C-->>W: 轮次结束 (completed / failed / interrupted)
    W->>P: DeliverWatchNotice (终态通知)
    W->>W: 送达后删除 watch 记录
```

核心行为与参数：

- **按状态对账（Level-Triggered Reconcile）**：带 `--watch` 委派或跟进时，节点先发消息拿到单调递增的 `turn_seq`，再按 `armed_turn = turn_seq` 注册并持久化到 SQLite，即使子会话在注册前就已跑完也不会漏回调。
- **中间通知不消耗订阅**：
  - `needs_input`：子会话出现待批准或提问卡片时触发，回调正文直接附带提示标题、`item_id` 与可选 `option` ID；父会话调用 `thread answer` 后**无需重新挂载 watch**。
  - `stalled`：按子会话最后进展时间判断，连续 `stallAfter = 15 分钟`无任何输出或状态推进时触发提醒，不再按墙钟硬超时。
- **终态收口与合批**：子会话进入 `completed`、`failed` 或 `interrupted` 后，回调投递成功即删除订阅。若父会话此刻正忙，多个就绪回调会暂存并在父会话空闲时合并成一条自动续跑轮次（实现了 `driver.WatchReceiver` 的讨论室则在 `RUNNING` 期间直接消费）。
- **重试与退化**：跨节点投递或父会话忙碌时每 `2 秒`（`watchRetryInterval`）重试一次；超过 `6 小时`投递窗口（`defaultDeliveryWindow`）或遇到永久错误（如父会话已删除）后标记为 `undeliverable`，节点最多保留最近 `50` 条以便排查。

## `--worktree` 隔离

当多个子会话需要并行修改同一个 Git 仓库时，传入 `--worktree <branch>`（及可选 `--base <ref>`，默认 `HEAD`）即可让每个子会话在独立的 Git worktree 中运行（`server/node/git/worktree.go`）：

- 路径锚定在主仓库同级目录：`<dirname(main)>/<basename(main)>.worktrees/<sanitized-branch>`（例如 `review/auth-check` 映射为 `app.worktrees/review-auth-check`），即使在已有 linked worktree 内触发也会锚定到主仓库旁。
- 执行 `git worktree add -b <branch>` 时显式关闭 `core.fsmonitor` 与 Git hooks（`core.hooksPath=/dev/null`），绝不拷贝主树中未提交的脏改动。
- 若仓库正在进行 merge/rebase、存在未解决冲突，或分支名/目标目录已存在，直接拒绝并返回对应 Connect 错误码。

## 跨节点交接（`HandoffSession`）

跨节点交接用于把一个已有会话的上下文完整迁移到同节点或另一节点上的另一个智能体继续工作，由 `OrchestrationService.HandoffSession`（`server/hub/orch.go`）编排、`server/node/session/handoff.go` 打包：

1. **零 LLM 确定性打包**：源节点调用 `BuildHandoffContext`（`BuildHandoff`），把截止到 `cutoff_turn`（为 0 时取最新已完成轮次）的历史轮次提取为 `<handoff_context>`，严格限制在 `16,000` UTF-8 字节以内（含目录 TOC、Plan 摘要、近期轮次问答与编辑/命令活动记录，并能识别讨论室的 `DiscussionEntry`）。
2. **附带回查指令**：打包头自动写入 `read_more: "$TETHER_CLI" thread read <ref> --messages --from <n> --to <m>`，目标智能体需要更早细节时可直接按轮次反查源会话。
3. **目标节点建会话**：hub 在目标节点（未指定 `target_workspace` 且目标节点仅有一个工作区时自动选中，否则要求显式指定）调用 `CreateSession`，将 `<handoff_context>` 写入 `PendingContext` 并记录 `SessionHandoff` 元数据；新会话首次发消息时自动带上该上下文。

## 只读会话的写操作拦截策略

只读会话（`Session.read_only = true`，常见于默认只读的讨论室参与者）在会话层强制执行同步拦截策略（`server/node/session/readonly_policy.go`），既阻止意外修改工作区，又避免把只读探查的审批弹窗打扰给用户：

- **提示卡片同步代答**：不置 `Attention`、不弹窗。
  - **自动放行（严格选 `ALLOW_ONCE`，绝不选 `ALLOW_ALWAYS`）**：`TOOL_KIND_READ`、`TOOL_KIND_SEARCH`、`TOOL_KIND_FETCH`、`TOOL_KIND_TASK`、`ToolSearch`，以及经 `shellro.IsReadOnly()` 判定安全的 shell 命令。
  - **自动拒绝并附中文指引**：`TOOL_KIND_EDIT`、计划确认 `PROMPT_KIND_PLAN`、带 `BypassSandbox`/`dangerouslyDisableSandbox` 的工具、未通过只读判定的 shell 命令及未知工具。
  - **透传给用户**：仅 `PROMPT_KIND_QUESTION` 提问卡片透传等待人工回答。
- **保守 shell 只读判定（`server/internal/shellro/shellro.go`）**：
  - 词法切分支持引号与管道/逻辑连接符（`|`、`||`、`&&`、`;`），明确拒绝换行、重定向（仅放行独立 token `2>/dev/null` 与 `2>&1`）、命令替换（`$(...)` 与反引号）及子 shell `()` / `{}`。
  - 逐段校验白名单程序与危险参数黑名单，例如对 `git` 仅放行只读子命令（如 `status`/`diff`/`log`/`show`/`branch` 查询、`tag` 查询、`remote` 查询），对 `find`/`sed`/`uniq` 拒绝就地写文件或执行外部命令的开关。
- **模式与编排锁定**：`read_only` 会话禁止切换到任何编辑或自动放行模式（`isWriteOrAutoMode`）；同时，`orchHandler.forbidOrchMutation()`（`server/node/orch_http.go`）会拒绝所有 `read_only` 会话和讨论室参与者调用任何变更型编排方法（`delegate.start`、`discuss.{start,post,stop}`、`thread.{send,answer,cancel,archive,watch}`），统一返回 `PermissionDenied`。
