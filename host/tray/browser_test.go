package tray

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestLaunchBrowser_Validation(t *testing.T) {
	tests := []struct {
		name    string
		rawURL  string
		wantErr error
	}{
		{
			name:    "empty string",
			rawURL:  "",
			wantErr: ErrEmptyURL,
		},
		{
			name:    "spaces only",
			rawURL:  "   ",
			wantErr: ErrEmptyURL,
		},
		{
			name:    "tabs and newlines only",
			rawURL:  "\t\r\n  ",
			wantErr: ErrEmptyURL,
		},
		{
			name:    "invalid scheme ftp",
			rawURL:  "ftp://example.com/file",
			wantErr: ErrInvalidScheme,
		},
		{
			name:    "invalid scheme file",
			rawURL:  "file:///etc/passwd",
			wantErr: ErrInvalidScheme,
		},
		{
			name:    "invalid scheme javascript",
			rawURL:  "javascript:alert(1)",
			wantErr: ErrInvalidScheme,
		},
		{
			name:    "invalid scheme data",
			rawURL:  "data:text/html,<h1>test</h1>",
			wantErr: ErrInvalidScheme,
		},
		{
			name:    "invalid scheme custom protocol",
			rawURL:  "vscode://open",
			wantErr: ErrInvalidScheme,
		},
		{
			name:    "missing scheme",
			rawURL:  "localhost:8080",
			wantErr: ErrInvalidScheme,
		},
		{
			name:    "missing host http",
			rawURL:  "http://",
			wantErr: ErrMissingHost,
		},
		{
			name:    "missing host https",
			rawURL:  "https://",
			wantErr: ErrMissingHost,
		},
		{
			name:    "missing host with path only",
			rawURL:  "http:///path/to/resource",
			wantErr: ErrMissingHost,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := LaunchBrowser(tc.rawURL)
			if err == nil {
				t.Fatalf("expected error for %q, got nil", tc.rawURL)
			}
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("expected error %v, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestLaunchBrowser_MalformedURL(t *testing.T) {
	// Control characters cause url.Parse to return an error
	malformedURL := "http://example.com/\x7f/invalid"
	err := LaunchBrowser(malformedURL)
	if err == nil {
		t.Fatalf("expected parse error for %q, got nil", malformedURL)
	}
	if errors.Is(err, ErrEmptyURL) || errors.Is(err, ErrInvalidScheme) || errors.Is(err, ErrMissingHost) {
		t.Errorf("expected generic parse error, got sentinel error: %v", err)
	}
	if !strings.Contains(err.Error(), "parse url") {
		t.Errorf("expected error to contain 'parse url', got %v", err)
	}
}

func TestLaunchBrowser_Success(t *testing.T) {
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
			inputURL:    "https://example.com",
			expectedURL: "https://example.com",
		},
		{
			name:        "uppercase HTTP scheme",
			inputURL:    "HTTP://EXAMPLE.COM/PATH",
			expectedURL: "HTTP://EXAMPLE.COM/PATH",
		},
		{
			name:        "uppercase HTTPS scheme",
			inputURL:    "HTTPS://EXAMPLE.COM/PATH",
			expectedURL: "HTTPS://EXAMPLE.COM/PATH",
		},
		{
			name:        "mixed case scheme and query",
			inputURL:    "HtTpS://example.com/docs?search=go&lang=zh#intro",
			expectedURL: "HtTpS://example.com/docs?search=go&lang=zh#intro",
		},
		{
			name:        "leading and trailing spaces trimmed",
			inputURL:    "   https://example.com/trimmed   \n",
			expectedURL: "https://example.com/trimmed",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var recordedName string
			var recordedArgs []string
			var callCount int

			restore := SetCommandRunner(func(name string, args ...string) error {
				callCount++
				recordedName = name
				recordedArgs = args
				return nil
			})
			defer restore()

			err := LaunchBrowser(tc.inputURL)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if callCount != 1 {
				t.Fatalf("expected runner to be called 1 time, got %d", callCount)
			}
			if recordedName == "" {
				t.Error("expected non-empty command name")
			}
			if len(recordedArgs) == 0 {
				t.Fatal("expected non-empty command args")
			}

			// The last argument passed to the command must be the trimmed URL
			lastArg := recordedArgs[len(recordedArgs)-1]
			if lastArg != tc.expectedURL {
				t.Errorf("expected last arg to be %q, got %q", tc.expectedURL, lastArg)
			}
		})
	}
}

func TestLaunchBrowser_RunnerError(t *testing.T) {
	expectedErr := errors.New("command execution failed")

	restore := SetCommandRunner(func(name string, args ...string) error {
		return expectedErr
	})
	defer restore()

	err := LaunchBrowser("https://example.com")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !errors.Is(err, expectedErr) {
		t.Errorf("expected error %v, got %v", expectedErr, err)
	}
}

func TestSetCommandRunner_RestoreAndReset(t *testing.T) {
	runner1Called := false
	runner2Called := false

	runner1 := func(name string, args ...string) error {
		runner1Called = true
		return nil
	}
	runner2 := func(name string, args ...string) error {
		runner2Called = true
		return nil
	}

	restore1 := SetCommandRunner(runner1)
	defer restore1()

	if err := LaunchBrowser("https://example.com"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !runner1Called {
		t.Error("expected runner1 to be called")
	}

	// Set runner2
	restore2 := SetCommandRunner(runner2)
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

	// Test ResetCommandRunner
	ResetCommandRunner()
	runnerMu.RLock()
	isDefault := commandRunner != nil
	runnerMu.RUnlock()
	if !isDefault {
		t.Error("expected commandRunner to be set after ResetCommandRunner")
	}
	if isCommandRunnerOverridden() {
		t.Error("expected isCommandRunnerOverridden() to be false after ResetCommandRunner")
	}
}

func TestSentinelErrors(t *testing.T) {
	sentinels := []struct {
		name string
		err  error
		msg  string
	}{
		{"ErrEmptyURL", ErrEmptyURL, "url is empty"},
		{"ErrInvalidScheme", ErrInvalidScheme, "invalid url scheme: only http and https are supported"},
		{"ErrMissingHost", ErrMissingHost, "url host is empty"},
		{"ErrShellExecute", ErrShellExecute, "ShellExecuteW failed"},
	}

	for _, s := range sentinels {
		t.Run(s.name, func(t *testing.T) {
			if s.err == nil {
				t.Fatalf("%s is nil", s.name)
			}
			if s.err.Error() != s.msg {
				t.Errorf("expected %s message %q, got %q", s.name, s.msg, s.err.Error())
			}
			wrapped := fmt.Errorf("wrapped: %w", s.err)
			if !errors.Is(wrapped, s.err) {
				t.Errorf("expected errors.Is to match %s", s.name)
			}
		})
	}
}

func TestLaunchBrowser_Concurrency(t *testing.T) {
	const goroutines = 50
	var callCount int64

	restore := SetCommandRunner(func(name string, args ...string) error {
		atomic.AddInt64(&callCount, 1)
		return nil
	})
	defer restore()

	var wg sync.WaitGroup
	wg.Add(goroutines)

	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			if err := LaunchBrowser("https://example.com/concurrent"); err != nil {
				t.Errorf("concurrent LaunchBrowser failed: %v", err)
			}
		}()
	}

	wg.Wait()

	if atomic.LoadInt64(&callCount) != goroutines {
		t.Errorf("expected %d calls, got %d", goroutines, callCount)
	}
}

func TestDefaultCommandRunner_NonExistent(t *testing.T) {
	err := defaultCommandRunner("non_existent_binary_for_test_xyz_12345")
	if err == nil {
		t.Error("expected error when running non-existent binary, got nil")
	}
}
