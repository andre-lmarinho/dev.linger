package tray

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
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

type action struct {
	stop []monitor.Service
	url  string
}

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

type pixmap struct {
	Width, Height int32
	Data          []byte
}
type layout struct {
	ID         int32
	Properties map[string]dbus.Variant
	Children   []dbus.Variant
}
type menuItem struct {
	ID         int32
	Properties map[string]dbus.Variant
}

// event is a dbusmenu Event call. Data and Timestamp exist only for the D-Bus
// wire shape; a click carries neither.
type event struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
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

//go:embed icons/*.svg
var icons embed.FS

func iconName(active bool) string {
	if active {
		return "devlinger-active-symbolic"
	}
	return "devlinger-idle-symbolic"
}

// Without an index.theme, hosts that search only IconThemePath (GNOME's
// AppIndicator extension) skip hicolor/scalable/status and fall back to
// IconPixmap.
const iconThemeIndex = `[Icon Theme]
Name=Hicolor
Comment=DevLinger tray icons
Directories=scalable/status

[scalable/status]
Size=16
MinSize=8
MaxSize=512
Type=Scalable
Context=Status
`

// Tray hosts load icons by name from a theme path, so they must be on disk.
func writeIcons() (string, error) {
	base := os.Getenv("XDG_RUNTIME_DIR")
	if base == "" {
		base = filepath.Join(os.TempDir(), "devlinger-"+strconv.Itoa(os.Getuid()))
	}
	root := filepath.Join(base, "devlinger", "icons")
	dir := filepath.Join(root, "hicolor", "scalable", "status")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	entries, err := icons.ReadDir("icons")
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		data, err := icons.ReadFile("icons/" + e.Name())
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(dir, e.Name()), data, 0o600); err != nil {
			return "", err
		}
	}
	index := filepath.Join(root, "hicolor", "index.theme")
	if err := os.WriteFile(index, []byte(iconThemeIndex), 0o600); err != nil {
		return "", err
	}
	return root, nil
}

func trayIcon(active bool) []pixmap {
	icon := make([]byte, 16*16*4)
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			if x >= 2 && x <= 13 && y >= 3 && y <= 12 {
				i := (y*16 + x) * 4
				icon[i], icon[i+1], icon[i+2], icon[i+3] = 255, 62, 185, 155
				if !active {
					icon[i], icon[i+1], icon[i+2], icon[i+3] = 160, 140, 140, 140
				}
				if y == 6 || y == 9 {
					icon[i+1], icon[i+2], icon[i+3] = 235, 255, 250
				}
			}
		}
	}
	return []pixmap{{16, 16, icon}}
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

func projectsTitle(count int) string {
	switch count {
	case 0:
		return "Nothing left running"
	case 1:
		return "1 project running"
	}
	return fmt.Sprintf("%d projects running", count)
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

func (t *Tray) Activate(int32, int32) *dbus.Error          { return nil }
func (t *Tray) SecondaryActivate(int32, int32) *dbus.Error { return nil }
func (t *Tray) ContextMenu(int32, int32) *dbus.Error       { return nil }
func (t *Tray) Scroll(int32, string) *dbus.Error           { return nil }

type group struct {
	key, title string
	services   []monitor.Service
}

func groupServices(services []monitor.Service) (projects []group, other group) {
	index := map[string]int{}
	for _, s := range services {
		var key, title string
		switch {
		case s.Project != "" && (s.Known || s.Docker):
			key, title = "dir:"+s.Project, filepath.Base(s.Project)
		case s.Docker && len(s.Members) > 0:
			key, title = "compose:"+s.Name, s.Name
		case s.Docker:
			key, title = "containers", "Containers"
		case s.Known:
			key, title = "known:"+s.Name, s.Name
		default:
			other.services = append(other.services, s)
			continue
		}
		i, ok := index[key]
		if !ok {
			i = len(projects)
			index[key] = i
			projects = append(projects, group{key: key, title: title})
		}
		projects[i].services = append(projects[i].services, s)
	}
	sort.SliceStable(projects, func(i, j int) bool { return projects[i].title < projects[j].title })
	other.key, other.title = "other", fmt.Sprintf("Other listeners (%d)", len(other.services))
	return projects, other
}

// A row keeps its ID only while its key stays in the menu, so a client holding
// an old ID acts on the same thing or on nothing, never on another service.
func (t *Tray) setServices(services []monitor.Service) {
	t.actions = map[int32]action{}
	t.previousIDs, t.ids = t.ids, map[string]int32{}
	if t.notice != "" {
		t.projects = 0
		t.menu = []layout{textRow(noticeID, t.notice)}
		return
	}
	projects, other := groupServices(services)
	t.projects = len(projects)
	t.groups = make(map[string]group, len(projects))
	for _, g := range projects {
		t.groups[g.key] = g
	}
	var sections [][]layout
	if len(projects) == 0 && len(other.services) == 0 {
		sections = append(sections, []layout{textRow(emptyID, projectsTitle(0))})
	}
	var menus []layout
	for _, g := range projects {
		menus = append(menus, t.groupMenu(g, true))
	}
	sections = append(sections, menus)
	if len(other.services) > 0 {
		sections = append(sections, []layout{t.groupMenu(other, false)})
	}
	if len(projects) > 1 {
		var all []monitor.Service
		for _, g := range projects {
			all = append(all, g.services...)
		}
		confirm := t.stopRow("everything:confirm", fmt.Sprintf("Stop %d services in %d projects", len(all), len(projects)), all)
		sections = append(sections, []layout{t.submenu("everything", "Stop everything", []layout{confirm})})
	}
	t.menu = t.join(sections)
}

func (t *Tray) groupMenu(g group, project bool) layout {
	var all, each, open []layout
	if project && len(g.services) > 1 {
		all = append(all, t.stopRow("stopall:"+g.key, fmt.Sprintf("Stop all (%d)", len(g.services)), g.services))
	}
	var ports []uint16
	for _, s := range g.services {
		each = append(each, t.stopRow("stop:"+s.Key(), stopLabel(s), []monitor.Service{s}))
		servicePorts := portsOf(s)
		for _, port := range servicePorts {
			if !slices.Contains(ports, port) {
				ports = append(ports, port)
			}
		}
		if s.Known && !s.Docker && len(servicePorts) > 0 {
			address := "localhost:" + strconv.Itoa(int(servicePorts[0]))
			open = append(open, t.openRow("open:"+s.Key(), "Open "+address, "http://"+address))
		}
	}
	title := g.title
	if project {
		title = joinParts(title, formatPorts(ports, 3))
	}
	return t.submenu("group:"+g.key, title, t.join([][]layout{all, each, open}))
}

func stopLabel(s monitor.Service) string {
	name := s.Name
	if runes := []rune(name); len(runes) > maxNameLen {
		name = string(runes[:maxNameLen]) + "…"
	}
	kind := name
	switch {
	case s.Docker && len(s.Members) > 0:
		kind = fmt.Sprintf("Docker Compose (%d)", len(s.Members))
	case s.Docker:
		kind = "container " + name
	}
	return "Stop " + joinParts(kind, formatPorts(portsOf(s), 0))
}

func portsOf(s monitor.Service) []uint16 {
	var ports []uint16
	add := func(endpoints []monitor.Endpoint) {
		for _, e := range endpoints {
			if !slices.Contains(ports, e.Port) {
				ports = append(ports, e.Port)
			}
		}
	}
	add(s.Endpoints)
	for _, m := range s.Members {
		add(m.Endpoints)
	}
	return ports
}

func formatPorts(ports []uint16, max int) string {
	var b strings.Builder
	for i, port := range ports {
		if max > 0 && i == max {
			b.WriteString(", …")
			break
		}
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(int(port)))
	}
	return b.String()
}

func joinParts(parts ...string) string {
	kept := parts[:0]
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, " ")
}

func (t *Tray) join(sections [][]layout) []layout {
	var items []layout
	for _, section := range sections {
		if len(section) == 0 {
			continue
		}
		if len(items) > 0 {
			items = append(items, layout{ID: t.newID(fmt.Sprint("sep:", items[len(items)-1].ID)), Properties: map[string]dbus.Variant{"type": dbus.MakeVariant("separator")}, Children: []dbus.Variant{}})
		}
		items = append(items, section...)
	}
	return items
}

func (t *Tray) newID(key string) int32 {
	if id, ok := t.previousIDs[key]; ok {
		t.ids[key] = id
		return id
	}
	if t.nextID < firstActionID {
		t.nextID = firstActionID
	}
	id := t.nextID
	t.nextID++
	t.ids[key] = id
	return id
}

// validText makes text safe to send: names from /proc may hold any bytes, and
// D-Bus drops a message that is not valid UTF-8.
func validText(text string) string { return strings.ToValidUTF8(text, "\uFFFD") }

func textRow(id int32, label string) layout {
	return layout{ID: id, Properties: map[string]dbus.Variant{"label": dbus.MakeVariant(validText(label)), "enabled": dbus.MakeVariant(false)}, Children: []dbus.Variant{}}
}

func (t *Tray) submenu(key, label string, items []layout) layout {
	children := make([]dbus.Variant, len(items))
	for i, item := range items {
		children[i] = dbus.MakeVariant(item)
	}
	return layout{ID: t.newID(key), Properties: map[string]dbus.Variant{
		"label": dbus.MakeVariant(validText(label)), "enabled": dbus.MakeVariant(true), "children-display": dbus.MakeVariant("submenu"),
	}, Children: children}
}

func (t *Tray) stopRow(key, label string, services []monitor.Service) layout {
	id := t.newID(key)
	t.actions[id] = action{stop: services}
	return layout{ID: id, Properties: map[string]dbus.Variant{
		"label": dbus.MakeVariant(validText(label)), "enabled": dbus.MakeVariant(true), "icon-name": dbus.MakeVariant("process-stop"),
	}, Children: []dbus.Variant{}}
}

func (t *Tray) openRow(key, label, url string) layout {
	id := t.newID(key)
	t.actions[id] = action{url: url}
	return layout{ID: id, Properties: map[string]dbus.Variant{"label": dbus.MakeVariant(validText(label)), "enabled": dbus.MakeVariant(true)}, Children: []dbus.Variant{}}
}

func (t *Tray) GetLayout(parent int32, depth int32, properties []string) (uint32, layout, *dbus.Error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	root := t.root()
	if parent != 0 {
		found, ok := findItem(root, parent)
		if !ok {
			return 0, root, dbus.MakeFailedError(fmt.Errorf("unknown menu item"))
		}
		root = found
	}
	return t.revision, limitDepth(root, depth), nil
}

func (t *Tray) root() layout {
	root := layout{ID: 0, Properties: map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")}, Children: make([]dbus.Variant, len(t.menu))}
	for i, item := range t.menu {
		root.Children[i] = dbus.MakeVariant(item)
	}
	return root
}

func findItem(item layout, id int32) (layout, bool) {
	if item.ID == id {
		return item, true
	}
	for _, child := range item.Children {
		if found, ok := findItem(child.Value().(layout), id); ok {
			return found, true
		}
	}
	return layout{}, false
}

func limitDepth(item layout, depth int32) layout {
	if depth == 0 {
		item.Children = []dbus.Variant{}
		return item
	}
	// The children are shared with the stored menu.
	children := make([]dbus.Variant, len(item.Children))
	for i, child := range item.Children {
		next := depth
		if depth > 0 {
			next--
		}
		children[i] = dbus.MakeVariant(limitDepth(child.Value().(layout), next))
	}
	item.Children = children
	return item
}

func (t *Tray) GetGroupProperties(ids []int32, names []string) ([]menuItem, *dbus.Error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	var result []menuItem
	root := t.root()
	for _, id := range ids {
		if item, ok := findItem(root, id); ok {
			result = append(result, menuItem{item.ID, item.Properties})
		}
	}
	if result == nil {
		result = []menuItem{}
	}
	return result, nil
}
func (t *Tray) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	root := t.root()
	if item, ok := findItem(root, id); ok {
		if value, ok := item.Properties[name]; ok {
			return value, nil
		}
	}
	return dbus.Variant{}, dbus.MakeFailedError(fmt.Errorf("unknown property"))
}

func (t *Tray) Event(id int32, eventID string, _ dbus.Variant, _ uint32) *dbus.Error {
	if eventID != "clicked" {
		return nil
	}
	t.mu.RLock()
	a, found := t.actions[id]
	ctx := t.ctx
	t.mu.RUnlock()
	if !found {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if a.url != "" {
		go func() {
			if err := t.open(a.url); err != nil {
				t.report("Couldn't open "+a.url, err)
			}
		}()
		return nil
	}
	go t.stopServices(ctx, a.stop)
	return nil
}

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

func (t *Tray) report(summary string, err error) {
	log.Printf("%s: %v", summary, err)
	if t.notify != nil {
		t.notify(summary, err.Error(), nil)
	}
}

func (t *Tray) editorsClosed() []group {
	open := map[string]bool{}
	for _, g := range t.groups {
		now := slices.ContainsFunc(g.services, func(s monitor.Service) bool { return s.EditorOpen })
		for _, id := range identities(g) {
			open[id] = open[id] || now
		}
	}
	var closed []group
	for _, g := range t.groups {
		ids := identities(g)
		was := slices.ContainsFunc(ids, func(id string) bool { return t.editorOpen[id] })
		if was && !slices.ContainsFunc(ids, func(id string) bool { return open[id] }) {
			closed = append(closed, g)
		}
	}
	t.editorOpen = open
	return closed
}

// A project's Compose containers keep their Compose identity when the server
// that tied them to its directory exits with the editor and they regroup alone.
func identities(g group) []string {
	ids := []string{g.key}
	for _, s := range g.services {
		if s.Docker && len(s.Members) > 0 {
			ids = append(ids, "compose:"+s.Name)
		}
	}
	return ids
}

func (t *Tray) notifyClosed(g group) {
	if t.notify == nil {
		return
	}
	lines := make([]string, len(g.services))
	for i, s := range g.services {
		lines[i] = strings.TrimPrefix(stopLabel(s), "Stop ")
	}
	action := "Stop"
	if len(g.services) > 1 {
		action = fmt.Sprintf("Stop all (%d)", len(g.services))
	}
	// Held across Notify so a close or click signal cannot arrive before the ID is registered.
	t.pendingMu.Lock()
	defer t.pendingMu.Unlock()
	id := t.notify("Editor closed: "+g.title+" is still running", strings.Join(lines, "\n"), []string{"stop", action})
	if id == 0 {
		return
	}
	if t.pending == nil {
		t.pending = map[uint32][]monitor.Service{}
	}
	t.pending[id] = g.services
}

func (t *Tray) handleNotification(signal *dbus.Signal) bool {
	if signal == nil || len(signal.Body) != 2 {
		return false
	}
	id, ok := signal.Body[0].(uint32)
	if !ok {
		return false
	}
	switch signal.Name {
	case "org.freedesktop.Notifications.ActionInvoked":
		t.pendingMu.Lock()
		services := t.pending[id]
		delete(t.pending, id)
		t.pendingMu.Unlock()
		ctx := t.ctx
		if signal.Body[1] == "stop" && len(services) > 0 {
			if ctx == nil {
				ctx = context.Background()
			}
			go t.stopServices(ctx, services)
		}
	case "org.freedesktop.Notifications.NotificationClosed":
		t.pendingMu.Lock()
		delete(t.pending, id)
		t.pendingMu.Unlock()
	default:
		return false
	}
	return true
}

func openURL(url string) error {
	// Event runs this in its own goroutine; waiting lets a failure reach the notification.
	return exec.Command("xdg-open", url).Run()
}

func notify(ctx context.Context, conn *dbus.Conn, summary, body string, actions []string) uint32 {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if actions == nil {
		actions = []string{}
	}
	var id uint32
	err := conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications").CallWithContext(ctx,
		"org.freedesktop.Notifications.Notify", 0,
		"DevLinger", uint32(0), "dialog-warning", validText(summary), validText(body), actions, map[string]dbus.Variant{}, int32(-1)).Store(&id)
	if err != nil {
		log.Printf("notify: %v", err)
	}
	return id
}

func (t *Tray) EventGroup(events []event) ([]int32, *dbus.Error) {
	for _, e := range events {
		t.Event(e.ID, e.EventID, e.Data, e.Timestamp)
	}
	return []int32{}, nil
}

func (t *Tray) AboutToShow(id int32) (bool, *dbus.Error) {
	if id == 0 {
		t.requestRefresh()
	}
	return false, nil
}
func (t *Tray) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	if slices.Contains(ids, 0) {
		t.requestRefresh()
	}
	return []int32{}, []int32{}, nil
}
