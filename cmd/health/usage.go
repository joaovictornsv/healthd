package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/joaovictornsv/healthd/internal/config"
	"github.com/joaovictornsv/healthd/internal/hw"
	"github.com/joaovictornsv/healthd/internal/metrics"
	"github.com/joaovictornsv/healthd/internal/paths"
	"github.com/joaovictornsv/healthd/internal/usage"
)

const (
	measureFor = 2 * time.Second
	// exitBusy is separate from 1 (error) and 2 (usage) so scripts can tell
	// "wait" from "broken".
	exitBusy = 3
)

func measurer(cfg *config.Config) func(context.Context) (usage.Snapshot, error) {
	sensor := hw.Detect(cfg.CPUTemp.Sensor, cfg.CPUTemp.Label).CPUTemp
	return func(ctx context.Context) (usage.Snapshot, error) {
		return usage.Measure(ctx, measureFor, sensor)
	}
}

// subcommandFlags parses the flags after a command name. It exits on bad ones.
func subcommandFlags(name string, args []string, asJSON *bool, define func(*flag.FlagSet)) {
	fs := flag.NewFlagSet("health "+name, flag.ExitOnError)
	fs.BoolVar(asJSON, "json", *asJSON, "print raw JSON")
	define(fs)
	fs.Parse(args)
	if fs.NArg() > 0 {
		fs.Usage()
		os.Exit(2)
	}
}

// check reports whether there is room for heavy work.
func check(args []string, asJSON bool) (free bool, err error) {
	var wait time.Duration
	subcommandFlags("check", args, &asJSON, func(fs *flag.FlagSet) {
		fs.DurationVar(&wait, "wait", 0, "keep checking for up to this long until there is room, e.g. 10m")
	})
	cfg, _, _, err := config.Load(paths.ConfigFile())
	if err != nil {
		return false, err
	}
	limits := usage.Limits(cfg.Check.Limits())
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	s, busy, err := usage.WaitUntilFree(ctx, wait, limits, measurer(cfg))
	if err != nil {
		return false, err
	}
	free = len(busy) == 0
	top := s.Groups[:min(3, len(s.Groups))]
	if asJSON {
		s.Groups = top
		return free, printJSON(struct {
			Free   bool         `json:"free"`
			Busy   []string     `json:"busy"`
			Limits usage.Limits `json:"limits"`
			usage.Snapshot
		}{free, append([]string{}, busy...), limits, s})
	}
	if free {
		fmt.Printf("%s: %s\n", paint("32", "OK"), totals(s))
		return true, nil
	}
	fmt.Printf("%s: %s\n", paint("31", "BUSY"), strings.Join(busy, ", "))
	fmt.Println("Using the most:")
	for _, g := range top {
		fmt.Printf("  %s: %s, %.0f%% CPU (%s)\n", g.Name(), metrics.Bytes(g.Mem), g.CPU, strings.Join(g.Programs, ", "))
	}
	return false, nil
}

func totals(s usage.Snapshot) string {
	out := fmt.Sprintf("memory %.0f%%, CPU %.0f%%", s.Memory, s.CPU)
	if s.CPUTemp != nil {
		out += fmt.Sprintf(", CPU temp %.0f°C", *s.CPUTemp)
	}
	return out
}

// top lists what is using the machine, by project and session.
func top(args []string, asJSON bool) error {
	n := 10
	subcommandFlags("top", args, &asJSON, func(fs *flag.FlagSet) {
		fs.IntVar(&n, "n", n, "how many groups to show")
	})
	cfg, _, _, err := config.Load(paths.ConfigFile())
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	s, err := measurer(cfg)(ctx)
	if err != nil {
		return err
	}
	s.Groups = s.Groups[:max(0, min(n, len(s.Groups)))]
	if asJSON {
		return printJSON(s)
	}
	fmt.Printf("%s (%s of %s)\n\n", totals(s), metrics.Bytes(s.MemUsed), metrics.Bytes(s.MemTotal))
	fmt.Printf("%10s %5s %5s  %-28s %s\n", "MEMORY", "CPU", "PROCS", "PROGRAMS", "PROJECT / SESSION")
	for _, g := range s.Groups {
		where := "—"
		if g.Project != "" || g.Session != "" {
			where = g.Name()
		}
		fmt.Printf("%10s %4.0f%% %5d  %-28s %s\n", metrics.Bytes(g.Mem), g.CPU, g.Processes, shorten(strings.Join(g.Programs, ", "), 28), where)
	}
	return nil
}

func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
