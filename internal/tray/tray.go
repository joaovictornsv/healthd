// Package tray shows a status icon with a menu in the desktop panel. It
// speaks the StatusNotifierItem and dbusmenu protocols directly over D-Bus,
// so it needs no GUI toolkit. Without a panel that supports them it waits
// quietly for one to appear.
package tray

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// Level selects the icon.
type Level int

const (
	OK Level = iota
	Snoozed
	Warning
	Critical
)

// State is everything the tray shows.
type State struct {
	Level   Level
	Tooltip string
	Menu    []Item
}

const (
	// Cinnamon opens the menu on a left click only for items under this
	// path (the one libayatana-appindicator uses); others get Activate.
	itemPath  = dbus.ObjectPath("/org/ayatana/NotificationItem/healthd")
	itemIface = "org.kde.StatusNotifierItem"

	watcherName  = "org.kde.StatusNotifierWatcher"
	watcherPath  = dbus.ObjectPath("/StatusNotifierWatcher")
	watcherIface = "org.kde.StatusNotifierWatcher"

	propsIface = "org.freedesktop.DBus.Properties"

	retryInterval = 30 * time.Second
)

type Tray struct {
	// activate runs when the panel reports a plain click instead of opening
	// the menu itself.
	activate func()
	wake     chan struct{} // shown changed

	mu    sync.Mutex
	shown bool
	level Level
	tip   string
	menu  menu
	conn  *dbus.Conn // nil while not on the bus
}

func New(activate func()) *Tray {
	return &Tray{activate: activate, wake: make(chan struct{}, 1), menu: newMenu()}
}

// Show displays the icon, or updates it if already displayed.
func (t *Tray) Show(s State) {
	t.mu.Lock()
	defer t.mu.Unlock()
	iconChanged, tipChanged := s.Level != t.level, s.Tooltip != t.tip
	t.level, t.tip = s.Level, s.Tooltip
	layoutChanged, updated := t.menu.set(s.Menu)
	if t.conn != nil {
		if iconChanged {
			t.emit(itemPath, itemIface+".NewIcon")
		}
		if tipChanged {
			t.emit(itemPath, itemIface+".NewToolTip")
		}
		if layoutChanged {
			t.emit(menuPath, menuIface+".LayoutUpdated", t.menu.revision, int32(0))
		} else if len(updated) > 0 {
			t.emit(menuPath, menuIface+".ItemsPropertiesUpdated", updated, []removedProps{})
		}
	}
	t.setShown(true)
}

// Hide removes the icon from the panel.
func (t *Tray) Hide() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.setShown(false)
}

func (t *Tray) setShown(shown bool) {
	if t.shown == shown {
		return
	}
	t.shown = shown
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

func (t *Tray) isShown() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.shown
}

func (t *Tray) emit(path dbus.ObjectPath, signal string, args ...any) {
	if err := t.conn.Emit(path, signal, args...); err != nil {
		slog.Debug("tray signal", "signal", signal, "err", err)
	}
}

// Run keeps the icon in the panel while it should be shown, reconnecting
// after errors. It returns when ctx is done.
func (t *Tray) Run(ctx context.Context) {
	lastErr := ""
	for ctx.Err() == nil {
		if !t.isShown() {
			select {
			case <-ctx.Done():
			case <-t.wake:
			}
			continue
		}
		err := t.session(ctx)
		if err == nil {
			continue
		}
		if err.Error() != lastErr {
			slog.Warn("tray icon unavailable, will keep trying", "err", err)
			lastErr = err.Error()
		}
		select {
		case <-ctx.Done():
		case <-time.After(retryInterval):
		}
	}
}

// session holds one bus connection for as long as the icon is shown. The
// panel drops the icon when the connection closes.
func (t *Tray) session(ctx context.Context) error {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return fmt.Errorf("connect to session bus: %w", err)
	}
	defer func() {
		t.mu.Lock()
		t.conn = nil
		t.mu.Unlock()
		conn.Close()
	}()

	for _, e := range []struct {
		v     any
		path  dbus.ObjectPath
		iface string
	}{
		{itemMethods{t}, itemPath, itemIface},
		{properties{itemIface, t.itemProps}, itemPath, propsIface},
		{menuMethods{t}, menuPath, menuIface},
		{properties{menuIface, menuProps}, menuPath, propsIface},
	} {
		if err := conn.Export(e.v, e.path, e.iface); err != nil {
			return err
		}
	}
	// Watch for the panel starting or restarting before the first
	// registration, so neither order misses it.
	signals := make(chan *dbus.Signal, 16)
	conn.Signal(signals)
	if err := conn.AddMatchSignal(
		dbus.WithMatchSender("org.freedesktop.DBus"),
		dbus.WithMatchInterface("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, watcherName),
	); err != nil {
		return err
	}

	t.mu.Lock()
	t.conn = conn
	t.mu.Unlock()
	register(conn)

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-conn.Context().Done():
			return errors.New("session bus connection lost")
		case <-t.wake:
			if !t.isShown() {
				return nil
			}
		case s := <-signals:
			if s == nil || s.Name != "org.freedesktop.DBus.NameOwnerChanged" || len(s.Body) != 3 {
				continue
			}
			if owner, _ := s.Body[2].(string); owner != "" {
				register(conn)
			}
		}
	}
}

// register passes a path, which panels combine with the connection's name.
func register(conn *dbus.Conn) {
	err := conn.Object(watcherName, watcherPath).Call(watcherIface+".RegisterStatusNotifierItem", 0, string(itemPath)).Err
	if err != nil {
		slog.Info("no tray in this desktop yet, waiting for one", "err", err)
		return
	}
	slog.Info("tray icon registered")
}

type tooltip struct {
	IconName string
	Icon     []pixmap
	Title    string
	Text     string
}

func (t *Tray) itemProps() map[string]any {
	t.mu.Lock()
	defer t.mu.Unlock()
	return map[string]any{
		"Category":            "Hardware",
		"Id":                  "healthd",
		"Title":               "healthd",
		"Status":              "Active",
		"WindowId":            int32(0),
		"IconName":            "",
		"IconPixmap":          icons(t.level),
		"OverlayIconName":     "",
		"OverlayIconPixmap":   []pixmap{},
		"AttentionIconName":   "",
		"AttentionIconPixmap": []pixmap{},
		"AttentionMovieName":  "",
		"IconThemePath":       "",
		"ToolTip":             tooltip{Icon: []pixmap{}, Title: "healthd", Text: t.tip},
		"ItemIsMenu":          true,
		"Menu":                menuPath,
	}
}

// itemMethods are the StatusNotifierItem methods. ItemIsMenu tells panels to
// open the menu on click; Activate covers those that don't.
type itemMethods struct{ t *Tray }

func (m itemMethods) Activate(x, y int32) *dbus.Error {
	go m.t.activate()
	return nil
}
func (m itemMethods) SecondaryActivate(x, y int32) *dbus.Error           { return nil }
func (m itemMethods) ContextMenu(x, y int32) *dbus.Error                 { return nil }
func (m itemMethods) Scroll(delta int32, orientation string) *dbus.Error { return nil }

// properties serves read-only D-Bus properties of one interface.
type properties struct {
	iface string
	get   func() map[string]any
}

func (p properties) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	if v, ok := p.get()[name]; ok && iface == p.iface {
		return dbus.MakeVariant(v), nil
	}
	return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{iface + "." + name})
}

func (p properties) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	out := map[string]dbus.Variant{}
	if iface == p.iface {
		for k, v := range p.get() {
			out[k] = dbus.MakeVariant(v)
		}
	}
	return out, nil
}

func (p properties) Set(iface, name string, _ dbus.Variant) *dbus.Error {
	return dbus.NewError("org.freedesktop.DBus.Error.PropertyReadOnly", []any{iface + "." + name})
}
