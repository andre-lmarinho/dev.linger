package monitor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeProc is a /proc tree that never reads the host.
type fakeProc struct {
	tb   testing.TB
	root string
}

func newProc(tb testing.TB) fakeProc {
	tb.Helper()
	p := fakeProc{tb, tb.TempDir()}
	p.write("net/tcp", "header\n")
	p.write("net/tcp6", "header\n")
	return p
}

func (p fakeProc) write(path, value string) {
	p.tb.Helper()
	path = filepath.Join(p.root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		p.tb.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0o644); err != nil {
		p.tb.Fatal(err)
	}
}

func (p fakeProc) link(target, path string) {
	p.tb.Helper()
	path = filepath.Join(p.root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		p.tb.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		p.tb.Fatal(err)
	}
}

// listen writes one table whose sockets have inodes 5000, 5001, …
func (p fakeProc) listen(table string, ports ...int) {
	p.tb.Helper()
	address := "0100007F"
	if table == "tcp6" {
		address = "00000000000000000000000001000000"
	}
	var b strings.Builder
	b.WriteString("header\n")
	for i, port := range ports {
		fmt.Fprintf(&b, "%d: %s:%04X 00000000:0000 0A 00000000:00000000 00:00000000 00000000 1000 0 %d\n", i, address, port, 5000+i)
	}
	p.write("net/"+table, b.String())
}

func (p fakeProc) process(pid, parent, start int, cwd, cmdline string, inodes ...int) {
	p.tb.Helper()
	base := fmt.Sprint(pid)
	p.write(base+"/stat", fmt.Sprintf("%d (a (b) c) S %d 1 1 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 %d 0", pid, parent, start))
	p.write(base+"/cmdline", strings.ReplaceAll(cmdline, " ", "\x00")+"\x00")
	p.link(cwd, base+"/cwd")
	for fd := 3; fd < 10; fd++ {
		p.link("/dev/null", fmt.Sprintf("%s/fd/%d", base, fd))
	}
	for i, inode := range inodes {
		p.link(fmt.Sprintf("socket:[%d]", inode), fmt.Sprintf("%s/fd/%d", base, 20+i))
	}
}

func mustScan(tb testing.TB, p fakeProc, containers []container) []Service {
	tb.Helper()
	services, err := scan(p.root, os.Getuid(), "/home/u", containers)
	if err != nil {
		tb.Fatal(err)
	}
	return services
}

// controlledProc is the workload documented in benchmarks/README.md; the two
// change together.
func controlledProc(tb testing.TB) fakeProc {
	tb.Helper()
	p := newProc(tb)
	ports := make([]int, 20)
	for i := range ports {
		ports[i] = 3000 + i
	}
	p.listen("tcp", ports...)
	inodes := map[int][]int{}
	for i := range 10 { // three recognized servers share ten listeners
		inodes[i%3] = append(inodes[i%3], 5000+i)
	}
	for i := 10; i < 15; i++ { // five listeners of unrecognized processes
		inodes[i] = []int{5000 + i}
	}
	inodes[20], inodes[21] = []int{5015}, []int{5015} // one shared listener
	for i := range 200 {
		cmdline := "unrecognized"
		if i < 3 || i == 20 || i == 21 {
			cmdline = "python3 -m http.server"
		}
		p.process(1000+i, 1, 1000+i, p.root, cmdline, inodes[i]...)
	}
	return p
}

func controlledContainers() []container {
	var containers []container
	for _, project := range []string{"alpha", "beta"} {
		for i := 1; i <= 3; i++ {
			id := fmt.Sprintf("%s-%d", project, i)
			containers = append(containers, container{ID: id, Names: []string{"/" + id}, Labels: map[string]string{"com.docker.compose.project": project}})
		}
	}
	return append(containers,
		container{ID: "standalone-a", Names: []string{"/standalone-a"}},
		container{ID: "standalone-b", Names: []string{"/standalone-b"}},
	)
}

func TestControlledWorkload(t *testing.T) {
	kinds := map[Kind]int{}
	ports := 0
	for _, s := range mustScan(t, controlledProc(t), controlledContainers()) {
		kinds[s.Kind]++
		ports += len(s.Ports)
	}
	if kinds[Server] != 3 || kinds[Listener] != 5 || kinds[Compose] != 2 || kinds[Container] != 2 {
		t.Errorf("services by kind: %v", kinds)
	}
	if ports != 15 {
		t.Errorf("got %d ports, want 15: the shared and unowned listeners must be left out", ports)
	}
}

func BenchmarkControlledWorkload(b *testing.B) {
	proc, containers := controlledProc(b), controlledContainers()
	b.ReportAllocs()
	for b.Loop() {
		mustScan(b, proc, containers)
	}
}
