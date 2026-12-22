package engine

import (
	"context"
	"net/netip"
	"strings"

	"github.com/oslo254804746/tsubasa-manager/internal/node"
)

// ProxyUser represents a standard username/password credential for the gateway proxy.
type ProxyUser struct {
	Username string
	Password string // Custom password OR yb_ key
}

// AccessConfig represents SOCKS5/HTTP access rules passed to an engine instance or gateway proxy.
type AccessConfig struct {
	Mode  string            // "local" | "lan" | "public" (empty defaults to legacy lan/local behavior)
	Users []ProxyUser       // Standard username/password credentials
	Keys  map[string]string // Legacy yb_ keys for direct Yamabiko [socks-keys]
	Allow []netip.Prefix
	NoKey []netip.Prefix
}

// HasAuthCredentials reports whether any usable user credential or legacy yb_ key is configured.
func (a AccessConfig) HasAuthCredentials() bool {
	for _, u := range a.Users {
		if strings.TrimSpace(u.Username) != "" && u.Password != "" {
			return true
		}
	}
	for _, k := range a.Keys {
		if strings.TrimSpace(k) != "" {
			return true
		}
	}
	return false
}

// HasCustomPasswords reports whether any user uses a password that is not a valid yb_ key,
// indicating that the gateway proxy must front Yamabiko instead of relying on [socks-keys].
func (a AccessConfig) HasCustomPasswords() bool {
	for _, u := range a.Users {
		if u.Password == "" {
			continue
		}
		if err := ValidateSocksKey(u.Password); err != nil {
			return true
		}
	}
	return false
}

// EngineInfo describes a probed external engine executable.
type EngineInfo struct {
	Path         string `json:"path"`
	Version      string `json:"version"`
	WireProtocol int    `json:"wire_protocol"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	FECKernel    string `json:"fec_kernel"`
	RawLine      string `json:"raw_line"`
}

// Engine abstracts the underlying Tsubasa tunnel implementation.
// v1 uses independent Yamabiko subprocesses; future versions can plug in a Go SDK adapter.
type Engine interface {
	Kind() string
	Version() string
	ValidateNode(n node.Node) error
	Start(ctx context.Context, n node.Node, opts RenderOptions) error
	Stop(ctx context.Context, nodeID int64) error
	Status(ctx context.Context, nodeID int64) (*ControlStatus, error)
	ReloadAccess(access AccessConfig) error
}
