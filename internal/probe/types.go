package probe

type CheckSpec struct {
	ID           string            `json:"id"`
	Kind         string            `json:"kind"`
	URL          string            `json:"url,omitempty"`
	Addr         string            `json:"addr,omitempty"`
	Method       string            `json:"method,omitempty"`
	Interval     int               `json:"interval"`
	Timeout      int               `json:"timeout"`
	ExpectStatus []int             `json:"expect_status,omitempty"`
	Contains     string            `json:"contains,omitempty"`
	Location     string            `json:"location,omitempty"`
	Follow       bool              `json:"follow,omitempty"`
	Assets       bool              `json:"assets,omitempty"`
	Headers      map[string]string `json:"headers,omitempty"`
	UserAgent    string            `json:"user_agent,omitempty"`
}

type Result struct {
	Check      string `json:"check"`
	At         int64  `json:"at"`
	OK         bool   `json:"ok"`
	Kind       string `json:"kind,omitempty"`
	Err        string `json:"err,omitempty"`
	Status     int    `json:"status,omitempty"`
	Total      int    `json:"total"`
	DNS        int    `json:"dns"`
	Connect    int    `json:"connect"`
	TLS        int    `json:"tls"`
	TTFB       int    `json:"ttfb"`
	Transfer   int    `json:"transfer"`
	Bytes      int64  `json:"bytes"`
	IP         string `json:"ip,omitempty"`
	CertDays   int    `json:"cert_days"`
	CertIssuer string `json:"cert_issuer,omitempty"`
	Assets     int    `json:"assets,omitempty"`
	AssetBytes int64  `json:"asset_bytes,omitempty"`
	AssetMs    int    `json:"asset_ms,omitempty"`
}

type Metrics struct {
	Hostname  string     `json:"hostname"`
	OS        string     `json:"os"`
	CPUs      int        `json:"cpus"`
	CPU       float64    `json:"cpu"`
	Load      [3]float64 `json:"load"`
	MemTotal  uint64     `json:"mem_total"`
	MemAvail  uint64     `json:"mem_avail"`
	SwapTotal uint64     `json:"swap_total"`
	SwapFree  uint64     `json:"swap_free"`
	Disks     []Disk     `json:"disks"`
	NetRx     float64    `json:"net_rx"`
	NetTx     float64    `json:"net_tx"`
	Uptime    float64    `json:"uptime"`
	OOMKills  uint64     `json:"oom_kills"`
}

type Disk struct {
	Mount string `json:"mount"`
	Total uint64 `json:"total"`
	Free  uint64 `json:"free"`
}

type Container struct {
	Name     string  `json:"name"`
	Image    string  `json:"image"`
	State    string  `json:"state"`
	Status   string  `json:"status"`
	Health   string  `json:"health,omitempty"`
	Restarts int     `json:"restarts"`
	Mem      uint64  `json:"mem"`
	MemLimit uint64  `json:"mem_limit"`
	CPU      float64 `json:"cpu"`
}

type Report struct {
	Node       string      `json:"node"`
	Version    string      `json:"version"`
	Time       int64       `json:"time"`
	Metrics    *Metrics    `json:"metrics,omitempty"`
	Containers []Container `json:"containers,omitempty"`
	Docker     bool        `json:"docker"`
	Results    []Result    `json:"results,omitempty"`
}

type Reply struct {
	Checks   []CheckSpec `json:"checks"`
	Interval int         `json:"interval"`
	ChatID   int64       `json:"chat_id,omitempty"`
}
