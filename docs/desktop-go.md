# 桌面端改用 MyGo

状态：2026-12-04 定稿，开始实施。起因是用户在 Mac 上试过 MyGo 原型后说：“mac 上面感觉没啥大问题 可以考虑桌面端都使用 mygo”。调研由 Antigravity 完成，原稿和实测在仓库外的 `/root/1tether-work/mygo-desktop/`（`agy-draft.md`、`try/`）。

## 1. 结论

**只换外壳，界面不动**（路线 A）：macOS、Windows、Linux 的桌面端都改成 MyGo 窗口里放一个 WebView，跑现有网页界面（含 IDE 窗口的 Monaco）。Tauri 那层约 4100 行 Rust 用 Go 重写，预计 1800–2200 行，因为能直接复用 `server/gen` 的 proto 类型、`server/hub`、`server/hub/webui` 的内嵌资源和 Go 标准库。

**IDE 编辑区原生化（路线 B，第 14 节的混合窗口）暂不做**：网页 IDE 已有约 4500 行，后面还有 LSP、任务钩子、插件视图，原生化等于在 Go 里再写一遍、两份长期维护，工作量是路线 A 的 3–5 倍，而且要用 MyGo 里变动最快的 `ui/editor`。等确有实测证据表明 Monaco 是桌面瓶颈、且 MyGo 的编辑器稳定之后再议。`desktop-native/` 原型完成了它的验证任务，W4 合并时删除（留在 git 历史里）。

收益：

- 去掉 Rust、Cargo、`@tauri-apps/cli` 和 Linux 上的 GTK/WebKit 开发头；仓库只剩 Go 和 TypeScript。
- `CGO_ENABLED=0` 在 Linux 上几秒编出三个平台；Windows 安装包也能在 Linux 上出，CI 从三台 runner 减到两台（Ubuntu 出 Linux 和 Windows，macOS 只出 `.dmg`）。
- 单机模式把 hub 直接编进桌面进程（`hub.New`），少一个 26 MB 的 `tether-hub` 附带程序和一份重复内嵌的 20 MB 网页；`tether-node` 仍是独立程序，因为节点要比桌面端活得久、要把自己复制到 `orch/`、hub 按它的哈希替换构建。
- 桌面端的核心逻辑能在开发机上跑 `go test`（`cargo test` 现在跑不了）。
- 顺带拿到 Windows 任务栏角标和通知点击回调，这两样 Tauri 版没有。

风险：MyGo 建于 2026-09-26，v0.x，主要是一个人在维护，接口还在变。路线 A 只用它最薄的一层（窗口、WebView、托盘、通知、单实例、窗口状态），`go.mod` 锁版本。

## 2. 依据（MyGo v0.11.1，main `e577a4d`，均对照源码核实）

- 真的不用 cgo：macOS、Linux 经 `purego` 动态加载系统库，Windows 经 `syscall` 和 COM，连 `WebView2Loader.dll` 都不带。WebView 分别是 WKWebView、WebView2、WebKitGTK 4.1（回退 4.0）。
- Linux 运行时需要 `libgtk-3-0`、`libwebkit2gtk-4.1-0`，托盘需要 `libayatana-appindicator3-1`；缺 WebKitGTK 时 `mygo.WebViewAvailable()` 为假。
- 能接住的：加载 `http://127.0.0.1` 和预载脚本、托盘与关闭到托盘、角标、单实例、窗口状态记忆、外部链接、文件上传和拖放、剪贴板（macOS 要保留编辑菜单）、开发者工具、Cookie 与 localStorage。
- 要补的三处：
  1. 通知权限查询和预申请：桌面端没有独立接口。macOS 用 `purego/objc` 调 `UNUserNotificationCenter`（约 60 行）；Windows 和 Linux 没有系统级权限，直接返回已授权（Tauri 版在这两个平台上也是如此）。
  2. 标题栏拖动：`*mygo.Window` 没有导出 `StartDrag()`，由页面 CSS `--app-region: drag` 触发。网页顶栏都带 `data-tauri-drag-region`，预载脚本注入一行 `[data-tauri-drag-region] { --app-region: drag; }` 即可，网页不用改。
  3. 数据目录：MyGo 默认按应用名放，要显式沿用 Tauri 的 `io.github.kheesu.tether.desktop` 目录，才能继承 `device_key.pem` 和 `hubs.json`。Bundle ID 也保持 `io.github.kheesu.tether.desktop`，macOS 上 WebView 的 localStorage 才能延续；Windows 和 Linux 的界面偏好可能重置一次，登录不受影响（票据在 `hubs.json`）。
- 实测：最小程序（窗口 + WebView + 托盘）三个平台交叉编译各约 3 秒、7 MB；`mygo build` 在 Linux 上直接出了 `.app`、GUI 版 `.exe`、`.deb`、`.rpm`。`.dmg` 需要 macOS 的 `hdiutil`；Windows 安装程序用 `makensis`，Ubuntu 上 `apt-get install nsis` 即可。WebView 的实际渲染在开发机上没测（缺 WebKitGTK，没装系统包）。

## 3. 取舍

- Windows 通知第一版用 MyGo 的托盘气球（系统会转成 Toast），在 home2 上看外观，不行再补 WinRT Toast。
- Linux 出 `.deb`、`.rpm`、`.tar.gz`，不再出 AppImage：它也不捆绑 WebKitGTK，照样依赖系统库，没有额外价值。
- 签名维持现状：macOS ad-hoc、Windows 不签。`mygo build` 留了 Developer ID 公证和 `.pfx` 签名的钩子，有证书时再开。
- 不做应用内自动更新（现状也没有）。
- 版本号只放 `desktop-go/mygo.json` 一处；切换正式发布时同步改 CLAUDE.md 的“发版”一节和发版流程。
- `/_desktop/*` 的 HTTP JSON 契约不变，`web/src/lib/desktop.ts` 和安卓都不用改；不改 `proto/`。

## 4. 目录

新建独立 Go 模块 `desktop-go/`（`github.com/kheesu/tether/desktop-go`），`replace github.com/kheesu/tether/server => ../server`。MyGo 和 purego 不进 `server/go.mod`，`tether-hub`、`tether-node` 的构建不受影响。

```
desktop-go/
  go.mod  mygo.json
  cmd/tether/        主程序：MyGo 窗口、托盘、通知、角标、单实例（W4）
  internal/store/     数据目录、设备密钥、hubs.json（W1）
  internal/desktop/   各包共用的接口：NativeHooks 等（W1 定义）
  internal/proxy/     本地回环服务、/_desktop、反向代理、多入口（W2）
  internal/forward/   预览端口转发（W2）
  internal/standalone/ 同进程 hub 与本机节点（W3）
  scripts/            打包和资源组装（W5）
```

## 5. 工作包

分支都基于 `feat/ide`。W1 先做（它定下模块骨架和各包共用的接口），合并后 W2–W5 四路并行，W4 负责把它们接成可运行的程序。

### W1 骨架、存储与设备密钥（`feat/desktop-go-store`）

- 范围：`desktop-go/go.mod`、`internal/store/`、`internal/desktop/`。
- 内容：`DataDir()` 返回 Tauri 的目录；设备密钥 `LoadOrCreate`、SPKI 公钥、ASN.1 DER 签名（标准库 `crypto/ecdsa`）；`HubStore` 对齐 `desktop/src-tauri/src/store.rs` 的全部方法和 `hubs.json` 字段（含 v0.4.5 旧格式迁移）。在 `internal/desktop/` 定义 W2–W4 共用的接口：`NativeHooks`（打开外部链接、角标、通知、通知权限查询和申请、聚焦窗口、托盘里的本地网页地址），以及各包的入口签名。
- 测试：读一份现有 Tauri 写的 `hubs.json` 再写回不丢字段；设备密钥的签名能被 `server/hub/auth` 验过；多入口的切换、钉扎、更新入口列表。

### W2 本地代理与端口转发（`feat/desktop-go-proxy`）

- 范围：`internal/proxy/`、`internal/forward/`。
- 内容：对齐 `proxy.rs` 和 `forward.rs` 的行为——`127.0.0.1:47801`（被占用时随机端口）、Host/Origin 校验、启动随机 secret、`server/hub/webui` 提供内嵌资源、全部 `/_desktop/*` 接口、`/tether.*` 和 `/nodes/*` 的 HTTP 与 WebSocket 反代并注入票据、远端入口的 Hello 校验与钉扎、多入口 250 ms 竞速与故障切换、`X-Tether-Token` 换发落盘、Watch 流里名册变化时刷新入口列表。端口转发直接用 `nodev1.DialRequest`/`DialResponse`，不再手写 protobuf。
- 测试（`httptest`，不需要界面）：secret、Host、Origin 拦截；Hello 校验和钉扎；一个入口断开后切到另一个；票据换发落盘；端口转发的 TCP 与 WebSocket 往返。

### W3 同进程单机模式（`feat/desktop-go-standalone`）

- 范围：`internal/standalone/`。
- 内容：进程内 `hub.New` 加 `http.Server`（监听 `127.0.0.1` 或 `0.0.0.0`），本机节点用安装包里的 `tether-node`，跨平台节点包指向资源目录的 `dist/`；自动批准配对直接走进程内的管理接口，不再起 `tether approve`；停止节点用 `server/node` 的现有函数；清理 Tauri 版留下的 `hub.lock`、`hub.pid`。
- 测试：起进程内 hub 并应答；用设备密钥完成一次配对；停止后端口和锁都释放。

### W4 MyGo 外壳（`feat/desktop-go-shell`）

- 范围：`cmd/tether/`；删除 `desktop-native/`。
- 内容：单实例；标准菜单（保住 macOS 的复制粘贴快捷键）；主窗口 `StateKey`、加载本地代理地址、macOS 隐藏标题栏；预载脚本注入 `window.__TETHER_DESKTOP_INFO__` 和拖动样式；关闭窗口隐藏到托盘，退出前停端口转发和单机 hub；托盘菜单（打开 Tether、状态、本地网页端、重新加载、退出）；通知（前端的 `tag` 映射到通知 ID，点击聚焦窗口）和 macOS 权限查询；角标；启动前检查 `mygo.WebViewAvailable()`，缺 WebView 时给出中文提示。
- 验收：三个平台 `CGO_ENABLED=0` 编译和 `go vet` 通过；Mac 真机按第 6 节清单走一遍。

### W5 打包与 CI（`feat/desktop-go-bundle`）

- 范围：`desktop-go/mygo.json`、`desktop-go/scripts/`、新 workflow `.github/workflows/desktop-go.yml`（并存期独立，不碰 `desktop.yml`）、Makefile 的 `desktop-go` 目标。
- 内容：图标用 `desktop/src-tauri/icons/`；资源布局：本平台的 `tether-node` 和 `dist/` 下的六个节点；macOS 允许访问 loopback 的 `NSAppTransportSecurity`；Ubuntu runner 编网页、节点和 `mygo build` 出 Linux 包与 Windows 安装程序，macOS runner 出 `.app` 和 `.dmg`。
- 验收：workflow 跑通，产物能在 Mac 和 home2 上安装启动。

## 6. 并存与切换

- 并存期 `desktop/`（Tauri）不动，MyGo 版用独立 workflow 出测试包，不进正式 Release。两者读写同一个数据目录，不要同时运行（会抢 `47801` 端口和 `hub.lock`）。
- 切换门槛，三个平台都过：首次单机建站和配对；远端多入口 hub 与断线切换；终端；预览端口转发和批注；文件上传、拖放；粘贴图片和文本；关闭到托盘、二次启动唤起；通知和点击聚焦；角标；macOS 标题栏拖动和双击缩放。Linux 桌面用户少，至少在一台 Ubuntu 桌面上过一遍。
- 首个正式版改发 MyGo 版，稳定一两个小版本后，单独删 `desktop/`、去掉 `desktop.yml` 里的 Rust 部分，同步 CLAUDE.md 和 `docs/tech-route.md`。
- 2026-12-04 用户在 Mac 上用过 MyGo 测试版后决定提前切换：“之后都统一用 mygo”。v0.7.0 起 Release 的桌面安装包默认是 MyGo 版（`desktop.yml` 调用 `desktop-go.yml`），Tauri 版改名带 `tether-tauri` 前缀，作为备用继续出包；什么时候删 `desktop/` 另行决定。
