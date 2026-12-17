# 阶段规划、决策记录 （拆分自 task_plan.md）

## 模块定位与职责
`tray_menu` 模块负责系统托盘图标常驻、Tooltip 提示展示、以及静态菜单树的本地解析与渲染。
- **纯 Go 零 CGO 接入**：基于 `gogpu/systray`，直调各平台原生底层接口。
- **详细设计规格**：参见专用模块设计文档 [`docs/superpowers/specs/2026-10-16-tray-menu-design.md`](../docs/superpowers/specs/2026-10-16-tray-menu-design.md)。
- **配置完全驱动**：启动时直接读取本地配置文件（`config.json`），一次性完成托盘图标、Tooltip 与菜单树构建。
- **层级导航本地自闭环**：菜单展开、子菜单层级跳转完全由宿主在本地 UI 线程处理，**绝不向上层父进程发送任何 IPC 导航事件**。
- **叶子业务动作触发**：具备 `id` 且无 `url` 的项向父进程输出 `click` 事件；带 `url` 的项由宿主直接调用系统默认浏览器打开，本地自闭环。支持可选的 `disabled: true` 状态项展示及 `checked: bool` 复选框项。
- **定向属性微调**：内存建立带 ID 菜单项的原生句柄索引，接收父进程 `update` 指令 O(1) 修改展示文本/Summary、勾选状态及置灰状态。

---

# 研究发现、技术决策、需求分析 （拆分自 findings.md）

## 1. 痛点与根因
- 之前过度设计的动态菜单 patch 机制试图在托盘中构建复杂交互，忽略了桌面后台应用的复杂功能理应由浏览器 Web 页面承载，桌面托盘仅需作为纯粹的快捷入口。
- 但将菜单完全静死会导致父进程无法更新状态摘要（如“服务运行中 (端口: 8080)”）或联动修改配置开关。合理的做法是：结构不可增删，但属性可定向修改。
- 调起默认浏览器打开 Web 管理页或文档本是本地基础能力，若上报父进程再由父进程调起属于多余的链路往返。

## 2. 技术决策与规范
1. **纯静态配置化结构与属性定向更新**：
   - 托盘菜单结构通过 `config.json` 静态穷尽定义，彻底砍掉动态增删节点与复杂树同步。
   - 支持可选的 `disabled: true` 字段展示置灰不可交互状态；支持 `checked: bool` 声明原生复选框。
   - 内存建立 `map[string]*systray.MenuItem` 句柄映射，支持响应父进程轻量 `update` 指令定向更新文本、勾选与可用状态。
2. **勾选菜单本地翻转自闭环**：
   - 用户点击复选框项时，宿主在本地直接翻转勾选状态刷新 UI，同时上报携带最新状态的 `click` 事件（`{"type":"click","id":"...","checked":bool}`），无需父进程回执下发。
3. **层级跳转本地消化**：
   - 用户展开子菜单或在层级组间跳转，由原生菜单系统自身处理，不产生任何 IPC 流量。
4. **内置 URL 动作项本地直调与 Windows 原生 ShellExecute 重构**：
   - 菜单项声明 `"url": "http://..."` 时，宿主点击直接非阻塞调用 OS 默认浏览器打开（Linux: `xdg-open`、macOS: `open`），本地完成，绝不上报 IPC；
   - Windows 平台彻底废除 `cmd /c start ""` 命令行拼装机制，全面重构为纯 Go Win32 `ShellExecuteW` 系统调用，消除 URL 中 `&` 参数被 shell 截断风险与控制台黑框瞬时闪烁，严格保持零 CGO。
5. **叶子业务动作映射**：
   - 仅对具备 `id` 且无 `url` 的叶子业务动作项注册回调并向 stdout 输出 `{"type":"click", "id":"..."}`。
6. **配置校验防冲突**：
   - 启动加载配置时深度优先遍历整棵菜单树，发现重复叶子 `id` 直接报错 `CONFIG_ERROR` 并退出，防范配置歧义。
7. **Windows 高分屏 High-DPI 矢量渲染适配**：
   - 现象：在 Windows 11 高分屏笔记本（125%、150%、200% 缩放比例）下，默认 DPI Unaware 会导致 DWM 对上下文菜单执行低清位图拉伸，字体模糊。
   - 决策：在 Windows 进程初始化时声明 `SetProcessDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)`，由 Windows DWM 直接以 1:1 原生物理像素绘制菜单文字并开启 ClearType，呈现锐利高清字体。
8. **复选框状态隔离与 URL 调起失败透明化告警**：
   - 复选框状态前置隔离：在 `MenuEngine.UpdateItem` 处理 `checked != nil` 时，前置核验目标菜单项是否具有可勾选性（是否存在于 `checkedStates` 中）；若对普通动作项或非勾选项传入 `checked`，立即拒绝并返回导出的 `ErrItemNotCheckable`（主程序对应向父进程应答非致命 `INVALID_JSON`），杜绝属性脏写与类型混淆。
   - 浏览器调起告警：URL 项点击执行 `LaunchBrowser` 失败时，向 `os.Stderr` 捕获并输出格式化 warning 诊断日志，在保持 stdout IPC 纯净的同时提升故障可观测性。
9. **托盘图标左键单击响应配置（`leftClick`）**：
   - 配置顶层新增可选字符串字段 `leftClick`：省略或 `"first"`（默认）取顶层菜单中第一个可响应项（跳过分割线、`disabled: true`、纯展示项与子菜单容器）；`"none"` 禁用响应；其他值按菜单项 `id` 定位（普通动作项/复选项，支持嵌套）。未知 id 在配置校验阶段报致命 `CONFIG_ERROR`；`"first"`/`"none"` 为保留值。
   - 响应复用菜单点击的激活闭包，语义一致：URL 项本地调起默认浏览器（不上报 IPC）、动作项上报 `click`、复选项本地翻转并上报最新 `checked`；目标被禁用时 no-op。`MenuEngine` 维护 `actions` 索引与解析后的 `leftClickAction`，对外提供 `TriggerLeftClick()`。
   - 宿主经 `trayState.TriggerLeftClick()` 路由当前生效引擎，`setLocale` 原子替换后左键仍作用于新菜单。平台方面：Windows/Linux 经 `gogpu/systray` 的 `OnClick` 触发；macOS 挂载原生菜单后点击由系统直接展开菜单（库层无独立左键回调），保持原生默认行为并忽略该配置。
