package i18n

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// writeFiles 在临时目录中落盘一组文件（key 为相对路径，value 为内容），返回目录路径。
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir for %s: %v", path, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	return dir
}

// newTestCatalog 通过 LoadCatalog 从临时目录构建 Catalog（同时覆盖目录加载路径）。
func newTestCatalog(t *testing.T, tables map[string]string) *Catalog {
	t.Helper()
	files := make(map[string]string, len(tables))
	for tag, content := range tables {
		files[tag+".json"] = content
	}
	catalog, err := LoadCatalog(writeFiles(t, files))
	if err != nil {
		t.Fatalf("LoadCatalog: %v", err)
	}
	return catalog
}

func TestNormalizeTag(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		// POSIX 形态剥离
		{name: "posix_codeset", in: "zh_CN.UTF-8", want: "zh-CN"},
		{name: "posix_modifier", in: "en-US@euro", want: "en-US"},
		{name: "posix_codeset_and_modifier", in: "zh_TW.UTF-8@pinyin", want: "zh-TW"},
		{name: "posix_reserved_C", in: "C", want: ""},
		{name: "posix_reserved_POSIX", in: "POSIX", want: ""},
		{name: "posix_reserved_C_lowercase", in: "c", want: ""},
		{name: "posix_reserved_C_with_codeset", in: "C.UTF-8", want: ""},
		{name: "posix_reserved_posix_with_modifier", in: "POSIX@euro", want: ""},

		// script / region 大小写规范
		{name: "script_and_region_from_lowercase", in: "zh-hans-cn", want: "zh-Hans-CN"},
		{name: "canonical_script_region_no_regression", in: "zh-Hans-CN", want: "zh-Hans-CN"},
		{name: "mixed_case_script", in: "ZH-hANS-CN", want: "zh-Hans-CN"},
		{name: "numeric_variant_after_region", in: "de-CH-1901", want: "de-CH-1901"},
		{name: "alphanumeric_variant_lowercased", in: "en-GB-oed", want: "en-GB-oed"},
		{name: "numeric_region", in: "es-419", want: "es-419"},

		// F 返工点：private-use 单例与变体段保持小写、region 保持大写
		{name: "privateuse_singleton_lowercase", in: "zh-x-foo", want: "zh-x-foo"},
		{name: "privateuse_after_region_mixed_case", in: "zh-CN-x-FOO", want: "zh-CN-x-foo"},
		{name: "variant_after_region_lowercase", in: "de-CH-VarIant", want: "de-CH-variant"},

		// 空与退化输入
		{name: "empty", in: "", want: ""},
		{name: "whitespace_only", in: "   ", want: ""},
		{name: "pure_dashes", in: "---", want: ""},
		{name: "pure_underscores", in: "___", want: ""},
		{name: "codeset_only", in: ".UTF-8", want: ""},
		{name: "language_only", in: "zh", want: "zh"},
		{name: "underscore_separator", in: "zh_CN", want: "zh-CN"},
		{name: "trimmed_around", in: "  zh_CN  ", want: "zh-CN"},
		{name: "uppercase_language", in: "ZH", want: "zh"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NormalizeTag(tt.in); got != tt.want {
				t.Errorf("NormalizeTag(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// TestNormalizeTag_CaseInsensitiveEquivalence 大小写与分隔符变体必须归一到同一形态：
// 目录索引与回退匹配都依赖这一等价性。
func TestNormalizeTag_CaseInsensitiveEquivalence(t *testing.T) {
	for _, canonical := range []string{"zh-Hans-CN", "zh-CN", "en-US", "de-CH-1901"} {
		parts := strings.Split(canonical, "-")

		lower := make([]string, len(parts))
		upper := make([]string, len(parts))
		mixed := make([]string, len(parts))
		for i, p := range parts {
			lower[i] = strings.ToLower(p)
			upper[i] = strings.ToUpper(p)
			if i%2 == 0 {
				mixed[i] = strings.ToUpper(p)
			} else {
				mixed[i] = strings.ToLower(p)
			}
		}

		variants := []string{
			strings.Join(lower, "-"),
			strings.Join(upper, "-"),
			strings.Join(mixed, "-"),
			strings.Join(lower, "_"),
			strings.Join(upper, "_"),
			strings.Join(mixed, "_"),
		}
		for _, v := range variants {
			if got := NormalizeTag(v); got != canonical {
				t.Errorf("NormalizeTag(%q) = %q, want canonical %q", v, got, canonical)
			}
		}
	}
}

func TestPrimaryTag(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"zh-CN", "zh"},
		{"zh-Hant-TW", "zh"},
		{"en", "en"},
		{" zh_CN.UTF-8 ", "zh"},
		{"C", ""},
		{"", ""},
		{"---", ""},
	}
	for _, tt := range tests {
		if got := PrimaryTag(tt.in); got != tt.want {
			t.Errorf("PrimaryTag(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestTranslator_FallbackChain 覆盖完整回退链：
// 选中精确 → 选中主标签（重合数降序、并列字典序升序）→ 默认精确 → 默认主标签 → 原文兜底。
func TestTranslator_FallbackChain(t *testing.T) {
	const key = "menu.open"

	tests := []struct {
		name     string
		tables   map[string]string // 归一化 tag → JSON 内容
		selected string
		fallback string
		want     string
	}{
		{
			name:     "selected_exact_hit",
			tables:   map[string]string{"zh-TW": `{"` + key + `":"開啟"}`, "zh-CN": `{"` + key + `":"打开"}`},
			selected: "zh-TW",
			fallback: "",
			want:     "開啟",
		},
		{
			// 契约（docstring）：并列重合数时按字典序升序取第一个。
			// zh-CN 与 zh-Hant/zh-TW 重合数均为 1，"zh-Hant" < "zh-TW"，命中 zh-Hant。
			name:     "selected_primary_tie_lexicographic_min",
			tables:   map[string]string{"zh-Hant": `{"` + key + `":"繁體"}`, "zh-TW": `{"` + key + `":"台灣"}`},
			selected: "zh-CN",
			fallback: "",
			want:     "繁體",
		},
		{
			// 与上一条互补：并列时字典序最小者是 zh-TW 的候选组合。
			name:     "selected_primary_tie_zhTW_is_min",
			tables:   map[string]string{"zh-TW": `{"` + key + `":"台灣"}`, "zh-ZZ": `{"` + key + `":"其他"}`},
			selected: "zh-CN",
			fallback: "",
			want:     "台灣",
		},
		{
			// 重合数降序必须压过字典序：zh-ZZ-x-foo（重合 3）在字典序上大于 zh-AA（重合 1），
			// 但必须因重合更多而胜出。
			name:     "selected_primary_shared_count_beats_lexicographic",
			tables:   map[string]string{"zh-AA": `{"` + key + `":"AA"}`, "zh-ZZ-x-foo": `{"` + key + `":"ZZx"}`},
			selected: "zh-ZZ",
			fallback: "",
			want:     "ZZx",
		},
		{
			// 选中精确表存在但缺该 key：跳过精确环节，进入主标签回退。
			name:     "selected_exact_table_missing_key_falls_to_primary",
			tables:   map[string]string{"zh-CN": `{"other":"x"}`, "zh-TW": `{"` + key + `":"台灣"}`},
			selected: "zh-CN",
			fallback: "",
			want:     "台灣",
		},
		{
			name:     "fallback_default_exact_hit",
			tables:   map[string]string{"zh-CN": `{"` + key + `":"打开"}`},
			selected: "ja-JP",
			fallback: "zh-CN",
			want:     "打开",
		},
		{
			// 默认 locale 的主标签回退：zh-HK 无表，zh-CN/zh-TW 并列，取字典序最小 zh-CN。
			name:     "fallback_default_primary_tie",
			tables:   map[string]string{"zh-CN": `{"` + key + `":"打开"}`, "zh-TW": `{"` + key + `":"台灣"}`},
			selected: "ja-JP",
			fallback: "zh-HK",
			want:     "打开",
		},
		{
			// 选中与默认均无命中：原文兜底（返回 key 本身）。
			name:     "total_miss_returns_key",
			tables:   map[string]string{"zh-CN": `{"` + key + `":"打开"}`},
			selected: "ja-JP",
			fallback: "en-GB",
			want:     key,
		},
		{
			// 选中/默认标签经归一化后匹配（ZH-cn → zh-CN）。
			name:     "selected_normalized_before_lookup",
			tables:   map[string]string{"zh-CN": `{"` + key + `":"打开"}`},
			selected: "ZH-cn",
			fallback: "",
			want:     "打开",
		},
		{
			// 选中命中失败后走默认，即使选中主标签存在其他资源也不越过默认精确优先级——
			// 默认精确表在选中主标签之后尝试：选中主标签先命中则直接返回。
			name:     "selected_primary_beats_default_exact",
			tables:   map[string]string{"zh-TW": `{"` + key + `":"台灣"}`, "en-US": `{"` + key + `":"Open"}`},
			selected: "zh-CN",
			fallback: "en-US",
			want:     "台灣",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			catalog := newTestCatalog(t, tt.tables)
			tr := catalog.NewTranslator(tt.selected, tt.fallback)
			if got := tr.Translate(key); got != tt.want {
				t.Errorf("Translate(%q) = %q, want %q", key, got, tt.want)
			}
		})
	}
}

// TestTranslator_DeterministicAcrossCalls 同一输入反复调用结果必须一致：
// 候选来自 map 遍历，排序缺失或排序不稳定会在此暴露（防 map 随机性回归）。
func TestTranslator_DeterministicAcrossCalls(t *testing.T) {
	catalog := newTestCatalog(t, map[string]string{
		"zh-Hant": `{"menu.open":"繁體","menu.close":"關閉"}`,
		"zh-HK":   `{"menu.open":" HK"}`,
		"zh-MO":   `{"menu.open":"MO"}`,
		"zh-TW":   `{"menu.open":"台灣"}`,
	})
	tr := catalog.NewTranslator("zh-CN", "")

	const iterations = 50
	wantOpen := " HK" // 并列重合 1 时字典序最小者 zh-HK
	wantClose := "關閉" // 仅 zh-Hant 含此 key
	for i := 0; i < iterations; i++ {
		if got := tr.Translate("menu.open"); got != wantOpen {
			t.Fatalf("iteration %d: Translate(menu.open) = %q, want stable %q", i, got, wantOpen)
		}
		if got := tr.Translate("menu.close"); got != wantClose {
			t.Fatalf("iteration %d: Translate(menu.close) = %q, want stable %q", i, got, wantClose)
		}
	}
}

// TestTranslator_MissKeyNotPoisoned 原文兜底不得改变 key 内容，且空目录/nil 查表器安全。
func TestTranslator_MissKeyNotPoisoned(t *testing.T) {
	empty := &Catalog{}
	tr := empty.NewTranslator("zh-CN", "en-US")
	if got := tr.Translate("plain.key"); got != "plain.key" {
		t.Errorf("empty catalog: Translate = %q, want key passthrough", got)
	}
	if !empty.IsEmpty() {
		t.Error("empty catalog reported non-empty")
	}

	var nilTranslator *Translator
	if got := nilTranslator.Translate("any"); got != "any" {
		t.Errorf("nil translator: Translate = %q, want key passthrough", got)
	}
	if !(*Catalog)(nil).IsEmpty() {
		t.Error("nil catalog must report empty")
	}
}

func TestLoadCatalog(t *testing.T) {
	t.Run("normal_load", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{
			"zh-CN.json":  `{"k":"v"}`,
			"ZH-TW.json":  `{"k":"tw"}`, // 文件名大小写经归一化收敛
			"notes.txt":   `not a resource`,
			"README.md":   `not a resource`,
		})
		if err := os.MkdirAll(filepath.Join(dir, "nested"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "nested", "fr-FR.json"), []byte(`{}`), 0o644); err != nil {
			t.Fatal(err)
		}

		catalog, err := LoadCatalog(dir)
		if err != nil {
			t.Fatalf("LoadCatalog: %v", err)
		}
		if catalog.IsEmpty() {
			t.Fatal("expected non-empty catalog")
		}
		tr := catalog.NewTranslator("zh-CN", "")
		if got := tr.Translate("k"); got != "v" {
			t.Errorf("zh-CN table: got %q, want %q", got, "v")
		}
		tr = catalog.NewTranslator("zh-TW", "")
		if got := tr.Translate("k"); got != "tw" {
			t.Errorf("zh-TW table (from ZH-TW.json): got %q, want %q", got, "tw")
		}
		// 非资源文件与子目录不得进入目录索引
		for _, absent := range []string{"notes", "README", "fr-FR"} {
			if _, ok := catalog.tables[absent]; ok {
				t.Errorf("unexpected table %q loaded from non-resource entry", absent)
			}
		}
	})

	t.Run("missing_dir", func(t *testing.T) {
		catalog, err := LoadCatalog(filepath.Join(t.TempDir(), "absent-i18n"))
		if err == nil {
			t.Fatal("expected error for missing dir")
		}
		var partial *PartialLoadError
		if errors.As(err, &partial) {
			t.Errorf("missing dir must not be a PartialLoadError, got %v", err)
		}
		if catalog != nil {
			t.Errorf("expected nil catalog for missing dir, got %+v", catalog)
		}
	})

	t.Run("single_corrupt_file_others_usable", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{
			"zh-CN.json":  `{"k":"v"}`,
			"broken.json": `{"k": truncated`,
		})

		catalog, err := LoadCatalog(dir)
		var partial *PartialLoadError
		if !errors.As(err, &partial) {
			t.Fatalf("expected *PartialLoadError, got %v", err)
		}
		if len(partial.Files) != 1 || partial.Files[0] != "broken.json" {
			t.Errorf("PartialLoadError.Files = %v, want [broken.json]", partial.Files)
		}
		if catalog == nil || catalog.IsEmpty() {
			t.Fatal("usable files must still be loaded alongside PartialLoadError")
		}
		if got := catalog.NewTranslator("zh-CN", "").Translate("k"); got != "v" {
			t.Errorf("surviving table lookup = %q, want %q", got, "v")
		}
	})

	t.Run("all_files_corrupt", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{
			"a.json": `{bad`,
			"b.json": `[1,2]`, // 合法 JSON 但不是 key→string map
		})

		catalog, err := LoadCatalog(dir)
		var partial *PartialLoadError
		if !errors.As(err, &partial) {
			t.Fatalf("expected *PartialLoadError, got %v", err)
		}
		if len(partial.Files) != 2 {
			t.Errorf("PartialLoadError.Files = %v, want both a.json and b.json", partial.Files)
		}
		if catalog == nil {
			t.Fatal("catalog must be non-nil even when empty")
		}
		if !catalog.IsEmpty() {
			t.Error("catalog with only corrupt files must be empty")
		}
	})

	t.Run("invalid_filename_skipped", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{
			"zh-CN.json": `{"k":"v"}`,
			"C.json":     `{"k":"c"}`,   // POSIX 保留名，归一化为空
			"---.json":   `{"k":"sep"}`, // 纯分隔符，归一化为空
		})

		catalog, err := LoadCatalog(dir)
		var partial *PartialLoadError
		if !errors.As(err, &partial) {
			t.Fatalf("expected *PartialLoadError for invalid filenames, got %v", err)
		}
		if len(partial.Files) != 2 {
			t.Errorf("PartialLoadError.Files = %v, want [---.json C.json]", partial.Files)
		}
		if got := catalog.NewTranslator("zh-CN", "").Translate("k"); got != "v" {
			t.Errorf("valid file must load alongside skips, got %q", got)
		}
	})

	t.Run("unreadable_file_skipped", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("unix permission bits are not enforced on windows")
		}
		if os.Geteuid() == 0 {
			t.Skip("permission-based skip is not effective when running as root")
		}
		dir := writeFiles(t, map[string]string{
			"zh-CN.json": `{"k":"v"}`,
		})
		locked := filepath.Join(dir, "locked.json")
		if err := os.WriteFile(locked, []byte(`{"k":"x"}`), 0o000); err != nil {
			t.Fatal(err)
		}

		catalog, err := LoadCatalog(dir)
		var partial *PartialLoadError
		if !errors.As(err, &partial) {
			t.Fatalf("expected *PartialLoadError for unreadable file, got %v", err)
		}
		if len(partial.Files) != 1 || partial.Files[0] != "locked.json" {
			t.Errorf("PartialLoadError.Files = %v, want [locked.json]", partial.Files)
		}
		if got := catalog.NewTranslator("zh-CN", "").Translate("k"); got != "v" {
			t.Errorf("readable table must survive, got %q", got)
		}
	})
}
