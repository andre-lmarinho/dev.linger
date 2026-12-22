package tray

import (
	"slices"

	"github.com/devlinger/devlinger/internal/monitor"
)

// editorWatch remembers which projects an editor had open at the last scan.
type editorWatch struct{ open map[string]bool }

// closed returns the projects whose editor closed since the previous call.
func (w *editorWatch) closed(projects []group) []group {
	open := map[string]bool{}
	for _, g := range projects {
		if slices.ContainsFunc(g.services, func(s monitor.Service) bool { return s.EditorOpen }) {
			for _, id := range identities(g) {
				open[id] = true
			}
		}
	}
	var closed []group
	for _, g := range projects {
		ids := identities(g)
		was := slices.ContainsFunc(ids, func(id string) bool { return w.open[id] })
		is := slices.ContainsFunc(ids, func(id string) bool { return open[id] })
		if was && !is {
			closed = append(closed, g)
		}
	}
	w.open = open
	return closed
}

// A project's Compose containers keep their Compose identity when the server
// that tied them to its directory exits with the editor and they regroup alone.
func identities(g group) []string {
	ids := []string{g.key}
	for _, s := range g.services {
		if s.Kind == monitor.Compose {
			ids = append(ids, s.Key())
		}
	}
	return ids
}
