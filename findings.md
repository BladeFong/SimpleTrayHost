# 技术研究、决策与需求分析概要 (Findings & Decisions)

## 总体背景与技术决策
1. **轻量桌面痛点**：CMP 桌面端绑定的 AWT `SystemTray` 在现代桌面不稳定且重旧；Tauri 捆绑全量 WebView 与 Rust 构建环境对纯后台服务过重。
2. **核心选型**：纯 Go 1.25+，依赖 `gogpu/systray`，坚决不引入 CGO，保证多平台交叉编译顺畅。
3. **架构解耦**：优先落地通用语言无关的 IPC 协议与独立 Go 宿主进程，后续再做 Kotlin 绑定，避免协议为单一语言跑偏。

## 业务模块明细引用

- **IPC 协议与通信**：菜单结构静态化，增加已存在菜单项定向属性更新（`update`：Summary 文本/勾选/禁用），`click` 携带最新勾选状态，背压缓冲与读超限自愈。详见 [`modules/ipc.md`](modules/ipc.md)。
- **生命周期守护**：启动加载本地配置、管道断开自杀（防孤儿进程）、Linux 内核 `PR_SET_PDEATHSIG`（条件编译隔离）、跨平台安全信号处理（Windows 排除 SIGHUP）、`sync.Once` 幂等注销守卫与静默关机。详见 [`modules/lifecycle.md`](modules/lifecycle.md)。
- **托盘与菜单调度**：纯配置驱动静态菜单树（`config.json`）、复选框菜单项（`checked`）本地翻转自闭环并上报、原生句柄索引与 `update` 属性微调、子菜单展开本地自闭环、内置 URL 动作直接由 Win32 `ShellExecuteW` / `open` / `xdg-open` 调浏览器（不上报 IPC）、支持可选 `disabled` 状态项、叶子业务动作点击映射、Windows 高分屏 PerMonitorV2 矢量渲染。详见 [`modules/tray_menu.md`](modules/tray_menu.md)。
- **系统通知分发**：Linux D-Bus 原位刷新（带容量上限防内存泄漏）、Windows 动态 uID 经典气泡 + GDI+ HICON 路径缓存、可选 `--aumid` WinRT Toast（含 `expireAfter` → `ExpirationTime` 操作中心过期，失败回退经典，AUMID 注册由集成方负责）、`critical` 警报分级（`NIIF_ERROR` 红色错误角标与警告音）、macOS `UNUserNotificationCenter` 附件图标、大图标异常自愈不阻断正文。详见 [`modules/notification.md`](modules/notification.md)。

## 代码审查与质量审计
- [`docs/code-review-20261018-concurrency-and-quality.md`](docs/code-review-20261018-concurrency-and-quality.md)：全面覆盖并发安全、Channel 缓冲背压、异常排空自愈、Win32/D-Bus 句柄生命周期与退出清理顺序审计（已评定 `Approve`，全量问题闭环）。
- [`docs/code-review-20261018-architecture-and-compatibility.md`](docs/code-review-20261018-architecture-and-compatibility.md)：全面覆盖 6 类 IPC 原子消息契约吻合度、三道防孤儿防线严密性、Windows DPI 与 Win32 消息窗口多实例隔离、macOS/Linux 通知驱动边界审计（已评定 `Approve`，全量问题闭环）。
- [`docs/code-review-20261019.md`](docs/code-review-20261019.md)：全面覆盖相对路径图标寻址、菜单复选框状态一致性、浏览器调起错误透明度、配置前置静态校验与通知超时负数防御（已评定 `Approve`，全量问题闭环）。
- [`docs/code-review-20261026.md`](docs/code-review-20261026.md)：首次正式审查 `host/i18n/` 模块与“移除启动期系统语言自动探测”变更；交叉核对零 CGO / IPC 消息集不变（`ready.protocol`=2）/ 无 i18n 块同指针透传向后兼容 / 回退链确定性 / setLocale 五步语义与协议吻合（已评定 `Comment`，2 项注释/文档一致性 Minor 已全量闭环）。


