package auth_test

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oslo254804746/tsubasa-manager/internal/auth"
	"github.com/oslo254804746/tsubasa-manager/internal/node"
	"github.com/oslo254804746/tsubasa-manager/internal/port"
	"github.com/oslo254804746/tsubasa-manager/internal/storage"
)

func TestClashStyleAPISecretAuthAndSeparation(t *testing.T) {
	dir := t.TempDir()
	db, err := storage.Open(filepath.Join(dir, "test.db"), filepath.Join(dir, ".master.key"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer db.Close()

	am := auth.New(db)
	if mode := am.AuthMode(); mode != "none" {
		t.Fatalf("expected AuthMode=none with empty secret, got %q", mode)
	}

	// Empty secret allows loopback ONLY.
	reqLoop := httptest.NewRequest(http.MethodGet, "/api/v1/nodes", nil)
	reqLoop.RemoteAddr = "127.0.0.1:54321"
	if !am.AuthenticateAdmin(reqLoop) {
		t.Fatal("empty api.secret should allow IPv4 loopback")
	}
	reqLoop6 := httptest.NewRequest(http.MethodGet, "/api/v1/nodes", nil)
	reqLoop6.RemoteAddr = "[::1]:54321"
	if !am.AuthenticateAdmin(reqLoop6) {
		t.Fatal("empty api.secret should allow IPv6 loopback")
	}
	reqRemote := httptest.NewRequest(http.MethodGet, "/api/v1/nodes", nil)
	reqRemote.RemoteAddr = "192.0.2.1:1234"
	if am.AuthenticateAdmin(reqRemote) {
		t.Fatal("empty api.secret must reject non-loopback RemoteAddr")
	}
	reqEmpty := httptest.NewRequest(http.MethodGet, "/api/v1/nodes", nil)
	reqEmpty.RemoteAddr = ""
	if am.AuthenticateAdmin(reqEmpty) {
		t.Fatal("empty api.secret must reject empty RemoteAddr")
	}

	// Configure api.secret via InitFromEnv (TSUBASA_API_SECRET).
	const apiSecret = "ctrl-secret-value-12345"
	t.Setenv("TSUBASA_API_SECRET", apiSecret)
	if err := am.InitFromEnv(); err != nil {
		t.Fatalf("InitFromEnv: %v", err)
	}
	if mode := am.AuthMode(); mode != "secret" {
		t.Fatalf("expected AuthMode=secret, got %q", mode)
	}
	if !am.VerifyAPISecret(apiSecret) {
		t.Fatal("VerifyAPISecret failed for valid secret")
	}
	if am.VerifyAPISecret("wrong-secret") || am.VerifyAPISecret("") {
		t.Fatal("VerifyAPISecret accepted invalid secret")
	}

	// Ensure secret is stored encrypted, NOT plaintext in manager_settings JSON.
	cfg, err := db.LoadSettings()
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if cfg.APISecret != apiSecret {
		t.Fatalf("LoadSettings APISecret mismatch: got %q", cfg.APISecret)
	}
	rawSettings, _, _ := db.GetSetting("manager_settings")
	if strings.Contains(rawSettings, apiSecret) {
		t.Fatalf("manager_settings JSON leaked plaintext api.secret: %s", rawSettings)
	}

	// When secret is set, even loopback without Bearer header is rejected.
	if am.AuthenticateAdmin(reqLoop) {
		t.Fatal("loopback without Bearer header must be rejected when api.secret is set")
	}
	// Valid Bearer header accepted on both loopback and remote.
	reqBearer := httptest.NewRequest(http.MethodGet, "/api/v1/nodes", nil)
	reqBearer.RemoteAddr = "203.0.113.9:40000"
	reqBearer.Header.Set("Authorization", "Bearer "+apiSecret)
	if !am.AuthenticateAdmin(reqBearer) {
		t.Fatal("valid Bearer api.secret rejected")
	}
	// Wrong Bearer header rejected.
	reqWrong := httptest.NewRequest(http.MethodGet, "/api/v1/nodes", nil)
	reqWrong.Header.Set("Authorization", "Bearer nope")
	if am.AuthenticateAdmin(reqWrong) {
		t.Fatal("wrong Bearer secret accepted")
	}

	// Query token rejected on AuthenticateAdmin, accepted on AuthenticateAdminWithQuery.
	reqQuery := httptest.NewRequest(http.MethodGet, "/api/v1/events/stream?token="+apiSecret, nil)
	if am.AuthenticateAdmin(reqQuery) {
		t.Fatal("AuthenticateAdmin must reject ?token= query parameter")
	}
	if !am.AuthenticateAdminWithQuery(reqQuery) {
		t.Fatal("AuthenticateAdminWithQuery should accept ?token=<api.secret>")
	}
	if !am.AllowQueryToken(reqQuery) {
		t.Fatal("AllowQueryToken should accept ?token=<api.secret>")
	}
	// Wrong Authorization header must NOT fall back to valid ?token=.
	reqBadHeader := httptest.NewRequest(http.MethodGet, "/api/v1/events/stream?token="+apiSecret, nil)
	reqBadHeader.Header.Set("Authorization", "Bearer bad")
	if am.AuthenticateAdminWithQuery(reqBadHeader) {
		t.Fatal("wrong Authorization header must not fall back to ?token=")
	}

	// Admin secret must NOT authorize subscription endpoints.
	if _, ok := am.AuthenticateSubscription(apiSecret); ok {
		t.Fatal("admin api.secret must NOT authorize subscriptions")
	}

	// Subscription token authorizes sub, NOT admin (with or without query fallback).
	if _, ok := am.AuthenticateSubscription(cfg.GlobalSubToken); !ok {
		t.Fatal("valid global sub token rejected")
	}
	reqSub := httptest.NewRequest(http.MethodGet, "/api/v1/nodes?token="+cfg.GlobalSubToken, nil)
	if am.AuthenticateAdmin(reqSub) || am.AuthenticateAdminWithQuery(reqSub) {
		t.Fatal("subscription token must NOT authorize admin endpoints")
	}
	reqSubBearer := httptest.NewRequest(http.MethodGet, "/api/v1/nodes", nil)
	reqSubBearer.Header.Set("Authorization", "Bearer "+cfg.GlobalSubToken)
	if am.AuthenticateAdmin(reqSubBearer) {
		t.Fatal("subscription token in Bearer header must NOT authorize admin endpoints")
	}

	// Verify ListAllSecrets includes api.secret and Redact strips it.
	secrets, err := db.ListAllSecrets()
	if err != nil {
		t.Fatalf("ListAllSecrets: %v", err)
	}
	foundSecret := false
	for _, s := range secrets {
		if s == apiSecret {
			foundSecret = true
		}
	}
	if !foundSecret {
		t.Fatal("ListAllSecrets missing api.secret")
	}

	// Port allocation & persistence sanity check.
	pa := port.NewAllocator(db)
	sp1, cp1, err := pa.AllocatePair(cfg)
	if err != nil {
		t.Fatalf("AllocatePair 1: %v", err)
	}
	n1 := node.DefaultNode()
	n1.Name = "N1"
	n1.ServerHost = "203.0.113.1"
	n1.ServerPort = 15300
	n1.Password = "my-secret-tunnel-pw"
	n1.SocksPort = sp1
	n1.ControlPort = cp1
	c1, err := db.CreateNode(n1)
	pa.Release(sp1, cp1)
	if err != nil {
		t.Fatalf("CreateNode 1: %v", err)
	}
	reloaded, err := db.GetNode(c1.ID)
	if err != nil || reloaded.Password != "my-secret-tunnel-pw" {
		t.Fatalf("password decryption mismatch: %q err=%v", reloaded.Password, err)
	}

	// Redaction check (covers api.secret, Bearer header, tunnel password, sub token, yb_ key).
	raw := "Authorization: Bearer " + apiSecret + " TSUBASA_PASSWORD=my-secret-tunnel-pw url=http://127.0.0.1:18081/sub/clash?token=" + cfg.GlobalSubToken + " key=yb_0123456789abcdefghjkmnpqrstvwxyz0123456789abcdefghjkmnpqr"
	red := auth.Redact(raw, append(secrets, "my-secret-tunnel-pw"))
	for _, leaked := range []string{apiSecret, "my-secret-tunnel-pw", cfg.GlobalSubToken} {
		if strings.Contains(red, leaked) {
			t.Fatalf("redaction leaked %q in %s", leaked, red)
		}
	}
	if !strings.Contains(red, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] markers in %s", red)
	}
}

func TestInitFromEnvLegacyFallbackAndNoOverwrite(t *testing.T) {
	dir := t.TempDir()
	db, err := storage.Open(filepath.Join(dir, "test.db"), filepath.Join(dir, ".master.key"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer db.Close()

	am := auth.New(db)
	t.Setenv("TSUBASA_API_SECRET", "")
	t.Setenv("TSUBASA_MANAGER_PASSWORD", "legacy-pass-999")
	if err := am.InitFromEnv(); err != nil {
		t.Fatalf("InitFromEnv legacy: %v", err)
	}
	if !am.VerifyAPISecret("legacy-pass-999") {
		t.Fatal("legacy TSUBASA_MANAGER_PASSWORD was not mapped to api.secret")
	}

	// Subsequent InitFromEnv must not overwrite existing secret.
	t.Setenv("TSUBASA_API_SECRET", "new-env-secret")
	if err := am.InitFromEnv(); err != nil {
		t.Fatalf("InitFromEnv second: %v", err)
	}
	if !am.VerifyAPISecret("legacy-pass-999") {
		t.Fatal("InitFromEnv unexpectedly overwrote existing api.secret")
	}
}
