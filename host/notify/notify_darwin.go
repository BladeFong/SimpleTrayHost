//go:build darwin

package notify

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"simple-tray-host/ipc"
)

// DarwinNotifier 通过 osascript 命令行实现 macOS 下的原生通知安全派发。
// 在裸可执行文件（无 .app Bundle）环境下，osascript 能绕过 UNUserNotificationCenter 的 Bundle 签名限制。
type DarwinNotifier struct{}

// NewDarwinNotifier 创建 DarwinNotifier 实例。
func NewDarwinNotifier() *DarwinNotifier {
	return &DarwinNotifier{}
}

// DefaultNotifier 返回 macOS 平台的默认 Notifier 实现。
func DefaultNotifier() Notifier {
	return NewDarwinNotifier()
}

// Show 使用 osascript 弹出桌面通知（带 5 秒超时保护）。
func (n *DarwinNotifier) Show(msg ipc.NotifyMsg) error {
	title := escapeAppleScript(msg.Title)
	body := escapeAppleScript(msg.Body)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	script := fmt.Sprintf(`display notification "%s" with title "%s"`, body, title)
	cmd := exec.CommandContext(ctx, "osascript", "-e", script)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("osascript notification failed: %w", err)
	}
	return nil
}

func escapeAppleScript(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", "")
	return s
}
