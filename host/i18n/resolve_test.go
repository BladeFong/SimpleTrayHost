package i18n

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"simple-tray-host/config"
)

// captureStderr 重定向包内 warnf 使用的 os.Stderr，捕获 fn 执行期间的全部 stderr 输出。
// 仅限无并发的同步调用（本包测试均为串行）。
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	old := os.Stderr
	os.Stderr = w
	defer func() { os.Stderr = old }()

	fn()

	if err := w.Close(); err != nil {
		t.Fatalf("close stderr pipe writer: %v", err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read stderr pipe: %v", err)
	}
	return string(out)
}

// writeTable 将 key→文案 表以 JSON 写入 path。
func writeTable(t *testing.T, path string, table map[string]string) {
	t.Helper()
	data, err := json.Marshal(table)
	if err != nil {
		t.Fatalf("marshal table: %v", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// newI18nConfig 构造一棵带 i18n 块的完整 config 树：
// tooltip + 一级动作项 + 分隔符 + 未命中 key 的动作项 + 深层子菜单。
func newI18nConfig() *config.Config {
	return &config.Config{
		Icon:    "icons/icon.png",
		Tooltip: "设置与选项",
		I18n:    &config.I18n{Locale: "zh-TW"},
		Menu: []config.MenuItem{
			{ID: "open", Text: config.StringPtr("打开控制台"), Checked: config.BoolPtr(true)},
			{Text: nil}, // separator
			{ID: "docs", Text: config.StringPtr("在线文档")}, // 目录中无此 key → 原文兜底
			{
				Text: config.StringPtr("设置与选项"),
				Submenu: []config.MenuItem{
					{ID: "quit", Text: config.StringPtr("退出应用"), Checked: config.BoolPtr(false)},
				},
			},
		},
	}
}

func TestCloneConfigDeepCopyIsolation(t *testing.T) {
	cfg := newI18nConfig()
	cloned := cloneConfig(cfg)

	if cloned == cfg {
		t.Fatal("cloneConfig must return a new pointer")
	}
	if cloned.I18n == cfg.I18n {
		t.Error("I18n block must be deep-copied")
	}
	if cloned.I18n == nil || cfg.I18n == nil || *cloned.I18n != *cfg.I18n {
		t.Fatalf("I18n block content must be preserved: %+v vs %+v", cloned.I18n, cfg.I18n)
	}

	for i := range cfg.Menu {
		orig, copy := &cfg.Menu[i], &cloned.Menu[i]
		if orig.Text == nil {
			if copy.Text != nil {
				t.Errorf("item %d: separator Text must stay nil", i)
			}
			continue
		}
		if copy.Text == orig.Text {
			t.Errorf("item %d: Text pointer must be reallocated", i)
		}
		if *copy.Text != *orig.Text {
			t.Errorf("item %d: Text value changed: %q vs %q", i, *copy.Text, *orig.Text)
		}
		if orig.Checked != nil {
			if copy.Checked == orig.Checked {
				t.Errorf("item %d: Checked pointer must be reallocated", i)
			}
			if *copy.Checked != *orig.Checked {
				t.Errorf("item %d: Checked value changed", i)
			}
		}
	}

	// 修改副本不得影响原 config（含深层子菜单与 I18n 块）
	*cloned.Menu[0].Text = "MUTATED"
	*cloned.Menu[0].Checked = false
	*cloned.Menu[3].Submenu[0].Text = "MUTATED-DEEP"
	cloned.I18n.Locale = "fr-FR"
	cloned.Tooltip = "MUTATED-TOOLTIP"

	if *cfg.Menu[0].Text != "打开控制台" || *cfg.Menu[0].Checked != true {
		t.Error("mutating clone leaked into original top-level item")
	}
	if *cfg.Menu[3].Submenu[0].Text != "退出应用" {
		t.Error("mutating clone leaked into original nested submenu item")
	}
	if cfg.I18n.Locale != "zh-TW" {
		t.Error("mutating clone leaked into original I18n block")
	}
	if cfg.Tooltip != "设置与选项" {
		t.Error("mutating clone leaked into original tooltip")
	}

	// nil 子菜单保持 nil 语义（不误建空切片）
	noSub := &config.Config{Icon: "i", Tooltip: "t", Menu: []config.MenuItem{{ID: "x", Text: config.StringPtr("x")}}}
	clonedNoSub := cloneConfig(noSub)
	if clonedNoSub.Menu[0].Submenu != nil {
		t.Error("nil submenu must stay nil after clone")
	}
}

func TestResolveConfig_NoI18nBlock_Passthrough(t *testing.T) {
	if got := ResolveConfig(nil, "zh-CN", ""); got != nil {
		t.Error("nil config must pass through as nil")
	}

	cfg := &config.Config{
		Icon:    "icons/icon.png",
		Tooltip: "Plain",
		Menu:    []config.MenuItem{{ID: "a", Text: config.StringPtr("A")}},
	}
	// 即使带 --locale，未启用 i18n 块也必须返回同一指针（向后兼容契约）
	if got := ResolveConfig(cfg, "zh-CN", t.TempDir()); got != cfg {
		t.Error("config without i18n block must pass through with identical pointer")
	}
}

func TestResolveConfig_TranslatesMenuTree(t *testing.T) {
	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config.json")
	// 资源目录使用缺省名 "i18n"，落在配置文件所在目录下（相对寻址路径）
	if err := os.MkdirAll(filepath.Join(tmp, DefaultDir), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTable(t, filepath.Join(tmp, DefaultDir, "zh-TW.json"), map[string]string{
		"设置与选项": "設定與選項",
		"打开控制台": "開啟控制台",
		"退出应用":  "結束應用程式",
	})

	cfg := newI18nConfig()
	resolved := ResolveConfig(cfg, "", configPath) // locale 来自 config i18n.locale

	if resolved == cfg {
		t.Fatal("ResolveConfig must hand out a finalized copy, not the shared config")
	}
	if resolved.Tooltip != "設定與選項" {
		t.Errorf("tooltip = %q, want %q", resolved.Tooltip, "設定與選項")
	}

	if got := *resolved.Menu[0].Text; got != "開啟控制台" {
		t.Errorf("top-level text = %q, want %q", got, "開啟控制台")
	}
	if resolved.Menu[0].Checked == cfg.Menu[0].Checked || *resolved.Menu[0].Checked != true {
		t.Error("Checked must be reallocated with value preserved")
	}
	if resolved.Menu[1].Text != nil {
		t.Error("separator must stay untouched")
	}
	if got := *resolved.Menu[2].Text; got != "在线文档" {
		t.Errorf("missing key must fall back to original text, got %q", got)
	}
	if got := *resolved.Menu[3].Text; got != "設定與選項" {
		t.Errorf("submenu container text = %q, want %q", got, "設定與選項")
	}
	if got := *resolved.Menu[3].Submenu[0].Text; got != "結束應用程式" {
		t.Errorf("nested submenu text = %q, want %q", got, "結束應用程式")
	}
	if got := *resolved.Menu[3].Submenu[0].Checked; got != false {
		t.Errorf("nested checked = %v, want false", got)
	}

	// 原始 config 树不得被污染
	if cfg.Tooltip != "设置与选项" {
		t.Errorf("original tooltip mutated: %q", cfg.Tooltip)
	}
	if *cfg.Menu[0].Text != "打开控制台" || *cfg.Menu[3].Submenu[0].Text != "退出应用" {
		t.Error("original menu texts mutated")
	}
}

func TestResolveConfig_FlagOverridesConfigLocale(t *testing.T) {
	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config.json")
	dir := filepath.Join(tmp, DefaultDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTable(t, filepath.Join(dir, "zh-CN.json"), map[string]string{"设置与选项": "简体"})
	writeTable(t, filepath.Join(dir, "zh-TW.json"), map[string]string{"设置与选项": "繁體"})

	cfg := newI18nConfig()
	resolved := ResolveConfig(cfg, "zh-CN", configPath)
	if got := resolved.Tooltip; got != "简体" {
		t.Errorf("--locale must override config i18n.locale: tooltip = %q, want %q", got, "简体")
	}

	// 无效 flag（POSIX 保留名）回落到 config locale
	cfg2 := newI18nConfig()
	resolved2 := ResolveConfig(cfg2, "C", configPath)
	if got := resolved2.Tooltip; got != "繁體" {
		t.Errorf("invalid flag must fall back to config locale: tooltip = %q, want %q", got, "繁體")
	}
}

func TestResolveConfig_SoftDegradation(t *testing.T) {
	t.Run("missing_dir_returns_original", func(t *testing.T) {
		tmp := t.TempDir()
		cfg := newI18nConfig()
		cfg.I18n.Dir = "no-such-i18n-dir"

		var resolved *config.Config
		stderr := captureStderr(t, func() {
			resolved = ResolveConfig(cfg, "", filepath.Join(tmp, "config.json"))
		})

		if resolved != cfg {
			t.Error("missing resource dir must soft-degrade to the original config pointer")
		}
		for _, want := range []string{"failed to read i18n resource dir", "no usable i18n resources"} {
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr %q missing expected warning %q", stderr, want)
			}
		}
	})

	t.Run("all_corrupt_reports_unusable_files", func(t *testing.T) {
		// F 返工点：全损坏分支必须输出区分于「目录不可读」的逐文件损坏文案
		dir := writeFiles(t, map[string]string{"broken.json": `{"k": truncated`})
		cfg := newI18nConfig()
		cfg.I18n.Dir = dir // 绝对路径，覆盖 IsAbs 分支

		var resolved *config.Config
		stderr := captureStderr(t, func() {
			resolved = ResolveConfig(cfg, "", t.TempDir())
		})

		if resolved != cfg {
			t.Error("all-corrupt resource dir must soft-degrade to the original config pointer")
		}
		if !strings.Contains(stderr, "all i18n resource files in") || !strings.Contains(stderr, "unusable") {
			t.Errorf("stderr %q missing all-files-unusable warning", stderr)
		}
		if strings.Contains(stderr, "failed to read i18n resource dir") {
			t.Errorf("all-corrupt dir is readable; must not report dir read failure: %q", stderr)
		}
	})

	t.Run("partial_corrupt_still_translates", func(t *testing.T) {
		tmp := t.TempDir()
		configPath := filepath.Join(tmp, "config.json")
		dir := filepath.Join(tmp, DefaultDir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTable(t, filepath.Join(dir, "zh-TW.json"), map[string]string{"设置与选项": "設定與選項"})
		if err := os.WriteFile(filepath.Join(dir, "broken.json"), []byte(`{"k": truncated`), 0o644); err != nil {
			t.Fatal(err)
		}

		cfg := newI18nConfig()
		var resolved *config.Config
		stderr := captureStderr(t, func() {
			resolved = ResolveConfig(cfg, "", configPath)
		})

		if resolved == cfg {
			t.Fatal("partial corruption must still produce a resolved copy")
		}
		if resolved.Tooltip != "設定與選項" {
			t.Errorf("usable resources must translate despite corruption: %q", resolved.Tooltip)
		}
		if !strings.Contains(stderr, "skipped invalid resource files") || !strings.Contains(stderr, "broken.json") {
			t.Errorf("stderr %q missing partial-load warning", stderr)
		}
	})
}

// TestDecideLocale_Priority 优先级：--locale > config i18n.locale > 系统探测。
// 探测结果经 LC_ALL 固定为 ja-JP 充当「探测桩」：前置优先级命中时其结果不得生效
//（真正的调用计数验证需要业务代码提供注入缝，见返回说明）。
func TestDecideLocale_Priority(t *testing.T) {
	t.Setenv("LC_ALL", "ja-JP.UTF-8")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "C.UTF-8")

	tests := []struct {
		name       string
		cfg        *config.Config
		flagLocale string
		want       string
	}{
		{
			name:       "flag_beats_config_and_detect",
			cfg:        &config.Config{I18n: &config.I18n{Locale: "fr-FR"}},
			flagLocale: "zh-CN",
			want:       "zh-CN",
		},
		{
			name:       "config_beats_detect",
			cfg:        &config.Config{I18n: &config.I18n{Locale: "fr-FR"}},
			flagLocale: "",
			want:       "fr-FR",
		},
		{
			name:       "flag_normalized_before_priority",
			cfg:        &config.Config{I18n: &config.I18n{Locale: "fr-FR"}},
			flagLocale: "ZH_cn.UTF-8",
			want:       "zh-CN",
		},
		{
			name:       "invalid_flag_falls_through_to_config",
			cfg:        &config.Config{I18n: &config.I18n{Locale: "fr-FR"}},
			flagLocale: "C",
			want:       "fr-FR",
		},
		{
			name:       "invalid_config_locale_falls_to_detect",
			cfg:        &config.Config{I18n: &config.I18n{Locale: "C.UTF-8"}},
			flagLocale: "",
			want:       "ja-JP",
		},
		{
			name:       "empty_i18n_fields_fall_to_detect",
			cfg:        &config.Config{I18n: &config.I18n{}},
			flagLocale: "",
			want:       "ja-JP",
		},
		{
			name:       "nil_i18n_block_falls_to_detect",
			cfg:        &config.Config{},
			flagLocale: "",
			want:       "ja-JP",
		},
		{
			name:       "nil_config_falls_to_detect",
			cfg:        nil,
			flagLocale: "",
			want:       "ja-JP",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DecideLocale(tt.cfg, tt.flagLocale); got != tt.want {
				t.Errorf("DecideLocale(flag=%q) = %q, want %q", tt.flagLocale, got, tt.want)
			}
		})
	}
}
