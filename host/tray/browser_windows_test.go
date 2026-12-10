//go:build windows

package tray

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestLaunchBrowser_Windows_Success(t *testing.T) {
	tests := []struct {
		name        string
		inputURL    string
		expectedURL string
	}{
		{
			name:        "standard http url",
			inputURL:    "http://127.0.0.1:8080",
			expectedURL: "http://127.0.0.1:8080",
		},
		{
			name:        "standard https url",
			inputURL:    "https://example.com/portal",
			expectedURL: "https://example.com/portal",
		},
		{
			name:        "url with special query characters",
			inputURL:    "https://example.com/search?q=win32&lang=zh-CN#pos",
			expectedURL: "https://example.com/search?q=win32&lang=zh-CN#pos",
		},
		{
			name:        "trimmed surrounding whitespace",
			inputURL:    "  https://example.com/trimmed   \r\n",
			expectedURL: "https://example.com/trimmed",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var recordedURL string
			var callCount int

			restore := SetWindowsShellRunner(func(rawURL string) error {
				callCount++
				recordedURL = rawURL
				return nil
			})
			defer restore()

			err := LaunchBrowser(tc.inputURL)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if callCount != 1 {
				t.Fatalf("expected shell runner to be called 1 time, got %d", callCount)
			}
			if recordedURL != tc.expectedURL {
				t.Errorf("expected URL %q, got %q", tc.expectedURL, recordedURL)
			}
		})
	}
}

func TestLaunchBrowser_Windows_ShellExecuteError(t *testing.T) {
	// Win32 ShellExecute error codes (ret <= 32)
	errorCodes := []struct {
		name string
		code uintptr
	}{
		{"SE_ERR_FNF (2: file not found)", 2},
		{"SE_ERR_PNF (3: path not found)", 3},
		{"SE_ERR_ACCESSDENIED (5: access denied)", 5},
		{"SE_ERR_OOM (8: out of memory)", 8},
		{"SE_ERR_NOASSOC (31: no file association)", 31},
		{"SE_ERR_DLLNOTFOUND (32: dll not found)", 32},
		{"0 (out of memory/system resources)", 0},
	}

	for _, tc := range errorCodes {
		t.Run(tc.name, func(t *testing.T) {
			restore := SetWindowsShellRunner(func(rawURL string) error {
				return fmt.Errorf("%w with code %d", ErrShellExecute, tc.code)
			})
			defer restore()

			err := LaunchBrowser("https://example.com/error-test")
			if err == nil {
				t.Fatalf("expected error for code %d, got nil", tc.code)
			}
			if !errors.Is(err, ErrShellExecute) {
				t.Errorf("expected error wrapping ErrShellExecute, got: %v", err)
			}
			expectedSubstr := fmt.Sprintf("code %d", tc.code)
			if !strings.Contains(err.Error(), expectedSubstr) {
				t.Errorf("expected error message to contain %q, got %q", expectedSubstr, err.Error())
			}
		})
	}
}

func TestWindowsShellRunner_RestoreAndReset(t *testing.T) {
	var runner1Called, runner2Called bool

	runner1 := func(rawURL string) error {
		runner1Called = true
		return nil
	}
	runner2 := func(rawURL string) error {
		runner2Called = true
		return nil
	}

	restore1 := SetWindowsShellRunner(runner1)
	defer restore1()

	if err := LaunchBrowser("https://example.com"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !runner1Called {
		t.Error("expected runner1 to be called")
	}

	// Set runner2
	restore2 := SetWindowsShellRunner(runner2)
	if err := LaunchBrowser("https://example.com"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !runner2Called {
		t.Error("expected runner2 to be called")
	}

	// Restore back to runner1
	runner1Called = false
	runner2Called = false
	restore2()

	if err := LaunchBrowser("https://example.com"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !runner1Called {
		t.Error("expected runner1 to be restored and called")
	}
	if runner2Called {
		t.Error("runner2 should not be called after restore")
	}

	// Test ResetWindowsShellRunner
	ResetWindowsShellRunner()
	winRunnerMu.RLock()
	isCustom := windowsShellRunnerCustom
	hasDefault := windowsShellRunner != nil
	winRunnerMu.RUnlock()

	if isCustom {
		t.Error("expected windowsShellRunnerCustom to be false after ResetWindowsShellRunner")
	}
	if !hasDefault {
		t.Error("expected windowsShellRunner to be non-nil default runner")
	}
}

func TestLaunchBrowser_Windows_CommandRunnerBridge(t *testing.T) {
	// Ensure custom Windows shell runner is NOT active
	ResetWindowsShellRunner()

	var recordedName string
	var recordedArgs []string
	var bridgeCalled bool

	restore := SetCommandRunner(func(name string, args ...string) error {
		bridgeCalled = true
		recordedName = name
		recordedArgs = args
		return nil
	})
	defer restore()

	testURL := "https://example.com/bridge-test"
	if err := LaunchBrowser(testURL); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !bridgeCalled {
		t.Fatal("expected generic commandRunner bridge to be called")
	}
	if recordedName != "shell32.dll" {
		t.Errorf("expected bridge command name 'shell32.dll', got %q", recordedName)
	}
	if len(recordedArgs) != 2 {
		t.Fatalf("expected 2 args [ShellExecuteW, url], got %d: %v", len(recordedArgs), recordedArgs)
	}
	if recordedArgs[0] != "ShellExecuteW" {
		t.Errorf("expected arg[0] 'ShellExecuteW', got %q", recordedArgs[0])
	}
	if recordedArgs[1] != testURL {
		t.Errorf("expected arg[1] %q, got %q", testURL, recordedArgs[1])
	}

	// Test error propagation through commandRunner bridge
	bridgeErr := errors.New("bridge failure")
	restoreErr := SetCommandRunner(func(name string, args ...string) error {
		return bridgeErr
	})
	defer restoreErr()

	err := LaunchBrowser(testURL)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !errors.Is(err, bridgeErr) {
		t.Errorf("expected error %v, got %v", bridgeErr, err)
	}
}

func TestLaunchBrowser_Windows_CustomTakesPrecedenceOverBridge(t *testing.T) {
	// When BOTH SetWindowsShellRunner and SetCommandRunner are configured,
	// Windows-specific runner MUST take precedence.
	var shellRunnerCalled bool
	var commandRunnerCalled bool

	restoreShell := SetWindowsShellRunner(func(rawURL string) error {
		shellRunnerCalled = true
		return nil
	})
	defer restoreShell()

	restoreCmd := SetCommandRunner(func(name string, args ...string) error {
		commandRunnerCalled = true
		return nil
	})
	defer restoreCmd()

	if err := LaunchBrowser("https://example.com/precedence"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !shellRunnerCalled {
		t.Error("expected SetWindowsShellRunner to be called")
	}
	if commandRunnerCalled {
		t.Error("commandRunner should NOT be called when custom Windows shell runner is set")
	}
}

func TestLaunchBrowser_Windows_Concurrency(t *testing.T) {
	const goroutines = 50
	var callCount int64

	restore := SetWindowsShellRunner(func(rawURL string) error {
		atomic.AddInt64(&callCount, 1)
		return nil
	})
	defer restore()

	var wg sync.WaitGroup
	wg.Add(goroutines)

	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			if err := LaunchBrowser("https://example.com/concurrent-win"); err != nil {
				t.Errorf("concurrent LaunchBrowser failed: %v", err)
			}
		}()
	}

	wg.Wait()

	if atomic.LoadInt64(&callCount) != goroutines {
		t.Errorf("expected %d calls, got %d", goroutines, callCount)
	}
}
