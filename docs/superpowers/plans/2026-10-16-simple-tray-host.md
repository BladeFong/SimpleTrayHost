# Simple Tray Host Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 构建独立、纯 Go 零 CGO、配置驱动的桌面系统托盘与通知宿主进程，通过 stdio + JSON Lines 协议与父进程高效通信。

**Architecture:** 宿主通过 `--config` 加载本地静态菜单树并由 `gogpu/systray` 递归构建原生系统托盘与项句柄映射；子菜单展开和 URL 点击（默认浏览器）完全在宿主本地自闭环；仅业务动作叶子项点击才向父进程派发 `click` 消息（勾选型菜单先本地翻转并在消息中携带 `checked` 状态）；支持父进程通过 `update` 指令定向更新已有菜单项属性（`text`, `checked`, `disabled`）；通过独立的 IPC 协程读写管道接收 `notify` 原生通知指令并即时回发 `ack`，父进程消亡或发送 `shutdown` 时毫秒级自杀注销。

**Tech Stack:** Go 1.25+（纯 Go，零 CGO）、`github.com/gogpu/systray`、`github.com/godbus/dbus/v5`（Linux D-Bus 通知）、`golang.org/x/sys/unix`（Linux PDEATHSIG）。

**Spec:**
- [`docs/superpowers/specs/2026-10-16-ipc-design.md`](https://github.com/BladeFong/SimpleTrayHost/blob/main/docs/superpowers/specs/2026-10-16-ipc-design.md)
- [`docs/superpowers/specs/2026-10-16-lifecycle-design.md`](https://github.com/BladeFong/SimpleTrayHost/blob/main/docs/superpowers/specs/2026-10-16-lifecycle-design.md)
- [`docs/superpowers/specs/2026-10-16-tray-menu-design.md`](https://github.com/BladeFong/SimpleTrayHost/blob/main/docs/superpowers/specs/2026-10-16-tray-menu-design.md)
- [`docs/superpowers/specs/2026-10-16-notification-design.md`](https://github.com/BladeFong/SimpleTrayHost/blob/main/docs/superpowers/specs/2026-10-16-notification-design.md)
- [`docs/ipc-protocol.md`](https://github.com/BladeFong/SimpleTrayHost/blob/main/docs/ipc-protocol.md)

## Global Constraints

- **零 CGO 约束**：严禁引入任何 CGO 依赖，所有平台接口采用系统调用或纯 Go 封装，保证交叉编译能力。
- **协议收敛契约**：严格限定 7 类原子 IPC 消息（`ready`, `click`, `update`, `notify`, `ack`, `shutdown`, `error`），不得新增未约定字段。
- **本地自闭环原则**：菜单展开/跳转与 `url` 调浏览器完全本地处理，绝不向上层父进程发送任何 IPC 导航事件；勾选菜单由宿主本地即时翻转 UI。
- **缓存只读原则**：宿主对通知大图标绝对路径仅作只读访问，不负责下载或缓存清理。
- **退出码体系**：Exit Code 0 为正常退出或随父进程消亡，Exit Code 1 为配置或托盘初始化致命错误。
- **平台构建标签隔离**：Linux 专有调用（`unix.Prctl`）必须带有 `//go:build linux`；POSIX 信号 `SIGHUP` 必须带有 `//go:build !windows`。

## Review Focus

1. **父进程崩溃孤儿驻留**：stdin 读到 `io.EOF` 时必须立即触发 `ExitGuard(0)` 注销并退出，不得因主线程事件循环阻塞而残留进程或幽灵托盘。
2. **大图标不可读或损坏**：`notify` 遇到文件不存在时必须发出非致命错误 `RESOURCE_NOT_FOUND`，但绝不中断通知弹出与 `ack` 回发。
3. **单行 JSON 超过 64KB 异常输入**：stdin 读取器必须排空并丢弃超长异常输入，发出非致命错误 `INVALID_JSON` 并恢复监听，杜绝阻塞挂死。
4. **D-Bus 通知 ID 映射表内存膨胀**：Linux 原位刷新映射表必须限制最大容量（512 条）并执行淘汰，防止持续通知导致无界内存泄漏。
5. **Windows 浏览器调起安全隐患**：调起浏览器必须使用 `cmd /c start ""` 并前置空窗口标题，杜绝参数注入与误识别。

---

## Task Decomposition

### Task 1: 项目脚手架与配置解析模块 (Config Module)

**Files:**
- Create: `host/go.mod`
- Create: `host/config/config.go`
- Test: `host/config/config_test.go`

**Interfaces:**
- Produces:
  ```go
  type MenuItem struct {
      ID       string      `json:"id,omitempty"`
      Text     *string     `json:"text"`
      URL      string      `json:"url,omitempty"`
      Checked  *bool       `json:"checked,omitempty"`
      Disabled bool        `json:"disabled,omitempty"`
      Submenu  []MenuItem  `json:"submenu,omitempty"`
  }
  type Config struct {
      Icon    string     `json:"icon"`
      Tooltip string     `json:"tooltip"`
      Menu    []MenuItem `json:"menu"`
  }
  func LoadConfig(path string) (*Config, error)
  func ValidateConfig(cfg *Config) error
  ```

- [x] **Step 1: 编写配置解析失败与校验单元测试**
  在 `host/config/config_test.go` 中编写针对合法配置解析、必填字段缺失、重复 `id` 冲突检测、`url` 与 `id` 互斥校验、`checked` 字段仅允许在动作项出现的单元测试。
- [x] **Step 2: 运行测试验证失败**
  运行 `go test ./config/...` 确认由于文件不存在而失败。
- [x] **Step 3: 初始化 Go 模块并实现配置解析与深度校验**
  创建 `host/go.mod` 并引入依赖；在 `host/config/config.go` 中实现 `LoadConfig` 与 `ValidateConfig`，通过深度优先遍历校验整棵菜单树的叶子动作 `id` 全局唯一性，约束 `checked` 语义。
- [x] **Step 4: 运行测试验证全部通过**
  运行 `go test -v ./config/...` 确认测试通过。
- [x] **Step 5: 确认并记录成果**
  验证 `host/config` 模块输出完整性。

---

### Task 2: IPC 协议与 stdio 缓冲管道通信层 (IPC Module)

**Files:**
- Create: `host/ipc/protocol.go`
- Create: `host/ipc/reader.go`
- Create: `host/ipc/writer.go`
- Test: `host/ipc/ipc_test.go`

**Interfaces:**
- Consumes: 无（基础协议层）
- Produces:
  ```go
  type MessageType string
  type OutgoingMessage interface{}
  type ReadyMsg struct { Type string; PID int; Protocol int }
  type ClickMsg struct { Type string; ID string; Checked *bool }
  type UpdateMsg struct { Type string; ID string; Text *string; Checked *bool; Disabled *bool }
  type AckMsg struct { Type string; Ref string; ID string }
  type ErrorMsg struct { Type string; Code string; Message string; Fatal bool }
  type NotifyMsg struct { Type string; ID string; Title string; Body string; Icon string; Urgency string; Timeout *int }
  type ShutdownMsg struct { Type string }

  type Writer struct { /* stdout thread-safe buffered channel */ }
  func NewWriter(out io.Writer) *Writer
  func (w *Writer) Send(msg OutgoingMessage) error
  func (w *Writer) Close()

  type Reader struct { /* bufio line reader with 64KB recovery */ }
  func NewReader(in io.Reader, onUpdate func(UpdateMsg), onNotify func(NotifyMsg), onShutdown func(), onError func(ErrorMsg)) *Reader
  func (r *Reader) Listen() error
  ```

- [x] **Step 1: 编写 IPC 消息编解码与边界异常测试**
  在 `host/ipc/ipc_test.go` 中编写测试：7 类消息 JSON 序列化、CRLF 尾部剥离、超过 64KB 单行超限排空与恢复、并发调用 `Writer.Send` 线程安全输出、`update` 指令反序列化与路由。
- [x] **Step 2: 运行测试验证失败**
  运行 `go test ./ipc/...` 确认失败。
- [x] **Step 3: 实现协议类型、安全 Reader 与带缓冲 Writer**
  - 在 `host/ipc/protocol.go` 中定义标准消息结构体（包含 `UpdateMsg` 与 `ClickMsg.Checked`）。
  - 在 `host/ipc/writer.go` 中实现带有容量 256 channel 的安全输出写入器，保障单行原子输出与自动换行。
  - 在 `host/ipc/reader.go` 中实现使用 `bufio.Reader` 的行扫描器，遇到超长行自动排空并派发 `INVALID_JSON` 告警；路由 `update` 指令。
- [x] **Step 4: 运行测试验证全部通过**
  运行 `go test -v ./ipc/...` 确认测试通过。
- [x] **Step 5: 确认并记录成果**
  验证 `host/ipc` 编解码及缓冲背压稳定性。

---

### Task 3: 跨平台系统默认浏览器调起助手 (Browser Helper)

**Files:**
- Create: `host/tray/browser.go`
- Create: `host/tray/browser_windows.go`
- Create: `host/tray/browser_other.go`
- Test: `host/tray/browser_test.go`
- Test: `host/tray/browser_windows_test.go`
- Test: `host/tray/browser_other_test.go`

**Interfaces:**
- Produces:
  ```go
  func LaunchBrowser(rawURL string) error
  func SetCommandRunner(runner func(name string, args ...string) error) func()
  func ResetCommandRunner()
  ```

- [x] **Step 1: 编写浏览器命令参数与安全校验单元测试**
  在 `host/tray/browser_test.go` 中测试：URL 合法性校验（禁止 file://、javascript: 等非法协议）、Windows / macOS / Linux 命令行构造（验证 Windows `cmd /c start ""` 空标题保护）、并发安全性与进程回收。
- [x] **Step 2: 运行测试验证失败**
  运行 `go test ./tray/...` 确认失败。
- [x] **Step 3: 实现平台浏览器拉起逻辑**
  - 在 `host/tray/browser_windows.go` 中实现 `exec.Command("cmd", "/c", "start", "", url).Start()`。
  - 在 `host/tray/browser_other.go` 中实现 Linux (`xdg-open`) 与 macOS (`open`) 浏览器启动。
  - 在 `host/tray/browser.go` 中实现安全校验、并发锁与异步进程资源回收。
- [x] **Step 4: 运行测试验证全部通过**
  运行 `go test -v -race ./tray/...` 确认全部通过。
- [x] **Step 5: 确认并记录成果**
  跨平台浏览器调起实现完毕并通过全量测试。

---

### Task 4: 配置驱动原生系统托盘与菜单构建引擎 (Tray Menu Engine)

**Files:**
- Create: `host/tray/menu.go`
- Test: `host/tray/menu_test.go`

**Interfaces:**
- Consumes: `host/config.Config`, `host/config.MenuItem`, `host/tray.LaunchBrowser`
- Produces:
  ```go
  type MenuEngine struct { /* tray & menu builder, handle index */ }
  func NewMenuEngine(cfg *config.Config, onClick func(actionID string, checked *bool)) *MenuEngine
  func (m *MenuEngine) Build() error
  func (m *MenuEngine) UpdateItem(id string, text *string, checked *bool, disabled *bool) error
  ```

- [x] **Step 1: 编写托盘菜单构建与属性定向更新测试**
  在 `host/tray/menu_test.go` 中测试：菜单项原生映射、句柄索引登记、勾选项本地点击翻转、`UpdateItem` 动态调整标题/勾选/禁用、未找到 ID 抛出 `ITEM_NOT_FOUND`。
- [x] **Step 2: 运行测试验证失败**
  运行 `go test ./tray/...` 确认失败。
- [x] **Step 3: 实现托盘菜单构建引擎与定向更新能力**
  - 在 `host/tray/menu.go` 中实现 `Build()`：递归遍历 `Config.Menu`，对 `url` 项绑定 `LaunchBrowser` 本地直调；对普通动作项与勾选项分别调用 `systray.AddMenuItem` 与 `systray.AddMenuItemCheckbox`；对 `disabled: true` 项设置置灰；收集全部具有 `id` 的原生项句柄至线程安全映射表 `map[string]*systray.MenuItem`。
  - 实现勾选型项点击事件：本地即时翻转 UI 状态并向回调传递最新 `checked` 布尔值。
  - 实现 `UpdateItem(id string, text *string, checked *bool, disabled *bool) error`：$O(1)$ 查找原生句柄并安全调用 `SetTitle`、`Check/Uncheck`、`Enable/Disable`。
- [x] **Step 4: 运行测试验证全部通过**
  运行 `go test -v ./tray/...` 确认测试通过。
- [x] **Step 5: 确认并记录成果**
  验证托盘菜单树构建与定向属性微调完整闭环。

---

### Task 5: 跨平台原生系统通知分发引擎 (Notification Module)

**Files:**
- Create: `host/notify/notify.go`
- Create: `host/notify/notify_linux.go`
- Create: `host/notify/notify_windows.go`
- Create: `host/notify/notify_darwin.go`
- Test: `host/notify/notify_test.go`

**Interfaces:**
- Consumes: `host/ipc.NotifyMsg`, `host/ipc.Writer`
- Produces:
  ```go
  type Notifier interface {
      Show(msg ipc.NotifyMsg) error
  }
  type Dispatcher struct { /* async worker queue */ }
  func NewDispatcher(notifier Notifier, writer *ipc.Writer) *Dispatcher
  func (d *Dispatcher) Post(msg ipc.NotifyMsg)
  func (d *Dispatcher) Close()
  ```

- [x] **Step 1: 编写通知参数默认值、大图标回退与 LRU 映射测试**
  在 `host/notify/notify_test.go` 中编写测试：timeout 默认 5000ms、urgency 级别映射、大图标不存在时产生 `RESOURCE_NOT_FOUND` 但通知继续派发、Linux D-Bus ID 映射表上限 512 条超额淘汰。
- [x] **Step 2: 运行测试验证失败**
  运行 `go test ./notify/...` 确认失败。
- [x] **Step 3: 实现平台原生通知派发器与异步回执管道**
  - 在 `host/notify/notify.go` 中实现带容量限制的 bounded map 及异步 worker 派发器，派发后调用 `writer.Send(AckMsg)`.
  - 在 `host/notify/notify_linux.go` 中对接 `godbus/dbus/v5` 的 `org.freedesktop.Notifications`，支持 `replacesId` 原位更新。
  - 在 `host/notify/notify_windows.go` 中通过纯 Go `syscall.SyscallN` 直调 Win32 `Shell_NotifyIconW(NIF_INFO)`，通过 `image/png` 解码大图标生成 HICON。
  - 在 `host/notify/notify_darwin.go` 中实现 macOS 裸二进制安全降级展示。
- [x] **Step 4: 运行测试验证全部通过**
  运行 `go test -v ./notify/...` 确认测试通过。
- [x] **Step 5: 确认并记录成果**
  验证跨平台通知抽象与降级自愈逻辑。

---

### Task 6: 进程生命周期守护与防孤儿防线 (Lifecycle Module)

**Files:**
- Create: `host/lifecycle/lifecycle.go`
- Create: `host/lifecycle/lifecycle_linux.go`
- Create: `host/lifecycle/lifecycle_other.go`
- Create: `host/lifecycle/signals_posix.go`
- Create: `host/lifecycle/signals_windows.go`
- Test: `host/lifecycle/lifecycle_test.go`

**Interfaces:**
- Consumes: 底层托盘退出句柄
- Produces:
  ```go
  func SetupParentDeathSignal() error
  func SetupSignalHandler(onExit func(int))
  type ExitGuard struct { /* sync.Once cleanup */ }
  func NewExitGuard(cleanups ...func()) *ExitGuard
  func (g *ExitGuard) Exit(code int)
  ```

- [x] **Step 1: 编写 ExitGuard 幂等性与退出码单元测试**
  在 `host/lifecycle/lifecycle_test.go` 中测试 `ExitGuard.Exit(0)` 重复调用时清理回调仅触发一次。
- [x] **Step 2: 运行测试验证失败**
  运行 `go test ./lifecycle/...` 确认失败。
- [x] **Step 3: 实现三道防孤儿防线与平台信号隔离**
  - 在 `host/lifecycle/lifecycle_linux.go` 中使用 `//go:build linux` 封装 `unix.Prctl(unix.PR_SET_PDEATHSIG, uintptr(syscall.SIGTERM), 0, 0, 0)`。
  - 在 `host/lifecycle/lifecycle_other.go` 中提供空实现存根。
  - 在 `host/lifecycle/signals_posix.go` 中使用 `//go:build !windows` 监听 `SIGINT`, `SIGTERM`, `SIGHUP`。
  - 在 `host/lifecycle/signals_windows.go` 中仅监听 `SIGINT`, `SIGTERM`。
  - 在 `host/lifecycle/lifecycle.go` 中实现 `sync.Once` 幂等清理器与 stdin EOF 快速自杀机制。
- [x] **Step 4: 运行测试验证全部通过**
  运行 `go test -v ./lifecycle/...` 确认测试通过。
- [x] **Step 5: 确认并记录成果**
  验证 ExitGuard 与多平台信号绑定正确性。

---

### Task 7: 主程序集成装配与端到端集成测试 (Assembly & Integration)

**Files:**
- Create: `host/main.go`
- Test: `host/integration_test.go`

**Interfaces:**
- Consumes: `host/config`, `host/ipc`, `host/tray`, `host/notify`, `host/lifecycle`, `gogpu/systray`
- Produces: `simple-tray-host` 可执行产物

- [x] **Step 1: 编写子进程端到端集成测试**
  在 `host/integration_test.go` 中启动编译后的宿主进程，模拟 stdin/stdout 交互：
  - 启动后接收 `ready` 握手（验证 `pid` 与 `protocol: 1`）。
  - 向 stdin 注入 `notify` 指令，断言收到匹配的 `ack`。
  - 向 stdin 注入 `update` 指令，断言收到匹配的 `ack`。
  - 向 stdin 注入 `shutdown` 指令，断言子进程退出且退出码为 0。
- [x] **Step 2: 运行测试验证失败**
  运行测试验证由于缺少 `main.go` 入口而失败。
- [x] **Step 3: 实现 `main.go` 全流程编排**
  - 开头调用 `runtime.LockOSThread()` 锁定主线程。
  - 解析命令行 `--config` 参数并读取配置；配置失败输出 `CONFIG_ERROR` 并 Exit Code 1。
  - 设置 `SetupParentDeathSignal()` 与信号监听器。
  - 实例化 `ipc.Writer`、`notify.Dispatcher`、`tray.MenuEngine`。
  - 调用 `systray.Run(onReady, onExit)`：
    - `onReady`: 递归构建托盘与菜单，输出 `ready` 消息，启动 `ipc.Reader` 协程侦听 stdin；若读到 EOF 立即触发 `ExitGuard(0)`。
    - `onExit`: 原生注销托盘句柄。
- [x] **Step 4: 运行集成测试验证通过**
  运行 `go test -v -run TestEndToEnd ./...` 验证子进程生命周期闭环。
- [x] **Step 5: 确认并记录成果**
  全量单元测试与端到端测试均绿色通过。

---

## Self-Review Checklist

1. **Spec Coverage**:
   - 7 类原子 IPC 消息（`ready`, `click`, `update`, `notify`, `ack`, `shutdown`, `error`）均在 Task 2、Task 4、Task 7 中完整覆盖。
   - 配置驱动、本地展开、URL 调浏览器（`cmd /c start ""`）在 Task 1、Task 3 覆盖。
   - 托盘原生构建、句柄索引与动态属性微调（`UpdateItem`）在 Task 4 覆盖。
   - Linux D-Bus 原位刷新、内存上限 512、Windows PNG 解码在 Task 5 覆盖。
   - 三道防孤儿防线、Linux `PR_SET_PDEATHSIG` 条件编译、退出码 0/1 在 Task 6 覆盖。
   - `runtime.LockOSThread()` 与真实 `ready` 握手在 Task 7 覆盖。
2. **Step Scan**: 每个任务步骤均为“写测试 -> 验证失败 -> 实现代码 -> 验证通过 -> 确认成果”，无“TBD”或模糊步骤。
3. **Type Consistency**: 各任务间接口签名严格一致（如 `MenuItem`, `Config`, `UpdateMsg`, `NotifyMsg`, `AckMsg`, `ExitGuard`）。
4. **Review Focus**: 5 大核心边界故障全部在 Task 2、Task 3、Task 4、Task 5、Task 6 中显式编写了针对性测试步骤。
5. **Proportion**: 结构紧凑聚焦，重在接口契约与测试断言，不冗余堆砌业务源码实现。
