package monitor

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const nextDev = "node /project/node_modules/next/dist/bin/next dev"

func TestScanMergesPortsOfOneProcess(t *testing.T) {
	proc := newProc(t)
	proc.listen("tcp", 3000, 3001)
	proc.listen("tcp6", 3000)
	proc.process(42, 1, 7, "/project", nextDev, 5000, 5001)
	got := mustScan(t, proc, nil)
	if len(got) != 1 || got[0].Name != "Next.js" || got[0].Kind != Server || got[0].PID != 42 || got[0].Project != "/project" || !slices.Equal(got[0].Ports, []uint16{3000, 3001}) {
		t.Fatalf("got %+v", got)
	}
}

func TestScanIgnoresConnectionsAndOtherUsers(t *testing.T) {
	proc := newProc(t)
	proc.write("net/tcp", "header\n0: 0100007F:0BB9 00000000:0000 01 00000000:00000000 00:00000000 00000000 1000 0 5000\n")
	proc.process(42, 1, 7, "/project", nextDev, 5000)
	if got := mustScan(t, proc, nil); len(got) != 0 {
		t.Errorf("an established connection was listed: %+v", got)
	}
	proc.listen("tcp", 3000)
	if got, err := scan(proc.root, os.Getuid()+1, "", nil); err != nil || len(got) != 0 {
		t.Errorf("another user's process was listed: %+v %v", got, err)
	}
}

func TestScanNeedsOneReadableTable(t *testing.T) {
	for _, table := range []string{"tcp", "tcp6"} {
		proc := newProc(t)
		if err := os.Remove(filepath.Join(proc.root, "net", table)); err != nil {
			t.Fatal(err)
		}
		if _, err := scan(proc.root, os.Getuid(), "", nil); err != nil {
			t.Errorf("without %s: %v", table, err)
		}
	}
	if _, err := scan(t.TempDir(), os.Getuid(), "", nil); err == nil {
		t.Error("no error when both tables are missing")
	}
	unreadable := t.TempDir()
	if err := os.MkdirAll(filepath.Join(unreadable, "net", "tcp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := scan(unreadable, os.Getuid(), "", nil); err == nil {
		t.Error("no error when the only table cannot be read")
	}
}

func TestWorkersTakeTheNameOfTheirServer(t *testing.T) {
	for _, tc := range []struct {
		name        string
		parentStart int
		cwd         string
		parent      int
		want        Kind
	}{
		{"worker", 1, "/project", 10, Server},
		{"different directory", 1, "/other", 10, Listener},
		{"parent PID was reused", 99, "/project", 10, Listener},
		{"distant ancestor", 1, "/project", 11, Listener},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proc := newProc(t)
			proc.listen("tcp", 3000)
			proc.process(10, 1, tc.parentStart, "/project", nextDev)
			proc.process(11, 10, 5, "/project", "sh")
			proc.process(12, tc.parent, 6, tc.cwd, "worker", 5000)
			got := mustScan(t, proc, nil)
			if len(got) != 1 || got[0].PID != 12 || got[0].Kind != tc.want {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestSharedSocketsBelongToNobody(t *testing.T) {
	proc := newProc(t)
	proc.listen("tcp", 3000, 4000)
	proc.process(11, 1, 1, "/project", "a", 5000, 5001)
	proc.process(12, 1, 1, "/project", "b", 5000)
	proc.process(13, 1, 1, "/project", "c", 5000)
	got := mustScan(t, proc, nil)
	if len(got) != 1 || got[0].PID != 11 || !slices.Equal(got[0].Ports, []uint16{4000}) {
		t.Fatalf("got %+v", got)
	}
}

func TestExecutableName(t *testing.T) {
	for args, want := range map[string]string{
		"/usr/bin/node\x00server.js":                         "node",
		"/opt/google/chrome/chrome --type=utility --lang=en": "chrome",
		"   ": "",
		"":    ".",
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
}
