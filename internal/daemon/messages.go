package daemon

import (
	"fmt"
	"strings"
	"time"

	"github.com/joaovictornsv/healthd/internal/alert"
	"github.com/joaovictornsv/healthd/internal/api"
	"github.com/joaovictornsv/healthd/internal/config"
	"github.com/joaovictornsv/healthd/internal/metrics"
	"github.com/joaovictornsv/healthd/internal/notify"
)

func (ind *indicator) displayName() string {
	return api.Indicator{Name: ind.name, Device: ind.device}.DisplayName()
}

func (ind *indicator) value() string {
	return api.FormatValue(ind.unit, ind.reading.Value)
}

func (ind *indicator) threshold(v float64) string {
	return api.FormatValue(ind.unit, v)
}

// badWord describes the problem direction: "high" or "low".
func (ind *indicator) badWord() string {
	if ind.rule.Below {
		return "low"
	}
	return "high"
}

// summary is the one-line description stored with an alert event.
func summary(ind *indicator, ev alert.Event) string {
	name := ind.displayName()
	switch ev {
	case alert.Fired:
		if ind.kind == "kernel" {
			return "Memory limit: " + strings.Join(kernelLines(ind, 1), "")
		}
		if ind.kind == "battery_charge" {
			return fmt.Sprintf("Battery charged to %s: unplug the charger (alert at %s)", ind.value(), ind.threshold(ind.rule.FireAt))
		}
		return fmt.Sprintf("%s %s: %s (alert at %s)", name, ind.badWord(), ind.value(), ind.threshold(ind.rule.FireAt))
	case alert.Escalated:
		return fmt.Sprintf("%s critical: %s (critical at %s)", name, ind.value(), ind.threshold(*ind.rule.CriticalAt))
	case alert.Resolved:
		return fmt.Sprintf("%s back to normal: %s", name, ind.value())
	case alert.Cleared:
		return fmt.Sprintf("%s alert cleared (%s)", name, ind.reading.Status)
	}
	return name
}

func sounds(cfg *config.Config) notify.Sounds {
	return notify.Sounds{
		On: cfg.SoundEnabled(),
		Files: map[notify.Sound]string{
			notify.SoundFiring:   cfg.Notify.FiringSound,
			notify.SoundCritical: cfg.Notify.CriticalSound,
			notify.SoundResolved: cfg.Notify.ResolvedSound,
		},
	}
}

func message(ind *indicator, ev alert.Event, top []metrics.Proc) notify.Message {
	name := ind.displayName()
	m := notify.Message{Key: ind.id, Urgency: notify.Normal, Icon: "dialog-warning", Sound: notify.SoundFiring}
	if ind.alert.Critical {
		m.Urgency, m.Icon, m.Sound = notify.Critical, "dialog-error", notify.SoundCritical
	}

	var body []string
	switch ev {
	case alert.Fired:
		if ind.kind == "kernel" {
			// Only memory limit kills fire without being critical.
			m.Title = "⚠️ Process killed at its memory limit"
			break
		}
		if ind.kind == "battery_charge" {
			m.Title, m.Icon = fmt.Sprintf("🔌 Battery charged to %s", ind.value()), "battery-full-charging"
			break
		}
		m.Title = fmt.Sprintf("%s %s %s", icon(ind), name, ind.badWord())
		line := fmt.Sprintf("%s is at %s", name, ind.value())
		if ind.rule.For > 0 {
			line += fmt.Sprintf(" for %s", metrics.Duration(ind.rule.For))
		}
		body = append(body, line+fmt.Sprintf(" (alert at %s).", ind.threshold(ind.rule.FireAt)))
	case alert.Escalated:
		m.Title = fmt.Sprintf("🚨 %s critical", name)
		body = append(body, fmt.Sprintf("%s is at %s (critical at %s).", name, ind.value(), ind.threshold(*ind.rule.CriticalAt)))
	case alert.Repeated:
		state := "still " + ind.badWord()
		if ind.kind == "kernel" {
			state = "still has warnings"
		}
		if ind.alert.Critical {
			state = "still critical"
		}
		m.Title = fmt.Sprintf("%s %s %s", icon(ind), name, state)
		body = append(body, fmt.Sprintf("%s is at %s, for %s now.", name, ind.value(), metrics.Duration(time.Since(ind.alert.Since))))
	case alert.Resolved:
		m.Title = fmt.Sprintf("✅ %s back to normal", name)
		m.Urgency, m.Icon, m.Sound = notify.Low, "dialog-information", notify.SoundResolved
		body = append(body, fmt.Sprintf("%s is at %s.", name, ind.value()))
	}

	if ev != alert.Resolved {
		body = append(body, advice(ind)...)
		if len(top) > 0 {
			body = append(body, "Top processes:")
			for _, p := range top[:min(3, len(top))] {
				body = append(body, "  "+procLine(ind.kind, p))
			}
		}
	}
	m.Body = strings.Join(body, "\n")
	return m
}

func icon(ind *indicator) string {
	switch {
	case ind.alert.Critical:
		return "🚨"
	case ind.kind == "battery":
		return "🔋"
	case ind.kind == "cpu_temp" || ind.kind == "disk_temp":
		return "🔥"
	}
	return "⚠️"
}

func advice(ind *indicator) []string {
	switch ind.kind {
	case "battery":
		return []string{ind.reading.Status + ". Connect power."}
	case "battery_charge":
		return []string{"You can unplug the charger."}
	case "kernel":
		return kernelLines(ind, 3)
	case "disk_usage":
		return []string{ind.reading.Status + " used."}
	}
	return nil
}

// kernelLines are the last n bursts of kernel messages, newest first.
func kernelLines(ind *indicator, n int) []string {
	var lines []string
	recent, _ := ind.reading.Detail["recent"].([]metrics.KernelEvent)
	for _, e := range recent[:min(n, len(recent))] {
		line := truncate(e.Message, 160)
		if e.Count > 1 {
			line += fmt.Sprintf(" (×%s)", api.Thousands(e.Count))
		}
		lines = append(lines, line)
	}
	return lines
}

func procLine(kind string, p metrics.Proc) string {
	if kind == "memory" || kind == "swap" {
		return fmt.Sprintf("%s (%s)", p.Name, metrics.Bytes(p.Mem))
	}
	return fmt.Sprintf("%s (%.0f%% CPU)", p.Name, p.CPU)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
