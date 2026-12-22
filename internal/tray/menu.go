package tray

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"sync"

	"github.com/devlinger/devlinger/internal/monitor"
	"github.com/godbus/dbus/v5"
)

// menu holds the rows and what clicking each one does. dbusmenu.go serves it
// to the tray host.
type menu struct {
	stop   func([]monitor.Service)
	open   func(url string)
	opened func()

	mu       sync.RWMutex
	rows     []layout
	revision uint32
	ids      map[string]int32
	lastID   int32
	actions  map[int32]func()
}

type layout struct {
	ID         int32
	Properties map[string]dbus.Variant
	Children   []dbus.Variant
}

func (l layout) equal(other layout) bool {
	return l.ID == other.ID &&
		maps.EqualFunc(l.Properties, other.Properties, func(a, b dbus.Variant) bool { return a.Value() == b.Value() }) &&
		slices.EqualFunc(l.Children, other.Children, func(a, b dbus.Variant) bool { return a.Value().(layout).equal(b.Value().(layout)) })
}

// showServices and showNotice report whether the rows changed: some trays
// close an open menu on every announced update.
func (m *menu) showServices(projects []group, others []monitor.Service) bool {
	return m.replace(func(d *draft) []layout {
		if len(projects) == 0 && len(others) == 0 {
			return []layout{d.text("empty", projectsTitle(0))}
		}
		var groups, other, everything []layout
		var all []monitor.Service
		for _, g := range projects {
			groups = append(groups, d.project(g))
			all = append(all, g.services...)
		}
		if len(others) > 0 {
			other = append(other, d.submenu("others", fmt.Sprintf("Other listeners (%d)", len(others)), d.stops(others)))
		}
		if len(projects) > 1 {
			confirm := d.stop("everything:confirm", fmt.Sprintf("Stop %d services in %d projects", len(all), len(projects)), all)
			everything = append(everything, d.submenu("everything", "Stop everything", []layout{confirm}))
		}
		return d.sections(groups, other, everything)
	})
}

func (m *menu) showNotice(text string) bool {
	return m.replace(func(d *draft) []layout { return []layout{d.text("notice", text)} })
}

func (m *menu) replace(build func(*draft) []layout) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := &draft{menu: m, ids: map[string]int32{}, actions: map[int32]func(){}}
	rows := build(d)
	changed := !slices.EqualFunc(rows, m.rows, layout.equal)
	if changed {
		m.revision++
	}
	m.rows, m.ids, m.actions = rows, d.ids, d.actions
	return changed
}

func (m *menu) root() layout {
	return layout{ID: 0, Properties: map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")}, Children: variants(m.rows)}
}

func (m *menu) currentRevision() uint32 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.revision
}

func (m *menu) click(id int32) {
	m.mu.RLock()
	run, ok := m.actions[id]
	m.mu.RUnlock()
	if ok {
		go run()
	}
}

// draft is the menu being built. A row keeps its ID only while its key stays in
// the menu, so a client holding an old ID acts on the same thing or on nothing,
// never on another service.
type draft struct {
	menu    *menu
	ids     map[string]int32
	actions map[int32]func()
}

func (d *draft) id(key string) int32 {
	id, ok := d.menu.ids[key]
	if !ok {
		d.menu.lastID++
		id = d.menu.lastID
	}
	d.ids[key] = id
	return id
}

func (d *draft) project(g group) layout {
	var all, opens []layout
	if len(g.services) > 1 {
		all = append(all, d.stop("stopall:"+g.key, stopAllLabel(g), g.services))
	}
	for _, s := range g.services {
		if s.Kind == monitor.Server && len(s.Ports) > 0 {
			address := "localhost:" + strconv.Itoa(int(s.Ports[0]))
			opens = append(opens, d.action("open:"+s.Key(), "Open "+address, func() { d.menu.open("http://" + address) }))
		}
	}
	return d.submenu("group:"+g.key, g.describe(), d.sections(all, d.stops(g.services), opens))
}

func (d *draft) stops(services []monitor.Service) []layout {
	rows := make([]layout, len(services))
	for i, s := range services {
		rows[i] = d.stop("stop:"+s.Key(), "Stop "+describe(s), []monitor.Service{s})
	}
	return rows
}

func (d *draft) stop(key, label string, services []monitor.Service) layout {
	row := d.action(key, label, func() { d.menu.stop(services) })
	row.Properties["icon-name"] = dbus.MakeVariant("process-stop")
	return row
}

func (d *draft) action(key, label string, run func()) layout {
	row := d.text(key, label)
	row.Properties["enabled"] = dbus.MakeVariant(true)
	d.actions[row.ID] = run
	return row
}

func (d *draft) submenu(key, label string, rows []layout) layout {
	row := d.text(key, label)
	row.Properties["enabled"] = dbus.MakeVariant(true)
	row.Properties["children-display"] = dbus.MakeVariant("submenu")
	row.Children = variants(rows)
	return row
}

func (d *draft) text(key, label string) layout {
	return layout{ID: d.id(key), Properties: map[string]dbus.Variant{"label": dbus.MakeVariant(validText(label)), "enabled": dbus.MakeVariant(false)}}
}

// sections joins the non-empty sections with separators.
func (d *draft) sections(sections ...[]layout) []layout {
	var rows []layout
	for _, section := range sections {
		if len(section) == 0 {
			continue
		}
		if len(rows) > 0 {
			key := fmt.Sprint("separator:", rows[len(rows)-1].ID)
			rows = append(rows, layout{ID: d.id(key), Properties: map[string]dbus.Variant{"type": dbus.MakeVariant("separator")}})
		}
		rows = append(rows, section...)
	}
	return rows
}

func variants(rows []layout) []dbus.Variant {
	children := make([]dbus.Variant, len(rows))
	for i, row := range rows {
		children[i] = dbus.MakeVariant(row)
	}
	return children
}
