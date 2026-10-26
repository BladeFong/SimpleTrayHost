//go:build !windows

package i18n

import "testing"

// TestDetectFromEnv_Priority 覆盖 POSIX 环境变量探测的优先级链：
// LC_ALL > LC_MESSAGES > LANG（与 gettext 语义一致），并验证
// C/POSIX 保留 locale 与空值不中断回退。
func TestDetectFromEnv_Priority(t *testing.T) {
	t.Setenv("LC_ALL", "fr_FR.UTF-8")
	t.Setenv("LC_MESSAGES", "de_DE.UTF-8")
	t.Setenv("LANG", "en_US.UTF-8")
	if got := detectFromEnv(); got != "fr-FR" {
		t.Errorf("LC_ALL must win: got %q, want %q", got, "fr-FR")
	}

	// LC_ALL 为保留 locale 时视为失败，回退 LC_MESSAGES
	t.Setenv("LC_ALL", "C.UTF-8")
	if got := detectFromEnv(); got != "de-DE" {
		t.Errorf("reserved LC_ALL must fall through to LC_MESSAGES: got %q, want %q", got, "de-DE")
	}

	// LC_MESSAGES 为空，回退 LANG
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	if got := detectFromEnv(); got != "en-US" {
		t.Errorf("empty LC_MESSAGES must fall through to LANG: got %q, want %q", got, "en-US")
	}

	// 全部无效时返回空串（探测失败，调用方自行回退）
	t.Setenv("LANG", "C")
	if got := detectFromEnv(); got != "" {
		t.Errorf("all-invalid env must yield empty locale, got %q", got)
	}
}
