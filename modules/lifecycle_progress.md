# 生命周期与守护模块进度日志 (Lifecycle Progress Log)

### 2026-10-19 — 基于审查加固清理项 panic 隔离与 Linux 防孤儿瞬时竞态自愈

- 退出清理链 panic 隔离：在 `ExitGuard.Exit` 遍历清理项时，为每个清理回调包装闭包 `defer recover()`，保证单个清理项 panic 不阻断其余清理项及最终退出。
- Linux 孤儿逃逸防护：在 `SetupParentDeathSignal` 设置 `PR_SET_PDEATHSIG` 后立即检测 `os.Getppid() == 1`，父进程预先死亡时主动向自身发送 `SIGTERM` 终结退出。
- 自动化测试与审查闭环：新增单项与多项 cleanup panic 穿透隔离测试及 Linux 孤儿自杀命名空间隔离测试，审查确认通过。

### 2026-10-17 — 完成 Task 6 进程生命周期守护与防孤儿防线落地与全量测试闭环

- 实现 `ExitGuard` 幂等注销守卫：在 `host/lifecycle/lifecycle.go` 中基于 `sync.Once` 与 `atomic.Bool` 确保清理回调按 FIFO 顺序执行且仅执行一次，支持自定义 `exitFn` 便于单测与状态实时感知。
- 实现 Linux 父进程死亡信号绑定：在 `host/lifecycle/lifecycle_linux.go` 中通过 `unix.Prctl` 将父进程死亡信号绑定为 `SIGTERM`，非 Linux 平台提供空实现存根（`lifecycle_other.go`）。
- 跨平台信号隔离与优雅退出：
  - POSIX（`signals_posix.go`）：监听 `SIGINT`、`SIGTERM`、`SIGHUP` 并在触发时调用 `onExit(0)`，提供注销 `stop` 函数。
  - Windows（`signals_windows.go`）：仅监听 `SIGINT` 与 `SIGTERM`，严格隔离 Windows 未定义的 `SIGHUP` 常量。
- 全量测试闭环：在 `host/lifecycle/*_test.go` 中编写 10 个测试用例，覆盖率达 94.1%，`-race` 检测零竞争，Windows 与 Darwin 交叉编译全部通过。

### 2026-10-16 — 基于审查完善跨平台生命周期与信号处理规范

- 完善生命周期守护：明确 Linux `unix.Prctl` 系统调用使用 `//go:build linux` 独立文件隔离，跨平台提供空实现存根。
- 跨平台信号安全隔离：统一监听 `SIGINT` 与 `SIGTERM`，针对 Windows Go 未定义的 `SIGHUP` 采用条件编译隔离，防范跨平台编译失败。
- 退出码精简：移除无调用场景的 Exit Code 2，统一退出码体系为 0（正常退出/随父进程消亡）与 1（环境或配置致命错误）。
- 同步更新 [`docs/superpowers/specs/2026-10-16-lifecycle-design.md`](../docs/superpowers/specs/2026-10-16-lifecycle-design.md) 与 [`modules/lifecycle.md`](lifecycle.md)。

### 2026-10-16 — 重构确立“配置完全驱动 + 极简 IPC”架构，全面瘦身

- 确立配置驱动启动流程：从本地 `config.json` 加载托盘图标与静态菜单，解析失败上报 `CONFIG_ERROR`。
- 确立就绪握手原则：`ready` 消息仅在底层托盘原生完全初始化后发出，附带 `pid` 与 `protocol: 1`。
- 规范正常关机（方案 B）：收到 `shutdown` 直接执行托盘注销与进程退出（Exit Code 0），不回发 ack，杜绝管道竞争。
- 确立三道防线防孤儿驻留（stdin EOF 自杀、Linux 内核 `PDEATHSIG`、`sync.Once` 幂等注销守卫）。
- 同步更新设计规范 [`docs/superpowers/specs/2026-10-16-lifecycle-design.md`](../docs/superpowers/specs/2026-10-16-lifecycle-design.md) 与 [`modules/lifecycle.md`](lifecycle.md)。

### 2026-10-16 — 完成生命周期模块独立头脑风暴与详细设计规范落地

- 排查并闭环生命周期与防孤儿守护底层关键决策：
  1. 确立 `shutdown` 采用方案 B（直接注销托盘并 Exit Code 0 退出，不回发 ack，杜绝 EPIPE 管道竞态）。
  2. 确立 `ready` 握手严格绑定底层托盘就绪回调，杜绝无图形界面时的虚假就绪。
  3. 规范跨平台退出码体系（0: 正常退出/随父进程消亡；1: 环境致命错误；2: 协议致命错误）。
  4. 采用 `sync.Once` 封装 `ExitGuard` 全局退出守卫，保证系统托盘句柄在所有退出路径下 100% 幂等注销。
- 产出独立规范文档 [`docs/superpowers/specs/2026-10-16-lifecycle-design.md`](../docs/superpowers/specs/2026-10-16-lifecycle-design.md)。
- 同步更新模块文档 [`modules/lifecycle.md`](lifecycle.md)。

### 2026-10-16 — 头脑风暴与业务模块划分完成，IPC 协议规范确认

- 确立孤儿进程三道防线设计（stdin EOF 毫秒自杀 + Linux 内核 `PR_SET_PDEATHSIG` + 退出注销钩子）。
- 明确父进程异常断开时的即刻自毁机制，杜绝任务栏假死托盘。
- 将生命周期关键约束写入 [`docs/ipc-protocol.md`](../docs/ipc-protocol.md)。
