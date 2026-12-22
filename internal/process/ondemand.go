package process

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oslo254804746/tsubasa-manager/internal/engine"
	"golang.org/x/sync/singleflight"
)

// OnDemandProxy holds a node's stable SOCKS5/HTTP listening port, lazily starts the
// backend Yamabiko instance on first connection (coalesced via singleflight), supports
// TCP CONNECT, HTTP CONNECT, and SOCKS5 UDP ASSOCIATE, optional TLS wrapping, and
// local/LAN/public access control with username/password and yb_ device keys.
type OnDemandProxy struct {
	nodeID      int64
	listenAddr  string
	ensureUp    func(ctx context.Context) (string, error) // returns backend loopback socks addr
	onActivity  func()
	logf        func(level, msg string)
	activeConns atomic.Int64
	lastActive  atomic.Int64

	access    atomic.Pointer[compiledAccess]
	tlsConfig atomic.Pointer[tls.Config]
	sf        singleflight.Group

	mu     sync.Mutex
	ln     net.Listener
	cancel context.CancelFunc
	closed bool
}

type compiledUser struct {
	userHash [sha256.Size]byte
	passHash [sha256.Size]byte
	isKey    bool
}

type compiledAccess struct {
	mode  string
	users []compiledUser
	keys  [][sha256.Size]byte
	allow []netip.Prefix
	noKey []netip.Prefix
}

func normalizeSocksKey(raw string) (string, bool) {
	if err := engine.ValidateSocksKey(raw); err != nil {
		return "", false
	}
	norm := strings.ToLower(strings.TrimSpace(raw))
	norm = strings.Map(func(r rune) rune {
		switch r {
		case 'o':
			return '0'
		case 'i', 'l':
			return '1'
		case '-', ' ':
			return -1
		default:
			return r
		}
	}, norm)
	return norm, true
}

func compileAccess(acc engine.AccessConfig) *compiledAccess {
	ca := &compiledAccess{
		mode:  strings.ToLower(strings.TrimSpace(acc.Mode)),
		allow: append([]netip.Prefix{}, acc.Allow...),
		noKey: append([]netip.Prefix{}, acc.NoKey...),
	}
	for _, u := range acc.Users {
		username := strings.TrimSpace(u.Username)
		if username == "" || u.Password == "" {
			continue
		}
		cu := compiledUser{
			userHash: sha256.Sum256([]byte(username)),
		}
		if norm, ok := normalizeSocksKey(u.Password); ok {
			cu.passHash = sha256.Sum256([]byte(norm))
			cu.isKey = true
		} else {
			cu.passHash = sha256.Sum256([]byte(u.Password))
		}
		ca.users = append(ca.users, cu)
	}
	for _, k := range acc.Keys {
		if norm, ok := normalizeSocksKey(k); ok {
			ca.keys = append(ca.keys, sha256.Sum256([]byte(norm)))
		}
	}
	return ca
}

func (ca *compiledAccess) hasAuth() bool {
	return len(ca.users) > 0 || len(ca.keys) > 0
}

func (ca *compiledAccess) checkClient(peer netip.Addr) (allowed, needKey bool) {
	peer = peer.Unmap()
	if peer.IsLoopback() {
		return true, false
	}
	switch ca.mode {
	case "local":
		return false, false
	case "public":
		// Never operate as an open public proxy without configured credentials.
		if !ca.hasAuth() {
			return false, false
		}
		if len(ca.allow) > 0 {
			inAllowed := false
			for _, p := range ca.allow {
				if p.Contains(peer) {
					inAllowed = true
					break
				}
			}
			if !inAllowed {
				return false, false
			}
		}
		for _, p := range ca.noKey {
			if p.Contains(peer) {
				return true, false
			}
		}
		return true, true
	default: // "lan" or legacy ""
		inAllowed := peer.IsPrivate() || peer.IsLinkLocalUnicast()
		if !inAllowed {
			for _, p := range ca.allow {
				if p.Contains(peer) {
					inAllowed = true
					break
				}
			}
		}
		if !inAllowed {
			return false, false
		}
		if !ca.hasAuth() {
			// Without auth credentials, only private/link-local are admitted.
			return peer.IsPrivate() || peer.IsLinkLocalUnicast(), false
		}
		for _, p := range ca.noKey {
			if p.Contains(peer) {
				return true, false
			}
		}
		return true, true
	}
}

func (ca *compiledAccess) verifyCredentials(username, password string) bool {
	if !ca.hasAuth() {
		return true
	}
	userSum := sha256.Sum256([]byte(username))
	rawPassSum := sha256.Sum256([]byte(password))
	normPass, normOK := normalizeSocksKey(password)
	var normPassSum [sha256.Size]byte
	if normOK {
		normPassSum = sha256.Sum256([]byte(normPass))
	}

	matched := false
	for _, u := range ca.users {
		uOK := subtle.ConstantTimeCompare(userSum[:], u.userHash[:]) == 1
		var pOK bool
		if u.isKey {
			pOK = normOK && subtle.ConstantTimeCompare(normPassSum[:], u.passHash[:]) == 1
		} else {
			pOK = subtle.ConstantTimeCompare(rawPassSum[:], u.passHash[:]) == 1
		}
		if uOK && pOK {
			matched = true
		}
	}
	if normOK {
		for _, want := range ca.keys {
			if subtle.ConstantTimeCompare(normPassSum[:], want[:]) == 1 {
				matched = true
			}
		}
	}
	return matched
}

// NewOnDemandProxy creates a frontend listener proxy (call Start to bind).
func NewOnDemandProxy(nodeID int64, listenAddr string, access engine.AccessConfig, ensureUp func(context.Context) (string, error), logf func(level, msg string)) *OnDemandProxy {
	p := &OnDemandProxy{
		nodeID:     nodeID,
		listenAddr: listenAddr,
		ensureUp:   ensureUp,
		logf:       logf,
	}
	p.SetAccess(access)
	p.lastActive.Store(time.Now().UnixNano())
	return p
}

// SetAccess atomically updates access mode, CIDRs, user credentials, and device keys.
func (p *OnDemandProxy) SetAccess(acc engine.AccessConfig) {
	p.access.Store(compileAccess(acc))
}

// SetTLSConfig atomically sets or clears the TLS configuration used for new incoming connections.
func (p *OnDemandProxy) SetTLSConfig(cfg *tls.Config) {
	p.tlsConfig.Store(cfg)
}

// TLSActive reports whether TLS wrapping is currently enabled on the gateway listener.
func (p *OnDemandProxy) TLSActive() bool {
	return p.tlsConfig.Load() != nil
}

// ActiveConns returns the current number of active client connections/associations.
func (p *OnDemandProxy) ActiveConns() int64 {
	return p.activeConns.Load()
}

// LastActive returns the timestamp of the last connection activity.
func (p *OnDemandProxy) LastActive() time.Time {
	return time.Unix(0, p.lastActive.Load())
}

// ListenAddr returns the bound address string.
func (p *OnDemandProxy) ListenAddr() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ln != nil {
		return p.ln.Addr().String()
	}
	return p.listenAddr
}

// Start binds the frontend listener and starts accepting connections.
func (p *OnDemandProxy) Start(parent context.Context) error {
	ln, err := net.Listen("tcp", p.listenAddr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	p.mu.Lock()
	p.ln = ln
	p.cancel = cancel
	p.closed = false
	p.mu.Unlock()
	go p.acceptLoop(ctx, ln)
	return nil
}

// Close closes the frontend listener and cancels active sessions.
func (p *OnDemandProxy) Close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	ln := p.ln
	cancel := p.cancel
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if ln != nil {
		_ = ln.Close()
	}
}

func (p *OnDemandProxy) acceptLoop(ctx context.Context, ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		go p.handleConn(ctx, c)
	}
}

func (p *OnDemandProxy) getBackend(ctx context.Context) (string, error) {
	v, err, _ := p.sf.Do("start", func() (any, error) {
		sctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		return p.ensureUp(sctx)
	})
	if err != nil {
		return "", err
	}
	return v.(string), nil
}

func (p *OnDemandProxy) touch() {
	p.lastActive.Store(time.Now().UnixNano())
	if p.onActivity != nil {
		p.onActivity()
	}
}

func (p *OnDemandProxy) handleConn(ctx context.Context, c net.Conn) {
	defer func() { _ = c.Close() }()
	p.activeConns.Add(1)
	p.touch()
	defer func() {
		p.activeConns.Add(-1)
		p.touch()
	}()

	peerAddr, ok := parsePeerIP(c.RemoteAddr())
	if !ok {
		return
	}
	ca := p.access.Load()
	allowed, needKey := ca.checkClient(peerAddr)
	if !allowed {
		if p.logf != nil {
			p.logf("warn", fmt.Sprintf("按需代理拒绝未授权来源 %s", peerAddr))
		}
		return
	}

	if tlsCfg := p.tlsConfig.Load(); tlsCfg != nil {
		tlsConn := tls.Server(c, tlsCfg)
		hsCtx, hsCancel := context.WithTimeout(ctx, 10*time.Second)
		err := tlsConn.HandshakeContext(hsCtx)
		hsCancel()
		if err != nil {
			if p.logf != nil {
				p.logf("warn", fmt.Sprintf("TLS 握手失败 (%s): %v", peerAddr, err))
			}
			return
		}
		c = tlsConn
	}

	_ = c.SetDeadline(time.Now().Add(15 * time.Second))
	br := bufio.NewReader(c)
	first, err := br.Peek(1)
	if err != nil {
		return
	}
	if first[0] == 0x05 {
		p.handleSOCKS5(ctx, c, br, peerAddr, ca, needKey)
	} else {
		p.handleHTTPConnect(ctx, c, br, ca, needKey)
	}
}

func (p *OnDemandProxy) handleSOCKS5(ctx context.Context, c net.Conn, br *bufio.Reader, peer netip.Addr, ca *compiledAccess, needKey bool) {
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(br, hdr); err != nil || hdr[0] != 0x05 {
		return
	}
	methods := make([]byte, int(hdr[1]))
	if _, err := io.ReadFull(br, methods); err != nil {
		return
	}
	hasNone, hasPass := false, false
	for _, m := range methods {
		if m == 0x00 {
			hasNone = true
		}
		if m == 0x02 {
			hasPass = true
		}
	}
	method := byte(0xFF)
	switch {
	case !needKey && hasNone:
		method = 0x00
	case hasPass:
		method = 0x02
	}
	if method == 0xFF {
		_, _ = c.Write([]byte{0x05, 0xFF})
		return
	}
	if _, err := c.Write([]byte{0x05, method}); err != nil {
		return
	}
	if method == 0x02 {
		ver, err := br.ReadByte()
		if err != nil || ver != 0x01 {
			return
		}
		readField := func() (string, error) {
			n, err := br.ReadByte()
			if err != nil {
				return "", err
			}
			buf := make([]byte, int(n))
			if _, err := io.ReadFull(br, buf); err != nil {
				return "", err
			}
			return string(buf), nil
		}
		user, err := readField()
		if err != nil {
			return
		}
		pass, err := readField()
		if err != nil {
			return
		}
		if needKey && !ca.verifyCredentials(user, pass) {
			time.Sleep(500 * time.Millisecond)
			_, _ = c.Write([]byte{0x01, 0x01})
			return
		}
		if _, err := c.Write([]byte{0x01, 0x00}); err != nil {
			return
		}
	}

	req := make([]byte, 4)
	if _, err := io.ReadFull(br, req); err != nil || req[0] != 0x05 {
		return
	}
	rawAddr, wantPort, err := readSOCKSAddrRaw(br, req[3])
	if err != nil {
		return
	}
	cmd := req[1]
	if cmd != 0x01 && cmd != 0x03 {
		_, _ = c.Write([]byte{0x05, 0x07, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}

	// Lazily ensure backend Yamabiko is running.
	backendAddr, err := p.getBackend(ctx)
	if err != nil {
		if p.logf != nil {
			p.logf("error", fmt.Sprintf("按需启动后端失败: %v", err))
		}
		_, _ = c.Write([]byte{0x05, 0x01, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	p.touch()

	if cmd == 0x01 {
		p.proxySOCKS5TCP(ctx, c, br, backendAddr, rawAddr)
	} else {
		p.proxySOCKS5UDP(ctx, c, br, peer, wantPort, backendAddr, rawAddr)
	}
}

func (p *OnDemandProxy) proxySOCKS5TCP(ctx context.Context, client net.Conn, clientBR *bufio.Reader, backendAddr string, rawAddr []byte) {
	bconn, err := dialBackendSOCKS5(ctx, backendAddr, 0x01, rawAddr)
	if err != nil {
		_, _ = client.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer bconn.Close()
	// Forward backend reply (read BND.ADDR + BND.PORT)
	if _, err := client.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}
	_ = client.SetDeadline(time.Time{})
	_ = bconn.SetDeadline(time.Time{})
	spliceBidirectional(client, clientBR, bconn, p.touch)
}

func (p *OnDemandProxy) proxySOCKS5UDP(ctx context.Context, client net.Conn, clientBR *bufio.Reader, peer netip.Addr, wantPort int, backendAddr string, rawAddr []byte) {
	localTCP, _ := client.LocalAddr().(*net.TCPAddr)
	bindIP := net.IPv4(127, 0, 0, 1)
	if localTCP != nil && localTCP.IP != nil {
		bindIP = localTCP.IP
	}
	// Frontend UDP socket facing client
	frontUDP, err := net.ListenUDP("udp", &net.UDPAddr{IP: bindIP, Port: 0})
	if err != nil {
		_, _ = client.Write([]byte{0x05, 0x01, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer frontUDP.Close()

	// Backend UDP ASSOCIATE to Yamabiko (always loopback, no auth)
	zeroAddr := []byte{0x01, 0, 0, 0, 0, 0, 0}
	if len(rawAddr) > 0 {
		_ = rawAddr
	}
	bctrl, bndAddr, err := openBackendUDPAssoc(ctx, backendAddr, zeroAddr)
	if err != nil {
		_, _ = client.Write([]byte{0x05, 0x01, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer bctrl.Close()

	backUDP, err := net.DialUDP("udp", nil, bndAddr)
	if err != nil {
		_, _ = client.Write([]byte{0x05, 0x01, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer backUDP.Close()

	fbnd := frontUDP.LocalAddr().(*net.UDPAddr)
	rep := appendSOCKSReplyAddr([]byte{0x05, 0x00, 0x00}, fbnd.IP, fbnd.Port)
	if _, err := client.Write(rep); err != nil {
		return
	}
	_ = client.SetDeadline(time.Time{})

	actx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		_, _ = io.Copy(io.Discard, clientBR)
		cancel()
	}()
	go func() {
		_, _ = io.Copy(io.Discard, bctrl)
		cancel()
	}()
	stop := context.AfterFunc(actx, func() {
		_ = frontUDP.Close()
		_ = backUDP.Close()
	})
	defer stop()

	var clientAddr atomic.Pointer[netip.AddrPort]

	// Backend -> Client relay
	go func() {
		buf := make([]byte, 65535)
		for {
			n, err := backUDP.Read(buf)
			if err != nil {
				cancel()
				return
			}
			ca := clientAddr.Load()
			if ca == nil {
				continue
			}
			p.touch()
			_, _ = frontUDP.WriteToUDPAddrPort(buf[:n], *ca)
		}
	}()

	// Client -> Backend relay
	buf := make([]byte, 65535)
	for {
		n, from, err := frontUDP.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
		if from.Addr() != peer || (wantPort != 0 && int(from.Port()) != wantPort) {
			continue
		}
		if clientAddr.Load() == nil {
			cp := from
			clientAddr.CompareAndSwap(nil, &cp)
		}
		p.touch()
		_, _ = backUDP.Write(buf[:n])
	}
}

func (p *OnDemandProxy) handleHTTPConnect(ctx context.Context, client net.Conn, br *bufio.Reader, ca *compiledAccess, needKey bool) {
	reqLine, err := br.ReadString('\n')
	if err != nil || len(reqLine) > 8192 {
		return
	}
	parts := strings.Fields(reqLine)
	if len(parts) < 3 || !strings.EqualFold(parts[0], "CONNECT") {
		_, _ = io.WriteString(client, "HTTP/1.1 405 Method Not Allowed\r\n\r\n")
		return
	}
	target := parts[1]
	var headers []string
	var authHeader string
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return
		}
		if line == "\r\n" || line == "\n" {
			break
		}
		if strings.HasPrefix(strings.ToLower(line), "proxy-authorization:") {
			authHeader = strings.TrimSpace(line[len("proxy-authorization:"):])
		} else {
			headers = append(headers, line)
		}
		if len(headers) > 100 {
			return
		}
	}
	if needKey {
		ok := false
		if strings.HasPrefix(strings.ToLower(authHeader), "basic ") {
			dec, err := base64.StdEncoding.DecodeString(strings.TrimSpace(authHeader[6:]))
			if err == nil {
				user, pass, hasColon := strings.Cut(string(dec), ":")
				if hasColon && ca.verifyCredentials(user, pass) {
					ok = true
				}
			}
		}
		if !ok {
			time.Sleep(500 * time.Millisecond)
			_, _ = io.WriteString(client, "HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Basic realm=\"tsubasa\"\r\n\r\n")
			return
		}
	}

	backendAddr, err := p.getBackend(ctx)
	if err != nil {
		_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
		return
	}
	bconn, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", backendAddr)
	if err != nil {
		_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
		return
	}
	defer bconn.Close()
	if _, err := fmt.Fprintf(bconn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		return
	}
	_ = bconn.SetReadDeadline(time.Now().Add(15 * time.Second))
	bbr := bufio.NewReader(bconn)
	statusLine, err := bbr.ReadString('\n')
	if err != nil {
		return
	}
	for {
		l, err := bbr.ReadString('\n')
		if err != nil {
			return
		}
		if l == "\r\n" || l == "\n" {
			break
		}
	}
	if !strings.Contains(statusLine, " 200") {
		_, _ = io.WriteString(client, statusLine+"\r\n")
		return
	}
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	_ = client.SetDeadline(time.Time{})
	_ = bconn.SetDeadline(time.Time{})
	spliceBidirectional(client, br, bconn, p.touch)
}

func dialBackendSOCKS5(ctx context.Context, backendAddr string, cmd byte, rawAddr []byte) (net.Conn, error) {
	c, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", backendAddr)
	if err != nil {
		return nil, err
	}
	_ = c.SetDeadline(time.Now().Add(15 * time.Second))
	if _, err := c.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		_ = c.Close()
		return nil, err
	}
	greet := make([]byte, 2)
	if _, err := io.ReadFull(c, greet); err != nil || greet[0] != 0x05 || greet[1] != 0x00 {
		_ = c.Close()
		return nil, errors.New("backend socks5 handshake failed")
	}
	req := make([]byte, 0, 3+len(rawAddr))
	req = append(req, 0x05, cmd, 0x00)
	req = append(req, rawAddr...)
	if _, err := c.Write(req); err != nil {
		_ = c.Close()
		return nil, err
	}
	rep := make([]byte, 4)
	if _, err := io.ReadFull(c, rep); err != nil || rep[0] != 0x05 || rep[1] != 0x00 {
		_ = c.Close()
		return nil, fmt.Errorf("backend socks5 cmd 0x%02x failed (rep=0x%02x)", cmd, rep[1])
	}
	if _, _, err := readSOCKSAddrRaw(c, rep[3]); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func openBackendUDPAssoc(ctx context.Context, backendAddr string, rawAddr []byte) (net.Conn, *net.UDPAddr, error) {
	c, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", backendAddr)
	if err != nil {
		return nil, nil, err
	}
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		_ = c.Close()
		return nil, nil, err
	}
	greet := make([]byte, 2)
	if _, err := io.ReadFull(c, greet); err != nil || greet[0] != 0x05 || greet[1] != 0x00 {
		_ = c.Close()
		return nil, nil, errors.New("backend socks5 handshake failed")
	}
	req := append([]byte{0x05, 0x03, 0x00}, rawAddr...)
	if _, err := c.Write(req); err != nil {
		_ = c.Close()
		return nil, nil, err
	}
	rep := make([]byte, 4)
	if _, err := io.ReadFull(c, rep); err != nil || rep[0] != 0x05 || rep[1] != 0x00 {
		_ = c.Close()
		return nil, nil, fmt.Errorf("backend UDP ASSOCIATE failed (rep=0x%02x)", rep[1])
	}
	addrBytes, port, err := readSOCKSAddrRaw(c, rep[3])
	if err != nil {
		_ = c.Close()
		return nil, nil, err
	}
	ip := net.IPv4(127, 0, 0, 1)
	if rep[3] == 0x01 && len(addrBytes) == 7 {
		ip = net.IP(addrBytes[1:5])
	} else if rep[3] == 0x04 && len(addrBytes) == 19 {
		ip = net.IP(addrBytes[1:17])
	}
	if ip.IsUnspecified() {
		ip = net.IPv4(127, 0, 0, 1)
	}
	_ = c.SetDeadline(time.Time{})
	return c, &net.UDPAddr{IP: ip, Port: port}, nil
}

func readSOCKSAddrRaw(r io.Reader, atyp byte) ([]byte, int, error) {
	switch atyp {
	case 0x01:
		buf := make([]byte, 7)
		buf[0] = atyp
		if _, err := io.ReadFull(r, buf[1:]); err != nil {
			return nil, 0, err
		}
		return buf, int(binary.BigEndian.Uint16(buf[5:7])), nil
	case 0x04:
		buf := make([]byte, 19)
		buf[0] = atyp
		if _, err := io.ReadFull(r, buf[1:]); err != nil {
			return nil, 0, err
		}
		return buf, int(binary.BigEndian.Uint16(buf[17:19])), nil
	case 0x03:
		lb := []byte{0}
		if _, err := io.ReadFull(r, lb); err != nil {
			return nil, 0, err
		}
		buf := make([]byte, 2+int(lb[0])+2)
		buf[0] = atyp
		buf[1] = lb[0]
		if _, err := io.ReadFull(r, buf[2:]); err != nil {
			return nil, 0, err
		}
		return buf, int(binary.BigEndian.Uint16(buf[len(buf)-2:])), nil
	default:
		return nil, 0, fmt.Errorf("unsupported atyp 0x%02x", atyp)
	}
}

func appendSOCKSReplyAddr(b []byte, ip net.IP, port int) []byte {
	if ip4 := ip.To4(); ip4 != nil {
		b = append(b, 0x01)
		b = append(b, ip4...)
	} else if ip16 := ip.To16(); ip16 != nil {
		b = append(b, 0x04)
		b = append(b, ip16...)
	} else {
		b = append(b, 0x01, 127, 0, 0, 1)
	}
	return binary.BigEndian.AppendUint16(b, uint16(port))
}

func parsePeerIP(addr net.Addr) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		return netip.Addr{}, false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return ip.Unmap(), true
}

func spliceBidirectional(client net.Conn, clientBR *bufio.Reader, backend net.Conn, touch func()) {
	type closeWriter interface {
		CloseWrite() error
	}
	done := make(chan struct{}, 2)
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := clientBR.Read(buf)
			if n > 0 {
				touch()
				if _, werr := backend.Write(buf[:n]); werr != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		if cw, ok := backend.(closeWriter); ok {
			_ = cw.CloseWrite()
		}
		done <- struct{}{}
	}()
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := backend.Read(buf)
			if n > 0 {
				touch()
				if _, werr := client.Write(buf[:n]); werr != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		if cw, ok := client.(closeWriter); ok {
			_ = cw.CloseWrite()
		}
		done <- struct{}{}
	}()
	<-done
	_ = client.Close()
	_ = backend.Close()
	<-done
}

// Unused helper reference guard
var _ = strconv.Itoa
