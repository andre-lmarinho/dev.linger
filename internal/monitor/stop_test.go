package monitor

import (
	"context"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestStopProcessChecksIdentityAndSendsTerm(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	t.Cleanup(func() { cmd.Process.Kill(); <-exited })
	_, start, err := readStat(procRoot, cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := Stop(context.Background(), Service{PID: cmd.Process.Pid, start: start + 1}); err == nil {
		t.Fatal("accepted mismatched process identity")
	}
	if err := Stop(context.Background(), Service{PID: cmd.Process.Pid, start: start}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("process did not exit")
	}
	if got := cmd.ProcessState.Sys().(syscall.WaitStatus).Signal(); got != syscall.SIGTERM {
		t.Fatalf("process exited by %v, want SIGTERM", got)
	}
}

func TestStopWaitsForEveryContainerWithoutKilling(t *testing.T) {
	requests := make(chan string, 3)
	socket := serveDocker(t, func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Method + " " + r.URL.RequestURI()
		if strings.Contains(r.URL.Path, "broken") {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	t.Setenv("DOCKER_HOST", "unix://"+socket)
	err := Stop(context.Background(), Service{Kind: Compose, ContainerIDs: []string{"web", "broken", "db"}})
	if err == nil || !strings.Contains(err.Error(), "stop container broken") || strings.Contains(err.Error(), "web") {
		t.Errorf("the error must name only the container that failed: %v", err)
	}
	close(requests)
	got := slices.Sorted(func(yield func(string) bool) {
		for r := range requests {
			if !yield(r) {
				return
			}
		}
	})
	want := []string{"POST /containers/broken/stop?t=-1", "POST /containers/db/stop?t=-1", "POST /containers/web/stop?t=-1"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
