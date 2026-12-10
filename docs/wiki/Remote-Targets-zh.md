# 远程目标

> 🌐 [English](Remote-Targets.md) · **简体中文**

远程目标让智能体跑在 hub 所在的机器上，读写的文件和执行的命令却在另一台机器上。智能体 CLI 只需在 hub 上安装、登录一次；它的命令和文件修改经 SSH 发到目标机器，目标机器上除了 `sshd` 什么都不用装。

适合会休眠或经常断网的机器（笔记本、掌机）：会话、历史和智能体进程都留在 hub 上，目标机器只在执行命令或改文件的那一刻需要在线。

和节点的区别：

| | 机器上跑节点 | 远程目标 |
|---|---|---|
| 智能体在哪跑 | 那台机器上 | hub 上 |
| 机器上需要什么 | `tether-node`（由 hub 安装）和登录好的智能体 CLI | `sshd` 和 POSIX shell |
| 机器离线时 | 它的会话跟着离线 | 会话仍在 hub 上，工具调用失败，直到机器回来 |

## 要求

- **智能体**：任意。Claude Code 和 Antigravity 获得直接作用于目标机器的工具；Codex、OpenCode 和 Copilot 按说明经 SSH 工作（见[没有远程工具的智能体](#没有远程工具的智能体)）。Antigravity 会话以 Tether 写入其临时目录的自定义智能体（`.agents/agents/tether-remote.md`）运行，它没有 Antigravity 自带的文件和 shell 工具，只有目标机器的工具。
- **hub 机器上**，以运行 hub 的用户身份：
  - 装好并登录智能体的 CLI（`claude` 或 `agy`）；
  - 一把不用输口令的 SSH 密钥（或运行中的 `ssh-agent`），节点以 `BatchMode=yes` 连接；
  - `~/.ssh/config` 里为目标写好 `Host` 条目，并且已经接受过目标的主机密钥。
- **目标机器上**：开启 `sftp` 子系统的 `sshd`（默认就开），`~/.ssh/authorized_keys` 里有你的公钥。

## 配置目标

在 hub 机器上，以 hub 的用户身份：

```bash
ssh-keygen -t ed25519 -f ~/.ssh/tether_targets -N ''
ssh-copy-id -i ~/.ssh/tether_targets.pub me@laptop.example
cat >> ~/.ssh/config <<'CONF'
Host laptop
    HostName laptop.example
    User me
    IdentityFile ~/.ssh/tether_targets
CONF
ssh laptop true     # 接受一次主机密钥
```

然后在 Web 或桌面端添加工作区：

1. 在侧栏里 hub 本机下点 **添加工作区**。
2. 在 **机器** 中从 `~/.ssh/config` 的主机别名列表里选主机，对话框会经 SSH 浏览它的主目录。也可以点 **编辑路径**（`⌘/Ctrl+L`），输入别名或 `user@host` 加路径，例如 `laptop:~` 或 `laptop:/srv/project`。如果该主机已经运行着自己的 Tether 节点，对话框会提示：请改为在那个节点上添加工作区，让智能体在那台机器上运行。
3. 选中目录，在里面开一个会话。没有远程工具的智能体会标注为经 SSH 工作。

远程工作区在侧栏、会话标题栏和新建会话的选择器里，名称旁会显示主机标签；提示和 **复制路径** 给出 `主机:/路径`。节点每 30 秒检查一次各主机。主机无法连接时，标签变灰，会话显示一条带 SSH 错误的横幅；会话会保留，在主机恢复之前，它的工具调用会失败。

智能体会被告知它工作在哪台主机、哪个目录，并读取目标机器上项目的 `CLAUDE.md` 或 `AGENTS.md`。批准照常进行：目标上的命令和修改按会话的权限模式请求批准。

## 目前支持的功能

| 功能 | 远程工作区 |
|---|---|
| 会话、批准、历史、通知 | 支持 |
| 智能体的命令、后台任务、读写文件、搜索 | 支持，在目标机器上执行 |
| 文件、Git 和审阅面板，文件与内容搜索 | 支持，经 SSH 和 SFTP |
| 终端 | 支持：目标机器上的登录 shell。目标机器装有 `tmux` 时 shell 跑在其中，连接断开后终端会自动重连，shell 和其中运行的程序都保留；没有 `tmux` 时连接断开终端即结束。关闭终端会结束对应的 `tmux` 会话 |
| 智能体终端（在终端中打开智能体自己的界面） | Claude Code：在 hub 上运行，使用按工作区保留的临时目录，工具与其会话相同，作用于目标机器 |
| 仓库 `.tether/scripts.json` 中的脚本 | 支持，从目标机器读取，并在其终端中运行 |
| 端口、预览和浏览器面板 | 支持：在目标机器上从工作区目录启动的开发服务器以 `主机:端口` 列出，并经 `ssh -L` 转发到 hub 节点的回环端口（端口空闲时号码不变），预览、浏览器面板和桌面端端口转发都能访问。停止服务会在目标机器上执行。目标机器需要 `ss`（Linux）或 `lsof`（macOS） |
| Git worktree 及委派到 worktree | 支持：worktree 建在目标机器上、仓库旁边（`<仓库>.worktrees/<分支>`），智能体在其中工作 |
| 从安卓添加工作区 | 不支持（安卓不能添加工作区），可以使用，并显示主机、“经 SSH”标注和无法连接的横幅 |
| 在编辑器中打开（VS Code 等） | 不支持：远程工作区不显示该按钮 |

## 没有远程工具的智能体

Codex、OpenCode 和 Copilot 暂时没有直接作用于目标机器的工具。它们的会话运行在 hub 节点上的临时目录里，目录中有一份写明主机和目录的 `AGENTS.md`，以及一个 `remote` 辅助脚本：

- `./remote '<命令>'` 经一条共享的 SSH 连接，在目标机器的项目目录中运行 shell 命令；
- `./remote --pull 路径` 把文件复制到临时目录的 `files/路径`，智能体用自己的工具编辑，`./remote --push 路径` 再复制回去。

Codex 的工作区沙箱会获得网络访问权限，以便运行 `ssh`。这种方式不如远程工具：它依赖智能体遵循说明，修改通过副本或 shell 完成，批准只能看到 shell 命令，无法区分读取和写入。工作区的面板（文件、Git、审阅、终端、端口）对所有智能体都一样可用。

## 在 VPN 或 NAT 后面的机器

如果 hub 连不到目标，但目标能向外连接，可以让目标向 hub 机器开一条反向 SSH 隧道：

```
目标 ──ssh -R──▶ hub 机器（其回环地址的 2223 端口 → 目标:22）
hub  ──ssh──▶ localhost:2223 → 目标的 sshd     （普通的远程目标）
```

1. **在 hub 机器上**建一个只能占住这个端口的用户，它的 `~/.ssh/authorized_keys` 写：

   ```
   restrict,port-forwarding,permitlisten="localhost:2223" ssh-ed25519 AAAA… tunnel
   ```

2. **在目标机器上**保持隧道常开，例如用 systemd 用户服务或 `@reboot` cron 运行 `autossh`：

   ```bash
   autossh -M 0 -N -o ServerAliveInterval=30 -o ExitOnForwardFailure=yes \
     -R 2223:localhost:22 tunnel@hub.example
   ```

3. **在 hub 机器上**让主机别名指向隧道：

   ```
   Host lab
       HostName localhost
       Port 2223
       User me
       IdentityFile ~/.ssh/tether_targets
       HostKeyAlias lab
   ```

从机构网络往外开隧道前，先确认其规定是否允许。

## 共享账号

目标可以是多人共用的账号。到达那个账号的只有命令和文件修改，智能体的登录凭据留在 hub 上。但要注意：

- 账号上的其他人能读写你的文件、查看和结束智能体的进程、删掉你的公钥。在自己的目录里工作，不要放机密。
- 智能体的命令拥有该账号的全部权限，优先用计划模式或逐条批准，不要自动放行。

## 另见

- [Hub 运行智能体的设计](../hub-agents.md)（英文）：目标层、MCP 工具服务和 Claude 驱动如何配合，以及后续计划。
- [网络拓扑与数据路径](Network-Topology-zh.md)：节点、反向节点和入口。
