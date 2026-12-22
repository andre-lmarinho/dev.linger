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

type watcher struct {
	registered chan string
}

func (w watcher) RegisterStatusNotifierItem(name string) *dbus.Error {
	if w.registered != nil {
		select {
		case w.registered <- name:
		default:
		}
	}
	return nil
}

// probeWatcher skips the test unless this process runs under an isolated
// session bus without a StatusNotifierWatcher. On a desktop bus the real
// watcher owns the name, and test results would depend on the host.
func probeWatcher(t *testing.T) {
	t.Helper()
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		t.Skip("no session bus; run under dbus-run-session")
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Skipf("no session bus: %v", err)
	}
	defer conn.Close()
	reply, err := conn.RequestName("org.kde.StatusNotifierWatcher", dbus.NameFlagDoNotQueue)
	if err != nil {
		t.Skipf("session bus refused watcher probe: %v", err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		t.Skip("session bus already has a StatusNotifierWatcher; run under dbus-run-session")
	}
	if _, err := conn.ReleaseName("org.kde.StatusNotifierWatcher"); err != nil {
		t.Skipf("session bus refused watcher release: %v", err)
	}
}

func labels(items []layout) []string {
	var result []string
	for _, item := range items {
		if item.Properties["type"].Value() == "separator" {
			result = append(result, "-")
			continue
		}
		label, _ := item.Properties["label"].Value().(string)
		result = append(result, label)
	}
	return result
}

func children(item layout) []layout {
	var result []layout
	for _, child := range item.Children {
		if row, ok := child.Value().(layout); ok {
			result = append(result, row)
			continue
		}
		var row layout
		if err := dbus.Store(child.Value().([]interface{}), &row.ID, &row.Properties, &row.Children); err != nil {
			panic(err)
		}
		result = append(result, row)
	}
	return result
}

func find(t *testing.T, tray *Tray, label string) layout {
	t.Helper()
	var walk func(items []layout) (layout, bool)
	walk = func(items []layout) (layout, bool) {
		for _, item := range items {
			if item.Properties["label"].Value() == label {
				return item, true
			}
			if found, ok := walk(children(item)); ok {
				return found, true
			}
		}
		return layout{}, false
	}
	item, ok := walk(tray.menu)
	if !ok {
		t.Fatalf("no row %q in %v", label, labels(tray.menu))
	}
	return item
}

func workload() []monitor.Service {
	return []monitor.Service{
		{Name: "Vite", Known: true, PID: 42, Project: "/w/shop", Endpoints: []monitor.Endpoint{{Address: "127.0.0.1", Port: 5173}, {Address: "::1", Port: 5173}}},
		{Name: "shop", Docker: true, Project: "/w/shop", Members: []monitor.Service{{Name: "db", Endpoints: []monitor.Endpoint{{Address: "0.0.0.0", Port: 5432}}}}},
		{Name: "Django", Known: true, PID: 43, Project: "/w/api", Endpoints: []monitor.Endpoint{{Address: "127.0.0.1", Port: 8000}}},
		{Name: "spotify", PID: 44, Project: "/home/u", Endpoints: []monitor.Endpoint{{Address: "0.0.0.0", Port: 57621}}},
	}
}

func TestMenuGroupsByProject(t *testing.T) {
	tray := &Tray{}
	tray.setServices(workload())
	want := []string{"api :8000", "shop :5173, :5432", "-", "Other listeners (1)", "-", "Stop everything"}
	if got := labels(tray.menu); !slices.Equal(got, want) {
		t.Fatalf("top level:\n got %q\nwant %q", got, want)
	}
	shop := children(find(t, tray, "shop :5173, :5432"))
	want = []string{"Stop all (2)", "-", "Stop Vite :5173", "Stop Docker Compose (1) :5432", "-", "Open localhost:5173"}
	if got := labels(shop); !slices.Equal(got, want) {
		t.Fatalf("project:\n got %q\nwant %q", got, want)
	}
	other := children(find(t, tray, "Other listeners (1)"))
	if got := labels(other); !slices.Equal(got, []string{"Stop spotify :57621"}) {
		t.Fatalf("other listeners: %q", got)
	}
	if tray.projects != 2 {
		t.Fatalf("projects = %d", tray.projects)
	}
}

func TestSmallMenusDropGroupActions(t *testing.T) {
	tray := &Tray{}
	tray.setServices([]monitor.Service{{Name: "Vite", Known: true, Project: "/w/shop"}})
	if got := labels(tray.menu); !slices.Equal(got, []string{"shop"}) {
		t.Fatalf("one project: %q", got)
	}
	if got := labels(children(tray.menu[0])); !slices.Equal(got, []string{"Stop Vite"}) {
		t.Fatalf("one service: %q", got)
	}
	tray.setServices(nil)
	if got := labels(tray.menu); !slices.Equal(got, []string{"Nothing left running"}) {
		t.Fatalf("empty: %q", got)
	}
}

func TestLongNamesAreCutBetweenCharacters(t *testing.T) {
	want := "Stop " + strings.Repeat("é", maxNameLen) + "…"
	if got := stopLabel(monitor.Service{Name: strings.Repeat("é", 60)}); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestLongNamesAreCut(t *testing.T) {
	long := strings.Repeat("x", 60)
	for _, s := range []monitor.Service{{Name: long, PID: 1}, {Name: long, Docker: true, ContainerID: "c"}} {
		if got := stopLabel(s); len(got) > len("Stop container ")+maxNameLen+len("…") {
			t.Errorf("label not cut: %q", got)
		}
	}
}

func TestOnlyOtherListenersShowNoEmptyRow(t *testing.T) {
	tray := &Tray{}
	tray.setServices([]monitor.Service{{Name: "spotify", PID: 1}})
	if got := labels(tray.menu); !slices.Equal(got, []string{"Other listeners (1)"}) {
		t.Fatalf("got %q", got)
	}
}

func TestWriteIcons(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	root, err := writeIcons()
	if err != nil {
		t.Fatal(err)
	}
	for _, active := range []bool{false, true} {
		if _, err := os.Stat(filepath.Join(root, "hicolor", "scalable", "status", iconName(active)+".svg")); err != nil {
			t.Error(err)
		}
	}
	// GNOME's AppIndicator extension needs it to find the SVGs by name.
	if _, err := os.Stat(filepath.Join(root, "hicolor", "index.theme")); err != nil {
		t.Error(err)
	}
}

func TestStandaloneContainersShareAGroup(t *testing.T) {
	tray := &Tray{}
	tray.setServices([]monitor.Service{{Name: "redis", Docker: true, ContainerID: "a"}, {Name: "mongo", Docker: true, ContainerID: "b"}})
	containers := children(find(t, tray, "Containers"))
	if got := labels(containers); !slices.Equal(got, []string{"Stop all (2)", "-", "Stop container redis", "Stop container mongo"}) {
		t.Fatalf("containers: %q", got)
	}
}

func TestScanErrorShowsNotice(t *testing.T) {
	tray := &Tray{}
	tray.applyUpdate(workload(), errors.New("boom"))
	if got := labels(tray.menu); !slices.Equal(got, []string{"Unable to read listeners"}) || tray.menu[0].ID != noticeID {
		t.Fatalf("scan error must show only a notice row: %q", got)
	}
	if tray.Event(noticeID, "clicked", dbus.Variant{}, 0) != nil || len(tray.actions) != 0 {
		t.Fatal("notice row must not be clickable")
	}
	tray.applyUpdate(workload(), nil)
	if tray.projects != 2 {
		t.Fatalf("recovered menu lost the projects: %q", labels(tray.menu))
	}
}

func TestMenuOverDBus(t *testing.T) {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		t.Skip("no session bus")
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	reply, err := conn.RequestName("org.kde.StatusNotifierWatcher", dbus.NameFlagDoNotQueue)
	if err != nil {
		t.Fatal(err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		t.Skip("a watcher is already running")
	}
	if err := conn.Export(watcher{}, "/StatusNotifierWatcher", "org.kde.StatusNotifierWatcher"); err != nil {
		t.Fatal(err)
	}
	tray, err := New(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer tray.Close()
	icon := func() []pixmap {
		t.Helper()
		var value dbus.Variant
		if err := conn.Object(tray.conn.Names()[0], itemPath).Call("org.freedesktop.DBus.Properties.Get", 0, "org.kde.StatusNotifierItem", "IconPixmap").Store(&value); err != nil {
			t.Fatal(err)
		}
		var images []pixmap
		if err := dbus.Store([]interface{}{value.Value()}, &images); err != nil {
			t.Fatal(err)
		}
		return images
	}
	if got := icon()[0].Data; got[(7*16+7)*4] != 160 {
		t.Fatal("initial icon is not dimmed")
	}
	tray.Update([]monitor.Service{{Name: "node", Known: true, Project: "/w/a", Endpoints: []monitor.Endpoint{{Address: "127.0.0.1", Port: 3000}}}, {Name: "demo", Docker: true, Members: []monitor.Service{{Name: "web"}}}}, nil)
	if got := icon()[0].Data; got[(7*16+7)*4] != 255 {
		t.Fatal("active icon is not bright")
	}
	var revision uint32
	var menu layout
	err = conn.Object(tray.conn.Names()[0], menuPath).Call("com.canonical.dbusmenu.GetLayout", 0, int32(0), int32(-1), []string{}).Store(&revision, &menu)
	if err != nil {
		t.Fatal(err)
	}
	if got := labels(children(menu)); !slices.Equal(got, []string{"a :3000", "demo", "-", "Stop everything"}) {
		t.Fatalf("unexpected menu: %q revision %d", got, revision)
	}
	project := find(t, tray, "a :3000")
	err = conn.Object(tray.conn.Names()[0], menuPath).Call("com.canonical.dbusmenu.GetLayout", 0, project.ID, int32(1), []string{}).Store(&revision, &menu)
	if err != nil || !slices.Equal(labels(children(menu)), []string{"Stop node :3000", "-", "Open localhost:3000"}) {
		t.Fatalf("project submenu: %#v %v", menu, err)
	}
	if len(find(t, tray, "a :3000").Children) != 3 {
		t.Fatal("GetLayout changed the stored menu")
	}
	tray.Update(nil, errors.New("boom"))
	if got := tray.props.GetMust("org.kde.StatusNotifierItem", "Title"); got != "DevLinger — Unable to read listeners" {
		t.Fatalf("title after a failed scan: %q", got)
	}
	tray.Update(nil, nil)
	if got := icon()[0].Data; got[(7*16+7)*4] != 160 {
		t.Fatal("empty icon is not dimmed")
	}
	if got := tray.props.GetMust("org.kde.StatusNotifierItem", "Title"); got != "DevLinger — Nothing left running" {
		t.Fatalf("title with nothing running: %q", got)
	}
}

type notificationDaemon struct{ bodies chan string }

func (d notificationDaemon) Notify(_ string, _ uint32, _, _, body string, _ []string, _ map[string]dbus.Variant, _ int32) (uint32, *dbus.Error) {
	d.bodies <- body
	return 1, nil
}

// D-Bus drops messages with invalid UTF-8, while Linux file and process names
// may hold any bytes.
func TestNamesThatAreNotUTF8OverDBus(t *testing.T) {
	probeWatcher(t)
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	daemon := notificationDaemon{make(chan string, 1)}
	for name, export := range map[string]struct {
		path   dbus.ObjectPath
		object any
	}{
		"org.kde.StatusNotifierWatcher": {"/StatusNotifierWatcher", watcher{}},
		"org.freedesktop.Notifications": {"/org/freedesktop/Notifications", daemon},
	} {
		if err := conn.Export(export.object, export.path, name); err != nil {
			t.Fatal(err)
		}
		if reply, err := conn.RequestName(name, dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
			t.Skipf("cannot own %s; run under dbus-run-session", name)
		}
	}
	tray, err := New(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tray.Close()

	service := monitor.Service{Name: "caf\xe9", Known: true, PID: 1, Project: "/w/loj\xe3", EditorOpen: true}
	tray.Update([]monitor.Service{service}, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var revision uint32
	var menu layout
	if err := conn.Object(tray.conn.Names()[0], menuPath).CallWithContext(ctx, "com.canonical.dbusmenu.GetLayout", 0, int32(0), int32(-1), []string{}).Store(&revision, &menu); err != nil {
		t.Fatalf("GetLayout: %v", err)
	}
	if got := labels(children(menu)); !slices.Equal(got, []string{"loj\uFFFD"}) {
		t.Errorf("menu: %q", got)
	}
	service.EditorOpen = false
	tray.Update([]monitor.Service{service}, nil)
	select {
	case got := <-daemon.bodies:
		if got != "caf\uFFFD" {
			t.Errorf("notification: %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Error("the notification was lost")
	}
}

// TestMenuHasNoQuitNoAutostart locks in the requirement: the menu must never
// contain a Quit item or an autostart toggle, in any state.
func TestMenuHasNoQuitNoAutostart(t *testing.T) {
	cases := map[string][]monitor.Service{
		"empty": nil,
		"services": {
			{Name: "Vite"},
			{Name: "demo", Docker: true, Members: []monitor.Service{{Name: "web"}}},
		},
	}
	for name, services := range cases {
		tray := &Tray{}
		tray.setServices(services)
		var walk func(children []dbus.Variant)
		walk = func(children []dbus.Variant) {
			for _, v := range children {
				item := v.Value().(layout)
				label, _ := item.Properties["label"].Value().(string)
				if label == "Quit" || label == "Start at login" {
					t.Fatalf("%s: forbidden item %q in menu", name, label)
				}
				walk(item.Children)
			}
		}
		walk(tray.root().Children)
	}
}

func stopRecorder() (*Tray, chan monitor.Service) {
	called := make(chan monitor.Service, 8)
	return &Tray{
		ctx: context.Background(),
		stop: func(_ context.Context, service monitor.Service) error {
			called <- service
			return nil
		},
		refresh: make(chan struct{}, 1),
	}, called
}

func received(t *testing.T, called chan monitor.Service, n int) []monitor.Service {
	t.Helper()
	var got []monitor.Service
	for range n {
		select {
		case service := <-called:
			got = append(got, service)
		case <-time.After(time.Second):
			t.Fatalf("got %d stops, want %d", len(got), n)
		}
	}
	select {
	case service := <-called:
		t.Fatalf("unexpected extra stop %#v", service)
	case <-time.After(50 * time.Millisecond):
	}
	return got
}

func TestClickStopsMappedService(t *testing.T) {
	tray, called := stopRecorder()
	tray.setServices(workload())
	if err := tray.Event(find(t, tray, "Stop Django :8000").ID, "clicked", dbus.Variant{}, 0); err != nil {
		t.Fatal(err)
	}
	if got := received(t, called, 1); got[0].PID != 43 {
		t.Fatalf("stopped wrong service: %#v", got)
	}
	select {
	case <-tray.Refresh():
	case <-time.After(2 * stopSettleDelay):
		t.Fatal("stop did not request a rescan")
	}
}

func TestStopAllInProjectStopsOnlyThatProject(t *testing.T) {
	tray, called := stopRecorder()
	tray.setServices(workload())
	tray.Event(find(t, tray, "Stop all (2)").ID, "clicked", dbus.Variant{}, 0)
	for _, s := range received(t, called, 2) {
		if s.Project != "/w/shop" {
			t.Fatalf("stopped a service outside shop: %#v", s)
		}
	}
}

func TestStopEverythingSkipsOtherListeners(t *testing.T) {
	tray, called := stopRecorder()
	tray.setServices(workload())
	confirm := children(find(t, tray, "Stop everything"))
	if got := labels(confirm); !slices.Equal(got, []string{"Stop 3 services in 2 projects"}) {
		t.Fatalf("confirmation: %q", got)
	}
	tray.Event(confirm[0].ID, "clicked", dbus.Variant{}, 0)
	for _, s := range received(t, called, 3) {
		if s.Name == "spotify" {
			t.Fatal("stop everything stopped an unrecognized listener")
		}
	}
}

func TestStopFailureNotifies(t *testing.T) {
	notified := make(chan string, 1)
	tray := &Tray{
		stop:   func(context.Context, monitor.Service) error { return errors.New("permission denied") },
		notify: func(summary, body string, _ []string) uint32 { notified <- summary + ": " + body; return 0 },
	}
	tray.setServices(workload())
	tray.Event(find(t, tray, "Stop Django :8000").ID, "clicked", dbus.Variant{}, 0)
	select {
	case got := <-notified:
		if got != "Couldn't stop Django: permission denied" {
			t.Fatal(got)
		}
	case <-time.After(time.Second):
		t.Fatal("stop failure was not reported")
	}
}

func TestOpenRowOpensURL(t *testing.T) {
	opened := make(chan string, 1)
	tray := &Tray{open: func(url string) error { opened <- url; return nil }}
	tray.setServices(workload())
	tray.Event(find(t, tray, "Open localhost:5173").ID, "clicked", dbus.Variant{}, 0)
	select {
	case url := <-opened:
		if url != "http://localhost:5173" {
			t.Fatal(url)
		}
	case <-time.After(time.Second):
		t.Fatal("open action was not called")
	}
}

func TestOpeningMenuRequestsScan(t *testing.T) {
	tray := &Tray{refresh: make(chan struct{}, 1)}
	tray.AboutToShow(5)
	select {
	case <-tray.Refresh():
		t.Fatal("submenu opening requested a scan")
	default:
	}
	tray.AboutToShow(0)
	tray.AboutToShow(0)
	select {
	case <-tray.Refresh():
	default:
		t.Fatal("menu opening did not request a scan")
	}
}

// Trays that rebuild on every update close an open menu.
func TestRescanKeepsOpenMenu(t *testing.T) {
	tray := &Tray{}
	tray.applyUpdate(workload(), nil)
	revision, django := tray.revision, find(t, tray, "Stop Django :8000").ID
	if tray.applyUpdate(workload(), nil) || tray.revision != revision {
		t.Fatal("an unchanged rescan was announced")
	}
	services := workload()[:3]
	if !tray.applyUpdate(services, nil) {
		t.Fatal("a changed rescan was not announced")
	}
	if got := find(t, tray, "Stop Django :8000").ID; got != django {
		t.Fatalf("row that stayed changed ID: %d → %d", django, got)
	}
}

func TestEditorClosedNotifies(t *testing.T) {
	tray, called := stopRecorder()
	type shown struct {
		summary, body string
		actions       []string
	}
	notes := make(chan shown, 4)
	tray.notify = func(summary, body string, actions []string) uint32 {
		notes <- shown{summary, body, actions}
		return 7
	}
	open := workload()
	open[0].EditorOpen, open[1].EditorOpen = true, false // Vite has it open, Compose does not
	scan := func(services []monitor.Service) {
		tray.applyUpdate(services, nil)
		for _, g := range tray.editorsClosed() {
			tray.notifyClosed(g)
		}
	}
	scan(open)
	scan(open)
	select {
	case n := <-notes:
		t.Fatalf("notified while the editor is open: %+v", n)
	default:
	}
	scan(workload())
	select {
	case n := <-notes:
		if n.summary != "Editor closed: shop is still running" || n.body != "Vite :5173\nDocker Compose (1) :5432" || !slices.Equal(n.actions, []string{"stop", "Stop all (2)"}) {
			t.Fatalf("notification: %+v", n)
		}
	default:
		t.Fatal("editor closing was not notified")
	}
	later := append(workload(), monitor.Service{Name: "Astro", Known: true, PID: 99, Project: "/w/shop"})
	scan(later)
	select {
	case n := <-notes:
		t.Fatalf("notified twice: %+v", n)
	default:
	}

	if tray.handleNotification(&dbus.Signal{Name: "org.freedesktop.Notifications.ActionInvoked", Body: []interface{}{uint32(7), "stop"}}) != true {
		t.Fatal("action signal not handled")
	}
	for _, s := range received(t, called, 2) {
		if s.Project != "/w/shop" || s.Name == "Astro" {
			t.Fatalf("stopped a service the notification did not list: %#v", s)
		}
	}
	tray.handleNotification(&dbus.Signal{Name: "org.freedesktop.Notifications.ActionInvoked", Body: []interface{}{uint32(7), "stop"}})
	received(t, called, 0)
}

// Supabase containers carry no directory label: once the server that tied them
// to the project directory exits with the editor, they form a group of their own.
func TestEditorClosedNotifiesForContainersLeftAlone(t *testing.T) {
	tray := &Tray{}
	notes := make(chan string, 2)
	tray.notify = func(summary, body string, _ []string) uint32 { notes <- summary + " | " + body; return 1 }
	db := []monitor.Service{{Name: "db", Endpoints: []monitor.Endpoint{{Address: "0.0.0.0", Port: 54322}}}}
	scan := func(services []monitor.Service) {
		tray.applyUpdate(services, nil)
		for _, g := range tray.editorsClosed() {
			tray.notifyClosed(g)
		}
	}
	scan([]monitor.Service{
		{Name: "Next.js", Known: true, PID: 1, Project: "/w/trip", EditorOpen: true},
		{Name: "trip", Docker: true, Project: "/w/trip", EditorOpen: true, Members: db},
	})
	scan([]monitor.Service{{Name: "trip", Docker: true, Members: db}})
	select {
	case got := <-notes:
		if got != "Editor closed: trip is still running | Docker Compose (1) :54322" {
			t.Fatal(got)
		}
	default:
		t.Fatal("containers left by a closed editor were not notified")
	}
}

func TestSameNamedProjectsDoNotRepeatNotifications(t *testing.T) {
	tray := &Tray{}
	notes := 0
	tray.notify = func(string, string, []string) uint32 { notes++; return 0 }
	services := []monitor.Service{
		{Name: "Vite", Known: true, PID: 1, Project: "/a/app", EditorOpen: true},
		{Name: "Vite", Known: true, PID: 2, Project: "/b/app"},
	}
	for range 3 {
		tray.applyUpdate(services, nil)
		for _, g := range tray.editorsClosed() {
			tray.notifyClosed(g)
		}
	}
	if notes != 0 {
		t.Fatalf("got %d notifications while an editor has app open", notes)
	}
}

func TestEditorClosedNotifiesOnlyItsOwnProject(t *testing.T) {
	tray := &Tray{}
	var notified []string
	tray.notify = func(summary, _ string, _ []string) uint32 { notified = append(notified, summary); return 0 }
	scan := func(aOpen bool) {
		tray.applyUpdate([]monitor.Service{
			{Name: "Vite", Known: true, PID: 1, Project: "/a/app", EditorOpen: aOpen},
			{Name: "Vite", Known: true, PID: 2, Project: "/b/app"},
		}, nil)
		for _, g := range tray.editorsClosed() {
			tray.notifyClosed(g)
		}
	}
	scan(true)
	scan(false)
	if len(notified) != 1 {
		t.Fatalf("want one notification for /a/app, got %q", notified)
	}
}

func TestClosedNotificationForgetsItsProject(t *testing.T) {
	tray, called := stopRecorder()
	tray.setServices(workload())
	tray.pending = map[uint32][]monitor.Service{3: workload()[:1]}
	tray.handleNotification(&dbus.Signal{Name: "org.freedesktop.Notifications.NotificationClosed", Body: []interface{}{uint32(3), uint32(2)}})
	tray.handleNotification(&dbus.Signal{Name: "org.freedesktop.Notifications.ActionInvoked", Body: []interface{}{uint32(3), "stop"}})
	received(t, called, 0)
	if len(tray.pending) != 0 {
		t.Fatalf("pending not cleared: %v", tray.pending)
	}
}

func TestStaleActionDoesNotStopAnotherService(t *testing.T) {
	tray, called := stopRecorder()
	tray.setServices([]monitor.Service{{Name: "old", Known: true, PID: 1}})
	staleID := find(t, tray, "Stop old").ID
	tray.setServices([]monitor.Service{{Name: "new", Known: true, PID: 2}})

	tray.Event(staleID, "clicked", dbus.Variant{}, 0)
	received(t, called, 0)
}

func TestNewWaitsForWatcher(t *testing.T) {
	probeWatcher(t)

	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	type result struct {
		tray *Tray
		err  error
	}

	done := make(chan result, 1)

	go func() {
		tray, err := New(ctx)
		done <- result{tray, err}
	}()

	select {
	case r := <-done:
		if r.tray != nil {
			r.tray.Close()
		}
		t.Fatalf("New returned before watcher became available: %v", r.err)
	case <-time.After(100 * time.Millisecond):
		// Expected: New is still waiting.
	}

	if err := conn.Export(
		watcher{},
		"/StatusNotifierWatcher",
		"org.kde.StatusNotifierWatcher",
	); err != nil {
		t.Fatal(err)
	}

	reply, err := conn.RequestName(
		"org.kde.StatusNotifierWatcher",
		dbus.NameFlagDoNotQueue,
	)
	if err != nil {
		t.Fatal(err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		t.Skip("watcher already running; use isolated D-Bus session")
	}

	select {
	case r := <-done:
		if r.err != nil {
			t.Fatal(r.err)
		}
		defer r.tray.Close()
	case <-ctx.Done():
		t.Fatal("New did not register after watcher became available")
	}
}

func TestNewStopsWaitingWhenContextCanceled(t *testing.T) {
	probeWatcher(t)

	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)

	go func() {
		tray, err := New(ctx)
		if tray != nil {
			tray.Close()
		}
		done <- err
	}()

	time.Sleep(100 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("New did not stop after context cancellation")
	}
}

func TestTrayRegistersAfterWatcherRestart(t *testing.T) {
	probeWatcher(t)

	const watcherName = "org.kde.StatusNotifierWatcher"
	const watcherPath = "/StatusNotifierWatcher"

	first, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()

	second, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	registeredFirst := make(chan string, 1)
	registeredSecond := make(chan string, 1)

	startWatcher := func(conn *dbus.Conn, registered chan string) {
		t.Helper()

		if err := conn.Export(
			watcher{registered: registered},
			watcherPath,
			watcherName,
		); err != nil {
			t.Fatal(err)
		}

		reply, err := conn.RequestName(
			watcherName,
			dbus.NameFlagDoNotQueue,
		)
		if err != nil {
			t.Fatal(err)
		}
		if reply != dbus.RequestNameReplyPrimaryOwner {
			t.Skip("watcher name already owned; run under dbus-run-session")
		}
	}

	startWatcher(first, registeredFirst)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tray, err := New(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tray.Close()

	select {
	case <-registeredFirst:
	case <-time.After(time.Second):
		t.Fatal("initial watcher did not receive registration")
	}

	if _, err := first.ReleaseName(watcherName); err != nil {
		t.Fatal(err)
	}

	startWatcher(second, registeredSecond)

	select {
	case <-registeredSecond:
		// Expected: DevLinger registered again.
	case <-time.After(2 * time.Second):
		t.Fatal("DevLinger did not register after watcher restart")
	}
}

func TestIsWatcherUnavailable(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "service unknown",
			err:  dbus.NewError("org.freedesktop.DBus.Error.ServiceUnknown", nil),
			want: true,
		},
		{
			name: "name has no owner",
			err:  dbus.NewError("org.freedesktop.DBus.Error.NameHasNoOwner", nil),
			want: true,
		},
		{
			name: "unknown method",
			err:  dbus.NewError("org.freedesktop.DBus.Error.UnknownMethod", nil),
		},
		{
			name: "unknown interface",
			err:  dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", nil),
		},
		{
			name: "invalid arguments",
			err:  dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", nil),
		},
		{
			name: "no such object",
			err:  dbus.NewError("org.freedesktop.DBus.Error.NoSuchObject", nil),
		},
		{
			name: "generic error",
			err:  errors.New("connection closed"),
		},
		{
			name: "service unknown as value",
			err: dbus.Error{
				Name: "org.freedesktop.DBus.Error.ServiceUnknown",
			},
			want: true,
		},
		{
			name: "name has no owner as value",
			err: dbus.Error{
				Name: "org.freedesktop.DBus.Error.NameHasNoOwner",
			},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isWatcherUnavailable(tt.err)
			if got != tt.want {
				t.Errorf("isWatcherUnavailable(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

type rejectingWatcher struct{}

func (rejectingWatcher) RegisterStatusNotifierItem(string) *dbus.Error {
	return dbus.NewError(
		"org.freedesktop.DBus.Error.InvalidArgs",
		[]interface{}{"invalid indicator"},
	)
}

func TestNewFailsOnPermanentWatcherError(t *testing.T) {
	probeWatcher(t)

	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	if err := conn.Export(
		rejectingWatcher{},
		"/StatusNotifierWatcher",
		"org.kde.StatusNotifierWatcher",
	); err != nil {
		t.Fatal(err)
	}

	reply, err := conn.RequestName(
		"org.kde.StatusNotifierWatcher",
		dbus.NameFlagDoNotQueue,
	)
	if err != nil {
		t.Fatal(err)
	}
	if reply != dbus.RequestNameReplyPrimaryOwner {
		t.Skip("watcher name already owned; run under dbus-run-session")
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	_, err = New(ctx)

	if err == nil {
		t.Fatal("expected permanent registration error")
	}

	var dbusErr dbus.Error
	if !errors.As(err, &dbusErr) {
		t.Fatalf("expected D-Bus error, got %v", err)
	}

	if dbusErr.Name != "org.freedesktop.DBus.Error.InvalidArgs" {
		t.Fatalf("unexpected D-Bus error: %s", dbusErr.Name)
	}
}

func TestIsWatcherAcquired(t *testing.T) {
	tests := []struct {
		name   string
		signal *dbus.Signal
		want   bool
	}{
		{
			name: "nil signal",
		},
		{
			name: "wrong signal",
			signal: &dbus.Signal{
				Name: "org.freedesktop.DBus.NameLost",
				Body: []interface{}{
					"org.kde.StatusNotifierWatcher", "", ":1.42",
				},
			},
		},
		{
			name: "invalid body",
			signal: &dbus.Signal{
				Name: "org.freedesktop.DBus.NameOwnerChanged",
				Body: []interface{}{"org.kde.StatusNotifierWatcher"},
			},
		},
		{
			name: "different service",
			signal: &dbus.Signal{
				Name: "org.freedesktop.DBus.NameOwnerChanged",
				Body: []interface{}{"org.example.Other", "", ":1.42"},
			},
		},
		{
			name: "watcher lost",
			signal: &dbus.Signal{
				Name: "org.freedesktop.DBus.NameOwnerChanged",
				Body: []interface{}{"org.kde.StatusNotifierWatcher", ":1.41", ""},
			},
		},
		{
			name: "watcher acquired",
			signal: &dbus.Signal{
				Name: "org.freedesktop.DBus.NameOwnerChanged",
				Body: []interface{}{"org.kde.StatusNotifierWatcher", "", ":1.42"},
			},
			want: true,
		},
		{
			name: "watcher replaced",
			signal: &dbus.Signal{
				Name: "org.freedesktop.DBus.NameOwnerChanged",
				Body: []interface{}{"org.kde.StatusNotifierWatcher", ":1.41", ":1.42"},
			},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isWatcherAcquired(tt.signal); got != tt.want {
				t.Errorf("isWatcherAcquired() = %v, want %v", got, tt.want)
			}
		})
	}
}
