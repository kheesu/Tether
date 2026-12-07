# IDE 模式技术路线

状态：P0 到 P2 和 P5 已完成，合并在 `feat/ide`，2026-12-03。由 Claude Code 与 Antigravity 协商一致，按用户的两条要求实施：外观尽量复刻 Cursor（第 12 节）；既要网页显示也要原生显示，桌面端走“原生编辑器加网页对话”的混合窗口（第 14 节）。第 8 节的各项按默认做法执行。还没做的：G0 真机验收（第 10 节）、合并回 `main`、部署，这三件由用户决定。P3a（第 15 节）已合入；对齐 Cursor 的第二轮（含 P3b、语言服务、插件中心）见第 17 节。

执行方式：工作包优先派给 Antigravity；它的服务过载（503）时重试一次，再失败就改派给 Claude 会话，在同一个 worktree 里接着做。

## 1. 目标

在 Web 和桌面端里加一个仿 Cursor 的 IDE 模式：左边是智能体对话，中间是 Monaco 编辑器，右边是文件树。智能体改了文件，中间实时显示整文件的红删绿增，可以逐块接受或拒绝，也可以直接手改。

硬要求：IDE 模式不能和现有的智能体割裂。它不是另一个应用，而是同一个会话、同一套面板、同一条事件流上的另一种布局。

节点是唯一的“大脑”：会话、文件、审阅基线、写文件都在节点上；每个客户端只是接收事件流、把它画出来的一块屏幕。现在已有两块：Web（网页）和安卓（原生）。IDE 先在 Web 上做（第 3–13 节，桌面端的 Tauri 外壳直接用它）；原生桌面端是第三块屏幕，见第 14 节。所以契约必须与屏幕无关：任何一块屏幕都只靠第 6 节的接口完成编辑和审阅。

不做的事：

- 不做第二套界面外壳，不 fork 任何编辑器。
- 不做多编辑组拖拽分屏、三方合并器、自定义图标包。这类重型操作继续交给“在 Zed / VS Code / Winc 中打开”。
- 手机浏览器不加载 Monaco，保持现有只读预览。
- 安卓原生端不做编辑器。

## 2. 依据

- Cursor 3.32.25 的安装包里，智能体窗口是一个独立程序：自己写的 React 外壳，文件编辑器是 Monaco 的独立版，没有带上 VS Code 的整套界面。我们走同一个思路：外壳自己写，内核用 Monaco。
- 实测（monaco-editor 0.58 加 @shikijs/monaco，测试台在仓库外 `/root/1tether-work/editor-bench`）：
  - 精简入口 gzip 1.12 MB，另有 worker 341 KB，加载约 0.5 秒。必须懒加载。
  - 自带的单栏对比视图：25 处改动滚动约 20 ms 一帧；300 处改动在开着“折叠未改动段落”时约 45 ms 一帧，关掉折叠约 20 ms。
  - 逐块接受/拒绝按钮要自己挂，约 70 行。
  - 用 Shiki 出颜色时，括号配对和缩进规则要另外注册 Monaco 自带的语言配置。
- 节点上所有 git 操作都是调用系统的 `git` 命令（`server/node/git`），没装 git 的机器要有兜底。
- Claude 和 Codex 经常用命令行改文件，这类改动不会出现在时间线的 `FileChange` 里。所以红绿对比不能以驱动的上报为准。

## 3. 布局

（2026-12-04 已被第 16 节取代：IDE 不再是会话页里的布局预设，而是整窗切换的独立工作台。下面保留原文备查。“文件”面板里的 Monaco 编辑保留。）

原地升级现有的“文件”面板，不新增面板类型。

- `FilesPane` 现在就是“标签页 + 预览 + 文件树”，`FilesState` 已有 `treeSide` 和 `treeWidth`。把标签页的内容从只读的 `FilePreview` 换成 Monaco；图片、PDF、二进制文件继续用 `FilePreview`。
- IDE 模式是 `state/panes.ts` 上的一个布局预设：
  - 收起应用侧栏（会话列表）。
  - 对话收窄到约 380–420 px。
  - 面板区单列，只放 `files`，文件树在右侧。这一列要给明确的宽度（约为面板区减去对话宽度），不能落回 `paneSizes.ts` 默认的 45%。
  - 第二列仍可按需打开浏览器预览、终端、更改。第二列打开后 `files` 列变窄，文件树自动折成按钮，沿用现有窄屏浮层逻辑。
- 入口是 `ChatHeader` 右侧的一个“IDE”按钮，配快捷键。进入时按 scope 记下原布局和侧栏状态，退出时恢复。来回切换不销毁已打开的标签、未保存的内容、光标和滚动位置、终端连接。
- 退化：
  - 宽度放不下三段时，退成“对话 + 单列面板”，面板内标签切换。
  - 更窄时沿用现有的浮层。
  - 手机上隐藏“IDE”按钮。
  - 双会话分屏（`state/split.ts`）与 IDE 模式互斥，进入一个就退出另一个，状态保留。

## 4. 与智能体的连接点

原则：节点上的磁盘内容和审阅基线是红绿对比的唯一依据；驱动上报的 `FileChange` 只当作“它刚动了哪个文件”的提示。这样五种驱动和命令行改文件都一视同仁。

1. **改文件时编辑器跟随。** 节点在文件变化时推送 `ReviewChanged`。已打开的标签如果没有未保存的手改，就原地刷新内容，保持滚动位置；如果有，绝不覆盖，在编辑器顶部给出冲突提示。提供“跟随智能体”开关，默认开，用户手动切过标签后自动暂停：开着时自动切到智能体最新改的文件并滚到第一处改动。
2. **对话里点文件和工具卡片。** 沿用 `openFile.ts` 的 `openSessionFile`。目标文件有待审阅改动时，直接以红绿视图打开并定位。历史工具卡片仍可查看它自带的那段 diff。
3. **选中代码进输入框。** 沿用 `state/annotations.ts`。给 `TextAnnotation` 加可选的文件位置（路径、起止行）。在 Monaco 里选中后按快捷键或点浮条，生成一个引用挂进当前会话的输入框。
4. **接受和拒绝默认不通知智能体。** 接受只是用户确认。拒绝是把磁盘改回去，智能体下次读文件自然看到。不因为点了拒绝就自动开新一轮。另外提供“拒绝并说明原因”：执行拒绝的同时，把那段改动挂进输入框，由用户补一句再手动发送。
5. **与“更改”面板的分工。** 编辑器里的审阅视图负责待审阅改动。`DiffPane` 保留为 git 面板（全部、已暂存、未暂存、某次提交，以及暂存、提交、丢弃）。`DiffPane` 里原来靠拼接 `FileChange` 得到的“本会话”范围，改成读取节点的待审阅文件列表，点条目在编辑器里打开。
6. **改动的归属。** 基线绑定物理目录（`session.worktree_path`，没有则是工作区目录），不绑定会话：
   - 两个会话改同一个目录，共享一份待审阅改动。用独立 worktree 的会话天然独立。
   - Rewind 只回滚对话，不动磁盘，也不动基线。
   - Fork 出的会话与原会话同目录则共享，开了独立 worktree 则独立。
   - 本机子智能体、讨论室成员改的是同一个目录，自然进入同一份待审阅改动。
   - 跨节点委派的子会话，改动在远端节点的目录里，在那个子会话里审阅。

## 5. 审阅基线（节点端）

节点是磁盘和基线的唯一 owner；浏览器只拥有未保存的编辑内容。

### 5.1 存储

用节点已有的 SQLite 加一个内容寻址的文件目录 `<root>/review/blobs/`，不建影子 git 仓库，不往用户的 `.git` 里写任何东西。

- 每个目录一条记录：目录、模式（git 或快照）、基线提交号。
- 一张覆盖表：目录、相对路径、状态（存在或不存在）、内容哈希。

### 5.2 目录是 git 仓库且机器上有 git

- **建立基线**：记下当前 `HEAD` 的提交号；再用 `git status` 找出此刻已经改过的文件，把它们现在的磁盘内容存进覆盖表（未跟踪文件记当前内容，已删除的记为不存在）。
- **取某个文件的基线内容**：先查覆盖表，没有就从基线提交里取。
- **列出待审阅文件**：相对基线提交有差异的文件，加上未跟踪文件，再去掉磁盘内容已经等于基线的。
- **接受**：只更新覆盖表，不起 git 进程，不碰用户的暂存区。所有文件都与磁盘一致时，清空覆盖表并把基线提交号推进到当前 `HEAD`。
- 所有 git 调用固定带上关闭换行转换和权限位比较的参数，避免 Windows 上出现整文件假差异。

### 5.3 不是 git 仓库，或机器上没有 git

只有一条兜底路径：用 Go 遍历目录做快照，带内置忽略表（`.git`、`node_modules`、`target`、`.venv`、`dist`、`build`，有 `.gitignore` 就一并遵守）。文件数或大小超过上限时不做快照，界面明确提示“此目录无法审阅”，编辑器照常可用。

### 5.4 基线什么时候推进

- 一轮开始时，如果没有待审阅改动，就把基线推进到当前状态。有待审阅改动则保留，多轮的改动累积到用户接受为止。
- 节点自己执行的切分支等操作成功后，没有待审阅改动就直接推进基线。
- 取待审阅列表时如果发现 `HEAD` 已经不是基线提交，返回一个标志；界面在审阅栏顶部提示，并给出“以当前状态为新基线”的按钮。用户在别处切分支、pull、rebase 都靠这条兜住。
- 基线提交读不到时（被 amend 或 rebase 后回收），以当前状态重建基线并提示一次。

### 5.5 接受与拒绝

- **整文件接受**：基线变成当前磁盘内容。
- **整文件拒绝**：磁盘恢复成基线内容；新增的文件则删除。
- **单块接受**：前端算出接受后的新基线文本，交给节点保存，带改前改后的哈希校验。节点不自己做按块合并，因为改动块是 Monaco 算的，两边各算一遍边界可能不一致。文件有未保存的手改时，先保存再接受，不把没落盘的内容写进基线。
- **单块拒绝**：在编辑器里把那一块改回去，可以撤销。文件原本没有未保存内容就立即落盘；原本已有未保存内容则保持未保存，由用户自己保存。

### 5.6 并发

每个目录一个 owner，所有修改都经它排队。保存文件带期望哈希，对不上就返回 `FAILED_PRECONDITION`，前端给出三个选择：查看与磁盘的差异、强制覆盖、放弃本地内容重新加载。

## 6. 契约变更

只增不改，过 buf 的 FILE 级检查。字段的具体形状在 P0 定稿。

- `file.proto`：`ReadFileResponse` 增加内容哈希；新增 `WriteFile`（带期望哈希，保留文件原有权限位）。
- 新增 `review.proto` 的 `ReviewService`：
  - 列出某个目录的待审阅文件，以及 `HEAD` 是否已偏离基线。
  - 取某个文件的基线文本和当前文本。
  - 按路径接受、按路径拒绝。
  - 设置某个文件的基线文本（单块接受用）。
  - 以当前状态重建基线。
- `event.proto`：`Event.kind` 增加 `ReviewChanged`（编号 26）。
- 第一版的审阅和编辑目标是工作区目录，请求里用 `workspace` 定位，与现有的 `FileService`、`GitService` 一致。用独立 worktree 的会话，它的文件目前在各面板里都是“工作区外的只读文件”，第一版保持这样；让 IDE 以会话的 worktree 为根是 P2 之后的第一个后续项，届时给这些请求加可选字段，不破坏契约。

hub 按路径前缀原样转发，不需要改。

## 7. Monaco 落地

- **加载**：`React.lazy` 动态导入，只在桌面或宽屏上实际打开文本文件或进入 IDE 模式时加载。单独分包，靠 `assets/` 的长期缓存，业务代码发版不重新下载它。
- **Worker**：用 Vite 的 `?worker` 导入精简的 `editor.worker`，不引入第三方 Monaco 插件，不带内置的 ts、css、json 语言服务。内嵌进 hub 和 Tauri 时都是同源加载；Tauri 目前没有内容安全策略，以后加的话要放行同源 worker。
- **入口**：只引编辑功能，不引内置语言定义。颜色交给 Shiki，和聊天里的代码块用同一套主题；括号、注释、缩进规则从 Monaco 自带的语言定义里按需取。
- **红绿视图**：没有待审阅改动的文件用普通编辑器，有的自动切到自带的单栏对比视图。改动块不超过 50 处时折叠未改动段落，超过就关掉折叠。逐块按钮只给可视范围内的改动块挂。
- **标签页**：在 React 树之外维护一个 model 池，按“工作区 + 路径”索引，存 model、基线 model、视图状态、已保存版本号、内容哈希。切标签只换 model。未保存的判定用版本号比较。关闭没有未保存内容的标签就释放，总数设上限。
- **大文件与二进制**：二进制、图片、音视频、PDF 走 `FilePreview`。超过读文件上限的文本保持只读预览。很大的文本或单行超长的文件关掉高亮和折行。
- **主题**：读 `index.css` 的变量来定义 Monaco 主题，监听深浅色切换。本仓的主题变量是十六进制，可以直接用。
- **快捷键**：`lib/keybindings.ts` 现在在全局抢先拦截，只区分了终端。要给编辑器容器加标记，加一条“焦点在编辑器里”的规则：
  - 让给 Monaco：`mod+f`、`mod+/`、`mod+k`。
  - 始终归外壳：`mod+p`（跳文件）、`mod+s`（保存当前标签）、`mod+l`（选区进对话）、IDE 模式切换，以及现有的侧栏、终端、设置快捷键。
- **语言服务**：放在后面的阶段。现在创建 model 时就把 URI 规范定好（包含节点、工作区、相对路径），以后接 Monaco 自带的 LSP 客户端时不用返工。

## 8. 待用户确认

以下各项给出了默认做法，用户不改就按默认执行。

1. **IDE 模式里的终端**：默认不常驻，按快捷键在第二列打开。
2. **插件能不能改编辑器本身**：默认不能。插件只管“跑命令并显示结果”，做在节点端。
3. **运行结果怎么看**：默认两者都有。长时间运行或要交互的进终端；需要标出报错位置的，走输出面板并在代码里画红线。
4. **真机关卡**：见第 9 节 G0。

## 9. 分期

契约先行。P1 的三个工作包互不依赖，可以交给不同会话并行，各自在独立 worktree 里做。

| 阶段 | 内容 | 依赖 | 验收 |
| --- | --- | --- | --- |
| G0 | 用户在 Mac 的桌面端里打开测试页（节点 `127.0.0.1:5791`）试 Monaco | 无 | 中文输入法的候选框位置、退格、标点正常；滚动流畅；`⌘S`、`⌘F`、`⌘/` 没被窗口吞掉 |
| P0 | 契约：`file.proto`、`review.proto`、`event.proto`，`make gen` | G0 | `buf lint`、breaking 检查、`make test` 通过 |
| P1-A | 节点：`WriteFile`、审阅引擎、一轮开始时的基线推进 | P0 | Go 测试覆盖 git 仓库、建基线时已有脏文件、非 git 目录、超限目录、worktree、两个会话同目录、哈希冲突；`GOOS=windows go vet` |
| P1-B | Web：Monaco 编辑和审阅组件（懒加载、worker、Shiki、主题、对比视图加逐块按钮、model 池、大文件兜底） | P0 | vitest 覆盖 model 池的未保存判定和改动块区间；测加载体积 |
| P1-C | Web：`FilesPane` 接入编辑器、IDE 预设、与分屏互斥、快捷键焦点规则、引用带文件位置 | P0 | vitest 覆盖布局状态、尺寸计算、快捷键规则；`tsc --noEmit` |
| P2 | 合流：`ReviewChanged` 与跟随、文件链接和工具卡片跳编辑器、`DiffPane` 的“本会话”改读审阅列表、保存冲突界面、安卓端事件流兼容 | P1 全部 | 经 hub 的端到端测试：三种假智能体改文件，到事件、审阅、接受拒绝、保存；`make android-test` |
| P3 | （已由第 17 节细化）插件：工作区脚本演进成声明式清单，表达不了的指向节点上的 Starlark 脚本；报错位置回显到编辑器 | P2 | 独立契约与集成测试 |
| P4 | （已由第 17 节改写：一条流一个语言服务器进程，浏览器端用轻量 LSP 客户端）语言服务 | P2 | 独立契约与集成测试 |
| P5 | 原生桌面端的混合窗口验证（第 14 节）：MyGo 原生编辑器和文件树，左侧嵌网页对话 | P0（代码）；P1-A 合并后连真实节点 | 三个平台都能交叉编译；用户在 Mac 上试中文输入、滚动、审阅和两种引擎的接缝 |

P2 完成后同步更新 `docs/tech-route.md`（§4.3 的服务列表、§4.4 Web、§7 事件）。

## 10. 只能在真机上验证的

开发机没有显卡、没有输入法、没有桌面环境，以下几项测不了：

- macOS 桌面端（WKWebView）：同源 worker 加载；系统拼音和第三方输入法；快捷键不被原生菜单拦截；高分屏清晰度和滚动帧率。
- Windows 桌面端（WebView2）和 Windows 原生节点：worker 加载、微软拼音、粘贴、CRLF 保留；有 git 和没有 git 两种环境下的基线和保存。
- Linux 桌面端（WebKitGTK）：渲染和滚轮。
- 远程慢网下首次打开编辑器的等待，以及第二次命中缓存。
- 手机浏览器：确认没有下载 Monaco 的分包。
- P5 的原生窗口：中文输入法、高分屏下的清晰度和滚动、原生部分和嵌入网页之间的焦点与快捷键、深浅色切换时两边是否一致。

## 11. 最容易做错的三件事

1. **状态归属失控。** 磁盘、基线、浏览器里未保存的内容、智能体，四方同时在动。守住两条：节点唯一拥有磁盘和基线，浏览器唯一拥有未保存内容；文件有未保存内容时绝不用远端内容自动覆盖。
2. **滑向重造半个 VS Code。** P1 和 P2 只做单组标签页、编辑、逐块审阅、选区进对话。
3. **两个小坑。** 前端的全局快捷键抢键；节点端把 git 方案原样套到非 git 目录或没装 git 的机器上。

## 12. 外观：对齐 Cursor

对齐的是布局和交互，用我们自己的主题变量和图标，不照搬 Cursor 的代码、配色文件和图标。

- **整体**：对话在左，编辑区占主要宽度，文件树在最右。编辑区顶部一排紧凑的标签页，下面一行面包屑。
- **标签页**：文件名；有未保存内容时关闭按钮的位置显示一个圆点，悬停时变回关闭按钮；待审阅的文件在文件名后面显示小号的 `+N −M`，绿色和红色。
- **编辑器**：等宽字体用现有的 `--font-mono-stack`，字号 13，默认不开小地图，开顶部粘滞的函数名，平滑滚动。
- **红绿**：新增行浅绿底，删除的行以只读块显示在改动上方、浅红底，行内改动的词颜色更深；行号区左侧一条细色条。颜色用 `index.css` 现有的 `--diff-addition`、`--diff-deletion` 及其前景色。
- **每个改动块**：右下角浮一组小按钮“拒绝 ⌘N”“接受 ⌘Y”，小号圆角、半透明底，鼠标移上去才完全不透明。只给可视范围内的改动块挂。
- **编辑器底部居中的悬浮审阅条**：上一处、下一处、“第 2 / 7 处”、“全部拒绝”、“全部接受 ⌘⏎”；还有别的文件待审阅时，右侧显示“下一个文件”。
- **输入框上方的待审阅摘要条**（P2）：“3 个文件待审阅 +120 −45”、“查看”、“全部接受”、“全部拒绝”。
- **智能体正在改的文件**（P2）：它的标签上显示一个脉冲点。

## 13. 工作包规格

P0 已提交在 `feat/ide`：契约（`file.proto` 的 `WriteFile` 与 `sha256`、`review.proto`、事件 `ReviewChanged`）、生成代码、Web 的 `nodeApi(...).review` 客户端、节点端 `WriteFile` 的占位实现、编辑器接口文件 `web/src/components/editor/types.ts` 及其占位实现 `index.tsx`、web 的两个新依赖。原则上不需要再改 proto。

三个包同时开发，各自一个分支，都基于 `feat/ide`。只改自己范围内的文件。

### P1-A 节点：写文件与审阅引擎（`feat/ide-node`）

范围：`server/node` 下的新包 `review`、`files`、`svc_files.go`、新的 `svc_review.go`、`node.go` 的服务注册、`session` 的一轮开始和结束处、`svc_git.go` 里会改变文件或 `HEAD` 的操作之后、`store` 的建表；`server/hub` 的端到端测试。不碰 `web/`。

要求：

1. `ReadFile` 填 `sha256`。
2. `WriteFile`：写临时文件再改名；保留原文件的权限位；按需建目录；路径校验沿用 `files` 现有的做法（不出工作区，不经符号链接出去）。`expected_sha256` 对不上返回 `FAILED_PRECONDITION`；`force` 时不检查。
3. 审阅引擎按第 5 节实现。每个目录的状态只有一个 owner，所有读写都经它。存储用节点已有的 SQLite（照 `store` 现有的建表方式）加 `<root>/review/blobs/`。
4. git 目录：基线是“提交号 + 覆盖表”。取基线内容时要得到“检出到磁盘上的形式”（`git cat-file --filters`），不要覆盖用户的换行配置，否则开了 autocrlf 的仓库里拒绝一个文件会把整份文件的换行改掉。
5. 非 git 目录或机器上没有 git：Go 遍历快照，带第 5.3 节的忽略表；超过上限（文件数 5000，单文件 1 MiB，做成包内变量以便测试）时 `availability` 为 `TOO_LARGE`。
6. 待审阅列表为空时，基线推进到当前状态（提交号取当前 `HEAD`，覆盖表按此刻的脏文件重建）。一轮开始时做一次这个检查。
7. 经 `WriteFile` 的保存：文件保存前与基线一致（不在待审阅列表里）时，保存后把它的基线也设成新内容，这样用户自己的修改不会变成待审阅；文件本来就在待审阅列表里时，基线不动。
8. 发 `ReviewChanged` 的时机：带 `FileChange` 的工具条目完成后（同一目录 300 毫秒内合并成一次）、一轮结束、`WriteFile` 之后、接受/拒绝/设置基线/重建基线之后、节点自己执行的会改变文件或 `HEAD` 的 git 操作之后。列表和 `rev` 没变就不发。
9. 用独立 worktree 的会话不触发所属工作区的审阅检查（第一版的限制，见第 6 节）。
10. hub 不用改。

测试（只写这些）：

- git 仓库：建基线时已有一个脏文件和一个未跟踪文件；之后改一个干净的已跟踪文件、新增一个文件、删除一个文件；列表恰好是后三个，种类和增删行数正确；`GetReviewFile` 给出两侧文本和哈希。
- 接受一个文件后它不在列表里；全部接受后覆盖表为空、基线提交号等于 `HEAD`。
- 拒绝：改过的恢复、新增的被删、删除的回来。
- `SetReviewBase`：哈希对得上时生效，对不上返回 `FAILED_PRECONDITION`。
- 一轮开始：有待审阅时基线不动；没有时推进。
- 有待审阅时切到另一个提交：`head_drifted` 为真；`ResetReview` 后为假且列表为空。
- 非 git 目录：改、增、删都能列出；`node_modules` 里的变化不列出；超过上限时 `TOO_LARGE`。
- `WriteFile`：新建；带正确哈希覆盖；哈希不对返回 `FAILED_PRECONDITION`；`force`；保留权限位（放进 `*_unix_test.go`）；第 7 条的两种情况。
- 经 hub 的一个端到端测试 `TestReviewThroughHub`：假 Claude 用 `edit` 改一个文件，收到 `ReviewChanged`，`GetReview` 列出它，`RejectFiles` 后文件恢复。

### P1-B Web：Monaco 编辑与审阅组件（`feat/ide-editor`）

范围：`web/src/components/editor/`（`types.ts` 是定好的接口，要改先在报告里说明）、`web/vite.config.ts`、`web/src/lib/highlight.ts`（只为共用 Shiki 高亮器而导出）。不碰 `panes/`、`state/`、`lib/keybindings.ts`。

要求：

1. 实现 `index.tsx` 导出的 `EditorTab` 和 `editorModels`，接口见 `types.ts`。`index.tsx` 本身不能引入 Monaco：编辑器用 `React.lazy` 放在单独的分包里，加载期间显示 `fallback`。
2. Monaco 的入口、worker、Shiki、语言配置按第 7 节。可以参考仓库外的测试台 `/root/1tether-work/editor-bench/src/monaco.js` 和 `monaco-core.js`（已验证能跑：精简入口的生成方式、`?worker`、`shikiToMonaco`、语言配置的注册、单栏对比、可视范围内的改动块按钮）。Shiki 的高亮器和主题与 `lib/highlight.ts` 共用，深浅色各一个主题。语言按文件名用 Shiki 的语言表判断，没有的按纯文本。
3. `EditorTab` 自己读写文件：`reviewing` 为假时用 `files.readFile`，为真时用 `review.getReviewFile`；二进制或超长时显示 `fallback`。`reviewRev` 变化时，没有未保存内容就重新读并保持滚动位置；有未保存内容就不动，在编辑器顶部显示“磁盘上的文件已变化”，给“查看差异”和“重新加载”。
4. 保存：`⌘S` 或 `editorModels.save`，用 `files.writeFile` 带上次读到的哈希。返回 `FAILED_PRECONDITION` 时在顶部显示冲突条：“查看与磁盘的差异”“覆盖”“放弃我的修改”。其他错误原样抛给调用方。
5. model 池、未保存的判定、大文件规则按第 7 节。
6. 审阅：单栏对比视图和悬浮审阅条、改动块按钮按第 12 节。接受和拒绝的语义按第 5.5 节（单块接受调 `review.setReviewBase`，整文件接受和拒绝调 `acceptFiles`、`rejectFiles`）。
7. 选中文本时，按 `⌘L` 调 `onQuote`。
8. 主题读 `index.css` 的变量（它们是十六进制），跟随深浅色切换。
9. 编辑器的容器元素带 `data-editor` 属性，供全局快捷键判断焦点。

测试（只写这些，vitest）：

- model 池：编辑后为未保存，撤销回原状后不是，保存后不是。
- 接受和拒绝单块时文本怎么变的纯函数：改动、纯新增、纯删除、位于文件开头和结尾的块。
- 主题变量到 Monaco 主题的映射。

另外用 `web/node_modules/.bin/vite build` 确认 Monaco 在单独的分包里、入口分包没有引入它，把各分包大小写进报告。

### P1-C Web：布局、状态与快捷键（`feat/ide-layout`）

范围：`web/src/state/`（`panes.ts`、新的 `review.ts`、`annotations.ts`、`sync.ts` 的事件分发）、`web/src/components/panes/`、`web/src/components/session/ChatHeader.tsx` 与 `SessionView.tsx`、`web/src/lib/keybindings.ts`、`web/src/lib/annotations.ts`。不碰 `web/src/components/editor/`（从 `~/components/editor` 引入 `EditorTab` 和 `editorModels`，现在是占位实现）。

要求：

1. `FilesPane`：工作区内的文件标签用 `EditorTab` 显示，`fallback` 传现有的 `FilePreview`；手机上（`useIsMobile`）和工作区外的文件直接用 `FilePreview`，不渲染 `EditorTab`。标签页按第 12 节：未保存圆点（`editorModels.useDirty`）、待审阅的 `+N −M`。关闭有未保存内容的标签前先确认。
2. 审阅状态：新的 `state/review.ts` 按 `wsKey` 存 `Review`；`sync.ts` 收到 `review` 事件时更新计数和 `rev`；有界面在看这个工作区的审阅时用 `review.getReview` 取完整列表。节点重连后重拉的逻辑与其他按节点的状态一致。
3. IDE 模式按第 3 节：`state/panes.ts` 上的预设和进出时的保存恢复、`files` 列的显式宽度、第二列打开时文件树自动折叠、与双会话分屏互斥、`ChatHeader` 的“IDE”按钮、手机上隐藏。
4. 快捷键按第 7 节：`inEditor()` 规则；新增命令 IDE 模式切换（`mod+e`，被占用就换一个并在报告里说明）、保存当前标签（`mod+s`）、选区进对话由编辑器自己处理。焦点在编辑器里时 `mod+f`、`mod+/`、`mod+k` 不被外壳拦截。
5. 引用：`TextAnnotation` 增加可选的文件位置；`EditorTab` 的 `onQuote` 把选区加进当前会话的引用；发送时格式化成“路径:L起-L止”加代码块。

测试（只写这些，vitest）：

- IDE 预设：进入、退出后布局和侧栏恢复；进入时自动关闭分屏；开分屏时退出 IDE。
- 尺寸：IDE 模式下 `files` 列的宽度；第二列打开时的宽度分配。
- 快捷键：焦点在编辑器里时哪些归 Monaco、哪些归外壳。
- 带文件位置的引用的格式化。
- 审阅状态：事件更新计数；重拉后替换。

### P2 合流（P1 全部合并之后）

P1 三个包和 P5 已合并进 `feat/ide`，并在真实浏览器里过了一遍（临时 hub 加假 Claude）：进入 IDE 模式、打开待审阅文件、红绿显示、单块接受、单块拒绝、编辑保存都工作；合并时修了三处（Monaco 不认 `#fff` 这类短色值、单栏视图左侧行号区整块标红、窄对话栏里“已工作”一行竖排）。安卓端编译通过，显式忽略 `review` 事件。剩下的分两个包并行，都基于 `feat/ide`。

#### P2-A 跟随与跳转（`feat/ide-follow`）

范围：`web/src/components/panes/files/`（`openFile.ts`、`FilesPane.tsx`）、`web/src/components/editor/`（`ReviewBar.tsx`、`EditorView.tsx`、`types.ts`）、`web/src/components/session/timeline/` 里工具卡片的点击处理、`web/src/state/panes.ts`。

1. **跟随智能体**：IDE 模式下，会话运行中出现新的带 `FileChange` 的工具条目（工作区内的文件）时，在编辑区打开那个文件；它在待审阅列表里就以红绿视图打开并滚到第一处改动。“跟随”开关放在编辑区标签栏右侧，按 scope 记在 `state/panes.ts`，默认开；用户手动切换标签或在编辑器里打字后自动关闭，直到再次手动打开。不在 IDE 模式时不跟随。
2. **智能体正在改的文件**：会话运行中，它最近一次改动的文件在标签上显示一个脉冲点（第 12 节），这一轮结束后消失。
3. **对话里的文件链接和工具卡片**：IDE 模式下点击，在编辑区打开；文件在待审阅列表里时直接是红绿视图。不在 IDE 模式时行为不变。
4. **审阅条的“下一个文件”**：还有别的待审阅文件时，审阅条右侧显示“下一个文件”，按待审阅列表的顺序打开下一个。需要给 `EditorTabProps` 加一个可选的回调和标志，在 `FilesPane` 里由待审阅列表算出。
5. **拒绝并说明原因**：改动块按钮的“拒绝”旁加一个下拉项“拒绝并说明原因”，执行拒绝后把那一块的原文和改动挂进当前会话的引用（带文件位置），并把焦点放到输入框。需要给 `EditorTabProps` 加一个回调。

测试：跟随开关的状态变化（打开文件时、手动切换后、再次打开后）；“下一个文件”的顺序计算。

#### P2-B 摘要条与“更改”面板（`feat/ide-summary`）

范围：`web/src/components/session/composer/`（`ChangesDock.tsx` 及其调用处）、`web/src/components/panes/diff/`、`web/src/lib/diff.ts`。

1. **输入框上方的待审阅摘要条**（第 12 节）：有待审阅文件时，用审阅状态（`useReview`）替换现有的“N 个文件变更”条，显示“N 个文件待审阅 +A −R”，以及“查看”（进入 IDE 模式并打开第一个待审阅文件）、“全部接受”、“全部拒绝”（先确认）。展开的文件列表点哪个打开哪个。没有待审阅文件时，现有的条保持原样。`availability` 为 `TOO_LARGE` 时不显示摘要条。
2. **“更改”面板的“本会话”范围**：改读待审阅列表；每个文件的红绿由 `review.getReviewFile` 的两份文本算出，沿用面板现有的显示方式；点文件名在编辑区打开。它的名字改为“待审阅”。工作区不是 git 仓库时这个范围仍然可用。

测试：摘要条在有、没有待审阅文件和 `TOO_LARGE` 时显示什么；“待审阅”范围把两份文本转成面板用的数据。

两个包合并后：用真实浏览器再过一遍并截图（深浅两种主题），更新 `docs/tech-route.md`（§4.3 服务列表、§4.4 Web、§7 事件），在 Mac 上真机验收前把节点和网页一起部署是用户的决定。

## 14. 多块屏幕与原生桌面端

用户的要求：既要网页显示，也要原生显示。做法是“每块屏幕各画各的，重活都在节点上”，和现在 Web 与安卓的关系一样。

- **Web**：Monaco，就是第 3–13 节。浏览器里没有更好的选择（MyGo 编成 WebAssembly 要多下载约 4.3 MB，画在画布上还有输入法和清晰度问题）。
- **桌面端（以后）**：从 Tauri 换成 MyGo 程序，一个窗口里混两种引擎：编辑器和文件树原生绘制，追求 Winc 那样的跟手；对话界面用 `ui.WebView` 嵌现有的网页，不用原生重写。MyGo 是 MIT 许可，原生界面里嵌网页在 macOS、Windows、Linux 都有实现。底下的文字排版、输入法、GPU 绘制用 MyGo 现成的，不自己写。
- **安卓**：保持原生，不做编辑器。

### 14.1 改动块由谁切分

之前设想过让节点把改动块算好发下来，各屏幕只负责画。细看之后不这样做：用户在编辑器里有没保存的修改时，屏幕上的红绿必须反映正在编辑的内容，而节点只知道磁盘上的，所以屏幕无论如何都要自己算。

现有设计已经与屏幕无关：单块接受时，屏幕把“接受后的整份基线文本”交给节点，带改前改后的哈希校验（第 5.5 节）。不论哪块屏幕怎么切分改动块，用户在那块屏幕上看到什么就接受什么，节点只校验并保存结果。各屏幕的切分偶尔不同只影响显示，不影响正确性。节点只负责给出每个文件的增删行数（第 6 节 `ReviewFile`），供摘要和不显示红绿的屏幕使用。

### 14.2 P5 原生桌面端的混合窗口验证（`feat/ide-native`）

（2026-12-04：验证完成。桌面端改为只换外壳的 MyGo 版，见 `docs/desktop-go.md`；`desktop-native/` 原型已删除，代码在 git 历史里。）

目的是让用户在 Mac 上亲手比较原生编辑器的手感和两种引擎的接缝，决定桌面端要不要从 Tauri 迁过去。代码可以在验证后丢弃，所以只做最小的能用版本。

范围：新目录 `desktop-native/`，一个独立的 Go 模块（`github.com/kheesu/tether/desktop-native`），用 `replace` 引用本仓的 `server` 模块以使用生成的 Connect 客户端；依赖 `github.com/egoist/mygo` v0.11.1。不改 `server/`、`web/`、`desktop/` 下的任何文件。

要求：

1. 一个窗口，布局对齐第 12 节：左边是 `ui.WebView`，加载 `--hub` 给出的地址（hub 的网页，用户在里面照常登录和对话）；中间是标签页、面包屑和编辑区；最右边是文件树。三栏之间的分隔条可以拖动。
2. 数据直接连本机节点的属主通道 `--node-socket`（默认 `~/.tether/node/run/node.sock`，Connect 走 unix socket 上的 h2c），用生成的 Go 客户端调用 `FileService`（列目录、读、写）、`ReviewService` 和 `EventService.Watch`。`--workspace` 指定工作区，不给就用节点列出的第一个。经 hub 连远端节点需要设备登录，不在这次验证的范围内。
3. 编辑区用 MyGo 的 `ui/editor`：没有待审阅改动的文件用 `editor.View`；有的用 `editor.DiffView`（`DiffUnified`、`Editable`、`HunkActions`），改动块的按钮做成“拒绝 / 接受”，审阅条按第 12 节。接受和拒绝的语义按第 5.5 节。收到 `ReviewChanged` 时，没有未保存修改的标签重新读取。
4. `⌘S` 保存，用 `WriteFile` 带上次读到的哈希；冲突时显示冲突条。
5. 文件树用 MyGo 的树控件，懒加载目录；待审阅的文件名旁显示 `+N −M`。
6. 深浅色跟随系统，原生部分的颜色取 `web/src/index.css` 里对应变量的十六进制值，和嵌入的网页看起来一致。
7. 在本机用 `CGO_ENABLED=0` 交叉编译出 `darwin/arm64`、`darwin/amd64`、`windows/amd64`、`linux/amd64` 四个程序。

测试（只写这些）：用 MyGo 的无窗口测试工具加一个 `httptest` 起的假节点（实现 `FileService` 和 `ReviewService` 的生成接口），覆盖：打开文件并编辑后保存，`WriteFile` 收到的期望哈希正确；对一个待审阅文件接受一块，`SetReviewBase` 收到的文本正确。

验收：用户在 Mac mini 上运行 darwin/arm64 版本，连本机的节点和 hub。

## 15. P3a 插件第一层：脚本绑定文件（`feat/ide-scripts`）

用户对插件的要求是“留 hook”：编辑器本身很小，别人想加“运行 Python”“编译”之类的功能时也能做到。第一层不写代码，只写一份清单：现有的“工作区脚本”加上文件类型和文件变量，就能表达“对 `.py` 文件显示一个运行按钮，跑 `python3 ${file}`”。保存时自动触发、从输出里认出报错位置画到编辑器里（P3b）、清单表达不了时指向节点上的 Starlark 脚本（P3c）排在后面。

契约已提交在 `feat/ide`：`ProjectScript` 增加 `extensions`、`source`，`WorkspaceService.ListScripts`，`CreateTerminalRequest` 增加 `file`、`line`；节点端 `ListScripts` 是返回 Unimplemented 的占位。

### 清单文件

工作区的 `.tether/scripts.json` 和节点根目录下的 `scripts.json`，格式相同：

```json
{
  "scripts": [
    { "id": "run-python", "name": "运行 Python", "command": "python3 ${file}", "extensions": [".py"], "icon": "play" },
    { "id": "go-test", "name": "测试当前包", "command": "cd ${fileDirname} && go test ./...", "extensions": [".go"], "icon": "test" }
  ]
}
```

- `id`、`name`、`command` 必填；`icon` 取 `play`、`test`、`lint`、`build`、`debug`、`configure`，不填是 `play`；`extensions` 不填表示整个工作区的命令。
- 同一个文件里 `id` 不能重复。文件不存在就是没有脚本；文件存在但读不成这个格式时，`ListScripts` 返回 INVALID_ARGUMENT，错误信息写明是哪个文件、哪一项、错在哪。
- 清单里的命令和应用里配的脚本一样，只在用户点按钮时运行，所以不需要信任确认（自动触发的钩子在 P3b 才有，届时再加第 8 节的“手动开一次、记内容哈希”）。

### 节点端

1. `ListScripts`：按“应用里的、工作区清单里的、节点清单里的”顺序合并；清单里的脚本 `id` 加上 `repo:`、`node:` 前缀，`source` 填对应值。
2. `CreateTerminal` 的 `script` 可以是三种来源中任何一种的 id。命令里的变量在输入 shell 之前替换：`${workspaceFolder}` 是工作区目录；`${file}` 是绝对路径、`${relativeFile}` 是相对工作区的路径、`${fileDirname}` 是所在目录的绝对路径、`${fileBasenameNoExtension}`、`${lineNumber}`。路径类的值按终端的 shell 加引号（POSIX shell 用单引号；Windows 的 PowerShell 用单引号并把 `'` 写成 `''`）。脚本用了文件变量而请求没给 `file` 时返回 INVALID_ARGUMENT。`file` 要在工作区内，沿用 `files` 的路径校验。

### Web

1. 脚本列表：新的 `useScripts(nodeId, workspace)` 调 `ListScripts`，工作区变化（`WorkspaceChanged`）和保存了 `.tether/scripts.json` 之后重新取。现有列出脚本的地方（命令面板、会话顶栏的运行菜单、新标签页启动器）改用它，清单来的脚本标出来源（“仓库”“本机”）。设置里的脚本编辑仍然只编辑应用里的那些，下面列出清单来的、只读，并说明它们在哪个文件里。
2. 编辑区：标签栏右侧（“跟随”旁边）一个“运行”按钮，列出 `extensions` 匹配当前文件的脚本；只有一个时直接运行，多个时是下拉菜单。运行时带上当前文件和光标所在行，结果在终端面板里显示（IDE 模式下终端在第二列打开）。文件有未保存修改时先保存再运行。
3. 运行按钮的快捷键 `mod+r`（被占用就换一个并说明）。

### 测试（只写这些）

- 节点：清单解析（正常、缺必填项、`id` 重复、不是 JSON）；三种来源合并的顺序和 id 前缀；变量替换和两种 shell 的引号（含路径里有空格和单引号）；用了文件变量却没给 `file`。
- Web：按扩展名挑出当前文件可用的脚本；运行前先保存的顺序。

## 16. IDE 窗口（2026-12-04 重做，取代第 3 节）

用户看了部署后的版本，原话：“web 端的 ide 模式完全偏离了我的要求，点开 ide 仅仅只是打开侧边栏而已……cursor 点击 ide 以后是切换到这样的界面，点击 agents window 切换到前一个界面”，并附了 Cursor 的两张截图：Agents Window（左边仓库和对话列表、中间对话、右边 Changes/Browser/Terminal/Files 入口，右上角 “IDE ↗”），以及 IDE 窗口（菜单栏、活动栏、编辑区、欢迎页上“Open project / Clone repo / Connect via SSH”和最近项目、底部状态栏，右上角 “Agents Window ↗”）。

所以 IDE 是**整个窗口的另一种形态**，不是会话页里的面板布局：

- **Agents 窗口** = 现在 Tether 的主界面（侧栏、会话、右侧面板），只是把会话顶栏的 “IDE” 按钮改成 “IDE ↗”，点了跳到 IDE 窗口，带上当前会话的工作区和会话。
- **IDE 窗口** = 新路由，全屏工作台，没有应用侧栏。右上角 “Agents 窗口 ↗” 回到进入前的会话页（没有就回首页）。
- 去掉第 3 节的会话内 IDE 预设（`panes.ts` 的 `ide`/`IdeSaved`/`enterIde`/`exitIde`/`exitAllIde`、`paneSizes.ts` 的 `IDE_CHAT_WIDTH`、`SessionView` 里收起侧栏的效果、与分屏的互斥、`FilesPane` 里只为 IDE 预设写的分支、`ide.toggle` 快捷键）。“文件”面板里的 Monaco 编辑、审阅、跟随开关、运行按钮所依赖的逻辑保留，并抽成 IDE 窗口也能用的部分。

### 16.1 路由

- `/ide`：没有打开项目，显示欢迎页。
- `/ide/$node/$workspace`：打开了项目（`$workspace` 是 `workspaces/` 后面的 id），查询参数 `session` 是右侧对话面板显示的会话。
- 根路由在 `/ide` 开头的路径下不渲染应用侧栏，其他全局组件（命令面板、配对请求、通知、设置弹窗）照常。

### 16.2 IDE 窗口的布局（对齐 Cursor/VS Code 工作台）

从左到右、从上到下：

1. **标题栏**（约 36 px）：左边是项目切换下拉（“repo · 节点名”，列出所有节点的工作区，可搜索），右边是 “Agents 窗口 ↗” 按钮。桌面端 macOS 的标题栏拖动和红绿灯留白沿用现有做法（`isMacDesktop`、`onDesktopDragMouseDown`）。
2. **活动栏**（最左，约 44 px 宽）：资源管理器、搜索、待审阅（带数量徽标）、源代码管理（git）。点当前项收起主侧栏。
3. **主侧栏**（可拖动宽度，可收起）：
   - 资源管理器：工作区文件树（复用 `FileTree`），标题栏显示工作区名和新建、刷新、折叠按钮。
   - 搜索：工作区内搜文件名（复用 `files.searchFiles` 的模糊搜索，点结果打开）。
   - 待审阅：待审阅文件列表（`useReview`），全部接受、全部拒绝，点文件打开红绿视图。
   - 源代码管理：复用“更改”面板（`DiffPane`）的内容。
4. **编辑区**：顶部紧凑标签页（复用 `FileTabs`），下一行面包屑，下面是 `EditorTab`（Monaco，含审阅、跟随、运行按钮、拒绝并说明原因、选区进对话）。没有打开的文件时显示项目内的空状态：快捷键提示（`⌘P` 跳转文件、`⌘L` 选区加入对话等）。
5. **底部面板**（可拖动高度，默认收起，`` ctrl+` `` 切换）：终端（复用 `TerminalsPane`）。
6. **辅助侧栏**（最右，可拖动宽度，可收起）：智能体对话面板（见 16.3）。“…”菜单里可以把主侧栏和辅助侧栏左右互换（用户最早描述过“左边对话、中间编辑器、右边文件”，Cursor 默认是对话在右，两种都要支持，默认按 Cursor）。
7. **状态栏**（最底，约 24 px）：节点名和在线状态、当前分支、待审阅数量（点了打开待审阅视图）、当前文件的行列号。

### 16.3 智能体对话面板（与 Agents 窗口不割裂）

- 显示 `session` 参数指定的会话：紧凑的时间线和输入框，和 Agents 窗口是同一份数据、同一个输入框草稿，在一边发的消息另一边立刻看到。
- 面板顶部：会话标题下拉（列出这个工作区的会话，切换会改 `session` 参数）、“新对话”按钮（在这个工作区新建会话，智能体默认取最近一次用的）。
- 智能体改文件时编辑区跟随、选区 `⌘L` 进这个面板的输入框、“拒绝并说明原因”挂到这个面板的输入框——都以这个面板显示的会话为准。
- 没有会话时显示新建对话的输入框。

### 16.4 欢迎页（`/ide`）

对齐 Cursor 的欢迎页：中间是 Tether 标志，下面三个按钮：“打开项目”（打开项目切换下拉）、“新建工作区”（复用侧栏里添加工作区的对话框）、“连接机器”（跳到 `/machines`）；再下面是“最近的项目”，每行“项目名 [节点名]”和右侧路径，按最近有会话活动的时间排序，最多 5 条，“查看全部”展开。

### 16.5 不做

菜单栏（File/Edit/View…）：网页里没有意义，命令面板代替。多编辑组分屏、小地图、调试器。手机：没有 IDE 入口，`/ide` 在手机上直接显示“请在电脑上使用”。

### 16.6 工作包

- **W1 工作台外壳**（`feat/ide-window`）：16.1、16.2（除对话面板本身）、16.4、16.5，以及去掉第 3 节的会话内预设、把会话顶栏按钮改成跳转。对话面板位置渲染 `web/src/components/ide/IdeAgentPanel.tsx`（已提交占位，接口见文件）。
- **W2 对话面板**（`feat/ide-agent-panel`）：16.3，只改 `web/src/components/ide/IdeAgentPanel.tsx` 及它需要的新文件；需要的会话组件改动要小，并在报告里写明。

测试：W1 的路由参数解析和“Agents 窗口”返回目标的计算；W2 的会话下拉排序和“新对话”默认智能体的选择。两包都要用真实浏览器（临时 hub）截图验收：欢迎页、打开项目后的工作台、红绿审阅、对话面板发消息，深浅两种主题。

## 17. 对齐 Cursor：第二轮

状态：2026-12-04 由 Claude Code 与 Antigravity 两轮协商定稿，取代第 9 节里 P3、P4 两行的粗略安排。起因是用户看了部署版后的原话：“高亮呢？默认新建会话中没有切换按钮吗？自己参考一下 cursor 官方的图 然后弥补一下不足 另外插件呢？和 cursor 差的还非常非常远”。前两件已修好（按文件名和所在目录识别语言；新建会话页、终端页加 `IDE ↗`），P3a（第 15 节）也已合进 `feat/ide`，本节在此基础上展开。调研材料和两轮草稿在仓库外的 `/root/1tether-work/ide-plan2/`。

阶段一已完成（2026-12-04）：S1-A 到 S1-E 都已合进 `feat/ide`。合并时的补充：Monaco 改用中文语言包；缩进设置只作为检测不出时的默认值，保留 Monaco 的自动检测（Go 文件和 Makefile 要用制表符）；“查看”菜单补了“扩展”和“小地图”。

### 17.1 结论与取舍

围绕“外观复刻 Cursor、编辑器轻巧、代码智能与插件不掉队、远端节点仍是单 Go 二进制”，本轮确认五条路线取舍：

1. **不引入 `@codingame/monaco-vscode-api` 和 `openvscode-server`。**
   实测 `@codingame/monaco-vscode-api@41.0.0`（MIT，对应 VS Code `1.148.0`）与官方 `monaco-editor@0.58.0` 互斥（必须用 `@codingame/monaco-vscode-editor-api` 别名替换，破坏现有 `monaco-core.ts` 精简入口），最小构建即 **8.75 MB raw / 2.38 MB gzip**（现状 1.16 MB gzip 的两倍以上）；`monaco-languageclient@11.0.3` 强依赖 `mvapi@^37.6.0` 等 42 个子包（129 MB `node_modules`），同样无法共存。在远端跑 Node 扩展还需在每台机器维护 150–250 MB 含 Node.js 的 `openvscode-server`，与单 Go 二进制节点冲突。重度 VS Code 扩展继续保留“在外部编辑器（Cursor/VS Code/Zed）中打开”。

2. **代码智能走“节点探测式原生 LSP + 浏览器轻量 LSP 客户端 + JSON 内置 worker”。**
   - 浏览器端仅新增 `vscode-languageserver-protocol@3.17.5` 与 `vscode-jsonrpc@8.2.1`（实测 **181 KB raw / 37.9 KB gzip**），直接挂在现有 Monaco 0.58 的 `monaco.languages.register*Provider` 上。
   - JSON 一律走 Monaco 内置 `json.worker`（实测 **470 KB raw / 135 KB gzip**），不接 JSON LSP，不存在“无 LSP 才回退”分支；`ts.worker`（6.96 MB raw / 1.50 MB gzip 且看不到远端 `node_modules`）一律不启用。
   - 第一版 LSP 保持极简：**一条 `AttachLsp` 流对应一个语言服务器子进程，流结束进程即结束，owner 就是这条流**；不做多客户端共享、进程池与空闲计时，不做 `.tether/lsp.json` 覆盖，只用内置探测表从节点 `PATH` 动态探测。

3. **运行/编译钩子走 P3a → P3b，并把 `.vscode/tasks.json` 归并为同一套脚本来源。**
   P3a 已合入，阶段一把它接进 IDE 窗口并在活动栏挂出“扩展”视图；阶段三的 P3b 补齐输出流、问题匹配器、保存钩子和 `.vscode/tasks.json` 只读解析（仅 `shell`/`process` 任务，作为 `ListScripts` 的第四种只读来源，复用同一 `ProjectScript` 模型、变量替换表和 `$go`/`$tsc`/`$gcc`/`$python`/`$eslint` 问题匹配器名，不造两套系统）。

4. **插件中心拆两步，不重造各家 CLI 的安装器。**
   经核查 Cursor 3.32.25 解包包（`product.json` 与 `molten/dist/engine/plugins-worker.cjs`），Cursor 的“插件”分两层：IDE 侧 VS Code 扩展（Open VSX 镜像 + 远端 `cursor-server`）与智能体侧 Cursor Plugins（`.cursor-plugin`/`.claude-plugin` 打包 Rules、Skills、MCP、Hooks、Subagents）。
   实测本机四家 CLI 均自带 `plugin` 和 `mcp` 管理子命令：
   - `claude`：`plugin list [--json] [--available]`、`install/uninstall/enable/disable/update`、`marketplace`；`mcp list/get/add/add-json/remove`
   - `codex`：`plugin list/add/remove/marketplace`；`mcp list/get/add/remove`
   - `opencode`：`plugin list/add/check/update/remove`；`mcp list/add/auth/logout`
   - `agy`：`plugin list [--json]`、`install/uninstall/enable/disable/import/validate`；`mcp list/add/remove/enable/disable`
   因此阶段四第一版只做**只读发现 + IDE 内打开编辑**；第二版“安装/启停/卸载”单独设计，能委派给各家 CLI 的从 CLI 探测后委派，仅跨智能体共享的 `~/.agents/skills` 与工作区文件由节点直接处理。

5. **内容搜索只留纯 Go 一条路径。**
   复用 `server/node/files/index.go` 的 `git ls-files` / `walk` 文件枚举与忽略规则，不写“探测 `rg` + Go 兜底”两套实现。在 `references/zed`（4,407 个文件、91.0 MB、`GOMAXPROCS=6`）实测：
   - 文件列表：冷 136 ms，热 12 ms（`Index` 已有 15 秒缓存）；
   - 常见字面量 `"workspace"`：限 500 命中 **3.0 ms**（36 文件、564 命中），全量 43,742 命中 **61 ms**（冷 306 ms）；
   - 稀缺字面量 `"StickyScroll"`（扫全库 91 MB）：**69 ms**；
   - 正则 `pub fn [a-z_]+workspace`（扫全库 91 MB）：**256 ms**；
   且开发机本身未装 `rg`。纯 Go 单路径跨四平台一致、零外部依赖且性能足够。

### 17.2 差距清单（只列要做的项）

对照 Cursor 3.32.25 截图（欢迎页、编辑参考图、Agents 窗口）与当前 `feat/ide` 现状：

- **[已完成] 按文件名识别语言**：`.git/config`、`Makefile`、`Dockerfile`、`.gitignore`、`COMMIT_EDITMSG`、`.env.*` 等已识别；阶段一再补 shebang 首行识别与状态栏手动覆盖语言。
- **[已完成] Agents 窗口的 `IDE ↗`**：会话页、新建会话页、终端页共用 `IdeButton`；阶段一补 `/usage` 与 `/machines`。
- **顶部菜单栏与导航历史（S1-A）**：IDE 标题栏左侧加“文件/编辑/选择/查看/转到/运行/终端/帮助”下拉菜单（窄宽折成 `☰`），与命令面板共用一份命令表，只放真实可用的命令；加编辑位置前进/后退按钮（`Alt+←/→`）。
- **活动栏横排在主侧栏顶部（S1-A）**：对齐 Cursor 编辑参考图，5 个图标（资源管理器/搜索/待审阅/源代码管理/扩展）横排在主侧栏顶部，省出 44 px 宽度；不做切回竖排的开关。
- **状态栏补齐与 IDE 命令面板（S1-A）**：状态栏右侧补缩进（可点切换）、固定 `UTF-8`（已核实 `server/node/files/detect.go:26-31` 与 `files.go:288` 仅读写 UTF-8，非 UTF-8 一律判为二进制）、换行符（`LF`/`CRLF` 可点转换）、语言模式（可点覆盖当前文件）；命令面板识别 `/ide` 路由，暴露 IDE 命令与工作区脚本。
- **扩展视图与 P3a 脚本接入 IDE 窗口（S1-B）**：P3a 已合进 `feat/ide`（运行按钮抽成了 `panes/files/RunButton.tsx`），活动栏新增“扩展”视图列出工作区与本机脚本（一键运行、打开或创建 `.tether/scripts.json`），编辑器标签栏右侧挂运行按钮与 `mod+r`。
- **全仓库内容搜索（S1-C）**：节点新增纯 Go `FileService.SearchContent`，侧栏搜索视图改为全仓库内容搜索（大小写/正则/全字/包含与排除 glob，按文件折叠展示命中行，点击跳行）；文件名搜索继续归 `⌘P`。
- **Seti 文件图标主题（S1-D）**：从 `microsoft/vscode` 开源仓库取 `extensions/theme-seti`（MIT 许可，保留 `web/LICENSE-seti`），实测 `seti.woff` 37.3 KB + `vs-seti-icon-theme.json` 7.9 KB gzip（共 ~45 KB），替代现有 4 种通用图标。
- **编辑器视觉打磨与新文件审阅修补（S1-D）**：补齐深/浅 6 级括号配色、缩进与括号参考线、粘性滚动默认走 `outlineModel`；修复审阅新文件（`baseExists === false`）顶部多出一行红色空行的 bug（见 `h4-Makefile.png`），改为整文件绿色显示。
- **预览标签与内置编辑器设置（S1-D）**：标签栏支持单击斜体预览标签、双击或编辑固定与右键菜单；设置弹窗新增“内置编辑器”分组。
- **Cursor 式 SCM 源代码管理视图（S1-E）**：复用已有 `GitService`（`StageFiles`/`UnstageFiles`/`DiscardFiles`/`CommitChanges`/`PushBranch`/`ListBranches`/`SwitchBranch`），做成提交框 + 提交/Amend + 分支切换/推送 + “暂存的更改 / 更改”两组 + 单文件暂存/取消暂存/撤销按钮。
- **LSP 代码智能、侧栏大纲、面包屑符号、“问题”面板（阶段二）**：底部面板在这时加上“问题”标签，状态栏加 `⊗ E ⚠ W`；节点按内置表探测原生 LSP，浏览器轻量直连 LSP 客户端提供诊断、侧栏 `大纲` 折叠区、面包屑符号链、悬停、跳转定义（后续同客户端追加补全/引用/格式化/重命名）；JSON 固定走 `json.worker`。
- **跨节点智能体能力只读视图（阶段四第一版）**：列出各节点与工作区的 Skills、Rules、MCP、Hooks 及各 CLI 已装插件，Agents 窗口侧栏与 IDE“扩展”视图共用，点本地文件直接在 IDE 编辑器打开编辑。
- **P3b 任务钩子与 `.vscode/tasks.json`（阶段三）**：底部面板加“输出”标签，支持输出流写进去、问题匹配器将报错画进编辑器红线、`onSave` 钩子（按内容哈希首次确认）、只读兼容 `.vscode/tasks.json`。
- **右侧多对话标签与审阅完善（阶段三）**：辅助侧栏顶栏升级为多对话标签页 + 历史下拉 + `+` 新建；待审阅时面包屑右侧补“全部接受 / 下一个文件”，`ReviewView` 顶部补 `head_drifted` 提示与重建基线按钮。

不做（本轮明确排除）：VS Code 扩展宿主、活动栏竖排切换开关、非 UTF-8 编码转换、LSP 进程池/共享复用与 `.tether/lsp.json`；以下留 P2：双编辑组轻拆分、独立 worktree 审阅、欢迎页 `Clone repo`、文件 Git 时间线。

### 17.3 分期与工作包

总顺序：**阶段一（5 包立即并行，不设全局 `S1-Proto` 卡点） → 阶段二（LSP）与阶段四第一版（智能体能力只读）并行 → 阶段三（P3b 与多对话标签/审阅收尾） → 阶段四第二版（CLI 委派安装，另行定稿）**。

| 阶段 | 工作包 | 依赖 | 并行组 | 契约改动 |
| --- | --- | --- | --- | --- |
| 一 | `S1-A` 外壳/菜单栏/横排活动栏/状态栏/命令面板 | 无 | 组 1（5 路并行） | 无 |
| 一 | `S1-B` P3a 接入 IDE 窗口 + 扩展视图 | 无 | 组 1 | 无（复用已有 `ListScripts`） |
| 一 | `S1-C` 全仓库内容搜索（纯 Go 单路径） | 无 | 组 1 | `file.proto` 增 `SearchContent` |
| 一 | `S1-D` 编辑器/Seti 图标/预览标签/设置/新文件审阅 | 无 | 组 1 | 无 |
| 一 | `S1-E` Cursor 式 SCM 视图 | 无 | 组 1 | 无（复用已有 `GitService`） |
| 二 | `S2-Proto` `lsp.proto` + hub WS 桥 | 阶段一 | 前置（0.5 天） | 新增 `lsp.proto` |
| 二 | `S2-A` 节点 LSP 执行器、`S2-B` Web LSP 客户端/大纲/JSON worker | `S2-Proto` | 组 2（与阶段四第一版并行） | 无 |
| 四a | `S4-Proto` `plugin.proto`（只读） | 阶段一 | 前置（0.5 天） | 新增 `plugin.proto` |
| 四a | `S4-A` 节点能力扫描与 CLI 探测、`S4-B` Web 智能体能力页 | `S4-Proto` | 组 2（与阶段二并行） | 无 |
| 三 | `S3-A` P3b 输出/匹配器/保存钩子/`.vscode/tasks.json`、`S3-B` 多对话标签/审阅 | 阶段一（排在组 2 后） | 组 3（2 路并行） | `S3-A` 改 `workspace.proto` |

#### 阶段一 `Workbench.tsx` 文件分片约定

避免并行合并冲突，各包在 `Workbench.tsx` 仅碰约定片区：
- `S1-A`：标题栏（`TitleBar`/`MenuBar`/前进后退）、横排活动栏容器（移进主侧栏顶部）、状态栏；
- `S1-D`：不碰 `Workbench.tsx`；
- `S1-B`：仅在 `VIEWS` 数组中新增 `extensions` 条目与渲染分支；
- `S1-E`：仅替换 `GitView` 的渲染组件为 `ScmView`；
- `S1-C`：不碰 `Workbench.tsx`。

#### S1-A 外壳、菜单栏、横排活动栏、状态栏与命令面板（`feat/ide-shell`）

- **范围**：`web/src/components/ide/`（`WindowBars.tsx`、新增 `MenuBar.tsx`、新增 `history.ts`、`Workbench.tsx` 标题栏/活动栏/状态栏片区）、`web/src/lib/commands.ts`（新，统一命令注册表）、`web/src/lib/keybindings.ts`、`web/src/components/CommandPalette.tsx`、`web/src/components/usage/UsageView.tsx`、`web/src/components/machines/MachinesView.tsx`。
- **菜单栏（与命令面板共用 `commands.ts`，只放真有命令）**：
  - `文件`：新建文件、打开项目、保存、自动保存开关、关闭当前标签、关闭全部标签；
  - `编辑`：撤销、重做、查找、替换；
  - `选择`：全选、选择下一个相同词、向下添加光标；
  - `查看`：命令面板、资源管理器、搜索、待审阅、源代码管理、扩展、主侧栏、底部面板、对话面板、自动换行、小地图；
  - `转到`：返回、前进、转到文件（`⌘P`）、转到行（`⌃G`）、转到符号（`⌘⇧O`）；
  - `运行`：运行当前文件（`mod+r`）、运行任务；
  - `终端`：新建终端、切换终端面板；
  - `帮助`：快捷键、设置。
  标题栏宽度不足时自动折成 `☰` 下拉；macOS Tauri 桌面端菜单项带 `data-tauri-drag-region="false"`。
- **活动栏与状态栏**：活动栏迁至主侧栏顶部横排（去掉左侧 44 px 竖条，无竖排开关）。标题栏加编辑位置前进/后退（`Alt+←/→`）与设置图标。状态栏右侧补缩进（点击切换 `tabSize`/`insertSpaces`）、固定 `UTF-8`、换行符（`LF`/`CRLF` 转换）、语言模式（点击弹出语言选择器按 model 覆盖高亮，并补 shebang 首行识别）。`/usage` 与 `/machines` 顶栏补 `IdeButton`；审查 `EDITOR_KEYS` 放行查找替换/跳行/跳符号。
- **必要测试与实测**：vitest 覆盖导航栈前进/后退与截断、shebang 与手动语言覆盖、IDE 路由命令表生成；真实浏览器（深/浅主题）截图验收菜单栏与窄宽折叠、横排活动栏、状态栏切换、`/usage` 与 `/machines` 跳 IDE。

#### S1-B 合流 P3a 脚本与“扩展”活动栏视图（`feat/ide-extensions-v1`）

- **范围**：P3a 已由 Claude Code 合进 `feat/ide`，冲突已解：运行按钮抽成 `web/src/components/panes/files/RunButton.tsx`，Agents 窗口的文件面板在用；P3a 里给旧“会话内 IDE 预设”开终端列的分支已删，`panes.openTerminal` 回到原样。本包改 `web/src/components/ide/EditorArea.tsx`（标签栏挂 `RunButton`）、`web/src/lib/scripts.ts` 的 `runScript`（IDE 窗口里在底部终端面板打开，而不是开终端窗格）、新增 `web/src/components/ide/ExtensionsView.tsx`、`Workbench.tsx`（仅 `VIEWS`）。不改 proto。
- **接口与内容**：`EditorArea` 标签栏右侧（“跟随”旁）挂运行按钮与 `mod+r`，脏文件先保存再拉起底部终端执行；活动栏新增“扩展”视图，第一版分“工作区脚本（`.tether/scripts.json`）”与“本机脚本（`scripts.json`）”两组，支持一键运行与在编辑器打开/创建配置文件，折叠分组结构直接为阶段二“语言服务”和阶段四“智能体能力”留好插槽。
- **必要测试与实测**：既有的脚本测试保持通过；真实浏览器实测在“扩展”视图创建 `.tether/scripts.json`、打开 `.py`/`.go` 按 `mod+r` 弹出底部终端运行。

#### S1-C 全仓库内容搜索（自带 `file.proto` 契约）（`feat/ide-grep`）

- **范围**：`proto/tether/node/v1/file.proto` + `make gen`、`server/node/files/grep.go`（新）、`server/node/svc_files.go`、`web/src/components/ide/views.tsx`（仅 `SearchView`）。
- **契约（`file.proto`）**：
  ```protobuf
  rpc SearchContent(SearchContentRequest) returns (SearchContentResponse);
  // Request: workspace, query, regex, case_sensitive, whole_word,
  //          include_glob, exclude_glob, max_matches (default 500)
  // Response: repeated ContentMatchGroup files { path, repeated LineMatch matches { line, text, repeated IntRange ranges } },
  //           bool truncated
  ```
- **实现**：纯 Go 单路径，复用 `files.Index` 候选列表、`os.Root` 越界防护和 `IsBinary`（跳过二进制与 >1 MiB 文件），`GOMAXPROCS` 并发扫描，达到 `max_matches` 立即提前结束；非法正则返回 `INVALID_ARGUMENT`。Web `SearchView` 改全文搜索（大小写/正则/全字/包含排除框），按文件折叠展示命中行和关键词高亮，点击 `panes.showFile(key, path, line)`。
- **必要测试与实测**：`buf lint`、`buf breaking`；Go 测试覆盖字面量/正则/大小写/全字/glob 过滤/忽略目录与二进制跳过/上限截断/非法正则、`GOOS=windows go vet`；真实浏览器实测搜索标识符点击跳行。

#### S1-D 编辑器打磨、Seti 图标、预览标签与设置（`feat/ide-editor-polish`）

- **范围**：`web/src/components/editor/`（`EditorView.tsx`、`theme.ts`、`editor.css`）、`web/src/components/panes/files/FileTabs.tsx`、`web/src/state/panes.ts`、`web/src/lib/fileIcon.ts`、`web/src/assets/seti/`（`seti.woff`、`vs-seti-icon-theme.json`）+ `web/LICENSE-seti`、`web/src/lib/settings.ts`、`web/src/components/settings/EditorSettings.tsx`。
- **内容**：
  1. **Seti 图标**：直接取自 `microsoft/vscode` 的 `extensions/theme-seti`（MIT，保留 `web/LICENSE-seti`），按文件名、扩展名和深浅色渲染彩色图标，同步生效于文件树、标签页、搜索结果和文件选择器。
  2. **编辑器打磨与新文件审阅修复**：`theme.ts` 补深/浅 6 级 `editorBracketHighlight.foreground1..6`；`EditorView` 显式开 `bracketPairColorization`、`guides: { bracketPairs: "active", indentation: true }`、`stickyScroll: { enabled: true, defaultModel: "outlineModel" }`。审阅模式且 `baseExists === false`（新文件）时用普通 `codeEditor` 加整文件浅绿行装饰 + 绿边栏 + 单块“拒绝/接受”浮条与底部 `ReviewBar`，消除顶部红色空行。
  3. **预览标签与右键菜单**：`FilesState` 增 `preview?: string`，单击文件树复用斜体预览标签，双击或编辑固定；标签右键支持关闭/关闭其他/关闭右侧/复制相对路径。
  4. **编辑器设置**：`settings.ts` 与 `EditorSettings.tsx` 增内置编辑器项（`editorTabSize`、`editorInsertSpaces`、`editorMinimap`、`editorStickyScroll`），只加接得上的项。
- **必要测试与实测**：vitest 覆盖 Seti 查表（无扩展名/扩展名/深浅色）、预览标签复用与固定、新文件审阅判定；真实浏览器（深/浅主题）截图验收 Seti 图标、彩色括号、新建 `Makefile` 整绿无红空行。

#### S1-E Cursor 式 SCM 源代码管理视图（`feat/ide-scm`）

- **范围**：新增 `web/src/components/ide/ScmView.tsx`、`web/src/components/ide/views.tsx`（`GitView` 改渲染 `ScmView`）。不改 proto，不动 Agents 窗口的 `DiffPane`。
- **内容**：复用 `GitService` 实现提交消息输入框 + 提交/Amend 按钮、分支切换与推送按钮、“暂存的更改 (N)”与“更改 (M)”两折叠组（带整组暂存/取消暂存），每行悬停显示打开文件、暂存 `+`、取消暂存 `−`、撤销（带确认）；点击文件在编辑区打开该文件或差异。
- **必要测试与实测**：vitest 覆盖 `GitFile` 按 `staged`/`unstaged` 拆两组与状态字母映射；真实浏览器在临时 git 仓库实测改文件→暂存→提交→推送状态与撤销确认。

---

#### 阶段二：语言能力（与阶段四第一版并行）

##### S2-Proto 契约与 hub WS 桥（`feat/ide-lsp-proto`）

- **范围**：新增 `proto/tether/node/v1/lsp.proto` + `make gen`、`server/hub/nodes/lsp.go`（仿 `terminal.go` 约 70 行，不解码 JSON-RPC）、`server/hub/nodes/registry.go`（注册 `/tether.node.v1.LspService/AttachLsp` WS 转发）。桌面端 `proxy.rs` 无需改动。
- **接口**：
  ```protobuf
  service LspService {
    rpc ListLanguageServers(ListLanguageServersRequest) returns (ListLanguageServersResponse);
    rpc AttachLsp(stream AttachLspRequest) returns (stream AttachLspResponse);
  }
  // AttachLspRequest: oneof { OpenLsp open (workspace, language); bytes message; }
  // AttachLspResponse: oneof { LspReady ready (root_uri); bytes message; }
  ```

##### S2-A 节点端 LSP 执行器（`feat/ide-lsp-node`）

- **范围**：`server/node/lsp/`（新：内置探测表、stdio `Content-Length` 帧编解码、子进程启停）、`server/node/svc_lsp.go`、`server/node/node.go`、`server/hub/lsp_e2e_test.go`。
- **内置探测表（动态查 `PATH`，不写死）**：Go（`gopls`）、TS/JS（`vtsls --stdio` → `typescript-language-server --stdio`）、Python（`basedpyright-langserver --stdio` → `pyright-langserver --stdio` → `pylsp`）、Rust（`rust-analyzer`）、C/C++（`clangd`）、YAML（`yaml-language-server --stdio`）、Bash（`bash-language-server start`）、Markdown（`marksman server`）、Lua（`lua-language-server`）。不处理 JSON，不读 `.tether/lsp.json`。
- **生命周期**：**一条 `AttachLsp` 流独占一个子进程，流结束即终止进程树**（Windows 走 `internal/sysproc` 作业对象）；不做共享池、引用计数与空闲计时。
- **必要测试**：用假 LSP（`testdata/fakelsp`）跑单元 + 经 hub 的 `TestLspThroughHub`（`initialize` → `didOpen` → 收到诊断 → `hover` → 关流确认进程退出）；`GOOS=windows go vet`。

##### S2-B Web 轻量 LSP 客户端、大纲、面包屑符号与 JSON Worker（`feat/ide-lsp-web`）

- **范围**：`web/package.json`（只增 `vscode-languageserver-protocol`、`vscode-jsonrpc`）、`web/src/components/editor/lsp/`（新）、`web/src/components/editor/monaco.ts`（接入 `json.worker`）、`web/src/components/ide/views.tsx`（`ExplorerView` 底部折叠 `大纲` 区）、`web/src/components/panes/files/FileBreadcrumb.tsx`（符号路径）、`web/src/components/ide/ExtensionsView.tsx`（加“语言服务”分组）、`web/src/state/diagnostics.ts`（新，诊断的唯一 owner）、`web/src/components/ide/BottomPanel.tsx`（新，从 `Workbench.tsx` 的终端面板拆出，加“问题”标签）、`Workbench.tsx`（状态栏 `⊗ E ⚠ W` 与 LSP 指示）。
- **内容**：
  1. 懒加载在编辑器分包内；打开对应语言文件且节点探测可用时建立一条 `AttachLsp` 连接，同步 `didOpen`/`didChange`/`didSave`/`didClose`。
  2. 首版注册 `publishDiagnostics`（同步写 Monaco markers 与 `diagnostics.ts`，“问题”标签按文件分组、点击跳行，状态栏计数可点开它）、`DocumentSymbolProvider`（驱动侧栏大纲、面包屑符号、粘性滚动、`⌘⇧O`）、`HoverProvider`、`DefinitionProvider`（跨文件打开标签，工作区外走 `ReadExternalFile` 只读）；二批再补补全/引用/格式化/重命名。
  3. JSON 文件一律走 Monaco 内置 `json.worker`（+135 KB gzip），不调节点 LSP。
- **必要测试与实测**：vitest 覆盖 0/1-based 坐标转换、`tether://`↔`file://` URI 映射与符号路径提取；`vite build` 确认主入口不含 Monaco/LSP 且编辑器增量 <200 KB gzip；真实浏览器连本机节点（`gopls` + `json.worker`）截图验收 `.go` 与 `.json` 的大纲、面包屑符号、悬停、跳转定义、错误红线与“问题”面板跳转。

---

#### 阶段四（第一版）：跨节点智能体能力只读视图（与阶段二并行）

##### S4-Proto 契约（`feat/plugins-proto`）

- **范围**：新增 `proto/tether/node/v1/plugin.proto` + `make gen`。
- **接口**：`PluginService.ListCapabilities(ListCapabilitiesRequest{workspace})` 返回用户级与工作区级的 5 类条目：`skills`、`rules`、`mcp_servers`、`hooks`、`agent_plugins`（每条含名称、来源智能体/路径、作用域、启停状态、描述与 `editable_path`）。

##### S4-A 节点端能力扫描与 CLI 只读探测（`feat/plugins-read-node`）

- **范围**：`server/node/plugins/`（新）、`server/node/driver/`（为各驱动补充可选的只读插件/MCP 列表探测）、`server/node/svc_plugin.go`、`server/node/node.go`。
- **内容**：扫描工作区与用户目录中的标准资产（`SKILL.md`、`CLAUDE.md`/`AGENTS.md`/`.cursor/rules/*.mdc`、`.mcp.json`、`hooks.json`、`.cursor-plugin`/`.claude-plugin` 清单）；按节点已安装 CLI 探测并只读列出插件与 MCP（如 `claude plugin list --json`、`agy plugin list --json`、`codex plugin list`、`opencode plugin list`），失败返回错误不静默吞错。
- **必要测试**：Go 测试覆盖目录扫描与假 CLI 输出解析、`GOOS=windows go vet`。

##### S4-B Web 智能体能力页与 IDE 扩展视图接入（`feat/plugins-read-web`）

- **范围**：`web/src/components/plugins/`（新）、`web/src/components/AppSidebar.tsx`（新增“插件与能力”导航，对齐 Cursor `Customize`）、`web/src/components/ide/ExtensionsView.tsx`（新增“智能体能力”分组）、`web/src/main.tsx`（新增 `/plugins` 路由）。
- **内容**：工作区外的用户级配置（`~/.claude/settings.json`、`~/.agents/skills/*/SKILL.md` 等）第一版只读打开（沿用 `ReadExternalFile`），写回等第二版和安装一起设计。Agents 窗口 `/plugins` 跨节点展示全部 Skills/Rules/MCP/Hooks 与各 CLI 已装插件；IDE“扩展”视图展示当前节点与工作区条目；点击带 `editable_path` 的文件在 IDE 编辑器中打开（工作区内可编辑，工作区外只读）。
- **必要测试与实测**：vitest 覆盖跨节点聚合与筛选；真实浏览器连本机节点截图验收：可见托管 `tether-delegation` 技能、工作区 `CLAUDE.md` 与本机已装 CLI 插件，点开直接在 IDE 编辑器打开。

---

#### 阶段三：P3b 任务钩子（含 `.vscode/tasks.json`）+ 右侧多对话标签与审阅完善

##### S3-A P3b 输出流、问题匹配器、保存钩子与 `.vscode/tasks.json`（`feat/ide-p3b`）

- **范围**：`proto/tether/node/v1/workspace.proto`（`ProjectScript` 增 `output_mode`、`problem_matcher`、`on_save`，`ScriptSource` 增 `VSCODE`；新增流式 `RunScript` RPC）+ `make gen`、`server/node/scripts.go`、`server/node/tasks_vscode.go`（新）、`server/node/matcher.go`（新）、`web/src/components/ide/`（`BottomPanel` 加“输出”标签按通道显示脚本输出，匹配出的报错写进 `diagnostics.ts`；`onSave` 信任确认弹窗）。
- **`.vscode/tasks.json` 归并规则**：只做 `ListScripts` 的一个只读输入源（约 120 行 Go JSONC 解析，id 加 `vscode:` 前缀，`source: VSCODE`），只读 `type` 为 `shell`/`process` 的任务，跳过其他扩展专用类型；变量替换与 P3a 共用（补 `${fileBasename}`、`${fileExtname}`）；内置问题匹配器统一采用 VS Code 命名（`$go`、`$tsc`、`$gcc`、`$python`、`$eslint`），在 `.tether/scripts.json` 和 `.vscode/tasks.json` 通用，零重复执行引擎与 UI。
- **自动触发安全**：`onSave` 钩子按“工作区路径 + `scripts.json` SHA-256”校验信任记录，未信任时弹出一次性确认。
- **必要测试与实测**：Go 测试覆盖 `.vscode/tasks.json` 解析（注释/尾逗号、忽略非 shell/process、变量替换）、5 种内置问题匹配器、内容哈希信任校验；真实浏览器实测保存带错 `.go`/`.py` 文件在“输出”面板出日志并在编辑器与“问题”面板画红线跳转。

##### S3-B 右侧多对话标签与审阅体验收尾（`feat/ide-chat-tabs`）

- **范围**：`web/src/components/ide/IdeAgentPanel.tsx`、`agentPanel.ts`、`EditorArea.tsx`、`views.tsx`（`ReviewView`）。
- **内容**：辅助侧栏顶栏升级为多对话标签页（按工作区持久化打开列表，保留历史时钟下拉与 `+` 新建）；待审阅时面包屑右侧显示紧凑“全部接受 / 下一个文件”；`head_drifted` 时在 `ReviewView` 顶部显示“HEAD 已变化 · 以当前状态重建基线”。
- **必要测试与实测**：vitest 覆盖多对话标签状态管理；真实浏览器实测双标签切换保草稿、`head_drifted` 提示与重建基线。

### 17.4 尚未定稿的问题

1. **阶段四第二版（插件/MCP 安装、启停与卸载）**：四家 CLI 均有原生子命令，但参数与非交互确认机制各异（例如 `claude plugin install` 对声明命令要求 `--accept-command <sha256>` 或 `-y`），且跨智能体共享的 `~/.agents/skills` 不归任何单一 CLI。需单独设计：哪些操作从 CLI 探测后委派、如何安全呈现命令确认、以及仅针对共享 Skills/工作区文件的节点直装边界。
2. **P2 后续项排期**：双编辑组并排轻拆分、独立 worktree 审阅、欢迎页 `Clone repo`、文件 Git 时间线，待阶段二和阶段四第一版上线后再按真机反馈定序。
