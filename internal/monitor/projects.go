package monitor

import (
	"path/filepath"
	"slices"
	"strings"
)

// VS Code's own processes run in $HOME; only servers its extensions start run in the workspace.
// shortcut: a VS Code window with no such server never counts as open; find another signal if users miss notifications.
// shortcut: JetBrains IDEs run as java and are not detected; match their launcher if users ask.
var editors = map[string]bool{
	"code": true, "code-insiders": true, "codium": true, "cursor": true, "windsurf": true,
	"zed": true, "zeditor": true, "nvim": true, "vim": true, "hx": true, "emacs": true,
	"subl": true, "sublime_text": true,
}

// dirNamed returns "" unless exactly one directory matches: a wrong match
// would let "Stop all" reach another project's containers.
func dirNamed(name string, dirs []string, isProject func(string) bool) string {
	match := ""
	for _, dir := range dirs {
		for d := dir; isProject(d); d = filepath.Dir(d) {
			if filepath.Base(d) != name {
				continue
			}
			if match != "" && match != d {
				return ""
			}
			match = d
		}
	}
	return match
}

func markProjects(services []Service, processes map[int]process, home string) {
	isProject := func(dir string) bool { return dir != "" && dir != "/" && dir != home }
	var open []string
	for _, p := range processes {
		if isProject(p.cwd) && editors[executableName(p.args)] {
			open = append(open, p.cwd)
		}
	}
	for i := range services {
		if !isProject(services[i].Project) {
			services[i].Project = ""
		}
	}
	// Supabase CLI containers name their Compose project but not its directory;
	// Compose and Supabase both name a project after its directory by default.
	dirs := slices.Clone(open)
	for _, s := range services {
		if s.Project != "" {
			dirs = append(dirs, s.Project)
		}
	}
	for i := range services {
		if s := &services[i]; s.Docker && len(s.Members) > 0 && s.Project == "" {
			s.Project = dirNamed(s.Name, dirs, isProject)
		}
	}
	within := func(dir, parent string) bool { return dir == parent || strings.HasPrefix(dir, parent+"/") }
	for i := range services {
		if services[i].Project == "" {
			continue
		}
		for _, cwd := range open {
			if within(cwd, services[i].Project) || within(services[i].Project, cwd) {
				services[i].EditorOpen = true
				break
			}
		}
	}
}
