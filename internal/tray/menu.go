package tray

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/devlinger/devlinger/internal/monitor"
	"github.com/godbus/dbus/v5"
)

type action struct {
	stop []monitor.Service
	url  string
}

type layout struct {
	ID         int32
	Properties map[string]dbus.Variant
	Children   []dbus.Variant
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
