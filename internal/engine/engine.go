package engine

import (
	"context"
	"net/netip"

	"github.com/oslo254804746/tsubasa-manager/internal/node"
)

// AccessConfig represents LAN SOCKS5 access rules passed to an engine instance.
type AccessConfig struct {
	Keys  map[string]string
	Allow []netip.Prefix
	NoKey []netip.Prefix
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
