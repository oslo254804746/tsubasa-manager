package appconfig

import (
	"os"
	"strings"

	"github.com/oslo254804746/tsubasa-manager/internal/config"
	"github.com/oslo254804746/tsubasa-manager/internal/node"
)

// FileConfig is the declarative YAML single-source-of-truth schema for tsubasa-manager.
type FileConfig struct {
	StartupMode         string              `yaml:"startup_mode,omitempty" json:"startup_mode,omitempty"`
	IdleTimeoutSec      int                 `yaml:"idle_timeout_sec,omitempty" json:"idle_timeout_sec,omitempty"`
	MaxRetries          *int                `yaml:"max_retries,omitempty" json:"max_retries,omitempty"`
	SocksPortStart      int                 `yaml:"socks_port_start,omitempty" json:"socks_port_start,omitempty"`
	SocksPortEnd        int                 `yaml:"socks_port_end,omitempty" json:"socks_port_end,omitempty"`
	ControlPortStart    int                 `yaml:"control_port_start,omitempty" json:"control_port_start,omitempty"`
	ControlPortEnd      int                 `yaml:"control_port_end,omitempty" json:"control_port_end,omitempty"`
	MonitorEnabled      *bool               `yaml:"monitor_enabled,omitempty" json:"monitor_enabled,omitempty"`
	ProbeURL            string              `yaml:"probe_url,omitempty" json:"probe_url,omitempty"`
	UDPProbeTarget      string              `yaml:"udp_probe_target,omitempty" json:"udp_probe_target,omitempty"`
	SpeedtestURL        string              `yaml:"speedtest_url,omitempty" json:"speedtest_url,omitempty"`
	AllowPrivateSubURLs *bool               `yaml:"allow_private_sub_urls,omitempty" json:"allow_private_sub_urls,omitempty"`
	Engine              EngineConfig        `yaml:"engine,omitempty" json:"engine,omitempty"`
	API                 APIConfig           `yaml:"api,omitempty" json:"api,omitempty"`
	Subscription        SubscriptionConfig  `yaml:"subscription,omitempty" json:"subscription,omitempty"`
	Exposure            ExposureConfig      `yaml:"exposure,omitempty" json:"exposure,omitempty"`
	Nodes               []NodeEntry         `yaml:"nodes,omitempty" json:"nodes,omitempty"`
	Upstreams           []UpstreamEntry     `yaml:"upstreams,omitempty" json:"upstreams,omitempty"`
	Exports             []config.ExportRule `yaml:"exports,omitempty" json:"exports,omitempty"`
}

// EngineConfig controls Yamabiko engine discovery and auto-download.
type EngineConfig struct {
	AutoDownload *bool  `yaml:"auto_download,omitempty" json:"auto_download,omitempty"`
	Version      string `yaml:"version,omitempty" json:"version,omitempty"`
	Path         string `yaml:"path,omitempty" json:"path,omitempty"`
}

// APIConfig controls the Clash-style Controller API listener and auth.
type APIConfig struct {
	Enabled       *bool    `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Listen        string   `yaml:"listen,omitempty" json:"listen,omitempty"`
	Secret        string   `yaml:"secret,omitempty" json:"secret,omitempty"`
	CORSOrigins   []string `yaml:"cors_origins,omitempty" json:"cors_origins,omitempty"`
	ExternalUI    string   `yaml:"external_ui,omitempty" json:"external_ui,omitempty"`
	ExternalUIURL string   `yaml:"external_ui_url,omitempty" json:"external_ui_url,omitempty"`
}

// SubscriptionConfig controls the client subscription HTTP server.
type SubscriptionConfig struct {
	Enabled *bool  `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Listen  string `yaml:"listen,omitempty" json:"listen,omitempty"`
	Token   string `yaml:"token,omitempty" json:"token,omitempty"`
	BaseURL string `yaml:"base_url,omitempty" json:"base_url,omitempty"`
}

// ExposureConfig defines listener exposure mode, access control, TLS, and proxy users.
type ExposureConfig struct {
	Mode        string      `yaml:"mode,omitempty" json:"mode,omitempty"`
	BindAddr    string      `yaml:"bind_addr,omitempty" json:"bind_addr,omitempty"`
	PublishHost string      `yaml:"publish_host,omitempty" json:"publish_host,omitempty"`
	AllowCIDRs  []string    `yaml:"allow_cidrs,omitempty" json:"allow_cidrs,omitempty"`
	NoKeyIPs    []string    `yaml:"no_key_ips,omitempty" json:"no_key_ips,omitempty"`
	TLS         TLSConfig   `yaml:"tls,omitempty" json:"tls,omitempty"`
	Users       []UserEntry `yaml:"users,omitempty" json:"users,omitempty"`
}

// TLSConfig configures optional TLS wrapping on exposed proxy listeners.
type TLSConfig struct {
	Enabled    *bool  `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	SelfSigned *bool  `yaml:"self_signed,omitempty" json:"self_signed,omitempty"`
	CertFile   string `yaml:"cert_file,omitempty" json:"cert_file,omitempty"`
	KeyFile    string `yaml:"key_file,omitempty" json:"key_file,omitempty"`
	SNI        string `yaml:"sni,omitempty" json:"sni,omitempty"`
}

// UserEntry configures a proxy user / device credential mapped to the devices table.
type UserEntry struct {
	Username string `yaml:"username" json:"username"`
	Password string `yaml:"password,omitempty" json:"password,omitempty"`
	SubToken string `yaml:"sub_token,omitempty" json:"sub_token,omitempty"`
	Note     string `yaml:"note,omitempty" json:"note,omitempty"`
	Enabled  *bool  `yaml:"enabled,omitempty" json:"enabled,omitempty"`
}

// NodeEntry declares a static node via tsubasa:// URI or external file, plus optional overrides.
type NodeEntry struct {
	Name      string   `yaml:"name,omitempty" json:"name,omitempty"`
	URI       string   `yaml:"uri,omitempty" json:"uri,omitempty"`
	File      string   `yaml:"file,omitempty" json:"file,omitempty"`
	SocksPort int      `yaml:"socks_port,omitempty" json:"socks_port,omitempty"`
	Group     string   `yaml:"group,omitempty" json:"group,omitempty"`
	Tags      []string `yaml:"tags,omitempty" json:"tags,omitempty"`
	Note      string   `yaml:"note,omitempty" json:"note,omitempty"`
	Enabled   *bool    `yaml:"enabled,omitempty" json:"enabled,omitempty"`

	// Optional node parameter overrides
	Region       string   `yaml:"region,omitempty" json:"region,omitempty"`
	Paths        *int     `yaml:"paths,omitempty" json:"paths,omitempty"`
	MTU          *int     `yaml:"mtu,omitempty" json:"mtu,omitempty"`
	TunMTU       *int     `yaml:"tun_mtu,omitempty" json:"tun_mtu,omitempty"`
	TunAddr      string   `yaml:"tun_addr,omitempty" json:"tun_addr,omitempty"`
	TCPInsecure  *bool    `yaml:"tcp_insecure,omitempty" json:"tcp_insecure,omitempty"`
	FECEnabled   *bool    `yaml:"fec_enabled,omitempty" json:"fec_enabled,omitempty"`
	FECGen       *int     `yaml:"fec_gen,omitempty" json:"fec_gen,omitempty"`
	FECMin       *int     `yaml:"fec_min,omitempty" json:"fec_min,omitempty"`
	FECTarget    *float64 `yaml:"fec_target,omitempty" json:"fec_target,omitempty"`
	FECHARQ      *bool    `yaml:"fec_harq,omitempty" json:"fec_harq,omitempty"`
	CCEnabled    *bool    `yaml:"cc_enabled,omitempty" json:"cc_enabled,omitempty"`
	StreamsTCP   *bool    `yaml:"streams_tcp,omitempty" json:"streams_tcp,omitempty"`
	StreamsUDP   *bool    `yaml:"streams_udp,omitempty" json:"streams_udp,omitempty"`
	Reorder      *bool    `yaml:"reorder,omitempty" json:"reorder,omitempty"`
	ReorderHold  string   `yaml:"reorder_hold,omitempty" json:"reorder_hold,omitempty"`
	ReorderDepth *int     `yaml:"reorder_depth,omitempty" json:"reorder_depth,omitempty"`
	Keepalive    string   `yaml:"keepalive,omitempty" json:"keepalive,omitempty"`
	PMTU         *bool    `yaml:"pmtu,omitempty" json:"pmtu,omitempty"`
	Calibrate    *bool    `yaml:"calibrate,omitempty" json:"calibrate,omitempty"`
	Window       string   `yaml:"window,omitempty" json:"window,omitempty"`
	Policy       string   `yaml:"policy,omitempty" json:"policy,omitempty"`
	MaxRate      string   `yaml:"max_rate,omitempty" json:"max_rate,omitempty"`
	ConnWindow   string   `yaml:"conn_window,omitempty" json:"conn_window,omitempty"`
	Hop          string   `yaml:"hop,omitempty" json:"hop,omitempty"`
	AppsSmartDNS string   `yaml:"apps_smart_dns,omitempty" json:"apps_smart_dns,omitempty"`
}

// UpstreamEntry declares an upstream subscription feed mapped to the subscriptions table.
type UpstreamEntry struct {
	Name            string `yaml:"name,omitempty" json:"name,omitempty"`
	URL             string `yaml:"url" json:"url"`
	IntervalMinutes int    `yaml:"interval_minutes,omitempty" json:"interval_minutes,omitempty"`
	Enabled         *bool  `yaml:"enabled,omitempty" json:"enabled,omitempty"`
}

// TemplateOptions customizes the generated config.yaml template for `init`.
type TemplateOptions struct {
	URI      string
	Public   bool
	TLS      bool
	Username string
	Password string
	Secret   string
	Host     string
}

func boolPtr(b bool) *bool { return &b }

// DefaultFileConfig returns the safe loopback-first default YAML configuration.
func DefaultFileConfig() FileConfig {
	return FileConfig{
		MonitorEnabled: boolPtr(true),
		API: APIConfig{
			Enabled: boolPtr(true),
			Listen:  "127.0.0.1:18080",
		},
		Subscription: SubscriptionConfig{
			Enabled: boolPtr(true),
			Listen:  "127.0.0.1:18081",
		},
		Exposure: ExposureConfig{
			Mode: config.ExposureLocal,
		},
	}
}

// ExpandEnv expands ${VAR} and ${VAR:-default} references using os.LookupEnv.
// "$$" is unescaped to a literal "$". Unterminated "${" sequences are preserved verbatim.
func ExpandEnv(s string) string {
	if !strings.Contains(s, "$") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '$' {
			b.WriteByte(s[i])
			continue
		}
		if i+1 < len(s) && s[i+1] == '$' {
			b.WriteByte('$')
			i++
			continue
		}
		if i+1 < len(s) && s[i+1] == '{' {
			end := strings.IndexByte(s[i+2:], '}')
			if end >= 0 {
				expr := s[i+2 : i+2+end]
				name, defVal, hasDefault := strings.Cut(expr, ":-")
				if name != "" {
					val, ok := os.LookupEnv(name)
					if !ok || (hasDefault && val == "") {
						val = defVal
					}
					b.WriteString(val)
					i = i + 2 + end
					continue
				}
			}
		}
		b.WriteByte('$')
	}
	return b.String()
}

// ToSettings merges FileConfig onto default Settings while preserving runtime/generated fields from prev.
func (c FileConfig) ToSettings(prev config.Settings) config.Settings {
	s := config.DefaultSettings()
	s.ActiveEnginePath = prev.ActiveEnginePath
	s.ActiveEngineVersion = prev.ActiveEngineVersion
	s.AdminPasswordHash = prev.AdminPasswordHash
	s.GlobalSubToken = prev.GlobalSubToken

	if strings.TrimSpace(c.StartupMode) != "" {
		s.StartupMode = strings.TrimSpace(c.StartupMode)
	}
	if c.IdleTimeoutSec > 0 {
		s.IdleTimeoutSec = c.IdleTimeoutSec
	}
	if c.MaxRetries != nil {
		s.MaxRetries = *c.MaxRetries
	}
	if c.SocksPortStart > 0 {
		s.SocksPortStart = c.SocksPortStart
	}
	if c.SocksPortEnd > 0 {
		s.SocksPortEnd = c.SocksPortEnd
	}
	if c.ControlPortStart > 0 {
		s.ControlPortStart = c.ControlPortStart
	}
	if c.ControlPortEnd > 0 {
		s.ControlPortEnd = c.ControlPortEnd
	}
	if c.MonitorEnabled != nil {
		s.MonitorEnabled = *c.MonitorEnabled
	}
	if strings.TrimSpace(c.ProbeURL) != "" {
		s.ProbeURL = strings.TrimSpace(c.ProbeURL)
	}
	if strings.TrimSpace(c.UDPProbeTarget) != "" {
		s.UDPProbeTarget = strings.TrimSpace(c.UDPProbeTarget)
	}
	if strings.TrimSpace(c.SpeedtestURL) != "" {
		s.SpeedtestURL = strings.TrimSpace(c.SpeedtestURL)
	}
	if c.AllowPrivateSubURLs != nil {
		s.AllowPrivateSubURLs = *c.AllowPrivateSubURLs
	}

	if c.Engine.AutoDownload != nil {
		s.EngineAutoDownload = *c.Engine.AutoDownload
	}
	if strings.TrimSpace(c.Engine.Version) != "" {
		s.EngineVersion = strings.TrimSpace(c.Engine.Version)
	}
	s.EnginePath = strings.TrimSpace(c.Engine.Path)

	if c.API.Enabled != nil {
		s.APIEnabled = *c.API.Enabled
	}
	if strings.TrimSpace(c.API.Listen) != "" {
		s.WebListen = strings.TrimSpace(c.API.Listen)
	}
	s.APISecret = strings.TrimSpace(c.API.Secret)
	if s.APISecret == "" {
		s.APISecret = config.APISecretFromEnv()
	}
	if c.API.CORSOrigins != nil {
		s.APICORSOrigins = append([]string{}, c.API.CORSOrigins...)
	}
	s.APIExternalUI = strings.TrimSpace(c.API.ExternalUI)
	s.APIExternalUIURL = strings.TrimSpace(c.API.ExternalUIURL)

	if c.Subscription.Enabled != nil {
		s.SubEnabled = *c.Subscription.Enabled
	}
	if strings.TrimSpace(c.Subscription.Listen) != "" {
		s.SubListen = strings.TrimSpace(c.Subscription.Listen)
	}
	if tok := strings.TrimSpace(c.Subscription.Token); tok != "" {
		s.GlobalSubToken = tok
	}
	s.SubBaseURL = strings.TrimSpace(c.Subscription.BaseURL)

	if strings.TrimSpace(c.Exposure.Mode) != "" {
		s.ExposureMode = strings.TrimSpace(c.Exposure.Mode)
	}
	if strings.TrimSpace(c.Exposure.BindAddr) != "" {
		s.LANBindAddr = strings.TrimSpace(c.Exposure.BindAddr)
	}
	s.LANPublishHost = strings.TrimSpace(c.Exposure.PublishHost)
	if c.Exposure.AllowCIDRs != nil {
		s.SocksAllowCIDRs = append([]string{}, c.Exposure.AllowCIDRs...)
	}
	if c.Exposure.NoKeyIPs != nil {
		s.SocksNoKeyIPs = append([]string{}, c.Exposure.NoKeyIPs...)
	}
	if c.Exposure.TLS.Enabled != nil {
		s.TLSEnabled = *c.Exposure.TLS.Enabled
	}
	if c.Exposure.TLS.SelfSigned != nil {
		s.TLSSelfSigned = *c.Exposure.TLS.SelfSigned
	}
	s.TLSCertFile = strings.TrimSpace(c.Exposure.TLS.CertFile)
	s.TLSKeyFile = strings.TrimSpace(c.Exposure.TLS.KeyFile)
	s.TLSSNI = strings.TrimSpace(c.Exposure.TLS.SNI)

	if c.Exports != nil {
		s.Exports = append([]config.ExportRule{}, c.Exports...)
	}
	s.Normalize()
	return s
}

func applyNodeEntryOverrides(n *node.Node, e NodeEntry, allowName bool) {
	if allowName && strings.TrimSpace(e.Name) != "" {
		n.Name = strings.TrimSpace(e.Name)
		n.CustomName = true
		if strings.TrimSpace(e.Region) == "" {
			n.Region = node.InferRegion(n.Name)
		}
	}
	if strings.TrimSpace(e.Region) != "" {
		n.Region = strings.TrimSpace(e.Region)
	}
	if strings.TrimSpace(e.Group) != "" {
		n.GroupName = strings.TrimSpace(e.Group)
	}
	if e.Tags != nil {
		n.Tags = append([]string{}, e.Tags...)
	}
	if e.Note != "" {
		n.Note = e.Note
	}
	if e.Enabled != nil {
		n.Enabled = *e.Enabled
	}
	if e.Paths != nil {
		n.Paths = *e.Paths
	}
	if e.MTU != nil {
		n.MTU = *e.MTU
	}
	if e.TunMTU != nil {
		n.TunMTU = *e.TunMTU
	}
	if strings.TrimSpace(e.TunAddr) != "" {
		n.TunAddr = strings.TrimSpace(e.TunAddr)
	}
	if e.TCPInsecure != nil {
		n.TCPInsecure = *e.TCPInsecure
	}
	if e.FECEnabled != nil {
		n.FECEnabled = *e.FECEnabled
	}
	if e.FECGen != nil {
		n.FECGen = *e.FECGen
	}
	if e.FECMin != nil {
		n.FECMin = *e.FECMin
	}
	if e.FECTarget != nil {
		n.FECTarget = *e.FECTarget
	}
	if e.FECHARQ != nil {
		n.FECHARQ = *e.FECHARQ
	}
	if e.CCEnabled != nil {
		n.CCEnabled = *e.CCEnabled
	}
	if e.StreamsTCP != nil {
		n.StreamsTCP = *e.StreamsTCP
	}
	if e.StreamsUDP != nil {
		n.StreamsUDP = *e.StreamsUDP
	}
	if e.Reorder != nil {
		n.Reorder = *e.Reorder
	}
	if strings.TrimSpace(e.ReorderHold) != "" {
		n.ReorderHold = strings.TrimSpace(e.ReorderHold)
	}
	if e.ReorderDepth != nil {
		n.ReorderDepth = *e.ReorderDepth
	}
	if strings.TrimSpace(e.Keepalive) != "" {
		n.Keepalive = strings.TrimSpace(e.Keepalive)
	}
	if e.PMTU != nil {
		n.PMTU = *e.PMTU
	}
	if e.Calibrate != nil {
		n.Calibrate = *e.Calibrate
	}
	if strings.TrimSpace(e.Window) != "" {
		n.Window = strings.TrimSpace(e.Window)
	}
	if strings.TrimSpace(e.Policy) != "" {
		n.Policy = strings.TrimSpace(e.Policy)
	}
	if strings.TrimSpace(e.MaxRate) != "" {
		n.MaxRate = strings.TrimSpace(e.MaxRate)
	}
	if strings.TrimSpace(e.ConnWindow) != "" {
		n.ConnWindow = strings.TrimSpace(e.ConnWindow)
	}
	if strings.TrimSpace(e.Hop) != "" {
		n.Hop = strings.TrimSpace(e.Hop)
	}
	if strings.TrimSpace(e.AppsSmartDNS) != "" {
		n.AppsSmartDNS = strings.TrimSpace(e.AppsSmartDNS)
	}
}
