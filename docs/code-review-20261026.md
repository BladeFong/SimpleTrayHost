# Code Review Report — 2026-10-26

## 审查范围

- 提交基线：`27e3098` feat(host): 图标明暗主题适配、启动期 i18n 多语言与 setLocale 运行期热切换（协议 v2）+ 工作区未提交变更（14 个文件，+35/−160：移除启动期系统语言自动探测）
- 模块：`host/i18n/`（i18n.go / resolve.go / resolver.go 及全部 *_test.go，首次正式审查）、`host/main.go`（i18n 集成与 trayState 并发、setLocale 接线）、`host/config/config.go`（I18n 结构与校验）、`host/ipc/`（SetLocaleMsg、reader 校验、ProtocolVersion）、`host/tray/menu.go`（引擎重建 / UpdateItem）、`resources/common/`（config.json、config.schema.json、i18n/*.json 四份资源）
- 交叉核对依据：AGENTS.md、docs/ipc-protocol.md、README.md、CHANGELOG.md、modules/*.md、docs/superpowers/specs/*

## 验证手段

- `go build ./... && go vet ./...`：干净通过
- `CGO_ENABLED=0 go test ./...`：全部 7 个包 OK
- `GOOS=windows GOARCH=amd64` / `GOOS=darwin GOARCH=arm64` + `CGO_ENABLED=0` 交叉编译：通过（零 CGO 约束成立）
- 全仓检索 `DetectSystemLocale / detectSystemLocale / detectFromEnv / LC_ALL / LANG / AppleLocale / GetUserPreferredUILanguages`：Go 源码零残留

## 结果概要

| 级别 | 数量 |
| :--- | :--- |
| Critical | 0 |
| Major | 0 |
| Minor | 2 |

**决策建议：Comment（Approve with comments）**——无阻塞项，两个 Minor 均为注释/文档与已删特性的一致性残留，**本轮已全部修复闭环**（见下方逐条审核结果）。

## 发现

### [x] #1 [Minor] config.I18n.Locale 字段注释仍描述已删除的三级优先级（含系统自动探测）

- **文件**：`host/config/config.go` L39-40
- **问题**：注释写"设置后跳过系统语言自动探测；运行时优先级：--locale 启动参数 > 此字段 > 系统探测"。自动探测已整块移除（DecideLocale 收敛为两级），该注释是本次变更后源码中唯一残留的三级优先级描述，与 `resolve.go` 的 DecideLocale docstring、config.schema.json、README 的新语义全部矛盾，易误导后续维护者以为探测代码只是没接线。
- **建议**：改为"显式指定 UI 语言标签（BCP47）。优先级：--locale 启动参数 > 此字段；两者均未指定时不选中任何语言，仅走 i18n.default 回退与原文兜底（宿主不探测系统语言）"。
- **审核结果**：✅ 已修复（2026-10-26）
- **审核意见**：`host/config/config.go` L39-41 的 `Locale` 字段注释已改写为两级优先级新语义（去除"跳过系统语言自动探测 / > 系统探测"表述），与 `resolve.go`、`config.schema.json`、README 口径一致。

### [x] #2 [Minor] progress.md 未记录自动探测特性的移除，仍描述已不存在的实现

- **文件**：`progress.md` L13-17（2026-10-25 条目）
- **问题**：planning 日志仍以现势口吻描述"跨平台系统语言探测（纯 Go 零 CGO）：Linux LC_ALL…/Windows GetUserPreferredUILanguages/macOS AppleLocale"与"DecideLocale 优先级 --locale > config i18n.locale > 自动探测（惰性触发）"。代码与 README/CHANGELOG/schema 均已删除该特性，项目规划文档与代码库现状不一致；本项目以 task_plan/findings/progress 三件套作为跨会话事实源，缺口会让下一次会话误判特性仍存在。
- **建议**：在 progress.md 追加一条 2026-10-26 记录（特性整块移除、DecideLocale 收敛两级、语言纯显式驱动、协议消息集不变），不复改历史条目原文（可按项目惯例在原条目标注"已被 10-26 移除"）。
- **审核结果**：✅ 已修复（2026-10-26）
- **审核意见**：`progress.md` 顶部追加 2026-10-26 条目，记录整块移除 / 两级收敛 / 纯显式驱动 / 协议不变，并显式声明"历史 10-25 条目中的跟随系统语言表述已被本变更移除、原文仅作历史快照"，历史条目原文未改写。

## 各维度核验结论（已核，符合目标）

1. **悬空引用 / 死代码 / 未用导入**：`host/i18n/` 目录仅剩 6 个文件，detect_*.go 全部删除且无任何残留引用；`golang.org/x/sys` 仍被 browser_windows.go / dpi_windows.go / notify_windows.go / lifecycle_linux.go 实际使用，go.mod 依赖合法保留；go vet 干净。
2. **DecideLocale 新语义与单测吻合**：实现为 `--locale`（归一化非空）> `NormalizeTag(cfg.I18n.Locale)`，其余情形返回空串；`TestDecideLocale_Priority` 全部 8 个用例断言与新语义逐一对应（含无效 flag 落 config、无效 config locale 产出空串、nil cfg / nil I18n 产出空串），E 系列"falls_to_detect"用例已正确改写为 yields_empty 且移除了 LC_ALL 桩。
3. **回退链正确性与确定性**：精确 → 主标签（前缀重合数降序、并列字典序升序，`sort.Slice` 对切片排序与 map 遍历顺序无关）→ 默认精确 → 默认主标签 → 原文兜底；`TestTranslator_DeterministicAcrossCalls` 以 50 次迭代显式防护 map 随机性；`hasTableFor` 从严判定与 `Switch` 错误分支、ipc-protocol.md 第 4 条"仅命中 i18n.default 不算可用"完全一致（`TestResolver_Switch_StrictDefaultFallback`、`TestCatalog_HasTableFor` 双向验证）。
4. **深拷贝边界**：cloneConfig 对 I18n 块、Text/Checked 指针、递归 Submenu 逐项重分配，nil Text（分隔符）与 nil Submenu 语义保持；`resolveWith` 恒从 `raw` 出发，重复/往返切换不叠加解析（resolver_test 已断言切回启动 locale 内容与启动期一致、原始树永不被写穿）；无 i18n 块与软降级路径原指针透传（`TestResolveConfig_NoI18nBlock_Passthrough`、`TestResolveConfig_SoftDegradation` 覆盖）。
5. **向后兼容**：未启用 i18n 块 → NewResolver 不读盘、不告警，StartupResolve 同指针返回；启用但目录缺失/全损坏 → stderr 告警 + 原文透传，不影响后续消息处理（集成测试覆盖）；demo.go 的 setLocale 分支与 main.go 语义对齐。
6. **setLocale 热切换与协议一致性**：main.go 回调判定顺序（归一空→INVALID_JSON；同 locale 或未启用→no-op+ack；hasTableFor 失败→RESOURCE_NOT_FOUND 保持原菜单；成功→重建+SetTooltip/SetMenu+Swap+ack）与 docs/ipc-protocol.md 五条处理语义逐条对应；reader 对 id/locale 必填校验存在且在分发前；`ready.protocol` 维持 2、消息集零变更、无需绑定同步；`state.Locale()` 经互斥读、Swap 在读方协程内加锁写，单写方 + mutex 双保险模型自洽；切换后菜单 ID 结构不变，update 按 ID 继续命中。
7. **资源一致性**：示例 config.json 六个菜单 key + tooltip 与 en-US / zh-CN / zh-TW / ja-JP 四份资源文件键集合完全一致；schema 的 locale 描述已更新为两级优先级新语义；config.json 未设 i18n.locale，按新语义走 en-US 默认回退，正是 CHANGELOG 已声明的"行为变更"演示，非缺陷。

## 未处理项汇总

| 编号 | 级别 | 问题摘要 | 文件 |
| :--- | :--- | :--- | :--- |
| #1 | Minor | I18n.Locale 字段注释残留"系统探测"三级优先级描述 | host/config/config.go | ✅ 已修复 |
| #2 | Minor | progress.md 未记录自动探测移除，仍描述已删除实现 | progress.md | ✅ 已修复 |

> 本轮 2 项 Minor 均已修复闭环，当前无待处理项。

---

## 整项目全面审查（2026-10-26 追加）

> 本节由 `code-auditor` + `code-review-excellence` 流程对整个宿主项目做全模块深审（不止 i18n），以**追加**方式并入，不复改上方 i18n 专项内容。发现编号续接上方（自 #3 起）。

### 审查范围

- 提交基线：`27e3098` feat(host): 图标明暗主题适配、启动期 i18n 多语言与 setLocale 运行期热切换（协议 v2）
- 工作区未提交变更：18 个文件 +48/−162（主体为整块移除启动期系统语言自动探测：删除 `host/i18n/detect_*.go` 6 文件、`resolve.go`/`resolver.go`/`main.go`/`config.go` 收敛为两级显式驱动）
- 模块清单（逐文件完整阅读，非仅 diff）：
  - `host/main.go`（启动装配、i18n 集成、trayState 并发、setLocale 接线、图标/错误时序）
  - `host/config/config.go`（数据模型、语义校验、I18n 块）
  - `host/ipc/`（protocol.go / reader.go / writer.go）
  - `host/lifecycle/`（lifecycle.go、lifecycle_linux.go、lifecycle_other.go、signals_posix.go、signals_windows.go）
  - `host/notify/`（notify.go 及各平台：linux D-Bus / windows Win32 / darwin osascript / other）
  - `host/tray/`（menu.go、browser*.go）
  - `host/i18n/`（i18n.go / resolve.go / resolver.go）
  - `host/demo.go`、`host/demo_stub.go`、`host/dpi_windows.go`
  - `resources/common/`（config.json、config.schema.json、i18n/*.json 四语言）
  - 文档契约：docs/ipc-protocol.md、README.md、AGENTS.md、CHANGELOG.md
- 交叉核对硬约束：零 CGO 交叉编译、协议 v2 消息集稳定、配置驱动、纯显式 locale 驱动 + 回退链、并发模型、健壮性/边界/负值防御。

### 验证命令与结果

- `go build ./... && go vet ./...`：干净通过
- `CGO_ENABLED=0 go test ./...`：7 个包全部 OK
- `CGO_ENABLED=1 go test -race ./ipc/... ./i18n/... ./notify/... ./tray/... .`：全绿（ipc 2.085s / i18n 1.037s / notify 1.046s / tray 1.083s / root 1.608s）
- `CGO_ENABLED=0` 交叉编译矩阵 windows/amd64、darwin/arm64、darwin/amd64、linux/amd64、linux/arm64：全部 OK；`-tags demo`（linux）亦 OK —— 零 CGO 约束成立

### 结果概要

| 级别 | 数量 |
| :--- | :--- |
| Critical / Block | 0 |
| Major | 0 |
| Minor / Comment | 2 |

**决策：Comment（Approve with comments）** —— 无阻塞项。硬约束（零 CGO、协议 v2 不变、配置驱动、纯显式 locale、并发单写方+互斥、向后兼容透传）逐条核验通过；两条 Minor（边界防御缺口与幂等语义歧义）均已于 2026-10-26 修复闭环（见下方逐条审核结果）。

### 发现

### [x] #3 [Minor] Linux 通知 timeout 未做上限钳制，大正数经 int32 截断可回绕为负值，绕过负数防御

- **文件**：`host/notify/notify_linux.go` L121-124（`expireTimeout = int32(*msg.Timeout)`）；上游 `host/ipc/reader.go` L167-170 仅拒 `< 0`、`host/notify/notify.go` L224-227 仅补默认，全链路无上限校验
- **问题**：`NotifyMsg.Timeout` 为 `*int`（64 位平台 `int` 为 64 位），D-Bus `expire_timeout` 形参为 int32。reader 只拦截负值，未设上限。当父进程下发大于 `math.MaxInt32`（2147483647 ms ≈ 24.8 天）的正值时，`int32(*msg.Timeout)` 会截断回绕为负数或异常值写入总线条目。而负 `expire_timeout`（-1 常驻 / 其他未定义）恰是本模块刻意防御的语义——一个"看似合法"的大正数反而绕过了这道防线，形成边界防御缺口。触发需极端输入，但完全源自现有代码路径、可确定复现，且不违反任何硬约束。
- **建议**：在写入前钳制上限。最小改动置于 `notify_linux.go`：
  ```go
  var expireTimeout int32 = DefaultTimeoutMs
  if msg.Timeout != nil {
      if *msg.Timeout > math.MaxInt32 {
          expireTimeout = math.MaxInt32
      } else {
          expireTimeout = int32(*msg.Timeout)
      }
  }
  ```
  或在 `reader.go` 的 notify 校验处对 `timeout` 增加合理上限（超限按 `INVALID_JSON` 拒绝或钳制），使所有平台实现一致受益。二选一即可，倾向前者（改动面小、就近防御）。
- **审核结果**：✅ 已修复（2026-10-26）——**未采纳本条倾向的“notify_linux 就近 clamp”（属散点胶水），采纳 reader 边界统一收口方案**
- **审核意见**：将完整定义域 `[0, MaxInt32]` 校验收拢到协议边界 `reader.go`（与现有“负数→INVALID_JSON”对称，新增 `> math.MaxInt32 → INVALID_JSON`）。理由：同一字段校验不应劈成两层（下界 reader/上界 notifier）；边界保证后 `notify_linux.go` 的 `int32(...)` 转换恒安全，无需再改（避免每平台重复钳制）。补充 reader 单测（上溢拒绝 / 恰为 MaxInt32 放行）。

### [x] #4 [Minor] setLocale 幂等 no-op 以"显式选中 locale"为准，默认回退生效语言未纳入——示例配置下切换默认语言会触发一次无谓原生重建

- **文件**：`host/main.go` L165（`state` 初值 `localeResolver.StartupLocale()`）、L266（`if tag == state.Locale() || !localeResolver.Enabled()`）；`host/i18n/resolver.go` L70-90（`startupSelected` 语义）；契约见 `docs/ipc-protocol.md` L89（规则 2）
- **问题**：i18n 已启用且资源可用、但未显式选中 locale（无 `--locale` 且 `config.i18n.locale` 为空，正是随附 `resources/common/config.json` 的形态：`default: en-US`、无 `locale`）时，`DecideLocale` 返回空串，`StartupResolve` 仍经 `i18n.default` 回退渲染出默认语言（en-US）文案；但 `StartupLocale()` 记录的是"显式选中"值 = 空串，`state.Locale()` 亦为空串。随后父进程下发 `setLocale "en-US"`：`tag == state.Locale()` 为假、`!Enabled()` 为假 → 未走幂等 no-op，进入一次完整 `Switch` + 原生 `SetTooltip`/`SetMenu` 重建；而重建产出的菜单与当前逐字相同（`selected=en-US` 与 `selected=""→fallback=en-US` 结果一致）。这与协议文档规则 2"目标 locale 与当前生效 locale 相同 → no-op（避免无谓原生销毁重建）"存在偏差，并在 windows/darwin 上平白扩大了文档已明确的原生替换竞态窗口暴露面。属实现自洽（`startupSelected` 定义即"显式选中"）但与"当前生效"口径的语义歧义，故定为 Minor。
- **建议**：二选一——
  - (a) 倾向：当 i18n 启用、资源目录非空但显式选中为空时，令 `StartupLocale()`/`state` 初值取"实际生效的默认 locale"（`r.fallback`），使幂等判定与"当前生效语言"对齐，从而默认语言下的重复请求收敛为 no-op；
  - (b) 保持实现不变，在 `docs/ipc-protocol.md` 规则 2 显式声明"当前生效 locale"指"显式选中 locale（不含默认回退）"，消除口径歧义。
- **审核结果**：✅ 已修复（2026-10-26）——**未采纳选项 (a)（“取 r.fallback”在默认表不存在时会误报），也非仅靠 (b) 文档掩盖；而是修建模**
- **审核意见**：`Resolver` 新增 `effectiveLocale(selected, fallback, catalog)` 将“实际生效语言”与“显式选中”分离：选中且在目录有表→选中；否则默认且在目录有表→默认；否则空串（原文）。`startupSelected`→`startupLocale`，`StartupLocale()` 语义不再名实矛盾（旧 doc 既称“实际使用”又称“无任何语言生效”）。main.go 无需改动（已用 `StartupLocale()` 作 `state` 初值），默认回退下 `setLocale` 切同语言自然 no-op。新增两条 resolver 单测（仅默认→生效为该默认 / 默认无表→空串不误报），`ipc-protocol.md` 规则 2 同步口径。

### 整项目核验通过项（已核，符合目标，无需改动）

1. **零 CGO / 交叉编译**：五平台矩阵 + demo tag 全部 `CGO_ENABLED=0` 编译通过；`golang.org/x/sys` 仅用于 windows/linux 的纯 syscall 路径，无 cgo。
2. **协议 v2 稳定**：`ProtocolVersion=2`、`ready.protocol=2`；消息集与 `docs/ipc-protocol.md` 完全一致，宿主未擅自改语义；reader 对 update/notify/setLocale 的 id、locale、title/body 必填校验齐备且在分发前。
3. **配置驱动 + 校验**：`ValidateConfig` 递归 DFS、全局 ID 去重、分隔符/URL/submenu 互斥约束、URL 必须 http/https 且带 host；无 i18n 块时 `NewResolver` 不触盘、`StartupResolve` 同指针透传，向后兼容零行为差异。
4. **并发模型**：stdin reader 单协程串行处理（engine/locale 唯一写方）；`trayState` 以 `sync.Mutex` 交换引擎与派发；旧引擎被点击闭包自持引用保活、旧原生句柄交库在 `SetMenu` 时销毁——`-race` 全绿佐证。
5. **退出与防孤儿**：`ExitGuard.sync.Once` 幂等 + 每个 cleanup `recover` 隔离；清理顺序 dispatcher→tray→writer 正确（ack 发送发生在 writer 关闭前）；Linux `PR_SET_PDEATHSIG` + PPID==1 自愈、POSIX/Windows 信号 handler、EOF/管道断开 → `guard.Exit(0)`，符合"杜绝孤儿"约束。
6. **64KB 背压 / 自愈**：writer 独立队列(256)+写协程，`Send` 满则阻塞、`Close` 1s 排水超时；reader 对超长行 `lineOverflow` 丢弃并报 `MESSAGE_TOO_LARGE` 后恢复读取。
7. **回退链与深拷贝**：精确→主标签(前缀重合降序/字典序升序，确定性)→默认精确→默认主标签→原文兜底；`cloneConfig` 逐项重分配 Text/Checked 指针与递归 Submenu，`resolveWith` 恒从 `raw` 出发，原始树不被写穿。
8. **i18n 资源一致**：示例 config.json 的 6 个菜单 key + tooltip 与 en-US/zh-CN/zh-TW/ja-JP 四份资源键集合完全对齐；schema 的 locale 描述已更新为两级显式驱动新语义。
9. **图标/错误时序**：托盘图标缺失/为空收集后于 `ready` 之后上报非致命 `RESOURCE_NOT_FOUND`，保证 `ready` 恒为首条；darwin template、windows iconDark、SetIcon 分支互斥正确。

### 未处理项汇总（本次追加）

| 编号 | 级别 | 问题摘要 | 文件 |
| :--- | :--- | :--- | :--- |
| #3 | Minor | Linux 通知 timeout 无上限钳制，大正数 int32 截断回绕负值绕过负数防御 | host/notify/notify_linux.go | ✅ 已修复（reader 边界统一收口） |
| #4 | Minor | setLocale 幂等判定未纳入默认回退生效语言，示例配置下切默认语言触发无谓原生重建 | host/main.go / host/i18n/resolver.go | ✅ 已修复（effectiveLocale 建模） |

> 本次追加共 2 项 Minor，均已于 2026-10-26 修复闭环（且修正了审查原建议中偏就近/不严谨的部分）；无 Block/Critical/Major。上方 i18n 专项 #1/#2 已闭环，不再列入本汇总。
