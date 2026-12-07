# 节点内部机制

> 🌐 [English](Node-Internals.md) · **简体中文**

本页深入剖析节点守护进程 `tether-node` 的内部结构：双 socket 隔离、全部子命令、会话 actor 模型、终端与 SQLite 状态库、构建替换流程，以及 SSH / WSL / Windows 原生节点的引导与进程管理机制。适合需要调试或修改节点端代码的开发者。

## 守护进程与目录布局

节点守护进程（`server/cmd/tether-node/`、`server/node/`）是运行在每台受管机器上的单实例后台程序，状态默认存放在 `~/.tether/node`（可通过 `--root` 覆盖），通过排他文件锁 `run/node.lock` 保证同一状态目录只有一个守护进程存活。

```mermaid
flowchart LR
    subgraph External["外部调用方"]
        Attach["tether-node attach (本机 / SSH / WSL)"]
        Admin["tether-node admin / stop"]
        Agent["沙箱内智能体 CLI / MCP"]
        Entry["远端入口 hub (/nodes-connect)"]
    end

    subgraph Daemon["tether-node serve 守护进程"]
        OwnerSock["属主通道 run/node.sock (0600, owner 上下文)"]
        OrchSock["智能体通道 orch/s.sock (0600)"]
        RevConn["反向连接器 connectors (出站 WS + 内层 mTLS)"]
        MainH["n.Handler()：13 个节点 RPC + /raw /media /attachments"]
        OrchH["n.OrchHandler()：仅 POST /internal/orch/{method}"]
        Subsys["会话 actors · 终端 · 文件/审阅/Git · 端口/浏览器 · 遥测/额度"]
        DB["SQLite state.db (WAL)"]
    end

    Attach -->|"h2c"| OwnerSock
    Admin -->|"h2c"| OwnerSock
    OwnerSock --> MainH
    RevConn -->|"h2c (非 owner)"| MainH
    Entry <==>|"反向隧道"| RevConn
    Agent -->|"h2c"| OrchSock
    OrchSock --> OrchH
    MainH --> Subsys
    OrchH --> Subsys
    Subsys --> DB
```

`node.Layout`（`server/node/daemon.go`）管理的状态目录结构如下：

| 路径（相对于 `--root`） | 用途 |
|---|---|
| `run/node.sock` | 属主通道 Unix socket（权限 `0600`） |
| `run/node.lock` | 排他文件锁（内含当前守护进程 PID），新进程启动时最多等待 10 秒让旧进程释放 |
| `run/tmux.sock` | 节点专用 tmux 服务器 socket（Unix 且宿主机有 tmux 时使用） |
| `orch/s.sock` | 智能体编排通道 Unix socket（权限 `0600`） |
| `orch/tether-node` | 启动时原子复制的自身二进制副本（`0700`，Windows 为 `.exe`），供沙箱仅挂载 `orch/` 目录 |
| `state.db` | SQLite 状态库（工作区、会话、时间线、任务、名册、审阅基线、用量等） |
| `node.log` | `StartDaemon` 拉起后台守护进程时的标准输出与错误日志 |
| `node_key.pem` | 节点长期 ECDSA P-256 身份私钥（`0600`，所有类型的节点均持有） |
| `entries.json` | 反向节点记录的名册根公钥与引导入口信息（启动时自动从旧版 `hub.json` 迁移） |
| `bin/<build>/` | `SystemService.InstallBuild` 落地新构建二进制的不可变目录（SSH 节点位于 `<remote-dir>/bin/<build>/`） |
| `attachments/` | 消息与浏览器批注上传的附件存储目录 |
| `review/blobs/` | 审阅基线的内容寻址文件快照目录 |
| `browser/profile/` | 托管无头 Chromium 的持久化用户配置目录 |
| `scripts.json` | 节点级共享脚本清单，对本节点所有工作区生效 |

守护进程启动时还会合并登录环境的 `PATH`（Unix 读取交互式登录 shell 的 `$PATH`，Windows 读取注册表系统与用户 `Path`），并将托管技能 `tether-delegation` 写入 `~/.claude/skills` 与 `~/.agents/skills`。

## 两个 Unix Socket 与权限隔离

节点严格隔离“节点属主/入口管理面”与“智能体子进程编排面”，两者监听不同的 Unix socket 且挂载完全不同的 HTTP Handler（`server/node/daemon.go`、`server/node/node.go`）：

- **属主通道 `run/node.sock`（0600）**：
  - 挂载 `n.Handler()`，开放全部 13 个 `tether.node.v1` Connect 服务以及 `/raw`、`/media`、`/attachments` 非 RPC 端点。
  - 经该通道进入的请求上下文会打上 `ownerKey` 标记（`withOwner`）。`SystemService.Shutdown` **只认属主通道**，反向连接或编排通道调用会直接返回 `PermissionDenied`。
  - `OpenControlBridge` 在属主通道收到某入口的 `BridgeHello` 时，会自动暂停对该入口的反向连接器，避免同一入口建立双连接。
- **智能体通道 `orch/s.sock`（0600）**：
  - 挂载 `n.OrchHandler()`，**仅开放** `POST /internal/orch/{method}`，不暴露任何 `tether.node.v1` 管理或文件接口。
  - 节点向智能体子进程注入 `TETHER_CLI`（指向 `orch/tether-node`）与 `TETHER_SOCKET`（指向 `orch/s.sock`）。沙箱化的智能体只需挂载 `orch/` 目录即可完成委派与讨论室编排，无法触及 `run/node.sock` 强关守护进程或篡改节点配置。

## 子命令一览

`tether-node` 是多用途单一二进制，所有子命令在 `server/cmd/tether-node/main.go` 中分发：

| 子命令 | 参数与作用 |
|---|---|
| `serve` | `[--root DIR]` 前台运行守护进程，监听双 socket 并按 `entries.json` 与名册维护出站反向连接器。`--connect` 已废弃保留为无效果参数以兼容旧服务单元。若 `Serve` 返回 `node.Restart{Exe}`，则执行原地/分离切换 |
| `join` | `[--root DIR] [--title NAME] [--allow-insecure-http] <hub-url>` 交互式向入口注册本机为反向节点：生成/读取 `node_key.pem`，校验并钉扎入口公钥，打印 6 位验证码等待审批，获批后原子写入 `entries.json` |
| `attach` | `[--root DIR]` 将 stdin/stdout 双向桥接到 `run/node.sock`；若守护进程未运行，先调用 `StartDaemon` 在后台脱离拉起并在 15 秒内轮询连接。hub 连本机节点与 SSH/WSL/Windows 节点都通过此子命令 |
| `stop` | `[--root DIR]` 若守护进程正持有锁，通过 `run/node.sock` 调用 `SystemService.Shutdown`，并阻塞等待锁释放（守护进程停止全部智能体后退出） |
| `admin` | `[--root DIR] <sessions\|show\|prompts\|answer\|send\|cancel>` 不经 hub、直连 `run/node.sock` 的属主应急 CLI（从不自动拉起守护进程），纯文本输出：列会话、看最近 N 条（默认 20）记录、列待批准/提问项、回答提示、发消息、取消当前轮次（`server/node/admin_cli.go`） |
| `nodes` / `delegate` / `thread` / `discuss` | 面向会话内智能体的编排 CLI，通过 `TETHER_SOCKET` 与 HMAC 会话令牌访问 `orch/s.sock`（`discuss modes` 可离线校验与 `--dry-run`）。详见 [多智能体编排](Orchestration-zh.md) 与 [讨论室](Discussion-Rooms-zh.md) |
| `mcp` | 在 stdio 上运行内置 MCP server，将编排能力以工具形式暴露给支持 MCP 的智能体 |

## 会话 Actor 与资源回收

每个会话对应一个独立的 actor goroutine（`server/node/session/session.go`），该会话的所有可变状态、时间线与驱动连接均归 `run()` goroutine 独占，彻底消除并发锁竞争。

- **命令投递（`do` 与 `look`）**：
  - 外部调用通过 `cmds` channel 向 actor 投递闭包。
  - `do(ctx, fn)` 用于读写时间线的操作：执行前先冲刷未发出的流式 delta，并调用 `wake()` 从 SQLite 载入时间线（若处于休眠态），同时重置两个空闲计时器。
  - `look(ctx, fn)`（`light: true`）用于仅读会话元数据或轻量状态的操作（如列出会话、置顶、归档、改名、watch 对账），**不会唤醒休眠中的时间线**，避免后台扫描把大量历史对话读入内存。
- **双级空闲回收**：
  - **时间线休眠（5 分钟，`timelineIdle`）**：当会话没有活跃的智能体进程时，闲置 5 分钟触发 `sleep()`，先落盘未保存的流式条目，再释放内存中的 `items` 和 `index`；节点启动时所有非运行会话默认处于休眠态。
  - **智能体进程回收（30 分钟，`agentIdle`）**：当智能体进程存活，但会话不在轮次中（`State != RUNNING`）且没有运行中的后台任务时，若连续 30 分钟既无智能体事件也无外部请求，actor 自动 `closeConn()` 关闭子进程并令时间线休眠。下次用户发消息时，按持久化的 `native_handle` 自动重新拉起并续接上下文，防止子会话长期占用内存与文件监视句柄。
- **异常重启恢复（`recover`）**：守护进程启动加载已有会话时，在启动 `run()` 之前对上次进程意外退出时仍处于 `RUNNING` 或 `Attention` 的会话执行结算：取消残留待回答 `Prompt`、把未收口工具项标为 `CANCELED`、补写 `INTERRUPTED` 轮次结束项与提示通知，并将状态复位为空闲。

## 终端：PTY、tmux 与 Windows ConPTY

节点通过 `server/node/terminal/` 管理交互式 shell、项目脚本和智能体原生 CLI 终端，每个终端在内存中保留最近 256 KiB 输出作为新接入客户端的快照，多客户端可同时附着（终端尺寸以最后一次 resize 为准），消费落后的客户端在积压超过 512 块时会被主动断开并由客户端重连重建快照。

- **Unix PTY 与 tmux 持久化（`pty_unix.go`、`terminal.go`）**：
  - 使用 `creack/pty` 启动伪终端并自动补齐 `TERM=xterm-256color`、`COLORTERM=truecolor` 与 UTF-8 `LANG`。
  - 若宿主机装有 `tmux`，`EnablePersistence` 会启用隔离的节点专用 socket `run/tmux.sock`（固定加 `-u -f /dev/null` 忽略用户自定义配置，并幂等探测 `tmux-256color`/`screen-256color`）。终端会话实际运行在后台 tmux 中，元数据写入 SQLite `terminals` 表；守护进程升级或重启后，新进程遍历表项，对仍存活的 tmux 会话调用 `reattachTmux` 并用 `capture-pane -p -e -S -500` 恢复首屏缓冲。无 tmux 时终端随守护进程结束。
- **Windows ConPTY（`pty_windows.go`、`shells_windows.go`）**：
  - 通过 Windows `CreatePseudoConsole` 与 `PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE` 启动伪控制台；子进程以挂起状态创建并绑定至独立 `sysproc.Job` 后恢复，保证子进程树不逃逸。
  - `ListShells` 自动探测 PowerShell 7（`pwsh`）、Windows PowerShell、`cmd.exe`、Git Bash（注入 `CHERE_INVOKING=1` 保留工作目录）以及注册表 `Lxss` 中的非 Docker Desktop WSL 分发。
  - 由于 ConPTY 输出管道在进程退出后不会自动返回 EOF，节点在等待到主进程退出后立即调用 `ClosePseudoConsole` 结束读取循环；执行挂断时先关闭伪控制台，若进程未退出则在 3 秒宽限期（`killGrace`）后强制终止整个作业对象。Windows 不支持 tmux，终端不跨守护进程重启保留。

## SQLite 状态库

节点状态持久化在 `<root>/state.db`（`server/node/store/store.go`），采用纯 Go 实现的 `modernc.org/sqlite`（零 CGO 依赖），单连接池（`SetMaxOpenConns(1)`）配合 `WAL` 日志模式、`synchronous=NORMAL`、`busy_timeout=5000` 与 `foreign_keys=on`。

- **Protobuf 行存储与迁移**：大部分表的主体列 `data` 直接存储序列化后的 Protobuf 字节，字段演进不牵动表结构；表结构变更通过 `migrations` 切片与 `PRAGMA user_version` 在启动时事务化递增迁移（若磁盘版本高于当前程序版本则拒绝启动）。
- **核心表清单**：`workspaces`、`sessions`（含 `handle`、`pending_context`、`fork_from`）、`items`（按 `session_id, ord` 建索引）、`agent_catalogs`（按 CLI 版本缓存探测结果）、`tasks`、`settings`、`watches`、`usage_records`、`terminals`、`attachments`（附件与会话归属，fork 共享）、`meta`、`roster_statements`（节点持有的签名名册条）、`review_baselines` 与 `review_overrides`。
- **落盘语义**：时间线每条 item 独立提交，因此采用 `WAL + synchronous=NORMAL`；节点进程崩溃不会丢已提交数据或损坏数据库，仅在宿主机突然断电时会丢失最后几条尚未 checkpoint 的提交。

## 构建标识与无感替换

节点的“构建（build）”定义为其可执行文件 SHA-256 哈希的前 12 位十六进制字符串（`server/internal/buildid`），同时编译期通过 `-ldflags` 注入 `internal/version.Version`。远端节点与反向节点的程序按不可变目录存放于 `bin/<build>/tether-node`（Windows 带 `.exe`）。

### 替换判定与延迟机制（`server/hub/nodes/node.go`）

1. **判定规则 `shouldReplace(offer, running)`**：
   - 当 hub 期望构建与节点运行构建哈希一致时无需替换。
   - **双方均为发布版本**（`MAJOR.MINOR.PATCH`）：实行**只升不降**，仅当 `offer.version > running.version` 时触发替换，版本相同或更低既不降级也不标记 `pending_build`（避免多入口不同版本来回覆盖）。
   - **任一方为开发构建**：只要构建哈希不同即触发替换；对反向节点而言，开发构建**仅由名册的根入口推送**。
2. **轮次保护**：判定需要替换后，hub 先调用 `SessionService.ListSessions` 检查是否有 `SESSION_STATE_RUNNING` 的会话。若存在进行中的轮次，则沿用旧守护进程，在节点状态里记下 `pending_build`（客户端提示待更新），并在 hub 常驻的节点事件流中监听会话状态变化或删除事件（`endsTurn`），待最后一个运行中轮次结束时立刻触发替换。

### 两类替换路径与旧构建回收

- **本机与 SSH / WSL / Windows 节点**：hub 在节点状态切为「更新节点程序」后，打开一条临时 `EventService.Watch`，随后通过属主通道调用 `SystemService.Shutdown` 让旧守护进程停掉所有智能体并退出（延迟 200 ms 让响应先送达）；待 Watch 流因进程退出断开后，hub 立即用新构建执行 `attach` 拉起新守护进程。
- **反向节点**：空闲时入口通过 `SystemService.InstallBuild` 客户端流按 1 MiB 分块推送 `dist/` 中对应平台的二进制（`server/node/svc_system.go`）。节点将其写入 `<root>/bin/` 下的临时文件并实时计算大小与 SHA-256，三项（大小、SHA-256、构建 ID）全部校验一致后原子重命名至 `<root>/bin/<build>/tether-node`（`0755`），随后将新路径存入 `n.restart` 并走与 `Shutdown` 相同的优雅停机流程。`Serve` 释放锁与数据库后返回 `node.Restart{Exe}`，由 `main` 执行平台切换：
  - **Unix（`restart_unix.go`）**：调用 `syscall.Exec(exe, ...)` 原地替换当前进程映像，PID 保持不变，对 systemd/launchd 完全透明。
  - **Windows（`restart_windows.go`）**：调用 `node.StartDaemon(exe, layout)` 拉起新的分离守护进程后退出旧进程。
- **旧构建回收（`server/node/builds.go`）**：新守护进程启动拿到锁后调用 `pruneBuilds(exe)`。若自身位于以自己 12 位构建哈希命名的 `bin/<build>/` 目录中，则扫描同级所有 12 位十六进制构建目录，按修改时间仅保留**当前构建与最近一个旧构建**（便于回滚或等待旧进程收尾），其余全部删除。

## SSH 引导、WSL 与 Windows 原生节点

![Hub 主动连出与反向节点连接模式](../assets/node-modes-zh.svg)

`RemoteDialer`（`server/hub/nodes/remote.go`）统一负责普通 SSH 主机、本机 WSL、远端 Windows 上的 WSL 以及远端 Windows 原生节点的探测、安装与接入。

### 通用 SSH 引导流程

为兼容 Windows OpenSSH 默认 shell 与各类 POSIX 环境，引导的**每一步都只执行单个可执行文件加纯参数，不拼装 shell 脚本**：

1. **探测（30 秒超时）**：执行 `uname -sm` 识别 `os`/`arch` 并匹配 `dist/tether-node_<os>_<arch>`；若目标为 WSL 分发且 `--remote-dir` 为相对路径，额外执行 `printenv HOME` 拼出绝对路径（防止外层 Windows shell 把 `~` 误展开成 Windows 家目录）。
2. **检查安装**：执行 `test -x <remote-dir>/bin/<build>/tether-node`（退出码 `1` 表示缺失）。
3. **流式上传与校验（5 分钟超时）**：不依赖 SFTP，依次执行 `mkdir -p`、`dd of=<bin>.partial bs=65536`（纯数字块大小以兼容 macOS BSD `dd`）、`chmod 700`、`sha256sum`（macOS 为 `shasum -a 256`）核对完整摘要，最后原子 `mv` 到位。
4. **接入与保活**：执行 `<remote-dir>/bin/<build>/tether-node attach --root <remote-dir>/node`，hub 将子进程的 stdin/stdout 包装为 `net.Conn` 在其上跑 h2c，开启 10 秒空闲 ping 与 5 秒超时；断线时调用 `sshx.CloseMaster` 关闭失效的 OpenSSH ControlMaster 复用连接，再按 1 秒至 30 秒指数退避重连（稳定在线 60 秒后重置退避）。

### WSL 节点适配

- **命令包装**：hub 在 Windows 本机时直接调用 `wsl.exe -d <distro> --exec <argv>`（注入 `WSL_UTF8=1` 确保报错为 UTF-8）；经 SSH 连接远端 Windows 的 WSL 时调用 `ssh <host> wsl.exe -d <distro> --exec <argv>`。因为命令行会先经过 Windows OpenSSH 默认 shell 再到 `wsl.exe`，不存在通用引号规则，所有词项严格限制为 `[A-Za-z0-9._/=-]+`。
- **PATH 修正**：节点检测到运行在 WSL 中时，合并完登录 shell 的 `PATH` 后会将 `/mnt/<盘符>` 目录挪到末尾，防止 Windows 侧同名 npm shim 抢占 Linux 侧安装的智能体 CLI。

### Windows 原生节点与 `internal/sysproc`

当普通 SSH 探测 `uname -sm` 失败（非 SSH 退出码 255 断连）或 WSL 安装失败时，hub 仅在失败路径上通过 `powershell -NoProfile -NonInteractive -EncodedCommand <UTF-16LE base64>` 执行一次轻量探测（`server/hub/nodes/winprobe.go`），以 UTF-8 输出 CPU 架构、`HKLM\SOFTWARE\OpenSSH` 的 `DefaultShell` 以及注册表 `HKCU\...\Lxss` 下的非 Docker Desktop WSL 分发列表。

若用户未填写 WSL 分发名，则走 Windows 原生节点路径（`server/hub/nodes/windows.go`）：

- **Shell 校验与安装**：要求 OpenSSH 的 `DefaultShell` 为 `cmd.exe`、`powershell.exe` 或 `pwsh.exe`（保证二进制 stdio 透传）。使用 PowerShell `Test-Path` 检查二进制是否存在；缺失时因 Windows 无 `dd`，改走 `sftp -b -` 批处理建目录、`put` 至 `.partial` 并 `rename` 到位（支持相对家目录或 `/C:/...` 绝对路径）。
- **命令行格式**：启动命令固定使用反斜杠且相对路径带 `.\` 前缀（如 `.\.tether\bin\<build>\tether-node.exe attach --root .\.tether\node`），避免 `cmd.exe` 将 `/` 误认作开关或 PowerShell 将 `.tether` 解析为小数。连接成功后在内存中记住该主机为 Windows，重连直达本路径，拨号失败时清除记忆重新探测。
- **脱离 OpenSSH 作业对象与进程树托管（`server/internal/sysproc/sysproc_windows.go`）**：
  - Win32-OpenSSH 会为每个 SSH 会话分配带 `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | JOB_OBJECT_LIMIT_BREAKAWAY_OK` 的作业对象，SSH 断开即杀尽子进程。`attach` 拉起守护进程时调用 `sysproc.SetDetached`，查询当前作业限制标志，在作业会随关闭杀进程且允许脱离时加上 `CREATE_BREAKAWAY_FROM_JOB`，配合 `CREATE_NO_WINDOW` 创建无窗口控制台（避免弹出黑框，同时让其派生的控制台子进程共享该隐藏控制台）；若所在作业会杀进程却禁止脱离则明确报错。
  - 所有受管子进程（智能体、托管浏览器、hub 拉起的 `ssh`/`attach`）均通过 `sysproc.Start` 以 `CREATE_SUSPENDED` 创建，先加入新建的独立作业对象（`KILL_ON_JOB_CLOSE | BREAKAWAY_OK`）再恢复线程，确保退出或终止时整个进程树被彻底清理。
  - `CheckBatchArgs` 在启动 `.cmd`/`.bat` 批处理（如 npm 安装的 CLI）前拦截 `%`、换行以及引号外的 `& | < > ^`，防止 `cmd.exe` 二次解析导致参数篡改（BatBadBut）并提示改用原生 `.exe`。
