# SimpleTrayHost

配置驱动的跨平台轻量原生系统托盘宿主（Pure Go 1.25+, Zero-CGO）。

专为跨平台桌面应用程序（如 Compose Multiplatform / KMP、Rust、Python、Node.js 等）打造的**内部伴生进程（Companion Process）**。宿主通过 `stdio`（标准输入/输出 JSON Lines）与业务主进程通信，业务项目只需在约定目录放入资源并交叉编译，即可随业务应用一体化打包为单一安装包/软件产物。

---

## 核心特性

- **纯 Go 零 CGO**：基于 `gogpu/systray`，直调操作系统底层原生接口（Win32 Shell / macOS Cocoa / Linux D-Bus），无需本地 C 编译器，交叉编译极其简单。
- **极简轻量与极致启动**：静态二进制体积约 5~15 MB，运行期空闲内存占用仅约 10~25 MB，毫秒级冷启动。
- **单入口伴生进程架构**：业务安装包对外仅保留唯一的启动入口，托盘宿主作为内部私有组件随主程序静默拉起，彻底隔离主线程事件循环（杜绝 macOS Cocoa 主线程被 GUI 框架独占引发的双事件循环死锁）。
- **生命周期同生共死（防孤儿）**：宿主严格监听 `stdin` EOF，父进程正常退出或异常闪退时，管道断开宿主毫秒级自动自杀注销托盘；Linux 下内置 `PR_SET_PDEATHSIG` 内核级守护。
- **配置完全驱动**：托盘结构由 `config.json` 静态穷尽定义，避免动态增删节点的脆弱同步；支持动作项、外部 URL 浏览器直调（本地自闭环）、复选框菜单项（本地即时翻转）、分割线与多层子菜单容器。
- **定向属性微调（Update）**：支持父进程在运行期以 $O(1)$ 微调已有菜单项的展示文本/Summary 摘要、勾选状态及置灰状态。
- **Windows 原生体验优化**：
  - **高分屏高清矢量渲染**：内置声明 `PerMonitorV2` DPI 感知，根治高分辨率屏幕（125%、150%、200% 缩放）下上下文菜单字体模糊的通病。
  - **活跃托盘窗口复用**：动态挂接托盘消息窗口，避免多图标幽灵占位；`critical` 级通知准确应用 `NIIF_ERROR` 警报角标与强警示音效。

---

## 架构拓扑

```
┌─────────────────────────────────────────────────────────────┐
│ 业务主进程（Compose Multiplatform / Rust / Python / ...）   │
│                                                             │
│ 1. 业务主界面运行在主线程                                   │
│ 2. 启动时在后台静默拉起自带的伴生宿主 simple-tray-host        │
│ 3. 监听 stdout 接收握手与用户点击事件                       │
│ 4. 向 stdin 发送桌面通知指令或微调属性                      │
└──────────────────────────────┬──────────────────────────────┘
                               │ 进程管道 stdio (JSON Lines)
┌──────────────────────────────▼──────────────────────────────┐
│ 托盘伴生宿主进程（SimpleTrayHost - 独立 OS 线程事件循环）   │
│                                                             │
│ 1. 独占原生 OS 线程泵：Win32 / Cocoa / D-Bus                │
│ 2. 托盘图标驻留系统通知区，解析本地 config.json 渲染菜单树  │
│ 3. 用户点击 URL 项：本地直接调起默认浏览器打开（不上报）    │
│ 4. 用户点击动作项：向 stdout 写入 click 事件               │
│ 5. 收到父进程 notify：发射系统原生桌面通知并回复 ack        │
│ 6. 父进程退出/管道断开：毫秒级自动退出并注销托盘图标       │
└─────────────────────────────────────────────────────────────┘
```

---

## 目录约定

业务项目在使用本项目时，资源与代码目录约定如下：

```
simple-tray-host/
├── host/                     # Go 宿主核心源码（编译入口）
├── resources/                # 业务端定制资源约定存放目录
│   ├── common/               # 跨平台通用配置与图标
│   │   ├── config.json       # 托盘菜单结构定义
│   │   ├── config.schema.json# JSON Schema 验证规范
│   │   ├── icon.png          # 通用托盘图标（明色主题）
│   │   ├── icon-dark.png     # Windows 暗色主题变体（可选）
│   │   └── i18n/             # 多语言资源目录（可选，<BCP47>.json 每语言一文件）
│   └── <platform>/           # 平台特定格式图标（如 windows/、darwin/、linux/）
├── bin/                      # 本地编译产物目录
└── docs/                     # 架构设计与详细协议规范
```

---

## 业务项目集成指南

业务项目集成 `SimpleTrayHost`，无需手动来回复制文件，推荐使用以下自动化工程配置：

### 方式一：Git Submodule（源码级受控，推荐）

将本项目作为子模块纳入业务工程中，适合需要将资源与 Go 宿主一起交叉编译打包的场景：

```bash
# 在业务项目根目录下添加子模块
git submodule add https://github.com/your-org/simple-tray-host.git vendor/simple-tray-host
```

在团队协作或 CI/CD 构建机器上，克隆业务项目时加上 `--recursive` 参数即可全自动拉取：
```bash
git clone --recursive <业务项目仓库URL>
# 或在已有工程中同步：
git submodule update --init --recursive
```

### 方式二：构建脚本自动拉取指定版本源码

业务项目的构建脚本（如 Gradle / Make / Shell）可在编译打包阶段自动拉取指定 Release Tag 的源码包并解压：

```bash
# 自动拉取示例（Linux/macOS Shell 或 Gradle Exec 任务）
VERSION="v1.0.0"
TARGET_DIR="build/vendor/simple-tray-host"

if [ ! -d "$TARGET_DIR" ]; then
    mkdir -p "$TARGET_DIR"
    curl -sSL "https://github.com/your-org/simple-tray-host/archive/refs/tags/${VERSION}.tar.gz" | tar -xz --strip-components=1 -C "$TARGET_DIR"
fi
```

### 方式三：直接获取预编译二进制（业务构建机无需安装 Go）

若业务端构建机器未安装 Go 编译器，构建脚本可在打包前直接从 GitHub Releases 下载目标平台预编译好的单二进制文件，直接放置在安装包的私有打包资产目录中。

---

## 资源配置契约（`config.json`）

业务项目将定制的菜单配置文件放置在 `resources/common/config.json`：

```json
{
  "icon": "resources/common/icon.png",
  "tooltip": "MyApp 后台服务",
  "menu": [
    {
      "text": "打开 Web 控制台",
      "url": "http://127.0.0.1:8080"
    },
    {
      "text": null
    },
    {
      "text": "选项与设置",
      "submenu": [
        {
          "id": "action-autostart",
          "text": "开机自启动",
          "checked": true
        },
        {
          "text": "在线文档",
          "url": "https://example.com/docs"
        }
      ]
    },
    {
      "text": null
    },
    {
      "id": "action-status",
      "text": "状态：运行中",
      "disabled": true
    },
    {
      "id": "action-exit",
      "text": "退出应用"
    }
  ]
}
```

### 菜单项类型规范

| 菜单项类型 | 关键字段 | 行为与特性 |
| :--- | :--- | :--- |
| **外部 URL 跳转项** | `text`, `url` | 用户点击后，宿主**本地直接非阻塞调起系统默认浏览器**打开该 URL，**不上报任何 IPC 事件**。 |
| **复选框动作项** | `id`, `text`, `checked: bool` | 原生复选标记。用户点击时宿主**在本地即时翻转勾选状态并刷新 UI**，同时向 stdout 发送携带最新 `checked` 布尔值的 `click` 事件。 |
| **普通动作项** | `id`, `text` | 普通可点击菜单项。用户点击时向 stdout 发送对应 `id` 的 `click` 事件。 |
| **状态置灰项** | `disabled: true` | 原生置灰不可点击，常用于展示状态摘要（如版本号、端口号），可通过 `update` 动态微调。 |
| **分割线** | `"text": null` | 原生菜单分割线。 |
| **子菜单容器** | `text`, `submenu: [...]` | 原生折叠展开子菜单，展开/折叠由 OS 本地消化，**不上报任何 IPC 事件**。 |

> 完整 JSON 校验规则参见 [`resources/common/config.schema.json`](resources/common/config.schema.json)。

### 图标格式与明暗主题适配

| 字段 | 说明 |
| :--- | :--- |
| `icon` | 必填。**仅支持 PNG**（ICO 不可用），建议提供 ≥64×64 高清源图，Windows/macOS 会自动降采样适配高分屏。 |
| `iconDark` | 可选。Windows 暗色主题变体，设置后系统主题切换时自动切换图标；其他平台忽略。 |
| `template` | 可选布尔。声明素材为单色模板风格：macOS 上宿主将其作为模板图应用，系统自动按菜单栏明暗渲染，**一张图同时适配明暗两套主题**；其他平台无行为差异。 |

推荐做法：将 `icon` 设计为黑色单色字形（透明背景）、`iconDark` 为同一字形的白色版本——此时 macOS 仅凭 `icon` + `"template": true` 即可双主题自适应，Windows 使用两张图自动切换，Linux 使用 `icon`，两个文件覆盖全部平台。图标文件缺失或为空时宿主不阻塞启动，在 `ready` 之后上报非致命 `RESOURCE_NOT_FOUND` 错误并在 stderr 记录警告。

### 多语言（i18n）启动期文案解析

托盘菜单与 tooltip 默认跟随系统语言展示，适用于有应用内语言设置需要显式覆盖的场景。在 `config.json` 顶层新增 `i18n` 块即可启用：

```json
{
  "icon": "icon.png",
  "i18n": {
    "dir": "i18n",
    "default": "en-US"
  },
  "tooltip": "Simple Tray Host",
  "menu": [
    { "text": "打开控制台", "url": "http://127.0.0.1:8080" },
    { "text": null },
    { "id": "exit-app", "text": "退出应用" }
  ]
}
```

启用规则：

- **key 约定**：启用后菜单项 `text` 与顶层 `tooltip` 的值视为翻译 key，到选中语言的资源文件中查表替换；`update` 消息由父进程下发最终文案，不参与 i18n 解析。
- **资源目录**：`i18n.dir`（缺省 `"i18n"`）指定多语言资源目录，相对路径基于配置文件所在目录寻址；每语言一个 `<BCP47>.json` 文件（如 `zh-CN.json`、`en-US.json`），内容为扁平的 key → 文案 map。
- **语言决策优先级**：`--locale <tag>` 启动参数 > config `i18n.locale` 显式指定 > 系统语言自动探测。未配置 `i18n` 块时全部内联文本直用，行为与既往完全一致（向后兼容）。
- **回退链**：选中 locale 精确匹配 → 仅语言主标签匹配（如 `zh-CN` 缺文件时取目录中 `zh-*` 任一）→ 默认 locale（`i18n.default`）→ 原文兜底（key 查不到就用 text 原值，未翻译项不会显示异常）。
- **系统语言探测（纯 Go 零 CGO）**：Linux 读 `LC_ALL` / `LC_MESSAGES` / `LANG`；Windows 调用 `GetUserPreferredUILanguages`；macOS 读取全局 `AppleLocale`。探测失败静默回退默认 locale。
- **软降级**：资源目录缺失或全部不可用时宿主照常启动并使用配置原文，仅在 stderr 记录警告。

`resources/common/i18n/` 内置 zh-CN、zh-TW、en-US、ja-JP 四份示例资源，与示例 `config.json` 的菜单项一一对应，可直接作为业务侧多语言资源的模板。

---

## 编译打包与单入口组装流水线

### 1. 交叉编译目标平台二进制

在编译阶段，通过纯 Go 零 CGO 一行命令产出目标平台宿主二进制：

```bash
# Windows x64
GOOS=windows GOARCH=amd64 go build -o bin/simple-tray-host.exe ./host

# Linux x64
GOOS=linux GOARCH=amd64 go build -o bin/simple-tray-host ./host

# macOS Apple Silicon (M系列)
GOOS=darwin GOARCH=arm64 go build -o bin/simple-tray-host ./host

# macOS Intel
GOOS=darwin GOARCH=amd64 go build -o bin/simple-tray-host ./host
```

### 2. 组装进单一安装包（以 Windows Inno Setup / 单一解压包为例）

打包工具在生成最终发行版时，将编译好的 `simple-tray-host.exe` 和资源文件放置在业务主程序的私有子目录中（例如 `app/runtime/`）：

- **安装包仅生成一个快捷方式**：指向业务主程序（如 `MyApp.exe`）；
- 宿主程序静默放置在私有目录中，终端用户不会直接双击宿主，也不会感知其独立存在。

---

## 业务主程序运行时集成示例

### 运行时生命周期与静默拉起规范

1. **后台静默拉起**：父进程在启动子进程时，Windows 平台设置 `CREATE_NO_WINDOW`（或无控制台窗口标志），避免弹出黑色命令行窗口。
2. **握手等待**：启动后等待读取宿主 stdout 的首行 `ready` 握手消息（包含宿主 PID 与协议版本）。
3. **同生共死**：保持 `stdin` 管道开启；若父进程退出，关闭 `stdin` 管道即可触发宿主毫秒级优雅退出。
4. **语言跟随（可选）**：若业务存在应用内语言设置，可在拉起时附加 `--locale <tag>`（如 `--locale zh-TW`）显式指定托盘菜单语言，优先级高于 config 与系统探测（详见 i18n 章节）。

### Kotlin (Compose Multiplatform / JVM) 示例

```kotlin
import java.io.BufferedReader
import java.io.InputStreamReader
import java.io.OutputStreamWriter
import java.nio.charset.StandardCharsets

class TrayCompanion(private val hostBinaryPath: String, private val configPath: String) {
    private var process: Process? = null
    private var writer: OutputStreamWriter? = null

    fun start(onClick: (actionId: String, checked: Boolean?) -> Unit) {
        val processBuilder = ProcessBuilder(hostBinaryPath, "--config", configPath)
        processBuilder.redirectError(ProcessBuilder.Redirect.INHERIT)
        val p = processBuilder.start()
        process = p
        writer = OutputStreamWriter(p.outputStream, StandardCharsets.UTF_8)

        // 异步读取宿主事件流
        Thread {
            val reader = BufferedReader(InputStreamReader(p.inputStream, StandardCharsets.UTF_8))
            var line: String?
            while (reader.readLine().also { line = it } != null) {
                val json = line ?: continue
                if (json.contains("\"type\":\"ready\"")) {
                    println("托盘宿主就绪: $json")
                } else if (json.contains("\"type\":\"click\"")) {
                    // 解析 actionId 与 checked 状态并派发给业务逻辑
                    // {"type":"click","id":"action-autostart","checked":true}
                }
            }
        }.apply { isDaemon = true; start() }
    }

    // 业务端下发桌面通知（支持传入业务端本地大图标路径与紧急级别）
    fun sendNotification(id: String, title: String, body: String, iconPath: String? = null, critical: Boolean = false) {
        val urgency = if (critical) "critical" else "normal"
        val iconJson = if (iconPath != null) ",\"icon\":\"$iconPath\"" else ""
        val payload = """{"type":"notify","id":"$id","title":"$title","body":"$body","urgency":"$urgency"$iconJson}"""
        writer?.write(payload + "\n")
        writer?.flush()
    }

    // 微调菜单项属性（文本/勾选/可用）
    fun updateItem(id: String, text: String? = null, checked: Boolean? = null, disabled: Boolean? = null) {
        val textJson = if (text != null) ",\"text\":\"$text\"" else ""
        val checkedJson = if (checked != null) ",\"checked\":$checked" else ""
        val disabledJson = if (disabled != null) ",\"disabled\":$disabled" else ""
        val payload = """{"type":"update","id":"$id"$textJson$checkedJson$disabledJson}"""
        writer?.write(payload + "\n")
        writer?.flush()
    }

    // 退出托盘
    fun stop() {
        try {
            writer?.write("{\"type\":\"shutdown\"}\n")
            writer?.flush()
            process?.waitFor()
        } catch (_: Exception) {
            process?.destroy()
        }
    }
}
```

---

## IPC 通信协议速查

所有消息均为标准的单行紧凑 JSON，以换行符 `\n` 结尾：

| 方向 | 消息类型 (`type`) | 消息载荷示例 | 说明 |
| :--- | :--- | :--- | :--- |
| **宿主 → 父进程** | `ready` | `{"type":"ready","pid":12345,"protocol":1}` | 宿主完成初始化并成功创建托盘后发出的首条就绪握手。 |
| **宿主 → 父进程** | `click` | `{"type":"click","id":"action-autostart","checked":true}` | 用户点击普通菜单项或复选框项（普通项无 checked 字段）。 |
| **父进程 → 宿主** | `notify` | `{"type":"notify","id":"n1","title":"通知标题","body":"内容","urgency":"critical","timeout":5000}` | 触发系统桌面通知，宿主接收后回发 `ack`。 |
| **父进程 → 宿主** | `update` | `{"type":"update","id":"action-status","text":"状态：空闲中","disabled":true}` | $O(1)$ 微调已有菜单项的展示属性，宿主微调后回发 `ack`。 |
| **宿主 → 父进程** | `ack` | `{"type":"ack","ref":"notify","id":"n1"}` | 对 `notify` 或 `update` 指令的执行成功回执。 |
| **父进程 → 宿主** | `shutdown` | `{"type":"shutdown"}` | 请求宿主优雅注销托盘图标并退出进程。 |
| **双向 / 异常** | `error` | `{"type":"error","code":"CONFIG_ERROR","message":"...","fatal":true}` | 错误报文（区分致命与非致命自愈错误）。 |

> 详细协议帧解析、字段约束与错误码清单参见 [`docs/ipc-protocol.md`](docs/ipc-protocol.md)。

---

## 本地交互调试预览模式（Demo Mode）

为了方便开发者在没有父进程接入的情况下独立检验托盘菜单渲染、高分屏显示和桌面通知：

```bash
# 带有 demo 标签编译预览版（内嵌内置测试数据与模拟父进程交互器）
cd host && go build -tags demo -o ../bin/simple-tray-preview.exe .

# 双击 bin/run-preview.bat 即可在 Windows 上直接进行可视化调试
```

正式生产编译（不加 `-tags demo`）将自动剔除所有调试代码与内嵌测试数据，确保生产产物 100% 纯净。

---

## 许可证与致谢

- **开源许可证**：MIT License。
- **核心依赖致谢**：感谢 [`gogpu/systray`](https://github.com/gogpu/systray) 提供的卓越纯 Go 零 CGO 跨平台原生托盘实现。
