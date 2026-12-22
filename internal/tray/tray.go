package tray

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"reflect"
	"sync"
	"time"

	"github.com/devlinger/devlinger/internal/monitor"
	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

const (
	itemPath = dbus.ObjectPath("/StatusNotifierItem")
	menuPath = dbus.ObjectPath("/MenuBar")

	emptyID  = 1
	noticeID = 2

	// firstActionID keeps generated row IDs away from the fixed ones above.
	firstActionID int32 = 1_000_000

	watcherRetryDelay = 5 * time.Second

	stopSettleDelay = time.Second
	maxNameLen      = 40
)

type Tray struct {
	conn             *dbus.Conn
	props            *prop.Properties
	mu               sync.RWMutex
	menu             []layout
	actions          map[int32]action
	ids, previousIDs map[string]int32
	projects         int
	nextID           int32
	revision         uint32
	// notice explains why the last scan failed; empty when it succeeded.
	notice     string
	ctx        context.Context
	stop       func(context.Context, monitor.Service) error
	open       func(url string) error
	notify     func(summary, body string, actions []string) uint32
	groups     map[string]group
	editorOpen map[string]bool
	pendingMu  sync.Mutex
	pending    map[uint32][]monitor.Service
	refresh    chan struct{}

	// Lifecycle of the D-Bus watcher observer.
	cancel    context.CancelFunc
	done      chan struct{}
	closeOnce sync.Once
}

func isWatcherUnavailable(err error) bool {
	var dbusErr dbus.Error

	if !errors.As(err, &dbusErr) {
		var ptr *dbus.Error
		if !errors.As(err, &ptr) || ptr == nil {
			return false
		}
		dbusErr = *ptr
	}

	switch dbusErr.Name {
	case "org.freedesktop.DBus.Error.ServiceUnknown",
		"org.freedesktop.DBus.Error.NameHasNoOwner":
		return true
	default:
		return false
	}
}

func isWatcherAcquired(signal *dbus.Signal) bool {
	if signal == nil ||
		signal.Name != "org.freedesktop.DBus.NameOwnerChanged" ||
		len(signal.Body) != 3 {
		return false
	}

	service, ok := signal.Body[0].(string)
	if !ok || service != "org.kde.StatusNotifierWatcher" {
		return false
	}

	newOwner, ok := signal.Body[2].(string)
	return ok && newOwner != ""
}

func waitForWatcher(
	ctx context.Context,
	conn *dbus.Conn,
	signals <-chan *dbus.Signal,
	name string,
) error {
	watcher := conn.Object(
		"org.kde.StatusNotifierWatcher",
		"/StatusNotifierWatcher",
	)

	for {
		call := watcher.CallWithContext(
			ctx,
			"org.kde.StatusNotifierWatcher.RegisterStatusNotifierItem",
			0,
			name,
		)

		if call.Err == nil {
			return nil
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		if !isWatcherUnavailable(call.Err) {
			return fmt.Errorf("watcher registration failed: %w", call.Err)
		}

		timer := time.NewTimer(watcherRetryDelay)

		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
			// Retry registration if the watcher signal was missed.
		case signal, ok := <-signals:
			timer.Stop()
			if !ok {
				return fmt.Errorf("watcher signal channel closed")
			}

			if !isWatcherAcquired(signal) {
				continue
			}
		}
	}
}

func (t *Tray) watchWatcher(
	ctx context.Context,
	signals <-chan *dbus.Signal,
	name string,
) {
	for {
		select {
		case <-ctx.Done():
			return

		case signal, ok := <-signals:
			if !ok {
				return
			}

			if t.handleNotification(signal) || !isWatcherAcquired(signal) {
				continue
			}

			call := t.conn.Object(
				"org.kde.StatusNotifierWatcher",
				"/StatusNotifierWatcher",
			).CallWithContext(
				ctx,
				"org.kde.StatusNotifierWatcher.RegisterStatusNotifierItem",
				0,
				name,
			)

			if call.Err != nil && ctx.Err() == nil {
				log.Printf("re-register system tray indicator: %v", call.Err)
			}
		}
	}
}

func New(ctx context.Context) (*Tray, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, err
	}
	t := &Tray{conn: conn, ctx: ctx, stop: monitor.Stop, open: openURL, refresh: make(chan struct{}, 1)}
	t.notify = func(summary, body string, actions []string) uint32 { return notify(ctx, conn, summary, body, actions) }
	t.setServices(nil)
	themePath, err := writeIcons()
	if err != nil {
		log.Printf("write tray icons: %v", err)
	}
	fail := func(err error) (*Tray, error) { conn.Close(); return nil, err }
	name := fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid())
	reply, err := conn.RequestName(name, dbus.NameFlagDoNotQueue)
	if err != nil {
		return fail(err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		return fail(fmt.Errorf("indicator name already owned"))
	}
	if err = conn.Export(t, itemPath, "org.kde.StatusNotifierItem"); err != nil {
		return fail(err)
	}
	if err = conn.Export(t, menuPath, "com.canonical.dbusmenu"); err != nil {
		return fail(err)
	}
	t.props, err = prop.Export(conn, itemPath, map[string]map[string]*prop.Prop{"org.kde.StatusNotifierItem": {
		"Category": {Value: "ApplicationStatus", Emit: prop.EmitFalse}, "Id": {Value: "devlinger", Emit: prop.EmitFalse},
		"Title": {Value: "DevLinger", Emit: prop.EmitTrue}, "Status": {Value: "Active", Emit: prop.EmitFalse},
		"IconName": {Value: iconName(false), Emit: prop.EmitFalse}, "IconThemePath": {Value: themePath, Emit: prop.EmitFalse},
		"IconPixmap": {Value: trayIcon(false), Emit: prop.EmitFalse},
		"Menu":       {Value: menuPath, Emit: prop.EmitFalse}, "ItemIsMenu": {Value: true, Emit: prop.EmitFalse},
	}})
	if err != nil {
		return fail(err)
	}
	_, err = prop.Export(conn, menuPath, map[string]map[string]*prop.Prop{"com.canonical.dbusmenu": {
		"Version": {Value: uint32(3), Emit: prop.EmitFalse}, "TextDirection": {Value: "ltr", Emit: prop.EmitFalse},
		"Status": {Value: "normal", Emit: prop.EmitFalse}, "IconThemePath": {Value: []string{}, Emit: prop.EmitFalse},
	}})
	if err != nil {
		return fail(err)
	}
	signals := make(chan *dbus.Signal, 16)

	matchOptions := []dbus.MatchOption{
		dbus.WithMatchOption("sender", "org.freedesktop.DBus"),
		dbus.WithMatchOption("interface", "org.freedesktop.DBus"),
		dbus.WithMatchOption("member", "NameOwnerChanged"),
		dbus.WithMatchOption("arg0", "org.kde.StatusNotifierWatcher"),
	}

	notificationOptions := []dbus.MatchOption{
		dbus.WithMatchOption("interface", "org.freedesktop.Notifications"),
		dbus.WithMatchOption("path", "/org/freedesktop/Notifications"),
	}

	conn.Signal(signals)

	if err := conn.AddMatchSignal(matchOptions...); err != nil {
		conn.RemoveSignal(signals)
		return fail(fmt.Errorf("subscribe to watcher changes: %w", err))
	}
	if err := conn.AddMatchSignal(notificationOptions...); err != nil {
		log.Printf("subscribe to notification actions: %v", err)
	}

	cleanupSignals := func() {
		for _, options := range [][]dbus.MatchOption{matchOptions, notificationOptions} {
			if err := conn.RemoveMatchSignal(options...); err != nil {
				log.Printf("remove signal match: %v", err)
			}
		}
		conn.RemoveSignal(signals)
	}

	if err := waitForWatcher(ctx, conn, signals, name); err != nil {
		cleanupSignals()
		return fail(fmt.Errorf("register system tray indicator: %w", err))
	}

	watchCtx, cancel := context.WithCancel(ctx)
	t.cancel = cancel
	t.done = make(chan struct{})

	go func() {
		defer close(t.done)
		defer cleanupSignals()

		t.watchWatcher(watchCtx, signals, name)
	}()

	return t, nil
}

func (t *Tray) Update(services []monitor.Service, scanErr error) {
	t.mu.Lock()
	changed := t.applyUpdate(services, scanErr)
	var closed []group
	if scanErr == nil {
		closed = t.editorsClosed()
	}
	projects := t.projects
	title := projectsTitle(projects)
	if t.notice != "" {
		title = t.notice
	}
	rev := t.revision
	t.mu.Unlock()
	for _, g := range closed {
		go t.notifyClosed(g)
	}
	if !changed {
		return
	}
	t.props.SetMust("org.kde.StatusNotifierItem", "Title", "DevLinger — "+title)
	active := scanErr != nil || projects > 0
	t.props.SetMust("org.kde.StatusNotifierItem", "IconName", iconName(active))
	t.props.SetMust("org.kde.StatusNotifierItem", "IconPixmap", trayIcon(active))
	t.conn.Emit(itemPath, "org.kde.StatusNotifierItem.NewIcon")
	t.conn.Emit(itemPath, "org.kde.StatusNotifierItem.NewTitle")
	t.conn.Emit(menuPath, "com.canonical.dbusmenu.LayoutUpdated", rev, int32(0))
}

func (t *Tray) Refresh() <-chan struct{} { return t.refresh }

func (t *Tray) requestRefresh() {
	select {
	case t.refresh <- struct{}{}:
	default:
	}
}

// Some trays close an open menu on every LayoutUpdated, so an unchanged menu is not announced.
func (t *Tray) applyUpdate(services []monitor.Service, scanErr error) bool {
	previous, notice := t.menu, t.notice
	t.notice = ""
	if scanErr != nil {
		t.notice = "Unable to read listeners"
		services = nil
	}
	t.setServices(services)
	if t.revision > 0 && t.notice == notice && reflect.DeepEqual(previous, t.menu) {
		return false
	}
	t.revision++
	return true
}

func (t *Tray) Close() {
	t.closeOnce.Do(func() {
		if t.cancel != nil {
			t.cancel()
		}
		if t.done != nil {
			<-t.done
		}
		t.conn.Close()
	})
}

func (t *Tray) Activate(int32, int32) *dbus.Error { return nil }

func (t *Tray) SecondaryActivate(int32, int32) *dbus.Error { return nil }

func (t *Tray) ContextMenu(int32, int32) *dbus.Error { return nil }

func (t *Tray) Scroll(int32, string) *dbus.Error { return nil }

func (t *Tray) stopServices(ctx context.Context, services []monitor.Service) {
	var wg sync.WaitGroup
	for _, service := range services {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := t.stop(ctx, service); err != nil {
				t.report("Couldn't stop "+service.Name, err)
			}
		}()
	}
	wg.Wait()
	select {
	case <-ctx.Done():
	case <-time.After(stopSettleDelay):
		t.requestRefresh()
	}
}

func openURL(url string) error {
	// Event runs this in its own goroutine; waiting lets a failure reach the notification.
	return exec.Command("xdg-open", url).Run()
}
