package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oslo254804746/tsubasa-manager/internal/appconfig"
	"github.com/oslo254804746/tsubasa-manager/internal/config"
	"github.com/oslo254804746/tsubasa-manager/internal/node"
	"github.com/oslo254804746/tsubasa-manager/internal/process"
	"github.com/oslo254804746/tsubasa-manager/internal/storage"
)

func TestRunExportCmdUsesIsolatedDatabase(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	paths := config.ResolvePaths(filepath.Join(dir, "data # %"))
	db, err := storage.Open(paths.DBFile, paths.KeyFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	writeExportTestFile(t, "a.yaml", `
api:
  secret: live-api-secret
subscription:
  token: live-global-token
exposure:
  mode: lan
  publish_host: live.example.test
  tls: {enabled: true, self_signed: true}
  users:
    - {username: alice, password: live-password, sub_token: live-user-token}
    - {username: bob, password: bob-password, sub_token: bob-user-token}
upstreams:
  - {name: live-feed, url: https://feed.example.test/sub}
  - {name: extra-feed, url: https://extra.example.test/sub}
nodes:
  - {uri: "tsubasa://node-password@203.0.113.10:15300#Common", socks_port: 24999}
  - {uri: "tsubasa://node-password@203.0.113.11:15300#LiveOnly", socks_port: 25000}
`)
	store, _, err := appconfig.LoadOrDefault("a.yaml", "a.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyToDB(db, nil); err != nil {
		t.Fatal(err)
	}
	subs, err := db.ListSubscriptions()
	if err != nil || len(subs) != 2 {
		t.Fatalf("ListSubscriptions = %v, %v", subs, err)
	}
	dynamic := node.DefaultNode()
	dynamic.Name = "Dynamic"
	dynamic.ServerHost = "203.0.113.12"
	dynamic.ServerPort = 15300
	dynamic.Password = "dynamic-password"
	dynamic.SocksPort = 25001
	dynamic.ControlPort = 25002
	dynamic.SubscriptionID = &subs[0].ID
	if _, err := db.CreateNode(dynamic); err != nil {
		t.Fatal(err)
	}
	dynamic.Name = "ExtraDynamic"
	dynamic.SocksPort = 25003
	dynamic.ControlPort = 25004
	dynamic.SubscriptionID = &subs[1].ID
	if _, err := db.CreateNode(dynamic); err != nil {
		t.Fatal(err)
	}
	before, err := appconfig.ExportFromDB(db)
	if err != nil {
		t.Fatal(err)
	}
	_, fingerprint, err := process.LoadOrGenerateTLSConfig(process.TLSOptions{
		Enabled: true, SelfSigned: true, PublishHost: "live.example.test", CertDir: paths.Certs,
	})
	if err != nil {
		t.Fatal(err)
	}
	tlsKeyPath := filepath.Join(paths.Certs, "server.key")
	masterKey, tlsKey := readExportTestFile(t, paths.KeyFile), readExportTestFile(t, tlsKeyPath)

	writeExportTestFile(t, "b.yaml", `
api:
  secret: preview-api-secret
subscription:
  token: preview-global-token
exposure:
  mode: lan
  publish_host: preview.example.test
  tls: {enabled: true, self_signed: true}
  users:
    - {username: alice}
upstreams:
  - {name: preview-feed, url: https://feed.example.test/sub}
nodes:
  - {uri: "tsubasa://node-password@203.0.113.10:15300#Common"}
  - {uri: "tsubasa://node-password@203.0.113.13:15300#PreviewOnly", socks_port: 25003}
`)
	preview := exportTestConfig(t, paths.Root, "mihomo", "-config", "b.yaml", "-user", "alice")
	for _, want := range []string{"preview.example.test", "name: Common", "port: 24999", "name: Dynamic", "port: 25001", "name: PreviewOnly", "password: live-password"} {
		if !strings.Contains(preview, want) {
			t.Errorf("preview export missing %q:\n%s", want, preview)
		}
	}
	for _, unwanted := range []string{"LiveOnly", "ExtraDynamic", "fingerprint:"} {
		if strings.Contains(preview, unwanted) {
			t.Errorf("preview export contains %q:\n%s", unwanted, preview)
		}
	}
	if script := exportTestConfig(t, paths.Root, "verge-js", "-config", "b.yaml", "-user", "alice"); !strings.Contains(script, "token=live-user-token") {
		t.Errorf("preview export did not reuse the user's subscription token:\n%s", script)
	}
	if script := exportTestConfig(t, paths.Root, "verge-js", "-config", "b.yaml"); !strings.Contains(script, "token=preview-global-token") {
		t.Errorf("preview export did not apply the YAML subscription token:\n%s", script)
	}

	after, err := appconfig.ExportFromDB(db)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Errorf("export changed the live configuration:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if readExportTestFile(t, paths.KeyFile) != masterKey || readExportTestFile(t, tlsKeyPath) != tlsKey {
		t.Error("export changed a live key")
	}
	live := exportTestConfig(t, paths.Root, "mihomo")
	for _, want := range []string{"live.example.test", "name: LiveOnly", "name: Dynamic", "name: ExtraDynamic", fingerprint} {
		if !strings.Contains(live, want) {
			t.Errorf("live export missing %q:\n%s", want, live)
		}
	}
}

func TestRunExportCmdOfflineDoesNotCreateDataDir(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	cfgPath := filepath.Join(dir, "config.yaml")
	writeExportTestFile(t, cfgPath, `
exposure:
  tls: {enabled: true, self_signed: true}
nodes:
  - {uri: "tsubasa://node-password@203.0.113.10:15300#Offline", socks_port: 24999}
`)
	out := exportTestConfig(t, dataDir, "mihomo", "-config", cfgPath)
	if !strings.Contains(out, "name: Offline") || strings.Contains(out, "fingerprint:") {
		t.Errorf("unexpected offline export:\n%s", out)
	}
	if _, err := os.Stat(dataDir); !os.IsNotExist(err) {
		t.Fatalf("export created the data directory or stat failed: %v", err)
	}
}

func exportTestConfig(t *testing.T, dataDir, format string, args ...string) string {
	t.Helper()
	output := filepath.Join(t.TempDir(), "output")
	if err := runExportCmd(append([]string{"-data", dataDir, "-format", format, "-o", output}, args...)); err != nil {
		t.Fatal(err)
	}
	return readExportTestFile(t, output)
}

func writeExportTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readExportTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
