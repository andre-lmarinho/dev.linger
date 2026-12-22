// Package monitor finds and stops the local services left running: processes
// with TCP listeners and Docker containers.
package monitor

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
)

type Kind int

const (
	// Listener is a process DevLinger does not recognize. It is the zero value
	// because bulk stops must never include anything unrecognized.
	Listener Kind = iota
	// Server is a recognized development server.
	Server
	Container
	// Compose is every container of one Docker Compose project.
	Compose
)

type Service struct {
	Name string
	Kind Kind
	// Project is the directory the service belongs to, if known.
	Project      string
	EditorOpen   bool
	Ports        []uint16
	PID          int
	ContainerIDs []string
	start        uint64
}

// Key identifies a service across scans. The start time makes a reused PID a
// different key.
func (s Service) Key() string {
	switch s.Kind {
	case Compose:
		return "compose:" + s.Name
	case Container:
		return "container:" + s.ContainerIDs[0]
	}
	return "pid:" + strconv.Itoa(s.PID) + ":" + strconv.FormatUint(s.start, 10)
}

// Scan returns the current user's TCP listeners and the running Docker
// containers.
func Scan(ctx context.Context) ([]Service, error) {
	home, _ := os.UserHomeDir()
	// Docker is optional, so failing to reach it is not a scan failure.
	containers, _ := listContainers(ctx)
	return scan(procRoot, os.Getuid(), filepath.Clean(home), containers)
}

func scan(proc string, uid int, home string, containers []container) ([]Service, error) {
	listeners, err := readListeners(proc)
	if err != nil {
		return nil, err
	}
	processes := readProcesses(proc, uid)
	services := append(containerServices(containers), processServices(proc, processes, listeners, containers)...)
	slices.SortStableFunc(services, func(a, b Service) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.PID, b.PID))
	})
	markProjects(services, processes, home)
	return services, nil
}

// Stop asks a service to terminate and never escalates to a forced stop.
func Stop(ctx context.Context, s Service) error {
	if s.Kind == Container || s.Kind == Compose {
		return stopContainers(ctx, s.ContainerIDs)
	}
	return terminate(s.PID, s.start)
}

func addPort(ports []uint16, port uint16) []uint16 {
	if slices.Contains(ports, port) {
		return ports
	}
	return append(ports, port)
}
