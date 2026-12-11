package node

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alim-tg/dozor/internal/probe"
)

const maxBuffer = 3000

type Config struct {
	Server   string
	Name     string
	Token    string
	StateDir string
	TGToken  string
	Version  string
}

func ConfigFromEnv(version string) Config {
	c := Config{
		Server:   strings.TrimRight(os.Getenv("DOZOR_SERVER"), "/"),
		Name:     os.Getenv("DOZOR_NODE"),
		Token:    os.Getenv("DOZOR_TOKEN"),
		StateDir: os.Getenv("DOZOR_STATE"),
		TGToken:  os.Getenv("DOZOR_WATCHDOG_TG_TOKEN"),
		Version:  version,
	}
	if c.StateDir == "" {
		c.StateDir = "/var/lib/dozor"
	}
	return c
}

type Node struct {
	cfg     Config
	col     *collector
	dock    *docker
	http    *http.Client
	mu      sync.Mutex
	buffer  []probe.Result
	specs   map[string]probe.CheckSpec
	cancels map[string]context.CancelFunc
	chatID  int64
	lastOK  time.Time
	lastErr string
	alerted bool
}

func New(cfg Config) *Node {
	n := &Node{
		cfg:     cfg,
		col:     newCollector(),
		dock:    newDocker(),
		http:    &http.Client{Timeout: 20 * time.Second},
		specs:   map[string]probe.CheckSpec{},
		cancels: map[string]context.CancelFunc{},
		lastOK:  time.Now(),
	}
	os.MkdirAll(cfg.StateDir, 0o700)
	if b, err := os.ReadFile(filepath.Join(cfg.StateDir, "chat_id")); err == nil {
		n.chatID, _ = strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	}
	return n
}

func (n *Node) Run(ctx context.Context) error {
	if n.cfg.Server == "" || n.cfg.Name == "" || n.cfg.Token == "" {
		return fmt.Errorf("DOZOR_SERVER, DOZOR_NODE and DOZOR_TOKEN are required")
	}
	var cached []probe.CheckSpec
	if b, err := os.ReadFile(filepath.Join(n.cfg.StateDir, "checks.json")); err == nil {
		json.Unmarshal(b, &cached)
		n.apply(ctx, cached)
	}
	n.col.Collect()
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	first := time.After(2 * time.Second)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-first:
		case <-t.C:
		}
		n.push(ctx)
		n.watchdog()
	}
}

func (n *Node) add(r probe.Result) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.buffer = append(n.buffer, r)
	if len(n.buffer) > maxBuffer {
		n.buffer = n.buffer[len(n.buffer)-maxBuffer:]
	}
}

func (n *Node) push(ctx context.Context) {
	rep := probe.Report{Node: n.cfg.Name, Version: n.cfg.Version, Time: time.Now().UnixMilli(), Metrics: n.col.Collect()}
	if n.dock != nil {
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		cs, err := n.dock.Containers(cctx, true)
		cancel()
		if err == nil {
			rep.Containers = cs
			rep.Docker = true
		}
	}
	n.mu.Lock()
	rep.Results = append([]probe.Result(nil), n.buffer...)
	n.mu.Unlock()
	body, _ := json.Marshal(rep)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, n.cfg.Server+"/api/node/report", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+n.cfg.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := n.http.Do(req)
	if err != nil {
		n.fail(err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		n.fail(fmt.Sprintf("HTTP %d", resp.StatusCode))
		return
	}
	var reply probe.Reply
	if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
		n.fail("bad reply: " + err.Error())
		return
	}
	n.mu.Lock()
	sent := len(rep.Results)
	if sent <= len(n.buffer) {
		n.buffer = n.buffer[sent:]
	}
	n.lastOK = time.Now()
	n.lastErr = ""
	n.mu.Unlock()
	if reply.ChatID != 0 && reply.ChatID != n.chatID {
		n.chatID = reply.ChatID
		os.WriteFile(filepath.Join(n.cfg.StateDir, "chat_id"), []byte(strconv.FormatInt(reply.ChatID, 10)), 0o600)
	}
	if b, err := json.Marshal(reply.Checks); err == nil {
		os.WriteFile(filepath.Join(n.cfg.StateDir, "checks.json"), b, 0o600)
	}
	n.apply(ctx, reply.Checks)
}

func (n *Node) fail(msg string) {
	n.mu.Lock()
	n.lastErr = msg
	n.mu.Unlock()
	log.Printf("push failed: %s", msg)
}

func (n *Node) apply(ctx context.Context, list []probe.CheckSpec) {
	want := map[string]probe.CheckSpec{}
	for _, s := range list {
		want[s.ID] = s
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for id, cancel := range n.cancels {
		old := n.specs[id]
		nw, ok := want[id]
		if !ok || !sameSpec(old, nw) {
			cancel()
			delete(n.cancels, id)
			delete(n.specs, id)
		}
	}
	for id, s := range want {
		if _, ok := n.cancels[id]; ok {
			continue
		}
		cctx, cancel := context.WithCancel(ctx)
		n.cancels[id] = cancel
		n.specs[id] = s
		go n.loop(cctx, s)
	}
}

func sameSpec(a, b probe.CheckSpec) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func (n *Node) loop(ctx context.Context, s probe.CheckSpec) {
	interval := time.Duration(s.Interval) * time.Second
	if interval < 10*time.Second {
		interval = 60 * time.Second
	}
	h := fnv.New32a()
	h.Write([]byte(n.cfg.Name + s.ID))
	offset := time.Duration(h.Sum32()%uint32(interval/time.Millisecond)) * time.Millisecond
	select {
	case <-ctx.Done():
		return
	case <-time.After(offset):
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		n.add(probe.Run(ctx, s))
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (n *Node) watchdog() {
	if n.cfg.TGToken == "" || n.chatID == 0 {
		return
	}
	n.mu.Lock()
	silent := time.Since(n.lastOK)
	errMsg := n.lastErr
	alerted := n.alerted
	n.mu.Unlock()
	switch {
	case silent > 3*time.Minute && !alerted:
		text := fmt.Sprintf("🔴 <b>Дозор не отвечает</b> уже %d мин (видно с узла %s).\nОшибка: %s\nАлерты по сайтам сейчас не приходят.", int(silent.Minutes()), n.cfg.Name, errMsg)
		if n.telegram(text) == nil {
			n.mu.Lock()
			n.alerted = true
			n.mu.Unlock()
		}
	case silent < time.Minute && alerted:
		if n.telegram("🟢 <b>Дозор снова на связи</b>, узел "+n.cfg.Name+" достучался до него") == nil {
			n.mu.Lock()
			n.alerted = false
			n.mu.Unlock()
		}
	}
}

func (n *Node) telegram(text string) error {
	form := url.Values{"chat_id": {strconv.FormatInt(n.chatID, 10)}, "text": {text}, "parse_mode": {"HTML"}}
	resp, err := n.http.PostForm("https://api.telegram.org/bot"+n.cfg.TGToken+"/sendMessage", form)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("telegram %d", resp.StatusCode)
	}
	return nil
}
