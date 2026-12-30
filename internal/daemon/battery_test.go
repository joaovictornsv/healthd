package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/joaovictornsv/healthd/internal/alert"
	"github.com/joaovictornsv/healthd/internal/config"
	"github.com/joaovictornsv/healthd/internal/hw"
	"github.com/joaovictornsv/healthd/internal/notify"
)

func fakeBattery(t *testing.T) (hw.Hardware, func(status, capacity string)) {
	t.Helper()
	dir := t.TempDir()
	set := func(status, capacity string) {
		for name, v := range map[string]string{"status": status, "capacity": capacity} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(v+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return hw.Hardware{CPUs: 4, Batteries: []hw.Battery{{Name: "BAT0", Dir: dir}}}, set
}

func TestUnplugReminder(t *testing.T) {
	h, set := fakeBattery(t)
	cfg := config.Default()
	cfg.Battery.UnplugAt = fptr(80)
	s := firstOfKind(buildSpecs(cfg, h, nil), "battery_charge")
	if s == nil {
		t.Fatal("no battery_charge indicator")
	}
	ind := &indicator{spec: *s}
	now := time.Now()
	for i, step := range []struct {
		status, capacity string
		want             alert.Event
	}{
		{"Discharging", "90", alert.None},
		{"Charging", "79", alert.None},
		{"Charging", "80", alert.Fired},
		{"Full", "100", alert.None}, // hours later: no repeat
		{"Not charging", "78", alert.None},
		{"Unknown", "78", alert.Cleared},
		{"Charging", "85", alert.Fired},
		{"Discharging", "85", alert.Cleared},
		{"Not charging", "85", alert.Fired}, // a new charge reminds again
	} {
		set(step.status, step.capacity)
		r, err := ind.spec.read()
		if err != nil {
			t.Fatal(err)
		}
		ind.reading = r
		now = now.Add(3 * time.Hour)
		if got := ind.alert.Update(ind.rule, r.Value, r.Active, now); got != step.want {
			t.Errorf("step %d (%s %s%%): event %q, want %q", i, step.status, step.capacity, got, step.want)
		}
	}

	m := message(ind, alert.Fired, nil)
	if m.Urgency != notify.Normal || !strings.Contains(m.Title, "charged to 85%") || m.Body != "You can unplug the charger." {
		t.Errorf("message = %+v", m)
	}
	if got := summary(ind, alert.Fired); got != "Battery charged to 85%: unplug the charger (alert at 80%)" {
		t.Errorf("summary = %q", got)
	}
}

func TestUnplugReminderOff(t *testing.T) {
	h, _ := fakeBattery(t)
	if firstOfKind(buildSpecs(config.Default(), h, nil), "battery_charge") != nil {
		t.Error("reminder should be off by default")
	}
	cfg, off := config.Default(), false
	cfg.Battery.UnplugAt, cfg.Battery.Enabled = fptr(80), &off
	if firstOfKind(buildSpecs(cfg, h, nil), "battery_charge") != nil {
		t.Error("battery.enabled = false should turn the reminder off too")
	}
}
