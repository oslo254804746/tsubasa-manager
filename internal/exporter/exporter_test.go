package exporter

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oslo254804746/tsubasa-manager/internal/node"
	"gopkg.in/yaml.v3"
)

func sampleNodes() []node.Node {
	a := node.DefaultNode()
	a.ID = 1
	a.Name = "🇯🇵 日本东京"
	a.ServerHost = "203.0.113.10"
	a.ServerPort = 15300
	a.Password = "TOP_SECRET_SERVER_PW"
	a.SocksPort = 21000
	a.GroupName = "日本"

	b := node.DefaultNode()
	b.ID = 2
	b.Name = "🇯🇵 日本东京" // duplicate name test
	b.ServerHost = "203.0.113.11"
	b.ServerPort = 15300
	b.Password = "ANOTHER_SECRET_PW"
	b.SocksPort = 21001
	b.GroupName = "日本"
	return []node.Node{a, b}
}

func TestExportersNeverLeakPasswordAndValidSchemas(t *testing.T) {
	nodes := sampleNodes()
	opts := Options{
		ServerHost:   "192.168.1.50",
		AuthUser:     "iphone",
		AuthPassword: "yb_dummydevicekey",
		ProviderURL:  "http://192.168.1.50:18081/sub/provider?token=abc",
		TargetGroup:  "节点选择",
		ProviderName: "Tsubasa-Local",
	}

	// Clash & Mihomo
	for name, fn := range map[string]func([]node.Node, Options) (string, error){
		"clash":    ExportClash,
		"mihomo":   ExportMihomo,
		"provider": ExportProvider,
	} {
		out, err := fn(nodes, opts)
		if err != nil {
			t.Fatalf("%s error: %v", name, err)
		}
		if strings.Contains(out, "TOP_SECRET_SERVER_PW") || strings.Contains(out, "ANOTHER_SECRET_PW") {
			t.Fatalf("%s leaked server password!", name)
		}
		var doc map[string]any
		if err := yaml.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("%s invalid YAML: %v", name, err)
		}
		if name == "mihomo" && !strings.Contains(out, "route-exclude-address") {
			t.Fatalf("mihomo output missing route-exclude-address")
		}
		if name != "provider" && !strings.Contains(out, "IP-CIDR,203.0.113.10/32,DIRECT,no-resolve") {
			t.Fatalf("%s missing anti-loop rule", name)
		}
	}

	// v2rayNG Base64 round-trip
	v2, err := ExportV2Ray(nodes, opts)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := base64.StdEncoding.DecodeString(v2)
	if err != nil {
		t.Fatalf("v2ray invalid base64: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(dec)), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "socks://") {
		t.Fatalf("unexpected v2ray output: %q", string(dec))
	}
	if strings.Contains(string(dec), "TOP_SECRET_SERVER_PW") {
		t.Fatal("v2ray leaked server password")
	}

	// sing-box JSON
	sb, err := ExportSingBox(nodes, opts)
	if err != nil {
		t.Fatalf("sing-box error: %v", err)
	}
	if strings.Contains(sb, "TOP_SECRET_SERVER_PW") {
		t.Fatal("sing-box leaked server password")
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(sb), &parsed); err != nil {
		t.Fatalf("sing-box invalid JSON: %v", err)
	}
}

func assertNoSecretLeak(t *testing.T, format, out string) {
	t.Helper()
	if strings.Contains(out, "TOP_SECRET_SERVER_PW") || strings.Contains(out, "ANOTHER_SECRET_PW") {
		t.Fatalf("%s leaked Tsubasa server password!", format)
	}
}

func assertNoBackendIPs(t *testing.T, format, out string) {
	t.Helper()
	if strings.Contains(out, "203.0.113.10") || strings.Contains(out, "203.0.113.11") {
		t.Fatalf("%s unexpectedly included backend tsubasa-tun IP in public mode: %s", format, out)
	}
}

func singBoxOutbounds(t *testing.T, raw string) ([]map[string]any, []map[string]any) {
	t.Helper()
	var parsed struct {
		Outbounds []map[string]any `json:"outbounds"`
		Route     struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("sing-box invalid JSON: %v", err)
	}
	return parsed.Outbounds, parsed.Route.Rules
}

func TestPublicModeBypassAndCredentials(t *testing.T) {
	nodes := sampleNodes()

	cases := []struct {
		name           string
		serverHost     string
		expectedHost   string
		expectedRule   string
		expectedCIDR   string // empty when domain
		expectedV2Addr string
	}{
		{
			name:           "public IPv4",
			serverHost:     "198.51.100.7",
			expectedHost:   "198.51.100.7",
			expectedRule:   "IP-CIDR,198.51.100.7/32,DIRECT,no-resolve",
			expectedCIDR:   "198.51.100.7/32",
			expectedV2Addr: "198.51.100.7:21000",
		},
		{
			name:           "public domain",
			serverHost:     "bridge.example.com",
			expectedHost:   "bridge.example.com",
			expectedRule:   "DOMAIN,bridge.example.com,DIRECT",
			expectedCIDR:   "",
			expectedV2Addr: "bridge.example.com:21000",
		},
		{
			name:           "public IPv6 bracketed",
			serverHost:     "[2001:db8::9]",
			expectedHost:   "2001:db8::9",
			expectedRule:   "IP-CIDR6,2001:db8::9/128,DIRECT,no-resolve",
			expectedCIDR:   "2001:db8::9/128",
			expectedV2Addr: "[2001:db8::9]:21000",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := Options{
				ServerHost:   tc.serverHost,
				AuthUser:     "alice",
				AuthPassword: "s3cr3t-user-pw",
				ProviderURL:  "https://" + tc.serverHost + ":18081/sub/provider?token=tok",
				TargetGroup:  "Proxy",
				ProviderName: "Tsubasa-Public",
				InlineMode:   true,
				ExposureMode: "public",
			}

			// Clash, Mihomo, Provider
			for fmtName, fn := range map[string]func([]node.Node, Options) (string, error){
				"clash":    ExportClash,
				"mihomo":   ExportMihomo,
				"provider": ExportProvider,
			} {
				out, err := fn(nodes, opts)
				if err != nil {
					t.Fatalf("%s error: %v", fmtName, err)
				}
				assertNoSecretLeak(t, fmtName, out)
				assertNoBackendIPs(t, fmtName, out)

				var doc struct {
					TUN struct {
						RouteExcludeAddress []string `yaml:"route-exclude-address"`
					} `yaml:"tun"`
					Proxies []map[string]any `yaml:"proxies"`
					Rules   []string         `yaml:"rules"`
				}
				if err := yaml.Unmarshal([]byte(out), &doc); err != nil {
					t.Fatalf("%s invalid YAML: %v", fmtName, err)
				}
				if len(doc.Proxies) != 2 {
					t.Fatalf("%s expected 2 proxies, got %d", fmtName, len(doc.Proxies))
				}
				for _, p := range doc.Proxies {
					if p["server"] != tc.expectedHost {
						t.Fatalf("%s proxy server = %v, want %q", fmtName, p["server"], tc.expectedHost)
					}
					if p["username"] != "alice" || p["password"] != "s3cr3t-user-pw" {
						t.Fatalf("%s proxy credentials mismatch: user=%v pass=%v", fmtName, p["username"], p["password"])
					}
					if _, hasTLS := p["tls"]; hasTLS {
						t.Fatalf("%s unexpectedly emitted tls when TLSEnabled=false", fmtName)
					}
				}
				if fmtName != "provider" {
					if !strings.Contains(out, tc.expectedRule) {
						t.Fatalf("%s missing public bypass rule %q:\n%s", fmtName, tc.expectedRule, out)
					}
				}
				if fmtName == "mihomo" {
					if tc.expectedCIDR != "" {
						if len(doc.TUN.RouteExcludeAddress) != 1 || doc.TUN.RouteExcludeAddress[0] != tc.expectedCIDR {
							t.Fatalf("mihomo route-exclude-address = %v, want [%s]", doc.TUN.RouteExcludeAddress, tc.expectedCIDR)
						}
					} else if len(doc.TUN.RouteExcludeAddress) != 0 {
						t.Fatalf("mihomo expected empty route-exclude-address for domain, got %v", doc.TUN.RouteExcludeAddress)
					}
				}
			}

			// Provider snippet
			snippet := ExportProviderSnippet(nodes, opts)
			assertNoSecretLeak(t, "provider-snippet", snippet)
			assertNoBackendIPs(t, "provider-snippet", snippet)
			if !strings.Contains(snippet, tc.expectedRule) {
				t.Fatalf("provider snippet missing rule %q:\n%s", tc.expectedRule, snippet)
			}
			if tc.expectedCIDR != "" && !strings.Contains(snippet, "- "+tc.expectedCIDR) {
				t.Fatalf("provider snippet missing route-exclude-address %q:\n%s", tc.expectedCIDR, snippet)
			}
			if tc.expectedCIDR == "" && strings.Contains(snippet, "route-exclude-address") {
				t.Fatalf("provider snippet should omit route-exclude-address for domain:\n%s", snippet)
			}

			// Verge JS (inline)
			js := ExportVergeJS(nodes, opts)
			assertNoSecretLeak(t, "verge-js", js)
			assertNoBackendIPs(t, "verge-js", js)
			if !strings.Contains(js, tc.expectedHost) || !strings.Contains(js, "alice") || !strings.Contains(js, "s3cr3t-user-pw") {
				t.Fatalf("verge-js missing public host or credentials:\n%s", js)
			}
			if !strings.Contains(js, tc.expectedRule) {
				t.Fatalf("verge-js missing bypass rule %q:\n%s", tc.expectedRule, js)
			}
			if tc.expectedCIDR != "" && !strings.Contains(js, `excludeCIDRs = ["`+tc.expectedCIDR+`"]`) {
				t.Fatalf("verge-js missing excludeCIDRs for %q:\n%s", tc.expectedCIDR, js)
			}
			if tc.expectedCIDR == "" && !strings.Contains(js, "excludeCIDRs = null") && !strings.Contains(js, "excludeCIDRs = []") {
				t.Fatalf("verge-js unexpected excludeCIDRs for domain:\n%s", js)
			}
			if strings.Contains(js, `"tls"`) {
				t.Fatalf("verge-js unexpectedly emitted tls when TLSEnabled=false:\n%s", js)
			}

			// v2rayNG
			v2, err := ExportV2Ray(nodes, opts)
			if err != nil {
				t.Fatal(err)
			}
			dec, err := base64.StdEncoding.DecodeString(v2)
			if err != nil {
				t.Fatalf("v2ray invalid base64: %v", err)
			}
			v2Str := string(dec)
			assertNoSecretLeak(t, "v2ray", v2Str)
			assertNoBackendIPs(t, "v2ray", v2Str)
			wantCreds := base64.URLEncoding.WithPadding(base64.NoPadding).EncodeToString([]byte("alice:s3cr3t-user-pw"))
			wantPrefix := "socks://" + wantCreds + "@" + tc.expectedV2Addr + "#"
			if !strings.HasPrefix(v2Str, wantPrefix) {
				t.Fatalf("v2ray output %q does not start with %q", v2Str, wantPrefix)
			}

			// sing-box
			sb, err := ExportSingBox(nodes, opts)
			if err != nil {
				t.Fatalf("sing-box error: %v", err)
			}
			assertNoSecretLeak(t, "sing-box", sb)
			assertNoBackendIPs(t, "sing-box", sb)
			outbounds, rules := singBoxOutbounds(t, sb)
			checkedNodes := 0
			for _, ob := range outbounds {
				if ob["type"] == "selector" || ob["type"] == "urltest" || ob["type"] == "direct" {
					continue
				}
				checkedNodes++
				if ob["type"] != "socks" || ob["version"] != "5" {
					t.Fatalf("sing-box expected socks v5 without TLS, got %v", ob)
				}
				if ob["server"] != tc.expectedHost || ob["username"] != "alice" || ob["password"] != "s3cr3t-user-pw" {
					t.Fatalf("sing-box outbound host/creds mismatch: %v", ob)
				}
				if _, hasTLS := ob["tls"]; hasTLS {
					t.Fatalf("sing-box unexpectedly emitted tls when TLSEnabled=false: %v", ob)
				}
			}
			if checkedNodes != 2 {
				t.Fatalf("sing-box expected 2 node outbounds, got %d", checkedNodes)
			}
			foundBypass := false
			for _, r := range rules {
				if tc.expectedCIDR != "" {
					if arr, ok := r["ip_cidr"].([]any); ok && len(arr) == 1 && arr[0] == tc.expectedCIDR && r["outbound"] == "direct" {
						foundBypass = true
					}
				} else {
					if arr, ok := r["domain"].([]any); ok && len(arr) == 1 && arr[0] == tc.expectedHost && r["outbound"] == "direct" {
						foundBypass = true
					}
				}
			}
			if !foundBypass {
				t.Fatalf("sing-box route.rules missing public bypass rule: %v", rules)
			}
		})
	}
}

func TestPublicModeWithTLS(t *testing.T) {
	nodes := sampleNodes()
	opts := Options{
		ServerHost:     "bridge.example.com",
		AuthUser:       "bob",
		AuthPassword:   "bob-custom-pass",
		ProviderURL:    "https://bridge.example.com:18081/sub/provider?token=tok",
		TargetGroup:    "Proxy",
		ProviderName:   "Tsubasa-TLS",
		InlineMode:     true,
		ExposureMode:   "public",
		TLSEnabled:     true,
		SkipCertVerify: true,
		TLSServerName:  "sni.example.com",
		TLSFingerprint: "aa:bb:cc:dd",
	}

	// Clash, Mihomo, Provider
	for fmtName, fn := range map[string]func([]node.Node, Options) (string, error){
		"clash":    ExportClash,
		"mihomo":   ExportMihomo,
		"provider": ExportProvider,
	} {
		out, err := fn(nodes, opts)
		if err != nil {
			t.Fatalf("%s error: %v", fmtName, err)
		}
		assertNoSecretLeak(t, fmtName, out)
		assertNoBackendIPs(t, fmtName, out)

		var doc struct {
			Proxies []map[string]any `yaml:"proxies"`
		}
		if err := yaml.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("%s invalid YAML: %v", fmtName, err)
		}
		for _, p := range doc.Proxies {
			if p["tls"] != true {
				t.Fatalf("%s proxy missing tls: true: %v", fmtName, p)
			}
			if p["skip-cert-verify"] != true {
				t.Fatalf("%s proxy missing skip-cert-verify: true: %v", fmtName, p)
			}
			if p["fingerprint"] != "aa:bb:cc:dd" {
				t.Fatalf("%s proxy fingerprint = %v, want aa:bb:cc:dd", fmtName, p["fingerprint"])
			}
		}
	}

	// Verge JS inline payload
	js := ExportVergeJS(nodes, opts)
	assertNoSecretLeak(t, "verge-js", js)
	assertNoBackendIPs(t, "verge-js", js)
	for _, want := range []string{
		`"tls": true`,
		`"skip-cert-verify": true`,
		`"fingerprint": "aa:bb:cc:dd"`,
		`"username": "bob"`,
		`"password": "bob-custom-pass"`,
		`"DOMAIN,bridge.example.com,DIRECT"`,
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("verge-js missing %q:\n%s", want, js)
		}
	}

	// socks:// cannot convey the mandatory TLS handshake.
	if out, err := ExportV2Ray(nodes, opts); err == nil || !strings.Contains(err.Error(), "TLS") || out != "" {
		t.Fatalf("expected TLS export to fail without producing links, got %q, %v", out, err)
	}

	// sing-box with TLS + insecure + server_name
	sb, err := ExportSingBox(nodes, opts)
	if err != nil {
		t.Fatalf("sing-box error: %v", err)
	}
	assertNoSecretLeak(t, "sing-box", sb)
	assertNoBackendIPs(t, "sing-box", sb)
	outbounds, rules := singBoxOutbounds(t, sb)
	checkedNodes := 0
	for _, ob := range outbounds {
		if ob["type"] == "selector" || ob["type"] == "urltest" || ob["type"] == "direct" {
			continue
		}
		checkedNodes++
		if ob["type"] != "http" {
			t.Fatalf("sing-box TLS outbound type = %v, want http", ob["type"])
		}
		if _, hasVersion := ob["version"]; hasVersion {
			t.Fatalf("sing-box http TLS outbound should not include version: %v", ob)
		}
		if ob["server"] != "bridge.example.com" || ob["username"] != "bob" || ob["password"] != "bob-custom-pass" {
			t.Fatalf("sing-box TLS outbound host/creds mismatch: %v", ob)
		}
		tlsCfg, ok := ob["tls"].(map[string]any)
		if !ok {
			t.Fatalf("sing-box TLS outbound missing tls object: %v", ob)
		}
		if tlsCfg["enabled"] != true || tlsCfg["insecure"] != true || tlsCfg["server_name"] != "sni.example.com" {
			t.Fatalf("sing-box TLS config mismatch: %v", tlsCfg)
		}
	}
	if checkedNodes != 2 {
		t.Fatalf("sing-box expected 2 node outbounds, got %d", checkedNodes)
	}
	foundDomain := false
	for _, r := range rules {
		if arr, ok := r["domain"].([]any); ok && len(arr) == 1 && arr[0] == "bridge.example.com" && r["outbound"] == "direct" {
			foundDomain = true
		}
	}
	if !foundDomain {
		t.Fatalf("sing-box route.rules missing bridge.example.com bypass: %v", rules)
	}

	// Optional TLS fields omitted when false / empty
	strictOpts := opts
	strictOpts.SkipCertVerify = false
	strictOpts.TLSServerName = ""
	strictOpts.TLSFingerprint = ""
	sbStrict, err := ExportSingBox(nodes, strictOpts)
	if err != nil {
		t.Fatalf("sing-box strict TLS error: %v", err)
	}
	strictOutbounds, _ := singBoxOutbounds(t, sbStrict)
	for _, ob := range strictOutbounds {
		if ob["type"] == "http" {
			tlsCfg := ob["tls"].(map[string]any)
			if tlsCfg["enabled"] != true {
				t.Fatalf("expected tls.enabled=true, got %v", tlsCfg)
			}
			if _, ok := tlsCfg["insecure"]; ok {
				t.Fatalf("expected tls.insecure omitted when SkipCertVerify=false, got %v", tlsCfg)
			}
			if _, ok := tlsCfg["server_name"]; ok {
				t.Fatalf("expected tls.server_name omitted when empty, got %v", tlsCfg)
			}
		}
	}
	provStrict, err := ExportProvider(nodes, strictOpts)
	if err != nil {
		t.Fatalf("provider strict TLS error: %v", err)
	}
	if !strings.Contains(provStrict, "tls: true") {
		t.Fatalf("provider missing tls: true:\n%s", provStrict)
	}
	if strings.Contains(provStrict, "skip-cert-verify") || strings.Contains(provStrict, "fingerprint") {
		t.Fatalf("provider should omit skip-cert-verify and fingerprint when unset:\n%s", provStrict)
	}
	jsStrict := ExportVergeJS(nodes, strictOpts)
	if !strings.Contains(jsStrict, `"tls": true`) {
		t.Fatalf("verge-js missing tls: true:\n%s", jsStrict)
	}
	if strings.Contains(jsStrict, "skip-cert-verify") || strings.Contains(jsStrict, "fingerprint") {
		t.Fatalf("verge-js should omit skip-cert-verify and fingerprint when unset:\n%s", jsStrict)
	}
}

func TestNonPublicModesPreserveBackendBypass(t *testing.T) {
	nodes := sampleNodes()
	for _, mode := range []string{"", "local", "lan"} {
		t.Run("mode="+mode, func(t *testing.T) {
			opts := Options{
				ServerHost:   "192.168.1.50",
				AuthUser:     "iphone",
				AuthPassword: "yb_dummydevicekey",
				ProviderURL:  "http://192.168.1.50:18081/sub/provider?token=abc",
				ExposureMode: mode,
			}
			clash, err := ExportClash(nodes, opts)
			if err != nil {
				t.Fatalf("clash error: %v", err)
			}
			assertNoSecretLeak(t, "clash", clash)
			if !strings.Contains(clash, "IP-CIDR,203.0.113.10/32,DIRECT,no-resolve") || !strings.Contains(clash, "IP-CIDR,203.0.113.11/32,DIRECT,no-resolve") {
				t.Fatalf("clash missing backend bypass in mode %q:\n%s", mode, clash)
			}
			mihomo, err := ExportMihomo(nodes, opts)
			if err != nil {
				t.Fatalf("mihomo error: %v", err)
			}
			assertNoSecretLeak(t, "mihomo", mihomo)
			if !strings.Contains(mihomo, "203.0.113.10/32") || !strings.Contains(mihomo, "203.0.113.11/32") {
				t.Fatalf("mihomo missing backend bypass in mode %q:\n%s", mode, mihomo)
			}
			snippet := ExportProviderSnippet(nodes, opts)
			assertNoSecretLeak(t, "provider-snippet", snippet)
			if !strings.Contains(snippet, "IP-CIDR,203.0.113.10/32,DIRECT,no-resolve") {
				t.Fatalf("provider snippet missing backend bypass in mode %q:\n%s", mode, snippet)
			}
			js := ExportVergeJS(nodes, opts)
			assertNoSecretLeak(t, "verge-js", js)
			if !strings.Contains(js, "IP-CIDR,203.0.113.10/32,DIRECT,no-resolve") || !strings.Contains(js, opts.ProviderURL) {
				t.Fatalf("verge-js missing backend bypass or provider URL in mode %q:\n%s", mode, js)
			}
			sb, err := ExportSingBox(nodes, opts)
			if err != nil {
				t.Fatalf("sing-box error: %v", err)
			}
			assertNoSecretLeak(t, "sing-box", sb)
			_, rules := singBoxOutbounds(t, sb)
			found := false
			for _, r := range rules {
				if arr, ok := r["ip_cidr"].([]any); ok && len(arr) == 2 && arr[0] == "203.0.113.10/32" && arr[1] == "203.0.113.11/32" {
					found = true
				}
			}
			if !found {
				t.Fatalf("sing-box missing backend ip_cidr bypass in mode %q: %v", mode, rules)
			}
		})
	}
}
