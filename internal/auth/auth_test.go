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

func TestStorageEncryptionAuthSeparationAndPorts(t *testing.T) {
	dir := t.TempDir()
	db, err := storage.Open(filepath.Join(dir, "test.db"), filepath.Join(dir, ".master.key"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer db.Close()

	// Auth setup + separation
	am := auth.New(db)
	if err := am.SetupPassword("admin1234"); err != nil {
		t.Fatalf("SetupPassword: %v", err)
	}
	sessTok, _, err := am.Login("admin1234")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	cfg, err := db.LoadSettings()
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}

	// Admin session authorizes admin, NOT subscription
	reqAdmin := httptest.NewRequest(http.MethodGet, "/api/v1/nodes", nil)
	reqAdmin.Header.Set("Authorization", "Bearer "+sessTok)
	if !am.AuthenticateAdmin(reqAdmin) {
		t.Fatal("valid admin token rejected")
	}
	if _, ok := am.AuthenticateSubscription(sessTok); ok {
		t.Fatal("admin session token must NOT authorize subscriptions")
	}

	// Subscription token authorizes sub, NOT admin
	if _, ok := am.AuthenticateSubscription(cfg.GlobalSubToken); !ok {
		t.Fatal("valid global sub token rejected")
	}
	reqSub := httptest.NewRequest(http.MethodGet, "/api/v1/nodes?token="+cfg.GlobalSubToken, nil)
	if am.AuthenticateAdmin(reqSub) {
		t.Fatal("subscription token must NOT authorize admin endpoints")
	}

	// Port allocation & persistence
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

	sp2, cp2, err := pa.AllocatePair(cfg)
	if err != nil {
		t.Fatalf("AllocatePair 2: %v", err)
	}
	if sp1 == sp2 || cp1 == cp2 {
		t.Fatalf("allocated duplicate ports: %d/%d vs %d/%d", sp1, cp1, sp2, cp2)
	}
	pa.Release(sp2, cp2)

	// Decryption round-trip
	reloaded, err := db.GetNode(c1.ID)
	if err != nil || reloaded.Password != "my-secret-tunnel-pw" {
		t.Fatalf("password decryption mismatch: %q err=%v", reloaded.Password, err)
	}

	// Redaction check
	raw := "TSUBASA_PASSWORD=my-secret-tunnel-pw url=http://127.0.0.1:18081/sub/clash?token=" + cfg.GlobalSubToken + " key=yb_0123456789abcdefghjkmnpqrstvwxyz0123456789abcdefghjkmnpqr"
	red := auth.Redact(raw, []string{"my-secret-tunnel-pw", cfg.GlobalSubToken})
	if strings.Contains(red, "my-secret-tunnel-pw") || strings.Contains(red, cfg.GlobalSubToken) {
		t.Fatalf("redaction leaked secret: %s", red)
	}
	if !strings.Contains(red, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] markers in %s", red)
	}
}
