# 插件

> 🌐 [English](Plugins.md) · **简体中文**

插件用来扩展节点的能力。它是机器上一个带 `plugin.json` 的目录，可以给智能体加工具、加技能，或者运行一个服务：一个由节点保持运行的独立程序，它能像客户端一样调用节点 API。

## 安装与启用

1. 把插件目录复制到机器上的 `~/.tether/node/plugins/<id>/`。带程序的插件（MCP 服务器或服务）需要为这台机器编译好程序，见插件自己的 README。
2. 打开 **设置 → 插件**，点 **刷新**，插件会列在这台机器下面。
3. 打开开关并填写设置。标为必填的设置没有值时，插件什么也不做。

页面顶部的 **Hub 默认配置（所有节点）** 会为所有装了该插件的机器启用它、设好它的值；单台机器的设置会覆盖默认值。hub 不能安装插件，插件得先放到机器上。

每个插件上的标签说明它提供什么（**MCP**、**Skill**、**服务**）。对于服务，页面会列出它可以调用的节点 API；如果它的程序一直退出，会显示 **服务失败** 和原因。

## 插件能提供什么

| | 作用 | 何时运行 |
|---|---|---|
| `mcp` | 加进新会话智能体的 MCP 服务器 | 智能体调用它的工具时 |
| `skill` | 写进 `~/.claude/skills/<id>` 和 `~/.agents/skills/<id>` 的 `SKILL.md` | 智能体读取时 |
| `service` | 插件启用期间节点一直保持运行的程序 | 一直运行；能看到所有事件、调用节点 API |

服务在其声明的 `permissions` 范围内可以做节点 API 允许的任何事：观察会话并作出反应、发消息、开会话、读文件等。目前它还不能在节点动作之前介入（例如决定一次审批），也不能添加自己的界面。

## 用量上限后自动续跑

Tether 自带 `plugins/auto-resume`。当某一轮因为智能体账号的用量上限而停止时，会话的输入框上方会显示 **已达用量上限 · 2h 14m 后重置**。启用这个插件后，节点会在上限重置时给该会话发一条消息，智能体就会接着干。

它支持会告知重置时间的 Claude Code 和 Codex。设置：

| 设置 | 默认值 | |
|---|---|---|
| Message | `Continue where you left off.` | 发给会话的内容 |
| Delay after reset (s) | `60` | 重置时间过后再等多久才发送 |
| Retry without a reset time (min) | `30` | 智能体没说何时重置，或者续跑后马上又撞上限时，等这么久再试。设为 `0` 则不再重试 |

它作用于这台机器上的所有会话。如果你在重置前自己发了消息，插件会放弃对该会话的续跑。编译方法：

```bash
cd plugins/auto-resume
go build -o auto-resume .     # Windows 上为 auto-resume.exe
mkdir -p ~/.tether/node/plugins/auto-resume
cp auto-resume plugin.json ~/.tether/node/plugins/auto-resume/
```

## 编写插件

`plugin.json`：

```json
{
  "id": "my-plugin",
  "title": "My plugin",
  "version": "0.1.0",
  "description": "它做什么，显示在设置里。",
  "service": { "command": "./my-plugin", "args": [], "env": {} },
  "permissions": ["EventService/Watch", "SessionService/SendMessage"],
  "mcp": { "name": "my-plugin", "command": "./my-plugin", "args": ["mcp"] },
  "skill": "SKILL.md",
  "settings": [
    { "key": "token", "env": "MY_TOKEN", "label": "API token", "type": "secret", "required": true }
  ]
}
```

- `command` 相对于插件目录，或者是在 `PATH` 上查找的程序名。Windows 上需要时会补上 `.exe`。
- `settings` 的类型有 `string`、`url`、`secret`、`number`、`boolean` 和 `select`（配 `options`）。每个值通过它的 `env` 变量传给 MCP 服务器和服务。
- `permissions` 列出 `tether.node.v1` 的过程，写成 `Service`（整个服务）或 `Service/Method`。名字不存在，或者是任何插件都不能拥有的过程（`SystemService/Shutdown`、`OpenControlBridge`、`SyncRoster`、`InstallBuild`），插件会被标为出错，不会运行。

### 服务的环境变量

| 变量 | |
|---|---|
| `TETHER_PLUGIN_SOCKET` | 供插件使用的节点 API 的 unix socket（不带 TLS 的 HTTP/2） |
| `TETHER_PLUGIN_TOKEN` | 每个请求都要放在 `X-Tether-Plugin-Token` 头里。服务每次启动都会换新，插件停用后立即失效 |
| `TETHER_PLUGIN_ID` | 插件的 id |
| `TETHER_PLUGIN_DATA` | `~/.tether/node/plugin-data/<id>`，放插件自己的文件，也是它的工作目录 |

服务退出后节点会重启它，起初等 1 秒，最长等 1 分钟。停止时节点发 SIGTERM（Windows 上直接结束进程），5 秒后强杀。服务的输出写进节点日志。

用 Go 编写时，`github.com/kheesu/tether/server/plugin` 负责连接：

```go
client, err := plugin.Connect()
sessions := nodev1connect.NewSessionServiceClient(client)
events := nodev1connect.NewEventServiceClient(client)
```

其他语言可以在这个 socket 上使用任意 Connect 或 gRPC 客户端。`plugins/auto-resume` 是一个完整的例子：它打开 `EventService.Watch`，在事件流发出 hello 后先列一次会话（这样不会漏掉它不在线期间的变化），之后跟踪 `SessionChanged` 事件。
