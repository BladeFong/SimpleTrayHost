//go:build !windows

package lifecycle_test

import (
	"os"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"simple-tray-host/lifecycle"
)

func TestSetupSignalHandler_TriggersOnSignal(t *testing.T) {
	exitCodeChan := make(chan int, 1)
	onExit := func(code int) {
		exitCodeChan <- code
	}

	stop := lifecycle.SetupSignalHandler(onExit)
	defer stop()

	p, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatalf("failed to find current process: %v", err)
	}

	// Send SIGHUP to self; it should be intercepted by SetupSignalHandler
	if err := p.Signal(syscall.SIGHUP); err != nil {
		t.Fatalf("failed to send SIGHUP: %v", err)
	}

	select {
	case code := <-exitCodeChan:
		if code != 0 {
			t.Errorf("expected exit code 0, got %d", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for signal handler to trigger")
	}
}

func TestSetupSignalHandler_StopUnregisters(t *testing.T) {
	var exitCalled atomic.Bool
	stop := lifecycle.SetupSignalHandler(func(code int) {
		exitCalled.Store(true)
	})

	// Calling stop immediately and multiple times (idempotent)
	stop()
	stop()

	// Wait briefly to ensure background goroutine has exited
	time.Sleep(50 * time.Millisecond)

	if exitCalled.Load() {
		t.Errorf("expected onExit not to be called after stop()")
	}
}

func TestSetupSignalHandler_NilCallback(t *testing.T) {
	stop := lifecycle.SetupSignalHandler(nil)
	defer stop()

	p, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatalf("failed to find current process: %v", err)
	}

	// Sending signal with nil onExit should not panic
	if err := p.Signal(syscall.SIGHUP); err != nil {
		t.Fatalf("failed to send SIGHUP: %v", err)
	}

	// Give it time to receive and handle without panic
	time.Sleep(50 * time.Millisecond)
}
