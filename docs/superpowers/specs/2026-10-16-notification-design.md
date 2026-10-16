# simple-tray-host 系统原生通知模块设计规范 (Notification Design Spec)

## 1. 意图与背景 (Intent & Why)

`notification` 模块负责 `simple-tray-host` 在各桌面平台（Linux / Windows / macOS）的原生系统通知（Toast / Balloon / Desktop Notification）分发与生命周期管理。

在传统的跨平台桌面架构中，通知常因强依赖重型 GUI 运行环境或各操作系统版本差异而频繁失效。本模块的核心目标是**在纯 Go 零 CGO 约束下，构建高可靠、自愈降级、原位更新的原生系统通知引擎**，确保父进程无论在何种操作系统平台发起通知，均能获得 100% 的信息送达保障。

---

## 2. 目标、非目标与反目标 (Goals, Non-Goals, Anti-Goals)

### 2.1 目标 (Goals)
1. **纯 Go 零 CGO 跨平台直调**：
   - Linux：复用 `godbus/dbus/v5` 直接对接 D-Bus `org.freedesktop.Notifications` 规范。
   - Windows：调用 Win32 `Shell_NotifyIconW`（`NIF_INFO`），由系统自动升格为操作中心 Toast。
   - macOS：通过 `goffi` Cocoa 桥接或托盘内置通知管道安全派发。
2. **通知原位更新（In-place Replacement）**：在 Linux 等支持原位替换的平台上，复用业务 `id` 关联 `replacesId`，避免多条通知刷屏。
3. **尽力而为（Best-effort）与平稳降级**：大图标（`icon`）、紧急度（`urgency`）与超时（`timeout`）作为扩展字段，遇底层限制或文件异常时自动回退为标准通知，绝不丢弃正文。
4. **异步发射与防阻塞**：通知发送过程完全异步化，不阻塞托盘主事件循环与 IPC 读取。

### 2.2 非目标 (Non-Goals)
1. 不在宿主中实现通知图标下载或本地文件系统缓存管理（缓存由业务端自行维护，宿主只读路径）。
2. 不支持复杂富交互通知（如内嵌输入回复框、多重操作按钮等，严格遵循轻量展示通知）。

### 2.3 反目标 (Anti-Goals / 红线)
1. **严禁因图标失效而丢弃通知**：即使大图标不存在或损坏，标题与正文必须 100% 弹出。
2. **严禁通知阻塞主事件循环**：通知派发可能涉及 D-Bus 通信或 Win32 系统 IPC，禁止同步阻塞 UI 主线程。
3. **严禁宿主越权写缓存**：宿主严格以只读方式打开业务端传来的图标绝对路径。

---

## 3. 跨平台原生通知底层架构 (Platform Architectures)

### 3.1 Linux 架构：D-Bus 原生对接与原位更新
- **通道**：基于 `godbus/dbus/v5` 连接当前用户的 Session Bus (`/org/freedesktop/Notifications`)。
- **接口调用**：
  ```go
  call := obj.Call(
      "org.freedesktop.Notifications.Notify", 0,
      appName,       // "simple-tray-host"
      replacesID,    // uint32，0 表示新建，非 0 表示替换旧通知
      appIcon,       // 图标绝对路径 (PNG) 或系统图标名
      title,         // 标题
      body,          // 正文
      []string{},    // actions (空)
      hints,         // map[string]dbus.Variant{"urgency": byte(urgencyVal)}
      expireTimeout, // int32 毫秒数 (0: 不自动消失, -1: 系统默认)
  )
  ```
- **原位替换映射表与容量淘汰（Bounded Map）**：
  - 宿主在内存维护并发安全的映射表（业务 ID 到 D-Bus uint32 ID），设置固定容量上限（默认 512 条），采用淘汰淘汰策略（如 FIFO / LRU）。
  - 派发成功后记录返回的 D-Bus uint32 ID；下次收到相同业务 `id` 时传入该 ID 作为 `replacesID`，实现通知原地刷新（如进度推进、状态流转），避免系统托盘通知栏被淹没；超量时自动淘汰陈旧条目，防范长周期高频通知引发的无界内存泄漏。

### 3.2 Windows 架构：Win32 `Shell_NotifyIconW` 与现代 Toast 升格
- **通道**：纯 Go 系统调用 `syscall.SyscallN` 直调 `shell32.dll` 中的 `Shell_NotifyIconW`。
- **现代 Toast 自动升格**：
  - 宿主复用托盘图标句柄配置 `NOTIFYICONDATAW`，开启 `NIF_INFO`。
  - Windows 10 与 11 的系统 Shell 引擎会自动将 `NIF_INFO` 原生气泡包装为右下角现代操作中心（Action Center）的 Toast 原生卡片，无需复杂的 WinRT AUMID 快捷方式注册。
- **大图标支持与降级**：
  - Windows 原生 `LoadImageW` 仅支持 `.ico` / `.bmp`，针对业务端常用的 `.png` 图标路径，宿主利用 Go 标准库 `image/png` 解码并通过 Win32 `CreateIconIndirect` 生成临时 HICON 并开启 `NIIF_USER`；
  - 若文件无效、解码失败或格式不受支持，安全降级使用 `NIIF_INFO` 标准系统图标（省略 `NIIF_USER`），确保标题与正文 100% 弹出展示。

### 3.3 macOS 架构：裸可执行文件环境安全派发
- **通道**：通过 `goffi` 调用系统原生底层管道或回退至 `gogpu/systray` 内置通知。
- **裸二进制降级机制**：
  - macOS 11+ 的 `UNUserNotificationCenter` 强制要求应用程序具有签名 App Bundle（`.app`），独立 CLI 二进制直接调用会报权限或 Bundle 标识缺失。
  - 宿主优先保障通知送达率，大图标（`icon`）在裸二进制场景下自动降级为系统或宿主应用图标，优先确保标题（`title`）和正文（`body`）成功呈现在 macOS 通知中心。

---

## 4. 缓存只读约定与自愈降级机制 (Degradation & Self-Healing)

### 4.1 业务端缓存只读契约
- **职责边界**：业务端负责图标的网络下载、文件生成、尺寸裁剪、本地缓存落盘及生命周期清理。
- **路径约束**：`notify` 消息中的 `icon` 字段必须为本地文件系统的**可访问绝对路径**（推荐 `.png` 格式）。
- **只读保证**：宿主对该路径仅作 `os.Stat` 存在性检查与原生只读加载，绝不写文件、不重命名、不执行清理。

### 4.2 图标异常自愈流转
```
                  收到 notify 请求 (携带 icon 路径)
                                │
                                ▼
                       检查 os.Stat(iconPath)
                                │
                   ┌────────────┴────────────┐
                 [存在]                    [不可读/不存在]
                   │                         │
                   ▼                         ├─▶ 投递非致命告警:
             原生加载大图标                      │   {"type":"error",
                   │                         │    "code":"RESOURCE_NOT_FOUND",
                   │                         │    "fatal":false}
                   │                         │
                   │                         ▼
                   │                   剥离大图标参数
                   │                   (降级为默认应用图标)
                   │                         │
                   └────────────┬────────────┘
                                │
                                ▼
                       调用平台原生接口弹出通知
                                │
                                ▼
                       回发成功的确认消息:
                       {"type": "ack", "ref": "notify", "id": "notif-xxx"}
```

---

## 5. 异步派发与并发治理 (Async Dispatch & Concurrency)

1. **轻量协程发射**：收到 `notify` 消息完成参数解析后，由独立的 worker goroutine 执行原生平台调用，避免网络/D-Bus 延迟阻塞 `stdin` 读取主协程。
2. **快速回执（Ack Pipeline）**：通知指令一旦进入操作系统派发管道，宿主即刻向父进程发送 `ack` 回执，保证父进程端调用的低时延与非阻塞体验。

---

## 6. 构建者技术决策清单 (Builder's Calls)

1. **Urgency 映射表**：
   - `low` -> D-Bus byte 0 / Windows NIIF_INFO
   - `normal` (默认) -> D-Bus byte 1 / Windows NIIF_INFO
   - `critical` -> D-Bus byte 2 / Windows NIIF_WARNING
2. **Timeout 兜底**：若父进程未传 `timeout`，默认设置为 `5000`（5秒）；若传入 `0`，映射为常驻（不自动消失）。
3. **测试闭环**：编写 `notification_test.go`，重点验证：
   - 虚构不存在的图标路径，断言触发 `RESOURCE_NOT_FOUND` 但通知调用与 `ack` 回发依然成功；
   - Linux 环境下验证相同 `id` 连续触发时的 `replacesId` 映射更新；
   - 快速并发 20 条通知派发，断言无协程泄漏与死锁。
