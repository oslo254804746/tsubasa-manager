package config_test

import (
	"path/filepath"
	"testing"

	"github.com/oslo254804746/tsubasa-manager/internal/config"
)

func TestDefaultsNormalizeAndPaths(t *testing.T) {
	s := config.DefaultSettings()
	if s.ExposureMode != config.ExposureLocal {
		t.Fatalf("expected default exposure_mode=local, got %q", s.ExposureMode)
	}
	if !s.APIEnabled || !s.SubEnabled || !s.MonitorEnabled {
		t.Fatalf("expected api/sub/monitor enabled by default: %+v", s)
	}
	if s.EngineVersion != "latest" {
		t.Fatalf("expected engine_version=latest, got %q", s.EngineVersion)
	}
	if len(s.APICORSOrigins) != 1 || s.APICORSOrigins[0] != "*" {
		t.Fatalf("expected default CORS [*], got %v", s.APICORSOrigins)
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("default settings should validate: %v", err)
	}

	// Legacy LANEnabled=true with empty ExposureMode derives lan.
	legacy := config.DefaultSettings()
	legacy.ExposureMode = ""
	legacy.LANEnabled = true
	legacy.Normalize()
	if legacy.ExposureMode != config.ExposureLAN || !legacy.LANEnabled {
		t.Fatalf("legacy LANEnabled normalization failed: mode=%q lan=%v", legacy.ExposureMode, legacy.LANEnabled)
	}

	// Public mode syncs LANEnabled=true.
	pub := config.DefaultSettings()
	pub.ExposureMode = config.ExposurePublic
	pub.LANEnabled = false
	pub.Normalize()
	if !pub.LANEnabled {
		t.Fatal("public mode must set LANEnabled=true")
	}

	// Paths include Certs and ConfigFile.
	dir := t.TempDir()
	p := config.ResolvePaths(dir)
	if p.Certs != filepath.Join(dir, "certs") {
		t.Fatalf("unexpected Certs path: %q", p.Certs)
	}
	if p.ConfigFile != filepath.Join(dir, "config.yaml") {
		t.Fatalf("unexpected ConfigFile path: %q", p.ConfigFile)
	}
}

func TestIsLoopbackListenAndEffectiveHosts(t *testing.T) {
	cases := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1:18080", true},
		{"127.0.0.2:9000", true},
		{"[::1]:18080", true},
		{"[::ffff:127.0.0.1]:18080", true},
		{"localhost:18080", true},
		{":18080", false},
		{"0.0.0.0:18080", false},
		{"[::]:18080", false},
		{"192.168.1.10:18080", false},
		{"proxy.example.com:18080", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := config.IsLoopbackListen(tc.addr); got != tc.want {
			t.Errorf("IsLoopbackListen(%q) = %v, want %v", tc.addr, got, tc.want)
		}
	}

	s := config.DefaultSettings()
	s.ExposureMode = config.ExposurePublic
	s.LANBindAddr = "0.0.0.0"
	s.LANPublishHost = "edge.example.com"
	s.SubListen = "127.0.0.1:18081"
	s.Normalize()

	if got := s.EffectiveSubListen(); got != "0.0.0.0:18081" {
		t.Fatalf("EffectiveSubListen public = %q", got)
	}
	if got := s.EffectiveSocksBindHost(); got != "0.0.0.0" {
		t.Fatalf("EffectiveSocksBindHost public = %q", got)
	}
	if got := s.EffectivePublishHost(""); got != "edge.example.com" {
		t.Fatalf("EffectivePublishHost public = %q", got)
	}
	if got := s.EffectivePublishHost("local"); got != "127.0.0.1" {
		t.Fatalf("EffectivePublishHost local = %q", got)
	}
}

func TestValidateSecurityAndExports(t *testing.T) {
	// Invalid exposure mode.
	s := config.DefaultSettings()
	s.ExposureMode = "internet"
	if err := s.Validate(); err == nil {
		t.Fatal("expected error for invalid exposure mode")
	}

	// Non-loopback API without secret refused.
	s = config.DefaultSettings()
	s.WebListen = "0.0.0.0:18080"
	s.APISecret = ""
	if err := s.Validate(); err == nil {
		t.Fatal("expected error for non-loopback API without api.secret")
	}
	// With secret succeeds.
	s.APISecret = "super-secret-token"
	if err := s.Validate(); err != nil {
		t.Fatalf("expected non-loopback API with secret to pass, got %v", err)
	}
	// Disabled API on non-loopback allowed without secret.
	s.APIEnabled = false
	s.APISecret = ""
	if err := s.Validate(); err != nil {
		t.Fatalf("expected disabled API on non-loopback to pass, got %v", err)
	}

	// TLS validation.
	s = config.DefaultSettings()
	s.TLSEnabled = true
	if err := s.Validate(); err == nil {
		t.Fatal("expected error when TLSEnabled without cert/key or self_signed")
	}
	s.TLSCertFile = "/tmp/cert.pem"
	if err := s.Validate(); err == nil {
		t.Fatal("expected error when TLSEnabled with cert only")
	}
	s.TLSKeyFile = "/tmp/key.pem"
	if err := s.Validate(); err != nil {
		t.Fatalf("expected TLSEnabled with cert+key to pass, got %v", err)
	}
	s.TLSCertFile = ""
	s.TLSKeyFile = ""
	s.TLSSelfSigned = true
	if err := s.Validate(); err != nil {
		t.Fatalf("expected TLSEnabled with self_signed to pass, got %v", err)
	}

	// Exports validation.
	for _, format := range []string{"clash", "mihomo", "provider", "verge-js", "verge", "v2ray", "singbox"} {
		s = config.DefaultSettings()
		s.Exports = []config.ExportRule{{Format: format, Output: "/tmp/out.yaml"}}
		if err := s.Validate(); err != nil {
			t.Fatalf("expected export format %q to pass, got %v", format, err)
		}
	}
	s = config.DefaultSettings()
	s.Exports = []config.ExportRule{{Format: "unknown", Output: "/tmp/out.yaml"}}
	if err := s.Validate(); err == nil {
		t.Fatal("expected error for invalid export format")
	}
	s.Exports = []config.ExportRule{{Format: "mihomo", Output: "   "}}
	if err := s.Validate(); err == nil {
		t.Fatal("expected error for empty export output")
	}
}
