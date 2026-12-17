# 托盘与菜单模块进度日志 (Tray Menu Progress Log)

### 2026-12-17 — 托盘图标左键单击响应配置（leftClick）

- 配置模型新增顶层可选 `leftClick`：省略或 `"first"` 默认响应顶层第一个可响应项（跳过分割线、禁用项、纯展示项与子菜单容器）；`"none"` 禁用响应；其余值按菜单项 `id` 指定目标（普通动作项/复选项，支持嵌套）。未知 id 在启动配置校验时报致命 `CONFIG_ERROR`；`"first"`/`"none"` 为保留值。
- `MenuEngine` 抽取可复用的菜单项激活闭包并新增 `TriggerLeftClick()`：默认与 `"first"` 在 `Build()` 解析首项，显式 id 从 `actions` 索引查找；响应与菜单点击同语义（URL 本地调起浏览器、动作上报 `click`、复选本地翻转并携带最新 `checked`），禁用目标 no-op。
- `main.go` 注册 `trayIcon.OnClick` 经 `trayState.TriggerLeftClick()` 路由当前生效引擎，`setLocale` 替换引擎后左键仍命中新菜单；`demo.go` 同步接线。Windows/Linux 生效；macOS 挂载菜单后由系统直接展开菜单（库层无独立左键回调），保持原生默认并忽略该配置。
- 同步 `config.schema.json`、示例配置、中英文 README 与 CHANGELOG；配置/托盘/主程序新增单测覆盖默认首项选择、URL/复选/动作、显式 id/嵌套、`none`、禁用目标、运行期禁用切换、重建与引擎交换；IPC 协议消息集未变。

### 2026-10-19 — 基于审查加固复选框状态隔离与浏览器调起失败告警

- 复选框状态隔离：导出 `ErrItemNotCheckable` 哨兵错误，在 `UpdateItem` 中当 `checked != nil` 时前置核验项的可勾选性，严禁向普通动作项非法注入勾选状态，保证属性定向更新的原子性与类型安全。
- 浏览器调起错误透明化：在 URL 项点击处理中捕获 `LaunchBrowser` 错误，非 nil 时向 `os.Stderr` 输出带 URL 与错误根因的 warning 诊断日志。
- 自动化测试与审查闭环：补充导出的哨兵错误断言、非勾选项更新 checked 拒绝及 URL 调起失败告警捕获测试，竞态检测（`-race`）全部通过，审查确认通过。

### 2026-10-19 — 基于审查重构 Windows 原生浏览器调起并消除参数截断

- 原生 Win32 浏览器调起重构：在 `host/tray/browser_windows.go` 中彻底废除 `cmd /c start ""` 命令行拼接，改为纯 Go Win32 `ShellExecuteW` 系统调用，消除 URL 中 `&` 参数截断风险与控制台黑框弹出，严格满足零 CGO。
- 架构兼容与测试桩：导出 `ErrShellExecute` 并提供可注入的测试桩与通用 `commandRunner` 桥接，重构 Windows 专用单元测试，审查确认通过。

### 2026-10-18 — Windows 高分屏 High-DPI 渲染适配与字体清晰化闭环

- 高分屏菜单清晰度优化：在 `host/dpi_windows.go` 中通过 `user32.dll` 声明 `SetProcessDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)`（并向下兼容 `SetProcessDpiAwareness` 与 `SetProcessDPIAware`）。
- 解决高分辨率显示器（125%/150%/200% 缩放）下上下文菜单因系统位图拉伸造成的字体模糊，实现 1:1 物理像素矢量渲染与 ClearType 亚像素抗锯齿。

### 2026-10-17 — 完成 Task 4 配置驱动原生系统托盘与菜单构建引擎落地与全量测试闭环

- 实现 `MenuEngine`：在 `host/tray/menu.go` 中递归构建菜单树，支持分割线、URL 外部跳转自闭环、多级嵌套子菜单容器、复选框动作项与普通业务动作项。
- 落地原生句柄索引与定向更新：基于 `sync.RWMutex` 线程安全字典缓存带 ID 的 `*systray.MenuItem` 句柄；实现 `UpdateItem` 支持 $O(1)$ 微调标题、勾选状态与置灰状态。
- 复选框自闭环与无锁回调：复选框项点击时本地即时翻转 UI 标记并上报带 `checked` 的事件；外部回调均在锁外触发，彻底杜绝重入死锁。
- 全量测试闭环：在 `host/tray/menu_test.go` 中编写 28 个测试套件，全面覆盖递归构建、URL 拦截、复选框本地翻转、动态属性更新、重入防死锁及 80 协程并发竞态检测（`-race` 零竞态全部通过）。

### 2026-10-17 — 完成 Task 3 跨平台浏览器调起助手落地与全量测试闭环

- 实现跨平台默认浏览器调起：在 `host/tray/browser.go` 中提供 URL 校验（仅支持 `http` / `https` 协议并阻断注入）、非阻塞启动（`Start()`）与协程异步回收进程（`cmd.Wait()`），提供 `sync.RWMutex` 保护的可替换 `commandRunner` 测试桩。
- 平台命令隔离：`browser_windows.go`（`cmd /c start ""` 前置空标题防窗口名劫持）与 `browser_other.go`（Linux `xdg-open`、macOS `open`）。
- 全量测试闭环：语句覆盖率达 97.4%，全平台交叉编译验证无误，并发安全与竞态检测（`-race`）全部通过。

### 2026-10-17 — 引入复选框菜单项支持与原生句柄定向属性更新

- 复选框菜单项原生支持：配置模型与模式规范增加可选 `"checked": boolean` 属性；点击时宿主本地当次翻转原生勾选标记并上报带最新状态的 `click` 事件。
- 原生句柄索引与定向更新：启动时建立带 ID 原生菜单句柄的映射表，收到父进程 `update` 指令时调用原生 API 原地微调文本/Summary、勾选状态与置灰状态。
- 同步更新配置模式 [`resources/common/config.schema.json`](../resources/common/config.schema.json)、模板文件与设计文档。

### 2026-10-16 — 基于审查完善浏览器拉起安全命令与菜单项禁用状态规范

- 完善浏览器拉起：Windows 平台执行浏览器调起命令采用安全的 `cmd /c start ""`，消除 `rundll32` 参数注入与转义脆弱性隐患。
- 扩展菜单项规范：支持可选 `"disabled": true` 属性，用于置灰常驻展示状态且不响应点击。
- 产出标准配置模式校验模式文件 [`resources/common/config.schema.json`](../resources/common/config.schema.json)。
- 同步更新 [`docs/superpowers/specs/2026-10-16-tray-menu-design.md`](../docs/superpowers/specs/2026-10-16-tray-menu-design.md) 与 [`modules/tray_menu.md`](tray_menu.md)。

### 2026-10-16 — 补充内置 URL 动作直接调起浏览器规范

- 菜单配置扩充 `url` 属性：点击后由宿主直接异步调用系统默认浏览器打开网页（Linux: `xdg-open`、macOS: `open`、Windows: `rundll32`），本地自闭环，完全不上报 IPC。
- 业务动作项（带 `id` 且无 `url`）才向父进程上报 `click` 事件。
- 更新配置模板 [`resources/common/config.json`](../resources/common/config.json)。
- 同步更新设计规范 [`docs/superpowers/specs/2026-10-16-tray-menu-design.md`](../docs/superpowers/specs/2026-10-16-tray-menu-design.md) 与协议规范 [`docs/ipc-protocol.md`](../docs/ipc-protocol.md)。

### 2026-10-16 — 重构确立“配置完全驱动 + 极简 IPC”架构，全面瘦身

- 彻底转向配置驱动架构：托盘菜单结构与层级组完全由 `config.json` 静态穷尽定义。
- 确立子菜单本地自闭环处理原则：子菜单展开/切换本地处理，严禁向父进程上报 IPC。
- 彻底废除全量更新、增量 patch 机制及其代际防幽灵与两阶段事务复杂度。
- 建立标准配置模板文件 [`resources/common/config.json`](../resources/common/config.json)。
- 同步重写 [`docs/superpowers/specs/2026-10-16-tray-menu-design.md`](../docs/superpowers/specs/2026-10-16-tray-menu-design.md) 与 [`modules/tray_menu.md`](tray_menu.md)。

### 2026-10-16 — 完成托盘与菜单调度模块独立头脑风暴与详细设计规范落地

- 排查并闭环托盘与菜单调度核心架构决策：
  1. 确立复选框单向数据流载荷定义：点击事件直接上报用户目标意图 `!current`，原生状态绝不自反转，由父进程 `patch` 决策。
  2. 确立代际计数器（Generation Counter）机制：每次 `update` 代际递增，彻底丢弃旧代际原生幽灵点击回调。
  3. 确立深度优先递归 ID 唯一性校验，出现重复立即拒绝并上报 `DUPLICATE_ITEM_ID`。
  4. 扩展 `patch` 支持顶层可选 `tooltip` 增量更新，避免为修改悬停文本而全量重建菜单。
  5. 明确所有底层原生 UI 调用 100% 通过容量 256 的 `cmdChan` 投递至主线程串行消费，彻底杜绝 UI 跨线程崩溃。
- 产出独立规范文档 [`docs/superpowers/specs/2026-10-16-tray-menu-design.md`](../docs/superpowers/specs/2026-10-16-tray-menu-design.md)。
- 同步更新模块文档 [`modules/tray_menu.md`](tray_menu.md)。

### 2026-10-16 — 头脑风暴与业务模块划分完成，IPC 协议规范确认

- 确立可勾选菜单项（Checkbox）单向数据流原则：点击仅向父进程上报意图，原生勾选状态由父进程 `patch` 决策，保证状态唯一性。
- 确立主线程指令调度器（Channel Actor 模式），杜绝后台 goroutine 直接修改 UI 引发的数据竞态。
- 确认托盘图标遵循 `resources/<platform>/` 静态打包约定。
