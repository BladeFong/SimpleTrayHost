package config_test

import (
	"bytes"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"simple-tray-host/config"
)

func TestLoadConfig_ValidFile(t *testing.T) {
	// 1. Test loading existing common config file
	repoRelPath := filepath.Join("..", "..", "resources", "common", "config.json")
	if _, err := os.Stat(repoRelPath); err == nil {
		cfg, err := config.LoadConfig(repoRelPath)
		if err != nil {
			t.Fatalf("LoadConfig(%q) failed: %v", repoRelPath, err)
		}
		if cfg.Icon != "icon.png" {
			t.Errorf("expected Icon 'icon.png', got %q", cfg.Icon)
		}
		iconPath := filepath.Join("..", "..", "resources", "common", cfg.Icon)
		if info, err := os.Stat(iconPath); err != nil || info.Size() == 0 {
			t.Errorf("expected icon file %q to exist and be non-empty, err: %v", iconPath, err)
		}
		if cfg.IconDark != "icon-dark.png" {
			t.Errorf("expected IconDark 'icon-dark.png', got %q", cfg.IconDark)
		}
		iconDarkPath := filepath.Join("..", "..", "resources", "common", cfg.IconDark)
		if info, err := os.Stat(iconDarkPath); err != nil || info.Size() == 0 {
			t.Errorf("expected dark icon file %q to exist and be non-empty, err: %v", iconDarkPath, err)
		}
		if cfg.Tooltip == "" {
			t.Errorf("expected non-empty Tooltip, got empty")
		}
		if len(cfg.Menu) == 0 {
			t.Errorf("expected non-empty Menu, got empty")
		}
	}

	// 2. Test loading temp config file with comprehensive items
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, "test_config.json")
	validJSON := `{
		"$schema": "./config.schema.json",
		"icon": "assets/tray.png",
		"iconDark": "assets/tray-dark.png",
		"template": true,
		"leftClick": "action-top-1",
		"tooltip": "Tray Host Tooltip",
		"menu": [
			{"text": "Visit Web", "url": "https://example.com"},
			{"text": null},
			{
				"text": "Submenu Container",
				"submenu": [
					{"id": "action-sub-1", "text": "Sub Action 1", "checked": true},
					{"text": "Sub Web", "url": "https://sub.example.com"}
				]
			},
			{"id": "action-top-1", "text": "Top Action 1", "disabled": true, "checked": false}
		]
	}`

	if err := os.WriteFile(configPath, []byte(validJSON), 0644); err != nil {
		t.Fatalf("failed to write temp config file: %v", err)
	}

	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig(%q) returned unexpected error: %v", configPath, err)
	}

	if cfg.Icon != "assets/tray.png" {
		t.Errorf("expected icon 'assets/tray.png', got %q", cfg.Icon)
	}
	if cfg.IconDark != "assets/tray-dark.png" {
		t.Errorf("expected iconDark 'assets/tray-dark.png', got %q", cfg.IconDark)
	}
	if !cfg.Template {
		t.Errorf("expected template true, got false")
	}
	if cfg.LeftClick != "action-top-1" {
		t.Errorf("expected leftClick 'action-top-1', got %q", cfg.LeftClick)
	}
	if cfg.Tooltip != "Tray Host Tooltip" {
		t.Errorf("expected tooltip 'Tray Host Tooltip', got %q", cfg.Tooltip)
	}
	if len(cfg.Menu) != 4 {
		t.Fatalf("expected 4 menu items, got %d", len(cfg.Menu))
	}
	if !cfg.Menu[1].IsSeparator() {
		t.Errorf("expected item[1] to be separator")
	}
	if !cfg.Menu[2].IsSubmenu() {
		t.Errorf("expected item[2] to be submenu")
	}
	if cfg.Menu[2].Submenu[0].Checked == nil || *cfg.Menu[2].Submenu[0].Checked != true {
		t.Errorf("expected submenu item checked == true, got %v", cfg.Menu[2].Submenu[0].Checked)
	}
	if !cfg.Menu[3].IsAction() {
		t.Errorf("expected item[3] to be action")
	}
	if cfg.Menu[3].Checked == nil || *cfg.Menu[3].Checked != false {
		t.Errorf("expected item[3] checked == false, got %v", cfg.Menu[3].Checked)
	}
}

func TestLoadConfig_NonExistentFile(t *testing.T) {
	_, err := config.LoadConfig("non_existent_file_path_12345.json")
	if err == nil {
		t.Fatalf("expected error loading non-existent file, got nil")
	}
}

func TestLoadConfig_InvalidJSON(t *testing.T) {
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, "invalid.json")
	if err := os.WriteFile(configPath, []byte("{invalid json"), 0644); err != nil {
		t.Fatalf("failed to write invalid json: %v", err)
	}

	_, err := config.LoadConfig(configPath)
	if err == nil {
		t.Fatalf("expected error parsing invalid json, got nil")
	}
}

func TestLoadConfig_ValidationError(t *testing.T) {
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, "invalid_config.json")
	invalidConfigJSON := `{
		"icon": "",
		"tooltip": "Some Tooltip",
		"menu": []
	}`
	if err := os.WriteFile(configPath, []byte(invalidConfigJSON), 0644); err != nil {
		t.Fatalf("failed to write temp config: %v", err)
	}

	_, err := config.LoadConfig(configPath)
	if err == nil {
		t.Fatalf("expected error when validating config with missing icon, got nil")
	}
	if !errors.Is(err, config.ErrMissingIcon) {
		t.Errorf("expected error wrapping ErrMissingIcon, got: %v", err)
	}
}

func TestValidateConfig_RequiredFields(t *testing.T) {
	tests := []struct {
		name      string
		cfg       *config.Config
		targetErr error
	}{
		{
			name:      "nil config",
			cfg:       nil,
			targetErr: config.ErrNilConfig,
		},
		{
			name: "empty icon",
			cfg: &config.Config{
				Icon:    "",
				Tooltip: "Valid Tooltip",
				Menu:    []config.MenuItem{},
			},
			targetErr: config.ErrMissingIcon,
		},
		{
			name: "whitespace icon",
			cfg: &config.Config{
				Icon:    "   \t\n",
				Tooltip: "Valid Tooltip",
				Menu:    []config.MenuItem{},
			},
			targetErr: config.ErrMissingIcon,
		},
		{
			name: "empty tooltip",
			cfg: &config.Config{
				Icon:    "icon.png",
				Tooltip: "",
				Menu:    []config.MenuItem{},
			},
			targetErr: config.ErrMissingTooltip,
		},
		{
			name: "whitespace tooltip",
			cfg: &config.Config{
				Icon:    "icon.png",
				Tooltip: "  ",
				Menu:    []config.MenuItem{},
			},
			targetErr: config.ErrMissingTooltip,
		},
		{
			name: "nil menu",
			cfg: &config.Config{
				Icon:    "icon.png",
				Tooltip: "Valid Tooltip",
				Menu:    nil,
			},
			targetErr: config.ErrMissingMenu,
		},
		{
			name: "empty menu slice is valid",
			cfg: &config.Config{
				Icon:    "icon.png",
				Tooltip: "Valid Tooltip",
				Menu:    []config.MenuItem{},
			},
			targetErr: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := config.ValidateConfig(tc.cfg)
			if tc.targetErr == nil {
				if err != nil {
					t.Errorf("expected no error, got %v", err)
				}
			} else {
				if !errors.Is(err, tc.targetErr) {
					t.Errorf("expected error wrapping %v, got %v", tc.targetErr, err)
				}
			}
		})
	}
}

func TestValidateConfig_LeftClick(t *testing.T) {
	menu := []config.MenuItem{
		{Text: nil},
		{
			Text: config.StringPtr("Settings"),
			Submenu: []config.MenuItem{
				{ID: "nested-action", Text: config.StringPtr("Nested Action")},
				{ID: "nested-check", Text: config.StringPtr("Nested Checkbox"), Checked: config.BoolPtr(false)},
			},
		},
		{ID: "top-action", Text: config.StringPtr("Top Action")},
		{ID: "disabled-action", Text: config.StringPtr("Disabled"), Disabled: true},
	}

	tests := []struct {
		name      string
		leftClick string
		menu      []config.MenuItem
		targetErr error
	}{
		{name: "omitted", leftClick: "", menu: menu, targetErr: nil},
		{name: "first", leftClick: config.LeftClickFirst, menu: menu, targetErr: nil},
		{name: "none", leftClick: config.LeftClickNone, menu: menu, targetErr: nil},
		{name: "top-level action id", leftClick: "top-action", menu: menu, targetErr: nil},
		{name: "nested action id", leftClick: "nested-action", menu: menu, targetErr: nil},
		{name: "nested checkbox id", leftClick: "nested-check", menu: menu, targetErr: nil},
		{name: "disabled action id accepted", leftClick: "disabled-action", menu: menu, targetErr: nil},
		{name: "unknown id", leftClick: "missing-id", menu: menu, targetErr: config.ErrInvalidLeftClick},
		{name: "whitespace only", leftClick: "   ", menu: menu, targetErr: config.ErrInvalidLeftClick},
		{name: "leading whitespace", leftClick: " top-action", menu: menu, targetErr: config.ErrInvalidLeftClick},
		{name: "trailing whitespace", leftClick: "top-action ", menu: menu, targetErr: config.ErrInvalidLeftClick},
		{name: "first with empty menu", leftClick: config.LeftClickFirst, menu: []config.MenuItem{}, targetErr: nil},
		{name: "none with empty menu", leftClick: config.LeftClickNone, menu: []config.MenuItem{}, targetErr: nil},
		{name: "unknown id with empty menu", leftClick: "missing-id", menu: []config.MenuItem{}, targetErr: config.ErrInvalidLeftClick},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{
				Icon:      "icon.png",
				Tooltip:   "tooltip",
				LeftClick: tc.leftClick,
				Menu:      tc.menu,
			}
			err := config.ValidateConfig(cfg)
			if tc.targetErr == nil {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				return
			}
			if !errors.Is(err, tc.targetErr) {
				t.Fatalf("expected error wrapping %v, got %v", tc.targetErr, err)
			}
		})
	}
}

func TestValidateConfig_DuplicateIDs(t *testing.T) {
	tests := []struct {
		name        string
		menu        []config.MenuItem
		expectError bool
	}{
		{
			name: "distinct top-level ids",
			menu: []config.MenuItem{
				{ID: "act-1", Text: config.StringPtr("Action 1")},
				{ID: "act-2", Text: config.StringPtr("Action 2")},
			},
			expectError: false,
		},
		{
			name: "duplicate top-level ids",
			menu: []config.MenuItem{
				{ID: "act-dup", Text: config.StringPtr("Action 1")},
				{ID: "act-dup", Text: config.StringPtr("Action 2")},
			},
			expectError: true,
		},
		{
			name: "duplicate id between top-level and submenu",
			menu: []config.MenuItem{
				{ID: "shared-id", Text: config.StringPtr("Top Action")},
				{
					Text: config.StringPtr("Menu"),
					Submenu: []config.MenuItem{
						{ID: "shared-id", Text: config.StringPtr("Sub Action")},
					},
				},
			},
			expectError: true,
		},
		{
			name: "duplicate id across different submenus",
			menu: []config.MenuItem{
				{
					Text: config.StringPtr("Menu 1"),
					Submenu: []config.MenuItem{
						{ID: "nested-dup", Text: config.StringPtr("Sub Action 1")},
					},
				},
				{
					Text: config.StringPtr("Menu 2"),
					Submenu: []config.MenuItem{
						{ID: "nested-dup", Text: config.StringPtr("Sub Action 2")},
					},
				},
			},
			expectError: true,
		},
		{
			name: "duplicate id in deep multi-level submenus",
			menu: []config.MenuItem{
				{
					Text: config.StringPtr("Level 1"),
					Submenu: []config.MenuItem{
						{
							Text: config.StringPtr("Level 2"),
							Submenu: []config.MenuItem{
								{ID: "deep-id", Text: config.StringPtr("Deep Action 1")},
							},
						},
					},
				},
				{ID: "deep-id", Text: config.StringPtr("Root Action")},
			},
			expectError: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{
				Icon:    "icon.png",
				Tooltip: "tooltip",
				Menu:    tc.menu,
			}
			err := config.ValidateConfig(cfg)
			if tc.expectError {
				if !errors.Is(err, config.ErrDuplicateID) {
					t.Fatalf("expected error wrapping ErrDuplicateID, got: %v", err)
				}
			} else {
				if err != nil {
					t.Fatalf("expected no error, got: %v", err)
				}
			}
		})
	}
}

func TestValidateConfig_SemanticConstraints(t *testing.T) {
	tests := []struct {
		name        string
		item        config.MenuItem
		targetErr   error
		description string
	}{
		{
			name: "valid separator",
			item: config.MenuItem{
				Text: nil,
			},
			targetErr: nil,
		},
		{
			name: "separator with id",
			item: config.MenuItem{
				ID:   "sep-id",
				Text: nil,
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "separator with url",
			item: config.MenuItem{
				URL:  "https://example.com",
				Text: nil,
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "separator with submenu",
			item: config.MenuItem{
				Text: nil,
				Submenu: []config.MenuItem{
					{Text: config.StringPtr("Child")},
				},
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "submenu container with id",
			item: config.MenuItem{
				ID:   "sub-id",
				Text: config.StringPtr("Parent Menu"),
				Submenu: []config.MenuItem{
					{ID: "child-id", Text: config.StringPtr("Child Action")},
				},
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "submenu container with url",
			item: config.MenuItem{
				Text: config.StringPtr("Parent Menu"),
				URL:  "https://example.com",
				Submenu: []config.MenuItem{
					{ID: "child-id", Text: config.StringPtr("Child Action")},
				},
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "url item with id",
			item: config.MenuItem{
				ID:   "url-id",
				Text: config.StringPtr("Visit Site"),
				URL:  "https://example.com",
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "valid url item",
			item: config.MenuItem{
				Text: config.StringPtr("Visit Site"),
				URL:  "https://example.com",
			},
			targetErr: nil,
		},
		{
			name: "valid action item",
			item: config.MenuItem{
				ID:   "action-1",
				Text: config.StringPtr("Click Me"),
			},
			targetErr: nil,
		},
		{
			name: "separator with checked",
			item: config.MenuItem{
				Text:    nil,
				Checked: config.BoolPtr(true),
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "submenu container with checked",
			item: config.MenuItem{
				Text:    config.StringPtr("Parent Menu"),
				Checked: config.BoolPtr(true),
				Submenu: []config.MenuItem{
					{ID: "child-1", Text: config.StringPtr("Child")},
				},
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "url item with checked",
			item: config.MenuItem{
				Text:    config.StringPtr("Visit Site"),
				URL:     "https://example.com",
				Checked: config.BoolPtr(true),
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "plain item with checked true but no id",
			item: config.MenuItem{
				Text:    config.StringPtr("Plain Label"),
				Checked: config.BoolPtr(true),
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "plain item with checked false but no id",
			item: config.MenuItem{
				Text:    config.StringPtr("Plain Label"),
				Checked: config.BoolPtr(false),
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "valid action item with checked true",
			item: config.MenuItem{
				ID:      "action-checked-true",
				Text:    config.StringPtr("Option A"),
				Checked: config.BoolPtr(true),
			},
			targetErr: nil,
		},
		{
			name: "valid action item with checked false",
			item: config.MenuItem{
				ID:      "action-checked-false",
				Text:    config.StringPtr("Option B"),
				Checked: config.BoolPtr(false),
			},
			targetErr: nil,
		},
		// 1. Text blankness validation
		{
			name: "item with empty text",
			item: config.MenuItem{
				ID:   "act-empty-text",
				Text: config.StringPtr(""),
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "item with whitespace text",
			item: config.MenuItem{
				ID:   "act-ws-text",
				Text: config.StringPtr("   \t\r\n"),
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "submenu container with empty text",
			item: config.MenuItem{
				Text: config.StringPtr(""),
				Submenu: []config.MenuItem{
					{ID: "child-1", Text: config.StringPtr("Child")},
				},
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "submenu container with whitespace text",
			item: config.MenuItem{
				Text: config.StringPtr("   "),
				Submenu: []config.MenuItem{
					{ID: "child-1", Text: config.StringPtr("Child")},
				},
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "url item with empty text",
			item: config.MenuItem{
				Text: config.StringPtr(""),
				URL:  "https://example.com",
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "url item with whitespace text",
			item: config.MenuItem{
				Text: config.StringPtr("  \t"),
				URL:  "https://example.com",
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "submenu with child having blank text",
			item: config.MenuItem{
				Text: config.StringPtr("Parent"),
				Submenu: []config.MenuItem{
					{ID: "child-blank", Text: config.StringPtr("  ")},
				},
			},
			targetErr: config.ErrInvalidItem,
		},
		// 2. ID blankness and leading/trailing whitespace validation
		{
			name: "action item with whitespace id",
			item: config.MenuItem{
				ID:   "   ",
				Text: config.StringPtr("Action"),
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "action item with leading space in id",
			item: config.MenuItem{
				ID:   " action-1",
				Text: config.StringPtr("Action"),
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "action item with trailing space in id",
			item: config.MenuItem{
				ID:   "action-1 ",
				Text: config.StringPtr("Action"),
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "action item with leading and trailing space in id",
			item: config.MenuItem{
				ID:   " action-1 ",
				Text: config.StringPtr("Action"),
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "action item with newline in id",
			item: config.MenuItem{
				ID:   "action-1\n",
				Text: config.StringPtr("Action"),
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "action item with tab in id",
			item: config.MenuItem{
				ID:   "\taction-1",
				Text: config.StringPtr("Action"),
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "valid action item with internal space in id",
			item: config.MenuItem{
				ID:   "action item 1",
				Text: config.StringPtr("Action"),
			},
			targetErr: nil,
		},
		{
			name: "submenu with child having whitespace id",
			item: config.MenuItem{
				Text: config.StringPtr("Parent"),
				Submenu: []config.MenuItem{
					{ID: "  bad-id  ", Text: config.StringPtr("Child")},
				},
			},
			targetErr: config.ErrInvalidItem,
		},
		// 3. URL validation (must be absolute http or https with host)
		{
			name: "url item with ftp scheme",
			item: config.MenuItem{
				Text: config.StringPtr("FTP Link"),
				URL:  "ftp://example.com/file.zip",
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "url item with javascript pseudo-protocol",
			item: config.MenuItem{
				Text: config.StringPtr("JS Link"),
				URL:  "javascript:alert(1)",
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "url item with file scheme",
			item: config.MenuItem{
				Text: config.StringPtr("File Link"),
				URL:  "file:///path/to/file",
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "url item without scheme",
			item: config.MenuItem{
				Text: config.StringPtr("No Scheme"),
				URL:  "example.com",
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "url item with relative path",
			item: config.MenuItem{
				Text: config.StringPtr("Relative Path"),
				URL:  "/some/path",
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "url item with empty host http",
			item: config.MenuItem{
				Text: config.StringPtr("No Host HTTP"),
				URL:  "http://",
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "url item with empty host https",
			item: config.MenuItem{
				Text: config.StringPtr("No Host HTTPS"),
				URL:  "https://",
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "url item with path only and no host",
			item: config.MenuItem{
				Text: config.StringPtr("Path Only No Host"),
				URL:  "http:///path",
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "url item with malformed url",
			item: config.MenuItem{
				Text: config.StringPtr("Malformed URL"),
				URL:  "http://[::1:8080/",
			},
			targetErr: config.ErrInvalidItem,
		},
		{
			name: "valid http url with ip and port",
			item: config.MenuItem{
				Text: config.StringPtr("Local Service"),
				URL:  "http://127.0.0.1:8080",
			},
			targetErr: nil,
		},
		{
			name: "valid http url with localhost",
			item: config.MenuItem{
				Text: config.StringPtr("Localhost"),
				URL:  "http://localhost:3000",
			},
			targetErr: nil,
		},
		{
			name: "valid https url with query and fragment",
			item: config.MenuItem{
				Text: config.StringPtr("Docs"),
				URL:  "https://example.com:8443/docs?ref=tray#overview",
			},
			targetErr: nil,
		},
		{
			name: "submenu with child having invalid url",
			item: config.MenuItem{
				Text: config.StringPtr("Parent"),
				Submenu: []config.MenuItem{
					{Text: config.StringPtr("Bad Link"), URL: "ftp://files.example.com"},
				},
			},
			targetErr: config.ErrInvalidItem,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{
				Icon:    "icon.png",
				Tooltip: "tooltip",
				Menu:    []config.MenuItem{tc.item},
			}
			err := config.ValidateConfig(cfg)
			if tc.targetErr == nil {
				if err != nil {
					t.Fatalf("expected valid item, got error: %v", err)
				}
			} else {
				if !errors.Is(err, tc.targetErr) {
					t.Fatalf("expected error wrapping %v, got %v", tc.targetErr, err)
				}
			}
		})
	}
}

func TestMenuItem_Helpers(t *testing.T) {
	// Separator
	sep := config.MenuItem{Text: nil}
	if !sep.IsSeparator() {
		t.Errorf("expected sep.IsSeparator() == true")
	}
	if sep.IsAction() {
		t.Errorf("expected sep.IsAction() == false")
	}
	if sep.IsSubmenu() {
		t.Errorf("expected sep.IsSubmenu() == false")
	}
	if sep.IsURL() {
		t.Errorf("expected sep.IsURL() == false")
	}

	// Action
	act := config.MenuItem{ID: "act-1", Text: config.StringPtr("Action")}
	if act.IsSeparator() {
		t.Errorf("expected act.IsSeparator() == false")
	}
	if !act.IsAction() {
		t.Errorf("expected act.IsAction() == true")
	}
	if act.IsSubmenu() {
		t.Errorf("expected act.IsSubmenu() == false")
	}
	if act.IsURL() {
		t.Errorf("expected act.IsURL() == false")
	}

	// URL
	urlItem := config.MenuItem{Text: config.StringPtr("URL"), URL: "https://example.com"}
	if urlItem.IsSeparator() {
		t.Errorf("expected urlItem.IsSeparator() == false")
	}
	if urlItem.IsAction() {
		t.Errorf("expected urlItem.IsAction() == false")
	}
	if urlItem.IsSubmenu() {
		t.Errorf("expected urlItem.IsSubmenu() == false")
	}
	if !urlItem.IsURL() {
		t.Errorf("expected urlItem.IsURL() == true")
	}

	// Submenu
	sub := config.MenuItem{
		Text: config.StringPtr("Sub"),
		Submenu: []config.MenuItem{
			{ID: "child", Text: config.StringPtr("Child")},
		},
	}
	if sub.IsSeparator() {
		t.Errorf("expected sub.IsSeparator() == false")
	}
	if sub.IsAction() {
		t.Errorf("expected sub.IsAction() == false")
	}
	if !sub.IsSubmenu() {
		t.Errorf("expected sub.IsSubmenu() == true")
	}
	if sub.IsURL() {
		t.Errorf("expected sub.IsURL() == false")
	}

	// Plain display item without ID or URL or Submenu
	label := config.MenuItem{Text: config.StringPtr("Info Label")}
	if label.IsAction() {
		t.Errorf("expected label.IsAction() == false because it has no ID")
	}

	// StringPtr helper
	str := "hello"
	ptr := config.StringPtr(str)
	if ptr == nil || *ptr != "hello" {
		t.Errorf("StringPtr failed, got %v", ptr)
	}

	// BoolPtr helper
	bTrue := config.BoolPtr(true)
	if bTrue == nil || *bTrue != true {
		t.Errorf("BoolPtr(true) failed, got %v", bTrue)
	}
	bFalse := config.BoolPtr(false)
	if bFalse == nil || *bFalse != false {
		t.Errorf("BoolPtr(false) failed, got %v", bFalse)
	}
}

func TestCommonResources_ConfigAndIconValidation(t *testing.T) {
	commonDir := filepath.Join("..", "..", "resources", "common")
	configPath := filepath.Join(commonDir, "config.json")

	if _, err := os.Stat(configPath); err != nil {
		t.Skipf("skipping common resources test: %s not found", configPath)
	}

	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		t.Fatalf("LoadConfig(%q) failed: %v", configPath, err)
	}

	if cfg.Icon != "icon.png" {
		t.Errorf("expected common config.json icon to be %q, got %q", "icon.png", cfg.Icon)
	}

	iconPath := filepath.Join(commonDir, cfg.Icon)
	iconData, err := os.ReadFile(iconPath)
	if err != nil {
		t.Fatalf("failed to read icon file %q: %v", iconPath, err)
	}

	imgConfig, err := png.DecodeConfig(bytes.NewReader(iconData))
	if err != nil {
		t.Fatalf("failed to decode png config from %q: %v", iconPath, err)
	}
	if imgConfig.Width != 32 || imgConfig.Height != 32 {
		t.Errorf("expected icon dimensions 32x32, got %dx%d", imgConfig.Width, imgConfig.Height)
	}

	img, err := png.Decode(bytes.NewReader(iconData))
	if err != nil {
		t.Fatalf("failed to decode png image from %q: %v", iconPath, err)
	}
	if img.Bounds().Dx() != 32 || img.Bounds().Dy() != 32 {
		t.Errorf("expected decoded image bounds 32x32, got %v", img.Bounds())
	}
}

func TestValidateConfig_MenuItemIcon(t *testing.T) {
	t.Run("allowed on non-separator items including submenu", func(t *testing.T) {
		cfg := &config.Config{
			Icon:    "icon.png",
			Tooltip: "App",
			Menu: []config.MenuItem{
				{
					Text: config.StringPtr("Syncthing"),
					Icon: "syncthing.png",
					Submenu: []config.MenuItem{
						{Text: config.StringPtr("Open"), URL: "http://127.0.0.1:8384", Icon: "web.png"},
						{ID: "pause", Text: config.StringPtr("Pause"), Checked: config.BoolPtr(false), Icon: "pause.png"},
						{ID: "restart", Text: config.StringPtr("Restart"), Icon: "restart.png"},
						{Text: config.StringPtr("Status"), Disabled: true, Icon: "status.png"},
					},
				},
			},
		}
		if err := config.ValidateConfig(cfg); err != nil {
			t.Fatalf("expected valid config with menu item icons, got %v", err)
		}
	})

	t.Run("rejected on separator", func(t *testing.T) {
		cfg := &config.Config{
			Icon:    "icon.png",
			Tooltip: "App",
			Menu: []config.MenuItem{
				{Text: nil, Icon: "sep.png"},
			},
		}
		if err := config.ValidateConfig(cfg); !errors.Is(err, config.ErrInvalidItem) {
			t.Fatalf("expected ErrInvalidItem for separator with icon, got %v", err)
		}
	})
}
