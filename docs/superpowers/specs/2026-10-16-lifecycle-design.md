# simple-tray-host 生命周期与守护模块设计规范 (Lifecycle Design Spec)

## 1. 意图与背景 (Intent & Why)

`lifecycle` 模块负责 `simple-tray-host` 宿主进程的全局运行状态机、原生事件循环托管、进程间生存绑定与安全退出注销。

作为被父进程以子进程方式拉起的无头原生宿主，该模块的核心使命是**保证宿主与父进程同生共死**：在正常调用下平稳退出并清理系统托盘，在父进程异常崩溃、被杀或系统注销时毫秒级自杀，杜绝任务栏留存假死幽灵图标。

---

## 2. 目标、非目标与反目标 (Goals, Non-Goals, Anti-Goals)

### 2.1 目标 (Goals)
1. **进程绑定与防孤儿防线**：多重机制保证父进程一旦消亡，宿主立刻退出并清理托盘。
2. **纯粹静默安全退出（方案 B）**：收到父进程 `shutdown` 指令后，直接执行原生注销并退出（code 0），以进程消亡作为确定信号，避免管道回包引发的 `EPIPE` 竞态。
3. **真实就绪握手**：`ready` 消息必须严格在原生托盘服务注册成功的回调后投递，绝不报虚假就绪。
4. **规范退出码体系**：通过退出码区分正常业务消亡（0）与环境/协议致命错误（1/2）。
5. **保证注销幂等性**：无论是正常退出、信号中断还是异常自毁，托盘清理注销逻辑执行且仅执行一次。

### 2.2 非目标 (Non-Goals)
1. 不在宿主内实现多进程看门狗或守护重拉（宿主仅作为受控端，重拉与降级由父进程裁决）。
2. 不单方面拦截菜单的 "退出" 项（菜单点击仅上报 `click`，退出与否完全由父进程下发 `shutdown` 决定）。

### 2.3 反目标 (Anti-Goals / 红线)
1. **严禁托盘图标假死残留**：任何退出路径必须调用底层注销（如 Win32 `NIM_DELETE`、D-Bus unregister），杜绝鼠标滑过才消失的假死图标。
2. **严禁主线程事件循环脱节**：必须确保 `runtime.LockOSThread()` 并在 OS 主线程运行平台事件循环。
3. **严禁孤儿驻留**：父进程消亡后，宿主存活时间不得超过 50 毫秒。

---

## 3. 状态机与生命周期时序 (Lifecycle State Machine)

```
       [启动 main()]
            │
            ▼
    [状态: Initializing] ── 配置解析/平台注册失败 ──▶ [Fatal Exit (Code 1)]
            │                                           (报 CONFIG_ERROR / TRAY_INIT_FAILED)
     底层托盘注册成功 (onReady)
            │
            ▼
       [投递 ready] ─── (pid, protocol: 1)
            │
            ▼
     [状态: Running] ◀─── 监听 stdin / 处理 UI 调度
            │
            │
  收到 shutdown /
  stdin 读到 EOF (父进程死亡) /
  捕获 SIGTERM/SIGINT (或 SIGHUP)
            │
            ▼
    [状态: Terminating]
            │
     触发 ExitGuard (sync.Once 清理注销)
            │
            ▼
    [Clean Exit (Code 0)]
```

---

## 4. 防孤儿进程三道防线 (Three-Tier Orphan Defense)

为实现毫秒级自杀，宿主构建以下三道互补防线：

### 4.1 第一道防线：stdin 管道破裂/EOF 侦听（跨平台通用）
- **原理**：操作系统匿名管道中，当父进程消亡（无论是正常退出、SIGKILL 强退还是 Panic 崩溃），操作系统内核会自动关闭管道写端。
- **宿主行为**：宿主 `stdin` 读协程中的 `ReadBytes` / `Scan` 会立刻收到 `io.EOF` 或管道 broken 错误。
- **触发处置**：读协程一旦检测到 EOF，立即调用全局退出守卫 `ExitGuard(0)`，无需等待任何超时。

### 4.2 第二道防线：Linux 内核级父进程死亡信号绑定（Linux 专享）
- **原理**：在 Linux 下，子进程可通过系统调用设置 `PDEATHSIG`。
- **宿主行为**：在 `main` 初始化阶段调用纯 Go 封装的系统调用：
  ```go
  unix.Prctl(unix.PR_SET_PDEATHSIG, uintptr(syscall.SIGTERM), 0, 0, 0)
  ```
- **防护边界**：即使宿主输入协程被某种极端死锁卡住，一旦父进程消亡，Linux 内核会直接向宿主进程注入 `SIGTERM` 信号。宿主的信号监听器捕获后执行注销并退出。
- **跨平台隔离**：该系统调用依赖 `golang.org/x/sys/unix` 且仅适用于 Linux，实现必须置于带有 `//go:build linux` 构建标签的独立源文件（如 `lifecycle_linux.go`），非 Linux 平台提供空实现的存根（如 `lifecycle_other.go`）。

### 4.3 第三道防线：退出守卫幂等注销（ExitGuard）
- **设计**：通过 `sync.Once` 封装清理逻辑：
  ```go
  var exitOnce sync.Once

  func ExitGuard(code int) {
      exitOnce.Do(func() {
          // 1. 调用底层托盘注销
          if tray != nil {
              tray.Quit() // 触发 NIM_DELETE 或 D-Bus Unregister
          }
          // 2. 终止当前进程
          os.Exit(code)
      })
  }
  ```
- **效果**：无论由 stdin EOF、`shutdown` 消息、操作系统信号还是 Panic 触发，清理注销保证执行且仅执行一次。

---

## 5. 退出契约与退出码规范 (Exit Specifications)

### 5.1 `shutdown` 指令处理（采用方案 B）
1. 父进程发送 `{"type": "shutdown"}`。
2. 宿主收到后，**不向 stdout 发送回执**，直接调用 `ExitGuard(0)`。
3. 父进程通过监测子进程状态（如 `Process.waitFor()` 或管道读取断开）获知宿主已彻底停止。
*理由：消除宿主写回执与父进程快速关管道之间的 `EPIPE` 竞态，最干净利落。*

### 5.2 标准退出码定义
| 退出码 (`Exit Code`) | 语义类型 | 触发场景 |
| :---: | :--- | :--- |
| **`0`** | **正常退出** | 收到 `shutdown` 指令、stdin 读到 EOF（随父进程正常或异常消亡）、捕获到外部 `SIGINT` / `SIGTERM` / 系统注销 |
| **`1`** | **致命错误** | 配置文件缺失/损坏、无图形界面支持、原生托盘注册失败（对应 `CONFIG_ERROR` / `TRAY_INIT_FAILED`） |

---

## 6. 构建者技术决策清单 (Builder's Calls)

1. **主线程锁定**：在 `main.go` 开头强制声明 `runtime.LockOSThread()`，并将 `tray.Run()` 放在主 goroutine 的最后一行运行。
2. **`ready` 发送点**：将 `sendReady()` 注册在 `systray.Run` 的就绪回调参数中，确保底层 Win32 消息循环或 D-Bus SNI 实例完全绑定后才通知父进程。
3. **信号捕获**：跨平台统一监听 `syscall.SIGINT` 和 `syscall.SIGTERM`。针对 POSIX 平台特有的 `syscall.SIGHUP`（Windows Go 标准库未定义该常量），使用 `//go:build !windows` 条件编译文件或辅助函数隔离，避免 Windows 平台编译失败；捕获后统一委托给 `ExitGuard(0)`。
4. **集成测试**：编写 `lifecycle_test.go`，模拟子进程启动后直接 kill 模拟父进程，断言宿主进程在 50ms 内完全消失，无残留进程。
