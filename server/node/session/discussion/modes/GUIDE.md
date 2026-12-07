# 自定义讨论模式编写指南

每个自定义讨论模式由两样东西组成：
1. **清单文件 `discussion-modes.json`**（JSONC，支持注释与尾逗号）——声明模式元数据、角色约束、默认预算和脚本路径。
2. **Starlark 脚本（`.star`）**——用 Python 风格语法组合原语，决定讨论怎么进行。

建房页和 IDE 可以直接新建、覆盖和编辑模式，也可以按以下格式手动维护文件。

## 1. 文件位置与覆盖顺序

- **仓库级**（可提交共享，优先级最高）：`<workspace>/.tether/discussion-modes.json`
- **用户级**：`<node-root>/discussion-modes.json`（默认 `~/.tether/node/discussion-modes.json`）
- **内置**：`committee`、`oxford`、`review`、`knockout`、`moderated`

同 `id` 按 **仓库 > 用户 > 内置** 覆盖。`script` 路径相对于所在 `discussion-modes.json` 的目录。

## 2. 清单格式 `discussion-modes.json`

```jsonc
{
  "modes": [
    {
      "id": "my-mode",                  // 必填：^[a-z0-9][a-z0-9_-]{0,63}$
      "title": "我的模式",              // 必填：显示名称
      "description": "简要说明玩法。",
      "script": "modes/my_mode.star",   // 必填：相对当前清单目录的 .star 路径
      "roles": [
        {
          "id": "member",               // 必填：同模式内唯一
          "label": "成员",
          "prompt": "你的角色定位和行为准则。",
          "canEdit": false,             // 可选：true 时参与者子会话非只读，走正常审批冒泡
          "isChair": false,             // 可选：默认主席角色
          "minCount": 2,
          "maxCount": 6                 // 0 表示不限
        }
      ],
      "defaults": {
        "maxRounds": 4,                 // 必填：≥ 1，脚本循环靠轮数上限兜底结束
        "maxWallSeconds": 1800,
        "maxCostUsd": 0
      }
    }
  ]
}
```

- 顶层允许 `"$schema"`，不允许其他未知字段；模式条目中不能填写 `"scriptSource"`。
- 坏掉的模式不会影响同文件的其他模式，会在模式列表中附带错误原文。

## 3. Starlark 原语参考

脚本必须定义单参数顶层函数 `def run(room):`，可选定义 `def finale(room):`。

- 方言已开启 `while`、递归、`set`、全局重赋值。
- **注意 Starlark 特性**：没有 `try/except`，没有 `class`，没有 f-string（请用 `"%s" % x` 或 `"{}".format(x)`）。
- 只要定义了 `finale(room)`，无论 `run(room)` 正常 `return`、达到预算上限还是收到 `/summarize`，引擎都会在 5 分钟宽限期内调用 `finale(room)`（用户手动中断或脚本报错时不调用）。

### 3.1 只读成员

| 名称 | 类型 | 说明 |
|---|---|---|
| `room.topic` | `str` | 本次 run 的用户消息 |
| `room.participants` | `list[Participant]` | 参与本次 run 的人（`@` 两人以上时仅含被提及者与主席） |
| `room.chair` | `Participant` | 主席 |
| `room.by_role(id)` | `list[Participant]` | 指定角色的所有参与者 |
| `room.entries` | `list[Entry]` | 本次 run 的全部发言；空闲时 `/summarize` 进 `finale` 则为整房历史 |
| `room.rounds` | `int` | 已完成的 `ask` 批次数 |
| `room.cost` / `room.elapsed` | `float` / `int` | 本次 run 的费用（USD）和耗时（秒） |
| `room.budget` | `struct` | `max_rounds`、`max_wall_seconds`、`max_cost_usd` |
| `room.steers` | `list[str]` | 尚未送达的用户插话 |

- `Participant` 字段：`id`、`name`、`role`、`agent`、`model`
- `Entry` 字段：`id`、`participant`、`stage`、`text`、`fields`（`dict`，包含 `outputs` 声明的每个键，解析缺失时值为 `None`）

### 3.2 阻塞动作

- **`room.ask(who, prompt, see="new", outputs={}, parallel=True, group="") -> list[Entry]`**
  - `who`：单个 `Participant` 或 `list[Participant]`。
  - `prompt`：本步指令（上下文头、角色 prompt、议题、可见发言、插话和输出字段要求由引擎自动拼接）。
  - `see`：每个参与者看到的他人发言（不含自己）：
    - `"none"`：不提供任何发言
    - `"new"`：该参与者尚未看过的发言（增量）
    - `"all"`：`room.entries` 全部
    - `list[Entry]`：指定条目列表
    - `fn(participant) -> list[Entry]`：按参与者动态筛选（适合暗信息玩法）
  - `outputs`：声明末尾 `<!-- discussion-meta -->` 结构化字段，例如 `{"SCORE": "number", "VOTE": ["A", "B"], "STANCE": "text", "OK": "bool"}`。
  - `parallel=False`：按顺序逐个发言，后一位可见前一位（受 `see` 约束）。
  - `group`：讨论树分组名（如一场对决）；同一次阶段访问内同名的分组会自动合并到一个分组节点下；不填且该阶段只有一次 `ask` 时直接挂在阶段下。
  - 返回本批成功发言的 `Entry` 列表；整批全部失败时中止本次 run。
- **`room.ask_user(question, options=[]) -> struct(choice, text)`**：在时间线发提问卡片等待用户回答（支持点选或自由输入），等待期间暂停墙钟预算。
- **`room.say(text)`**：主持人在时间线发一条提示消息。

### 3.3 显示原语

- `room.stage(name)`：设置当前阶段名，进度卡、发言标签与讨论树按它分组。
- `room.link(a, b, label="", kind="link")`：在讨论树上连接两条发言；`kind` 可取 `"link"`（默认）或 `"advance"`（锦标赛晋级实线高亮）。
- `room.mark(entry, state)`：标记节点状态，取 `"winner"`、`"eliminated"` 或 `"highlight"`。
- 发言中 `@参与者` 会自动推断 `reply` 边。

### 3.4 辅助库

`load` 仅允许加载内置辅助库 `@tether//discussion.star`：

```python
load("@tether//discussion.star", "all_pass", "converged", "majority", "count", "can_stop")
```

- `all_pass(entries)`：非空且全员 `STATUS == "PASS"`
- `converged(entries, key="STANCE")`：至少 2 人、无 `BLOCKED`，且 `key` 规范化后一致
- `majority(entries, key)`：严格过半的取值，否则 `None`
- `count(entries, key, value)`：统计 `fields[key] == value` 的条数
- `can_stop(room)`：等价于 `len(room.steers) == 0`

## 4. 完整示例（内置 `committee`）

```python
load("@tether//discussion.star", "all_pass", "converged", "can_stop")

META = {
    "STANCE": "text",
    "CONFIDENCE": ["high", "medium", "low"],
    "STATUS": ["CONTINUE", "PASS", "BLOCKED"],
}

def run(room):
    room.stage("独立盲答")
    room.ask(
        room.participants,
        "请独立分析当前议题，给出你的方案、核心依据与风险评估，不要猜测他人观点。",
        see = "none",
        outputs = META,
    )
    room.stage("交叉质询")
    while True:
        res = room.ask(
            room.participants,
            "请阅读其他成员的新发言，逐条回应具体论点并给出代码路径、事实或逻辑依据；没有实质反证不轻易改变原立场；若无新观点请将 STATUS 设为 PASS。",
            outputs = META,
        )
        if can_stop(room) and (all_pass(res) or converged(res, "STANCE")):
            return

def finale(room):
    room.stage("主席总结")
    room.ask(
        room.chair,
        "作为主席，请综合全过程分三节输出定稿：1) 已达成共识；2) 仍有分歧的点与各方最强证据；3) 综合建议与下一步。",
        see = "all",
    )
```

### 进阶示例：红蓝审计（暗信息与人工介入）

需要定义 `red`（红队）与 `blue`（蓝队）两个角色，清单中设置 `"defaults": { "maxRounds": 6 }`：

```python
def run(room):
    red, blue = room.by_role("red"), room.by_role("blue")
    room.stage("红队暗探")
    room.ask(
        red,
        "秘密列出 3 条最高危的攻击路径。",
        see = "none",
        outputs = {"SEVERITY": ["LOW", "HIGH", "CRITICAL"]},
    )
    room.stage("蓝队盲审")
    room.ask(
        blue,
        "独立审计薄弱点。",
        see = lambda p: [e for e in room.entries if e.participant.role == "blue"],
    )
    room.stage("攻防对质")  # 红队暗探条目此时才经由 "new" 对蓝队揭晓
    for visit in range(1, 4):
        res = room.ask(
            red + blue,
            "对质并给出当前安全分。",
            outputs = {"SCORE": "number"},
            parallel = False,
        )
        scores = [e.fields["SCORE"] for e in res if e.fields["SCORE"] != None]
        if scores and min(scores) >= 8:
            return
        if visit >= 2 and scores and min(scores) <= 4:
            if room.ask_user("高危分歧未收敛，怎么办？", options = ["继续加固", "直接终审"]).choice == "直接终审":
                return

def finale(room):
    room.stage("终审报告")
    room.ask(room.chair, "综合攻防结果输出最终安全评估与整改清单。", see = "all")
```

## 5. 检查与试跑

写完清单和脚本后，先做静态校验，再用假参与者试跑，直到两项全部通过：

```bash
# 查看已发现的模式
"$TETHER_CLI" discuss modes

# 导出内置模式作为模板
"$TETHER_CLI" discuss modes --dump committee

# 静态校验用户级与当前工作区的清单和脚本（有错退出码非 0）
"$TETHER_CLI" discuss modes --check

# 用假参与者零 token 试跑，打印阶段轨迹、可见条目与结束原因
"$TETHER_CLI" discuss modes --dry-run my-mode [--participants claude,codex,...] [--seed N]
```
