# Tether 多入口与容灾：规范

> 配套 [decentralization.md](decentralization.md)（计划书）。本文写到实现者可以直接动手的程度：每节标明所属阶段、要改的文件、协议和数据格式、行为规则和测试。行号指 `cb8a839`，动手前以符号名为准。
>
> 实现时遵守 `CLAUDE.md` 的工程约定：只在信任边界校验，错误带 Connect code 冒泡，不吞错误，重试只放在连接层；改契约只改 `proto/` 后运行 `make gen`，并且要通过 buf 的 FILE 级 breaking 检查，所以**只加字段、不删字段**，废弃字段在注释里写明。

## 目录

- S1 术语
- S2 节点本地通道（P0）
- S3 hub 代理拦截（P0）
- S4 版本与构建替换（P0）
- S5 反向连接器与错误分类（P0，P1c 扩展）
- S6 事件按节点续传（P1a）
- S7 节点身份（P1b）
- S8 名册（P1b）
- S9 多入口（P1c）
- S10 会话票据（P1c）
- S11 客户端的入口列表与切换（P1c、P2）
- S12 属主应急 CLI（P0）
- S13 备份与恢复（P0）
- S14 测试清单
- S15 盲中继（远期，设计草案）
- S16 入口之间同步名册（P2）
- S17 反向节点自动更新（P2）
- S18 多入口的界面（P2）

---

## S1 术语

| 术语 | 含义 |
|---|---|
| 入口（entry） | 一个 `tether-hub` 进程，即今天的 hub。对客户端提供 Web、API 和事件聚合 |
| 节点（node） | 一个 `tether-node serve` 守护进程，跑智能体 |
| 属主通道 | 节点的 `run/node.sock`。经 `ssh … tether-node attach` 和本机 `attach` 进来的连接都算属主通道，因为能连上它就说明是同一个系统用户 |
| 网络通道 | 节点主动发起的反向连接（`/nodes-connect`），以后还有盲中继 |
| 智能体通道 | 节点的 `orch/s.sock`，只给智能体用 |
| 名册（roster） | 入口签名的“加入”和“移除”声明的集合，决定谁是设备、节点、入口 |
| 条（statement） | 名册里的一条签名声明 |
| 根（root） | 名册的根公钥，即第一个入口的 `identity.pem` 公钥。只有它能开新纪元 |
| 纪元（epoch） | 名册的代。新纪元丢弃旧纪元的全部条，用于入口被攻破后的恢复 |
| 票据（ticket） | 入口签发、所有入口通用的会话凭证，取代今天的 token |
| 游标（cursor） | `{boot, seq}`：某个事件日志的启动标识和序号 |

---

## S2 节点本地通道（P0）

### S2.1 目录布局

```
~/.tether/node/
  run/              0700  属主通道，只有守护进程和属主 CLI 使用
    node.sock       0600
    node.lock
    tmux.sock
    tmux-exit-*
  orch/             0700  智能体通道，沙箱只挂这个目录
    s.sock          0600
    tether-node   0700  CLI 副本，守护进程每次启动时覆盖（Windows 上是 tether-node.exe）
  node_key.pem      0600  节点密钥（P1b 起所有节点都有）
  hub.json          0600  反向连接配置（P1c 起改为 entries.json，见 S9.2）
  state.db
  bin/<build>/      节点程序，不可变
```

### S2.2 智能体 socket

- **Layout**（`server/node/daemon.go:41-42`）：新增 `OrchDir()` 返回 `<root>/orch`，`OrchSocket()` 返回 `<root>/orch/s.sock`，`OrchCLI()` 返回 `<root>/orch/tether-node`（Windows 加 `.exe`）。
- **监听**（`ServeWithOptions`，`daemon.go:91-123`）：在创建 `run/` 的同一处创建 `orch/`（0700）；删除残留的 `s.sock`，监听后 chmod 0600；第二个 accept 循环用 `n.OrchHandler()` 服务 h2c，生命周期和 `node.sock` 的循环一致。
- **处理器**：`Node.OrchHandler()` 只挂 `POST /internal/orch/{method}`，其他路径返回 404。同时把这个路由从 `Node.Handler()`（`server/node/node.go:160`）里删掉，于是反向连接上也不再有它。
- **CLI 副本**：守护进程启动时把 `os.Executable()` 复制到 `OrchCLI()`。先写临时文件，再 fsync、rename，权限 0700。复制失败就启动失败，不静默降级。
- **环境变量**（`node.go:107` 的 `SetCLIEnv`）：`TETHER_CLI` 指向 `OrchCLI()`，`TETHER_SOCKET` 指向 `OrchSocket()`。其余变量不变（`server/node/session/manager.go:467-484`）。
- **ACP 沙箱**：`orchExtraDirs`（`server/node/driver/acp/acp.go:156-187`）逻辑不用改，它挂的是 CLI 和 socket 所在的目录，迁移后两者都在 `orch/`，结果就是只挂 `orch/` 一个目录。同步更新 `permissions_test.go:404-411` 的期望值。
- **Codex 沙箱**：驱动不额外放行任何目录（`server/node/driver/codex/settings.go:27-43`）。迁移后实测一次 `workspace-write` 模式下能否连上 `orch/s.sock`，结果写进 PR 描述；连不上时行为和今天一样（要升权才能委派），不在本期处理。
- **`unsafeSubcommands`**（`permissions.go:124-131`）：加上 `"tether-node": {"serve", "attach", "stop", "join", "admin"}`，这样对 `tether-node` 的会话级批准不会顺带覆盖这些子命令。
- **托管技能**（`server/node/skills.go`）只引用 `$TETHER_SOCKET`，不用改。

### S2.3 环境变量契约（不变，只是路径变了）

| 变量 | 值 |
|---|---|
| `TETHER_CLI` | `<root>/orch/tether-node` |
| `TETHER_SOCKET` | `<root>/orch/s.sock` |
| `TETHER_SESSION` | 会话资源名 |
| `TETHER_SESSION_TOKEN` | HMAC(session, hop)，`server/node/session/token.go` |
| `TETHER_NODE` | 节点 ID（接入 hub 后才有） |

### S2.4 `Shutdown` 只认属主通道

- 在 `daemon.go` 的 unix socket accept 循环里，把 `http2.ServeConnOpts.Context` 设为带“属主”标记的 context（`context.WithValue(ctx, ownerKey{}, true)`）。反向连接（`connect.go:235-238`）和 `orch` socket 不带这个标记。
- `systemService.Shutdown`（`server/node/svc_system.go:57`）开头检查标记，没有就返回 `connect.CodePermissionDenied`，消息为“只能经本机 socket 关闭节点”。
- 调用方现状：`node.Stop`（`daemon.go:202-230`）和 hub 的 `replace`（`server/hub/nodes/node.go:326-343`）都走属主通道，不受影响。反向节点不会被 hub 调 `Shutdown`。

### S2.5 测试

- `orchExtraDirs` 的返回值只有 `<root>/orch`（改 `permissions_test.go`）。
- 新测试：经 `orch/s.sock` 调 `tether.node.v1.SystemService/GetInfo` 返回 404；经 `orch/s.sock` 调 `/internal/orch/nodes.list`（带合法 token）成功。
- 新测试：用反向连接的处理路径（不带属主标记的 context）调 `Shutdown` 返回 `PermissionDenied`；经 `node.sock` 调成功。
- 现有的 `hub/orch_e2e_test.go` 委派端到端测试照常通过。

---

## S3 hub 代理拦截（P0）

- **位置**：`server/hub/nodes/registry.go:196-214` 的代理处理器，现在只拒绝 `internal/` 前缀（L205-207）。
- **规则**：去掉 `/nodes/{id}` 前缀后的路径若在下表中，返回 403，响应体和现有的 `internal/` 拒绝一致。

| 路径 | 理由 |
|---|---|
| `internal/*` | 已有 |
| `tether.node.v1.SystemService/Shutdown` | 只有入口的替换流程和属主 CLI 能关节点 |
| `tether.node.v1.SystemService/OpenControlBridge` | 控制桥只能由入口打开；客户端打开会覆盖节点的控制桥 |
| `tether.node.v1.SystemService/SyncRoster` | 只有入口和节点交换名册；经代理来的请求在 SSH、本机节点上算属主通道，客户端能抢先给节点设定根 |
| `tether.node.v1.SystemService/InstallBuild` | P2：只有入口给反向节点推送新构建（S17） |

- 入口自己的调用不经过这个代理（`server/hub/nodes/node.go` 直接用节点 client），不受影响。
- **测试**：已登录设备经 `/nodes/local/tether.node.v1.SystemService/Shutdown` 得到 403，节点仍在线；现有替换测试（换构建后自动替换守护进程）照常通过。

---

## S4 版本与构建替换（P0）

### S4.1 版本号来源

- 所有二进制（hub、本机节点、`bin/dist/*`、桌面端打包的 sidecar）都用 `-ldflags '-X github.com/kheesu/tether/server/internal/version.Version=$(VERSION)'` 注入版本号。
- **Makefile**：
  - `VERSION` 默认取 `git describe --tags --match 'v*' --exact-match` 去掉前缀 `v`；不在标签上时取最近的标签加 `-dev`（如 `0.5.14-dev`）；没有任何标签时为 `0.0.0-dev`。删掉写死的 `VERSION ?= 0.3.0`，但仍允许命令行覆盖。
  - `node-dist`（`Makefile:16`）和 `build` 目标都加上 `-ldflags '$(LDFLAGS)'`。
- **桌面端 CI**（`.github/workflows/desktop.yml:84-100`）：在现有的 `-s -w` 后追加同一个 `-X`，版本取 `v*` 标签；`workflow_dispatch` 时用 `<最近标签>-dev`。
- **代码默认值**（`server/internal/version/version.go:5`）：改为 `"0.0.0-dev"`，即“没注入过”的开发构建。

### S4.2 版本比较

- **发布版本**严格匹配 `^\d+\.\d+\.\d+$`，**其余一律算开发构建**（带 `-dev` 或任何后缀）。
- 发布版本之间按三段整数比较。不引入 semver 库。
- 函数放在 `server/internal/version`：`IsRelease(v string) bool`、`Compare(a, b string) int`（只对发布版本有意义）。

### S4.3 替换规则

入口准备给节点安装的程序记为 `offer = {version, build}`，节点正在跑的记为 `running = {version, build}`（`NodeInfo.version`、`NodeInfo.build`）。

| 条件 | 动作 |
|---|---|
| `offer.build == running.build` | 不替换 |
| 两边都是发布版本，且 `Compare(offer, running) > 0` | 替换（有进行中的 turn 就先等，逻辑同今天） |
| 两边都是发布版本，且 `Compare(offer, running) <= 0` | 不替换，也不设置 `pending_build` |
| 任意一边是开发构建 | 按哈希替换（即今天的行为，方便开发） |

- **`offer.version` 从哪来**：`bin/dist/*` 和本机节点程序与 hub 出自同一次 `make`，所以 `Link` 里的版本就是 hub 自己的 `version.Version`。在 `Link`（`server/hub/nodes/dial.go:16-21`）里加 `Version string`，由 `dial.go:47`、`remote.go:136-140`、`windows.go:35` 设置。
- **改动点**：`server/hub/nodes/node.go:233-251` 的比较、L285-295 的 `pending` 重试、`replace`（L326-343）不变；反向节点的 `pending_build`（L236-240）也套用同一张表；`hub.go:206-230` 的 `expectedNodeBuild` 一并返回版本。
- `pending_build`（`proto/tether/hub/v1/node.proto:60-64`）语义不变：只在上表判定为“该替换”时设置。

### S4.4 测试

- `internal/version` 的表驱动测试：`IsRelease`、`Compare`。
- 替换判定函数抽成纯函数 `shouldReplace(offer, running) bool`，表驱动覆盖上表四行。
- 现有的换构建端到端测试照常通过（测试构建都是开发构建）。

---

## S5 反向连接器与错误分类（P0，P1c 扩展）

### S5.1 hub 端的响应（`server/hub/enrollment.go`）

| 情况 | 现在 | P0 之后 |
|---|---|---|
| `StartNodeConnect`：节点行不存在 | `NotFound` | 不变 |
| `StartNodeConnect`：入口经本机或 SSH 通道直接管理该节点 | `FailedPrecondition` | 节点记一条 INFO，对这个入口等 5 分钟再试（控制桥连上后会暂停这个连接器） |
| `/nodes-connect`：节点不存在、类型不对、公钥不匹配 | 403 + `X-Tether-Revoked: 1` | 不变 |
| `/nodes-connect`：节点签名无效（L560） | 403 + `X-Tether-Revoked: 1` | **403，不带 `X-Tether-Revoked`** |
| challenge 过期或未知 | 409 | 不变 |

签名无效可能是时钟、代理改写或 bug 造成的，不能据此判定节点已被移除。

### S5.2 节点端的启动

- `serve` 启动时，只要 `<root>/hub.json` 存在，就启动反向连接器，不再依赖 `--connect` 参数（`daemon.go:58-90,141-147`）。`--connect` 继续被接受但不起作用，因为用户已有的 launchd、systemd 单元里可能带着它；在 `--help` 里标明已废弃。
- 这样 `attach` 拉起的守护进程（`daemon.go:308`）也会启动反向连接，修掉“`attach` 重启后反向连接消失”的问题。
- 连接器进入 `REVOKED` 后，`Run` 返回，守护进程继续服务 unix socket（现状），日志写明原因。

### S5.3 跨节点调用的目标不存在

- **hub**（`server/hub/orch.go`，经 `Registry.Client` 找目标节点的路径，`registry.go:62` 返回 `NotFound`）：在控制桥调用里，目标节点不在注册表时改为返回 `connect.CodeUnavailable`，消息为“节点 %q 暂时不可用”。`/nodes/{id}/` 代理对客户端的 404 不变；未知的桥方法仍返回 `NotFound`（`orch.go:521`）。
- **节点**（`server/node/session/watch.go:528`）：判定逻辑不变。`NotFound` 和 `InvalidArgument` 仍算永久错误，但 hub 不再因为“节点暂时不在”返回 `NotFound`，于是这种情况走 6 小时重试窗口（`watch.go:27`）。
- **测试**：watch 的目标节点从注册表中暂时消失再回来，通知最终送达；目标会话被删除时仍立即判为 `undeliverable`。

### S5.4 P1c 扩展

多入口下每个入口一个连接器，`REVOKED` 只看签名的名册，见 S9.2。

---

## S6 事件按节点续传（P1a）

### S6.1 目标

- 客户端的续传游标按节点记：每个节点一个 `{boot, seq}`，加上入口自己状态的一个 `{boot, seq}`。
- 入口不再给节点事件分配全局 `seq`，也不再缓存节点事件；续传由节点自己的回放窗口负责。
- 客户端换入口、入口重启后，节点事件照样续上，只有入口状态（节点列表、配对、注册请求）重新加载。

### S6.2 节点端

**proto**（`proto/tether/node/v1/event.proto`）：

```proto
message WatchRequest {
  // Seq of the last event the caller applied. 0 to start from now.
  uint64 since = 1;
  // Boot of the log `since` belongs to. Resuming requires it to match.
  string boot = 2;
}

message Hello {
  bool resumed = 1;
  // Random per process start; a cursor from another boot never resumes.
  string boot = 2;
}
```

**eventlog**（`server/internal/eventlog/log.go`）：
- `New` 额外生成 `boot`：`crypto/rand.Text()`（128 位随机，26 个 base32 字符）。`seq` 的起点仍是 `time.Now().UnixMicro()`（L47）。
- `Subscribe(since uint64, boot string)`：`boot != l.boot` 时不续传（`resumed=false`，不回放），其余规则不变（L87-108）。
- 新增 `Boot() string`。

**节点**：
- 回放窗口改为 1 小时、16MiB（`server/node/node.go:32-33`）。
- `svc_event.go:16-44` 把请求里的 `boot` 传给 `Subscribe`，hello 带上 `boot`。

### S6.3 入口端

**proto**（`proto/tether/hub/v1/event.proto`）：

```proto
message WatchRequest {
  // Deprecated: ignored. Clients send `entry` and `nodes`.
  uint64 since = 1;
  // Cursor into this entry's own events: node list, pairings, enrollments.
  Cursor entry = 2;
  // Cursor into each node's events, keyed by node resource name ("nodes/x").
  // Unknown names are ignored.
  map<string, Cursor> nodes = 3;
}

message Cursor {
  string boot = 1;
  uint64 seq = 2;
}

message Event {
  // For the entry's own events: their seq in the entry's log.
  // 0 for node_event (the node event carries its own seq) and heartbeat.
  uint64 seq = 1;
  oneof kind { ...unchanged... }
}

message Hello {
  // Whether the entry's own events after `entry` follow.
  bool resumed = 1;
  // Boot of the entry's log.
  string boot = 2;
}
```

**入口自己的日志**：
- `h.publish`（`server/hub/hub.go:232-237`）只接收入口自己的事件：`NodeChanged`、`NodeRemoved`、`PairingsChanged`、`NodeEnrollmentsChanged`，P1b 起还有 `RosterChanged`。窗口保持 1 小时、4MiB（L39-44），它现在只装小事件。
- 节点事件不再进这个日志。`server/hub/nodes/node.go:276-284` 的转发循环保留，用作在线判断和 turn 结束后的替换触发（`endsTurn`，L285-295），但不再调用 `n.publish` 转发节点事件。`lastSeq`（L69、L253-256）随之删掉：入口自己的常驻订阅每次都从“现在”开始。

**每个客户端的 Watch**（`eventService.Watch`，`hub.go:428-467`）：
1. 用 `req.entry` 订阅入口日志，发 `Hello{resumed, boot}`，`seq` 规则同今天；接着发回放和实时事件。
2. 对注册表里每个在线节点，起一个 goroutine，用该节点的 client 调节点 `Watch{since: c.seq, boot: c.boot}`，其中 `c` 是 `req.nodes["nodes/<id>"]`，没有就是零值。收到的每条事件（包括节点的 hello）包成 `NodeEvent` 发给客户端，`Event.seq` 为 0。
3. 每个 Watch 自己记录“每个节点最后转发到哪里”（`{boot, seq}`）。
4. 节点从离线变为在线（订阅入口日志中的 `NodeChanged` 即可得知）时，为它起 goroutine，游标取第 3 步记录的值，没有就取 `req.nodes` 里的值。
5. 节点流结束（节点断开或溢出返回 `Unavailable`）时，goroutine 结束；节点仍在线就立即用第 3 步的游标重开一次，连续失败按连接层的退避处理。
6. 节点被移除（`NodeRemoved`）时停止对应的 goroutine。
7. 所有 goroutine 写同一个发送通道，由一个循环串行发送；每个节点内部的顺序由各自的 goroutine 保证，节点之间不需要全序。
8. 心跳每 10 秒一次，`seq` 为 0，不携带游标。客户端 25 秒收不到任何事件就认为连接已死，留出一次心跳迟到的余量。

**测试改动**：`hub/ssh_e2e_test.go:231` 的 `TestSSHNodeErrorInLegacyEncoding` 用 `Since: ev.Seq-1` 续传并期望回放入口的 `NodeChanged`，改为用 `entry` 游标；`hub/nodes/link_test.go:30-31`、`hub/orch_bridge_test.go:53-58` 里的假节点 Watch 要回 `boot`。

### S6.4 客户端

**状态**：
```
cursors = {
  entry: Cursor | null,
  nodes: Map<nodeName, Cursor>,
}
```
- 只放内存，不持久化。
- **游标和它描述的状态同生共死**：清空本地状态的地方（Web 的 `resetAppStore`，`web/src/state/store.ts:114-120`；安卓每次登录新建 `Store`）同时清空 `cursors`，以及 Web 模块级的 `behind` 集合（`sync.ts:121`，现在它会在 reset 后残留）。

**规则**（Web 的 `web/src/state/sync.ts` 和安卓的 `android/.../state/Store.kt` 要一致）：

| 收到 | 动作 |
|---|---|
| 入口 `Hello` | `cursors.entry = {boot, seq}`；`resumed=false` 时只重新加载入口状态：节点列表、配对、注册请求（今天 `reloadAll` 的前半段），**不再**把所有节点放进 `behind` |
| 入口自己的事件（`seq` 非 0） | 应用；`cursors.entry.seq = seq` |
| `NodeEvent` 包着的节点 `Hello` | `cursors.nodes[node] = {boot, seq}`；`resumed=false` 或节点在 `behind` 里时调 `catchUp(node)`，否则调 `loadMissing(node)`（规则同今天，`sync.ts:328-334`） |
| `NodeEvent` 包着的其他事件 | 应用；`cursors.nodes[node].seq = event.seq` |
| `Heartbeat` | 只用于判断连接是否存活，**不推进任何游标**（今天会推进，`sync.ts:51`、`Store.kt:86`） |
| `NodeRemoved` | 删掉该节点的游标和 `behind` 记录 |

- 重连时把 `cursors` 原样放进 `WatchRequest`。
- **安卓补齐**：节点 hello 续上时，安卓今天什么都不做，而 Web 会补拉正在显示却缺失的时间线（`loadMissing`）。安卓的做法是 Store 记下每个节点打招呼的次数（`NodeData.hellos`），会话页面看到次数变了、时间线还缺着，就重新加载；加载失败和打开会话失败一样弹提示，Store 不吞错误。安卓没有终端和设置界面，`reloadNode` 不加载这两样。

### S6.5 测试

- `internal/eventlog`：不同 `boot` 不续传；相同 `boot` 且在窗口内续传。
- hub 端到端：客户端 Watch 收到若干节点事件后断开；重启 hub（同一个节点守护进程仍在）；客户端带游标重连，节点 hello 为 `resumed=true`，入口 hello 为 `resumed=false`，期间产生的节点事件被回放。
- hub 端到端：节点守护进程重启后，客户端带旧游标重连，节点 hello 为 `resumed=false`。
- Web vitest（`sync.test.ts`、`sync.nodes.test.ts`、`sync.isolation.test.ts`）：心跳不推进游标；入口 hello `resumed=false` 不触发节点重载；节点 hello 的处理同上表。
- 安卓 `HubContractTest`：新增一次“断开后带游标续传”。

---

## S7 节点身份（P1b）

### S7.1 所有节点都有节点密钥

- 守护进程启动时 `LoadOrCreate` `<root>/node_key.pem`（P-256，PKCS#8，0600，原子写）。现在只有 `join` 会创建（`server/node/join.go:115`），改为由守护进程统一负责，`join` 复用。
- `NodeInfo` 新增 `bytes public_key = 14;`（SPKI DER，`proto/tether/node/v1/system.proto:36-57`）。
- SSH 和本机节点经属主通道上报公钥，入口直接信任（SSH 本身已经认证过这台机器），记入本地 `nodes.public_key`（已有这一列，`server/hub/store/store.go:48-53`）。

### S7.2 节点 ID

- **格式**：`^[a-z0-9][a-z0-9-]{0,31}$`，可读、不含冒号，可以直接用在 URL、`--node` 参数和 `node/sessions/x` 引用里。
- **分配**：由批准这个节点的入口分配（入口自己的本机节点取主机名的第一段，`Mac-mini.local` 得到 `mac-mini`），算法同今天的 `freeID`（`server/hub/hub.go:398-426`）：主机名或 SSH 主机名转成 slug，冲突时加 `-2`、`-3`。冲突检查的范围从“本地注册表加数据库”改为“名册里的全部节点”。
- **归属**：ID 写在名册的节点成员里（S8.2），和节点公钥绑定。节点从名册里找到 `public_key` 等于自己的成员，就知道自己的 ID。
- **过渡**：名册还没同步到节点之前（P1b 升级后的第一次连接），节点仍按今天的方式从 `BridgeHello.node_id` 得知 ID（`server/node/bridge.go:50-52`、`svc_system.go:64`）。拿到名册后以名册为准；两者不一致时以名册为准，并在日志里记一条。

### S7.3 冲突的确定性处理

名册里可能出现两个公钥不同、ID 相同的节点成员（两个入口同时批准了同名的机器）。求值时（S8.4 第 6 步）处理：
- 加入条的标签（tag）最小的那个保留原 ID。
- 其余的 ID 改为 `<id>-<公钥指纹的前 4 个十六进制字符>`。
- 结果只取决于名册内容，与条到达的顺序无关。

### S7.4 `"local"` 的一次性改名

- P1b 起，入口的本机节点不再叫 `"local"`，而是和其他节点一样，用主机名分配 ID，写进第 1 纪元名册（S8.7）。`localNodeID`（`hub.go:46`）和它在 `hub.go:145,370,410` 的三处用法删掉。
- **节点端改写持久化字段**：`BridgeHello` 新增 `map<string, string> renamed = 4;`（旧 ID 到新 ID）。入口在 P1b 升级后的每次控制桥 hello 里都带上 `{"local": "<新 ID>"}`。节点收到后在一个事务里改写以下字段中**完全等于**旧 ID 的值，并在 `state.db` 里记下已应用的改名，之后跳过：
  - `sessions`：`SessionParent.node_id`（`session.proto:158`）、`SessionHandoff.source_node_id`（`:166`）、`DiscussionParticipant.node_id`（`:138`）；
  - `items`：`WatchCallback.node_id`（`item.proto:44`）、`DiscussionEntry.node_id`（`:314`）、`ParticipantProgress.node_id`（`:356`）；
  - `watches`：`SessionWatch.notify_node_id`。

  这些字段都在 proto blob 里（`server/node/store/store.go:20-63`），要解码、改写、再编码。
- **不改写的**：交接文本里的 `nodeId/sessions/x`（`handoff.go:216`）和 watch 通知里的 `tether-session://…`（`watch.go:674-681`）。它们是给人和智能体看的文本，改不了；发布说明里写明。
- **Web**：`web/src/components/machines/machinesLayout.ts:104,126,142,149,161,227` 里对 `"local"` 的特判，改为看入口 `Node` 上新增的 `bool entry_host = 14;`（这个节点和入口跑在同一台机器上，`proto/tether/hub/v1/node.proto`）。`prefs.ts:27` 按节点 ID 存的偏好，在改名时迁移一次。`CommandMenu.tsx:73` 和 `server/node/session/policy.go:184` 的 `local-self` 是另一个概念（指“本节点自己”），不动。

---

## S8 名册（P1b）

### S8.1 概念

- 名册是“条”的集合。条有三种：**纪元**（列出一批初始成员）、**加入**（加一个成员）、**移除**（移除若干个成员）。
- 成员有三种角色：**设备**（device，即今天的 `devices` 表）、**节点**（node）、**入口**（entry）。
- **只有入口和根能签条。** 设备和节点都不签。
- 集合合并就是求并集，求值结果与条的到达顺序无关。
- 只有 Go 实现名册（入口和节点共用 `server/internal/roster`）。客户端不验证名册。

### S8.2 数据格式

新文件 `proto/tether/roster/v1/roster.proto`，包名 `tether.roster.v1`：

```proto
syntax = "proto3";
package tether.roster.v1;

import "google/protobuf/timestamp.proto";

// Signed is one statement as stored and exchanged. The body is kept as the
// signed bytes and never re-serialized.
message Signed {
  bytes body = 1;      // serialized Statement
  bytes signer = 2;    // SPKI DER of the signing key
  bytes signature = 3; // ECDSA P-256 SHA-256, ASN.1 DER, over "tether-roster-v1\n" || body
}

message Statement {
  // Format version. Readers reject any other value.
  uint32 version = 1;  // = 1
  uint64 epoch = 2;
  google.protobuf.Timestamp create_time = 3; // informational only
  oneof kind {
    Epoch epoch_start = 10;
    Add add = 11;
    Remove remove = 12;
  }
}

// Epoch starts epoch `Statement.epoch` with these members. Only the root signs it.
message Epoch {
  repeated Member members = 1;
}

message Add {
  Member member = 1;
}

// Remove takes out the members added under these tags.
message Remove {
  repeated bytes tags = 1;
}

message Member {
  Role role = 1;
  // device: the existing device id; node: the node id (S7.2); entry: a slug.
  string id = 2;
  string title = 3;
  // SPKI DER. Device-key devices, nodes and entries.
  bytes public_key = 4;
  // Passkey devices: the go-webauthn Credential as JSON, frozen at approval.
  string passkey = 5;
  // Entries: the https origin nodes and clients reach it at. May be empty.
  string origin = 6;
  google.protobuf.Timestamp create_time = 7;
}

enum Role {
  ROLE_UNSPECIFIED = 0;
  ROLE_DEVICE = 1;
  ROLE_NODE = 2;
  ROLE_ENTRY = 3;
}

// Ticket is the session credential entries issue (S10).
message Ticket {
  string device = 1;   // device id
  bytes issuer = 2;    // SPKI DER of the issuing entry
  google.protobuf.Timestamp issue_time = 3;
  google.protobuf.Timestamp expire_time = 4;
  bytes id = 5;        // 16 random bytes
}
```

### S8.3 签名、ID 和标签

- **签名输入**：`"tether-roster-v1\n" || body`。签名用 ECDSA P-256、SHA-256，输出 ASN.1 DER，复用 `server/internal/nodeauth` 的签名和验签函数。
- **条 ID**：`sha256(签名者 SPKI || 签名输入)`。不含签名，所以签名可延展性不影响 ID。包含签名者，是因为同一段内容可能被两把钥匙分别签名：只按内容去重的话，集合只留先到的那一份，而两个签名者里可能只有一个有资格，结果就会随到达顺序变化。
- **成员标签（tag）**：
  - 加入条的成员：标签就是这条的 ID；
  - 纪元条里第 `i` 个成员：`sha256(纪元条 ID || 大端 uint32(i))`。
- **移除**按标签进行。同一个公钥被加入两次就有两个标签；移除这个成员时，入口要把它**当前看到的**全部标签都列进去。之后并发出现的新加入不受影响（即 add-wins 的 OR-Set 语义）。

### S8.4 验证与求值

**接收一条**（入口和节点相同）：
1. 解码 `Signed`，验签，失败就拒收这一条（`InvalidArgument`）。
2. 解码 `Statement`。`version != 1` 或 `kind` 为空（不认识的类型）时，整个同步请求失败，返回 `FailedPrecondition`，消息为“名册格式比本程序新，请升级”。宁可停下，也不跳过。
3. 只检查求值读不了的情况，返回 `InvalidArgument`：`epoch` 为 0（`Roster.Epoch` 用 0 表示“没有纪元”）、加入条不带成员、移除条的标签不是 32 字节。成员的角色、ID、公钥这些字段不检查：条都由入口签名，签名者不合格的条在求值时本来就不算，再检查只是在防自己代码的 bug。
4. 通过的条按 ID 去重后存起来。验签只证明“是谁签的”，签名者有没有资格在求值时判断。

**求值**（输入：根公钥 `root`、全部已存的条；输出：有效成员表）：

```
1. 取所有由 root 签名的纪元条，E = 其中最大的 epoch。
   同一个 E 有多条时取 ID 最小的一条，记为 base。
   一条纪元条都没有时，名册为空。
2. S = epoch == E 的加入条和移除条。其他纪元的条忽略，但不删除。
3. 结构上的入口集（不看移除），求不动点：
   entryKeys = {root} ∪ {m.public_key | m ∈ base.members, m.role == ENTRY}
   重复：对每个 a ∈ S.adds，若 a.member.role == ENTRY 且 a.signer ∈ entryKeys，
         就把 a.member.public_key 加入 entryKeys
   直到不再变化。
   （要求签名者已在集合里：否则任何人自签一条“把我加为入口”，就能让自己签的移除条生效。）
4. 移除集：removed = ∪ { r.tags | r ∈ S.removes, r.signer ∈ entryKeys }
5. 有效成员，求不动点：
   M = { (tag_i, base.members[i]) | tag_i ∉ removed }
   重复：
     signers = {root} ∪ {m.public_key | (t, m) ∈ M, m.role == ENTRY}
     对每个 a ∈ S.adds：若 tag(a) ∉ removed、a.signer ∈ signers、tag(a) 不在 M 中，就把 (tag(a), a.member) 加入 M
   直到 M 不再变化。
6. 合并与冲突：
   - 角色相同、公钥相同（passkey 按凭据 ID）的多个 (tag, member) 合并为一个成员，
     字段取标签最小的那一条，并保留全部标签（移除时要用）。
   - 同一角色下 ID 相同、公钥不同：按 S7.3 改名。
```

- **为什么这样设计**：第 3、4 步只看结构，不依赖第 5 步的结果，所以没有环。第 5 步要求“加入条的签名者当前有效”，所以入口被移除后，它签过的**所有**加入条（不分先后，集合里没有时间）都不再算数。被移除的入口仍可能签出有效的移除条（第 4 步只看结构），这属于可恢复的拒绝服务，用新纪元解决（S8.5）。
- **移除入口时保住它批准过的成员**：入口 X 被移除后，只靠 X 的加入条留在名册里的成员会一起掉出去。所以执行移除的入口除了签移除条，还要把这些成员用自己的钥匙重新签一遍加入条（`roster.Roster.Remove` 自动完成）。效果是：X 被移除之前批准的成员保留，之后再签的都不算。执行移除的入口自己也会因此失效时（它的加入条只由 X 签过），`Remove` 返回 `FailedPrecondition`，要换一个入口或用根来移除。
- **性质**：结果只取决于条的集合；条的任意排列、任意重复都得到同一个 M。S14 要有性质测试。

### S8.5 纪元

- 第 1 纪元在升级时自动生成（S8.7）。
- 新纪元只在一种情况下需要：某个入口被攻破，而且在被移除之前已经签进了别的东西。
- **CLI**（P1c）：`tether roster reset [--data DIR] [--drop <name> ...]`，`name` 写成 `devices/ID`、`nodes/ID` 或 `entries/ID`（本机节点和入口默认同名，光写 ID 有歧义），名册里没有的直接报错。只能在持有根私钥的入口上运行（第一个入口，或者用备份恢复了它的 `identity.pem` 的机器），且 hub 必须停止（`admin.sock` 连得上就拒绝，同 `restore`）。它把当前有效成员去掉 `--drop` 列出的，按成员当前的有效 ID（S7.3 改名后的）签一条 `epoch = E+1` 的纪元条存进 store，被去掉的节点同时删掉本入口的传输配置；hub 下次启动时像普通条一样推送出去。
- 收到更高纪元的条之后，旧纪元的条不再参与求值，但保留 7 天再删，方便排查问题。

### S8.6 存储与同步

**存储**：入口（`server/hub/store`）和节点（`server/node/store`）各加一张表，都用追加的迁移：

```sql
CREATE TABLE roster_statements (
  id        BLOB PRIMARY KEY,  -- sha256 of the signing input
  body      BLOB NOT NULL,
  signer    BLOB NOT NULL,
  signature BLOB NOT NULL
);
CREATE TABLE roster_meta (
  key   TEXT PRIMARY KEY,      -- 'root'
  value BLOB NOT NULL
);
```

**节点 RPC**（`proto/tether/node/v1/system.proto`，`SystemService` 新增）：

```proto
rpc SyncRoster(SyncRosterRequest) returns (SyncRosterResponse);

message SyncRosterRequest {
  bytes root = 1;                                  // SPKI DER
  repeated tether.roster.v1.Signed statements = 2;
}

message SyncRosterResponse {
  repeated tether.roster.v1.Signed statements = 1; // everything the node holds
}
```

- **根的确定**：节点还没有根时，经属主通道来的 `SyncRoster` 可以设置根（SSH 和本机节点）；反向节点的根就是 `hub.json` 里钉住的公钥。之后 `root` 必须相同，不同就返回 `PermissionDenied`。
- **语义**：节点按 S8.4 逐条接收请求里的条，再返回自己持有的全部条（数量是几十条，不必做差量）。
- **节点事件**：节点的条集合因同步而变化时，在事件流上发 `RosterChanged{}`（`proto/tether/node/v1/event.proto` 的 `Event.kind` 新增 `RosterChanged roster = 23;`）。
- **入口什么时候同步**：
  1. 和节点的连接建立时，调一次 `SyncRoster`；
  2. 自己签了新条，或者从任何地方学到新条时，对所有在线节点调 `SyncRoster`；
  3. 常驻的节点订阅里看到 `RosterChanged`，就对那个节点调 `SyncRoster`。
- **收敛路径**：入口 A 签了新条，推给节点 N；N 的条集合变了，发 `RosterChanged`；入口 B 在订阅 N 时看到这个事件，调 `SyncRoster(N)`，于是拿到了 A 的条。
- **入口对客户端**：入口的条集合变化后，在自己的日志里发 `RosterChanged{}`（`proto/tether/hub/v1/event.proto` 的 `Event.kind` 新增 `RosterChanged roster = 17;`），客户端收到后刷新设备列表和入口列表。

**求值结果变化后的效果**：

| 角色 | 入口上 | 节点上 |
|---|---|---|
| 设备被移除 | 取消该设备的全部进行中请求（复用 `auth.Revoke` 里切断连接的逻辑，`server/hub/auth/auth.go:305-320`），之后拒绝它的票据 | — |
| 节点被加入 | 注册表加入该节点；有 SSH 配置就照常拨号，没有就等它反向连进来 | 自己被加入时，从名册取得 ID |
| 节点被移除 | 断开链路，移出注册表，删掉本地传输配置 | 自己被移除时，停止全部连接器（这是签了名的，所以可信），守护进程继续服务 unix socket |
| 入口被加入或移除 | 刷新入口列表；被移除的入口签发的票据从此不认 | 启停对应的连接器（S9.2），拒绝来自被移除入口的连接 |

### S8.7 从现有表迁移（P1b 升级时自动执行）

入口启动时若 `roster_meta` 里没有 `root`：
1. `root` = 自己 `identity.pem` 的公钥。
2. 生成第 1 纪元条，由 root 签名，成员包括：
   - 自己：`ROLE_ENTRY`，ID 用主机名 slug，`origin` 取第一个 `--origin`（没有就留空）；
   - `devices` 表的每一行：`ROLE_DEVICE`，`id`、`title`、`create_time` 照抄，设备密钥填 `public_key`，passkey 填 `passkey`（即现有的 `credential` JSON）；
   - `nodes` 表里有 `public_key` 的每一行（反向节点）：`ROLE_NODE`，`id`、`title` 照抄。
3. 没有公钥的 SSH 节点和本机节点，在它们第一次经属主通道上报 `NodeInfo.public_key` 时，由入口自动签一条加入条，ID 照抄现有 ID。本机节点用 S7.4 的新 ID。
4. 迁移之后的权威来源：
   - **设备列表 = 名册**。`devices` 表不再写入；`last_seen` 挪到新表 `device_seen(device_id TEXT PRIMARY KEY, last_seen INTEGER)`，只在本地记录，不进名册。
   - **节点身份 = 名册**。`nodes` 表只保留本入口自己的传输配置：`ssh_host`、`wsl_distro`、`kind`。
   - `tokens` 表在 P1c 之前照常使用。
5. 配对、注册、移除改为写名册：
   - `AwaitPairing` 里原本调 `store.AddDevice` 的地方（`server/hub/auth/pairing.go:259`），改为签一条设备的加入条；
   - 节点注册的批准（`server/hub/enrollment.go:465-495`），改为签一条节点的加入条；
   - `RevokeDevice` 和 `RemoveNode`，改为调用 `roster.Roster.Remove`：签移除条（列出该成员当前的全部标签），移除的是入口时还要补签被连带掉出的成员（S8.4）。

**测试**：用一个装了两台设备、一个反向节点、一个 SSH 节点的旧数据库启动新入口，`ListDevices`、`ListNodes` 的结果与升级前一致；SSH 节点连上后名册里多出它的加入条。

---

## S9 多入口（P1c）

### S9.1 第二个入口加入

- **命令**：在新机器上运行 `tether entry join <已有入口的 URL> [--data DIR] [--origin <本入口的对外地址>]`。数据目录里已有名册（在这里跑过 `tether-hub`）时拒绝执行，入口只能从新的数据目录加入。
- **流程**：复用节点注册的公开服务 `NodeEnrollmentService`（`proto/tether/hub/v1/enrollment.proto`）和整套限速：
  1. `StartNodeEnrollment` 新增 `EnrollmentRole role = N`（`NODE` 或 `ENTRY`）和 `string origin = N+1`。新入口用自己的 `identity.pem` 作为注册密钥，签名消息不变。
  2. 审批卡片、`tether pairings` 和 `tether approve` 显示角色。批准一个入口，就等于信任它能签名册，卡片上要写明这一点。
  3. 批准后，已有入口签一条 `ROLE_ENTRY` 的加入条（ID 用主机名第一段的 slug，与已有入口冲突时加 `-2`、`-3` 后缀，带上 `origin`），不写 `nodes` 表。
  4. `AwaitNodeEnrollment` 的响应新增 `bytes root` 和 `repeated tether.roster.v1.Signed statements`。新入口验签后把条存进 `roster_statements`、根存进 `meta` 的 `roster_root`（最后写，中途失败可以重跑），之后 `tether-hub` 启动时直接加载这份名册，不做 S8.7 的迁移。
- 新入口启动后没有任何 SSH 配置。节点会因为名册里出现了带 `origin` 的新入口而主动连过来（S9.2）。需要的话，主人可以在新入口上另外添加 SSH 节点。
- **配对只在发起它的入口上有效**：配对和注册请求都放在内存里（`auth.pairings`），批准也必须在同一个入口上完成。这是现状，写进文档即可。

### S9.2 节点连接所有入口

- **配置**：`hub.json` 改为 `entries.json`：

  ```json
  {
    "root": "<base64 SPKI>",
    "bootstrap": {"origin": "https://a.example", "public_key": "<base64 SPKI>", "node_id": "box"}
  }
  ```

  首次启动时从旧的 `hub.json` 迁移：`root` 和 `bootstrap.public_key` 都取 `HubPublicKey`，`bootstrap.origin` 取 `Origin`，`bootstrap.node_id` 取 `NodeID`。迁移后删除 `hub.json`。节点 ID 以名册为准（S7.2）；`bootstrap.node_id` 是 `join` 时入口分配的 ID，只在名册还没列出本节点时用于握手，因为 `StartNodeConnect` 必须带 `node_id`，而名册要等连上之后入口才同步过来。
- **要连的入口**：名册里全部有效的 `ROLE_ENTRY` 成员中 `origin` 非空的那些（`bootstrap` 那个入口在名册里 `origin` 为空时用 `bootstrap.origin`）；节点还没有名册时只连 `bootstrap`。没有 `entries.json` 的节点（SSH、本机节点）同样按名册连接，只要名册列出了它。每个入口一个 `ReverseConnector`，各自维护状态和退避（`server/node/connect.go`）。
- **跳过已经在用 SSH 连着的入口**：某个入口的控制桥正经属主通道连着本节点时（`BridgeHello.entry_key` 等于它的公钥），暂停对它的反向连接器，免得同一个入口出现两条链路。
- **握手**：`ConnectNodeMessage`（`server/internal/nodeauth/nodeauth.go:91-93`）里的 `node_id` 用名册里的 ID，`hub key` 换成目标入口的公钥。入口的 `StartNodeConnect` 和 `HandleNodeConnect` 先查本地 `nodes` 表；查不到时，名册里该 ID 的有效节点（别的入口批准的）也接受，用名册里的公钥出 challenge，签名验过后在 `nodes` 表补一行 `kind=reverse` 的传输配置并注册进注册表，此后和本入口批准的反向节点一样，被名册移除时按 S8.6 移出。
- **停连规则**（取代 S5 的 `REVOKED` 判定）：
  - 签了名的名册显示**本节点被移除**：停止全部连接器。
  - 签了名的名册显示**某个入口被移除**：停止对它的连接器。
  - 任何入口返回的 `NotFound`、403 + `X-Tether-Revoked`：只对那个入口退避到 5 分钟，不再永久停止。节点不主动拉名册，其余入口在连接建立和看到 `RosterChanged` 时会和它同步（S8.6）。

### S9.3 控制桥按入口分槽

- **proto**（`proto/tether/node/v1/system.proto:181-183`）：

  ```proto
  message BridgeHello {
    // Deprecated once the node has a roster: the id comes from the roster.
    string node_id = 1;
    // Identity of the entry opening this bridge.
    bytes entry_key = 2;
    string entry_id = 3;
    // One-time renames of node ids, old to new (S7.4).
    map<string, string> renamed = 4;
  }
  ```

- **节点**（`server/node/bridge.go`）：把唯一的 `active` 换成 `map[entryID]*bridgeLink`。新的 `Serve` 只替换同一个入口的旧链路（顺带关掉旧流），其他入口的链路不受影响。
- **出站调用**（`bridge.Call`，`bridge.go:105-110`）：按“最近一次 hello 的时间”从新到旧依次尝试各条链路。某个入口返回 `Unavailable` 就换下一个；全部失败才返回 `Unavailable`。这属于连接层的重试，符合工程约定。
- `Shutdown` 关闭全部链路（`svc_system.go:57-65`）。
- **入口**（`server/hub/nodes/node.go:385-387`）：hello 带上自己的公钥和入口 ID。
- watch 的跨节点送达（`watch.go:450-500`）不需要记录经过哪个入口：节点 ID 全局一致，任何入口都能转达。

### S9.4 给客户端的入口列表

- `DeviceService` 新增 `rpc ListEntries(ListEntriesRequest) returns (ListEntriesResponse);`，需要登录：

  ```proto
  message Entry {
    string name = 1;        // "entries/{id}"
    string title = 2;
    string origin = 3;
    bytes public_key = 4;   // SPKI DER
  }
  message ListEntriesResponse { repeated Entry entries = 1; }
  ```

- 内容来自名册求值结果，只列出 `origin` 非空的入口。
- 入口的 `RosterChanged` 事件（S8.6）提示客户端刷新这个列表。

---

## S10 会话票据（P1c）

### S10.1 格式

- 载荷是 `tether.roster.v1.Ticket`（S8.2）。
- 字符串形式：`"mt1." + base64url(body) + "." + base64url(sig)`，不带填充，`sig` 是入口私钥对 `"tether-ticket-v1\n" || body` 的签名。
- 它就放在今天 `SignIn.token`（`proto/tether/hub/v1/auth.proto`）的位置上，客户端把它当成不透明字符串，原样放进 `Authorization: Bearer` 或 cookie `tether_session`。所以客户端的发送逻辑不用改。

### S10.2 签发

- 在今天调 `issue` 的地方签发（`server/hub/auth/auth.go:176-185`）：配对取走登录时、设备密钥或 passkey 登录完成时。
- `issuer` 是本入口的公钥，`expire_time = issue_time + 30 天`，`id` 是 16 字节随机数。

### S10.3 验证（每个请求）

1. 前缀是 `mt1.` 就按票据处理，否则按旧 token 处理（S10.7）。
2. 验签，`issuer` 必须是名册中的有效入口。
3. `device` 必须是名册中的有效设备。
4. 当前时间早于 `expire_time`。
5. `id` 不在本入口的注销表里（S10.6）。
6. 任一条不满足就返回 `Unauthenticated`。

### S10.4 续期

- 票据的 `issue_time` 早于 24 小时前时，本入口签一张新票据（`issuer` 是本入口），放在响应头 `X-Tether-Token` 里；请求是带 cookie 来的，就同时 `Set-Cookie`，`Max-Age` 设为 30 天。这样也修掉了“cookie 在登录 30 天后准时过期”的问题。
- 客户端收到 `X-Tether-Token` 就替换保存的票据：安卓在 `net/Hub.kt` 的拦截器里处理，桌面端在 `proxy.rs` 里处理，浏览器靠 cookie 自动完成。
- 流式请求（Watch、终端 WebSocket）在建立时续期。

### S10.5 passkey 进名册

- 批准时把凭据冻结进名册的设备成员（`Member.passkey`）。今天冻结的位置在 `DecidePairing`（`pairing.go:216-221`）。
- 登录时按 user handle（即设备 ID）在名册里找凭据（`pairing.go:438-449` 改为查名册）。
- **删掉登录后的凭据写回**：`pairing.go:456-462` 和 `store.SetCredential`（`store.go:262-267`）。签名计数今天本来就没有检查（go-webauthn 只设置 `CloneWarning`，没有人读）。
- **rpId**：取 origin 的主机名（`pairing.go:476-482`）。同一个域名下的多个入口副本（比如几台机器跑同一个 Cloudflare Tunnel）共用一个 rpId，所以同一个 passkey 在这些副本上都能用。不同域名的入口要各自配对，每个 passkey 算一台独立的设备。这一点写进文档。

### S10.6 注销

- `Logout`（`server/hub/auth/service.go:66-74`）把票据 `id` 记进本入口的注销表 `ticket_logouts(id BLOB PRIMARY KEY, expires INTEGER)`，过期后清理，并清除 cookie。
- 注销只在本入口生效。要让一台设备在所有入口都失效，就移除这台设备。

### S10.7 从 token 迁移

- 旧 token 路径保留一个版本：带旧 token 的请求照今天的逻辑验证（`tokens` 表），通过后在响应里带上 `X-Tether-Token` 新票据。客户端换成票据后，就不再发旧 token。
- 下一个版本删除旧路径、`tokens` 表和 `RenewToken`。

### S10.8 测试

- 票据：验签失败、签发入口不在名册、设备被移除、过期、已注销，分别返回 `Unauthenticated`。
- 端到端：在入口 A 登录，用同一张票据调入口 B 成功；在 A 上移除这台设备，B 在名册同步后切断这台设备的 Watch。
- 续期：发出超过 24 小时的票据，响应里带新票据；cookie 请求带 `Set-Cookie`。
- 迁移：旧 token 请求成功并拿到 `X-Tether-Token`。

---

## S11 客户端的入口列表与切换（P1c、P2）

### S11.1 安卓（P1c）

- **保存的内容**（`android/.../auth/Account.kt:148-152`）：今天的 `hub_url` 和 `hub_key` 改为 `entries`，即 JSON 列表 `[{id, title, origin, key}]`，再加上 `entry_current` 和 `token`（票据）。迁移时把旧的 `hub_url`、`hub_key` 变成列表里唯一的一项。
- **列表的来源**：配对时只有一项，就是配对的那个入口。之后每次连上某个入口，都调 `ListEntries` 刷新整个列表，并在收到 `RosterChanged` 时再刷新。
- **验 Hello**：本进程里第一次连某个入口时，先调 `Hello`，确认返回的公钥等于列表里该入口的 `key`，并检查时间戳与本机时间相差不超过 5 分钟，然后才发送票据。不一致就跳过这个入口。
- **切换**（`state/Store.kt` 的 `sync` 循环）：当前入口连续两次连接失败（网络错误或 `Unavailable`），就按列表顺序换下一个。
- **`Unauthenticated`**：只有列表里所有连得上的入口都拒绝这张票据时，才清掉票据、进入锁定状态（今天是第一次拒绝就清，`Account.kt:106-113`）。原因是某个入口可能还没同步到这台设备的加入条。
- 票据续期见 S10.4。切换入口全程不需要签名，所以不弹指纹。

### S11.2 桌面端（P1c）

- `StoredHub`（`desktop/src-tauri/src/store.rs`）加 `key: Option<String>`、`entries: Vec<EntryRef>` 和 `current`。用户填的 `url` 加上 `key` 就是这一组的第一个入口；`entries` 只放名册列出的其他入口（`id`、`title`、`origin`、`key`），公钥等于 `key` 的那一项算作 `url` 本身，不重复列出；`current` 是代理上次连上的入口在“`url` 加 `entries`”里的序号。`token` 换成票据，同一组入口共用。旧配置没有这几个字段，读进来就是只有 `url` 一项的列表，`key` 在第一次 Hello 时钉住。
- 代理（`proxy.rs`）：从 `current` 开始依次尝试，连不上（连接没有建立）就换下一个，连上的那个记为 `current`。请求体先整个读进内存，才能换入口重发。本进程第一次向某个入口注入票据前先验 Hello（同 S11.1），不一致就跳过它。响应头里的 `X-Tether-Token` 存为新票据，不转给页面；终端 WebSocket 的升级响应同样处理。
- 入口列表的刷新：登录（Web 把新票据交给 Rust 端）后、本进程第一次验过某个入口的 Hello 后（也就是每次启动和每次切到新入口时），以及代理在 Watch 流里看到 `RosterChanged` 时，调 `DeviceService.ListEntries`。Watch 流是 Connect JSON，代理边转发边按信封解析。
- 配对时由 Rust 端验 Hello：Web（`SignIn.tsx` 的配对流程）在发起配对前调 `/_desktop/hubs/pin`，Rust 端让这一组的当前入口签一个新 nonce，把它的公钥钉在这个入口上。验签只在 Rust 端实现一份，钉住的也一定是代理实际连到的那个入口。
- standalone 模式（本机拉起的 sidecar）只有一个入口，不验 Hello，不刷新列表；续期票据照样保存。

### S11.3 Happy Eyeballs（P2）

目的：当前入口的机器关了、或者隧道背后的机器掉线时，客户端不用等连接超时（桌面端是 15 秒）或者连续失败两次，250 毫秒后就开始试下一个入口。

- **赛跑**：输入是按顺序排的入口列表和当前入口。
  1. 立即向当前入口发 Hello，按 S11.1 校验（公钥、签名、时钟）。
  2. 250 毫秒后，或者当前入口提前失败时（取早的那个），向列表里排在它后面的第一个入口发 Hello。
  3. 第一个通过校验的胜出，另一个取消。两个都失败时，这一轮算作当前入口连不上，照旧交给 S11.1、S11.2 的切换规则。
  4. 胜出的入口成为当前入口并保存（安卓的 `entry_current`、桌面端的 `current`），同时记为本进程已验过 Hello，之后不再单独验。
  - 列表只有一项时不赛跑。参加赛跑的只有 Hello，真正的请求从不重复发送，因为它可能不是幂等的。
  - Hello 返回非 200（比如 Cloudflare 隧道在背后机器掉线时给的 502、530 页面）也算这一方失败。
- **安卓**：`Store.sync` 每一轮打开 Watch 之前跑一次赛跑，也就是 App 启动时和每次断线重连时。`Failover` 的规则不变：赛跑选出的入口上 Watch 失败，仍按 `Failover.next` 处理，下一轮从它给出的入口开始赛跑。赛跑函数放在 `net/Hub.kt`，用协程的 `async` 加 `select` 实现。
- **桌面端**：`proxy.rs` 的 `via_group` 在两种情况下先赛跑、再发送：本进程第一次经这一组发送；上一次经当前入口发送时连不上。其余请求直接发给当前入口。赛跑之后发送仍然连不上，照旧按 `failover_order` 依次换。
  - 另外，上游返回 502 或 530、且 `content-type` 不是 `application/json` 时，视为这个入口连不上，不把这张错误页交给 Web。入口自己返回的 502（节点不可达）是带 JSON 的 Connect 错误，不受影响。
  - standalone 模式只有一个入口，不受影响。
- **测试**（只写这些）：
  - 安卓：赛跑函数的单元测试，Hello 用假函数代替，覆盖三种情况：当前入口慢于 250 毫秒时后一个胜出；当前入口立即失败时后一个不等 250 毫秒就开始；两个都失败时报错。
  - 桌面端：同样三种情况的 `#[tokio::test]`。赛跑函数对 Hello 写成泛型，这样能拷进临时 crate 单独跑（开发机没有 GTK，跑不了 `cargo test`）。

### S11.4 Web

- 浏览器只连同源的入口（`web/src/rpc/client.ts:53`）。浏览器的容灾靠“同一域名、多个入口副本”实现，客户端不做切换。

---

## S12 属主应急 CLI（P0）

- **命令**：`tether-node admin [--root DIR] <子命令>`。参数按 Go flag 的惯例写在位置参数前面。只连属主通道 `<root>/run/node.sock`，守护进程没在运行时报错退出，不自动拉起。
- **子命令**：

| 子命令 | 作用 | 调用 |
|---|---|---|
| `sessions` | 列出会话：ID、标题、智能体、状态（运行中、等待输入、空闲） | `SessionService` 的列表接口 |
| `show [--last N] <session>` | 打印最后 N 个条目的文本摘要，默认 20 | `SessionService.GetSessionView` |
| `prompts` | 列出所有等待批准或回答的条目：会话、条目 ID、标题、选项 ID | 由各会话视图汇总 |
| `answer [--option ID] [--text T] <session> <item>` | 回答一个待处理的条目；不给 `--option` 时选默认的允许或提交选项（同 `thread answer`） | `SessionService.AnswerPrompt` |
| `send --text T <session>` | 发一条消息 | `SessionService.SendMessage` |
| `cancel <session>` | 取消当前 turn | `SessionService` 的取消接口 |

- 只输出给人看的文本。关闭守护进程用现有的 `tether-node stop`。
- 实现放在 `server/cmd/tether-node`（或 `server/node/admin_cli.go`），复用 `daemon.go` 的 `dial`（L289）。
- **测试**：起一个带假 claude 的节点，让会话停在等待批准，用 `admin prompts` 看到它，用 `admin answer` 批准，会话继续。

---

## S13 备份与恢复（P0）

### S13.1 命令

- **`tether backup [--data DIR] --out FILE`**：
  - 口令从终端读取两次；非交互环境读取环境变量 `TETHER_BACKUP_PASSPHRASE`。
  - 内容只有两样：`identity.pem`，以及用 `VACUUM INTO` 拷出的 `hub.db` 一致快照（hub 运行中也能备份）。数据目录里其余的 `hub.lock`、`hub.pid`、`admin.sock`、`ssh/` 都是运行时文件，不备份。
  - 格式：tar 包，用 age（`filippo.io/age`，新增依赖）的 scrypt 口令接收者加密。文件头写明格式版本 `tether-backup-v1`。
- **`tether restore [--data DIR] --in FILE [--force]`**：
  - hub 正在运行（`admin.sock` 能连上）时拒绝执行。
  - 数据目录非空时，没有 `--force` 就拒绝。
  - 先校验文件头并开始解密：口令错误会在这一步失败，此时还没碰数据目录。
  - 有 `--force` 时把旧目录改名为 `<DIR>.bak-<时间戳>`，再新建数据目录（0700），用 `os.Root` 把文件解包进去（0600）。`os.Root` 本身就把路径限制在目录内，不需要另外清洗路径。
- **不备份的**：SSH 私钥（`~/.ssh`）、节点的状态（在各节点上）、桌面端和安卓上的数据。

### S13.2 服务单元

- `deploy/launchd/io.github.kheesu.tether.plist`：`KeepAlive`，日志写到 `~/Library/Logs/tether.log`，`--origin` 留作占位符。
- `deploy/systemd/tether.service`：用户级单元，`Restart=on-failure`。
- `deploy/README.md`：安装步骤，以及“用 Tailscale Serve 或 Cloudflare Tunnel 对外提供 HTTPS”的写法。

### S13.3 测试

- 备份后清空数据目录，再恢复：`identity.pem` 字节一致，设备列表一致，旧 token 仍然有效。
- 口令错误时恢复失败，数据目录不动。
- hub 运行中执行 `restore` 被拒绝。

---

## S14 测试清单

每一项都放进 `make test` 能跑到的位置。只能在 Unix 上跑的放进 `*_unix_test.go`。

### P0
- S2.5、S3、S4.4、S5.3、S12、S13.3 里列出的测试。
- 回归：`kill -9` hub 进程后，节点上正在跑的会话继续产生事件；重启 hub 后客户端能看到这些事件（今天就该成立，补一个测试固定下来）。
- 回归：hub 断开期间，等待批准的条目一直等待，不超时、不自动拒绝。

### P1a
- S6.5 列出的测试。

### P1b
- **名册单元测试**（`server/internal/roster`）：
  - 签名：错误签名、错误前缀、篡改 body 都被拒收。
  - 格式：`version != 1`、`kind` 为空时，整个同步失败（`FailedPrecondition`）。
  - 求值：加入、移除、重复加入同一公钥、并发加入与移除（add-wins）。
  - 级联：入口 X 被移除后签的加入条无效；经 `Roster.Remove` 移除时，X 之前批准的成员被补签而保留。
  - 陌生钥匙自签“把我加为入口”的条，不能让它签的移除条生效。
  - 同一段内容由两把钥匙签名，算两条（条 ID 含签名者）。
  - 被移除的入口签的移除条仍然生效（第 4 步只看结构）。
  - 纪元：高纪元出现后，旧纪元的条不再参与求值。
  - ID 冲突：两个公钥不同、ID 相同的节点，按 S7.3 改名，结果与顺序无关。
  - **性质测试**：随机生成 30 条以内的条（加入、移除、纪元，签名者随机取自若干入口和根），对任意排列和任意重复，求值结果完全相同。至少跑 1000 组。
- 迁移测试（S8.7）。
- 同步测试：入口 A 签一条，经节点 N 转达，入口 B 在一次 `RosterChanged` 之后拿到。
- `"local"` 改名测试（S7.4）：改名前带有 `WatchCallback.node_id = "local"` 的条目，改名后指向新 ID；重复收到同一个改名不会再次改写。

### P1c
- S10.8 列出的测试。
- **双入口端到端**（`server/hub/multientry_e2e_test.go`）：起入口 A、B 和三个节点（假 claude、假 codex、假 ACP）：
  1. 节点在 A、B 上同时在线；
  2. 经 A 新建会话、对话；关掉 A；客户端带游标连 B，续上事件流；
  3. 经 B 批准一个等待中的工具调用；
  4. 跨节点委派在 A 关掉后经 B 完成；
  5. 在 B 上移除一台设备，A 恢复后在名册同步时切断这台设备；
  6. 在 B 上移除一个节点，这个节点停止全部连接器。
- 两个构建不同的入口同时连一个节点，节点只被替换一次，升到较高的版本（S4.3）。
- 安卓 `HubContractTest`：配对后拿到入口列表；第一个入口关掉后，同步经第二个入口继续。

---

## S15 盲中继（远期，设计草案）

只在第七节的条件出现时再做。保留这份草案，是因为它在网络拓扑上有价值：让 NAT 后面的入口经一个公网点被节点和原生客户端连上，而这个公网点不持有任何密钥。

- **角色**：`tether-node --relay`，或者入口上的一个端点。它不持有私钥，只存一份名册的副本（名册不含秘密），用来做准入。
- **登记**：NAT 后的一方（入口或节点）对中继保持一条出站 WSS：`GET /relay/listen`。中继发一个挑战，对方用自己的密钥签名证明身份；中继确认这个公钥是名册中的有效成员后，按公钥指纹登记。
- **拨号**：想连它的一方 `GET /relay/dial?to=<指纹>`。中继通过登记连接通知目标；目标再开一条新的 WSS `GET /relay/accept?id=<拨号 ID>`；中继把两条 WSS 首尾拼接，之后只转发字节。
- **里面跑什么**：现有的 `nodeauth` 双向 TLS 1.3（`server/internal/nodeauth/nodeauth.go:309-329`），再加 h2c。被拨号的一方当 TLS 服务端。
- **限制**：浏览器用不了（浏览器不能在 WebSocket 里自己跑 TLS）。中继能看到谁在和谁通信、流量多大，看不到内容。

---

## S16 入口之间同步名册（P2）

P1 里入口只能从连着自己的节点那里学到名册；P1c 让节点在 `StartNodeConnect` 里带上名册条，解决了“新节点连不上另一个入口”。这一节让入口直接互相补齐，不再依赖节点转达。

- **接口**：新服务 `tether.hub.v1.EntryService`（`proto/tether/hub/v1/entry.proto`），不需要设备登录（加进 `hub.go` 的 `public`）：

  ```proto
  rpc SyncRoster(SyncRosterRequest) returns (SyncRosterResponse);

  message SyncRosterRequest {
    bytes entry_key = 1;   // 调用方入口的 SPKI DER
    int64 timestamp = 2;   // unix 毫秒
    // 调用方 identity 私钥对 "tether-entry-sync-v1\n{base64url(sha256(接收方 SPKI))}\n{timestamp}" 的签名
    bytes signature = 3;
    repeated tether.roster.v1.Signed statements = 4;
  }
  message SyncRosterResponse { repeated tether.roster.v1.Signed statements = 1; }
  ```

- **接收方**：
  1. `timestamp` 与本机相差超过 5 分钟、签名不对，返回 `Unauthenticated`。签名绑定了接收方的公钥，截获的请求拿到别的入口上用不了；同一个入口上重放无害（条可以重复合并）。
  2. `entry_key` 必须是本入口名册里有效的 `ROLE_ENTRY` 成员，否则 `PermissionDenied`。
  3. 用现有的 `entryRoster.merge` 收下请求里的条（落库、求值、通知客户端、推给节点），返回本入口持有的全部条。
- **调用方**：对名册里除自己以外、`origin` 非空的每个有效入口调 `SyncRoster`，并合并响应。时机：启动后一次、本入口的条集合变化时、之后每 10 分钟一次。失败记一条警告日志，等下一个时机再试（连接层的重试）。
- **入口被移除**：被移除的入口签的请求在第 2 步就被拒绝。
- **测试**：两个入口、没有任何节点的情况下，在 A 上配对一台设备，B 在一次同步内列出这台设备；不在名册里的入口调用被拒。

## S17 反向节点自动更新（P2）

P0 里反向节点的构建不会自动替换，只显示 `pending_build`。这一节让入口把新构建直接推给节点。

- **接口**：节点的 `SystemService` 新增客户端流式 RPC：

  ```proto
  rpc InstallBuild(stream InstallBuildRequest) returns (InstallBuildResponse);

  message InstallBuildRequest {
    oneof kind {
      InstallBuildStart start = 1;   // 第一条
      bytes chunk = 2;               // 之后每条不超过 1 MiB
    }
  }
  message InstallBuildStart {
    string version = 1;
    string build = 2;    // 程序的构建 ID：sha256 的前 12 个十六进制字符（server/internal/buildid）
    bytes sha256 = 3;
    uint64 size = 4;
  }
  message InstallBuildResponse {}
  ```

- **入口什么时候推**：反向节点在线、按 S4.3 的 `shouldReplace` 判定需要替换、且没有进行中的 turn 时（复用 `server/hub/nodes/node.go` 里本机和 SSH 节点的 `running` 检查和 `endsTurn` 触发）。推送的程序是入口 `bin/dist` 里对应节点 os/arch 的那一个（`hub.go` 的 `expectedNodeBuild` 改为同时返回路径）。等 turn 结束期间显示 `pending_build`；开始推送后节点状态是“更新节点程序 <build>”，和 SSH 节点替换时一样。入口把程序整个读进内存，按 1 MiB 一块发送。
  - 任一方是开发构建（不是 `x.y.z` 正式版）时，只有名册的根入口推送。否则两个带着不同开发构建的入口会轮流把节点换成自己的那份。正式版只升不降，多个入口自然收敛到最高版本。
- **节点怎么装**：
  1. 把数据写进 `<root>/bin/` 下的临时文件，边写边算 `sha256`。大小、`sha256` 和由 `sha256` 得出的构建 ID 都与 `start` 一致时，按算出来的构建 ID 改名到 `<root>/bin/<build>/tether-node`（Windows 加 `.exe`），权限 0755；任何一项不对返回 `InvalidArgument`，临时文件删除。安装路径只用节点自己算出的构建 ID，不用对方声明的。
  2. 返回响应之后，按 `Shutdown` 的流程（关会话、关控制桥、延迟 `shutdownDelay` 后结束 `Serve`）退出 `Serve`，`Serve` 返回一个携带新程序路径的错误值（`node.Restart{Exe}`），由 `cmd/tether-node` 的 `main` 在 `Serve` 的清理（释放锁、关数据库）做完之后切换：
     - Unix：`syscall.Exec(新程序, [新程序, "serve", "--root", root], 当前环境)`。进程号不变，systemd、launchd 等服务管理器察觉不到，不会把它当成服务退出而去重启旧程序。
     - Windows：没有 exec，用新程序拉起分离的守护进程（`startDaemon` 改为接收程序路径），然后退出。
  3. 旧构建目录由新守护进程启动时的 `pruneBuilds` 回收（现有逻辑）。
  4. 服务管理器下次（比如开机）拉起的仍是最初安装的那个程序，入口会再推一次。不为此加启动跳转逻辑。
- **权限**：`InstallBuild` 只给入口用，hub 代理要像 `Shutdown` 一样拒绝客户端调用（S3 的表）。
- **测试**（`server/hub/install_unix_test.go`，进程号不变只在 Unix 上成立）：入口给一个反向节点（子进程运行的 `tether-node serve`）推送另一份构建后，节点在新程序上重新连回来，进程号不变，`NodeInfo.build` 等于推送的构建；校验和不对时节点拒绝安装、继续用旧程序运行。

---

## S18 多入口的界面（P2）

P0 到 P2 改的主要是看不见的部分，这一节让用户看得懂多入口：有哪些入口、现在连的是哪台、切换时发生了什么、怎么再加一个。和 Antigravity 讨论后定稿，原则是够用就好：**不改 proto**，不加“根入口”标记、指纹展示和常驻的备份提醒，安卓不做添加入口向导，切换提示不加冷却。

术语：**Hub** 指整套服务；**入口** 指运行 Hub 的每一台机器；**机器 / 节点** 指跑智能体的机器；**设备** 指登录的手机、桌面端、浏览器。

### S18.1 要修的 bug

1. **拓扑图在没有本机节点的入口上一直转圈**（`web/src/components/machines/machinesLayout.ts` 的 `buildTopology` 找不到 `entryHost` 时返回 `null`，`MachinesMap.tsx` 显示“正在同步节点拓扑…”）。没有 `entryHost` 时以当前入口为根：标题取入口列表里当前 origin 对应项的 `title`，取不到写“入口”，副标题写地址，所有机器挂在它下面，链路标签照旧。这张根卡片不是真实节点：不可选中，不订阅遥测（不调 `useNodeHealthStream`）。
2. **添加节点表单查的是改名前的 `nodes.local`**（`AddNodeForm.tsx`，`hubOnWindows`）：改为找 `entryHost` 的那个节点。
3. **Web 不处理名册变化**（`web/src/state/sync.ts` 的 `applyHubEvent` 没有 `case "roster"`）：入口的 `hello`（含重连）和 `roster` 事件都拉一次 `DeviceService.ListEntries`，存进 store 的 `entries`；`roster` 事件同时让设备设置页刷新设备列表（store 里一个递增的 `rosterRev`）。`resetAppStore` 清空 `entries`。浏览器断线后调不了 `ListEntries`，横幅（S18.4）用的就是这份缓存。
4. **桌面端切到别的入口后，侧栏和拓扑图还显示最初手填的地址**：`desktop/src-tauri/src/store.rs` 的 `PublicHub` 加 `current_origin`、`current_title`（`current` 为 0 时取 `url`、`title`，否则取 `entries[current - 1]`），不改持久化格式；Web 端 `DesktopHub` 类型同步加字段，侧栏和 `MachinesMap` 的链路标签改读它们。
5. **安卓锁屏后重登只试当前入口**（`Account.login`）：按入口列表从当前入口开始依次尝试，第一个成功的成为当前入口；全部失败时抛出最后一个错误。

### S18.2 要改的文案

| 位置 | 改为 |
|---|---|
| 节点“待更新”（Web `NodeUpdate.tsx`、安卓 `ui/NodeUpdate.kt`） | 删掉反向节点“需要手动更新”的分支（入口只在自己会推送时才设 `pending_build`），统一为：`节点有新版本（{pendingBuild}），当前对话结束后自动更新` |
| 「关于」页（`AboutSettings.tsx`） | 徽标只写 `待更新`，整句说明放到描述里 |
| 入口审批卡片（Web `PairingRequests.tsx`、安卓 `Home.kt` 的注册卡片），`role == ENTRY` 时 | 标题 `「{title}」请求作为入口加入`；输入框 `输入新入口的 6 位验证码`；说明 `批准后，这台入口也能签名册（批准或移除设备、节点和入口），请确认是你自己的机器。`；等待按钮 `等待对方验证…`；失败提示 `无法批准入口` / `无法拒绝入口` |
| 添加节点向导（Web `AddNodeForm.tsx`） | 地址标签 `任一入口的对外地址（目标机器可访问的 HTTPS 地址）`；步骤 3 `注册完成后，在目标机器运行 tether-node serve 保持在线，它会自动连上所有入口。`（去掉 `--connect`）；安全提示删掉“Hub 所在本机已通过本机节点接入，无需再 join”这半句 |
| 添加节点提示（安卓 `Home.kt` 的 `AddNodeGuideCard`） | `批准后运行 tether-node serve 保持在线。局域网明文 HTTP 需加 --allow-insecure-http。` |
| 设备说明（Web `DeviceSettings.tsx`） | `这些设备对当前 Hub 的所有入口有效。新设备发起配对后，在已登录的设备上点「批准」，或在入口所在的机器上运行 tether approve 配对码。` |
| 设备说明（安卓 `DevicesScreen`） | `这些设备对当前 Hub 的所有入口有效。` |
| 安卓退出登录下方 | `退出后用指纹或锁屏即可重登。同一 Hub 的多个入口会自动切换；如果要改连另一套独立的 Hub，请先移除本机设备。` |

### S18.3 「入口」区（设置 → 连接 → 设备与登录）

- **位置**：Web 和桌面在 `DeviceSettings.tsx` 里，排在桌面的“已保存 Hub”之后、“已授权设备”之前；桌面处于本机独立模式时不显示。安卓在 `DevicesScreen` 顶部，只读。`settingsIndex.ts` 加一条 `{ id: "entries", title: "入口", section: "devices", keywords: ["入口", "多入口", "容灾", "备用", "entry"] }`。
- **列表**：每个入口一行，标题 `{title}`，当前连着的那个加徽标 `当前连接`，副标题 `{origin}`。当前入口：浏览器是 `location.origin`，桌面是 `current_origin`，安卓是 `Entries.current`。`ListEntries` 为空（入口没配 `--origin`）时显示一行：标题 `当前入口`、徽标 `当前连接`、副标题 `{当前地址} · 未配置对外地址`。
- **说明**（区块标题下一行）：
  - 桌面和安卓：`入口是运行 Hub 的机器。有多个入口时，当前入口连不上会自动换到下一个，会话和登录不受影响。`
  - 浏览器：`入口是运行 Hub 的机器，所有入口共享设备和节点。浏览器只连当前打开的地址，这个入口连不上时可以改开其他入口。`
- **添加入口**（仅 Web 和桌面，区块右上角按钮 `添加入口`，弹窗，布局和复制按钮仿照 `AddNodeForm`）：
  - 标题 `添加入口`，副标题 `在另一台机器（比如 VPS）上再部署一个入口，作为备用。`
  - 输入框 1 `已有入口地址`：预填当前入口在入口列表里登记的 `origin`；没有登记时，当前地址不是 `localhost`/`127.0.0.1` 就预填当前地址，否则留空、占位符 `https://hub.example.com`。可以修改。
  - 输入框 2 `新入口的对外地址（可选）`，占位符 `https://hub2.example.com`。
  - 步骤 1：`先给新机器配好 HTTPS 地址（Tailscale Serve、Cloudflare Tunnel 或 Caddy，见 deploy/README.md），再在新机器上运行：`，命令框 `tether entry join {已有入口地址} --origin {新入口地址}`，空着的地方用 `<已有入口地址>`、`<新入口地址>` 占位。
  - 步骤 2：`新机器会显示 6 位验证码，在已登录的设备上批准，或在已有入口的机器上运行 tether approve <验证码>。`
  - 步骤 3：`批准后在新机器上启动入口：tether --origin {新入口地址} --no-local-node（这台机器也要跑智能体的话，去掉 --no-local-node）。`
  - 底部一行：`手机和桌面端会自动发现新入口，不用重新配对。第一个入口的密钥是名册的最终依据，记得用 tether backup 备份它。`
  - 按钮 `关闭`。

### S18.4 切换反馈与浏览器横幅

- **切换提示**（桌面和安卓）：本进程已经连上过入口 A，之后改连上了另一个入口 B 时提示一次；冷启动第一次连接、重连回同一个入口都不提示。不加冷却。
  - 桌面：在 `sync.ts` 每次收到入口的 `hello` 时调一次 `getDesktopState()`，比较 `current_origin` 和上次连上时的值；变了就 `toast`（info，5 秒，可关闭），标题 `已切换到入口「{title}」`，正文 `原入口暂时连不上或响应较慢，会话不受影响`。同一次刷新顺便更新侧栏。
  - 安卓：`Store` 在 Watch 收到 `hello` 时比较 `hub.entries.current` 和上次连上时的入口，变了就发一个事件；`SignedInApp` 收集它，用 Snackbar（`Short`）显示 `已切换到入口「{title}」`。后台时不发系统通知，也不留到回前台再弹。
- **桌面侧栏**（`SidebarFooter.tsx`）：远程模式且入口不止一个时，显示 `同步 · {current_title}`，悬停 `{hub 标题} · {current_origin}`；状态点悬停 `已连接 · 经 {current_title}`。只有一个入口时保持原样。
- **浏览器横幅**（新组件，挂在 `SidebarInset` 顶部；`isDesktop()` 为真时不挂）：`stream` 进入 `reconnecting` 满 10 秒仍未恢复，且缓存的 `entries` 里有 `origin` 不等于 `location.origin` 的入口时出现。文字 `当前入口暂时连不上，可以改用其他入口：`，后面每个入口一个链接 `{title}（{host}）↗`（新标签页打开，最多 3 个）。恢复 `live` 立即消失；右侧关闭按钮（`aria-label="关闭提示"`）关掉后本次断线期间不再出现。

### S18.5 测试（只写这些）

- vitest：`buildTopology` 在没有 `entryHost` 时返回以入口为根、包含全部机器的树。
- vitest：`pendingUpdate` 对反向节点也返回自动更新的文案。
- vitest（`sync.test.ts`，用现有的 Watch 流 mock）：入口的 `hello` 和 `roster` 事件会拉取并更新 `entries`；桌面切换提示冷启动第一次 `hello` 不弹、重连回同一入口不弹、连上过之后换了入口弹一次。
- 安卓和 Rust 不加新测试，保证编译和现有测试通过。
