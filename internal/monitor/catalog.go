package monitor

import (
	"path/filepath"
	"slices"
	"strings"
)

type signature struct {
	name        string
	executables []string // argv[0] patterns of the interpreter
	entrypoint  string   // suffix of the script path
	arguments   []string // exact arguments before the command
	commands    []string // commands that serve; empty accepts anything
	// defaultCommand accepts a command line without a command.
	defaultCommand bool
	// requireValue needs a first argument that is not an option.
	requireValue bool
}

var (
	node   = []string{"node", "nodejs"}
	python = []string{"python", "python3", "python3.*"}
)

var developmentEntrypoints = []signature{
	{entrypoint: "/node_modules/next/dist/bin/next", name: "Next.js", executables: node, commands: []string{"dev"}},
	{entrypoint: "/node_modules/astro/astro.js", name: "Astro", executables: node, commands: []string{"dev"}},
	{entrypoint: "/node_modules/astro/bin/astro.mjs", name: "Astro", executables: node, commands: []string{"dev"}},
	{entrypoint: "/node_modules/vite/bin/vite.js", name: "Vite", executables: node, commands: []string{"dev", "serve"}, defaultCommand: true},
	{entrypoint: "/node_modules/nuxt/bin/nuxt.mjs", name: "Nuxt", executables: node, commands: []string{"dev"}},
	{entrypoint: "/node_modules/nuxi/bin/nuxi.mjs", name: "Nuxt", executables: node, commands: []string{"dev"}},
	{entrypoint: "/node_modules/@nuxt/cli/bin/nuxi.mjs", name: "Nuxt", executables: node, commands: []string{"dev"}},
	{entrypoint: "/node_modules/@angular/cli/bin/ng.js", name: "Angular", executables: node, commands: []string{"serve"}},
	{entrypoint: "/node_modules/@nestjs/cli/bin/nest.js", name: "NestJS", executables: node, commands: []string{"start"}},
	{entrypoint: "/node_modules/@remix-run/dev/dist/cli.js", name: "Remix", executables: node, commands: []string{"dev"}},
	{entrypoint: "/node_modules/storybook/dist/bin/dispatcher.js", name: "Storybook", executables: node, commands: []string{"dev"}},
	{entrypoint: "/node_modules/@storybook/cli/dist/bin/index.js", name: "Storybook", executables: node, commands: []string{"dev"}},
	{entrypoint: "/node_modules/expo/bin/cli", name: "Expo", executables: node, commands: []string{"start"}},
	{name: "Python HTTP server", executables: python, arguments: []string{"-m", "http.server"}},
	{name: "Django", executables: python, arguments: []string{"-m", "django", "runserver"}},
	{entrypoint: "/manage.py", name: "Django", executables: python, commands: []string{"runserver"}},
	{name: "Flask", executables: python, arguments: []string{"-m", "flask"}, commands: []string{"run"}},
	{entrypoint: "/bin/flask", name: "Flask", executables: python, commands: []string{"run"}},
	{name: "Uvicorn", executables: python, arguments: []string{"-m", "uvicorn"}, requireValue: true},
	{entrypoint: "/bin/uvicorn", name: "Uvicorn", executables: python, requireValue: true},
	{name: "Gunicorn", executables: python, arguments: []string{"-m", "gunicorn"}, requireValue: true},
	{entrypoint: "/bin/gunicorn", name: "Gunicorn", executables: python, requireValue: true},
	{name: "PHP server", executables: []string{"php"}, arguments: []string{"-S"}, requireValue: true},
}

// catalog names the development server a command line starts, or returns "".
func catalog(args []string, cwd string) string {
	if len(args) == 0 || cwd == "" {
		return ""
	}
	// Every signature looks at args[0] or args[1], so each is resolved once.
	var paths [2]string
	path := func(i int) string {
		if paths[i] == "" {
			paths[i] = resolve(args[i], cwd)
		}
		return paths[i]
	}
	for _, s := range developmentEntrypoints {
		next := 0
		if s.runsOn(args[0]) {
			next = 1
		} else if s.entrypoint == "" {
			continue
		}
		if s.entrypoint != "" {
			if next == len(args) || !strings.HasSuffix(path(next), s.entrypoint) {
				continue
			}
			next++
		}
		rest := args[next:]
		if len(rest) < len(s.arguments) || !slices.Equal(rest[:len(s.arguments)], s.arguments) {
			continue
		}
		if s.serves(rest[len(s.arguments):]) {
			return s.name
		}
	}
	return ""
}

func (s signature) runsOn(executable string) bool {
	return slices.ContainsFunc(s.executables, func(pattern string) bool {
		matched, _ := filepath.Match(pattern, filepath.Base(executable))
		return matched
	})
}

// serves reports whether args, what follows the entrypoint, start the server
// rather than a build, a test run or a help page.
func (s signature) serves(args []string) bool {
	options := args
	if end := slices.Index(args, "--"); end >= 0 {
		options = args[:end]
	}
	if slices.Contains(options, "--help") || slices.Contains(options, "--version") {
		return false
	}
	hasValue := len(args) > 0 && !strings.HasPrefix(args[0], "-")
	switch {
	case s.requireValue:
		return hasValue && args[0] != ""
	case len(s.commands) == 0:
		return true
	case !hasValue:
		return s.defaultCommand
	}
	return slices.Contains(s.commands, args[0])
}

func resolve(path, cwd string) string {
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}
