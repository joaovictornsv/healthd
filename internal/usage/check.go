package usage

import (
	"context"
	"fmt"
	"math/rand/v2"
	"time"
)

// Limits are the levels at which new heavy work should wait. They are lower
// than the alert thresholds: an alert means there already is a problem.
type Limits struct {
	Memory  float64 `json:"memory"`   // percent
	CPU     float64 `json:"cpu"`      // percent
	CPUTemp float64 `json:"cpu_temp"` // °C
}

// Busy lists the limits the machine is at or over. Empty means there is room.
func (l Limits) Busy(s Snapshot) []string {
	var out []string
	if s.Memory >= l.Memory {
		out = append(out, fmt.Sprintf("memory %.0f%% (limit %.0f%%)", s.Memory, l.Memory))
	}
	if s.CPU >= l.CPU {
		out = append(out, fmt.Sprintf("CPU %.0f%% (limit %.0f%%)", s.CPU, l.CPU))
	}
	if s.CPUTemp != nil && *s.CPUTemp >= l.CPUTemp {
		out = append(out, fmt.Sprintf("CPU temp %.0f°C (limit %.0f°C)", *s.CPUTemp, l.CPUTemp))
	}
	return out
}

// WaitUntilFree measures until there is room or wait is over, and returns the
// last measurement with the limits it hit. The pause between tries is random
// so that several waiting sessions don't all start at the same moment.
func WaitUntilFree(ctx context.Context, wait time.Duration, l Limits, measure func(context.Context) (Snapshot, error)) (Snapshot, []string, error) {
	return waitUntilFree(ctx, wait, l, measure, func() time.Duration {
		return 5*time.Second + rand.N(10*time.Second)
	})
}

func waitUntilFree(ctx context.Context, wait time.Duration, l Limits, measure func(context.Context) (Snapshot, error), pause func() time.Duration) (Snapshot, []string, error) {
	deadline := time.Now().Add(wait)
	for {
		s, err := measure(ctx)
		if err != nil {
			return s, nil, err
		}
		busy := l.Busy(s)
		left := time.Until(deadline)
		if len(busy) == 0 || left <= 0 {
			return s, busy, nil
		}
		select {
		case <-ctx.Done():
			return s, busy, ctx.Err()
		case <-time.After(min(left, pause())):
		}
	}
}
