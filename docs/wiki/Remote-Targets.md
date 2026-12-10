# Remote Targets

> 🌐 **English** · [简体中文](Remote-Targets-zh.md)

A remote target lets an agent run on the hub machine while working on files that live on another machine. The agent CLI is installed and signed in once, on the hub. Its shell commands and file edits are sent to the target over SSH, and the target needs nothing installed beyond `sshd`.

This suits machines that sleep or drop off the network, such as a laptop or a handheld: the session, its history and the agent process stay on the hub, and the target only has to be reachable while a command or edit runs.

How it differs from a node:

| | Node on the machine | Remote target |
|---|---|---|
| Where the agent runs | On the machine | On the hub |
| What the machine needs | `tether-node` (installed by the hub) and a signed-in agent CLI | `sshd` and a POSIX shell |
| If the machine goes offline | Its sessions go offline with it | Sessions stay on the hub; tool calls fail until it returns |

## Requirements

- **Agent**: any. Claude Code and Antigravity get tools that act on the target. Codex, OpenCode and Copilot work over SSH by following instructions (see [Agents without remote tools](#agents-without-remote-tools)). An Antigravity session runs as a custom agent Tether writes into its scratch directory (`.agents/agents/tether-remote.md`), which has none of Antigravity's own file and shell tools, only the target's.
- **On the hub machine**, as the user the hub runs as:
  - the agent's CLI (`claude` or `agy`) installed and signed in;
  - an SSH key that works without a passphrase prompt (or a running `ssh-agent`), because the node connects with `BatchMode=yes`;
  - a `Host` entry for the target in `~/.ssh/config`, with the target's host key already accepted.
- **On the target**: `sshd` with the `sftp` subsystem enabled (the default), and your public key in `~/.ssh/authorized_keys`.

## Set up a target

On the hub machine, as the hub's user:

```bash
ssh-keygen -t ed25519 -f ~/.ssh/tether_targets -N ''
ssh-copy-id -i ~/.ssh/tether_targets.pub me@laptop.example
cat >> ~/.ssh/config <<'CONF'
Host laptop
    HostName laptop.example
    User me
    IdentityFile ~/.ssh/tether_targets
CONF
ssh laptop true     # accept the host key once
```

Then add the workspace in the Web or Desktop client:

1. In the sidebar, click **Add workspace** on the hub's own machine.
2. Under **Machine**, pick the host from the list of your `~/.ssh/config` aliases. The dialog browses its home directory over SSH. You can also click **Edit path** (`⌘/Ctrl+L`) and type an alias or `user@host` with a path, such as `laptop:~` or `laptop:/srv/project`. If the host already runs its own Tether node, the dialog says so: add the workspace on that node instead, so agents run on the machine itself.
3. Pick the directory and start a session in it. Agents without remote tools are labelled as working over SSH.

A remote workspace shows its host as a chip next to its name in the sidebar, the session header and the new-session picker; its tooltip and **Copy path** give `host:/path`. The node checks each host every 30 seconds. While a host can't be reached, the chip turns grey and the session shows one banner with the SSH error; the session is kept, and its tools fail until the host is back.

The agent is told which host and directory it works in, and reads the project's `CLAUDE.md` or `AGENTS.md` from the target. Approvals work as usual: shell commands and edits on the target ask for permission according to the session's permission mode.

## What works today

| Feature | Remote workspace |
|---|---|
| Sessions, approvals, history, notifications | Yes |
| Agent shell commands, background jobs, file reads and edits, search | Yes, on the target |
| Files, Git and review panes, file and content search | Yes, over SSH and SFTP |
| Terminal | Yes: a login shell on the target. When the target has `tmux`, the shell runs in it and the terminal connects again after a dropped connection, with the shell and what runs in it intact; without `tmux` a dropped connection ends it. Closing the terminal ends the `tmux` session |
| Agent terminal (the agent's own interface in a terminal) | Claude Code: it runs on the hub, in a scratch directory kept per workspace, with the same remote tools as its sessions |
| Scripts from the repository's `.tether/scripts.json` | Yes, read from the target and run in its terminal |
| Ports, preview and browser panes | Yes: dev servers started from the workspace's directory on the target are listed as `host:port` and forwarded to a loopback port of the hub's node (`ssh -L`, the same port number when it is free), so preview, the browser pane and Desktop port forwarding reach them. Stopping one stops it on the target. The target needs `ss` (Linux) or `lsof` (macOS) |
| Git worktrees and delegation into a worktree | Yes: the worktree is made on the target, beside the checkout (`<repo>.worktrees/<branch>`), and the agent works in it |
| Adding the workspace from Android | No (Android can't add workspaces); using it works, with the host, the "over SSH" label and the unreachable banner |
| Open in an editor (VS Code and the like) | No: the button is hidden for remote workspaces |

## Agents without remote tools

Codex, OpenCode and Copilot have no tools that act on the target yet. Their sessions run in a scratch directory on the hub's node that holds an `AGENTS.md` naming the host and directory, and a `remote` helper:

- `./remote '<command>'` runs a shell command on the target, in the project, over one shared SSH connection;
- `./remote --pull PATH` copies a file to `files/PATH` in the scratch directory, where the agent edits it with its own tools, and `./remote --push PATH` copies it back.

Codex's workspace sandbox is given network access so that `ssh` works. This mode is weaker than remote tools: it relies on the agent following the instructions, edits go through copies or the shell, and approvals see only shell commands, so they can't tell reading from writing. The workspace's panes (files, Git, review, terminal, ports) work the same for every agent.

## Machines behind a VPN or NAT

If the hub can't reach the target directly but the target can make outgoing connections, let the target open a reverse SSH tunnel to the hub machine:

```
target ──ssh -R──▶ hub machine (port 2223 on its loopback → target:22)
hub    ──ssh──▶ localhost:2223 → target's sshd     (an ordinary remote target)
```

1. **On the hub machine**, create a user that can do nothing but hold that port open. Its `~/.ssh/authorized_keys` line:

   ```
   restrict,port-forwarding,permitlisten="localhost:2223" ssh-ed25519 AAAA… tunnel
   ```

2. **On the target**, keep the tunnel up, for example with `autossh` from a systemd user service or a `@reboot` cron job:

   ```bash
   autossh -M 0 -N -o ServerAliveInterval=30 -o ExitOnForwardFailure=yes \
     -R 2223:localhost:22 tunnel@hub.example
   ```

3. **On the hub machine**, point the host alias at the tunnel:

   ```
   Host lab
       HostName localhost
       Port 2223
       User me
       IdentityFile ~/.ssh/tether_targets
       HostKeyAlias lab
   ```

Check your organisation's rules before tunnelling out of its network.

## Shared accounts

A target can be an account that other people also use. Only the commands and edits reach that account; the agent's sign-in stays on the hub. Keep in mind:

- Anyone else on the account can read and change your files, see and stop the agent's processes, and remove your key. Work in your own directory and keep secrets out of it.
- The agent's commands run with the account's full rights. Prefer plan mode or approving each action over auto-accept.

## See also

- [Hub-run agents design](../hub-agents.md): how the target layer, the MCP tool server and the Claude driver fit together, and what is planned next.
- [Network Topology](Network-Topology.md) for nodes, reverse nodes and entries.
