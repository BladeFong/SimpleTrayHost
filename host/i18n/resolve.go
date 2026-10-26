package i18n

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"simple-tray-host/config"
)

// DetectSystemLocale 返回当前操作系统的 UI 语言标签（BCP47 归一化形式）。
// 平台实现：Linux 读 LC_ALL/LC_MESSAGES/LANG；Windows 调
// GetUserPreferredUILanguages；macOS exec `defaults read -g AppleLocale`。
// 探测失败静默返回空串，调用方自行回退。
func DetectSystemLocale() string {
	return detectSystemLocale()
}

// DecideLocale 决策最终选中 locale（仅决策，不做文案替换）。
// 优先级：--locale 启动参数 > config i18n.locale 显式指定 > 系统语言自动探测；
// 三者均未产出有效标签时返回空串（查表链随后仅走默认 locale 与原文兜底）。
// 输入 cfg 为 nil 或未启用 i18n 块时同样返回空串。
// 探测调用保持惰性：前置优先级命中时不再触发系统语言探测。
func DecideLocale(cfg *config.Config, flagLocale string) string {
	if tag := NormalizeTag(flagLocale); tag != "" {
		return tag
	}
	if tag := NormalizeTag(i18nLocaleOf(cfg)); tag != "" {
		return tag
	}
	return DetectSystemLocale()
}

func i18nLocaleOf(cfg *config.Config) string {
	if cfg == nil || cfg.I18n == nil {
		return ""
	}
	return cfg.I18n.Locale
}

// ResolveConfig 启动期文案定稿的向后兼容入口：等价于 NewResolver(cfg, configPath)
// 后立即 StartupResolve(flagLocale)。运行期语言热切换请复用同一 Resolver 实例
// 调用 Switch，避免重复加载资源目录（原始树与资源快照必须单一事实源）。
func ResolveConfig(cfg *config.Config, flagLocale, configPath string) *config.Config {
	return NewResolver(cfg, configPath).StartupResolve(flagLocale)
}

// loadCatalogFor 依据 config 的 i18n.dir 解析资源目录并一次性加载全部资源。
// dir 缺省为 DefaultDir；相对路径基于配置文件所在目录寻址（与图标路径解析规则一致）。
func loadCatalogFor(cfg *config.Config, configPath string) (*Catalog, string) {
	dir := strings.TrimSpace(cfg.I18n.Dir)
	if dir == "" {
		dir = DefaultDir
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(filepath.Dir(configPath), dir)
	}

	catalog, err := LoadCatalog(dir)
	if err != nil {
		var partial *PartialLoadError
		switch {
		case errors.As(err, &partial) && !catalog.IsEmpty():
			// 部分文件损坏：保留可用资源，仅记录告警
			warnf("%v", partial)
		case errors.As(err, &partial):
			// 目录可读但全部资源文件均不可用：如实说明逐文件损坏的原因，
			// 与目录不可读的分支区分，便于业务侧定位资源问题
			warnf("all i18n resource files in %q are unusable: %v", dir, partial)
		default:
			warnf("failed to read i18n resource dir %q: %v", dir, err)
		}
	}
	return catalog, dir
}

// applyTranslations 深遍历定稿副本，替换 tooltip 与全部菜单项文本。
// 入参必须是 ResolveConfig 产出的私有副本，禁止传入共享的原始 config。
func applyTranslations(cfg *config.Config, translator *Translator) {
	cfg.Tooltip = translator.Translate(cfg.Tooltip)
	for i := range cfg.Menu {
		translateMenuItem(&cfg.Menu[i], translator)
	}
}

func translateMenuItem(item *config.MenuItem, translator *Translator) {
	if item.IsSeparator() {
		return
	}
	*item.Text = translator.Translate(*item.Text)
	for i := range item.Submenu {
		translateMenuItem(&item.Submenu[i], translator)
	}
}

// cloneConfig 深拷贝 config 树，保证 i18n 定稿不污染原始配置
// （MenuItem.Text/Checked 为指针字段，需逐项复制）。
func cloneConfig(cfg *config.Config) *config.Config {
	cloned := *cfg
	if cfg.I18n != nil {
		i18nCopy := *cfg.I18n
		cloned.I18n = &i18nCopy
	}
	cloned.Menu = cloneMenuItems(cfg.Menu)
	return &cloned
}

func cloneMenuItems(items []config.MenuItem) []config.MenuItem {
	if items == nil {
		return nil
	}
	cloned := make([]config.MenuItem, len(items))
	for i := range items {
		cloned[i] = items[i]
		if items[i].Text != nil {
			text := *items[i].Text
			cloned[i].Text = &text
		}
		if items[i].Checked != nil {
			checked := *items[i].Checked
			cloned[i].Checked = &checked
		}
		cloned[i].Submenu = cloneMenuItems(items[i].Submenu)
	}
	return cloned
}

// warnf 输出非致命 stderr 警告；与宿主既有软降级路径（图标加载失败）保持同风格。
func warnf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "warning: "+format+"\n", args...)
}
