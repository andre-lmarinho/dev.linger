package monitor

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// serveDocker answers on a Docker socket and returns its path.
func serveDocker(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "docker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	return socket
}

func TestContainersGroupByComposeProject(t *testing.T) {
	socket := serveDocker(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/containers/json" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`[
			{"Id":"a","Names":["/web"],"Labels":{"com.docker.compose.project":"demo","com.docker.compose.project.working_dir":"/w/demo"},"Ports":[
				{"IP":"0.0.0.0","PublicPort":3000,"Type":"tcp"},{"IP":"::","PublicPort":3000,"Type":"tcp"},{"PublicPort":53,"Type":"udp"},{"PrivatePort":80,"Type":"tcp"}]},
			{"Id":"b","Names":["/db"],"Labels":{"com.docker.compose.project":"demo"},"Ports":[{"PublicPort":5432,"Type":"tcp"}]},
			{"Id":"c","Names":["/independent"]},
			{"Id":"0123456789abcdef"}]`))
	})
	t.Setenv("DOCKER_HOST", "unix://"+socket)
	containers, err := listContainers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := mustScan(t, newProc(t), containers)
	want := []Service{
		{Name: "0123456789ab", Kind: Container, ContainerIDs: []string{"0123456789abcdef"}},
		{Name: "demo", Kind: Compose, Project: "/w/demo", Ports: []uint16{3000, 5432}, ContainerIDs: []string{"a", "b"}},
		{Name: "independent", Kind: Container, ContainerIDs: []string{"c"}},
	}
	if !slices.EqualFunc(got, want, func(a, b Service) bool {
		return a.Name == b.Name && a.Kind == b.Kind && a.Project == b.Project && slices.Equal(a.Ports, b.Ports) && slices.Equal(a.ContainerIDs, b.ContainerIDs)
	}) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestDockerSocketSelection(t *testing.T) {
	socket := serveDocker(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`[{"Id":"a"}]`)) })
	for _, tc := range []struct {
		name, host, runtime string
		reached             bool
	}{
		{"DOCKER_HOST", "unix://" + socket, "", true},
		{"rootless", "", filepath.Dir(socket), true},
		{"remote host", "tcp://127.0.0.1:2375", filepath.Dir(socket), false},
		{"missing socket", "unix://" + socket + ".missing", filepath.Dir(socket), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DOCKER_HOST", tc.host)
			t.Setenv("XDG_RUNTIME_DIR", tc.runtime)
			containers, err := listContainers(context.Background())
			if (err == nil) != tc.reached || (len(containers) == 1) != tc.reached {
				t.Fatalf("got %v, %v", containers, err)
			}
		})
	}
}

func TestContainerProcessesAreNotListedTwice(t *testing.T) {
	id := strings.Repeat("a", 64)
	for cgroup, contained := range map[string]bool{
		"0::/system.slice/docker-" + id + ".scope": true,
		"1:name=systemd:/docker/" + id:             true,
		"0::/user.slice/x\n1:name=y:/docker/" + id: true,
		"0::/system.slice/docker-not-an-id.scope":  false,
	} {
		proc := newProc(t)
		proc.listen("tcp", 3000)
		proc.process(42, 1, 7, "/project", nextDev, 5000)
		proc.write("42/cgroup", cgroup+"\n")
		got := mustScan(t, proc, []container{{ID: id, Names: []string{"/web"}}})
		if (len(got) == 1) != contained {
			t.Errorf("%q: got %+v", cgroup, got)
		}
	}
}
