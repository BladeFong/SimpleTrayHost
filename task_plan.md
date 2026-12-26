# 任务规划与模块状态 (Task Plan)

## 总体定位
`simple-tray-host` 独立纯 Go 原生系统托盘与系统通知宿主进程，零 CGO，通过 `stdio` + JSON Lines 与任意父进程通信。

## 模块规划概要与状态引用

| 模块名称 | 业务耦合边界 | 核心职责 | 当前状态 | 模块设计文档 | 模块进度日志 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **IPC 协议与通信** (`ipc`) | 进程间通信层 | stdio 极简 6 消息帧编解码、缓冲区背压控制、叶子点击转发与通知派发 | 审查与测试闭环 (Approve) | [`modules/ipc.md`](modules/ipc.md)（详见 [`spec`](docs/superpowers/specs/2026-10-16-ipc-design.md)） | [`modules/ipc_progress.md`](modules/ipc_progress.md) |
| **生命周期守护** (`lifecycle`) | 进程治理层 | 配置加载与就绪握手、stdin EOF 毫秒级自杀、内核死亡信号绑定与资源注销 | 审查与测试闭环 (Approve) | [`modules/lifecycle.md`](modules/lifecycle.md)（详见 [`spec`](docs/superpowers/specs/2026-10-16-lifecycle-design.md)） | [`modules/lifecycle_progress.md`](modules/lifecycle_progress.md) |
| **托盘与菜单调度** (`tray_menu`) | 原生 UI 呈现层 | 本地配置驱动构建、多层子菜单本地展开自闭环、叶子动作点击映射、托盘图标与 Tooltip | 审查与测试闭环 (Approve) | [`modules/tray_menu.md`](modules/tray_menu.md)（详见 [`spec`](docs/superpowers/specs/2026-10-16-tray-menu-design.md)） | [`modules/tray_menu_progress.md`](modules/tray_menu_progress.md) |
| **系统通知分发** (`notification`) | 系统服务对接层 | Linux D-Bus、Windows 经典 `Shell_NotifyIconW` 与可选 WinRT Toast（含 `expireAfter` 操作中心过期）、macOS `UNUserNotificationCenter`；公共异步队列、图标校验、`ack` 与错误上报 | 审查与测试闭环 (Approve) | [`modules/notification.md`](modules/notification.md)（详见 [`spec`](docs/superpowers/specs/2026-10-16-notification-design.md)） | [`modules/notification_progress.md`](modules/notification_progress.md) |

## 后续里程碑
1. **里程碑 1（已完成）**：Go 宿主进程各模块完整实现、自动化测试与 Windows 交互验证。
2. **里程碑 2（后续）**：跨平台矩阵交叉编译验证（Windows/macOS/Linux）。
3. **里程碑 3（解耦绑定）**：KMP (Kotlin) Gradle 插件与运行时绑定实现。

## 质量保证与代码审查
- **并发安全与代码质量审查报告**：[`docs/code-review-20261018-concurrency-and-quality.md`](docs/code-review-20261018-concurrency-and-quality.md)（已评定 `Approve`，全量问题闭环）
- **架构契约与平台兼容审查报告**：[`docs/code-review-20261018-architecture-and-compatibility.md`](docs/code-review-20261018-architecture-and-compatibility.md)（已评定 `Approve`，全量问题闭环）
- **全模块质量与鲁棒性全面审查报告**：[`docs/code-review-20261019.md`](docs/code-review-20261019.md)（已评定 `Approve`，全量问题闭环）
- **i18n 模块与自动探测移除专项审查报告**：[`docs/code-review-20261026.md`](docs/code-review-20261026.md)（首次正式审查 `host/i18n/`；评定 `Comment`，2 项 Minor 已全量闭环）



