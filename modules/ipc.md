# 阶段规划、决策记录 （拆分自 task_plan.md）

## 模块定位与职责
`ipc` 模块是宿主与业务父进程之间的轻量数据总线。
- **架构原则**：在**配置完全驱动**架构下，托盘菜单结构与子菜单层级跳转完全由宿主在本地 UI 处理，不向上层上报；同时支持父进程对已存在菜单项属性（Summary 摘要、Checked 勾选状态、Disabled 禁用状态）进行轻量定向微调。
- **详细设计规格**：参见专用模块设计文档 [`docs/superpowers/specs/2026-10-16-ipc-design.md`](../docs/superpowers/specs/2026-10-16-ipc-design.md)。
- **消息集规范**：
  - 父 → 宿主：`notify`（protocol v3 新增可选 `expireAfter`）, `update`（定向属性微调）, `setLocale`（protocol v2 语言切换）, `shutdown`。
  - 宿主 → 父：`ready`, `click`（动作项点击，勾选类附带最新 checked 状态）, `ack`（确认 notify、update 与 setLocale）, `error`。
- **背压控制**：stdout 采用独立缓冲队列（容量 256）与专用写入协程，满时阻塞保序，杜绝丢包。
- **单行限制与容错**：单行不超过 64KB，统一 UTF-8，自动剔除 Windows `\r` 兼容 CRLF，超限行自动排空自愈。

---

# 研究发现、技术决策、需求分析 （拆分自 findings.md）

## 1. 痛点与根因
- 初始设计试图把托盘做成远程虚拟 DOM 渲染器，通过 stdin 传输动态菜单 JSON（`init`/`update`/`patch`），造成协议过度工程化、状态难以同步且存在死锁与并发撕裂风险。
- 但完全剥离所有更新又导致父进程无法随业务进度刷新状态文本（Summary）或联动勾选标记。因此合理的边界是：**菜单结构静态化（无增删节点），菜单属性轻量定向更新（仅按 ID 改属性）**。

## 2. 技术决策与规范
1. **结构静态化与属性定向更新**：
   - 托盘菜单结构完全由 `config.json` 静态穷尽定义，禁止运行期动态增删节点；
   - 增加轻量定向 `update` 指令，仅按 `id` 原地微调菜单标题文本（Summary）、勾选标记（Checked）或置灰状态（Disabled），不影响整体树结构。
2. **状态带参上报与自闭环**：
   - 勾选型菜单项在用户点击时由宿主在本地直接翻转并刷新原生 UI，同时派发带最新状态的 `{"type":"click", "id":"...", "checked":bool}`，父进程单向感知，无需来回确认。
3. **读自愈与换行包容**：
   - 基于 `bufio.Reader` 自定义行读取，超 64KB 自动丢弃至 `\n` 并报错 `MESSAGE_TOO_LARGE`，随后自愈；自动剥离末尾 `\r` 兼容 CRLF。
4. **日志治理**：
   - 生产环境 `stderr` 默认全静默；通过 `SIMPLE_TRAY_DEBUG=1` 或 `--debug` 开启帧追踪。
5. **协议边界校验与写通道超时防死锁**：
   - 协议边界防御：在 `TypeNotify` 解析中增加 `title` 与 `body` 必填参数校验及空白字符过滤，缺失或全空白时向父进程分发 `ErrCodeInvalidJSON` 并拦截派发，保证协议契约严密；
   - 优雅排空与超时兜底：`Writer.Close()` 监听写入协程结束信号并设置最多 1 秒的超时保护（导出 `ErrWriterDrainTimeout`），在父进程死锁或管道阻塞时保障宿主退出不发生悬挂。
6. **通知超时负数防御校验**：
   - 痛点与成因：协议定义通知 `timeout` 为可选非负毫秒数，若父进程传入负数（如 `-1`），在 Win32 等无符号整数平台会发生 `uint32` 强转下溢，引发超时逻辑紊乱。
   - 决策与规范：在 `TypeNotify` 解析中增加 `msg.Timeout != nil && *msg.Timeout < 0` 严格校验，若违反应答非致命 `INVALID_JSON` 并拦截向派发器投递，保证底层无符号超时转换绝对安全。
7. **协议 v3 通知操作中心停留时长字段**：
   - `notify` 新增可选 `expireAfter`（毫秒，非负且不超过 `MaxInt32`），与 `timeout` 分离；`ProtocolVersion` 升至 `3`，旧版父进程省略字段保持兼容。
   - 字段仅由 Windows WinRT Toast 后端映射为 `ExpirationTime`，其他平台与经典路径忽略。
