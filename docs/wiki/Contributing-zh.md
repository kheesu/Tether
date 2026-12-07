# 参与贡献

> 🌐 [English](Contributing.md) · **简体中文**

欢迎参与 Tether 的开发与文档维护。本页说明如何提 issue、如何在本地构建和测试、如何修改接口契约、项目遵循的工程原则与提交约定，以及文档同步和开源许可规则。完整的工具链清单、Makefile 目标与发版流程见 [开发指南](Development-zh.md)。

---

## 提 Issue 与功能建议

在新建 issue 之前，建议先看一眼 [常见问题与排错](FAQ-zh.md)、[项目现状与路线图](Roadmap-zh.md) 和已有的 GitHub issue，确认是否已有说明或讨论。

- **反馈 Bug**：请附上 Tether 版本（Hub、节点和客户端）、操作系统与 CPU 架构、使用的客户端（Web / 桌面端 / 安卓）、涉及的智能体 CLI 及版本、复现步骤，以及相关日志（`~/.tether/node/node.log`、Hub 的 `launchd`/`systemd` 日志或浏览器控制台报错）。贴日志前请先抹掉私有域名、真实主机名和凭证。
- **功能建议与较大改动**：如果要改 `proto/` 契约、事件同步机制或跨多端的大功能，建议先开 issue 讨论设计和范围，再动手写大 PR。
- **安全漏洞**：请**不要**开公开 issue。请按仓库根目录 `SECURITY.md` 的说明，通过 GitHub 的 Private vulnerability reporting 私下报告；项目的安全边界见 [安全模型](Security-zh.md)。

---

## 本地构建与测试

本地开发需要 Go（`1.27.4`）、Node.js（`24`）、pnpm（`12.23.0`）、`buf`（v2）、`protoc-gen-go` 和 `protoc-gen-connect-go` 在 `PATH` 上；构建安卓另需 JDK 17 与 Android SDK。详细依赖与所有 Makefile 目标见 [开发指南](Development-zh.md)。

```bash
# 安装前端 workspace 依赖（web 与 packages/proto-ts）
pnpm install

# 开两个终端分别启动 Hub + 本机节点（47900）和 Vite 开发服务器（http://localhost:5733）
make dev
make dev-web
```

本地调试网页端时请访问 `http://localhost:5733`（不要用 `127.0.0.1`），否则浏览器会因安全策略拒绝创建 WebAuthn passkey。

### 运行测试

仓库的所有自动化测试都基于 `server/hub/testdata/` 里的假 CLI 和模拟器，不需要真实智能体账号或 API Key。

```bash
# 核心测试集：go vet、GOOS=windows go vet、带临时 sshd 的 go test -race、Web 类型检查
make test
```

`make test` 不包含 Web 单元测试（`vitest`）、MyGo 桌面端测试和安卓测试，改动对应模块时请单独跑：

```bash
# Web 单元测试
pnpm --filter @tether/web test

# MyGo 桌面端（三平台 go vet 与竞态测试）
cd desktop-go && go vet ./... && GOOS=windows go vet ./... && GOOS=darwin go vet ./... && go test -race ./...

# 安卓单元测试（完整契约测试可运行 make android-test，会驱动 bin/tether-hub）
cd android && ./gradlew :app:testDebugUnitTest
```

另外注意两点：

- `make test` 会检查 Windows 交叉编译（`GOOS=windows go vet ./...`）。只能在 Unix 上编译或运行的测试代码请放进 `*_unix_test.go` 并加上 `//go:build !windows`。
- 修改节点端代码（`server/node/` 或 `server/cmd/tether-node`）后，如果要在本地测试节点程序自动替换，记得同步执行 `make dist`（或 `make build`）重建 `bin/dist/*`。

---

## 修改接口契约（`proto/` + `make gen`）

`proto/` 目录（`tether.hub.v1`、`tether.node.v1`、`tether.roster.v1`）是 Hub、节点和三端客户端唯一的接口契约来源。

1. 改接口只改 `proto/` 下的 `.proto` 文件，禁止手改任何生成代码。
2. 运行 `make gen`（依次执行 `buf lint` 和 `buf generate`），重新生成 `server/gen/`（Go + Connect）和 `packages/proto-ts/src/gen/`（TypeScript）。安卓端不提交生成代码，由 Gradle 构建时直接读取 `proto/` 生成。
3. 把 `.proto` 修改与生成产物一起提交。
4. 契约改动必须通过 `buf.yaml` 配置的 `STANDARD` lint 与 `FILE` 级 breaking 检查。

几点契约注意：

- Hub 按 `/nodes/{node}/<procedure>` 原样透传节点请求，不解码消息体，因此给 `tether.node.v1` 新增 RPC 通常不需要改 Hub 路由。
- 协议和持久化层故意保留了旧名 `tether-hub`（proto 包名 `tether.*.v1`、HTTP 头 `X-Tether-*`、Cookie `tether_session`、签名域串 `tether-pair-v1` 等、安卓包名 `io.github.kheesu.tether`、桌面端标识 `io.github.kheesu.tether.desktop`），改动会断开已装客户端或让已有配对失效，不要重命名。

---

## 工程原则

代码评审和实现统一遵循仓库的工程约定（完整背景见中文设计文档 `docs/tech-route.md` §11 和根目录 `CLAUDE.md`）：

- **不写防御性代码**：
  - **只在信任边界校验一次**：在网络入口、鉴权层、资源名解析和 proto 字段约束处做校验；内部代码信任强类型与调用契约，不重复判空，不写“以防万一”的兜底分支。
  - **错误显式冒泡到 UI**：保留 Connect 错误码一路返回给界面，不吞错、不静默降级、不用默认值掩盖缺失。
  - **单一所有者**：每块可变状态只有一个 owner（例如会话 actor goroutine、节点连接监督协程），只通过消息修改，不靠外层到处加锁兜并发。
  - **重试只放在连接层**：SSH 重连、反向节点退避和事件流续传在连接层统一处理并暴露可见状态，业务 RPC 层不藏隐式重试。
- **外部字节进入 proto 前转成合法 UTF-8**：SSH、智能体 CLI、Git、终端 OSC 等外部进程输出写入 proto3 `string` 前统一用 `strings.ToValidUTF8(s, "\uFFFD")` 清理，按字节截断时落在 UTF-8 字符边界上，防止非法字节打断事件流。
- **能力从 CLI 探测，不写死**：模型列表、思考力度、Fast、权限模式都由驱动在运行时从 CLI 探测并按版本缓存，不在前后端硬编码清单。
- **保留扩展接口**：删减或重构功能时保留既有的扩展边界（`driver.Driver`、`nodes.Dialer` 等）。
- **保持 Web 与安卓同步逻辑一致**：`web/src/state/sync.ts`、`timeline.ts` 与安卓的 `state/Store` 实现的是同一套事件同步状态机，改同步逻辑时两边要一起改。

---

## 提交、语言与双语文档约定

- **Commit message**：使用英文 [Conventional Commits](https://www.conventionalcommits.org/) 格式，例如 `feat(approval): ...`、`fix(sync): ...`、`docs(wiki): ...`。
- **代码注释**：使用英文。
- **界面文案与面向用户的错误提示**：用英文写在代码里，中文加到翻译目录，见 [`scripts/i18n/README.md`](../../scripts/i18n/README.md)。仓库 `docs/` 下的架构与专题设计文档是中文文档。
- **双语公开文档同步更新**：
  - Wiki 源文件在 `docs/wiki/`：英文页用默认文件名（`Page-Name.md`），中文页加 `-zh` 后缀（`Page-Name-zh.md`）。改了架构、加了功能或改了用户可见行为时，同步更新中英文两份页面。
  - 页间链接保持同语言互链（英文页链 `Page.md`，中文页链 `Page-zh.md`），图片引用使用 `../assets/<文件名>`。

---

## 开源许可

Tether 采用 **GNU Affero General Public License v3.0（AGPL-3.0）** 开源（见仓库根目录 `LICENSE`）。

- **Inbound = Outbound（无需签署 CLA）**：向本仓库提交 Pull Request 或补丁，即表示你同意自己的贡献同样以 AGPL-3.0 协议授权给项目，不需要额外签署贡献者协议（CLA）。
- **第三方许可保留**：`web/` 中包含 fork 自 `t3code` 的 MIT 许可代码（`web/LICENSE-t3code`），`web/public/fonts/` 下的内置字体各自保留原许可文件，提交代码时请保持这些许可声明完整。
