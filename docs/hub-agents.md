# Hub-run agents with remote execution

Goal: agent CLIs (claude, codex, agy, opencode, copilot) run on the hub
machine; the files they read and the commands they run live on another machine
(a "target"). Upstream Trizano runs every agent on the Node of the machine it
works on, and its hub never runs agents itself.

Why: one place where the CLIs are installed and signed in; sessions and their
timelines survive a target that sleeps or drops off the network (a laptop,
a handheld);
targets need nothing installed (plain SSH) or only the small Node.

## Model

- **Runner**: the Node on the hub machine (the hub's local Node). It owns the
  session actor, the driver, the agent process and the SQLite timeline — all
  unchanged from upstream.
- **Target**: where a workspace's files and commands are. A workspace gets a
  `target`:
  - `local` — today's behaviour (default; upstream workspaces migrate to it);
  - `node:<id>` — a machine running `tether-node`, reached through the hub's
    existing node link;
  - `ssh:<host>` — a machine reached with the system OpenSSH client
    (`hub/sshx` already gives ControlMaster multiplexing), nothing installed.
  "Both": a target host may offer the Node and plain SSH; the Node is preferred
  and plain SSH is the fallback when the Node is missing or will not start.
- The agent process runs in a scratch directory on the hub
  (`<root>/runs/<session>`), never in a real checkout, so a stray local tool
  call cannot touch hub files that matter. The remote workspace path is the
  path the agent is told it works in.

## `node/target` package

```go
type Target interface {
    ID() string
    // Exec runs argv (or a shell line) in dir with env; optional PTY for terminals.
    Exec(ctx context.Context, spec ExecSpec) (Process, error)
    // Files: Stat, ReadFile, WriteFile (atomic), ReadDir, MkdirAll, Remove, Rename.
    FS() FS
}
```

- `Local` — `os` and `os/exec`; what upstream code does today.
- `SSH` — `Exec` via `ssh -T host 'cd … && exec …'` (`ssh -tt` for PTY);
  files via one long-lived `ssh -s host sftp` per host, spoken with
  `github.com/pkg/sftp` over the pipe, so ssh config, agent and keys apply
  unchanged. Glob/grep run `rg`/`find` remotely when present, else walk sftp.
- `Node` — a new small `ExecService` (exec + file ops) on `tether-node`, called
  through the hub's node link; falls back to `SSH` for the same host.

## Agent tool remoting

Every driver gets the same remote tool set from an MCP server the runner
starts: `tether-node mcp-target --target <id> --root <path>` (stdio), tools
`Bash` (with background jobs), `Read`, `Write`, `Edit`, `Glob`, `Grep`, `LS`.
Approvals keep working: the agents ask before MCP tool calls the same way.

| Agent | Built-in tools off | Remote tools in | Notes |
|---|---|---|---|
| claude | `--disallowedTools Bash,Read,Write,Edit,MultiEdit,NotebookEdit,Glob,Grep,LS` | `--mcp-config` (+ `--strict-mcp-config` off so user MCPs still load) | Keep WebFetch/WebSearch/Task/Todo. Append a system prompt naming the remote cwd. Copy the target's `CLAUDE.md`/`.claude/` into the scratch dir so project memory and settings load. |
| ACP (agy, opencode, copilot) | per agent, where it can | advertise `fs.readTextFile`/`fs.writeTextFile` + `terminal`, served by the Target; also pass the MCP server in `session/new` | Upstream advertises neither. Check per agent which of its own tools ignore client fs. |
| codex | `--disable shell_tool --disable unified_exec` | MCP | `apply_patch` still writes locally: unsolved. Codex 0.172 has `deferred_executor`, `multi_environment_mcp` (under development) — watch them. Last. |

Open question: path semantics. The agent's real cwd is the scratch dir; tools
take remote absolute paths. Relative paths in tool args resolve against the
remote workspace root in the MCP server.

## Workspace services over Target

The clients' files, git, terminal, review views of a remote-target workspace
are served by the runner Node through the Target:

1. terminal — `Exec` with PTY (tmux on the target when present);
2. git — already shells out to `git` (12 call sites) → `Exec`;
3. files — 25 `os` call sites → `FS`;
4. review — blob snapshots read through `FS`;
5. ports / preview / browser — later, via `ssh -L`.

## Phases

0. Groundwork. *Done.* Tests get a temporary HOME (`internal/testhome`)
   instead of writing the managed skill into the real `~/.claude/skills`.
1. `node/target`: `Local` + `SSH` with tests against a throwaway sshd.
   *Done* (`server/node/target`, `internal/sshdtest`, `sshx.Subsystem`):
   run, terminate/kill of the whole remote process group, ctx cancel, file
   ops, sftp reconnect. `TETHER_TEST_SSHD=1` runs the sshd tests;
   `TETHER_TEST_TARGET_HOST=<host>` checks a real machine. PTY exec and
   faster glob/grep moved to phase 4.
2. Proto + store: `Workspace.target`; create a workspace on an `ssh:` target
   from the hub's local Node. Claude driver remote mode + `mcp-target`.
   **Milestone**: from the phone, Claude on the hub edits files on a remote
   machine. *Done; checked with the real `claude` against a throwaway sshd
   and a real remote machine.*
   - `Workspace.target` / `CreateWorkspaceRequest.target`; clients without
     the field give `host:/abs/path` (or `host:~/…`) as the path. The web
     dialog's path bar takes `host:~` and browses the host
     (`BrowseDirectory` / `CreateDirectory` accept `host:path`). Android
     cannot add workspaces (upstream), only use them.
   - `workspaces.Path` refuses remote workspaces, so files/git/terminal/
     review/scripts views fail cleanly instead of reading the hub's disk;
     sessions use `Location`. Worktrees are refused on remote workspaces.
   - A remote session runs its agent in `<node root>/runs/<session id>`
     (stable, so `--resume` finds the conversation) with
     `driver.Spec.Remote`; codex and ACP drivers refuse it for now.
   - `tether-node mcp-target` serves Bash (background jobs via
     BashOutput/KillShell), Read (images too), Write, Edit, Glob, Grep with
     Claude's argument names; stderr is joined to stdout on the target.
   - Claude: `--mcp-config` with `alwaysLoad` (else tool search defers
     them), built-ins disallowed, remote Read/Glob/Grep/BashOutput allowed,
     appended system prompt naming the host and directory and asking to
     read its CLAUDE.md/AGENTS.md. The driver shows `mcp__target__X` as the
     built-in X (diffs, shell cards) and allows remote Edit/Write itself in
     acceptEdits/bypassPermissions, which the CLI does only for its own.
   - Needs: an ssh config alias for the target (the node uses
     `~/.ssh/config`, BatchMode), a key usable without a prompt by the node
     daemon.
3. ACP fs/terminal + MCP for agy/opencode/copilot. *Not started.*
4. Workspace services over Target (terminal, git, files, review), with
   PTY exec in `node/target` for terminals and glob/grep run on the target
   (`rg`, else `find`) instead of walking SFTP. *Done; checked against a
   throwaway sshd (`TestRemoteTerminal`, `TestRemoteWorkspaceServices`).*
   - `workspaces.At` gives a request's context the workspace's target
     (`target.WithContext`); `git`, `files` and the file index take it from
     there, `Local` when none. The review manager finds each workspace's
     target itself (its hooks come from sessions, not requests) and keys a
     remote directory's baseline by target and path.
   - Git runs through `Target.Start`; the temporary index of untracked
     diffs goes to `FS.MkdirTemp` (`/tmp` over SFTP).
   - Files go through `Target.OpenRoot`: an `os.Root` locally, an SFTP root
     on an ssh host that checks names lexically. A symlink there leads
     wherever it points, as it does for the agent's own tools.
   - Search: the file list comes from `git ls-files` on the target, else
     `find`. Content search keeps the node's matcher; for a fixed string
     `xargs grep -lF` on the target first picks the files to read, a
     regular expression reads every listed file over SFTP. `rg` is not
     used: its regex dialect and ignore rules differ from the matcher's.
   - Terminal: a local PTY (in the node's tmux when there is one) runs
     `ssh -tt host` with the login shell in the workspace directory. It
     outlives a node restart, not a dropped connection; no tmux on the
     target yet. Agent terminals are refused (the CLI would run on the hub);
     the repository's `.tether/scripts.json` is not read yet.
   - Not covered: ports/preview/browser, worktrees, knowledge, external
     files (workspace roots on other machines are left out).
5. `Node` target + `ExecService`, Node-first with SSH fallback. *Not started.*
6. Codex. *Not started.*
7. Push notifications without a held connection (UnifiedPush), and a relay
   for hubs without a public address. *Not started.*
8. pi as an agent. A driver for the `pi` coding agent: check which
   headless interface it offers (its RPC mode over stdio, or an ACP
   adapter) and reuse `driver/rpc` or `acp` accordingly; probe its models
   and modes like the others. Remote targets through the same MCP server.
   Terms: like OpenCode, pi can sign in to subscription plans of other
   vendors; document that Tether users should give it API keys or
   providers that allow third-party use, never a Claude Pro/Max login.
   *Not started.*
9. One machine list for both fleets (see "Machines and connections" below).
   *Not started; approach B preferred.*
10. Bring over the original Tether's features (see "Features from the
    original Tether" below). *Not started.*
11. VPN per machine (see "VPN per machine" below). *Not started.*

## Machines and connections

Today the UI shows the node fleet only. The sidebar has one folder per
node; a workspace on an SSH target shows up under the hub's own node with
a `host:path` path, so the target machine has no place of its own, no
status and no telemetry. The two fleets are:

- **node fleet**: machines running `tether-node` (local, installed over
  SSH, reverse, WSL, Windows); agents run on the machine;
- **tunnel fleet**: machines reached as SSH targets (directly or through a
  reverse tunnel); agents run on the hub, tools on the machine.

### Approaches

A. **Two sections.** "Machines" (nodes) and "Remote targets" in the
   sidebar and on the Machines page. Smallest change: targets get a list of
   their own built from the workspaces' targets. But the same machine can
   be in both (a laptop with a node that is also an SSH target), and the
   split makes the user think about plumbing first.

B. **Machines first, connection is a property** (preferred). A machine is
   listed once, with the ways the hub can reach it:
   - `node` — a `tether-node` connection (any of today's kinds);
   - `ssh` — an SSH target (alias, through a tunnel or not).
   Each workspace belongs to a machine and says where its agent runs:
   "on this machine" (node) or "on the hub" (target). New sessions pick
   Node when it is online and fall back to SSH, which is phase 5's
   Node-first rule, made visible. Status per connection: node online,
   SSH reachable, both, neither.

C. **Workspaces first.** Hide machines and list workspaces with a badge for
   where they run. Simple, but loses the machine view (telemetry, adding
   machines), which Trizano's users rely on.

### What B needs

- A hub-level machine record (hub store + `tether.hub.v1`): id, title,
  connections (node id, SSH alias), created from "Add machine" either way.
  Today SSH targets exist only as strings inside workspace paths.
- Identity, so one machine with both connections is listed once: read
  `/etc/machine-id` (or the Windows MachineGuid) over each connection and
  match; let the user merge or split by hand when it can't be read.
- Workspaces keyed by machine plus path rather than by the node that runs
  them; the runner (hub's node or the machine's node) is derived from the
  chosen connection. Existing `host:path` workspaces migrate to a machine
  with an `ssh` connection.
- Status and telemetry for SSH connections: a periodic cheap probe
  (`ssh host true` through the shared ControlMaster), and CPU/memory/disk
  from `/proc` or `uptime`/`df` over the same connection, so the Machines
  page shows both fleets alike.
- UI: the sidebar groups by machine with a small connection badge per
  machine and per workspace; the Add machine dialog offers "install the
  node" or "use SSH only" for the same host; Android follows the same model
  (`state/Store` mirrors the web).
- Order: the machine record and migration first, then the sidebar and the
  Machines page, then Node-first/SSH-fallback (phase 5) on top of it.

## Features from the original Tether

Before this fork, Tether was a separate project (the user's own repo,
checked out at `~/repos/tether`): a Rust daemon plus a Kotlin app for a
Galaxy Z Fold 7, reaching machines over SSH through a relay VPS. Its
README describes each feature; the ones to bring over:

- **The Rust binary** (`lab-daemon/`: `tether-daemon` and `tether-ctl` in one
  static musl binary). It is rootless and needs no open port:
  - finds agents that run in tmux on its own (walks the process tree, so
    `node …/claude` counts) and through `tether-ctl hook` calls from the
    agents' hooks, so agents started by hand in a terminal show up too;
  - approvals answered by typing into the pane, signed by the phone
    (`--pair`), and dropped once stale;
  - a durable event log with ids (`events.since`, snapshots), workload ids
    and lifecycle events, machine identity and tags, keep-awake on AC;
  - push through UnifiedPush or Web Push with curl, retried for about five
    minutes.
  Decide per feature whether to port it to Go in `tether-node` or to keep
  the Rust binary as a light "observer" node for machines where installing
  the full node is not wanted, such as a shared university account. Tracking
  agents that Tether did not start, which `tether-node` cannot do, is the
  main gain.
- **Info display panels**: `tether-ctl pane open --slot right --watch
  ./report.html --title "Exp 04"` shows a file in a side pane and reloads it
  when it is rewritten; `--port 6006` shows a local web server such as
  TensorBoard. Panels are tied to an agent (its dashboards) and can be
  pinned across workspaces. Here they would be a session or workspace panel
  next to the chat, fed through the node's preview proxy (the dev-server
  preview already proxies ports), plus a CLI or MCP tool so an agent can
  open one itself.
- **Phone core** (`rust-core/`: russh with ProxyJump, reconnects across
  Wi-Fi/5G handoffs, PTY re-attach, a WebView proxy restricted to
  `*.tether.local` with a per-process token, tree-sitter highlighting). The
  Android client here talks to the hub instead, so take ideas rather than
  code: the handoff handling and the foldable layouts (board with a detail
  pane when unfolded, Cover Screen approval queue).
- Also worth a look: `scripts/bootstrap-lab.sh` and `setup-deck.sh`
  (rootless setup, SteamOS caveats), and dictating a change for a selected
  range of lines.

Check the user's to-do in that repo before starting; confirm with them
which pieces they want first.

## VPN per machine

Some machines are reachable only through a VPN, such as a university
server behind the campus VPN. Routing all of the hub's traffic through that
VPN is not acceptable. Only the connections to the machines that need it
should go through it. Today the only answer is a reverse tunnel from the
machine (see docs/wiki/Remote-Targets.md).

The goal is a VPN profile as a property of a machine's connection:
"reach `uni` through VPN profile `campus`". It builds on phase 9's
machine record.

- **No system-wide tunnel.** Run the VPN in user space and use it only as
  a dialer for that machine's SSH (and node) connections, so no routes,
  DNS or root change on the hub:
  - WireGuard: `wireguard-go` with a gVisor netstack (as in
    `golang.zx2c4.com/wireguard/tun/netstack`), dialing in-process from Go;
  - OpenConnect (AnyConnect, GlobalProtect, Pulse/Ivanti, Fortinet),
    common at universities: `openconnect --script-tun --script "ocproxy
    -D <port>"` (or `tunsocks`) gives a local SOCKS proxy without root; SSH
    then goes through it with a `ProxyCommand`;
  - OpenVPN has no rootless mode of its own; fall back to a network
    namespace or a container with a SOCKS proxy.
- **Profiles**: stored on the hub (config file, credentials kept apart,
  not readable through the file views), each attached to machines; brought
  up when a connection needs it and torn down when idle; status shown next
  to the machine.
- **Sign-in**: campus VPNs often ask for a second factor and expire
  sessions. Prompt for it through the clients, like an approval, and keep
  the session cookie (`openconnect --authenticate`) as long as the server
  allows.
- **Policies**: some institutions forbid sharing VPN access or running it
  from a server. Check the acceptable-use policy and say so in the docs.
- **Order**: after phase 9, start with OpenConnect plus SOCKS (the
  university case), then WireGuard.
