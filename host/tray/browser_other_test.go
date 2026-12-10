//go:build !windows

package tray

import (
	"runtime"
	"testing"
)

func TestBrowserCommand_NonWindows(t *testing.T) {
	testURL := "https://example.com/test"
	name, args := browserCommand(testURL)

	if runtime.GOOS == "darwin" {
		if name != "open" {
			t.Errorf("expected command 'open' on macOS, got %q", name)
		}
		if len(args) != 1 || args[0] != testURL {
			t.Errorf("expected args [%q] on macOS, got %v", testURL, args)
		}
	} else {
		// Linux and other Unix-like systems
		if name != "xdg-open" {
			t.Errorf("expected command 'xdg-open' on %s, got %q", runtime.GOOS, name)
		}
		if len(args) != 1 || args[0] != testURL {
			t.Errorf("expected args [%q] on %s, got %v", testURL, runtime.GOOS, args)
		}
	}
}

func TestDefaultCommandRunner_Success(t *testing.T) {
	// 'true' is available on all POSIX/Unix systems
	err := defaultCommandRunner("true")
	if err != nil {
		t.Fatalf("expected defaultCommandRunner('true') to succeed, got %v", err)
	}
}
