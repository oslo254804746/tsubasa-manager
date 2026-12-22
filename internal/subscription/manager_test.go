package subscription

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/oslo254804746/tsubasa-manager/internal/port"
	"github.com/oslo254804746/tsubasa-manager/internal/storage"
)

func TestSubscriptionIncrementalSyncAndRollback(t *testing.T) {
	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		switch mode.Load() {
		case 0:
			_, _ = w.Write([]byte("tsubasa://pw1@203.0.113.50:15300?obfs=tls#OriginalName\n"))
		case 1:
			// Empty response -> must rollback and preserve existing node!
			_, _ = w.Write([]byte("   \n"))
		case 2:
			// HTTP 500 -> must rollback
			w.WriteHeader(http.StatusInternalServerError)
		case 3:
			// Updated feed: same host:port/params (must preserve custom name & port) + 1 new node
			_, _ = w.Write([]byte("tsubasa://pw1-new@203.0.113.50:15300?obfs=tls#UpstreamRenamed\ntsubasa://pw2@203.0.113.51:15301?obfs=tls#SecondNode\n"))
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	db, err := storage.Open(filepath.Join(dir, "sub.db"), filepath.Join(dir, ".master.key"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	cfg, _ := db.LoadSettings()
	cfg.AllowPrivateSubURLs = true
	if err := db.SaveSettings(cfg); err != nil {
		t.Fatal(err)
	}

	sub, err := db.CreateSubscription(storage.Subscription{Name: "TestSub", URL: srv.URL, Enabled: true, IntervalMinutes: 60})
	if err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(db, port.NewAllocator(db))
	ctx := context.Background()

	// 1. Initial sync
	res, err := mgr.Refresh(ctx, sub.ID)
	if err != nil || res.Added != 1 || res.Total != 1 {
		t.Fatalf("initial sync failed: %+v err=%v", res, err)
	}
	nodes, _ := db.ListNodes()
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(nodes))
	}
	savedPort := nodes[0].SocksPort
	nodes[0].Name = "MyCustomName"
	nodes[0].CustomName = true
	nodes[0].Tags = []string{"vip"}
	if _, err := db.UpdateNode(nodes[0]); err != nil {
		t.Fatal(err)
	}

	// 2. Empty feed -> must fail & preserve node
	mode.Store(1)
	if _, err := mgr.Refresh(ctx, sub.ID); err == nil {
		t.Fatal("expected error on empty subscription")
	}
	nodes, _ = db.ListNodes()
	if len(nodes) != 1 || nodes[0].SocksPort != savedPort {
		t.Fatalf("empty feed wiped or mutated nodes: %+v", nodes)
	}

	// 3. HTTP 500 -> must fail & preserve node
	mode.Store(2)
	if _, err := mgr.Refresh(ctx, sub.ID); err == nil {
		t.Fatal("expected error on HTTP 500 subscription")
	}
	nodes, _ = db.ListNodes()
	if len(nodes) != 1 {
		t.Fatalf("500 feed wiped nodes: %d", len(nodes))
	}

	// 4. Incremental update -> preserve custom name, tags, and port; update password; add second node
	mode.Store(3)
	res, err = mgr.Refresh(ctx, sub.ID)
	if err != nil || res.Added != 1 || res.Updated != 1 || res.Removed != 0 {
		t.Fatalf("incremental sync unexpected result: %+v err=%v", res, err)
	}
	nodes, _ = db.ListNodes()
	if len(nodes) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(nodes))
	}
	if nodes[0].Name != "MyCustomName" || nodes[0].SocksPort != savedPort || nodes[0].Password != "pw1-new" {
		t.Fatalf("custom metadata/port not preserved: %+v", nodes[0])
	}
	if len(nodes[0].Tags) != 1 || nodes[0].Tags[0] != "vip" {
		t.Fatalf("tags lost: %+v", nodes[0].Tags)
	}

	// SSRF guard blocks loopback when AllowPrivateSubURLs is false
	if _, err := FetchSafe(ctx, srv.URL, false); err == nil {
		t.Fatal("expected SSRF guard to block loopback URL")
	}
}
