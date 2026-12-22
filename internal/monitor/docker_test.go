package monitor

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func TestDockerGroups(t *testing.T) {
	a := container{ID: "a", Names: []string{"/web"}, Labels: map[string]string{"com.docker.compose.project": "demo"}}
	b := container{ID: "b", Names: []string{"/db"}, Labels: map[string]string{"com.docker.compose.project": "demo"}}
	c := container{ID: "c", Names: []string{"/independent"}}
	a.Ports = append(a.Ports, struct {
		IP         string `json:"IP"`
		PublicPort uint16 `json:"PublicPort"`
		Type       string `json:"Type"`
	}{"127.0.0.1", 3000, "tcp"})
	got := collect(nil, nil, []container{a, b, c})
	if len(got) != 2 || got[0].Name != "demo" || len(got[0].Members) != 2 || got[0].Members[0].ContainerID != "a" || got[0].Members[0].Name != "web" || len(got[0].Members[0].Endpoints) != 1 || got[0].Members[1].ContainerID != "b" || got[0].Members[1].Name != "db" || got[1].ContainerID != "c" || got[1].Name != "independent" {
		t.Fatalf("unexpected containers: %#v", got)
	}
	if got := collect(nil, nil, nil); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestDockerCgroupDeduplication(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, line := range []string{"0::/system.slice/docker-" + id + ".scope", "1:name=systemd:/docker/" + id} {
		if got := dockerCgroupID(line); got != id {
			t.Fatalf("%q: %q", line, got)
		}
	}
	if got := dockerCgroupID("0::/system.slice/docker-not-an-id.scope"); got != "" {
		t.Fatal(got)
	}
	listeners := []listener{{"127.0.0.1", 3000, "a"}, {"127.0.0.1", 3000, "b"}}
	owners := map[string]Service{"a": {PID: 1, Name: "Next.js", ContainerID: id}, "b": {PID: 2, Name: "Next.js"}}
	got := collect(listeners, owners, []container{{ID: id, Names: []string{"/web"}}})
	if len(got) != 2 || got[0].PID != 2 || got[1].Name != "web" {
		t.Fatalf("unexpected services: %#v", got)
	}
}

func TestDockerUnixSockets(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(dir, "docker.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			http.Error(w, "unexpected request", http.StatusNotFound)
			return
		}
		switch r.URL.Path {
		case "/containers/json":
			fmt.Fprint(w, `[{"Id":"abc","Names":["/web"],"Labels":{"com.docker.compose.project":"demo"},"Ports":[{"IP":"127.0.0.1","PublicPort":3000,"Type":"tcp"}]}]`)
		default:
			http.Error(w, "unexpected request", http.StatusNotFound)
		}
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	t.Setenv("DOCKER_HOST", "unix://"+socket)
	if got := docker(context.Background()); len(got) != 1 || got[0].ID != "abc" || len(got[0].Ports) != 1 {
		t.Fatalf("DOCKER_HOST: %#v", got)
	}
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("XDG_RUNTIME_DIR", dir)
	if got := docker(context.Background()); len(got) != 1 || got[0].ID != "abc" {
		t.Fatalf("rootless: %#v", got)
	}
	t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:2375")
	if got := docker(context.Background()); len(got) != 0 {
		t.Fatalf("remote host accepted: %#v", got)
	}
}

func TestDockerUnavailable(t *testing.T) {
	if got := dockerAt(context.Background(), filepath.Join(t.TempDir(), "missing.sock")); len(got) != 0 {
		t.Fatal(got)
	}
}
