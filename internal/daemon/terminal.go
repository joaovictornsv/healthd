package daemon

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// openDashboard opens the health TUI in a terminal window.
func (d *Daemon) openDashboard() {
	d.mu.Lock()
	terminal := d.cfg.Tray.Terminal
	d.mu.Unlock()

	if err := launchDashboard(terminal); err != nil {
		slog.Warn("open dashboard", "err", err)
	}
}

func launchDashboard(terminal []string) error {
	health, err := healthBinary()
	if err != nil {
		return err
	}
	if len(terminal) == 0 {
		if terminal = findTerminal(); terminal == nil {
			return errors.New("no terminal found: set tray.terminal in the config")
		}
	}
	args := append(append([]string{}, terminal...), health)
	// A transient unit gets the current desktop environment (DISPLAY, …),
	// which healthd may have started too early to have, and keeps the window
	// open when healthd restarts.
	if _, err := exec.LookPath("systemd-run"); err == nil {
		out, err := exec.Command("systemd-run", append([]string{"--user", "--collect", "--quiet", "--"}, args...)...).CombinedOutput()
		if err == nil {
			return nil
		}
		slog.Debug("systemd-run failed, starting the terminal directly", "err", err, "output", string(out))
	}
	cmd := exec.Command(args[0], args[1:]...)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start terminal: %w", err)
	}
	go cmd.Wait()
	return nil
}

// healthBinary prefers the client installed next to healthd.
func healthBinary() (string, error) {
	if exe, err := os.Executable(); err == nil {
		path := filepath.Join(filepath.Dir(exe), "health")
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}
	return exec.LookPath("health")
}

// terminalArgs are the arguments that make known terminals run a command,
// in order of preference when the desktop has no default.
var terminalArgs = []struct {
	name string
	args []string
}{
	{"xdg-terminal-exec", nil},
	{"x-terminal-emulator", []string{"-e"}},
	{"gnome-terminal", []string{"--"}},
	{"konsole", []string{"-e"}},
	{"xfce4-terminal", []string{"-x"}},
	{"mate-terminal", []string{"-x"}},
	{"tilix", []string{"-e"}},
	{"ghostty", []string{"-e"}},
	{"kitty", nil},
	{"alacritty", []string{"-e"}},
	{"foot", nil},
	{"wezterm", []string{"start", "--"}},
	{"xterm", []string{"-e"}},
}

// findTerminal returns the command prefix that runs a program in the
// desktop's default terminal, else in the first one installed.
func findTerminal() []string {
	for _, schema := range []string{
		"org.cinnamon.desktop.default-applications.terminal",
		"org.mate.applications-terminal",
		"org.gnome.desktop.default-applications.terminal",
	} {
		name := gsetting(schema, "exec")
		if _, err := exec.LookPath(name); name == "" || err != nil {
			continue
		}
		for _, t := range terminalArgs {
			if t.name == filepath.Base(name) {
				return append([]string{name}, t.args...)
			}
		}
		return append([]string{name}, strings.Fields(gsetting(schema, "exec-arg"))...)
	}
	for _, t := range terminalArgs {
		if _, err := exec.LookPath(t.name); err == nil {
			return append([]string{t.name}, t.args...)
		}
	}
	return nil
}

// gsetting reads a string setting, or "" if it doesn't exist.
func gsetting(schema, key string) string {
	out, err := exec.Command("gsettings", "get", schema, key).Output()
	if err != nil {
		return ""
	}
	return strings.Trim(strings.TrimSpace(string(out)), "'")
}
