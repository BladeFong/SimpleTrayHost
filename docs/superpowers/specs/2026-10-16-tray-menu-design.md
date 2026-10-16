# simple-tray-host 配置驱动原生托盘与菜单模块设计规范 (Tray Menu Design Spec)

## 1. 意图与背景 (Intent & Why)

`tray_menu` 模块负责 `simple-tray-host` 宿主在桌面平台（Windows / macOS / Linux）的原生系统托盘图标常驻、Tooltip 提示展示、以及静态菜单树的解析与渲染。

在以“后台服务 + 浏览器 Web 控制台”为主的桌面应用中，桌面托盘仅充当轻量的常驻快捷入口，所有的复杂设置、状态监控与表单配置均由 Web 页面承载。托盘菜单的层级关系在配置中完全可穷尽。

本模块的核心目标是**构建 100% 配置驱动、层级导航本地自闭环、只转发叶子动作的原生托盘渲染引擎**。

---

## 2. 目标、非目标与反目标 (Goals, Non-Goals, Anti-Goals)

### 2.1 目标 (Goals)
1. **纯 Go 零 CGO 接入**：基于 `gogpu/systray`，直调各平台底层接口（Win32 / Cocoa / D-Bus SNI）。
2. **本地配置驱动构建**：启动时直接读取本地配置文件（如 `config.json`），一次性完成托盘图标、Tooltip 与菜单树构建。
3. **层级导航本地自闭环**：菜单展开、子菜单层级跳转完全由宿主在本地 UI 线程处理，**绝不向上层父进程发送任何 IPC 导航事件**。
4. **纯粹的叶子动作触发**：仅当用户点击了叶子业务动作项时，才向父进程输出一条 `click` 事件。
5. **ID 全局唯一性预检**：配置文件解析时，深度遍历确保所有叶子动作的 `id` 全局唯一，防范配置错误。

### 2.2 非目标 (Non-Goals)
1. 不支持在运行期通过 stdin 频繁传输动态菜单 AST 或局部 `patch` 指令（菜单全静态化）。
2. 不在托盘菜单内构建复杂的动态状态切换开关（复杂状态一律交由 Web 管理页）。

### 2.3 反目标 (Anti-Goals / 红线)
1. **严禁将菜单层级展开/切换上报给父进程**：子菜单导航纯属本地行为，杜绝多余 IPC 噪音。
2. **严禁在托盘内复制 Web 控制台功能**：保持托盘菜单极简，不做冗余菜单。
3. **严禁跨线程操作 UI 句柄**：所有菜单构建与回调必须绑定在 OS 主事件循环。

---

## 3. 配置文件规范 (`config.json`)

宿主通过命令行参数 `--config <path>` 加载配置（或默认从当前目录 / resources 查找）：

```json
{
  "icon": "icons/icon.png",
  "tooltip": "Simple Tray Host",
  "menu": [
    {
      "text": "打开控制台",
      "url": "http://127.0.0.1:8080"
    },
    {
      "text": null
    },
    {
      "text": "设置与选项",
      "submenu": [
        {
          "text": "在线文档",
          "url": "https://example.com/docs"
        },
        {
          "id": "check-update",
          "text": "检查更新"
        }
      ]
    },
    {
      "text": null
    },
    {
      "id": "restart-service",
      "text": "重启后台服务"
    },
    {
      "id": "exit-app",
      "text": "退出"
    }
  ]
}
```

### 字段规范
- **`icon`**：相对资源路径或绝对路径。
- **`tooltip`**：鼠标悬停在托盘图标上时的提示文本。
- **`menu`** 数组元素属性与类型：
  1. **内置 URL 动作项（Browser Action）**：具备 `text` 与 `url`。用户点击后由托盘宿主直接调用系统默认浏览器打开该网页，**本地直接自闭环完成，绝不上报任何 IPC 事件**。
  2. **业务动作项（IPC Action Item）**：具备 `id` 与 `text`（且无 `url`）。用户点击后向父进程上报 `{"type":"click", "id":"..."}`。
  3. **子菜单容器项（Submenu Item）**：具备 `text` 与 `submenu` 数组。用户点击时由系统原生展开子菜单，**本地自闭环处理，不上报任何 IPC 事件**。
  4. **分割线（Separator）**：`{"text": null}`。
  5. **禁用状态项（`disabled`）**：动作项可配置可选的 `"disabled": true` 属性，此时菜单项以置灰禁用状态展示，点击不触发任何跳转或 IPC 事件，常用于常驻展示非交互式状态提示文本（如 `{"text": "服务运行中", "disabled": true}`）。
  6. **勾选状态项（`checked`）**：动作项可配置可选的 `"checked": boolean` 属性（如 `"id": "auto-start", "text": "开机自启", "checked": true`）。声明此字段即为原生复选框菜单项。用户点击时由宿主在本地直接翻转勾选状态并刷新 UI，同时向父进程派发带状态的 `click` 事件（`{"type":"click", "id":"auto-start", "checked":false}`）。

---

## 4. 菜单构建与事件流转架构 (Menu Engine & Event Flow)

```
       [启动: simple-tray-host --config config.json]
                             │
                             ▼
                    读取并解析 config.json
                             │
                  ┌──────────┴──────────┐
               [校验通过]             [校验失败: 语法错误/ID冲突]
                  │                             │
                  ▼                             ▼
       递归构建原生托盘与菜单树          向 stdout 输出 CONFIG_ERROR 致命错误
       (Win32 / Cocoa / D-Bus)                  │
                  │                             ▼
                  ▼                     宿主以 Code 1 退出
       向父进程投递 {"type":"ready"}
                  │
                  ▼
         [进入原生事件循环等待用户交互]
                  │
     ┌────────────┼────────────────────────┬────────────────────────┐
     │            │                        │                        │
用户展开子菜单   用户点击 "打开控制台" (url 项)  用户点击 "开机自启" (勾选项)  收到 update 指令
     │            │                        │                        │
     ▼            ▼                        ▼                        ▼
原生展开子菜单   宿主直接调默认浏览器打开网页     宿主翻转勾选并上报 IPC:      宿主按 ID 查找原生句柄
(本地闭环不上报) (本地直接处理，绝不上报 IPC)     {"type":"click","checked":..}  O(1) 原生更新并回发 ack
```

### 4.1 原生句柄索引与运行期定向属性更新 (Handle Index & Property Updates)
- **句柄索引映射**：宿主构建菜单时，将所有带 `id` 的原生菜单项指针缓存至 `map[string]*systray.MenuItem`。
- **定向属性更新**：收到父进程 `{"type":"update", "id":"...", ...}` 时：
  - `text`：调用 `item.SetTitle(*text)`（更新展示摘要或状态行）；
  - `checked`：调用 `item.Check()` / `item.Uncheck()`（更新复选框勾选标记）；
  - `disabled`：调用 `item.Disable()` / `item.Enable()`（更新置灰可用状态）；
- **回执与容错**：更新成功回发 `{"type":"ack", "ref":"update", "id":"..."}`；若 ID 不存在，回发非致命错误 `{"type":"error", "code":"ITEM_NOT_FOUND", ...}`。

---

## 5. 构建者技术决策清单 (Builder's Calls)

1. **跨平台浏览器拉起实现**：
   - Linux：`exec.Command("xdg-open", url).Start()`
   - macOS：`exec.Command("open", url).Start()`
   - Windows：`exec.Command("cmd", "/c", "start", "", url).Start()`（避免 `rundll32 url.dll,FileProtocolHandler` 的参数转义脆弱性与注入隐患；前置空标题 `""` 防止 URL 被 `cmd start` 误识别为窗口 Title）
   - 均采用异步非阻塞启动（`Start()`），绝不阻塞主事件循环。
2. **唯一性校验**：解析 `config.json` 时，深度优先递归收集所有带 `id` 的业务动作项，若检测到重复立即终止，上报 `CONFIG_ERROR` 并退出。
3. **句柄并发安全与 UI 线程调度**：`UpdateItem` 内部在主 UI 线程或通过底层安全方式调用 systray 原生方法，句柄映射表以互斥锁保护并发读写。
4. **图标加载回退**：若配置中的 `icon` 文件不存在，记录日志到 `stderr`，自动回退到各操作系统内置默认图标，确保菜单照常运行。
5. **测试闭环**：编写 `tray_menu_test.go`，测试多层子菜单解析、`url` 项直接拉起浏览器逻辑（使用 mock runner）、勾选型菜单本地翻转与带参事件触发、`UpdateItem` 定向属性变更。
