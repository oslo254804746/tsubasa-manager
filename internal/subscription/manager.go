package subscription

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/oslo254804746/tsubasa-manager/internal/auth"
	"github.com/oslo254804746/tsubasa-manager/internal/node"
	"github.com/oslo254804746/tsubasa-manager/internal/port"
	"github.com/oslo254804746/tsubasa-manager/internal/storage"
)

const (
	maxBodyBytes = 4 << 20
	maxRedirects = 5
	fetchTimeout = 20 * time.Second
)

// RefreshResult summarizes an upstream subscription sync outcome.
type RefreshResult struct {
	SubscriptionID int64    `json:"subscription_id"`
	Status         string   `json:"status"`
	Added          int      `json:"added"`
	Updated        int      `json:"updated"`
	Removed        int      `json:"removed"`
	Total          int      `json:"total"`
	Warnings       []string `json:"warnings,omitempty"`
	Error          string   `json:"error,omitempty"`
}

// Manager handles safe fetching, incremental updates, rollback, and scheduling of upstream feeds.
type Manager struct {
	db      *storage.DB
	ports   *port.Allocator
	onEvent func(level, source string, nodeID int64, msg string)
	onSync  func()

	mu     sync.RWMutex
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewManager creates an upstream subscription manager.
func NewManager(db *storage.DB, ports *port.Allocator) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{
		db:     db,
		ports:  ports,
		ctx:    ctx,
		cancel: cancel,
	}
}

// SetCallbacks attaches event logging and post-sync hooks.
func (m *Manager) SetCallbacks(onEvent func(string, string, int64, string), onSync func()) {
	m.mu.Lock()
	m.onEvent = onEvent
	m.onSync = onSync
	m.mu.Unlock()
}

// StartScheduler launches periodic auto-refresh checks.
func (m *Manager) StartScheduler() {
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-m.ctx.Done():
				return
			case <-ticker.C:
				m.checkDue()
			}
		}
	}()
}

// Stop stops the scheduler.
func (m *Manager) Stop() {
	m.cancel()
	m.wg.Wait()
}

func (m *Manager) checkDue() {
	subs, err := m.db.ListSubscriptions()
	if err != nil {
		return
	}
	now := time.Now().UTC()
	for _, sub := range subs {
		if !sub.Enabled || sub.IntervalMinutes <= 0 {
			continue
		}
		due := true
		if sub.LastUpdated != "" {
			if t, err := time.Parse(time.RFC3339, sub.LastUpdated); err == nil {
				if now.Sub(t) < time.Duration(sub.IntervalMinutes)*time.Minute {
					due = false
				}
			}
		}
		if due {
			_, _ = m.Refresh(m.ctx, sub.ID)
		}
	}
}

// Refresh fetches an upstream feed and performs an incremental update without wiping existing nodes on error/empty.
func (m *Manager) Refresh(ctx context.Context, subID int64) (RefreshResult, error) {
	sub, err := m.db.GetSubscription(subID)
	if err != nil {
		return RefreshResult{SubscriptionID: subID, Status: "error", Error: err.Error()}, err
	}
	s, err := m.db.LoadSettings()
	if err != nil {
		return RefreshResult{SubscriptionID: subID, Status: "error", Error: err.Error()}, err
	}

	body, err := FetchSafe(ctx, sub.URL, s.AllowPrivateSubURLs)
	if err != nil {
		secrets, _ := m.db.ListAllSecrets()
		safeErr := auth.Redact(err.Error(), secrets)
		_ = m.db.RecordSubscriptionResult(sub.ID, "error", safeErr, 0, 0, 0, sub.NodeCount, "拉取失败，已保留上次有效配置: "+safeErr)
		m.emitEvent("error", "订阅 "+sub.Name+" 拉取失败: "+safeErr)
		return RefreshResult{SubscriptionID: sub.ID, Status: "error", Error: safeErr}, errors.New(safeErr)
	}

	parsed, warnings, err := node.ParseBatch(string(body))
	if err != nil || len(parsed) == 0 {
		msg := "订阅返回空节点列表，已拒绝覆盖并保留上次有效配置"
		if err != nil {
			msg = "解析失败，已保留上次有效配置: " + err.Error()
		}
		secrets, _ := m.db.ListAllSecrets()
		safeErr := auth.Redact(msg, secrets)
		_ = m.db.RecordSubscriptionResult(sub.ID, "error", safeErr, 0, 0, 0, sub.NodeCount, safeErr)
		m.emitEvent("error", "订阅 "+sub.Name+" "+safeErr)
		return RefreshResult{SubscriptionID: sub.ID, Status: "error", Error: safeErr}, errors.New(safeErr)
	}

	// Deduplicate incoming nodes by source_key (keep first occurrence).
	incoming := make([]node.ParsedNode, 0, len(parsed))
	seen := make(map[string]bool, len(parsed))
	for _, pn := range parsed {
		key := pn.Node.SourceKey
		if key == "" {
			key = node.ComputeSourceKey(pn.Node)
			pn.Node.SourceKey = key
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		incoming = append(incoming, pn)
	}

	// Incremental sync against existing nodes belonging to this subscription.
	allNodes, err := m.db.ListNodes()
	if err != nil {
		return RefreshResult{SubscriptionID: sub.ID, Status: "error", Error: err.Error()}, err
	}
	existingByKey := make(map[string]node.Node)
	for _, en := range allNodes {
		if en.SubscriptionID != nil && *en.SubscriptionID == sub.ID {
			k := en.SourceKey
			if k == "" {
				k = node.ComputeSourceKey(en)
			}
			existingByKey[k] = en
		}
	}

	added, updated, removed := 0, 0, 0
	matchedKeys := make(map[string]bool, len(incoming))
	for _, pn := range incoming {
		matchedKeys[pn.Node.SourceKey] = true
		if ex, ok := existingByKey[pn.Node.SourceKey]; ok {
			// Preserve user-customized name, tags, group, note, sort order, enabled state, and ports!
			ex.ServerHost = pn.Node.ServerHost
			ex.ServerPort = pn.Node.ServerPort
			if pn.Node.Password != "" {
				ex.Password = pn.Node.Password
				ex.HasPassword = true
			}
			ex.Transport = pn.Node.Transport
			ex.ObfsEnabled = pn.Node.ObfsEnabled
			ex.ObfsPrefix = pn.Node.ObfsPrefix
			ex.Look = pn.Node.Look
			ex.LookName = pn.Node.LookName
			ex.TCPSNI = pn.Node.TCPSNI
			ex.Via = pn.Node.Via
			ex.HasVia = pn.Node.HasVia
			ex.ImportWarnings = pn.Warnings
			if !ex.CustomName {
				ex.Name = pn.Node.Name
				ex.Region = pn.Node.Region
			}
			if _, err := m.db.UpdateNode(ex); err == nil {
				updated++
			}
			continue
		}
		sp, cp, err := m.ports.AllocatePair(s)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("节点 %s 分配端口失败: %v", pn.Node.Name, err))
			continue
		}
		subIDCopy := sub.ID
		n := pn.Node
		n.SubscriptionID = &subIDCopy
		n.SocksPort = sp
		n.ControlPort = cp
		if n.GroupName == "" || n.GroupName == "默认分组" {
			n.GroupName = sub.Name
		}
		_, err = m.db.CreateNode(n)
		m.ports.Release(sp, cp)
		if err == nil {
			added++
		}
	}

	// Remove stale nodes that disappeared from this subscription only (never touch manual nodes).
	for key, ex := range existingByKey {
		if !matchedKeys[key] {
			if err := m.db.DeleteNode(ex.ID); err == nil {
				removed++
			}
		}
	}

	total := added + updated
	msg := fmt.Sprintf("同步成功: 新增 %d，更新 %d，移除 %d，当前共 %d 个节点", added, updated, removed, total)
	_ = m.db.RecordSubscriptionResult(sub.ID, "ok", "", added, updated, removed, total, msg)
	m.emitEvent("info", "订阅 "+sub.Name+" "+msg)

	m.mu.Lock()
	syncFn := m.onSync
	m.mu.Unlock()
	if syncFn != nil {
		syncFn()
	}

	return RefreshResult{
		SubscriptionID: sub.ID,
		Status:         "ok",
		Added:          added,
		Updated:        updated,
		Removed:        removed,
		Total:          total,
		Warnings:       warnings,
	}, nil
}

// FetchSafe downloads an HTTP/HTTPS subscription URL with SSRF protection, redirect limits, and size caps.
func FetchSafe(ctx context.Context, rawURL string, allowPrivate bool) ([]byte, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("订阅地址无效: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("仅支持 http/https 订阅地址，当前为 %q", u.Scheme)
	}
	if u.Host == "" {
		return nil, errors.New("订阅地址缺少主机名")
	}

	baseDialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 10 * time.Second}
	tr := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
			host, portStr, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupNetIP(dctx, "ip", host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				ip = ip.Unmap()
				if !allowPrivate && isBlockedIP(ip) {
					return nil, fmt.Errorf("拒绝访问内网或回环地址 %s（如需本地测试请在系统设置开启允许私网订阅）", ip)
				}
			}
			if len(ips) == 0 {
				return nil, errors.New("无法解析订阅主机地址")
			}
			return baseDialer.DialContext(dctx, network, net.JoinHostPort(ips[0].String(), portStr))
		},
	}

	client := &http.Client{
		Transport: tr,
		Timeout:   fetchTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("订阅重定向次数过多")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("拒绝重定向至非 HTTP(S) 协议")
			}
			if !allowPrivate {
				h := req.URL.Hostname()
				if ip, err := netip.ParseAddr(h); err == nil && isBlockedIP(ip.Unmap()) {
					return errors.New("拒绝重定向至内网或回环地址")
				}
			}
			return nil
		},
	}

	rctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "TsubasaManager/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBodyBytes {
		return nil, fmt.Errorf("订阅体积超过限制 (%d bytes)", maxBodyBytes)
	}
	return data, nil
}

func isBlockedIP(ip netip.Addr) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}

func (m *Manager) emitEvent(level, msg string) {
	m.mu.RLock()
	fn := m.onEvent
	m.mu.RUnlock()
	if fn != nil {
		fn(level, "subscription", 0, msg)
	}
}
