# 讨论模式的编辑入口：实施计划

> 承接 [discussion-modes.md](discussion-modes.md)。仓主反馈：「没有人手动编辑的地方」「复制后改动会同步吗」「我们已经有 IDE 了」，而且一开始没发现模式能自定义。交互方案经和 Antigravity 讨论、仓主确认后定稿如下。分支 `feat/discussion-mode-editing`，基于 `feat/discussion-preview`（建房页流程预览）。
>
> 工作规则与前几期相同：不写防御性代码；只写本文列出的测试；worktree 里不跑任何 pnpm；Go 检查手动全量跑；英文 Conventional Commits；不推送、不合并。

## 1. 定位

- **建房页负责发现和启动**：列模式、选模式、看流程预览、开讨论室，并提供进入编辑的入口。
- **IDE 负责编辑和验证**：在 Monaco 里改清单和脚本，保存后顶部的「模式预览条」当场校验并试跑，改完一键回到建房页试用。
- 第一期只编辑仓库级 `.tether/`。安卓不做编辑。

## 2. 两种自定义，语义分开

| 操作 | 结果 | 卡片角标 | 撤销 |
|---|---|---|---|
| 自定义此模式（内置或用户级模式） | 在仓库 `.tether/` 写一份**同 id** 的覆盖版（清单条目加脚本副本），这个仓库里该模式就是改过的版本 | 内置被覆盖时为「已自定义」，其余为「仓库」 | 恢复默认（删掉覆盖版） |
| 基于此新建模式（任意模式或空白骨架） | 写一个**新 id** 的模式，原模式不动 | 仓库 | 删除模式 |

覆盖版和新建模式都是仓库里的普通文件：各端（Web、桌面、安卓）都从节点读取，保存后新开的讨论室就生效；提交进 git 就能同步到别的机器。内置模式以后升级不会自动合进覆盖版，确认框里写明这一点。已开的讨论室保留创建时的快照，不受影响，这一点用小字提示，不弹警告。

## 3. 契约（`session.proto`，只加不删）

```protobuf
service SessionService {
  // Writes a workspace override (same id) or a new mode into <workspace>/.tether/.
  rpc CreateDiscussionMode(CreateDiscussionModeRequest) returns (CreateDiscussionModeResponse);
  // Removes a workspace mode: deletes the override (restore default) or the custom mode.
  rpc DeleteDiscussionMode(DeleteDiscussionModeRequest) returns (DeleteDiscussionModeResponse);
}

message DiscussionModeInfo {
  // 1..4 unchanged
  bool overrides_builtin = 5;   // a user or workspace mode whose id is a built-in id
}

message CreateDiscussionModeRequest {
  string workspace = 1;
  string from = 2;        // template mode id; empty = blank skeleton
  bool override = 3;      // true: same id as `from` (from must be builtin or user); false: new mode
  string id = 4;          // new mode id (override = false)
  string title = 5;       // new mode title (override = false)
}
message CreateDiscussionModeResponse {
  string manifest_path = 1;   // workspace-relative, e.g. ".tether/discussion-modes.json"
  string script_path = 2;     // workspace-relative, e.g. ".tether/modes/committee.star"
  string id = 3;
}

message DeleteDiscussionModeRequest {
  string workspace = 1;
  string id = 2;
}
message DeleteDiscussionModeResponse {}
```

## 4. 节点端（Q1）

- `discussion/modes.go`：
  - `LoadModes` 填 `overrides_builtin`。
  - 新增 `CreateMode(workspaceDir, req)` 和 `DeleteMode(workspaceDir, id)`。
- **Create**：
  - 校验：`override` 时 `from` 必须是内置或用户级模式，并且仓库清单里还没有这个 id；新建时 `id` 合法、不和任何已加载模式重名（`AlreadyExists`），`title` 非空。
  - 清单条目从模板复制（标题、描述、角色、预算）。新建时换成新的 `id` 和 `title`；空白骨架用内置的 `modes/skeleton.star` 和一个最小角色集合（`member` 2–6 人，`maxRounds: 3`）。
  - 脚本写到 `.tether/modes/<id>.star`（id 里的 `-` 换成 `_`），文件已存在就报 `AlreadyExists`。
  - 清单写法：不存在就新建 `{ "modes": [ … ] }`（两空格缩进）；存在就用 hujson 解析，再用 Patch 追加到 `/modes/-`，保留原有注释和格式。
- **Delete**：用 hujson Patch 删除仓库清单里该 id 的条目；如果它的脚本在 `.tether/` 下，并且没有被其他条目引用，就一并删除。仓库清单里没有这个 id 就报 `NotFound`。「恢复默认」和「删除」都用它。
- `session.Manager` 转发，校验工作区路径；`svc_session.go` 只做转发。
- **CLI 不加命令。**
- **测试（只有这 3 个）**：
  1. 覆盖内置 committee：`LoadModes` 里 committee 的来源为 workspace，`overrides_builtin` 为真，脚本文件存在；再 Delete 后恢复为 builtin，脚本被删掉。
  2. 往一份带注释的现有清单里新建模式：注释保留，新条目可加载。
  3. 新建时 id 和已有模式重名，返回 `AlreadyExists`。
- **请先单独提交 proto 和 `make gen` 的产物。**

## 5. Web（Q2）

### 5.1 路由

- 新建会话页的 search 增加 `kind=discussion` 和 `mode=<id>`，进入时直接切到「讨论室」并选中该模式。
- `/ide/$node/$workspace` 的 search 增加 `file=<工作区相对路径>`，进入时在编辑器里打开这个文件。

### 5.2 建房页（`DiscussionSetup.tsx`、`NewSession.tsx`）

- **刷新**：窗口重新获得焦点时重新拉取 `ListDiscussionModes`，并把模式列表的版本号计入流程预览的请求键，所以同 id 的脚本改了之后预览也会更新。
- 去掉顶部的「让智能体帮我写模式」按钮。
- **模式网格末尾加一张虚线卡片**：
  - 标题「新建自定义模式」，副文案「让智能体编写，或在 IDE 手动创建」。
  - 没选工作区时禁用，并提示「请先选择工作区」。
- **每张卡片右上角加「⋯」菜单**（平时淡显，悬停或选中时加深）：
  - 内置：「自定义此模式」「基于此新建模式」
  - 仓库（覆盖了内置）：「在 IDE 中编辑」「基于此新建模式」「恢复默认」
  - 仓库（自定义模式）：「在 IDE 中编辑」「基于此新建模式」「删除模式」
  - 用户级：「复制到当前仓库以编辑」（即覆盖，底部灰字「用户级配置位于工作区外」）
- **角标**：`overrides_builtin` 为真的仓库模式显示「已自定义」，代替「仓库」。
- **坏掉的仓库模式**：卡片底部加「在 IDE 中修复」，打开清单。错误原文里带脚本文件名和行号时，改为打开脚本。
- **「新建讨论模式」弹窗**，二选一：
  - 「让智能体帮我写」：
    - 文本框占位「描述你想要的讨论流程，例如：安全红蓝对抗、三轮方案评审…」，主按钮「打开 IDE 开始编写」。
    - 点击后，先用 `updateDraft("ide-new:<工作区>")` 把任务写进 IDE 智能体面板的新对话草稿，再跳到 IDE。仓库清单存在时用 `file` 打开它。
    - 任务文本：「先运行 `"$TETHER_CLI" discuss modes --guide` 了解写法，再在 `.tether/` 下新增一个讨论模式：<用户描述>。写完运行 `"$TETHER_CLI" discuss modes --check` 和 `"$TETHER_CLI" discuss modes --dry-run <id>`，直到都通过。」
  - 「手动从模板创建」：
    - 模板下拉「空白骨架」加上所有有效模式；输入「模式名称」「模式 ID」（ID 默认 `<模板 id>-custom`，空白骨架时默认 `my-mode`）；说明「文件将写入当前仓库 .tether/」。
    - 主按钮「创建并在 IDE 中打开」，加载中显示「正在创建…」，失败时红字显示错误原文。
    - 成功后跳到 IDE 打开 `script_path`。
- **确认框**：
  - 自定义此模式：「将在当前仓库 .tether/ 创建「<标题>」的覆盖副本。后续内置模式更新不会自动合并，随时可「恢复默认」；已有讨论室不受影响。」按钮「取消」「创建并编辑」，成功后在 IDE 打开脚本。
  - 恢复默认：「将从 .tether/discussion-modes.json 移除「<标题>」的覆盖并恢复内置版本；已有讨论室不受影响。」按钮「取消」「恢复默认」。
  - 删除模式：「将从 .tether/discussion-modes.json 删除「<标题>」及其未被引用的脚本文件；已有讨论室不受影响。」按钮「取消」「删除」。
- 基于此新建模式：打开同一个弹窗，直接定位到「手动从模板创建」，并预选这个模式作模板。

### 5.3 IDE 模式预览条（`EditorArea.tsx`）

- **出现时机**：当前文件是工作区的 `.tether/discussion-modes.json`，或者被某个仓库模式引用的 `.star` 时，在面包屑下方显示一条紧凑的状态栏。对应关系用 `ListDiscussionModes` 返回的路径和 `script` 字段计算。清单里有多个模式时，提供下拉选择预览哪一个，默认第一个（或 `?mode=` 指定的那个）。
- **刷新时机**：打开文件时和每次保存后，重新拉取 `ListDiscussionModes` 并调用 `PreviewDiscussion`。参与者按模式的通用默认规则，用本节点的智能体自动生成。
- **各状态**：
  - 加载中：「正在校验并试跑「<标题>」…」
  - 成功：「✓ <标题> · 阶段 A → 阶段 B → …」，加上按钮「重新试跑」「查看流程图」（复用 `DiscussionGraphDialog`）「去建房试用 ↗」（跳到新建会话页并带上 `kind=discussion&mode=<id>`），右侧淡灰小字「仅影响新建讨论室」。
  - 有未保存修改：多一个角标「未保存（保存后刷新预览）」。
  - 出错：红底「⚠ <错误原文>」，加按钮「重新试跑」。错误原文里有当前文件的 `文件名:行:列` 时，点击跳到那一行。
- 行内红色波浪线、侧栏的模式分组都放到以后再做。

## 6. 安卓（Q3，小）

- 角标支持「已自定义」。
- 每张卡片的菜单只有「让智能体修改此模式」：开一个普通新会话，预填「先运行 … --guide 了解写法，再修改 .tether/ 下 id 为 <id> 的讨论模式：（在这里描述要改什么）。改完运行 --check 和 --dry-run <id>，直到都通过。」内置模式写成「先在 .tether/ 下为内置模式 <id> 创建同 id 的覆盖版，再修改…」。
- 虚线卡片「新建自定义模式」只提供智能体入口（沿用现有的预填逻辑）。
- 不做编辑，不做复制，不做删除。

## 7. 收尾

- 合并分支，全量 Go、Web、安卓检查，更新 `tech-route.md` §5.6 和 M11。
- 浏览器截图验证这些流程：发现入口、覆盖后编辑、预览条的成功和出错、回建房试用、恢复默认、新建弹窗。
