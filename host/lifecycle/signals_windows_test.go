//go:build windows

package lifecycle_test

import (
	"sync/atomic"
	"testing"
	"time"

	"simple-tray-host/lifecycle"
)

func TestSetupSignalHandler_WindowsStop(t *testing.T) {
	var exitCalled atomic.Bool
	stop := lifecycle.SetupSignalHandler(func(code int) {
		exitCalled.Store(true)
	})

	stop()
	stop()

	time.Sleep(50 * time.Millisecond)

	if exitCalled.Load() {
		t.Errorf("expected onExit not to be called after stop()")
	}
}
