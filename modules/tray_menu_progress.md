# 托盘与菜单模块进度日志 (Tray Menu Progress Log)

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
