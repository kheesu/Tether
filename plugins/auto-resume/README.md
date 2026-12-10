# `auto-resume` plugin

A Tether service plugin: when a session's turn fails because the agent account's usage limit was reached (Claude Code, Codex), it sends the session a message once the limit resets, so the agent carries on.

```bash
cd plugins/auto-resume
go build -o auto-resume .     # auto-resume.exe on Windows
mkdir -p ~/.tether/node/plugins/auto-resume
cp auto-resume plugin.json ~/.tether/node/plugins/auto-resume/
```

Then turn it on in **Settings → Plugins**. Its settings, and how service plugins work, are described in [docs/wiki/Plugins.md](../../docs/wiki/Plugins.md).

The service only needs `EventService/Watch`, `SessionService/ListSessions` and `SessionService/SendMessage`. It keeps no state of its own: what to resume comes from each session's `usage_limit`, so it picks up where it was after a restart.

`go test ./...` here runs the scheduler's tests; `server/hub/plugin_e2e_test.go` builds this plugin and checks that it resumes a session through a real node.
