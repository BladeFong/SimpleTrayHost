# 阶段规划、决策记录 （拆分自 task_plan.md）

## 模块定位与职责
`notification` 模块负责系统原生通知的跨平台派发。
- **详细设计规格**：参见专用模块设计文档 [`docs/superpowers/specs/2026-10-16-notification-design.md`](../docs/superpowers/specs/2026-10-16-notification-design.md)。
- **协议映射**：接收父进程的 `notify` 消息，支持 `id`, `title`, `body`, `icon`, `urgency`, `timeout`。
- **职责边界**：
  - 宿主**绝不管理通知图标缓存**。大图标路径由业务端在本地文件系统维护，宿主只读该绝对路径。
  - 宿主完成通知派发后回传 `{"type": "ack", "ref": "notify", "id": "xxx"}`。
- **异步发射**：轻量 worker 协程异步发射通知，避免操作系统通知 I/O 阻塞主消息泵。

---

# 研究发现、技术决策、需求分析 （拆分自 findings.md）

## 1. 痛点与根因
- `gogpu/systray` 原生库的 `tray.ShowNotification(title, body)` 仅支持标题与正文两参数，未原生暴露自定义图标、超时与紧急程度。
- 在**坚决零 CGO** 约束下，macOS（废弃 `NSUserNotification` 且 `UNUserNotificationCenter` 要求签名 App Bundle）与 Windows（WinRT AUMID 快捷方式包袱过重）难以用纯 Go 直接实现完整的现代通知特性。
- 业务端可能高频更新同一任务状态，若无替换机制会导致桌面通知栏被刷屏。

## 2. 技术决策与分级降级
1. **Linux D-Bus `replacesId` 原位更新与内存上限**：
   - 基于 `godbus/dbus/v5` 直调 `org.freedesktop.Notifications.Notify`。
   - 内部维护业务 ID 到 D-Bus uint32 ID 映射，相同 ID 再次送达时传入 `replacesId` 实现原位平滑刷新，杜绝通知轰炸。映射表施加最大容量上限（如 512 条），淘汰陈旧条目，杜绝高频长周期运行下的内存泄漏。
2. **Windows 纯 Go Win32 托盘气泡通知与活跃窗口复用**：
   - 动态识别活动托盘消息窗口（`GoGPUSystrayMsg`），复用既有图标句柄向 Explorer 发送 `NIM_MODIFY` 发射通知，彻底杜绝创建独立通知窗口导致的幽灵占位符或现有托盘图标丢失问题。
   - 严格遵照 `urgency` 设置 `dwInfoFlags`：`critical` 级别映射为 `NIIF_ERROR`（0x03），展现系统红色警报角标并触发强警示提示音；`normal`/`low` 级别维持 `NIIF_INFO`（0x01）。
   - 业务端 PNG 图标通过 Go `image/png` 标准库解码转换为 HICON 并应用 `NIIF_USER`；解码失败或格式不支持时回退为默认图标，保证文本正常展示。
3. **macOS 裸二进制降级机制**：
   - 裸可执行文件环境平稳降级为宿主/默认图标，优先保证标题与正文 100% 呈现在通知中心。
4. **图标异常“降级不中断”自愈机制**：
   - `icon` 路径不存在或不可读时，向父进程投递非致命错误 `RESOURCE_NOT_FOUND`，但不中断通知，自动剥离大图标参数弹出文本通知并正常回发 `ack`。
5. **Windows 10/11 通知中心（Action Center）归档机制边界**：
   - 机制约束：Win32 `Shell_NotifyIconW` 在 Windows 10/11 下被微软定义为“瞬时提示（Transient Balloon）”，横幅退场或被点击/关闭后系统直接销毁，不进入 `Win + N` 操作中心历史记录。
   - 准入限制：若需在操作中心留存历史卡片，必须接入 WinRT `Windows.UI.Notifications`，且必须在注册表 `HKCU\Software\Classes\AppUserModelId` 登记元数据或在开始菜单部署带 `System.AppUserModel.ID` 的快捷方式。
   - 架构取舍：`SimpleTrayHost` 作为轻量、免安装、零污染的便携式宿主（Portable Host），维持纯净免注册表设计，不向用户系统注册表注入临时条目，坚持标准轻量托盘气泡通知。
