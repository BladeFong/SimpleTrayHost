//go:build !linux && !windows && !darwin

package notify

import (
	"testing"

	"simple-tray-host/ipc"
)

// TestOtherNotifier 验证兜底平台下 Notifier 实例正常返回且 Show 返回 nil。
func TestOtherNotifier(t *testing.T) {
	n := DefaultNotifier()
	if n == nil {
		t.Fatal("expected DefaultNotifier() to return non-nil")
	}

	on, ok := n.(*OtherNotifier)
	if !ok {
		t.Fatalf("expected *OtherNotifier, got %T", n)
	}

	msg := ipc.NewNotifyMsg("test", "Title", "Body", "", "normal", nil)
	if err := on.Show(msg); err != nil {
		t.Errorf("expected nil error on OtherNotifier.Show, got %v", err)
	}
}
