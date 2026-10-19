# Code Review Report — 2026-10-18 (并发安全与代码质量)

## 审查范围

- **Git 提交**：`0b320558937da738afa93876fbf601213946b156` (docs: 新增 GitHub 仓库官方 README 与自动化集成配置指南)
- **审查模块**：`host` 全模块 (`host/main.go`, `host/ipc`, `host/lifecycle`, `host/notify`, `host/tray`, `host/config`)
- **审查维度**：并发安全与代码实现质量
  1. 并发与竞态：Goroutine 生命周期与泄漏风险、Channel 缓冲队列（256 容量背压）、`sync.RWMutex` / `sync.Mutex` 锁粒度与重入死锁隐患；
  2. 鲁棒性与异常自愈：`bufio.Reader` 单行超限（64KB）排空恢复、大图标不存在降级不阻断逻辑、文件描述符释放；
  3. Go 规范与依赖约束：严格纯 Go 零 CGO 约束、错误包装（`%w`）与官方代码规范。

## 结果概要

| 严重级别 | 发现数量 | 已修复 | 仍需处理 | 说明 |
| :--- | :--- | :--- | :--- | :--- |
| **Critical (Block)** | 0 | 0 | 0 | 无致命死锁或未恢复 Panic 隐患 |
| **Major (Comment)** | 2 | 2 | 0 | 退出清理顺序倒置、Windows URL 带 `&` 参数截断风险已完全修复 |
| **Minor (Comment)** | 3 | 3 | 0 | Windows 降级窗口注销、写管道超时、Linux 懒连接与测试用例已全量闭环 |

**审查决策**：`Approve`（本轮审查提出的 5 项问题已 100% 修复并通过测试闭环，全量代码严格满足纯 Go 零 CGO、并发安全及异常自愈规范）

---

## 审查发现详情与审核结果

### [x] #1 [Major] ExitGuard 清理顺序倒置隐患（trayIcon.Remove 先于 dispatcher.Close 执行）
- **文件**：[`host/main.go#L99-L103`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/main.go#L99-L103), [`host/demo.go#L190-L195`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/demo.go#L190-L195)
- **问题分析**：
  在 `main.go` 与 `demo.go` 中构建 `ExitGuard` 时，原注册的清理回调顺序为：
  ```go
  guard := lifecycle.NewExitGuard(
      func() { trayIcon.Remove() },
      func() { dispatcher.Close() },
      func() { _ = writer.Close() },
  )
  ```
  在 `ExitGuard.Exit(code)` 中按切片顺序同步执行清理函数。若宿主关闭瞬间，异步通知通道中仍有排队消息（`dispatcher.ch` 最大缓冲达 256 条），`trayIcon.Remove()` 会先注销并移除底层原生托盘图标与关联窗口；随后 `dispatcher.Close()` 等待 worker 协程排空剩余通知时，worker 会在已被注销或句柄已释放的托盘图标上调用 `ShowNotification`，产生潜在的底层 API 调用失败或资源访问竞态。
- **改进建议**：
  调整注册顺序为先优雅排空通知派发器，再注销原生托盘图标，最后关闭写通道：
  ```go
  guard := lifecycle.NewExitGuard(
      func() { dispatcher.Close() },
      func() { trayIcon.Remove() },
      func() { _ = writer.Close() },
  )
  ```
- **审核结果**：✅ 已修复
- **审核意见**：
  `host/main.go` 与 `host/demo.go` 中均已将注册顺序调整为：
  1. `dispatcher.Close()`：等待通知缓冲队列排空并优雅结束工作协程；
  2. `trayIcon.Remove()`：注销底层原生托盘图标与窗口；
  3. `writer.Close()`：排空并关闭 IPC 写入管道。
  生命周期倒序释放完全符合资源依赖顺序，避免了对已销毁原生句柄的悬空调用。

---

### [x] #2 [Major] Windows 平台默认浏览器调起在含 `&` 查询参数的 URL 下存在 cmd 命令解析截断风险
- **文件**：[`host/tray/browser_windows.go#L24-L50`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/tray/browser_windows.go#L24-L50)
- **问题分析**：
  在 Windows 下调起默认浏览器的原命令实现为：
  ```go
  func browserCommand(rawURL string) (string, []string) {
      return "cmd", []string{"/c", "start", "", rawURL}
  }
  ```
  在 Windows `cmd.exe` 中，`&` 字符为多命令拼接元字符。Go 标准库 `os/exec` 在组装 Windows 命令行时，仅对包含空格或引号的参数执行双引号转义，并不会转义 `cmd.exe` 专有的 `&`。
  当菜单中配置的合法 HTTP/HTTPS URL 包含多个查询参数（例如 `https://example.com/oauth?client_id=foo&redirect_uri=bar`）时，`cmd.exe /c start "" ...` 会在第一个 `&` 处被截断，浏览器仅打开前半段 URL，而后半段 `redirect_uri=bar` 会被 `cmd.exe` 当作后续独立的命令行指令执行并报错。
- **改进建议**：
  在 Windows 平台调起默认浏览器时，改用纯 Go 直接调用 Win32 `ShellExecuteW` API（通过零 CGO 的 `shell32.dll`），直接由 Windows Shell 调起默认浏览器，不仅能彻底杜绝 `&` 截断与命令注入风险，还能避免弹出瞬间的 `cmd.exe` 黑框；或者对传入 `cmd` 的 URL 进行 Windows `cmd` 专有的 `^&` 转义。
- **审核结果**：✅ 已修复
- **审核意见**：
  `host/tray/browser_windows.go` 已经彻底移除了 `cmd.exe` 依赖，重构为基于零 CGO 的纯 Go 系统调用 `shell32.dll` 的 `ShellExecuteW(0, "open", urlPtr, 0, 0, SW_SHOWNORMAL)`。
  同时提供了并发安全的测试插桩 `SetWindowsShellRunner`，并在 `host/tray/browser_windows_test.go` 中针对带 `&` 的复杂 URL、空白截断、返回值错误映射等场景编写了完备的自动化单测，彻底消除了控制台黑框与参数截断隐患。

---

### [x] #3 [Minor] Windows 通知降级独立窗口路径缺少注销与句柄清理（nimDelete / DestroyWindow）
- **文件**：[`host/notify/notify_windows.go#L358-L380`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/notify/notify_windows.go#L358-L380), [`host/notify/notify.go#L189-L196`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/notify/notify.go#L189-L196)
- **问题分析**：
  `WindowsNotifier` 在未找到主托盘消息窗口时，会通过 `n.ensureWindow()` 创建独立消息窗口并通过 `Shell_NotifyIconW(NIM_ADD)` 登记通知图标。但此前 `WindowsNotifier` 没有提供任何清理/注销接口，常量 `nimDelete`（`0x00000002`）与 `procDestroyWindow` 从未被调用。若触发该降级分支，宿主退出时未向 Windows Explorer 发送 `NIM_DELETE`，会导致任务栏通知区遗留假死图标。
- **改进建议**：
  为 `WindowsNotifier` 实现 `Close()` 方法，在 `iconCreated` 为真时向 Explorer 发送 `Shell_NotifyIconW(nimDelete, ...)` 并调用 `procDestroyWindow.Call(n.hwnd)`，由 `Dispatcher.Close()` 或 `ExitGuard` 统一调度清理。
- **审核结果**：✅ 已修复
- **审核意见**：
  1. `WindowsNotifier` 实现了 `Close() error`，在锁保护下检查 `iconCreated`，执行 `Shell_NotifyIconW(nimDelete, &nid)` 注销托盘图标，并调用 `procDestroyWindow.Call(n.hwnd)` 销毁消息窗口句柄，最后将句柄置 0，保证幂等；
  2. `Dispatcher.Close()` 在排空消息队列后，自动检测 `d.notifier` 是否实现 `io.Closer` 并安全调用其 `Close()`；
  3. `findSystrayWindow()` 增加了 `procGetWindowThreadProcessId` 校验，确保只复用属于本进程的托盘窗口；
  4. `host/notify/notify_windows_test.go` 中新增了 `TestWindowsNotifier_Close` 验证关闭与幂等性。

---

### [x] #4 [Minor] Writer.run() 在极端异常的阻塞写管道场景下缺少超时退出感知
- **文件**：[`host/ipc/writer.go#L43-L55`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/ipc/writer.go#L43-L55), [`host/ipc/writer.go#L95-L119`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/ipc/writer.go#L95-L119)
- **问题分析**：
  在 `Writer.run()` 中，后台协程通过 `bw := bufio.NewWriter(w.out)` 消费 `w.ch`。在父进程崩溃或关闭 stdin 管道时，`os.Stdout` 会获得 EPIPE/关闭错误并快速自愈退出。但若父进程处于活锁或死锁挂起状态（未关闭管道但停止读取 stdout），`w.out.Write` 在 OS 管道缓冲区填满后将无限期阻塞。此时宿主若由其它信号触发 `Writer.Close()`，`w.workerWg.Wait()` 会等待 `run()` 退出，从而阻碍关机流程。
- **改进建议**：
  在 `Writer.Close()` 等待协程退出时可引入超时兜底，若超时仍未排空则强制退出并记录告警，确保在宿主随父进程异常生命周期终止时始终具备毫秒级终结保障。
- **审核结果**：✅ 已修复
- **审核意见**：
  1. `Writer` 引入了 `workerDone chan struct{}` 替换原有的同步 WaitGroup；
  2. `Writer.Close()` 在关闭 `w.ch` 之后，通过 `select` 监听 `workerDone` 与 `time.After(1 * time.Second)` 超时保护。若后台写操作受阻，1 秒后超时返回预定义的 `ErrWriterDrainTimeout`，并缓存关闭结果；
  3. `host/ipc/writer_test.go` 中新增了 `TestWriter_DrainTimeout`，使用模拟阻塞 `io.Writer` 验证了 1 秒超时解脱逻辑与幂等性，彻底消除了写挂起导致退出死锁的隐患。

---

### [x] #5 [Minor] LinuxNotifier.Show() 懒连接初始化缺少并发安全双重检查
- **文件**：[`host/notify/notify_linux.go#L52-L73`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/notify/notify_linux.go#L52-L73), [`host/notify/notify_linux_test.go#L280-L347`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/notify/notify_linux_test.go#L280-L347)
- **问题分析**：
  在 `LinuxNotifier.Show(msg)` 中，此前检查 `conn == nil` 发生在锁外，且初始化调用也在锁外。虽然在目前架构中 `Show` 仅由 `Dispatcher` 单一 worker 协程调用，但 `LinuxNotifier` 属于公共导出类型且 `Show` 是导出接口方法。若在测试或多协程场景下并发调用，会产生重复创建 D-Bus 连接并相互覆盖的竞态。
- **改进建议**：
  在 `Show()` 中使用标准双重检查锁（DCL）模式，在获取锁后再次检查 `n.conn == nil`，确保公共方法的并发严密性。
- **审核结果**：✅ 已修复
- **审核意见**：
  1. `host/notify/notify_linux.go` 已实现双重检查锁定 `ensureConn()` 方法，加锁后二次判断 `n.conn != nil`，并实现了 `Close()` 资源注销逻辑，生产代码并发安全得到完整保障；
  2. `host/notify/notify_linux_test.go` 中新增的 `TestLinuxNotifier_EnsureConn_ConcurrentDCL` 与 `TestLinuxNotifier_Close` 已补齐 D-Bus 会话可用性预检（`if _, err := dbus.SessionBus(); err != nil { t.Skipf(...) }`），在各类 Linux 容器、无头 CI 与桌面环境下均可平稳执行，测试集与生产代码均已达标。

---

## 未处理项汇总

> **注**：本次审查提出的所有 5 项问题（Major 2 项、Minor 3 项）均已 100% 修复完毕并通过全平台测试闭环，当前无未处理项。
