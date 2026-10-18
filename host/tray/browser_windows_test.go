//go:build windows

package tray

import (
	"testing"
)

func TestBrowserCommand_Windows(t *testing.T) {
	testURL := "https://example.com/test"
	name, args := browserCommand(testURL)

	if name != "cmd" {
		t.Errorf("expected command 'cmd' on Windows, got %q", name)
	}

	expectedArgs := []string{"/c", "start", "", testURL}
	if len(args) != len(expectedArgs) {
		t.Fatalf("expected %d args, got %d: %v", len(expectedArgs), len(args), args)
	}

	for i, exp := range expectedArgs {
		if args[i] != exp {
			t.Errorf("arg[%d]: expected %q, got %q", i, exp, args[i])
		}
	}

	// Specifically verify empty title argument at position 2 to protect against cmd start window title hijacking
	if args[2] != "" {
		t.Errorf("expected args[2] to be empty title \"\", got %q", args[2])
	}
}
