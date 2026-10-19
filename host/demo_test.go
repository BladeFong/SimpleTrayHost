//go:build demo

package main

import (
	"bytes"
	"encoding/json"
	"image/png"
	"testing"

	"simple-tray-host/config"
)

func TestDemo_EmbeddedConfigValidation(t *testing.T) {
	var cfg config.Config
	if err := json.Unmarshal([]byte(defaultDemoConfigJSON), &cfg); err != nil {
		t.Fatalf("failed to unmarshal defaultDemoConfigJSON: %v", err)
	}
	if err := config.ValidateConfig(&cfg); err != nil {
		t.Fatalf("embedded demo config validation failed: %v", err)
	}
	if cfg.Tooltip == "" {
		t.Errorf("expected non-empty tooltip in demo config")
	}
	if len(cfg.Menu) == 0 {
		t.Errorf("expected non-empty menu in demo config")
	}
}

func TestDemo_EmbeddedIconPNG(t *testing.T) {
	iconBytes := defaultDemoIconPNG()
	if len(iconBytes) == 0 {
		t.Fatalf("defaultDemoIconPNG returned empty bytes")
	}

	cfg, err := png.DecodeConfig(bytes.NewReader(iconBytes))
	if err != nil {
		t.Fatalf("failed to decode demo icon png config: %v", err)
	}
	if cfg.Width != 32 || cfg.Height != 32 {
		t.Errorf("expected 32x32 icon, got %dx%d", cfg.Width, cfg.Height)
	}

	img, err := png.Decode(bytes.NewReader(iconBytes))
	if err != nil {
		t.Fatalf("failed to decode demo icon png: %v", err)
	}
	if img.Bounds().Dx() != 32 || img.Bounds().Dy() != 32 {
		t.Errorf("expected image bounds 32x32, got %v", img.Bounds())
	}
}
