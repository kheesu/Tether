# 开发指南

> 🌐 [English](Development.md) · **简体中文**

本页整理 Tether 的本地工具链要求、Makefile 目标、测试体系、契约代码生成、工程约定与发版流程，面向参与仓库开发与发布的开发者。整体架构与目录布局见 [架构概览](Architecture-zh.md)。

## 工具链与 PATH

请确保 `go`、`pnpm`、`buf` 以及 `protoc-gen-go`、`protoc-gen-connect-go` 已安装并在你的 `PATH` 中。仓库的 `Makefile` 会在执行目标前自动把常见安装路径 `/usr/local/go/bin`、`$HOME/go/bin` 和 `/opt/node24/bin` 拼到 `PATH` 最前面；如果在终端里直接调用这些命令，请按你的本机安装位置配置好 `PATH`。

| 工具 / 运行时 | 仓库要求 | 来源核实 | 用途 |
|---|---|---|---|
| Go | `1.27.4` | `server/go.mod`、`desktop-go/go.mod` | 构建 hub、节点与 MyGo 桌面端 |
| Node.js | 24 | `.github/workflows/desktop*.yml` | Web 构建、类型检查与 vitest |
| pnpm | `12.23.0` | 根目录 `package.json`（`packageManager`） | 管理 `web` 与 `packages/*` workspace 依赖（见 `pnpm-workspace.yaml`） |
| buf 与 Go protoc 插件 | buf v2、`protoc-gen-go`、`protoc-gen-connect-go` | `buf.yaml`、`buf.gen.yaml` | 校验并从 `proto/` 生成 Go / TS 契约代码（TS 插件 `@bufbuild/protoc-gen-es` 随 `pnpm install` 安装） |
| JDK 与 Android SDK（可选） | JDK 17、Android `compileSdk 36` | `android/app/build.gradle.kts` | 构建与测试安卓客户端（配置 `ANDROID_HOME` 或 `android/local.properties`） |
| 桌面打包工具（可选） | Linux 上需 `nsis`（出 Windows 安装包）；macOS 上需 `hdiutil`（出 `.dmg`） | `.github/workflows/desktop-go.yml`、`desktop.yml` | 打包本地桌面安装包 |

首次拉取仓库后先安装前端 workspace 依赖：

```bash
pnpm install
```

## Makefile 目标

常用构建、开发与测试入口均收口在根目录 `Makefile` 中。版本变量 `VERSION` 自动按 `git describe --tags --match 'v*'` 推导（精确命中 tag 为 `<ver>`，非 tag 提交为 `<ver>-dev`，无 tag 为 `0.0.0-dev`），经 `-ldflags` 注入 `server/internal/version.Version`。

| 目标 | 实际行为 |
|---|---|
| `make gen` | 运行 `buf lint` 与 `buf generate`，从 `proto/` 重新生成 `server/gen` 和 `packages/proto-ts/src/gen` |
| `make web` | 运行 `pnpm --filter @tether/web build`（`tsc --noEmit && vite build`），输出到 `server/hub/webui/dist` |
| `make dist` | 以 `CGO_ENABLED=0` 交叉编译 6 个平台的 `tether-node`（`linux`/`darwin`/`windows` × `amd64`/`arm64`）到 `bin/dist/` |
| `make build` | 依次执行 `web`、`dist`，再编译内嵌 Web 的 `bin/tether-hub`（`-tags embedweb`）和本机 `bin/tether-node` |
| `make hub-release` | 依次执行 `web`、`dist`，把 `linux/amd64`、`linux/arm64`、`darwin/arm64`、`darwin/amd64` 四个平台的 hub 发行包（含 `tether-hub`、`tether-node` 与 `dist/`）打进 `bin/release/` |
| `make release` | 依次执行 `hub-release`、`android`，收集全部四个平台的 hub 发行包、Release APK 及 `SHA256SUMS` 到 `bin/release/` |
| `make test` | 在 `server/` 下依次运行 `go vet ./...`、`GOOS=windows go vet ./...`、`TETHER_TEST_SSHD=1 go test -race ./...`，再运行 `pnpm --filter @tether/web typecheck` |
| `make dev` | 先执行 `dist`，构建本机 `bin/tether-node` 并启动 `tether-hub`（监听 `127.0.0.1:47900`，`--origin http://localhost:5733`） |
| `make dev-web` | 启动 Vite 开发服务器（`127.0.0.1:5733`），代理 `/tether.hub.v1.` 和 `/nodes/` 到 hub；与 `make dev` 开两个终端配对使用 |
| `make desktop-go` | 先执行 `web`，再调用 `desktop-go/scripts/build.sh` 打包 MyGo 桌面端；可传 `DESKTOP_PLATFORM=linux/amd64,windows/amd64` 交叉打包 |
| `make android` | 在 `android/` 下执行 `./gradlew :app:assembleRelease` 构建开启 R8 缩减的 Release APK |
| `make android-test` | 先执行 `build`，再运行 `./gradlew :app:testDebugUnitTest`（含驱动真实 `bin/tether-hub` 的 `HubContractTest`） |
| `make clean` | 删除 `bin`、`server/hub/webui/dist`、`desktop-go/build`、`desktop-go/resources` |

> 不带 `-tags embedweb` 编译出来的 `tether-hub` 不提供 Web 界面（`server/hub/webui/webui.go` 只返回一句开发提示），开发时统一访问 `http://localhost:5733`。

## 测试体系

整个仓库的自动化测试不调用任何真实的外部智能体 CLI，所有端到端场景均通过假二进制、模拟器和临时守护进程在本地闭环验证。

### 单独运行各部分测试

`make test` 覆盖了服务端 Go 检查/竞态测试与 Web 类型检查，但不包含 Web 的 `vitest` 单元测试和 `desktop-go` 测试，改动对应模块时请单独运行：

```bash
# 经 hub 的服务端端到端测试
cd server && go test -race -run TestSessionThroughHub ./hub/

# 单个驱动包测试
cd server && go test -run TestName ./node/driver/claude/

# MyGo 桌面端（不在 make test 里）
cd desktop-go && go vet ./... && GOOS=windows go vet ./... && GOOS=darwin go vet ./... && go test -race ./...

# Web 单元测试（vitest，不在 make test 里）
pnpm --filter @tether/web test
pnpm --filter @tether/web exec vitest run src/lib/diff.test.ts

# 安卓单元测试
cd android && ./gradlew :app:testDebugUnitTest --tests '*AgentBrandTest'
```

### 假 CLI、SSH 与跨平台测试机制

- **假智能体 CLI（`server/hub/testdata/`）**：端到端测试把 `fakeclaude`、`fakecodex`、`fakeacp` 通过 `go build` 编译成名为 `claude`、`codex`、`opencode` 的临时可执行文件放到 `t.TempDir()`，并将该目录插到 `PATH` 最前面（见 `server/hub/e2e_test.go`、`agents_e2e_test.go`、`discussion_e2e_test.go`）。
- **WSL / PowerShell 模拟器**：`server/hub/testdata/fakewsl` 和 `fakepowershell` 冒充 Windows 上的 `wsl.exe` 与 PowerShell，使 `server/hub/wsl_e2e_test.go` 能在 Linux 上完整测试 WSL 节点的探测、安装与会话。
- **临时 sshd 测试**：`TestSSHNode`（`server/hub/ssh_e2e_test.go`）和 `TestSSHWSLNode`（`server/hub/wsl_e2e_test.go`）会在 `127.0.0.1` 启动临时 `sshd` 并拉起节点守护进程，只在环境变量 `TETHER_TEST_SSHD=1` 时运行（`make test` 已默认开启）。
- **Windows 编译检查与平台测试文件**：`make test` 会跑 `GOOS=windows go vet ./...` 保证 Windows 交叉编译不破坏。仅适用于 Unix 的测试放入 `*_unix_test.go`（加 `//go:build !windows`），Windows 专用测试放入 `*_windows_test.go`。CI 工作流 `.github/workflows/windows.yml` 会在 `windows-latest` 上运行 `go test -count=1 -run "^TestWindows" ./...`，并在本机 OpenSSH Server 下依次以 `cmd.exe`、Windows PowerShell、PowerShell 7 为默认 shell 运行 `TestWindowsSSHNode`。
- **Claude 驱动非 root 约定**：`server/node/driver/claude/main_test.go` 的 `TestMain` 将包变量 `asRoot` 置为 `false` 以覆盖常规普通用户行为；root 运行时的拒绝分支由 `server/node/driver/claude/catalog_test.go` 的 `TestRoot` 专门覆盖。

## 契约变更与代码生成

Protobuf 是 hub、节点和三端客户端的唯一契约源，改接口只改 `proto/` 再执行 `make gen`，禁止手改生成文件。

- **契约目录**：`proto/tether/hub/v1/`、`proto/tether/node/v1/`、`proto/tether/roster/v1/`。
- **生成产物**：`buf.gen.yaml` 生成两份提交进仓库的代码——`server/gen/`（`protoc-gen-go` + `protoc-gen-connect-go`）和 `packages/proto-ts/src/gen/`（`protoc-gen-es`）。安卓端不提交生成代码，Gradle 在编译时直接读取 `proto/` 生成。
- **兼容性检查**：`buf.yaml` 启用了 `STANDARD` lint 规则与 `FILE` 级 breaking 检查，删除字段或破坏已有 wire 兼容会导致检查失败。
- **路由免改原则**：由于 hub 按 `/nodes/{node}/<procedure>` 原样透传节点请求，给 `tether.node.v1` 新增 RPC 通常只需改 `proto/`、`make gen` 并在 `server/node/` 实现 handler，无需改动 hub 路由（见 [架构概览](Architecture-zh.md)）。

## 工程约定

仓库代码遵循“不写防御性代码”与单一职责原则，评审和提交时统一按以下规则约束：

- **只在信任边界校验**：在网络入口、鉴权层、资源名解析和 proto 字段约束处一次性校验；内部代码信任强类型与调用契约，不重复判空，不写“以防万一”的兜底分支。
- **错误带码冒泡到 UI**：错误保留 Connect 错误码一路向上返回给界面，不吞错、不静默降级、不用默认值掩盖缺失。
- **单一所有者**：每块可变状态只归一个 owner 持有（例如会话 actor goroutine、节点连接监督协程、审阅目录 owner），其他 goroutine 只通过消息交互，不靠外层到处加锁兜并发。
- **重试只留在连接层**：SSH 重连、反向节点退避重连、事件流续传在连接层统一处理并暴露可见状态，业务 RPC 层不隐藏隐式重试。
- **外部字节进入 proto 前保证合法 UTF-8**：外部进程（SSH、智能体 CLI、git、终端 OSC）的输出在写入 proto3 `string` 前统一用 `strings.ToValidUTF8(s, "\uFFFD")` 清理，按字节截断须落在 UTF-8 字符边界上，避免单条非法字节打断整条事件流。
- **能力从 CLI 探测，不写死**：模型列表、思考力度、模式、选项与订阅额度一律由驱动从 CLI 实时探测并按 CLI 版本缓存，不在前后端硬编码模型或模式清单（见 [智能体驱动](Agent-Drivers-zh.md)）。
- **保留扩展接口**：删减或替换功能时保留既有的扩展边界（`driver.Driver`、`nodes.Dialer` 等）。
- **语言与提交格式**：代码注释和 git commit message 使用英文，commit 严格采用 Conventional Commits 格式（如 `feat(approval): ...`、`fix(sync): ...`、`docs(wiki): ...`）；界面文案、面向用户的错误提示与仓库内设计文档使用中文，README 与 wiki 维护中英双语版本并同步更新。

## 发版流程

推送 `v*` 标签会自动触发 `.github/workflows/desktop.yml` 完成全平台桌面安装包、hub 发行包与安卓 APK 的构建和发布，发版前需同步更新客户端版本号（`tether-hub` 与 `tether-node` 的版本号由 git 标签经 `Makefile` 的 `VERSION` 自动注入）。

### 1. 同步更新版本号

发版提交需统一更新版本号与更新日志：

| 端 | 文件 | 字段 / 位置 |
|---|---|---|
| 桌面端（MyGo） | `desktop-go/mygo.json` | `"version"` |
| 安卓 | `android/app/build.gradle.kts` | `versionName` 与递增后的 `versionCode` |
| 更新日志 | `CHANGELOG.md` | 添加对应 `## [<version>]` 小节（签名桌面更新时 MyGo 会读取它） |

### 2. 打标签触发 CI 与产物命名

提交版本号更新后推送 `v<version>` 标签（例如 `v0.9.1`），`.github/workflows/desktop.yml` 并行执行三个构建任务，全部通过后由 `publish-release` 创建或更新同名 GitHub Release（`gh release upload --clobber`）：

- **桌面端（MyGo，调用 `.github/workflows/desktop-go.yml`）**：
  - Ubuntu runner 先在 `desktop-go/` 运行三平台 `go vet` 与 `go test -race ./...`，再交叉产出 Linux（`.deb`、`.rpm`、`.tar.gz`、`install.sh`）和 Windows 安装程序（`*-setup-*.exe`）。
  - macOS runner 产出 `darwin/arm64` 的 `.dmg`。
  - 若仓库配置了 `MYGO_UPDATER_PRIVATE_KEY`，各平台构建还会签名并随 Release 上传自动更新归档（`*.tar.gz`）、增量补丁（`*.delta`）与清单（`update-*.json`）；未配置该 secret 时仍照常产出安装包，仅不生成更新清单。
  - 日常推送到 `main` 且修改 `desktop-go/**` 或 `.github/workflows/desktop-go.yml` 时也会自动触发该 workflow（但不创建 Release）。
- **Hub 发行包（`build-hub`）**：在 `ubuntu-latest` 上运行 `make hub-release`，产出 `linux/amd64`、`linux/arm64`、`darwin/arm64`、`darwin/amd64` 的 `tether_<version>_<os>_<arch>.tar.gz`（内含 `tether-hub`、`tether-node` 及 6 平台 `dist/`）。
- **安卓 Release APK（`build-android`）**：在 `ubuntu-latest` 上使用 JDK 17 运行 `./gradlew :app:assembleRelease`，产物命名为 `tether_<version>_android.apk`。

### 3. 签名 Secrets

- **桌面端自动更新密钥（MyGo）**：
  - 用 `go run github.com/egoist/mygo/cmd/mygo@v0.11.1 keygen` 生成 Ed25519 密钥对。
  - 将公钥（`mygo-update.pub`）写入 `desktop-go/mygo.json` 的 `updates.publicKey`。
  - 将私钥（`mygo-update.key`）存入 GitHub 仓库 Secret `MYGO_UPDATER_PRIVATE_KEY`（并妥善离线备份，严禁提交到仓库）；`.github/workflows/desktop.yml` 通过 `secrets: inherit` 传入。
- **安卓签名证书**：
  - 为支持手机端无痛覆盖升级，可在 GitHub 仓库 Secrets 中配置固定签名证书：
  - `ANDROID_KEYSTORE_BASE64`：keystore 文件的 Base64 编码；配置后 CI 解码到临时路径并传入 `ANDROID_KEYSTORE_PATH`。
  - `ANDROID_KEYSTORE_PASSWORD`、`ANDROID_KEY_ALIAS`、`ANDROID_KEY_PASSWORD`：可选，未设置时 `android/app/build.gradle.kts` 分别回退到 `"android"`、`"androiddebugkey"`、`"android"`。
  - 若未配置 `ANDROID_KEYSTORE_BASE64`，release 构建会自动回退使用 debug keystore 签名。
