# 系统通知模块进度日志 (Notification Progress Log)

### 2026-12-26 — notify.expireAfter 与 Windows Toast ExpirationTime（协议 v3）

- IPC 协议升至 v3：`notify` 新增可选 `expireAfter`（毫秒，非负且不超过 `MaxInt32`），与展示时长 `timeout` 分离；省略或 `0` 不设置 WinRT `ExpirationTime`，大于 `0` 时按宿主派发时间计算绝对过期时间，并通过 `IToastNotification.put_ExpirationTime` 设置（`Windows.Foundation.PropertyValue.CreateDateTime` 创建后 QueryInterface 取得 `IReference<DateTime>`）。
- 仅 `--aumid` 启用的 WinRT Toast 路径映射该字段；设置失败沿用现有策略回退经典通知，经典路径与其他平台忽略该字段。同步 Kotlin 绑定 `expireAfterMillis`、协议/README/生成提示词与测试。
- 验证：Linux `go test ./...` 与 `go test -race ./ipc ./notify`、Windows notify 测试（含真实 WinRT `ExpirationTime` 往返）、Kotlin `./gradlew --no-daemon test` 全部通过。

### 2026-12-26 — Windows 可选 WinRT Toast 通知路径（--aumid）

- 新增 `--aumid <AppUserModelID>` 启动参数：Windows 下传入非空 AUMID 时使用 WinRT `ToastNotificationManager.CreateToastNotifier(aumid)`；未传 AUMID 或 WinRT 调用失败时回退经典 `Shell_NotifyIconW` 路径。
- 复用公共 `Dispatcher` 的异步队列、图标路径校验、`ack` 与错误上报；`msg.ID` 映射为 Toast Tag、固定 Group；`title/body/icon/urgency/timeout` 做基础映射（本地图标路径转 `file:///` URI，critical 使用 urgent scenario，low 静音，长超时使用 long duration）。
- 新增纯 Go WinRT/COM FFI（`github.com/go-ole/go-ole`，零 CGO）；AUMID/快捷方式注册与点击激活由集成方负责，宿主不实现 `AppNotificationManager`。IPC 协议未变更；补充 Windows Toast XML、回退与 AUMID 选择测试。
- Toast Tag 按平台实测限制在安全的 63 个 UTF-16 码元内（恰好 64 码元时 put 成功、get 返回 `E_INVALIDARG`），超长时截断并追加稳定哈希；AUMID 必须已注册，未注册或错误 AUMID 可能被 WinRT 接受但不显示通知且无法可靠回退，已写入 README 与模块文档。Windows notify（含 race）、Linux notify 与 `--aumid` 集成测试全部通过。

### 2026-12-24 — 修正 Windows 通知左上角图标缺失与通知风暴 HICON 复用

- 根因：`host/dpi_windows.go` 对未注册的 AUMID `"SimpleTrayHost"` 调用 `SetCurrentProcessExplicitAppUserModelID`，Windows 11 因而按未注册应用身份解析通知左上角槽位并显示为空；移除该调用后 `hBalloonIcon` 正常显示小图标/大图标。
- HICON 创建改为 GDI+ 文件加载（`GdipCreateBitmapFromFile` → 256×256 → `GdipCreateHICONFromBitmap`），替代 `CreateIconFromResourceEx` 裸 PNG 解析；新增按图标路径的 `balloonIconCache`（`os.Stat` size/mtime 校验），同路径通知复用同一 HICON，文件变化重建并保留旧句柄到 `Close()`，取消按通知销毁和原 tracker 定时释放机制，解决通知风暴图标丢失与重复 GDI+ 启动/缩放开销。
- 重写 `host/notify/notify_windows_test.go` 覆盖 GDI+ 创建、缓存复用/刷新、无窗口 Close 清理与并发访问；Windows 环境测试全部通过；使用集成端测试脚本连续发送 8 条通知风暴，全部 `ack` 且通知小/大图标正常。IPC 协议未变更。

### 2026-12-24 — Windows 通知图标高 DPI/生命周期修复与 macOS 通知图标支持

- Windows（`host/notify/notify_windows.go`）：`createHICONFromPNG` 由 32×32 改为 256×256，修复 PerMonitorV2 + 200% 缩放下 `Shell_NotifyIconW(NIM_MODIFY)` 失败（1462）与 toast 图标模糊；新增 `balloonIconTracker` 按 `(hwnd, uid)` 管理 HICON，`timeout > 0` 延迟到 `max(timeout+1s, 30s)` 释放，`timeout == 0` 保留至目标替换或 `Close()`，替换/失败/`Close()` 路径及时释放；保留动态 `uID` 探测与 `NIIF_USER | NIIF_LARGE_ICON`。
- macOS（`host/notify/notify_darwin.go`、`host/notify/notify_darwin_objc.go`）：以 `UNUserNotificationCenter` + `UNNotificationAttachment` 替代 `osascript`，`msg.Icon` 本地文件作为附件；纯 Go ObjC/Blocks FFI（`goffi` 提升为直接依赖，零 CGO）；未打包 `.app` 返回错误，授权/投递 5 秒超时并清理回调上下文；图标附件失败输出 warning 后降级投递无图标通知；Bundle/签名/授权由使用方负责。
- 测试更新：`host/notify/notify_windows_test.go`、`host/notify/notify_darwin_test.go` 补充 256×256、延迟释放/常驻/替换/`Close()`/并发、ObjC/Blocks FFI、未打包错误与图标降级等用例；Linux `notify` 测试与 Windows/macOS 交叉编译、vet 通过，真机运行需对应平台验证。IPC 协议未变更。

### 2026-12-18 — 修正 Windows 自定义图标通知回退为蓝色感叹号

- 根因：`gogpu/systray` Windows 托盘的 `TrayID`（1）与 Win32 `uID`（2）各自自增，`findSystrayWindow()` 硬编码 `uid=1` 导致 `Shell_NotifyIconW(NIM_MODIFY)` 失败，回退到无图标 `NIIF_INFO` 的 `trayIcon.ShowNotification`，通知显示蓝色感叹号。
- 修复：`host/notify/notify_windows.go` 新增 `Shell_NotifyIconGetRect` 绑定与 `NOTIFYICONIDENTIFIER` 结构，按本进程 `GoGPUSystrayMsg` 窗口动态探测实际注册 `uID`（1..1024 上限保护）；自定义图标分支统一使用标准 `NIIF_USER | NIIF_LARGE_ICON` 标志，无图标时保持 `NIIF_INFO`/`NIIF_ERROR` 的 urgency 语义；同步更新 Windows 通知测试。
- Linux D-Bus 直传 `msg.Icon` 路径、macOS 只发送标题正文，均不受该 Win32 托盘窗口 uid 逻辑影响；IPC 协议未变更。

### 2026-10-19 — 基于审查加固托盘窗口本进程 PID 隔离、降级窗口销毁与 D-Bus DCL

- Windows 窗口本进程隔离与降级注销：托盘窗口查找增加 `GetWindowThreadProcessId` 校验本进程 PID，防止多实例串扰；为 `WindowsNotifier` 实现 `Close()` 方法，在退出时发送 `NIM_DELETE` 并销毁独立隐藏消息窗口，防止幽灵图标与句柄泄漏。
- Linux D-Bus 连接并发加固与环境容错：`LinuxNotifier` 采用标准双重检查锁定（DCL）模式消除连接竞态，单测增加无 D-Bus 会话总线时 `t.Skipf` 优雅跳过。
- 可观测性治理：`Dispatcher` 针对底层 `Show` 失败向 `os.Stderr` 规范打印警告日志，审查确认通过。

### 2026-10-18 — Windows 托盘通知挂接复用、Critical 警报区分与通知中心归档结论明确

- 活跃托盘窗口复用：在 `host/notify/notify_windows.go` 中通过 `FindWindowExW` 动态定位 `GoGPUSystrayMsg` 托盘窗口，直接向既有托盘句柄发送 `NIM_MODIFY` 发射通知，杜绝重复创建窗口导致的幽灵占位与托盘图标被隐藏问题。
- 紧急通知分级支持：`critical` 级别通知准确配置 `NIIF_ERROR`（0x03），触发系统红色错误警示角标与警告音；`normal` 级别配置 `NIIF_INFO`（0x01）。
- 确认 Windows 通知中心归档约束：实测与技术求证确认 `Shell_NotifyIconW` 气泡通知为 Transient 瞬时类型，不留存 `Win + N` 操作中心；确立宿主免注册表污染的便携式设计边界。

### 2026-10-17 — 完成 Task 5 跨平台系统通知分发引擎落地与全量测试闭环

- 实现 `Dispatcher` 异步通知队列：在 `host/notify/notify.go` 中提供容量 256 channel 缓冲与后台 worker 协程，支持超时兜底（默认 5000ms、0 为常驻）、只读图标检查（文件不存在或为目录触发非致命 `RESOURCE_NOT_FOUND` 降级剥离）、快速回发 `ack` 以及 `Close` 优雅排空。
- 维护容量上限 512 的 `BoundedIDMap`：支持 FIFO 淘汰与清槽引用，保证长周期通知不发生内存泄漏。
- 落地跨平台原生通知驱动：
  - Linux（`notify_linux.go`）：直调 Session D-Bus `org.freedesktop.Notifications.Notify`，支持 `replacesID` 原位刷新、urgency 级别映射与断网自动重连自愈。
  - Windows（`notify_windows.go`）：纯 Go 封装 Win32 `Shell_NotifyIconW(NIF_INFO)`，支持 PNG 图标解码转 HICON 与安全降级。
  - macOS（`notify_darwin.go`）：基于 5s 超时上下文安全调起 `osascript` 桌面通知，绕过裸二进制签名限制。
  - 兜底（`notify_other.go`）：提供空实现存根。
- 全量测试闭环：在 `host/notify/*_test.go` 中编写 19 个测试套件，语句覆盖率达到 94.8%，跨模块联动（IPC）验证全绿，`-race` 检测零竞争，全平台交叉编译通过。

### 2026-10-16 — 基于审查完善 D-Bus 内存上限与 Windows PNG 图标解码规范

- 完善 Linux D-Bus 原位替换：映射表引入固定容量上限（默认 512 条）与淘汰机制，杜绝长周期高频通知下的内存泄漏。
- 完善 Windows 原生通知大图标：针对业务端 PNG 格式图标，通过 Go 标准库 `image/png` 解码转为 HICON，失败时平滑降级标准系统图标。
- 同步更新 [`docs/superpowers/specs/2026-10-16-notification-design.md`](../docs/superpowers/specs/2026-10-16-notification-design.md) 与 [`modules/notification.md`](notification.md)。

### 2026-10-16 — 重构确立“配置完全驱动 + 极简 IPC”架构，全面瘦身

- 确认通知消息在极简 IPC 契约中的独立地位（保留 `notify` 指令与快速 `ack` 回执管道）。
- 保持大图标只读契约：大图标缓存由业务端维护，宿主只读绝对路径，图标异常时自愈降级弹出文本通知并报 `RESOURCE_NOT_FOUND`。
- 明确 Linux D-Bus 原位更新、Windows Win32 `NIF_INFO` 现代 Toast 升格及 macOS 裸二进制安全降级策略。
- 同步更新设计规范 [`docs/superpowers/specs/2026-10-16-notification-design.md`](../docs/superpowers/specs/2026-10-16-notification-design.md) 与 [`modules/notification.md`](notification.md)。

### 2026-10-16 — 完成系统原生通知模块独立头脑风暴与详细设计规范落地

- 排查并闭环原生通知分发核心架构决策：
  1. 确立 Linux D-Bus `org.freedesktop.Notifications` 原位更新（`replacesId`）机制，复用业务 ID 平滑刷新未关闭通知，杜绝通知栏刷屏。
  2. 确立 Windows 纯 Go Win32 `Shell_NotifyIconW(NIF_INFO)` 现代 Toast 自动升格机制，免除 WinRT AUMID 复杂注册包袱。
  3. 确立 macOS 裸可执行文件无 Bundle 场景下的平稳降级策略，优先保证通知正文 100% 呈现在通知中心。
  4. 确立大图标异常时的“降级不中断”自愈规则：文件不可读时上报 `RESOURCE_NOT_FOUND`，但照常弹出文本通知并回复 `ack`。
  5. 明确通知采用独立 worker 协程异步发射，杜绝阻塞主消息循环与 IPC 读取。
- 产出独立规范文档 [`docs/superpowers/specs/2026-10-16-notification-design.md`](../docs/superpowers/specs/2026-10-16-notification-design.md)。
- 同步更新模块文档 [`modules/notification.md`](notification.md)。

### 2026-10-16 — 头脑风暴与业务模块划分完成，IPC 协议规范确认

- 明确通知大图标、超时与紧急程度的尽力而为（Best-effort）扩展原则与零 CGO 降级策略。
- 确认通知图标缓存生命周期由业务端全权负责，宿主仅以只读方式按绝对路径加载。
- 明确 Linux D-Bus 原生对接与 Windows/macOS 纯 Go 降级方案。
