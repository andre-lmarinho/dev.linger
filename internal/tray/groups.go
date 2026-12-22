package tray

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/devlinger/devlinger/internal/monitor"
)

// group is a set of services shown, and stopped, together.
type group struct {
	key, title string
	services   []monitor.Service
}

// groupServices keeps unrecognized listeners apart from the projects, so that
// no bulk stop reaches them.
func groupServices(services []monitor.Service) (projects []group, others []monitor.Service) {
	index := map[string]int{}
	for _, s := range services {
		var key, title string
		switch {
		case s.Kind == monitor.Listener:
			others = append(others, s)
			continue
		case s.Project != "":
			key, title = "dir:"+s.Project, filepath.Base(s.Project)
		case s.Kind == monitor.Compose:
			key, title = s.Key(), s.Name
		case s.Kind == monitor.Container:
			key, title = "containers", "Containers"
		default:
			key, title = "known:"+s.Name, s.Name
		}
		i, ok := index[key]
		if !ok {
			i = len(projects)
			index[key] = i
			projects = append(projects, group{key: key, title: title})
		}
		projects[i].services = append(projects[i].services, s)
	}
	slices.SortStableFunc(projects, func(a, b group) int { return strings.Compare(a.title, b.title) })
	return projects, others
}

func (g group) ports() []uint16 {
	var ports []uint16
	for _, s := range g.services {
		for _, port := range s.Ports {
			if !slices.Contains(ports, port) {
				ports = append(ports, port)
			}
		}
	}
	return ports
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

func stopAllLabel(g group) string { return fmt.Sprintf("Stop all (%d)", len(g.services)) }

func describe(s monitor.Service) string {
	const maxNameLen = 40
	name := s.Name
	if runes := []rune(name); len(runes) > maxNameLen {
		name = string(runes[:maxNameLen]) + "…"
	}
	switch s.Kind {
	case monitor.Compose:
		name = fmt.Sprintf("Docker Compose (%d)", len(s.ContainerIDs))
	case monitor.Container:
		name = "container " + name
	}
	return withPorts(name, formatPorts(s.Ports))
}

func (g group) describe() string {
	const maxPorts = 3
	ports := g.ports()
	if len(ports) > maxPorts {
		return withPorts(g.title, formatPorts(ports[:maxPorts])+", …")
	}
	return withPorts(g.title, formatPorts(ports))
}

func withPorts(name, ports string) string {
	if name == "" || ports == "" {
		return name + ports
	}
	return name + " " + ports
}

func formatPorts(ports []uint16) string {
	formatted := make([]string, len(ports))
	for i, port := range ports {
		formatted[i] = ":" + strconv.Itoa(int(port))
	}
	return strings.Join(formatted, ", ")
}
