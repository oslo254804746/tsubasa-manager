package auth

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/oslo254804746/tsubasa-manager/internal/storage"
	"golang.org/x/crypto/bcrypt"
)

const (
	SessionCookieName = "tsubasa_session"
	SessionTTL        = 7 * 24 * time.Hour
)

var (
	reSocksKey   = regexp.MustCompile(`(?i)yb_[0-9a-hjkmnpqrstvwxyz]{58}`)
	reEnvPass    = regexp.MustCompile(`(?i)(TSUBASA_PASSWORD\s*=\s*)([^\s"'&;]+)`)
	reQueryToken = regexp.MustCompile(`(?i)(token=)([^&\s]+)`)
	reTsubasaURI = regexp.MustCompile(`tsubasa://([^/@\s]+)@`)
)

// Manager handles admin password hashing, session auth, independent subscription token auth, and redaction.
type Manager struct {
	db *storage.DB
	mu sync.RWMutex
}

// New creates an auth manager backed by SQLite.
func New(db *storage.DB) *Manager {
	return &Manager{db: db}
}

// InitFromEnv initializes the admin password once from TSUBASA_MANAGER_PASSWORD if not already set.
func (m *Manager) InitFromEnv() error {
	pw := os.Getenv("TSUBASA_MANAGER_PASSWORD")
	if pw == "" {
		return nil
	}
	initialized, err := m.IsInitialized()
	if err != nil || initialized {
		return err
	}
	return m.SetupPassword(pw)
}

// IsInitialized returns true when an admin password hash is stored.
func (m *Manager) IsInitialized() (bool, error) {
	hash, ok, err := m.db.GetSetting("admin_password_hash")
	if err != nil {
		return false, err
	}
	return ok && hash != "", nil
}

// SetupPassword sets the initial admin password (fails if already configured).
func (m *Manager) SetupPassword(password string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(password) < 6 {
		return errors.New("密码长度至少为 6 位")
	}
	hash, ok, err := m.db.GetSetting("admin_password_hash")
	if err != nil {
		return err
	}
	if ok && hash != "" {
		return errors.New("管理员密码已初始化")
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return m.db.SaveAdminPasswordHash(string(hashed))
}

// ChangePassword verifies currentPassword and updates the admin password hash.
func (m *Manager) ChangePassword(currentPassword, newPassword string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(newPassword) < 6 {
		return errors.New("新密码长度至少为 6 位")
	}
	if !m.verifyPasswordLocked(currentPassword) {
		return errors.New("当前密码不正确")
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return m.db.SaveAdminPasswordHash(string(hashed))
}

func (m *Manager) verifyPasswordLocked(password string) bool {
	hash, ok, err := m.db.GetSetting("admin_password_hash")
	if err != nil || !ok || hash == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// Login validates credentials and returns a new opaque session token and expiry.
func (m *Manager) Login(password string) (string, time.Time, error) {
	m.mu.RLock()
	ok := m.verifyPasswordLocked(password)
	m.mu.RUnlock()
	if !ok {
		return "", time.Time{}, errors.New("密码错误")
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", time.Time{}, err
	}
	tok := base64.RawURLEncoding.EncodeToString(buf)
	exp := time.Now().UTC().Add(SessionTTL)
	if err := m.db.CreateSession(tok, exp); err != nil {
		return "", time.Time{}, err
	}
	return tok, exp, nil
}

// Logout removes the session token if present.
func (m *Manager) Logout(tok string) {
	if tok != "" {
		_ = m.db.DeleteSession(tok)
	}
}

// ExtractSessionToken reads the admin token from cookie or Authorization Bearer header.
// Note: subscription tokens (?token=) are intentionally NOT accepted for admin endpoints.
func ExtractSessionToken(r *http.Request) string {
	if authz := strings.TrimSpace(r.Header.Get("Authorization")); authz != "" {
		if strings.HasPrefix(strings.ToLower(authz), "bearer ") {
			return strings.TrimSpace(authz[7:])
		}
	}
	if c, err := r.Cookie(SessionCookieName); err == nil && c.Value != "" {
		return c.Value
	}
	return ""
}

// AuthenticateAdmin verifies the request carries a valid admin session.
func (m *Manager) AuthenticateAdmin(r *http.Request) bool {
	tok := ExtractSessionToken(r)
	if tok == "" {
		return false
	}
	ok, err := m.db.ValidSession(tok)
	return err == nil && ok
}

// SetSessionCookie writes the admin session cookie.
func SetSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

// ClearSessionCookie clears the admin session cookie.
func ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

// SubScope describes an authenticated subscription caller.
type SubScope struct {
	Global bool
	Device *storage.Device
}

// AuthenticateSubscription validates a ?token= query parameter against either the global
// subscription token or an enabled device's independent subscription token.
// Admin session cookies/tokens are intentionally NOT accepted here.
func (m *Manager) AuthenticateSubscription(token string) (SubScope, bool) {
	token = strings.TrimSpace(token)
	if token == "" {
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

// Redact removes secrets, Yamabiko SOCKS keys, passwords, and subscription tokens from text.
func Redact(line string, secrets []string) string {
	out := line
	for _, s := range secrets {
		if len(s) >= 4 {
			out = strings.ReplaceAll(out, s, "[REDACTED]")
		}
	}
	out = reSocksKey.ReplaceAllString(out, "yb_[REDACTED]")
	out = reEnvPass.ReplaceAllString(out, "${1}[REDACTED]")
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
