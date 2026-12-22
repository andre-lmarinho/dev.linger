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

// markProjects settles which project directory each service belongs to and
// whether an editor has it open.
func markProjects(services []Service, processes map[int]process, home string) {
	isProject := func(dir string) bool { return filepath.IsAbs(dir) && dir != "/" && dir != home }
	var open []string
	for _, p := range processes {
		if isProject(p.cwd) && editors[executableName(p.args)] {
			open = append(open, p.cwd)
		}
	}
	inUse := slices.Clone(open)
	for i := range services {
		if isProject(services[i].Project) {
			inUse = append(inUse, services[i].Project)
		} else {
			services[i].Project = ""
		}
	}
	for i := range services {
		s := &services[i]
		// Supabase CLI containers name their Compose project but not its directory;
		// Compose and Supabase both name a project after its directory by default.
		if s.Kind == Compose && s.Project == "" {
			s.Project = dirNamed(s.Name, inUse, isProject)
		}
		s.EditorOpen = s.Project != "" && slices.ContainsFunc(open, func(cwd string) bool {
			return within(cwd, s.Project) || within(s.Project, cwd)
		})
	}
}

func within(dir, parent string) bool { return dir == parent || strings.HasPrefix(dir, parent+"/") }

// dirNamed finds the project directory called name among dirs and their
// parents. It returns "" unless exactly one matches: a wrong match would let
// "Stop all" reach another project's containers.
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
