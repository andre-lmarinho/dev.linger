package monitor

import (
	"bufio"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

type listener struct {
	address string
	port    uint16
	inode   string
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

func processStart(pid int) (uint64, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, err
	}
	_, start, err := parseStat(data)
	return start, err
}

// parseStat reads a /proc/<pid>/stat body: the parent process ID and the
// process start time in clock ticks, the fields after the comm name.
func parseStat(data []byte) (parent int, start uint64, err error) {
	end := strings.LastIndexByte(string(data), ')')
	if end < 0 {
		return 0, 0, errors.New("invalid process stat")
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) < 20 {
		return 0, 0, errors.New("invalid process stat")
	}
	if parent, err = strconv.Atoi(fields[1]); err != nil {
		return 0, 0, err
	}
	if start, err = strconv.ParseUint(fields[19], 10, 64); err != nil {
		return 0, 0, err
	}
	return parent, start, nil
}
