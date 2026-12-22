package node

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestParseURIOfficialAndWarnings(t *testing.T) {
	// Valid UDP + obfs=tls
	pn, err := ParseURI("tsubasa://secretPass123@203.0.113.10:15300?obfs=tls#🇯🇵%20日本东京")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if pn.Node.Password != "secretPass123" || pn.Node.ServerHost != "203.0.113.10" || pn.Node.ServerPort != 15300 {
		t.Fatalf("unexpected parsed fields: %+v", pn.Node)
	}
	if !pn.Node.ObfsEnabled || pn.Node.ObfsPrefix != "tls" || pn.Node.Transport != "udp" || pn.Node.Region != "JP" {
		t.Fatalf("unexpected obfs/transport/region: %+v", pn.Node)
	}
	if len(pn.Warnings) != 0 {
		t.Fatalf("expected no warnings, got %v", pn.Warnings)
	}

	// Round-trip encode
	uri := EncodeURI(pn.Node)
	pn2, err := ParseURI(uri)
	if err != nil {
		t.Fatalf("round-trip failed: %v", err)
	}
	if pn2.Node.ServerHost != pn.Node.ServerHost || pn2.Node.Password != pn.Node.Password || pn2.Node.Name != pn.Node.Name {
		t.Fatalf("round-trip mismatch: %+v vs %+v", pn2.Node, pn.Node)
	}

	// QUIC look + SNI valid
	ql, err := ParseURI("tsubasa://pw@example.net:15300?transport=udp&look=quic&sni=www.example.org#LookNode")
	if err != nil {
		t.Fatalf("look=quic should succeed: %v", err)
	}
	if ql.Node.Look != "quic" || ql.Node.LookName != "www.example.org" || ql.Node.ObfsEnabled {
		t.Fatalf("unexpected look node: %+v", ql.Node)
	}

	// look + obfs=tls mutually exclusive
	if _, err := ParseURI("tsubasa://pw@example.net:15300?transport=udp&look=quic&sni=a.com&obfs=tls"); err == nil {
		t.Fatal("expected error for look + obfs=tls")
	}
	// look without sni invalid
	if _, err := ParseURI("tsubasa://pw@example.net:15300?transport=udp&look=quic"); err == nil {
		t.Fatal("expected error for look without sni")
	}
	// via with tcp invalid
	if _, err := ParseURI("tsubasa://pw@example.net:15300?transport=tcp&via=relaykey"); err == nil {
		t.Fatal("expected error for via with tcp")
	}
	// via with udp warns explicitly & preserves via
	viaNode, err := ParseURI("tsubasa://pw@203.0.113.10:15300?via=relaySecret&custom_foo=bar#ViaNode")
	if err != nil {
		t.Fatalf("via with udp should parse: %v", err)
	}
	if viaNode.Node.Via != "relaySecret" {
		t.Fatalf("via not preserved: %q", viaNode.Node.Via)
	}
	if len(viaNode.Warnings) < 2 {
		t.Fatalf("expected warnings for via and unknown param, got %v", viaNode.Warnings)
	}
}

func TestParseBatchBase64AndTOML(t *testing.T) {
	raw := "tsubasa://p1@198.51.100.1:15300?obfs=tls#HK-1\ntsubasa://p2@198.51.100.2:15301?transport=tcp&sni=example.com#SG-1\n"
	b64 := base64.StdEncoding.EncodeToString([]byte(raw))
	parsed, _, err := ParseBatch(b64)
	if err != nil || len(parsed) != 2 {
		t.Fatalf("base64 batch failed: len=%d err=%v", len(parsed), err)
	}
	if parsed[0].Node.Region != "HK" || parsed[1].Node.Region != "SG" {
		t.Fatalf("region inference mismatch: %s, %s", parsed[0].Node.Region, parsed[1].Node.Region)
	}

	tomlInput := `
password = "shared-secret"
paths = 3
nodes = [
  "tsubasa://nodepw@203.0.113.20:15300?obfs=tls#US-LA",
]
[fec]
enabled = true
gen = 20
`
	tp, tw, err := ParseBatch(tomlInput)
	if err != nil || len(tp) != 1 {
		t.Fatalf("TOML nodes import failed: len=%d err=%v", len(tp), err)
	}
	if tp[0].Node.Paths != 3 || tp[0].Node.FECGen != 20 || tp[0].Node.Password != "nodepw" {
		t.Fatalf("TOML inheritance mismatch: %+v", tp[0].Node)
	}
	joined := strings.Join(tw, " ")
	if !strings.Contains(joined, "exits") {
		t.Fatalf("expected nodes->exits conversion warning, got %v", tw)
	}
}
