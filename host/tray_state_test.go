package main

import (
	"testing"

	"simple-tray-host/config"
	"simple-tray-host/tray"
)

// TestTrayState_TriggerLeftClickRoutesCurrentEngine 验证左键响应经由当前生效引擎执行，
// Swap 后自动路由到新引擎；引擎为 nil 时安全 no-op。
func TestTrayState_TriggerLeftClickRoutesCurrentEngine(t *testing.T) {
	var clicked string
	newEngine := func(id string) *tray.MenuEngine {
		cfg := &config.Config{
			Icon:    "icon.png",
			Tooltip: "test",
			Menu: []config.MenuItem{
				{ID: id, Text: config.StringPtr("Action")},
			},
		}
		engine := tray.NewMenuEngine(cfg, func(actionID string, checked *bool) {
			clicked = actionID
		})
		if _, err := engine.Build(); err != nil {
			t.Fatalf("build engine %q failed: %v", id, err)
		}
		return engine
	}

	state := &trayState{engine: newEngine("first-engine")}
	state.TriggerLeftClick()
	if clicked != "first-engine" {
		t.Fatalf("clicked = %q, want 'first-engine'", clicked)
	}

	state.Swap(newEngine("second-engine"), "zh-CN")
	state.TriggerLeftClick()
	if clicked != "second-engine" {
		t.Fatalf("clicked = %q, want 'second-engine'", clicked)
	}

	nilState := &trayState{}
	nilState.TriggerLeftClick()
}
