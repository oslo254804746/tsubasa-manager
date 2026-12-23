package api

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/oslo254804746/tsubasa-manager/internal/config"
	"github.com/oslo254804746/tsubasa-manager/internal/node"
)

func TestSubscriptionListenerFollowsSettings(t *testing.T) {
	env := newTestEnv(t, false)
	cfg, err := env.db.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	cfg.SubEnabled = false
	cfg.SubListen = availableLoopbackAddr(t)
	if err := env.db.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	if addr := startTestListeners(t, env, ""); addr != "" {
		t.Fatalf("disabled subscription listener bound %s", addr)
	}

	updateListenerSettings(t, env, map[string]any{"sub_enabled": true}, http.StatusOK)
	assertSubscriptionHTTP(t, cfg.SubListen, cfg.GlobalSubToken)

	updateListenerSettings(t, env, map[string]any{"exposure_mode": config.ExposureLAN}, http.StatusOK)
	if addr := env.srv.subListener.Addr().(*net.TCPAddr); !addr.IP.IsUnspecified() {
		t.Fatalf("LAN subscription listener bound %s", addr)
	}
	assertSubscriptionHTTP(t, cfg.SubListen, cfg.GlobalSubToken)

	updateListenerSettings(t, env, map[string]any{"exposure_mode": config.ExposureLocal}, http.StatusOK)
	if addr := env.srv.subListener.Addr().String(); addr != cfg.SubListen {
		t.Fatalf("local subscription listener bound %s, want %s", addr, cfg.SubListen)
	}
	assertSubscriptionHTTP(t, cfg.SubListen, cfg.GlobalSubToken)

	newAddr := availableLoopbackAddr(t)
	updateListenerSettings(t, env, map[string]any{"sub_listen": newAddr}, http.StatusOK)
	assertTCPListener(t, cfg.SubListen, false)
	assertSubscriptionHTTP(t, newAddr, cfg.GlobalSubToken)

	updateListenerSettings(t, env, map[string]any{"sub_enabled": false}, http.StatusOK)
	assertTCPListener(t, newAddr, false)
	updateListenerSettings(t, env, map[string]any{"sub_enabled": true}, http.StatusOK)
	assertSubscriptionHTTP(t, newAddr, cfg.GlobalSubToken)
}

func TestSubscriptionListenerRestoresPreviousAddressOnBindFailure(t *testing.T) {
	const blockedHost = "127.0.0.2"
	env := newTestEnv(t, false)
	cfg, err := env.db.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	cfg.SubListen = "127.0.0.1:0"
	if err := env.db.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	bound := startTestListeners(t, env, "")
	_, port, err := net.SplitHostPort(bound)
	if err != nil {
		t.Fatal(err)
	}
	blocker, err := net.Listen("tcp4", net.JoinHostPort(blockedHost, port))
	if err != nil {
		t.Skipf("a second loopback address is required: %v", err)
	}
	defer blocker.Close()

	updateListenerSettings(t, env, map[string]any{
		"exposure_mode": config.ExposureLAN,
		"lan_bind_addr": blockedHost,
		"sub_listen":    bound,
	}, http.StatusBadRequest)
	stored, err := env.db.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if stored.ExposureMode != cfg.ExposureMode || stored.SubListen != cfg.SubListen {
		t.Fatalf("failed update changed settings to mode=%s, address=%s", stored.ExposureMode, stored.SubListen)
	}
	assertSubscriptionHTTP(t, bound, cfg.GlobalSubToken)
}

func TestSubscriptionListenerSettingsRespectStartupOverrides(t *testing.T) {
	t.Run("disabled", func(t *testing.T) {
		env := newTestEnv(t, false)
		addr := availableLoopbackAddr(t)
		if bound := startTestListeners(t, env, "off"); bound != "" {
			t.Fatalf("disabled subscription listener bound %s", bound)
		}
		updateListenerSettings(t, env, map[string]any{"sub_enabled": true, "sub_listen": addr}, http.StatusOK)
		assertTCPListener(t, addr, false)
	})
	t.Run("address override", func(t *testing.T) {
		env := newTestEnv(t, false)
		cfg, err := env.db.LoadSettings()
		if err != nil {
			t.Fatal(err)
		}
		cfg.SubEnabled = false
		if err := env.db.SaveSettings(cfg); err != nil {
			t.Fatal(err)
		}
		bound := startTestListeners(t, env, "127.0.0.1:0")
		addr := availableLoopbackAddr(t)
		updateListenerSettings(t, env, map[string]any{
			"exposure_mode": config.ExposureLAN,
			"sub_listen":    addr,
		}, http.StatusOK)
		assertTCPListener(t, addr, false)
		assertSubscriptionHTTP(t, bound, cfg.GlobalSubToken)
		if got := env.srv.effectiveSubBaseURL(cfg, "127.0.0.1"); got != "http://"+bound {
			t.Fatalf("subscription base URL = %s, want http://%s", got, bound)
		}
	})
}

func TestSettingsRebindSleepingOnDemandFrontend(t *testing.T) {
	const lanHost = "127.0.0.2"
	probe, err := net.Listen("tcp4", net.JoinHostPort(lanHost, "0"))
	if err != nil {
		t.Skipf("a second loopback address is required: %v", err)
	}
	_ = probe.Close()

	env := newTestEnv(t, false)
	cfg, err := env.db.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	cfg.StartupMode = config.StartupOnDemand
	if err := env.db.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	addr := availableLoopbackAddr(t)
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	socksPort, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.db.CreateNode(node.Node{Name: "sleeping", Enabled: true, SocksPort: socksPort, ControlPort: 22000}); err != nil {
		t.Fatal(err)
	}
	if err := env.proc.ApplyStartupMode(cfg); err != nil {
		t.Fatal(err)
	}
	assertTCPListener(t, addr, true)

	updateListenerSettings(t, env, map[string]any{
		"exposure_mode": config.ExposureLAN,
		"lan_bind_addr": lanHost,
	}, http.StatusOK)
	assertTCPListener(t, net.JoinHostPort(lanHost, port), true)
	assertTCPListener(t, addr, false)
}

func startTestListeners(t *testing.T, env *testEnv, subOverride string) string {
	t.Helper()
	_, addr, err := env.srv.Start("off", subOverride)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		env.srv.Shutdown(ctx)
	})
	return addr
}

func availableLoopbackAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func updateListenerSettings(t *testing.T, env *testEnv, updates map[string]any, status int) {
	t.Helper()
	resp := doReq(env.handler, http.MethodPut, "/api/v1/settings", "", nil, updates)
	if resp.Code != status {
		t.Fatalf("settings update %v returned %d (%s), want %d", updates, resp.Code, resp.Body.String(), status)
	}
}

func assertSubscriptionHTTP(t *testing.T, addr, token string) {
	t.Helper()
	client := &http.Client{Timeout: time.Second}
	req, err := http.NewRequest(http.MethodGet, "http://"+addr+"/sub/provider?token="+token, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Close = true
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("subscription request at %s failed: %v", addr, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("subscription request at %s returned %d", addr, resp.StatusCode)
	}
}

func assertTCPListener(t *testing.T, addr string, wantOpen bool) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err == nil {
		_ = conn.Close()
	}
	if (err == nil) != wantOpen {
		t.Fatalf("dial %s: %v (want listener open: %v)", addr, err, wantOpen)
	}
}
