package monitor

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// dockerShortIDLen is Docker's short image ID convention: the first 12 hex
// characters, used as a display name when a container has no readable name.
const dockerShortIDLen = 12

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

type listener struct {
	address string
	port    uint16
	inode   string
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

// Chromium and Electron rewrite their argv into one space-separated argument.
func executableName(args []string) string {
	if len(args) == 0 {
		return ""
	}
	first := args[0]
	if len(args) == 1 && strings.ContainsRune(first, ' ') {
		if _, err := os.Stat(first); err != nil {
			fields := strings.Fields(first)
			if len(fields) == 0 {
				return ""
			}
			first = fields[0]
		}
	}
	return filepath.Base(first)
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

func readListeners(proc string) ([]listener, error) {
	var result []listener
	var firstErr error
	readable := false
	for _, name := range []string{"tcp", "tcp6"} {
		f, err := os.Open(filepath.Join(proc, "net", name))
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		s := bufio.NewScanner(f)
		for s.Scan() {
			fields := strings.Fields(s.Text())
			if len(fields) < 10 || fields[3] != "0A" {
				continue
			}
			addressHex, portHex, ok := strings.Cut(fields[1], ":")
			if !ok {
				continue
			}
			port, err := strconv.ParseUint(portHex, 16, 16)
			if err != nil {
				continue
			}
			address := decodeAddress(addressHex)
			if address == "" {
				continue
			}
			result = append(result, listener{address, uint16(port), fields[9]})
		}
		if err := s.Err(); err != nil {
			if firstErr == nil {
				firstErr = err
			}
		} else {
			readable = true
		}
		f.Close()
	}
	if !readable && len(result) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return result, nil
}

func decodeAddress(hex string) string {
	if len(hex) != 8 && len(hex) != 32 {
		return ""
	}
	b := make([]byte, len(hex)/2)
	for i := range b {
		v, err := strconv.ParseUint(hex[i*2:i*2+2], 16, 8)
		if err != nil {
			return ""
		}
		b[i] = byte(v)
	}
	for i := 0; i < len(b); i += 4 {
		b[i], b[i+3] = b[i+3], b[i]
		b[i+1], b[i+2] = b[i+2], b[i+1]
	}
	return net.IP(b).String()
}

type process struct {
	pid, parent int
	start       uint64
	cwd         string
	args        []string
}

func processOwners(proc string, uid int, listeners []listener) map[string]Service {
	processes := readProcesses(proc, uid)
	return associateSockets(proc, processes, listeners)
}

func readProcesses(proc string, uid int) map[int]process {
	processes := map[int]process{}
	entries, _ := os.ReadDir(proc)
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || !e.IsDir() {
			continue
		}
		base := filepath.Join(proc, e.Name())
		info, err := os.Stat(base)
		if err != nil {
			continue
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || int(stat.Uid) != uid {
			continue
		}
		data, err := os.ReadFile(filepath.Join(base, "stat"))
		if err != nil {
			continue
		}
		parent, start, err := parseStat(data)
		if err != nil {
			continue
		}
		cmd, err := os.ReadFile(filepath.Join(base, "cmdline"))
		if err != nil {
			continue
		}
		cwd, _ := os.Readlink(filepath.Join(base, "cwd"))
		processes[pid] = process{pid: pid, parent: parent, start: start, cwd: cwd, args: strings.Split(strings.TrimRight(string(cmd), "\x00"), "\x00")}
	}
	return processes
}

func associateSockets(proc string, processes map[int]process, listeners []listener) map[string]Service {
	inodes := make(map[string]bool, len(listeners))
	for _, listener := range listeners {
		inodes[listener.inode] = true
	}
	type association struct {
		pid        int
		service    Service
		recognized bool
		shared     bool
	}
	sockets := map[string]association{}
	for pid, p := range processes {
		var service Service
		var ok, initialized bool
		base := filepath.Join(proc, strconv.Itoa(pid))
		fds, err := os.ReadDir(filepath.Join(base, "fd"))
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(base, "fd", fd.Name()))
			if err != nil || !strings.HasPrefix(target, "socket:[") || !strings.HasSuffix(target, "]") {
				continue
			}
			inode := strings.TrimSuffix(strings.TrimPrefix(target, "socket:["), "]")
			if !inodes[inode] {
				continue
			}
			if !initialized {
				name, evidence, recognizedProcess := recognized(p, processes)
				if !recognizedProcess {
					name = executableName(p.args)
					evidence = p
				}
				ok = true
				service = Service{Name: name, Known: recognizedProcess, PID: p.pid, Project: evidence.cwd, start: p.start}
				if data, err := os.ReadFile(filepath.Join(base, "cgroup")); ok && err == nil {
					service.ContainerID = dockerCgroupID(string(data))
				}
				initialized = true
			}
			existing, exists := sockets[inode]
			if exists && existing.pid != pid {
				existing.shared = true
				sockets[inode] = existing
			} else if !exists {
				sockets[inode] = association{pid: pid, service: service, recognized: ok}
			}
		}
	}
	owners := map[string]Service{}
	for inode, socket := range sockets {
		if socket.recognized && !socket.shared {
			owners[inode] = socket.service
		}
	}
	return owners
}

func dockerCgroupID(cgroup string) string {
	for _, line := range strings.Split(cgroup, "\n") {
		fields := strings.SplitN(line, ":", 3)
		if len(fields) != 3 {
			continue
		}
		parts := strings.Split(fields[2], "/")
		for i, part := range parts {
			id := ""
			if strings.HasPrefix(part, "docker-") && strings.HasSuffix(part, ".scope") {
				id = strings.TrimSuffix(strings.TrimPrefix(part, "docker-"), ".scope")
			}
			if i > 0 && parts[i-1] == "docker" {
				id = part
			}
			if len(id) != 64 {
				continue
			}
			valid := true
			for _, c := range id {
				if !strings.ContainsRune("0123456789abcdef", c) {
					valid = false
					break
				}
			}
			if valid {
				return id
			}
		}
	}
	return ""
}

func recognized(p process, processes map[int]process) (string, process, bool) {
	if name := catalog(p.args, p.cwd); name != "" {
		return name, p, true
	}
	parent, ok := processes[p.parent]
	if !ok || parent.pid == p.pid || parent.start > p.start || p.cwd == "" || p.cwd != parent.cwd {
		return "", process{}, false
	}
	if name := catalog(parent.args, parent.cwd); name != "" {
		return name, parent, true
	}
	return "", process{}, false
}

type container struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	Labels map[string]string `json:"Labels"`
	Ports  []struct {
		IP         string `json:"IP"`
		PublicPort uint16 `json:"PublicPort"`
		Type       string `json:"Type"`
	} `json:"Ports"`
}

func docker(ctx context.Context) []container {
	socket, ok := dockerSocket()
	if !ok {
		return nil
	}
	return dockerAt(ctx, socket)
}

func dockerSocket() (string, bool) {
	if host := os.Getenv("DOCKER_HOST"); host != "" {
		if !strings.HasPrefix(host, "unix:///") {
			return "", false
		}
		return strings.TrimPrefix(host, "unix://"), true
	}
	if runtime := os.Getenv("XDG_RUNTIME_DIR"); runtime != "" {
		path := filepath.Join(runtime, "docker.sock")
		if info, err := os.Stat(path); err == nil && info.Mode()&os.ModeSocket != 0 {
			return path, true
		}
	}
	return "/var/run/docker.sock", true
}

func dockerAt(ctx context.Context, socket string) []container {
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	req, err := http.NewRequestWithContext(ctx, "GET", "http://docker/containers/json", nil)
	if err != nil {
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var result []container
	if json.NewDecoder(resp.Body).Decode(&result) != nil {
		return nil
	}
	return result
}
