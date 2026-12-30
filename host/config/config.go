package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// Sentinel errors for configuration validation.
var (
	ErrNilConfig        = errors.New("config is nil")
	ErrMissingIcon      = errors.New("icon is required")
	ErrMissingTooltip   = errors.New("tooltip is required")
	ErrMissingMenu      = errors.New("menu is required")
	ErrDuplicateID      = errors.New("duplicate menu item id")
	ErrInvalidItem      = errors.New("invalid menu item")
	ErrInvalidLeftClick = errors.New("invalid leftClick target")
)

// leftClick 配置的保留取值：其余非空值均视为目标菜单项 id。
const (
	// LeftClickFirst 触发顶层菜单中的第一个可响应项（省略 leftClick 时的默认行为）。
	LeftClickFirst = "first"
	// LeftClickNone 禁用托盘图标左键单击响应。
	LeftClickNone = "none"
)

// MenuItem represents a single item in the system tray menu:
// separator, browser URL action, IPC click action, or submenu container.
type MenuItem struct {
	ID       string     `json:"id,omitempty"`
	Text     *string    `json:"text"`
	Icon     string     `json:"icon,omitempty"`
	URL      string     `json:"url,omitempty"`
	Disabled bool       `json:"disabled,omitempty"`
	Checked  *bool      `json:"checked,omitempty"`
	Submenu  []MenuItem `json:"submenu,omitempty"`
}

// I18n 描述启动期多语言文案解析的可选配置块。
// 启用后，菜单项 text 与顶层 tooltip 的值将作为 key 到选中语言的
// <BCP47>.json 资源中查表定稿；未启用（i18n 为 nil）时行为与既往完全一致。
type I18n struct {
	// Dir 指定多语言资源目录，相对路径基于配置文件所在目录寻址；缺省为 "i18n"。
	Dir string `json:"dir,omitempty"`
	// Locale 显式指定 UI 语言标签（BCP47）。宿主不自动探测系统语言；
	// 运行时优先级：--locale 启动参数 > 此字段；两者均未指定时不选中任何语言，
	// 仅走 Default 回退与原文兜底。
	Locale string `json:"locale,omitempty"`
	// Default 指定默认 locale：选中语言查不到 key 时回退到该语言的资源表，
	// 仍查不到则使用 text 原值兜底。
	Default string `json:"default,omitempty"`
}

// Config represents the full configuration structure for simple-tray-host.
type Config struct {
	Schema    string     `json:"$schema,omitempty"`
	Icon      string     `json:"icon"`
	IconDark  string     `json:"iconDark,omitempty"`
	Template  bool       `json:"template,omitempty"`
	LeftClick string     `json:"leftClick,omitempty"`
	I18n      *I18n      `json:"i18n,omitempty"`
	Tooltip   string     `json:"tooltip"`
	Menu      []MenuItem `json:"menu"`
}

// IsSeparator reports whether the menu item represents a visual separator (Text is null).
func (m *MenuItem) IsSeparator() bool {
	return m.Text == nil
}

// IsSubmenu reports whether the menu item is a container with nested submenu items.
func (m *MenuItem) IsSubmenu() bool {
	return len(m.Submenu) > 0
}

// IsURL reports whether the menu item is a browser URL action.
func (m *MenuItem) IsURL() bool {
	return m.URL != ""
}

// IsAction reports whether the menu item is an IPC business action item.
func (m *MenuItem) IsAction() bool {
	return !m.IsSeparator() && m.ID != "" && m.URL == "" && len(m.Submenu) == 0
}

// StringPtr is a helper that returns a pointer to the provided string.
func StringPtr(s string) *string {
	return &s
}

// BoolPtr is a helper that returns a pointer to the provided bool.
func BoolPtr(b bool) *bool {
	return &b
}

// LoadConfig reads the JSON configuration file at path, unmarshals it into Config,
// and performs validation.
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file %q: %w", path, err)
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config JSON from %q: %w", path, err)
	}

	if err := ValidateConfig(&cfg); err != nil {
		return nil, fmt.Errorf("config validation failed for %q: %w", path, err)
	}

	return &cfg, nil
}

// ValidateConfig validates the configuration against required fields and schema rules:
// - Icon, Tooltip, and Menu must not be empty or nil.
// - Performs recursive DFS traversal over the menu tree.
// - Collects all items with non-empty ID and reports an error on duplicate IDs.
// - Enforces constraints for separator (Text == nil), URL action, and submenu items.
func ValidateConfig(cfg *Config) error {
	if cfg == nil {
		return ErrNilConfig
	}
	if strings.TrimSpace(cfg.Icon) == "" {
		return ErrMissingIcon
	}
	if strings.TrimSpace(cfg.Tooltip) == "" {
		return ErrMissingTooltip
	}
	if cfg.Menu == nil {
		return ErrMissingMenu
	}

	seenIDs := make(map[string]bool)
	for i := range cfg.Menu {
		if err := validateMenuItem(&cfg.Menu[i], seenIDs); err != nil {
			return err
		}
	}

	if cfg.LeftClick != "" {
		if cfg.LeftClick != strings.TrimSpace(cfg.LeftClick) {
			return fmt.Errorf("%w: %q cannot have leading or trailing whitespace", ErrInvalidLeftClick, cfg.LeftClick)
		}
		switch cfg.LeftClick {
		case LeftClickFirst, LeftClickNone:
		default:
			if !seenIDs[cfg.LeftClick] {
				return fmt.Errorf("%w: menu item %q not found", ErrInvalidLeftClick, cfg.LeftClick)
			}
		}
	}

	return nil
}

func validateMenuItem(item *MenuItem, seenIDs map[string]bool) error {
	if item == nil {
		return fmt.Errorf("%w: item is nil", ErrInvalidItem)
	}

	// 1. Separator validation: Text == nil
	if item.Text == nil {
		if item.ID != "" {
			return fmt.Errorf("%w: separator cannot have id %q", ErrInvalidItem, item.ID)
		}
		if item.Icon != "" {
			return fmt.Errorf("%w: separator cannot have icon %q", ErrInvalidItem, item.Icon)
		}
		if item.URL != "" {
			return fmt.Errorf("%w: separator cannot have url %q", ErrInvalidItem, item.URL)
		}
		if item.Checked != nil {
			return fmt.Errorf("%w: separator cannot have checked property", ErrInvalidItem)
		}
		if len(item.Submenu) > 0 {
			return fmt.Errorf("%w: separator cannot have submenu", ErrInvalidItem)
		}
		return nil
	}

	// 2. Non-separator item validation
	if strings.TrimSpace(*item.Text) == "" {
		return fmt.Errorf("%w: menu item text cannot be blank", ErrInvalidItem)
	}
	if item.ID != "" && (item.ID != strings.TrimSpace(item.ID) || strings.TrimSpace(item.ID) == "") {
		return fmt.Errorf("%w: menu item id %q cannot be blank or contain leading/trailing whitespace", ErrInvalidItem, item.ID)
	}

	// Submenu item cannot have URL, ID, or Checked
	if len(item.Submenu) > 0 {
		if item.URL != "" {
			return fmt.Errorf("%w: item %q cannot have both submenu and url", ErrInvalidItem, *item.Text)
		}
		if item.ID != "" {
			return fmt.Errorf("%w: submenu container %q cannot have id", ErrInvalidItem, *item.Text)
		}
		if item.Checked != nil {
			return fmt.Errorf("%w: submenu container %q cannot have checked property", ErrInvalidItem, *item.Text)
		}
	}

	// URL item cannot have ID or Checked, and URL must be a valid http or https URL with host
	if item.URL != "" {
		u, err := url.Parse(item.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("%w: item %q has invalid url %q (must be absolute http or https url with host)", ErrInvalidItem, *item.Text, item.URL)
		}
		if item.ID != "" {
			return fmt.Errorf("%w: url item %q cannot have id", ErrInvalidItem, *item.Text)
		}
		if item.Checked != nil {
			return fmt.Errorf("%w: url item %q cannot have checked property", ErrInvalidItem, *item.Text)
		}
	}

	// Checked property is only allowed on valid action items with non-empty ID
	if item.Checked != nil && item.ID == "" {
		return fmt.Errorf("%w: item %q with checked property must have an id", ErrInvalidItem, *item.Text)
	}

	// 3. ID collection and duplicate detection
	if item.ID != "" {
		if seenIDs[item.ID] {
			return fmt.Errorf("%w: %q", ErrDuplicateID, item.ID)
		}
		seenIDs[item.ID] = true
	}

	// 4. Recursive DFS traversal into submenu
	for i := range item.Submenu {
		if err := validateMenuItem(&item.Submenu[i], seenIDs); err != nil {
			return err
		}
	}

	return nil
}
