package node

// Node represents a managed Tsubasa exit node, separating server-matched parameters
// from client-tunable parameters and local runtime metadata.
type Node struct {
	ID             int64    `json:"id"`
	Name           string   `json:"name"`
	CustomName     bool     `json:"custom_name"`
	Region         string   `json:"region"`
	GroupName      string   `json:"group_name"`
	Tags           []string `json:"tags"`
	Note           string   `json:"note"`
	SortOrder      int      `json:"sort_order"`
	Enabled        bool     `json:"enabled"`
	SubscriptionID *int64   `json:"subscription_id"`
	SourceKey      string   `json:"source_key"`

	// Server-matched parameters (must match the remote Tsubasa exit)
	ServerHost  string `json:"server_host"`
	ServerPort  int    `json:"server_port"`
	Password    string `json:"password,omitempty"`
	HasPassword bool   `json:"has_password"`
	Transport   string `json:"transport"` // udp | tcp | auto | faketcp | faketcp-auto
	ObfsEnabled bool   `json:"obfs_enabled"`
	ObfsPrefix  string `json:"obfs_prefix"` // tls | none
	Look        string `json:"look"`        // "" | quic | tls
	LookName    string `json:"look_name"`
	TCPSNI      string `json:"tcp_sni"`
	TCPInsecure bool   `json:"tcp_insecure"`
	FECEnabled  bool   `json:"fec_enabled"`
	CCEnabled   bool   `json:"cc_enabled"`
	Via         string `json:"via,omitempty"`
	HasVia      bool   `json:"has_via"`

	// Client-tunable parameters (adjustable locally without changing the server)
	Paths        int     `json:"paths"`
	MTU          int     `json:"mtu"`
	TunMTU       int     `json:"tun_mtu"`
	TunAddr      string  `json:"tun_addr"`
	FECGen       int     `json:"fec_gen"`
	FECMin       int     `json:"fec_min"`
	FECTarget    float64 `json:"fec_target"`
	FECHARQ      bool    `json:"fec_harq"`
	StreamsTCP   bool    `json:"streams_tcp"`
	StreamsUDP   bool    `json:"streams_udp"`
	Reorder      bool    `json:"reorder"`
	ReorderHold  string  `json:"reorder_hold"`
	ReorderDepth int     `json:"reorder_depth"`
	Keepalive    string  `json:"keepalive"`
	PMTU         bool    `json:"pmtu"`
	Calibrate    bool    `json:"calibrate"`
	Window       string  `json:"window"`
	Policy       string  `json:"policy"`
	MaxRate      string  `json:"max_rate"`
	ConnWindow   string  `json:"conn_window"`
	Hop          string  `json:"hop"`
	AppsSmartDNS string  `json:"apps_smart_dns"`

	// Persisted port allocation & import metadata
	SocksPort      int      `json:"socks_port"`
	ControlPort    int      `json:"control_port"`
	ImportWarnings []string `json:"import_warnings"`

	// Last probe & traffic counters
	LastTCPOK        *bool   `json:"last_tcp_ok"`
	LastTCPRTTMs     int64   `json:"last_tcp_rtt_ms"`
	LastUDPOK        *bool   `json:"last_udp_ok"`
	LastUDPRTTMs     int64   `json:"last_udp_rtt_ms"`
	LastDownloadMbps float64 `json:"last_download_mbps"`
	LastTestedAt     string  `json:"last_tested_at"`
	TotalBytesUp     uint64  `json:"total_bytes_up"`
	TotalBytesDown   uint64  `json:"total_bytes_down"`

	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// DefaultNode returns a Node populated with official Yamabiko v310.29 recommended defaults.
func DefaultNode() Node {
	return Node{
		GroupName:      "默认分组",
		Tags:           []string{},
		Enabled:        true,
		Transport:      "udp",
		ObfsEnabled:    true,
		ObfsPrefix:     "tls",
		FECEnabled:     true,
		CCEnabled:      false,
		Paths:          1,
		MTU:            1452,
		TunMTU:         1380,
		TunAddr:        "10.9.0.2/24",
		FECGen:         16,
		FECMin:         1,
		FECTarget:      0.001,
		FECHARQ:        true,
		StreamsTCP:     true,
		StreamsUDP:     false,
		Reorder:        true,
		Keepalive:      "15s",
		PMTU:           true,
		Calibrate:      true,
		Window:         "auto",
		Policy:         "auto",
		AppsSmartDNS:   "1.1.1.1",
		ImportWarnings: []string{},
	}
}

// Redacted returns a copy safe for JSON API responses (never leaks raw password/via).
func (n Node) Redacted() Node {
	cp := n
	cp.HasPassword = n.Password != "" || n.HasPassword
	cp.Password = ""
	cp.HasVia = n.Via != "" || n.HasVia
	cp.Via = ""
	if cp.Tags == nil {
		cp.Tags = []string{}
	}
	if cp.ImportWarnings == nil {
		cp.ImportWarnings = []string{}
	}
	return cp
}

// ApplyDefaults fills empty required fields with recommended defaults.
func (n *Node) ApplyDefaults() {
	def := DefaultNode()
	if n.GroupName == "" {
		n.GroupName = def.GroupName
	}
	if n.Tags == nil {
		n.Tags = []string{}
	}
	if n.ImportWarnings == nil {
		n.ImportWarnings = []string{}
	}
	if n.Transport == "" {
		n.Transport = def.Transport
	}
	if n.ObfsPrefix == "" {
		if n.ObfsEnabled {
			n.ObfsPrefix = "tls"
		} else {
			n.ObfsPrefix = "none"
		}
	}
	if n.MTU <= 0 {
		n.MTU = def.MTU
	}
	if n.TunMTU <= 0 {
		n.TunMTU = def.TunMTU
	}
	if n.TunAddr == "" {
		n.TunAddr = def.TunAddr
	}
	if n.Paths <= 0 {
		n.Paths = 1
	}
	if n.FECGen <= 0 {
		n.FECGen = def.FECGen
	}
	if n.FECMin < 0 {
		n.FECMin = 0
	}
	if n.Window == "" {
		n.Window = def.Window
	}
	if n.Policy == "" {
		n.Policy = def.Policy
	}
	if n.Keepalive == "" {
		n.Keepalive = def.Keepalive
	}
	if n.AppsSmartDNS == "" {
		n.AppsSmartDNS = def.AppsSmartDNS
	}
}
