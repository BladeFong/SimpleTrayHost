# 阶段规划、决策记录 （拆分自 task_plan.md）

## 模块定位与职责
`lifecycle` 模块负责宿主进程的完整生命周期管理、事件循环托管与孤儿防死守护。
- **详细设计规格**：参见专用模块设计文档 [`docs/superpowers/specs/2026-10-16-lifecycle-design.md`](../docs/superpowers/specs/2026-10-16-lifecycle-design.md)。
- **启动与真实就绪握手**：先加载并解析 `config.json`，在底层原生托盘注册成功的回调后投递 `ready` 消息（`pid`, `protocol: 1`），杜绝虚假就绪；配置失败上报 `CONFIG_ERROR` 退出。
- **正常关机（方案 B）**：收到 `shutdown` 消息后，不发回执直接注销系统托盘并退出（Exit Code 0），避免管道关闭与写 ack 的 `EPIPE` 竞态。
- **异常保护与即刻自毁**：当父进程异常崩溃、被 KILL 或 stdin 管道破裂时，毫秒级感知并自杀，严禁托盘图标假死滞留。
- **退出码契约**：明确 Exit Code 0（正常业务退出/随父进程消亡）、1（环境致命错误或配置错误）。

---

# 研究发现、技术决策、需求分析 （拆分自 findings.md）

## 1. 痛点与根因
- 初始代码示例中 `listenStdin` 在遇到 `io.EOF` 时仅退出协程，由于主线程正阻塞在 `systray.Run()` 事件循环中，宿主不会随父进程崩溃而退出，造成任务栏留存大量死托盘图标。
- `ready` 若在底层托盘初始化完成前投递，会使父进程误判宿主状态，产生竞态崩溃。

## 2. 技术决策与防线设计
1. **三道防线杜绝孤儿进程**：
   - **防线一（管道读断开自毁）**：stdin 读协程检测到 EOF 时，立即触发全局退出守卫 `ExitGuard(0)`。
   - **防线二（Linux 内核级父进程绑定）**：启动阶段调用纯 Go `unix.Prctl(unix.PR_SET_PDEATHSIG, uintptr(syscall.SIGTERM), 0, 0, 0)`，父进程消亡时由内核直发 `SIGTERM` 兜底。系统调用由 `//go:build linux` 独立文件承载，跨平台提供空存根。
   - **防线三（幂等退出守卫 ExitGuard）**：基于 `sync.Once` 封装注销与退出逻辑，保证 Win32 `Shell_NotifyIconW(NIM_DELETE)` 或 D-Bus Unregister 执行且仅执行一次。
2. **跨平台信号处理隔离**：
   - 跨平台监听 `SIGINT` 和 `SIGTERM`。POSIX 专有信号 `SIGHUP` 采用 `//go:build !windows` 隔离，避免在未定义 SIGHUP 的 Windows Go 环境下出现编译错误。
3. **静默直接关机（方案 B）**：
   - `shutdown` 处理采用方案 B，不发送额外 ack，由父进程以进程退出作为终止确认信号，彻底杜绝管道破裂异常。
4. **主线程锁定与事件循环**：
   - `main()` 强制声明 `runtime.LockOSThread()`，并将 `ready` 投递绑定至底层 `onReady` 钩子。
5. **清理链 panic 隔离与 Linux 防孤儿瞬时竞态防护**：
   - 异常隔离保护：`ExitGuard` 遍历清理项切片时，为每个 `cleanup()` 闭包包裹独立的 `defer recover()`，保证单个清理回调发生 panic 时不阻断后续清理项与最终的 `exitFn` 退出执行；
   - 瞬时孤儿兜底：Linux 下 `unix.Prctl` 设置 `PR_SET_PDEATHSIG` 成功后立即检查 `os.Getppid() == 1`，若父进程在信号绑定前已先退出（已被 init/systemd 领养），宿主主动向自身发送 `syscall.SIGTERM` 自毁退出，彻底消除孤儿逃逸盲区。
