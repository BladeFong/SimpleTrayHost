# simple-tray-host 项目生成提示词

## 角色

你是一位精通 Go 语言、跨平台原生开发（Windows/macOS/Linux）和进程间通信协议设计的高级架构师。你需要为一个开源项目生成完整的项目骨架、构建脚本和使用文档。

## 项目名称

`simple-tray-host` — 一个配置驱动的原生系统托盘宿主，语言无关，可被任何桌面应用通过 stdio 调用。

## 项目定位

`simple-tray-host` 是一个**独立的、预编译的原生可执行文件**，它：

1. 从 JSON 配置读取托盘菜单结构。
2. 调用各桌面平台的原生 API 创建系统托盘图标和菜单。
3. 通过 **stdio + JSON Lines** 与父进程通信：
   - 接收配置更新（`init` / `update` / `patch`）。
   - 发送菜单点击事件（`click`）。
   - 接收父进程主动发起的通知请求（`notify`，protocol v3 支持可选 `expireAfter`）。
   - 接收运行期语言切换请求（`setLocale`，protocol v2 新增）。
4. 不依赖 JVM、Node.js、Python 或任何语言运行时。

**核心原则**：托盘宿主是一个**语言无关的进程**。任何能启动子进程并通过 stdin/stdout 通信的语言（Kotlin、Rust、Go、Python、Node.js、C#、Swift）都可以使用它。项目本身不绑定任何特定的上层语言生态。

**完整的 IPC 协议规范请参见 [`ipc-protocol.md`](ipc-protocol.md)。**

## 技术选型

**宿主实现语言**：Go 1.25+

**托盘与通知底层库**：[`gogpu/systray`](https://github.com/gogpu/systray)

选择 `gogpu/systray` 的原因：

- **纯 Go，零 CGO**：无需 C 编译器，交叉编译简单（`GOOS=darwin GOARCH=arm64 go build`）。
- **原生 API 直调**：
  - Windows：`Shell_NotifyIconW` + `SetMenuItemInfoW`
  - macOS：`NSStatusBar` / `NSStatusItem` / `NSMenu`（通过 `goffi` 调用 ObjC 运行时）
  - Linux：D-Bus StatusNotifierItem (SNI) + dbusmenu（通过 `godbus/dbus/v5`），**不依赖 Qt 或 GTK**
- **通知功能内置**：`tray.ShowNotification(title, message)` 映射到各平台原生通知机制。
- **Builder 模式 API**：链式调用，回调驱动，现代化且易读。

**依赖引入方式**：直接在 `go.mod` 中 `require github.com/gogpu/systray`，**不做 fork**。仅在需要临时修复上游 Bug 时，使用 `replace` 指令指向本地修改或自己的 fork。上游合并后移除 `replace` 即可回归标准依赖。

**项目许可证**：MIT

## 设计参考

- **`gogpu/systray`**：主要依赖，直接使用其 API。
- **`getlantern/systray`**：API 语义参考。其稳定的“菜单项可勾选、可禁用、可点击”概念，可作为 IPC 协议设计的基准。
- **`dmikushin/tray`**：极简 API 设计思路参考（`init` / `update` / `loop` / `exit`），但不复制其源码。

**不复制任何参考项目的源码、注释或函数命名。**

## 核心架构

```
┌─────────────────────────────────────────────────┐
│  业务进程（KMP / Rust / Python / Node.js / ...） │
│  - 生成菜单配置 JSON                             │
│  - 启动宿主子进程                                │
│  - 监听 stdout，接收 click 事件                  │
│  - 向 stdin 发送 notify 请求（通知）             │
│  - 执行业务逻辑                                  │
└────────────────────┬────────────────────────────┘
                     │ stdio + JSON Lines
┌────────────────────▼────────────────────────────┐
│  宿主进程（Go + gogpu/systray）                  │
│  - 从 stdin 读取配置，构建原生托盘菜单            │
│  - 调用 gogpu/systray 创建托盘和通知             │
│  - 点击菜单项时向 stdout 写入 click 事件          │
│  - 收到 notify 时调用 tray.ShowNotification()   │
│  - 支持动态更新菜单（update / patch）            │
└─────────────────────────────────────────────────┘
```

**轻量性说明**：

| 维度 | 本方案（Go + gogpu/systray） | Qt 方案（LizardByte/tray） |
| :--- | :--- | :--- |
| **二进制体积** | 约 5–15 MB | 约 30–80 MB |
| **空闲内存** | 约 10–25 MB | 约 30–60 MB |
| **依赖** | 无（纯静态二进制） | Qt5/Qt6 运行库 |
| **交叉编译** | 一行命令 | 需要 Qt 交叉编译工具链 |

宿主进程为独立进程，即使崩溃也不影响业务主进程。KMP 主进程的 JVM/Native 运行时不受影响。

## 项目目录结构

```
simple-tray-host/
├── host/                          # Go 宿主进程
│   ├── go.mod
│   ├── go.sum
│   ├── main.go                    # 入口：stdin 读取配置，启动托盘
│   ├── config.go                  # JSON 配置解析 → systray.Menu 映射
│   ├── ipc.go                     # stdio JSON Lines 协议处理
│   ├── notify.go                  # 通知转发（tray.ShowNotification）
│   ├── notify_windows.go          # Windows 平台通知补充（如需）
│   ├── notify_darwin.go           # macOS 平台通知补充（如需）
│   └── notify_linux.go            # Linux 平台通知补充（如需）
├── bindings/                      # 各语言的可选封装
│   ├── kotlin/                    # KMP Gradle 插件 + expect/actual
│   │   ├── plugin/
│   │   └── runtime/
│   ├── rust/                      # Rust crate
│   ├── python/                    # Python 包
│   └── node/                      # npm 包
├── resources/                     # 示例配置与国际化资源
│   ├── common/
│   │   ├── config.json
│   │   └── i18n/
│   │       ├── zh-CN.json
│   │       └── en-US.json
│   ├── windows/
│   ├── macos/
│   └── linux/
├── docs/
│   ├── ipc-protocol.md            # IPC 协议规范（独立维护）
│   └── generation-prompt.md       # 本提示词（历史存档）
├── .github/
│   └── workflows/
│       └── build.yml              # 矩阵构建各平台二进制
├── LICENSE                        # MIT
├── README.md
└── THIRD_PARTY_NOTICES.md         # 声明 gogpu/systray 等依赖
```

## 宿主进程实现要点

### main.go

```go
package main

import (
    "bufio"
    "encoding/json"
    "fmt"
    "os"
    "github.com/gogpu/systray"
)

func main() {
    tray := systray.New()
    // 初始化托盘（图标、菜单稍后由 init 消息设置）
    // 启动 stdin 监听 goroutine
    go listenStdin(tray)

    // 向 stdout 发送 ready
    sendToParent(map[string]interface{}{
        "type":     "ready",
        "pid":      os.Getpid(),
        "protocol": 3,
    })

    // 运行托盘事件循环（阻塞）
    if err := tray.Run(); err != nil {
        sendToParent(map[string]interface{}{
            "type":    "error",
            "code":    "TRAY_RUN_FAILED",
            "message": err.Error(),
        })
        os.Exit(1)
    }
}

func listenStdin(tray *systray.SystemTray) {
    scanner := bufio.NewScanner(os.Stdin)
    for scanner.Scan() {
        line := scanner.Text()
        var msg map[string]interface{}
        if err := json.Unmarshal([]byte(line), &msg); err != nil {
            continue
        }
        switch msg["type"] {
        case "init":
            handleInit(tray, msg)
        case "update":
            handleUpdate(tray, msg)
        case "patch":
            handlePatch(tray, msg)
        case "notify":
            handleNotify(tray, msg)
        case "setLocale":
            // protocol v2 新增：运行期语言切换，成功回 ack，
            // locale 不可用回非致命 RESOURCE_NOT_FOUND（完整规范见 ipc-protocol.md）
            handleSetLocale(tray, msg)
        case "shutdown":
            tray.Remove()
            os.Exit(0)
        }
    }
}
```

### 通知处理

```go
func handleNotify(tray *systray.SystemTray, msg map[string]interface{}) {
    title, _ := msg["title"].(string)
    body, _ := msg["body"].(string)
    // 图标路径由业务端提供，宿主只读
    // gogpu/systray 的 ShowNotification 可能不支持自定义图标，
    // 此时可在 notify_*.go 中调用平台原生 API 补充
    tray.ShowNotification(title, body)

    sendToParent(map[string]interface{}{
        "type": "ack",
        "ref":  "notify",
        "id":   msg["id"],
    })
}
```

### 菜单映射

将 JSON 配置中的 `menu` 数组映射为 `gogpu/systray` 的 `Menu`：

- `text` → `menu.Add(text, callback)` 或 `menu.AddCheckbox(text, checked, callback)`
- `checked` → 复选框状态
- `disabled` → `item.SetDisabled(true)`
- `submenu` → 递归构建子菜单
- `{"text": null}` → 分隔符 `menu.AddSeparator()`

每个菜单项的回调中，向 stdout 发送 `click` 事件：

```go
menu.Add("停止服务", func() {
    sendToParent(map[string]interface{}{
        "type":    "click",
        "id":      "toggle-service",
        "checked": false,
    })
})
```

## 各语言绑定的定位

`simple-tray-host` 的**核心交付物是预编译二进制 + IPC 协议**。各语言绑定是**可选的便利层**，不是项目的主体。

| 绑定 | 形态 | 职责 |
| :--- | :--- | :--- |
| **Kotlin/KMP** | Gradle 插件 + `expect/actual` | 自动提取当前平台二进制、注册打包任务、提供 `TrayHost` 类 |
| **Rust** | crate | 提供 `TrayHost::spawn()`、`on_event()` 等 API |
| **Python** | pip 包 | 提供 `TrayHost` 类，封装 `subprocess` + 管道 |
| **Node.js** | npm 包 | 提供 `TrayHost` 类，封装 `child_process` |

每个绑定都遵循同一套 IPC 协议。如果某个语言暂时没有绑定，用户也可以直接调用二进制，手动实现协议。

## 预编译与打包策略

**GitHub Releases**：为每个平台发布预编译二进制。

- `simple-tray-host-windows-x64.exe`
- `simple-tray-host-windows-arm64.exe`
- `simple-tray-host-macos-x64`
- `simple-tray-host-macos-arm64`
- `simple-tray-host-linux-x64`
- `simple-tray-host-linux-arm64`

**交叉编译命令示例**：

```bash
GOOS=windows GOARCH=amd64 go build -o simple-tray-host-windows-x64.exe
GOOS=darwin  GOARCH=arm64 go build -o simple-tray-host-macos-arm64
GOOS=linux   GOARCH=amd64 go build -o simple-tray-host-linux-x64
```

**各语言包**：各绑定将对应平台的二进制打包进自己的分发包中。例如 KMP 插件的 `resources/binaries/` 中包含所有平台的二进制，Gradle 在打包时自动选择当前平台。

**CI/CD**：GitHub Actions 矩阵构建，每个平台独立编译，产物汇总到 Releases 和对应的语言包中。

## 用户使用方式（以 KMP 为例）

```kotlin
// build.gradle.kts
plugins {
    id("io.github.simple-tray-host") version "1.0.0"
}
```

```kotlin
// 代码中
val tray = TrayHost()
tray.onEvent { event ->
    when (event.type) {
        "click" -> when (event.id) {
            "toggle-service" -> toggleService()
            "lang-zh" -> switchLanguage("zh-CN")
        }
    }
}
tray.start(configJson)

// 业务端主动发起通知
tray.notify(
    title = "服务已停止",
    body = "后台服务已成功停止运行。",
    icon = cacheIconPath  // 业务端管理的缓存路径
)
```

用户感知不到“托盘宿主”是一个独立进程。插件和运行时封装了所有细节。

## 交付物清单

1. `host/` 完整 Go 源码及 `go.mod`。
2. `bindings/kotlin/` Gradle 插件 + `TrayHost` 运行时。
3. `bindings/rust/`、`bindings/python/`、`bindings/node/` 的可选封装。
4. `resources/` 示例配置和国际化文件。
5. `docs/ipc-protocol.md` — 完整的 IPC 协议规范。
6. `README.md`，包含协议规范、构建说明、各语言使用示例。
7. `THIRD_PARTY_NOTICES.md`，声明 `gogpu/systray` 等实际引入的第三方库。
8. GitHub Actions 工作流，矩阵构建各平台二进制。

## 需要避免的反模式

- **不要**引入 CGO 或任何 C 依赖。`gogpu/systray` 的核心优势就是纯 Go。
- **不要**把项目定位为“KMP 专用”。KMP 只是消费方之一。
- **不要**复制 `gogpu/systray`、`getlantern/systray` 或 `dmikushin/tray` 的源码。
- **不要**在核心协议中引入任何语言特定的概念。
- **不要**让宿主进程管理通知图标的缓存。缓存由业务端负责，宿主只读路径。

## 命名说明

项目名为 `simple-tray-host`，强调三点：

- **simple**：API 极简，协议清晰，无多余抽象。
- **tray**：专注系统托盘与通知，不做窗口、不做其他。
- **host**：它是一个宿主进程，被父进程启动和管理，不是库，不是框架。