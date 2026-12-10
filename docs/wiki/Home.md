# Tether Wiki

> 🌐 **English** · [简体中文](Home-zh.md)

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../assets/logo-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="../assets/logo-light.svg" />
    <img alt="Tether Logo" src="../assets/logo-light.svg" width="80" />
  </picture>
</p>

Tether is a self-hosted workbench for running coding agents across multiple machines. One always-on host runs the Hub (`tether-hub`), while each workstation, cloud VM, WSL distro, and Windows host runs a Node (`tether-node`). Agents such as Claude Code, Codex, Antigravity, OpenCode, and GitHub Copilot execute directly on their respective Nodes, and you control them from a browser, desktop app, or Android phone with real-time sync across every client.

Tether is a fork of [Trizano](https://github.com/1molchuan/Trizano). It adds [Remote Targets](Remote-Targets.md): an agent can also run on the hub and work on another machine over SSH, with nothing installed there.

![Tether System Architecture](../assets/arch-en.svg)

## Where to Start (By Role)

| Reader Role | Recommended Reading |
|---|---|
| **First-time user (5 minutes)** | Follow [Getting Started](Getting-Started.md) to pick a setup path and send your first task, then read [Core Concepts](Concepts.md) to see how Hubs, Nodes, Workspaces, and Sessions fit together. |
| **Daily user** | [Daily Use](Daily-Use.md) covers the timeline, queuing and steering, approvals, persistent terminals, review diffs, IDE mode, web annotations, client differences, and keyboard shortcuts. Check [FAQ & Troubleshooting](FAQ.md) first when troubleshooting. |
| **Self-hoster & operator** | [Deployment & Operations](Deployment.md) covers release binaries, flags, service templates, HTTPS, adding Nodes, backup/restore, and upgrades; [Network Topology](Network-Topology.md) maps every connection; [Multi-Entry & Failover](Multi-Entry.md) explains active/standby Entries; [Security Model](Security.md) states what is and is not defended. |
| **Evaluating the project** | Read [Project Status & Roadmap](Roadmap.md) for what works today, known limitations (such as current UI language and release packaging), and planned direction. |
| **Contributor & developer** | Start with [Contributing](Contributing.md) for issue guidelines, commit/doc conventions, engineering rules, and AGPL-3.0 licensing, then use [Development Guide](Development.md) and the architecture index below. |

## Architecture & Internals Index

- **System Overview**: [Architecture](Architecture.md), [Event Sync](Event-Sync.md)
- **Node Daemon**: [Node Internals](Node-Internals.md), [Node Services](Node-Services.md), [Plugins](Plugins.md)
- **Agents**: [Agent Drivers](Agent-Drivers.md), [Multi-Agent Orchestration](Orchestration.md), [Discussion Rooms](Discussion-Rooms.md)
- **Clients & Development**: [Client Internals](Client-Internals.md), [Development Guide](Development.md)
- **Project & Community**: [Contributing](Contributing.md), [Project Status & Roadmap](Roadmap.md)

## Other Documentation

Topic-specific design documents (`docs/tech-route.md`, `docs/decentralization.md`, `docs/decentralization-spec.md`, `docs/discussion-modes.md`, `docs/ide.md`, etc.) live in the repository's `docs/` directory and are written in **Chinese**. The Wiki documents how Tether works today and how to use it; design docs capture historical rationale. When the two diverge, the code and the Wiki take precedence.

Wiki source files live under `docs/wiki/` in the repository and are reviewed alongside code changes. See [Contributing](Contributing.md) for how to submit documentation edits.
