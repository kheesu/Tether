# 自定义讨论模式：方案

> 对应 issue #5「自定义化 agent 讨论模式」。经 Claude 与 Antigravity 四轮讨论定稿，第三轮后仓主把方向定为「只设计基本元素，开发者用编程语言写模式」。现有讨论室见 `tech-route.md` §5.6，文中提到的代码以 `ae1765a` 为准，动手前以符号名为准。
>
> 实现时遵守 `CLAUDE.md` 的工程约定：只在信任边界校验一次，错误带 Connect code 冒泡；改契约只改 `proto/` 后运行 `make gen`，要通过 buf 的 FILE 级 breaking 检查，所以**只加字段、不删字段**。

## 1. 目标

1. 讨论怎么进行，由开发者用代码决定：谁发言、能看到谁的话、交什么字段、什么时候停、要不要问人。我们只提供一小组基本元素（原语），不设计越长越大的声明式 schema。
2. 内置模式也用同样的原语写，既是产品功能，也是示例。
3. 讨论室里能看到这一次讨论的**讨论树**，内置模式和自定义模式画法相同，开发者可以用原语自定义树的显示。

## 2. 为什么用代码，不用声明式配置

前三轮讨论设计过一套声明式 schema：stage 节点、条件边、expr 表达式、可见性规则、锦标赛类型。对照 ChatDev 2.0 和 AutoGen GraphFlow 可以看出，这条路会一直膨胀：每多一种玩法，就要往 schema 里加一种节点或条件。

| 项目 | 做法 | 给我们的启示 |
|---|---|---|
| ChatDev 2.0（[OpenBMB/ChatDev](https://github.com/OpenBMB/ChatDev) main，`docs/user_guide/en/workflow_authoring.md`） | YAML 图，后来陆续加了 `loop_counter`、`loop_timer`、`keyword` 条件、`regex_extract` 边处理器、`dynamic: map/tree`；表达不了的再交给 Python 函数 | 声明式最后还是要退回到代码 |
| AutoGen GraphFlow（[microsoft/autogen](https://github.com/microsoft/autogen) `teams/_group_chat/_graph/_digraph_group_chat.py`） | `DiGraphEdge` 的 `condition`、`activation_group`、`activation_condition`，以及 `MessageFilterAgent` + `PerSourceFilter` | 可见性按来源裁剪，这一条我们用一个 `see` 参数覆盖 |
| LangGraph（[langchain-ai/langgraph](https://github.com/langchain-ai/langgraph)） | `StateGraph` 加 `interrupt`；后来又出了用普通函数写流程的 Functional API | 人工闸门 → `ask_user` 原语；函数式写法 → 我们的 `run(room)` |
| CrewAI、MAD 类仓库 | YAML / JSON 只放 prompt，流程写死在框架或 Python 循环里 | prompt 和流程分开放 |
| Bazel、Buck2、Tilt | 用 Starlark 作为嵌入式扩展语言 | 嵌入语言的选型参考 |

所以我们只做两件事：一组原语（相当于一门很小的「讨论语言」），以及一个能安全执行它的宿主。

## 3. 关键决策

| # | 决策 | 理由 |
|---|---|---|
| D1 | 模式脚本用内嵌的 **Starlark**（[`go.starlark.net`](https://github.com/google/starlark-go)） | 实测 `tether-node`（`-s -w`，18.4MB）：Starlark +0.36MB，goja（JS）+8.9MB。另外 gopher-lua 在空程序上 +1.3MB，esbuild 的 TS 转译 +6.7MB。Starlark 是 Python 方言，人和智能体都写得顺手；本来就是为嵌入设计的：没有 IO、结果确定、可以取消、报错带回溯；每台节点上跑出来一样，不依赖本机装 Python 或 Node |
| D2 | 清单文件 `discussion-modes.json`，两层：`<node-root>/discussion-modes.json`（用户级）和 `<workspace>/.tether/discussion-modes.json`（仓库级，可以提交共享），按模式 `id` 覆盖：仓库 > 用户 > 内置。每次列模式、建讨论室时重读 | 仓主定的文件名；工作区优先，和 `session/skills.go` 的 `DiscoverSkills` 一致 |
| D3 | 清单只放元数据（标题、描述、角色约束、默认预算、脚本路径），流程全在脚本里 | 客户端不执行脚本也能渲染建房页 |
| D4 | 不按来源禁用任何能力，建房页标出来源和可写角色 | 个人自托管工具；仓库里的脚本没有 IO，比 `make` 安全得多 |
| D5 | 建讨论室时把清单条目和脚本源码冻结进 `DiscussionConfig.mode_snapshot` | 之后改脚本不影响已开的房间 |
| D6 | 只画**讨论树**，不画静态模式图 | 代码没有静态的图结构；讨论树从执行轨迹生成，任何脚本都能画 |
| D7 | 引擎只管硬预算、取消、插话排队和可见性记账；收敛判断、发言顺序、问不问人全交给脚本 | 原语越少越好，规则越少越好 |
| D8 | `--check` 做静态检查，`--dry-run` 用假参与者跑一遍并打出讨论树 | Starlark 没有静态类型，拼错属性名只有运行时才暴露；dry-run 零 token、一秒跑完，让开发者和智能体都能自助调试 |
| D9 | 「任意语言」放 P2：把同一组原语开放成 stdio JSON 协议，外部程序也能当主持人 | 原语先在一个宿主里打磨稳定 |

## 4. 清单 `discussion-modes.json`

JSONC（允许注释和尾逗号），用 [`tailscale/hujson`](https://github.com/tailscale/hujson) 解析，报错带行列号，再 `Standardize` 后交给 `protojson`（`DiscardUnknown: false`）。顶层允许 `$schema`。每个模式逐条解析，坏一个不影响同文件的其他模式。

```jsonc
{
  "modes": [
    {
      "id": "red-blue",                       // ^[a-z0-9][a-z0-9_-]{0,63}$
      "title": "暗信息红蓝审计",
      "description": "红队暗探，蓝队盲审，对质整改，高危分歧交给人定夺。",
      "script": "modes/red_blue.star",        // relative to this file's directory
      "roles": [
        { "id": "red",   "label": "红队", "minCount": 1, "maxCount": 2, "prompt": "专注寻找可利用的边界和隐蔽漏洞。" },
        { "id": "blue",  "label": "蓝队", "minCount": 1, "maxCount": 2, "prompt": "独立审计防御并给出修复方案。" },
        { "id": "judge", "label": "裁判", "minCount": 1, "maxCount": 1, "isChair": true, "prompt": "综合双方证据裁定风险等级。" }
      ],
      "defaults": { "maxRounds": 8, "maxWallSeconds": 1800 }
    }
  ]
}
```

- `canEdit: true` 的角色，参与者子会话不设 `read_only`，模式取参与者指定的或智能体的默认模式，批准照常冒泡到讨论室。具体要改 `session/policy.go` 里 `ResolveDelegationMode` 的分支。
- 参与者没指定角色时，按角色声明顺序先填满各自的 `minCount`，剩下的人分给第一个还没到 `maxCount` 的角色。这替代 `defaultRoleForIndex` 里写死的 oxford、review 分支。
- 内置模式放在 `server/node/session/discussion/modes/`（一份清单加若干 `.star`），用 `go:embed` 打包。

## 5. 原语（讨论语言）

脚本必须定义 `run(room)`，可以定义 `finale(room)`。Starlark 方言开启 `while`、递归、`set` 和全局重赋值（`syntax.FileOptions`）。Starlark 没有 try/except，所以**能预期的情况都用返回值表达**：缺失的字段是 `None`，失败的参与者不出现在返回列表里，用户可以选也可以自由输入。只有「整批都失败」「被取消」这两种情况才中止脚本。

### 5.1 只读

| 名字 | 类型 | 含义 |
|---|---|---|
| `room.topic` | str | 本次 run 的用户消息 |
| `room.participants` | list[Participant] | 参与本次 run 的人。`@` 了两人以上时只含被提及的人和主席 |
| `room.chair` | Participant | 主席 |
| `room.by_role(id)` | list[Participant] | 某角色的参与者 |
| `room.entries` | list[Entry] | 本次 run 的全部发言；空闲时发 `/summarize` 进入 `finale`，则是整个房间的历史 |
| `room.rounds` | int | 本次 run 已完成的 `ask` 批次数 |
| `room.cost` / `room.elapsed` | float / int | 本次 run 的费用（美元）和耗时（秒） |
| `room.budget` | struct | `max_rounds`、`max_wall_seconds`、`max_cost_usd` |
| `room.steers` | list[str] | 还没送达的用户插话 |

`Participant` 有 `id`、`name`、`role`、`agent`、`model`。`Entry` 有 `id`、`participant`、`stage`、`text`、`fields`（dict，包含 `outputs` 声明的每个键，缺失为 `None`）。

### 5.2 动作（阻塞）

**`room.ask(who, prompt, see="new", outputs={}, parallel=True, group="")` → list[Entry]**

- `who`：一个参与者或一个列表。
- `prompt`：本次要求。讨论上下文头、角色 prompt、参与者补充指示、只读规则、议题、可见发言、待送达的插话和输出字段要求都由引擎拼上，脚本只写指令本身。
- `see`：给每个参与者看哪些发言，不含他自己的。可选值：
  - `"none"`：什么都不给
  - `"new"`：他还没看过的
  - `"all"`：`room.entries` 全部
  - 一个 Entry 列表
  - `fn(participant) -> list[Entry]`

  引擎按参与者记录已经给过的条目（`seen_entry_ids`）。
- `outputs`：`{"SCORE": "number", "VOTE": ["A", "B"], "STANCE": "text", "OK": "bool"}`。引擎在 prompt 里要求发言末尾附 `<!-- discussion-meta -->` 块，再用现在 `ParseMeta` 的容错解析。
- `parallel=False`：按顺序逐个发言，后一位能看到前一位（受 `see` 约束）。
- `group`：讨论树里的分组名，比如一场对决。不填时每次 `ask` 自成一组。
- 返回成功发言者的 Entry，按参与者顺序排列。整批都失败时中止脚本，run 以错误结束（与现在一致）。

**`room.ask_user(question, options=[])` → struct(choice, text)**：在讨论室时间线发一条提问，等用户回答。等待期间暂停墙钟预算。

**`room.say(text)`**：主持人在时间线里发一条提示。

### 5.3 显示

- `room.stage(name)`：设置当前阶段名，进度卡、发言标签和讨论树都按它分组。
- `room.link(a, b, label="", kind="")`：在讨论树上给两条发言连一条边。
- `room.mark(entry, state)`：标记节点状态，取 `"winner"`、`"eliminated"`、`"highlight"` 之一。
- 被 `@` 的参与者会自动连 `reply` 边：连到被提及者在本条发言可见范围内最近的一条。

### 5.4 辅助库

`load("@tether//discussion.star", "all_pass", "converged", "majority", "count", "can_stop")`。库本身用 Starlark 写，也是示例。`converged` 复用 `NormalizeStance` 的规范化逻辑（以内置函数的形式暴露）。`can_stop(room)` 等价于 `not room.steers`。`load` 在 P1 只允许这个内置库。

### 5.5 示例

内置 `committee` 完整写法（`oxford`、`review` 同理）：

```python
load("@tether//discussion.star", "all_pass", "converged", "can_stop")

META = {
    "STANCE": "text",
    "CONFIDENCE": ["high", "medium", "low"],
    "STATUS": ["CONTINUE", "PASS", "BLOCKED"],
}

def run(room):
    room.stage("独立盲答")
    room.ask(room.participants, "请独立分析当前议题，给出你的方案、核心依据与风险评估，不要猜测他人观点。",
             see = "none", outputs = META)
    room.stage("交叉质询")
    while True:
        res = room.ask(room.participants, "请阅读其他成员的新发言，逐条回应具体论点并给出代码路径、事实或逻辑依据；没有实质反证不轻易改变原立场；若无新观点请将 STATUS 设为 PASS。",
                       outputs = META)
        if can_stop(room) and (all_pass(res) or converged(res, "STANCE")):
            return

def finale(room):
    room.stage("主席总结")
    room.ask(room.chair, "作为主席，请综合全过程分三节输出定稿：1) 已达成共识；2) 仍有分歧的点与各方最强证据；3) 综合建议与下一步。",
             see = "all")
```

`while True` 不会死循环：引擎在每批发言结束后检查预算，到了上限就取消 `run`，转去执行 `finale`。

淘汰赛核心（P1c 作为内置模式）：

```python
def run(room):
    alive = room.by_role("contender")
    rnd = 1
    while len(alive) > 1:
        room.stage("第 %d 轮" % rnd)
        nxt = []
        for i in range(0, len(alive), 2):
            if i + 1 == len(alive):
                nxt.append(alive[i])        # bye
                continue
            a, b = alive[i], alive[i + 1]
            g = "%s vs %s" % (a.name, b.name)
            es = room.ask([a, b], "陈述你的方案并回应同组对手。", see = "none" if rnd == 1 else "new", group = g)
            v = room.ask(room.chair, "评选本组胜者。", see = es, outputs = {"WINNER": [a.id, b.id]}, group = g)
            win = v[0].fields["WINNER"] if v else None
            if win == None:
                win = room.ask_user("裁判没有给出有效胜者，请选择：", options = [a.id, b.id]).choice
            for e in es:
                room.mark(e, "winner" if e.participant.id == win else "eliminated")
            nxt.append(a if a.id == win else b)
        alive, rnd = nxt, rnd + 1
```

红蓝审计核心（暗信息靠 `see` 的函数形式实现）：

```python
def run(room):
    red, blue = room.by_role("red"), room.by_role("blue")
    room.stage("红队暗探")
    room.ask(red, "秘密列出 3 条最高危的攻击路径。", see = "none", outputs = {"SEVERITY": ["LOW", "HIGH", "CRITICAL"]})
    room.stage("蓝队盲审")
    room.ask(blue, "独立审计薄弱点。", see = lambda p: [e for e in room.entries if e.participant.role == "blue"])
    room.stage("攻防对质")                    # red entries reach blue only now, via "new"
    for visit in range(1, 4):
        res = room.ask(red + blue, "对质并给出当前安全分。", outputs = {"SCORE": "number"}, parallel = False)
        scores = [e.fields["SCORE"] for e in res if e.fields["SCORE"] != None]
        if scores and min(scores) >= 8:
            return
        if visit >= 2 and scores and min(scores) <= 4:
            if room.ask_user("高危分歧未收敛，怎么办？", options = ["继续加固", "直接终审"]).choice == "直接终审":
                return
```

「主持人点名」也只是几行代码：让主席输出 `NEXT: [参与者 id]`，下一轮就问被点名的那个人。AutoGen 的 auto speaker selection 不需要我们专门支持。

## 6. 执行模型（`node/session/discussion`）

- **单一 owner 不变**：`Conn.loop()` 仍然拥有全部状态。每个 run 起一个短命的脚本 goroutine，持有自己的 `starlark.Thread`。原语都构造成 `scriptReq{kind, args, reply}` 发给 `loop()`：
  - 读状态、`stage`、`say`、`link`、`mark`：`loop()` 处理完立即回复。
  - `ask`、`ask_user`：`loop()` 记下 `pendingReply`，派发（`Send` + `Watch`，或发 Prompt）后回到 `select`，继续处理 watch 回调、插话、回答和计时器；整批收齐再回复，唤醒脚本。
  - `see=fn` 在脚本 goroutine 里求值：先取一次 `entries` 快照，算出每个参与者的条目 id 列表，再随请求发给 `loop()`。Starlark 函数不能跨线程调用。
- **预算**：每批发言结束后，`loop()` 检查轮数、费用和墙钟，任一超限就停掉 `run`。墙钟计时器在一批发言进行中到点时，先停掉正在发言的参与者（与现在的 `handleWallTimeout` 一致）。
- **停脚本**：取消 run 的 context，唤醒阻塞在 `select` 里的原语，同时调用 `thread.Cancel`，在下一步字节码处停下死循环。只做其中一个停不干净。
- **`finale`**：只要脚本定义了它，`run` 正常返回、预算耗尽或收到 `/summarize`，都会在新的 `starlark.Thread` 里调用它，有 5 分钟宽限（`defaultSynthesisGrace`），期间不再受常规预算打断。`Interrupt` 和脚本报错时不调用。空闲时发 `/summarize` 直接进 `finale`。
- **插话**：插话进入 `room.steers`，随下一次 `ask` 送达后清空。引擎继续守住现在的拒收规则：在 `finale` 中、`singleDirect`、或已到轮数上限时返回 `driver.ErrSteerQueue`（`TestDefect5`）。`@` 一人的 `singleDirect` 不跑脚本，保持现状。
- **`ask_user`**：发 `PROMPT_KIND_QUESTION`，带一道 `PromptQuestion{choices}`，允许自由文本。Web `PendingPromptPanel` 和安卓 `Timeline.kt` 都靠这个形态显示选项和输入框。复用代理 Prompt 的 Attention 和作废逻辑，区别只在于回答交给脚本，不转发给子会话。
- **报错**：脚本运行错误让 run 以错误结束，错误文本带 `EvalError.Backtrace()`（`文件:行:列`），经 Notice 冒泡到界面。
- **节点重启**：Starlark 栈不持久化，进行中的 run 按现有恢复逻辑标为 `INTERRUPTED`；发言和 `seen_entry_ids` 都在，下一条消息可以接着讨论。
- **发言的旧字段**：`outputs` 里有 `STANCE`、`CONFIDENCE`、`STATUS` 时回填旧字段。`kind` 自动推导：`finale` 里的发言填 SYNTHESIS（`orch_http` 的 `discuss read` 和 `handoff.go` 靠它找总结），`see="none"` 的填 BLIND，其余填 CROSS_EXAMINE。`review` 的「独立盲审」在旧客户端上会显示成质询，新客户端显示 `stage_name`。

## 7. 讨论树

- **数据**：引擎在执行时记录轨迹：run（议题）→ `stage` → `ask` 分组 → 发言，再加上 `ask_user` 节点、`link` 和 `reply` 边、`mark` 状态。
- **布局**：`layout.go`，整齐树，固定尺寸方框、自上而下，节点端只给逻辑坐标；客户端负责主题色、截断文字、平移缩放。
- **下发**：每个 run 一条 `DiscussionGraph` item，放在 run 开头，在每次 `stage` 切换、派发、每条发言落地时整体重算并 upsert。`DiscussionProgress` 照旧每批一条。建房页还可通过 `PreviewDiscussion` 用假参与者试跑当前配置，返回清空 `item_id`/`session` 后的示意讨论树。细节见 [discussion-modes-p1bc.md](discussion-modes-p1bc.md)。
- **界面**：时间线里的卡片收起时是一棵缩略树，高亮正在发言的节点；预览区固定高度、适配宽度、禁用单指拖拽，以免和时间线的滚动抢手势。点「展开」：Web 宽屏在右侧栏打开，手机 Web 和安卓全屏，支持双指缩放。点发言节点跳到时间线里对应的条目，点参与者跳到它的子会话。Web 用 SVG 画，安卓用 Compose Canvas 画。
- **兼容**：Web 的新行类型要加进 `workLog.ts` 的 `stays()`；旧版安卓遇到不认识的 body 会多出一条空白，新版顺手过滤。

## 8. 契约

```protobuf
// session.proto
service SessionService {
  // Lists built-in, user and workspace discussion modes, including broken ones with their error.
  rpc ListDiscussionModes(ListDiscussionModesRequest) returns (ListDiscussionModesResponse);
}
message ListDiscussionModesRequest { string workspace = 1; }
message ListDiscussionModesResponse { repeated DiscussionModeInfo modes = 1; }

message DiscussionModeInfo {
  DiscussionMode mode = 1;            // only id when the manifest entry itself failed to parse
  string source = 2;                  // "builtin" | "user" | "workspace"
  string path = 3;                    // manifest path; empty for builtin
  string error = 4;                   // non-empty: shown disabled with this text
}

message DiscussionMode {
  string id = 1;
  string title = 2;
  string description = 3;
  repeated DiscussionRole roles = 4;
  DiscussionBudget defaults = 5;
  string script = 6;                  // script path as written in the manifest
  string script_source = 7;           // Starlark source; set in snapshots only, rejected in manifests
}

message DiscussionRole {
  string id = 1;
  string label = 2;
  string prompt = 3;
  bool can_edit = 4;
  bool is_chair = 5;
  int32 min_count = 6;
  int32 max_count = 7;                // 0 = unlimited
}

message DiscussionBudget {
  int32 max_rounds = 1;
  int32 max_wall_seconds = 2;
  double max_cost_usd = 3;
}

message DiscussionConfig {
  // 1..6 unchanged; `preset` holds any mode id.
  DiscussionMode mode_snapshot = 7;   // nil on pre-#5 rooms
}

message DiscussionParticipant {
  // 1..11 unchanged; last_seen_rev is only read to migrate pre-#5 rooms.
  repeated string seen_entry_ids = 12;
}

// item.proto
message DiscussionEntry {
  // 1..14 unchanged
  string entry_id = 15;
  string stage_name = 16;
  map<string, string> fields = 17;    // parsed outputs; missing keys absent
}

message Item {
  oneof body {
    // ...
    DiscussionGraph discussion_graph = 20;   // one per run, upserted
  }
}

message DiscussionGraph {
  string run_id = 1;
  repeated string stages = 2;   // stage visit titles, for the collapsed card
  int32 active_stage = 3;       // -1 before the first stage and once the run ended
  int32 entry_count = 4;
  float width = 5;
  float height = 6;
  repeated GraphNode nodes = 7;
  repeated GraphEdge edges = 8;
}

message GraphNode {
  string id = 1;
  string kind = 2;        // "topic" | "stage" | "group" | "entry" | "ask_user"
  string title = 3;       // clients truncate
  string subtitle = 4;    // role / pill summary
  string state = 5;       // "active" | "done" | "failed" | "winner" | "eliminated" | "highlight"
  string agent = 6;
  string item_id = 7;     // tap: scroll to this timeline item
  string session = 8;     // tap: open the participant child session
  float x = 9;
  float y = 10;
  float w = 11;
  float h = 12;
}

message GraphEdge {
  string from = 1;
  string to = 2;
  string label = 3;
  string kind = 4;        // "tree" | "reply" | "link" | "advance"
}
```

## 9. 入口与工具

- **建讨论室**：`CreateSession` 在信任边界按 仓库 > 用户 > 内置 解析模式 id，坏模式返回 `InvalidArgument` 加错误原文；校验角色人数后冻结快照。
- **客户端**：Web 和安卓删掉写死的预设表（`web/src/lib/discussion.ts` 的 `DISCUSSION_PRESETS`、`android/.../ui/DiscussionUi.kt`），改调 `ListDiscussionModes`；坏模式置灰并显示错误原文；建房页标出来源和可写角色。发言胶囊按 `fields` 通用渲染，标签用 `stage_name`。
- **CLI 和 MCP**：`discuss start --preset <id>` 接受任何模式 id。新增 `discuss modes`：
  - 不带参数：列出所有模式及其来源和错误。
  - `--check`：校验用户级和当前工作区的清单与脚本：JSONC 语法、字段白名单、角色约束、脚本文件存在；Starlark 语法和 resolve（未定义名字、非法语句）；顶层定义了单参数的 `def run`，以及可选的 `def finale`；`load` 只指向内置库。这一步不执行脚本，`ListDiscussionModes` 用的也是同一套检查。
  - `--dump <id>`：把一个模式的清单条目和脚本打印出来，供复制修改。
  - `--dry-run <id> [--participants claude,codex,...] [--seed N]`：用假参与者跑完整个脚本，假参与者按 `outputs` 声明随机给值，`ask_user` 取第一个选项。在终端打出阶段轨迹、每人每次看到了哪些条目，以及 ASCII 讨论树。零 token，一秒内跑完。
- `--guide`：打印讨论模式的写法说明（清单格式、§5 原语参考、`committee` 示例，以及「写完先 `--check` 再 `--dry-run`」的要求）。说明随二进制打包，版本永远和节点一致。**按需加载**：托管技能 `tether-delegation` 不加这部分内容，正常使用智能体时不占上下文，只有写模式时才去读。
- **建房页按钮「让智能体帮我写模式」**：跳到新建会话页，工作区是当前工作区，智能体由用户照常自己选，任务预填为：「先运行 `"$TETHER_CLI" discuss modes --guide` 了解写法，再在 `.tether/` 下新增一个讨论模式：<用户描述>。写完运行 `discuss modes --check` 和 `--dry-run`，直到都通过」。

## 10. 兼容

- 契约只加不删；`DiscussionConfig.preset` 继续存模式 id。
- **旧房间**（`mode_snapshot` 为空）在 `NewConn` 时迁移：
  - 按 `preset` 取内置模式作为快照。
  - 没有 `entry_id` 的旧发言按序号赋确定性 id。
  - 把 `seq <= last_seen_rev` 的他人发言写进 `seen_entry_ids`，并保持 `review_defects_test.go` 里游标相关的不变式。
- **内置三种模式改写成脚本后行为不变**。验收方式：现有 `discussion_test.go` 和 `review_defects_test.go` 全部通过。只有「review 第二阶段的 kind」一类断言允许按 §6 的推导规则调整，每改一处都要在提交说明里列出。
- **旧客户端**：照旧收到 `DiscussionProgress` 和旧的发言字段，不认识的 `DiscussionGraph` 会被忽略。

## 11. 分期

| 阶段 | 内容 | 验收 |
|---|---|---|
| **P1a 语言与引擎** | proto；Starlark 宿主与 §5 全部原语；辅助库；内置三种模式改写成 `.star`；清单两层加载与检查；`ListDiscussionModes`；建房快照与旧房间迁移；`can_edit`；CLI `discuss modes`（含 `--check`、`--dump`、`--dry-run`、`--guide`，dry-run 先只打轨迹）；Web 和安卓改调 `ListDiscussionModes`，按 `fields` 渲染胶囊 | 现有讨论测试按 §10 通过。新增测试只写这些：`see` 的函数形式和暗信息事后补发；预算耗尽进 `finale`；`/summarize` 进 `finale`；插话拒收规则；脚本报错带回溯；取消能唤醒阻塞中的 `ask`；`--check` 对每类错误各一例。hub 端到端用 fake CLI 跑一个自定义模式 |
| **P1b 讨论树** | 轨迹 → 树；`layout.go`；`DiscussionGraph`；Web SVG 卡片与展开画布；安卓 Canvas 卡片与全屏画布；`--dry-run` 打 ASCII 树（和 `layout.go` 共用同一份树） | 布局单测（无重叠）；浏览器和安卓模拟器截图：committee 一张、淘汰赛一张 |
| **P1c 新玩法** | 内置新模式「方案淘汰赛」和「主持人点名」，直接回应「讨论单调」的反馈；「让智能体帮我写模式」按钮；文档里放红蓝审计示例 | 4 人、5 人（含轮空）淘汰赛的 dry-run 和集成测试；裁判没给出有效胜者时转问用户 |
| **P2** | 同一组原语的 stdio JSON 协议，任意语言都能写主持人；`load` 本地模块（快照改成多文件）；跨 run 的持久状态 `room.state`；Worktree 竞技场（可写角色各开 worktree 实现并跑测试，评审阶段拿到 diff 和测试结果互评，胜出分支一键 handoff）；从讨论树任一节点分叉出对照讨论室；跨节点参与者 | 另立规范 |

P1a 合入时同步改写 `tech-route.md` §5.6。
