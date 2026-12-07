# Tether 多入口与容灾：计划书

> 状态：第三版（2026-12-02，基于 `cb8a839` / v0.5.14），按“够用就好”的原则收敛。P0 到 P1c 已于 2026-12-03 在分支 `feat/decentralization` 上落地，落地情况和实现中对规范的修正见 [tech-route.md](tech-route.md) §14 和规范本身；P2（Happy Eyeballs、入口之间同步名册、反向节点自动更新、VPS 入口部署指南）也已于同日落地。字段、协议和算法的细节见配套的 [decentralization-spec.md](decentralization-spec.md)，下文的 S1–S17 指那里的章节。委员会第二版的完整设计保留在本分支的第一个提交 `89d12d1` 里，需要时可以查阅。文中 `文件:行号` 均指 `cb8a839`。

## 一、要解决什么

**现在的问题**：hub 是唯一的入口。它挂了，或者整台机器坏了，正在跑的智能体并不受影响，因为会话、时间线、智能体进程和终端都在节点上（`server/node/node.go:39-52`）。但主人进不了门：看不到进度，批准不了卡住的工具调用，也移除不了丢失的设备。

**目标**：
1. **多入口**：可以同时跑几个入口（比如家里的 Mac mini 和一台 VPS），任何一个挂了，手机和电脑自动换到另一个。
2. **节点连所有入口**：每个节点都向所有入口保持连接，事件可以在不同入口之间续传。
3. **设备只配对一次**：一台设备配对一次，就能登录任何一个入口。
4. **安全不倒退**：不比今天差，修掉调研中发现的几个真实漏洞，威胁模型照实写进文档。

**不追求**：防御已经攻破某台机器的定向攻击者。那台机器上的智能体本来就拥有主人的全部权限，再复杂的密钥体系也救不了那台机器（见第六节）。

## 二、取舍

### 1. 保留：网络拓扑与容灾本身

| 内容 | 为什么保留 | 阶段 |
|---|---|---|
| 多入口：入口是可丢弃的角色，不选主、不做 Raft | 这就是目标本身 | P1c |
| 节点同时连多个入口，控制桥按入口分槽 | 现在一个守护进程被两个 hub 连上时，控制桥和节点 ID 会被后连上的那个抢走 | P1c |
| 按节点续传事件（`boot` 加 `seq` 游标） | 换入口后，只有按节点记的游标才续得上 | P1a |
| 节点 ID 全局一致，由名册分配 | 现在节点 ID 由各个 hub 各自分配，`"local"` 在不同 hub 上指不同的机器 | P1b |
| 构建按版本号替换，只升不降 | 两个构建不同的入口会轮流把节点守护进程关掉重启 | P0 |
| 入口可以不带本机节点（`--no-local-node`） | VPS 上的入口不一定要跑智能体 | P0 |
| 属主应急 CLI、加密备份 | 所有入口都挂了时的最后一道门；入口的身份密钥要能恢复 | P0 |
| 客户端缓存入口列表并自动切换 | 容灾要在手机上真正生效 | P1c、P2 |
| 盲中继（只转发、不持密钥） | 拓扑上有价值：让 NAT 后的入口经公网点被节点和原生客户端连上。但目前用 VPS 入口、Tailscale 或 Cloudflare Tunnel 就能解决，所以只保留设计 | 远期（S15） |

### 2. 简化：多入口必需的信任机制

| 第二版 | 第三版 | 理由 |
|---|---|---|
| 恢复钥、纪元快照、人事层加关门层两层求值、`effect_class`、Config 按 `seq` 定胜负 | 一份**名册**：只增的“加入”和“移除”声明，按集合求并合并（S8） | 多入口只需要各入口对“谁是设备、谁是节点、谁是入口”看法一致。集合合并天然与顺序无关，规则一页纸写得完 |
| 管理钥、登录钥、会话钥、口令除名钥、桌面磁盘钥五种人手密钥 | 设备照旧只有一把登录用的密钥，**名册只由入口签** | 设备不签名册，安卓、桌面、Web 的签名代码都不用动 |
| 创世钥离机、初始化仪式 | 名册的根就是第一个入口现有的 `identity.pem`，升级时自动生成名册，用户无感 | 根钥的恢复靠 P0 的加密备份 |
| 30 天会话委托、安卓三钥拆分 | 入口签发的**会话票据**，所有入口通用（S10） | 安卓每次签名都要弹指纹，还必须有前台界面，后台换入口时无法重新登录，所以票据要跨入口通用 |
| 安卓和桌面端各自实现一份求值器 | 只有 Go（入口和节点）验证名册；客户端从已钉住的入口拿入口列表 | 只有一份实现，不存在三端不一致 |
| 节点 ID 等于公钥指纹 | 节点 ID 是名册里的可读名，现有 ID 原样保留 | 指纹 ID 带冒号，会弄坏命令解析，智能体和人也难以输入 |

### 3. 推迟到远期

盲中继、原生客户端端到端加密、离线恢复钥和换根、冻结层、安卓多钥、跨节点委派白名单、独立 UID 降权、macOS Secure Enclave、注销票据在入口间同步、反向节点自动更新。重新考虑的条件见第七节。

### 4. 砍掉

- **`X-Tether-PoP` 票据**：不绑定请求体，挡不住恶意入口。
- **SNI 透传、内置 ACME、CAA `accounturi`、PROXY protocol、Hello 绑定 TLS 指纹**：HTTPS 交给 Tailscale Serve/Funnel、Cloudflare Tunnel 或 Caddy。
- **8 组信任核性质测试**：随两层求值一起去掉，改为名册合并的测试（S14）。
- **`effect_class` 和未知载荷类型的分级停机**：名册只有一个格式版本号，不认识就提示升级。
- **口令除名钥、`can_freeze`、`Unfreeze`、`Reinstate`、`Withdraw`。**
- **登录和配对消息绑定入口公钥**：被攻破的入口本来就能自己签发票据，绑定了也挡不住什么。

## 三、整体设计（大白话版）

```
          手机 / 桌面端 / 浏览器
            │  先连上次那个入口，连不上换下一个
            ▼
  ┌────────────────┐            ┌────────────────┐
  │  入口 A（家里）  │            │  入口 B（VPS）  │   ← 都是 tether，可随时增减
  └────────────────┘            └────────────────┘
       ▲      ▲                      ▲      ▲
       │      └──────┐   ┌───────────┘      │
       │             │   │                  │      ← 每个节点向每个入口各连一条，
  ┌────┴─────┐   ┌───┴───┴───┐   ┌──────────┴┐        名册条子顺着这些连接互相补齐
  │ 节点 mac  │   │ 节点 vps-89 │   │ 节点 vps-us │
  └──────────┘   └───────────┘   └───────────┘
```

- **名册像一本签了名的花名册。** 它记着哪些设备、节点和入口是自己人。入口每批准一台设备或一个节点，就签一张“加入”条；移除谁，就签一张“移除”条。条子只增不减，谁手里缺条子就向别人补齐。不管条子以什么顺序到达，算出来的花名册都一样。
- **节点帮忙传条子。** 入口 A 新签的条子推给它连着的节点；节点通过事件流告诉入口 B “名册变了”，入口 B 再来取。入口之间不需要直接通信。
- **会话票据像通用的门禁卡。** 设备在任何一个入口登录一次，就拿到一张由入口签名的票据；其他入口都认这张票据，因为签发它的入口在名册里。设备被移除后，所有入口都不再认它的票据，并立即切断它的连接。
- **事件续传按节点记账。** 客户端记住“每个节点看到第几条”，换入口时把这本账带过去，由每个节点自己判断能不能续上；续不上的，只重新加载那一个节点。
- **入口坏了不丢东西。** 入口只是门。名册在每个节点和入口上都有副本，会话在节点上；根钥（第一个入口的 `identity.pem`）靠加密备份保存。

## 四、分期与任务

每一期都能单独发布，出了问题能二分定位。每项任务的“验收”都要落成自动化测试；需要实机验证的另外注明。

### P0：修补与基建（单入口下就能做，不改持久化格式）

| # | 任务 | 主要改动 | 验收 |
|---|---|---|---|
| 0.1 | 智能体 socket 迁到独立目录 `orch/`，只开放 `/internal/orch/*`；CLI 副本也放进这个目录；ACP 的 `unsafeSubcommands` 加上 `tether-node` 的守护进程子命令（S2） | `server/node/daemon.go:41-42,91-165`、`server/node/node.go:107,160`、`server/node/driver/acp/acp.go:156-187`、`permissions.go:124-131`、`permissions_test.go:404-411` | 沙箱挂载的目录里只有 `orch/`；经 `orch` socket 调 node.v1 RPC 返回 404；经反向连接调 `/internal/orch/*` 返回 404；委派端到端测试照常通过 |
| 0.2 | hub 代理拒绝客户端调用只给 hub 用的节点 RPC：`SystemService/Shutdown`、`SystemService/OpenControlBridge`（S3） | `server/hub/nodes/registry.go:196-214` | 已登录设备经 `/nodes/{id}/` 调这两个 RPC 得到 403；hub 自己的替换流程和控制桥不受影响 |
| 0.3 | 节点拒绝从反向连接来的 `Shutdown`，只认 unix socket（S2.4） | `server/node/daemon.go:139`、`server/node/svc_system.go:57-61` | 反向连接上调 `Shutdown` 返回 `PermissionDenied`；经 `attach` 的照常 |
| 0.4 | 反向连接的停连规则：签名无效不再算吊销；守护进程只要有 `hub.json` 就启动连接器（S5） | `server/hub/enrollment.go:560`、`server/node/connect.go:107-111`、`server/node/daemon.go:58-90,308` | 签名错误后节点退避重试，而不是永久停止；`attach` 重启守护进程后反向连接仍在 |
| 0.5 | 跨节点调用遇到不认识的目标节点时返回可重试的 `Unavailable`（S5.3） | `server/hub/orch.go`（经 `Registry.Client` 的路径）、`server/node/session/watch.go:528` | 目标节点暂时不在注册表时，watch 通知在 6 小时窗口内重试，不当场判死 |
| 0.6 | 构建注入版本号，只升不降（S4） | `Makefile:16,32-38`、`.github/workflows/desktop.yml:84-100`、`server/hub/nodes/node.go:233-251`、`dial.go:16-21`、`remote.go:136-168`、`windows.go:35-64` | 节点版本高于 hub 带的版本时不替换；版本相同不替换；两边都是开发构建时按哈希替换 |
| 0.7 | `--no-local-node` 开关 | `server/cmd/tether/main.go`、`server/hub/hub.go:145` | 带这个开关启动的 hub，节点列表里没有本机节点，其余功能正常 |
| 0.8 | 属主应急 CLI `tether-node admin`（S12） | 新增 `server/cmd/tether-node` 子命令 | 不经 hub，直接对 `node.sock` 列出会话、查看最近的条目、回答待批准的调用、取消 turn |
| 0.9 | `tether backup` / `restore`，加 launchd 和 systemd 单元（S13） | 新增 `server/cmd/tether` 子命令、`deploy/` 目录 | 备份、清空数据目录、恢复以后，已配对的设备和节点照常连上 |
| 0.10 | 文档：tech-route 新增“容灾与网状”一节，改正 §8 里“每次连接先验 Hello”的说法，写入威胁模型；同步 `CLAUDE.md` 里的 socket 路径 | `docs/tech-route.md`、`CLAUDE.md` | 评审通过 |

### P1a：事件按节点续传

| # | 任务 | 主要改动 | 验收 |
|---|---|---|---|
| 1a.1 | 节点事件流带 `boot`（每次进程启动随机生成），续传要求 `boot` 一致（S6.2） | `proto/tether/node/v1/event.proto`、`server/internal/eventlog/log.go:42-108`、`server/node/svc_event.go:16-44` | 节点重启后，旧游标得到 `resumed=false` |
| 1a.2 | hub 的 Watch 改成“入口自己的状态游标加每个节点的游标”，节点事件不再进 hub 的回放缓冲（S6.3） | `proto/tether/hub/v1/event.proto`、`server/hub/hub.go:232-237,428-467`、`server/hub/nodes/node.go:253-284` | hub 重启后，客户端带旧游标重连，节点事件续上，只有 hub 状态重新加载 |
| 1a.3 | 节点回放窗口从 10 分钟改为 1 小时，字节上限仍是 16MiB | `server/node/node.go:32-33` | 单元测试 |
| 1a.4 | Web 和安卓按新游标同步；心跳不再推进游标；安卓补上 `loadMissing`（S6.4） | `web/src/state/sync.ts`、`android/.../state/Store.kt` | vitest 和 `HubContractTest` 覆盖续传 |

### P1b：节点密钥与名册（仍是单入口，但数据换到名册上）

| # | 任务 | 主要改动 | 验收 |
|---|---|---|---|
| 1b.1 | 所有节点都有节点密钥，`NodeInfo` 带公钥（S7.1） | `server/node/daemon.go`、`server/node/join.go:115`、`proto/tether/node/v1/system.proto:35-56` | SSH 和本机节点首次启动时生成 `node_key.pem` |
| 1b.2 | 名册库 `server/internal/roster`：编码、签名、验证、合并、求值（S8） | 新增包与 `proto/tether/roster/v1/roster.proto` | S14 列出的名册测试全部通过，包括乱序合并的性质测试 |
| 1b.3 | hub 升级时用现有的 `devices`、`nodes` 表自动生成第 1 纪元名册，之后配对、注册、移除都写名册（S8.7） | `server/hub/auth`、`server/hub/enrollment.go`、`server/hub/store` | 升级前后设备列表、节点列表一致；移除设备立即断流 |
| 1b.4 | 节点保存名册，`SystemService.SyncRoster` 双向补齐，名册变化时节点发事件（S8.6） | `server/node`、`proto/tether/node/v1/system.proto` | 入口改了名册，节点在一次同步内拿到 |
| 1b.5 | 节点 ID 从名册来；`"local"` 一次性改名为主机名，节点端持久化字段同步改写（S7.2–S7.4） | `server/hub/hub.go:46,145,370,398-426`、`server/node/session`、`web/src/components/machines/machinesLayout.ts` | 升级后历史时间线里的链接、进行中的讨论和 watch 都指向改名后的 ID |

### P1c：多入口

| # | 任务 | 主要改动 | 验收 |
|---|---|---|---|
| 1c.1 | 第二个入口加入：`tether entry join <url>`，由现有入口批准并签“加入”条（S9.1） | `server/cmd/tether`、`server/hub` | 新入口拿到名册和根公钥，出现在入口列表里 |
| 1c.2 | 节点按名册向所有带地址的入口发起反向连接，每个入口一个连接器、各自退避（S9.2） | `server/node/join.go:30-73`、`connect.go`、`daemon.go:73-147` | 两个入口同时显示同一个节点在线 |
| 1c.3 | 控制桥按入口分槽，`BridgeHello` 带入口身份，出站调用依次尝试各入口（S9.3） | `server/node/bridge.go`、`proto/tether/node/v1/system.proto:181-183`、`server/hub/nodes/node.go:385-387` | 一个入口断开后，跨节点委派经另一个入口完成 |
| 1c.4 | 会话票据取代 token；旧 token 在有效期内照常可用，并在续期时换发票据（S10） | `server/hub/auth` | 在入口 A 登录拿到的票据能在入口 B 使用；设备被移除后两边都拒绝 |
| 1c.5 | Web passkey 进名册，删掉登录后的凭据写回（S10.5） | `server/hub/auth/pairing.go:456-462` | 同一域名下的两个入口副本都能用同一个 passkey 登录 |
| 1c.6 | 安卓：保存入口列表和票据，连不上时依次换入口，首次连某个入口先验 Hello（S11.1） | `android/.../auth/Account.kt`、`state/Store.kt`、`notify/ConnectionService.kt` | 模拟器上关掉入口 A，30 秒内经入口 B 恢复同步，不弹指纹 |
| 1c.7 | 桌面端：同一组入口共用票据、自动切换、验 Hello（S11.2） | `desktop/src-tauri/src/store.rs:59-80,193-210`、`proxy.rs:643-756`、`web/src/lib/desktopAuth.ts` | CI 上 `cargo test` 通过；Mac mini 实测切换 |
| 1c.8 | 端到端测试：两个入口、三个节点，关掉一个入口后对话、批准、委派都照常（S14） | `server/hub/*_e2e_test.go` | 通过 |

### P2：拓扑增强

| # | 内容 | 主要改动 | 验收 |
|---|---|---|---|
| 2.1 | Happy Eyeballs：(重新)连接时当前入口和下一个入口错开 250 毫秒赛跑 Hello，先通过校验的成为当前入口；桌面端把隧道的 502、530 错误页当成连不上（S11.3） | `android/.../net/Hub.kt`、`state/Store.kt`、`desktop/src-tauri/src/proxy.rs` | 赛跑函数的单元测试；关掉当前入口后不等超时就切走 |
| 2.2 | 入口之间直接补齐名册：新的公开服务 `EntryService.SyncRoster`，请求由调用方入口的身份密钥签名并绑定接收方公钥；启动、名册变化和每 10 分钟同步一次（S16） | `proto/tether/hub/v1/entry.proto`、`server/hub/roster.go` | 没有节点时，A 上配对的设备在 B 上列得出来 |
| 2.3 | 反向节点自动更新：入口在节点空闲时经反向连接推送 `bin/dist` 里的新构建，节点校验后原地 `exec` 成新程序（S17）。入口本来就受信任（威胁模型第 2 条），反向连接已经双向认证，所以不另设构建签名 | `proto/tether/node/v1/system.proto`、`server/hub/nodes/node.go`、`server/node/svc_system.go`、`cmd/tether-node` | 节点换成推送的构建后重新连回，进程号不变；校验和不对时拒绝 |
| 2.4 | VPS 入口部署指南：`tether entry join`、`--no-local-node`、Tailscale Serve/Funnel、Cloudflare Tunnel、Caddy 三种对外方式，以及 systemd 单元 | `deploy/README.md` | 按文档能在一台新 VPS 上起一个入口 |
| 2.5 | 多入口的界面：设置里的「入口」区和添加入口向导、切换提示、浏览器断线横幅，修掉无本机节点时拓扑图转圈等问题，文案改成多入口的说法（S18） | `web/src/components/settings/DeviceSettings.tsx`、`web/src/state/sync.ts`、`web/src/components/machines/`、`desktop/src-tauri/src/store.rs`、`android/.../ui/Screens.kt`、`Home.kt` | 截图核对；三组 vitest 通过 |

## 五、发布与迁移

- **P0** 不改任何持久化格式，可以直接发布。`orch` socket 路径变了，但它只通过环境变量交给新启动的智能体；升级时守护进程会被替换，旧会话的智能体进程随之重启。
- **P1a** 改了 Watch 的请求和 hello。旧客户端发的 `since` 被忽略，按“续不上”处理，重新加载一次就好。Web 随 hub 一起更新；旧版安卓可以继续用，只是每次重连都全量重载。
- **P1b** 升级时自动生成名册。这一步是单向的：降级回旧版本后，名册之后发生的配对和移除不会反映到旧表里。发布说明里要写清楚。
- **P1c** 旧 token 在 30 天内照常可用，并在续期时换成票据；下一个版本再删掉 token 路径和 `tokens` 表。

## 六、威胁模型（写进开源文档）

1. **入口对浏览器完全可信。** 恶意入口能让浏览器做已登录用户能做的任何事，所以入口只部署在自己信任的机器上。
2. **入口之间互相信任。** 任何一个入口都能签名册、签票据。一个入口被攻破，就相当于整个系统被攻破，这和今天 hub 被攻破的后果一样。补救办法是在其余入口上把它移除；如果它在被移除之前已经加进了别的入口或设备，就要用根钥开新纪元（S8.5）。
3. **智能体等同于本机属主。** 守护进程和智能体都以普通用户运行，智能体本来就要读写用户的仓库和 `~/.claude`，同一台机器上的智能体也能读到入口的身份密钥。P0 把有沙箱的智能体能碰到的 socket 收窄到 `orch/`，防的是被提示注入的智能体关掉守护进程或改设置。没有沙箱的智能体照样能直接连 `run/node.sock`，这一点挡不住。
4. **SSH 连接可被复用。** `sshx` 开了 `ControlMaster=auto` 和 `ControlPersist=10m`（`server/hub/sshx/sshx.go:51-57`），同用户的进程能复用这条连接。
5. **每台已登录设备都是管理员。** 它能批准配对、移除任何设备、注册节点、改价格，这和今天一样。
6. **票据是持有者凭证。** 被偷的票据在过期前（30 天）都能用，补救办法是移除那台设备。注销只在签发它的入口生效，跨入口同步注销放到远期。
7. **名册是最终一致的。** 被隔离的入口会晚一些看到移除，看到之后立即断开相关连接。
8. **连通性有边界。** 入口必须能被节点和客户端连到（公网、Tailscale 或 Cloudflare Tunnel）。几方都在 NAT 后、又没有这些手段时，连不通。

## 七、远期：什么时候再考虑

| 内容 | 重新考虑的条件 |
|---|---|
| 盲中继（S15） | 出现“不想在公网机器上放入口，又没有 Tailscale 或 Cloudflare”的真实用户 |
| 原生客户端端到端加密 | 入口要部署到不可信的机器上 |
| 离线恢复钥、换根 | 有用户因为丢了第一个入口的密钥、又没有备份而吃亏 |
| 冻结层、多把人手密钥 | 设备共享或多人协作成为需求 |
| 跨节点委派白名单 | 节点归属不同的人，或者要接入不受信的机器 |
| 独立 UID 降权、沙箱强化 | 智能体沙箱成为主要的安全卖点 |
| 注销票据跨入口同步 | 票据被盗成为现实问题 |

## 八、调研中发现的现有问题

前五个放进 P0，其余的另开 issue。

1. **已登录设备能经 hub 代理调用节点的 `Shutdown` 和 `OpenControlBridge`**（`server/hub/nodes/registry.go:205` 只拦了 `internal/`）。后者会覆盖节点唯一的控制桥，截走这个节点发出的编排调用，还会改掉节点记住的自身 ID。→ P0 0.2。
2. **签名无效被当成吊销**（`server/hub/enrollment.go:560`），节点从此永久停连。→ P0 0.4。
3. **`attach` 重启守护进程时只传 `serve --root`**（`server/node/daemon.go:308`），反向连接悄悄消失。→ P0 0.4。
4. **构建只比哈希**（`server/hub/nodes/node.go:241`），降级也会触发替换；dist 和桌面端构建的节点都报告版本 `0.1.0-dev`。→ P0 0.6。
5. **`/internal/orch/*` 也挂在反向连接上**（`server/node/node.go:160`，与主处理器共用一个 mux），ACP 沙箱还被挂进整个 `run/` 目录。→ P0 0.1。
6. **浏览器 cookie 的 `Max-Age` 只在签发时设置**（`server/hub/auth/auth.go:379-393`）。服务端在滑动续期，cookie 却在登录 30 天后准时过期。P1c 的票据续期顺带修掉。
7. **流开始之后才过期的 token 不会切断这条流**，因为 token 只在请求开始时检查。
8. **安卓配对时信任第一次看到的 hub 公钥，而且不检查 Hello 的时间戳**（`Account.kt:61,135-146`）。
9. **本机的 `thread.send`、`thread.answer`、`thread.cancel`、`thread.read` 能操作任何会话**，不限于自己的子会话（`server/node/orch_http.go:285-360`）。
10. **ACP 的自动批准没有覆盖 `discuss`**（`server/node/driver/acp/permissions.go:135-139`）。
11. **`auth.proto:170` 提到一个不存在的 “admin token”。**
