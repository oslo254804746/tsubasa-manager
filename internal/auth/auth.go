package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"strings"

	"github.com/oslo254804746/tsubasa-manager/internal/storage"
)

var (
	reSocksKey   = regexp.MustCompile(`(?i)yb_[0-9a-hjkmnpqrstvwxyz]{58}`)
	reEnvPass    = regexp.MustCompile(`(?i)(TSUBASA_PASSWORD\s*=\s*)([^\s"'&;]+)`)
	reAPISecret  = regexp.MustCompile(`(?i)((?:TSUBASA_API_SECRET|TSUBASA_MANAGER_PASSWORD|api_secret)\s*[:=]\s*)([^\s"'&;]+)`)
	reBearer     = regexp.MustCompile(`(?i)(bearer\s+)([^\s"'&;]+)`)
	reQueryToken = regexp.MustCompile(`(?i)(token=)([^&\s]+)`)
	reTsubasaURI = regexp.MustCompile(`tsubasa://([^/@\s]+)@`)
)

// Manager handles Clash-style Controller API secret auth, independent subscription token auth, and redaction.
type Manager struct {
	db *storage.DB
}

// New creates an auth manager backed by SQLite.
func New(db *storage.DB) *Manager {
	return &Manager{db: db}
}

// InitFromEnv initializes api.secret once from TSUBASA_API_SECRET (falling back to legacy
// TSUBASA_MANAGER_PASSWORD) if no api.secret is currently configured.
func (m *Manager) InitFromEnv() error {
	secret := strings.TrimSpace(os.Getenv("TSUBASA_API_SECRET"))
	if secret == "" {
		secret = strings.TrimSpace(os.Getenv("TSUBASA_MANAGER_PASSWORD"))
	}
	if secret == "" {
		return nil
	}
	current, err := m.db.LoadAPISecret()
	if err != nil {
		return err
	}
	if current != "" {
		return nil
	}
	return m.db.SaveAPISecret(secret)
}

// AuthMode returns "secret" if api.secret is configured, or "none" otherwise.
func (m *Manager) AuthMode() string {
	secret, err := m.db.LoadAPISecret()
	if err == nil && secret != "" {
		return "secret"
	}
	return "none"
}

// SetAPISecret updates the configured Controller API secret.
func (m *Manager) SetAPISecret(secret string) error {
	return m.db.SaveAPISecret(strings.TrimSpace(secret))
}

func constantTimeEqual(a, b string) bool {
	ha := sha256.Sum256([]byte(a))
	hb := sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

// VerifyAPISecret compares candidate against the configured api.secret in constant time.
// Always returns false when api.secret or candidate is empty.
func (m *Manager) VerifyAPISecret(candidate string) bool {
	if candidate == "" {
		return false
	}
	secret, err := m.db.LoadAPISecret()
	if err != nil || secret == "" {
		return false
	}
	return constantTimeEqual(secret, candidate)
}

// IsLoopbackRemote reports whether an HTTP Request.RemoteAddr originates from loopback.
func IsLoopbackRemote(remoteAddr string) bool {
	remoteAddr = strings.TrimSpace(remoteAddr)
	if remoteAddr == "" {
		return false
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return ip.Unmap().IsLoopback()
}

// ExtractBearerToken reads a token from the Authorization: Bearer header.
func ExtractBearerToken(r *http.Request) string {
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if authz == "" {
		return ""
	}
	if len(authz) >= 7 && strings.EqualFold(authz[:7], "bearer ") {
		return strings.TrimSpace(authz[7:])
	}
	return ""
}

// AuthenticateAdmin authorizes Controller API requests using Clash-style rules:
//   - If api.secret is empty: only loopback RemoteAddr requests are permitted.
//   - If api.secret is set: requires Authorization: Bearer <api.secret>.
//
// Subscription tokens (?token=) are intentionally NOT accepted here.
func (m *Manager) AuthenticateAdmin(r *http.Request) bool {
	return m.authenticateAdmin(r, false)
}

// AuthenticateAdminWithQuery behaves like AuthenticateAdmin, additionally permitting
// ?token=<api.secret> when no Authorization header is provided (for SSE/download clients).
// Subscription tokens are still NEVER accepted.
func (m *Manager) AuthenticateAdminWithQuery(r *http.Request) bool {
	return m.authenticateAdmin(r, true)
}

// AllowQueryToken is an alias for AuthenticateAdminWithQuery for endpoints that permit
// ?token=<api.secret> fallback when Authorization headers cannot be attached.
func (m *Manager) AllowQueryToken(r *http.Request) bool {
	return m.authenticateAdmin(r, true)
}

func (m *Manager) authenticateAdmin(r *http.Request, allowQuery bool) bool {
	secret, err := m.db.LoadAPISecret()
	if err != nil {
		return false
	}
	if secret == "" {
		return IsLoopbackRemote(r.RemoteAddr)
	}
	if authz := strings.TrimSpace(r.Header.Get("Authorization")); authz != "" {
		tok := ExtractBearerToken(r)
		if tok == "" {
			return false
		}
		return constantTimeEqual(secret, tok)
	}
	if allowQuery {
		tok := strings.TrimSpace(r.URL.Query().Get("token"))
		if tok != "" {
			return constantTimeEqual(secret, tok)
		}
	}
	return false
}

// SubScope describes an authenticated subscription caller.
type SubScope struct {
	Global bool
	Device *storage.Device
}

// AuthenticateSubscription validates a ?token= query parameter against either the global
// subscription token or an enabled device's independent subscription token.
// Controller API secrets are intentionally NOT accepted here.
func (m *Manager) AuthenticateSubscription(token string) (SubScope, bool) {
	token = strings.TrimSpace(token)
	if token == "" {
		return SubScope{}, false
	}
	if m.VerifyAPISecret(token) {
		return SubScope{}, false
	}
	if ok, err := m.db.VerifyGlobalSubToken(token); err == nil && ok {
		return SubScope{Global: true}, true
	}
	if dev, err := m.db.GetDeviceBySubToken(token); err == nil && dev.Enabled {
		_ = m.db.TouchDeviceSeen(dev.ID)
		cp := dev
		return SubScope{Device: &cp}, true
	}
	return SubScope{}, false
}

// Redact removes secrets, Yamabiko SOCKS keys, api.secret values, passwords, and subscription tokens from text.
func Redact(line string, secrets []string) string {
	out := line
	for _, s := range secrets {
		if len(s) >= 4 {
			out = strings.ReplaceAll(out, s, "[REDACTED]")
		}
	}
	out = reSocksKey.ReplaceAllString(out, "yb_[REDACTED]")
	out = reEnvPass.ReplaceAllString(out, "${1}[REDACTED]")
	out = reAPISecret.ReplaceAllString(out, "${1}[REDACTED]")
	out = reBearer.ReplaceAllString(out, "${1}[REDACTED]")
	out = reQueryToken.ReplaceAllString(out, "${1}[REDACTED]")
	out = reTsubasaURI.ReplaceAllString(out, "tsubasa://[REDACTED]@")
	return out
}

// MaskSecret returns a short masked representation for display without exposing the full value.
func MaskSecret(s string) string {
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "••••"
	}
	return s[:4] + "••••" + s[len(s)-4:]
}
