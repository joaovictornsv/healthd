package usage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fptr(v float64) *float64 { return &v }

var limits = Limits{Memory: 65, CPU: 80, CPUTemp: 90}

func TestBusy(t *testing.T) {
	for _, tc := range []struct {
		s    Snapshot
		want string
	}{
		{Snapshot{Memory: 64, CPU: 79, CPUTemp: fptr(89)}, ""},
		{Snapshot{Memory: 10, CPU: 10}, ""}, // no sensor
		{Snapshot{Memory: 65, CPU: 10}, "memory 65% (limit 65%)"},
		{Snapshot{Memory: 78, CPU: 95, CPUTemp: fptr(91)}, "memory 78% (limit 65%); CPU 95% (limit 80%); CPU temp 91°C (limit 90°C)"},
	} {
		if got := strings.Join(limits.Busy(tc.s), "; "); got != tc.want {
			t.Errorf("Busy(%+v) = %q, want %q", tc.s, got, tc.want)
		}
	}
}

func TestWaitUntilFree(t *testing.T) {
	calls := 0
	freeAfter := func(n int) func(context.Context) (Snapshot, error) {
		calls = 0
		return func(context.Context) (Snapshot, error) {
			calls++
			if calls > n {
				return Snapshot{Memory: 10}, nil
			}
			return Snapshot{Memory: 90}, nil
		}
	}
	pause := func() time.Duration { return time.Millisecond }
	ctx := context.Background()

	if _, busy, err := waitUntilFree(ctx, 0, limits, freeAfter(1), pause); err != nil || len(busy) == 0 || calls != 1 {
		t.Errorf("no wait: busy %q, err %v, %d calls", busy, err, calls)
	}
	if _, busy, err := waitUntilFree(ctx, time.Minute, limits, freeAfter(3), pause); err != nil || len(busy) != 0 || calls != 4 {
		t.Errorf("wait: busy %q, err %v, %d calls", busy, err, calls)
	}
	if _, busy, err := waitUntilFree(ctx, 20*time.Millisecond, limits, freeAfter(1<<30), pause); err != nil || len(busy) == 0 || calls < 2 {
		t.Errorf("timeout: busy %q, err %v, %d calls", busy, err, calls)
	}
}

func TestSessionOf(t *testing.T) {
	id := "3dcf936fe02ac81ddc38d14c18b8cd9dfb3ef008570f40f8c5d445fc925b30ad"
	for unit, want := range map[string]string{
		"t3code-claude-d7904039.scope": "claude d7904039",
		"docker-" + id + ".scope":      "container 3dcf936fe02a",
		"session-c2.scope":             "",
		"healthd.service":              "",
	} {
		if got := sessionOf(unit); got != want {
			t.Errorf("sessionOf(%q) = %q, want %q", unit, got, want)
		}
	}
}

func TestProgramNameHidesArguments(t *testing.T) {
	for _, tc := range []struct{ comm, cmdline, want string }{
		{"node", "node /w/manager/node_modules/.bin/jest --token=hunter2", "jest"},
		{"MainThread", "/usr/bin/node --max-old-space-size=4096 /w/node_modules/jest-worker/build/processChild.js", "jest-worker"},
		{"node", "node /w/node_modules/@scope/tool/cli.js", "@scope/tool"},
		{"python3", "python3 /opt/app/server.py", "server"},
		{"node", "node -e secret", "node"},
		{"python3", "python3 -c /secret", "python3"},
		{"node", "node hunter2", "node"},
		{"npm exec tool -", "npm exec tool --key=hunter2", "npm"},
		{"Isolated Web Co", "/usr/lib/firefox -contentproc", "Isolated Web Co"},
	} {
		if got := programName(tc.comm, strings.Split(tc.cmdline, " ")); got != tc.want {
			t.Errorf("programName(%q, %q) = %q, want %q", tc.comm, tc.cmdline, got, tc.want)
		}
	}
}

func TestProjectOf(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	for _, d := range []string{".git", "code/shop/.git", "code/shop/web/src", "trees/fix-1/api", "plain"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gitfile := "gitdir: " + filepath.Join(root, "code/shop/.git/worktrees/fix-1") + "\n"
	if err := os.WriteFile(filepath.Join(root, "trees/fix-1/.git"), []byte(gitfile), 0o644); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]string{
		"code/shop/web/src": "shop",
		"trees/fix-1/api":   "shop/fix-1",
		"plain":             "", // a repo in the home folder itself (dotfiles) doesn't count
	} {
		if got := projectOf(filepath.Join(root, dir)); got != want {
			t.Errorf("projectOf(%s) = %q, want %q", dir, got, want)
		}
	}
}

// Measures the real machine and looks for this test's own process.
func TestMeasure(t *testing.T) {
	s, err := Measure(context.Background(), 200*time.Millisecond, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.CPU < 0 || s.CPU > 100 || s.Memory <= 0 || s.Memory > 100 || s.MemTotal == 0 {
		t.Errorf("snapshot = %+v", s)
	}
	cwd, _ := os.Getwd()
	project := projectOf(cwd)
	if project == "" {
		t.Skip("not in a git checkout")
	}
	for _, g := range s.Groups {
		if g.Project == project && g.Processes > 0 && g.Mem > 0 {
			return
		}
	}
	t.Errorf("no group for %q in %+v", project, s.Groups)
}
