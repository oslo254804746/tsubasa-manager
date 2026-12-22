package process

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oslo254804746/tsubasa-manager/internal/engine"
)

func TestOnDemandProxyConcurrentTCPAndUDP(t *testing.T) {
	// Fake loopback backend echo servers
	tcpEchoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer tcpEchoLn.Close()
	go func() {
		for {
			c, err := tcpEchoLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	// Fake backend SOCKS5 server (supports no-auth CONNECT and UDP ASSOCIATE echo)
	backLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer backLn.Close()
	go func() {
		for {
			c, err := backLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				buf := make([]byte, 32)
				if _, err := io.ReadFull(conn, buf[:2]); err != nil {
					return
				}
				methods := make([]byte, buf[1])
				_, _ = io.ReadFull(conn, methods)
				_, _ = conn.Write([]byte{0x05, 0x00})
				req := make([]byte, 4)
				if _, err := io.ReadFull(conn, req); err != nil {
					return
				}
				rawAddr, _, err := readSOCKSAddrRaw(conn, req[3])
				if err != nil {
					return
				}
				if req[1] == 0x01 {
					ip := net.IP(rawAddr[1:5])
					port := binary.BigEndian.Uint16(rawAddr[5:7])
					up, err := net.DialTCP("tcp", nil, &net.TCPAddr{IP: ip, Port: int(port)})
					if err != nil {
						return
					}
					defer up.Close()
					_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					go func() { _, _ = io.Copy(up, conn) }()
					_, _ = io.Copy(conn, up)
				} else if req[1] == 0x03 {
					pc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
					if err != nil {
						return
					}
					defer pc.Close()
					bnd := pc.LocalAddr().(*net.UDPAddr)
					_, _ = conn.Write(appendSOCKSReplyAddr([]byte{0x05, 0x00, 0x00}, bnd.IP, bnd.Port))
					go func() {
						ub := make([]byte, 2048)
						for {
							n, from, err := pc.ReadFromUDP(ub)
							if err != nil {
								return
							}
							_, _ = pc.WriteToUDP(ub[:n], from)
						}
					}()
					_, _ = io.Copy(io.Discard, conn)
				}
			}(c)
		}
	}()

	var starts int
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	proxy := NewOnDemandProxy(1, "127.0.0.1:0", engine.AccessConfig{}, func(context.Context) (string, error) {
		starts++
		time.Sleep(40 * time.Millisecond)
		return backLn.Addr().String(), nil
	}, nil)
	if err := proxy.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()

	// Concurrent TCP CONNECT must coalesce via singleflight into 1 backend start
	errCh := make(chan error, 3)
	targetPort := tcpEchoLn.Addr().(*net.TCPAddr).Port
	for range 3 {
		go func() {
			c, err := net.DialTimeout("tcp", proxy.ListenAddr(), 3*time.Second)
			if err != nil {
				errCh <- err
				return
			}
			defer c.Close()
			_, _ = c.Write([]byte{0x05, 0x01, 0x00})
			g := make([]byte, 2)
			_, _ = io.ReadFull(c, g)
			req := []byte{0x05, 0x01, 0x00, 0x01, 127, 0, 0, 1, byte(targetPort >> 8), byte(targetPort)}
			_, _ = c.Write(req)
			rep := make([]byte, 10)
			if _, err := io.ReadFull(c, rep); err != nil {
				errCh <- err
				return
			}
			_, _ = c.Write([]byte("ping"))
			out := make([]byte, 4)
			if _, err := io.ReadFull(c, out); err != nil {
				errCh <- err
				return
			}
			if string(out) != "ping" {
				t.Errorf("unexpected echo: %q", string(out))
			}
			errCh <- nil
		}()
	}
	for range 3 {
		if err := <-errCh; err != nil {
			t.Fatalf("TCP client failed: %v", err)
		}
	}
	if starts != 1 {
		t.Fatalf("expected singleflight to start backend once, got %d", starts)
	}

	// UDP ASSOCIATE round-trip
	ctrl, err := net.DialTimeout("tcp", proxy.ListenAddr(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer ctrl.Close()
	_, _ = ctrl.Write([]byte{0x05, 0x01, 0x00})
	_, _ = io.ReadFull(ctrl, make([]byte, 2))
	_, _ = ctrl.Write([]byte{0x05, 0x03, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
	urep := make([]byte, 10)
	if _, err := io.ReadFull(ctrl, urep); err != nil {
		t.Fatal(err)
	}
	uport := int(binary.BigEndian.Uint16(urep[8:10]))
	uc, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: uport})
	if err != nil {
		t.Fatal(err)
	}
	defer uc.Close()
	pkt := []byte{0, 0, 0, 0x01, 1, 1, 1, 1, 0x00, 0x35, 'u', 'd', 'p', '!'}
	_, _ = uc.Write(pkt)
	_ = uc.SetReadDeadline(time.Now().Add(2 * time.Second))
	rb := make([]byte, 64)
	n, err := uc.Read(rb)
	if err != nil || string(rb[:n]) != string(pkt) {
		t.Fatalf("UDP relay failed: n=%d err=%v", n, err)
	}
}

type fakeAddrConn struct {
	net.Conn
	local  net.Addr
	remote net.Addr
}

func (c *fakeAddrConn) LocalAddr() net.Addr  { return c.local }
func (c *fakeAddrConn) RemoteAddr() net.Addr { return c.remote }

func startFakeMixedBackend(t *testing.T) (echoPort int, backendAddr string) {
	t.Helper()
	tcpEchoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tcpEchoLn.Close() })
	go func() {
		for {
			c, err := tcpEchoLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	backLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = backLn.Close() })
	go func() {
		for {
			c, err := backLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				first, err := br.Peek(1)
				if err != nil {
					return
				}
				if first[0] == 0x05 {
					hdr := make([]byte, 2)
					if _, err := io.ReadFull(br, hdr); err != nil {
						return
					}
					methods := make([]byte, hdr[1])
					_, _ = io.ReadFull(br, methods)
					_, _ = conn.Write([]byte{0x05, 0x00})
					req := make([]byte, 4)
					if _, err := io.ReadFull(br, req); err != nil {
						return
					}
					rawAddr, _, err := readSOCKSAddrRaw(br, req[3])
					if err != nil {
						return
					}
					if req[1] != 0x01 {
						return
					}
					ip := net.IP(rawAddr[1:5])
					port := binary.BigEndian.Uint16(rawAddr[5:7])
					up, err := net.DialTCP("tcp", nil, &net.TCPAddr{IP: ip, Port: int(port)})
					if err != nil {
						return
					}
					defer up.Close()
					_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					go func() { _, _ = io.Copy(up, br) }()
					_, _ = io.Copy(conn, up)
					return
				}
				// HTTP CONNECT
				reqLine, err := br.ReadString('\n')
				if err != nil {
					return
				}
				fields := strings.Fields(reqLine)
				if len(fields) < 3 || fields[0] != "CONNECT" {
					_, _ = io.WriteString(conn, "HTTP/1.1 405 Method Not Allowed\r\n\r\n")
					return
				}
				for {
					l, err := br.ReadString('\n')
					if err != nil {
						return
					}
					if l == "\r\n" || l == "\n" {
						break
					}
				}
				up, err := net.DialTimeout("tcp", fields[1], 2*time.Second)
				if err != nil {
					_, _ = io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
					return
				}
				defer up.Close()
				_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
				go func() { _, _ = io.Copy(up, br) }()
				_, _ = io.Copy(conn, up)
			}(c)
		}
	}()

	return tcpEchoLn.Addr().(*net.TCPAddr).Port, backLn.Addr().String()
}

func doSOCKS5UserPassEcho(conn net.Conn, user, pass string, targetPort int, offerNoAuth bool) error {
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	var greet []byte
	if offerNoAuth {
		greet = []byte{0x05, 0x02, 0x00, 0x02}
	} else {
		greet = []byte{0x05, 0x01, 0x02}
	}
	if _, err := conn.Write(greet); err != nil {
		return err
	}
	sel := make([]byte, 2)
	if _, err := io.ReadFull(conn, sel); err != nil {
		return err
	}
	if sel[0] != 0x05 {
		return fmt.Errorf("unexpected SOCKS version 0x%02x", sel[0])
	}
	if sel[1] == 0x02 {
		authReq := make([]byte, 0, 3+len(user)+len(pass))
		authReq = append(authReq, 0x01, byte(len(user)))
		authReq = append(authReq, user...)
		authReq = append(authReq, byte(len(pass)))
		authReq = append(authReq, pass...)
		if _, err := conn.Write(authReq); err != nil {
			return err
		}
		authRep := make([]byte, 2)
		if _, err := io.ReadFull(conn, authRep); err != nil {
			return err
		}
		if authRep[0] != 0x01 || authRep[1] != 0x00 {
			return fmt.Errorf("socks5 auth rejected: %v", authRep)
		}
	} else if sel[1] != 0x00 {
		return fmt.Errorf("socks5 method rejected: 0x%02x", sel[1])
	}

	req := []byte{0x05, 0x01, 0x00, 0x01, 127, 0, 0, 1, byte(targetPort >> 8), byte(targetPort)}
	if _, err := conn.Write(req); err != nil {
		return err
	}
	rep := make([]byte, 10)
	if _, err := io.ReadFull(conn, rep); err != nil {
		return err
	}
	if rep[1] != 0x00 {
		return fmt.Errorf("socks5 connect failed: rep=0x%02x", rep[1])
	}
	msg := "hello-socks5"
	if _, err := io.WriteString(conn, msg); err != nil {
		return err
	}
	out := make([]byte, len(msg))
	if _, err := io.ReadFull(conn, out); err != nil {
		return err
	}
	if string(out) != msg {
		return fmt.Errorf("unexpected echo %q", string(out))
	}
	return nil
}

func doHTTPConnectEcho(conn net.Conn, user, pass string, includeAuth bool, targetPort int) (statusLine string, err error) {
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	var b strings.Builder
	fmt.Fprintf(&b, "CONNECT 127.0.0.1:%d HTTP/1.1\r\nHost: 127.0.0.1:%d\r\n", targetPort, targetPort)
	if includeAuth {
		tok := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
		fmt.Fprintf(&b, "Proxy-Authorization: Basic %s\r\n", tok)
	}
	b.WriteString("\r\n")
	if _, err := io.WriteString(conn, b.String()); err != nil {
		return "", err
	}
	br := bufio.NewReader(conn)
	statusLine, err = br.ReadString('\n')
	if err != nil {
		return "", err
	}
	for {
		l, err := br.ReadString('\n')
		if err != nil {
			return statusLine, err
		}
		if l == "\r\n" || l == "\n" {
			break
		}
	}
	if !strings.Contains(statusLine, " 200") {
		return strings.TrimSpace(statusLine), fmt.Errorf("http connect rejected: %s", strings.TrimSpace(statusLine))
	}
	msg := "hello-http"
	if _, err := io.WriteString(conn, msg); err != nil {
		return statusLine, err
	}
	out := make([]byte, len(msg))
	if _, err := io.ReadFull(br, out); err != nil {
		return statusLine, err
	}
	if string(out) != msg {
		return statusLine, fmt.Errorf("unexpected echo %q", string(out))
	}
	return strings.TrimSpace(statusLine), nil
}

func TestAccessControlModes(t *testing.T) {
	loopback := netip.MustParseAddr("127.0.0.1")
	privateIP := netip.MustParseAddr("192.168.1.50")
	publicIP := netip.MustParseAddr("203.0.113.5")
	otherPublicIP := netip.MustParseAddr("198.51.100.10")
	noKeyPublicIP := netip.MustParseAddr("203.0.113.9")

	users := []engine.ProxyUser{{Username: "alice", Password: "secret-password"}}
	allV4 := []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")}
	allow203 := []netip.Prefix{netip.MustParsePrefix("203.0.113.0/24")}
	noKey9 := []netip.Prefix{netip.MustParsePrefix("203.0.113.9/32")}

	cases := []struct {
		name      string
		acc       engine.AccessConfig
		peer      netip.Addr
		wantAllow bool
		wantNeed  bool
	}{
		{"local allows loopback", engine.AccessConfig{Mode: "local"}, loopback, true, false},
		{"local rejects lan", engine.AccessConfig{Mode: "local"}, privateIP, false, false},
		{"local rejects public", engine.AccessConfig{Mode: "local", Users: users}, publicIP, false, false},

		{"lan allows loopback", engine.AccessConfig{Mode: "lan", Users: users}, loopback, true, false},
		{"lan private no auth", engine.AccessConfig{Mode: "lan"}, privateIP, true, false},
		{"lan private requires auth with users", engine.AccessConfig{Mode: "lan", Users: users}, privateIP, true, true},
		{"lan rejects public", engine.AccessConfig{Mode: "lan", Users: users}, publicIP, false, false},
		{"lan allows explicit public cidr with auth", engine.AccessConfig{Mode: "lan", Allow: allow203, Users: users}, publicIP, true, true},
		{"legacy empty mode rejects public", engine.AccessConfig{Users: users}, publicIP, false, false},

		{"public zero users rejects public", engine.AccessConfig{Mode: "public"}, publicIP, false, false},
		{"public zero users rejects even with allow 0/0", engine.AccessConfig{Mode: "public", Allow: allV4}, publicIP, false, false},
		{"public zero users rejects private", engine.AccessConfig{Mode: "public"}, privateIP, false, false},
		{"public zero users still allows loopback", engine.AccessConfig{Mode: "public"}, loopback, true, false},
		{"public invalid legacy key rejects public", engine.AccessConfig{Mode: "public", Keys: map[string]string{"bad": "not-a-yb-key"}}, publicIP, false, false},
		{"public with users admits public requiring auth", engine.AccessConfig{Mode: "public", Users: users}, publicIP, true, true},
		{"public with allow admits matching", engine.AccessConfig{Mode: "public", Allow: allow203, Users: users}, publicIP, true, true},
		{"public with allow rejects non-matching", engine.AccessConfig{Mode: "public", Allow: allow203, Users: users}, otherPublicIP, false, false},
		{"public honors explicit nokey", engine.AccessConfig{Mode: "public", Allow: allow203, NoKey: noKey9, Users: users}, noKeyPublicIP, true, false},
		{"public non-nokey still requires auth", engine.AccessConfig{Mode: "public", Allow: allow203, NoKey: noKey9, Users: users}, publicIP, true, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ca := compileAccess(tc.acc)
			gotAllow, gotNeed := ca.checkClient(tc.peer)
			if gotAllow != tc.wantAllow || gotNeed != tc.wantNeed {
				t.Errorf("checkClient(%s) = (%v, %v), want (%v, %v)", tc.peer, gotAllow, gotNeed, tc.wantAllow, tc.wantNeed)
			}
		})
	}
}

func TestCustomUserPassSOCKS5AndHTTP(t *testing.T) {
	echoPort, backendAddr := startFakeMixedBackend(t)

	ybUserKey, err := engine.GenerateSocksKey()
	if err != nil {
		t.Fatal(err)
	}
	legacyKey, err := engine.GenerateSocksKey()
	if err != nil {
		t.Fatal(err)
	}
	// Introduce uppercase + hyphen to test Crockford normalization for yb_ user password.
	formattedUserKey := strings.ToUpper(ybUserKey[:10]) + "-" + ybUserKey[10:]

	acc := engine.AccessConfig{
		Mode: "public",
		Users: []engine.ProxyUser{
			{Username: "alice", Password: "s3cr3t!Password"},
			{Username: "kuser", Password: formattedUserKey},
		},
		Keys: map[string]string{
			"legacydev": legacyKey,
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	proxy := NewOnDemandProxy(2, "127.0.0.1:0", acc, func(context.Context) (string, error) {
		return backendAddr, nil
	}, nil)

	remotePublic := &net.TCPAddr{IP: net.ParseIP("203.0.113.5"), Port: 41234}
	localAddr := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 21000}

	dialFake := func() net.Conn {
		c1, c2 := net.Pipe()
		go proxy.handleConn(ctx, &fakeAddrConn{Conn: c2, local: localAddr, remote: remotePublic})
		return c1
	}

	t.Run("SOCKS5 valid custom creds", func(t *testing.T) {
		c := dialFake()
		defer c.Close()
		if err := doSOCKS5UserPassEcho(c, "alice", "s3cr3t!Password", echoPort, true); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("SOCKS5 wrong username rejected", func(t *testing.T) {
		c := dialFake()
		defer c.Close()
		if err := doSOCKS5UserPassEcho(c, "bob", "s3cr3t!Password", echoPort, true); err == nil {
			t.Fatal("expected rejection for wrong username")
		}
	})
	t.Run("SOCKS5 wrong password rejected", func(t *testing.T) {
		c := dialFake()
		defer c.Close()
		if err := doSOCKS5UserPassEcho(c, "alice", "wrong", echoPort, true); err == nil {
			t.Fatal("expected rejection for wrong password")
		}
	})
	t.Run("SOCKS5 yb_ user accepts normalized key with right username", func(t *testing.T) {
		c := dialFake()
		defer c.Close()
		if err := doSOCKS5UserPassEcho(c, "kuser", ybUserKey, echoPort, false); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("SOCKS5 yb_ user rejects wrong username", func(t *testing.T) {
		c := dialFake()
		defer c.Close()
		if err := doSOCKS5UserPassEcho(c, "other", ybUserKey, echoPort, false); err == nil {
			t.Fatal("expected rejection when username does not match yb_ user entry")
		}
	})
	t.Run("SOCKS5 legacy Keys accepts any username label", func(t *testing.T) {
		c := dialFake()
		defer c.Close()
		if err := doSOCKS5UserPassEcho(c, "any-label", legacyKey, echoPort, false); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("HTTP CONNECT valid custom creds", func(t *testing.T) {
		c := dialFake()
		defer c.Close()
		if _, err := doHTTPConnectEcho(c, "alice", "s3cr3t!Password", true, echoPort); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("HTTP CONNECT wrong username returns 407", func(t *testing.T) {
		c := dialFake()
		defer c.Close()
		status, err := doHTTPConnectEcho(c, "bob", "s3cr3t!Password", true, echoPort)
		if err == nil || !strings.Contains(status, "407") {
			t.Fatalf("expected 407, got status=%q err=%v", status, err)
		}
	})
	t.Run("HTTP CONNECT wrong password returns 407", func(t *testing.T) {
		c := dialFake()
		defer c.Close()
		status, err := doHTTPConnectEcho(c, "alice", "wrong", true, echoPort)
		if err == nil || !strings.Contains(status, "407") {
			t.Fatalf("expected 407, got status=%q err=%v", status, err)
		}
	})
	t.Run("HTTP CONNECT missing auth returns 407", func(t *testing.T) {
		c := dialFake()
		defer c.Close()
		status, err := doHTTPConnectEcho(c, "", "", false, echoPort)
		if err == nil || !strings.Contains(status, "407") {
			t.Fatalf("expected 407, got status=%q err=%v", status, err)
		}
	})
}

func TestLoadOrGenerateTLSConfig(t *testing.T) {
	// Disabled returns nil config.
	cfg, fp, err := LoadOrGenerateTLSConfig(TLSOptions{Enabled: false})
	if err != nil || cfg != nil || fp != "" {
		t.Fatalf("disabled TLS returned cfg=%v fp=%q err=%v", cfg, fp, err)
	}

	// Enabled without cert/key and without SelfSigned fails.
	if _, _, err := LoadOrGenerateTLSConfig(TLSOptions{Enabled: true}); err == nil {
		t.Fatal("expected error when enabled without cert/key or self-signed")
	}

	// Half-configured cert/key fails.
	if _, _, err := LoadOrGenerateTLSConfig(TLSOptions{Enabled: true, CertFile: "/tmp/only.crt"}); err == nil {
		t.Fatal("expected error when only CertFile is configured")
	}

	certDir := t.TempDir()
	opts := TLSOptions{
		Enabled:     true,
		SelfSigned:  true,
		PublishHost: "203.0.113.42",
		SNI:         "bridge.example.com",
		CertDir:     certDir,
	}
	cfg1, fp1, err := LoadOrGenerateTLSConfig(opts)
	if err != nil {
		t.Fatalf("generate self-signed: %v", err)
	}
	if cfg1 == nil || cfg1.MinVersion != tls.VersionTLS12 {
		t.Fatalf("unexpected TLS config: %+v", cfg1)
	}
	if len(fp1) != 64 {
		t.Fatalf("expected 64-char SHA-256 hex fingerprint, got %q", fp1)
	}

	// Check file permissions.
	certInfo, err := os.Stat(filepath.Join(certDir, "server.crt"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := certInfo.Mode().Perm(); perm != 0o644 {
		t.Fatalf("server.crt perm = %o, want 0644", perm)
	}
	keyInfo, err := os.Stat(filepath.Join(certDir, "server.key"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := keyInfo.Mode().Perm(); perm != 0o600 {
		t.Fatalf("server.key perm = %o, want 0600", perm)
	}

	// Verify fingerprint matches DER SHA-256 and SANs are present.
	sum := sha256.Sum256(cfg1.Certificates[0].Certificate[0])
	if want := hex.EncodeToString(sum[:]); fp1 != want {
		t.Fatalf("fingerprint = %s, want %s", fp1, want)
	}
	leaf, err := x509.ParseCertificate(cfg1.Certificates[0].Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if leaf.NotAfter.Sub(time.Now()) < 9*365*24*time.Hour {
		t.Fatalf("expected ~10-year validity, got NotAfter=%v", leaf.NotAfter)
	}
	if !certCoversSANs(leaf, []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1"), net.ParseIP("203.0.113.42")}, []string{"localhost", "bridge.example.com"}) {
		t.Fatalf("missing expected SANs: IPs=%v DNS=%v", leaf.IPAddresses, leaf.DNSNames)
	}

	// Reuse when SANs are unchanged.
	_, fp2, err := LoadOrGenerateTLSConfig(opts)
	if err != nil {
		t.Fatalf("reuse self-signed: %v", err)
	}
	if fp2 != fp1 {
		t.Fatalf("expected reused certificate fingerprint %s, got %s", fp1, fp2)
	}

	// Explicit CertFile + KeyFile load yields matching fingerprint.
	_, fpExplicit, err := LoadOrGenerateTLSConfig(TLSOptions{
		Enabled:  true,
		CertFile: filepath.Join(certDir, "server.crt"),
		KeyFile:  filepath.Join(certDir, "server.key"),
	})
	if err != nil || fpExplicit != fp1 {
		t.Fatalf("explicit load mismatch: fp=%q err=%v", fpExplicit, err)
	}

	// Regenerate when a new SAN is requested.
	opts.SNI = "new-sni.example.com"
	cfg3, fp3, err := LoadOrGenerateTLSConfig(opts)
	if err != nil {
		t.Fatalf("regenerate self-signed: %v", err)
	}
	if fp3 == fp1 {
		t.Fatal("expected regenerated certificate when new SAN requested")
	}
	leaf3, err := x509.ParseCertificate(cfg3.Certificates[0].Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if !certCoversSANs(leaf3, []net.IP{net.ParseIP("203.0.113.42")}, []string{"new-sni.example.com"}) {
		t.Fatalf("regenerated cert missing new SANs: IPs=%v DNS=%v", leaf3.IPAddresses, leaf3.DNSNames)
	}
}

func TestProxySOCKS5AndHTTPConnectOverTLS(t *testing.T) {
	echoPort, backendAddr := startFakeMixedBackend(t)

	certDir := t.TempDir()
	tlsCfg, _, err := LoadOrGenerateTLSConfig(TLSOptions{
		Enabled:     true,
		SelfSigned:  true,
		PublishHost: "127.0.0.1",
		SNI:         "bridge.local",
		CertDir:     certDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	certPEM, err := os.ReadFile(filepath.Join(certDir, "server.crt"))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certPEM) {
		t.Fatal("failed to add self-signed cert to pool")
	}
	clientTLS := &tls.Config{
		RootCAs:    roots,
		ServerName: "bridge.local",
		MinVersion: tls.VersionTLS12,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	acc := engine.AccessConfig{
		Mode: "public",
		Users: []engine.ProxyUser{
			{Username: "tlsuser", Password: "tlspassword!"},
		},
	}
	proxy := NewOnDemandProxy(3, "127.0.0.1:0", acc, func(context.Context) (string, error) {
		return backendAddr, nil
	}, nil)
	if proxy.TLSActive() {
		t.Fatal("expected TLSActive() == false before SetTLSConfig")
	}
	if err := proxy.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()

	// Hot-enable TLS after listener is already bound.
	proxy.SetTLSConfig(tlsCfg)
	if !proxy.TLSActive() {
		t.Fatal("expected TLSActive() == true after SetTLSConfig")
	}

	// Real TCP listener: SOCKS5 over TLS (loopback).
	connSocks, err := tls.DialWithDialer(&net.Dialer{Timeout: 3 * time.Second}, "tcp", proxy.ListenAddr(), clientTLS)
	if err != nil {
		t.Fatalf("tls.Dial SOCKS5: %v", err)
	}
	if err := doSOCKS5UserPassEcho(connSocks, "tlsuser", "tlspassword!", echoPort, false); err != nil {
		_ = connSocks.Close()
		t.Fatalf("SOCKS5 over TLS failed: %v", err)
	}
	_ = connSocks.Close()

	// Real TCP listener: HTTP CONNECT over TLS (loopback).
	connHTTP, err := tls.DialWithDialer(&net.Dialer{Timeout: 3 * time.Second}, "tcp", proxy.ListenAddr(), clientTLS)
	if err != nil {
		t.Fatalf("tls.Dial HTTP CONNECT: %v", err)
	}
	if _, err := doHTTPConnectEcho(connHTTP, "tlsuser", "tlspassword!", true, echoPort); err != nil {
		_ = connHTTP.Close()
		t.Fatalf("HTTP CONNECT over TLS failed: %v", err)
	}
	_ = connHTTP.Close()

	// Plaintext SOCKS5 sent to TLS listener must fail cleanly (no plaintext downgrade).
	plain, err := net.DialTimeout("tcp", proxy.ListenAddr(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = plain.SetDeadline(time.Now().Add(2 * time.Second))
	_, _ = plain.Write([]byte{0x05, 0x01, 0x00, 0x00, 0x00})
	resp := make([]byte, 2)
	if n, err := io.ReadFull(plain, resp); err == nil && n == 2 && resp[0] == 0x05 {
		_ = plain.Close()
		t.Fatal("plaintext SOCKS5 unexpectedly succeeded on TLS-enabled port")
	}
	_ = plain.Close()

	// Non-loopback public client over TLS must enforce username/password auth.
	// Use a real loopback TCP socket pair rather than unbuffered net.Pipe so concurrent
	// TLS close_notify alerts do not wait on each other's write deadlines.
	remotePublic := &net.TCPAddr{IP: net.ParseIP("203.0.113.5"), Port: 50000}
	localAddr := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 21000}
	dialFakeTLS := func() *tls.Conn {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		srvCh := make(chan net.Conn, 1)
		go func() {
			c, err := ln.Accept()
			_ = ln.Close()
			if err == nil {
				srvCh <- c
			}
		}()
		c1, err := net.DialTimeout("tcp", ln.Addr().String(), 2*time.Second)
		if err != nil {
			_ = ln.Close()
			t.Fatal(err)
		}
		c2 := <-srvCh
		go proxy.handleConn(ctx, &fakeAddrConn{Conn: c2, local: localAddr, remote: remotePublic})
		tc := tls.Client(c1, clientTLS)
		if err := tc.Handshake(); err != nil {
			t.Errorf("client TLS handshake failed: %v", err)
		}
		return tc
	}

	tc1 := dialFakeTLS()
	if err := doSOCKS5UserPassEcho(tc1, "tlsuser", "tlspassword!", echoPort, true); err != nil {
		_ = tc1.Close()
		t.Fatalf("public SOCKS5 over TLS with valid auth failed: %v", err)
	}
	_ = tc1.Close()

	tc2 := dialFakeTLS()
	if err := doSOCKS5UserPassEcho(tc2, "tlsuser", "wrongpass", echoPort, true); err == nil {
		_ = tc2.Close()
		t.Fatal("public SOCKS5 over TLS accepted wrong password")
	}
	_ = tc2.Close()

	tc3 := dialFakeTLS()
	if _, err := doHTTPConnectEcho(tc3, "tlsuser", "tlspassword!", true, echoPort); err != nil {
		_ = tc3.Close()
		t.Fatalf("public HTTP CONNECT over TLS with valid auth failed: %v", err)
	}
	_ = tc3.Close()

	tc4 := dialFakeTLS()
	if status, err := doHTTPConnectEcho(tc4, "wronguser", "tlspassword!", true, echoPort); err == nil || !strings.Contains(status, "407") {
		_ = tc4.Close()
		t.Fatalf("public HTTP CONNECT over TLS expected 407, got status=%q err=%v", status, err)
	}
	_ = tc4.Close()

	// Clearing TLS disables TLSActive().
	proxy.SetTLSConfig(nil)
	if proxy.TLSActive() {
		t.Fatal("expected TLSActive() == false after clearing TLS config")
	}
}
