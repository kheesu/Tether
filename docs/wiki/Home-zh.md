# Tether Wiki

> 🌐 [English](Home.md) · **简体中文**

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../assets/logo-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="../assets/logo-light.svg" />
    <img alt="Tether Logo" src="../assets/logo-light.svg" width="80" />
  </picture>
</p>

Tether 是一套自托管的多机编码智能体工作台。一台常开的机器跑 Hub（`tether-hub`），你的电脑、云服务器、WSL 和 Windows 主机各跑一个节点（`tether-node`）；Claude Code、Codex、Antigravity、OpenCode、GitHub Copilot 等智能体在各自节点上干活，你用浏览器、桌面端或安卓手机随时统一指挥，各端实时同步。

Tether 是 [Trizano](https://github.com/1molchuan/Trizano) 的分支，新增了[远程目标](Remote-Targets-zh.md)：智能体也可以跑在 hub 上，经 SSH 在另一台机器上工作，那台机器上什么都不用装。

![Tether 系统架构](../assets/arch-zh.svg)

## 按读者角色导航

| 你现在的角色 / 目标 | 推荐阅读 |
|---|---|
| **第一次体验（5 分钟上手）** | 先看 [快速开始](Getting-Started-zh.md) 选路启动并发出第一个任务；再看 [核心概念](Concepts-zh.md) 弄清 Hub、节点、工作区和会话之间的关系。 |
| **每天高频使用** | [日常使用](Daily-Use-zh.md) 讲时间线、排队插话、批准、终端、审阅、IDE 模式、网页批注、三端差异与快捷键速查；遇到问题先翻 [常见问题与排错](FAQ-zh.md)。 |
| **自托管部署与多机运维** | [部署与运维](Deployment-zh.md) 讲安装、常驻服务、HTTPS、加节点、备份与升级；[网络拓扑与数据路径](Network-Topology-zh.md) 画清每条连接；[多入口与容灾](Multi-Entry-zh.md) 讲主备入口自动接班；[安全模型](Security-zh.md) 讲清楚防什么、不防什么。 |
| **了解项目现状** | 看 [项目现状与路线图](Roadmap-zh.md)，了解当前已经能用的功能、已知限制（如界面语言、安装包范围与维护现状）以及后续计划。 |
| **参与贡献与二次开发** | 先看 [参与贡献](Contributing-zh.md) 了解提 issue、提交约定、工程原则与 AGPL-3.0 协议，再配合 [开发指南](Development-zh.md) 与下方架构索引读代码。 |

## 架构与源码索引

- **整体结构**：[架构总览](Architecture-zh.md)、[事件同步](Event-Sync-zh.md)
- **节点端**：[节点内部机制](Node-Internals-zh.md)、[节点工作台服务](Node-Services-zh.md)、[插件](Plugins-zh.md)
- **智能体**：[智能体驱动](Agent-Drivers-zh.md)、[多智能体编排](Orchestration-zh.md)、[讨论室](Discussion-Rooms-zh.md)
- **客户端与开发**：[客户端实现](Client-Internals-zh.md)、[开发指南](Development-zh.md)
- **项目与社区**：[参与贡献](Contributing-zh.md)、[项目现状与路线图](Roadmap-zh.md)

## 其他文档

仓库 `docs/` 目录里还保留了中文专题设计文档（`docs/tech-route.md`、`docs/decentralization.md`、`docs/decentralization-spec.md`、`docs/discussion-modes.md`、`docs/ide.md` 等）。Wiki 讲「现在是什么样、怎么用」，设计文档讲「为什么这样设计」；两者冲突时以代码和 Wiki 为准。

Wiki 源文件在仓库 `docs/wiki/` 下，随代码一起评审，修改文档的流程见 [参与贡献](Contributing-zh.md)。
