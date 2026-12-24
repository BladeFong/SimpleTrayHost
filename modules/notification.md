# 阶段规划、决策记录 （拆分自 task_plan.md）

## 模块定位与职责
`notification` 模块负责系统原生通知的跨平台派发。
- **详细设计规格**：参见专用模块设计文档 [`docs/superpowers/specs/2026-10-16-notification-design.md`](../docs/superpowers/specs/2026-10-16-notification-design.md)。
- **协议映射**：接收父进程的 `notify` 消息，支持 `id`, `title`, `body`, `icon`, `urgency`, `timeout`。
- **职责边界**：
  - 宿主**绝不管理通知图标缓存**。大图标路径由业务端在本地文件系统维护，宿主只读该绝对路径。
  - 宿主完成通知派发后回传 `{"type": "ack", "ref": "notify", "id": "xxx"}`。
- **异步发射**：轻量 worker 协程异步发射通知，避免操作系统通知 I/O 阻塞主消息泵。

---

# 研究发现、技术决策、需求分析 （拆分自 findings.md）

## 1. 痛点与根因
- `gogpu/systray` 原生库的 `tray.ShowNotification(title, body)` 仅支持标题与正文两参数，未原生暴露自定义图标、超时与紧急程度。
- 在**坚决零 CGO** 约束下，macOS（废弃 `NSUserNotification` 且 `UNUserNotificationCenter` 要求签名 App Bundle）与 Windows（WinRT AUMID 快捷方式包袱过重）难以用纯 Go 直接实现完整的现代通知特性。
- 业务端可能高频更新同一任务状态，若无替换机制会导致桌面通知栏被刷屏。

## 2. 技术决策与分级降级
1. **Linux D-Bus `replacesId` 原位更新与内存上限**：
   - 基于 `godbus/dbus/v5` 直调 `org.freedesktop.Notifications.Notify`。
   - 内部维护业务 ID 到 D-Bus uint32 ID 映射，相同 ID 再次送达时传入 `replacesId` 实现原位平滑刷新，杜绝通知轰炸。映射表施加最大容量上限（如 512 条），淘汰陈旧条目，杜绝高频长周期运行下的内存泄漏。
2. **Windows 纯 Go Win32 托盘气泡通知、本进程 PID 隔离与降级窗口销毁清理**：
   - 动态识别活动托盘消息窗口（`GoGPUSystrayMsg`），引入 `GetWindowThreadProcessId` 校验窗口 PID 等于当前进程 PID，确保仅复用属于本进程的窗口，防止多实例串扰；
   - 降级独立窗口治理：为 `WindowsNotifier` 实现 `Close()` 方法，在宿主退出或降级路径终止时发送 `Shell_NotifyIconW(NIM_DELETE)` 并调用 `DestroyWindow` 销毁隐藏窗口，杜绝幽灵图标与句柄泄漏；
   - 严格遵照 `urgency` 设置 `dwInfoFlags`：`critical` 级别映射为 `NIIF_ERROR`（0x03），展现系统红色警报角标并触发强警示提示音；`normal`/`low` 级别维持 `NIIF_INFO`（0x01）。
   - 业务端 PNG 图标通过 Go `image/png` 标准库解码转换为 HICON 并应用 `NIIF_USER`；解码失败或格式不支持时回退为默认图标，保证文本正常展示。
3. **macOS 裸二进制降级机制**：
   - 裸可执行文件环境平稳降级为宿主/默认图标，优先保证标题与正文 100% 呈现在通知中心。
4. **图标异常“降级不中断”自愈机制**：
   - `icon` 路径不存在或不可读时，向父进程投递非致命错误 `RESOURCE_NOT_FOUND`，但不中断通知，自动剥离大图标参数弹出文本通知并正常回发 `ack`。
5. **Windows 10/11 通知中心（Action Center）归档机制边界**：
   - 机制约束：Win32 `Shell_NotifyIconW` 在 Windows 10/11 下被微软定义为“瞬时提示（Transient Balloon）”，横幅退场或被点击/关闭后系统直接销毁，不进入 `Win + N` 操作中心历史记录。
   - 准入限制：若需在操作中心留存历史卡片，必须接入 WinRT `Windows.UI.Notifications`，且必须在注册表 `HKCU\Software\Classes\AppUserModelId` 登记元数据或在开始菜单部署带 `System.AppUserModel.ID` 的快捷方式。
   - 架构取舍：`SimpleTrayHost` 作为轻量、免安装、零污染的便携式宿主（Portable Host），维持纯净免注册表设计，不向用户系统注册表注入临时条目，坚持标准轻量托盘气泡通知。
6. **Linux D-Bus 惰性连接并发加固（DCL）与通知分发可观测性**：
   - `LinuxNotifier` 采用标准双重检查锁定（DCL）模式与互斥锁保护 `ensureConn()`，彻底消除高并发多协程派发通知时的连接重复建立与句柄竞态；测试用例前置 `dbus.SessionBus()` 探针并在缺失会话总线时 `t.Skipf` 优雅跳过；
   - 可观测性治理：`Dispatcher` 在调用底层 `notifier.Show()` 失败时，向 `os.Stderr` 规范打印警告诊断日志，兼顾 stderr 诊断可观测性与 stdout IPC 纯净度。

7. **Windows 托盘通知 uID 动态探测与标准自定义图标标志**：
   - 根因：`gogpu/systray` 的 `TrayID` 与 Win32 `uID` 各自独立自增（当前版本分别为 1 与 2），原 `findSystrayWindow()` 硬编码返回 `uid=1`，导致 `Shell_NotifyIconW(NIM_MODIFY)` 失败并回退到无图标的 `NIIF_INFO` 通知，显示蓝色感叹号。
   - 决策：新增纯 Go `Shell_NotifyIconGetRect` 绑定与 `NOTIFYICONIDENTIFIER` 结构体，在找到本进程 `GoGPUSystrayMsg` 窗口后从 `uID=1` 向上探测实际注册的托盘图标（上限 1024）；自定义图标分支统一使用标准 `NIIF_USER | NIIF_LARGE_ICON` 标志，无图标时保持 `NIIF_INFO`/`NIIF_ERROR` 的 urgency 语义。

8. **Windows 高 DPI 通知图标与 HICON 生命周期管理**：
   - 根因：`host/dpi_windows.go` 声明 PerMonitorV2 DPI 感知后，200% 缩放 + 32×32 HICON 会使 `Shell_NotifyIconW(NIM_MODIFY)` 返回错误 1462，随后回退无图标 `NIIF_INFO` 通知；即使调用成功，`Shell_NotifyIconW` 返回后立即 `DestroyIcon` 也会导致 toast 不显示或提前消失，HICON 必须在展示期间保持存活。
   - 决策：`createHICONFromPNG` 使用 256×256 目标尺寸（高分屏清晰且不触发尺寸校验失败）；新增 `balloonIconTracker` 按 `(hwnd, uid)` 跟踪 HICON：`timeout > 0` 在 `max(timeout+1s, 30s)` 后释放（30 秒下限覆盖系统实际 toast 展示时长），`timeout == 0` 常驻保留到同一目标被替换或 `Close()`，替换/失败/`Close()` 路径及时释放且锁保护只销毁一次。
9. **macOS 通知图标与纯 Go ObjC FFI**：
   - 原 `osascript display notification` 不支持图标参数，`msg.Icon` 被忽略；darwin 平台分支改用 `UNUserNotificationCenter` + `UNNotificationAttachment`，把 `msg.Icon` 本地文件作为附件交给系统（系统接管附件文件生命周期，无 HICON 类句柄问题）。
   - 通过 `goffi` 调用 ObjC runtime/Foundation/UserNotifications 并构造 Blocks 回调（新文件 `host/notify/notify_darwin_objc.go`），保持零 CGO；未打包 `.app` 返回错误，授权/投递 5 秒超时并清理 Go 侧回调上下文，图标附件失败降级为无图标通知；App Bundle/签名/授权由使用方负责。

10. **Windows 通知左上角图标 AUMID 移除、GDI+ 文件加载与 HICON 路径缓存**：
   - 未注册 AUMID 的便携宿主调用 `SetCurrentProcessExplicitAppUserModelID` 会让 Windows 11 通知左上角应用身份槽位留空；移除该声明后，旧气球通知的 `hBalloonIcon` 正常作为通知图标展示。
   - HICON 创建改为从文件路径走 GDI+（`GdipCreateBitmapFromFile` → 缩放 256×256 → `GdipCreateHICONFromBitmap`）；按路径缓存（`os.Stat` size/mtime 校验）复用同一 HICON，文件变化才重建并保留旧句柄到 `Close()`，由 `Close()` 统一销毁，替代第 8 条的逐通知延迟释放机制，避免通知风暴期间旧句柄过早失效和每条通知重复 GDI+ 开销。
