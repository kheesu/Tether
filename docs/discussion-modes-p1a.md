# 自定义讨论模式 P1a：实施计划

> 设计见 [discussion-modes.md](discussion-modes.md)（下称「方案」）。本文只说 P1a 怎么落地：分几步、改哪些文件、每步怎么验收。代码位置以 `ae1765a` 为准。

## 工作规则（每个里程碑都适用）

1. **不写防御性代码**：只在信任边界（读清单和脚本、`CreateSession`、CLI 参数）校验一次，内部信任类型；不重复判空，不写「以防万一」的分支，不吞错误，错误带 Connect code 冒泡。
2. **测试只写本文列出的**：不额外加测试，不为每个函数补单测。
3. **worktree 里绝对不能跑任何 pnpm 命令**（也不能跑 `make test` / `make build`，它们会调用 pnpm）。前端依赖用 `/root/tether-tools/link-node-modules.sh <worktree>` 软链；Web 检查只用 `web/node_modules/.bin/tsc --noEmit` 和 `web/node_modules/.bin/vitest run …`。
4. **Go 检查手动跑**，在 `server/` 下执行：`go vet ./...`、`GOOS=windows go vet ./...`、`go test -race ./...`。另外 `make gen`（只跑 buf，不调用 pnpm）后还要过 `buf breaking --against '.git#branch=main'`。PATH：`export PATH=/usr/local/go/bin:$HOME/go/bin:/opt/node24/bin:$PATH`。
5. **每个里程碑一个或几个提交**，Conventional Commits，用英文写，例如 `feat(discussion): ...`。不推送，不合并。
6. 生成的代码（`server/gen`、`packages/proto-ts/src/gen`）由 `make gen` 产出，不要手改。

## M1 契约、清单与模式列表

**proto**（方案 §8 的 P1a 部分；`DiscussionGraph`、`GraphNode`、`GraphEdge` 留到 P1b）：

- `session.proto`：`ListDiscussionModes`、`DiscussionModeInfo`、`DiscussionMode`、`DiscussionRole`、`DiscussionBudget`、`DiscussionConfig.mode_snapshot = 7`、`DiscussionParticipant.seen_entry_ids = 12`。`DiscussionMode.script = 6` 是清单里写的脚本路径，`script_source = 7` 是快照里的源码，清单里出现 `scriptSource` 直接报错
- `item.proto`：`DiscussionEntry.entry_id = 15`、`stage_name = 16`、`fields = 17`

**内置模式**：`server/node/session/discussion/modes/`，用 `go:embed` 打包：

- `discussion-modes.json`：三个模式的元数据，角色和预算照搬 `presets.go`
- `committee.star`、`oxford.star`、`review.star`：按方案 §5.5 写，M2 才真正执行
- `discussion.star`：辅助库
- `GUIDE.md`：写法说明，供 `--guide` 打印，内容见方案 §9

**加载**：新文件 `discussion/modes.go`。

- `LoadModes(nodeRoot, workspaceDir string) []*nodev1.DiscussionModeInfo`：读内置、`<nodeRoot>/discussion-modes.json`、`<workspaceDir>/.tether/discussion-modes.json` 三处，按 `id` 覆盖（仓库 > 用户 > 内置）。
- 每个条目单独校验，坏一个不影响其他：
  - JSONC：`hujson`，报错带行列号；`Standardize` 后交给 `protojson`（`DiscardUnknown: false`）；允许 `$schema`。
  - 字段：`id` 格式、角色 `id` 唯一、`minCount <= maxCount`。
  - 脚本：读取脚本文件，然后 `syntax.FileOptions{While, Recursion, Set, GlobalReassign}` 加 `Parse` 和 resolve。顶层必须有单参数的 `def run`；如果有 `finale`，也必须是单参数。`load` 只允许 `@tether//discussion.star`。**不执行脚本。**
- `ResolveMode(infos, id)`：取出合法模式，并把脚本源码填进 `script_source`，作为快照。

**建讨论室**：

- `presets.go` 的 `NormalizeAndValidateConfig` 改为接收解析好的 `*nodev1.DiscussionMode`。
- 角色人数约束、主席推导读快照里的 `roles`。
- 默认角色按方案 §4 的通用规则分配（删掉 `defaultRoleForIndex`）。
- `discussion_backend.go` 的 `createDiscussion` 调 `LoadModes` 和 `ResolveMode`，把快照写入 `cfg.ModeSnapshot`；坏模式返回 `InvalidArgument`，带错误原文。
- M1 保留 `BuiltinPresets` 和 `LookupPreset`，只作为阶段定义的来源（`NewConn` 仍按模式 id 找阶段），角色信息改从快照读取。M2 换成脚本引擎时再删。这样 M1 提交时全套测试都是绿的。

**RPC 和节点根目录**：`Manager` 现在没有节点根目录。新增 `Manager.SetNodeRoot(dir)`，由 `node.go` 的 `open()` 像 `SetCLIEnv` 一样注入，不改 `NewManager` 的签名。`svc_session.go` 实现 `ListDiscussionModes(workspace)`，用 `layout.Root` 和工作区路径调 `LoadModes`。

**CLI**：`tether-node discuss modes [--check] [--dump <id>] [--guide]`。

- 本地执行，不连 `orch/s.sock`，不需要会话 token：在 `orch_cli.go` 的 `runDiscussCLI` 里加 `case "modes"`。拨号发生在各个子命令内部，`main.go` 不用改。
- 节点根目录：有 `TETHER_SOCKET` 时取它所在目录的上一级（`<root>/orch/s.sock`），否则用 `--root`，默认 `~/.tether/node`。工作区取当前目录。
- 不带参数时，每个模式输出一行：id、标题、来源、错误。
- `--check`：只输出有错误的模式，有错误时退出码非 0。
- `--dump <id>`：打印清单条目和脚本。
- `--guide`：打印 `GUIDE.md`。
- MCP 不加这几个命令：写模式的智能体直接跑 CLI 就行。`orch_cli.go` 的 `--preset` 帮助文本和 `mcp.go` 的工具描述里写死的三个预设名，改成泛化描述（「模式 id，见 `discuss modes`」）。

**旧房间迁移**：放在 `manager.go` 的 `Manager.load()`，紧跟现有的 `upgrade(s.Session)`。`mode_snapshot` 为空的讨论室按 `preset` 取内置模式补上快照，并 `PutSession` 写回存储。这样客户端拿到的会话一定有快照，节点和客户端都不需要「快照为空」的兜底分支；单元测试里直接构造 `DiscussionConfig` 的地方，改用一个补快照的测试辅助函数。`seen_entry_ids` 和 `entry_id` 的迁移放到 M2，跟引擎一起做。

**M1 测试**：`LoadModes` 的覆盖顺序 1 例；方案 §9 `--check` 所列错误每类各 1 例，做成一个表驱动测试。

## M2 Starlark 引擎

**新文件 `discussion/script.go`**：Starlark 宿主。

- `room` 对象：方案 §5.1 的只读成员，加上 `ask`、`ask_user`、`say`、`stage` 四个动作。`group`、`link`、`mark` 留到 P1b，跟讨论树一起做。
- 每个 run 起一个脚本 goroutine。原语构造 `scriptReq{kind, args, reply}` 发给 `Conn.loop()`，阻塞等回复。
- `see=fn` 在脚本 goroutine 里求值：先取 `entries` 快照，算出每人的条目 id 列表，再发出请求。
- 脚本出错时，run 以错误结束，错误文本带 `EvalError.Backtrace()`。

**改 `conn.go`**：删掉阶段状态机（`dispatchCurrentPhase`、`evaluateRound`、`enterSynthesizing`、`currentPhaseCap`、`hasFutureDiscussionDispatch`、`speakersForPhase`、`stancesConverged` 等），改为处理 `scriptReq`：

- `ask`：复用 `dispatchRound` / `dispatchSpeakerBatch` 的派发、watch、用量、进度卡、代理批准逻辑。参数从 `PhaseSpec` 改为 ask 请求；一批收齐后回复脚本。
- **预算**：每批结束后检查。超限就停 `run`（取消 run 的 context 并 `thread.Cancel`），再按方案 §6 进入 `finale`。`handleWallTimeout` 的行为不变。
- **`finale`**：新开 `starlark.Thread`，使用 `synthGrace`。在 `finale` 里产生的发言 kind 为 SYNTHESIS。
- **插话**：`room.steers` 读取 `pendingSteers`，下一次 `ask` 送达后清空；`ErrSteerQueue` 的判定条件照旧（`TestDefect5`）。
- **`@` 定向**：`@` 一个人时，`singleDirect` 保持现状，不跑脚本；`@` 两人以上时，`room.participants` 只含被提及的人和主席。
- **`ask_user`**：在讨论室发 `PROMPT_KIND_QUESTION`，带一道 `PromptQuestion{choices}`，允许自由文本。复用代理 Prompt 的 Attention 和作废逻辑；回答交给脚本，不转发给子会话。等待期间暂停墙钟。
- **`buildPrompt`**：上下文头、角色 prompt（来自快照的 `roles`）、`custom_instruction`、只读规则（仅非 `can_edit` 角色）、议题、可见条目、插话、`outputs` 要求，然后才是脚本给的指令。
- **可见性**：用 `seen_entry_ids` 记账；`see` 的五种取值见方案 §5.2。并行同批发言者在派发前冻结可见范围（保持现状）。

**`meta.go`**：`ParseMeta` 改为按 `outputs` 声明解析，保留现有容错（`TestParseMeta` 覆盖的中文键名「立场 / 置信度 / 状态」和单独一行 `PASS`，对这三个内置键继续生效）。`number` 解析成 float64，`bool` 认 true/false，`enum` 不区分大小写匹配，并归一成声明里的写法。解析不出来的字段不写进 `fields`（脚本里读到的就是 `None`）。`STANCE`、`CONFIDENCE`、`STATUS` 回填旧字段；`kind` 按方案 §6 推导。

**`entry_id` 和迁移**：新发言的 `entry_id` 为 `e<序号>`。旧发言没有 `entry_id`，在 `NewConn` 读 `ExistingEntries` 时按同样规则推导，不改写旧 item。旧房间 `seen_entry_ids` 为空时，按 `last_seen_rev` 换算。

**`can_edit`**：可写角色的参与者子会话不设 `read_only`。在 `discussion_backend.go` 里，角色可写时跳过 `ResolveDiscussionMode`，直接取 `cmp.Or(spec.Mode, agent.DefaultMode)`。`ResolveDelegationMode` 是给 `delegate` 用的，不要动。

**handoff**：`handoff.go` 的 `formatDiscussionEntryForTurn` 对非总结发言优先显示 `StageName`，并附上 `Fields` 里除三个旧键以外的键值，否则自定义模式交接时会丢字段。`orch_http` 的 `discuss.read` 靠 SYNTHESIS 找总结，`finale` 回填了 SYNTHESIS，所以不用改。

**删除**：`presets.go` 里剩下的 Go 预设和 `PhaseSpec` 等类型，以及 `discussion_defects_test.go` 里的 `_ = discussion.Preset{}`。`discussion.Backend` 接口保留。

**并发要点**：`scriptReq.reply` 带 1 个缓冲。取消时先取消 run 的 context，再 `thread.Cancel`，等脚本 goroutine 退出后才起 `finale`；`Close()` 也要等脚本 goroutine 退出。`buildPrompt` 的 `<discussion_context>` 属性名（`round`、`phase` 等）和现有测试断言绑定，保持不变（`phase` 填 `stage` 名）。

**提交拆分**：① Starlark 宿主与泛化的 `ParseMeta`；② 用脚本引擎替换阶段状态机（含 `ask_user`、`can_edit`、handoff、删除旧预设、M2 单测）；③ hub 端到端用例。

**M2 测试**：

- 现有 `discussion_test.go` 和 `review_defects_test.go` 全部通过。只允许改 kind 推导影响到的断言，每改一处都在提交说明里列出。
- 只新增这些：
  - `see` 函数形式：暗信息事后通过 `"new"` 补发
  - 预算耗尽进 `finale`
  - `/summarize` 进 `finale`
  - 脚本报错带回溯
  - 取消能唤醒阻塞中的 `ask`
  - `ask_user` 选项回传给脚本
  - `can_edit` 角色的子会话不是只读
- hub 端到端：在 `server/hub/discussion_e2e_test.go` 里追加一个用例，用 fake CLI 跑一个仓库级自定义模式。

## M3 试跑

`discuss modes --dry-run <id> [--participants claude,codex,...] [--seed N]`：

- 用真实的 `Conn`，配一个假的 `discussion.Backend`。新写 `discussion/dryrun.go`，实现一个最小的 `dryRunBackend`：只负责按 `outputs` 随机应答，以及记录轨迹。测试里的 `fakeBackend` 塞满了测试用的字段，不挪进发布二进制。
- 假参与者按 `outputs` 声明随机给值：枚举随机挑一个，`number` 取 1–10，`text` 用占位文本，`bool` 随机。`ask_user` 取第一个选项。
- 预算按模式默认值。
- 输出阶段轨迹、每批谁发言、每人这次看到了哪些条目 id，以及结束原因。ASCII 讨论树留到 P1b。
- 不传 `--participants` 时，按角色的 `minCount` 自动凑人。
- **测试 1 例**：对 committee 跑 dry-run，断言轨迹里先后出现「独立盲答」「交叉质询」「主席总结」。

## M4 客户端（M1 提交后另开会话并行做）

**Web**：

- `web/src/lib/discussion.ts` 删掉 `DISCUSSION_PRESETS` 及相关辅助函数。
- 角色标签、模式标题改从 `session.discussion.modeSnapshot` 读。涉及：`DiscussionEntryRow.tsx`、`ChatHeader.tsx`、`Composer.tsx`、`CommandMenu.tsx`。
- `DiscussionSetup.tsx` 和 `NewSession.tsx`：调节点的 `ListDiscussionModes(workspace)` 列出模式。
  - 来源用角标表示（内置 / 用户 / 仓库）。
  - 坏模式置灰并显示错误原文。
  - 有 `canEdit` 角色的模式标出「可写」。
  - 角色人数约束和默认参与者按方案 §4 的通用规则生成。
  - 加「让智能体帮我写模式」按钮：跳到新建会话页，预填工作区和任务（方案 §9），智能体由用户自己选。
- 发言：标签优先用 `stageName`，没有再用 kind；`fields` 里除 `STANCE`、`CONFIDENCE`、`STATUS` 以外的键都渲染成 `KEY: value` 胶囊。

**安卓**：`DiscussionUi.kt`、`Screens.kt` 做同样的改动；`Timeline.kt` 顺手过滤 `BODY_NOT_SET` 的 item。

**M4 测试**：

- 更新 `web/src/lib/discussion.test.ts` 中受影响的用例，再新增「默认参与者按通用规则生成」1 例。
- 安卓：`JAVA_HOME=/usr/lib/jvm/java-17-openjdk-amd64 ./gradlew --offline -q :app:compileDebugKotlin :app:testDebugUnitTest`（先把主工作区的 `android/local.properties` 拷进 worktree）。

## 收尾（M2、M4 都合入后）

- 改写 `tech-route.md` §5.6，并在里程碑表加一行。
- 浏览器和安卓模拟器各截一张：建房页的模式列表（含一个坏模式），以及一个自定义模式的运行时间线。
