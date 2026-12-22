package tray

import (
	"testing"

	"github.com/devlinger/devlinger/internal/monitor"
)

// layoutWorkload mirrors the controlled monitor workload: it groups the
// services, updates the menu and renders it.
func layoutWorkload() func() {
	services := []monitor.Service{
		{Name: "Vite", Kind: monitor.Server, PID: 1, Project: "/work/alpha", Ports: []uint16{3000}},
		{Name: "Django", Kind: monitor.Server, PID: 2, Project: "/work/beta", Ports: []uint16{8000}},
		{Name: "Storybook", Kind: monitor.Server, PID: 3, Project: "/work/gamma", Ports: []uint16{6006}},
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
	m := &menu{}
	return func() {
		m.showServices(groupServices(services))
		m.root()
	}
}

func BenchmarkLayout(b *testing.B) {
	run := layoutWorkload()
	b.ReportAllocs()
	for b.Loop() {
		run()
	}
}
