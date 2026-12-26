# IPC 模块进度日志 (IPC Progress Log)

### 2026-12-26 — notify.expireAfter 与协议 v3

- IPC 协议版本升至 `3`：`notify` 新增可选 `expireAfter` 字段（毫秒，非负且不超过 `MaxInt32`），用于 Windows WinRT Toast 操作中心停留时长；省略或 `0` 保持系统默认，其他平台与经典路径忽略。
- 协议解析增加 `expireAfter` 负数/上界校验并返回非致命 `INVALID_JSON`；同步协议文档、Kotlin 绑定与测试。

### 2026-10-19 — 基于审查加固通知超时负数边界防御

- 通知超时负数防御：在 `host/ipc/reader.go` 的 `TypeNotify` 消息解析中增加负数超时拦截，遇到非法负数即刻向父进程发送非致命 `INVALID_JSON` 错误并拦截派发，杜绝跨平台底层无符号整数转换溢出。
- 自动化测试与审查闭环：在 `host/ipc/reader_test.go` 中补充负数超时拦截与合法超时（0、正数、nil）测试用例，全套测试通过，审查确认通过。

### 2026-10-19 — 基于审查加固协议参数边界校验与写通道超时防死锁

- 协议边界校验：在 `TypeNotify` 消息解析中落实必填字段校验与空白字符过滤，缺失或全空白时向父进程分发非致命 `INVALID_JSON` 并拦截派发，保证协议契约严密。
- 写通道超时防死锁：在 `Writer.Close()` 中引入超时保护与 `ErrWriterDrainTimeout`，等待写入协程排空最多 1 秒，防止父进程管道阻塞导致宿主关机悬挂。
- 自动化测试与审查闭环：补充必填项参数合法性校验断言与 Close 阻塞超时退出用例，审查确认通过。

### 2026-10-17 — 引入菜单项属性定向微调（update）指令与复选框状态上报

- 扩充 stdin 指令 `update`：支持父进程定向更新菜单展示文本摘要（Summary）、勾选标记（Checked）与置灰可用状态（Disabled），不改变菜单结构；对应回执 `ack` 携带 `ref: "update"` 与项 ID；ID 不存在回复非致命 `ITEM_NOT_FOUND`。
- 扩充 stdout 事件 `click`：当被点击项为勾选型菜单时，附带最新翻转后的 `checked` 状态布尔值。
- 同步更新协议规范与模块设计文档。

### 2026-10-16 — 基于审查修复文档协议引用与冗余错误码

- 修复 `docs/generation-prompt.md` 相对链接与 `AGENTS.md` 协议清单引用。
- 彻底剔除无调用场景的死错误码 `INVALID_PROTOCOL`，保持 6 类原子消息与精简错误码集合严格自洽。
- 完善 `click` 消息语义说明：仅由叶子业务动作项触发，子菜单展开与本地 URL 动作绝不产生任何 IPC 消息。
- 同步更新 [`docs/superpowers/specs/2026-10-16-ipc-design.md`](../docs/superpowers/specs/2026-10-16-ipc-design.md) 与 [`modules/ipc.md`](ipc.md)。

### 2026-10-16 — 重构确立“配置完全驱动 + 极简 IPC”架构，全面瘦身

- 彻底剔除动态菜单传输协议（删除 `init` / `update` / `patch`）。
- 协议收敛为 6 类原子消息：`ready`, `click`, `notify`, `ack`, `shutdown`, `error`。
- 确立叶子动作隔离原则：仅叶子动作点击触发 `click`，子菜单展开本地处理不上报。
- 同步重写 [`docs/superpowers/specs/2026-10-16-ipc-design.md`](../docs/superpowers/specs/2026-10-16-ipc-design.md) 与 [`modules/ipc.md`](ipc.md)。

### 2026-10-16 — 完成 IPC 模块独立头脑风暴与详细设计规范落地

- 排查并闭环 IPC 模块 4 大底层与边缘问题：
  1. 确立 `patch` 两阶段严格原子事务（预检全部通过才提交，任一项失败拒绝整批并报 `ITEM_NOT_FOUND`，无 `ack`）。
  2. 确立传输层 `bytes.TrimRight` 剥离尾部 `\r`，原生兼容 Windows 与 JVM/Kotlin `println`。
  3. 确立重复 `init` 拦截保护，返回 `ALREADY_INITIALIZED`。
  4. 采用 `bufio.Reader` 自定义行读取器，实现超过 64KB 自动排空与读取自愈，杜绝死锁。
  5. 明确 `stderr` 生产默认静默，支持 `SIMPLE_TRAY_DEBUG=1` / `--debug` 抓包排障。
- 产出独立规范文档 [`docs/superpowers/specs/2026-10-16-ipc-design.md`](../docs/superpowers/specs/2026-10-16-ipc-design.md)。
- 同步更新模块文档 [`modules/ipc.md`](ipc.md)。

### 2026-10-16 — 头脑风暴与业务模块划分完成，IPC 协议规范确认

- 审查并修复 IPC 协议设计漏洞：
  - 引入可选请求 `id`，`ack` 回传对齐，支持异步关联。
  - 标准化致命与非致命错误码表（`INVALID_JSON`、`ITEM_NOT_FOUND`、`TRAY_INIT_FAILED` 等）。
  - 确立 stdout 独立通道与 256 缓冲队列背压保护。
- 完成 [`docs/ipc-protocol.md`](../docs/ipc-protocol.md) 协议更新。
