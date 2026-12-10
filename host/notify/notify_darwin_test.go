//go:build darwin

package notify

import (
	"testing"
)

// TestDarwinNotifier_DefaultNotifier 验证在 macOS 下 DefaultNotifier 返回合法的 DarwinNotifier。
func TestDarwinNotifier_DefaultNotifier(t *testing.T) {
	n := DefaultNotifier()
	if n == nil {
		t.Fatal("expected DefaultNotifier() to return non-nil")
	}

	if _, ok := n.(*DarwinNotifier); !ok {
		t.Fatalf("expected *DarwinNotifier, got %T", n)
	}
}

// TestDarwinNotifier_EscapeAppleScript 验证 AppleScript 特殊字符安全转义。
func TestDarwinNotifier_EscapeAppleScript(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{`normal text`, `normal text`},
		{`quote "inside" text`, `quote \"inside\" text`},
		{`backslash \path\to`, `backslash \\path\\to`},
		{"multi\nline\ntext", "multi line text"},
		{"carriage\r\nreturn", "carriage return"},
		{`combo "quote" \slash and
newline`, `combo \"quote\" \\slash and newline`},
	}

	for _, tc := range tests {
		got := escapeAppleScript(tc.input)
		if got != tc.expected {
			t.Errorf("escapeAppleScript(%q) = %q, expected %q", tc.input, got, tc.expected)
		}
	}
}
