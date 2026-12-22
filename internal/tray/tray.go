// Package tray shows running services in a StatusNotifierItem menu.
package tray

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"

	"github.com/devlinger/devlinger/internal/monitor"
	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

const (
	itemInterface = "org.kde.StatusNotifierItem"
	itemPath      = dbus.ObjectPath("/StatusNotifierItem")

	menuInterface = "com.canonical.dbusmenu"
	menuPath      = dbus.ObjectPath("/MenuBar")

	watcherInterface = "org.kde.StatusNotifierWatcher"
	watcherPath      = dbus.ObjectPath("/StatusNotifierWatcher")

	busInterface = "org.freedesktop.DBus"
)

type Tray struct {
	conn    *dbus.Conn
	name    string
	props   *prop.Properties
	session *session
}

// New waits until a StatusNotifierWatcher accepts the tray item or ctx ends.
func New(ctx context.Context) (*Tray, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, err
	}
	t := &Tray{
		conn: conn,
		name: fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid()),
		session: newSession(ctx, desktop{
			stop:   monitor.Stop,
			open:   openURL,
			notify: sendNotification(ctx, conn),
		}),
	}
	if err := t.start(ctx); err != nil {
		conn.Close()
		return nil, err
	}
	return t, nil
}

func (t *Tray) start(ctx context.Context) error {
	if err := t.export(); err != nil {
		return err
	}
	signals := make(chan *dbus.Signal, 16)
	t.conn.Signal(signals)
	if err := t.conn.AddMatchSignal(
		dbus.WithMatchSender(busInterface),
		dbus.WithMatchInterface(busInterface),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, watcherInterface),
	); err != nil {
		return fmt.Errorf("subscribe to watcher changes: %w", err)
	}
	if err := t.conn.AddMatchSignal(
		dbus.WithMatchInterface(notificationsInterface),
		dbus.WithMatchObjectPath(notificationsPath),
	); err != nil {
		log.Printf("subscribe to notification actions: %v", err)
	}
	if err := t.awaitWatcher(ctx, signals); err != nil {
		return fmt.Errorf("register system tray indicator: %w", err)
	}
	go t.handleSignals(ctx, signals)
	return nil
}

func (t *Tray) export() error {
	reply, err := t.conn.RequestName(t.name, dbus.NameFlagDoNotQueue)
	if err != nil {
		return err
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return errors.New("indicator name already owned")
	}
	if err := t.conn.Export(statusItem{}, itemPath, itemInterface); err != nil {
		return err
	}
	if err := t.conn.Export(menuService{t.session.menu}, menuPath, menuInterface); err != nil {
		return err
	}
	themePath, err := writeIcons()
	if err != nil {
		log.Printf("write tray icons: %v", err)
	}
	fixed := func(value any) *prop.Prop { return &prop.Prop{Value: value, Emit: prop.EmitFalse} }
	t.props, err = prop.Export(t.conn, itemPath, prop.Map{itemInterface: {
		"Category":      fixed("ApplicationStatus"),
		"Id":            fixed("devlinger"),
		"Title":         {Value: t.title(), Emit: prop.EmitTrue},
		"Status":        fixed("Active"),
		"IconName":      fixed(iconName(t.session.active)),
		"IconThemePath": fixed(themePath),
		"IconPixmap":    fixed(trayIcon(t.session.active)),
		"Menu":          fixed(menuPath),
		"ItemIsMenu":    fixed(true),
	}})
	if err != nil {
		return err
	}
	_, err = prop.Export(t.conn, menuPath, prop.Map{menuInterface: {
		"Version":       fixed(uint32(3)),
		"TextDirection": fixed("ltr"),
		"Status":        fixed("normal"),
		"IconThemePath": fixed([]string{}),
	}})
	return err
}

func (t *Tray) title() string { return "DevLinger — " + t.session.title }

// Update shows the result of a scan. It must not run concurrently with itself
// or with Close.
func (t *Tray) Update(services []monitor.Service, scanErr error) {
	if !t.session.update(services, scanErr) {
		return
	}
	t.props.SetMust(itemInterface, "Title", t.title())
	t.props.SetMust(itemInterface, "IconName", iconName(t.session.active))
	t.props.SetMust(itemInterface, "IconPixmap", trayIcon(t.session.active))
	t.conn.Emit(itemPath, itemInterface+".NewIcon")
	t.conn.Emit(itemPath, itemInterface+".NewTitle")
	t.conn.Emit(menuPath, menuInterface+".LayoutUpdated", t.session.menu.currentRevision(), int32(0))
}

// Refresh receives when the services should be scanned without waiting.
func (t *Tray) Refresh() <-chan struct{} { return t.session.refresh }

func (t *Tray) Close() { t.conn.Close() }

func (t *Tray) register(ctx context.Context) error {
	return t.conn.Object(watcherInterface, watcherPath).
		CallWithContext(ctx, watcherInterface+".RegisterStatusNotifierItem", 0, t.name).Err
}

// awaitWatcher registers the item, waiting for a watcher if none runs yet.
// signals must already be subscribed to watcher changes.
func (t *Tray) awaitWatcher(ctx context.Context, signals <-chan *dbus.Signal) error {
	for {
		err := t.register(ctx)
		if !hasNoOwner(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-signals:
		}
	}
}

func hasNoOwner(err error) bool {
	var busErr dbus.Error
	return errors.As(err, &busErr) &&
		(busErr.Name == busInterface+".Error.ServiceUnknown" || busErr.Name == busInterface+".Error.NameHasNoOwner")
}

// handleSignals runs until the connection closes.
func (t *Tray) handleSignals(ctx context.Context, signals <-chan *dbus.Signal) {
	for signal := range signals {
		if signal.Name != busInterface+".NameOwnerChanged" {
			t.session.notifier.handle(signal)
			continue
		}
		var name, oldOwner, newOwner string
		if dbus.Store(signal.Body, &name, &oldOwner, &newOwner) != nil || newOwner == "" {
			continue
		}
		if err := t.register(ctx); err != nil && ctx.Err() == nil {
			log.Printf("re-register system tray indicator: %v", err)
		}
	}
}

// statusItem answers clicks on the icon; hosts open the menu themselves.
type statusItem struct{}

func (statusItem) Activate(int32, int32) *dbus.Error          { return nil }
func (statusItem) SecondaryActivate(int32, int32) *dbus.Error { return nil }
func (statusItem) ContextMenu(int32, int32) *dbus.Error       { return nil }
func (statusItem) Scroll(int32, string) *dbus.Error           { return nil }

func openURL(url string) error { return exec.Command("xdg-open", url).Run() }
