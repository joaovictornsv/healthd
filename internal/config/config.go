// Package config loads the healthd TOML config. Every threshold field is
// optional: nil means "use the hardware-derived or built-in default".
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

type Duration struct{ time.Duration }

func (d *Duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(string(b))
	if err != nil {
		return err
	}
	d.Duration = v
	return nil
}

func (d Duration) MarshalText() ([]byte, error) {
	return []byte(d.String()), nil
}

type Threshold struct {
	Enabled    *bool     `toml:"enabled"`
	FireAt     *float64  `toml:"fire_at"`
	For        *Duration `toml:"for"`
	ResolveAt  *float64  `toml:"resolve_at"`
	CriticalAt *float64  `toml:"critical_at"`
	// CriticalFor is how long the critical level must hold. Unset = same as for.
	CriticalFor *Duration `toml:"critical_for"`
}

// IsEnabled reports whether the indicator is on; indicators default to on.
func (t Threshold) IsEnabled() bool {
	return t.Enabled == nil || *t.Enabled
}

type Battery struct {
	Threshold
	// UnplugAt sends a reminder to unplug the charger once the battery
	// reaches this level. Unset = off.
	UnplugAt *float64 `toml:"unplug_at"`
}

type CPUTemp struct {
	Threshold
	Sensor string `toml:"sensor"`
	Label  string `toml:"label"`
}

type DiskUsage struct {
	Threshold
	Mounts []string `toml:"mounts"`
}

type Kernel struct {
	Enabled *bool     `toml:"enabled"`
	Window  *Duration `toml:"window"`
	// ExtraPatterns are matched against error-level messages (err or worse).
	ExtraPatterns []string `toml:"extra_patterns"`
	// ExtraPatternsAt maps a priority name ("warning", "info") to patterns
	// matched down to that priority.
	ExtraPatternsAt map[string][]string `toml:"extra_patterns_at"`
	// IgnorePatterns skip messages that would otherwise match.
	IgnorePatterns []string `toml:"ignore_patterns"`
	// PCIeErrors turns on the PCIe link (AER) error patterns.
	PCIeErrors  *bool       `toml:"pcie_errors"`
	BootSummary BootSummary `toml:"boot_summary"`
}

func (k Kernel) IsEnabled() bool {
	return k.Enabled == nil || *k.Enabled
}

func (k Kernel) PCIeEnabled() bool {
	return k.PCIeErrors == nil || *k.PCIeErrors
}

// BootSummary is the one notification per boot, sent a while after healthd
// starts, about kernel errors in the previous boot and this boot so far.
type BootSummary struct {
	Enabled *bool     `toml:"enabled"`
	Delay   *Duration `toml:"delay"`
	// NotifyWhenClean also sends a short "all good" when nothing was found.
	NotifyWhenClean *bool `toml:"notify_when_clean"`
}

const DefaultBootSummaryDelay = 3 * time.Minute

func (b BootSummary) IsEnabled() bool { return b.Enabled == nil || *b.Enabled }

func (b BootSummary) DelayOrDefault() time.Duration {
	if b.Delay == nil {
		return DefaultBootSummaryDelay
	}
	return b.Delay.Duration
}

func (b BootSummary) NotifyClean() bool { return b.NotifyWhenClean == nil || *b.NotifyWhenClean }

// Check holds the limits of "health check": at or above any of them, new
// heavy work should wait.
type Check struct {
	Memory  *float64 `toml:"memory"`
	CPU     *float64 `toml:"cpu"`
	CPUTemp *float64 `toml:"cpu_temp"`
}

// CheckLimits are the check limits with defaults filled in.
type CheckLimits struct{ Memory, CPU, CPUTemp float64 }

func (c Check) Limits() CheckLimits {
	l := CheckLimits{Memory: 65, CPU: 80, CPUTemp: 90}
	for dst, v := range map[*float64]*float64{&l.Memory: c.Memory, &l.CPU: c.CPU, &l.CPUTemp: c.CPUTemp} {
		if v != nil {
			*dst = *v
		}
	}
	return l
}

type Notify struct {
	Enabled *bool `toml:"enabled"`
	Sound   *bool `toml:"sound"`

	// Audio files that replace the built-in sounds. Load resolves "~" and
	// paths relative to the config file's directory.
	FiringSound   string `toml:"firing_sound"`
	CriticalSound string `toml:"critical_sound"`
	ResolvedSound string `toml:"resolved_sound"`
}

// Tray is the panel icon.
type Tray struct {
	Enabled *bool `toml:"enabled"`
	// Show is "always", or "alerts" to show the icon only during an alert.
	Show string `toml:"show"`
	// Terminal is the command that "Open dashboard" puts before the health
	// binary, e.g. ["kitty", "-e"]. Unset = the desktop's default terminal.
	Terminal []string `toml:"terminal"`
}

const (
	TrayAlways = "always"
	TrayAlerts = "alerts"
)

func (t Tray) IsEnabled() bool { return t.Enabled == nil || *t.Enabled }

type Config struct {
	SampleInterval Duration `toml:"sample_interval"`
	RepeatInterval Duration `toml:"repeat_interval"`
	Notify         Notify   `toml:"notify"`
	Tray           Tray     `toml:"tray"`

	Battery   Battery   `toml:"battery"`
	CPUTemp   CPUTemp   `toml:"cpu_temp"`
	DiskTemp  Threshold `toml:"disk_temp"`
	CPULoad   Threshold `toml:"cpu_load"`
	Memory    Threshold `toml:"memory"`
	Swap      Threshold `toml:"swap"`
	DiskUsage DiskUsage `toml:"disk_usage"`
	Kernel    Kernel    `toml:"kernel"`
	Check     Check     `toml:"check"`
}

func Default() *Config {
	return &Config{
		SampleInterval: Duration{10 * time.Second},
		RepeatInterval: Duration{10 * time.Minute},
		Tray:           Tray{Show: TrayAlways},
	}
}

func (c *Config) NotifyEnabled() bool { return c.Notify.Enabled == nil || *c.Notify.Enabled }
func (c *Config) SoundEnabled() bool  { return c.Notify.Sound == nil || *c.Notify.Sound }

// Load reads the config at path on top of the defaults. A missing file is not
// an error: it returns the defaults with exists=false. Unknown keys are
// returned as warnings so typos don't silently do nothing.
func Load(path string) (cfg *Config, exists bool, warnings []string, err error) {
	cfg = Default()
	md, err := toml.DecodeFile(path, cfg)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, false, nil, nil
	}
	if err != nil {
		return nil, true, nil, fmt.Errorf("read config %s: %w", path, err)
	}
	for _, key := range md.Undecoded() {
		warnings = append(warnings, fmt.Sprintf("unknown config key %q", key.String()))
	}
	if cfg.SampleInterval.Duration < time.Second {
		return nil, true, nil, fmt.Errorf("sample_interval must be at least 1s")
	}
	if s := cfg.Tray.Show; s != TrayAlways && s != TrayAlerts {
		return nil, true, nil, fmt.Errorf("tray.show must be %q or %q", TrayAlways, TrayAlerts)
	}
	if v := cfg.Battery.UnplugAt; v != nil && (*v <= 0 || *v > 100) {
		return nil, true, nil, fmt.Errorf("battery.unplug_at must be above 0 and at most 100")
	}
	if l := cfg.Check.Limits(); l.Memory <= 0 || l.CPU <= 0 || l.CPUTemp <= 0 {
		return nil, true, nil, fmt.Errorf("check limits must be above 0")
	}
	if cfg.Kernel.BootSummary.DelayOrDefault() < 0 {
		return nil, true, nil, fmt.Errorf("kernel.boot_summary.delay must not be negative")
	}
	for key, file := range map[string]*string{
		"firing_sound":   &cfg.Notify.FiringSound,
		"critical_sound": &cfg.Notify.CriticalSound,
		"resolved_sound": &cfg.Notify.ResolvedSound,
	} {
		if *file == "" {
			continue
		}
		*file = resolvePath(*file, filepath.Dir(path))
		if _, err := os.Stat(*file); err != nil {
			warnings = append(warnings, fmt.Sprintf("notify.%s: %v; using the built-in sound", key, err))
			*file = ""
		}
	}
	return cfg, true, warnings, nil
}

// resolvePath expands a leading "~" and makes relative paths relative to dir.
func resolvePath(p, dir string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[1:])
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	return p
}
