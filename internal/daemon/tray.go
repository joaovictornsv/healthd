package daemon

import (
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/joaovictornsv/healthd/internal/alert"
	"github.com/joaovictornsv/healthd/internal/api"
	"github.com/joaovictornsv/healthd/internal/config"
	"github.com/joaovictornsv/healthd/internal/metrics"
	"github.com/joaovictornsv/healthd/internal/tray"
)

const (
	recentWindow = 24 * time.Hour
	recentMax    = 3
)

// updateTray shows the current alerts in the tray icon and its menu.
func (d *Daemon) updateTray() {
	d.trayMu.Lock()
	defer d.trayMu.Unlock()

	events, err := d.store.Events("", 100)
	if err != nil {
		slog.Warn("read events for the tray", "err", err)
	}
	d.mu.Lock()
	cfg := d.cfg.Tray
	state := d.trayState(events, time.Now())
	d.mu.Unlock()

	if !cfg.IsEnabled() || (cfg.Show == config.TrayAlerts && state.Level == tray.OK) {
		d.tray.Hide()
		return
	}
	d.tray.Show(state)
}

// trayState builds the icon state from the indicators and past events,
// newest first. d.mu must be held.
func (d *Daemon) trayState(events []api.Event, now time.Time) tray.State {
	s := tray.State{}
	var tips []string
	names := map[string]string{}
	firing := map[string]bool{}
	for _, ind := range d.inds {
		names[ind.id] = ind.displayName()
		if ind.alert.State != alert.Firing {
			continue
		}
		firing[ind.id] = true
		// The unplug reminder isn't a problem, and stays on for as long as
		// the charger is connected: list it, but keep the icon as it is.
		if ind.kind != "battery_charge" {
			s.Level = max(s.Level, ind.trayLevel(now))
			tips = append(tips, ind.displayName()+" "+ind.value())
		}
		s.Menu = append(s.Menu, d.trayAlert(ind, now))
	}
	if len(tips) == 0 {
		tips = []string{"All good"}
	}
	s.Tooltip = strings.Join(tips, "\n")
	if len(s.Menu) == 0 {
		s.Menu = append(s.Menu, tray.Item{Key: "ok", Label: "✅ All good"})
	}

	if recent := recentlyResolved(events, names, firing, now); len(recent) > 0 {
		s.Menu = append(s.Menu, tray.Separator("recent-line"), tray.Item{Key: "recent", Label: "Recently resolved"})
		s.Menu = append(s.Menu, recent...)
	}
	s.Menu = append(s.Menu, tray.Separator("open-line"),
		tray.Item{Key: "open", Label: "Open dashboard", Action: d.openDashboard})
	return s
}

func (ind *indicator) trayLevel(now time.Time) tray.Level {
	switch {
	case ind.snoozed(now):
		return tray.Snoozed
	case ind.alert.Critical:
		return tray.Critical
	}
	return tray.Warning
}

// trayAlert is the menu entry of a firing indicator, with its snooze options.
func (d *Daemon) trayAlert(ind *indicator, now time.Time) tray.Item {
	label := fmt.Sprintf("%s %s: %s", icon(ind), ind.displayName(), ind.value())
	if ind.kind == "battery_charge" {
		label = fmt.Sprintf("🔌 Battery charged to %s: unplug the charger", ind.value())
	} else if age := now.Sub(ind.alert.Since); age >= time.Minute {
		label += fmt.Sprintf(" for %s", metrics.Duration(age))
	}

	id := ind.id
	snooze := func(key, text, duration string) tray.Item {
		return tray.Item{Key: key, Label: text, Action: func() { d.trayAction(d.snooze(id, duration)) }}
	}
	item := tray.Item{Key: "alert:" + id, Children: []tray.Item{
		snooze("30m", "Snooze for 30 minutes", "30m"),
		snooze("1h", "Snooze for 1 hour", "1h"),
		snooze("resolved", "Snooze until resolved", api.UntilResolved),
	}}
	if ind.snoozed(now) {
		if ind.snoozeUntilResolved {
			label += " (snoozed until resolved)"
		} else {
			label += fmt.Sprintf(" (snoozed until %s)", ind.snoozedUntil.Format("15:04"))
		}
		item.Children = []tray.Item{{Key: "unsnooze", Label: "Stop snoozing",
			Action: func() { d.trayAction(d.unsnooze(id)) }}}
	}
	item.Label = label
	return item
}

func (d *Daemon) trayAction(err error) {
	if err != nil {
		slog.Warn("tray action failed", "err", err)
	}
	d.updateTray()
}

// recentlyResolved lists alerts that ended in the last day and aren't active
// again, one entry per indicator.
func recentlyResolved(events []api.Event, names map[string]string, firing map[string]bool, now time.Time) []tray.Item {
	var out []tray.Item
	seen := map[string]bool{}
	for _, e := range events {
		ended := e.Kind == string(alert.Resolved) || e.Kind == string(alert.Cleared)
		name, known := names[e.Indicator]
		if !ended || !known || seen[e.Indicator] || firing[e.Indicator] ||
			e.Indicator == "battery_charge" || now.Sub(e.Time) > recentWindow {
			continue
		}
		seen[e.Indicator] = true
		at := e.Time.Format("15:04")
		if e.Time.YearDay() != now.YearDay() {
			at = "yesterday " + at
		}
		out = append(out, tray.Item{Key: fmt.Sprintf("recent:%d", len(out)), Label: fmt.Sprintf("%s, %s", name, at)})
		if len(out) == recentMax {
			break
		}
	}
	return out
}
