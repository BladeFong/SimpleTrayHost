# Changelog

本项目遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 格式（条目标题采用 Conventional Commits 风格变体），版本号遵循语义化版本。

## [Unreleased]

## [0.2.0] - 2026-12-30

### feat(host): 适配 systray v0.4.3，支持静态菜单项图标与动态通知来源名

- 依赖升级至 `github.com/gogpu/systray v0.4.3`（暂 `replace` 至 `github.com/BladeFong/systray v0.4.4-fork.1`，携带上游 PR #89 的 Windows `HMENU` 菜单项图标与 macOS 子菜单容器图标支持；待上游合入发版后切回官方 tag），`host/go.mod` 升级至 `go 1.27.0`。
- 适配 `systray.New(&systray.Options{ID: ...})` 与 Windows `FNV-32a(externalID) | 0x80000000` 确定性 `NOTIFYICONDATA.uID` 探测（保留旧版 `1..1024` 回退）。
- 通知来源名去硬编码：Linux D-Bus `app_name` 与 Windows WinRT Toast `group` 默认取定稿后的 `cfg.Tooltip`（空串回退 `simple-tray-host`），`setLocale` 切换语言后同步刷新；同时透传给 `trayIcon.SetAppName(...)`。
- `MenuItem` 与 `config.schema.json` 新增启动期静态 `icon` 字段（仅 PNG，相对配置文件目录或绝对路径；分割线禁止配置；缺失/不可读按既有策略软降级并上报非致命 `RESOURCE_NOT_FOUND`）；不改动 IPC 协议，不放开 `submenu` 容器 `id`。

### feat(host): notify 新增 expireAfter 控制 Windows Toast 操作中心停留时长

- IPC 协议升级到 v3：`notify` 新增可选字段 `expireAfter`（毫秒），与展示时长 `timeout` 独立；省略或 `0` 不设置 `ExpirationTime`，大于 `0` 时在 WinRT Toast 派发时计算 `now + expireAfter` 并设置 `ToastNotification.ExpirationTime`；负数或超过 `MaxInt32` 返回非致命 `INVALID_JSON`。
- 仅 `--aumid` 启用的 Windows WinRT Toast 路径生效；设置失败沿用现有策略回退经典通知，经典路径与其他平台忽略该字段。
- 同步 Kotlin 绑定 `expireAfterMillis`、协议/README/生成提示词、模块文档与测试。

## [0.1.4] - 2026-12-26

### chore(release): Windows 产物改用 .bin 后缀

- Windows 构建产物由 `simple-tray-host-windows-amd64.exe` 改为 `simple-tray-host-windows-amd64.bin`，避免在集成方绿色运行包中被用户直接双击运行；它仍是 PE 可执行文件，集成方需通过完整路径以子进程方式启动。

### feat(host): Windows 可选 WinRT Toast 通知路径（--aumid）

- 新增启动参数 `--aumid <AppUserModelID>`：传入非空 AUMID 时，Windows 通知改用 WinRT `ToastNotificationManager.CreateToastNotifier(aumid)`，复用公共异步队列、图标校验、`ack` 与错误上报；未传 AUMID 或 WinRT 调用失败时回退经典 `Shell_NotifyIconW` 路径。
- Toast 使用 `msg.ID` 作为 Tag、固定 Group 进行通知标识；Tag 限制在安全的 63 个 UTF-16 码元内，超长时截断并追加稳定哈希。`title/body/icon/urgency/timeout` 做基础映射（本地图标路径转为 `file:///` URI，critical 使用 urgent scenario，low 静音，长超时使用 long duration）。
- 新增纯 Go WinRT/COM FFI（`github.com/go-ole/go-ole`，零 CGO）；AUMID/快捷方式注册与点击激活由集成方负责，宿主不实现 `AppNotificationManager`。AUMID 必须已注册：未注册/错误 AUMID 可能被 WinRT 接受但不显示通知，宿主无法可靠识别并回退。IPC 协议未变更。

### fix(host): 修正 Windows 通知左上角图标缺失与通知风暴 HICON 复用

- 移除 `host/dpi_windows.go` 的 `SetCurrentProcessExplicitAppUserModelID("SimpleTrayHost")` 调用：未注册 AUMID 时该声明会使 Windows 11 通知左上角应用身份图标槽位留空；移除后 `hBalloonIcon` 正常显示通知图标。
- Windows 通知 HICON 改为 GDI+ 文件加载：`GdipCreateBitmapFromFile` → 256×256 缩放 → `GdipCreateHICONFromBitmap`，替代 `CreateIconFromResourceEx` 裸 PNG 解析与 Go 解码像素路径。
- HICON 管理改为按图标文件路径缓存 `balloonIconCache`：按 `os.Stat` size/mtime 复用同一 HICON，文件变化时才重建并保留旧句柄到 `Close()`，`Close()` 统一 `DestroyIcon`；不再按通知销毁 HICON，解决通知风暴期间图标丢失并避免每条通知重复 GDI+ 启动/缩放开销（取代 0.1.3 中按通知延迟释放的 tracker 机制）。
- 重写 Windows 通知测试并在 Windows 环境运行通过；连续 8 条通知风暴实测全部 `ack`、小图标与大图标正常显示。IPC 协议未变更，`ready.protocol` 维持 2。
- Release 工作流在目标版本 Release 已存在时改用 `gh release upload --clobber` 覆盖同版本资产，支持不升版本重跑构建。

## [0.1.3] - 2026-12-24

### fix(host): Windows 高分屏通知图标 HICON 尺寸与生命周期

- `createHICONFromPNG` 的 `cxDesired`/`cyDesired` 由 32×32 改为 256×256：在 PerMonitorV2 DPI 感知 + 200% 缩放下，32×32 HICON 会使 `Shell_NotifyIconW(NIM_MODIFY)` 返回失败（GetLastError=1462）并回退到无图标通知，256×256 可正常展示且清晰。
- 新增 `balloonIconTracker` 按 `(hwnd, uid)` 管理通知 HICON：`timeout > 0` 在 `max(timeout+1s, 30s)` 后销毁；`timeout == 0` 视为常驻，保留至同一目标被新通知替换或 `Close()`；同一目标收到新通知时立即释放被取代旧句柄，发送失败路径立即释放，保证 toast 展示期间句柄存活并避免句柄泄漏。
- 保持既有动态 `uID` 探测与 `NIIF_USER | NIIF_LARGE_ICON` 逻辑；补充 Windows 通知测试。

### feat(host): macOS 通知支持自定义图标附件

- `host/notify/notify_darwin.go` 改用 `UNUserNotificationCenter` + `UNNotificationAttachment`：将 `msg.Icon` 本地文件作为通知附件展示；`msg.ID` 非空时作为 request identifier，空时生成唯一 identifier；未打包 `.app`（无 `CFBundleIdentifier`）返回错误；授权/投递带 5 秒超时并清理回调上下文；图标附件失败按 `icon` 尽力而为语义输出 stderr 警告并继续投递无图标通知。
- 新增 `host/notify/notify_darwin_objc.go` 纯 Go ObjC/Blocks FFI 桥接，保持零 CGO；`github.com/go-webgpu/goffi` 提升为直接依赖。
- App Bundle、签名与通知授权由使用方负责；补充 macOS 通知测试。IPC 协议未变更，`ready.protocol` 维持 2。

## [0.1.2] - 2026-12-18

### fix(host): 修正 Windows 自定义图标通知回退为蓝色感叹号

- 根因：`gogpu/systray` 在 Windows 上分配的托盘 `uID` 与 `TrayID` 各自自增（当前版本分别为 2 与 1），`host/notify/notify_windows.go` 的 `findSystrayWindow()` 固定返回 `uid=1`，导致 `Shell_NotifyIconW(NIM_MODIFY)` 失败并回退到不带图标的 `trayIcon.ShowNotification`（`NIIF_INFO`），通知显示为蓝色感叹号。
- 修复：新增 `Shell_NotifyIconGetRect` 绑定，按本进程 `GoGPUSystrayMsg` 窗口动态探测实际注册的 `uID`（1..1024 上限保护）；自定义图标分支统一使用标准 `NIIF_USER | NIIF_LARGE_ICON` 标志，无图标时仍按 `urgency` 使用 `NIIF_INFO`/`NIIF_ERROR`。
- 范围：Linux D-Bus 与 macOS 通知路径不受影响，仅 Windows 侧修改；IPC 协议未变更，`ready.protocol` 维持 2。

## [0.1.1] - 2026-12-17

### feat(host): 托盘图标左键单击响应配置（leftClick）

- 配置顶层新增可选 `leftClick` 字段：省略或 `"first"`（默认）响应顶层菜单中第一个可响应项（跳过分割线、`disabled: true` 项、纯展示项与子菜单容器）；`"none"` 禁用响应；其他值按菜单项 `id` 指定目标（普通动作项或复选项，支持子菜单嵌套项）。未知 id 在启动配置校验时报致命 `CONFIG_ERROR`。
- 响应语义与点击对应菜单项复用同一激活闭包：URL 项本地调起默认浏览器（不上报 IPC）；动作项上报 `click`；复选项本地翻转勾选态并上报带最新 `checked` 的 `click`；目标被禁用时 no-op。
- 实现落点：`MenuEngine` 缓存菜单项激活闭包并新增 `TriggerLeftClick()`，宿主通过 `trayState.TriggerLeftClick()` 路由当前生效引擎，`setLocale` 原子替换引擎后左键自动作用于新菜单；`demo` 同步接线。
- 平台差异：Windows（`WM_LBUTTONUP`）/ Linux（SNI `Activate`）生效；macOS 挂载原生菜单后左键由系统直接展开菜单，保持系统默认行为并忽略该配置。
- 配置 schema、示例配置与中英文 README 同步更新；IPC 协议消息集未变，`ready.protocol` 维持 2。

## [0.1.0] - 2026-12-10

### chore(repo): 开源发布准备

- 新增 MIT `LICENSE`；`README.md` 改为英文主文档，原中文内容整理为 `README.zh-CN.md`。
- 修正构建命令：`go.mod` 位于 `host/`，所有 `go build` / `go test` 均需在该目录执行。
- 新增 `.github/workflows/ci.yml`：Windows/macOS/Linux 三平台 `go vet` + `go test`、五个 Release 目标交叉编译、Kotlin 绑定测试。
- 新增 `.github/workflows/release.yml`：推送 `v*` tag 时构建 `CGO_ENABLED=0` 预编译产物与 `SHA256SUMS.txt` 并创建 GitHub Release。
- 新增 `bindings/kotlin` 零依赖 Kotlin/JVM 参考绑定（`TrayHost` 客户端 + wire codec + 单元测试 + Gradle wrapper）。
- 新增 `.gitattributes` 与 `scripts/export-public.sh`：导出公开树时排除内部过程/维护文档；内部 `RELEASING.md` 记录公开发布流程。

### fix(host): 通知 timeout 上界边界拦截 + setLocale 幂等对齐实际生效语言

- **notify timeout 上界（`host/ipc/reader.go`）**：在现有“负数→`INVALID_JSON`”旁新增上界判定，`timeout > math.MaxInt32`（≈24.8 天）同样拒为非致命 `INVALID_JSON`。`Timeout` 为 `*int`（D-Bus `expire_timeout` 为 int32），旧链路仅防下界，大正数会在 `notify_linux.go` 转 int32 时截断回绕为负、绕过负数防御；现统一在协议边界按完整定义域 `[0, MaxInt32]` 校验，平台实现无需再各自防转换截断（单一校验家，与下界对称）。
- **setLocale 幂等（`host/i18n/resolver.go`）**：`Resolver` 新增 `effectiveLocale` 建模，“实际生效语言”与“显式选中”分离：`StartupLocale()` 现返回定稿真正渲染的语言（选中优先，无选中但默认回退在目录中有表时取默认）。修复“启用 i18n 但未显式选语言、仅靠 `i18n.default` 渲染时，`setLocale` 切到该默认语言因 `state.Locale()` 为空而触发一次逐字相同的无谓原生重建”；现命中幂等 no-op。`docs/ipc-protocol.md` 规则 2 同步明确“当前生效 locale”口径。IPC 协议消息集不变，`ready.protocol` 维持 2。

### refactor(host): 移除启动期系统语言自动探测，locale 改为纯显式驱动

- 删除 `host/i18n` 跨平台系统语言探测（Linux `LC_ALL`/`LC_MESSAGES`/`LANG`、Windows `GetUserPreferredUILanguages`、macOS `AppleLocale` 及各平台 `detect_*.go` 与导出的 `DetectSystemLocale`）。
- `DecideLocale` 优先级收敛为两级：`--locale` 启动参数 > config `i18n.locale`；两者均未产出有效标签时返回空串，仅走 `i18n.default` 回退与原文兜底。宿主不再“猜”系统语言，避免环境变量未透传、服务/异账户上下文等导致的静默回退。
- 语言完全由业务端掌控：启动时经 `--locale`/`i18n.locale` 指定，运行期经 IPC `setLocale` 热切换。**IPC 协议消息集未变**（`setLocale`、`--locale`、`ready` 均不变），`ready.protocol` 维持 2，各语言绑定无需同步。
- 属行为变更：启用 `i18n` 块但未显式传 locale 的部署，菜单语言将从“跟随系统”变为“走 `i18n.default`”；需中文界面集成端应显式下发 `--locale zh-CN`（或写入 `i18n.locale`）。

### feat(host): 运行期语言热切换（IPC `setLocale`，protocol v2）

- IPC 协议新增父进程 → 宿主消息 `setLocale`：`{"type":"setLocale","id":"<req-id>","locale":"<BCP47>"}`。宿主运行中收到后以新 locale 重解析托盘菜单与 tooltip 文案并原生替换，**全程不重启进程、托盘图标不消失**；成功回 `{"type":"ack","ref":"setLocale","id":"<req-id>"}`。
- 失败语义（均为非致命，菜单与 tooltip 保持原样）：目标 locale 在 i18n 资源目录中无任何可用资源表（精确与语言主标签均未命中；仅命中默认回退 locale 亦视为不可用）→ 复用 `RESOURCE_NOT_FOUND`；locale 归一化后为空（如 `C`、`POSIX`）→ 复用 `INVALID_JSON`。
- 幂等语义：同 locale 重复 `setLocale`、未启用 i18n 块时的 `setLocale` 均为 no-op + `ack`（避免无谓的原生菜单销毁重建造成托盘闪烁）。
- 切换以「启动期保留的原始 config 树 + 内存 i18n 资源目录」为唯一事实源重解析（运行期零磁盘 IO）；菜单项 `id` 与语言无关，替换后既有 `update` 消息继续按 `id` 命中新菜单；此前 `update` 设置的动态属性（文本覆盖/勾选/禁用）不跨 `setLocale` 保留，父进程应在收到 `ack` 后按需重新下发。
- 实现落点：`host/i18n` 新增 `Resolver`（`NewResolver`/`StartupResolve`/`Switch`，`ResolveConfig` 收敛为其薄封装，启动期语义与告警文案不变）；`host/ipc` 新增 `SetLocaleMsg` 解析（reader 层校验 `id`/`locale` 必填）；`host/main.go` 以 `trayState`（互斥锁保护的引擎指针交换）承载热切换，`trayIcon.SetMenu` 运行期替换复用 `gogpu/systray` 既有能力（Windows `DestroyMenu`+重建 / macOS `setMenu:` 重设 / Linux dbusmenu `LayoutUpdated`），托盘库零改动、零 CGO。
- **协议版本：`ready.protocol` 由 1 升至 2**。v1 父进程与 v2 宿主完全兼容（宿主仅新增消息，既有消息语义不变）；各语言绑定（Kotlin/Rust/Python/Node）当前尚不存在，未来绑定实现须按 **v2** 为准（至少包含 `setLocale` 的下发与 ack/error 语义）。
- 已知限制（仅涉及原生菜单/tooltip 替换层，Go 层引擎替换的原子性不受影响）：依赖 `gogpu/systray` v0.3.0 平台实现——**Linux**（dbusmenu `LayoutUpdated`）完全安全；**Windows** 在用户右键菜单模态展开期间收到 `setLocale` 存在销毁正在显示的 HMENU 的竞态窗口（库内 `DestroyMenu`+重建未做主线程泵）；**macOS** 原生替换不经主线程分发（`SendPtr` 直接 `objc_msgSend`），存在 AppKit 主线程约束风险。后两者为上游库已知限制，宿主无法绕过，完整修复待库增强；其余行为（进程不重启、托盘图标不消失、`update`/`click` 按 ID 继续命中新菜单）在各平台一致。

### feat(host): 托盘菜单/tooltip 启动期多语言（i18n）支持

- 配置顶层新增可选 `i18n` 块（`dir` 资源目录 / `locale` 显式语言 / `default` 回退语言）：启用后菜单项 `text` 与顶层 `tooltip` 的值作为 key，在 `MenuEngine.Build()` 之前预解析为选中语言的定稿文案；未配置时行为与既往完全一致（向后兼容）。
- 语言决策优先级：`--locale <BCP47>` 启动参数 > config `i18n.locale` 显式指定；两者均未指定时不选中语言，仅走 `i18n.default` 回退与原文兜底（宿主不自动探测系统语言，详见顶部移除条目）。
- 回退链：选中 locale 精确匹配 → 语言主标签匹配（`zh-CN` 缺文件取 `zh-*`）→ 默认 locale → 原文兜底；未翻译项始终回显配置原文。
- i18n 资源约定目录 `resources/common/i18n/<BCP47>.json`（扁平 key → 文案 map），内置 zh-CN / zh-TW / en-US / ja-JP 四份示例并与示例 `config.json` 菜单项对齐；示例配置演示 `i18n` 块用法。
- 资源目录缺失或部分文件损坏时软降级：保留可用资源、stderr 警告、菜单回退配置原文，不阻塞托盘启动。
- 实现落点：新增 `host/i18n` 包（归一化 / 资源加载 / 回退链 / 定稿解析），`MenuEngine` 与托盘层零改动。

说明：本次为启动期文案解析增强，**未变更 IPC 协议消息集**，`ready.protocol` 维持 1，各语言绑定无需同步更新；运行期语言热切换不在本次范围。

### feat(host): 图标明暗主题适配与资源错误上报

- 配置新增 `iconDark` 字段：Windows 暗色主题托盘图标变体，设置后系统主题切换时自动切换（`WM_SETTINGCHANGE` 监听），其他平台忽略。
- 配置新增 `template` 字段：声明图标素材为单色模板风格，macOS 上宿主改用模板图（`SetTemplateIcon`），系统自动按菜单栏明暗渲染，一张图适配双主题；其他平台无行为差异。
- `icon` 字段规范收紧为 **PNG-only**（此前 schema 误标支持 ICO，实际 `CreateIconFromResourceEx` 仅接受裸 PNG 数据），并建议 ≥64×64 高清源图以适配高分屏。
- 托盘图标文件缺失或为空时，除原有 stderr 警告外，新增非致命 `RESOURCE_NOT_FOUND` IPC 错误上报（时序固定在 `ready` 之后，保证 `ready` 仍是首条消息）。
- 示例资源新增 `resources/common/icon-dark.png`，示例配置演示 `iconDark` 用法。

说明：本次为纯配置 schema 扩展与错误上报增强，**未变更 IPC 协议消息集**，`protocol` 版本维持 1，各语言绑定无需同步更新。
