package conf

import (
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/alim-tg/dozor/internal/probe"
)

type Config struct {
	PublicURL string         `yaml:"public_url"`
	Timezone  string         `yaml:"timezone"`
	Data      string         `yaml:"data"`
	Listen    string         `yaml:"listen"`
	Telegram  Telegram       `yaml:"telegram"`
	Alerts    Alerts         `yaml:"alerts"`
	Nodes     []Node         `yaml:"nodes"`
	Checks    []Check        `yaml:"checks"`
	External  External       `yaml:"external"`
	DNS       []DNSRecord    `yaml:"dns"`
	Domains   []string       `yaml:"domains"`
	SEO       []SEOSite      `yaml:"seo"`
	RUM       RUM            `yaml:"rum"`
	Backups   Backups        `yaml:"backups"`
	Beats     []Heartbeat    `yaml:"heartbeats"`
	Search    Search         `yaml:"search"`
	Location  *time.Location `yaml:"-"`
}

type Telegram struct {
	Owner    string `yaml:"owner"`
	DigestAt string `yaml:"digest_at"`
}

type Alerts struct {
	Quorum       int `yaml:"quorum"`
	FailRounds   int `yaml:"fail_rounds"`
	NodeSilent   int `yaml:"node_silent"`
	DiskWarn     int `yaml:"disk_warn"`
	DiskCrit     int `yaml:"disk_crit"`
	MemWarn      int `yaml:"mem_warn"`
	CertWarnDays int `yaml:"cert_warn_days"`
	DomainWarn   int `yaml:"domain_warn_days"`
	RemindHours  int `yaml:"remind_hours"`
}

type Node struct {
	Name     string `yaml:"name"`
	Title    string `yaml:"title"`
	Region   string `yaml:"region"`
	Provider string `yaml:"provider"`
	IP       string `yaml:"ip"`
	Probe    bool   `yaml:"probe"`
	Watchdog bool   `yaml:"watchdog"`
	Note     string `yaml:"note"`
}

type Check struct {
	ID           string            `yaml:"id"`
	Name         string            `yaml:"name"`
	Group        string            `yaml:"group"`
	Kind         string            `yaml:"kind"`
	URL          string            `yaml:"url"`
	Addr         string            `yaml:"addr"`
	Interval     int               `yaml:"interval"`
	Timeout      int               `yaml:"timeout"`
	ExpectStatus []int             `yaml:"expect_status"`
	Contains     string            `yaml:"contains"`
	Location     string            `yaml:"location"`
	Follow       bool              `yaml:"follow"`
	Assets       bool              `yaml:"assets"`
	Headers      map[string]string `yaml:"headers"`
	Nodes        []string          `yaml:"nodes"`
	RU           bool              `yaml:"ru"`
	World        bool              `yaml:"world"`
	SlowMs       int               `yaml:"slow_ms"`
	Critical     *bool             `yaml:"critical"`
}

type External struct {
	GlobalpingToken string   `yaml:"globalping_token"`
	RUEvery         int      `yaml:"ru_every"`
	RUProbes        int      `yaml:"ru_probes"`
	WorldEvery      int      `yaml:"world_every"`
	WorldCountries  []string `yaml:"world_countries"`
	CheckHostEvery  int      `yaml:"checkhost_every"`
	CheckHostNodes  []string `yaml:"checkhost_nodes"`
	HourlyBudget    int      `yaml:"hourly_budget"`
}

type DNSRecord struct {
	Name   string   `yaml:"name"`
	Type   string   `yaml:"type"`
	Expect []string `yaml:"expect"`
}

type SEOSite struct {
	ID       string   `yaml:"id"`
	Name     string   `yaml:"name"`
	URL      string   `yaml:"url"`
	MaxURLs  int      `yaml:"max_urls"`
	Every    int      `yaml:"every_hours"`
	Sitemaps []string `yaml:"sitemaps"`
	Umami    string   `yaml:"umami"`
	Lang     string   `yaml:"lang"`
}

type RUM struct {
	DSN       string   `yaml:"dsn"`
	Countries []string `yaml:"countries"`
	DropRatio float64  `yaml:"drop_ratio"`
	MinBase   int      `yaml:"min_base"`
}

type Backups struct {
	Path   string   `yaml:"path"`
	DBs    []string `yaml:"dbs"`
	MaxAge int      `yaml:"max_age_hours"`
}

type Heartbeat struct {
	ID     string `yaml:"id"`
	Name   string `yaml:"name"`
	Period int    `yaml:"period_minutes"`
	Grace  int    `yaml:"grace_minutes"`
}

type Search struct {
	YandexToken string         `yaml:"yandex_token"`
	MetrikaIDs  map[string]int `yaml:"metrika"`
	PSIKey      string         `yaml:"psi_key"`
}

func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	b = []byte(os.ExpandEnv(string(b)))
	c := &Config{}
	if err := yaml.Unmarshal(b, c); err != nil {
		return nil, err
	}
	return c, c.Prepare()
}

func (c *Config) Prepare() error {
	c.defaults()
	return c.validate()
}

func (c *Config) defaults() {
	if c.Timezone == "" {
		c.Timezone = "Europe/Moscow"
	}
	loc, err := time.LoadLocation(c.Timezone)
	if err != nil {
		loc = time.FixedZone("MSK", 3*3600)
	}
	c.Location = loc
	if c.Data == "" {
		c.Data = "data"
	}
	if c.Listen == "" {
		c.Listen = ":8080"
	}
	if c.Telegram.DigestAt == "" {
		c.Telegram.DigestAt = "09:00"
	}
	a := &c.Alerts
	def := func(v *int, d int) {
		if *v == 0 {
			*v = d
		}
	}
	def(&a.Quorum, 2)
	def(&a.FailRounds, 2)
	def(&a.NodeSilent, 150)
	def(&a.DiskWarn, 85)
	def(&a.DiskCrit, 95)
	def(&a.MemWarn, 92)
	def(&a.CertWarnDays, 14)
	def(&a.DomainWarn, 30)
	def(&a.RemindHours, 4)
	e := &c.External
	def(&e.RUEvery, 15)
	def(&e.RUProbes, 3)
	def(&e.WorldEvery, 60)
	def(&e.CheckHostEvery, 10)
	def(&e.HourlyBudget, 220)
	if len(e.WorldCountries) == 0 {
		e.WorldCountries = []string{"TR", "UZ", "KZ", "DE", "US"}
	}
	if len(e.CheckHostNodes) == 0 {
		e.CheckHostNodes = []string{"ru1", "ru2", "ru3", "ru4", "ru5"}
	}
	for i := range c.Checks {
		ch := &c.Checks[i]
		if ch.Kind == "" {
			ch.Kind = "http"
		}
		if ch.Interval == 0 {
			ch.Interval = 60
		}
		if ch.Name == "" {
			ch.Name = ch.ID
		}
		if ch.SlowMs == 0 {
			ch.SlowMs = 3000
		}
	}
	for i := range c.SEO {
		s := &c.SEO[i]
		if s.MaxURLs == 0 {
			s.MaxURLs = 300
		}
		if s.Every == 0 {
			s.Every = 6
		}
		if s.Name == "" {
			s.Name = s.ID
		}
		s.URL = strings.TrimRight(s.URL, "/")
	}
	if c.RUM.DropRatio == 0 {
		c.RUM.DropRatio = 0.4
	}
	if c.RUM.MinBase == 0 {
		c.RUM.MinBase = 15
	}
	if len(c.RUM.Countries) == 0 {
		c.RUM.Countries = []string{"RU", "TR", "UZ", "KZ", "BY", "UA", "DE", "US"}
	}
	if c.Backups.MaxAge == 0 {
		c.Backups.MaxAge = 8 * 24
	}
	for i := range c.Beats {
		if c.Beats[i].Grace == 0 {
			c.Beats[i].Grace = 30
		}
	}
}

func (c *Config) validate() error {
	ids := map[string]bool{}
	nodes := map[string]bool{}
	for _, n := range c.Nodes {
		if n.Name == "" {
			return fmt.Errorf("node without name")
		}
		nodes[n.Name] = true
	}
	for _, ch := range c.Checks {
		if ch.ID == "" || ids[ch.ID] {
			return fmt.Errorf("check id %q is empty or duplicated", ch.ID)
		}
		ids[ch.ID] = true
		if ch.Kind == "http" && ch.URL == "" {
			return fmt.Errorf("check %s: url is required", ch.ID)
		}
		if ch.Kind == "tcp" && ch.Addr == "" {
			return fmt.Errorf("check %s: addr is required", ch.ID)
		}
		for _, n := range ch.Nodes {
			if !nodes[n] {
				return fmt.Errorf("check %s: unknown node %s", ch.ID, n)
			}
		}
	}
	return nil
}

func (c *Config) Check(id string) *Check {
	for i := range c.Checks {
		if c.Checks[i].ID == id {
			return &c.Checks[i]
		}
	}
	return nil
}

func (c *Config) Node(name string) *Node {
	for i := range c.Nodes {
		if c.Nodes[i].Name == name {
			return &c.Nodes[i]
		}
	}
	return nil
}

func (c *Config) ProbeNodes(ch *Check) []string {
	if len(ch.Nodes) > 0 {
		return ch.Nodes
	}
	var out []string
	for _, n := range c.Nodes {
		if n.Probe {
			out = append(out, n.Name)
		}
	}
	return out
}

func (c *Config) IsCritical(ch *Check) bool {
	return ch.Critical == nil || *ch.Critical
}

func (c *Config) SpecsFor(node string) []probe.CheckSpec {
	var out []probe.CheckSpec
	for i := range c.Checks {
		ch := &c.Checks[i]
		for _, n := range c.ProbeNodes(ch) {
			if n == node {
				out = append(out, ch.Spec())
			}
		}
	}
	return out
}

func (ch *Check) Spec() probe.CheckSpec {
	return probe.CheckSpec{
		ID: ch.ID, Kind: ch.Kind, URL: ch.URL, Addr: ch.Addr, Interval: ch.Interval, Timeout: ch.Timeout,
		ExpectStatus: ch.ExpectStatus, Contains: ch.Contains, Location: ch.Location, Follow: ch.Follow,
		Assets: ch.Assets, Headers: ch.Headers,
	}
}

func (ch *Check) Host() string {
	u := ch.URL
	if u == "" {
		h, _, _ := strings.Cut(ch.Addr, ":")
		return h
	}
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	h, _, _ := strings.Cut(u, "/")
	return h
}
