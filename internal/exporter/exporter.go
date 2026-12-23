package exporter

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/oslo254804746/tsubasa-manager/internal/node"
	"gopkg.in/yaml.v3"
)

// Options controls exported client configuration generation.
type Options struct {
	ServerHost     string // "127.0.0.1", LAN IP, or public IP/domain
	AuthUser       string // SOCKS5 username (device/user name)
	AuthPassword   string // SOCKS5 password or yb_ key (NEVER Tsubasa server password!)
	ProviderURL    string // Full HTTP(S) URL to /sub/provider?token=...
	TargetGroup    string // For Clash Verge JS extend script
	ProviderName   string // Defaults to "tsubasa" / "Tsubasa-Local"
	InlineMode     bool   // For verge.js: inline payload vs HTTP provider
	MixedPort      int    // Defaults to 7890
	ExposureMode   string // "local" | "lan" | "public"
	TLSEnabled     bool   // Wrap client->bridge connection with TLS
	SkipCertVerify bool   // Set skip-cert-verify / tls.insecure when using self-signed cert
	TLSServerName  string // Optional TLS SNI / server_name
	TLSFingerprint string // Optional SHA-256 certificate fingerprint
}

type clashProxy struct {
	Name           string `yaml:"name"`
	Type           string `yaml:"type"`
	Server         string `yaml:"server"`
	Port           int    `yaml:"port"`
	UDP            bool   `yaml:"udp"`
	Username       string `yaml:"username,omitempty"`
	Password       string `yaml:"password,omitempty"`
	TLS            bool   `yaml:"tls,omitempty"`
	SkipCertVerify bool   `yaml:"skip-cert-verify,omitempty"`
	Fingerprint    string `yaml:"fingerprint,omitempty"`
}

type clashGroup struct {
	Name      string   `yaml:"name"`
	Type      string   `yaml:"type"`
	Proxies   []string `yaml:"proxies,omitempty"`
	Use       []string `yaml:"use,omitempty"`
	URL       string   `yaml:"url,omitempty"`
	Interval  int      `yaml:"interval,omitempty"`
	Tolerance int      `yaml:"tolerance,omitempty"`
}

type clashConfig struct {
	MixedPort   int          `yaml:"mixed-port,omitempty"`
	AllowLAN    bool         `yaml:"allow-lan"`
	Mode        string       `yaml:"mode"`
	LogLevel    string       `yaml:"log-level,omitempty"`
	TUN         *clashTUN    `yaml:"tun,omitempty"`
	Proxies     []clashProxy `yaml:"proxies"`
	ProxyGroups []clashGroup `yaml:"proxy-groups"`
	Rules       []string     `yaml:"rules"`
}

type clashTUN struct {
	Enable              bool     `yaml:"enable"`
	Stack               string   `yaml:"stack,omitempty"`
	AutoRoute           bool     `yaml:"auto-route,omitempty"`
	RouteExcludeAddress []string `yaml:"route-exclude-address,omitempty"`
}

func activeNodes(nodes []node.Node) []node.Node {
	out := make([]node.Node, 0, len(nodes))
	for _, n := range nodes {
		if n.Enabled && n.SocksPort > 0 {
			out = append(out, n)
		}
	}
	return out
}

func normalizeServerHost(raw string) string {
	h := strings.TrimSpace(raw)
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		inner := h[1 : len(h)-1]
		if _, err := netip.ParseAddr(inner); err == nil {
			return inner
		}
	}
	return h
}

func buildProxies(nodes []node.Node, opts Options) ([]clashProxy, []string) {
	host := normalizeServerHost(opts.ServerHost)
	if host == "" {
		host = "127.0.0.1"
	}
	usedNames := make(map[string]int)
	proxies := make([]clashProxy, 0, len(nodes))
	names := make([]string, 0, len(nodes))
	for _, n := range activeNodes(nodes) {
		name := uniqueName(n.Name, usedNames)
		p := clashProxy{
			Name:   name,
			Type:   "socks5",
			Server: host,
			Port:   n.SocksPort,
			UDP:    true,
		}
		if opts.AuthPassword != "" {
			p.Username = opts.AuthUser
			if p.Username == "" {
				p.Username = "device"
			}
			p.Password = opts.AuthPassword
		}
		if opts.TLSEnabled {
			p.TLS = true
			p.SkipCertVerify = opts.SkipCertVerify
			if fp := strings.TrimSpace(opts.TLSFingerprint); fp != "" {
				p.Fingerprint = fp
			}
		}
		proxies = append(proxies, p)
		names = append(names, name)
	}
	return proxies, names
}

func uniqueName(base string, used map[string]int) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = "Tsubasa-Node"
	}
	// Reserve top-level group names
	if base == "Tsubasa" || base == "DIRECT" || base == "REJECT" {
		base = base + "-Node"
	}
	cnt := used[base]
	used[base] = cnt + 1
	if cnt == 0 {
		return base
	}
	return fmt.Sprintf("%s #%d", base, cnt+1)
}

func bypassTargets(nodes []node.Node, opts Options) (cidrs []string, domains []string) {
	seenCIDR := make(map[string]bool)
	seenDomain := make(map[string]bool)
	addHost := func(raw string) {
		h := normalizeServerHost(raw)
		if h == "" {
			return
		}
		if ip, err := netip.ParseAddr(h); err == nil {
			ip = ip.Unmap()
			c := ip.String() + "/32"
			if ip.Is6() {
				c = ip.String() + "/128"
			}
			if !seenCIDR[c] {
				seenCIDR[c] = true
				cidrs = append(cidrs, c)
			}
		} else if !seenDomain[h] {
			seenDomain[h] = true
			domains = append(domains, h)
		}
	}

	if strings.EqualFold(strings.TrimSpace(opts.ExposureMode), "public") {
		addHost(opts.ServerHost)
	} else {
		for _, n := range activeNodes(nodes) {
			addHost(n.ServerHost)
		}
	}
	slices.Sort(cidrs)
	slices.Sort(domains)
	return cidrs, domains
}

func bypassInfo(nodes []node.Node, opts Options) (rules []string, excludeCIDRs []string) {
	cidrs, domains := bypassTargets(nodes, opts)
	for _, c := range cidrs {
		if strings.Contains(c, ":") {
			rules = append(rules, "IP-CIDR6,"+c+",DIRECT,no-resolve")
		} else {
			rules = append(rules, "IP-CIDR,"+c+",DIRECT,no-resolve")
		}
	}
	for _, d := range domains {
		rules = append(rules, "DOMAIN,"+d+",DIRECT")
	}
	slices.Sort(rules)
	return rules, cidrs
}

func buildFullClashConfig(nodes []node.Node, opts Options, includeTUNExclude bool) clashConfig {
	proxies, names := buildProxies(nodes, opts)
	mixedPort := opts.MixedPort
	if mixedPort <= 0 {
		mixedPort = 7890
	}

	// Build groups: Tsubasa (select), auto (url-test), fallback, plus custom node groups
	selectList := make([]string, 0, len(names)+3)
	if len(names) > 0 {
		selectList = append(selectList, "♻️ 自动选择", "⚡ 故障转移")
		selectList = append(selectList, names...)
	}
	selectList = append(selectList, "DIRECT")

	groups := []clashGroup{
		{
			Name:    "Tsubasa",
			Type:    "select",
			Proxies: selectList,
		},
	}
	if len(names) > 0 {
		groups = append(groups,
			clashGroup{
				Name:      "♻️ 自动选择",
				Type:      "url-test",
				Proxies:   names,
				URL:       "https://www.gstatic.com/generate_204",
				Interval:  300,
				Tolerance: 50,
			},
			clashGroup{
				Name:     "⚡ 故障转移",
				Type:     "fallback",
				Proxies:  names,
				URL:      "https://www.gstatic.com/generate_204",
				Interval: 300,
			},
		)
	}

	// Per-group select lists if multiple user groups exist
	byGroup := make(map[string][]string)
	for i, n := range activeNodes(nodes) {
		g := strings.TrimSpace(n.GroupName)
		if g == "" || g == "默认分组" || g == "Tsubasa" {
			continue
		}
		if i < len(names) {
			byGroup[g] = append(byGroup[g], names[i])
		}
	}
	groupKeys := make([]string, 0, len(byGroup))
	for k := range byGroup {
		groupKeys = append(groupKeys, k)
	}
	slices.Sort(groupKeys)
	for _, g := range groupKeys {
		groups = append(groups, clashGroup{
			Name:    g,
			Type:    "select",
			Proxies: byGroup[g],
		})
	}

	bypassRules, excludeCIDRs := bypassInfo(nodes, opts)
	rules := append([]string{}, bypassRules...)
	// Explicit private CIDRs without GEOIP dependency so standalone `mihomo -t` passes cleanly.
	rules = append(rules,
		"IP-CIDR,127.0.0.0/8,DIRECT,no-resolve",
		"IP-CIDR,10.0.0.0/8,DIRECT,no-resolve",
		"IP-CIDR,172.16.0.0/12,DIRECT,no-resolve",
		"IP-CIDR,192.168.0.0/16,DIRECT,no-resolve",
		"IP-CIDR6,::1/128,DIRECT,no-resolve",
		"IP-CIDR6,fc00::/7,DIRECT,no-resolve",
		"MATCH,Tsubasa",
	)

	cfg := clashConfig{
		MixedPort:   mixedPort,
		AllowLAN:    false,
		Mode:        "rule",
		LogLevel:    "info",
		Proxies:     proxies,
		ProxyGroups: groups,
		Rules:       rules,
	}
	if includeTUNExclude && len(excludeCIDRs) > 0 {
		cfg.TUN = &clashTUN{
			Enable:              false,
			Stack:               "system",
			AutoRoute:           true,
			RouteExcludeAddress: excludeCIDRs,
		}
	}
	return cfg
}

// ExportClash renders a complete Clash-compatible YAML configuration.
func ExportClash(nodes []node.Node, opts Options) (string, error) {
	cfg := buildFullClashConfig(nodes, opts, false)
	b, err := yaml.Marshal(cfg)
	if err != nil {
		return "", err
	}
	return "# Generated by Tsubasa Manager (Clash full subscription)\n" + string(b), nil
}

// ExportMihomo renders a complete Mihomo YAML configuration including tun.route-exclude-address.
func ExportMihomo(nodes []node.Node, opts Options) (string, error) {
	cfg := buildFullClashConfig(nodes, opts, true)
	b, err := yaml.Marshal(cfg)
	if err != nil {
		return "", err
	}
	return "# Generated by Tsubasa Manager (Mihomo full subscription)\n" + string(b), nil
}

// ExportProvider renders a Clash/Mihomo Proxy Provider YAML file (proxies only).
func ExportProvider(nodes []node.Node, opts Options) (string, error) {
	proxies, _ := buildProxies(nodes, opts)
	payload := struct {
		Proxies []clashProxy `yaml:"proxies"`
	}{
		Proxies: proxies,
	}
	b, err := yaml.Marshal(payload)
	if err != nil {
		return "", err
	}
	return "# Generated by Tsubasa Manager (Proxy Provider)\n" + string(b), nil
}

// ExportProviderSnippet returns a copy-pasteable YAML snippet referencing the HTTP proxy-provider.
func ExportProviderSnippet(nodes []node.Node, opts Options) string {
	pname := opts.ProviderName
	if pname == "" {
		pname = "tsubasa"
	}
	bypassRules, excludeCIDRs := bypassInfo(nodes, opts)
	var b strings.Builder
	b.WriteString("proxy-providers:\n")
	fmt.Fprintf(&b, "  %s:\n", pname)
	b.WriteString("    type: http\n")
	fmt.Fprintf(&b, "    url: %q\n", opts.ProviderURL)
	b.WriteString("    interval: 3600\n")
	fmt.Fprintf(&b, "    path: ./providers/%s.yaml\n", pname)
	b.WriteString("    health-check:\n")
	b.WriteString("      enable: true\n")
	b.WriteString("      url: https://www.gstatic.com/generate_204\n")
	b.WriteString("      interval: 300\n\n")
	b.WriteString("proxy-groups:\n")
	b.WriteString("  - name: Tsubasa\n")
	b.WriteString("    type: select\n")
	b.WriteString("    use:\n")
	fmt.Fprintf(&b, "      - %s\n\n", pname)
	if len(bypassRules) > 0 {
		b.WriteString("# 防回环直连规则（请置于规则列表顶部）\nrules:\n")
		for _, r := range bypassRules {
			fmt.Fprintf(&b, "  - %s\n", r)
		}
	}
	if len(excludeCIDRs) > 0 {
		b.WriteString("\n# TUN 模式排除服务器地址，避免路由回环\ntun:\n  route-exclude-address:\n")
		for _, c := range excludeCIDRs {
			fmt.Fprintf(&b, "    - %s\n", c)
		}
	}
	return b.String()
}

// ExportVergeJS renders an idempotent Clash Verge Rev extension script.
// Repeated executions never duplicate providers, group references, DIRECT rules, or TUN exclusions.
func ExportVergeJS(nodes []node.Node, opts Options) string {
	proxies, _ := buildProxies(nodes, opts)
	bypassRules, excludeCIDRs := bypassInfo(nodes, opts)
	providerName := strings.TrimSpace(opts.ProviderName)
	if providerName == "" {
		providerName = "Tsubasa-Local"
	}
	targetGroup := strings.TrimSpace(opts.TargetGroup)

	// Convert proxies to JS-friendly maps (without Tsubasa server password).
	payloadList := make([]map[string]any, 0, len(proxies))
	for _, p := range proxies {
		m := map[string]any{
			"name":   p.Name,
			"type":   p.Type,
			"server": p.Server,
			"port":   p.Port,
			"udp":    p.UDP,
		}
		if p.Password != "" {
			m["username"] = p.Username
			m["password"] = p.Password
		}
		if p.TLS {
			m["tls"] = true
			if p.SkipCertVerify {
				m["skip-cert-verify"] = true
			}
			if p.Fingerprint != "" {
				m["fingerprint"] = p.Fingerprint
			}
		}
		payloadList = append(payloadList, m)
	}
	payloadJSON, _ := json.MarshalIndent(payloadList, "  ", "  ")
	rulesJSON, _ := json.Marshal(bypassRules)
	excludesJSON, _ := json.Marshal(excludeCIDRs)

	providerObj := fmt.Sprintf(`{
    type: "http",
    url: %s,
    interval: 3600,
    path: "./providers/%s.yaml",
    "health-check": { enable: true, url: "https://www.gstatic.com/generate_204", interval: 300 }
  }`, strconv.Quote(opts.ProviderURL), strings.ToLower(providerName))

	if opts.InlineMode || opts.ProviderURL == "" {
		providerObj = fmt.Sprintf(`{
    type: "inline",
    payload: %s
  }`, string(payloadJSON))
	}

	return fmt.Sprintf(`// Tsubasa Manager 自动生成的 Clash Verge Rev 扩展脚本（支持幂等重复执行）
// 不包含任何 Tsubasa 服务器密码，仅通过本地/局域网 SOCKS5 桥接。
function main(config) {
  const providerName = %s;
  const preferredGroup = %s;
  const providerConfig = %s;
  const bypassRules = %s;
  const excludeCIDRs = %s;

  // 1. 写入或幂等更新 proxy-provider
  const providers = config["proxy-providers"] || {};
  providers[providerName] = providerConfig;
  config["proxy-providers"] = providers;

  // 2. 关联到指定策略组（未指定时优先匹配首个 select 策略组，或创建 Tsubasa 组）
  const groups = Array.isArray(config["proxy-groups"]) ? config["proxy-groups"] : [];
  let target = null;
  if (preferredGroup) {
    target = groups.find(g => g && g.name === preferredGroup);
  }
  if (!target) {
    target = groups.find(g => g && g.type === "select");
  }
  if (!target) {
    target = { name: preferredGroup || "Tsubasa", type: "select", use: [] };
    groups.unshift(target);
  }
  if (!target["include-all"] && !target["include-all-providers"]) {
    const use = Array.isArray(target.use) ? target.use : [];
    if (!use.includes(providerName)) {
      target.use = [...use, providerName];
    }
  }
  // 避免同名冲突：若存在与 providerName 重名的直连节点提示保留原有节点
  config["proxy-groups"] = groups;

  // 3. 置顶服务器防回环直连规则（先去重再前置）
  const existingRules = Array.isArray(config.rules) ? config.rules : [];
  const bypassSet = new Set(bypassRules);
  config.rules = [...bypassRules, ...existingRules.filter(r => !bypassSet.has(r))];

  // 4. 在 TUN route-exclude-address 中去重追加服务器 IP，避免 TUN 路由回环
  if (excludeCIDRs.length > 0) {
    const tun = config.tun && typeof config.tun === "object" ? config.tun : {};
    const cur = Array.isArray(tun["route-exclude-address"]) ? tun["route-exclude-address"] : [];
    const merged = [...cur];
    for (const cidr of excludeCIDRs) {
      if (!merged.includes(cidr)) merged.push(cidr);
    }
    tun["route-exclude-address"] = merged;
    config.tun = tun;
  }

  return config;
}
`, strconv.Quote(providerName), strconv.Quote(targetGroup), providerObj, string(rulesJSON), string(excludesJSON))
}

// ExportV2Ray renders a Base64-encoded list of v2rayNG-compatible socks:// URIs.
// Verified against 2dust/v2rayNG SocksFmt.kt:
//   - with auth: socks://<base64url(user:pass)>@host:port#<escaped_name>
//   - without auth: socks://host:port#<escaped_name>
func ExportV2Ray(nodes []node.Node, opts Options) (string, error) {
	if opts.TLSEnabled {
		return "", fmt.Errorf("v2rayNG 的 socks:// 链接无法表示网关 TLS，请使用 Mihomo 或 sing-box")
	}
	host := normalizeServerHost(opts.ServerHost)
	if host == "" {
		host = "127.0.0.1"
	}
	usedNames := make(map[string]int)
	var lines []string
	for _, n := range activeNodes(nodes) {
		name := uniqueName(n.Name, usedNames)
		frag := url.QueryEscape(name)
		frag = strings.ReplaceAll(frag, "+", "%20")
		hp := net.JoinHostPort(host, strconv.Itoa(n.SocksPort))
		if opts.AuthPassword != "" {
			user := opts.AuthUser
			if user == "" {
				user = "device"
			}
			creds := base64.URLEncoding.WithPadding(base64.NoPadding).EncodeToString([]byte(user + ":" + opts.AuthPassword))
			lines = append(lines, fmt.Sprintf("socks://%s@%s#%s", creds, hp, frag))
		} else {
			lines = append(lines, fmt.Sprintf("socks://%s#%s", hp, frag))
		}
	}
	raw := strings.Join(lines, "\n")
	return base64.StdEncoding.EncodeToString([]byte(raw)), nil
}

// ExportSingBox renders a modern sing-box v1.12+/v1.14 JSON configuration.
func ExportSingBox(nodes []node.Node, opts Options) (string, error) {
	host := normalizeServerHost(opts.ServerHost)
	if host == "" {
		host = "127.0.0.1"
	}
	mixedPort := opts.MixedPort
	if mixedPort <= 0 {
		mixedPort = 7890
	}
	usedNames := make(map[string]int)
	var tags []string
	var nodeOutbounds []map[string]any

	for _, n := range activeNodes(nodes) {
		tag := uniqueName(n.Name, usedNames)
		tags = append(tags, tag)
		var ob map[string]any
		if opts.TLSEnabled {
			tlsCfg := map[string]any{
				"enabled": true,
			}
			if opts.SkipCertVerify {
				tlsCfg["insecure"] = true
			}
			if sni := strings.TrimSpace(opts.TLSServerName); sni != "" {
				tlsCfg["server_name"] = sni
			}
			ob = map[string]any{
				"type":        "http",
				"tag":         tag,
				"server":      host,
				"server_port": n.SocksPort,
				"tls":         tlsCfg,
			}
		} else {
			ob = map[string]any{
				"type":        "socks",
				"tag":         tag,
				"server":      host,
				"server_port": n.SocksPort,
				"version":     "5",
			}
		}
		if opts.AuthPassword != "" {
			user := opts.AuthUser
			if user == "" {
				user = "device"
			}
			ob["username"] = user
			ob["password"] = opts.AuthPassword
		}
		nodeOutbounds = append(nodeOutbounds, ob)
	}
	bypassIPs, bypassDomains := bypassTargets(nodes, opts)

	selectorTags := append([]string{}, tags...)
	if len(tags) > 0 {
		selectorTags = append([]string{"auto"}, selectorTags...)
	}
	selectorTags = append(selectorTags, "direct")

	outbounds := []map[string]any{
		{
			"type":      "selector",
			"tag":       "Tsubasa",
			"outbounds": selectorTags,
			"default":   selectorTags[0],
		},
	}
	if len(tags) > 0 {
		outbounds = append(outbounds, map[string]any{
			"type":      "urltest",
			"tag":       "auto",
			"outbounds": tags,
			"url":       "https://www.gstatic.com/generate_204",
			"interval":  "5m",
			"tolerance": 50,
		})
	}
	outbounds = append(outbounds, nodeOutbounds...)
	outbounds = append(outbounds, map[string]any{
		"type": "direct",
		"tag":  "direct",
	})

	routeRules := []map[string]any{
		{"ip_is_private": true, "outbound": "direct"},
	}
	if len(bypassIPs) > 0 {
		routeRules = append([]map[string]any{{"ip_cidr": bypassIPs, "outbound": "direct"}}, routeRules...)
	}
	if len(bypassDomains) > 0 {
		routeRules = append([]map[string]any{{"domain": bypassDomains, "outbound": "direct"}}, routeRules...)
	}

	cfg := map[string]any{
		"log": map[string]any{"level": "info"},
		"inbounds": []map[string]any{
			{
				"type":        "mixed",
				"tag":         "mixed-in",
				"listen":      "127.0.0.1",
				"listen_port": mixedPort,
			},
		},
		"outbounds": outbounds,
		"route": map[string]any{
			"rules": routeRules,
			"final": "Tsubasa",
		},
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b) + "\n", nil
}
