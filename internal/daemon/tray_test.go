package daemon

import (
	"strings"
	"testing"
	"time"

	"github.com/joaovictornsv/healthd/internal/alert"
	"github.com/joaovictornsv/healthd/internal/api"
	"github.com/joaovictornsv/healthd/internal/metrics"
	"github.com/joaovictornsv/healthd/internal/tray"
)

func TestTrayState(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.Local)
	firing := func(kind, name string, critical bool) *indicator {
		return &indicator{
			spec:    spec{id: kind, kind: kind, name: name, unit: "%"},
			alert:   alert.Alert{State: alert.Firing, Critical: critical, Since: now.Add(-4 * time.Minute)},
			reading: metrics.Reading{Value: 90},
		}
	}
	snoozed := firing("memory", "Memory", true)
	snoozed.snoozedUntil = now.Add(time.Hour)
	ok := &indicator{spec: spec{id: "swap", kind: "swap", name: "Swap"}, alert: alert.Alert{State: alert.OK}}

	for _, tc := range []struct {
		name  string
		inds  []*indicator
		level tray.Level
		first string
	}{
		{"nothing", []*indicator{ok}, tray.OK, "✅ All good"},
		{"warning", []*indicator{ok, firing("cpu_load", "CPU load", false)}, tray.Warning, "⚠️ CPU load: 90% for 4m"},
		{"critical", []*indicator{firing("cpu_load", "CPU load", true)}, tray.Critical, "🚨 CPU load: 90% for 4m"},
		{"snoozed", []*indicator{snoozed}, tray.Snoozed, "🚨 Memory: 90% for 4m (snoozed until 13:00)"},
		{"snoozed and warning", []*indicator{snoozed, firing("cpu_load", "CPU load", false)}, tray.Warning, "🚨 Memory: 90% for 4m (snoozed until 13:00)"},
		{"unplug reminder", []*indicator{firing("battery_charge", "Battery charge", false)}, tray.OK, "🔌 Battery charged to 90%: unplug the charger"},
	} {
		d := &Daemon{inds: tc.inds}
		s := d.trayState(nil, now)
		if s.Level != tc.level || s.Menu[0].Label != tc.first {
			t.Errorf("%s: level %d, first entry %q; want %d, %q", tc.name, s.Level, s.Menu[0].Label, tc.level, tc.first)
		}
	}
}

func TestRecentlyResolved(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.Local)
	ev := func(id, kind string, ago time.Duration) api.Event {
		return api.Event{Indicator: id, Kind: kind, Time: now.Add(-ago)}
	}
	names := map[string]string{"cpu_load": "CPU load", "memory": "Memory", "swap": "Swap", "battery": "Battery"}
	items := recentlyResolved([]api.Event{
		ev("swap", "resolved", time.Minute), // firing again
		ev("cpu_load", "resolved", time.Hour),
		ev("cpu_load", "fired", 2*time.Hour),
		ev("cpu_load", "resolved", 3*time.Hour), // same indicator, older
		ev("gone", "resolved", 3*time.Hour),
		ev("memory", "cleared", 13*time.Hour),
		ev("battery", "resolved", 25*time.Hour), // too old
	}, names, map[string]bool{"swap": true}, now)
	var got []string
	for _, it := range items {
		got = append(got, it.Label)
	}
	if want := "CPU load, 11:00|Memory, yesterday 23:00"; strings.Join(got, "|") != want {
		t.Errorf("got %q, want %q", strings.Join(got, "|"), want)
	}
}
