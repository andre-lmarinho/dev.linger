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

// dockerShortIDLen is Docker's short image ID convention: the first 12 hex
// characters, used as a display name when a container has no readable name.
const dockerShortIDLen = 12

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

func stopContainers(ctx context.Context, service Service) error {
	ids := []string{service.ContainerID}
	if len(service.Members) > 0 {
		ids = ids[:0]
		for _, member := range service.Members {
			ids = append(ids, member.ContainerID)
		}
	}
	socket, ok := dockerSocket()
	if !ok {
		return errors.New("Docker host is not a local Unix socket")
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}

	errs := make(chan error, len(ids))
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if id == "" {
				errs <- errors.New("container has no identity")
				return
			}
			endpoint := "http://docker/containers/" + url.PathEscape(id) + "/stop?t=-1"
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
			if err == nil {
				var resp *http.Response
				resp, err = client.Do(req)
				if err == nil {
					resp.Body.Close()
					if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotModified {
						err = fmt.Errorf("Docker stop returned %s", resp.Status)
					}
				}
			}
			if err != nil {
				errs <- fmt.Errorf("stop container %s: %w", id, err)
			}
		}()
	}
	wg.Wait()
	close(errs)
	var result []error
	for err := range errs {
		result = append(result, err)
	}
	return errors.Join(result...)
}
