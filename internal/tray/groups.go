package tray

import (
	"fmt"
	"path/filepath"
	"slices"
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
