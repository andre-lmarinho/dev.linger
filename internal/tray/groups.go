package tray

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/devlinger/devlinger/internal/monitor"
)

func projectsTitle(count int) string {
	switch count {
	case 0:
		return "Nothing left running"
	case 1:
		return "1 project running"
	}
	return fmt.Sprintf("%d projects running", count)
}

type group struct {
	key, title string
	services   []monitor.Service
}

// groupServices keeps unrecognized listeners apart from the projects, so that
// no bulk stop reaches them.
func groupServices(services []monitor.Service) (projects []group, other group) {
	index := map[string]int{}
	for _, s := range services {
		var key, title string
		switch {
		case s.Kind == monitor.Listener:
			other.services = append(other.services, s)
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
	sort.SliceStable(projects, func(i, j int) bool { return projects[i].title < projects[j].title })
	other.key, other.title = "other", fmt.Sprintf("Other listeners (%d)", len(other.services))
	return projects, other
}

func stopLabel(s monitor.Service) string {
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
	return "Stop " + joinParts(name, formatPorts(s.Ports, 0))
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
