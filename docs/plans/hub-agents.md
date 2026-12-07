# Hub-run agents with remote execution

Fork goal: agent CLIs (claude, codex, agy, opencode, copilot) run on the hub
machine; the files they read and the commands they run live on another machine
(a "target"). Upstream Trizano runs every agent on the Node of the machine it
works on, and the hub "never runs agents itself".

Why: one place where the CLIs are installed and signed in; sessions and their
timelines survive a target that sleeps or drops off the network (Steam Deck);
targets need nothing installed (plain SSH) or only the small Node.

## Model

- **Runner**: the Node on the hub machine (the hub's local Node). It owns the
  session actor, the driver, the agent process and the SQLite timeline — all
  unchanged from upstream.
- **Target**: where a workspace's files and commands are. A workspace gets a
  `target`:
  - `local` — today's behaviour (default; upstream workspaces migrate to it);
  - `node:<id>` — a machine running `trizano-h3`, reached through the hub's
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
- `Node` — a new small `ExecService` (exec + file ops) on `trizano-h3`, called
  through the hub's node link; falls back to `SSH` for the same host.

## Agent tool remoting

Every driver gets the same remote tool set from an MCP server the runner
starts: `trizano-h3 mcp-target --target <id> --root <path>` (stdio), tools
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

0. Fork hygiene: branch `hub-agents`, baseline `go test ./...`, install pnpm
   and buf, web + Android build from source. *Done except web/Android
   builds.* `buf generate` reproduces the committed code. Tests now get a
   temporary HOME (`home_main_test.go`); upstream's leaked the managed skill
   into the real `~/.claude/skills`. Two upstream tests fail on this machine
   only: `TestScriptTerminal` (bash's systemd OSC 3008 prompt echoes the
   command) and `TestImportACPThroughHub` (runs the installed `agy`).
1. `node/target`: `Local` + `SSH` with tests against a throwaway sshd.
   *Done* (`server/node/target`, `internal/sshdtest`, `sshx.Subsystem`):
   run, terminate/kill of the whole remote process group, ctx cancel, file
   ops, sftp reconnect. `TRIZANO_TEST_SSHD=1` runs the sshd tests;
   `TRIZANO_TEST_TARGET_HOST=<host>` checks a real machine. Not done yet:
   PTY exec (terminals), glob/grep helpers.
2. Proto + store: `Workspace.target`; create a workspace on an `ssh:` target
   from the hub's local Node. Claude driver remote mode + `mcp-target`.
   **Milestone**: from the phone, Claude on the hub edits files on the Deck.
   *Done in code, checked with the real `claude` against a throwaway sshd;
   not yet tried on the Deck.*
   - `Workspace.target` / `CreateWorkspaceRequest.target`; clients without
     the field give `host:/abs/path` (or `host:~/…`) as the path. The web
     dialog's path bar takes `deck:~` and browses the host
     (`BrowseDirectory` / `CreateDirectory` accept `host:path`). Android
     cannot add workspaces (upstream), only use them.
   - `workspaces.Path` refuses remote workspaces, so files/git/terminal/
     review/scripts views fail cleanly instead of reading the hub's disk;
     sessions use `Location`. Worktrees are refused on remote workspaces.
   - A remote session runs its agent in `<node root>/runs/<session id>`
     (stable, so `--resume` finds the conversation) with
     `driver.Spec.Remote`; codex and ACP drivers refuse it for now.
   - `trizano-h3 mcp-target` serves Bash (background jobs via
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
3. ACP fs/terminal + MCP for agy/opencode/copilot.
4. Workspace services over Target (terminal, git, files, review).
5. `Node` target + `ExecService`, Node-first with SSH fallback.
6. Codex.
7. Bring over what tether had that Trizano lacks: UnifiedPush/ntfy push
   (Trizano's Android relies on a foreground connection), Deck setup and
   keep-awake, the VPS relay.

Licence: Trizano is AGPL-3.0; the fork stays AGPL, and tether code merged in
becomes part of an AGPL work.
