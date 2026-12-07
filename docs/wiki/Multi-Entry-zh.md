# 多入口与容灾

> 🌐 [English](Multi-Entry.md) · **简体中文**

本页解释 Tether 的多入口架构：如何用名册把多台 hub 机器组成高可用入口组、节点和客户端如何自动发现并切换入口、票据为何跨入口通用，以及入口故障或私钥泄露时如何处理，适合需要多入口容灾部署的运维人员。

## 为什么需要多入口

单入口模式下，hub 宕机或家里的宽带断线时，各节点上的智能体会话仍在正常运行，但所有客户端都会失去控制通道。多入口把 hub 降级为可随时增减、可丢弃的入口角色：你可以在家里放一台常开机器做入口 A，再在云端 VPS 放一个纯入口 B，所有节点同时连向所有带地址的入口；任一入口下线时，手机和桌面端自动切到另一个入口继续控制全部节点，会话状态与事件游标无损衔接。

![多入口共享名册与自动故障切换](../assets/multi-entry-zh.svg)

```mermaid
flowchart TB
    subgraph Clients["客户端"]
        App["安卓 / 桌面端（自动故障切换）"]
        Browser["浏览器（断线 10s 提示其他入口链接）"]
    end

    subgraph Entries["入口组（共享同一份名册）"]
        E1["入口 A（根入口，https://mac-mini.tailnet.ts.net）"]
        E2["入口 B（VPS 纯入口，https://code2.example.com）"]
    end

    subgraph Nodes["节点（同时连向所有带 origin 的入口）"]
        N1["节点 1（本机 / 反向）"]
        N2["节点 2（SSH / 反向）"]
        N3["节点 3（纯反向节点）"]
    end

    E1 <-->|"EntryService.SyncRoster"| E2
    App -->|"Hello 250ms 赛跑 / 自动切换"| E1
    App -.->|"故障切换，票据通用"| E2
    Browser --> E1

    E1 <-->|"属主通道 / SystemService.SyncRoster"| N1
    E1 <-->|"SSH / SystemService.SyncRoster"| N2
    N3 -->|"反向 WS + mTLS"| E1

    N1 -->|"反向 WS + mTLS"| E2
    N2 -->|"反向 WS + mTLS"| E2
    N3 -->|"反向 WS + mTLS"| E2
```

## 名册（Roster）模型

名册是一组**只增不减的签名声明集合**，用来确定当前有哪些有效设备、有效节点和有效入口。因为只做集合并集与确定性求值，不同入口和节点无论以何种顺序收到声明，最终算出的成员集合完全一致。

契约定义在 `proto/tether/roster/v1/roster.proto`，求值逻辑位于 `server/internal/roster/eval.go`：

- **三类声明（`Statement`）**：每条声明用签发者的 P-256 身份私钥签成 `Signed`（签名载荷为 `"tether-roster-v1\n" || body`，原始字节保存永不重序列化）：
  - `Epoch`：开启新的名册纪元并列出初始成员，**只有根密钥可以签发**。
  - `Add`：加入一名成员（`ROLE_DEVICE`、`ROLE_NODE` 或 `ROLE_ENTRY`），包含角色、ID、显示名、公钥（passkey 设备则是冻结的 WebAuthn 凭据 JSON）和入口的对外 `origin`。
  - `Remove`：按成员所有有效加入标签（`tags`）将其移除。
- **求值规则（`Evaluate(root, set)`）**：
  1. 选出由根密钥签发的**最高纪元** `Epoch` 作为基线，忽略旧纪元的声明。
  2. 只接受属于当前纪元、且签发链源自根或有效入口的 `Add` / `Remove`。
  3. 同一身份（同一角色的同一公钥或同一 passkey 凭据 ID）合并为一名成员；若两个不同成员在同角色下撞 ID，标签较小的保留原 ID，其余自动附加 4 位（冲突时按 4 位递增）指纹后缀，结果完全确定。
- **级联保护**：移除一个入口时，如果某些正常设备或节点只由这个入口批准过，`Roster.Remove` 会自动生成对应的 `Remove` 声明并由当前入口补签 `Add` 声明把那些无辜成员重新接住，避免移除一台旧入口误杀它曾批准的成员。
- **单入口平滑迁移**：旧单入口升级后首次启动时，`server/hub/roster.go` 会自动以本机 `identity.pem` 为根、从旧的 `devices` 和 `nodes` 表生成第 1 纪元名册，之后所有配对、节点注册和吊销都写入名册。

## 根入口与 `tether-hub roster reset`

第一个初始化名册的入口是整个名册的**根入口**，它的 `identity.pem` 公钥作为 `roster_root` 写入所有入口和节点的数据库。平时根入口和普通入口权力相同（都能签 `Add` / `Remove` 和会话票据），但只有持有根密钥的机器能签发新纪元（`Epoch`）。

当某个入口被攻破、私钥泄露，且你担心它已偷偷签入未知设备或入口时，除了在其余入口将其移除外，还可以用根入口开启新纪元彻底清理（`server/cmd/tether-hub/roster.go`、`server/hub/roster.go`）：

```bash
# 1. 先停止根入口上的 hub（hub 运行时 admin.sock 可连通，命令会拒绝执行）
# 2. 在根入口上执行，--drop 可重复多次，格式为 devices/ID、nodes/ID 或 entries/ID
tether-hub roster reset [--data ~/.tether/hub] --drop entries/<被攻破入口ID>

# 3. 重新启动根入口 hub，它会自动把新纪元同步给所有在线节点与其余入口
```

> 根入口机器损坏后，其他入口仍可正常提供日常服务，但你将永远失去开启新纪元的能力。因此务必使用 `tether-hub backup` 定期把根入口的 `identity.pem` 与 `hub.db` 加密备份到其他地方，见 [部署与运维](Deployment-zh.md)。

## 新增入口（`tether-hub entry join`）

在第二台机器（例如一台公网 VPS）上加入已有入口的名册，流程与反向节点注册共用 `NodeEnrollmentService`（`Role = ENROLLMENT_ROLE_ENTRY`），实现位于 `server/cmd/tether-hub/entry.go` 和 `server/hub/entry.go`：

1. **准备对外 HTTPS 地址**：先在这台机器上配好 Tailscale Serve、Cloudflare Tunnel 或 Caddy，确保所有节点和客户端都能访问到它的 HTTPS 地址（例如 `https://code2.example.com`）。
2. **在空数据目录执行加入**：

```bash
tether-hub entry join https://已有入口地址 --origin https://code2.example.com [--data DIR]
```

如果目标 `--data` 目录里已经有名册，命令会拒绝执行；该机器曾跑过独立 hub 时请指定新的 `--data` 目录，或在确认废弃旧状态后清空。命令会验证已有入口的 `Hello` 签名，打印 6 位验证码。
3. **批准加入**：在已有入口的 Web/安卓审批卡片输入 6 位码，或在已有入口本机运行 `tether-hub approve <6 位码>`。**批准一个入口即信任它签名册和签发会话票据**，只批准你完全信任的机器。
4. **启动新入口**：批准完成后，新入口会校验收到的名册中确实包含自己，将 `roster_root` 与全部名册声明写入 `hub.db`。随后按常规方式启动（如 VPS 不跑本机智能体则加 `--no-local-node`）：

```bash
tether-hub --origin https://code2.example.com --no-local-node [--data DIR]
```

注意两个 `--origin` 的分工：`entry join --origin` 把地址登记进名册，让节点和客户端知道去哪里连这台入口；启动参数 `tether-hub --origin` 决定浏览器可以用哪些源地址登录和使用 WebSocket。两者通常填写相同的 HTTPS 地址。

## 名册同步机制

名册在入口之间、入口与节点之间通过两条互补的通道双向补齐，保证即便部分链路隔离，只要网络连通最终都会收敛到同一份声明集合：

1. **入口 ↔ 入口直连同步（`EntryService.SyncRoster`）**：定义在 `proto/tether/hub/v1/entry.proto`，实现于 `server/hub/entry_sync.go`。
   - 该接口免设备登录，请求体上限 `4 MiB`。调用方携带自身公钥、毫秒时间戳、用自身私钥对 `"tether-entry-sync-v1\n" || b64(sha256(receiver_spki)) || "\n" || ts` 的 P-256 签名及本机持有的全部声明。
   - 接收方校验时间戳偏差（±5 分钟内）、验证签名并确认调用方公钥属于当前名册中的有效 `ROLE_ENTRY` 成员，随后合并声明并返回本机持有的全部声明。
   - 触发时机：hub 启动时立即同步一次；每次本地名册声明集合增长时立即推送给名册中所有其他带 `origin` 的有效入口；此后每 **10 分钟**定时同步一次。由于集合合并是幂等的，不会产生同步风暴或死循环。
2. **入口 ↔ 节点双向同步（`SystemService.SyncRoster`）**：实现于 `server/hub/roster.go` 与 `server/node/roster.go`。
   - 节点每次上线或入口名册发生变动时，入口向在线节点调用 `SystemService.SyncRoster` 交换双方持有的声明。
   - 节点收到新声明后会发出 `RosterChanged` 事件，通知连着这台节点的其他入口前来同步；因此即使两个入口彼此网络不通，只要共同连着任意一台节点，名册也能经节点合流。
   - 节点的名册根（`roster_root`）一经确定便不可变更：属主通道（本机/SSH）首次同步可直接设定根，反向连接首次同步则只能设定与 `entries.json` 钉住的 `root` 一致的根，之后收到不同根一律返回 `PermissionDenied`。

## 反向节点与 `entries.json`

节点连向多入口的配置保存在 `<root>/entries.json`（`0600`，见 `server/node/join.go`），里面记录两件事：
- `root`：名册的根公钥（SPKI DER）。
- `bootstrap`：最初执行 `tether-node join` 时经过的引导入口（`origin`、`public_key`、`node_id`），在节点尚未同步到完整名册前使用。

旧版本遗留的 `<root>/hub.json` 会在 `tether-node serve` 或 `join` 启动时自动转换为 `entries.json`（原 hub 公钥同时作为 `root` 和 `bootstrap.public_key`）并删除旧文件。

守护进程启动后，`connectors`（`server/node/connect.go`）会自动按名册维护出站连接：
- **多路并发接入**：为名册中每一个 `origin` 非空的有效入口各起一个反向连接器；本机节点和 SSH 节点在同步到名册后，也会主动向名册里的**其他**入口发起反向连接，因此无需在新入口上重新配置 SSH。
- **避免双连**：当某个入口正通过属主通道（本机或 SSH）打开控制桥连着本节点时，节点会自动暂停对该入口的反向连接器，等属主通道断开后再恢复。
- **移除与退避**：一旦同步到的名册把本节点移除，守护进程立即停止全部反向连接器（同时继续服务本机 `run/node.sock`）；如果某个入口在握手时报告不认识本节点（`StartNodeConnect` 返回 `NotFound`，或 `/nodes-connect` 返回带 `X-Tether-Revoked: 1` 的 `403`），节点不会永久停连，而是仅对该入口退避 **5 分钟**后重试，兼容新加入节点尚未同步到该入口的场景。
- **跨节点委派容灾**：节点按 `entry_id` 为每个入口各维护一条 `OpenControlBridge` 控制桥（`server/node/bridge.go`），发起跨节点委派时按最近收到 hello 的顺序依次尝试，遇到某入口返回 `Unavailable` 自动换下一条。

## 会话票据为何各入口通用

登录或配对得到的会话凭证不是存在单个入口数据库里的随机 session ID，而是一张由签发入口用自身 `identity.pem` 签名的自包含 `tether.roster.v1.Ticket`（字符串形式 `tt1.<body>.<sig>`，30 天有效，见 `server/internal/roster/ticket.go`）。

任意入口收到携带 `tt1.` 票据的请求时，完全基于本地名册即可离线校验四项条件：
1. 票据签名与票据内 `issuer` 公钥匹配；
2. `issuer` 是当前名册里的有效 `ROLE_ENTRY` 成员；
3. `device` 是当前名册里的有效 `ROLE_DEVICE` 成员；
4. 票据未过期，且其随机 `id` 不在本入口的注销表 `ticket_logouts` 中。

只要签发入口和设备都在名册里，在入口 A 登录拿到的票据可以直接发给入口 B，无需跨入口共享会话表，也无需重新认证。票据超过 24 小时后的自动换发与吊销细节见 [安全模型](Security-zh.md)。

## 客户端如何在入口间切换

所有客户端都会通过 `DeviceService.ListEntries` 拉取名册里带 `origin` 的有效入口列表，并在登录、首次验证新入口以及事件流收到 `RosterChanged` 时刷新；在「设置 → 设备与登录」的「入口」区域可查看全部入口与当前连接的入口。

- **桌面端与安卓端（无感自动切换）**：
  - **250ms 赛跑 `Hello`**：在多入口组尚未连上任何入口时（冷启动或重新连接），客户端立即向当前入口发 `Hello`，若 250ms 内未成功（或更快失败）则并发向下一个入口发 `Hello`（Happy Eyeballs，`desktop-go/internal/proxy/upstream.go`、`android/app/src/main/kotlin/io/github/kheesu/tether/net/Hub.kt`），先返回且通过公钥钉扎校验者胜出。
  - **运行期故障切换**：安卓端在当前入口连续 2 次不可达、或收到票据拒绝 / `Hello` 公钥不匹配时按列表顺序切换下一个入口（`android/app/src/main/kotlin/io/github/kheesu/tether/state/Failover.kt`）；桌面端本地代理在每次转发请求或建立连接时自动在入口组内顺次切换。每次进程首次向新入口发送票据前必先验证该入口的 `Hello` 公钥与时间戳（±5 分钟）。
  - **状态与游标保留**：切换入口时，本地状态和各节点的 `{boot, seq}` 事件游标保持不动，直接在新入口续传事件流，全程不需要重新签名或弹指纹；运行期发生切换时提示一次“已切换到入口「…」”。只有所有连得上的入口都拒绝票据时才退回登录页（避免个别入口尚未同步到新配对设备导致误退出）。
- **浏览器（手动打开其他入口）**：
  - 由于 WebAuthn passkey 与浏览器安全上下文严格绑定域名，页面无法把请求跨域发到另一个入口。
  - 当当前入口断线并处于重连状态超过 **10 秒**时，页面顶部横幅（`web/src/components/EntryFallbackBanner.tsx`）会列出缓存中最多 3 个其他入口的链接供一键打开；首次在另一个入口的域名上使用浏览器时，按新设备配对一次 passkey 即可。
