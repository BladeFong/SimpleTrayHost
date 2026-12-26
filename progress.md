# 项目总体进度日志 (Progress Log)

### 2026-12-26 — notify.expireAfter 与 Windows Toast ExpirationTime（协议 v3）

- IPC 协议升至 v3：`notify` 新增可选 `expireAfter`（毫秒，非负且不超过 `MaxInt32`），与展示时长 `timeout` 分离；省略或 `0` 不设置 WinRT `ExpirationTime`，大于 `0` 时按宿主派发时间计算绝对过期时间，并通过 `IToastNotification.put_ExpirationTime` 设置（`Windows.Foundation.PropertyValue.CreateDateTime` 创建后 QueryInterface 取得 `IReference<DateTime>`）。
- 仅 `--aumid` 启用的 WinRT Toast 路径映射该字段；设置失败沿用现有策略回退经典通知，经典路径与其他平台忽略该字段。同步 Kotlin 绑定 `expireAfterMillis`、协议/README/生成提示词与测试。
- 验证：Linux `go test ./...` 与 `go test -race ./ipc ./notify`、Windows notify 测试（含真实 WinRT `ExpirationTime` 往返）、Kotlin `./gradlew --no-daemon test` 全部通过。

### 2026-12-26 — Windows 可选 WinRT Toast 通知路径（--aumid）

- 新增 `--aumid <AppUserModelID>` 启动参数：Windows 下传入非空 AUMID 时使用 WinRT `ToastNotificationManager.CreateToastNotifier(aumid)`；未传 AUMID 或 WinRT 调用失败时回退经典 `Shell_NotifyIconW` 路径。
- 复用公共 `Dispatcher` 的异步队列、图标路径校验、`ack` 与错误上报；`msg.ID` 映射为 Toast Tag、固定 Group；`title/body/icon/urgency/timeout` 做基础映射（本地图标路径转 `file:///` URI，critical 使用 urgent scenario，low 静音，长超时使用 long duration）。
- 新增纯 Go WinRT/COM FFI（`github.com/go-ole/go-ole`，零 CGO）；AUMID/快捷方式注册与点击激活由集成方负责，宿主不实现 `AppNotificationManager`。IPC 协议未变更；补充 Windows Toast XML、回退与 AUMID 选择测试。
- Toast Tag 按平台实测限制在安全的 63 个 UTF-16 码元内（恰好 64 码元时 put 成功、get 返回 `E_INVALIDARG`），超长时截断并追加稳定哈希；AUMID 必须已注册，未注册或错误 AUMID 可能被 WinRT 接受但不显示通知且无法可靠回退，已写入 README 与模块文档。Windows notify（含 race）、Linux notify 与 `--aumid` 集成测试全部通过。

### 2026-12-24 — 修正 Windows 通知左上角图标缺失与通知风暴 HICON 复用

- 根因：`host/dpi_windows.go` 对未注册的 AUMID `"SimpleTrayHost"` 调用 `SetCurrentProcessExplicitAppUserModelID`，Windows 11 因而按未注册应用身份解析通知左上角槽位并显示为空；移除该调用后 `hBalloonIcon` 正常显示小图标/大图标。
- HICON 创建改为 GDI+ 文件加载（`GdipCreateBitmapFromFile` → 256×256 → `GdipCreateHICONFromBitmap`），替代 `CreateIconFromResourceEx` 裸 PNG 解析；新增按图标路径的 `balloonIconCache`（`os.Stat` size/mtime 校验），同路径通知复用同一 HICON，文件变化重建并保留旧句柄到 `Close()`，取消按通知销毁和原 tracker 定时释放机制，解决通知风暴图标丢失与重复 GDI+ 启动/缩放开销。
- 重写 `host/notify/notify_windows_test.go` 覆盖 GDI+ 创建、缓存复用/刷新、无窗口 Close 清理与并发访问；Windows 环境测试全部通过；使用集成端测试脚本连续发送 8 条通知风暴，全部 `ack` 且通知小/大图标正常。IPC 协议未变更。

### 2026-12-24 — Windows 通知图标高 DPI/生命周期修复与 macOS 通知图标支持

- Windows（`host/notify/notify_windows.go`）：`createHICONFromPNG` 由 32×32 改为 256×256，修复 PerMonitorV2 + 200% 缩放下 `Shell_NotifyIconW(NIM_MODIFY)` 失败（1462）与 toast 图标模糊；新增 `balloonIconTracker` 按 `(hwnd, uid)` 管理 HICON，`timeout > 0` 延迟到 `max(timeout+1s, 30s)` 释放，`timeout == 0` 保留至目标替换或 `Close()`，替换/失败/`Close()` 路径及时释放；保留动态 `uID` 探测与 `NIIF_USER | NIIF_LARGE_ICON`。
- macOS（`host/notify/notify_darwin.go`、`host/notify/notify_darwin_objc.go`）：以 `UNUserNotificationCenter` + `UNNotificationAttachment` 替代 `osascript`，`msg.Icon` 本地文件作为附件；纯 Go ObjC/Blocks FFI（`goffi` 提升为直接依赖，零 CGO）；未打包 `.app` 返回错误，授权/投递 5 秒超时并清理回调上下文；图标附件失败输出 warning 后降级投递无图标通知；Bundle/签名/授权由使用方负责。
- 测试更新：`host/notify/notify_windows_test.go`、`host/notify/notify_darwin_test.go` 补充 256×256、延迟释放/常驻/替换/`Close()`/并发、ObjC/Blocks FFI、未打包错误与图标降级等用例；Linux `notify` 测试与 Windows/macOS 交叉编译、vet 通过，真机运行需对应平台验证。IPC 协议未变更。

### 2026-12-18 — 修正 Windows 自定义图标通知回退为蓝色感叹号

- 根因：`gogpu/systray` Windows 托盘的 `TrayID`（1）与 Win32 `uID`（2）各自自增，`findSystrayWindow()` 硬编码 `uid=1` 导致 `Shell_NotifyIconW(NIM_MODIFY)` 失败，回退到无图标 `NIIF_INFO` 的 `trayIcon.ShowNotification`，通知显示蓝色感叹号。
- 修复：`host/notify/notify_windows.go` 新增 `Shell_NotifyIconGetRect` 绑定与 `NOTIFYICONIDENTIFIER` 结构，按本进程 `GoGPUSystrayMsg` 窗口动态探测实际注册 `uID`（1..1024 上限保护）；自定义图标分支统一使用标准 `NIIF_USER | NIIF_LARGE_ICON` 标志，无图标时保持 `NIIF_INFO`/`NIIF_ERROR` 的 urgency 语义；同步更新 Windows 通知测试。
- Linux D-Bus 直传 `msg.Icon` 路径、macOS 只发送标题正文，均不受该 Win32 托盘窗口 uid 逻辑影响；IPC 协议未变更。

### 2026-12-17 — 托盘图标左键单击响应配置（leftClick）

- 配置模型新增顶层可选 `leftClick`：省略或 `"first"` 默认响应顶层第一个可响应项（跳过分割线、禁用项、纯展示项与子菜单容器）；`"none"` 禁用响应；其余值按菜单项 `id` 指定目标（普通动作项/复选项，支持嵌套）。未知 id 在启动配置校验时报致命 `CONFIG_ERROR`；`"first"`/`"none"` 为保留值。
- `MenuEngine` 抽取可复用的菜单项激活闭包并新增 `TriggerLeftClick()`：默认与 `"first"` 在 `Build()` 解析首项，显式 id 从 `actions` 索引查找；响应与菜单点击同语义（URL 本地调起浏览器、动作上报 `click`、复选本地翻转并携带最新 `checked`），禁用目标 no-op。
- `main.go` 注册 `trayIcon.OnClick` 经 `trayState.TriggerLeftClick()` 路由当前生效引擎，`setLocale` 替换引擎后左键仍命中新菜单；`demo.go` 同步接线。Windows/Linux 生效；macOS 挂载菜单后由系统直接展开菜单（库层无独立左键回调），保持原生默认并忽略该配置。
- 同步 `config.schema.json`、示例配置、中英文 README 与 CHANGELOG；配置/托盘/主程序新增单测覆盖默认首项选择、URL/复选/动作、显式 id/嵌套、`none`、禁用目标、运行期禁用切换、重建与引擎交换；IPC 协议消息集未变。

### 2026-10-26 — 移除启动期系统语言自动探测，locale 改为纯显式驱动

- 经诊断（中文系统托盘意外显英文）确认：跨平台系统语言探测源参差（Linux/WSL 依赖 `LANG` 环境变量、易在干净/服务/异账户启动上下文落空；macOS `AppleLocale` 实为区域格式非界面语言），且探测落空时静默回退 `i18n.default`、无任何可观测信号。
- 处置：整块删除 `host/i18n/detect_*.go`（linux/windows/darwin/env/other + detect_env_test.go）与导出的 `DetectSystemLocale`（−114 行）。`DecideLocale` 收敛为两级优先级 `--locale` > `config i18n.locale`，均无效则返回空串（仅走 `i18n.default` 回退与原文兜底）。语言完全由业务端显式下发（启动 `--locale`/`i18n.locale`，运行期 IPC `setLocale`）。
- 同步：`main.go`/`resolver.go`/`i18n.go`/`config.go` 注释去除“系统探测”表述；README、`config.schema.json`、CHANGELOG 更新为新契约，并声明“启用 i18n 但未传 locale”的行为变更。**IPC 协议消息集不变，`ready.protocol` 维持 2**，各语言绑定无需同步。`TestDecideLocale_Priority` 全部用例同步改写。
- 注：本文件下方 2026-10-25 两条条目中对“跟随系统语言 / 系统语言自动探测 / 三级优先级”的描述，**已被本条目所述变更整体移除**，保留原文仅作历史快照。
- 全项目正式审查：见 `docs/code-review-20261026.md`（首次覆盖 `host/i18n/` 模块；决策 Comment，2 项 Minor 已全部闭环：`config.go` 字段注释残留、本日志缺记录）。

### 2026-10-25 — setLocale 运行期语言热切换落地（协议 v2）（plan-then-delegate T3：F→R→V 全流程）

- IPC 协议升级 v2（`host/ipc/protocol.go`）：`ready.protocol` 1→2；新增 `setLocale` 消息（`type/id/locale` 必填）与成功 `ack(ref=setLocale)` 回执；`docs/ipc-protocol.md` 消息节/错误表/时序图、`docs/generation-prompt.md` 协议规范、`CHANGELOG.md`（注明 bindings 尚不存在、未来绑定须按 v2 实现）按 AGENTS.md 变更清单五项同步。
- 内存重解析引擎（`host/i18n/resolver.go` 新增）：`Resolver` 启动期一次性加载 i18n 资源并保留原始 config 树，`Switch(locale)` 显式 locale 内存重解析（零磁盘 IO，三态错误 `ErrNoI18nBlock`/`ErrInvalidLocaleTag`/`ErrLocaleUnavailable`）；`ResolveConfig` 收敛为薄封装，T2 钉死契约（含无 i18n 块同指针透传）逐字保持。
- 热切换装配与并发安全（`host/main.go`）：`trayState`（互斥保护的 engine/locale）原子换引擎——setLocale 五步语义：非法标签→非致命 `INVALID_JSON` / 同 locale 重复与未启用 i18n→no-op+ack / 资源不可用→非致命 `RESOURCE_NOT_FOUND` 保持原菜单 / 成功→重解析→新引擎 Build→`SetTooltip`+`SetMenu` 原生替换→swap→ack；点击回调提取为共享闭包，`update` 经 state 路由当前引擎（菜单 ID 语言无关，切换后按 ID 继续命中）；`demo.go` 连带对齐（真实 protocol 打印 + setLocale handler 协议对齐）。
- 平台限制精确文档化（审查闭环产出）：原生 `SetMenu`/`SetTooltip` 在 gogpu/systray v0.3.0 上非 Windows/darwin 主线程安全（windows：右键菜单模态展开期 DestroyMenu 竞态窗口；darwin：`SendPtr` 直接 `objc_msgSend` 违反 AppKit 主线程约束；linux 经 dbusmenu `LayoutUpdated` 完全安全）；Go 层引擎交换原子性成立不受影响；宿主无法自建主线程泵，完整修复待上游库增强——main.go 注释、协议文档「语言热切换原子性」、CHANGELOG「已知限制」三处同口径降级表述。
- 切换后状态契约（写入协议文档）：重建以「原始 config + i18n 资源」为唯一事实源，此前 `update` 设置的动态属性（文本/勾选/禁用）不跨切换保留，父进程 ack 后按需重推。
- 测试加固（`host/ipc/reader_test.go`、`host/i18n/resolver_test.go`、`host/i18n_integration_test.go` 等）：reader 层 setLocale 五组路径单测；Resolver 三态错误与往返切换不叠加解析单测；真实二进制集成固化五步语义（含失败后原菜单 update 仍命中、成功后新菜单 update 命中）；测试 harness stderr 互斥修复（`syncBuffer`）消除 -race 数据竞态；协议断言改用 `ProtocolVersion` 常量。
- 质量保证与审查闭环：R3 首轮不通过（否决项为原生层库线程安全缺口），返工采纳「文档化平台限制」处置后复审通过；V3 结论通过（214 pass / 0 fail / 1 skip 平台门控），`-race` 下 ipc/i18n/根包集成零竞态，业务代码零改动。

### 2026-10-25 — i18n 启动期语言解析落地：跟随系统语言 + --locale 覆盖（plan-then-delegate T2：F→R→V 全流程）

- i18n 核心包（`host/i18n/` 新增）：`NormalizeTag`（POSIX codeset/modifier 剥离、`zh_CN.UTF-8`→`zh-CN`、C/POSIX 视为失败、script/region 规范大写而变体/扩展/私有小写）、`Catalog`/`LoadCatalog`（启动期一次性加载约定目录 `resources/common/i18n/<BCP47>.json`，单文件损坏跳过报 `PartialLoadError`）、`Translator` 完整回退链（选中精确→选中主标签（确定性：前缀重合降序+字典序）→默认精确→默认主标签→原文兜底）。
- 跨平台系统语言探测（纯 Go 零 CGO）：Linux `LC_ALL`>`LC_MESSAGES`>`LANG`；Windows `GetUserPreferredUILanguages(MUI_LANGUAGE_NAME)`（x/sys v0.47.0 未导出 `GetUserDefaultLocaleName`，替代 API 语义更强）；macOS exec `defaults read -g AppleLocale` 失败回退环境变量；未适配平台兜底存根。
- 语言决策与文案定稿（`host/i18n/resolve.go`）：`DecideLocale` 优先级 `--locale` > config `i18n.locale` > 自动探测（惰性触发）；`ResolveConfig` 在 `MenuEngine.Build()` 前产出定稿深拷贝（Text/Checked 指针逐项重分配、子菜单递归无漏层），未配 i18n 块时原指针透传零行为差异，目录缺失/全损坏软降级原文+stderr 告警。
- 配置与接线（`host/config/config.go`、`host/main.go`）：`I18n{dir,locale,default}` 配置块（omitempty 向后兼容）；`--locale` 启动参数。
- 示例资源与文档：`resources/common/i18n/` 四语言文件（zh-CN/zh-TW/en-US/ja-JP，8 key 与示例 config 对齐）；示例 config 演示 i18n 块；schema 扩展（additionalProperties: false 下新增 property）；README 新增「多语言（i18n）启动期文案解析」章节；CHANGELOG 追加（协议消息集未动）。
- 测试加固（`host/i18n/*_test.go` 新增 14 个顶层测试函数、67 pass 点）：NormalizeTag 27 例矩阵、回退链 10 场景（含 50 次重复调用防 map 随机性）、LoadCatalog 6 场景、cloneConfig 指针级深拷贝隔离、DecideLocale 优先级 8 场景、软降级三态、F 返工点（私有段小写/全损坏告警文案/errors.As）全覆盖；集成侧 `--locale` 命中、缺失目录软降级、全损坏告警三用例。
- 质量保证与审查闭环：R2 通过（零否决项；逐项核实零 CGO、向后兼容、深拷贝、回退链确定性、接线位置、四语言 key 对齐）；R2 三条机械建议项由 F 当场修复并经 V2 测试覆盖核验；V2 结论通过（159 pass / 0 fail / 1 skip 平台门控）。

### 2026-10-25 — 托盘图标明暗主题适配与资源错误上报闭环（plan-then-delegate T1：F→R→V 全流程）

- 配置 schema 扩展（`host/config/config.go`, `resources/common/config.schema.json`）：新增可选字段 `iconDark`（Windows 暗色主题托盘图标变体，`SetDarkModeIcon` 随 `WM_SETTINGCHANGE` 自动切换）与 `template`（单色模板图声明，macOS 上经 `SetTemplateIcon` 由系统按菜单栏明暗自动渲染，一张图适配双主题）；`icon` 描述修正为 PNG-only（`CreateIconFromResourceEx` 仅接受裸 PNG，原 ICO 表述失实）并建议 ≥64×64 高清源图适配高分屏。
- 宿主图标加载重构（`host/main.go`）：抽出 `resolveIconPath`（相对路径基于 config 目录寻址）与 `loadIconBytes`（读取 + 空文件检查 + stderr 警告，错误 `%w` 包装）帮助函数；平台声明式分发——`iconDark` 仅 Windows 读取校验，`template` 仅 darwin 改走模板图路径，其余平台行为不变。
- 资源错误上报时序契约：图标文件缺失/为空时，在 `ready` 之后上报非致命 `RESOURCE_NOT_FOUND`（`ready` 恒为 stdout 首条消息），同步更新 `docs/ipc-protocol.md` 错误表适用范围与时序说明。
- 示例资源与文档：新增 `resources/common/icon-dark.png`（原蓝色 glyph 白色变体）；示例配置演示 `iconDark`；README 新增「图标格式与明暗主题适配」章节（双文件覆盖三平台推荐做法）；新建 `CHANGELOG.md`（注明协议消息集未变、版本维持 1、绑定无需同步）。
- 测试加固（`host/integration_test.go`, `host/config/config_test.go`）：`createTempConfigFile` 随配置自动生成真实 PNG，修复 FullFlow/IPCErrors 等 4 用例 fixture 引用 `icons/icon.png` 而文件不存在的隐性依赖；`missing_icon_file`/`empty_icon_file` 新增 ready 后错误消息断言并扩展「错误后 notify/update ack 正常」回归；新增 `icon_dark_ignored_on_non_windows`（非 Windows 忽略 iconDark，镜像用例 `icon_dark_reported_on_windows` 由 CI 生效）与 `template_true_no_error_messages` 跨平台语义固化用例。
- 质量保证与审查闭环：审查代理 R1 通过（零否决项；逐行核对 ready 时序、库 v0.3.0 平台行为、fixture 无耦合、`CGO_ENABLED=0` 三平台构建）；测试代理 V1 通过（新增/受影响用例 9 pass / 1 skip / 0 fail）；R1 两条机械建议项（错误包装 `%w`、CHANGELOG 风格声明）当场修复落痕，三条测试建议全部由 V1 落地，台账无悬空项。

### 2026-10-19 — 基于审查加固相对路径图标寻址、属性更新类型隔离与协议参数边界

- 相对路径图标基于配置文件目录寻址（`host/main.go`）：当 `cfg.Icon` 为相对路径时，优先探测相对于配置文件所在目录（`filepath.Join(filepath.Dir(configPath), cfg.Icon)`）；若存在则使用该路径，若不存在回退为相对当前工作目录解析，严格对齐 `config.schema.json` 契约。
- 菜单项属性定向更新类型隔离与 URL 告警（`host/tray/`）：导出哨兵错误 `ErrItemNotCheckable`，在 `MenuEngine.UpdateItem` 中当 `checked != nil` 时前置核验项的可勾选性并拦截非法注入；URL 点击触发 `LaunchBrowser` 失败时向 `os.Stderr` 规范输出警告日志。
- 配置语义静态校验增强与通用图标（`host/config/`, `resources/common/`）：增加菜单项文本空白过滤、ID 无首尾空白校验与 URL Scheme/Host 合法性前置校验；生成标准 32x32 RGBA PNG 示例图标并对齐配置模板。
- 通知超时负数防御校验（`host/ipc/`）：在 `TypeNotify` 消息解析中增加负数超时拦截，遇到非法负数即刻向父进程发送非致命 `INVALID_JSON` 错误并拦截派发，消除跨平台底层无符号整数转换溢出。
- 质量保证与审查闭环：全模块单元测试与集成测试全绿（包含 20 个集成测试分支与 87 个跨模块测试），全平台交叉编译验证无误，审查确认通过。

### 2026-10-19 — 基于审查加固全模块并发安全、协议时序与平台兼容性并达成双 Approve

- 托盘事件循环与清理时序闭环（`host/main.go`, `host/demo.go`）：纠正 `ExitGuard` 依赖逆序清理（`dispatcher.Close()` $\rightarrow$ `trayIcon.Remove()` $\rightarrow$ `writer.Close()`），确保挂起通知排空；`trayIcon.Run()` 异常时向父进程回发 `TRAY_INIT_FAILED` 致命错误帧。
- 协议边界校验与写通道防死锁（`host/ipc/`）：在 `TypeNotify` 中增加 `title`/`body` 必填参数校验及空白过滤拦截；`Writer.Close()` 增加 1 秒超时控制与 `ErrWriterDrainTimeout`，消除父进程死锁导致的宿主关机挂起。
- 退出异常隔离与 Linux 防孤儿（`host/lifecycle/`）：`ExitGuard` 遍历清理项为每个回调增加闭包 `defer recover()` 异常隔离；Linux 下设置 `PR_SET_PDEATHSIG` 后立即核验 `os.Getppid() == 1` 并自杀防孤儿。
- Windows 浏览器调起原生重构（`host/tray/`）：彻底废除 `cmd /c start ""` 命令行拼接，改为纯 Win32 `ShellExecuteW` 原生系统调用，彻底杜绝命令行 `&` 截断与 CMD 黑框。
- Windows 托盘隔离与 Linux D-Bus 加固（`host/notify/`）：Win32 托盘窗口查找增加当前进程 PID 严格校验；为 `WindowsNotifier` 实现 `Close()` 销毁隐藏窗口并注销图标；Linux D-Bus 连接初始化采用并发安全的双重检查锁定（DCL）；底层通知失败向 `os.Stderr` 规范打印警告。
- 质量保证与双 Approve：全模块单元测试与集成测试全绿，通过零竞态（`-race`）与全平台交叉编译验证，两份审查报告正式评定为 `Approve`。

### 2026-10-18 — 编写 GitHub 仓库官方 README.md 与集成指南

- 完善开源仓库主页文档：在根目录创建 `README.md`，面向开发者详尽阐述“单入口伴生进程架构”、资源存放约定（`resources/`）、自动化集成配置（Git Submodule / 构建脚本自动拉取）、单行交叉编译打包流水线、业务主程序运行时生命周期管理与 IPC 协议速查。

### 2026-10-18 — Windows 高分屏 High-DPI 渲染适配与字体清晰化闭环

- 高分屏菜单清晰度优化：在 `host/dpi_windows.go` 中通过 `user32.dll` 声明 `SetProcessDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2)`（并向下兼容 `SetProcessDpiAwareness` 与 `SetProcessDPIAware`）。
- 解决高分辨率显示器（125%/150%/200% 缩放）下上下文菜单因系统位图拉伸造成的字体模糊，实现 1:1 物理像素矢量渲染与 ClearType 亚像素抗锯齿。

### 2026-10-18 — Windows 托盘通知挂接复用、Critical 警报区分与通知中心归档结论明确

- 活跃托盘窗口复用：在 `host/notify/notify_windows.go` 中通过 `FindWindowExW` 动态定位 `GoGPUSystrayMsg` 托盘窗口，直接向既有托盘句柄发送 `NIM_MODIFY` 发射通知，杜绝重复创建窗口导致的幽灵占位与托盘图标被隐藏问题。
- 紧急通知分级支持：`critical` 级别通知准确配置 `NIIF_ERROR`（0x03），触发系统红色错误警示角标与警告音；`normal` 级别配置 `NIIF_INFO`（0x01）。
- 确认 Windows 通知中心归档约束：实测与技术求证确认 `Shell_NotifyIconW` 气泡通知为 Transient 瞬时类型，不留存 `Win + N` 操作中心；确立宿主免注册表污染的便携式设计边界。
- 编译期测试预览隔离闭环：引入 `host/demo.go`（`//go:build demo`）与 `host/demo_stub.go`（`//go:build !demo`），通过 `go build -tags demo` 产出内置测试数据的可交互预览程序 `bin/simple-tray-preview.exe` 与双击脚本 `bin/run-preview.bat`，保证正式包 `bin/simple-tray-host.exe` 零测试代码污染。

### 2026-10-18 — 完成 Task 7 主程序集成装配与端到端集成测试全绿闭环

- 主程序集成装配（`host/main.go`）：
  - 首行 `runtime.LockOSThread()` 严格锁定主 OS 线程。
  - 参数校验与防御：解析 `--config` 命令行参数，严格校验非空与纯空格，遇到异常向 stdout 输出规范化单行 JSON Lines `CONFIG_ERROR` 致命错误并以 Exit Code 1 退出。
  - 启动链路装配：绑定 Linux `PR_SET_PDEATHSIG` 父进程消亡信号，加载并校验配置，实例化 `ipc.Writer`、`notify.Dispatcher` 与 `tray.MenuEngine`。
  - 图标与菜单构建：根据配置递归构建原生菜单树，加载托盘图标（文件不存在时向 stderr 输出 warning 并平滑降级），登记 `ExitGuard` 析构链（托盘注销 → 派发器排空 → IPC 写入器刷盘）与跨平台信号监听。
  - 握手与消息监听：向 stdout 发射 `ready` 握手消息（包含当前 `pid` 与 `protocol: 1`），启动 stdin `ipc.Reader` 异步监听协程，处理 `update`、`notify`、`shutdown`、`error` 与 `EOF`，最终进入 `trayIcon.Run()` 原生事件循环。
- 端到端集成测试闭环（`host/integration_test.go`）：
  - 覆盖命令行参数异常（缺失、纯空格、不存在文件、非法 JSON、语义校验失败）退出码 1 与 `CONFIG_ERROR` 输出。
  - 覆盖真实子进程启动、`ready` 握手、`update` 定向微调与 `ack` 回执、`notify` 派发与 `ack` 回执、`shutdown` 干净退出（Code 0）。
  - 覆盖 stdin EOF 管道破裂时防孤儿自动退出（Code 0）与 POSIX 信号优雅退出。
  - 覆盖运行时非致命 IPC 错误（`INVALID_JSON`、`ITEM_NOT_FOUND`、`RESOURCE_NOT_FOUND`、`UNKNOWN_TYPE`）以及图标读取失败/空文件时的平滑降级。
- 全量质量验收：`go test -race ./...` 全部通过（零竞态），`GOOS=windows` 与 `GOOS=darwin` 交叉编译全绿，纯 Go 零 CGO 约束完备。

### 2026-10-17 — 完成 Task 6 进程生命周期守护与防孤儿防线落地与全量测试闭环

- 实现 `ExitGuard` 幂等注销守卫：在 `host/lifecycle/lifecycle.go` 中基于 `sync.Once` 与 `atomic.Bool` 确保清理回调按 FIFO 顺序执行且仅执行一次，支持自定义 `exitFn` 便于单测与状态实时感知。
- 实现 Linux 父进程死亡信号绑定：在 `host/lifecycle/lifecycle_linux.go` 中通过 `unix.Prctl` 将父进程死亡信号绑定为 `SIGTERM`，非 Linux 平台提供空实现存根（`lifecycle_other.go`）。
- 跨平台信号隔离与优雅退出：
  - POSIX（`signals_posix.go`）：监听 `SIGINT`、`SIGTERM`、`SIGHUP` 并在触发时调用 `onExit(0)`，提供注销 `stop` 函数。
  - Windows（`signals_windows.go`）：仅监听 `SIGINT` 与 `SIGTERM`，严格隔离 Windows 未定义的 `SIGHUP` 常量。
- 全量测试闭环：在 `host/lifecycle/*_test.go` 中编写 10 个测试用例，覆盖率达 94.1%，`-race` 检测零竞争，Windows 与 Darwin 交叉编译全部通过。

### 2026-10-17 — 完成 Task 5 跨平台系统通知分发引擎落地与全量测试闭环

- 实现 `Dispatcher` 异步通知队列：在 `host/notify/notify.go` 中提供容量 256 channel 缓冲与后台 worker 协程，支持超时兜底（默认 5000ms、0 为常驻）、只读图标检查（文件不存在或为目录触发非致命 `RESOURCE_NOT_FOUND` 降级剥离）、快速回发 `ack` 以及 `Close` 优雅排空。
- 维护容量上限 512 的 `BoundedIDMap`：支持 FIFO 淘汰与清槽引用，保证长周期通知不发生内存泄漏。
- 落地跨平台原生通知驱动：
  - Linux（`notify_linux.go`）：直调 Session D-Bus `org.freedesktop.Notifications.Notify`，支持 `replacesID` 原位刷新、urgency 级别映射与断网自动重连自愈。
  - Windows（`notify_windows.go`）：纯 Go 封装 Win32 `Shell_NotifyIconW(NIF_INFO)`，支持 PNG 图标解码转 HICON 与安全降级。
  - macOS（`notify_darwin.go`）：基于 5s 超时上下文安全调起 `osascript` 桌面通知，绕过裸二进制签名限制。
  - 兜底（`notify_other.go`）：提供空实现存根。
- 全量测试闭环：在 `host/notify/*_test.go` 中编写 19 个测试套件，语句覆盖率达到 94.8%，跨模块联动（IPC）验证全绿，`-race` 检测零竞争，全平台交叉编译通过。

### 2026-10-17 — 完成 Task 4 配置驱动原生系统托盘与菜单构建引擎落地与全量测试闭环

- 实现 `MenuEngine`：在 `host/tray/menu.go` 中递归构建菜单树，支持分割线、URL 外部跳转自闭环、多级嵌套子菜单容器、复选框动作项与普通业务动作项。
- 落地原生句柄索引与定向更新：基于 `sync.RWMutex` 线程安全字典缓存带 ID 的 `*systray.MenuItem` 句柄；实现 `UpdateItem` 支持 $O(1)$ 微调标题、勾选状态与置灰状态。
- 复选框自闭环与无锁回调：复选框项点击时本地即时翻转 UI 标记并上报带 `checked` 的事件；外部回调均在锁外触发，彻底杜绝重入死锁。
- 全量测试闭环：在 `host/tray/menu_test.go` 中编写 28 个测试套件，全面覆盖递归构建、URL 拦截、复选框本地翻转、动态属性更新、重入防死锁及 80 协程并发竞态检测（`-race` 零竞态全部通过）。

### 2026-10-17 — 完成 Task 3 跨平台浏览器调起助手落地与全量测试闭环

- 实现跨平台默认浏览器调起：在 `host/tray/browser.go` 中提供 URL 校验（仅支持 `http` / `https` 协议并阻断注入）、非阻塞启动（`Start()`）与协程异步回收进程（`cmd.Wait()`），提供 `sync.RWMutex` 保护的可替换 `commandRunner` 测试桩。
- 平台命令隔离：`browser_windows.go`（`cmd /c start ""` 前置空标题防窗口名劫持）与 `browser_other.go`（Linux `xdg-open`、macOS `open`）。
- 全量测试闭环：语句覆盖率达 97.4%，全平台交叉编译验证无误，并发安全与竞态检测（`-race`）全部通过。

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
