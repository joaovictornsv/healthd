package tray

import (
	"reflect"
	"strings"

	"github.com/godbus/dbus/v5"
)

const (
	menuPath  = itemPath + "/Menu"
	menuIface = "com.canonical.dbusmenu"
)

// Item is a menu entry. One without an action or children is plain text.
type Item struct {
	// Key identifies the entry among its siblings across updates, so a click
	// on an open menu runs the right action even if entries moved meanwhile.
	Key      string
	Label    string
	Action   func()
	Children []Item
}

// Separator is a line between entries.
func Separator(key string) Item { return Item{Key: key, Label: separator} }

const separator = "\x00separator"

type node struct {
	id       int32
	props    map[string]dbus.Variant
	children []*node
	action   func()
}

// menu is the current tree. IDs are stable per key and never reused.
type menu struct {
	revision uint32
	root     *node
	nodes    map[int32]*node
	ids      map[string]int32
}

func newMenu() menu {
	root := &node{props: map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")}}
	return menu{root: root, nodes: map[int32]*node{0: root}, ids: map[string]int32{"": 0}}
}

type (
	updatedProps struct {
		ID    int32
		Props map[string]dbus.Variant
	}
	removedProps struct {
		ID    int32
		Names []string
	}
)

// set replaces the entries. When only texts changed it returns those entries,
// so panels can refresh an open menu in place instead of rebuilding it.
func (m *menu) set(items []Item) (layoutChanged bool, updated []updatedProps) {
	old := m.nodes
	oldRoot := m.root
	m.nodes = map[int32]*node{}
	m.root = &node{props: oldRoot.props}
	m.nodes[0] = m.root
	m.root.children = m.build(items, "")

	if !sameShape(oldRoot, m.root) {
		m.revision++
		return true, nil
	}
	for id, n := range m.nodes {
		if !reflect.DeepEqual(old[id].props, n.props) {
			updated = append(updated, updatedProps{id, n.props})
		}
	}
	return false, updated
}

func (m *menu) build(items []Item, parent string) []*node {
	var out []*node
	for _, it := range items {
		key := parent + "/" + it.Key
		id, ok := m.ids[key]
		if !ok {
			id = int32(len(m.ids))
			m.ids[key] = id
		}
		n := &node{id: id, action: it.Action, props: map[string]dbus.Variant{}}
		if it.Label == separator {
			n.props["type"] = dbus.MakeVariant("separator")
		} else {
			// A single underscore would mark a keyboard shortcut.
			n.props["label"] = dbus.MakeVariant(strings.ReplaceAll(it.Label, "_", "__"))
			n.props["enabled"] = dbus.MakeVariant(it.Action != nil || len(it.Children) > 0)
		}
		if len(it.Children) > 0 {
			n.props["children-display"] = dbus.MakeVariant("submenu")
			n.children = m.build(it.Children, key)
		}
		m.nodes[id] = n
		out = append(out, n)
	}
	return out
}

func sameShape(a, b *node) bool {
	if a.id != b.id || len(a.props) != len(b.props) || len(a.children) != len(b.children) {
		return false
	}
	for i := range a.children {
		if !sameShape(a.children[i], b.children[i]) {
			return false
		}
	}
	return true
}

// layout is the wire form of a node: (ia{sv}av).
type layout struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

// layout converts a node and depth levels below it; -1 means all.
func (n *node) layout(depth int32) layout {
	l := layout{ID: n.id, Props: n.props, Children: []dbus.Variant{}}
	if depth != 0 {
		for _, c := range n.children {
			l.Children = append(l.Children, dbus.MakeVariant(c.layout(depth-1)))
		}
	}
	return l
}

func menuProps() map[string]any {
	return map[string]any{
		"Version":       uint32(3),
		"TextDirection": "ltr",
		"Status":        "normal",
		"IconThemePath": []string{},
	}
}

// menuMethods are the com.canonical.dbusmenu methods. Property name filters
// are ignored: callers accept extra properties.
type menuMethods struct{ t *Tray }

func unknownItem() *dbus.Error {
	return dbus.NewError("com.canonical.dbusmenu.Error.UnknownItem", []any{"no such menu item"})
}

func (m menuMethods) GetLayout(parent, depth int32, _ []string) (uint32, layout, *dbus.Error) {
	m.t.mu.Lock()
	defer m.t.mu.Unlock()
	n, ok := m.t.menu.nodes[parent]
	if !ok {
		return 0, layout{}, unknownItem()
	}
	return m.t.menu.revision, n.layout(depth), nil
}

func (m menuMethods) GetGroupProperties(ids []int32, _ []string) ([]updatedProps, *dbus.Error) {
	m.t.mu.Lock()
	defer m.t.mu.Unlock()
	out := []updatedProps{}
	if len(ids) == 0 {
		for id, n := range m.t.menu.nodes {
			out = append(out, updatedProps{id, n.props})
		}
	}
	for _, id := range ids {
		if n, ok := m.t.menu.nodes[id]; ok {
			out = append(out, updatedProps{id, n.props})
		}
	}
	return out, nil
}

func (m menuMethods) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	m.t.mu.Lock()
	defer m.t.mu.Unlock()
	if n, ok := m.t.menu.nodes[id]; ok {
		if v, ok := n.props[name]; ok {
			return v, nil
		}
	}
	return dbus.Variant{}, unknownItem()
}

func (m menuMethods) Event(id int32, event string, _ dbus.Variant, _ uint32) *dbus.Error {
	if !m.event(id, event) {
		return unknownItem()
	}
	return nil
}

func (m menuMethods) event(id int32, event string) bool {
	m.t.mu.Lock()
	n, ok := m.t.menu.nodes[id]
	m.t.mu.Unlock()
	if ok && event == "clicked" && n.action != nil {
		go n.action()
	}
	return ok
}

type menuEvent struct {
	ID        int32
	Event     string
	Data      dbus.Variant
	Timestamp uint32
}

func (m menuMethods) EventGroup(events []menuEvent) ([]int32, *dbus.Error) {
	unknown := []int32{}
	for _, e := range events {
		if !m.event(e.ID, e.Event) {
			unknown = append(unknown, e.ID)
		}
	}
	return unknown, nil
}

// The menu is always up to date, so nothing needs a refresh before showing.
func (m menuMethods) AboutToShow(int32) (bool, *dbus.Error) { return false, nil }

func (m menuMethods) AboutToShowGroup([]int32) ([]int32, []int32, *dbus.Error) {
	return []int32{}, []int32{}, nil
}
