package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTray(t *testing.T) {
	load := func(text string) (*Config, error) {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, _, _, err := Load(path)
		return cfg, err
	}
	if cfg, err := load(""); err != nil || !cfg.Tray.IsEnabled() || cfg.Tray.Show != TrayAlways {
		t.Errorf("defaults: %+v, %v", cfg, err)
	}
	cfg, err := load("[tray]\nenabled = false\nshow = \"alerts\"\nterminal = [\"kitty\", \"-e\"]")
	if err != nil || cfg.Tray.IsEnabled() || cfg.Tray.Show != TrayAlerts || len(cfg.Tray.Terminal) != 2 {
		t.Errorf("set: %+v, %v", cfg, err)
	}
	if _, err := load("[tray]\nshow = \"never\""); err == nil {
		t.Error("invalid show: want an error")
	}
}
