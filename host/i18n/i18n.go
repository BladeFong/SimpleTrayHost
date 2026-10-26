// Package i18n 提供托盘菜单/tooltip 多语言文案解析能力：
// 语言标签归一化、系统语言探测、多语言资源加载与回退链查表，
// 同时覆盖启动期定稿（StartupResolve/ResolveConfig）与运行期语言热切换
// （Resolver.Switch，父进程经 IPC setLocale 触发）。
//
// 启动期：ResolveConfig 依据选中语言把 config 树的 text/tooltip 预解析成
// 定稿副本，MenuEngine 与托盘层对 i18n 零感知。
// 运行期：main 持有启动期构建的 Resolver（原始 config 树 + 资源目录常驻内存），
// setLocale 到达时以新 locale 重解析出定稿副本并原子替换当前菜单引擎。
package i18n

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// DefaultDir i18n 资源目录的缺省名称（相对配置文件所在目录）。
const DefaultDir = "i18n"

// NormalizeTag 将任意语言标签归一化为标准 BCP47 风格：
// 去除 POSIX codeset/modifier（zh_CN.UTF-8 → zh-CN、C、POSIX → ""），
// 分隔符统一为 "-"，语言主标签小写、script 首字母大写、region 大写。
// 归一化后的标签用于目录索引、大小写不敏感比较与回退匹配。
func NormalizeTag(tag string) string {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return ""
	}

	// 剥离 POSIX 修饰符（@euro 等）与 codeset（.UTF-8 等）
	if idx := strings.IndexByte(tag, '@'); idx >= 0 {
		tag = tag[:idx]
	}
	if idx := strings.IndexByte(tag, '.'); idx >= 0 {
		tag = tag[:idx]
	}

	// 分隔符统一：下划线与连字符等价
	fields := strings.FieldsFunc(tag, func(r rune) bool {
		return r == '_' || r == '-'
	})
	if len(fields) == 0 {
		return ""
	}

	// C / POSIX 等 POSIX 保留 locale 不是语言标签，视为探测失败
	lang := strings.ToLower(fields[0])
	if lang == "c" || lang == "posix" {
		return ""
	}

	normalized := make([]string, 0, len(fields))
	normalized = append(normalized, lang)
	// 语言位之后：script（4 字母）首字母大写；紧随语言或 script 的 2~3 位
	// region 大写；其余（变体、扩展、private-use 单例如 zh-x-foo 的子标签）
	// 统一小写，修复 private-use 子标签被误大写的问题
	expectRegion := true
	for _, f := range fields[1:] {
		switch {
		case len(f) == 4:
			// script 子标签（如 Hans/Hant）首字母大写（纯数字 4 位变体不受大小写影响）
			normalized = append(normalized, strings.ToUpper(f[:1])+strings.ToLower(f[1:]))
		case expectRegion && len(f) >= 2 && len(f) <= 3:
			normalized = append(normalized, strings.ToUpper(f))
			expectRegion = false
		default:
			normalized = append(normalized, strings.ToLower(f))
			expectRegion = false
		}
	}
	return strings.Join(normalized, "-")
}

// PrimaryTag 返回归一化标签的语言主标签（zh-CN → zh）；输入空串返回空串。
func PrimaryTag(tag string) string {
	normalized := NormalizeTag(tag)
	if normalized == "" {
		return ""
	}
	primary, _, _ := strings.Cut(normalized, "-")
	return primary
}

// sharedSubtags 计算两个归一化标签的前缀子标签重合数（用于主标签回退时挑选最接近的资源）。
func sharedSubtags(a, b string) int {
	as := strings.Split(a, "-")
	bs := strings.Split(b, "-")
	n := 0
	for n < len(as) && n < len(bs) && strings.EqualFold(as[n], bs[n]) {
		n++
	}
	return n
}

// Catalog 持有启动期一次性读入的多语言资源表：归一化 locale → (key → 文案)。
type Catalog struct {
	tables map[string]map[string]string
}

// LoadCatalog 从目录一次性加载全部 <BCP47>.json 资源文件。
// 每个文件为扁平的 key → 字符串 map；文件名（去 .json 后缀）经归一化后作为索引键。
// 单个文件解析失败时跳过该文件并返回错误摘要，不中断整体加载。
func LoadCatalog(dir string) (*Catalog, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	catalog := &Catalog{tables: make(map[string]map[string]string)}
	var skipped []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".json") {
			continue
		}
		tag := NormalizeTag(strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())))
		if tag == "" {
			skipped = append(skipped, entry.Name())
			continue
		}

		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			skipped = append(skipped, entry.Name())
			continue
		}
		var table map[string]string
		if err := json.Unmarshal(data, &table); err != nil {
			skipped = append(skipped, entry.Name())
			continue
		}
		catalog.tables[tag] = table
	}

	var errOut error
	if len(skipped) > 0 {
		errOut = &PartialLoadError{Files: skipped}
	}
	return catalog, errOut
}

// PartialLoadError 表示部分资源文件被跳过（读取失败、文件名非法或 JSON 损坏）。
type PartialLoadError struct {
	Files []string
}

func (e *PartialLoadError) Error() string {
	return "i18n: skipped invalid resource files: " + strings.Join(e.Files, ", ")
}

// IsEmpty 报告目录中是否存在任何可用资源表。
func (c *Catalog) IsEmpty() bool {
	return c == nil || len(c.tables) == 0
}

// hasTableFor 报告目标 locale 能否从目录中命中资源表（精确匹配或语言主标签
// 匹配，如 zh-CN 命中任一 zh-* 资源）。不含默认 locale 兜底——那属于「回退
// 可用」而非「目标 locale 资源可用」，运行期显式切换请求按目标 locale 从严判定。
func (c *Catalog) hasTableFor(locale string) bool {
	if c.IsEmpty() || locale == "" {
		return false
	}
	if _, ok := c.tables[locale]; ok {
		return true
	}
	primary := PrimaryTag(locale)
	if primary == "" {
		return false
	}
	for tag := range c.tables {
		if PrimaryTag(tag) == primary {
			return true
		}
	}
	return false
}

// Translator 绑定「选中 locale + 默认 locale」的查表器，承载完整回退链：
// 选中 locale 精确匹配 → 选中 locale 语言主标签匹配（zh-CN 找不到取 zh-* 中
// 前缀重合最多者，并列时按字典序取最小）→ 默认 locale 精确匹配 → 默认 locale
// 主标签匹配 → 查不到（由调用方以原文兜底）。
type Translator struct {
	catalog  *Catalog
	selected string // 归一化后的选中 locale，可为空
	fallback string // 归一化后的默认 locale，可为空
}

// NewTranslator 构建绑定选中/默认 locale 的查表器；两个标签均会归一化。
func (c *Catalog) NewTranslator(selected, fallback string) *Translator {
	if c == nil {
		c = &Catalog{tables: make(map[string]map[string]string)}
	}
	return &Translator{
		catalog:  c,
		selected: NormalizeTag(selected),
		fallback: NormalizeTag(fallback),
	}
}

// Translate 依据回退链查表；所有环节都未命中时返回 key 原文（原文兜底）。
func (t *Translator) Translate(key string) string {
	if translated, ok := t.lookup(key); ok {
		return translated
	}
	return key
}

func (t *Translator) lookup(key string) (string, bool) {
	if t == nil || t.catalog.IsEmpty() || key == "" {
		return "", false
	}

	// 1. 选中 locale 精确匹配
	if t.selected != "" {
		if table, ok := t.catalog.tables[t.selected]; ok {
			if v, ok := table[key]; ok {
				return v, true
			}
		}
		// 2. 选中 locale 语言主标签匹配（zh-CN → zh-* 任一，确定性挑选）
		if v, ok := t.lookupByPrimary(t.selected, key); ok {
			return v, true
		}
	}

	// 3. 默认 locale 精确匹配（与选中相同或选中为空时天然收敛）
	if t.fallback != "" {
		if table, ok := t.catalog.tables[t.fallback]; ok {
			if v, ok := table[key]; ok {
				return v, true
			}
		}
		if v, ok := t.lookupByPrimary(t.fallback, key); ok {
			return v, true
		}
	}

	return "", false
}

// lookupByPrimary 在目录中寻找与 locale 主标签相同的候选资源，
// 按前缀子标签重合数降序、并列时按标签字典序升序取第一个，保证结果确定。
func (t *Translator) lookupByPrimary(locale, key string) (string, bool) {
	primary := PrimaryTag(locale)
	if primary == "" {
		return "", false
	}

	var candidates []string
	for tag := range t.catalog.tables {
		if PrimaryTag(tag) == primary {
			candidates = append(candidates, tag)
		}
	}
	if len(candidates) == 0 {
		return "", false
	}

	sort.Slice(candidates, func(i, j int) bool {
		sharedI := sharedSubtags(locale, candidates[i])
		sharedJ := sharedSubtags(locale, candidates[j])
		if sharedI != sharedJ {
			return sharedI > sharedJ
		}
		return candidates[i] < candidates[j]
	})

	for _, tag := range candidates {
		if tag == locale {
			continue // 精确匹配已在上一环节尝试过
		}
		if v, ok := t.catalog.tables[tag][key]; ok {
			return v, true
		}
	}
	return "", false
}
