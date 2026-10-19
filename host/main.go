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

	"github.com/gogpu/systray"

	"simple-tray-host/config"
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

func main() {
	// 1. 在 main() 首行调用 runtime.LockOSThread() 锁定主 OS 线程
	runtime.LockOSThread()

	// 2. 解析命令行参数 --config <path>（支持 -config / --config）
	var configPath string
	flag.StringVar(&configPath, "config", "", "path to JSON configuration file")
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

	// 4. 设置父进程死亡信号守护（Linux 下绑定 PR_SET_PDEATHSIG 与 SIGTERM）
	_ = lifecycle.SetupParentDeathSignal()

	// 5. 实例化标准通信与分发组件
	writer := ipc.NewWriter(os.Stdout)
	notifier := notify.DefaultNotifier()
	dispatcher := notify.NewDispatcher(notifier, writer, func(err ipc.ErrorMsg) {
		_ = writer.Send(err)
	})

	// 6. 实例化托盘菜单引擎并构建原生菜单
	menuEngine := tray.NewMenuEngine(cfg, func(actionID string, checked *bool) {
		_ = writer.Send(ipc.NewClickMsgWithChecked(actionID, checked))
	})
	menu, err := menuEngine.Build()
	if err != nil {
		_ = writer.Send(ipc.NewErrorMsg(ipc.ErrCodeTrayInitFailed, err.Error(), true))
		dispatcher.Close()
		_ = writer.Close()
		os.Exit(1)
	}

	// 7. 实例化系统托盘并加载图标与元数据
	trayIcon := systray.New()
	notify.RegisterTrayHandler(func(msg ipc.NotifyMsg) error {
		trayIcon.ShowNotification(msg.Title, msg.Body)
		return nil
	})
	trayIcon.SetTooltip(cfg.Tooltip)
	trayIcon.SetMenu(menu)
	if cfg.Icon != "" {
		iconPath := cfg.Icon
		if !filepath.IsAbs(iconPath) {
			candidate := filepath.Join(filepath.Dir(configPath), iconPath)
			if _, err := os.Stat(candidate); err == nil {
				iconPath = candidate
			}
		}
		iconBytes, err := os.ReadFile(iconPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "warning: failed to read tray icon %q: %v\n", iconPath, err)
		} else if len(iconBytes) > 0 {
			trayIcon.SetIcon(iconBytes)
		} else {
			fmt.Fprintf(os.Stderr, "warning: tray icon file %q is empty\n", iconPath)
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

	// 9. 展示托盘与握手发射
	trayIcon.Show()
	_ = writer.Send(ipc.NewReadyMsg(os.Getpid()))

	// 10. 启动 stdin 异步监听协程
	reader := ipc.NewReader(
		os.Stdin,
		func(msg ipc.UpdateMsg) {
			err := menuEngine.UpdateItem(msg.ID, msg.Text, msg.Checked, msg.Disabled)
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
