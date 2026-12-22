package monitor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadListeners(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "net"), 0755); err != nil {
		t.Fatal(err)
	}
	data := "  sl local_address rem_address st tx_queue rx_queue tr tm->when retrnsmt uid timeout inode\n  0: 0100007F:0BB8 00000000:0000 0A 00000000:00000000 00:00000000 00000000 1000 0 12345\n  1: 0100007F:0BB9 00000000:0000 01 00000000:00000000 00:00000000 00000000 1000 0 12346\n"
	if err := os.WriteFile(filepath.Join(dir, "net", "tcp"), []byte(data), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := readListeners(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].address != "127.0.0.1" || got[0].port != 3000 || got[0].inode != "12345" {
		t.Fatalf("unexpected listeners: %#v", got)
	}
}

func TestReadListenersWithMissingTable(t *testing.T) {
	for _, table := range []string{"tcp", "tcp6"} {
		t.Run(table, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "net"), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "net", table), []byte("header\n"), 0644); err != nil {
				t.Fatal(err)
			}
			listeners, err := readListeners(dir)
			if err != nil || len(listeners) != 0 {
				t.Fatalf("empty readable table: listeners=%v err=%v", listeners, err)
			}
		})
	}
	if _, err := readListeners(t.TempDir()); err == nil {
		t.Fatal("expected an error when both tables are unavailable")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "net", "tcp"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := readListeners(dir); err == nil {
		t.Fatal("expected an error when the readable table cannot be scanned")
	}
}

func TestDecodeIPv6(t *testing.T) {
	if got := decodeAddress("00000000000000000000000001000000"); got != "::1" {
		t.Fatal(got)
	}
}

func TestRecognitionRejectsReusedAndCyclicAncestors(t *testing.T) {
	child := process{pid: 11, parent: 10, start: 10}
	parent := process{pid: 10, start: 11, cwd: "/project", args: []string{"node", "/project/node_modules/next/dist/bin/next", "dev"}}
	if _, _, ok := recognized(child, map[int]process{10: parent}); ok {
		t.Fatal("accepted newer parent")
	}
	child.parent = 11
	if _, _, ok := recognized(child, map[int]process{11: child}); ok {
		t.Fatal("accepted cycle")
	}
}

func TestRecognitionRequiresDirectParentAndSameDirectory(t *testing.T) {
	parent := process{pid: 10, start: 1, cwd: "/project", args: []string{"node", "/project/node_modules/next/dist/bin/next", "dev"}}
	child := process{pid: 11, parent: 10, start: 2, cwd: "/other"}
	if _, _, ok := recognized(child, map[int]process{10: parent}); ok {
		t.Fatal("accepted a child in a different directory")
	}
	child.cwd = "/project"
	grandchild := process{pid: 12, parent: 11, start: 3, cwd: "/project"}
	if _, _, ok := recognized(grandchild, map[int]process{10: parent, 11: child}); ok {
		t.Fatal("accepted a distant ancestor")
	}
}

func TestAncestorAndListeners(t *testing.T) {
	parent := process{pid: 10, cwd: "/project", args: []string{"node", "/project/node_modules/next/dist/bin/next", "dev"}}
	child := process{pid: 11, parent: 10, cwd: "/project"}
	name, evidence, ok := recognized(child, map[int]process{10: parent, 11: child})
	if !ok || name != "Next.js" || evidence.pid != 10 {
		t.Fatalf("not recognized: %q %#v", name, evidence)
	}
	service := Service{Name: name, PID: child.pid, Project: evidence.cwd}
	listeners := []listener{{"127.0.0.1", 3000, "a"}, {"::1", 3000, "b"}, {"127.0.0.1", 3000, "c"}, {"127.0.0.1", 80, "unknown"}}
	got := collect(listeners, map[string]Service{"a": service, "b": service, "c": service}, nil)
	if len(got) != 1 || len(got[0].Endpoints) != 2 {
		t.Fatalf("unexpected services: %#v", got)
	}
}

func TestExecutableName(t *testing.T) {
	for args, want := range map[string]string{
		"/usr/bin/node\x00server.js":                         "node",
		"/opt/google/chrome/chrome --type=utility --lang=en": "chrome",
	} {
		if got := executableName(strings.Split(args, "\x00")); got != want {
			t.Errorf("%q: got %q, want %q", args, got, want)
		}
	}
	app := filepath.Join(t.TempDir(), "My App")
	if err := os.WriteFile(app, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := executableName([]string{app}); got != "My App" {
		t.Errorf("existing path with a space: got %q", got)
	}
	if executableName([]string{"   "}) != "" {
		t.Error("a title of only spaces must give no name")
	}
	if executableName(nil) != "" {
		t.Error("no arguments must give no name")
	}
}

func TestDescendantSocketOwnersRemainSeparate(t *testing.T) {
	proc := t.TempDir()
	for _, p := range []struct {
		pid, parent      int
		name, cmd, inode string
	}{
		{10, 1, "node", "node\x00/project/node_modules/next/dist/bin/next\x00dev\x00", ""},
		{11, 10, "worker-a", "worker-a\x00", "111"},
		{12, 10, "worker-b", "worker-b\x00", "222"},
		{13, 1, "other", "other\x00", "333"},
	} {
		base := filepath.Join(proc, fmt.Sprint(p.pid))
		if err := os.MkdirAll(filepath.Join(base, "fd"), 0755); err != nil {
			t.Fatal(err)
		}
		stat := fmt.Sprintf("%d (%s) S %d 1 1 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 %d 0", p.pid, p.name, p.parent, p.pid)
		for name, value := range map[string]string{"stat": stat, "cmdline": p.cmd} {
			if err := os.WriteFile(filepath.Join(base, name), []byte(value), 0644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink("/project", filepath.Join(base, "cwd")); err != nil {
			t.Fatal(err)
		}
		if p.inode != "" {
			if err := os.Symlink("socket:["+p.inode+"]", filepath.Join(base, "fd", "3")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("socket:[shared]", filepath.Join(base, "fd", "4")); err != nil {
				t.Fatal(err)
			}
		}
	}
	listeners := []listener{{inode: "111"}, {inode: "222"}, {inode: "333"}, {inode: "shared"}}
	owners := processOwners(proc, os.Getuid(), listeners)
	if owners["111"].PID != 11 || owners["222"].PID != 12 {
		t.Fatalf("wrong owners: %#v", owners)
	}
	if _, ok := owners["shared"]; ok {
		t.Fatalf("shared socket attributed to an arbitrary owner: %#v", owners["shared"])
	}
	if owners["333"].PID != 13 || owners["333"].Name != "other" {
		t.Fatalf("unrecognized listener not shown: %#v", owners["333"])
	}
	got := collect([]listener{{"127.0.0.1", 3000, "111"}, {"::1", 3000, "111"}, {"127.0.0.1", 4000, "222"}}, owners, nil)
	if len(got) != 2 || got[0].PID != 11 || len(got[0].Endpoints) != 2 || got[1].PID != 12 {
		t.Fatalf("incorrect grouping: %#v", got)
	}
}

func TestProcessOwnerFixture(t *testing.T) {
	proc := t.TempDir()
	base := filepath.Join(proc, "42")
	if err := os.MkdirAll(filepath.Join(base, "fd"), 0755); err != nil {
		t.Fatal(err)
	}
	stat := "42 (node) S 1 42 42 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 1234 0"
	for name, value := range map[string]string{"stat": stat, "cmdline": "node\x00/project/node_modules/next/dist/bin/next\x00dev\x00"} {
		if err := os.WriteFile(filepath.Join(base, name), []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/project", filepath.Join(base, "cwd")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("socket:[123]", filepath.Join(base, "fd", "3")); err != nil {
		t.Fatal(err)
	}
	listeners := []listener{{"127.0.0.1", 3000, "123"}}
	if got := collect(listeners, processOwners(proc, os.Getuid(), listeners), nil); len(got) != 1 || got[0].PID != 42 {
		t.Fatalf("unexpected services: %#v", got)
	}
	if got := collect(listeners, processOwners(proc, os.Getuid()+1, listeners), nil); len(got) != 0 {
		t.Fatalf("wrong owner accepted: %#v", got)
	}
}
