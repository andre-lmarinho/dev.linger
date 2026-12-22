package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type container struct {
	ID     string `json:"Id"`
	Names  []string
	Labels map[string]string
	Ports  []struct {
		PublicPort uint16
		Type       string
	}
}

func (c container) name() string {
	if len(c.Names) > 0 {
		return strings.TrimPrefix(c.Names[0], "/")
	}
	const shortIDLen = 12 // Docker's own convention
	return c.ID[:min(shortIDLen, len(c.ID))]
}

// containerServices returns one service per Compose project and one per
// container outside any project.
func containerServices(containers []container) []Service {
	var services []Service
	projects := map[string]int{}
	for _, c := range containers {
		project := c.Labels["com.docker.compose.project"]
		i, found := projects[project]
		if !found {
			i = len(services)
			s := Service{Name: c.name(), Kind: Container, Project: c.Labels["com.docker.compose.project.working_dir"]}
			if project != "" {
				s.Name, s.Kind = project, Compose
				projects[project] = i
			}
			services = append(services, s)
		}
		services[i].ContainerIDs = append(services[i].ContainerIDs, c.ID)
		for _, p := range c.Ports {
			if p.Type == "tcp" && p.PublicPort != 0 {
				services[i].Ports = addPort(services[i].Ports, p.PublicPort)
			}
		}
	}
	return services
}

// inContainer reports whether a /proc/<pid>/cgroup file places its process in
// the container: under docker-<id>.scope with the systemd cgroup driver, under
// docker/<id> with cgroupfs.
func inContainer(cgroup, id string) bool {
	return strings.Contains(cgroup, "/docker-"+id+".scope") || strings.Contains(cgroup, "/docker/"+id)
}

func dockerSocket() (string, error) {
	if host := os.Getenv("DOCKER_HOST"); host != "" {
		path, ok := strings.CutPrefix(host, "unix://")
		if !ok || !filepath.IsAbs(path) {
			return "", errors.New("Docker host is not a local Unix socket")
		}
		return path, nil
	}
	if runtime := os.Getenv("XDG_RUNTIME_DIR"); runtime != "" {
		rootless := filepath.Join(runtime, "docker.sock")
		if info, err := os.Stat(rootless); err == nil && info.Mode()&os.ModeSocket != 0 {
			return rootless, nil
		}
	}
	return "/var/run/docker.sock", nil
}

func dockerRequest(ctx context.Context, method, path string) (*http.Response, error) {
	socket, err := dockerSocket()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, nil)
	if err != nil {
		return nil, err
	}
	client := http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", socket)
		},
	}}
	return client.Do(req)
}

func listContainers(ctx context.Context) ([]container, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	resp, err := dockerRequest(ctx, http.MethodGet, "/containers/json")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Docker list returned %s", resp.Status)
	}
	var containers []container
	if err := json.NewDecoder(resp.Body).Decode(&containers); err != nil {
		return nil, err
	}
	return containers, nil
}

func stopContainers(ctx context.Context, ids []string) error {
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Go(func() {
			if err := stopContainer(ctx, id); err != nil {
				errs[i] = fmt.Errorf("stop container %s: %w", id, err)
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

func stopContainer(ctx context.Context, id string) error {
	// t=-1 waits for the container instead of killing it after a timeout.
	resp, err := dockerRequest(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/stop?t=-1")
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotModified {
		return fmt.Errorf("Docker stop returned %s", resp.Status)
	}
	return nil
}
