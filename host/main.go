package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/gogpu/systray"

	"simple-tray-host/config"
	"simple-tray-host/i18n"
	"simple-tray-host/ipc"
	"simple-tray-host/lifecycle"
	"simple-tray-host/notify"
	"simple-tray-host/tray"
)

func sendFatalDirect(msg ipc.ErrorMsg) {
	data, err := json.Marshal(msg)
	if err == nil {
		data = append(data, '\n')
		_, _ = os.Stdout.Write(data)
	}
	os.Exit(1)
}

// trayState 持有托盘运行期可热替换的菜单引擎与当前生效 locale。
//
// 并发模型（setLocale 热切换的正确性基础）：
//   - stdin reader 协程串行处理消息，是 engine/locale 的唯一写方（setLocale
//     重建替换）与读方（update 派发），重建与派发天然互斥；
//   - 托盘点击回调运行在主线程，闭包自持所属引擎的引用，不经过本结构——
//     替换后被用户点到的旧菜单项回调安全落地（引擎与其句柄索引被闭包保活），
//     旧原生菜单句柄则交由库在 SetMenu 替换时销毁；
//   - mu 仍对指针交换与派发做互斥保护，作为同协程顺序处理之外的显式防线，
//     杜绝未来并发化时出现半新半旧菜单的竞态。
type trayState struct {
	mu     sync.Mutex
	engine *tray.MenuEngine // 当前生效引擎；update 消息始终派发给该引擎
	locale string           // 归一化后的当前生效 locale；未启用 i18n 块时恒为空串
}

// UpdateItem 将定向更新派发给当前生效引擎（与 setLocale 重建互斥）。
func (s *trayState) UpdateItem(id string, text *string, checked, disabled *bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.engine.UpdateItem(id, text, checked, disabled)
}

// Swap 原子替换当前引擎与生效 locale；须在新菜单已交给托盘库之后调用，
// 此后 update 消息按菜单项 ID 继续命中新引擎。
func (s *trayState) Swap(engine *tray.MenuEngine, locale string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.engine = engine
	s.locale = locale
}

// Locale 返回当前生效 locale（归一化形式；未启用 i18n 块时为空串）。
func (s *trayState) Locale() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.locale
}

// TriggerLeftClick 经当前生效引擎执行托盘图标左键单击响应；
// setLocale 原子替换引擎后，左键自动路由到新引擎。
func (s *trayState) TriggerLeftClick() {
	s.mu.Lock()
	engine := s.engine
	s.mu.Unlock()
	if engine != nil {
		engine.TriggerLeftClick()
	}
}

// resolveIconPath 解析配置中的图标路径：绝对路径原样返回，相对路径优先基于配置文件所在目录寻址。
func resolveIconPath(configPath, iconPath string) string {
	if filepath.IsAbs(iconPath) {
		return iconPath
	}
	candidate := filepath.Join(filepath.Dir(configPath), iconPath)
	if _, err := os.Stat(candidate); err == nil {
		return candidate
	}
	return iconPath
}

// resolveAppName 返回通知来源名：优先使用定稿后的 cfg.Tooltip，空串时回退 DefaultAppName。
func resolveAppName(tooltip string) string {
	if trimmed := strings.TrimSpace(tooltip); trimmed != "" {
		return trimmed
	}
	return notify.DefaultAppName
}

// loadIconBytes 读取图标文件内容；读取失败或文件为空时输出 stderr 警告并返回错误，由调用方决定是否上报父进程。
func loadIconBytes(kind, configPath, iconPath string) ([]byte, error) {
	resolved := resolveIconPath(configPath, iconPath)
	data, err := os.ReadFile(resolved)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: failed to read %s %q: %v\n", kind, resolved, err)
		return nil, fmt.Errorf("failed to read %s %q: %w", kind, resolved, err)
	}
	if len(data) == 0 {
		fmt.Fprintf(os.Stderr, "warning: %s file %q is empty\n", kind, resolved)
		return nil, fmt.Errorf("%s file %q is empty", kind, resolved)
	}
	return data, nil
}

func main() {
	// 1. 在 main() 首行调用 runtime.LockOSThread() 锁定主 OS 线程
	runtime.LockOSThread()

	// 2. 解析命令行参数 --config <path>（支持 -config / --config）
	//    可选 --locale <BCP47>：显式指定托盘菜单语言，优先级高于
	//    config i18n.locale（宿主不自动探测系统语言，仅对启用 i18n 块的配置生效）
	var configPath string
	var localeFlag string
	var aumidFlag string
	flag.StringVar(&configPath, "config", "", "path to JSON configuration file")
	flag.StringVar(&localeFlag, "locale", "", "override UI language tag (BCP47, e.g. zh-CN) for i18n-enabled configs")
	flag.StringVar(&aumidFlag, "aumid", "", "optional Windows AppUserModelID for WinRT toast notifications (Windows only)")
	flag.Parse()

	// 编译期条件分支：若带有 demo 构建标签且无参运行，则启动内置测试预览
	if handleDemoBuild(configPath) {
		return
	}

	if strings.TrimSpace(configPath) == "" {
		sendFatalDirect(ipc.NewErrorMsg(ipc.ErrCodeConfigError, "missing required --config parameter", true))
	}

	// 3. 配置加载与语义校验
	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		sendFatalDirect(ipc.NewErrorMsg(ipc.ErrCodeConfigError, err.Error(), true))
	}
	if err := config.ValidateConfig(cfg); err != nil {
		sendFatalDirect(ipc.NewErrorMsg(ipc.ErrCodeConfigError, err.Error(), true))
	}

	// 3.5 启动期 i18n 文案定稿：构建持有「原始 config 树 + 资源目录内存快照」的
	//     解析器并定稿（依据 --locale / config i18n.locale 的优先级，宿主不探测系统语言），
	//     交出定稿副本给后续菜单构建与托盘设置；该 resolver 实例同时供运行期
	//     setLocale 热切换复用（Switch 全程内存重解析，不触盘）。
	//     未配置 i18n 块时 StartupResolve 原样透传，行为与既往完全一致
	localeResolver := i18n.NewResolver(cfg, configPath)
	cfg = localeResolver.StartupResolve(localeFlag)

	// 4. 设置父进程死亡信号守护（Linux 下绑定 PR_SET_PDEATHSIG 与 SIGTERM）
	_ = lifecycle.SetupParentDeathSignal()

	// 5. 实例化标准通信与分发组件
	writer := ipc.NewWriter(os.Stdout)
	notifier := notify.DefaultNotifier(aumidFlag)
	appName := resolveAppName(cfg.Tooltip)
	if setter, ok := notifier.(notify.AppNameSetter); ok {
		setter.SetAppName(appName)
	}
	dispatcher := notify.NewDispatcher(notifier, writer, func(err ipc.ErrorMsg) {
		_ = writer.Send(err)
	})

	// 6. 实例化托盘菜单引擎并构建原生菜单。
	//    点击回调与菜单项图标加载器提取为共享闭包：setLocale 热切换重建的新引擎复用。
	//    图标加载失败不阻塞启动；错误先收集，待 ready 之后上报，保证 ready 始终是首条消息。
	onClick := func(actionID string, checked *bool) {
		_ = writer.Send(ipc.NewClickMsgWithChecked(actionID, checked))
	}
	var iconErrors []ipc.ErrorMsg
	collectMenuIconLoader := func(dst *[]ipc.ErrorMsg) func(string) ([]byte, error) {
		return func(iconPath string) ([]byte, error) {
			data, err := loadIconBytes("menu item icon", configPath, iconPath)
			if err != nil {
				*dst = append(*dst, ipc.NewErrorMsg(ipc.ErrCodeResourceNotFound, err.Error(), false))
				return nil, err
			}
			return data, nil
		}
	}
	menuEngine := tray.NewMenuEngine(cfg, onClick)
	menuEngine.SetIconLoader(collectMenuIconLoader(&iconErrors))
	menu, err := menuEngine.Build()
	if err != nil {
		_ = writer.Send(ipc.NewErrorMsg(ipc.ErrCodeTrayInitFailed, err.Error(), true))
		dispatcher.Close()
		_ = writer.Close()
		os.Exit(1)
	}

	// 6.5 托盘运行期可替换状态：初始引擎 + 启动期定稿实际生效的 locale
	//     （未启用 i18n 块或资源目录软降级时为空串，setLocale 走 no-op / 报错语义）
	state := &trayState{engine: menuEngine, locale: localeResolver.StartupLocale()}

	// 7. 实例化系统托盘并加载图标与元数据
	notify.RegisterTrayExternalID(appName)
	trayIcon, err := systray.New(&systray.Options{ID: appName})
	if err != nil {
		_ = writer.Send(ipc.NewErrorMsg(ipc.ErrCodeTrayInitFailed, err.Error(), true))
		dispatcher.Close()
		_ = writer.Close()
		os.Exit(1)
	}
	trayIcon.SetAppName(appName)
	// 左键单击响应：Windows/Linux 由底层库 OnClick 触发；macOS 挂载菜单后
	// 左键由系统直接展开菜单（OnClick 不触发），行为保持系统默认
	trayIcon.OnClick(func() {
		state.TriggerLeftClick()
	})
	notify.RegisterTrayHandler(func(msg ipc.NotifyMsg) error {
		trayIcon.ShowNotification(msg.Title, msg.Body)
		return nil
	})
	trayIcon.SetTooltip(cfg.Tooltip)
	trayIcon.SetMenu(menu)

	// 顶层托盘图标加载失败同样不阻塞启动，合并到 iconErrors 中于 ready 之后上报
	if cfg.Icon != "" {
		iconBytes, err := loadIconBytes("tray icon", configPath, cfg.Icon)
		if err != nil {
			iconErrors = append(iconErrors, ipc.NewErrorMsg(ipc.ErrCodeResourceNotFound, err.Error(), false))
		} else if cfg.Template && runtime.GOOS == "darwin" {
			// macOS 模板图：单色素材由系统按当前菜单栏明暗自动渲染，无需第二张变体
			trayIcon.SetTemplateIcon(iconBytes)
		} else {
			trayIcon.SetIcon(iconBytes)
		}
	}
	if cfg.IconDark != "" && runtime.GOOS == "windows" {
		// Windows 暗色主题变体：库内监听 WM_SETTINGCHANGE，系统主题切换时自动生效
		iconBytes, err := loadIconBytes("dark tray icon", configPath, cfg.IconDark)
		if err != nil {
			iconErrors = append(iconErrors, ipc.NewErrorMsg(ipc.ErrCodeResourceNotFound, err.Error(), false))
		} else {
			trayIcon.SetDarkModeIcon(iconBytes)
		}
	}

	// 8. 构建退出守护者与信号监听
	guard := lifecycle.NewExitGuard(
		func() { dispatcher.Close() },
		func() { trayIcon.Remove() },
		func() { _ = writer.Close() },
	)
	stopSig := lifecycle.SetupSignalHandler(func(code int) {
		guard.Exit(code)
	})
	defer stopSig()

	// 9. 展示托盘与握手发射（ready 必须是首条消息，图标错误紧随其后）
	trayIcon.Show()
	_ = writer.Send(ipc.NewReadyMsg(os.Getpid()))
	for _, iconErr := range iconErrors {
		_ = writer.Send(iconErr)
	}

	// 10. 启动 stdin 异步监听协程
	reader := ipc.NewReader(
		os.Stdin,
		func(msg ipc.UpdateMsg) {
			// 经 trayState 派发：setLocale 替换后自动路由到新引擎（ID 结构不变）
			err := state.UpdateItem(msg.ID, msg.Text, msg.Checked, msg.Disabled)
			if err != nil {
				if errors.Is(err, tray.ErrItemNotFound) {
					_ = writer.Send(ipc.NewErrorMsg(ipc.ErrCodeItemNotFound, fmt.Sprintf("item not found: %s", msg.ID), false))
				} else {
					_ = writer.Send(ipc.NewErrorMsg(ipc.ErrCodeInvalidJSON, err.Error(), false))
				}
				return
			}
			_ = writer.Send(ipc.NewAckMsg("update", msg.ID))
		},
		func(msg ipc.NotifyMsg) {
			dispatcher.Post(msg)
		},
		func() {
			guard.Exit(0)
		},
		func(err ipc.ErrorMsg) {
			_ = writer.Send(err)
		},
		func() {
			guard.Exit(0)
		},
	)
	// 运行期语言热切换（必须在 Listen 启动前注册）。处理序（协议语义详见
	// docs/ipc-protocol.md）：
	//  1) 归一化后为空的非法标签（如 "C"）→ 非致命 INVALID_JSON，原菜单保持不变；
	//  2) 与当前生效 locale 相同 → 幂等 no-op + ack（避免无谓的原生菜单销毁重建
	//     造成托盘闪烁）；
	//  3) 未启用 i18n 块 → no-op + ack（无任何语言相关文案可切换）；
	//  4) 目标 locale 资源不可用 → 非致命 RESOURCE_NOT_FOUND，原菜单保持不变；
	//  5) 成功 → 以启动期保留的原始 config 树 + 内存资源目录重解析定稿，构建
	//     新引擎与新菜单，SetTooltip + SetMenu 运行期替换（托盘图标不消失、
	//     进程不重启），原子交换当前引擎后 ack。此前 update 设置的动态属性
	//     （文本覆盖/勾选/禁用）以 config + 资源为准重建，父进程可在收到 ack
	//     后按需重新下发 update。原生替换的平台限制（windows 模态展开竞态窗口 /
	//     darwin 主线程约束）见下方调用处注释。
	reader.SetOnSetLocale(func(msg ipc.SetLocaleMsg) {
		tag := i18n.NormalizeTag(msg.Locale)
		if tag == "" {
			_ = writer.Send(ipc.NewErrorMsg(ipc.ErrCodeInvalidJSON,
				fmt.Sprintf("setLocale locale %q is not a valid BCP47 tag", msg.Locale), false))
			return
		}
		if tag == state.Locale() || !localeResolver.Enabled() {
			_ = writer.Send(ipc.NewAckMsg(ipc.TypeSetLocale, msg.ID))
			return
		}

		resolved, err := localeResolver.Switch(tag)
		if err != nil {
			// ErrLocaleUnavailable：目标 locale 资源不可用，保持原菜单不变
			_ = writer.Send(ipc.NewErrorMsg(ipc.ErrCodeResourceNotFound,
				fmt.Sprintf("setLocale %q: %v", tag, err), false))
			return
		}
		var rebuildIconErrors []ipc.ErrorMsg
		engine := tray.NewMenuEngine(resolved, onClick)
		engine.SetIconLoader(collectMenuIconLoader(&rebuildIconErrors))
		menu, err := engine.Build()
		if err != nil {
			// 定稿源自启动期已校验的原始树，构建失败仅可能是底层托盘异常；
			// 保持原菜单不变，非致命上报
			_ = writer.Send(ipc.NewErrorMsg(ipc.ErrCodeTrayInitFailed,
				fmt.Sprintf("setLocale rebuild failed: %v", err), false))
			return
		}

		// 原生菜单/tooltip 替换（托盘图标本身不消失）。Go 层引擎交换原子且安全
		//（见 trayState 并发模型）；原生层按平台区分：
		//   - linux：SetMenu 走 dbusmenu LayoutUpdated 信号，完全安全；
		//   - windows：库内 DestroyMenu+重建 HMENU——若用户右键菜单正处于模态
		//     展开中收到 setLocale，存在销毁正在显示的 HMENU 的竞态窗口；
		//   - darwin：库内 SendPtr 直接 objc_msgSend（setMenu: 重设），不经主线程
		//     分发，存在 AppKit 主线程约束风险。
		// 后两者为 gogpu/systray v0.3.0 的已知平台限制，宿主无法自建主线程泵绕过，
		// 完整修复待上游库增强；linux 无任何限制。
		trayIcon.SetTooltip(resolved.Tooltip)
		nextAppName := resolveAppName(resolved.Tooltip)
		trayIcon.SetAppName(nextAppName)
		if setter, ok := notifier.(notify.AppNameSetter); ok {
			setter.SetAppName(nextAppName)
		}
		trayIcon.SetMenu(menu)
		state.Swap(engine, tag)

		_ = writer.Send(ipc.NewAckMsg(ipc.TypeSetLocale, msg.ID))
		for _, iconErr := range rebuildIconErrors {
			_ = writer.Send(iconErr)
		}
	})
	go func() {
		_ = reader.Listen()
	}()

	// 11. 进入原生托盘事件主循环
	if err := trayIcon.Run(); err != nil {
		_ = writer.Send(ipc.NewErrorMsg(ipc.ErrCodeTrayInitFailed, fmt.Sprintf("tray event loop failed: %v", err), true))
		guard.Exit(1)
	}
	guard.Exit(0)
}
