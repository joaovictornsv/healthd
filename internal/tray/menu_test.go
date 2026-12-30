package tray

import (
	"testing"

	"github.com/godbus/dbus/v5"
)

func TestMenuUpdates(t *testing.T) {
	m := newMenu()
	entry := func(key, label string) Item { return Item{Key: key, Label: label} }

	if changed, _ := m.set([]Item{entry("a", "cpu_load 1"), entry("b", "B")}); !changed {
		t.Fatal("first layout not reported as changed")
	}
	a := m.root.children[0]
	if got := a.props["label"].Value(); got != "cpu__load 1" {
		t.Errorf("label = %q, want underscores escaped", got)
	}

	// Only a text changed: same layout, one entry to refresh.
	changed, updated := m.set([]Item{entry("a", "cpu_load 2"), entry("b", "B")})
	if changed || len(updated) != 1 || updated[0].ID != a.id {
		t.Errorf("text change: changed=%v updated=%v", changed, updated)
	}
	if changed, updated = m.set([]Item{entry("a", "cpu_load 2"), entry("b", "B")}); changed || len(updated) != 0 {
		t.Errorf("no change: changed=%v updated=%v", changed, updated)
	}

	// Entries keep their ID when others go away, and get it back later.
	if changed, _ = m.set([]Item{entry("b", "B")}); !changed || m.nodes[a.id] != nil {
		t.Error("removed entry still there")
	}
	m.set([]Item{entry("b", "B"), entry("a", "A")})
	if m.root.children[1].id != a.id {
		t.Errorf("id = %d, want %d again", m.root.children[1].id, a.id)
	}
}

func TestMenuClick(t *testing.T) {
	tr := New(nil)
	clicked := make(chan string, 1)
	tr.Show(State{Menu: []Item{{Key: "a", Label: "A", Children: []Item{
		{Key: "x", Label: "X", Action: func() { clicked <- "x" }},
	}}}})
	m := menuMethods{tr}
	id := tr.menu.root.children[0].children[0].id
	if err := m.Event(id, "clicked", dbus.MakeVariant(0), 0); err != nil {
		t.Fatal(err)
	}
	if got := <-clicked; got != "x" {
		t.Errorf("clicked %q", got)
	}
	if err := m.Event(99, "clicked", dbus.MakeVariant(0), 0); err == nil {
		t.Error("unknown entry: want an error")
	}
}

// The signatures are fixed by the protocols.
func TestWireSignatures(t *testing.T) {
	for want, v := range map[string]any{
		"(ia{sv}av)":   layout{},
		"a(ia{sv})":    []updatedProps{},
		"a(ias)":       []removedProps{},
		"a(iiay)":      []pixmap{},
		"(sa(iiay)ss)": tooltip{},
		"a(isvu)":      []menuEvent{},
	} {
		if got := dbus.SignatureOf(v).String(); got != want {
			t.Errorf("%T: signature %s, want %s", v, got, want)
		}
	}
}
