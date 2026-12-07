# 项目现状与路线图

> 🌐 [English](Roadmap.md) · **简体中文**

本页如实说明 Tether 目前已经能用的功能、现阶段存在哪些已知限制，以及接下来可能推进的方向，方便你在上手、部署或参与贡献前做判断。

---

## 目前已经能用的功能

Tether 已用于日常多机编码智能体协作，以下能力均已实现并配有自动化测试：

- **Hub 与多平台节点管理**：一台 Hub（`tether-hub`）统一管理本机节点、OpenSSH 远端节点、本机与远端 Windows 上的 WSL 分发、经 SSH 接入的 Windows 原生主机，以及 NAT 后主动连回的反向节点；支持节点程序不可变版本化安装与自动升级（正式版只升不降），以及实时主机监控（CPU、内存、网络、磁盘）。
- **五种内置智能体接入**：Claude Code（`stream-json` 控制协议）、Codex（`codex app-server`），以及走 ACP 的 Antigravity、OpenCode、GitHub Copilot。模型、思考力度、Fast 和权限模式均从各家 CLI 实时探测，并支持在持久化终端里打开任意智能体的原版交互界面。
- **三端实时同步客户端**：
  - **Web（浏览器）**：零安装完整工作台，HTTPS 下使用 WebAuthn passkey 登录。
  - **桌面端（MyGo）**：原生窗口内嵌同一份 Web 界面，P-256 设备密钥登录、多入口自动切换、系统托盘与原生通知、本地端口转发预览，并内置 **本机独立端点**（进程内跑 Hub 与本机节点，免部署单机体验）。
  - **安卓端（Kotlin + Compose）**：指纹/锁屏硬件密钥登录、多入口自动切换、不依赖 Google 推送服务（GMS）的前台服务保活、通知栏直接批准/拒绝、对话/排队/插话、讨论室、分叉与导入、只读文件与 Diff 查看、触控页面批注、机器监控与用量统计。
- **工程工作台与审阅**：基于 `tmux` 的持久化终端（Windows 使用 ConPTY）、文件浏览与编辑、Git Diff/暂存/提交/推送、按会话隔离的 Git Worktree 与提交图、独立于 `git stage` 的逐块审阅基线、Monaco IDE 模式、最多 4 块多会话分屏、开发服务器端口自动发现、无头 Chromium 预览与可视化页面批注、Token 用量与账号额度统计。
- **多智能体协作**：
  - **跨节点委派**：智能体通过内置 CLI 或 MCP server 向本机或其他在线节点派生子会话，独立 Worktree 并行干活，完成后自动回报父会话。
  - **脚本化讨论室**：内置五种讨论模式（`committee`、`oxford`、`review`、`knockout`、`moderated`），支持用 Starlark 自定义讨论流程、dry-run 校验、可视化讨论树与房间内审批冒泡。
- **运维与多入口容灾**：多台入口共享加密签名名册、会话票据跨入口通用、客户端自动故障切换、`tether-hub backup`/`restore`（age 加密备份）、`deploy/` 下的 `launchd`/`systemd` 服务模板，以及所有入口离线时直连节点本地 socket 的 `tether-node admin` 应急命令行。

---

## 已知限制

在把 Tether 投入日常或自托管使用前，可以先了解以下现状与边界：

- **界面语言**：界面默认是英文，Web 和桌面端可在 **设置 → 通用 → 语言** 切换到中文，安卓在 **设置 → 语言**。Hub 和节点的提示语言由 `TETHER_LANG` 决定（`en` 或 `zh`）。
- **Hub 预编译发行包**：包含 `tether-hub`、`tether-node` 和 `dist/` 的 Hub 压缩包（`tether_<版本>_<系统>_<架构>.tar.gz`，覆盖 `linux/amd64`、`linux/arm64`、`darwin/arm64`、`darwin/amd64`）随每个 GitHub Release 发布，和桌面端安装包、安卓 APK 放在一起。
- **桌面端安装包平台与签名范围**：CI 自动构建 macOS Apple Silicon（`darwin/arm64` `.dmg`）、Windows `x64`（`*-setup-*.exe`）和 Linux `x64`（`.deb`、`.rpm`、`.tar.gz`、`install.sh`）安装包；目前不预构建 Intel Mac 和 Linux `arm64` 桌面安装包，且 macOS / Windows 安装包未做商业代码签名与公证（首次打开会触发系统安全提示）。
- **安卓端分发渠道与功能边界**：安卓 APK（`tether_<版本>_android.apk`，要求 Android 12+ / API 31+）仅在 GitHub Releases 直接分发，未上架 Google Play 或 F-Droid。移动端侧重随时监控、对话插话、审批、讨论室和只读查看文件/Diff；交互式终端、IDE 模式、会话回滚与审阅基线仅在 Web 和桌面端提供（完整三端对比见 [日常使用](Daily-Use-zh.md)）。
- **单人维护**：项目目前由作者一人在业余时间维护，issue 响应、Bug 修复和 PR 评审均尽力而为，不承诺商业级 SLA。
- **上游智能体 CLI 协议变动风险**：Tether 直接驱动外部智能体 CLI。Claude Code 的 `stream-json` 控制协议并非官方承诺的稳定公开 API，Codex 的 `app-server` 协议演进很快，Antigravity（`agy`）为闭源软件且其 ACP 行为会随版本变化——上游 CLI 升级时，驱动层可能偶发需要跟进适配。
- **大工具输出与外部终端会话实时旁观**：超长工具输出目前仍完整存放在时间线 item 里，尚未实现按引用延迟拉取；对在 Tether 外部终端直接发起的 CLI 会话，目前仅支持一次性导入接管，不支持实时旁观。

---

## 接下来可能做的

以下方向均来自仓库中文设计文档（`docs/tech-route.md` §10、§12、§13 与 `docs/decentralization.md`）中明确规划或预留的内容，按实际需求与贡献情况推进，不设固定排期。

### 近期方向

- **界面国际化（i18n）**：为 Web、桌面端和安卓端补充英文界面文案与语言切换能力。
- **持续跟进上游智能体协议**：配合录制 fixture 回放测试维护 `claude`、`codex`、`acp` 驱动；若 Claude Code 的 `stream-json` 控制协议发生不兼容变化，预留了切换至 `claude-agent-acp`（ACP）的备选路径。
- **大负载时间线优化**：将超长工具输出改为按引用按需拉取，减轻事件流与首屏同步体积。
- **外部 CLI 会话实时旁观**：在现有一次性“导入本机会话”的基础上，补齐对终端原生会话的实时只读旁观。

### 远期与预留扩展点

代码里为以下方向保留了扩展边界，但按“有真实需求再加复杂度”的原则暂缓实现（详见中文设计文档 `docs/tech-route.md` §10 与 `docs/decentralization.md` §2.3）：

- **更多智能体驱动**：基于 `driver.Driver` 扩展更多编码智能体或专用驱动。
- **盲中继（Blind Relay）**：让位于 NAT 后的入口在不依赖 Tailscale、Cloudflare Tunnel 或公网 VPS 时也能被节点和原生客户端连上。
- **更多通知与终端后端**：扩展通知渠道（如 ntfy、webhook、FCM）以及其他终端复用器（如 `zellij`）。
- **更强的安全与隔离选项**：原生客户端端到端加密、节点侧更细粒度的权限隔离。

如果你对其中某项感兴趣——尤其是界面国际化或智能体驱动兼容——欢迎先看 [参与贡献](Contributing-zh.md)，开个 issue 沟通后再提 PR。
