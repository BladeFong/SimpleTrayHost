//go:build demo

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gogpu/systray"

	"simple-tray-host/config"
	"simple-tray-host/i18n"
	"simple-tray-host/ipc"
	"simple-tray-host/lifecycle"
	"simple-tray-host/notify"
	"simple-tray-host/tray"
)

func logDebug(msg string) {
	exePath, err := os.Executable()
	dir := "."
	if err == nil {
		dir = filepath.Dir(exePath)
	}
	logPath := filepath.Join(dir, "preview_debug.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0666)
	if err == nil {
		fmt.Fprintf(f, "[%s] %s\n", time.Now().Format("15:04:05.000"), msg)
		_ = f.Close()
	}
	fmt.Println(msg)
}

// handleDemoBuild is compiled ONLY when -tags demo is specified at build time.
// If the user runs the test build without --config (e.g. by double-clicking in Explorer),
// it automatically boots the demo with embedded test data and a mock parent process.
func handleDemoBuild(configPath string) bool {
	logDebug("handleDemoBuild called with configPath: " + configPath)
	if strings.TrimSpace(configPath) == "" {
		logDebug("no configPath, starting runDemo()...")
		runDemo()
		return true
	}
	logDebug("configPath provided, bypassing demo")
	return false
}

const defaultDemoConfigJSON = `{
  "icon": "embedded:demo.png",
  "tooltip": "SimpleTrayHost 调试预览 (Win11)",
  "menu": [
    {
      "text": "打开 GitHub 仓库",
      "url": "https://github.com"
    },
    {
      "text": null
    },
    {
      "id": "action-notify-normal",
      "text": "🔔 发送普通通知 (5s)"
    },
    {
      "id": "action-notify-critical",
      "text": "🚨 发送紧急常驻通知 (Critical)"
    },
    {
      "id": "action-toggle-feature",
      "text": "开机自启动特性 (复选框)",
      "checked": true
    },
    {
      "text": "高级控制",
      "submenu": [
        {
          "id": "action-update-title",
          "text": "微调自身标题文本"
        },
        {
          "id": "action-count-notify",
          "text": "原位刷新通知计数"
        }
      ]
    },
    {
      "text": null
    },
    {
      "id": "action-exit",
      "text": "退出应用"
    }
  ]
}`

// defaultDemoIconPNG generates a crisp 32x32 RGBA PNG icon in memory.
func defaultDemoIconPNG() []byte {
	const size = 32
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	cx, cy, r := 16.0, 16.0, 14.0
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx := float64(x) + 0.5 - cx
			dy := float64(y) + 0.5 - cy
			dist := math.Sqrt(dx*dx + dy*dy)
			if dist <= r {
				if dist <= 5.0 {
					img.Set(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
				} else {
					img.Set(x, y, color.RGBA{R: 30, G: 144, B: 255, A: 255})
				}
			} else {
				img.Set(x, y, color.RGBA{R: 0, G: 0, B: 0, A: 0})
			}
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func runDemo() {
	defer func() {
		if r := recover(); r != nil {
			logDebug(fmt.Sprintf("PANIC in runDemo: %v", r))
		}
	}()

	var cfg config.Config
	if err := json.Unmarshal([]byte(defaultDemoConfigJSON), &cfg); err != nil {
		logDebug(fmt.Sprintf("failed to parse embedded demo config: %v", err))
		os.Exit(1)
	}
	logDebug("demo config unmarshaled successfully")

	if err := config.ValidateConfig(&cfg); err != nil {
		logDebug(fmt.Sprintf("failed to validate embedded demo config: %v", err))
		os.Exit(1)
	}
	logDebug("demo config validated successfully")

	_ = lifecycle.SetupParentDeathSignal()

	// In-memory pipes for demo IPC
	hostInR, hostInW := io.Pipe()
	hostOutR, hostOutW := io.Pipe()

	writer := ipc.NewWriter(hostOutW)
	notifier := notify.DefaultNotifier()
	dispatcher := notify.NewDispatcher(notifier, writer, func(err ipc.ErrorMsg) {
		logDebug(fmt.Sprintf("dispatcher error: %v", err))
		_ = writer.Send(err)
	})

	menuEngine := tray.NewMenuEngine(&cfg, func(actionID string, checked *bool) {
		logDebug(fmt.Sprintf("menuEngine click callback: actionID=%s, checked=%v", actionID, checked))
		_ = writer.Send(ipc.NewClickMsgWithChecked(actionID, checked))
	})
	menu, err := menuEngine.Build()
	if err != nil {
		logDebug(fmt.Sprintf("failed to build demo tray menu: %v", err))
		dispatcher.Close()
		_ = writer.Close()
		os.Exit(1)
	}
	logDebug("demo tray menu built successfully")

	notify.RegisterTrayExternalID(cfg.Tooltip)
	trayIcon, err := systray.New(&systray.Options{ID: cfg.Tooltip})
	if err != nil {
		logDebug(fmt.Sprintf("failed to initialize demo tray: %v", err))
		dispatcher.Close()
		_ = writer.Close()
		os.Exit(1)
	}
	logDebug("systray.New() instance created")
	trayIcon.OnClick(func() {
		logDebug("tray icon left click -> TriggerLeftClick()")
		menuEngine.TriggerLeftClick()
	})
	notify.RegisterTrayHandler(func(msg ipc.NotifyMsg) error {
		logDebug(fmt.Sprintf("trayIcon.ShowNotification invoked: title=%q, message=%q, urgency=%s", msg.Title, msg.Body, msg.Urgency))
		trayIcon.ShowNotification(msg.Title, msg.Body)
		return nil
	})
	trayIcon.SetTooltip(cfg.Tooltip)
	trayIcon.SetMenu(menu)
	trayIcon.SetIcon(defaultDemoIconPNG())
	logDebug("systray configured icon, tooltip, and menu")

	guard := lifecycle.NewExitGuard(
		func() { logDebug("guard cleanup: closing dispatcher"); dispatcher.Close() },
		func() { logDebug("guard cleanup: removing trayIcon"); trayIcon.Remove() },
		func() { logDebug("guard cleanup: closing writer"); _ = writer.Close() },
		func() { logDebug("guard cleanup: closing hostInW"); _ = hostInW.Close() },
	)
	stopSig := lifecycle.SetupSignalHandler(func(code int) {
		logDebug(fmt.Sprintf("signal caught, exiting with code %d", code))
		guard.Exit(code)
	})
	defer stopSig()

	trayIcon.Show()
	logDebug("trayIcon.Show() called")
	_ = writer.Send(ipc.NewReadyMsg(os.Getpid()))

	// Host stdin reader from hostInR
	reader := ipc.NewReader(
		hostInR,
		func(msg ipc.UpdateMsg) {
			logDebug(fmt.Sprintf("reader onUpdate: ID=%s", msg.ID))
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
			logDebug(fmt.Sprintf("reader onNotify: ID=%s", msg.ID))
			dispatcher.Post(msg)
		},
		func() {
			logDebug("reader onShutdown called")
			guard.Exit(0)
		},
		func(err ipc.ErrorMsg) {
			logDebug(fmt.Sprintf("reader onError: %v", err))
			_ = writer.Send(err)
		},
		func() {
			logDebug("reader onEOF called!")
			guard.Exit(0)
		},
	)
	// 与真实宿主 main.go 的 setLocale 语义对齐：先执行协议规则 1 的非法标签检查
	//（归一化后为空，如 "C"/"POSIX" → 非致命 INVALID_JSON），再走规则 3
	//（demo 配置未启用 i18n 块 → no-op + ack）
	reader.SetOnSetLocale(func(msg ipc.SetLocaleMsg) {
		if i18n.NormalizeTag(msg.Locale) == "" {
			logDebug(fmt.Sprintf("reader onSetLocale: ID=%s, Locale=%q (invalid tag)", msg.ID, msg.Locale))
			_ = writer.Send(ipc.NewErrorMsg(ipc.ErrCodeInvalidJSON,
				fmt.Sprintf("setLocale locale %q is not a valid BCP47 tag", msg.Locale), false))
			return
		}
		logDebug(fmt.Sprintf("reader onSetLocale: ID=%s, Locale=%q (no i18n block, no-op ack)", msg.ID, msg.Locale))
		_ = writer.Send(ipc.NewAckMsg(ipc.TypeSetLocale, msg.ID))
	})
	go func() {
		logDebug("starting reader.Listen()...")
		if err := reader.Listen(); err != nil {
			logDebug(fmt.Sprintf("reader.Listen() ended with error: %v", err))
		} else {
			logDebug("reader.Listen() ended cleanly (nil)")
		}
	}()

	// Start Mock Parent loop in background
	go runMockParent(hostOutR, hostInW)

	// Pump OS event loop
	logDebug("entering trayIcon.Run()...")
	if err := trayIcon.Run(); err != nil {
		logDebug(fmt.Sprintf("trayIcon.Run() returned error: %v", err))
		guard.Exit(1)
	}
	logDebug("trayIcon.Run() returned cleanly (nil)")
	guard.Exit(0)
}

func sendDemoJSON(w io.Writer, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	data = append(data, '\n')
	_, _ = w.Write(data)
}

func runMockParent(r io.Reader, w io.Writer) {
	scanner := bufio.NewScanner(r)
	counter := 0

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}

		var raw struct {
			Type     string `json:"type"`
			PID      int    `json:"pid,omitempty"`
			Protocol int    `json:"protocol,omitempty"`
			ID       string `json:"id,omitempty"`
			Ref      string `json:"ref,omitempty"`
			Checked  *bool  `json:"checked,omitempty"`
			Code     string `json:"code,omitempty"`
			Message  string `json:"message,omitempty"`
			Fatal    bool   `json:"fatal,omitempty"`
		}
		if err := json.Unmarshal(line, &raw); err != nil {
			fmt.Printf("[MockParent] 无法解析消息: %s\n", string(line))
			continue
		}

		switch raw.Type {
		case ipc.TypeReady:
			fmt.Println("===================================================================")
			fmt.Println("  SimpleTrayHost 调试预览模式 (Demo Mode)")
			fmt.Println("  托盘图标已注册到系统通知区（请检查右下角任务栏托盘或向上箭头 ^）")
			fmt.Println("===================================================================")
			fmt.Printf("[MockParent] 收到宿主就绪握手: Ready (PID: %d, Protocol: %d)\n", raw.PID, raw.Protocol)
			fmt.Println("[MockParent] 请在系统托盘点击菜单进行测试交互：")
			fmt.Println("  • 🔔 发送普通通知：下发 5s 桌面通知")
			fmt.Println("  • 🚨 发送紧急常驻通知：下发 Critical 级别常驻通知")
			fmt.Println("  • 开机自启动特性：切换复选框，控制台输出状态")
			fmt.Println("  • 微调自身标题文本：动态修改菜单项标题为当前时间")
			fmt.Println("  • 原位刷新通知计数：复用相同 ID 连续更新通知内容")
			fmt.Println("  • 打开 GitHub 仓库：本地浏览器直接调起")
			fmt.Println("  • 退出应用：注销托盘并关闭程序")
			fmt.Println("-------------------------------------------------------------------")

		case ipc.TypeClick:
			chkInfo := ""
			if raw.Checked != nil {
				chkInfo = fmt.Sprintf(" (Checked=%v)", *raw.Checked)
			}
			fmt.Printf("[MockParent] 收到菜单项点击事件: ID=%q%s\n", raw.ID, chkInfo)

			switch raw.ID {
			case "action-notify-normal":
				notif := ipc.NotifyMsg{
					Type:    ipc.TypeNotify,
					ID:      fmt.Sprintf("demo-notif-%d", time.Now().Unix()),
					Title:   "SimpleTrayHost 测试通知",
					Body:    "您好！这是一条从托盘菜单触发的桌面通知（5 秒后自动关闭）。",
					Urgency: "normal",
				}
				sendDemoJSON(w, notif)
				fmt.Println("[MockParent] -> 已向宿主下发普通通知指令")

			case "action-notify-critical":
				zeroTimeout := 0
				notif := ipc.NotifyMsg{
					Type:    ipc.TypeNotify,
					ID:      fmt.Sprintf("crit-notif-%d", time.Now().Unix()),
					Title:   "🚨 SimpleTrayHost 紧急通知",
					Body:    "这是一条 Critical 级别的常驻通知测试。",
					Urgency: "critical",
					Timeout: &zeroTimeout,
				}
				sendDemoJSON(w, notif)
				fmt.Println("[MockParent] -> 已向宿主下发紧急常驻通知指令 (Critical)")

			case "action-count-notify":
				counter++
				notif := ipc.NotifyMsg{
					Type:    ipc.TypeNotify,
					ID:      "shared-counter-notif",
					Title:   "计数器通知 (原位刷新)",
					Body:    fmt.Sprintf("这是第 %d 次触发，相同 ID 在 Windows/Linux 上原位刷新！", counter),
					Urgency: "normal",
				}
				sendDemoJSON(w, notif)
				fmt.Printf("[MockParent] -> 已下发计数通知 (当前计数: %d)\n", counter)

			case "action-update-title":
				newTitle := "已于 " + time.Now().Format("15:04:05") + " 更新"
				update := ipc.UpdateMsg{
					Type: ipc.TypeUpdate,
					ID:   "action-update-title",
					Text: &newTitle,
				}
				sendDemoJSON(w, update)
				fmt.Printf("[MockParent] -> 已下发 update 指令微调菜单项标题: %q\n", newTitle)

			case "action-exit":
				fmt.Println("[MockParent] -> 用户点击退出，发送 shutdown 指令...")
				shutdown := ipc.ShutdownMsg{Type: ipc.TypeShutdown}
				sendDemoJSON(w, shutdown)
			}

		case ipc.TypeAck:
			fmt.Printf("[MockParent] 收到宿主确认回执 (ACK): Ref=%q, ID=%q\n", raw.Ref, raw.ID)

		case ipc.TypeError:
			fmt.Printf("[MockParent] 收到错误报告: Code=%q, Message=%q, Fatal=%v\n", raw.Code, raw.Message, raw.Fatal)
		}
	}
}
