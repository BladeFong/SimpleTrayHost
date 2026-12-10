// resolver.go 提供同时服务启动期定稿与运行期语言热切换的解析器：
// 持有启动期一次性读定的原始 config 树与 i18n 资源目录，运行期切换不触盘、
// 不重读文件系统，全部以内存快照重解析。
package i18n

import (
	"errors"
	"fmt"

	"simple-tray-host/config"
)

// Resolver 切换失败与无操作的哨兵错误，供调用方映射为 IPC 错误码：
//   - ErrNoI18nBlock：config 未启用 i18n 块，无任何语言相关文案可切换（协议语义为 no-op + ack）；
//   - ErrInvalidLocaleTag：locale 归一化后为空（如 "C"、"POSIX"），不是合法语言标签；
//   - ErrLocaleUnavailable：目标 locale（精确或语言主标签）在目录中无任何可用资源表。
//
// 后两者均表示宿主必须保持当前菜单与 tooltip 原样不变。
var (
	ErrNoI18nBlock       = errors.New("i18n: config has no i18n block")
	ErrInvalidLocaleTag  = errors.New("i18n: locale tag is invalid")
	ErrLocaleUnavailable = errors.New("i18n: requested locale has no usable resources")
)

// Resolver 持有「原始 config 树 + 已加载资源目录」，同时支撑两类解析：
// 启动期 StartupResolve（沿用 ResolveConfig 语义，含软降级）与运行期 Switch
// （父进程 setLocale 触发的显式 locale 重解析）。原始树与资源目录自启动起
// 常驻内存，Switch 不做任何磁盘 IO。
type Resolver struct {
	raw      *config.Config // 原始未定稿 config 树（深拷贝基线，永不被写穿）
	catalog  *Catalog       // 启动期一次性加载的资源目录；未启用 i18n 块时为 nil
	dir      string         // 资源目录的最终解析路径（软降级告警用）
	fallback string         // 归一化后的默认 locale（config i18n.default）
	enabled  bool           // raw.I18n != nil

	startupLocale string // StartupResolve 定稿实际生效的 locale（显式选中，或无选中时命中的默认回退语言）；未启用/软降级/无可用资源表时为空串
}

// NewResolver 启动期构建解析器：启用 i18n 块时一次性加载资源目录
// （目录缺失/全损坏的告警语义与既往 ResolveConfig 完全一致）；
// 未启用 i18n 块时返回 disabled 解析器，StartupResolve 原样透传原始树、
// Switch 返回 ErrNoI18nBlock。raw 为 nil 时透传 nil。
func NewResolver(raw *config.Config, configPath string) *Resolver {
	switch {
	case raw == nil:
		return &Resolver{}
	case raw.I18n == nil:
		// 未启用 i18n 块：不加载资源目录（无告警），但保留原始树指针，
		// 保证 StartupResolve 的同指针透传语义（向后兼容契约）
		return &Resolver{raw: raw}
	}
	catalog, dir := loadCatalogFor(raw, configPath)
	return &Resolver{
		raw:      raw,
		catalog:  catalog,
		dir:      dir,
		fallback: NormalizeTag(raw.I18n.Default),
		enabled:  true,
	}
}

// Enabled 报告 config 是否启用了 i18n 块。
func (r *Resolver) Enabled() bool {
	return r != nil && r.enabled
}

// StartupLocale 返回启动期定稿「实际生效」的 locale（归一化形式）：
// 显式选中优先；无显式选中但默认回退语言在目录中有资源表时，取该默认语言。
// 未启用 i18n 块、资源目录缺失/全损坏软降级、或选中与默认在目录中均无资源表时
// 返回空串——此时菜单展示的均为 config 原文，没有任何语言生效。
// 运行期 setLocale 幂等判定据此对齐「当前生效语言」，避免默认回退下重复切换触发无谓原生重建。
func (r *Resolver) StartupLocale() string {
	return r.startupLocale
}

// StartupResolve 启动期文案定稿：依据 --locale 启动参数 / config i18n.locale
// 的优先级决策选中 locale（DecideLocale 语义），把菜单与 tooltip
// 预解析成定稿副本；资源目录不可用时软降级原样返回原始树（stderr 警告），
// 行为与既往 ResolveConfig 完全一致。
func (r *Resolver) StartupResolve(flagLocale string) *config.Config {
	if !r.Enabled() {
		return r.raw
	}
	if r.catalog.IsEmpty() {
		warnf("no usable i18n resources in %q, falling back to inline config texts", r.dir)
		return r.raw
	}

	selected := DecideLocale(r.raw, flagLocale)
	r.startupLocale = effectiveLocale(selected, r.fallback, r.catalog)
	return r.resolveWith(selected)
}

// Switch 运行期语言热切换：以显式目标 locale 重解析定稿副本（不触盘、
// 忽略 config i18n.locale 与启动期 --locale）。
//
// 返回错误时（ErrInvalidLocaleTag / ErrLocaleUnavailable）调用方应保持当前
// 菜单与 tooltip 不变；返回成功时副本即新语言的完整菜单 + tooltip 定稿，
// 菜单项 ID 结构与原始 config 保持一致，替换后既有 update 消息按 ID 继续命中。
func (r *Resolver) Switch(locale string) (*config.Config, error) {
	if !r.Enabled() {
		return nil, ErrNoI18nBlock
	}
	tag := NormalizeTag(locale)
	if tag == "" {
		return nil, fmt.Errorf("%w: %q", ErrInvalidLocaleTag, locale)
	}
	if !r.catalog.hasTableFor(tag) {
		return nil, fmt.Errorf("%w: %q", ErrLocaleUnavailable, tag)
	}
	return r.resolveWith(tag), nil
}

// effectiveLocale 报告定稿「实际生效」的语言：显式选中且在目录中有资源表 → 选中；
// 否则默认回退语言在目录中有资源表 → 默认；否则空串（菜单为 config 原文）。
// 与 resolveWith 的查表回退链同源（都以「目录是否有该族资源表」为准），
// 使 setLocale 幂等判定与实际渲染语言对齐，不再把「显式选中」与「实际生效」混为一谈。
func effectiveLocale(selected, fallback string, catalog *Catalog) string {
	if selected != "" && catalog.hasTableFor(selected) {
		return selected
	}
	if fallback != "" && catalog.hasTableFor(fallback) {
		return fallback
	}
	return ""
}

// resolveWith 以「选中 locale + 默认 locale」构建查表器并对原始树深拷贝定稿，
// 是启动期与运行期共用的唯一重解析核心。
func (r *Resolver) resolveWith(selected string) *config.Config {
	translator := r.catalog.NewTranslator(selected, r.fallback)
	resolved := cloneConfig(r.raw)
	applyTranslations(resolved, translator)
	return resolved
}
