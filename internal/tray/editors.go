package tray

import (
	"slices"

	"github.com/devlinger/devlinger/internal/monitor"
)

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
