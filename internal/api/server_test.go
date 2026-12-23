package api

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oslo254804746/tsubasa-manager/internal/appconfig"
	"github.com/oslo254804746/tsubasa-manager/internal/auth"
	"github.com/oslo254804746/tsubasa-manager/internal/config"
	"github.com/oslo254804746/tsubasa-manager/internal/monitor"
	"github.com/oslo254804746/tsubasa-manager/internal/port"
	"github.com/oslo254804746/tsubasa-manager/internal/process"
	"github.com/oslo254804746/tsubasa-manager/internal/storage"
	"github.com/oslo254804746/tsubasa-manager/internal/subscription"
	"github.com/oslo254804746/tsubasa-manager/internal/updater"
)

type testEnv struct {
	t       *testing.T
	dir     string
	paths   config.Paths
	db      *storage.DB
	auth    *auth.Manager
	proc    *process.Manager
	store   *appconfig.Store
	srv     *Server
	handler http.Handler
	subH    http.Handler
}

func newTestEnv(t *testing.T, withStore bool) *testEnv {
	t.Helper()
	dir := t.TempDir()
	paths := config.ResolvePaths(filepath.Join(dir, "data"))
	for _, d := range []string{paths.Root, paths.Configs, paths.Certs, paths.Sockets, paths.Logs, paths.Engines, paths.Temp} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	db, err := storage.Open(paths.DBFile, paths.KeyFile)
	if err != nil {
		t.Fatal(err)
	}
	am := auth.New(db)
	pa := port.NewAllocator(db)
	logs := process.NewLogStore(paths.Logs)
	pm := process.NewManager(db, paths, logs)
	sm := subscription.NewManager(db, pa)
	mon := monitor.New(db, pm)
	upd := updater.New(db, paths)
	srv := NewServer("test-1.0", paths, db, am, pa, pm, logs, sm, mon, upd)

	var store *appconfig.Store
	if withStore {
		cfgFile := filepath.Join(dir, "config.yaml")
		st, _, err := appconfig.LoadOrDefault("", cfgFile)
		if err != nil {
			t.Fatal(err)
		}
		store = st
		srv.SetConfigStore(store)
	}

	t.Cleanup(func() {
		pm.Shutdown()
		_ = db.Close()
	})
	return &testEnv{
		t:       t,
		dir:     dir,
		paths:   paths,
		db:      db,
		auth:    am,
		proc:    pm,
		store:   store,
		srv:     srv,
		handler: srv.buildAdminRouter(),
		subH:    srv.buildSubRouter(),
	}
}

func doReq(h http.Handler, method, target, remoteAddr string, headers map[string]string, body any) *httptest.ResponseRecorder {
	var rdr *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, target, rdr)
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	} else {
		req.RemoteAddr = "127.0.0.1:54321"
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestCORSPreflightAndPNA(t *testing.T) {
	env := newTestEnv(t, false)
	if err := env.auth.SetAPISecret("top-secret-123"); err != nil {
		t.Fatal(err)
	}

	// OPTIONS preflight must succeed (204) before requireAdmin even without Authorization.
	rec := doReq(env.handler, http.MethodOptions, "/api/v1/nodes", "203.0.113.9:1234", map[string]string{
		"Origin":                                 "https://dash.example.com",
		"Access-Control-Request-Method":          "POST",
		"Access-Control-Request-Headers":         "Authorization, Content-Type",
		"Access-Control-Request-Private-Network": "true",
	}, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for preflight, got %d (%s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://dash.example.com" {
		t.Fatalf("unexpected ACAO: %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Private-Network"); got != "true" {
		t.Fatalf("expected PNA true, got %q", got)
	}
	if !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "Authorization") {
		t.Fatalf("missing Authorization in ACAH: %q", rec.Header().Get("Access-Control-Allow-Headers"))
	}

	// Restrict origins and verify non-matching origin is not echoed.
	cfg, _ := env.db.LoadSettings()
	cfg.APICORSOrigins = []string{"https://allowed.example.com"}
	if err := env.db.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	rec2 := doReq(env.handler, http.MethodOptions, "/api/v1/nodes", "127.0.0.1:1234", map[string]string{
		"Origin": "https://evil.example.com",
	}, nil)
	if got := rec2.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("expected disallowed origin to be omitted, got %q", got)
	}
	rec3 := doReq(env.handler, http.MethodOptions, "/api/v1/nodes", "127.0.0.1:1234", map[string]string{
		"Origin": "https://allowed.example.com",
	}, nil)
	if got := rec3.Header().Get("Access-Control-Allow-Origin"); got != "https://allowed.example.com" {
		t.Fatalf("expected allowed origin echoed, got %q", got)
	}
}

func TestAPISecretAuthAndIsolation(t *testing.T) {
	env := newTestEnv(t, false)

	// 1. Default auth_mode == "none": loopback allowed, non-loopback denied.
	rec := doReq(env.handler, http.MethodGet, "/api/v1/health", "127.0.0.1:1111", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("health failed: %d", rec.Code)
	}
	var meta map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &meta)
	if meta["auth_mode"] != "none" || meta["api_version"] != "1" {
		t.Fatalf("unexpected health meta: %v", meta)
	}

	if r := doReq(env.handler, http.MethodGet, "/api/v1/nodes", "127.0.0.1:1111", nil, nil); r.Code != http.StatusOK {
		t.Fatalf("loopback without secret should pass, got %d", r.Code)
	}
	if r := doReq(env.handler, http.MethodGet, "/api/v1/nodes", "203.0.113.5:1111", nil, nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("non-loopback without secret must be 401, got %d", r.Code)
	}

	// Refuse binding non-loopback API listener when api.secret is empty.
	cfg, _ := env.db.LoadSettings()
	cfg.WebListen = "0.0.0.0:18080"
	cfg.APISecret = ""
	if err := env.db.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	if _, _, err := env.srv.Start("0.0.0.0:0", "off"); err == nil {
		t.Fatal("expected Start to reject non-loopback API listen without api.secret")
	}

	// 2. Enable api.secret: Bearer required, sub token rejected on admin API, admin secret rejected on /sub/*.
	const apiSecret = "super-api-secret-xyz"
	if err := env.auth.SetAPISecret(apiSecret); err != nil {
		t.Fatal(err)
	}
	cfg, _ = env.db.LoadSettings()
	subTok := cfg.GlobalSubToken
	if subTok == "" {
		t.Fatal("expected global sub token to exist")
	}

	stRec := doReq(env.handler, http.MethodGet, "/api/v1/auth/status", "127.0.0.1:1111", nil, nil)
	var stBody map[string]any
	_ = json.Unmarshal(stRec.Body.Bytes(), &stBody)
	if stBody["auth_mode"] != "secret" || stBody["secret_required"] != true || stBody["authenticated"] != false {
		t.Fatalf("unexpected auth/status: %v", stBody)
	}

	if r := doReq(env.handler, http.MethodPost, "/api/v1/auth/login", "127.0.0.1:1111", nil, map[string]string{"secret": "wrong"}); r.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong secret login, got %d", r.Code)
	}
	if r := doReq(env.handler, http.MethodPost, "/api/v1/auth/login", "127.0.0.1:1111", nil, map[string]string{"secret": apiSecret}); r.Code != http.StatusOK {
		t.Fatalf("expected 200 on right secret login, got %d (%s)", r.Code, r.Body.String())
	}
	if r := doReq(env.handler, http.MethodPost, "/api/v1/auth/login", "127.0.0.1:1111", nil, map[string]string{"password": apiSecret}); r.Code != http.StatusOK {
		t.Fatalf("expected 200 on password fallback login, got %d", r.Code)
	}

	// Admin endpoint rejects missing secret, ?token=<apiSecret>, and Bearer <subTok>.
	if r := doReq(env.handler, http.MethodGet, "/api/v1/nodes", "127.0.0.1:1111", nil, nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without bearer, got %d", r.Code)
	}
	if r := doReq(env.handler, http.MethodGet, "/api/v1/nodes?token="+apiSecret, "127.0.0.1:1111", nil, nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for query token on normal admin route, got %d", r.Code)
	}
	if r := doReq(env.handler, http.MethodGet, "/api/v1/nodes", "127.0.0.1:1111", map[string]string{"Authorization": "Bearer " + subTok}, nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("expected sub token rejected on admin API, got %d", r.Code)
	}
	if r := doReq(env.handler, http.MethodGet, "/api/v1/nodes", "127.0.0.1:1111", map[string]string{"Authorization": "Bearer " + apiSecret}, nil); r.Code != http.StatusOK {
		t.Fatalf("expected 200 with bearer secret, got %d", r.Code)
	}

	// Query fallback allowed on /api/v1/export/qr and /api/v1/logs/download.
	if r := doReq(env.handler, http.MethodGet, "/api/v1/export/qr?url=https://example.com&token="+apiSecret, "127.0.0.1:1111", nil, nil); r.Code != http.StatusOK {
		t.Fatalf("expected 200 on /export/qr with query token, got %d", r.Code)
	}
	if r := doReq(env.handler, http.MethodGet, "/api/v1/export/qr?url=https://example.com&token="+subTok, "127.0.0.1:1111", nil, nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("expected sub token rejected on /export/qr, got %d", r.Code)
	}

	// Subscription server rejects api.secret, accepts global sub token.
	if r := doReq(env.subH, http.MethodGet, "/sub/mihomo?token="+apiSecret, "203.0.113.5:1111", nil, nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("expected api.secret rejected on /sub/*, got %d", r.Code)
	}
	if r := doReq(env.subH, http.MethodGet, "/sub/mihomo?token="+subTok, "203.0.113.5:1111", nil, nil); r.Code != http.StatusOK {
		t.Fatalf("expected 200 on /sub/mihomo with sub token, got %d", r.Code)
	}
}

func TestYAMLWriteBackAndStaticExports(t *testing.T) {
	env := newTestEnv(t, true)

	// Create node -> triggers config.yaml write-back.
	nBody := map[string]any{
		"name":        "TokyoNode",
		"server_host": "198.51.100.10",
		"server_port": 15300,
		"password":    "node-server-secret-999",
		"transport":   "udp",
		"enabled":     true,
	}
	nRec := doReq(env.handler, http.MethodPost, "/api/v1/nodes", "127.0.0.1:1111", nil, nBody)
	if nRec.Code != http.StatusCreated {
		t.Fatalf("create node failed: %d %s", nRec.Code, nRec.Body.String())
	}

	yamlPath := env.store.Path()
	rawYAML, err := os.ReadFile(yamlPath)
	if err != nil {
		t.Fatalf("expected config.yaml written back: %v", err)
	}
	if !strings.Contains(string(rawYAML), "TokyoNode") {
		t.Fatalf("expected TokyoNode in config.yaml:\n%s", string(rawYAML))
	}

	// Create user with custom password -> written back.
	uRec := doReq(env.handler, http.MethodPost, "/api/v1/devices", "127.0.0.1:1111", nil, map[string]any{
		"username": "alice",
		"password": "alice-custom-password",
	})
	if uRec.Code != http.StatusCreated {
		t.Fatalf("create user failed: %d %s", uRec.Code, uRec.Body.String())
	}
	var alice storage.Device
	_ = json.Unmarshal(uRec.Body.Bytes(), &alice)
	if alice.Name != "alice" || alice.SocksKey != "alice-custom-password" {
		t.Fatalf("unexpected created user: %+v", alice)
	}

	// Update settings with static exports, public mode, TLS self-signed, api_secret preservation.
	updBody := map[string]any{
		"exposure_mode":    "public",
		"lan_publish_host": "edge.example.com",
		"sub_base_url":     "https://edge.example.com:18081/",
		"tls_enabled":      true,
		"tls_self_signed":  true,
		"api_secret":       "keep-me-secret",
		"exports": []map[string]any{
			{
				"format": "mihomo",
				"output": "exports/alice-mihomo.yaml",
				"mode":   "public",
				"user":   "alice",
			},
			{
				"format": "singbox",
				"output": "exports/alice-singbox.json",
				"mode":   "public",
				"user":   "alice",
			},
		},
	}
	sRec := doReq(env.handler, http.MethodPut, "/api/v1/settings", "127.0.0.1:1111", nil, updBody)
	if sRec.Code != http.StatusOK {
		t.Fatalf("update settings failed: %d %s", sRec.Code, sRec.Body.String())
	}

	// Subsequent settings update omitting api_secret MUST preserve existing api.secret.
	sRec2 := doReq(env.handler, http.MethodPut, "/api/v1/settings", "127.0.0.1:1111", map[string]string{
		"Authorization": "Bearer keep-me-secret",
	}, map[string]any{
		"tls_sni": "edge.example.com",
	})
	if sRec2.Code != http.StatusOK {
		t.Fatalf("update settings without api_secret failed: %d %s", sRec2.Code, sRec2.Body.String())
	}
	if !env.auth.VerifyAPISecret("keep-me-secret") {
		t.Fatal("expected omitted api_secret to be preserved")
	}

	// Verify /api/v1/config/yaml returns written YAML containing exposure.mode: public and alice.
	cfgRec := doReq(env.handler, http.MethodGet, "/api/v1/config/yaml", "127.0.0.1:1111", map[string]string{
		"Authorization": "Bearer keep-me-secret",
	}, nil)
	if cfgRec.Code != http.StatusOK {
		t.Fatalf("GET /config/yaml failed: %d %s", cfgRec.Code, cfgRec.Body.String())
	}
	var cfgResp map[string]string
	_ = json.Unmarshal(cfgRec.Body.Bytes(), &cfgResp)
	if !strings.Contains(cfgResp["yaml"], "public") || !strings.Contains(cfgResp["yaml"], "alice") {
		t.Fatalf("unexpected /config/yaml:\n%s", cfgResp["yaml"])
	}

	// Verify static export files were created relative to config.yaml dir.
	mihomoPath := filepath.Join(env.dir, "exports", "alice-mihomo.yaml")
	mihomoData, err := os.ReadFile(mihomoPath)
	if err != nil {
		t.Fatalf("expected static mihomo export at %s: %v", mihomoPath, err)
	}
	mihomoStr := string(mihomoData)
	if !strings.Contains(mihomoStr, "edge.example.com") ||
		!strings.Contains(mihomoStr, "alice-custom-password") ||
		!strings.Contains(mihomoStr, "tls: true") ||
		!strings.Contains(mihomoStr, "skip-cert-verify: true") ||
		strings.Contains(mihomoStr, "node-server-secret-999") {
		t.Fatalf("unexpected static mihomo export:\n%s", mihomoStr)
	}

	sbPath := filepath.Join(env.dir, "exports", "alice-singbox.json")
	sbData, err := os.ReadFile(sbPath)
	if err != nil {
		t.Fatalf("expected static singbox export: %v", err)
	}
	if !strings.Contains(string(sbData), `"type": "http"`) || !strings.Contains(string(sbData), `"enabled": true`) {
		t.Fatalf("unexpected static singbox export:\n%s", string(sbData))
	}

	// Verify explicit POST /api/v1/exports/run.
	expRec := doReq(env.handler, http.MethodPost, "/api/v1/exports/run", "127.0.0.1:1111", map[string]string{
		"Authorization": "Bearer keep-me-secret",
	}, nil)
	if expRec.Code != http.StatusOK {
		t.Fatalf("POST /exports/run failed: %d %s", expRec.Code, expRec.Body.String())
	}
	var expResp struct {
		Files []ExportedFile `json:"files"`
	}
	_ = json.Unmarshal(expRec.Body.Bytes(), &expResp)
	if len(expResp.Files) != 2 {
		t.Fatalf("expected 2 exported files, got %d", len(expResp.Files))
	}

	// Verify preview & /sub/* TLS fields and credential isolation.
	prevRec := doReq(env.handler, http.MethodGet, "/api/v1/export/preview?format=mihomo&user=alice", "127.0.0.1:1111", map[string]string{
		"Authorization": "Bearer keep-me-secret",
	}, nil)
	if prevRec.Code != http.StatusOK {
		t.Fatalf("preview failed: %d %s", prevRec.Code, prevRec.Body.String())
	}
	var prevBody map[string]any
	_ = json.Unmarshal(prevRec.Body.Bytes(), &prevBody)
	if prevBody["tls_enabled"] != true || prevBody["tls_fingerprint"] == "" {
		t.Fatalf("expected tls_enabled & fingerprint in preview: %v", prevBody)
	}
	if !strings.HasPrefix(prevBody["sub_url"].(string), "https://edge.example.com:18081/sub/mihomo?token=") {
		t.Fatalf("expected SubBaseURL honored in sub_url, got %v", prevBody["sub_url"])
	}

	// Global token on /sub/mihomo in public mode MUST NOT leak alice's password.
	curCfg, _ := env.db.LoadSettings()
	globSub := doReq(env.subH, http.MethodGet, "/sub/mihomo?token="+curCfg.GlobalSubToken, "203.0.113.5:1111", nil, nil)
	if globSub.Code != http.StatusOK {
		t.Fatalf("global sub failed: %d", globSub.Code)
	}
	if strings.Contains(globSub.Body.String(), "alice-custom-password") {
		t.Fatalf("global token leaked user credentials:\n%s", globSub.Body.String())
	}

	// User token on /sub/mihomo embeds alice's credentials and TLS fingerprint.
	userSub := doReq(env.subH, http.MethodGet, "/sub/mihomo?token="+alice.SubToken, "203.0.113.5:1111", nil, nil)
	if userSub.Code != http.StatusOK {
		t.Fatalf("user sub failed: %d", userSub.Code)
	}
	if !strings.Contains(userSub.Body.String(), "alice-custom-password") ||
		!strings.Contains(userSub.Body.String(), "fingerprint: "+env.proc.TLSFingerprint()) {
		t.Fatalf("expected alice creds + TLS fingerprint in user sub:\n%s", userSub.Body.String())
	}
}

func TestPublicModeUserValidation(t *testing.T) {
	env := newTestEnv(t, false)

	// Switching to public with zero users must fail.
	r := doReq(env.handler, http.MethodPut, "/api/v1/settings", "127.0.0.1:1111", nil, map[string]any{
		"exposure_mode": "public",
	})
	if r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 switching to public with zero users, got %d (%s)", r.Code, r.Body.String())
	}

	// Create one user, then switch to public -> succeeds.
	u1 := doReq(env.handler, http.MethodPost, "/api/v1/devices", "127.0.0.1:1111", nil, map[string]any{
		"username": "onlyuser",
		"password": "strong-password-1",
	})
	if u1.Code != http.StatusCreated {
		t.Fatalf("create user failed: %d", u1.Code)
	}
	var d1 storage.Device
	_ = json.Unmarshal(u1.Body.Bytes(), &d1)

	r = doReq(env.handler, http.MethodPut, "/api/v1/settings", "127.0.0.1:1111", nil, map[string]any{
		"exposure_mode": "public",
	})
	if r.Code != http.StatusOK {
		t.Fatalf("expected 200 switching to public with 1 user, got %d (%s)", r.Code, r.Body.String())
	}

	// Disabling or deleting the last enabled user in public mode must fail.
	disRec := doReq(env.handler, http.MethodPut, "/api/v1/devices/"+jsonNum(d1.ID), "127.0.0.1:1111", nil, map[string]any{
		"enabled": false,
	})
	if disRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 disabling last user in public mode, got %d", disRec.Code)
	}
	delRec := doReq(env.handler, http.MethodDelete, "/api/v1/devices/"+jsonNum(d1.ID), "127.0.0.1:1111", nil, nil)
	if delRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 deleting last user in public mode, got %d", delRec.Code)
	}

	// Add second user -> deleting first succeeds.
	u2 := doReq(env.handler, http.MethodPost, "/api/v1/devices", "127.0.0.1:1111", nil, map[string]any{
		"username": "second",
		"password": "strong-password-2",
	})
	if u2.Code != http.StatusCreated {
		t.Fatalf("create second user failed: %d", u2.Code)
	}
	delRec2 := doReq(env.handler, http.MethodDelete, "/api/v1/devices/"+jsonNum(d1.ID), "127.0.0.1:1111", nil, nil)
	if delRec2.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting one of two users, got %d (%s)", delRec2.Code, delRec2.Body.String())
	}
}

func jsonNum(id int64) string {
	b, _ := json.Marshal(id)
	return string(b)
}

func TestExternalUIServingAndExtraction(t *testing.T) {
	env := newTestEnv(t, false)

	// Without external_ui, GET / returns JSON discovery hint.
	rootRec := doReq(env.handler, http.MethodGet, "/", "127.0.0.1:1111", nil, nil)
	if rootRec.Code != http.StatusOK || !strings.Contains(rootRec.Body.String(), "/api/v1") {
		t.Fatalf("expected discovery JSON on /, got %d %s", rootRec.Code, rootRec.Body.String())
	}

	// Build a zip with single top-level dir containing index.html and asset.
	zipBytes := buildTestZip(t, map[string]string{
		"dist/index.html": "<html>tsubasa-ui</html>",
		"dist/app.js":     "console.log('ok');",
	})
	zipSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ui.zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipBytes)
		case "/ui.tar.gz":
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write(buildTestTarGz(t, map[string]string{
				"dash/index.html": "<html>tar-ui</html>",
			}))
		case "/evil.zip":
			_, _ = w.Write(buildTestZip(t, map[string]string{
				"../escape.txt": "pwned",
			}))
		}
	}))
	defer zipSrv.Close()

	uiDir := filepath.Join(env.dir, "ui-zip")
	gotDir, err := EnsureExternalUI(context.Background(), uiDir, zipSrv.URL+"/ui.zip")
	if err != nil {
		t.Fatalf("EnsureExternalUI zip failed: %v", err)
	}
	env.srv.SetExternalUIDir(gotDir)

	// GET / redirects to /ui/.
	redir := doReq(env.handler, http.MethodGet, "/", "127.0.0.1:1111", nil, nil)
	if redir.Code != http.StatusFound || redir.Header().Get("Location") != "/ui/" {
		t.Fatalf("expected 302 -> /ui/, got %d loc=%q", redir.Code, redir.Header().Get("Location"))
	}
	// /ui/ serves index.html, /ui/app.js serves asset, /ui/settings falls back to index.html.
	idx := doReq(env.handler, http.MethodGet, "/ui/", "127.0.0.1:1111", nil, nil)
	if idx.Code != http.StatusOK || !strings.Contains(idx.Body.String(), "tsubasa-ui") {
		t.Fatalf("unexpected /ui/ response: %d %s", idx.Code, idx.Body.String())
	}
	asset := doReq(env.handler, http.MethodGet, "/ui/app.js", "127.0.0.1:1111", nil, nil)
	if asset.Code != http.StatusOK || !strings.Contains(asset.Body.String(), "console.log") {
		t.Fatalf("unexpected /ui/app.js response: %d %s", asset.Code, asset.Body.String())
	}
	spa := doReq(env.handler, http.MethodGet, "/ui/settings", "127.0.0.1:1111", nil, nil)
	if spa.Code != http.StatusOK || !strings.Contains(spa.Body.String(), "tsubasa-ui") {
		t.Fatalf("unexpected SPA fallback response: %d %s", spa.Code, spa.Body.String())
	}

	// tar.gz extraction works.
	tarDir := filepath.Join(env.dir, "ui-tar")
	if _, err := EnsureExternalUI(context.Background(), tarDir, zipSrv.URL+"/ui.tar.gz"); err != nil {
		t.Fatalf("EnsureExternalUI tar.gz failed: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(tarDir, "index.html")); err != nil || !strings.Contains(string(b), "tar-ui") {
		t.Fatalf("unexpected tar extracted index.html: %v %q", err, string(b))
	}

	// ZipSlip archive must be rejected.
	evilDir := filepath.Join(env.dir, "ui-evil")
	if _, err := EnsureExternalUI(context.Background(), evilDir, zipSrv.URL+"/evil.zip"); err == nil {
		t.Fatal("expected ZipSlip archive to be rejected")
	}
	if _, err := os.Stat(filepath.Join(env.dir, "escape.txt")); err == nil {
		t.Fatal("ZipSlip wrote file outside target directory!")
	}
}

func buildTestZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		fw, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func buildTestTarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	for name, content := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o644,
			Size: int64(len(content)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLoopbackCORSRequiresTrustedOriginWithoutSecret(t *testing.T) {
	env := newTestEnv(t, true)
	origin := "https://dashboard.example.com"
	headers := map[string]string{"Origin": origin, "Access-Control-Request-Private-Network": "true"}
	for _, method := range []string{http.MethodOptions, http.MethodGet, http.MethodPost} {
		r := doReq(env.handler, method, "/api/v1/settings/rotate-sub-token", "", headers, nil)
		if r.Code != http.StatusForbidden || r.Header().Get("Access-Control-Allow-Origin") != "" || r.Header().Get("Access-Control-Allow-Private-Network") != "" {
			t.Fatalf("untrusted origin for %s: %d %v", method, r.Code, r.Header())
		}
	}
	if _, err := os.Stat(env.store.Path()); !os.IsNotExist(err) {
		t.Fatal("cross-origin POST reached mutation handler")
	}
	// httptest.NewRequest uses example.com as Host.
	local := doReq(env.handler, http.MethodPut, "/api/v1/settings", "", map[string]string{"Origin": "http://example.com"}, map[string]int{"idle_timeout_sec": 450})
	if local.Code != http.StatusOK {
		t.Fatalf("same-origin UI: %s", local.Body)
	}
	cfg, err := env.db.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	cfg.APICORSOrigins = []string{"*", origin}
	if err := env.db.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	r := doReq(env.handler, http.MethodGet, "/api/v1/nodes", "", headers, nil)
	if r.Code != http.StatusOK || r.Header().Get("Access-Control-Allow-Origin") != origin {
		t.Fatalf("trusted dashboard: %d %v", r.Code, r.Header())
	}
}

func TestEmptyOriginListStaysClosedAfterWriteBack(t *testing.T) {
	env := newTestEnv(t, true)
	resp := doReq(env.handler, http.MethodPut, "/api/v1/settings", "", nil,
		map[string]any{"api_secret": "test-only", "api_cors_origins": []string{}})
	if resp.Code != http.StatusOK {
		t.Fatal(resp.Body.String())
	}
	store, _, err := appconfig.LoadOrDefault(env.store.Path(), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyToDB(env.db, nil); err != nil {
		t.Fatal(err)
	}
	rec := doReq(env.handler, http.MethodOptions, "/api/v1/nodes", "", map[string]string{"Origin": "https://dashboard.example.com"}, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("empty origin list reverted to wildcard: %d", rec.Code)
	}
}

func TestWriteBackStatusAndRetry(t *testing.T) {
	env := newTestEnv(t, true)
	// A directory at the config path makes atomic replacement fail even as root.
	if err := os.Mkdir(env.store.Path(), 0700); err != nil {
		t.Fatal(err)
	}
	update := func(want string) {
		t.Helper()
		rec := doReq(env.handler, http.MethodPut, "/api/v1/settings", "", map[string]string{"Origin": "http://example.com"}, map[string]int{"idle_timeout_sec": 610})
		if rec.Code != http.StatusOK || rec.Header().Get(configPersistedHeader) != want || !strings.Contains(rec.Header().Get("Access-Control-Expose-Headers"), configPersistedHeader) {
			t.Fatalf("expected persisted=%s, got %d %v", want, rec.Code, rec.Header())
		}
		var settings config.Settings
		if err := json.Unmarshal(rec.Body.Bytes(), &settings); err != nil || settings.IdleTimeoutSec != 610 {
			t.Fatalf("missing applied settings: %v", err)
		}
	}
	update("false")
	if err := os.Remove(env.store.Path()); err != nil {
		t.Fatal(err)
	}
	update("true")
	data, err := os.ReadFile(env.store.Path())
	if err != nil || !strings.Contains(string(data), "idle_timeout_sec: 610") {
		t.Fatalf("retry did not save settings: %v", err)
	}
}

func TestV2RayTLSExportRejectedAcrossEndpoints(t *testing.T) {
	env := newTestEnv(t, true)
	cfg, err := env.db.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	cfg.TLSEnabled, cfg.TLSSelfSigned = true, true
	if err := env.db.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}
	for _, rec := range []*httptest.ResponseRecorder{
		doReq(env.handler, http.MethodGet, "/api/v1/export/preview?format=v2ray", "", nil, nil),
		doReq(env.subH, http.MethodGet, "/sub/v2ray?token="+cfg.GlobalSubToken, "", nil, nil),
	} {
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "TLS") {
			t.Fatalf("expected TLS error, got %d %s", rec.Code, rec.Body)
		}
	}
	cfg.Exports = []config.ExportRule{{Format: "v2ray", Output: "unsupported.txt"}, {Format: "mihomo", Output: "mihomo.yaml"}}
	files, err := env.srv.RunStaticExports(cfg)
	if err == nil || !strings.Contains(err.Error(), "TLS") || len(files) != 1 || files[0].Format != "mihomo" {
		t.Fatalf("unexpected static exports: %v, %v", files, err)
	}
	if _, err := os.Stat(filepath.Join(env.dir, "unsupported.txt")); !os.IsNotExist(err) {
		t.Fatal("wrote unusable TLS links")
	}
}
