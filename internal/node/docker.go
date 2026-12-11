package node

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/alim-tg/dozor/internal/probe"
)

type docker struct {
	client *http.Client
	prev   map[string][2]uint64
}

func newDocker() *docker {
	sock := os.Getenv("DOCKER_SOCK")
	if sock == "" {
		sock = "/var/run/docker.sock"
	}
	if _, err := os.Stat(sock); err != nil {
		return nil
	}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", sock)
	}}
	return &docker{client: &http.Client{Transport: tr, Timeout: 10 * time.Second}, prev: map[string][2]uint64{}}
}

func (d *docker) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("docker %s: %d", path, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type dockerItem struct {
	ID     string   `json:"Id"`
	Names  []string `json:"Names"`
	Image  string   `json:"Image"`
	State  string   `json:"State"`
	Status string   `json:"Status"`
}

type dockerInspect struct {
	RestartCount int `json:"RestartCount"`
	State        struct {
		Health *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
}

type dockerStats struct {
	CPU struct {
		Usage struct {
			Total uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		System uint64 `json:"system_cpu_usage"`
		Online int    `json:"online_cpus"`
	} `json:"cpu_stats"`
	Memory struct {
		Usage uint64            `json:"usage"`
		Limit uint64            `json:"limit"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
}

func (d *docker) Containers(ctx context.Context, withStats bool) ([]probe.Container, error) {
	var items []dockerItem
	if err := d.get(ctx, "/containers/json?all=1", &items); err != nil {
		return nil, err
	}
	out := make([]probe.Container, 0, len(items))
	for _, it := range items {
		c := probe.Container{Image: it.Image, State: it.State, Status: it.Status}
		if len(it.Names) > 0 {
			c.Name = strings.TrimPrefix(it.Names[0], "/")
		}
		var ins dockerInspect
		if err := d.get(ctx, "/containers/"+it.ID+"/json", &ins); err == nil {
			c.Restarts = ins.RestartCount
			if ins.State.Health != nil {
				c.Health = ins.State.Health.Status
			}
		}
		if withStats && it.State == "running" {
			var st dockerStats
			if err := d.get(ctx, "/containers/"+it.ID+"/stats?stream=false&one-shot=true", &st); err == nil {
				usage := st.Memory.Usage
				if v, ok := st.Memory.Stats["inactive_file"]; ok && v < usage {
					usage -= v
				}
				c.Mem, c.MemLimit = usage, st.Memory.Limit
				prev, ok := d.prev[it.ID]
				cur := [2]uint64{st.CPU.Usage.Total, st.CPU.System}
				if ok && cur[1] > prev[1] && cur[0] >= prev[0] {
					online := st.CPU.Online
					if online == 0 {
						online = 1
					}
					c.CPU = float64(cur[0]-prev[0]) / float64(cur[1]-prev[1]) * float64(online) * 100
				}
				d.prev[it.ID] = cur
			}
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
