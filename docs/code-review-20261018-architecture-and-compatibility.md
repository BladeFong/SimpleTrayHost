# Code Review Report — 2026-10-18 (架构契约与平台兼容)

## 审查范围

- **Git 提交**：`0b320558937da738afa93876fbf601213946b156` (docs: 新增 GitHub 仓库官方 README 与自动化集成配置指南)
- **审查模块**：`host` 全模块 (`host/main.go`, `host/ipc`, `host/lifecycle`, `host/notify`, `host/tray`, `host/config`, `host/dpi_windows.go`)
- **审查维度**：架构契约与平台兼容维度
  1. **IPC 协议一致性**：校验 6 类原子消息（`ready`/`click`/`notify`/`update`/`ack`/`shutdown`/`error`）实现与 [`docs/ipc-protocol.md`](ipc-protocol.md) 协议契约是否 100% 吻合；
  2. **生命周期与防孤儿防线**：审查 stdin EOF 毫秒自杀、Linux `PR_SET_PDEATHSIG`、`ExitGuard` 幂等注销与跨平台信号隔离；
  3. **跨平台原生适配**：审查 Windows DPI (PerMonitorV2)、Win32 活跃托盘窗口复用、macOS/Linux 通知驱动边界。

## 结果概要

| 严重级别 | 发现数量 | 已修复 | 仍需处理 | 说明 |
| :--- | :--- | :--- | :--- | :--- |
| **Critical (Block)** | 0 | 0 | 0 | 无阻断主流程编译或导致死锁的致命问题 |
| **Major (Comment)** | 2 | 2 | 0 | 托盘主循环失败协议错误回发、Windows ShellExecute 替代已全量闭环 |
| **Minor (Comment)** | 5 | 5 | 0 | PID 校验、ExitGuard panic 隔离、PDEATHSIG 兜底、notify 必填字段校验与日志增强已全量闭环 |

**审查决策**：`Approve`（本轮审查提出的 7 项问题已 100% 修复完毕，相关边界与异常场景均补齐了高覆盖率单元测试与跨平台编译验证）

---

## 审查发现详情与审核结果

### [x] #1 [Major] 托盘主循环异常退出未回发 TRAY_INIT_FAILED 协议错误且存在 ready 握手提前发射风险
- **文件**：[`host/main.go#L144-L149`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/main.go#L144-L149)
- **问题分析**：
  1. 在 `main.go` 中，`ready` 握手是在第 9 步（`writer.Send(ipc.NewReadyMsg(os.Getpid()))`）投递给父进程的，而此时尚未进入原生事件循环 `trayIcon.Run()`。
  2. 如果在无图形界面的服务器/容器环境（未提供 `$DISPLAY` 或 Wayland 套接字）或驱动缺失时，`trayIcon.Run()` 会立即返回错误。此前主流程仅简单调用了 `guard.Exit(1)`，未按照 [`docs/ipc-protocol.md`](ipc-protocol.md) 中定义的 `TRAY_INIT_FAILED`（`fatal: true`）向 stdout 写入错误协议帧。
  3. 这导致父进程先收到 `{"type":"ready",...}` 以为宿主正常启动，随后子进程突然以 Exit Code 1 暴退并关闭管道，破坏了 IPC 状态机的确定性契约。
- **改进建议**：
  在 `trayIcon.Run()` 返回非空错误时，在退出前必须向 stdout 写入 `ipc.NewErrorMsg(ipc.ErrCodeTrayInitFailed, err.Error(), true)` 并 flush。
- **审核结果**：✅ 已修复
- **审核意见**：
  在 `host/main.go` L147 处已补齐：
  ```go
  if err := trayIcon.Run(); err != nil {
      _ = writer.Send(ipc.NewErrorMsg(ipc.ErrCodeTrayInitFailed, fmt.Sprintf("tray event loop failed: %v", err), true))
      guard.Exit(1)
  }
  ```
  结合 `guard.Exit(1)` 内部由 `writer.Close()` 优雅排空 stdout 队列并等待刷盘的机制，确保父进程在主循环异常退出时能可靠收到合规的致命错误协议帧。

---

### [x] #2 [Major] Windows 平台 LaunchBrowser 使用 cmd /c start 破坏 URL 完整性并存在命令解析风险
- **文件**：[`host/tray/browser_windows.go#L24-L50`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/tray/browser_windows.go#L24-L50)
- **问题分析**：
  1. 此前 `browserCommand` 在 Windows 下返回 `cmd /c start "" <url>`。
  2. 合法 URL 查询参数常常包含 `&`（例如 `https://example.com/oauth?client_id=foo&redirect_uri=bar`）。
  3. 在 Windows Go `exec.Command` 中，不包含空格的参数不会被双引号包围。`cmd.exe` 会将未被转义的 `&` 解释为命令连接符，导致 `redirect_uri=bar` 被当作独立的 shell 命令执行，浏览器仅打开 `&` 之前的截断 URL。
  4. 此外，每次调起 `cmd.exe` 都会在桌面上产生瞬时黑框控制台闪烁，破坏桌面原生应用的用户体验与本地动作自闭环契约。
- **改进建议**：
  在 Windows 下废弃 `cmd /c start`，直接调用 `shell32.dll` 的 Win32 原生 API `ShellExecuteW(0, "open", rawURL, nil, nil, SW_SHOWNORMAL)`。
- **审核结果**：✅ 已修复
- **审核意见**：
  `host/tray/browser_windows.go` 已彻底移除 `cmd.exe` 依赖，重构为基于 `shell32.dll` 的纯 Go Win32 系统调用 `procShellExecuteW.Call(...)`，规范判断 Win32 `HINSTANCE > 32` 返回码，并设计了 `SetWindowsShellRunner` 插桩机制，在 `host/tray/browser_windows_test.go` 中添加了针对带 `&` 参数的复杂 URL 以及执行错误的完整单测，彻底消除了控制台黑框闪烁与 shell 截断隐患。

---

### [x] #3 [Minor] Win32 活跃托盘消息窗口复用未校验进程 PID，多实例共存时存在串扰风险
- **文件**：[`host/notify/notify_windows.go#L175-L200`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/notify/notify_windows.go#L175-L200)
- **问题分析**：
  1. 此前 `findSystrayWindow()` 调用 `FindWindowExW(hwndMessage, 0, className, 0)` 检索类名为 `GoGPUSystrayMsg` 的消息窗口。
  2. 在 Windows 中，`HWND_MESSAGE` 是当前用户登录会话内所有进程共享的全局顶级父窗口。
  3. 若系统中同时运行了其他使用 `gogpu/systray` 构建的软件，`FindWindowExW` 会返回系统中第一个注册该类名的窗口句柄，而此前代码并未获取并比对该窗口所属的进程 ID（PID）。
  4. 若命中了外部其他进程的托盘窗口，向其发送 `Shell_NotifyIconW(NIM_MODIFY, ...)` 会篡改外部程序的托盘状态，或由于 UIPI 权限隔离导致通知发射静默失败。
- **改进建议**：
  在 `findSystrayWindow` 中匹配到 `hwnd` 后，通过 `user32.dll` 的 `GetWindowThreadProcessId` 获取窗口的 PID，校验是否等于 `windows.GetCurrentProcessId()`；若不是当前进程的窗口，则继续遍历后续兄弟窗口。
- **审核结果**：✅ 已修复
- **审核意见**：
  `host/notify/notify_windows.go` 引入了循环遍历结构：
  ```go
  currentPID := windows.GetCurrentProcessId()
  var childHwnd uintptr
  for {
      childHwnd, _, _ = procFindWindowExW.Call(hwndMessage, childHwnd, uintptr(unsafe.Pointer(className)), 0)
      if childHwnd == 0 {
          break
      }
      var pid uint32
      procGetWindowThreadProcessId.Call(childHwnd, uintptr(unsafe.Pointer(&pid)))
      if pid == currentPID {
          return childHwnd, 1
      }
  }
  ```
  严格校验 `pid == currentPID`，确保仅复用属于本宿主进程自身的托盘句柄；并在 `notify_windows_test.go` 中新增测试覆盖验证。

---

### [x] #4 [Minor] ExitGuard 退出清理链缺乏 panic 隔离保护，单一回调崩溃可能阻断整体优雅退出
- **文件**：[`host/lifecycle/lifecycle.go#L47-L57`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/lifecycle/lifecycle.go#L47-L57)
- **问题分析**：
  1. `ExitGuard.Exit(code)` 线性执行 `cleanups` 切片中的所有清理回调。
  2. 这些回调涉及跨线程调用与外部系统资源销毁。如果在异常退出时某项底层资源已被释放导致该回调发生 panic，未受保护的 panic 会直接中断整个清理循环。
  3. 此时后续的清理将被完全跳过，导致待发消息无法落盘，最终也无法执行到 `exitFn(code)`，进程由 Go runtime 以崩溃形态退出，破坏了“幂等、保底退出”的设计承诺。
- **改进建议**：
  在 `ExitGuard.Exit` 内部执行各 `cleanup` 函数时引入 `defer-recover` 保护，确保后续清理与最终的 `exitFn(code)` 必然得到执行。
- **审核结果**：✅ 已修复
- **审核意见**：
  `host/lifecycle/lifecycle.go` 为每个 `cleanup()` 均包裹了闭包级异常捕获：
  ```go
  func() {
      defer func() {
          _ = recover()
      }()
      cleanup()
  }()
  ```
  在 `host/lifecycle/lifecycle_test.go` 中添加了多项 panic 穿透隔离测试（`TestExitGuard_CleanupPanicIsolation`、`TestExitGuard_MultipleCleanupsPanic`），验证了即使清理函数发生 panic，后续所有清理项与退出回调仍 100% 正常执行。

---

### [x] #5 [Minor] Linux 环境下 PR_SET_PDEATHSIG 设置前若父进程已死亡，将成为永久孤儿
- **文件**：[`host/lifecycle/lifecycle_linux.go#L11-L24`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/lifecycle/lifecycle_linux.go#L11-L24)
- **问题分析**：
  1. `SetupParentDeathSignal` 通过 `unix.Prctl(unix.PR_SET_PDEATHSIG, uintptr(syscall.SIGTERM), 0, 0, 0)` 绑定父进程死亡信号。
  2. Linux 内核规范指出：如果父进程在子进程调用 `prctl` 之前就已经异常崩溃或退出，子进程会被内核即刻托管给 PID 1（systemd 或 init）。
  3. 此时再执行 `PR_SET_PDEATHSIG`，绑定的“父进程”已经变成了 PID 1。由于 PID 1 在系统运行期间永不消亡，宿主将永远无法收到预期的 `SIGTERM`。
- **改进建议**：
  在执行 `unix.Prctl` 成功后立即检查 `os.Getppid() == 1`；若父进程 PID 已经为 1，应立即向当前进程投递 `syscall.SIGTERM` 退出。
- **审核结果**：✅ 已修复
- **审核意见**：
  `host/lifecycle/lifecycle_linux.go` 已补充原子检查：
  ```go
  if err := unix.Prctl(unix.PR_SET_PDEATHSIG, uintptr(syscall.SIGTERM), 0, 0, 0); err != nil {
      return err
  }
  if os.Getppid() == 1 {
      _ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
  }
  ```
  并在 `host/lifecycle/lifecycle_linux_test.go` 中通过 PID namespace 隔离用例（`TestSetupParentDeathSignal_OrphanSuicide`）自动化验证了该边界分支。

---

### [x] #6 [Minor] IPC notify 消息缺少 title 与 body 必填字段的契约边界校验
- **文件**：[`host/ipc/reader.go#L155-L158`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/ipc/reader.go#L155-L158)
- **问题分析**：
  1. [`docs/ipc-protocol.md`](ipc-protocol.md) 的 notify 消息字段表中，`id`、`title`、`body` 三项均明确标注为必填（“是”）。
  2. 在此前 `reader.go` 的 `TypeNotify` 解析中，仅校验了 `strings.TrimSpace(msg.ID) == ""`，未对 `title` 与 `body` 校验。
  3. 这导致父进程发送缺少 `title` 或 `body` 的残缺 JSON 时不会返回 `INVALID_JSON` 报错，破坏了协议的严格校验边界。
- **改进建议**：
  在 `reader.go` 中对 `strings.TrimSpace(msg.Title) == ""` 与 `strings.TrimSpace(msg.Body) == ""` 进行一致性校验，若缺失则向父进程分发 `ErrCodeInvalidJSON`。
- **审核结果**：✅ 已修复
- **审核意见**：
  `host/ipc/reader.go` 已在 `TypeNotify` 处理分支中增加校验：
  ```go
  if strings.TrimSpace(msg.Title) == "" || strings.TrimSpace(msg.Body) == "" {
      r.dispatchError(ErrCodeInvalidJSON, "notify requires non-empty title and body", false)
      return
  }
  ```
  在 `host/ipc/reader_test.go` 中新增 `TestReader_Notify_RequiredFieldsValidation`（涵盖缺失、空串、全空白等 9 组变体测试与自愈测试），完全符合协议契约。

---

### [x] #7 [Minor] Dispatcher 处理通知时底层 Show 错误被完全静默吞没且仍回发 ACK
- **文件**：[`host/notify/notify.go#L230-L234`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/notify/notify.go#L230-L234)
- **问题分析**：
  1. 在 `Dispatcher.process` 中，`_ = d.notifier.Show(msg)` 忽略了返回值，且随后无条件回发 `ack`。
  2. 虽然“尽力而为”允许通知派发失败时不中断主进程，但如果 D-Bus 会话总线连接失败或底层通知服务异常，宿主进程未向 `os.Stderr` 输出任何诊断日志。
  3. 父进程误以为系统通知已被展示，开发者在排查系统通知问题时也无法从 stderr 发现任何报错痕迹。
- **改进建议**：
  当 `d.notifier.Show(msg)` 返回 error 时，通过 `fmt.Fprintf(os.Stderr, "warning: notification delivery failed: %v\n", err)` 记录日志，提升可观测性。
- **审核结果**：✅ 已修复
- **审核意见**：
  `host/notify/notify.go` L231 处已补齐错误诊断输出：
  ```go
  if d.notifier != nil {
      if err := d.notifier.Show(msg); err != nil {
          fmt.Fprintf(os.Stderr, "warning: notification delivery failed: %v\n", err)
      }
  }
  ```
  遵循了项目“保留 stderr 专供宿主运行诊断”的设计约定，显著提升了跨平台通知异常的可观测性。

---

## 未处理项汇总

> **注**：本次审查发现的所有 7 项问题（Major 2 项、Minor 5 项）均已 100% 修复并通过测试闭环，当前无未处理项。
