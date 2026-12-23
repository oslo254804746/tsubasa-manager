package config

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	StartupManual   = "manual"
	StartupAll      = "all"
	StartupOnDemand = "on_demand"

	ExposureLocal  = "local"
	ExposureLAN    = "lan"
	ExposurePublic = "public"
)

// ExportRule defines a declarative client configuration export target.
type ExportRule struct {
	Format      string `json:"format" yaml:"format"`
	Output      string `json:"output" yaml:"output"`
	Mode        string `json:"mode,omitempty" yaml:"mode,omitempty"`
	User        string `json:"user,omitempty" yaml:"user,omitempty"`
	TargetGroup string `json:"target_group,omitempty" yaml:"target_group,omitempty"`
	Inline      bool   `json:"inline,omitempty" yaml:"inline,omitempty"`
}

// Settings holds persisted manager configuration.
type Settings struct {
	WebListen           string       `json:"web_listen"`
	SubListen           string       `json:"sub_listen"`
	SocksPortStart      int          `json:"socks_port_start"`
	SocksPortEnd        int          `json:"socks_port_end"`
	ControlPortStart    int          `json:"control_port_start"`
	ControlPortEnd      int          `json:"control_port_end"`
	StartupMode         string       `json:"startup_mode"`
	IdleTimeoutSec      int          `json:"idle_timeout_sec"`
	MaxRetries          int          `json:"max_retries"`
	LANEnabled          bool         `json:"lan_enabled"`
	LANBindAddr         string       `json:"lan_bind_addr"`
	LANPublishHost      string       `json:"lan_publish_host"`
	SocksAllowCIDRs     []string     `json:"socks_allow_cidrs"`
	SocksNoKeyIPs       []string     `json:"socks_no_key_ips"`
	ProbeURL            string       `json:"probe_url"`
	UDPProbeTarget      string       `json:"udp_probe_target"`
	SpeedtestURL        string       `json:"speedtest_url"`
	AllowPrivateSubURLs bool         `json:"allow_private_sub_urls"`
	GlobalSubToken      string       `json:"global_sub_token,omitempty"`
	AdminPasswordHash   string       `json:"-"`
	ActiveEnginePath    string       `json:"active_engine_path"`
	ActiveEngineVersion string       `json:"active_engine_version"`
	APIEnabled          bool         `json:"api_enabled"`
	APISecret           string       `json:"api_secret,omitempty"`
	APICORSOrigins      []string     `json:"api_cors_origins"`
	APIExternalUI       string       `json:"api_external_ui"`
	APIExternalUIURL    string       `json:"api_external_ui_url"`
	SubEnabled          bool         `json:"sub_enabled"`
	SubBaseURL          string       `json:"sub_base_url"`
	MonitorEnabled      bool         `json:"monitor_enabled"`
	EnginePath          string       `json:"engine_path"`
	EngineAutoDownload  bool         `json:"engine_auto_download"`
	EngineVersion       string       `json:"engine_version"`
	ExposureMode        string       `json:"exposure_mode"`
	TLSEnabled          bool         `json:"tls_enabled"`
	TLSCertFile         string       `json:"tls_cert_file"`
	TLSKeyFile          string       `json:"tls_key_file"`
	TLSSelfSigned       bool         `json:"tls_self_signed"`
	TLSSNI              string       `json:"tls_sni"`
	Exports             []ExportRule `json:"exports"`
}

// DefaultSettings returns safe loopback-first defaults.
func DefaultSettings() Settings {
	return Settings{
		WebListen:           "127.0.0.1:18080",
		SubListen:           "127.0.0.1:18081",
		SocksPortStart:      21000,
		SocksPortEnd:        21999,
		ControlPortStart:    22000,
		ControlPortEnd:      22999,
		StartupMode:         StartupManual,
		IdleTimeoutSec:      300,
		MaxRetries:          5,
		LANEnabled:          false,
		LANBindAddr:         "0.0.0.0",
		LANPublishHost:      "",
		SocksAllowCIDRs:     []string{},
		SocksNoKeyIPs:       []string{},
		ProbeURL:            "https://www.gstatic.com/generate_204",
		UDPProbeTarget:      "1.1.1.1:53",
		SpeedtestURL:        "https://speed.cloudflare.com/__down?bytes=10000000",
		AllowPrivateSubURLs: false,
		APIEnabled:          true,
		APICORSOrigins:      []string{"*"},
		SubEnabled:          true,
		MonitorEnabled:      true,
		EngineVersion:       "latest",
		ExposureMode:        ExposureLocal,
		Exports:             []ExportRule{},
	}
}

// APISecretFromEnv is the fallback when api.secret is unset.
func APISecretFromEnv() string {
	if secret := strings.TrimSpace(os.Getenv("TSUBASA_API_SECRET")); secret != "" {
		return secret
	}
	return strings.TrimSpace(os.Getenv("TSUBASA_MANAGER_PASSWORD"))
}

// Normalize reconciles ExposureMode/LANEnabled and fills safe non-nil defaults.
func (s *Settings) Normalize() {
	s.ExposureMode = strings.ToLower(strings.TrimSpace(s.ExposureMode))
	if s.ExposureMode == "" {
		if s.LANEnabled {
			s.ExposureMode = ExposureLAN
		} else {
			s.ExposureMode = ExposureLocal
		}
	}
	s.LANEnabled = s.ExposureMode == ExposureLAN || s.ExposureMode == ExposurePublic
	if s.SocksAllowCIDRs == nil {
		s.SocksAllowCIDRs = []string{}
	}
	if s.SocksNoKeyIPs == nil {
		s.SocksNoKeyIPs = []string{}
	}
	if s.APICORSOrigins == nil {
		s.APICORSOrigins = []string{"*"}
	}
	if s.Exports == nil {
		s.Exports = []ExportRule{}
	}
	if strings.TrimSpace(s.EngineVersion) == "" {
		s.EngineVersion = "latest"
	}
	if strings.TrimSpace(s.LANBindAddr) == "" {
		s.LANBindAddr = "0.0.0.0"
	}
	if strings.TrimSpace(s.WebListen) == "" {
		s.WebListen = "127.0.0.1:18080"
	}
	if strings.TrimSpace(s.SubListen) == "" {
		s.SubListen = "127.0.0.1:18081"
	}
}

// IsLoopbackListen reports whether a host:port (or bare host) listens exclusively on loopback.
func IsLoopbackListen(addr string) bool {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return false
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return ip.Unmap().IsLoopback()
}

func (s Settings) effectiveExposure() string {
	m := strings.ToLower(strings.TrimSpace(s.ExposureMode))
	if m == "" {
		if s.LANEnabled {
			return ExposureLAN
		}
		return ExposureLocal
	}
	return m
}

// EffectiveSubListen returns the subscription server bind address based on ExposureMode/LANEnabled.
func (s Settings) EffectiveSubListen() string {
	mode := s.effectiveExposure()
	exposed := mode == ExposureLAN || mode == ExposurePublic
	host, port, err := net.SplitHostPort(s.SubListen)
	if err != nil {
		if exposed {
			return net.JoinHostPort(orDefault(s.LANBindAddr, "0.0.0.0"), "18081")
		}
		return "127.0.0.1:18081"
	}
	if !exposed {
		return net.JoinHostPort("127.0.0.1", port)
	}
	if strings.TrimSpace(host) == "" || IsLoopbackListen(s.SubListen) {
		return net.JoinHostPort(orDefault(s.LANBindAddr, "0.0.0.0"), port)
	}
	return s.SubListen
}

// EffectiveSocksBindHost returns the bind IP for Yamabiko/on-demand SOCKS listeners.
func (s Settings) EffectiveSocksBindHost() string {
	mode := s.effectiveExposure()
	if mode != ExposureLAN && mode != ExposurePublic {
		return "127.0.0.1"
	}
	return orDefault(strings.TrimSpace(s.LANBindAddr), "0.0.0.0")
}

// EffectivePublishHost returns the server host advertised in exported subscriptions.
func (s Settings) EffectivePublishHost(mode string) string {
	eff := strings.ToLower(strings.TrimSpace(mode))
	if eff == "" {
		eff = s.effectiveExposure()
	}
	if eff == ExposureLAN || eff == ExposurePublic {
		if h := strings.TrimSpace(s.LANPublishHost); h != "" {
			return h
		}
		ifaddrs := ListLANInterfaces()
		for _, nic := range ifaddrs {
			if nic.Family == "ipv4" {
				return nic.IP
			}
		}
		if len(ifaddrs) > 0 {
			return ifaddrs[0].IP
		}
	}
	return "127.0.0.1"
}

var validExportFormats = map[string]bool{
	"clash":    true,
	"mihomo":   true,
	"provider": true,
	"verge-js": true,
	"verge":    true,
	"v2ray":    true,
	"singbox":  true,
}

// Validate checks port ranges, addresses, TLS/API security rules, exports, and enum values.
func (s Settings) Validate() error {
	if s.SocksPortStart < 1024 || s.SocksPortEnd > 65535 || s.SocksPortStart >= s.SocksPortEnd {
		return errInvalid("SOCKS 端口范围必须在 1024..65535 且起始端口小于结束端口")
	}
	if s.ControlPortStart < 1024 || s.ControlPortEnd > 65535 || s.ControlPortStart >= s.ControlPortEnd {
		return errInvalid("控制端口范围必须在 1024..65535 且起始端口小于结束端口")
	}
	if s.SocksPortStart <= s.ControlPortEnd && s.ControlPortStart <= s.SocksPortEnd {
		return errInvalid("SOCKS 端口范围与控制端口范围不能重叠")
	}
	if s.StartupMode != StartupManual && s.StartupMode != StartupAll && s.StartupMode != StartupOnDemand {
		return errInvalid("运行模式必须为 manual、all 或 on_demand")
	}
	if s.IdleTimeoutSec < 10 || s.IdleTimeoutSec > 86400 {
		return errInvalid("按需空闲回收时间必须在 10..86400 秒之间")
	}
	if s.MaxRetries < 0 || s.MaxRetries > 50 {
		return errInvalid("最大重试次数必须在 0..50 之间")
	}
	mode := strings.ToLower(strings.TrimSpace(s.ExposureMode))
	if mode != ExposureLocal && mode != ExposureLAN && mode != ExposurePublic {
		return errInvalid("暴露模式必须为 local、lan 或 public")
	}
	if _, _, err := net.SplitHostPort(s.WebListen); err != nil {
		return errInvalid("Web 监听地址格式必须为 host:port")
	}
	if s.APIEnabled && !IsLoopbackListen(s.WebListen) && strings.TrimSpace(s.APISecret) == "" {
		return errInvalid("Controller API 监听非回环地址时必须设置 api.secret")
	}
	if _, _, err := net.SplitHostPort(s.SubListen); err != nil {
		return errInvalid("订阅监听地址格式必须为 host:port")
	}
	if (mode == ExposureLAN || mode == ExposurePublic || s.LANEnabled) && strings.TrimSpace(s.LANBindAddr) != "" {
		if _, err := netip.ParseAddr(strings.TrimSpace(s.LANBindAddr)); err != nil {
			return errInvalid("局域网/公网绑定地址必须是有效的 IP 地址")
		}
	}
	if s.TLSEnabled {
		hasCertPair := strings.TrimSpace(s.TLSCertFile) != "" && strings.TrimSpace(s.TLSKeyFile) != ""
		if !hasCertPair && !s.TLSSelfSigned {
			return errInvalid("启用 TLS 时必须同时提供 tls_cert_file 与 tls_key_file，或启用 tls_self_signed")
		}
	}
	for _, exp := range s.Exports {
		fmtName := strings.ToLower(strings.TrimSpace(exp.Format))
		if !validExportFormats[fmtName] {
			return errInvalid("不支持的导出格式: " + exp.Format)
		}
		if strings.TrimSpace(exp.Output) == "" {
			return errInvalid("导出规则 output 不能为空")
		}
	}
	for _, raw := range s.SocksAllowCIDRs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if _, err := netip.ParsePrefix(raw); err != nil {
			if _, err2 := netip.ParseAddr(raw); err2 != nil {
				return errInvalid("socks.allow 包含无效 CIDR 或 IP: " + raw)
			}
		}
	}
	for _, raw := range s.SocksNoKeyIPs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if _, err := netip.ParsePrefix(raw); err != nil {
			if _, err2 := netip.ParseAddr(raw); err2 != nil {
				return errInvalid("socks.no-key 包含无效 CIDR 或 IP: " + raw)
			}
		}
	}
	return nil
}

// ValidationError marks user-facing validation errors.
type ValidationError struct {
	Msg string
}

func (e ValidationError) Error() string { return e.Msg }

func errInvalid(msg string) error { return ValidationError{Msg: msg} }

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

// RandomHex returns n random bytes hex-encoded.
func RandomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Paths groups runtime subdirectories under a data directory.
type Paths struct {
	Root       string
	DBFile     string
	KeyFile    string
	ConfigFile string
	Configs    string
	Certs      string
	Sockets    string
	Logs       string
	Engines    string
	Temp       string
}

// ResolvePaths computes directory paths under dataDir.
func ResolvePaths(dataDir string) Paths {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		abs = dataDir
	}
	return Paths{
		Root:       abs,
		DBFile:     filepath.Join(abs, "tsubasa-manager.db"),
		KeyFile:    filepath.Join(abs, ".master.key"),
		ConfigFile: filepath.Join(abs, "config.yaml"),
		Configs:    filepath.Join(abs, "configs"),
		Certs:      filepath.Join(abs, "certs"),
		Sockets:    filepath.Join(abs, "run"),
		Logs:       filepath.Join(abs, "logs"),
		Engines:    filepath.Join(abs, "engines"),
		Temp:       filepath.Join(abs, "tmp"),
	}
}

// LANInterface describes a selectable local network address.
type LANInterface struct {
	Name    string `json:"name"`
	IP      string `json:"ip"`
	Family  string `json:"family"`
	Private bool   `json:"private"`
}

// ListLANInterfaces returns non-loopback, non-link-local interface addresses (IPv4 first).
func ListLANInterfaces() []LANInterface {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var v4, v6 []LANInterface
	seen := make(map[string]bool)
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			addr, ok := netip.AddrFromSlice(ipnet.IP)
			if !ok {
				continue
			}
			addr = addr.Unmap()
			if addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsMulticast() || addr.IsUnspecified() {
				continue
			}
			ipStr := addr.String()
			if seen[ipStr] {
				continue
			}
			seen[ipStr] = true
			item := LANInterface{
				Name:    ifc.Name,
				IP:      ipStr,
				Family:  "ipv6",
				Private: addr.IsPrivate(),
			}
			if addr.Is4() {
				item.Family = "ipv4"
				v4 = append(v4, item)
			} else {
				v6 = append(v6, item)
			}
		}
	}
	slices.SortFunc(v4, func(a, b LANInterface) int {
		if a.Private != b.Private {
			if a.Private {
				return -1
			}
			return 1
		}
		return strings.Compare(a.IP, b.IP)
	})
	return append(v4, v6...)
}
