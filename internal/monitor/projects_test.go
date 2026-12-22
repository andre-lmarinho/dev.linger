package monitor

import "testing"

func TestMarkProjects(t *testing.T) {
	processes := map[int]process{
		1: {cwd: "/home/u", args: []string{"/usr/share/code/code"}},                // main window, ignored
		2: {cwd: "/w/shop", args: []string{"/usr/share/code/code --type=utility"}}, // workspace helper
		3: {cwd: "/w/mono", args: []string{"nvim", "."}},                           // monorepo root
		4: {cwd: "/w/api", args: []string{"bash"}},                                 // a terminal is not an editor
		5: {cwd: "(unreachable)/w/lost", args: []string{"vim"}},                    // outside this mount namespace
	}
	tests := []struct {
		service Service
		project string
		open    bool
	}{
		{Service{Name: "shop", Project: "/w/shop"}, "/w/shop", true},
		{Service{Name: "web", Project: "/w/mono/apps/web"}, "/w/mono/apps/web", true},
		{Service{Name: "api", Project: "/w/api"}, "/w/api", false},
		{Service{Name: "root", Project: "/"}, "", false},
		{Service{Name: "home", Project: "/home/u"}, "", false},
		{Service{Name: "first", Project: "/a/twin"}, "/a/twin", false},
		{Service{Name: "second", Project: "/b/twin"}, "/b/twin", false},
		// Compose projects without a directory label, as Supabase starts them.
		{Service{Name: "shop", Kind: Compose}, "/w/shop", true},
		{Service{Name: "mono", Kind: Compose}, "/w/mono", true},
		{Service{Name: "elsewhere", Kind: Compose}, "", false},
		{Service{Name: "twin", Kind: Compose}, "", false},
		{Service{Name: "shop", Kind: Container}, "", false},
	}
	var services []Service
	for _, tt := range tests {
		services = append(services, tt.service)
	}
	markProjects(services, processes, "/home/u")
	for i, tt := range tests {
		if got := services[i]; got.Project != tt.project || got.EditorOpen != tt.open {
			t.Errorf("%+v: got project %q open %v, want %q %v", tt.service, got.Project, got.EditorOpen, tt.project, tt.open)
		}
	}
}
