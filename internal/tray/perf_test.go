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
		{Name: "Vite", Kind: monitor.Server, Project: "/work/alpha", Ports: []uint16{3000}},
		{Name: "Django", Kind: monitor.Server, Project: "/work/beta", Ports: []uint16{8000}},
		{Name: "Storybook", Kind: monitor.Server, Project: "/work/gamma", Ports: []uint16{6006}},
		{Name: "other-1", PID: 101, Ports: []uint16{5010}},
		{Name: "other-2", PID: 102, Ports: []uint16{5011}},
		{Name: "other-3", PID: 103, Ports: []uint16{5012}},
		{Name: "other-4", PID: 104, Ports: []uint16{5013}},
		{Name: "other-5", PID: 105, Ports: []uint16{5014}},
		{Name: "compose-alpha", Kind: monitor.Compose, ContainerIDs: []string{"alpha-1", "alpha-2", "alpha-3"}},
		{Name: "compose-beta", Kind: monitor.Compose, ContainerIDs: []string{"beta-1", "beta-2", "beta-3"}},
		{Name: "standalone-a", Kind: monitor.Container, ContainerIDs: []string{"standalone-a"}},
		{Name: "standalone-b", Kind: monitor.Container, ContainerIDs: []string{"standalone-b"}},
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
