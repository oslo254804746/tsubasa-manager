package appconfig_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oslo254804746/tsubasa-manager/internal/appconfig"
	"github.com/oslo254804746/tsubasa-manager/internal/config"
	"github.com/oslo254804746/tsubasa-manager/internal/node"
	"github.com/oslo254804746/tsubasa-manager/internal/port"
	"github.com/oslo254804746/tsubasa-manager/internal/storage"
)

func openTestDB(t *testing.T) (*storage.DB, *port.Allocator, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := storage.Open(filepath.Join(dir, "test.db"), filepath.Join(dir, ".master.key"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db, port.NewAllocator(db), dir
}

func TestExpandEnv(t *testing.T) {
	t.Setenv("TSUBASA_TEST_FOO", "bar")
	t.Setenv("TSUBASA_TEST_EMPTY", "")

	cases := []struct {
		in   string
		want string
	}{
		{"plain", "plain"},
		{"${TSUBASA_TEST_FOO}", "bar"},
		{"pre-${TSUBASA_TEST_FOO}-post", "pre-bar-post"},
		{"${TSUBASA_TEST_UNSET}", ""},
		{"${TSUBASA_TEST_UNSET:-fallback}", "fallback"},
		{"${TSUBASA_TEST_EMPTY:-fallback}", "fallback"},
		{"${TSUBASA_TEST_FOO:-fallback}", "bar"},
		{"$$literal", "$literal"},
		{"$${TSUBASA_TEST_FOO}", "${TSUBASA_TEST_FOO}"},
		{"${UNTERMINATED", "${UNTERMINATED"},
		{"cost=$100", "cost=$100"},
	}
	for _, tc := range cases {
		if got := appconfig.ExpandEnv(tc.in); got != tc.want {
			t.Errorf("ExpandEnv(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestLoadOrDefaultMissingFile(t *testing.T) {
	dir := t.TempDir()
	defPath := filepath.Join(dir, "config.yaml")
	st, existed, err := appconfig.LoadOrDefault("", defPath)
	if err != nil {
		t.Fatalf("LoadOrDefault: %v", err)
	}
	if existed {
		t.Fatal("expected existed=false when file missing")
	}
	if st.Path() != defPath {
		t.Fatalf("expected path %q, got %q", defPath, st.Path())
	}
	cfg := st.Config()
	if cfg.API.Enabled == nil || !*cfg.API.Enabled || cfg.API.Listen != "127.0.0.1:18080" || cfg.Exposure.Mode != config.ExposureLocal {
		t.Fatalf("unexpected default config: %+v", cfg)
	}
}

func TestEnvExpansionAndCommentPreservationOnWriteBack(t *testing.T) {
	db, pa, dir := openTestDB(t)
	t.Setenv("MY_API_SECRET", "s3cr3t-from-env")
	t.Setenv("MY_NODE_PW", "node-pw-xyz")
	t.Setenv("MY_USER_PW", "alice-pw-999")

	cfgPath := filepath.Join(dir, "config.yaml")
	rawYAML := `# 顶层注释必须保留
idle_timeout_sec: ${MY_IDLE:-180}
api:
  enabled: true
  listen: 0.0.0.0:18080
  secret: ${MY_API_SECRET} # 行尾注释
exposure:
  mode: lan
  users:
    - username: alice
      password: ${MY_USER_PW}
      enabled: true
nodes:
  - name: Tokyo
    uri: "tsubasa://${MY_NODE_PW}@203.0.113.10:15300?transport=udp&obfs=tls#Tokyo"
    socks_port: 24501
    enabled: true
`
	if err := os.WriteFile(cfgPath, []byte(rawYAML), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	st, existed, err := appconfig.LoadOrDefault(cfgPath, cfgPath)
	if err != nil || !existed {
		t.Fatalf("LoadOrDefault: existed=%v err=%v", existed, err)
	}
	if err := st.ApplyToDB(db, pa); err != nil {
		t.Fatalf("ApplyToDB: %v", err)
	}

	settings, err := db.LoadSettings()
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if settings.APISecret != "s3cr3t-from-env" || settings.IdleTimeoutSec != 180 {
		t.Fatalf("env expansion failed: secret=%q idle=%d", settings.APISecret, settings.IdleTimeoutSec)
	}
	dev, err := db.GetDeviceByName("alice")
	if err != nil || dev.SocksKey != "alice-pw-999" {
		t.Fatalf("device alice mismatch: %+v err=%v", dev, err)
	}
	staticNodes, err := db.ListStaticNodes()
	if err != nil || len(staticNodes) != 1 || staticNodes[0].Password != "node-pw-xyz" || staticNodes[0].SocksPort != 24501 {
		t.Fatalf("static node mismatch: %+v err=%v", staticNodes, err)
	}

	// Mutate an unrelated setting and add a second node via DB, then write back atomically.
	settings.SpeedtestURL = "https://example.com/speed"
	if err := db.SaveSettings(settings); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	n2 := node.DefaultNode()
	n2.Name = "Osaka"
	n2.CustomName = true
	n2.ServerHost = "203.0.113.11"
	n2.ServerPort = 15301
	n2.Password = "osaka-pw"
	n2.SocksPort = 24502
	n2.ControlPort = 25502
	n2.SourceKey = node.ComputeSourceKey(n2)
	if _, err := db.CreateNode(n2); err != nil {
		t.Fatalf("CreateNode Osaka: %v", err)
	}

	if err := st.SyncFromDBAndSave(db); err != nil {
		t.Fatalf("SyncFromDBAndSave: %v", err)
	}

	info, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected atomic save mode 0600, got %o", perm)
	}

	outBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read written config: %v", err)
	}
	out := string(outBytes)
	for _, want := range []string{
		"# 顶层注释必须保留",
		"# 行尾注释",
		"${MY_API_SECRET}",
		"${MY_IDLE:-180}",
		"${MY_USER_PW}",
		"${MY_NODE_PW}",
		"https://example.com/speed",
		"Osaka",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected written YAML to contain %q, got:\n%s", want, out)
		}
	}
	for _, leaked := range []string{"s3cr3t-from-env", "node-pw-xyz", "alice-pw-999"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("written YAML leaked expanded env value %q:\n%s", leaked, out)
		}
	}
}

func TestValidationPublicModeAndNonLoopbackAPI(t *testing.T) {
	t.Setenv("TSUBASA_API_SECRET", "")
	t.Setenv("TSUBASA_MANAGER_PASSWORD", "")
	db, pa, dir := openTestDB(t)

	// 1. Public mode without users must fail.
	p1 := filepath.Join(dir, "pub_nousers.yaml")
	if err := os.WriteFile(p1, []byte(`
api:
  enabled: true
  listen: 127.0.0.1:18080
exposure:
  mode: public
`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _, err := appconfig.LoadOrDefault(p1, p1)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ApplyToDB(db, pa); err == nil {
		t.Fatal("expected public mode without users to fail validation")
	}

	// 2. Public mode with user missing password must fail.
	p2 := filepath.Join(dir, "pub_nopass.yaml")
	if err := os.WriteFile(p2, []byte(`
exposure:
  mode: public
  users:
    - username: bob
      enabled: true
`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _, err = appconfig.LoadOrDefault(p2, p2)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ApplyToDB(db, pa); err == nil {
		t.Fatal("expected public mode with empty user password to fail validation")
	}

	// 3. Non-loopback API without secret must fail.
	p3 := filepath.Join(dir, "nonloop_nosecret.yaml")
	if err := os.WriteFile(p3, []byte(`
api:
  enabled: true
  listen: 0.0.0.0:18080
exposure:
  mode: local
`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _, err = appconfig.LoadOrDefault(p3, p3)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ApplyToDB(db, pa); err == nil {
		t.Fatal("expected non-loopback API without secret to fail validation")
	}

	// 4. Public mode with enabled user + password succeeds.
	p4 := filepath.Join(dir, "pub_ok.yaml")
	if err := os.WriteFile(p4, []byte(`
api:
  enabled: true
  listen: 0.0.0.0:18080
  secret: strong-ctrl-secret
exposure:
  mode: public
  publish_host: edge.example.com
  tls:
    enabled: true
    self_signed: true
  users:
    - username: bob
      password: bob-password
      enabled: true
`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _, err = appconfig.LoadOrDefault(p4, p4)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ApplyToDB(db, pa); err != nil {
		t.Fatalf("expected valid public config to succeed, got %v", err)
	}
}

func TestStaticVsUpstreamNodeSeparationAndPinnedPort(t *testing.T) {
	db, pa, dir := openTestDB(t)

	// Seed an upstream subscription + dynamic node in DB.
	sub, err := db.CreateSubscription(storage.Subscription{
		Name:            "UpstreamA",
		URL:             "https://example.com/sub.txt",
		Enabled:         true,
		IntervalMinutes: 120,
	})
	if err != nil {
		t.Fatalf("CreateSubscription: %v", err)
	}
	dynNode := node.DefaultNode()
	dynNode.Name = "DynNode"
	dynNode.SubscriptionID = &sub.ID
	dynNode.ServerHost = "198.51.100.1"
	dynNode.ServerPort = 15400
	dynNode.Password = "dyn-pw"
	dynNode.SocksPort = 21100
	dynNode.ControlPort = 22100
	dynNode.SourceKey = node.ComputeSourceKey(dynNode)
	dynCreated, err := db.CreateNode(dynNode)
	if err != nil {
		t.Fatalf("CreateNode dyn: %v", err)
	}

	// Seed a stale static node in DB that is NOT in YAML.
	stale := node.DefaultNode()
	stale.Name = "StaleStatic"
	stale.ServerHost = "198.51.100.2"
	stale.ServerPort = 15401
	stale.Password = "stale-pw"
	stale.SocksPort = 21101
	stale.ControlPort = 22101
	stale.SourceKey = node.ComputeSourceKey(stale)
	staleCreated, err := db.CreateNode(stale)
	if err != nil {
		t.Fatalf("CreateNode stale: %v", err)
	}

	// Seed a static node via YAML with pinned socks_port.
	cfgPath := filepath.Join(dir, "config.yaml")
	yaml1 := `
upstreams:
  - name: UpstreamA
    url: https://example.com/sub.txt
    interval_minutes: 120
    enabled: true
nodes:
  - name: PinnedStatic
    uri: "tsubasa://static-pw@203.0.113.50:15500?transport=udp&obfs=tls#PinnedStatic"
    socks_port: 24999
    group: Core
    tags: [fast, vip]
`
	if err := os.WriteFile(cfgPath, []byte(yaml1), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _, err := appconfig.LoadOrDefault(cfgPath, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ApplyToDB(db, pa); err != nil {
		t.Fatalf("ApplyToDB 1: %v", err)
	}

	// Dynamic node must still exist untouched.
	gotDyn, err := db.GetNode(dynCreated.ID)
	if err != nil || gotDyn.SubscriptionID == nil || *gotDyn.SubscriptionID != sub.ID {
		t.Fatalf("dynamic node was disturbed: %+v err=%v", gotDyn, err)
	}
	// Stale static node must have been removed.
	if _, err := db.GetNode(staleCreated.ID); err != storage.ErrNotFound {
		t.Fatalf("expected stale static node deleted, got err=%v", err)
	}
	// PinnedStatic must exist with pinned port 24999.
	statics, err := db.ListStaticNodes()
	if err != nil || len(statics) != 1 {
		t.Fatalf("expected 1 static node, got %d err=%v", len(statics), err)
	}
	if statics[0].Name != "PinnedStatic" || statics[0].SocksPort != 24999 || statics[0].GroupName != "Core" {
		t.Fatalf("unexpected static node: %+v", statics[0])
	}
	firstCtrlPort := statics[0].ControlPort

	// Re-apply idempotently: preserves ID, pinned SocksPort, and ControlPort; dynamic node still present.
	if err := st.ApplyToDB(db, pa); err != nil {
		t.Fatalf("ApplyToDB 2: %v", err)
	}
	statics2, err := db.ListStaticNodes()
	if err != nil || len(statics2) != 1 || statics2[0].ID != statics[0].ID || statics2[0].SocksPort != 24999 || statics2[0].ControlPort != firstCtrlPort {
		t.Fatalf("idempotent re-apply failed: before=%+v after=%+v err=%v", statics[0], statics2, err)
	}
	if _, err := db.GetNode(dynCreated.ID); err != nil {
		t.Fatalf("dynamic node missing after re-apply: %v", err)
	}

	// Also verify dynamic node stays untouched even if YAML omits `upstreams:` entirely.
	yamlNoUpstream := `
nodes:
  - name: PinnedStatic
    uri: "tsubasa://static-pw@203.0.113.50:15500?transport=udp&obfs=tls#PinnedStatic"
    socks_port: 24999
`
	if err := os.WriteFile(cfgPath, []byte(yamlNoUpstream), 0o600); err != nil {
		t.Fatal(err)
	}
	st2, _, err := appconfig.LoadOrDefault(cfgPath, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := st2.ApplyToDB(db, pa); err != nil {
		t.Fatalf("ApplyToDB no upstreams: %v", err)
	}
	if _, err := db.GetNode(dynCreated.ID); err != nil {
		t.Fatalf("static node sync must never delete dynamic node even when upstream removed: %v", err)
	}
}

func TestRenderTemplateAndExportFromDB(t *testing.T) {
	tmpl := appconfig.RenderTemplate(appconfig.TemplateOptions{
		URI:    "tsubasa://pw123@203.0.113.1:15300?transport=udp&obfs=tls#Demo",
		Public: true,
		TLS:    true,
		Host:   "edge.example.com",
	})
	if !strings.Contains(tmpl, "mode: public") || !strings.Contains(tmpl, "self_signed: true") || !strings.Contains(tmpl, "edge.example.com") {
		t.Fatalf("unexpected rendered template:\n%s", tmpl)
	}

	// Template must parse and validate cleanly!
	db, pa, dir := openTestDB(t)
	p := filepath.Join(dir, "init.yaml")
	if err := os.WriteFile(p, []byte(tmpl), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _, err := appconfig.LoadOrDefault(p, p)
	if err != nil {
		t.Fatalf("LoadOrDefault template: %v", err)
	}
	if err := st.ApplyToDB(db, pa); err != nil {
		t.Fatalf("ApplyToDB template: %v", err)
	}

	exported, err := appconfig.ExportFromDB(db)
	if err != nil {
		t.Fatalf("ExportFromDB: %v", err)
	}
	if !strings.Contains(string(exported), "mode: public") || !strings.Contains(string(exported), "Demo") {
		t.Fatalf("unexpected exported YAML:\n%s", string(exported))
	}
}

func TestFileNodeImportAndPreservation(t *testing.T) {
	db, pa, dir := openTestDB(t)
	nodesFile := filepath.Join(dir, "nodes.txt")
	if err := os.WriteFile(nodesFile, []byte("tsubasa://fpw1@203.0.113.20:15300?transport=udp&obfs=tls#FromFile1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.yaml")
	raw := `
nodes:
  - file: nodes.txt
    group: Imported
`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _, err := appconfig.LoadOrDefault(cfgPath, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ApplyToDB(db, pa); err != nil {
		t.Fatalf("ApplyToDB file node: %v", err)
	}
	statics, err := db.ListStaticNodes()
	if err != nil || len(statics) != 1 || statics[0].Name != "FromFile1" || statics[0].GroupName != "Imported" {
		t.Fatalf("unexpected file node: %+v err=%v", statics, err)
	}
	if err := st.SyncFromDBAndSave(db); err != nil {
		t.Fatalf("SyncFromDBAndSave: %v", err)
	}
	out, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(out), "file: nodes.txt") {
		t.Fatalf("expected file: reference preserved on write-back, got:\n%s", string(out))
	}
}

func TestLegacyUserKeyPreservation(t *testing.T) {
	db, pa, dir := openTestDB(t)
	cfgPath := filepath.Join(dir, "config.yaml")
	raw := `
exposure:
  mode: lan
  users:
    - username: tablet
      note: living room
`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _, err := appconfig.LoadOrDefault(cfgPath, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ApplyToDB(db, pa); err != nil {
		t.Fatalf("ApplyToDB 1: %v", err)
	}
	dev1, err := db.GetDeviceByName("tablet")
	if err != nil || !strings.HasPrefix(dev1.SocksKey, "yb_") || dev1.SubToken == "" {
		t.Fatalf("expected generated yb_ key and sub_token, got %+v err=%v", dev1, err)
	}
	// Re-apply with password & sub_token omitted: must preserve generated credentials!
	if err := st.ApplyToDB(db, pa); err != nil {
		t.Fatalf("ApplyToDB 2: %v", err)
	}
	dev2, err := db.GetDeviceByName("tablet")
	if err != nil || dev2.SocksKey != dev1.SocksKey || dev2.SubToken != dev1.SubToken {
		t.Fatalf("generated credentials were not preserved: before=%+v after=%+v err=%v", dev1, dev2, err)
	}
}

func TestPinnedPortSwapAndLegacySettingsLoad(t *testing.T) {
	db, pa, dir := openTestDB(t)

	// Legacy manager_settings JSON without exposure_mode should derive exposure_mode=lan from lan_enabled=true.
	if err := db.SetSetting("manager_settings", `{"lan_enabled":true,"web_listen":"127.0.0.1:18080","sub_listen":"127.0.0.1:18081","socks_port_start":21000,"socks_port_end":21999,"control_port_start":22000,"control_port_end":22999,"startup_mode":"manual","idle_timeout_sec":300,"max_retries":5}`); err != nil {
		t.Fatal(err)
	}
	legacy, err := db.LoadSettings()
	if err != nil {
		t.Fatalf("LoadSettings legacy: %v", err)
	}
	if legacy.ExposureMode != config.ExposureLAN || !legacy.LANEnabled || !legacy.APIEnabled || !legacy.SubEnabled || !legacy.MonitorEnabled {
		t.Fatalf("legacy migration mismatch: %+v", legacy)
	}
	exported, err := appconfig.ExportFromDB(db)
	if err != nil {
		t.Fatalf("ExportFromDB: %v", err)
	}
	if !strings.Contains(string(exported), "token: "+legacy.GlobalSubToken) {
		t.Fatalf("ExportFromDB missing subscription.token:\n%s", string(exported))
	}

	// Swap pinned socks_port between two static nodes without UNIQUE constraint failure.
	cfgPath := filepath.Join(dir, "swap.yaml")
	y1 := `
nodes:
  - name: A
    uri: "tsubasa://pw-a@203.0.113.30:15300?transport=udp&obfs=tls#A"
    socks_port: 24801
  - name: B
    uri: "tsubasa://pw-b@203.0.113.31:15300?transport=udp&obfs=tls#B"
    socks_port: 24802
`
	if err := os.WriteFile(cfgPath, []byte(y1), 0o600); err != nil {
		t.Fatal(err)
	}
	st1, _, err := appconfig.LoadOrDefault(cfgPath, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := st1.ApplyToDB(db, pa); err != nil {
		t.Fatalf("ApplyToDB swap 1: %v", err)
	}

	y2 := `
nodes:
  - name: A
    uri: "tsubasa://pw-a@203.0.113.30:15300?transport=udp&obfs=tls#A"
    socks_port: 24802
  - name: B
    uri: "tsubasa://pw-b@203.0.113.31:15300?transport=udp&obfs=tls#B"
    socks_port: 24801
`
	if err := os.WriteFile(cfgPath, []byte(y2), 0o600); err != nil {
		t.Fatal(err)
	}
	st2, _, err := appconfig.LoadOrDefault(cfgPath, cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := st2.ApplyToDB(db, pa); err != nil {
		t.Fatalf("ApplyToDB swap 2: %v", err)
	}
	nodes, err := db.ListStaticNodes()
	if err != nil || len(nodes) != 2 {
		t.Fatalf("unexpected static nodes after swap: %+v err=%v", nodes, err)
	}
	ports := map[string]int{}
	for _, n := range nodes {
		ports[n.Name] = n.SocksPort
	}
	if ports["A"] != 24802 || ports["B"] != 24801 {
		t.Fatalf("ports did not swap cleanly: %v", ports)
	}
}

func TestAPISecretResolvedBeforeValidation(t *testing.T) {
	db, pa, dir := openTestDB(t)
	path := filepath.Join(dir, "manager.yaml")
	t.Setenv("TSUBASA_MANAGER_PASSWORD", "legacy-value")
	for _, tc := range []struct{ yaml, env, want string }{
		{"", "", "legacy-value"},
		{"", "current-value", "current-value"},
		{"  secret: explicit-value\n", "current-value", "explicit-value"},
	} {
		t.Setenv("TSUBASA_API_SECRET", tc.env)
		if err := os.WriteFile(path, []byte("api:\n  listen: 0.0.0.0:18080\n"+tc.yaml), 0600); err != nil {
			t.Fatal(err)
		}
		store, _, err := appconfig.LoadOrDefault(path, path)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.ApplyToDB(db, pa); err != nil {
			t.Fatal(err)
		}
		if got, err := db.LoadAPISecret(); err != nil || got != tc.want {
			t.Fatalf("unexpected API secret precedence: %v", err)
		}
		if err := store.SyncFromDBAndSave(db); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "legacy-value") || strings.Contains(string(data), "current-value") {
			t.Fatal("implicit environment secret was written to YAML")
		}
	}
}
