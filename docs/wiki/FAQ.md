# FAQ & Troubleshooting

> 🌐 **English** · [简体中文](FAQ-zh.md)

Common questions and fixes grouped by scenario.

---

## 1. Getting Started & Privacy

### Is Tether free? Do I need to provide API keys?

**Tether is free and does not ask for API keys.**

- Tether is self-hosted open-source software licensed under AGPL-3.0, with no subscription fees, proxy service, or paid credits.
- It runs the official agent CLIs already installed on your hosts (`claude`, `codex`, `agy`, `opencode`, `copilot`). Whichever account, subscription, or API key each CLI uses in your terminal is what Tether uses; model usage is billed solely by the respective AI providers under your own accounts.

### Does Tether upload my code or conversations to third parties?

**Tether has no cloud backend and collects no telemetry.**

- **Where data is stored**: Your source code stays on each Node's local disk. Session history, attachments, review baselines, and local usage records are stored in each Node's SQLite database (`~/.tether/node/state.db`). Paired devices and the Roster live on your own Hub (`~/.tether/hub/hub.db`).
- **Model provider traffic**: Only the agent CLI you choose sends code context and prompts to its model vendor (for example `claude` to Anthropic, `codex` to OpenAI)—identical to running those CLIs directly in a terminal.
- **Remote access path**: With Tailscale Serve, Hub traffic stays inside your private tailnet. With Cloudflare Tunnel, HTTPS traffic transits Cloudflare's edge (use Tailscale Serve or your own VPS + Caddy if you want zero third-party edge hops).

### Why don't my installed agents (Claude, Codex, etc.) appear in New Session?

Each Node searches `PATH` for `claude`, `codex`, `agy`, `opencode`, and `copilot`. At startup, the Node reads `PATH` once from your interactive login shell (on Windows, it reads system and user `Path` from the registry; on WSL, it prefers Linux paths over `/mnt/c/...`). If an agent is still missing, check these four steps:

1. **CLI installed after the Node started**: Open **Settings → Agents**, pick the machine, and click **Probe again**. This re-reads your login shell / registry `PATH` and rescans without restarting the Node.
2. **Non-standard `PATH` location or slow shell startup**: On macOS and Linux, reading `PATH` from your login shell has a 5-second timeout. If `nvm`, `fnm`, `~/.local/bin`, or Homebrew is initialized outside `$SHELL`'s login scripts—or if shell startup exceeds 5 seconds—discovery misses those binaries.
3. **Set the absolute path explicitly (most reliable)**: Run `which claude` (or `where.exe claude` on Windows), open **Settings → Agents**, paste the full path into the agent's **Executable** field, and save. The Node validates and re-probes immediately.
4. **Disabled toggle**: Verify the agent was not manually toggled off in **Settings → Agents**.

---

## 2. Login, Pairing & Multiple Clients

### Why can't I log in when opening `http://127.0.0.1:47900` in a browser?

Browser login uses WebAuthn (passkeys), and browser specifications forbid binding passkeys to raw IP addresses (including `127.0.0.1`, `[::1]`, and LAN IPs). Only hostnames and the explicit `localhost` exception are permitted.

**Fix**:
- **Local access**: Change `127.0.0.1` to `localhost`—open `http://localhost:47900` (or `http://localhost:47910` for the standalone desktop web UI).
- **Remote or LAN access**: Do not use `http://<IP>:47900`. Expose the Hub over HTTPS via Tailscale Serve, Cloudflare Tunnel, or Caddy and pass that URL to `tether-hub --origin`. See [Deployment](Deployment.md).
- If the browser reports an unsupported version, update to Chrome 132+, Safari 18.4+, or another browser supporting modern WebAuthn JSON APIs.

### How do I connect to my home computer from my phone while away?

Two options work without a public IP at home:

- **Recommended (Tailscale)**: Install Tailscale on both your always-on host and your phone under the same account, expose port `47900` with `tailscale serve --bg http://127.0.0.1:47900` (see [Getting Started](Getting-Started.md)), and enter the resulting `https://…ts.net` URL in the Android app.
- **Public domain (Cloudflare Tunnel)**: Run `cloudflared` on your home host to route your custom HTTPS domain to `http://127.0.0.1:47900` so your phone can connect without running a VPN. See [Deployment](Deployment.md).

The Android app does not require Google Play Services (GMS); its foreground service keeps the event stream open so approval and completion notifications arrive even while locked.

### What if a pairing code expires, or I lose a paired phone?

- **Expired code**: Pairing codes expire after 3 minutes. Start pairing again on the new device to generate a fresh 6-digit code.
- **Revoke a lost or unused device**:
  - Open **Settings → Devices** on any signed-in client and remove the device; or
  - Run on the Hub host:

```bash
tether-hub devices            # List paired devices and their IDs
tether-hub revoke <device-id> # Revoke immediately and disconnect across all Entries
```

In a multi-entry setup, revocation is written to the Roster and propagates to every Entry automatically. See [Security Model](Security.md) and [Multi-Entry & Failover](Multi-Entry.md).

---

## 3. Nodes & Runtime Issues

### How do I troubleshoot an offline Node?

Open **Machines** in the sidebar or **Settings → Machines** first—the Node card displays the Hub's last recorded connection error. Then check by connection type:

1. **Local Node**:
   - Inspect `~/.tether/node/node.log` (or `<app-data>/standalone-node/node.log` in standalone desktop mode) for daemon errors.
   - Verify `tether-hub` was not started with `--no-local-node`, and that `tether-node` exists next to `tether-hub` (or at `--node-bin`) with execute permissions.
2. **SSH / WSL Node**:
   - From the Hub host, run `ssh <target-host>` directly to confirm passwordless login works with zero interactive prompts (host-key confirmation, password prompts, or 2FA break automated dialing).
   - Check that the Hub's `dist/` directory contains `tether-node_<os>_<arch>` for the target platform.
   - SSH into the target host and inspect `~/.tether/node/node.log`.
3. **Reverse Node (`tether-node join` / `serve`)**:
   - On the Node host, verify `tether-node serve` is running (for Linux user systemd: `systemctl --user status tether-node.service` and `journalctl --user -u tether-node.service -n 50`).
   - Run `curl -I <entry-https-url>` from the Node host to verify reachability (if the Entry uses Tailscale, the Node must join the same tailnet).
   - Confirm the Node was not removed from the Roster on another Entry—a removed Reverse Node stops all outbound connections automatically.

### What does the "Update pending" badge next to a Node mean? Do I need to restart it?

**No manual restart is needed.**

Every Node reports its `tether-node` version and build hash upon connecting:
- When the Hub holds a newer binary (releases only upgrade forward, never downgrade; dev builds compare by hash) while **a Turn is currently running on that Node**, the Hub avoids interrupting active work and shows the **Update pending** badge instead.
- As soon as the last active Turn on that Node finishes (or the Session is deleted), the Hub automatically upgrades the Node in place—briefly displaying an updating status.

To trigger the update immediately, either wait for the current Turn to complete or stop it manually.

### Why does OpenCode probing time out after 45 seconds?

Probing ACP agents (OpenCode, Antigravity, GitHub Copilot) has a 45-second timeout per probe (OpenCode launches `opencode acp` and opens a temporary session to fetch its model list).

On Linux, a hanging OpenCode probe is usually caused by exhausting **`fs.inotify.max_user_instances`**. The default limit of `128` fills up quickly when running multiple coding agents, dev servers, and file watchers on the same host.

**Check and increase the limit**:

```bash
# 1. Check current limit
sysctl fs.inotify.max_user_instances

# 2. Raise immediately
sudo sysctl -w fs.inotify.max_user_instances=1024

# 3. Persist across reboots
echo 'fs.inotify.max_user_instances=1024' | sudo tee /etc/sysctl.d/99-tether-inotify.conf
sudo sysctl --system
```

After raising the limit, click **Probe again** under **Settings → Agents**. Note also that once a Session sits idle for 30 minutes (no running Turns, background tasks, or activity), the Node automatically shuts down its idle agent subprocess to reclaim memory and inotify instances, resuming transparently on the next message.

---

## 4. Desktop App & Emergency Recovery

### Will the desktop app fail to start if port `47801` is already taken?

**No, it still starts—but local UI preferences will appear reset temporarily.**

On launch, the desktop app runs a local proxy on `127.0.0.1:47801` for its embedded WebView. If `47801` is occupied, it falls back to a random available port.

- **Side effect**: The WebView origin changes from `http://127.0.0.1:47801` to `http://127.0.0.1:<random-port>`. Because browser `localStorage` is isolated per origin, frontend preferences (theme, split layout, pane memory) cannot be read from the new origin and appear reset. **Your login credentials and saved Hubs are unaffected**—they live in the app data directory and device key store.
- **Fix**: Stop whichever process is holding port `47801` (such as another running Tether desktop instance), then fully quit and relaunch the desktop app; your UI preferences will return.

### Where are Hub and Node logs and data directories located?

| Component / Mode | Default Data Directory | Log Location / Command |
|---|---|---|
| Standalone Hub (macOS `launchd`) | `~/.tether/hub` | `~/Library/Logs/tether-hub.log` |
| Standalone Hub (Linux `systemd`) | `~/.tether/hub` | `journalctl --user -u tether-hub.service -f` |
| Node daemon (Local / SSH / Reverse) | `~/.tether/node` | `~/.tether/node/node.log` |
| Reverse Node (Linux `systemd`) | `~/.tether/node` | `journalctl --user -u tether-node.service -f` (and `~/.tether/node/node.log`) |
| Desktop App (macOS) | `~/Library/Application Support/io.github.kheesu.tether.desktop` | Standalone Node log: `.../standalone-node/node.log` |
| Desktop App (Windows) | `%APPDATA%\io.github.kheesu.tether.desktop` | Standalone Node log: `...\standalone-node\node.log` |
| Desktop App (Linux) | `$XDG_DATA_HOME/io.github.kheesu.tether.desktop` (default `~/.local/share/io.github.kheesu.tether.desktop`) | Standalone Node log: `.../standalone-node/node.log` |

> [!TIP]
> The desktop app's standalone Hub stores data in `standalone-hub/` inside its app data directory, completely separate from `~/.tether/hub`.

### The Hub is unreachable—how do I control running Sessions directly on a Node?

When the Hub is down or the network drops, every `tether-node` daemon and its active agents keep running. SSH directly into the Node host and use `tether-node admin` over the local socket (`~/.tether/node/run/node.sock`) to inspect progress, approve blocked prompts, send messages, or cancel a Turn without the Hub:

```bash
# 1. List all Sessions on this Node (ID, state, agent, title)
tether-node admin sessions

# 2. Show the last 30 events of a Session (the sessions/ prefix is optional)
tether-node admin show --last 30 <session>

# 3. List all pending approvals and questions (prints session, item ID, and option IDs)
tether-node admin prompts

# 4. Answer a pending prompt (omitting --option defaults to allow/submit; use --text for questions)
tether-node admin answer --option <option-id> <session> <item-id>
tether-node admin answer --text "Approved, proceed with option A" <session> <item-id>

# 5. Send a new message to a Session
tether-node admin send --text "Run the unit tests first" <session>

# 6. Cancel the active Turn in a Session
tether-node admin cancel <session>
```

Notes:
- For a non-default Node directory (such as desktop standalone mode's `standalone-node`), pass `--root <dir>` right after `admin`, e.g. `tether-node admin --root /path/to/node sessions`.
- `tether-node admin` does not auto-start a stopped daemon; if the daemon has exited, check `node.log`.
- To shut down the Node daemon and all of its agent processes cleanly, run `tether-node stop` (also accepts `--root`).
