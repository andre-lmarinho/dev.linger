package monitor

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

const procRoot = "/proc"

type listener struct {
	port  uint16
	inode string
}

type process struct {
	parent int
	start  uint64
	cwd    string
	args   []string
}

// processServices returns one service per process that owns listeners, leaving
// out processes that run inside one of the containers.
func processServices(proc string, processes map[int]process, listeners []listener, containers []container) []Service {
	owners := socketOwners(proc, processes, listeners)
	ports := map[int][]uint16{}
	for _, l := range listeners {
		if pid, ok := owners[l.inode]; ok {
			ports[pid] = addPort(ports[pid], l.port)
		}
	}
	var services []Service
	for pid, ports := range ports {
		cgroup, _ := os.ReadFile(filepath.Join(proc, strconv.Itoa(pid), "cgroup"))
		if slices.ContainsFunc(containers, func(c container) bool { return inContainer(string(cgroup), c.ID) }) {
			continue
		}
		p := processes[pid]
		s := Service{Name: executableName(p.args), Project: p.cwd, Ports: ports, PID: pid, start: p.start}
		if name := developmentServer(p, processes); name != "" {
			s.Name, s.Kind = name, Server
		}
		services = append(services, s)
	}
	return services
}

// developmentServer names the server p runs, either itself or as a worker its
// direct parent started in the same directory.
func developmentServer(p process, processes map[int]process) string {
	if name := catalog(p.args, p.cwd); name != "" {
		return name
	}
	parent, ok := processes[p.parent]
	// A parent younger than its child is a reused PID.
	if !ok || parent.start > p.start || parent.cwd != p.cwd {
		return ""
	}
	return catalog(parent.args, parent.cwd)
}

// readListeners fails only when neither the IPv4 nor the IPv6 table is
// readable: a kernel without IPv6 has just one.
func readListeners(proc string) ([]listener, error) {
	ipv4, err4 := readListenerTable(filepath.Join(proc, "net", "tcp"))
	ipv6, err6 := readListenerTable(filepath.Join(proc, "net", "tcp6"))
	if err4 != nil && err6 != nil {
		return nil, err4
	}
	return append(ipv4, ipv6...), nil
}

func readListenerTable(path string) ([]listener, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const stateListen = "0A"
	var listeners []listener
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		fields := strings.Fields(lines.Text())
		if len(fields) < 10 || fields[3] != stateListen {
			continue
		}
		_, portHex, _ := strings.Cut(fields[1], ":")
		port, err := strconv.ParseUint(portHex, 16, 16)
		if err != nil {
			continue
		}
		listeners = append(listeners, listener{port: uint16(port), inode: fields[9]})
	}
	return listeners, lines.Err()
}

// readProcesses returns the processes of one user. Processes that exit while
// being read are left out.
func readProcesses(proc string, uid int) map[int]process {
	processes := map[int]process{}
	entries, _ := os.ReadDir(proc)
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		base := filepath.Join(proc, e.Name())
		info, err := os.Stat(base)
		if err != nil || int(info.Sys().(*syscall.Stat_t).Uid) != uid {
			continue
		}
		parent, start, err := readStat(proc, pid)
		if err != nil {
			continue
		}
		cmd, err := os.ReadFile(filepath.Join(base, "cmdline"))
		if err != nil {
			continue
		}
		cwd, _ := os.Readlink(filepath.Join(base, "cwd"))
		processes[pid] = process{parent: parent, start: start, cwd: cwd, args: strings.Split(strings.TrimRight(string(cmd), "\x00"), "\x00")}
	}
	return processes
}

// readStat returns the parent PID and the start time in clock ticks.
func readStat(proc string, pid int) (parent int, start uint64, err error) {
	data, err := os.ReadFile(filepath.Join(proc, strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, 0, err
	}
	// The process name may itself contain spaces and parentheses.
	fields := strings.Fields(string(data[strings.LastIndexByte(string(data), ')')+1:]))
	if len(fields) < 20 {
		return 0, 0, errors.New("invalid process stat")
	}
	parent, parentErr := strconv.Atoi(fields[1])
	start, startErr := strconv.ParseUint(fields[19], 10, 64)
	return parent, start, errors.Join(parentErr, startErr)
}

// socketOwners maps listener inodes to the process holding them. Sockets held
// by several processes are left out: stopping one would not free the port.
func socketOwners(proc string, processes map[int]process, listeners []listener) map[string]int {
	listening := make(map[string]bool, len(listeners))
	for _, l := range listeners {
		listening[l.inode] = true
	}
	owners := map[string]int{}
	shared := map[string]bool{}
	for pid := range processes {
		fds := filepath.Join(proc, strconv.Itoa(pid), "fd")
		entries, _ := os.ReadDir(fds)
		for _, fd := range entries {
			target, _ := os.Readlink(filepath.Join(fds, fd.Name()))
			inode, ok := strings.CutPrefix(target, "socket:[")
			if !ok {
				continue
			}
			inode = strings.TrimSuffix(inode, "]")
			if !listening[inode] {
				continue
			}
			if owner, owned := owners[inode]; owned && owner != pid {
				shared[inode] = true
			}
			owners[inode] = pid
		}
	}
	for inode := range shared {
		delete(owners, inode)
	}
	return owners
}

// executableName reads the name from argv[0]. Chromium and Electron rewrite
// their argv into one space-separated argument.
func executableName(args []string) string {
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

func terminate(pid int, start uint64) error {
	_, current, err := readStat(procRoot, pid)
	if err != nil {
		return err
	}
	if current != start {
		return errors.New("tracked process no longer matches PID")
	}
	return syscall.Kill(pid, syscall.SIGTERM)
}
