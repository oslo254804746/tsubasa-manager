package node

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const (
	MaxBatchNodes = 4096
)

var knownQueryKeys = map[string]bool{
	"transport": true,
	"obfs":      true,
	"sni":       true,
	"look":      true,
	"via":       true,
}

// ParsedNode wraps a parsed Node together with any non-fatal conversion warnings.
type ParsedNode struct {
	Node     Node     `json:"node"`
	Warnings []string `json:"warnings"`
}

// ParseURI parses an official Yamabiko v310.29 tsubasa:// share-link.
// Format: tsubasa://PASSWORD@host:port?transport=...&obfs=...&sni=...&look=...&via=...#Name
func ParseURI(raw string) (ParsedNode, error) {
	trimmed := strings.TrimSpace(raw)
	u, err := url.Parse(trimmed)
	if err != nil {
		return ParsedNode{}, fmt.Errorf("解析链接失败: %w", err)
	}
	if !strings.EqualFold(u.Scheme, "tsubasa") {
		return ParsedNode{}, fmt.Errorf("不支持的协议头 %q，仅支持 tsubasa://", u.Scheme)
	}
	if u.Host == "" {
		return ParsedNode{}, errors.New("缺少服务器地址")
	}
	host, portStr, err := net.SplitHostPort(u.Host)
	if err != nil || strings.TrimSpace(host) == "" {
		return ParsedNode{}, fmt.Errorf("服务器地址必须为 host:port 格式: %q", u.Host)
	}
	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum <= 0 || portNum > 65535 {
		return ParsedNode{}, fmt.Errorf("端口无效: %q", portStr)
	}

	n := DefaultNode()
	n.ServerHost = strings.TrimSpace(host)
	n.ServerPort = portNum
	if u.User != nil {
		n.Password = u.User.Username()
		if suffix, ok := u.User.Password(); ok {
			n.Password += ":" + suffix
		}
		n.HasPassword = n.Password != ""
	}

	q := u.Query()
	var warnings []string

	transport := strings.ToLower(strings.TrimSpace(q.Get("transport")))
	if transport == "" {
		transport = "udp"
	}
	switch transport {
	case "udp", "tcp", "faketcp", "faketcp-auto":
	default:
		return ParsedNode{}, fmt.Errorf("不支持的 transport: %q (仅支持 udp, tcp, faketcp, faketcp-auto)", transport)
	}
	n.Transport = transport

	via := q.Get("via")
	if via != "" && transport == "tcp" {
		return ParsedNode{}, errors.New("via 中继链仅支持数据报传输，不能与 transport=tcp 同时使用")
	}
	n.Via = via
	n.HasVia = via != ""
	if via != "" {
		warnings = append(warnings, "该节点包含 via 中继链参数；已完整保留，但 Yamabiko v310.29 的单节点 SOCKS (exits) 模式暂不支持 via，启动前需升级上游或改用直连入口。")
	}

	obfsPrefix := strings.ToLower(strings.TrimSpace(q.Get("obfs")))
	switch obfsPrefix {
	case "", "none", "tls":
	default:
		return ParsedNode{}, fmt.Errorf("不支持的 obfs 参数: %q (仅支持 tls 或 none)", obfsPrefix)
	}
	if obfsPrefix == "" {
		n.ObfsEnabled = false
		n.ObfsPrefix = "none"
	} else {
		n.ObfsEnabled = obfsPrefix != "none"
		n.ObfsPrefix = obfsPrefix
	}

	sni := strings.TrimSpace(q.Get("sni"))
	look := strings.ToLower(strings.TrimSpace(q.Get("look")))
	switch look {
	case "":
		n.Look = ""
		if sni != "" {
			n.TCPSNI = sni
		}
	case "quic", "tls":
		allowed := map[string][]string{
			"quic": {"udp", "faketcp-auto"},
			"tls":  {"tcp", "faketcp"},
		}[look]
		if sni == "" {
			return ParsedNode{}, fmt.Errorf("look=%s 必须同时指定 sni 参数", look)
		}
		if !slices.Contains(allowed, transport) {
			return ParsedNode{}, fmt.Errorf("look=%s 仅适用于 %v，不能用于 %q", look, allowed, transport)
		}
		if n.ObfsEnabled {
			return ParsedNode{}, fmt.Errorf("look=%s 会替代外层混淆，不能与 obfs=tls 同时开启", look)
		}
		n.Look = look
		n.LookName = sni
	default:
		return ParsedNode{}, fmt.Errorf("不支持的 look 参数: %q (仅支持 quic 或 tls)", look)
	}

	// Preserve unknown query parameters as explicit warnings instead of silently dropping.
	var unknownKeys []string
	for k := range q {
		if !knownQueryKeys[strings.ToLower(k)] {
			unknownKeys = append(unknownKeys, k+"="+q.Get(k))
		}
	}
	if len(unknownKeys) > 0 {
		slices.Sort(unknownKeys)
		warnings = append(warnings, "检测到未识别参数（未静默丢弃，请核对上游版本）: "+strings.Join(unknownKeys, ", "))
	}

	name := strings.TrimSpace(u.Fragment)
	if name == "" {
		name = net.JoinHostPort(n.ServerHost, strconv.Itoa(n.ServerPort))
	}
	n.Name = name
	n.Region = InferRegion(name)
	n.ImportWarnings = append([]string{}, warnings...)
	n.SourceKey = ComputeSourceKey(n)

	return ParsedNode{Node: n, Warnings: warnings}, nil
}

// ComputeSourceKey builds a stable dedup key for incremental subscription updates.
func ComputeSourceKey(n Node) string {
	raw := fmt.Sprintf("%s|%d|%s|%s|%s|%s|%s",
		strings.ToLower(strings.TrimSpace(n.ServerHost)),
		n.ServerPort,
		strings.ToLower(n.Transport),
		strings.ToLower(n.ObfsPrefix),
		strings.ToLower(n.Look),
		strings.ToLower(n.LookName),
		strings.ToLower(n.TCPSNI),
	)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:12])
}

// EncodeURI renders a Node as an official tsubasa:// share-link.
func EncodeURI(n Node) string {
	hostPort := net.JoinHostPort(n.ServerHost, strconv.Itoa(n.ServerPort))
	u := url.URL{
		Scheme:   "tsubasa",
		Host:     hostPort,
		Fragment: n.Name,
	}
	if n.Password != "" {
		u.User = url.User(n.Password)
	}
	q := url.Values{}
	if n.Transport != "" && n.Transport != "udp" {
		q.Set("transport", n.Transport)
	}
	if n.ObfsEnabled && n.Look == "" {
		p := n.ObfsPrefix
		if p == "" || p == "none" {
			p = "tls"
		}
		q.Set("obfs", p)
	}
	if n.Look != "" {
		q.Set("look", n.Look)
		if n.LookName != "" {
			q.Set("sni", n.LookName)
		}
	} else if n.TCPSNI != "" {
		q.Set("sni", n.TCPSNI)
	}
	if n.Via != "" {
		q.Set("via", n.Via)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// ParseBatch parses single/multi-line tsubasa:// links, Base64 subscriptions, or Yamabiko TOML.
func ParseBatch(input string) ([]ParsedNode, []string, error) {
	text := strings.TrimSpace(input)
	if text == "" {
		return nil, nil, errors.New("导入内容为空")
	}

	// Try Base64 decoding first (matches official yamabiko subscribe.go).
	if decoded, ok := tryBase64Subscription(text); ok {
		text = decoded
	}

	// If text contains tsubasa:// links directly (without TOML nodes= section).
	if strings.Contains(text, "tsubasa://") && !looksLikeTOML(text) {
		return parseURILines(text)
	}

	// Try Yamabiko TOML config.
	if looksLikeTOML(text) {
		return ParseYamabikoTOML(text)
	}

	return nil, nil, errors.New("未识别到有效的 tsubasa:// 分享链接、Base64 订阅或 Yamabiko TOML 配置")
}

func parseURILines(text string) ([]ParsedNode, []string, error) {
	var out []ParsedNode
	var globalWarnings []string
	for idx, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(strings.ToLower(line), "tsubasa://") {
			globalWarnings = append(globalWarnings, fmt.Sprintf("第 %d 行不是 tsubasa:// 链接，已跳过", idx+1))
			continue
		}
		pn, err := ParseURI(line)
		if err != nil {
			return nil, globalWarnings, fmt.Errorf("第 %d 行: %w", idx+1, err)
		}
		out = append(out, pn)
		if len(out) > MaxBatchNodes {
			return nil, globalWarnings, fmt.Errorf("单次导入节点数量超过上限 %d", MaxBatchNodes)
		}
	}
	if len(out) == 0 {
		return nil, globalWarnings, errors.New("未找到任何有效的 tsubasa:// 节点")
	}
	return out, globalWarnings, nil
}

func tryBase64Subscription(text string) (string, bool) {
	if strings.Contains(text, "tsubasa://") || strings.Contains(text, "=") && strings.Contains(text, "\n") && looksLikeTOML(text) {
		return "", false
	}
	compact := strings.Join(strings.Fields(text), "")
	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, enc := range encodings {
		dec, err := enc.DecodeString(compact)
		if err == nil && strings.Contains(string(dec), "tsubasa://") {
			return string(dec), true
		}
	}
	return "", false
}

func looksLikeTOML(text string) bool {
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			return true
		}
		if k, _, ok := strings.Cut(line, "="); ok {
			k = strings.TrimSpace(k)
			if k == "exits" || k == "server" || k == "nodes" || k == "password" || k == "socks-listen" {
				return true
			}
		}
	}
	return false
}

// ParseYamabikoTOML parses a Yamabiko TOML snippet/file into one or more Nodes.
func ParseYamabikoTOML(text string) ([]ParsedNode, []string, error) {
	kv, warnings := parseSimpleTOML(text)
	base := DefaultNode()
	base.Password = kv.str("password", "")
	if tp := strings.ToLower(kv.str("transport", "")); tp != "" {
		base.Transport = tp
	}
	if kv.has("obfs.enabled") {
		base.ObfsEnabled = kv.bool("obfs.enabled", false)
	}
	if p := kv.str("obfs.prefix", ""); p != "" {
		base.ObfsPrefix = strings.ToLower(p)
	}
	if l := strings.ToLower(kv.str("look", "")); l != "" && l != "none" {
		base.Look = l
	}
	base.LookName = kv.str("look-name", "")
	base.TCPSNI = kv.str("tcp-sni", "")
	base.TCPInsecure = kv.bool("tcp-insecure", false)
	if kv.has("fec.enabled") {
		base.FECEnabled = kv.bool("fec.enabled", true)
	}
	if kv.has("fec.gen") {
		base.FECGen = kv.int("fec.gen", 16)
	}
	if kv.has("fec.min") {
		base.FECMin = kv.int("fec.min", 1)
	}
	if kv.has("fec.target") {
		base.FECTarget = kv.float("fec.target", 0.001)
	}
	if kv.has("fec.harq") {
		base.FECHARQ = kv.bool("fec.harq", true)
	}
	if kv.has("cc.enabled") {
		base.CCEnabled = kv.bool("cc.enabled", false)
	}
	if kv.has("paths") {
		base.Paths = kv.int("paths", 1)
	}
	if kv.has("mtu") {
		base.MTU = kv.int("mtu", 1452)
	}
	if kv.has("tun-mtu") {
		base.TunMTU = kv.int("tun-mtu", 1380)
	}
	if v := kv.str("tun-addr", ""); v != "" {
		base.TunAddr = v
	}
	if kv.has("streams.tcp") {
		base.StreamsTCP = kv.bool("streams.tcp", true)
	}
	if kv.has("streams.udp") {
		base.StreamsUDP = kv.bool("streams.udp", false)
	}
	if kv.has("reorder") {
		base.Reorder = kv.bool("reorder", true)
	}
	base.ReorderHold = kv.str("reorder-hold", "")
	base.ReorderDepth = kv.int("reorder-depth", 0)
	if v := kv.str("keepalive", ""); v != "" {
		base.Keepalive = v
	}
	if kv.has("pmtu") {
		base.PMTU = kv.bool("pmtu", true)
	}
	if kv.has("calibrate") {
		base.Calibrate = kv.bool("calibrate", true)
	}
	if v := kv.str("window", ""); v != "" {
		base.Window = v
	}
	if v := kv.str("policy", ""); v != "" {
		base.Policy = v
	}
	base.MaxRate = kv.str("max-rate", "")
	base.ConnWindow = kv.str("conn-window", "")
	base.Hop = kv.str("hop", "")
	if v := kv.str("apps.smart-dns", ""); v != "" {
		base.AppsSmartDNS = v
	}

	if kv.has("gateway.enabled") && kv.bool("gateway.enabled", false) {
		warnings = append(warnings, "TOML 中包含 gateway.enabled=true；Manager 仅以单节点 SOCKS 模式运行，已忽略 gateway 配置。")
	}
	if kv.hasPrefix("lanes.") {
		warnings = append(warnings, "TOML 中包含 [lanes] 多出口分流配置；Manager 仅以单节点 SOCKS 模式运行，已忽略 lanes 配置。")
	}

	var out []ParsedNode
	if nodes := kv.strs("nodes"); len(nodes) > 0 {
		warnings = append(warnings, "检测到 Yamabiko nodes 列表：SOCKS 模式不支持直接使用 nodes，已自动拆分为独立单节点 exits 配置。")
		for _, uri := range nodes {
			pn, err := ParseURI(uri)
			if err != nil {
				return nil, warnings, fmt.Errorf("nodes 中的链接无效: %w", err)
			}
			// Inherit client-tunable settings from TOML.
			pn.Node.Paths = base.Paths
			pn.Node.MTU = base.MTU
			pn.Node.TunMTU = base.TunMTU
			pn.Node.TunAddr = base.TunAddr
			pn.Node.FECEnabled = base.FECEnabled
			pn.Node.FECGen = base.FECGen
			pn.Node.FECMin = base.FECMin
			pn.Node.FECTarget = base.FECTarget
			pn.Node.FECHARQ = base.FECHARQ
			pn.Node.CCEnabled = base.CCEnabled
			pn.Node.StreamsTCP = base.StreamsTCP
			pn.Node.StreamsUDP = base.StreamsUDP
			pn.Node.Reorder = base.Reorder
			pn.Node.ReorderHold = base.ReorderHold
			pn.Node.ReorderDepth = base.ReorderDepth
			pn.Node.Keepalive = base.Keepalive
			pn.Node.PMTU = base.PMTU
			pn.Node.Calibrate = base.Calibrate
			pn.Node.Window = base.Window
			pn.Node.Policy = base.Policy
			pn.Node.MaxRate = base.MaxRate
			pn.Node.ConnWindow = base.ConnWindow
			pn.Node.Hop = base.Hop
			if pn.Node.Password == "" && base.Password != "" {
				pn.Node.Password = base.Password
				pn.Node.HasPassword = true
			}
			pn.Warnings = append(pn.Warnings, "已从 TOML nodes 自动转换为单节点 exits 模式")
			pn.Node.ImportWarnings = append([]string{}, pn.Warnings...)
			out = append(out, pn)
		}
		return out, warnings, nil
	}

	if exits := kv.strs("exits"); len(exits) > 0 {
		for _, entry := range exits {
			name, addr, ok := strings.Cut(entry, "=")
			if !ok {
				return nil, warnings, fmt.Errorf("exits 项必须为 name=host:port 格式: %q", entry)
			}
			host, portStr, err := net.SplitHostPort(strings.TrimSpace(addr))
			if err != nil {
				return nil, warnings, fmt.Errorf("exits 地址无效 %q: %w", entry, err)
			}
			pn, err := strconv.Atoi(portStr)
			if err != nil || pn <= 0 || pn > 65535 {
				return nil, warnings, fmt.Errorf("exits 端口无效: %q", portStr)
			}
			n := base
			n.Name = strings.TrimSpace(name)
			n.ServerHost = strings.TrimSpace(host)
			n.ServerPort = pn
			n.HasPassword = n.Password != ""
			n.Region = InferRegion(n.Name)
			n.SourceKey = ComputeSourceKey(n)
			var nw []string
			if n.Password == "" {
				nw = append(nw, "TOML 未包含 password 字段；启动前请手动填写节点密码。")
			}
			n.ImportWarnings = nw
			out = append(out, ParsedNode{Node: n, Warnings: nw})
		}
		return out, warnings, nil
	}

	if servers := kv.strs("server"); len(servers) > 0 {
		for _, addr := range servers {
			host, portStr, err := net.SplitHostPort(strings.TrimSpace(addr))
			if err != nil {
				return nil, warnings, fmt.Errorf("server 地址无效 %q: %w", addr, err)
			}
			pn, err := strconv.Atoi(portStr)
			if err != nil || pn <= 0 || pn > 65535 {
				return nil, warnings, fmt.Errorf("server 端口无效: %q", portStr)
			}
			n := base
			n.Name = strings.TrimSpace(addr)
			n.ServerHost = strings.TrimSpace(host)
			n.ServerPort = pn
			n.HasPassword = n.Password != ""
			n.Region = InferRegion(n.Name)
			n.SourceKey = ComputeSourceKey(n)
			var nw []string
			if n.Password == "" {
				nw = append(nw, "TOML 未包含 password 字段；启动前请手动填写节点密码。")
			}
			n.ImportWarnings = nw
			out = append(out, ParsedNode{Node: n, Warnings: nw})
		}
		return out, warnings, nil
	}

	return nil, warnings, errors.New("TOML 中未找到 nodes、exits 或 server 定义")
}

// --- Lightweight TOML reader for Yamabiko subset (supports multi-line arrays & quoted strings) ---

type tomlDoc map[string]tomlVal

type tomlVal struct {
	scalar string
	list   []string
	isList bool
}

func (d tomlDoc) has(k string) bool { _, ok := d[k]; return ok }
func (d tomlDoc) hasPrefix(p string) bool {
	for k := range d {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	return false
}
func (d tomlDoc) str(k, def string) string {
	v, ok := d[k]
	if !ok || v.isList {
		return def
	}
	return v.scalar
}
func (d tomlDoc) strs(k string) []string {
	v, ok := d[k]
	if !ok {
		return nil
	}
	if v.isList {
		return v.list
	}
	if strings.TrimSpace(v.scalar) == "" {
		return nil
	}
	return []string{v.scalar}
}
func (d tomlDoc) bool(k string, def bool) bool {
	v, ok := d[k]
	if !ok {
		return def
	}
	b, err := strconv.ParseBool(strings.TrimSpace(v.scalar))
	if err != nil {
		return def
	}
	return b
}
func (d tomlDoc) int(k string, def int) int {
	v, ok := d[k]
	if !ok {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(v.scalar))
	if err != nil {
		return def
	}
	return n
}
func (d tomlDoc) float(k string, def float64) float64 {
	v, ok := d[k]
	if !ok {
		return def
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(v.scalar), 64)
	if err != nil {
		return def
	}
	return f
}

func parseSimpleTOML(src string) (tomlDoc, []string) {
	doc := make(tomlDoc)
	var warnings []string
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	section := ""
	for i := 0; i < len(lines); i++ {
		line := stripTOMLComment(lines[i])
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.TrimSpace(line[1 : len(line)-1])
			continue
		}
		k, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		if section != "" {
			k = section + "." + k
		}
		val = strings.TrimSpace(val)
		if strings.HasPrefix(val, "[") {
			acc := val
			for !bracketClosed(acc) && i+1 < len(lines) {
				i++
				acc += "\n" + stripTOMLComment(lines[i])
			}
			items := parseTOMLArray(acc)
			doc[k] = tomlVal{list: items, isList: true}
			continue
		}
		doc[k] = tomlVal{scalar: unquoteTOML(val)}
	}
	return doc, warnings
}

func stripTOMLComment(line string) string {
	inDQ := false
	inSQ := false
	esc := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if esc {
			esc = false
			continue
		}
		if inDQ && ch == '\\' {
			esc = true
			continue
		}
		if ch == '"' && !inSQ {
			inDQ = !inDQ
		} else if ch == '\'' && !inDQ {
			inSQ = !inSQ
		} else if ch == '#' && !inDQ && !inSQ {
			return line[:i]
		}
	}
	return line
}

func bracketClosed(s string) bool {
	inDQ, inSQ, esc := false, false, false
	depth := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if esc {
			esc = false
			continue
		}
		if inDQ && ch == '\\' {
			esc = true
			continue
		}
		if ch == '"' && !inSQ {
			inDQ = !inDQ
		} else if ch == '\'' && !inDQ {
			inSQ = !inSQ
		} else if !inDQ && !inSQ {
			if ch == '[' {
				depth++
			} else if ch == ']' {
				depth--
				if depth <= 0 {
					return true
				}
			}
		}
	}
	return false
}

func parseTOMLArray(raw string) []string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "[")
	if idx := strings.LastIndex(raw, "]"); idx >= 0 {
		raw = raw[:idx]
	}
	var out []string
	var cur strings.Builder
	inDQ, inSQ, esc := false, false, false
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if esc {
			cur.WriteByte(ch)
			esc = false
			continue
		}
		if inDQ && ch == '\\' {
			cur.WriteByte(ch)
			esc = true
			continue
		}
		if ch == '"' && !inSQ {
			inDQ = !inDQ
			cur.WriteByte(ch)
		} else if ch == '\'' && !inDQ {
			inSQ = !inSQ
			cur.WriteByte(ch)
		} else if ch == ',' && !inDQ && !inSQ {
			if item := unquoteTOML(strings.TrimSpace(cur.String())); item != "" {
				out = append(out, item)
			}
			cur.Reset()
		} else {
			cur.WriteByte(ch)
		}
	}
	if item := unquoteTOML(strings.TrimSpace(cur.String())); item != "" {
		out = append(out, item)
	}
	return out
}

func unquoteTOML(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		if uq, err := strconv.Unquote(s); err == nil {
			return uq
		}
		return s[1 : len(s)-1]
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return s[1 : len(s)-1]
	}
	return s
}

// InferRegion infers a concise region label (flag + code) from a node name.
func InferRegion(name string) string {
	upper := strings.ToUpper(name)
	rules := []struct {
		code     string
		keywords []string
	}{
		{"JP", []string{"🇯🇵", "日本", "东京", "大阪", "TOKYO", "OSAKA", "JAPAN"}},
		{"US", []string{"🇺🇸", "美国", "洛杉矶", "圣何塞", "西雅图", "纽约", "USA", "LA", "SJC", "NYC", "US-"}},
		{"HK", []string{"🇭🇰", "香港", "HONG KONG", "HKG"}},
		{"SG", []string{"🇸🇬", "新加坡", "狮城", "SINGAPORE", "SGP"}},
		{"TW", []string{"🇹🇼", "台湾", "台北", "TAIWAN", "TPE"}},
		{"KR", []string{"🇰🇷", "韩国", "首尔", "KOREA", "SEOUL"}},
		{"GB", []string{"🇬🇧", "英国", "伦敦", "UK", "LONDON"}},
		{"DE", []string{"🇩🇪", "德国", "法兰克福", "GERMANY", "FRA"}},
		{"FR", []string{"🇫🇷", "法国", "巴黎", "FRANCE", "PARIS"}},
		{"NL", []string{"🇳🇱", "荷兰", "阿姆斯特丹", "AMS"}},
		{"CA", []string{"🇨🇦", "加拿大", "多伦多", "CANADA"}},
		{"AU", []string{"🇦🇺", "澳大利亚", "澳洲", "悉尼", "SYDNEY"}},
		{"CN", []string{"🇨🇳", "中国", "上海", "北京", "广州", "深圳"}},
	}
	for _, r := range rules {
		for _, kw := range r.keywords {
			if strings.Contains(upper, kw) {
				return r.code
			}
		}
	}
	// Match word-bounded two-letter codes like "JP", "SG", "HK"
	for _, tok := range strings.FieldsFunc(upper, func(r rune) bool {
		return !((r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'))
	}) {
		switch tok {
		case "JP", "US", "HK", "SG", "TW", "KR", "GB", "DE", "FR", "NL", "CA", "AU", "CN":
			return tok
		}
	}
	return ""
}
