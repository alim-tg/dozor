//go:build linux

package node

import (
	"bufio"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/alim-tg/dozor/internal/probe"
)

type collector struct {
	root     string
	prevIdle uint64
	prevAll  uint64
	prevRx   uint64
	prevTx   uint64
	prevNet  time.Time
}

func newCollector() *collector {
	root := os.Getenv("DOZOR_HOST_ROOT")
	return &collector{root: root}
}

func (c *collector) path(p string) string { return c.root + p }

func (c *collector) Collect() *probe.Metrics {
	m := &probe.Metrics{CPUs: runtime.NumCPU()}
	if h, err := os.ReadFile(c.path("/proc/sys/kernel/hostname")); err == nil {
		m.Hostname = strings.TrimSpace(string(h))
	}
	m.OS = osName(c.path("/etc/os-release"))
	m.CPU = c.cpu()
	if b, err := os.ReadFile(c.path("/proc/loadavg")); err == nil {
		f := strings.Fields(string(b))
		for i := 0; i < 3 && i < len(f); i++ {
			m.Load[i], _ = strconv.ParseFloat(f[i], 64)
		}
	}
	mem := keyValues(c.path("/proc/meminfo"))
	m.MemTotal = mem["MemTotal"] * 1024
	m.MemAvail = mem["MemAvailable"] * 1024
	m.SwapTotal = mem["SwapTotal"] * 1024
	m.SwapFree = mem["SwapFree"] * 1024
	if b, err := os.ReadFile(c.path("/proc/uptime")); err == nil {
		if f := strings.Fields(string(b)); len(f) > 0 {
			m.Uptime, _ = strconv.ParseFloat(f[0], 64)
		}
	}
	vm := spaceValues(c.path("/proc/vmstat"))
	m.OOMKills = vm["oom_kill"]
	m.Disks = c.disks()
	m.NetRx, m.NetTx = c.net()
	return m
}

func (c *collector) cpu() float64 {
	f, err := os.Open(c.path("/proc/stat"))
	if err != nil {
		return 0
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	if !s.Scan() {
		return 0
	}
	fields := strings.Fields(s.Text())
	if len(fields) < 5 {
		return 0
	}
	var all, idle uint64
	for i, v := range fields[1:] {
		n, _ := strconv.ParseUint(v, 10, 64)
		if i >= 8 {
			break
		}
		all += n
		if i == 3 || i == 4 {
			idle += n
		}
	}
	dAll, dIdle := all-c.prevAll, idle-c.prevIdle
	first := c.prevAll == 0
	c.prevAll, c.prevIdle = all, idle
	if first || dAll == 0 {
		return 0
	}
	return float64(dAll-dIdle) * 100 / float64(dAll)
}

func (c *collector) disks() []probe.Disk {
	f, err := os.Open(c.path("/proc/self/mounts"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []probe.Disk
	seen := map[string]bool{}
	s := bufio.NewScanner(f)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) < 3 {
			continue
		}
		dev, mount, fs := fields[0], fields[1], fields[2]
		if !strings.HasPrefix(dev, "/dev/") || seen[dev] {
			continue
		}
		switch fs {
		case "ext4", "ext3", "xfs", "btrfs", "zfs":
		default:
			continue
		}
		if strings.HasPrefix(mount, "/snap") || strings.HasPrefix(mount, "/boot") || strings.Contains(mount, "/docker/") {
			continue
		}
		var st syscall.Statfs_t
		if err := syscall.Statfs(c.path(mount), &st); err != nil {
			continue
		}
		total := st.Blocks * uint64(st.Bsize)
		if total < 1<<30 {
			continue
		}
		seen[dev] = true
		out = append(out, probe.Disk{Mount: mount, Total: total, Free: st.Bavail * uint64(st.Bsize)})
	}
	return out
}

func (c *collector) net() (float64, float64) {
	f, err := os.Open(c.path("/proc/net/dev"))
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	var rx, tx uint64
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := s.Text()
		i := strings.Index(line, ":")
		if i < 0 {
			continue
		}
		name := strings.TrimSpace(line[:i])
		if name == "lo" || strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "awg") || strings.HasPrefix(name, "wg") || strings.HasPrefix(name, "tun") {
			continue
		}
		f := strings.Fields(line[i+1:])
		if len(f) < 9 {
			continue
		}
		r, _ := strconv.ParseUint(f[0], 10, 64)
		t, _ := strconv.ParseUint(f[8], 10, 64)
		rx += r
		tx += t
	}
	now := time.Now()
	var rRate, tRate float64
	if !c.prevNet.IsZero() && rx >= c.prevRx && tx >= c.prevTx {
		sec := now.Sub(c.prevNet).Seconds()
		if sec > 0 {
			rRate = float64(rx-c.prevRx) / sec
			tRate = float64(tx-c.prevTx) / sec
		}
	}
	c.prevRx, c.prevTx, c.prevNet = rx, tx, now
	return rRate, tRate
}

func keyValues(path string) map[string]uint64 {
	out := map[string]uint64{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		k, v, ok := strings.Cut(s.Text(), ":")
		if !ok {
			continue
		}
		fields := strings.Fields(v)
		if len(fields) == 0 {
			continue
		}
		n, _ := strconv.ParseUint(fields[0], 10, 64)
		out[k] = n
	}
	return out
}

func spaceValues(path string) map[string]uint64 {
	out := map[string]uint64{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		k, v, ok := strings.Cut(s.Text(), " ")
		if !ok {
			continue
		}
		n, _ := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
		out[k] = n
	}
	return out
}

func osName(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return runtime.GOOS
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		if v, ok := strings.CutPrefix(s.Text(), "PRETTY_NAME="); ok {
			return strings.Trim(v, `"`)
		}
	}
	return runtime.GOOS
}
