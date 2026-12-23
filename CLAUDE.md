# CLAUDE.md

This file guides Claude Code (claude.ai/code) when it works on this repository.

## Project

Tether (GitHub `kheesu/Tether`, Go module `github.com/kheesu/tether`) is a fork of Trizano: one always-on hub manages coding agents (Claude Code, Codex, and agy, opencode and copilot over ACP) across machines, with Web, native Android (Kotlin) and MyGo desktop (`desktop-go/`) clients kept in sync in real time. The fork adds remote targets: an agent runs on the hub's node and its tools act on another machine over SSH (`server/node/target`, design in `docs/hub-agents.md`).

Names: the hub program is `tether-hub`, the node program `tether-node`; data in `~/.tether/{hub,node}`; environment variables `TETHER_*`; proto packages `tether.*.v1`; npm scope `@tether/*`; HTTP headers `X-Tether-*`; signing contexts `tether-*-v1`; Android application id and desktop data directory `io.github.kheesu.tether`.

Docs: the design document is `docs/tech-route.md` (in Chinese): key decisions, each service's RPCs, drivers, orchestration, auth and milestones. User and developer docs are the wiki sources in `docs/wiki/*.md` (English pages use the plain name, Chinese pages add `-zh`; images live in `docs/assets/` and pages refer to them as `../assets/…`). When architecture, a major feature or user-visible behaviour changes, update both. The project is AGPL-3.0 (`LICENSE`); t3code's code in `web/` keeps its MIT notice (`web/LICENSE-t3code`).

Language: code comments, commit messages (Conventional Commits, e.g. `feat(approval): ...`), the README and English wiki are in English. Interface text and user-facing errors are written in English in the code and translated through catalogs (see below); design documents and the `-zh` wiki pages are in Chinese.

## Commands

The Makefile puts Go, `$HOME/go/bin` (buf's protoc plugins) and Node on `PATH`; when calling tools directly, make sure they are on yours.

| Command | What it does |
|---|---|
| `pnpm install` | Install the workspace's dependencies (`web`, `packages/proto-ts`) |
| `make gen` | `buf lint` and `buf generate`: generate `server/gen` (Go and connect-go) and `packages/proto-ts/src/gen` (TS) from `proto/`. Generated code is committed; never edit it by hand |
| `make test` | `go vet`, `GOOS=windows go vet`, `TETHER_TEST_SSHD=1 go test -race ./...` (starts a throwaway sshd), the same vet and tests for `plugins/auto-resume`, and the web `tsc --noEmit`. Not `desktop-go`: CI's `desktop-go.yml` vets and tests it |
| `make dev` and `make dev-web` | In two terminals: the hub on `127.0.0.1:47900` with a local node; Vite on `localhost:5733`, proxying `/tether.hub.v1.*` and `/nodes/` to the hub |
| `make build` | Build the web client into the hub (`-tags embedweb`), the local node, and `bin/dist/tether-node_<os>_<arch>` for linux, darwin and windows × amd64 and arm64 |
| `make android` / `make android-test` | Build the Android release APK. `android-test` runs `make build`, then drives `bin/tether-hub` from the Kotlin client in contract tests (`HubContractTest`) |

Running part of the tests:

```bash
cd server && go test -race -run TestSessionThroughHub ./hub/          # end to end through the hub
cd server && go test -run TestName ./node/driver/claude/
pnpm --filter @tether/web test                                       # vitest, not part of make test
pnpm --filter @tether/web exec vitest run src/lib/diff.test.ts
cd android && ./gradlew :app:testDebugUnitTest --tests '*AgentBrandTest'
```

- Tests never call real agents. `server/hub/testdata/{fakeclaude,fakecodex,fakeacp}` are fake CLIs that tests `go build` as `claude`, `codex`, `opencode` and so on, first on `PATH`. `fakewsl` and `fakepowershell` stand in for Windows' `wsl.exe` and PowerShell, so the WSL end-to-end tests (`hub/wsl_e2e_test.go`) run on Linux. `TestSSHNode`, `TestSSHWSLNode` and the `node/target` SSH tests run only with `TETHER_TEST_SSHD=1`.
- Tests run in a temporary HOME (`internal/testhome`) and in Chinese (`TETHER_LANG=zh`; upstream's assertions compare Chinese text).
- `make test` also runs `GOOS=windows go vet ./...`; Unix-only test code goes in `*_unix_test.go` (`//go:build !windows`).
- `node/driver/claude` tests run as non-root by default (`asRoot = false` in `TestMain`); `TestRoot` covers running Claude Code as root.
- A hub built without `embedweb` serves no Web UI, only a hint; use Vite during development.

## Interface text (i18n)

English is the source text; Chinese comes from generated catalogs:

- Web: `tr("…", …)` / `trx(…)` from `web/src/lib/i18n.ts`, catalog `web/src/locales/zh.ts`, language from the Language setting.
- Server: `l10n.T("…")` from `server/internal/l10n`, catalog `zh.go`, language from `TETHER_LANG`.
- Desktop shell (tray, dialogs, errors): `l10n.T("…")` from `desktop-go/internal/l10n`, catalog `zh.go`, language from `TETHER_LANG`.
- Android: `tr("…")` from `L10n.kt`, catalog `L10nZh.kt`.

When adding text, write English and add the Chinese to the catalog. After merging upstream (whose text is Chinese), run the codemods in `scripts/i18n/` (see its README). Lines marked `i18n-ignore` hold Chinese the code parses from agents' output; leave them alone.

## Architecture

### Processes, routing and sync

- **hub** (`server/cmd/tether-hub`, `server/hub`): the only public entry, listening on 127.0.0.1. Outside access comes through HTTPS from Tailscale Serve, Cloudflare Tunnel and the like, with `--origin` naming the public address; an entry-only deployment adds `--no-local-node`. The hub handles auth, the hub API (`tether.hub.v1`), the static Web UI, node management and event aggregation. `tether-hub approve|deny|pairings|devices|revoke` talk to the running hub over `<data>/admin.sock`; `tether-hub backup|restore` make and restore age-encrypted backups; `tether-hub entry join <url>` adds a machine as another entry of an existing roster; `tether-hub roster reset [--origin URL]` starts a new roster epoch on the root entry (the hub must be stopped).
- **node** (`server/cmd/tether-node`, `server/node`): one daemon per machine. The owner channel listens on `~/.tether/node/run/node.sock` (0600; `SystemService.Shutdown` is accepted only there); the agent orchestration channel on `~/.tether/node/orch/s.sock` (0600, only `/internal/orch/*`; the CLI copy is `orch/tether-node`). It owns agent processes, PTY terminals (optionally in tmux; ConPTY on Windows), files, git and worktrees, with state in SQLite (`modernc.org/sqlite`, no CGO). `attach` bridges stdio to `run/node.sock`, starting the daemon if needed; `serve` runs one reverse connector per entry with an address in `entries.json` and the roster; `tether-node admin` is the owner's emergency CLI that bypasses the hub. The hub reaches remote nodes by running h2c over `ssh <host> …/tether-node attach`; the local node uses the same code path with another Dialer (`hub/nodes/dial.go`). WSL distros are nodes too (`hub/nodes/remote.go`), and Windows hosts without a distro run the node natively (`windows.go`).
- **Remote targets** (`server/node/target`): a workspace's `target` is `local` or `ssh:<host>`. For an SSH target, the hub's local node runs the agent in `<node root>/runs/<session>` and serves its tools from `tether-node mcp-target` (Bash, Read, Write, Edit, Glob, Grep) over SSH and SFTP. The files, git, terminal and review services reach it too: requests carry the workspace's target in their context (`target.WithContext`, set by `workspaces.At`), git runs through `Target.Start`, files through `Target.OpenRoot` (an `os.Root` locally, SFTP remotely), and a terminal is a local PTY running `ssh -tt`. Claude Code and Antigravity get these remote tools (`Agent.remote_workspaces`); other agents run in the scratch directory with a generated `AGENTS.md` and `remote` ssh helper (`node/session/ssh_instructions.go`).
- **Routing by path prefix**: the hub strips `/nodes/{node}/` from `/nodes/{node}/<procedure>` and reverse-proxies the rest to the node without decoding the body, so new `tether.node.v1` RPCs need no hub changes. The proxy refuses `internal/*`, `SystemService/Shutdown`, `SystemService/OpenControlBridge`, `SystemService/SyncRoster` and `SystemService/InstallBuild` from outside (403). Clients make one Connect transport per node with base URL `/nodes/{node}` (`web/src/rpc/client.ts`). Bidirectional streams are the exception: `TerminalService/AttachTerminal`, `PreviewService/Dial` and `BrowserService/AttachTab` go over a WebSocket to the hub, one protobuf message per frame, and the hub bridges them to the node's bidi stream.
- **Build replacement**: a node's "build" is the hash of its executable; `internal/version.Version` is set with `-ldflags`. Remote nodes keep each build in its own immutable `<remote-dir>/bin/<build>/` and collect old ones at start (`node/builds.go`). Between release builds the hub only upgrades; if either side is a dev build it replaces by hash. A node is replaced only when no turn is running (`hub/nodes/node.go`), so after changing node code, rebuild `bin/dist/*` too.
- **Event sync**: each session on a node is an actor goroutine (`node/session/session.go`); code outside its run goroutine posts operations through `do`. Timeline items carry a per-session monotonic `rev`; each node has its own `node_seq` and replay window and a new `boot` per start. Clients open one `EventService.Watch` with the entry's cursor and a `{boot, seq}` cursor per node, and the hub forwards one stream per online node (`hub/events.go`). Web (`web/src/state/sync.ts`, `timeline.ts`) and Android (`state/Store`) implement the same logic; change both together.
- **Display model normalised on the node**: each driver's events become the items in `proto/tether/node/v1/item.proto`; clients only render.

### Plugins (`server/node/plugins.go`, `plugin_host.go`)

A plugin is `<node root>/plugins/<id>/plugin.json` (dev: `TETHER_PLUGIN_DIRS`), enabled per node in `NodeSettings.plugins` with hub defaults in `FleetConfig.plugin_defaults`. It may provide an MCP server and a skill for agents, and a `service`: a process the node supervises that calls the node API over `<root>/run/plugins.sock` with a per-start token (`X-Tether-Plugin-Token`), limited to the `permissions` it declares (`Service` or `Service/Method`, checked against the proto descriptors; the procedures the hub refuses from outside are always refused). Go services use `server/plugin` (`plugin.Connect()`), not `server/node`. `plugins/auto-resume` is one: it resumes sessions whose `Session.usage_limit` (set from `driver.UsageLimitError`) has reset. Design in `docs/tech-route.md` §5.7, user docs in `docs/wiki/Plugins.md`.

### Agent drivers (`server/node/driver`)

`driver.Driver` (`Agent`, `Probe`, `Start`) has three implementations: `claude` (stream-json plus the `control_request`/`control_response` protocol), `codex` (`codex app-server` JSON-RPC) and `acp` (Agent Client Protocol; built-in agents are registered in `acp/acp.go`). `codex` and `acp` share `driver/rpc`. Each driver declares its interactive command through `Interactive()`, for opening the agent's own TUI in a terminal. Models, reasoning effort, fast mode and modes are always probed from the CLI (each driver's `probe.go`), never hard-coded.

### Cross-node delegation

The node gives each session's agent process `TETHER_CLI` (the `<root>/orch/tether-node` copy), `TETHER_SOCKET` (`<root>/orch/s.sock`), `TETHER_SESSION`, `TETHER_SESSION_TOKEN` (an HMAC bound to the session and hop count) and, once connected to a hub, `TETHER_NODE`, and writes the managed `tether-delegation` skill into `~/.claude/skills` and `~/.agents/skills` (`node/skills.go`). Agents use `tether-node nodes|delegate|thread ...` or the built-in MCP server (`tether-node mcp`) to start child sessions. Those requests go only to `/internal/orch/{method}` on the orchestration socket (`node/orch_http.go`). Cross-node calls go through the `SystemService.OpenControlBridge` stream the hub opens (`node/bridge.go`, `hub/orch.go`). The JSON shapes are in `internal/orch`; `MaxCrossNodeHops` caps the hops. Details in `docs/tech-route.md` §5.5.

### Auth (`server/hub/auth`)

- The hub has a P-256 identity key. Android and Desktop verify `Hello` when pairing and pin the key, then verify each entry's `Hello` before sending it a ticket; browsers rely on same-origin HTTPS. Session credentials are tickets that any entry accepts (`tt1.` prefix; tickets older than 24 hours are reissued in the `X-Tether-Token` response header).
- Pairing shows a six-digit code that a signed-in device or `tether-hub approve` on the hub approves.
- Browsers sign in with a passkey and need a secure context: locally, use `localhost`, not `127.0.0.1`. Android and Desktop sign in with device keys.
- Only `AuthService`, `NodeEnrollmentService`, `EntryService`, `/nodes-connect` and static assets work without a signed-in device.

### Clients

- **Web** (`web/`): forked from t3code `v0.0.22`. It keeps t3code's `components/ui` primitives and the `index.css` theme tokens; the feature components are rewritten on this repository's proto types. React 19, Vite, Tailwind v4 and zustand; `~/` is `web/src`. `vite build` writes to `server/hub/webui/dist`, which the hub and the desktop embed with `-tags embedweb`. Keep `web/LICENSE-t3code`, and don't use T3's brand assets.
- **Android** (`android/`): Kotlin and Compose, a single `app` module, package `io.github.kheesu.tether`, minSdk 31. The Gradle protobuf plugin generates java-lite, kotlin-lite and connect-kotlin code from `proto/`. With R8, `proguard-rules.pro` must keep the message classes' `getDefaultInstance`, or the event stream parses nothing. No FCM: a foreground service keeps the event stream and posts notifications while the app is in the background.
- **Desktop** (`desktop-go/`, MyGo, plan in `docs/desktop-go.md`): its own Go module that `replace`s `server`. A WebView runs the same web app; `internal/proxy` serves it on loopback port 47801 (or a random port), accepting only the window's own page (`Host` and `Origin` checked). It serves the embedded web assets, a `/_desktop/*` control API guarded by a per-launch secret (`x-tether-desktop-secret`; web side in `web/src/lib/desktop.ts`), and reverse-proxies `/tether.*` and `/nodes/*` to the current hub with the saved token. Standalone mode runs the hub in-process (`internal/standalone`); remote mode connects to an existing hub.

## Engineering conventions

- No defensive code (`docs/tech-route.md` §11, which also has "probe capabilities from the CLI, never hard-code"):
  - Validate once at trust boundaries (network entry points, proto field constraints); inside, trust the types: no repeated nil checks or just-in-case branches.
  - Errors carry a Connect code all the way to the UI; don't swallow errors or silently degrade.
  - Each piece of state has one owner and changes only through messages.
  - Retries live only in the connection layer.
- Change contracts only in `proto/`, then run `make gen`; buf's FILE-level breaking check must pass.
- When removing a feature, keep the extension interfaces (`Driver`, `Dialer` and so on).

## Releases

The version lives in `desktop-go/mygo.json` (`version`) and `android/app/build.gradle.kts` (`versionName`, `versionCode`).

Pushing a `v*` tag runs `.github/workflows/desktop.yml`, which builds the MyGo installers for macOS, Windows and Linux (through `desktop-go.yml`), the hub archives and the Android release APK (`tether_<version>_android.apk`), and attaches them to the release of the same name. With `ANDROID_KEYSTORE_BASE64` (and optionally `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD`) in the repository secrets, CI signs with that fixed keystore so phones can update in place; otherwise it falls back to the debug keystore.
