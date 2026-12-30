# SimpleTrayHost

简体中文 | [English](README.md)

[![CI](https://github.com/BladeFong/SimpleTrayHost/actions/workflows/ci.yml/badge.svg)](https://github.com/BladeFong/SimpleTrayHost/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

配置驱动的跨平台原生系统托盘宿主（Pure Go 1.25+，Zero-CGO），单二进制、无 C 编译器依赖，通过 stdio + JSON Lines 与父进程通信。

业务主进程（Compose Multiplatform / KMP、Rust、Python、Node.js 等）保留自己的 UI 事件循环，把 `simple-tray-host` 作为私有伴生进程拉起；宿主独占原生托盘事件循环，按 `config.json` 渲染静态菜单，并与父进程交换单行 JSON。

## 快速开始

构建需要 Go 1.25+，运行需要桌面会话。

```bash
git clone https://github.com/BladeFong/SimpleTrayHost.git
cd SimpleTrayHost/host
go build -trimpath -ldflags "-s -w" -o ../bin/simple-tray-host .
../bin/simple-tray-host --config ../resources/common/config.json
```

宿主向 stdout 输出首行 `ready`，随后等待 stdin 上的 JSON Lines。真实集成中 stdin 由父进程持有，并在宿主整个生命周期内保持打开。

用 Kotlin 参考绑定接入的最小示例：

```kotlin
val tray = TrayHost.start(
    hostBinary = Path.of("runtime/simple-tray-host"),
    config = Path.of("resources/common/config.json"),
) { event ->
    when (event) {
        is TrayHost.Event.Click -> handleAction(event.id, event.checked)
        is TrayHost.Event.TrayError -> log.warn("${event.code}: ${event.message}")
        else -> Unit
    }
}

tray.awaitReady()
tray.notify("n1", "服务已停止", "后台服务已停止运行。")
```

其他语言只需按下文协议实现客户端，无需 SDK。

## 配置契约

宿主通过 `--config <path>` 读取单一 JSON 文件。相对资源路径优先基于配置文件所在目录解析。完整约束见 [`resources/common/config.schema.json`](resources/common/config.schema.json)。

```json
{
  "$schema": "./config.schema.json",
  "icon": "icon.png",
  "iconDark": "icon-dark.png",
  "leftClick": "first",
  "tooltip": "MyApp 后台服务",
  "menu": [
    { "text": "打开 Web 控制台", "url": "http://127.0.0.1:8080" },
    { "text": null },
    {
      "text": "选项与设置",
      "submenu": [
        { "id": "auto-start", "text": "开机自启动", "checked": true },
        { "id": "check-update", "text": "检查更新" }
      ]
    },
    { "text": null },
    { "id": "status", "text": "状态：运行中", "disabled": true },
    { "id": "exit-app", "text": "退出应用" }
  ]
}
```

| 菜单项类型 | 关键字段 | 行为 |
| :--- | :--- | :--- |
| 外部 URL 跳转 | `text`, `url` | 宿主本地调起默认浏览器，**不上报 IPC 事件**。 |
| 复选框动作 | `id`, `text`, `checked` | 本地即时翻转勾选状态并刷新 UI，再上报携带最新状态的 `click`。 |
| 普通动作 | `id`, `text` | 上报 `click`。 |
| 状态置灰 | `id`, `text`, `disabled: true` | 原生置灰，适合展示状态摘要。 |
| 分割线 | `"text": null` | 原生分割线。 |
| 子菜单 | `text`, `submenu: [...]` | 展开/折叠由 OS 本地处理，不上报事件。 |

菜单结构刻意保持静态：运行期消息只能更新已存在的项，不能增删节点。这样原生菜单树与父进程的认知始终一致。

### 图标

| 字段 | 说明 |
| :--- | :--- |
| `icon` | 必填，仅 PNG，建议 ≥64×64 px 以适配高分屏。 |
| `iconDark` | 可选，Windows 暗色主题变体；其他平台忽略。 |
| `template` | 可选，macOS 上作为模板图应用，由系统按明暗自动渲染。 |
| `menu[].icon` | 可选，菜单项启动期静态 PNG 图标（相对配置文件目录或绝对路径；分割线禁止设置）。缺失/不可读不阻塞启动，上报非致命 `RESOURCE_NOT_FOUND`。 |

图标缺失或为空不阻塞启动。宿主在 `ready` 之后上报非致命 `RESOURCE_NOT_FOUND`，并在 stderr 记录警告。

### 左键单击

顶层可选字符串字段 `leftClick` 配置托盘图标鼠标左键单点的响应：

| 取值 | 说明 |
| :--- | :--- |
| 省略 / `"first"` | 默认，响应顶层菜单中第一个可响应项（跳过分割线、`disabled: true`、纯展示项与子菜单容器）。 |
| `"none"` | 禁用左键响应。 |
| `<菜单项 id>` | 响应指定菜单项（普通动作项或复选项，支持子菜单内嵌套项）；未知 id 启动时报致命 `CONFIG_ERROR`。 |

触发语义与点击对应菜单项一致：URL 项在本地调起默认浏览器（不上报 IPC）；普通动作项上报 `click`；复选项本地翻转勾选态后上报带最新 `checked` 的 `click`；目标被禁用时不响应。`"first"` 与 `"none"` 为保留值，不能作为目标 id。该特性在 Windows / Linux 生效；macOS 挂载原生菜单后左键由系统直接展开菜单，忽略 `leftClick` 配置。

### 多语言

在 `config.json` 顶层加入 `i18n` 块即可启用：

```json
{
  "icon": "icon.png",
  "i18n": { "dir": "i18n", "default": "en-US" },
  "tooltip": "app.tooltip",
  "menu": [
    { "text": "menu.open-console", "url": "http://127.0.0.1:8080" },
    { "id": "exit-app", "text": "menu.quit" }
  ]
}
```

- 启用后，菜单项 `text` 与顶层 `tooltip` 视为翻译 key，到选中语言的资源文件中查表替换。
- `i18n.dir`（缺省 `i18n`）存放每语言一个扁平 `<BCP47>.json`（key → 文案），相对配置文件目录寻址。
- 语言优先级：`--locale <tag>` > `i18n.locale`。两者都未指定时不选中语言，仅走 `i18n.default` 与原文兜底；**宿主不自动探测系统语言**。
- 回退链：精确匹配 → 语言主标签匹配（`zh-TW` 可命中任一 `zh-*`）→ 默认 locale → 原文兜底。
- 资源目录缺失或文件损坏时软降级：宿主照常运行，仅在 stderr 记录警告。

`resources/common/i18n/` 内置 zh-CN、zh-TW、en-US、ja-JP 四份示例。

## IPC 协议

完整规范见 [`docs/ipc-protocol.md`](docs/ipc-protocol.md)。以下是实现客户端所需的完整速查。

传输层：UTF-8、单行 JSON，以 `\n` 分隔；容忍尾部 `\r`；单条消息上限 64 KiB；stderr 保留给宿主日志。

### 父进程 → 宿主（stdin）

| 类型 | 示例 | 说明 |
| :--- | :--- | :--- |
| `notify` | `{"type":"notify","id":"n1","title":"已停止","body":"后台服务已停止。","urgency":"critical","timeout":5000}` | `id`/`title`/`body` 必填；`urgency` 为 `low`/`normal`/`critical`；`timeout` 毫秒，`0` 表示不自动消失。可选 `expireAfter`（毫秒，protocol v3，仅 Windows WinRT Toast）控制操作中心停留时长；省略/`0` 使用系统默认。回 `ack`。 |
| `update` | `{"type":"update","id":"status","text":"运行中 :8080","disabled":false}` | 更新已有项的 `text`/`checked`/`disabled`。回 `ack` 或非致命错误。 |
| `setLocale` | `{"type":"setLocale","id":"l1","locale":"zh-TW"}` | protocol v2。不重启进程切换菜单与 tooltip 文案。回 `ack` 或非致命错误。 |
| `shutdown` | `{"type":"shutdown"}` | 优雅退出。 |

> **Windows 通知范围**：宿主默认使用经典 `Shell_NotifyIconW` 气泡通知 API；传入
> `--aumid <id>` 时改用 WinRT `ToastNotificationManager`，失败回退经典路径；`notify.expireAfter`
> 仅在该 WinRT 路径映射为 `ExpirationTime`。宿主不实现 Windows App SDK `AppNotificationManager`。
> AUMID/快捷方式注册由集成方负责，通知点击激活由已注册的应用处理。AUMID 必须已注册：未注册或
> 错误的 AUMID 可能被 WinRT 接受但不显示通知，宿主无法可靠识别该情况并回退。

### 宿主 → 父进程（stdout）

| 类型 | 示例 | 说明 |
| :--- | :--- | :--- |
| `ready` | `{"type":"ready","pid":12345,"protocol":3}` | 始终是首条消息；当前协议版本为 `3`。 |
| `click` | `{"type":"click","id":"auto-start","checked":true}` | 仅动作项与复选框项触发；复选框附带最新 `checked`。 |
| `ack` | `{"type":"ack","ref":"notify","id":"n1"}` | `ref` 为 `notify`/`update`/`setLocale`。 |
| `error` | `{"type":"error","code":"ITEM_NOT_FOUND","message":"...","fatal":false}` | `fatal: true` 表示宿主即将退出。 |

### 错误码

| 错误码 | 致命 | 含义 |
| :--- | :--- | :--- |
| `CONFIG_ERROR` | 是 | 配置缺失、非法或菜单 ID 冲突。宿主退出。 |
| `INVALID_JSON` | 否 | JSON 非法、必填字段缺失或 locale 非法。跳过该消息。 |
| `MESSAGE_TOO_LARGE` | 否 | 单行超过 64 KiB，已丢弃。 |
| `UNKNOWN_TYPE` | 否 | 未知 `type`，忽略。 |
| `ITEM_NOT_FOUND` | 否 | `update` 指向不存在的菜单项 ID。 |
| `RESOURCE_NOT_FOUND` | 否 | 托盘/通知图标不可读，或 `setLocale` 目标无可用资源表。 |
| `TRAY_INIT_FAILED` | 是 | 无法注册系统托盘（如无图形会话）。 |

### `setLocale` 语义

宿主按序判定并回 `ack` 或非致命 `error`：

1. 归一化后为空（`C`、`POSIX`）→ `INVALID_JSON`，菜单保持原样。
2. 目标与当前生效 locale 相同 → no-op `ack`，不重建原生菜单。
3. 配置未启用 `i18n` 块 → no-op `ack`。
4. 目标 locale 无精确或语言主标签资源 → `RESOURCE_NOT_FOUND`，菜单保持原样。
5. 成功 → 以原始 config 树 + 内存资源重解析，替换原生菜单与 tooltip，然后 `ack`。

菜单项 `id` 与语言无关，切换后既有 `update` 消息继续按 `id` 命中新菜单。此前通过 `update` 设置的动态属性不会跨 `setLocale` 保留，父进程应在收到 `ack` 后按需重发。

原生菜单替换存在上游平台限制：Windows 在用户右键菜单模态展开期间收到 `setLocale` 有竞态窗口；macOS 原生替换不经主线程分发；Linux 完全安全。细节见协议文档。

## 业务集成

### Kotlin 参考绑定

[`bindings/kotlin`](bindings/kotlin) 提供零依赖的 Kotlin/JVM 客户端，也可作为其他语言实现的参照。需要 JDK 17+。

```bash
cd bindings/kotlin
./gradlew test
```

```kotlin
val tray = TrayHost.start(
    hostBinary = Path.of("runtime/simple-tray-host"),
    config = Path.of("resources/common/config.json"),
    locale = "zh-CN",
) { event ->
    when (event) {
        is TrayHost.Event.Ready -> println("tray ready, protocol ${event.protocol}")
        is TrayHost.Event.Click -> if (event.id == "exit-app") app.exit()
        is TrayHost.Event.TrayError -> log.warn("${event.code}: ${event.message}")
        else -> Unit
    }
}

tray.awaitReady()
tray.notify("n1", "服务已停止", "后台服务已停止运行。")
tray.updateItem("status", text = "运行中 :8080")
tray.setLocale("l1", "zh-TW")
tray.close()
```

绑定说明：

- 事件在守护线程回调，不要阻塞；耗时业务另派线程。
- `notify`、`updateItem`、`setLocale`、`shutdown` 线程安全。
- `awaitReady()` 阻塞至宿主发出 `ready`。
- `setLocale` 收到 `ack` 后，按需重发需要保留的动态 `updateItem` 状态。
- Windows 上如需隐藏子进程控制台，使用 GUI 启动器（`javaw`）或原生包装层。

Rust、Python、Node.js 绑定尚未提供。协议很小且稳定，欢迎贡献。

### 打包方式

宿主是私有运行时资产，不是第二个用户入口。

- **Git Submodule**：将本仓库加入 `vendor/simple-tray-host`，随业务工程一起编译。
- **固定版本源码包**：构建脚本按 Release Tag 拉取源码并编译。
- **预编译二进制**：直接从 GitHub Releases 下载对应平台产物，构建机无需 Go 工具链。

把宿主放进应用的私有运行时目录，安装包只为业务主程序创建快捷方式。Windows 上拉起子进程时使用 `CREATE_NO_WINDOW`（或等价的无控制台标志），避免闪出黑色命令行窗口。

Windows 发布产物使用 `.bin` 后缀，避免被直接双击运行；它仍是 PE 可执行文件，集成方需通过完整路径以子进程方式启动（如 `ProcessBuilder` 或 `CreateProcess`）。

## 编译与测试

所有命令在 `host` 目录执行（`go.mod` 位于此处）。

```bash
cd host

# 本机构建
go build -trimpath -ldflags "-s -w" -o ../bin/simple-tray-host .

# 交叉编译
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o ../bin/simple-tray-host-windows-amd64.bin .
CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o ../bin/simple-tray-host-linux-amd64 .
CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o ../bin/simple-tray-host-darwin-arm64 .

# 测试与静态检查
go vet ./...
go test ./...
```

CI 在 Windows、macOS、Linux 三平台运行 `go vet` 与 `go test`，交叉编译全部 Release 目标，并测试 Kotlin 绑定。

### 调试预览模式

带 `-tags demo` 的调试构建会内嵌示例数据与模拟父进程，无需真实集成即可检查菜单与通知：

```bash
cd host
go build -tags demo -o ../bin/simple-tray-preview .
../bin/simple-tray-preview
```

Demo 代码不会进入正式构建。

## 工作原理

系统托盘 API 要求操作系统 GUI 事件循环运行在主线程。Compose Multiplatform、Qt、SDL 等框架已经占用了主线程，进程内再嵌入托盘库会形成两个竞争的事件循环，在 macOS/Cocoa 上尤其脆弱。

SimpleTrayHost 把托盘移入一个只负责原生事件循环的小进程，业务端继续运行自己的 UI，双方通过稳定的、语言无关的协议通信。

```
┌─────────────────────────────────────────────────────────────┐
│ 业务主进程（Compose MP / Rust / Python / Node.js / ...）   │
│                                                             │
│ 1. 业务主界面运行在主线程                                   │
│ 2. 启动时静默拉起 simple-tray-host                          │
│ 3. 监听 stdout 接收握手与点击事件                           │
│ 4. 向 stdin 发送通知或菜单项更新                            │
└──────────────────────────────┬──────────────────────────────┘
                               │ stdio, JSON Lines
┌──────────────────────────────▼──────────────────────────────┐
│ simple-tray-host（独立原生托盘事件循环）                    │
│                                                             │
│ 1. 独占 Win32 / Cocoa / D-Bus 事件循环                      │
│ 2. 按 config.json 渲染静态菜单树                            │
│ 3. URL 项本地调起默认浏览器                                 │
│ 4. 动作项点击上报 click 事件                                │
│ 5. 发射原生通知并回执 ack                                   │
│ 6. 父进程退出或 stdin 断开时立即退出                        │
└─────────────────────────────────────────────────────────────┘
```

## 特性

- **纯 Go 零 CGO**：基于 [`gogpu/systray`](https://github.com/gogpu/systray)，无本地 C 编译器；Release 产物统一 `CGO_ENABLED=0` 构建。
- **轻量快速**：strip 后二进制约 3~5 MB，冷启动毫秒级。
- **进程隔离**：父进程 UI 循环与原生托盘循环不共享主线程。
- **生命周期同生共死**：stdin EOF 或管道断开立即退出；Linux 额外绑定 `PR_SET_PDEATHSIG`，父进程被杀也不留孤儿托盘。
- **配置完全驱动**：动作项、URL 项、复选框、分割线、多层子菜单静态声明，JSON Schema 可校验。
- **定向属性更新**：运行期 O(1) 修改已有项的文本、勾选、禁用状态，不重建菜单树。
- **原生通知**：标题、正文、紧急级别、图标路径、超时与可选的 Windows 操作中心 `expireAfter`，派发后回执 `ack`；Windows 传入 `--aumid` 时可选用 WinRT Toast。
- **运行期多语言**：启动期 `--locale` / `i18n.locale`，运行期 `setLocale` 热切换，回退链确定。
- **Windows 原生体验**：PerMonitorV2 DPI、活跃托盘窗口复用、暗色主题图标、`critical` 通知 `NIIF_ERROR` 样式。
- **macOS 模板图标**：单色素材由系统按菜单栏明暗自动渲染。

## 平台支持

| 平台 | 原生后端 | 说明 |
| :--- | :--- | :--- |
| Windows 10/11 | `Shell_NotifyIconW`（默认）；WinRT Toast（可选 `--aumid`） | PerMonitorV2 DPI；明暗主题图标变体 |
| macOS | `NSStatusBar` | 模板图标；Notification Center |
| Linux | StatusNotifierItem（D-Bus） | 需要 SNI 宿主（KDE、带 AppIndicator 扩展的 GNOME 等） |

需要桌面会话。无图形环境时宿主以致命 `TRAY_INIT_FAILED` 退出。

## 目录约定

```
host/                 Go 宿主进程（唯一可执行产物）
bindings/kotlin/      Kotlin/JVM 参考绑定
resources/common/     示例配置、JSON Schema、图标、i18n 资源
docs/ipc-protocol.md  IPC 协议规范
.github/workflows/    CI 与 Release 自动化
```

## 已知限制

- 菜单结构按设计保持静态，不提供运行期增删节点或整树重建 API（`setLocale` 仅替换文案）。
- `setLocale` 的原生替换受 `gogpu/systray` v0.3.0 平台实现限制（Windows/macOS），详见协议文档。
- Linux 需要 StatusNotifierItem 宿主；不支持 SNI 的精简合成器无法显示托盘。

## 许可证

MIT，见 [LICENSE](LICENSE)。

核心依赖：[`gogpu/systray`](https://github.com/gogpu/systray)（MIT）；通知与 D-Bus 使用 [`godbus/dbus`](https://github.com/godbus/dbus)（BSD-2-Clause）与 [`golang.org/x/sys`](https://pkg.go.dev/golang.org/x/sys)（BSD-3-Clause）；macOS FFI 使用 [`go-webgpu/goffi`](https://github.com/go-webgpu/goffi)（MIT）；Windows Toast/COM FFI 使用 [`go-ole/go-ole`](https://github.com/go-ole/go-ole)（MIT）。
