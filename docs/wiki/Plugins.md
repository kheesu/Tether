# Plugins

> 🌐 **English** · [简体中文](Plugins-zh.md)

A plugin adds to what a node does. It's a folder on the machine with a `plugin.json`, and it can give agents new tools, add a skill, or run a service: a program of its own that the node keeps running and that can use the node's API much like a client does.

## Install and enable a plugin

1. Copy the plugin's folder into `~/.tether/node/plugins/<id>/` on the machine. A plugin with a program (an MCP server or a service) needs that program built for the machine; see the plugin's README.
2. Open **Settings → Plugins** and press **Refresh**. The plugin is listed under the machine.
3. Turn it on and fill in its settings. Settings marked as required must have a value before the plugin does anything.

**Hub defaults (all nodes)** at the top of the page turn a plugin on, and set its values, for every machine that has it installed. A machine's own settings override them. The hub can't install a plugin: it has to be on the machine first.

Badges on each plugin show what it provides (**MCP**, **Skill**, **Service**). For a service, the page lists the node API calls it may make, and shows **Service failed** with the reason if its program keeps exiting.

## What a plugin can provide

| | What it does | When it runs |
|---|---|---|
| `mcp` | An MCP server added to new sessions' agents | When the agent calls one of its tools |
| `skill` | A `SKILL.md` written into `~/.claude/skills/<id>` and `~/.agents/skills/<id>` | When the agent reads it |
| `service` | A program the node keeps running while the plugin is on | All the time; it sees every event and calls the node API |

A service can do anything the node API allows, within the `permissions` it declares: watch sessions and react to them, send messages, start sessions, read files, and so on. It can't yet step in before the node acts (for example to decide an approval), and it can't add its own UI.

## Auto-resume after usage limits

`plugins/auto-resume` ships with Tether. When a turn stops because the agent account's usage limit was reached, the session shows **Usage limit reached · resets in 2h 14m** above the message box. With the plugin on, the node sends that session a message once the limit resets, and the agent carries on.

It works with Claude Code and Codex, which tell when a limit resets. Settings:

| Setting | Default | |
|---|---|---|
| Message | `Continue where you left off.` | What the session is sent |
| Delay after reset (s) | `60` | Wait after the reset time before sending |
| Retry without a reset time (min) | `30` | When the agent didn't say when its limit resets, or the limit was still reached right after a resume, wait this long before trying again. `0` turns this off |

It applies to every session on the machine. If you send a message yourself before the reset, the plugin drops its resume for that session. Build it with:

```bash
cd plugins/auto-resume
go build -o auto-resume .     # auto-resume.exe on Windows
mkdir -p ~/.tether/node/plugins/auto-resume
cp auto-resume plugin.json ~/.tether/node/plugins/auto-resume/
```

## Writing a plugin

`plugin.json`:

```json
{
  "id": "my-plugin",
  "title": "My plugin",
  "version": "0.1.0",
  "description": "What it does, shown in Settings.",
  "service": { "command": "./my-plugin", "args": [], "env": {} },
  "permissions": ["EventService/Watch", "SessionService/SendMessage"],
  "mcp": { "name": "my-plugin", "command": "./my-plugin", "args": ["mcp"] },
  "skill": "SKILL.md",
  "settings": [
    { "key": "token", "env": "MY_TOKEN", "label": "API token", "type": "secret", "required": true }
  ]
}
```

- `command` is relative to the plugin's folder, or a name looked up on `PATH`. On Windows `.exe` is added when needed.
- `settings` types are `string`, `url`, `secret`, `number`, `boolean` and `select` (with `options`). Each value reaches the MCP server and the service in its `env` variable.
- `permissions` names `tether.node.v1` procedures as `Service` (every method) or `Service/Method`. A name that doesn't exist, or one no plugin may have (`SystemService/Shutdown`, `OpenControlBridge`, `SyncRoster`, `InstallBuild`), marks the plugin as broken and it doesn't run.

### The service's environment

| Variable | |
|---|---|
| `TETHER_PLUGIN_SOCKET` | Unix socket of the node API for plugins (HTTP/2 without TLS) |
| `TETHER_PLUGIN_TOKEN` | Send it in the `X-Tether-Plugin-Token` header of every request. It changes each time the service starts and stops working when the plugin is turned off |
| `TETHER_PLUGIN_ID` | The plugin's id |
| `TETHER_PLUGIN_DATA` | `~/.tether/node/plugin-data/<id>`, for the plugin's own files; also its working directory |

The node restarts a service that exits, waiting 1 second at first and up to a minute. To stop it, the node sends SIGTERM (on Windows it ends the process) and kills it after 5 seconds. What the service prints goes into the node's log.

In Go, `github.com/kheesu/tether/server/plugin` does the connecting:

```go
client, err := plugin.Connect()
sessions := nodev1connect.NewSessionServiceClient(client)
events := nodev1connect.NewEventServiceClient(client)
```

Other languages use any Connect or gRPC client over the socket. `plugins/auto-resume` is a complete example: it opens `EventService.Watch`, lists sessions once the stream says hello (so it misses nothing while it was away), and follows `SessionChanged` events after that.
