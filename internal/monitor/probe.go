package monitor

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// ProxyAuth supplies optional SOCKS5 username/password credentials.
type ProxyAuth struct {
	Username string
	Password string
}

// ProbeResult holds real connectivity test results executed through a node's SOCKS5 proxy.
type ProbeResult struct {
	NodeID       int64   `json:"node_id"`
	TCPOK        bool    `json:"tcp_ok"`
	TCPRTTMs     int64   `json:"tcp_rtt_ms"`
	TCPError     string  `json:"tcp_error,omitempty"`
	UDPOK        bool    `json:"udp_ok"`
	UDPRTTMs     int64   `json:"udp_rtt_ms"`
	UDPError     string  `json:"udp_error,omitempty"`
	DownloadMbps float64 `json:"download_mbps,omitempty"`
	SpeedError   string  `json:"speed_error,omitempty"`
	TestedAt     string  `json:"tested_at"`
}

// DialSOCKS5TCP connects to targetAddr through a SOCKS5 proxy (RFC 1928 + RFC 1929).
func DialSOCKS5TCP(ctx context.Context, proxyAddr string, auth ProxyAuth, targetAddr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 8 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("连接本地 SOCKS5 失败: %w", err)
	}
	dl, ok := ctx.Deadline()
	if !ok {
		dl = time.Now().Add(10 * time.Second)
	}
	_ = conn.SetDeadline(dl)

	if err := socks5Handshake(conn, auth); err != nil {
		_ = conn.Close()
		return nil, err
	}
	host, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	req := appendSOCKS5Addr([]byte{0x05, 0x01, 0x00}, host, port)
	if _, err := conn.Write(req); err != nil {
		_ = conn.Close()
		return nil, err
	}
	rep := make([]byte, 4)
	if _, err := io.ReadFull(conn, rep); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if rep[0] != 0x05 || rep[1] != 0x00 {
		_ = conn.Close()
		return nil, fmt.Errorf("SOCKS5 CONNECT 被拒绝 (code=0x%02x)", rep[1])
	}
	if err := skipSOCKS5Addr(conn, rep[3]); err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

// TestNodeTCP performs a real HTTP request through the SOCKS5 proxy and measures end-to-end RTT.
func TestNodeTCP(ctx context.Context, proxyAddr string, auth ProxyAuth, probeURL string) (rttMs int64, err error) {
	tr := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(dctx context.Context, _, addr string) (net.Conn, error) {
			return DialSOCKS5TCP(dctx, proxyAddr, auth, addr)
		},
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, probeURL, nil)
	if err != nil {
		return 0, err
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	rtt := time.Since(start).Milliseconds()
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return rtt, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return rtt, nil
}

// TestNodeUDP executes a real SOCKS5 UDP ASSOCIATE probe (DNS query or raw echo payload).
func TestNodeUDP(ctx context.Context, proxyAddr string, auth ProxyAuth, targetAddr string, mode string) (rttMs int64, err error) {
	d := &net.Dialer{Timeout: 8 * time.Second}
	ctrl, err := d.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return 0, fmt.Errorf("连接本地 SOCKS5 失败: %w", err)
	}
	defer ctrl.Close()

	_ = ctrl.SetDeadline(time.Now().Add(8 * time.Second))
	if err := socks5Handshake(ctrl, auth); err != nil {
		return 0, err
	}
	if _, err := ctrl.Write([]byte{0x05, 0x03, 0x00, 0x01, 0, 0, 0, 0, 0, 0}); err != nil {
		return 0, err
	}
	rep := make([]byte, 4)
	if _, err := io.ReadFull(ctrl, rep); err != nil {
		return 0, err
	}
	if rep[0] != 0x05 || rep[1] != 0x00 {
		return 0, fmt.Errorf("SOCKS5 UDP ASSOCIATE 被拒绝 (code=0x%02x)", rep[1])
	}
	bndIP, bndPort, err := readSOCKS5Addr(ctrl, rep[3])
	if err != nil {
		return 0, err
	}
	if bndIP == nil || bndIP.IsUnspecified() {
		pHost, _, _ := net.SplitHostPort(proxyAddr)
		if ip := net.ParseIP(pHost); ip != nil {
			bndIP = ip
		} else {
			bndIP = net.IPv4(127, 0, 0, 1)
		}
	}
	udpConn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: bndIP, Port: bndPort})
	if err != nil {
		return 0, err
	}
	defer udpConn.Close()

	host, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return 0, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return 0, err
	}

	var payload []byte
	if mode == "echo" {
		payload = []byte("tsubasa-manager-udp-echo-probe")
	} else {
		payload = buildDNSQuery("example.com")
	}
	pkt := appendSOCKS5Addr([]byte{0x00, 0x00, 0x00}, host, port)
	pkt = append(pkt, payload...)

	start := time.Now()
	if _, err := udpConn.Write(pkt); err != nil {
		return 0, err
	}
	_ = udpConn.SetReadDeadline(time.Now().Add(6 * time.Second))
	buf := make([]byte, 4096)
	n, err := udpConn.Read(buf)
	if err != nil {
		return 0, fmt.Errorf("UDP 探测超时或失败: %w", err)
	}
	rtt := time.Since(start).Milliseconds()
	if n < 10 || buf[2] != 0 {
		return rtt, errors.New("收到无效 UDP 响应包")
	}
	respPayload, ok := stripUDPHeader(buf[:n])
	if !ok || len(respPayload) == 0 {
		return rtt, errors.New("UDP 响应头部解析失败")
	}
	if mode == "echo" && string(respPayload) != string(payload) {
		return rtt, errors.New("UDP 回显内容不一致")
	}
	if mode != "echo" && (len(respPayload) < 12 || respPayload[0] != payload[0] || respPayload[1] != payload[1]) {
		return rtt, errors.New("DNS UDP 响应事务 ID 不匹配")
	}
	return rtt, nil
}

// TestNodeSpeed downloads up to 10MB (max 10s) through the SOCKS5 proxy and returns Mbps.
func TestNodeSpeed(ctx context.Context, proxyAddr string, auth ProxyAuth, speedURL string) (mbps float64, err error) {
	tr := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(dctx context.Context, _, addr string) (net.Conn, error) {
			return DialSOCKS5TCP(dctx, proxyAddr, auth, addr)
		},
	}
	sctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	client := &http.Client{Transport: tr, Timeout: 12 * time.Second}
	req, err := http.NewRequestWithContext(sctx, http.MethodGet, speedURL, nil)
	if err != nil {
		return 0, err
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 400 {
		return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	n, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 10<<20))
	elapsed := time.Since(start).Seconds()
	if elapsed <= 0 {
		elapsed = 0.001
	}
	if err != nil && n == 0 {
		return 0, err
	}
	return (float64(n) * 8) / (elapsed * 1e6), nil
}

func socks5Handshake(conn net.Conn, auth ProxyAuth) error {
	if auth.Password != "" {
		if _, err := conn.Write([]byte{0x05, 0x02, 0x00, 0x02}); err != nil {
			return err
		}
	} else {
		if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
			return err
		}
	}
	resp := make([]byte, 2)
	if _, err := io.ReadFull(conn, resp); err != nil {
		return err
	}
	if resp[0] != 0x05 {
		return errors.New("非 SOCKS5 协议响应")
	}
	switch resp[1] {
	case 0x00:
		return nil
	case 0x02:
		u := auth.Username
		if u == "" {
			u = "device"
		}
		buf := make([]byte, 0, 3+len(u)+len(auth.Password))
		buf = append(buf, 0x01, byte(len(u)))
		buf = append(buf, u...)
		buf = append(buf, byte(len(auth.Password)))
		buf = append(buf, auth.Password...)
		if _, err := conn.Write(buf); err != nil {
			return err
		}
		ares := make([]byte, 2)
		if _, err := io.ReadFull(conn, ares); err != nil {
			return err
		}
		if ares[1] != 0x00 {
			return errors.New("SOCKS5 认证失败")
		}
		return nil
	default:
		return fmt.Errorf("SOCKS5 无可接受认证方式 (0x%02x)", resp[1])
	}
}

func appendSOCKS5Addr(b []byte, host string, port int) []byte {
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		if ip.Is4() {
			a := ip.As4()
			b = append(b, 0x01)
			b = append(b, a[:]...)
		} else {
			a := ip.As16()
			b = append(b, 0x04)
			b = append(b, a[:]...)
		}
	} else {
		b = append(b, 0x03, byte(len(host)))
		b = append(b, host...)
	}
	return binary.BigEndian.AppendUint16(b, uint16(port))
}

func readSOCKS5Addr(r io.Reader, atyp byte) (net.IP, int, error) {
	switch atyp {
	case 0x01:
		buf := make([]byte, 6)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, 0, err
		}
		return net.IP(buf[:4]), int(binary.BigEndian.Uint16(buf[4:6])), nil
	case 0x04:
		buf := make([]byte, 18)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, 0, err
		}
		return net.IP(buf[:16]), int(binary.BigEndian.Uint16(buf[16:18])), nil
	case 0x03:
		lb := []byte{0}
		if _, err := io.ReadFull(r, lb); err != nil {
			return nil, 0, err
		}
		buf := make([]byte, int(lb[0])+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, 0, err
		}
		return net.ParseIP(string(buf[:lb[0]])), int(binary.BigEndian.Uint16(buf[len(buf)-2:])), nil
	default:
		return nil, 0, fmt.Errorf("不支持的 SOCKS5 地址类型 0x%02x", atyp)
	}
}

func skipSOCKS5Addr(r io.Reader, atyp byte) error {
	_, _, err := readSOCKS5Addr(r, atyp)
	return err
}

func stripUDPHeader(b []byte) ([]byte, bool) {
	if len(b) < 4 || b[2] != 0 {
		return nil, false
	}
	off := 4
	switch b[3] {
	case 0x01:
		off += 4 + 2
	case 0x04:
		off += 16 + 2
	case 0x03:
		if len(b) < 5 {
			return nil, false
		}
		off += 1 + int(b[4]) + 2
	default:
		return nil, false
	}
	if len(b) < off {
		return nil, false
	}
	return b[off:], true
}

func buildDNSQuery(domain string) []byte {
	// Standard DNS A query with fixed transaction ID 0x544d ("TM")
	msg := []byte{
		0x54, 0x4d, 0x01, 0x00,
		0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	}
	for _, label := range strings.Split(strings.TrimSuffix(domain, "."), ".") {
		msg = append(msg, byte(len(label)))
		msg = append(msg, label...)
	}
	msg = append(msg, 0x00, 0x00, 0x01, 0x00, 0x01)
	return msg
}
