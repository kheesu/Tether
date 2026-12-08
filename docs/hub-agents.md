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
   (`rg`, else `find`) instead of walking SFTP. *Not started.*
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
