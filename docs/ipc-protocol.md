# IPC 协议规范

本文档定义 `simple-tray-host` 宿主进程与父进程（业务端）之间的通信协议。该协议是语言无关的，所有语言绑定（Kotlin、Rust、Python、Node.js 等）都必须遵循。

## 架构核心原则

1. **配置驱动（Configuration-Driven）**：托盘图标、Tooltip、菜单结构、多级子菜单与层级跳转关系**全部由本地配置文件（如 `config.json`）静态穷尽定义**，宿主启动时直接读取并构建。不支持运行期动态增删菜单节点或业务驱动的全量树重建；唯一的整树替换是 `setLocale` 语言热切换——菜单结构不变，仅以 config + i18n 资源为唯一事实源重解析文案（详见下文 `setLocale` 条目）。
2. **层级跳转与本地动作自闭环**：菜单展开、子菜单层级跳转完全由宿主在本地 UI 线程处理；带有 `url` 的项直接由宿主异步调起默认浏览器，**绝不向上层父进程发送任何 IPC 导航事件**。
3. **极简轻量 IPC 与定向属性更新**：通信协议仅包含系统通知、叶子业务动作点击、进程生命周期、**针对已存在菜单项的定向属性更新（`update`：文本摘要、勾选状态、禁用状态）**，以及 **`setLocale` 运行期语言切换**。

## 传输层

宿主由父进程通过 `ProcessBuilder` / `subprocess.Popen` / `Command::new` 等方式启动。

| 启动参数 | 必需 | 说明 |
| :--- | :--- | :--- |
| `--config <path>` | 是 | 指定配置文件路径。 |
| `--locale <tag>` | 否 | 启动期 UI 语言标签（BCP47），优先于 `config.i18n.locale`，仅在启用 i18n 时生效。 |
| `--aumid <AppUserModelID>` | 否 | 仅 Windows 生效：传入非空值时 `notify` 使用 WinRT `ToastNotificationManager`；未传或 WinRT 调用失败时回退经典 `Shell_NotifyIconW`。其他平台忽略该参数。 |

`--aumid` 只改变 Windows 的通知后端，不改变任何 IPC 消息格式、`ack` 语义或协议版本；当前协议版本以 `ready.protocol` 为准。AUMID/快捷方式注册与通知点击激活由集成方负责；AUMID 必须已注册，未注册或错误的 AUMID 可能被 WinRT 接受但不显示通知，宿主无法可靠识别并回退。宿主不实现 Windows App SDK `AppNotificationManager`。

双方通过 **stdin（父 → 宿主）** 和 **stdout（宿主 → 父）** 交换单行 JSON 消息（以 `\n` 分隔，统一 UTF-8 编码）。stderr 保留给宿主自身日志。

---

## 协议消息集

通信协议包含以下核心原子消息：

### 1. 父进程 → 宿主（stdin）

#### `notify` — 发起系统通知
父进程主动请求宿主弹出系统原生通知。

```json
{
  "type": "notify",
  "id": "notif-001",
  "title": "服务已停止",
  "body": "后台服务已成功停止运行。",
  "icon": "/home/user/.cache/myapp/notify-icons/notif-001.png",
  "urgency": "normal",
  "timeout": 5000,
  "expireAfter": 60000
}
```

| 字段 | 必填 | 说明 |
| :--- | :--- | :--- |
| `id` | 是 | 通知唯一标识，用于回执关联与系统通知原位更新（如 Linux D-Bus `replacesId`；Windows WinRT Toast 路径映射为 Tag 并落在固定 Group，超长时由宿主截断并附加稳定哈希） |
| `title` | 是 | 通知标题 |
| `body` | 是 | 通知正文 |
| `icon` | 否 | 通知大图标的**文件系统绝对路径**（尽力而为渲染，不支持或不存在时自动降级） |
| `urgency` | 否 | `low` / `normal` / `critical` |
| `timeout` | 否 | 展示时长（毫秒），0 表示不自动消失，默认 5000 |
| `expireAfter` | 否 | 操作中心停留时长（毫秒），与 `timeout` 独立；仅 Windows WinRT Toast 路径生效，省略或 0 不设置 `ExpirationTime`（沿用系统默认），>0 在宿主派发时计算 `now + expireAfter` 并设置 WinRT `ExpirationTime` |

*注：通知大图标的生成与缓存生命周期由业务端全权负责，宿主仅以只读方式加载。*

*Windows 通知后端*：默认使用经典 `Shell_NotifyIconW` 气泡通知；启动时传入非空 `--aumid` 时改用 WinRT `ToastNotificationManager`，调用失败回退经典路径。`expireAfter` 仅在 WinRT Toast 路径映射到 `ExpirationTime`，经典路径、回退后的经典通知及其他平台忽略该字段；`timeout` 仍只控制展示时长。该选择仅影响 Windows 平台，`notify` 消息字段与 `ack` 语义不变。

#### `update` — 定向更新菜单项属性
父进程更新已存在的菜单项的展示文本/Summary、勾选状态（Checked）或置灰禁用状态（Disabled）。仅做原地属性微调，不改变菜单树结构。

```json
{
  "type": "update",
  "id": "status-summary",
  "text": "服务运行中 (端口: 8080)",
  "checked": true,
  "disabled": false
}
```

| 字段 | 必填 | 说明 |
| :--- | :--- | :--- |
| `id` | 是 | 目标菜单项的全局唯一标识 |
| `text` | 否 | 更新该项的展示标题/Summary 文本（调用原生 `SetTitle`） |
| `checked` | 否 | 更新勾选状态（布尔值，调用原生 `Check()` / `Uncheck()`） |
| `disabled` | 否 | 更新禁用置灰状态（布尔值，调用原生 `Disable()` / `Enable()`） |

#### `setLocale` — 运行期切换托盘 UI 语言（protocol v2 新增）
父进程请求宿主在不重启进程、托盘图标不消失的前提下，以指定 locale 重解析托盘菜单与 tooltip 文案并原子替换当前菜单。

```json
{
  "type": "setLocale",
  "id": "locale-switch-7",
  "locale": "zh-TW"
}
```

| 字段 | 必填 | 说明 |
| :--- | :--- | :--- |
| `id` | 是 | 本次切换请求的唯一标识，用于回执关联 |
| `locale` | 是 | 目标 UI 语言标签（BCP47，如 `zh-CN`、`en-US`）；大小写不敏感，`zh_cn` 等价于 `zh-CN` |

**处理语义**（自 v2 起，宿主按序判定）：

1. **非法标签**：`locale` 归一化后为空（如 `"C"`、`"POSIX"`）→ 非致命 `INVALID_JSON`，**菜单与 tooltip 保持原样**。
2. **同 locale 幂等**：目标 locale 与当前生效 locale 相同 → no-op + `ack`（宿主不重建菜单，避免无谓的原生菜单销毁造成托盘闪烁）。“当前生效 locale”指定稿实际渲染所用的语言：显式选中（`--locale` / `config.i18n.locale`）优先；无显式选中但 `i18n.default` 在资源目录中有可用表时，即为该默认语言（与第 4 条“切换目标需自身有表”的从严判定相互独立）。
3. **未启用 i18n 块**：配置不含 `i18n` 块时无任何语言相关文案 → no-op + `ack`（与幂等语义一致，父进程可无条件下发）。
4. **目标 locale 资源不可用**：i18n 资源目录中不存在与目标 locale 精确匹配或语言主标签匹配（`zh-TW` 可命中任一 `zh-*`）的资源表 → 非致命 `RESOURCE_NOT_FOUND`，**菜单与 tooltip 保持原样**。注意：仅命中默认回退 locale（`i18n.default`）不算目标 locale 可用，按失败处理。
5. **切换成功**：以启动期保留的原始 config 树与内存中的 i18n 资源目录重解析文案，原子替换当前菜单引擎，并调用原生菜单/tooltip 运行期替换（Windows `DestroyMenu`+重建、macOS `setMenu:` 重设、Linux dbusmenu `LayoutUpdated`）→ `ack`。全程进程不重启、托盘图标不消失；原生替换的平台限制见「关键约束 · 语言热切换原子性」。

**切换后的状态契约**：

- 菜单项 `id` 是结构性的（与语言无关），替换后既有 `update` 消息继续按 `id` 命中新菜单。
- 重建以「原始 config + i18n 资源」为唯一事实源：此前通过 `update` 设置的动态属性（文本覆盖、勾选、禁用）**不跨 `setLocale` 保留**，父进程应在收到 `ack` 后按需重新下发 `update`。
- 切换请求在宿主内部与其余消息串行处理：`ack` 到达即代表新菜单已生效，之后下发的 `update` 必然作用于新菜单。

#### `shutdown` — 请求安全退出
请求宿主平稳清理系统托盘句柄并终止进程。

```json
{"type": "shutdown"}
```

---

### 2. 宿主 → 父进程（stdout）

#### `ready` — 宿主就绪
宿主成功解析配置文件并完成操作系统原生托盘注册后发送。

```json
{"type": "ready", "pid": 12345, "protocol": 3}
```

`protocol` 为宿主实现的协议版本（当前为 **3**，v3 为 `notify` 新增可选 `expireAfter` 字段；v2 新增 `setLocale`。v1/v2 父进程与 v3 宿主完全兼容——省略新字段即保持原有行为）。

#### `click` — 叶子业务动作点击事件
**在用户点击了配置中声明了 `id` 且未声明内置 `url` 的叶子业务动作项时触发**。
- 若菜单项配置了 `"url": "http://..."`，宿主直接调用系统默认浏览器打开，**在本地完成，不发送 `click` 事件**。
- 若菜单项为子菜单容器，展开折叠完全在本地完成，**不发送 `click` 事件**。
- 若菜单项为可勾选菜单（配置中声明了 `checked`），用户点击时宿主先在本地翻转该勾选状态并更新原生标记，再发出携带最新 `checked` 状态的 `click` 事件。

```json
{"type": "click", "id": "restart-service"}
{"type": "click", "id": "auto-start", "checked": true}
```

| 字段 | 必填 | 说明 |
| :--- | :--- | :--- |
| `id` | 是 | 被点击的动作项标识 |
| `checked` | 否 | 布尔值，当被点击项为勾选型菜单时附带当次最新状态 |

#### `ack` — 请求处理确认
宿主成功处理一条父进程请求后发送，原样回传请求 `id` 与被确认的指令名（`ref`）：`notify` 派发给操作系统底层、`update` 菜单属性更新完成、或 `setLocale` 语言切换完成（含幂等 no-op）。

```json
{"type": "ack", "ref": "notify", "id": "notif-001"}
{"type": "ack", "ref": "update", "id": "status-summary"}
{"type": "ack", "ref": "setLocale", "id": "locale-switch-7"}
```

#### `error` — 错误报告
宿主遇到异常时发送。

```json
{"type": "error", "code": "RESOURCE_NOT_FOUND", "message": "icon file not found", "fatal": false}
```

| 错误码 (`code`) | 致命性 (`fatal`) | 说明与处置 |
| :--- | :--- | :--- |
| `CONFIG_ERROR` | `true` | 配置文件不存在、语法损坏或菜单 ID 冲突。宿主即将退出。 |
| `INVALID_JSON` | `false` | stdin 收到非法 JSON 语法，或消息必填字段缺失/非法（`update`/`notify` 缺 `id`，`notify` 缺 `title`/`body`，`notify` 的 `timeout`/`expireAfter` 为负数或超过 `2147483647`，`setLocale` 缺 `id`/`locale`，或 `locale` 归一化后为空——如 `"C"`、`"POSIX"`，不是合法 BCP47 语言标签）。跳过该消息，继续运行；`setLocale` 的此失败保持菜单原样。 |
| `MESSAGE_TOO_LARGE` | `false` | 单行超过 64KB。丢弃该行，恢复读取。 |
| `UNKNOWN_TYPE` | `false` | 未知的消息 `type`。忽略该消息。v1 父进程可安全忽略 v2 宿主的 `setLocale` ack。 |
| `ITEM_NOT_FOUND` | `false` | `update` 指定的目标菜单项 ID 不存在。忽略该更新。 |
| `RESOURCE_NOT_FOUND` | `false` | 图标资源文件不可读（托盘图标或通知大图标），或 `setLocale` 目标 locale 在 i18n 资源目录中无任何可用资源表（精确与语言主标签均未命中；仅命中默认回退 locale 亦按不可用处理）。图标失败时宿主照常运行（无图标），通知图标失败时自动降级默认图标，`setLocale` 失败时保持菜单与 tooltip 原样。托盘图标错误在 `ready` 之后上报。 |
| `TRAY_INIT_FAILED` | `true` | 无法在当前操作系统注册系统托盘（如无图形界面）。宿主即将退出。`setLocale` 重建菜单时若底层构建异常，会以 `fatal: false` 的同码上报并保持原菜单继续运行（罕见路径）。 |

---

## 交互时序

```
父进程                              宿主进程 (simple-tray-host --config cfg.json)
  │                                   │
  │  启动子进程                        │
  │──────────────────────────────────▶│ 读取 config.json 构建原生托盘与项索引
  │                                   │
  │◀──────────────────────────────────│
  │        {"type":"ready"}           │ 声明就绪（protocol: 3）
  │                                   │
  │                                   │ 用户在托盘展开子菜单 (本地处理，不上报)
  │                                   │
  │                                   │ 用户点击 "打开控制台" (带 url 项)
  │                                   │ 宿主调系统默认浏览器打开 (本地处理，不上报)
  │                                   │
  │                                   │ 用户点击 "开机自启" (勾选项)
  │◀──────────────────────────────────│ 宿主本地翻转勾选并上报最新状态
  │  {"type":"click","id":"auto-start","checked":true}
  │                                   │
  │  父进程处理业务后下发状态更新       │
  │  {"type":"update","id":"status","text":"运行中: 端口 8080"}
  │──────────────────────────────────▶│ 宿主 O(1) 原生更新菜单标题
  │◀──────────────────────────────────│
  │  {"type":"ack","ref":"update","id":"status"}
  │                                   │
  │  父进程切换界面语言                │
  │  {"type":"setLocale","id":"l1","locale":"zh-TW"}
  │──────────────────────────────────▶│ 以原始 config + 内存 i18n 资源重解析文案，
  │                                   │ 原子替换当前菜单引擎并原生替换菜单/tooltip
  │◀──────────────────────────────────│ （进程不重启，托盘图标不消失）
  │  {"type":"ack","ref":"setLocale","id":"l1"}
  │                                   │
  │  按需重推新语言的动态状态           │
  │  {"type":"update","id":"status","text":"執行中: 連接埠 8080"}
  │──────────────────────────────────▶│ 按 ID 命中新菜单项
  │◀──────────────────────────────────│
  │  {"type":"ack","ref":"update","id":"status"}
  │                                   │
  │  目标 locale 无可用资源时的失败路径 │
  │  {"type":"setLocale","id":"l2","locale":"de-DE"}
  │──────────────────────────────────▶│ 资源目录中无 de-* 资源表
  │◀──────────────────────────────────│ 保持原菜单不变，继续运行
  │  {"type":"error","code":"RESOURCE_NOT_FOUND","message":"...de-DE...","fatal":false}
  │                                   │
  │                                   │ 用户点击 "重启后台服务" (普通动作项)
  │◀──────────────────────────────────│
  │  {"type":"click","id":"restart"}  │
  │                                   │
  │  父进程处理业务逻辑                │
  │                                   │
  │  {"type":"notify","id":"n1",...}  │
  │──────────────────────────────────▶│
  │                                   │ 调用原生通知
  │◀──────────────────────────────────│
  │  {"type":"ack","ref":"notify","id":"n1"}
  │                                   │
  │  {"type":"shutdown"}              │
  │──────────────────────────────────▶│
  │                                   │ 注销托盘句柄并以 Code 0 退出
  │◀──────────────────────────────────│
  │        子进程终止                  │
```

---

## 关键约束

- **背压保护**：宿主写入 stdout 采用独立缓冲队列与写入 goroutine，防止管道阻塞原生托盘主事件循环。
- **杜绝孤儿进程**：宿主监听 stdin 遇到 EOF 或管道断开（父进程崩溃或强退）时，必须立即调用托盘注销并以 Code 0 退出；在 Linux 下启动时应通过 `prctl(PR_SET_PDEATHSIG, SIGTERM)` 绑定内核死亡信号。
- **单条消息上限**：严格限制单条消息不超过 64KB。
- **字符编码**：统一 UTF-8，传输层自动剥除尾部 `\r` 兼容 Windows CRLF。
- **语言热切换原子性**（v2）：Go 层的文案重解析与引擎替换在宿主内部与其它消息串行处理，以「当前引擎指针原子交换」完成——`update` / `click` 路由与旧引擎在途回调均安全，不会出现半新半旧状态；菜单项 `id` 与语言无关，切换不改变菜单树结构。原生菜单/tooltip 的替换受底层库（gogpu/systray）平台实现限制：**Linux**（dbusmenu `LayoutUpdated`）完全安全；**Windows** 若父进程在用户右键菜单模态展开期间下发 `setLocale`，存在销毁正在显示的 HMENU 的竞态窗口；**macOS** 原生替换不经主线程分发，存在 AppKit 主线程约束风险。后两者为上游库的已知限制，宿主层无法绕过，完整修复待库增强；除此之外切换在各平台均为进程不重启、托盘图标不消失。