// Package usage measures what is using the machine right now, grouped by
// project and session, and decides whether there is room for more heavy work.
// It reads /proc directly, so it works without healthd running.
package usage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/joaovictornsv/healthd/internal/hw"
	"github.com/joaovictornsv/healthd/internal/metrics"
)

const (
	clockTicks   = 100 // USER_HZ, fixed at 100 on all mainstream architectures
	tempInterval = 500 * time.Millisecond
)

// Group is every process of one project in one session. Processes outside a
// project are grouped by program name.
type Group struct {
	Project string `json:"project,omitempty"` // "repo" or "repo/worktree"
	Session string `json:"session,omitempty"` // e.g. "claude 1a2b3c4d", "container 0123456789ab"
	// Programs are the names of the biggest programs, never their arguments:
	// command lines can hold passwords and API keys.
	Programs  []string `json:"programs"`
	Processes int      `json:"processes"`
	CPU       float64  `json:"cpu"` // percent of the whole machine
	Mem       uint64   `json:"mem"` // private resident bytes
	Self      bool     `json:"self,omitempty"`
}

// Name is the short label of a group.
func (g Group) Name() string {
	name := g.Project
	if name == "" {
		name = first(g.Programs)
	}
	if g.Session != "" {
		name += " [" + g.Session + "]"
	}
	if g.Self {
		name += " (this session)"
	}
	return name
}

type Snapshot struct {
	CPU      float64  `json:"cpu"`                // percent busy over the measurement
	Memory   float64  `json:"memory"`             // percent used
	MemUsed  uint64   `json:"mem_used"`           // bytes
	MemTotal uint64   `json:"mem_total"`          // bytes
	CPUTemp  *float64 `json:"cpu_temp,omitempty"` // °C, average over the measurement
	Groups   []Group  `json:"groups"`             // biggest first
}

type process struct {
	pid   int
	ticks uint64
	start string // start time, to notice a reused pid
}

// Measure watches the machine for the given time. sensor may be nil.
func Measure(ctx context.Context, window time.Duration, sensor *hw.TempSensor) (Snapshot, error) {
	busy0, total0, err := cpuTimes()
	if err != nil {
		return Snapshot{}, err
	}
	before := map[int]process{}
	for _, pid := range pids() {
		if p, ok := readProcess(pid); ok {
			before[pid] = p
		}
	}

	var tempSum float64
	var temps int
	for end := time.Now().Add(window); ; {
		if sensor != nil {
			if r, err := metrics.Temp(*sensor); err == nil {
				tempSum += r.Value
				temps++
			}
		}
		left := time.Until(end)
		if left <= 0 {
			break
		}
		select {
		case <-ctx.Done():
			return Snapshot{}, ctx.Err()
		case <-time.After(min(left, tempInterval)):
		}
	}

	busy1, total1, err := cpuTimes()
	if err != nil {
		return Snapshot{}, err
	}
	elapsed := float64(total1 - total0)
	if total1 <= total0 {
		return Snapshot{}, fmt.Errorf("no CPU time passed in %s", window)
	}
	mem, err := metrics.Memory()
	if err != nil {
		return Snapshot{}, err
	}
	s := Snapshot{CPU: percent(busy0, busy1, elapsed), Memory: mem.Value}
	s.MemUsed, _ = mem.Detail["used"].(uint64)
	s.MemTotal, _ = mem.Detail["total"].(uint64)
	if temps > 0 {
		t := tempSum / float64(temps)
		s.CPUTemp = &t
	}
	s.Groups = groups(before, elapsed, s.MemTotal)
	return s, nil
}

func percent(before, after uint64, elapsed float64) float64 {
	if after <= before {
		return 0
	}
	return float64(after-before) / elapsed * 100
}

func groups(before map[int]process, elapsed float64, memTotal uint64) []Group {
	type group struct {
		Group
		programs map[string]float64
	}
	weight := func(cpu float64, mem uint64) float64 {
		if memTotal == 0 {
			return cpu
		}
		return cpu + float64(mem)/float64(memTotal)*100
	}
	projects := map[string]string{} // by working directory
	self := unit(os.Getpid())
	byKey := map[string]*group{}
	for _, pid := range pids() {
		p, ok := readProcess(pid)
		if !ok {
			continue
		}
		mem := privateMemory(pid)
		if mem == 0 { // kernel threads
			continue
		}
		// A process that started during the measurement counts from zero.
		prev := before[pid]
		if prev.start != p.start {
			prev.ticks = 0
		}
		cpu := percent(prev.ticks, p.ticks, elapsed)

		// The working directory of other users' processes isn't readable;
		// those fall back to the program name.
		project := ""
		if cwd, err := os.Readlink(procPath(pid, "cwd")); err == nil {
			if project, ok = projects[cwd]; !ok {
				project = projectOf(cwd)
				projects[cwd] = project
			}
		}
		u := unit(pid)
		name, session := program(pid), sessionOf(u)
		key := project + "\x00" + session
		if project == "" && session == "" {
			key = "\x00\x00" + name
		}
		g := byKey[key]
		if g == nil {
			g = &group{Group: Group{Project: project, Session: session}, programs: map[string]float64{}}
			byKey[key] = g
		}
		g.Processes++
		g.CPU += cpu
		g.Mem += mem
		g.programs[name] += weight(cpu, mem)
		g.Self = g.Self || (session != "" && u == self)
	}

	out := make([]Group, 0, len(byKey))
	for _, g := range byKey {
		names := make([]string, 0, len(g.programs))
		for n := range g.programs {
			names = append(names, n)
		}
		sort.Slice(names, func(i, j int) bool {
			a, b := g.programs[names[i]], g.programs[names[j]]
			return a > b || (a == b && names[i] < names[j])
		})
		g.Programs = names[:min(3, len(names))]
		out = append(out, g.Group)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := weight(out[i].CPU, out[i].Mem), weight(out[j].CPU, out[j].Mem)
		return a > b || (a == b && out[i].Name() < out[j].Name())
	})
	return out
}

func procPath(pid int, name string) string {
	return filepath.Join(hw.ProcRoot, strconv.Itoa(pid), name)
}

func pids() []int {
	entries, _ := os.ReadDir(hw.ProcRoot)
	var out []int
	for _, e := range entries {
		if pid, err := strconv.Atoi(e.Name()); err == nil {
			out = append(out, pid)
		}
	}
	return out
}

// cpuTimes returns the busy and total ticks of all CPUs since boot.
func cpuTimes() (busy, total uint64, err error) {
	line, _, _ := strings.Cut(hw.ReadString(filepath.Join(hw.ProcRoot, "stat")), "\n")
	fields := strings.Fields(line)
	if len(fields) < 9 || fields[0] != "cpu" {
		return 0, 0, fmt.Errorf("unexpected /proc/stat format")
	}
	// user nice system idle iowait irq softirq steal; guest time is already in user.
	for i, f := range fields[1:9] {
		v, err := strconv.ParseUint(f, 10, 64)
		if err != nil {
			return 0, 0, err
		}
		total += v
		if i != 3 && i != 4 {
			busy += v
		}
	}
	return busy, total, nil
}

func readProcess(pid int) (process, bool) {
	s := hw.ReadString(procPath(pid, "stat"))
	// The name is in parentheses and may contain spaces and parentheses.
	fields := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
	if len(fields) < 20 {
		return process{}, false
	}
	// fields[0] is field 3 (state); utime=14, stime=15, starttime=22.
	utime, _ := strconv.ParseUint(fields[11], 10, 64)
	stime, _ := strconv.ParseUint(fields[12], 10, 64)
	return process{pid: pid, ticks: utime + stime, start: fields[19]}, true
}

// privateMemory leaves out shared pages, which would count once per process.
func privateMemory(pid int) uint64 {
	fields := strings.Fields(hw.ReadString(procPath(pid, "statm")))
	if len(fields) < 3 {
		return 0
	}
	resident, _ := strconv.ParseUint(fields[1], 10, 64)
	shared, _ := strconv.ParseUint(fields[2], 10, 64)
	if resident <= shared {
		return 0
	}
	return (resident - shared) * uint64(os.Getpagesize())
}

// unit is the systemd unit (last cgroup part) a process runs in.
func unit(pid int) string {
	for _, line := range strings.Split(hw.ReadString(procPath(pid, "cgroup")), "\n") {
		if path, ok := strings.CutPrefix(line, "0::"); ok {
			return filepath.Base(path)
		}
	}
	return ""
}

var (
	agentUnit     = regexp.MustCompile(`^t3code-([a-z]+)-([0-9a-f]{8})\.scope$`)
	containerUnit = regexp.MustCompile(`^(?:docker|libpod)-([0-9a-f]{12})[0-9a-f]*\.scope$`)
)

// sessionOf names the agent session or container behind a unit, if any.
func sessionOf(unit string) string {
	if m := agentUnit.FindStringSubmatch(unit); m != nil {
		return m[1] + " " + m[2]
	}
	if m := containerUnit.FindStringSubmatch(unit); m != nil {
		return "container " + m[1]
	}
	return ""
}

// projectOf names the git checkout that contains dir: "repo", or
// "repo/worktree" for a linked worktree. "" when there is none.
func projectOf(dir string) string {
	home, _ := os.UserHomeDir()
	for ; dir != "/" && dir != "." && dir != home; dir = filepath.Dir(dir) {
		fi, err := os.Stat(filepath.Join(dir, ".git"))
		if err != nil {
			continue
		}
		name := filepath.Base(dir)
		if !fi.IsDir() {
			gitdir := strings.TrimPrefix(hw.ReadString(filepath.Join(dir, ".git")), "gitdir: ")
			if repo, _, ok := strings.Cut(gitdir, "/.git/worktrees/"); ok {
				return filepath.Base(repo) + "/" + name
			}
		}
		return name
	}
	return ""
}

// program is a readable name for a process. Scripts are named after the
// script, or the npm package it belongs to, instead of "node" or "python3".
func program(pid int) string {
	comm := hw.ReadString(procPath(pid, "comm"))
	args := strings.Split(hw.ReadString(procPath(pid, "cmdline")), "\x00")
	return programName(comm, args)
}

var packageManagers = map[string]bool{"npm": true, "npx": true, "pnpm": true, "yarn": true}

var interpreters = regexp.MustCompile(`^(node|nodejs|bun|python[0-9.]*|ruby|perl)$`)

func programName(comm string, args []string) string {
	// npm and friends put their arguments in the process name.
	if tool, _, ok := strings.Cut(comm, " "); ok && packageManagers[tool] {
		return tool
	}
	exe := filepath.Base(args[0])
	if !interpreters.MatchString(exe) {
		return comm
	}
	// Only a script directly after the interpreter's own --flag=value style
	// options is trusted; anything else could be an argument with a secret.
	for _, a := range args[1:] {
		if strings.HasPrefix(a, "--") && strings.Contains(a, "=") {
			continue
		}
		if !filepath.IsAbs(a) || strings.ContainsAny(a, " \n\t") {
			return exe
		}
		if i := strings.LastIndex(a, "/node_modules/"); i >= 0 {
			parts := strings.Split(a[i+len("/node_modules/"):], "/")
			switch {
			case parts[0] == ".bin" && len(parts) > 1:
				return parts[1]
			case strings.HasPrefix(parts[0], "@") && len(parts) > 1:
				return parts[0] + "/" + parts[1]
			}
			return parts[0]
		}
		return strings.TrimSuffix(filepath.Base(a), filepath.Ext(a))
	}
	return exe
}

func first(s []string) string {
	if len(s) == 0 {
		return "unknown"
	}
	return s[0]
}
