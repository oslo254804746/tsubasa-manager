package config

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
)

const (
	StartupManual   = "manual"
	StartupAll      = "all"
	StartupOnDemand = "on_demand"
)

// Settings holds persisted manager configuration.
type Settings struct {
	WebListen           string   `json:"web_listen"`
	SubListen           string   `json:"sub_listen"`
	SocksPortStart      int      `json:"socks_port_start"`
	SocksPortEnd        int      `json:"socks_port_end"`
	ControlPortStart    int      `json:"control_port_start"`
	ControlPortEnd      int      `json:"control_port_end"`
	StartupMode         string   `json:"startup_mode"`
	IdleTimeoutSec      int      `json:"idle_timeout_sec"`
	MaxRetries          int      `json:"max_retries"`
	LANEnabled          bool     `json:"lan_enabled"`
	LANBindAddr         string   `json:"lan_bind_addr"`
	LANPublishHost      string   `json:"lan_publish_host"`
	SocksAllowCIDRs     []string `json:"socks_allow_cidrs"`
	SocksNoKeyIPs       []string `json:"socks_no_key_ips"`
	ProbeURL            string   `json:"probe_url"`
	UDPProbeTarget      string   `json:"udp_probe_target"`
	SpeedtestURL        string   `json:"speedtest_url"`
	AllowPrivateSubURLs bool     `json:"allow_private_sub_urls"`
	GlobalSubToken      string   `json:"global_sub_token,omitempty"`
	AdminPasswordHash   string   `json:"-"`
	ActiveEnginePath    string   `json:"active_engine_path"`
	ActiveEngineVersion string   `json:"active_engine_version"`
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
	}
}

// EffectiveSubListen returns the subscription server bind address based on LANEnabled.
func (s Settings) EffectiveSubListen() string {
	host, port, err := net.SplitHostPort(s.SubListen)
	if err != nil {
		if s.LANEnabled {
			return net.JoinHostPort(orDefault(s.LANBindAddr, "0.0.0.0"), "18081")
		}
		return "127.0.0.1:18081"
	}
	if !s.LANEnabled {
		return net.JoinHostPort("127.0.0.1", port)
	}
	if ip, err := netip.ParseAddr(host); err == nil && ip.IsLoopback() {
		return net.JoinHostPort(orDefault(s.LANBindAddr, "0.0.0.0"), port)
	}
	if strings.EqualFold(host, "localhost") {
		return net.JoinHostPort(orDefault(s.LANBindAddr, "0.0.0.0"), port)
	}
	return s.SubListen
}

// EffectiveSocksBindHost returns the bind IP for Yamabiko/on-demand SOCKS listeners.
func (s Settings) EffectiveSocksBindHost() string {
	if !s.LANEnabled {
		return "127.0.0.1"
	}
	return orDefault(strings.TrimSpace(s.LANBindAddr), "0.0.0.0")
}

// EffectivePublishHost returns the server host advertised in exported subscriptions.
func (s Settings) EffectivePublishHost(mode string) string {
	if strings.EqualFold(mode, "lan") || (mode == "" && s.LANEnabled) {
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

// Validate checks port ranges, addresses, and enum values.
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
	if _, _, err := net.SplitHostPort(s.WebListen); err != nil {
		return errInvalid("Web 监听地址格式必须为 host:port")
	}
	if _, _, err := net.SplitHostPort(s.SubListen); err != nil {
		return errInvalid("订阅监听地址格式必须为 host:port")
	}
	if s.LANEnabled && strings.TrimSpace(s.LANBindAddr) != "" {
		if _, err := netip.ParseAddr(strings.TrimSpace(s.LANBindAddr)); err != nil {
			return errInvalid("局域网绑定地址必须是有效的 IP 地址")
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
	Root     string
	DBFile   string
	KeyFile  string
	Configs  string
	Sockets  string
	Logs     string
	Engines  string
	Temp     string
}

// ResolvePaths computes directory paths under dataDir.
func ResolvePaths(dataDir string) Paths {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		abs = dataDir
	}
	return Paths{
		Root:    abs,
		DBFile:  filepath.Join(abs, "tsubasa-manager.db"),
		KeyFile: filepath.Join(abs, ".master.key"),
		Configs: filepath.Join(abs, "configs"),
		Sockets: filepath.Join(abs, "run"),
		Logs:    filepath.Join(abs, "logs"),
		Engines: filepath.Join(abs, "engines"),
		Temp:    filepath.Join(abs, "tmp"),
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
