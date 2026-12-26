//go:build !linux && !windows && !darwin

package notify

import "simple-tray-host/ipc"

// OtherNotifier 是在非 Linux/Windows/macOS 平台上的空实现存根。
type OtherNotifier struct{}

// NewOtherNotifier 创建 OtherNotifier 实例。
func NewOtherNotifier() *OtherNotifier {
	return &OtherNotifier{}
}

// DefaultNotifier 返回兜底平台的 Notifier 实现。
func DefaultNotifier(aumid ...string) Notifier {
	return NewOtherNotifier()
}

// Show 为空实现，直接返回 nil。
func (n *OtherNotifier) Show(msg ipc.NotifyMsg) error {
	return nil
}
