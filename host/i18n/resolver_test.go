package i18n

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"simple-tray-host/config"
)

// newEnabledResolver 构建启用 i18n 的 Resolver：资源目录含 en-US / zh-TW 两张表
//（zh-TW 表故意缺 "打开控制台" key，且两表语族不同——en-US 的译文不会成为 zh-TW
// 的主标签回退命中，用于验证重复切换不叠加解析），返回（resolver, 原始 config 树）。
// config i18n.locale 为 en-US（启动期默认选中）。
func newEnabledResolver(t *testing.T) (*Resolver, *config.Config) {
	t.Helper()
	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config.json")
	dir := filepath.Join(tmp, DefaultDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTable(t, filepath.Join(dir, "en-US.json"), map[string]string{
		"设置与选项": "Settings & Options",
		"打开控制台": "Open Console",
		"退出应用":  "Quit",
	})
	writeTable(t, filepath.Join(dir, "zh-TW.json"), map[string]string{
		"设置与选项": "設定與選項",
		"退出应用":  "結束應用程式",
	})

	cfg := &config.Config{
		Icon:    "icons/icon.png",
		Tooltip: "设置与选项",
		I18n:    &config.I18n{Locale: "en-US"},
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
	return NewResolver(cfg, configPath), cfg
}

func TestResolver_Enabled(t *testing.T) {
	if r := NewResolver(nil, ""); r.Enabled() {
		t.Error("nil config must produce a disabled resolver")
	}

	plain := &config.Config{
		Icon:    "icons/icon.png",
		Tooltip: "Plain",
		Menu:    []config.MenuItem{{ID: "a", Text: config.StringPtr("A")}},
	}
	if r := NewResolver(plain, t.TempDir()); r.Enabled() {
		t.Error("config without i18n block must produce a disabled resolver")
	}

	r, _ := newEnabledResolver(t)
	if !r.Enabled() {
		t.Error("config with i18n block must produce an enabled resolver")
	}
}

func TestResolver_StartupLocale(t *testing.T) {
	t.Run("enabled_reports_selected_locale", func(t *testing.T) {
		r, _ := newEnabledResolver(t)
		// config i18n.locale = en-US，未传 --locale → 选中 en-US
		resolved := r.StartupResolve("")
		if got := r.StartupLocale(); got != "en-US" {
			t.Errorf("StartupLocale = %q, want %q", got, "en-US")
		}
		if resolved.Tooltip != "Settings & Options" {
			t.Errorf("startup resolved tooltip = %q, want en-US translation", resolved.Tooltip)
		}
	})

	t.Run("flag_overrides_selection", func(t *testing.T) {
		r, _ := newEnabledResolver(t)
		_ = r.StartupResolve("zh-TW")
		if got := r.StartupLocale(); got != "zh-TW" {
			t.Errorf("StartupLocale = %q, want %q (--locale override)", got, "zh-TW")
		}
	})

	t.Run("default_fallback_is_effective_when_no_explicit_locale", func(t *testing.T) {
		// 修复 #4：启用 i18n、有资源目录，但无 --locale 且 config 无 i18n.locale，
		// 仅设 i18n.default=en-US → 菜单实际由默认回退渲染，StartupLocale 应报 en-US，
		// 使 setLocale en-US 命中幂等 no-op 而非无谓重建
		tmp := t.TempDir()
		configPath := filepath.Join(tmp, "config.json")
		dir := filepath.Join(tmp, DefaultDir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTable(t, filepath.Join(dir, "en-US.json"), map[string]string{"设置与选项": "Settings"})
		cfg := &config.Config{
			Tooltip: "设置与选项",
			I18n:    &config.I18n{Default: "en-US"},
			Menu:    []config.MenuItem{{ID: "a", Text: config.StringPtr("设置与选项")}},
		}
		r := NewResolver(cfg, configPath)
		resolved := r.StartupResolve("")
		if got := r.StartupLocale(); got != "en-US" {
			t.Errorf("StartupLocale default-only = %q, want en-US (effective)", got)
		}
		if resolved.Tooltip != "Settings" {
			t.Errorf("default-fallback resolved tooltip = %q, want Settings", resolved.Tooltip)
		}
	})

	t.Run("empty_when_default_absent_from_catalog", func(t *testing.T) {
		// 无显式选中且 default=fr-FR 在目录中无资源表 → 实际生效为空串
		// （不能盲目取 default 而误报 fr-FR）
		tmp := t.TempDir()
		configPath := filepath.Join(tmp, "config.json")
		dir := filepath.Join(tmp, DefaultDir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		writeTable(t, filepath.Join(dir, "zh-CN.json"), map[string]string{"k": "中"})
		cfg := &config.Config{
			Tooltip: "k",
			I18n:    &config.I18n{Default: "fr-FR"},
			Menu:    []config.MenuItem{{ID: "a", Text: config.StringPtr("k")}},
		}
		r := NewResolver(cfg, configPath)
		resolved := r.StartupResolve("")
		if got := r.StartupLocale(); got != "" {
			t.Errorf("StartupLocale when default absent from catalog = %q, want empty", got)
		}
		if resolved.Tooltip != "k" {
			t.Errorf("no effective language must fall back to inline original, got %q", resolved.Tooltip)
		}
	})

	t.Run("soft_degradation_reports_empty", func(t *testing.T) {
		cfg := newI18nConfig()
		cfg.I18n.Dir = "no-such-i18n-dir"
		r := NewResolver(cfg, filepath.Join(t.TempDir(), "config.json"))

		var resolved *config.Config
		stderr := captureStderr(t, func() {
			resolved = r.StartupResolve("zh-CN")
		})

		if resolved != cfg {
			t.Error("soft-degraded startup must hand out the original config pointer")
		}
		if got := r.StartupLocale(); got != "" {
			t.Errorf("StartupLocale after soft degradation = %q, want empty", got)
		}
		if !strings.Contains(stderr, "no usable i18n resources") {
			t.Errorf("stderr missing soft-degradation warning: %q", stderr)
		}
	})
}

func TestResolver_Switch_Errors(t *testing.T) {
	t.Run("disabled_returns_no_i18n_block", func(t *testing.T) {
		r := NewResolver(&config.Config{Tooltip: "Plain"}, t.TempDir())
		resolved, err := r.Switch("en-US")
		if resolved != nil {
			t.Errorf("disabled resolver must not resolve, got %+v", resolved)
		}
		if !errors.Is(err, ErrNoI18nBlock) {
			t.Errorf("expected ErrNoI18nBlock, got %v", err)
		}
	})

	t.Run("invalid_locale_tags", func(t *testing.T) {
		r, _ := newEnabledResolver(t)
		_ = r.StartupResolve("")

		for _, tag := range []string{"C", "POSIX", "C.UTF-8", "", "   "} {
			resolved, err := r.Switch(tag)
			if resolved != nil {
				t.Errorf("Switch(%q) must not resolve, got %+v", tag, resolved)
			}
			if !errors.Is(err, ErrInvalidLocaleTag) {
				t.Errorf("Switch(%q) error = %v, want ErrInvalidLocaleTag", tag, err)
			}
		}
	})

	t.Run("unavailable_locale", func(t *testing.T) {
		r, _ := newEnabledResolver(t)
		_ = r.StartupResolve("")

		resolved, err := r.Switch("fr-FR")
		if resolved != nil {
			t.Errorf("unavailable locale must not resolve, got %+v", resolved)
		}
		if !errors.Is(err, ErrLocaleUnavailable) {
			t.Errorf("expected ErrLocaleUnavailable, got %v", err)
		}
	})

	t.Run("soft_degraded_startup_reports_unavailable", func(t *testing.T) {
		// 启动期软降级（目录缺失）≠ 未启用 i18n：Switch 必须走资源不可用而非 ErrNoI18nBlock
		cfg := newI18nConfig()
		cfg.I18n.Dir = "no-such-i18n-dir"
		r := NewResolver(cfg, filepath.Join(t.TempDir(), "config.json"))
		captureStderr(t, func() { _ = r.StartupResolve("") })

		resolved, err := r.Switch("en-US")
		if resolved != nil {
			t.Errorf("empty catalog must not resolve, got %+v", resolved)
		}
		if !errors.Is(err, ErrLocaleUnavailable) {
			t.Errorf("expected ErrLocaleUnavailable, got %v", err)
		}
	})
}

// TestResolver_Switch_StrictDefaultFallback 从严判定：目录仅含默认 locale（zh-CN）
// 的资源表时，请求主标签不同族的 en-US 不得因「默认回退链可查表」而成功——
// 目标 locale 自身无任何资源表即失败。
func TestResolver_Switch_StrictDefaultFallback(t *testing.T) {
	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config.json")
	dir := filepath.Join(tmp, DefaultDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTable(t, filepath.Join(dir, "zh-CN.json"), map[string]string{"设置与选项": "简体"})

	cfg := newI18nConfig()
	cfg.I18n.Locale = "zh-CN" // 默认/启动选中都是 zh-CN，目录里也只有 zh-CN
	r := NewResolver(cfg, configPath)
	_ = r.StartupResolve("")

	// 前置证明：默认回退链确实能服务 en-US 请求（从严判定拒绝的不是「查不到值」）
	translator := r.catalog.NewTranslator("en-US", "zh-CN")
	if got := translator.Translate("设置与选项"); got != "简体" {
		t.Fatalf("precondition: fallback chain should serve en-US via zh-CN default, got %q", got)
	}

	resolved, err := r.Switch("en-US")
	if resolved != nil {
		t.Errorf("target locale with no table must not resolve, got %+v", resolved)
	}
	if !errors.Is(err, ErrLocaleUnavailable) {
		t.Errorf("expected ErrLocaleUnavailable, got %v", err)
	}
}

func TestResolver_Switch_Success(t *testing.T) {
	r, raw := newEnabledResolver(t)
	startup := r.StartupResolve("") // en-US
	if got := startup.Tooltip; got != "Settings & Options" {
		t.Fatalf("startup tooltip = %q, want en-US translation", got)
	}
	if got := *startup.Menu[0].Text; got != "Open Console" {
		t.Fatalf("startup top-level text = %q, want %q", got, "Open Console")
	}

	// Switch("zh-TW")：成功切换。zh-TW 表缺 "打开控制台" key 且无其他 zh-* 表，
	// 必须回落原文——若实现在启动期 en-US 副本上叠加解析，此处会残留 "Open Console"
	zhTW, err := r.Switch("zh-TW")
	if err != nil {
		t.Fatalf("Switch(zh-TW) failed: %v", err)
	}
	if zhTW == raw || zhTW == startup {
		t.Error("Switch must return a fresh finalized copy, not a shared pointer")
	}
	if got := zhTW.Tooltip; got != "設定與選項" {
		t.Errorf("zh-TW tooltip = %q, want %q", got, "設定與選項")
	}
	if got := *zhTW.Menu[0].Text; got != "打开控制台" {
		t.Errorf("zh-TW top-level text = %q, want original %q (previous output must not leak)", got, "打开控制台")
	}
	if got := *zhTW.Menu[3].Submenu[0].Text; got != "結束應用程式" {
		t.Errorf("zh-TW nested text = %q, want %q", got, "結束應用程式")
	}
	if got := *zhTW.Menu[2].Text; got != "在线文档" {
		t.Errorf("key missing everywhere must fall back to original text, got %q", got)
	}
	if zhTW.Menu[0].ID != raw.Menu[0].ID || zhTW.Menu[3].Submenu[0].ID != raw.Menu[3].Submenu[0].ID {
		t.Error("Switch must preserve menu item ID structure")
	}

	// 原始树永不被写穿（Switch 之后复查）
	if raw.Tooltip != "设置与选项" || *raw.Menu[0].Text != "打开控制台" {
		t.Error("Switch mutated the original config tree")
	}

	// 切回 en-US：从原始树重解析，译文与启动期一致
	enUS, err := r.Switch("en-US")
	if err != nil {
		t.Fatalf("Switch(en-US) failed: %v", err)
	}
	if enUS.Tooltip != startup.Tooltip || *enUS.Menu[0].Text != *startup.Menu[0].Text {
		t.Error("switch back to startup locale must reproduce startup content")
	}

	// 再次 Switch zh-TW：连续往返切换后仍不得叠加解析
	zhTWAgain, err := r.Switch("zh-TW")
	if err != nil {
		t.Fatalf("second Switch(zh-TW) failed: %v", err)
	}
	if got := *zhTWAgain.Menu[0].Text; got != "打开控制台" {
		t.Errorf("repeated round-trip switch leaked previous output: %q, want original %q", got, "打开控制台")
	}

	// 同 locale 重复 Switch：纯函数语义，两次结果内容一致（no-op 判断由调用方负责）
	enUSAgain, err := r.Switch("en-US")
	if err != nil {
		t.Fatalf("repeated Switch(en-US) failed: %v", err)
	}
	if enUSAgain == enUS {
		t.Error("repeated Switch must still produce a fresh copy")
	}
	if enUSAgain.Tooltip != enUS.Tooltip || *enUSAgain.Menu[0].Text != *enUS.Menu[0].Text {
		t.Error("repeated Switch to the same locale must produce identical content")
	}

	// 启动期选中 locale 不受 Switch 影响（StartupLocale 语义 = 启动期定稿结果）
	if got := r.StartupLocale(); got != "en-US" {
		t.Errorf("StartupLocale after Switch = %q, want startup selection %q", got, "en-US")
	}
}

// TestCatalog_HasTableFor hasTableFor 从严判定（Switch 可用性的唯一判据）：
// 精确命中、主标签命中算可用；仅默认回退命中不算可用。
func TestCatalog_HasTableFor(t *testing.T) {
	catalog := newTestCatalog(t, map[string]string{
		"zh-TW": `{"k": "繁"}`,
	})

	t.Run("exact_match", func(t *testing.T) {
		if !catalog.hasTableFor("zh-TW") {
			t.Error("exact table hit must be available")
		}
	})

	t.Run("primary_tag_match", func(t *testing.T) {
		if !catalog.hasTableFor("zh-CN") {
			t.Error("zh-CN must hit the zh-TW table via primary tag match")
		}
	})

	t.Run("default_fallback_does_not_count", func(t *testing.T) {
		// 目录里只有 zh-TW：fr-FR 自身无任何表。构造 fr-FR 为默认回退的 Translator
		// 证明回退链查表能命中——但 hasTableFor 仍必须返回 false：
		// 「回退可用」不等于「目标 locale 资源可用」
		translator := catalog.NewTranslator("fr-FR", "zh-TW")
		if got := translator.Translate("k"); got != "繁" {
			t.Fatalf("precondition: fallback chain should serve fr-FR via zh-TW default, got %q", got)
		}
		if catalog.hasTableFor("fr-FR") {
			t.Error("locale with no table of its own must be unavailable despite fallback capability")
		}
	})

	t.Run("empty_and_invalid_inputs", func(t *testing.T) {
		if catalog.hasTableFor("") {
			t.Error("empty locale must be unavailable")
		}
		empty := &Catalog{}
		if empty.hasTableFor("zh-TW") {
			t.Error("empty catalog must be unavailable for any locale")
		}
		var nilCatalog *Catalog
		if nilCatalog.hasTableFor("zh-TW") {
			t.Error("nil catalog must be unavailable for any locale")
		}
	})
}
