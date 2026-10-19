# Code Review Report — 2026-10-19

## 审查范围

- **Git 提交**：`f2f31f5f9618292c40290c653f3a64ae39d74abc` (fix(host): 基于审查全方位加固并发安全、协议时序与平台兼容性)
- **审查模块**：项目全模块与通用资源
  - `host/`：主程序装配与命令行入口 (`main.go`, `dpi_windows.go`, `demo.go`, `demo_stub.go`)
  - `host/config/`：配置数据模型与语义校验 (`config.go`, `config_test.go`)
  - `host/ipc/`：STDIO JSON Lines 协议帧编解码、背压与防死锁缓冲 (`protocol.go`, `reader.go`, `writer.go`)
  - `host/lifecycle/`：生命周期治理、信号捕获与防孤儿防线 (`lifecycle.go`, `lifecycle_linux.go`, `signals_*.go`)
  - `host/notify/`：跨平台系统通知分发与 ID 映射 (`notify.go`, `notify_linux.go`, `notify_windows.go`, `notify_darwin.go`)
  - `host/tray/`：原生托盘菜单引擎与系统默认浏览器调起 (`menu.go`, `browser.go`, `browser_windows.go`, `browser_other.go`)
  - `resources/` 与 `docs/`：公共资源模板、Schema 验证规范与 IPC 协议契约吻合度
- **审查维度**：
  1. 契约吻合与相对路径解析：配置驱动下资源寻址机制、Schema 约束完备性；
  2. 状态机严密性与交互边界：菜单定向更新（`update`）与复选框勾选状态一致性；
  3. 健壮性与可观测性：错误捕获、负值输入边界防御与 `stderr` 告警透明度；
  4. 跨平台兼容性：Win32 / Linux D-Bus / macOS 原生系统行为差异。

## 结果概要

| 严重级别 | 发现数量 | 已修复 | 仍需处理 | 说明 |
| :--- | :--- | :--- | :--- | :--- |
| **Critical (Block)** | 0 | 0 | 0 | 无致命死锁或未恢复 Panic 隐患 |
| **Major (Comment)** | 2 | 2 | 0 | 相对图标路径跨目录寻址失效、非复选框项注入 checked 状态脱节已完全修复 |
| **Minor (Comment)** | 4 | 4 | 0 | 浏览器调起告警透明度、配置静态预检盲区、负数超时溢出防御、示例默认图标缺失已全量闭环 |

**审查决策**：`Approve`（本轮审查提出的 6 项问题已 100% 修复完毕，相关边界、异常防御与跨目录寻址均补齐了高覆盖率单元测试与集成测试验证）

---

## 审查发现详情与审核结果

### [x] #1 [Major] 配置文件中相对路径托盘图标未相对于配置文件路径解析导致加载失败
- **文件**：[`host/main.go#L88-L104`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/main.go#L88-L104), [`host/integration_test.go#L713-L799`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/integration_test.go#L713-L799)
- **问题分析**：
  在 `host/main.go` 中加载托盘图标时，代码直接使用 `os.ReadFile(cfg.Icon)`。
  根据 Go 标准库规范，当 `cfg.Icon` 为相对路径（如 `"icons/icon.png"`）时，它是相对于**宿主进程当前工作目录 (CWD)** 进行解析的，而非相对于 `--config <path>` 所指定的配置文件所在目录。
  然而在 [`resources/common/config.schema.json`](../resources/common/config.schema.json#L17) 中明确约定：
  `"Path to tray icon file (PNG/ICO), relative to config or absolute"`。
  在实际业务部署场景下，业务主程序通常在自己的工作目录下通过子进程启动宿主（例如 `simple-tray-host --config /opt/myapp/resources/config.json`），此时宿主进程的 CWD 与配置文件所在目录通常不一致。宿主会在 CWD 下寻找相对图标路径并失败（向 `stderr` 输出 `warning: failed to read tray icon...`），导致托盘图标丢失并退化为空白。
- **改进建议**：
  在 `host/main.go` 中读取 `cfg.Icon` 前，若 `!filepath.IsAbs(cfg.Icon)`，优先尝试与配置文件所在目录拼接候选路径：
  ```go
  iconPath := cfg.Icon
  if !filepath.IsAbs(iconPath) {
      candidate := filepath.Join(filepath.Dir(configPath), iconPath)
      if _, err := os.Stat(candidate); err == nil {
          iconPath = candidate
      }
  }
  ```
  若候选路径存在则读取该路径，否则再回退到基于 CWD 的相对路径。这确保严格满足配置 Schema 契约并增强跨目录启动的鲁棒性。
- **审核结果**：✅ 已修复
- **审核意见**：
  在 `host/main.go` 中已引入对非绝对路径 `cfg.Icon` 的双重探测逻辑：优先与 `filepath.Dir(configPath)` 拼接候选绝对路径，核验存在时采用该路径，否则回退到基于 CWD 的相对路径；并在 `host/integration_test.go` 中新增了子目录深层嵌套、文件为空、不存在等场景的多组端到端集成测试，严格满足了 Schema 中定义的 `relative to config or absolute` 契约。

---

### [x] #2 [Major] UpdateItem 允许向普通非复选框菜单项更新 checked 状态导致点击事件与状态脱节
- **文件**：[`host/tray/menu.go#L16-L18`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/tray/menu.go#L16-L18), [`host/tray/menu.go#L165-L196`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/tray/menu.go#L165-L196), [`host/tray/menu_test.go#L913-L1000`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/tray/menu_test.go#L913-L1000)
- **问题分析**：
  在 `host/tray/menu.go` 的 `buildMenuTree` 中，仅初始配置中声明了 `item.Checked != nil` 的菜单项才会通过 `menu.AddCheckbox` 构建，并初始化 `e.checkedStates[actionID]`，同时为其绑定带有状态本地翻转与布尔值上报的回调：
  ```go
  onClick(actionID, &newChecked)
  ```
  而普通动作项（`item.ID != ""` 且 `item.Checked == nil`）是通过 `menu.Add` 构建的标准菜单项，其原生回调固定为：
  ```go
  onClick(actionID, nil)
  ```
  然而在 `UpdateItem` 中：
  ```go
  if checked != nil {
      nativeItem.SetChecked(*checked)
      e.checkedStates[id] = *checked
  }
  ```
  若父进程通过 `update` 指令向一个普通动作项（非 checkbox）下发 `checked: true`：
  1. 底层标准菜单项被强行调用 `SetChecked(true)`，且 `e.checkedStates[id]` 被写入 `true`；
  2. 但该项在原生托盘中的点击回调仍然是最初绑定的普通动作回调，当用户在托盘点击它时，回调**既不会**在本地翻转 `checkedStates`，上报给父进程的 `click` 事件中的 `checked` 也**永远为 `null`**（非布尔值）；
  3. 与此同时，`engine.GetChecked(id)` 却返回 `(true, true)`，导致内部状态、原生 UI 渲染与 IPC 事件上报三者脱节；
  4. 在部分桌面平台（如 macOS Cocoa 或 Linux GTK），对非 Checkbox 类型的标准菜单项调用 Check 标记存在平台未定义行为或样式异常。
- **改进建议**：
  在 `UpdateItem` 处理 `checked != nil` 时，核验该项是否为可勾选菜单（即 `_, isCheckable := e.checkedStates[id]` 是否为 true）。若目标项原本并非复选框菜单项，应拒绝该属性变更并返回语义错误（如 `ErrItemNotCheckable` 或 `ErrInvalidItem`），由 `main.go` 包装为规范的 `INVALID_JSON` 错误帧回传给父进程。
- **审核结果**：✅ 已修复
- **审核意见**：
  在 `host/tray/menu.go` 中新增了导出哨兵错误 `ErrItemNotCheckable = errors.New("item is not checkable")`；并在 `UpdateItem` 入口处对非空的 `checked` 参数执行前置短路核验：若目标项未在 `e.checkedStates` 中注册，则立即原子拒绝变更并返回 `ErrItemNotCheckable`，确保非复选框菜单项在底层和内存中状态均不受污染；`host/main.go` 进而将其转换为非致命的 `INVALID_JSON` 回发给父进程。在 `host/tray/menu_test.go` 中针对顶层普通动作项、组合属性更新的事务原子性、以及多层子菜单内部普通动作项新增了完备单测。

---

### [x] #3 [Minor] LaunchBrowser 异步调起浏览器失败时静默丢弃错误缺乏诊断告警
- **文件**：[`host/tray/menu.go#L69-L85`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/tray/menu.go#L69-L85), [`host/tray/menu_test.go#L290-L345`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/tray/menu_test.go#L290-L345)
- **问题分析**：
  在 `host/tray/menu.go` 构建 URL 跳转项时，点击回调使用 `_ = LaunchBrowser(url)` 忽略了调起失败的错误。
  在 Linux 精简桌面环境下，若系统未安装 `xdg-open` 或未配置默认浏览器，或者在 Windows/macOS 下系统调用失败，宿主控制台与 `os.Stderr` 完全无任何输出。
  相比之下，`main.go` 在托盘图标加载失败时、`notify.go` 在系统通知发送失败时均向 `os.Stderr` 输出了规范的 `warning:` 告警日志。这导致桌面应用开发者在排查“用户点击关于/官网无任何响应”时缺乏关键排查线索。
- **改进建议**：
  在 URL 菜单项点击回调中捕获 `LaunchBrowser(url)` 的错误，并在非 nil 时向 `os.Stderr` 输出警告信息：
  ```go
  if err := LaunchBrowser(url); err != nil {
      fmt.Fprintf(os.Stderr, "warning: failed to launch browser for %q: %v\n", url, err)
  }
  ```
  在保持本地跳转自闭环（不上报父进程 IPC）的同时，提供清晰的控制台诊断透明度。
- **审核结果**：✅ 已修复
- **审核意见**：
  在 `host/tray/menu.go` 构建 URL 跳转项的回调闭包中，已捕获 `LaunchBrowser(url)` 的错误并在非 nil 时通过 `fmt.Fprintf(os.Stderr, "warning: failed to launch browser for %q: %v\n", url, err)` 格式化输出告警；在 `host/tray/menu_test.go` 中新增 `TestMenuEngine_Build_URL_LaunchFailureStderr`，通过重定向 `os.Stderr` 精确验证了错误发生时标准错误输出的完整性，以及禁用项（`disabled: true`）不触发多余告警的隔离特性。

---

### [x] #4 [Minor] config.ValidateConfig 缺少对空文本标签、纯空白 ID 与非法 URL 的前置校验
- **文件**：[`host/config/config.go#L143-L175`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/config/config.go#L143-L175), [`host/config/config_test.go#L510-L720`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/config/config_test.go#L510-L720)
- **问题分析**：
  `host/config/config.go` 的 `validateMenuItem` 目前存在三处静态校验防御盲区：
  1. **空标签未拦截**：仅判断了 `item.Text == nil` 为分割线，若配置中写为 `{"text": ""}` 或 `{"text": "  "}`（开发者误将 `null` 写为 `""`），校验将通过并在系统托盘中生成一个 1 像素高或不可见的破损项；
  2. **纯空白 ID 未拦截**：仅检查了 `item.ID != ""`，若写为 `"id": "   "`，校验通过并注册，但在后续运行期会被 `ipc.Reader` 的 `strings.TrimSpace(msg.ID) == ""` 判定为非法从而无法执行任何 `update`，同时点击时上报空白 ID；
  3. **URL 协议未前置校验**：对声明了 `url` 的菜单项未检查其是否符合 HTTP/HTTPS 协议规范，错误的 URL（如 `ftp://`、`htp://` 或包含非法字符的 URI）在启动时不会被发现，直到用户点击触发 `LaunchBrowser` 时才在后台失败。
- **改进建议**：
  在 `validateMenuItem` 中补充防御性检查：
  1. 当 `item.Text != nil` 时，检查 `strings.TrimSpace(*item.Text) != ""`，若为空白则返回 `ErrInvalidItem`；
  2. 当 `item.ID != ""` 时，检查 `strings.TrimSpace(item.ID) != ""`，禁止纯空白 ID；
  3. 当 `item.URL != ""` 时，使用 `url.Parse` 预检其 Scheme 必须为 `http` 或 `https` 且 Host 非空，确保在启动阶段尽早发现配置语法与协议错误。
- **审核结果**：✅ 已修复
- **审核意见**：
  在 `host/config/config.go` 的 `validateMenuItem` 中补充了三道边界防御：
  1. `strings.TrimSpace(*item.Text) == ""` 严格拦截空字符串或纯空白显示文本；
  2. `item.ID != strings.TrimSpace(item.ID) || strings.TrimSpace(item.ID) == ""` 严格拦截纯空白 ID 及首尾带有空格/换行/制表符的不规范 ID；
  3. 通过 `net/url.Parse` 校验 `item.URL` 必须具有非空 Host，且 Scheme 必须为 `http` 或 `https`。
  在 `host/config/config_test.go` 中新增了 20+ 个细粒度测试用例，覆盖各种非法协议、非法字符、相对路径、空 Host 以及各类空格边界。

---

### [x] #5 [Minor] IPC notify 消息缺少 timeout 负数值校验存在跨平台数值溢出隐患
- **文件**：[`host/ipc/reader.go#L159-L162`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/ipc/reader.go#L159-L162), [`host/ipc/reader_test.go#L360-L375`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/ipc/reader_test.go#L360-L375)
- **问题分析**：
  在 `host/ipc/reader.go` 的 `TypeNotify` 消息解析中，对必填的 `id`、`title`、`body` 进行了空值校验，但未对可选的 `timeout` 字段做负数值校验。
  [`docs/ipc-protocol.md`](ipc-protocol.md) 协议明确规定 `timeout` 字段以毫秒为单位，0 表示常驻不自动消失，默认 5000。若父进程下发负数（如 `{"timeout": -100}`）：
  1. 在 Linux D-Bus 下转为 `int32` 传递，部分桌面通知守护进程对非 -1 的负数处理不确定；
  2. 在 Windows 下转为 `uint32`，负整数强转后会溢出为极大正数（如 `4294967196`），导致意图短超时的通知变成异常长周期的常驻通知。
- **改进建议**：
  在 `ipc/reader.go` 的 `TypeNotify` 解析中补充检查：`if msg.Timeout != nil && *msg.Timeout < 0`，若小于 0 则分发 `ErrCodeInvalidJSON` 并拦截，确保输入数值符合协议规范。
- **审核结果**：✅ 已修复
- **审核意见**：
  在 `host/ipc/reader.go` 的 `TypeNotify` 路由中，已补充负数值拦截分支：`if msg.Timeout != nil && *msg.Timeout < 0`，一旦发现负数立即向父进程分发 `INVALID_JSON`（`"notify timeout cannot be negative"`）且不向分发器投递；在 `host/ipc/reader_test.go` 中补充了 `-1`、`-5000` 以及 `0`（常驻允许）的表驱动测试，彻底杜绝了 Windows 下负数强转 uint32 导致的极大超时溢出问题。

---

### [x] #6 [Minor] resources/common/config.json 引用不存在的图标且与 README 示例路径不一致
- **文件**：[`resources/common/icon.png`](https://github.com/BladeFong/SimpleTrayHost/blob/main/resources/common/icon.png), [`resources/common/config.json#L3`](https://github.com/BladeFong/SimpleTrayHost/blob/main/resources/common/config.json#L3), [`host/config/config_test.go#L14-L30`](https://github.com/BladeFong/SimpleTrayHost/blob/main/host/config/config_test.go#L14-L30)
- **问题分析**：
  1. 在 `resources/common/config.json` 中配置的图标路径为 `"icon": "icons/icon.png"`；而在 `README.md` 的工程结构树与配置示例中，路径为 `"icon": "resources/common/icon.png"`；
  2. 仓库当前 `resources/common/` 目录下实际未包含 `icon.png` 或 `icons/` 目录。
  任何初次接触该项目的开发者按官方 README 运行示例 `cd host && go run . --config ../resources/common/config.json` 时，宿主控制台必然会抛出 `warning: failed to read tray icon "icons/icon.png": no such file or directory`，影响开源项目开箱即用的第一体验。
- **改进建议**：
  在 `resources/common/` 目录下补充一个标准的通用 32x32 默认托盘图标文件 `icon.png`，并将 `resources/common/config.json` 中的路径统一调整为 `"icon": "icon.png"`（配合 Issue #1 的相对配置目录解析即可实现跨平台开箱即用）。
- **审核结果**：✅ 已修复
- **审核意见**：
  在 `resources/common/` 目录下放置了标准的 32x32 默认通用图标 `icon.png`，并将 `resources/common/config.json` 的图标路径统一修改为 `"icon": "icon.png"`；配合 Issue #1 相对配置文件目录的探测解析，开发者直接启动示例配置即能开箱即用呈现完整托盘图标，彻底消除了初次运行的缺失警告。

---

## 未处理项汇总

> **注**：本次审查提出的所有 6 项问题（Major 2 项、Minor 4 项）均已 100% 修复完毕并通过全量测试闭环，当前无未处理项。
