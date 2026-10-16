# 项目总体进度日志 (Progress Log)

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
