package engine

import (
	"strings"
	"testing"

	"github.com/oslo254804746/tsubasa-manager/internal/node"
)

func TestSocksKeyGenerationAndValidation(t *testing.T) {
	key, err := GenerateSocksKey()
	if err != nil {
		t.Fatalf("GenerateSocksKey: %v", err)
	}
	if !strings.HasPrefix(key, "yb_") || len(key) != 61 {
		t.Fatalf("unexpected key format: %q (len=%d)", key, len(key))
	}
	if err := ValidateSocksKey(key); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	// Case / separator tolerance
	if err := ValidateSocksKey(strings.ToUpper(key[:10]) + "-" + key[10:]); err != nil {
		t.Fatalf("formatted valid key rejected: %v", err)
	}
	// Typo detection via CRC-32
	bad := key[:len(key)-1]
	if key[len(key)-1] == '0' {
		bad += "1"
	} else {
		bad += "0"
	}
	if err := ValidateSocksKey(bad); err == nil {
		t.Fatal("expected CRC-32 mismatch error for tampered key")
	}
	if err := ValidateSocksKey("not-a-key"); err == nil {
		t.Fatal("expected format error")
	}
}

func TestRenderYamabikoTOMLOrderingAndNoPassword(t *testing.T) {
	n := node.DefaultNode()
	n.ServerHost = "203.0.113.10"
	n.ServerPort = 15300
	n.Password = "SUPER_SECRET_PASSWORD_999"
	n.Paths = 3
	n.FECEnabled = true
	n.ObfsEnabled = true
	n.ObfsPrefix = "tls"

	key, err := GenerateSocksKey()
	if err != nil {
		t.Fatal(err)
	}
	allow, _ := ParsePrefixList([]string{"100.64.0.0/10"})
	out, err := RenderYamabikoTOML(n, RenderOptions{
		SocksListen: "0.0.0.0:21000",
		ControlAddr: "unix:/tmp/n1.sock",
		IncludeLAN:  true,
		Access: AccessConfig{
			Keys:  map[string]string{"phone": key},
			Allow: allow,
		},
	})
	if err != nil {
		t.Fatalf("RenderYamabikoTOML: %v", err)
	}
	if strings.Contains(out, "SUPER_SECRET_PASSWORD_999") {
		t.Fatal("password leaked into generated TOML!")
	}
	if strings.Contains(out, "password =") {
		t.Fatal("TOML must not emit password key")
	}
	firstSection := strings.Index(out, "\n[")
	for _, topKey := range []string{"exits =", "socks-listen =", "control =", "paths = 3"} {
		idx := strings.Index(out, topKey)
		if idx < 0 || idx > firstSection {
			t.Fatalf("top-level key %q must appear before first section:\n%s", topKey, out)
		}
	}
	if !strings.Contains(out, "[socks-keys]\nphone =") {
		t.Fatalf("missing [socks-keys] block:\n%s", out)
	}

	// via must be rejected for Yamabiko v310.29 exits mode
	nVia := n
	nVia.Via = "relay"
	if _, err := RenderYamabikoTOML(nVia, RenderOptions{SocksListen: "127.0.0.1:21000"}); err == nil {
		t.Fatal("expected error for via node in exits mode")
	}

	// Non-yb_ key must be rejected in [socks-keys]
	if _, err := RenderYamabikoTOML(n, RenderOptions{
		SocksListen: "0.0.0.0:21000",
		IncludeLAN:  true,
		Access: AccessConfig{
			Keys: map[string]string{"phone": "plain-password"},
		},
	}); err == nil {
		t.Fatal("expected error for non-yb_ key in [socks-keys]")
	}
}

func TestAccessConfigHelpers(t *testing.T) {
	ybKey, err := GenerateSocksKey()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name       string
		acc        AccessConfig
		wantAuth   bool
		wantCustom bool
	}{
		{
			name:       "empty",
			acc:        AccessConfig{},
			wantAuth:   false,
			wantCustom: false,
		},
		{
			name:       "blank user fields",
			acc:        AccessConfig{Users: []ProxyUser{{Username: " ", Password: ""}, {Username: "alice", Password: ""}}},
			wantAuth:   false,
			wantCustom: false,
		},
		{
			name:       "legacy yb_ key",
			acc:        AccessConfig{Keys: map[string]string{"dev": ybKey}},
			wantAuth:   true,
			wantCustom: false,
		},
		{
			name:       "user with yb_ key",
			acc:        AccessConfig{Users: []ProxyUser{{Username: "alice", Password: ybKey}}},
			wantAuth:   true,
			wantCustom: false,
		},
		{
			name:       "user with formatted yb_ key",
			acc:        AccessConfig{Users: []ProxyUser{{Username: "alice", Password: strings.ToUpper(ybKey[:8]) + "-" + ybKey[8:]}}},
			wantAuth:   true,
			wantCustom: false,
		},
		{
			name:       "user with custom password",
			acc:        AccessConfig{Users: []ProxyUser{{Username: "alice", Password: "my-secret-password"}}},
			wantAuth:   true,
			wantCustom: true,
		},
		{
			name: "mixed yb_ and custom user",
			acc: AccessConfig{
				Users: []ProxyUser{
					{Username: "dev", Password: ybKey},
					{Username: "alice", Password: "custom-password"},
				},
			},
			wantAuth:   true,
			wantCustom: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.acc.HasAuthCredentials(); got != tc.wantAuth {
				t.Errorf("HasAuthCredentials() = %v, want %v", got, tc.wantAuth)
			}
			if got := tc.acc.HasCustomPasswords(); got != tc.wantCustom {
				t.Errorf("HasCustomPasswords() = %v, want %v", got, tc.wantCustom)
			}
		})
	}
}
