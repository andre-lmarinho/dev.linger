package monitor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

type Service struct {
	Name, Project string
	ContainerID   string
	Docker        bool
	Known         bool
	EditorOpen    bool
	PID           int
	Endpoints     []Endpoint
	Members       []Service
	start         uint64
}

type Endpoint struct {
	Address string
	Port    uint16
}

// Scan returns local listeners and running Docker containers. Docker is optional.
func Scan(ctx context.Context) ([]Service, error) {
	listeners, err := readListeners("/proc")
	if err != nil {
		return nil, err
	}
	processes := readProcesses("/proc", os.Getuid())
	services := collect(listeners, associateSockets("/proc", processes, listeners), docker(ctx))
	home, _ := os.UserHomeDir()
	if home != "" {
		home = filepath.Clean(home)
	}
	markProjects(services, processes, home)
	return services, nil
}

// The start time makes a reused PID a different key.
func (s Service) Key() string {
	switch {
	case s.Docker && len(s.Members) > 0:
		return "compose:" + s.Name
	case s.Docker:
		return "container:" + s.ContainerID
	}
	return "pid:" + strconv.Itoa(s.PID) + ":" + strconv.FormatUint(s.start, 10)
}

func collect(listeners []listener, owners map[string]Service, containers []container) []Service {
	services := []Service{}
	processes := map[int]int{}
	containerIDs := make(map[string]bool, len(containers))
	for _, c := range containers {
		if c.ID != "" {
			containerIDs[c.ID] = true
		}
	}
	for _, l := range listeners {
		owner, ok := owners[l.inode]
		if !ok || containerIDs[owner.ContainerID] {
			continue
		}
		i, ok := processes[owner.PID]
		if !ok {
			i = len(services)
			processes[owner.PID] = i
			services = append(services, owner)
		}
		services[i].Endpoints = addEndpoint(services[i].Endpoints, Endpoint{l.address, l.port})
	}
	groups := map[string]int{}
	for _, c := range containers {
		name := ""
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		if name == "" {
			name = c.ID
			if len(name) > dockerShortIDLen {
				name = name[:dockerShortIDLen]
			}
		}
		project := c.Labels["com.docker.compose.project"]
		key := "container:" + c.ID
		if project != "" {
			key = "compose:" + project
		}
		i, ok := groups[key]
		if !ok {
			i = len(services)
			groups[key] = i
			title := name
			if project != "" {
				title = project
			}
			services = append(services, Service{Name: title, Docker: true, Project: c.Labels["com.docker.compose.project.working_dir"]})
		}
		member := Service{Name: name, ContainerID: c.ID}
		for _, p := range c.Ports {
			if p.Type == "tcp" && p.PublicPort != 0 {
				member.Endpoints = addEndpoint(member.Endpoints, Endpoint{p.IP, p.PublicPort})
			}
		}
		if project != "" {
			services[i].Members = append(services[i].Members, member)
		} else {
			services[i].Endpoints = member.Endpoints
			services[i].ContainerID = c.ID
		}
	}
	sort.Slice(services, func(i, j int) bool {
		if services[i].Name != services[j].Name {
			return services[i].Name < services[j].Name
		}
		return services[i].PID < services[j].PID
	})
	return services
}

func addEndpoint(endpoints []Endpoint, endpoint Endpoint) []Endpoint {
	for _, e := range endpoints {
		if e == endpoint {
			return endpoints
		}
	}
	return append(endpoints, endpoint)
}

// Stop asks a tracked service to terminate without escalating to a forced stop.
func Stop(ctx context.Context, service Service) error {
	if service.Docker {
		return stopContainers(ctx, service)
	}
	if service.PID <= 0 || service.start == 0 {
		return errors.New("service has no process identity")
	}
	start, err := processStart(service.PID)
	if err != nil {
		return err
	}
	if start != service.start {
		return errors.New("tracked process no longer matches PID")
	}
	return syscall.Kill(service.PID, syscall.SIGTERM)
}
