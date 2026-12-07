# 事件同步

> 🌐 [English](Event-Sync.md) · **简体中文**

本页说明 Tether 从节点会话 actor 产出事件、经 hub 单流聚合转发，到 Web 与安卓客户端增量合并和分级重拉的完整同步机制，面向阅读或修改同步逻辑的开发者。

## 三层序列号与回放窗口

同步状态按作用域拆成三层：会话用单调 `rev` 保护时间线连续性，节点用 `{boot, seq}` 维护单机回放窗口，hub 的回放窗口只装入口自身事件、不缓存也不重排节点事件。

| 层级 | 唯一所有者 | 序列号 / 游标 | 回放窗口 | 包含事件 |
|---|---|---|---|---|
| 会话时间线 | 会话 actor goroutine（`server/node/session/session.go`） | 会话内单调递增 `rev`（持久化在 `Session.rev`） | 无内存窗口；断档时按 `GetSessionView` 重拉 | `ItemsChanged`、`ItemDelta` |
| 节点事件流 | 节点 `eventlog.Log`（`server/node/node.go`） | `{boot, seq}`（进程内 `node_seq`） | 16 MiB 或 1 小时 | 工作区、会话、时间线、任务、终端、浏览器标签、审阅、额度、设置、智能体目录、名册变更 |
| 入口事件流 | hub `eventlog.Log`（`server/hub/hub.go`） | `{boot, seq}` | 4 MiB 或 1 小时 | `NodeChanged`、`NodeRemoved`、`PairingsChanged`、`NodeEnrollmentsChanged`、`RosterChanged` |

- **会话 actor 与 `rev`**：节点上每个会话由一个 `Session.run()` goroutine 独占状态，外部代码只能通过 `do`（需加载时间线）或 `look`（轻量读取元数据）投递命令。每次 `upsert` 或刷出流式文本时，`s.data.Rev` 严格加 1，并发出带该 `rev` 的 `ItemsChanged` 或 `ItemDelta`（定义见 `proto/tether/node/v1/event.proto`）。
- **节点 `boot` 与回放窗口**：`server/internal/eventlog/log.go` 每次创建日志时用 `rand.Text()` 生成随机 `boot`，`seq` 从进程启动时的微秒时间戳（`time.Now().UnixMicro()`）起步。订阅者传入 `{since, boot}`，只有 `boot` 一致且 `since` 之后的事件仍在窗口内，`Sub.Resumed` 才为 `true` 并把积压事件放进 `Backlog`；否则返回 `Resumed = false` 并从当前 `Head` 重新订阅。单条订阅的 channel 缓冲为 1024 条，消费太慢溢出会以 `ErrOverflow` 结束流，迫使对端带最后已应用的游标重连。
- **hub 只缓冲入口自身事件**：`server/hub/hub.go` 创建的 `eventlog.Log` 上限 4 MiB / 1 小时，只记录节点状态与移除、设备配对、节点注册请求和名册变更。节点事件不进 hub 缓冲，转发时外层 `hubv1.Event.seq` 固定为 `0`，节点事件内部保留节点自己的 `seq`；因此 hub 重启或客户端在多入口之间切换时，只要节点本身没重启且没超出节点回放窗口，各节点的事件流照样续传。

## 单流聚合与按节点转发

客户端只维护一条 `tether.hub.v1.EventService/Watch` 长流，请求里带上入口游标和每个节点的 `{boot, seq}` 游标，hub 在这条流内为每个在线节点各开一条节点 `Watch` 转发。

`server/hub/events.go` 中 `eventService.Watch` 的处理流程如下：

1. 用 `req.Entry` 订阅 hub 自己的 `eventlog.Log`，立即发送入口的 `Hello{resumed, boot}`（`seq` 为续传起点或当前 `Head`），再按序发出入口积压事件。
2. 创建本条 `Watch` 独占的 `followers` 管理器，把 `req.Nodes` 拷入各节点的游标表。对当前在线的每个节点，以及后续从入口事件看到 `NODE_STATE_ONLINE` 的节点，各起一个 `follower` goroutine 调用 `tether.node.v1.EventService/Watch{since, boot}`。
3. 节点流发回的每条事件（含节点自己的首条 `Hello`）都被包进 `NodeEvent{node, event}` 经外层流发给客户端。`follower` 只更新自己追踪的游标；各节点内部严格保序，节点之间不做全局定序。
4. 节点流若在节点仍在线时意外结束，`follower` 自动重连：如果上一条流已经收到节点 `Hello` 就立即重连，否则按 1 秒到 30 秒指数退避；节点离线则退出 `follower` 并把最后游标交回 `followers.cursors`，等节点重新上线时从该游标续传；收到 `NodeRemoved` 时取消 `follower` 并删除该节点游标。
5. 空闲时 hub 每 10 秒发送一条 `Heartbeat`（`seq = 0`，不进回放、不推进游标）。客户端（Web 的 `STALL_TIMEOUT_MS = 25_000` 与安卓 OkHttp streaming 的 25 秒读超时）超过 25 秒未收到任何事件即判定死流并重连。

> 节点注册表（`server/hub/nodes/node.go`）也会对每个在线节点另开一条从当前开始的内部 `Watch`，用于探测在线状态和在最后一轮结束时触发构建替换，它不向客户端转发事件（见 [节点内部机制](Node-Internals-zh.md)）。

```mermaid
sequenceDiagram
    participant C as 客户端
    participant H as hub
    participant NA as 节点 A
    participant NB as 节点 B

    C->>H: Watch(entry={bootH, seqH}, nodes={A: cA, B: cB})
    H-->>C: Hello(resumed, bootH) + 入口回放
    par hub 为每个在线节点开一条 follower 流
        H->>NA: Watch(since=cA.seq, boot=cA.boot)
        NA-->>H: Hello(resumed=true, bootA) + Backlog
        H-->>C: NodeEvent(A, Hello) + 后续事件
    and
        H->>NB: Watch(since=cB.seq, boot=cB.boot)
        NB-->>H: Hello(resumed=false, bootB')
        H-->>C: NodeEvent(B, Hello(resumed=false))
        C->>H: 重拉节点 B 元数据与显示中时间线
    end
    Note over C,H: 某会话 rev 断档时，仅重拉该会话 GetSessionView
```

## 三级重拉

哪一层游标续不上就只重拉哪一层，把恢复代价限制在最小范围，同时保证单节点或单会话的故障不会卡住整条事件流。

1. **第一级：入口重拉（Entry Resync）**
   - 触发条件：收到入口 `Hello` 且 `resumed == false`（首次连接、hub 重启换了 `boot`、或离线超过入口 1 小时 / 4 MiB 窗口）。
   - 动作：并发拉取 `ListNodes`、`ListPairings`、`ListNodeEnrollments`，更新入口级状态，并从本地 `nodeCursors` 中删掉已不在节点列表里的节点。每个节点自身的数据不在这里重拉，而是交给随后到达的节点 `Hello` 决定。
   - Web 端额外行为：若入口 `boot` 相对上次变化，触发 `checkWebBuild()`（`web/src/lib/webBuild.ts`）检查服务端静态资源是否更新。
2. **第二级：节点重拉（Node Resync）**
   - 触发条件：收到某节点的 `NodeEvent(Hello)` 且 `resumed == false`，或者该节点上次重拉失败仍留在 `behind` 集合里。
   - 动作：只针对该节点并发重拉元数据（智能体目录、工作区、会话列表、任务、额度；Web 端额外拉终端、浏览器标签、节点设置、项目脚本与审阅状态）。
   - 时间线处理：Web 端只重拉当前挂载在视图中的会话时间线（通过 `showTimeline` 引用计数追踪），把其他打开过但已隐藏的会话时间线直接丢弃，等用户再次切回去时再按需加载；安卓端重拉当前 `timelines` 里的会话。如果某节点重拉失败，它留在 `behind` 中，其余节点继续正常接收事件；等该节点下次发来 `Hello` 时再次补拉。
   - 续传成功时的补漏：若节点 `Hello` 的 `resumed == true` 且不在 `behind` 中，Web 端仍会调 `loadMissing(nodeId)` 补拉正在显示但之前加载失败的时间线和审阅状态；安卓端递增 `NodeData.hellos` 触发界面补拉。
3. **第三级：会话重拉（Session Resync）**
   - 触发条件：应用 `ItemsChanged` 或 `ItemDelta` 时，对比本地 `timeline.rev` 与 `ev.rev`：
     - `ev.rev <= timeline.rev`：判定 `stale`（快照已包含），忽略。
     - `ev.rev == timeline.rev + 1`：正常应用并把 `rev` 推进到 `ev.rev`。
     - `ev.rev > timeline.rev + 1`：判定 `gap`（断档），只调用该会话的 `GetSessionView` 重拉，不阻塞事件流继续处理其他会话。
   - 并发保护（Web 端 `web/src/state/sync.ts`）：同一个会话同一时间只允许一个在途拉取（`fetching` Map）。拉取期间到达该会话的 `ItemsChanged` / `ItemDelta` 会暂存到 `flight.missed`，等 `GetSessionView` 返回后顺序回放；如果回放中再次遇到 `gap`，自动重新拉取，连续超过 `MAX_GAP_RETRIES = 3` 次则报错提示用户稍后重试。

## 增量攒批与时间线懒加载

流式输出和长会话是事件同步的主要性能热点，节点端与客户端分别通过攒批和懒加载控制 CPU、带宽与内存开销。

### 流式增量攒批

- **节点端 50 ms 合批（`server/node/session/session.go`）**：智能体往往每次只吐几个字符。`Session.delta()` 不立刻推进 `rev` 和发事件，而是把字符按 item 归并到 `s.streamed`，并启动 `streamWindow = 50ms` 定时器。定时器到期，或在到期前收到任何外部命令（`cmds`）、非 `driver.Delta` 事件、智能体退出或会话关闭信号时，立即执行 `flushStreamed()`：把文本追加到内存 item（标为 `unsaved`，不逐片写 SQLite）、递增 `s.data.Rev`、每个 item 发出一条 `ItemDelta`。因为任何 `View()` 命令都会先 `flushStreamed()`，快照与后续事件的 `rev` 始终一致。
- **Web 端按任务合并渲染（`web/src/state/store.ts`）**：`oncePerTask()` 借助 `MessageChannel` 包装 zustand store，事件流一次涌入几十条事件时，React 视图在每个事件循环任务里只收到一次通知并重渲染一次；直接订阅原始 store 的非视图模块（如通知协调器）仍逐条即时收到变化。

### 时间线懒加载

- **节点内存懒加载与回收（`server/node/session/session.go`）**：节点启动时只加载会话元数据行，时间线留在 SQLite 里（`items` 和 `index` 为 `nil`）。列表、置顶、归档、改名等走 `look` 不触发读库；真正需要时间线的操作走 `do` 调用 `wake()` 载入。没有运行中的智能体进程时，会话闲置 `timelineIdle = 5` 分钟触发 `sleep()`，把 `unsaved` 项落盘后释放时间线内存；有智能体进程但在非运行态且无后台任务时，闲置 `agentIdle = 30` 分钟关闭进程并释放时间线。
- **客户端尾部懒加载**：Web（`web/src/state/sync.ts`）与安卓（`android/app/src/main/kotlin/io/github/kheesu/tether/state/Store.kt`）首次打开会话都传 `lastTurns = 2`（`TAIL_TURNS = 2`），只拉取最后 2 轮。节点在 `Session.View()` 中截断更早的轮次，同时返回 `earlier_turns`（省略的轮数）和 `earlier_changes`（省略轮次的文件改动汇总，供 Web 输入框上方直接展示改动统计而无需拉全量）。
- **按需展开全量**：用户点击时间线顶部的“显示更早的 N 轮”按钮，或在 Web 端打开时间线搜索（`SessionView.tsx`）、打开上下文明细（`ContextPopover.tsx`）时，以 `lastTurns = 0` 重新拉取全部轮次。Web 端如果尾部拉取还在进行中就收到全量请求，不会并行发两条请求，而是置 `flight.upgrade = true` 在尾部拉取结束后紧接着拉全量。
- **未加载早期轮次的事件过滤**：`applyItems`（Web `web/src/state/timeline.ts` 与安卓 `Timeline.kt`）在 `earlier > 0` 时，若收到一条本地不存在且 `create_time` 早于当前首条 item 的插入项（通常是早期轮次子代理的迟到更新），会直接忽略，防止它被错插到时间线末尾。

## Web 与安卓的两份实现

Web 与安卓各自实现了一套同构的状态同步器，核心状态机和 `rev` 合并逻辑一一对应；修改同步协议或重拉策略时必须两边同步改动。

| 职责 | Web 实现 | 安卓实现 |
|---|---|---|
| 事件流主循环、游标管理、三级重拉、时间线拉取 | `web/src/state/sync.ts` | `android/app/src/main/kotlin/io/github/kheesu/tether/state/Store.kt` |
| `ItemsChanged` / `ItemDelta` 的 `rev` 校验与增量合并、`newerSession` 比较 | `web/src/state/timeline.ts` | `android/app/src/main/kotlin/io/github/kheesu/tether/state/Timeline.kt` |
| 全局状态容器与派生视图 | `web/src/state/store.ts`（zustand + `oncePerTask`） | `android/app/src/main/kotlin/io/github/kheesu/tether/state/Store.kt`（`MutableStateFlow`） |
| 多入口故障切换与 `Hello` 竞速 | 桌面端代理在 `desktop-go/internal/proxy/upstream.go` 处理；浏览器单入口 | `android/app/src/main/kotlin/io/github/kheesu/tether/state/Failover.kt` 与 `net/Hub.kt` |
| 单元测试 | `web/src/state/sync.test.ts`、`sync.nodes.test.ts`、`sync.isolation.test.ts`、`timeline.test.ts` | `android/app/src/test/kotlin/io/github/kheesu/tether/TimelineTest.kt`、`FailoverTest.kt`、`HubContractTest.kt` |

两份实现按端侧形态存在少量合理差异：

- **Web 端**：有 `oncePerTask` 渲染合并、`fetching.missed` 拉取期间事件暂存、`showTimeline` 引用计数清理隐藏时间线，并消费终端、串流浏览器标签和审阅（`ReviewChanged`）事件。
- **安卓端**：直接忽略 `BROWSER_TAB`、`BROWSER_TAB_REMOVED`、`REVIEW` 事件（安卓用本地转发预览，无串流浏览器与 IDE 审阅）；事件流由应用级前台服务 `ConnectionService` 持续驱动（见 [客户端实现](Client-Internals-zh.md)），断连时结合 `Failover` 和 `raceEntries` 在多个入口间自动切换且保留全部游标（见 [多入口与容灾](Multi-Entry-zh.md)）。

改动 `proto/tether/hub/v1/event.proto`、`proto/tether/node/v1/event.proto`、`GetSessionView` 语义或任一端的重拉规则时，务必同时检查上述两套文件并补齐双端测试。
