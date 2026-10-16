# simple-tray-host IPC 通信与协议模块设计规范 (IPC Design Spec)

## 1. 意图与背景 (Intent & Why)

`ipc` 模块是 `simple-tray-host` 宿主进程与父进程（业务主应用，如 Kotlin Multiplatform、Rust、Python、Node 等）之间的轻量消息通道。

在**配置完全驱动（Configuration-Driven）**的架构下，托盘图标、提示文本以及全部菜单层级组均由本地配置文件静态定义，子菜单的展开与层级跳转 100% 由托盘宿主在本地 UI 线程自闭环处理。

因此，IPC 模块彻底摒弃了在运行期通过 stdin 频繁传输菜单 AST、增量 patch、版本原子回滚等过度工程化机制，专注于维护一条**高可靠、防死锁、零状态同步负担的极简双向通信总线**。

---

## 2. 目标、非目标与反目标 (Goals, Non-Goals, Anti-Goals)

### 2.1 目标 (Goals)
1. **极致轻量的原子协议**：通信仅保留系统通知、叶子动作点击及生命周期 6 类原子消息。
2. **纯标准流管道通信**：父进程通过 `stdin` 发送控制指令，宿主通过 `stdout` 上报事件，`stderr` 保留作为隔离的调试排障通道。
3. **单行 JSON 帧**：以 `\n` 分隔，统一 UTF-8 编码，传输层自动剔除 Windows `\r` 兼容 CRLF。
4. **健壮容错与自愈**：单行超 64KB 自动排空自愈（基于 `bufio.Reader`），脏数据不引发 Panic。
5. **保序背压**：输出端采用严格 FIFO 队列（容量 256），高负荷时阻塞背压而非丢包。

### 2.2 非目标 (Non-Goals)
1. 不在 IPC 协议中传输或动态修改菜单结构（菜单由 `config.json` 静态驱动）。
2. 不向父进程汇报任何子菜单展开、折叠或层级跳转事件（纯属本地 UI 行为）。
3. 不处理网络大图标二进制流（通知仅传文件系统绝对路径）。

### 2.3 反目标 (Anti-Goals / 红线)
1. **严禁在 IPC 协议中引入动态菜单增删改协议**：不搞任何形式的 AST / DOM 同步。
2. **严禁消息丢失**：写队列满时必须阻塞背压，严禁静默丢包。
3. **严禁跨线程直接操作 UI**：IPC 接收协程仅负责解包，业务调度投递至主线程。

---

## 3. 传输层与底层 I/O 管道架构 (Transport & Framing)

### 3.1 输入流管道 (stdin Reader)
- **分帧与行解析**：采用 `bufio.Reader` 自定义行读取，以 `\n` 为帧分隔符。
- **换行符包容**：自动剥离末尾的 `\r`（`bytes.TrimRight(line, "\r")`），原生兼容 Windows 平台及各种语言运行时默认 `println()` 输出的 `\r\n`。
- **64KB 超限自愈防御**：
  - 单行最大限制为 64KB（`65536` 字节）。
  - 若输入行超过 64KB，读取器连续丢弃超额字节直至遇到下一个 `\n`，向父进程投递 `{"type":"error", "code":"MESSAGE_TOO_LARGE", "fatal":false}`，并立即恢复正常扫描。

### 3.2 输出流管道 (stdout Writer)
- **非阻塞缓冲队列**：建立容量为 256 的 FIFO 消息通道 `outboundChan chan []byte`。
- **独立写入协程**：由单协程消费通道并执行 `os.Stdout.Write`，每条输出追加 `\n` 并 `Flush`。
- **背压机制**：当缓冲队列满时阻塞等待，确保消息时序绝对保序且无一遗漏。

### 3.3 调试与日志通道 (stderr)
- **生产静默原则**：`stderr` 默认保持静默，生产环境不输出任何常规通信日志。
- **调试追踪开关**：当检测到环境变量 `SIMPLE_TRAY_DEBUG=1` 或启动参数 `--debug` 时，输出带 ISO8601 时间戳的双向收发帧日志。

---

## 4. 核心消息协议契约 (Core Atomic Messages)

### 4.1 父进程 → 宿主（stdin）
1. **`notify`**：请求宿主发起系统原生通知。
   ```json
   {
     "type": "notify",
     "id": "notif-001",
     "title": "备份完成",
     "body": "数据已成功同步至云端。",
     "icon": "/home/user/.cache/myapp/notify-icons/notif-001.png",
     "urgency": "normal",
     "timeout": 5000
   }
   ```
2. **`update`**：针对已存在菜单项定向更新文本摘要（Summary）、勾选标记（Checked）或禁用状态（Disabled）。仅就地微调原生控件属性，不改变菜单树结构。
   ```json
   {
     "type": "update",
     "id": "status-summary",
     "text": "服务运行中 (端口: 8080)",
     "checked": true,
     "disabled": false
   }
   ```
3. **`shutdown`**：请求宿主平稳退出并清理系统托盘。
   ```json
   {"type": "shutdown"}
   ```

### 4.2 宿主 → 父进程（stdout）
1. **`ready`**：声明宿主已解析配置并成功注册系统托盘。
   ```json
   {"type": "ready", "pid": 12345, "protocol": 1}
   ```
2. **`click`**：在用户点击了叶子业务动作项时触发（带有 `url` 的项由宿主直接调浏览器本地自闭环，绝不上报；若被点击项为可勾选菜单，附带当次本地翻转后的最新 `checked` 状态）。
   ```json
   {"type": "click", "id": "restart-service"}
   {"type": "click", "id": "auto-start", "checked": true}
   ```
3. **`ack`**：请求处理确认，回传指令 `id` 与 `ref`（支持 `ref: "notify"` 与 `ref: "update"`）。
   ```json
   {"type": "ack", "ref": "notify", "id": "notif-001"}
   {"type": "ack", "ref": "update", "id": "status-summary"}
   ```
4. **`error`**：运行时致命或非致命错误上报。
   ```json
   {"type": "error", "code": "RESOURCE_NOT_FOUND", "message": "icon file not found", "fatal": false}
   ```

---

## 5. 标准错误码契约 (Error Code Specifications)

| 错误码 (`code`) | 致命性 (`fatal`) | 触发场景 | 宿主行为与恢复处置 |
| :--- | :--- | :--- | :--- |
| `CONFIG_ERROR` | `true` | 配置文件不存在、格式损坏或菜单 ID 冲突 | 报错后宿主退出（code 1） |
| `INVALID_JSON` | `false` | 输入非合法 JSON 语法 | 跳过本行脏数据，恢复读取下一行 |
| `MESSAGE_TOO_LARGE` | `false` | 单行字节数超过 64KB | 排空超限行至 `\n`，恢复读取下一行 |
| `UNKNOWN_TYPE` | `false` | 消息缺少 `type` 或类型未注册 | 忽略该消息，继续运行 |
| `ITEM_NOT_FOUND` | `false` | `update` 指定的目标菜单项 ID 不存在 | 忽略该更新，继续运行 |
| `RESOURCE_NOT_FOUND` | `false` | 通知大图标路径不存在或不可读 | 告警并平稳降级使用应用默认图标，通知照常发出 |
| `TRAY_INIT_FAILED` | `true` | OS 平台原生托盘注册失败（如无 GUI 环境） | 上报错误后退出进程（code 1） |

---

## 6. 构建者技术决策清单 (Builder's Calls)

1. **协议极简模型**：宿主通信层仅需定义 `NotifyPayload` 与 `Envelope` 结构体，代码量精简至 200 行以内。
2. **零动态状态跟踪**：宿主不需要缓存复杂的增量菜单映射，仅维护叶子 `action ID` 的触发映射。
3. **测试闭环**：编写 `ipc_test.go`，通过 `io.Pipe()` 验证 `notify`、`click`、`ack`、`ready` 及超限行排空自愈。
