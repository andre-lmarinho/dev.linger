package monitor

import (
	"testing"
)

func TestMarkProjects(t *testing.T) {
	processes := map[int]process{
		1: {pid: 1, cwd: "/home/u", args: []string{"/usr/share/code/code"}},                // main window, ignored
		2: {pid: 2, cwd: "/w/shop", args: []string{"/usr/share/code/code --type=utility"}}, // workspace helper
		3: {pid: 3, cwd: "/w/mono", args: []string{"nvim", "."}},                           // monorepo root
		4: {pid: 4, cwd: "/w/api", args: []string{"bash"}},                                 // a terminal is not an editor
	}
	services := []Service{
		{Name: "shop", Project: "/w/shop"},
		{Name: "web", Project: "/w/mono/apps/web"},
		{Name: "api", Project: "/w/api"},
		{Name: "root", Project: "/"},
		{Name: "home", Project: "/home/u"},
		{Name: "shop", Docker: true, Members: []Service{{Name: "db"}}}, // Supabase: no working_dir label
		{Name: "elsewhere", Docker: true, Members: []Service{{Name: "db"}}},
	}
	markProjects(services, processes, "/home/u")
	want := []Service{
		{Name: "shop", Project: "/w/shop", EditorOpen: true},
		{Name: "web", Project: "/w/mono/apps/web", EditorOpen: true},
		{Name: "api", Project: "/w/api"},
		{Name: "root"},
		{Name: "home"},
		{Name: "shop", Project: "/w/shop", EditorOpen: true},
		{Name: "elsewhere"},
	}
	for i := range want {
		if services[i].Project != want[i].Project || services[i].EditorOpen != want[i].EditorOpen {
			t.Errorf("%s: got project %q open %v, want %q %v", want[i].Name, services[i].Project, services[i].EditorOpen, want[i].Project, want[i].EditorOpen)
		}
	}
}

func TestDirNamedRefusesAmbiguousNames(t *testing.T) {
	isProject := func(dir string) bool { return dir != "/" }
	if got := dirNamed("app", []string{"/a/app", "/a/app/src"}, isProject); got != "/a/app" {
		t.Fatalf("one directory: got %q", got)
	}
	if got := dirNamed("app", []string{"/a/app", "/b/app"}, isProject); got != "" {
		t.Fatalf("two directories named app: got %q", got)
	}
}
