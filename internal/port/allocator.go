package port

import (
	"fmt"
	"net"
	"sync"

	"github.com/oslo254804746/tsubasa-manager/internal/config"
	"github.com/oslo254804746/tsubasa-manager/internal/storage"
)

// Allocator assigns and persists non-conflicting SOCKS5 and control ports for nodes.
type Allocator struct {
	db       *storage.DB
	mu       sync.Mutex
	reserved map[int]bool
}

// NewAllocator creates a port allocator backed by SQLite port uniqueness.
func NewAllocator(db *storage.DB) *Allocator {
	return &Allocator{
		db:       db,
		reserved: make(map[int]bool),
	}
}

// Reserve holds fixed ports while automatic allocations are in progress.
func (a *Allocator) Reserve(ports ...int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, p := range ports {
		if a.reserved[p] {
			return fmt.Errorf("端口 %d 已预留", p)
		}
	}
	for _, p := range ports {
		a.reserved[p] = true
	}
	return nil
}

// AllocatePair picks one free SOCKS port and one free control port from configured ranges.
func (a *Allocator) AllocatePair(s config.Settings) (socksPort, controlPort int, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	usedSocks, usedCtrl, err := a.db.UsedPorts()
	if err != nil {
		return 0, 0, err
	}
	return a.allocateMissingLocked(s, usedSocks, usedCtrl, true, true)
}

// AllocateMissing reserves the requested ports against the ports that will remain in use after reconciliation.
func (a *Allocator) AllocateMissing(s config.Settings, used map[int]bool, needSOCKS, needControl bool) (socksPort, controlPort int, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.allocateMissingLocked(s, used, nil, needSOCKS, needControl)
}

func (a *Allocator) allocateMissingLocked(s config.Settings, usedSocks, usedCtrl map[int]bool, needSOCKS, needControl bool) (socksPort, controlPort int, err error) {
	if needSOCKS {
		socksPort, err = a.findFreeLocked(s.SocksPortStart, s.SocksPortEnd, usedSocks, usedCtrl, true)
		if err != nil {
			return 0, 0, fmt.Errorf("分配 SOCKS 端口失败: %w", err)
		}
		a.reserved[socksPort] = true
	}
	if needControl {
		controlPort, err = a.findFreeLocked(s.ControlPortStart, s.ControlPortEnd, usedSocks, usedCtrl, false)
		if err != nil {
			delete(a.reserved, socksPort)
			return 0, 0, fmt.Errorf("分配控制端口失败: %w", err)
		}
		a.reserved[controlPort] = true
	}
	return socksPort, controlPort, nil
}

// Release frees temporary in-memory reservations once a node is persisted or cancelled.
func (a *Allocator) Release(ports ...int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, p := range ports {
		delete(a.reserved, p)
	}
}

func (a *Allocator) findFreeLocked(start, end int, usedA, usedB map[int]bool, checkUDP bool) (int, error) {
	for p := start; p <= end; p++ {
		if usedA[p] || usedB[p] || a.reserved[p] {
			continue
		}
		if IsPortAvailable(p, checkUDP) {
			return p, nil
		}
	}
	return 0, fmt.Errorf("端口区间 %d-%d 内没有可用端口", start, end)
}

// IsPortAvailable checks live OS availability by briefly binding loopback TCP (and optionally UDP).
func IsPortAvailable(port int, checkUDP bool) bool {
	if port <= 0 || port > 65535 {
		return false
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return false
	}
	_ = ln.Close()
	if checkUDP {
		pc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
		if err != nil {
			return false
		}
		_ = pc.Close()
	}
	return true
}

// AllocateEphemeralLoopback returns an available ephemeral TCP port on 127.0.0.1.
func AllocateEphemeralLoopback() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port, nil
}
