package tray

import (
	"testing"

	"github.com/devlinger/devlinger/internal/monitor"
)

// layoutServices mirrors the controlled monitor workload: three local
// servers, five unrecognized listeners, two Compose groups and two
// standalone containers.
func layoutServices() []monitor.Service {
	return []monitor.Service{
		{Name: "Vite", Known: true, Project: "/work/alpha", Endpoints: []monitor.Endpoint{{Address: "127.0.0.1", Port: 3000}}},
		{Name: "Django", Known: true, Project: "/work/beta", Endpoints: []monitor.Endpoint{{Address: "127.0.0.1", Port: 8000}}},
		{Name: "Storybook", Known: true, Project: "/work/gamma", Endpoints: []monitor.Endpoint{{Address: "127.0.0.1", Port: 6006}}},
		{Name: "other-1", PID: 101, Endpoints: []monitor.Endpoint{{Address: "127.0.0.1", Port: 5010}}},
		{Name: "other-2", PID: 102, Endpoints: []monitor.Endpoint{{Address: "127.0.0.1", Port: 5011}}},
		{Name: "other-3", PID: 103, Endpoints: []monitor.Endpoint{{Address: "127.0.0.1", Port: 5012}}},
		{Name: "other-4", PID: 104, Endpoints: []monitor.Endpoint{{Address: "127.0.0.1", Port: 5013}}},
		{Name: "other-5", PID: 105, Endpoints: []monitor.Endpoint{{Address: "127.0.0.1", Port: 5014}}},
		{Name: "compose-alpha", Docker: true, Members: []monitor.Service{{ContainerID: "alpha-1"}, {ContainerID: "alpha-2"}, {ContainerID: "alpha-3"}}},
		{Name: "compose-beta", Docker: true, Members: []monitor.Service{{ContainerID: "beta-1"}, {ContainerID: "beta-2"}, {ContainerID: "beta-3"}}},
		{Name: "standalone-a", Docker: true, ContainerID: "standalone-a"},
		{Name: "standalone-b", Docker: true, ContainerID: "standalone-b"},
	}
}

// BenchmarkLayout measures the full menu update: service bookkeeping plus
// the complete D-BusMenu layout render.
func BenchmarkLayout(b *testing.B) {
	services := layoutServices()
	t := &Tray{}
	b.ReportAllocs()
	for b.Loop() {
		t.setServices(services)
		t.root()
	}
}
