# Project Status & Roadmap

> 🌐 **English** · [简体中文](Roadmap-zh.md)

This page gives a straightforward picture of what works in Tether today, the current limitations you should know before adopting it, and what is planned or considered next.

---

## What Works Today

Tether is used daily for multi-machine agent workflows. The following capabilities are implemented and covered by automated tests:

- **Hub + multi-platform Nodes**: One Hub (`tether-hub`) manages local Nodes, OpenSSH Nodes, local and remote Windows WSL distros, native Windows hosts over SSH, and outbound Reverse Nodes behind NAT—with automatic immutable versioned upgrades (forward-only for releases) and live host telemetry (CPU, memory, network, disk).
- **Five built-in agent integrations**: Claude Code (`stream-json` + control protocol), Codex (`codex app-server`), and ACP agents (Antigravity, OpenCode, GitHub Copilot). Models, reasoning effort, fast mode, and permission modes are probed live from each CLI, and any agent's native interactive TUI can be launched in a terminal.
- **Three synced clients**:
  - **Web**: Full workbench over HTTPS with WebAuthn passkeys.
  - **Desktop (MyGo)**: Native window embedding the same Web UI, device-key authentication, multi-entry failover, system tray, native notifications, local port-forward preview, and a built-in **Local Standalone Endpoint** mode (in-process Hub + local Node).
  - **Android (Kotlin + Compose)**: Biometric device-key authentication, multi-entry failover, foreground-service background sync without Google Play Services (GMS), notification-shade Approve/Deny actions, chat/queue/steer, Discussion Rooms, fork & import, read-only file/diff browsing, touch-annotated preview, and host/usage views.
- **Workbench & review features**: Persistent `tmux` terminals (ConPTY on Windows), file browser/editor, Git diff/staging/commit/push, per-session Git Worktrees and commit graph, independent hunk-by-hunk review baseline, Monaco IDE mode, up to 4-pane session splits, auto-discovered dev servers, headless Chromium preview with visual annotations, and usage/quota analytics.
- **Multi-agent collaboration**:
  - **Cross-node delegation**: Agents spawn Subagent sessions on local or remote Nodes via CLI or built-in MCP server, with isolated Git Worktrees and automatic handoff back to the parent Session.
  - **Scripted Discussion Rooms**: Five built-in modes (`committee`, `oxford`, `review`, `knockout`, `moderated`), custom Starlark workflow modes with dry-run validation, interactive discussion graph, and in-room approval bubbling.
- **Operations & failover**: Multi-entry deployments sharing a signed Roster, cross-entry session tickets, automatic client failover, `tether-hub backup`/`restore` (age-encrypted), `deploy/` templates for `launchd`/`systemd`, and `tether-node admin` for Hub-less emergency control over a Node's local Unix socket.

---

## Known Limitations

Before deploying or building workflows around Tether, keep these current constraints in mind:

- **Interface language**: The interface is in English by default. Chinese is available from **Settings → General → Language** on Web and Desktop, and from **Settings → Language** on Android. Hub and Node messages follow `TETHER_LANG` (`en` or `zh`).
- **Hub release bundles**: Prebuilt Hub archives (`tether_<version>_<os>_<arch>.tar.gz` for `linux/amd64`, `linux/arm64`, `darwin/arm64`, and `darwin/amd64`, containing `tether-hub`, `tether-node`, and `dist/`) are attached to each GitHub Release alongside the Desktop installers and the Android APK.
- **Desktop installer platform & signing coverage**: Automated release builds produce installers for macOS Apple Silicon (`darwin/arm64` `.dmg`), Windows `x64` (`*-setup-*.exe`), and Linux `x64` (`.deb`, `.rpm`, `.tar.gz`, `install.sh`). Intel macOS and Linux `arm64` desktop packages are not prebuilt in CI, and macOS/Windows installers are currently unsigned (OS security prompts apply on first launch).
- **Android distribution & mobile scope**: The Android app (`tether_<version>_android.apk`, Android 12+ / API 31+) is distributed directly via GitHub Releases—it is not published on Google Play or F-Droid. Mobile focuses on monitoring, messaging, approvals, Discussion Rooms, and read-only file/diff viewing; interactive terminals, IDE mode, Session Rewind, and the review baseline are Web/Desktop features (see the full matrix in [Daily Use](Daily-Use.md)).
- **Single-maintainer project**: Tether is currently developed and maintained by a single maintainer. Bug fixes, feature requests, and PR reviews are handled on a best-effort basis.
- **Upstream agent CLI protocol churn**: Tether drives external agent CLIs directly. Claude Code's `stream-json` control protocol is not a formally guaranteed public API, Codex's `app-server` protocol evolves rapidly, and Antigravity (`agy`) is closed-source whose ACP behavior can change between releases. Upstream CLI updates may occasionally require driver updates.
- **Large tool outputs and external CLI observation**: Oversized tool outputs are currently stored inline in timeline items rather than fetched on demand by reference, and live real-time observation of sessions started outside Tether is not implemented (only one-shot import of existing local CLI sessions is supported).

---

## What May Come Next

The items below reflect planned improvements and reserved extension points documented in the repository's Chinese design documents (`docs/tech-route.md` §10, §12, §13 and `docs/decentralization.md`). Priorities may shift based on real usage and contributions, and there are no fixed release dates.

### Near-Term Direction

- **UI internationalization (i18n)**: Adding English interface copy and selectable language support across Web, Desktop, and Android.
- **Ongoing agent CLI compatibility**: Keeping the `claude`, `codex`, and `acp` drivers aligned with upstream CLI releases via fixture replay tests (with `claude-agent-acp` reserved as an ACP fallback if Claude Code's `stream-json` control protocol changes incompatibly).
- **Timeline payload efficiency**: Fetching very large tool outputs by reference rather than embedding full payloads inline in event-stream items.
- **Live observation of external CLI sessions**: Extending one-shot local session import so sessions started directly in a terminal can be observed in real time.

### Longer-Term / Deferred Extension Points

Several extension boundaries are intentionally kept open in the codebase and deferred until real operational needs justify the added complexity (see `docs/tech-route.md` §10 and `docs/decentralization.md` §2.3, both Chinese design documents):

- **Additional agent drivers** on the `driver.Driver` interface (for example, dedicated drivers for additional coding agents beyond the generic ACP driver).
- **Blind relay** for Entries hosted behind NAT without Tailscale, Cloudflare Tunnel, or a public VPS.
- **Pluggable notification and terminal backends**: Additional notification channels (such as ntfy, webhooks, or FCM) and terminal multiplexers (such as `zellij`).
- **Hardened multi-node security options**: Native client end-to-end encryption and tighter per-node privilege isolation.

If you would like to help with any of these—especially UI internationalization or driver compatibility—check [Contributing](Contributing.md) and open an issue to coordinate before sending a large PR.
