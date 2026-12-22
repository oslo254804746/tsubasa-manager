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
	v2 := ExportV2Ray(nodes, opts)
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
