# 项目总体进度日志 (Progress Log)

### 2026-10-19 — 基于审查加固相对路径图标寻址、属性更新类型隔离与协议参数边界

- 相对路径图标基于配置文件目录寻址（`host/main.go`）：当 `cfg.Icon` 为相对路径时，优先探测相对于配置文件所在目录（`filepath.Join(filepath.Dir(configPath), cfg.Icon)`）；若存在则使用该路径，若不存在回退为相对当前工作目录解析，严格对齐 `config.schema.json` 契约。
- 菜单项属性定向更新类型隔离与 URL 告警（`host/tray/`）：导出哨兵错误 `ErrItemNotCheckable`，在 `MenuEngine.UpdateItem` 中当 `checked != nil` 时前置核验项的可勾选性并拦截非法注入；URL 点击触发 `LaunchBrowser` 失败时向 `os.Stderr` 规范输出警告日志。
- 配置语义静态校验增强与通用图标（`host/config/`, `resources/common/`）：增加菜单项文本空白过滤、ID 无首尾空白校验与 URL Scheme/Host 合法性前置校验；生成标准 32x32 RGBA PNG 示例图标并对齐配置模板。
- 通知超时负数防御校验（`host/ipc/`）：在 `TypeNotify` 消息解析中增加负数超时拦截，遇到非法负数即刻向父进程发送非致命 `INVALID_JSON` 错误并拦截派发，消除跨平台底层无符号整数转换溢出。
- 质量保证与审查闭环：全模块单元测试与集成测试全绿（包含 20 个集成测试分支与 87 个跨模块测试），全平台交叉编译验证无误，审查确认通过。

### 2026-10-19 — 基于审查加固全模块并发安全、协议时序与平台兼容性并达成双 Approve

- 托盘事件循环与清理时序闭环（`host/main.go`, `host/demo.go`）：纠正 `ExitGuard` 依赖逆序清理（`dispatcher.Close()` $\rightarrow$ `trayIcon.Remove()` $\rightarrow$ `writer.Close()`），确保挂起通知排空；`trayIcon.Run()` 异常时向父进程回发 `TRAY_INIT_FAILED` 致命错误帧。
- 协议边界校验与写通道防死锁（`host/ipc/`）：在 `TypeNotify` 中增加 `title`/`body` 必填参数校验及空白过滤拦截；`Writer.Close()` 增加 1 秒超时控制与 `ErrWriterDrainTimeout`，消除父进程死锁导致的宿主关机挂起。
- 退出异常隔离与 Linux 防孤儿（`host/lifecycle/`）：`ExitGuard` 遍历清理项为每个回调增加闭包 `defer recover()` 异常隔离；Linux 下设置 `PR_SET_PDEATHSIG` 后立即核验 `os.Getppid() == 1` 并自杀防孤儿。
- Windows 浏览器调起原生重构（`host/tray/`）：彻底废除 `cmd /c start ""` 命令行拼接，改为纯 Win32 `ShellExecuteW` 原生系统调用，彻底杜绝命令行 `&` 截断与 CMD 黑框。
- Windows 托盘隔离与 Linux D-Bus 加固（`host/notify/`）：Win32 托盘窗口查找增加当前进程 PID 严格校验；为 `WindowsNotifier` 实现 `Close()` 销毁隐藏窗口并注销图标；Linux D-Bus 连接初始化采用并发安全的双重检查锁定（DCL）；底层通知失败向 `os.Stderr` 规范打印警告。
- 质量保证与双 Approve：全模块单元测试与集成测试全绿，通过零竞态（`-race`）与全平台交叉编译验证，两份审查报告正式评定为 `Approve`。

### 2026-10-18 — 编写 GitHub 仓库官方 README.md 与集成指南

- 完善开源仓库主页文档：在根目录创建 `README.md`，面向开发者详尽阐述“单入口伴生进程架构”、资源存放约定（`resources/`）、自动化集成配置（Git Submodule / 构建脚本自动拉取）、单行交叉编译打包流水线、业务主程序运行时生命周期管理与 IPC 协议速查。

### 2026-10-18 — Windows 高分屏 High-DPI 渲染适配与字体清晰化闭环

- 高分屏菜单清晰度优化：在 `host/dpi_windows.go` 中通过 `user32.dll` 声明 `SetProcessDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)`（并向下兼容 `SetProcessDpiAwareness` 与 `SetProcessDPIAware`）。
- 解决高分辨率显示器（125%/150%/200% 缩放）下上下文菜单因系统位图拉伸造成的字体模糊，实现 1:1 物理像素矢量渲染与 ClearType 亚像素抗锯齿。

### 2026-10-18 — Windows 托盘通知挂接复用、Critical 警报区分与通知中心归档结论明确

- 活跃托盘窗口复用：在 `host/notify/notify_windows.go` 中通过 `FindWindowExW` 动态定位 `GoGPUSystrayMsg` 托盘窗口，直接向既有托盘句柄发送 `NIM_MODIFY` 发射通知，杜绝重复创建窗口导致的幽灵占位与托盘图标被隐藏问题。
- 紧急通知分级支持：`critical` 级别通知准确配置 `NIIF_ERROR`（0x03），触发系统红色错误警示角标与警告音；`normal` 级别配置 `NIIF_INFO`（0x01）。
- 确认 Windows 通知中心归档约束：实测与技术求证确认 `Shell_NotifyIconW` 气泡通知为 Transient 瞬时类型，不留存 `Win + N` 操作中心；确立宿主免注册表污染的便携式设计边界。
- 编译期测试预览隔离闭环：引入 `host/demo.go`（`//go:build demo`）与 `host/demo_stub.go`（`//go:build !demo`），通过 `go build -tags demo` 产出内置测试数据的可交互预览程序 `bin/simple-tray-preview.exe` 与双击脚本 `bin/run-preview.bat`，保证正式包 `bin/simple-tray-host.exe` 零测试代码污染。

### 2026-10-18 — 完成 Task 7 主程序集成装配与端到端集成测试全绿闭环

- 主程序集成装配（`host/main.go`）：
  - 首行 `runtime.LockOSThread()` 严格锁定主 OS 线程。
  - 参数校验与防御：解析 `--config` 命令行参数，严格校验非空与纯空格，遇到异常向 stdout 输出规范化单行 JSON Lines `CONFIG_ERROR` 致命错误并以 Exit Code 1 退出。
  - 启动链路装配：绑定 Linux `PR_SET_PDEATHSIG` 父进程消亡信号，加载并校验配置，实例化 `ipc.Writer`、`notify.Dispatcher` 与 `tray.MenuEngine`。
  - 图标与菜单构建：根据配置递归构建原生菜单树，加载托盘图标（文件不存在时向 stderr 输出 warning 并平滑降级），登记 `ExitGuard` 析构链（托盘注销 → 派发器排空 → IPC 写入器刷盘）与跨平台信号监听。
  - 握手与消息监听：向 stdout 发射 `ready` 握手消息（包含当前 `pid` 与 `protocol: 1`），启动 stdin `ipc.Reader` 异步监听协程，处理 `update`、`notify`、`shutdown`、`error` 与 `EOF`，最终进入 `trayIcon.Run()` 原生事件循环。
- 端到端集成测试闭环（`host/integration_test.go`）：
  - 覆盖命令行参数异常（缺失、纯空格、不存在文件、非法 JSON、语义校验失败）退出码 1 与 `CONFIG_ERROR` 输出。
  - 覆盖真实子进程启动、`ready` 握手、`update` 定向微调与 `ack` 回执、`notify` 派发与 `ack` 回执、`shutdown` 干净退出（Code 0）。
  - 覆盖 stdin EOF 管道破裂时防孤儿自动退出（Code 0）与 POSIX 信号优雅退出。
  - 覆盖运行时非致命 IPC 错误（`INVALID_JSON`、`ITEM_NOT_FOUND`、`RESOURCE_NOT_FOUND`、`UNKNOWN_TYPE`）以及图标读取失败/空文件时的平滑降级。
- 全量质量验收：`go test -race ./...` 全部通过（零竞态），`GOOS=windows` 与 `GOOS=darwin` 交叉编译全绿，纯 Go 零 CGO 约束完备。

### 2026-10-17 — 完成 Task 6 进程生命周期守护与防孤儿防线落地与全量测试闭环

- 实现 `ExitGuard` 幂等注销守卫：在 `host/lifecycle/lifecycle.go` 中基于 `sync.Once` 与 `atomic.Bool` 确保清理回调按 FIFO 顺序执行且仅执行一次，支持自定义 `exitFn` 便于单测与状态实时感知。
- 实现 Linux 父进程死亡信号绑定：在 `host/lifecycle/lifecycle_linux.go` 中通过 `unix.Prctl` 将父进程死亡信号绑定为 `SIGTERM`，非 Linux 平台提供空实现存根（`lifecycle_other.go`）。
- 跨平台信号隔离与优雅退出：
  - POSIX（`signals_posix.go`）：监听 `SIGINT`、`SIGTERM`、`SIGHUP` 并在触发时调用 `onExit(0)`，提供注销 `stop` 函数。
  - Windows（`signals_windows.go`）：仅监听 `SIGINT` 与 `SIGTERM`，严格隔离 Windows 未定义的 `SIGHUP` 常量。
- 全量测试闭环：在 `host/lifecycle/*_test.go` 中编写 10 个测试用例，覆盖率达 94.1%，`-race` 检测零竞争，Windows 与 Darwin 交叉编译全部通过。

### 2026-10-17 — 完成 Task 5 跨平台系统通知分发引擎落地与全量测试闭环

- 实现 `Dispatcher` 异步通知队列：在 `host/notify/notify.go` 中提供容量 256 channel 缓冲与后台 worker 协程，支持超时兜底（默认 5000ms、0 为常驻）、只读图标检查（文件不存在或为目录触发非致命 `RESOURCE_NOT_FOUND` 降级剥离）、快速回发 `ack` 以及 `Close` 优雅排空。
- 维护容量上限 512 的 `BoundedIDMap`：支持 FIFO 淘汰与清槽引用，保证长周期通知不发生内存泄漏。
- 落地跨平台原生通知驱动：
  - Linux（`notify_linux.go`）：直调 Session D-Bus `org.freedesktop.Notifications.Notify`，支持 `replacesID` 原位刷新、urgency 级别映射与断网自动重连自愈。
  - Windows（`notify_windows.go`）：纯 Go 封装 Win32 `Shell_NotifyIconW(NIF_INFO)`，支持 PNG 图标解码转 HICON 与安全降级。
  - macOS（`notify_darwin.go`）：基于 5s 超时上下文安全调起 `osascript` 桌面通知，绕过裸二进制签名限制。
  - 兜底（`notify_other.go`）：提供空实现存根。
- 全量测试闭环：在 `host/notify/*_test.go` 中编写 19 个测试套件，语句覆盖率达到 94.8%，跨模块联动（IPC）验证全绿，`-race` 检测零竞争，全平台交叉编译通过。

### 2026-10-17 — 完成 Task 4 配置驱动原生系统托盘与菜单构建引擎落地与全量测试闭环

- 实现 `MenuEngine`：在 `host/tray/menu.go` 中递归构建菜单树，支持分割线、URL 外部跳转自闭环、多级嵌套子菜单容器、复选框动作项与普通业务动作项。
- 落地原生句柄索引与定向更新：基于 `sync.RWMutex` 线程安全字典缓存带 ID 的 `*systray.MenuItem` 句柄；实现 `UpdateItem` 支持 $O(1)$ 微调标题、勾选状态与置灰状态。
- 复选框自闭环与无锁回调：复选框项点击时本地即时翻转 UI 标记并上报带 `checked` 的事件；外部回调均在锁外触发，彻底杜绝重入死锁。
- 全量测试闭环：在 `host/tray/menu_test.go` 中编写 28 个测试套件，全面覆盖递归构建、URL 拦截、复选框本地翻转、动态属性更新、重入防死锁及 80 协程并发竞态检测（`-race` 零竞态全部通过）。

### 2026-10-17 — 完成 Task 3 跨平台浏览器调起助手落地与全量测试闭环

- 实现跨平台默认浏览器调起：在 `host/tray/browser.go` 中提供 URL 校验（仅支持 `http` / `https` 协议并阻断注入）、非阻塞启动（`Start()`）与协程异步回收进程（`cmd.Wait()`），提供 `sync.RWMutex` 保护的可替换 `commandRunner` 测试桩。
- 平台命令隔离：`browser_windows.go`（`cmd /c start ""` 前置空标题防窗口名劫持）与 `browser_other.go`（Linux `xdg-open`、macOS `open`）。
- 全量测试闭环：语句覆盖率达 97.4%，全平台交叉编译验证无误，并发安全与竞态检测（`-race`）全部通过。

### 2026-10-17 — 引入菜单项属性定向微调（update）与复选框状态支持

- 结构静态与属性动态解耦：维持菜单树骨架由 `config.json` 静态穷尽定义（禁止增删节点），同时支持父进程下发轻量 `update` 指令定向微调指定项的展示文本（Summary 摘要）、勾选标记（Checked）与置灰可用状态（Disabled），宿主 $O(1)$ 更新原生句柄并回复 `ack`。
- 复选框项本地翻转自闭环：菜单配置支持可选 `"checked": boolean`；用户点击时宿主在本地直接翻转并刷新原生 UI，同时上报携带最新状态的 `click` 事件（`{"type":"click","id":"...","checked":bool}`），父进程单向感知。
- 同步更新 IPC 协议规范 [`docs/ipc-protocol.md`](docs/ipc-protocol.md)、配置模式规范 [`resources/common/config.schema.json`](resources/common/config.schema.json)、配置示例 [`resources/common/config.json`](resources/common/config.json) 及各模块设计文档。

### 2026-10-16 — 基于审查完善跨平台鲁棒性规范与配置约束

- 完善生命周期守护：明确 Linux `unix.Prctl` 系统调用使用 `//go:build linux` 独立文件隔离；跨平台统一监听 `SIGINT` 与 `SIGTERM`，针对 Windows Go 未定义的 `SIGHUP` 采用条件编译隔离，防范跨平台编译失败；移除无调用场景的 Exit Code 2，统一退出码体系为 0（正常）与 1（致命错误）。
- 完善托盘与菜单：Windows 平台执行浏览器调起命令改用安全的 `cmd /c start ""`，消除 `rundll32` 参数注入与转义脆弱性隐患；菜单配置项支持可选 `"disabled": true` 属性用于置灰常驻展示状态；产出配置模式标准验证规范 [`resources/common/config.schema.json`](resources/common/config.schema.json)。
- 完善系统通知：针对 Linux D-Bus 原位替换映射表引入固定容量上限（默认 512 条）与淘汰机制，杜绝长周期高频通知下的内存泄漏；明确 Windows 平台 PNG 格式图标基于 Go 标准库解码并生成 HICON，异常时平滑降级为标准系统图标。
- 完善 IPC 协议与文档：剔除无调用场景的死错误码 `INVALID_PROTOCOL`；修复 `docs/generation-prompt.md` 相对链接与 `AGENTS.md` 协议检查清单引用；同步更新各模块设计规范与模块记录。

### 2026-10-16 — 补充内置 URL 动作直接调起浏览器规范

- 菜单配置扩充 `url` 属性：点击后由宿主直接异步调用系统默认浏览器打开网页（Linux: `xdg-open`、macOS: `open`、Windows: `rundll32`），本地自闭环，完全不上报 IPC。
- 业务动作项（带 `id` 且无 `url`）才向父进程上报 `click` 事件。
- 更新配置模板 [`resources/common/config.json`](resources/common/config.json)。
- 同步更新设计规范 [`docs/superpowers/specs/2026-10-16-tray-menu-design.md`](docs/superpowers/specs/2026-10-16-tray-menu-design.md) 与协议规范 [`docs/ipc-protocol.md`](docs/ipc-protocol.md)。

### 2026-10-16 — 重构确立“配置完全驱动 + 极简 IPC”架构，全面瘦身

- 彻底剔除过度工程化的动态菜单协议（删除 `init` / `update` / `patch` 及动态状态同步）。
- 确立配置驱动原则：托盘图标、提示文本、菜单层级结构完全由本地 `config.json` 静态穷尽定义。
- 确立层级导航本地自闭环原则：子菜单展开与层级跳转 100% 由宿主在本地 UI 线程处理，严禁向父进程上报 IPC 噪音。
- IPC 通信协议极致收敛为 6 类原子消息：`ready`, `click` (仅叶子动作), `notify`, `ack`, `shutdown`, `error`。
- 创建配置模板文件 [`resources/common/config.json`](resources/common/config.json)。
- 重写并同步全量设计规范：
  - [`docs/ipc-protocol.md`](docs/ipc-protocol.md)
  - [`docs/superpowers/specs/2026-10-16-ipc-design.md`](docs/superpowers/specs/2026-10-16-ipc-design.md)
  - [`docs/superpowers/specs/2026-10-16-tray-menu-design.md`](docs/superpowers/specs/2026-10-16-tray-menu-design.md)
  - [`docs/superpowers/specs/2026-10-16-lifecycle-design.md`](docs/superpowers/specs/2026-10-16-lifecycle-design.md)
  - [`docs/superpowers/specs/2026-10-16-notification-design.md`](docs/superpowers/specs/2026-10-16-notification-design.md)
- 同步更新模块文档 `modules/ipc.md`、`modules/tray_menu.md`、`modules/lifecycle.md`。

### 2026-10-16 — 完成系统原生通知模块独立头脑风暴与详细设计规范落地

- 排查并闭环原生通知分发核心架构决策：
  1. 确立 Linux D-Bus `org.freedesktop.Notifications` 原位更新（`replacesId`）机制，复用业务 ID 平滑刷新未关闭通知，杜绝通知栏刷屏。
  2. 确立 Windows 纯 Go Win32 `Shell_NotifyIconW(NIF_INFO)` 现代 Toast 自动升格机制，免除 WinRT AUMID 复杂注册包袱。
  3. 确立 macOS 裸可执行文件无 Bundle 场景下的平稳降级策略，优先保证通知正文 100% 呈现在通知中心。
  4. 确立大图标异常时的“降级不中断”自愈规则：文件不可读时上报 `RESOURCE_NOT_FOUND`，但照常弹出文本通知并回复 `ack`。
  5. 明确通知采用独立 worker 协程异步发射，杜绝阻塞主消息循环与 IPC 读取。
- 产出独立规范文档 [`docs/superpowers/specs/2026-10-16-notification-design.md`](docs/superpowers/specs/2026-10-16-notification-design.md)。
- 同步更新模块文档 [`modules/notification.md`](modules/notification.md)。

### 2026-10-16 — 完成托盘与菜单调度模块独立头脑风暴与详细设计规范落地

- 排查并闭环托盘与菜单调度核心架构决策：
  1. 确立复选框单向数据流载荷定义：点击事件直接上报用户目标意图 `!current`，原生状态绝不自反转，由父进程 `patch` 决策。
  2. 确立代际计数器（Generation Counter）机制：每次 `update` 代际递增，彻底丢弃旧代际原生幽灵点击回调。
  3. 确立深度优先递归 ID 唯一性校验，出现重复立即拒绝并上报 `DUPLICATE_ITEM_ID`。
  4. 扩展 `patch` 支持顶层可选 `tooltip` 增量更新，避免为修改悬停文本而全量重建菜单。
  5. 明确所有底层原生 UI 调用 100% 通过容量 256 的 `cmdChan` 投递至主线程串行消费，彻底杜绝 UI 跨线程崩溃。
- 产出独立规范文档 [`docs/superpowers/specs/2026-10-16-tray-menu-design.md`](docs/superpowers/specs/2026-10-16-tray-menu-design.md)。
- 同步更新模块文档 [`modules/tray_menu.md`](modules/tray_menu.md)。

### 2026-10-16 — 完成生命周期模块独立头脑风暴与详细设计规范落地

- 排查并闭环生命周期与防孤儿守护底层关键决策：
  1. 确立 `shutdown` 采用方案 B（直接注销托盘并 Exit Code 0 退出，不回发 ack，杜绝 EPIPE 管道竞态）。
  2. 确立 `ready` 握手严格绑定底层托盘就绪回调，杜绝无图形界面时的虚假就绪。
  3. 规范跨平台退出码体系（0: 正常退出/随父进程消亡；1: 环境致命错误；2: 协议致命错误）。
  4. 采用 `sync.Once` 封装 `ExitGuard` 全局退出守卫，保证系统托盘句柄在所有退出路径下 100% 幂等注销。
- 产出独立规范文档 [`docs/superpowers/specs/2026-10-16-lifecycle-design.md`](docs/superpowers/specs/2026-10-16-lifecycle-design.md)。
- 同步更新模块文档 [`modules/lifecycle.md`](modules/lifecycle.md)。

### 2026-10-16 — 完成 IPC 模块独立头脑风暴与详细设计规范落地

- 排查并闭环 IPC 模块 4 大底层与边缘问题：
  1. 确立 `patch` 两阶段严格原子事务（预检全部通过才提交，任一项失败拒绝整批并报 `ITEM_NOT_FOUND`，无 `ack`）。
  2. 确立传输层 `bytes.TrimRight` 剥离尾部 `\r`，原生兼容 Windows 与 JVM/Kotlin `println`。
  3. 确立重复 `init` 拦截保护，返回 `ALREADY_INITIALIZED`。
  4. 采用 `bufio.Reader` 自定义行读取器，实现超过 64KB 自动排空与读取自愈，杜绝死锁。
  5. 明确 `stderr` 生产默认静默，支持 `SIMPLE_TRAY_DEBUG=1` / `--debug` 抓包排障。
- 产出独立规范文档 [`docs/superpowers/specs/2026-10-16-ipc-design.md`](docs/superpowers/specs/2026-10-16-ipc-design.md)。
- 同步更新模块文档 [`modules/ipc.md`](modules/ipc.md)。

### 2026-10-16 — 头脑风暴与业务模块划分完成，IPC 协议规范确认

- 完成项目定位与边界对齐：聚焦解决 KMP 桌面端托盘/通知轻量化痛点，剔除窗口与 WebView 渲染，坚决零 CGO。
- 排查并修复 IPC 协议 6 大设计漏洞：
  1. 确立复选框单向数据流原则（点击仅上报意图，父进程为唯一真理源下发 `patch`）。
  2. 协议引入可选请求 `id`，`ack` 回传对齐，支持异步关联。
  3. 确立孤儿进程三道防线（stdin EOF 毫秒自杀 + Linux 内核 `PR_SET_PDEATHSIG` + 注销钩子）。
  4. 明确原生通知大图标与超时字段为尽力而为（Best-effort），零 CGO 限制下平稳降级。
  5. 确立主线程指令调度器（Channel Actor 模式），消除跨协程 UI 竞态。
  6. 标准化致命与非致命错误码表。
- 更新 [`docs/ipc-protocol.md`](docs/ipc-protocol.md)。
- 按业务耦合拆分模块文档：`ipc`、`lifecycle`、`tray_menu`、`notification`。
