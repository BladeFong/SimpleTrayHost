# Changelog

本项目遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 格式（条目标题采用 Conventional Commits 风格变体），版本号遵循语义化版本。

## [Unreleased]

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
- 语言决策优先级：`--locale <BCP47>` 启动参数 > config `i18n.locale` > 系统语言自动探测。
- 系统语言探测纯 Go 零 CGO：Linux 读 `LC_ALL` / `LC_MESSAGES` / `LANG`，Windows 调用 `x/sys/windows` 的 `GetUserPreferredUILanguages(MUI_LANGUAGE_NAME)`，macOS exec `defaults read -g AppleLocale`。探测值归一化（`zh_CN.UTF-8` → `zh-CN`），比较不区分大小写，失败静默回退默认 locale。
- 回退链：选中 locale 精确匹配 → 语言主标签匹配（`zh-CN` 缺文件取 `zh-*`）→ 默认 locale → 原文兜底；未翻译项始终回显配置原文。
- i18n 资源约定目录 `resources/common/i18n/<BCP47>.json`（扁平 key → 文案 map），内置 zh-CN / zh-TW / en-US / ja-JP 四份示例并与示例 `config.json` 菜单项对齐；示例配置演示 `i18n` 块用法。
- 资源目录缺失或部分文件损坏时软降级：保留可用资源、stderr 警告、菜单回退配置原文，不阻塞托盘启动。
- 实现落点：新增 `host/i18n` 包（归一化 / 探测 / 资源加载 / 回退链 / 定稿解析），`MenuEngine` 与托盘层零改动。

说明：本次为启动期文案解析增强，**未变更 IPC 协议消息集**，`ready.protocol` 维持 1，各语言绑定无需同步更新；运行期语言热切换不在本次范围。

### feat(host): 图标明暗主题适配与资源错误上报

- 配置新增 `iconDark` 字段：Windows 暗色主题托盘图标变体，设置后系统主题切换时自动切换（`WM_SETTINGCHANGE` 监听），其他平台忽略。
- 配置新增 `template` 字段：声明图标素材为单色模板风格，macOS 上宿主改用模板图（`SetTemplateIcon`），系统自动按菜单栏明暗渲染，一张图适配双主题；其他平台无行为差异。
- `icon` 字段规范收紧为 **PNG-only**（此前 schema 误标支持 ICO，实际 `CreateIconFromResourceEx` 仅接受裸 PNG 数据），并建议 ≥64×64 高清源图以适配高分屏。
- 托盘图标文件缺失或为空时，除原有 stderr 警告外，新增非致命 `RESOURCE_NOT_FOUND` IPC 错误上报（时序固定在 `ready` 之后，保证 `ready` 仍是首条消息）。
- 示例资源新增 `resources/common/icon-dark.png`，示例配置演示 `iconDark` 用法。

说明：本次为纯配置 schema 扩展与错误上报增强，**未变更 IPC 协议消息集**，`protocol` 版本维持 1，各语言绑定无需同步更新。
