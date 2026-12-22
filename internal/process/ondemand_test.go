package process

import (
	"context"
	"encoding/binary"
	"io"
	"net"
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
