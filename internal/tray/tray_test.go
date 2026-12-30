package tray

import (
	"bufio"
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// fakeWatcher stands in for the panel.
type fakeWatcher struct{ registered chan string }

func (w fakeWatcher) RegisterStatusNotifierItem(service string, sender dbus.Sender) *dbus.Error {
	w.registered <- string(sender) + service
	return nil
}

// The icon registers when the panel starts late or restarts, and leaves the
// bus when hidden.
func TestPanelLifecycle(t *testing.T) {
	bin, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon not installed")
	}
	bus := exec.Command(bin, "--session", "--nofork", "--print-address")
	out, err := bus.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := bus.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { bus.Process.Kill(); bus.Wait() }()
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(address))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr := New(nil)
	tr.Show(State{Level: Warning, Menu: []Item{{Key: "a", Label: "A"}}})
	go tr.Run(ctx)
	waitFor(t, "connection", func() bool { return tr.connected() })

	panel, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer panel.Close()
	w := fakeWatcher{make(chan string, 4)}
	if err := panel.Export(w, watcherPath, watcherIface); err != nil {
		t.Fatal(err)
	}
	var item string
	for _, start := range []string{"late start", "restart"} {
		if _, err := panel.RequestName(watcherName, dbus.NameFlagDoNotQueue); err != nil {
			t.Fatal(err)
		}
		select {
		case item = <-w.registered:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: icon not registered", start)
		}
		if _, err := panel.ReleaseName(watcherName); err != nil {
			t.Fatal(err)
		}
	}

	name, _, _ := strings.Cut(item, "/")
	obj := panel.Object(name, itemPath)
	if v, err := obj.GetProperty(itemIface + ".Menu"); err != nil || v.Value() != menuPath {
		t.Errorf("Menu = %v, %v", v, err)
	}
	var rev uint32
	var l layout
	err = panel.Object(name, menuPath).Call(menuIface+".GetLayout", 0, int32(0), int32(-1), []string{}).Store(&rev, &l)
	if err != nil || len(l.Children) != 1 {
		t.Errorf("layout = %+v, %v", l, err)
	}

	tr.Hide()
	waitFor(t, "disconnect", func() bool { return !tr.connected() })
	tr.Show(State{})
	waitFor(t, "reconnection", func() bool { return tr.connected() })
}

func (t *Tray) connected() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.conn != nil
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
