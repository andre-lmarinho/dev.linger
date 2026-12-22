package tray

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/devlinger/devlinger/internal/monitor"
	"github.com/godbus/dbus/v5"
)

func sessionBus(t *testing.T) *dbus.Conn {
	t.Helper()
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		t.Skip("no session bus; run under dbus-run-session")
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

// serve owns name on a new connection, or skips the test when the desktop
// already provides it: the results would depend on the host.
func serve(t *testing.T, name string, path dbus.ObjectPath, object any) *dbus.Conn {
	t.Helper()
	conn := sessionBus(t)
	if err := conn.Export(object, path, name); err != nil {
		t.Fatal(err)
	}
	reply, err := conn.RequestName(name, dbus.NameFlagDoNotQueue)
	if err != nil {
		t.Fatal(err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		t.Skipf("the desktop already provides %s; run under dbus-run-session", name)
	}
	return conn
}

type watcher struct {
	registered chan string
	err        *dbus.Error
}

func (w watcher) RegisterStatusNotifierItem(name string) *dbus.Error {
	w.registered <- name
	return w.err
}

func serveWatcher(t *testing.T, err *dbus.Error) (*dbus.Conn, chan string) {
	t.Helper()
	registered := make(chan string, 8)
	return serve(t, watcherInterface, watcherPath, watcher{registered, err}), registered
}

// requireNoWatcher skips the test on a desktop bus, where a watcher runs.
func requireNoWatcher(t *testing.T) {
	t.Helper()
	conn, _ := serveWatcher(t, nil)
	if _, err := conn.ReleaseName(watcherInterface); err != nil {
		t.Fatal(err)
	}
}

func receive[T any](t *testing.T, from <-chan T, what string) T {
	t.Helper()
	select {
	case value := <-from:
		return value
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

func newTray(t *testing.T) *Tray {
	t.Helper()
	tray, err := New(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tray.Close)
	return tray
}

func startTray(ctx context.Context) <-chan error {
	done := make(chan error, 1)
	go func() {
		tray, err := New(ctx)
		if err == nil {
			tray.Close()
		}
		done <- err
	}()
	return done
}

func TestNewWaitsForWatcher(t *testing.T) {
	requireNoWatcher(t)
	done := startTray(t.Context())
	select {
	case err := <-done:
		t.Fatalf("New returned before a watcher became available: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	serveWatcher(t, nil)
	if err := receive(t, done, "New"); err != nil {
		t.Fatal(err)
	}
}

func TestNewStopsWaitingWhenContextCanceled(t *testing.T) {
	requireNoWatcher(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := startTray(ctx)
	time.Sleep(100 * time.Millisecond)
	cancel()
	if err := receive(t, done, "New"); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
}

func TestNewFailsWhenWatcherRejectsTheItem(t *testing.T) {
	rejection := dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{"invalid indicator"})
	serveWatcher(t, rejection)
	err := receive(t, startTray(t.Context()), "New")
	var busErr dbus.Error
	if !errors.As(err, &busErr) || busErr.Name != rejection.Name {
		t.Fatalf("got %v, want %v", err, rejection)
	}
}

func TestTrayRegistersAfterWatcherRestart(t *testing.T) {
	first, registered := serveWatcher(t, nil)
	newTray(t)
	receive(t, registered, "the first registration")
	if _, err := first.ReleaseName(watcherInterface); err != nil {
		t.Fatal(err)
	}
	_, registered = serveWatcher(t, nil)
	receive(t, registered, "registration with the second watcher")
}

func TestTrayOverDBus(t *testing.T) {
	conn, _ := serveWatcher(t, nil)
	tray := newTray(t)
	property := func(name string) any {
		t.Helper()
		value, err := conn.Object(tray.name, itemPath).GetProperty(itemInterface + "." + name)
		if err != nil {
			t.Fatal(err)
		}
		return value.Value()
	}
	shows := func(title, icon string) {
		t.Helper()
		if got := property("Title"); got != "DevLinger — "+title {
			t.Errorf("title %q, want %q", got, title)
		}
		if got := property("IconName"); got != icon {
			t.Errorf("icon %q, want %q", got, icon)
		}
	}
	getLayout := func(parent int32) []layout {
		t.Helper()
		var revision uint32
		var root layout
		if err := conn.Object(tray.name, menuPath).Call(menuInterface+".GetLayout", 0, parent, int32(1), []string{}).Store(&revision, &root); err != nil {
			t.Fatal(err)
		}
		return children(root)
	}

	shows("Nothing left running", "devlinger-idle-symbolic")
	idle := property("IconPixmap")
	tray.Update(workload(), nil)
	shows("2 projects running", "devlinger-active-symbolic")
	if pixels(t, idle) == pixels(t, property("IconPixmap")) {
		t.Error("the idle and active pixmaps look the same")
	}

	rows := getLayout(0)
	if got := labels(rows); !slices.Equal(got, []string{"api :8000", "shop :5173, :5432", "-", "Other listeners (1)", "-", "Stop everything"}) {
		t.Fatalf("menu: %q", got)
	}
	if len(rows[0].Children) != 0 {
		t.Error("GetLayout ignored the requested depth")
	}
	if got := labels(getLayout(rows[0].ID)); !slices.Equal(got, []string{"Stop Django :8000", "-", "Open localhost:8000"}) {
		t.Fatalf("submenu: %q", got)
	}
	tray.Update(nil, nil)
	shows("Nothing left running", "devlinger-idle-symbolic")
}

func pixels(t *testing.T, value any) string {
	t.Helper()
	var images []pixmap
	if err := dbus.Store([]any{value}, &images); err != nil {
		t.Fatal(err)
	}
	if len(images) != 1 || len(images[0].Data) != int(images[0].Width*images[0].Height*4) {
		t.Fatalf("invalid pixmap %+v", images)
	}
	return string(images[0].Data)
}

type notificationDaemon struct{ shown chan notification }

func (d notificationDaemon) Notify(_ string, _ uint32, _, summary, body string, actions []string, _ map[string]dbus.Variant, _ int32) (uint32, *dbus.Error) {
	d.shown <- notification{summary, body, actions}
	return 7, nil
}

func TestNotificationButtonOverDBus(t *testing.T) {
	serveWatcher(t, nil)
	daemon := notificationDaemon{make(chan notification, 8)}
	conn := serve(t, notificationsInterface, notificationsPath, daemon)
	t.Setenv("DOCKER_HOST", "tcp://unsupported")
	tray := newTray(t)

	redis := monitor.Service{Name: "redis", Kind: monitor.Container, Project: "/w/shop", ContainerIDs: []string{"a"}, EditorOpen: true}
	tray.Update([]monitor.Service{redis}, nil)
	redis.EditorOpen = false
	tray.Update([]monitor.Service{redis}, nil)
	offer := receive(t, daemon.shown, "the editor notification")
	if err := conn.Emit(notificationsPath, notificationsInterface+".ActionInvoked", uint32(7), offer.actions[0]); err != nil {
		t.Fatal(err)
	}
	// Docker is unreachable here, so the attempt to stop shows up as a failure.
	if got := receive(t, daemon.shown, "the stop attempt"); !strings.HasPrefix(got.summary, "Couldn't stop redis") {
		t.Fatalf("got %+v", got)
	}
}

// D-Bus rejects messages with invalid UTF-8, while Linux file and process names
// may hold any bytes.
func TestNamesThatAreNotUTF8OverDBus(t *testing.T) {
	conn, _ := serveWatcher(t, nil)
	daemon := notificationDaemon{make(chan notification, 8)}
	serve(t, notificationsInterface, notificationsPath, daemon)
	tray := newTray(t)

	service := monitor.Service{Name: "caf\xe9", Kind: monitor.Server, PID: 1, Project: "/w/loj\xe3", EditorOpen: true}
	tray.Update([]monitor.Service{service}, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var revision uint32
	var root layout
	if err := conn.Object(tray.name, menuPath).CallWithContext(ctx, menuInterface+".GetLayout", 0, int32(0), int32(-1), []string{}).Store(&revision, &root); err != nil {
		t.Fatalf("GetLayout: %v", err)
	}
	if _, ok := findLabel(children(root), "Stop caf\uFFFD"); !ok {
		t.Errorf("menu: %q", labels(children(root)))
	}
	service.EditorOpen = false
	tray.Update([]monitor.Service{service}, nil)
	if got := receive(t, daemon.shown, "the editor notification"); got.body != "caf\uFFFD" {
		t.Errorf("notification: %+v", got)
	}
}

func TestWriteIcons(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	for range 2 { // a restart writes over the previous files
		root, err := writeIcons()
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range []string{"index.theme", "scalable/status/" + iconName(false) + ".svg", "scalable/status/" + iconName(true) + ".svg"} {
			if _, err := os.Stat(filepath.Join(root, "hicolor", file)); err != nil {
				t.Error(err)
			}
		}
	}
}
