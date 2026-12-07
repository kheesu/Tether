# 部署 Tether（tether-hub）入口服务

> 推荐使用一行安装脚本（`curl -fsSL https://github.com/kheesu/Tether/releases/latest/download/setup.sh | sh`，Windows 反向节点用 `setup.ps1`）或内置的 `tether-hub service install` / `tether-node service install` 自动注册常驻服务。如果你希望手动编排或自定义单元配置，本目录下的 `launchd` 和 `systemd` 模板依然可以直接使用。

本目录提供 macOS（`launchd`）和 Linux（`systemd` 用户级单元）的常驻服务模板。`tether-hub` 默认只监听 `127.0.0.1:47900`，外网 HTTPS 访问交给 Tailscale Serve、Cloudflare Tunnel 或 Caddy。

一套 Tether 可以有好几个入口（比如家里的 Mac mini 加一台 VPS）。它们共用一份名册（谁是设备、谁是节点、谁是入口），任何一个入口都能登录、都能看到所有节点；家里那台关机了，手机和桌面端自动换到 VPS 上继续用。第一次部署照下面的 macOS 或 Linux 一节做；加第二个入口见“[再加一个入口（VPS）](#再加一个入口vps)”。

## macOS（launchd）

1. 将 `tether-hub`（以及同目录的 `tether-node` 和 `dist/`，如果本机要跑节点或管 SSH 节点）放到 `/usr/local/bin/`（或自定义路径）。
2. 复制并修改模板：

```bash
mkdir -p ~/Library/LaunchAgents ~/Library/Logs
cp deploy/launchd/io.github.kheesu.tether-hub.plist ~/Library/LaunchAgents/
```

编辑 `~/Library/LaunchAgents/io.github.kheesu.tether-hub.plist`：
- 把 `https://YOUR_DOMAIN_HERE` 改成你的对外 HTTPS 地址（可重复多个 `--origin`）；
- 把 `/Users/YOUR_USER/Library/Logs/tether-hub.log` 里的 `YOUR_USER` 改成你的 macOS 用户名（launchd 不会展开 `~`）；
- 如果这台机器只做入口不跑本机节点，在 `ProgramArguments` 里追加 `<string>--no-local-node</string>`。

3. 加载并启动：

```bash
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/io.github.kheesu.tether-hub.plist
tail -f ~/Library/Logs/tether-hub.log
```

停止或更新配置后重载：

```bash
launchctl bootout gui/$(id -u)/io.github.kheesu.tether-hub
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/io.github.kheesu.tether-hub.plist
```

## Linux（systemd 用户级单元）

1. 将 `tether-hub`（以及需要的 `tether-node` 和 `dist/`）安装到 `~/.local/bin/`。
2. 复制并修改单元文件：

```bash
mkdir -p ~/.config/systemd/user
cp deploy/systemd/tether-hub.service ~/.config/systemd/user/
```

编辑 `~/.config/systemd/user/tether-hub.service`，把 `https://YOUR_DOMAIN_HERE` 改成你的对外 HTTPS 地址；若在 VPS 上只作入口不跑本机节点，在 `ExecStart` 末尾加上 `--no-local-node`。

3. 启用常驻并启动：

```bash
systemctl --user daemon-reload
systemctl --user enable --now tether-hub.service
# 允许退出登录后服务继续运行
sudo loginctl enable-linger "$USER"
journalctl --user -u tether-hub.service -f
```

## 对外提供 HTTPS

### 方式一：Tailscale Serve（推荐，仅限 tailnet 内访问）

```bash
tailscale serve --bg http://127.0.0.1:47900
```

查看分配到的 HTTPS 地址（如 `https://mac-mini.tailnet-xxxx.ts.net`），将其填进 `--origin`。

### 方式二：Cloudflare Tunnel（公网可达）

在 Cloudflare Zero Trust 控制台创建 Tunnel（或本地配置 `~/.cloudflared/config.yml`），将你的域名指向 `http://127.0.0.1:47900`：

```yaml
tunnel: <TUNNEL_ID>
credentials-file: /path/to/<TUNNEL_ID>.json
ingress:
  - hostname: code.example.com
    service: http://127.0.0.1:47900
  - service: http_status:404
```

运行 `cloudflared tunnel run`，并在 `tether-hub` 的启动参数里配置 `--origin https://code.example.com`。

### 方式三：Caddy（VPS 有公网 IP 和域名）

域名的 A/AAAA 记录指向 VPS，Caddy 自动申请证书。`/etc/caddy/Caddyfile`：

```caddyfile
code2.example.com {
	reverse_proxy 127.0.0.1:47900 {
		# 事件流和终端是长连接，收到就转发，不攒缓冲
		flush_interval -1
	}
}
```

`sudo systemctl reload caddy`，然后在 `tether-hub` 的启动参数里加 `--origin https://code2.example.com`。终端和节点的反向连接走 WebSocket，Caddy 默认就支持，不用另外配置。

三种方式可以混用：家里的入口走 Tailscale Serve，VPS 走 Caddy，都没问题。唯一的要求是**每个节点都要能访问到每个入口的对外地址**，因为节点是主动连向入口的（只走 tailnet 的地址，节点就也得在 tailnet 里）。

## 再加一个入口（VPS）

下面以一台 Linux VPS 为例，假设已有入口是 `https://mac-mini.tailnet-xxxx.ts.net`，VPS 的对外地址准备用 `https://code2.example.com`。

1. **装程序**：把 `tether-hub` 放到 VPS 的 `~/.local/bin/`。VPS 只当入口、不跑智能体的话，不需要 `tether-node`；如果要让这个入口给反向节点推送更新（见下文“节点怎么更新”），把 `dist/` 也放在 `tether-hub` 旁边。
2. **先把对外地址配好**（上面三种方式任选），这样 `entry join` 时登记的地址马上就能用。
3. **加入**：在 VPS 上运行

   ```bash
   tether-hub entry join https://mac-mini.tailnet-xxxx.ts.net --origin https://code2.example.com
   ```

   它会打印一个 6 位码。在已有入口上批准：Web 的配对请求里点批准，或者在那台机器上运行 `tether-hub approve <6 位码>`。批准一个入口就等于让它能签名册（能批准设备、加节点），只批准你自己的机器。

   `entry join` 只能在新的数据目录里跑（默认 `~/.tether/hub`）。这台机器以前跑过 `tether-hub` 的话，用 `--data` 指定一个新目录，之后启动时也带上同样的 `--data`。
4. **常驻运行**：照上面“Linux（systemd 用户级单元）”一节装 `tether-hub.service`，`ExecStart` 写成

   ```
   ExecStart=%h/.local/bin/tether-hub --origin https://code2.example.com --no-local-node
   ```

   `--origin` 是给浏览器用的（允许哪些地址来登录），`entry join --origin` 是登记进名册给节点和客户端用的，两边写同一个地址。`--no-local-node` 表示这台机器不跑本机节点。
5. **检查**：
   - 节点会自己连上来：所有节点从名册里看到新入口后，主动向它的地址发起连接，几十秒内就在 VPS 入口的节点列表里显示在线。VPS 不需要任何 SSH 配置，也不需要能访问节点。
   - 手机和桌面端在下次连上任意入口时自动拿到新入口的地址，之后当前入口连不上就自动换过去，不需要重新配对。
   - 浏览器只认自己打开的那个地址（passkey 绑定域名），想在浏览器里用 VPS 入口，就在 `https://code2.example.com` 上当作新设备配对一次。

### 根入口和备份

第一个入口是名册的“根”：它的身份密钥 `identity.pem` 是整个名册的最终仲裁者，只有它能开新纪元、把某个入口或设备彻底踢掉（`tether-hub roster reset --drop entries/<ID>`，要先停掉这个入口的 hub）。根入口坏了，其他入口照常工作，但就再也没法做这件事了。所以**一定要备份根入口**（见下一节），备份文件放在根入口以外的地方。

### 节点怎么更新

- 本机节点和 SSH 节点：入口发现节点跑的不是自己 `dist/` 里的那个版本，就在节点空闲时替换，和以前一样。
- 反向节点（`tether-node join` 加入的机器）：入口在节点空闲时经反向连接把新程序推过去，节点校验后原地换成新程序，进程号不变。多个入口的版本不同时，只会往高版本升；开发构建只由根入口推送。
- 反向节点用服务管理器常驻时，`tether-node serve` 启动时会检查 `<root>/bin/<build>/` 下是否有更新的已安装构建，有就自动切过去（Unix 用 `syscall.Exec`，Windows 拉起新构建），不会回退到最初安装的旧程序。可以用 `tether-node service install` 自动注册，或手动使用 `deploy/systemd/tether-node.service` 模板：

  ```bash
  cp deploy/systemd/tether-node.service ~/.config/systemd/user/
  systemctl --user daemon-reload
  systemctl --user enable --now tether-node.service
  sudo loginctl enable-linger "$USER"
  ```

## 加密备份与恢复

入口的身份密钥（`identity.pem`）和数据库（`hub.db`）保存在 `~/.tether/hub`。可随时在线备份（使用 SQLite `VACUUM INTO` 快照 + `age` 口令加密）：

```bash
# 交互输入两次口令；非交互环境可设置环境变量 TETHER_BACKUP_PASSPHRASE
tether-hub backup --out ~/tether-hub.age

# 恢复前先停止正在运行的 hub；目标目录非空时加 --force（旧目录会移到 <DIR>.bak-<时间戳>）
tether-hub restore --in ~/tether-hub.age [--force]
```

不备份 `~/.ssh` 私钥、各节点自己的会话状态，以及桌面端/安卓客户端本地数据。
