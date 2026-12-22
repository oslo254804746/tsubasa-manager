package appconfig

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/oslo254804746/tsubasa-manager/internal/config"
	"github.com/oslo254804746/tsubasa-manager/internal/engine"
	"github.com/oslo254804746/tsubasa-manager/internal/node"
	"github.com/oslo254804746/tsubasa-manager/internal/port"
	"github.com/oslo254804746/tsubasa-manager/internal/storage"
	"gopkg.in/yaml.v3"
)

// Store manages the YAML single-source-of-truth config file, preserving comments and ${ENV} placeholders.
type Store struct {
	mu      sync.Mutex
	path    string
	existed bool
	cfg     FileConfig
	rawDoc  *yaml.Node
}

// LoadOrDefault loads YAML from configPath if it exists; otherwise it initializes a safe loopback-first
// default config targeting defaultPath (or configPath if defaultPath is empty) and returns existed=false.
// When configPath is empty and defaultPath exists, defaultPath is loaded and existed=true is returned.
func LoadOrDefault(configPath, defaultPath string) (*Store, bool, error) {
	candidate := strings.TrimSpace(configPath)
	if candidate == "" {
		candidate = strings.TrimSpace(defaultPath)
	}
	target := strings.TrimSpace(defaultPath)
	if target == "" {
		target = candidate
	}
	if candidate != "" {
		if abs, err := filepath.Abs(candidate); err == nil {
			candidate = abs
		}
	}
	if target != "" {
		if abs, err := filepath.Abs(target); err == nil {
			target = abs
		}
	}

	if candidate != "" {
		data, err := os.ReadFile(candidate)
		if err == nil {
			doc, cfg, perr := parseYAMLWithEnv(data)
			if perr != nil {
				return nil, false, fmt.Errorf("parse %s: %w", candidate, perr)
			}
			return &Store{
				path:    candidate,
				existed: true,
				cfg:     cfg,
				rawDoc:  doc,
			}, true, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, false, fmt.Errorf("read %s: %w", candidate, err)
		}
	}

	return &Store{
		path:    target,
		existed: false,
		cfg:     DefaultFileConfig(),
		rawDoc:  nil,
	}, false, nil
}

// Path returns the target YAML file path for write-back.
func (s *Store) Path() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.path
}

// Existed reports whether the config file existed on disk when loaded (or has been written back).
func (s *Store) Existed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.existed
}

// Config returns a copy of the effective (env-expanded) FileConfig.
func (s *Store) Config() FileConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneFileConfig(s.cfg)
}

func cloneFileConfig(c FileConfig) FileConfig {
	cp := c
	if c.MaxRetries != nil {
		v := *c.MaxRetries
		cp.MaxRetries = &v
	}
	if c.MonitorEnabled != nil {
		v := *c.MonitorEnabled
		cp.MonitorEnabled = &v
	}
	if c.AllowPrivateSubURLs != nil {
		v := *c.AllowPrivateSubURLs
		cp.AllowPrivateSubURLs = &v
	}
	if c.Engine.AutoDownload != nil {
		v := *c.Engine.AutoDownload
		cp.Engine.AutoDownload = &v
	}
	if c.API.Enabled != nil {
		v := *c.API.Enabled
		cp.API.Enabled = &v
	}
	if c.API.CORSOrigins != nil {
		cp.API.CORSOrigins = append([]string{}, c.API.CORSOrigins...)
	}
	if c.Subscription.Enabled != nil {
		v := *c.Subscription.Enabled
		cp.Subscription.Enabled = &v
	}
	if c.Exposure.AllowCIDRs != nil {
		cp.Exposure.AllowCIDRs = append([]string{}, c.Exposure.AllowCIDRs...)
	}
	if c.Exposure.NoKeyIPs != nil {
		cp.Exposure.NoKeyIPs = append([]string{}, c.Exposure.NoKeyIPs...)
	}
	if c.Exposure.TLS.Enabled != nil {
		v := *c.Exposure.TLS.Enabled
		cp.Exposure.TLS.Enabled = &v
	}
	if c.Exposure.TLS.SelfSigned != nil {
		v := *c.Exposure.TLS.SelfSigned
		cp.Exposure.TLS.SelfSigned = &v
	}
	if c.Exposure.Users != nil {
		cp.Exposure.Users = make([]UserEntry, len(c.Exposure.Users))
		for i, u := range c.Exposure.Users {
			cp.Exposure.Users[i] = u
			if u.Enabled != nil {
				v := *u.Enabled
				cp.Exposure.Users[i].Enabled = &v
			}
		}
	}
	if c.Nodes != nil {
		cp.Nodes = make([]NodeEntry, len(c.Nodes))
		for i, n := range c.Nodes {
			cp.Nodes[i] = cloneNodeEntry(n)
		}
	}
	if c.Upstreams != nil {
		cp.Upstreams = make([]UpstreamEntry, len(c.Upstreams))
		for i, u := range c.Upstreams {
			cp.Upstreams[i] = u
			if u.Enabled != nil {
				v := *u.Enabled
				cp.Upstreams[i].Enabled = &v
			}
		}
	}
	if c.Exports != nil {
		cp.Exports = append([]config.ExportRule{}, c.Exports...)
	}
	return cp
}

func cloneNodeEntry(n NodeEntry) NodeEntry {
	cp := n
	if n.Tags != nil {
		cp.Tags = append([]string{}, n.Tags...)
	}
	cloneBool := func(p *bool) *bool {
		if p == nil {
			return nil
		}
		v := *p
		return &v
	}
	cloneInt := func(p *int) *int {
		if p == nil {
			return nil
		}
		v := *p
		return &v
	}
	cloneFloat := func(p *float64) *float64 {
		if p == nil {
			return nil
		}
		v := *p
		return &v
	}
	cp.Enabled = cloneBool(n.Enabled)
	cp.Paths = cloneInt(n.Paths)
	cp.MTU = cloneInt(n.MTU)
	cp.TunMTU = cloneInt(n.TunMTU)
	cp.FECEnabled = cloneBool(n.FECEnabled)
	cp.FECGen = cloneInt(n.FECGen)
	cp.FECMin = cloneInt(n.FECMin)
	cp.FECTarget = cloneFloat(n.FECTarget)
	cp.FECHARQ = cloneBool(n.FECHARQ)
	cp.CCEnabled = cloneBool(n.CCEnabled)
	cp.StreamsTCP = cloneBool(n.StreamsTCP)
	cp.StreamsUDP = cloneBool(n.StreamsUDP)
	cp.Reorder = cloneBool(n.Reorder)
	cp.ReorderDepth = cloneInt(n.ReorderDepth)
	cp.PMTU = cloneBool(n.PMTU)
	cp.Calibrate = cloneBool(n.Calibrate)
	return cp
}

func parseYAMLWithEnv(data []byte) (*yaml.Node, FileConfig, error) {
	var doc yaml.Node
	if len(bytes.TrimSpace(data)) == 0 {
		doc = yaml.Node{
			Kind:    yaml.DocumentNode,
			Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}},
		}
		return &doc, DefaultFileConfig(), nil
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, FileConfig{}, err
	}
	ensureDocMapping(&doc)
	expanded := cloneYAMLNode(&doc)
	expandYAMLNode(expanded, false)

	cfg := DefaultFileConfig()
	if err := expanded.Decode(&cfg); err != nil {
		return nil, FileConfig{}, err
	}
	return &doc, cfg, nil
}

// ApplyToDB validates and idempotently reconciles the FileConfig into SQLite.
// Static nodes (subscription_id IS NULL), upstream subscriptions, and users/devices are synced
// without deleting dynamic upstream subscription nodes (subscription_id IS NOT NULL).
func (s *Store) ApplyToDB(db *storage.DB, portAlloc *port.Allocator) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if portAlloc == nil {
		portAlloc = port.NewAllocator(db)
	}

	prev, err := db.LoadSettings()
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}
	settings := s.cfg.ToSettings(prev)
	if err := settings.Validate(); err != nil {
		return err
	}
	if settings.ExposureMode == config.ExposurePublic {
		enabledWithPass := 0
		for _, u := range s.cfg.Exposure.Users {
			en := u.Enabled == nil || *u.Enabled
			if en && strings.TrimSpace(u.Username) != "" && strings.TrimSpace(u.Password) != "" {
				enabledWithPass++
			}
		}
		if enabledWithPass == 0 {
			return config.ValidationError{Msg: "public 模式必须至少配置一个启用且设置密码的 exposure.users 用户"}
		}
	}

	// Validate nodes & users before mutating SQLite.
	desiredNodes, err := s.resolveDesiredNodes()
	if err != nil {
		return err
	}
	if err := validateUsers(s.cfg.Exposure.Users); err != nil {
		return err
	}
	for _, up := range s.cfg.Upstreams {
		if strings.TrimSpace(up.URL) == "" {
			return config.ValidationError{Msg: "upstreams[].url 不能为空"}
		}
	}

	// Save settings (and GlobalSubToken if explicitly specified in YAML).
	if tok := strings.TrimSpace(s.cfg.Subscription.Token); tok != "" {
		settings.GlobalSubToken = tok
		if err := db.SaveGlobalSubToken(tok); err != nil {
			return fmt.Errorf("save global_sub_token: %w", err)
		}
	}
	if err := db.SaveSettings(settings); err != nil {
		return fmt.Errorf("save settings: %w", err)
	}

	// Sync static nodes BEFORE upstreams so upstream deletions never make dynamic nodes look static.
	if err := syncStaticNodesToDB(db, portAlloc, settings, desiredNodes); err != nil {
		return err
	}
	if err := syncUpstreamsToDB(db, s.cfg.Upstreams); err != nil {
		return err
	}
	if err := syncDevicesToDB(db, s.cfg.Exposure.Users); err != nil {
		return err
	}
	return nil
}

type desiredNode struct {
	node       node.Node
	pinnedPort int
}

func (s *Store) resolveDesiredNodes() ([]desiredNode, error) {
	baseDir := filepath.Dir(s.path)
	out := make([]desiredNode, 0, len(s.cfg.Nodes))
	seenPinned := make(map[int]string)

	for idx, entry := range s.cfg.Nodes {
		uriStr := strings.TrimSpace(entry.URI)
		fileStr := strings.TrimSpace(entry.File)
		if uriStr == "" && fileStr == "" {
			return nil, config.ValidationError{Msg: fmt.Sprintf("nodes[%d] 必须指定 uri 或 file", idx)}
		}
		if uriStr != "" && fileStr != "" {
			return nil, config.ValidationError{Msg: fmt.Sprintf("nodes[%d] 不能同时指定 uri 和 file", idx)}
		}
		if entry.SocksPort != 0 && (entry.SocksPort < 1 || entry.SocksPort > 65535) {
			return nil, config.ValidationError{Msg: fmt.Sprintf("nodes[%d] socks_port 必须在 1..65535 之间", idx)}
		}

		if uriStr != "" {
			pn, err := node.ParseURI(uriStr)
			if err != nil {
				return nil, fmt.Errorf("nodes[%d] uri 无效: %w", idx, err)
			}
			n := pn.Node
			applyNodeEntryOverrides(&n, entry, true)
			n.SourceKey = node.ComputeSourceKey(n)
			n.ApplyDefaults()
			if entry.SocksPort > 0 {
				if prev, dup := seenPinned[entry.SocksPort]; dup {
					return nil, config.ValidationError{Msg: fmt.Sprintf("nodes[%d] (%s) 与 %s 的 socks_port %d 冲突", idx, n.Name, prev, entry.SocksPort)}
				}
				seenPinned[entry.SocksPort] = n.Name
			}
			out = append(out, desiredNode{node: n, pinnedPort: entry.SocksPort})
			continue
		}

		resolved := fileStr
		if !filepath.IsAbs(resolved) && baseDir != "" {
			resolved = filepath.Join(baseDir, resolved)
		}
		data, err := os.ReadFile(resolved)
		if err != nil {
			return nil, fmt.Errorf("nodes[%d] 读取 file %s 失败: %w", idx, fileStr, err)
		}
		parsed, _, err := node.ParseBatch(string(data))
		if err != nil {
			return nil, fmt.Errorf("nodes[%d] 解析 file %s 失败: %w", idx, fileStr, err)
		}
		if len(parsed) > 1 && entry.SocksPort > 0 {
			return nil, config.ValidationError{Msg: fmt.Sprintf("nodes[%d] file 包含多个节点时不能指定单个 socks_port", idx)}
		}
		for _, pn := range parsed {
			n := pn.Node
			applyNodeEntryOverrides(&n, entry, len(parsed) == 1)
			n.SourceKey = node.ComputeSourceKey(n)
			n.ApplyDefaults()
			pinned := 0
			if len(parsed) == 1 && entry.SocksPort > 0 {
				if prev, dup := seenPinned[entry.SocksPort]; dup {
					return nil, config.ValidationError{Msg: fmt.Sprintf("nodes[%d] (%s) 与 %s 的 socks_port %d 冲突", idx, n.Name, prev, entry.SocksPort)}
				}
				seenPinned[entry.SocksPort] = n.Name
				pinned = entry.SocksPort
			}
			out = append(out, desiredNode{node: n, pinnedPort: pinned})
		}
	}
	return out, nil
}

func validateUsers(users []UserEntry) error {
	seenNames := make(map[string]bool)
	seenTokens := make(map[string]string)
	for idx, u := range users {
		name := strings.TrimSpace(u.Username)
		if name == "" {
			return config.ValidationError{Msg: fmt.Sprintf("exposure.users[%d].username 不能为空", idx)}
		}
		if seenNames[name] {
			return config.ValidationError{Msg: fmt.Sprintf("exposure.users 存在重复用户名: %s", name)}
		}
		seenNames[name] = true
		tok := strings.TrimSpace(u.SubToken)
		if tok != "" {
			if prev, dup := seenTokens[tok]; dup {
				return config.ValidationError{Msg: fmt.Sprintf("exposure.users %s 与 %s 使用了重复的 sub_token", name, prev)}
			}
			seenTokens[tok] = name
		}
	}
	return nil
}

func syncStaticNodesToDB(db *storage.DB, portAlloc *port.Allocator, settings config.Settings, desired []desiredNode) error {
	existing, err := db.ListStaticNodes()
	if err != nil {
		return fmt.Errorf("list static nodes: %w", err)
	}

	// Collect ports used by dynamic (upstream subscription) nodes so pinned ports cannot collide with them.
	allNodes, err := db.ListNodes()
	if err != nil {
		return fmt.Errorf("list all nodes: %w", err)
	}
	dynamicPorts := make(map[int]bool)
	for _, n := range allNodes {
		if n.SubscriptionID != nil {
			if n.SocksPort > 0 {
				dynamicPorts[n.SocksPort] = true
			}
			if n.ControlPort > 0 {
				dynamicPorts[n.ControlPort] = true
			}
		}
	}
	for _, dn := range desired {
		if dn.pinnedPort > 0 && dynamicPorts[dn.pinnedPort] {
			return config.ValidationError{Msg: fmt.Sprintf("节点 %s 固定的 socks_port %d 与订阅节点端口冲突", dn.node.Name, dn.pinnedPort)}
		}
	}

	matchedExisting := make([]int, len(desired))
	for i := range matchedExisting {
		matchedExisting[i] = -1
	}
	usedExisting := make([]bool, len(existing))

	// Pass 1: exact SourceKey + Name.
	for i, dn := range desired {
		for j, ex := range existing {
			if !usedExisting[j] && ex.SourceKey != "" && ex.SourceKey == dn.node.SourceKey && ex.Name == dn.node.Name {
				matchedExisting[i] = j
				usedExisting[j] = true
				break
			}
		}
	}
	// Pass 2: exact Name.
	for i, dn := range desired {
		if matchedExisting[i] >= 0 {
			continue
		}
		for j, ex := range existing {
			if !usedExisting[j] && ex.Name == dn.node.Name {
				matchedExisting[i] = j
				usedExisting[j] = true
				break
			}
		}
	}
	// Pass 3: exact SourceKey.
	for i, dn := range desired {
		if matchedExisting[i] >= 0 {
			continue
		}
		for j, ex := range existing {
			if !usedExisting[j] && ex.SourceKey != "" && ex.SourceKey == dn.node.SourceKey {
				matchedExisting[i] = j
				usedExisting[j] = true
				break
			}
		}
	}

	// Remove stale static nodes first to free their ports.
	for j, ex := range existing {
		if !usedExisting[j] {
			if err := db.DeleteNode(ex.ID); err != nil && !errors.Is(err, storage.ErrNotFound) {
				return fmt.Errorf("delete stale static node %d: %w", ex.ID, err)
			}
		}
	}

	// Prepare final ports for matched existing nodes, checking swaps/collisions.
	targetSocks := make([]int, len(desired))
	claimedPinned := make(map[int]bool)
	for i, dn := range desired {
		if dn.pinnedPort > 0 {
			targetSocks[i] = dn.pinnedPort
			claimedPinned[dn.pinnedPort] = true
		} else if matchedExisting[i] >= 0 {
			targetSocks[i] = existing[matchedExisting[i]].SocksPort
		}
	}
	// If an unpinned matched node's old port is now pinned by another desired node, reassign it below.
	for i, dn := range desired {
		if matchedExisting[i] >= 0 && dn.pinnedPort == 0 && claimedPinned[targetSocks[i]] {
			targetSocks[i] = 0
		}
	}

	// Stage all matched nodes whose socks_port is changing (or being reallocated) so N-way swaps
	// and pinned-port displacements never trip the UNIQUE constraint on nodes.socks_port.
	for i := range desired {
		if matchedExisting[i] < 0 {
			continue
		}
		ex := existing[matchedExisting[i]]
		if targetSocks[i] != ex.SocksPort {
			tmp := ex
			tmp.SocksPort = -int(ex.ID) - 100000
			if _, err := db.UpdateNode(tmp); err != nil {
				return fmt.Errorf("stage socks_port swap for node %d: %w", ex.ID, err)
			}
		}
	}

	// Update matched existing nodes.
	for i, dn := range desired {
		if matchedExisting[i] < 0 {
			continue
		}
		ex := existing[matchedExisting[i]]
		updated := dn.node
		updated.ID = ex.ID
		updated.SubscriptionID = nil
		updated.SortOrder = i
		updated.ControlPort = ex.ControlPort
		var releasePort int
		if targetSocks[i] > 0 {
			updated.SocksPort = targetSocks[i]
		} else {
			sp, cp, err := portAlloc.AllocatePair(settings)
			if err != nil {
				return fmt.Errorf("reallocate port for node %s: %w", updated.Name, err)
			}
			portAlloc.Release(cp)
			updated.SocksPort = sp
			releasePort = sp
		}
		if updated.SocksPort == updated.ControlPort {
			cp, err := allocateControlPortOnly(db, settings, map[int]bool{updated.SocksPort: true})
			if err != nil {
				if releasePort > 0 {
					portAlloc.Release(releasePort)
				}
				return err
			}
			updated.ControlPort = cp
		}
		_, err := db.UpdateNode(updated)
		if releasePort > 0 {
			portAlloc.Release(releasePort)
		}
		if err != nil {
			return fmt.Errorf("update static node %s: %w", updated.Name, err)
		}
	}

	// Create new static nodes.
	for i, dn := range desired {
		if matchedExisting[i] >= 0 {
			continue
		}
		n := dn.node
		n.SubscriptionID = nil
		n.SortOrder = i
		if dn.pinnedPort > 0 {
			usedSocks, usedCtrl, err := db.UsedPorts()
			if err != nil {
				return err
			}
			if usedSocks[dn.pinnedPort] || usedCtrl[dn.pinnedPort] {
				return config.ValidationError{Msg: fmt.Sprintf("节点 %s 固定的 socks_port %d 已被占用", n.Name, dn.pinnedPort)}
			}
			cp, err := allocateControlPortOnly(db, settings, map[int]bool{dn.pinnedPort: true})
			if err != nil {
				return fmt.Errorf("allocate control port for pinned node %s: %w", n.Name, err)
			}
			n.SocksPort = dn.pinnedPort
			n.ControlPort = cp
			if _, err := db.CreateNode(n); err != nil {
				return fmt.Errorf("create static node %s: %w", n.Name, err)
			}
			continue
		}
		sp, cp, err := portAlloc.AllocatePair(settings)
		if err != nil {
			return fmt.Errorf("allocate ports for node %s: %w", n.Name, err)
		}
		n.SocksPort = sp
		n.ControlPort = cp
		_, err = db.CreateNode(n)
		portAlloc.Release(sp, cp)
		if err != nil {
			return fmt.Errorf("create static node %s: %w", n.Name, err)
		}
	}
	return nil
}

func allocateControlPortOnly(db *storage.DB, settings config.Settings, extraUsed map[int]bool) (int, error) {
	usedSocks, usedCtrl, err := db.UsedPorts()
	if err != nil {
		return 0, err
	}
	for p := settings.ControlPortStart; p <= settings.ControlPortEnd; p++ {
		if usedSocks[p] || usedCtrl[p] || extraUsed[p] {
			continue
		}
		if port.IsPortAvailable(p, false) {
			return p, nil
		}
	}
	return 0, fmt.Errorf("控制端口区间 %d-%d 内没有可用端口", settings.ControlPortStart, settings.ControlPortEnd)
}

func syncUpstreamsToDB(db *storage.DB, upstreams []UpstreamEntry) error {
	existing, err := db.ListSubscriptions()
	if err != nil {
		return fmt.Errorf("list subscriptions: %w", err)
	}
	byURL := make(map[string]storage.Subscription, len(existing))
	for _, sub := range existing {
		byURL[sub.URL] = sub
	}
	keepIDs := make(map[int64]bool)
	for _, entry := range upstreams {
		u := strings.TrimSpace(entry.URL)
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			name = u
		}
		interval := entry.IntervalMinutes
		if interval <= 0 {
			interval = 360
		}
		en := entry.Enabled == nil || *entry.Enabled
		if ex, ok := byURL[u]; ok {
			ex.Name = name
			ex.Enabled = en
			ex.IntervalMinutes = interval
			if _, err := db.UpdateSubscription(ex); err != nil {
				return fmt.Errorf("update upstream %s: %w", name, err)
			}
			keepIDs[ex.ID] = true
			continue
		}
		created, err := db.CreateSubscription(storage.Subscription{
			Name:            name,
			URL:             u,
			Enabled:         en,
			IntervalMinutes: interval,
		})
		if err != nil {
			return fmt.Errorf("create upstream %s: %w", name, err)
		}
		keepIDs[created.ID] = true
	}
	for _, sub := range existing {
		if !keepIDs[sub.ID] {
			if err := db.DeleteSubscription(sub.ID); err != nil && !errors.Is(err, storage.ErrNotFound) {
				return fmt.Errorf("delete upstream %d: %w", sub.ID, err)
			}
		}
	}
	return nil
}

func syncDevicesToDB(db *storage.DB, users []UserEntry) error {
	existing, err := db.ListDevices()
	if err != nil {
		return fmt.Errorf("list devices: %w", err)
	}
	byName := make(map[string]storage.Device, len(existing))
	keepNames := make(map[string]bool, len(users))
	for _, dev := range existing {
		byName[dev.Name] = dev
	}
	for _, u := range users {
		keepNames[strings.TrimSpace(u.Username)] = true
	}

	// Delete removed users first so recycled sub_tokens do not hit UNIQUE constraints.
	for _, dev := range existing {
		if !keepNames[dev.Name] {
			if err := db.DeleteDevice(dev.ID); err != nil && !errors.Is(err, storage.ErrNotFound) {
				return fmt.Errorf("delete device %s: %w", dev.Name, err)
			}
		}
	}

	for _, u := range users {
		name := strings.TrimSpace(u.Username)
		en := u.Enabled == nil || *u.Enabled
		pass := strings.TrimSpace(u.Password)
		subTok := strings.TrimSpace(u.SubToken)
		if ex, ok := byName[name]; ok {
			if pass == "" {
				pass = ex.SocksKey
			}
			if pass == "" {
				gen, err := engine.GenerateSocksKey()
				if err != nil {
					return err
				}
				pass = gen
			}
			if subTok == "" {
				subTok = ex.SubToken
			}
			if subTok == "" {
				gen, err := config.RandomHex(24)
				if err != nil {
					return err
				}
				subTok = gen
			}
			ex.SocksKey = pass
			ex.SubToken = subTok
			ex.Note = u.Note
			ex.Enabled = en
			if _, err := db.UpdateDevice(ex); err != nil {
				return fmt.Errorf("update device %s: %w", name, err)
			}
			continue
		}
		if pass == "" {
			gen, err := engine.GenerateSocksKey()
			if err != nil {
				return err
			}
			pass = gen
		}
		if subTok == "" {
			gen, err := config.RandomHex(24)
			if err != nil {
				return err
			}
			subTok = gen
		}
		if _, err := db.CreateDevice(storage.Device{
			Name:     name,
			SocksKey: pass,
			SubToken: subTok,
			Note:     u.Note,
			Enabled:  en,
		}); err != nil {
			return fmt.Errorf("create device %s: %w", name, err)
		}
	}
	return nil
}

// SyncFromDBAndSave reads the current SQLite state, updates the in-memory yaml.Node AST while
// preserving comments and untouched ${ENV} placeholders, and writes atomically (mode 0600).
func (s *Store) SyncFromDBAndSave(db *storage.DB) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.path == "" {
		return errors.New("appconfig store path is empty")
	}

	settings, err := db.LoadSettings()
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}
	staticNodes, err := db.ListStaticNodes()
	if err != nil {
		return fmt.Errorf("list static nodes: %w", err)
	}
	subs, err := db.ListSubscriptions()
	if err != nil {
		return fmt.Errorf("list subscriptions: %w", err)
	}
	devs, err := db.ListDevices()
	if err != nil {
		return fmt.Errorf("list devices: %w", err)
	}

	if s.rawDoc == nil {
		s.rawDoc = &yaml.Node{
			Kind:    yaml.DocumentNode,
			Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}},
		}
	}
	root := ensureDocMapping(s.rawDoc)
	s.updateAST(root, settings, staticNodes, subs, devs)

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(s.rawDoc); err != nil {
		return fmt.Errorf("encode yaml: %w", err)
	}
	if err := enc.Close(); err != nil {
		return fmt.Errorf("close yaml encoder: %w", err)
	}

	if err := writeAtomic0600(s.path, buf.Bytes()); err != nil {
		return err
	}

	// Keep in-memory expanded FileConfig synced with what was written.
	expanded := cloneYAMLNode(s.rawDoc)
	expandYAMLNode(expanded, false)
	cfg := DefaultFileConfig()
	if err := expanded.Decode(&cfg); err == nil {
		s.cfg = cfg
	}
	s.existed = true
	return nil
}

func (s *Store) updateAST(root *yaml.Node, settings config.Settings, staticNodes []node.Node, subs []storage.Subscription, devs []storage.Device) {
	settings.Normalize()
	def := config.DefaultSettings()

	syncScalarOpt(root, "startup_mode", settings.StartupMode, def.StartupMode)
	syncIntOpt(root, "idle_timeout_sec", settings.IdleTimeoutSec, def.IdleTimeoutSec)
	syncIntOpt(root, "max_retries", settings.MaxRetries, def.MaxRetries)
	syncIntOpt(root, "socks_port_start", settings.SocksPortStart, def.SocksPortStart)
	syncIntOpt(root, "socks_port_end", settings.SocksPortEnd, def.SocksPortEnd)
	syncIntOpt(root, "control_port_start", settings.ControlPortStart, def.ControlPortStart)
	syncIntOpt(root, "control_port_end", settings.ControlPortEnd, def.ControlPortEnd)
	syncBoolOpt(root, "monitor_enabled", settings.MonitorEnabled, def.MonitorEnabled)
	syncScalarOpt(root, "probe_url", settings.ProbeURL, def.ProbeURL)
	syncScalarOpt(root, "udp_probe_target", settings.UDPProbeTarget, def.UDPProbeTarget)
	syncScalarOpt(root, "speedtest_url", settings.SpeedtestURL, def.SpeedtestURL)
	syncBoolOpt(root, "allow_private_sub_urls", settings.AllowPrivateSubURLs, def.AllowPrivateSubURLs)

	// engine section
	if hasMapKey(root, "engine") || settings.EngineAutoDownload || settings.EnginePath != "" || (settings.EngineVersion != "" && settings.EngineVersion != def.EngineVersion) {
		em := ensureMapSection(root, "engine")
		syncBoolOpt(em, "auto_download", settings.EngineAutoDownload, def.EngineAutoDownload)
		syncScalarOpt(em, "version", settings.EngineVersion, def.EngineVersion)
		syncScalarOpt(em, "path", settings.EnginePath, "")
		pruneEmptySection(root, "engine")
	}

	// api section
	apiM := ensureMapSection(root, "api")
	setMapBool(apiM, "enabled", settings.APIEnabled)
	setMapStr(apiM, "listen", settings.WebListen)
	if settings.APISecret != "" {
		setMapStr(apiM, "secret", settings.APISecret)
	} else {
		deleteMapKeyIfNotEnvMatch(apiM, "secret", "")
	}
	if len(settings.APICORSOrigins) > 0 && !(len(settings.APICORSOrigins) == 1 && settings.APICORSOrigins[0] == "*" && !hasMapKey(apiM, "cors_origins")) {
		setMapStringSlice(apiM, "cors_origins", settings.APICORSOrigins)
	} else if len(settings.APICORSOrigins) == 0 {
		deleteMapKeyIfNotEnvMatch(apiM, "cors_origins", "")
	}
	syncScalarOpt(apiM, "external_ui", settings.APIExternalUI, "")
	syncScalarOpt(apiM, "external_ui_url", settings.APIExternalUIURL, "")

	// subscription section
	if hasMapKey(root, "subscription") || !settings.SubEnabled || settings.SubListen != def.SubListen || settings.SubBaseURL != "" || settings.GlobalSubToken != "" {
		subM := ensureMapSection(root, "subscription")
		syncBoolOpt(subM, "enabled", settings.SubEnabled, def.SubEnabled)
		syncScalarOpt(subM, "listen", settings.SubListen, def.SubListen)
		if settings.GlobalSubToken != "" {
			if hasMapKey(subM, "token") || s.cfg.Subscription.Token != "" {
				setMapStr(subM, "token", settings.GlobalSubToken)
			}
		}
		syncScalarOpt(subM, "base_url", settings.SubBaseURL, "")
		pruneEmptySection(root, "subscription")
	}

	// exposure section
	expM := ensureMapSection(root, "exposure")
	setMapStr(expM, "mode", settings.ExposureMode)
	syncScalarOpt(expM, "bind_addr", settings.LANBindAddr, def.LANBindAddr)
	syncScalarOpt(expM, "publish_host", settings.LANPublishHost, "")
	syncStringSliceOpt(expM, "allow_cidrs", settings.SocksAllowCIDRs)
	syncStringSliceOpt(expM, "no_key_ips", settings.SocksNoKeyIPs)
	if hasMapKey(expM, "tls") || settings.TLSEnabled || settings.TLSSelfSigned || settings.TLSCertFile != "" || settings.TLSKeyFile != "" || settings.TLSSNI != "" {
		tlsM := ensureMapSection(expM, "tls")
		syncBoolOpt(tlsM, "enabled", settings.TLSEnabled, false)
		syncBoolOpt(tlsM, "self_signed", settings.TLSSelfSigned, false)
		syncScalarOpt(tlsM, "cert_file", settings.TLSCertFile, "")
		syncScalarOpt(tlsM, "key_file", settings.TLSKeyFile, "")
		syncScalarOpt(tlsM, "sni", settings.TLSSNI, "")
		pruneEmptySection(expM, "tls")
	}
	updateUsersSeq(expM, devs)

	// nodes, upstreams, exports
	updateNodesSeq(root, filepath.Dir(s.path), staticNodes)
	updateUpstreamsSeq(root, subs)
	updateExportsSeq(root, settings.Exports)
}

func updateNodesSeq(root *yaml.Node, baseDir string, staticNodes []node.Node) {
	if len(staticNodes) == 0 {
		deleteMapKey(root, "nodes")
		return
	}
	oldSeq, _ := findMapValue(root, "nodes")
	var oldItems []*yaml.Node
	if oldSeq != nil && oldSeq.Kind == yaml.SequenceNode {
		oldItems = oldSeq.Content
	}

	covered := make([]bool, len(staticNodes))
	newItems := make([]*yaml.Node, 0, len(staticNodes))

	// First preserve file: entries whose parsed nodes still exist in DB unchanged.
	usedOld := make([]bool, len(oldItems))
	for oi, item := range oldItems {
		if item.Kind != yaml.MappingNode {
			continue
		}
		fileNode, _ := findMapValue(item, "file")
		uriNode, _ := findMapValue(item, "uri")
		if fileNode == nil || uriNode != nil {
			continue
		}
		resolved := strings.TrimSpace(ExpandEnv(fileNode.Value))
		if resolved == "" {
			continue
		}
		if !filepath.IsAbs(resolved) && baseDir != "" {
			resolved = filepath.Join(baseDir, resolved)
		}
		data, err := os.ReadFile(resolved)
		if err != nil {
			continue
		}
		parsed, _, err := node.ParseBatch(string(data))
		if err != nil || len(parsed) == 0 {
			continue
		}
		matchIdx := make([]int, 0, len(parsed))
		allMatch := true
		for _, pn := range parsed {
			found := -1
			for ni, dbn := range staticNodes {
				if covered[ni] {
					continue
				}
				if sameNodeServerParams(pn.Node, dbn) {
					found = ni
					break
				}
			}
			if found < 0 {
				allMatch = false
				break
			}
			matchIdx = append(matchIdx, found)
		}
		if allMatch {
			for _, ni := range matchIdx {
				covered[ni] = true
			}
			usedOld[oi] = true
			newItems = append(newItems, item)
		}
	}

	// Match remaining staticNodes against existing uri: entries (preserving comments & ${ENV}).
	matchOld := make([]int, len(staticNodes))
	for i := range matchOld {
		matchOld[i] = -1
	}
	for ni, n := range staticNodes {
		if covered[ni] {
			continue
		}
		for oi, item := range oldItems {
			if usedOld[oi] || item.Kind != yaml.MappingNode {
				continue
			}
			nameN, _ := findMapValue(item, "name")
			if nameN != nil && ExpandEnv(nameN.Value) == n.Name {
				matchOld[ni] = oi
				usedOld[oi] = true
				break
			}
		}
	}
	for ni, n := range staticNodes {
		if covered[ni] || matchOld[ni] >= 0 {
			continue
		}
		for oi, item := range oldItems {
			if usedOld[oi] || item.Kind != yaml.MappingNode {
				continue
			}
			uriN, _ := findMapValue(item, "uri")
			if uriN != nil {
				if pn, err := node.ParseURI(ExpandEnv(uriN.Value)); err == nil && sameNodeServerParams(pn.Node, n) {
					matchOld[ni] = oi
					usedOld[oi] = true
					break
				}
			}
		}
	}

	def := node.DefaultNode()
	for ni, n := range staticNodes {
		if covered[ni] {
			continue
		}
		var item *yaml.Node
		if oi := matchOld[ni]; oi >= 0 {
			item = oldItems[oi]
		} else {
			item = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}

		if n.CustomName || hasMapKey(item, "name") || matchOld[ni] < 0 {
			setMapStr(item, "name", n.Name)
		}
		// Preserve raw uri with ${ENV} if its expanded endpoint/password still matches DB.
		encoded := node.EncodeURI(n)
		uriNode, _ := findMapValue(item, "uri")
		if uriNode != nil && hasEnvPlaceholder(uriNode.Value) && sameNodeURI(ExpandEnv(uriNode.Value), n) {
			// Keep placeholder verbatim!
		} else {
			setMapStr(item, "uri", encoded)
		}
		if hasMapKey(item, "socks_port") {
			setMapInt(item, "socks_port", n.SocksPort)
		}
		syncScalarOpt(item, "group", n.GroupName, def.GroupName)
		syncStringSliceOpt(item, "tags", n.Tags)
		syncScalarOpt(item, "note", n.Note, "")
		syncBoolOpt(item, "enabled", n.Enabled, def.Enabled)
		if hasMapKey(item, "region") {
			setMapStr(item, "region", n.Region)
		}
		if hasMapKey(item, "paths") || n.Paths != def.Paths {
			syncIntOpt(item, "paths", n.Paths, def.Paths)
		}
		if hasMapKey(item, "mtu") || n.MTU != def.MTU {
			syncIntOpt(item, "mtu", n.MTU, def.MTU)
		}
		if hasMapKey(item, "tun_mtu") || n.TunMTU != def.TunMTU {
			syncIntOpt(item, "tun_mtu", n.TunMTU, def.TunMTU)
		}
		syncScalarOpt(item, "tun_addr", n.TunAddr, def.TunAddr)
		syncBoolOpt(item, "fec_enabled", n.FECEnabled, def.FECEnabled)
		syncIntOpt(item, "fec_gen", n.FECGen, def.FECGen)
		syncIntOpt(item, "fec_min", n.FECMin, def.FECMin)
		syncBoolOpt(item, "fec_harq", n.FECHARQ, def.FECHARQ)
		syncBoolOpt(item, "cc_enabled", n.CCEnabled, def.CCEnabled)
		syncBoolOpt(item, "streams_tcp", n.StreamsTCP, def.StreamsTCP)
		syncBoolOpt(item, "streams_udp", n.StreamsUDP, def.StreamsUDP)
		syncBoolOpt(item, "reorder", n.Reorder, def.Reorder)
		syncScalarOpt(item, "reorder_hold", n.ReorderHold, "")
		syncIntOpt(item, "reorder_depth", n.ReorderDepth, 0)
		syncScalarOpt(item, "keepalive", n.Keepalive, def.Keepalive)
		syncBoolOpt(item, "pmtu", n.PMTU, def.PMTU)
		syncBoolOpt(item, "calibrate", n.Calibrate, def.Calibrate)
		syncScalarOpt(item, "window", n.Window, def.Window)
		syncScalarOpt(item, "policy", n.Policy, def.Policy)
		syncScalarOpt(item, "max_rate", n.MaxRate, "")
		syncScalarOpt(item, "conn_window", n.ConnWindow, "")
		syncScalarOpt(item, "hop", n.Hop, "")
		syncScalarOpt(item, "apps_smart_dns", n.AppsSmartDNS, def.AppsSmartDNS)

		newItems = append(newItems, item)
	}

	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: newItems}
	setMapNode(root, "nodes", seq)
}

func sameNodeURI(expandedURI string, n node.Node) bool {
	pn, err := node.ParseURI(expandedURI)
	if err != nil {
		return false
	}
	return sameNodeServerParams(pn.Node, n)
}

func sameNodeServerParams(a, b node.Node) bool {
	return strings.EqualFold(a.ServerHost, b.ServerHost) &&
		a.ServerPort == b.ServerPort &&
		a.Password == b.Password &&
		strings.EqualFold(a.Transport, b.Transport) &&
		a.ObfsEnabled == b.ObfsEnabled &&
		strings.EqualFold(a.ObfsPrefix, b.ObfsPrefix) &&
		strings.EqualFold(a.Look, b.Look) &&
		a.LookName == b.LookName &&
		a.TCPSNI == b.TCPSNI &&
		a.Via == b.Via
}

func updateUpstreamsSeq(root *yaml.Node, subs []storage.Subscription) {
	if len(subs) == 0 {
		deleteMapKey(root, "upstreams")
		return
	}
	oldSeq, _ := findMapValue(root, "upstreams")
	oldByURL := make(map[string]*yaml.Node)
	if oldSeq != nil && oldSeq.Kind == yaml.SequenceNode {
		for _, item := range oldSeq.Content {
			if item.Kind != yaml.MappingNode {
				continue
			}
			if u, _ := findMapValue(item, "url"); u != nil {
				oldByURL[ExpandEnv(u.Value)] = item
			}
		}
	}
	items := make([]*yaml.Node, 0, len(subs))
	for _, sub := range subs {
		item := oldByURL[sub.URL]
		if item == nil {
			item = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}
		setMapStr(item, "name", sub.Name)
		setMapStr(item, "url", sub.URL)
		syncIntOpt(item, "interval_minutes", sub.IntervalMinutes, 360)
		syncBoolOpt(item, "enabled", sub.Enabled, true)
		items = append(items, item)
	}
	setMapNode(root, "upstreams", &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: items})
}

func updateUsersSeq(expM *yaml.Node, devs []storage.Device) {
	if len(devs) == 0 {
		deleteMapKey(expM, "users")
		return
	}
	oldSeq, _ := findMapValue(expM, "users")
	oldByName := make(map[string]*yaml.Node)
	if oldSeq != nil && oldSeq.Kind == yaml.SequenceNode {
		for _, item := range oldSeq.Content {
			if item.Kind != yaml.MappingNode {
				continue
			}
			if u, _ := findMapValue(item, "username"); u != nil {
				oldByName[ExpandEnv(u.Value)] = item
			}
		}
	}
	items := make([]*yaml.Node, 0, len(devs))
	for _, dev := range devs {
		item := oldByName[dev.Name]
		if item == nil {
			item = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}
		setMapStr(item, "username", dev.Name)
		if dev.SocksKey != "" {
			setMapStr(item, "password", dev.SocksKey)
		}
		if dev.SubToken != "" {
			setMapStr(item, "sub_token", dev.SubToken)
		}
		syncScalarOpt(item, "note", dev.Note, "")
		syncBoolOpt(item, "enabled", dev.Enabled, true)
		items = append(items, item)
	}
	setMapNode(expM, "users", &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: items})
}

func updateExportsSeq(root *yaml.Node, exports []config.ExportRule) {
	if len(exports) == 0 {
		deleteMapKey(root, "exports")
		return
	}
	oldSeq, _ := findMapValue(root, "exports")
	oldByKey := make(map[string]*yaml.Node)
	if oldSeq != nil && oldSeq.Kind == yaml.SequenceNode {
		for _, item := range oldSeq.Content {
			if item.Kind != yaml.MappingNode {
				continue
			}
			fN, _ := findMapValue(item, "format")
			oN, _ := findMapValue(item, "output")
			if fN != nil && oN != nil {
				oldByKey[ExpandEnv(fN.Value)+"|"+ExpandEnv(oN.Value)] = item
			}
		}
	}
	items := make([]*yaml.Node, 0, len(exports))
	for _, r := range exports {
		item := oldByKey[r.Format+"|"+r.Output]
		if item == nil {
			item = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}
		setMapStr(item, "format", r.Format)
		setMapStr(item, "output", r.Output)
		syncScalarOpt(item, "mode", r.Mode, "")
		syncScalarOpt(item, "user", r.User, "")
		syncScalarOpt(item, "target_group", r.TargetGroup, "")
		syncBoolOpt(item, "inline", r.Inline, false)
		items = append(items, item)
	}
	setMapNode(root, "exports", &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: items})
}

// ExportFromDB renders a clean YAML snapshot from an existing SQLite DB.
func ExportFromDB(db *storage.DB) ([]byte, error) {
	settings, err := db.LoadSettings()
	if err != nil {
		return nil, err
	}
	staticNodes, err := db.ListStaticNodes()
	if err != nil {
		return nil, err
	}
	subs, err := db.ListSubscriptions()
	if err != nil {
		return nil, err
	}
	devs, err := db.ListDevices()
	if err != nil {
		return nil, err
	}

	tmp := &Store{
		cfg: DefaultFileConfig(),
		rawDoc: &yaml.Node{
			Kind:    yaml.DocumentNode,
			Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}},
		},
	}
	tmp.cfg.Subscription.Token = settings.GlobalSubToken
	root := ensureDocMapping(tmp.rawDoc)
	tmp.updateAST(root, settings, staticNodes, subs, devs)

	var buf bytes.Buffer
	buf.WriteString("# 由 tsubasa-manager config export 从 SQLite 导出\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(tmp.rawDoc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// RenderTemplate generates a well-commented Chinese config.yaml for `tsubasa-manager init`.
func RenderTemplate(opts TemplateOptions) string {
	var b strings.Builder
	b.WriteString("# tsubasa-manager 配置文件 (Single Source of Truth)\n")
	b.WriteString("# 支持 ${ENV} 与 ${ENV:-default} 环境变量展开，回写时保留注释与未改动占位符。\n\n")

	b.WriteString("# 启动策略: manual | all | on_demand\n")
	b.WriteString("startup_mode: on_demand\n")
	b.WriteString("idle_timeout_sec: 300\n")
	b.WriteString("monitor_enabled: true\n\n")

	b.WriteString("# Yamabiko 引擎配置\n")
	b.WriteString("engine:\n")
	b.WriteString("  auto_download: true\n")
	b.WriteString("  version: latest\n")
	b.WriteString("  # path: /usr/local/bin/yamabiko\n\n")

	b.WriteString("# Clash 风格 Controller API（非回环监听必须设置 secret）\n")
	b.WriteString("api:\n")
	b.WriteString("  enabled: true\n")
	if opts.Public {
		sec := strings.TrimSpace(opts.Secret)
		if sec == "" {
			if gen, err := config.RandomHex(16); err == nil {
				sec = gen
			} else {
				sec = "CHANGE_ME_STRONG_SECRET"
			}
		}
		b.WriteString("  listen: 0.0.0.0:18080\n")
		b.WriteString("  secret: " + yamlScalar(sec) + "\n")
	} else {
		b.WriteString("  listen: 127.0.0.1:18080\n")
		if strings.TrimSpace(opts.Secret) != "" {
			b.WriteString("  secret: " + yamlScalar(strings.TrimSpace(opts.Secret)) + "\n")
		} else {
			b.WriteString("  # secret: ${TSUBASA_API_SECRET}\n")
		}
	}
	b.WriteString("  cors_origins:\n")
	b.WriteString("    - \"*\"\n")
	b.WriteString("  # external_ui: ./ui\n")
	b.WriteString("  # external_ui_url: \"\"\n\n")

	b.WriteString("# 客户端订阅服务\n")
	b.WriteString("subscription:\n")
	b.WriteString("  enabled: true\n")
	b.WriteString("  listen: 127.0.0.1:18081\n")
	b.WriteString("  # token: ${TSUBASA_SUB_TOKEN}\n")
	b.WriteString("  # base_url: https://edge.example.com:18081\n\n")

	b.WriteString("# 暴露模式与访问控制: local | lan | public\n")
	b.WriteString("exposure:\n")
	if opts.Public {
		b.WriteString("  mode: public\n")
		b.WriteString("  bind_addr: 0.0.0.0\n")
		if strings.TrimSpace(opts.Host) != "" {
			b.WriteString("  publish_host: " + yamlScalar(strings.TrimSpace(opts.Host)) + "\n")
		} else {
			b.WriteString("  # publish_host: edge.example.com\n")
		}
	} else {
		b.WriteString("  mode: local\n")
		b.WriteString("  bind_addr: 0.0.0.0\n")
		b.WriteString("  # publish_host: 192.168.1.10\n")
	}
	b.WriteString("  # allow_cidrs:\n")
	b.WriteString("  #   - 192.168.0.0/16\n")
	b.WriteString("  tls:\n")
	if opts.TLS {
		b.WriteString("    enabled: true\n")
		b.WriteString("    self_signed: true\n")
	} else {
		b.WriteString("    enabled: false\n")
		b.WriteString("    self_signed: false\n")
	}
	b.WriteString("    # cert_file: /path/to/fullchain.pem\n")
	b.WriteString("    # key_file: /path/to/privkey.pem\n")
	b.WriteString("    # sni: edge.example.com\n")

	if opts.Public || strings.TrimSpace(opts.Username) != "" {
		user := strings.TrimSpace(opts.Username)
		if user == "" {
			user = "user1"
		}
		pass := strings.TrimSpace(opts.Password)
		if pass == "" {
			if gen, err := config.RandomHex(12); err == nil {
				pass = gen
			} else {
				pass = "CHANGE_ME_PASSWORD"
			}
		}
		b.WriteString("  users:\n")
		b.WriteString("    - username: " + yamlScalar(user) + "\n")
		b.WriteString("      password: " + yamlScalar(pass) + "\n")
		b.WriteString("      note: 默认客户端用户\n")
		b.WriteString("      enabled: true\n")
	} else {
		b.WriteString("  # users:\n")
		b.WriteString("  #   - username: alice\n")
		b.WriteString("  #     password: ${ALICE_PROXY_PASS}\n")
		b.WriteString("  #     enabled: true\n")
	}
	b.WriteString("\n")

	b.WriteString("# 静态节点列表（与上游订阅节点自动隔离）\n")
	if strings.TrimSpace(opts.URI) != "" {
		b.WriteString("nodes:\n")
		b.WriteString("  - uri: " + yamlScalar(strings.TrimSpace(opts.URI)) + "\n")
		b.WriteString("    enabled: true\n")
	} else {
		b.WriteString("# nodes:\n")
		b.WriteString("#   - name: Tokyo\n")
		b.WriteString("#     uri: \"tsubasa://${TSUBASA_NODE_PW}@203.0.113.1:15300?transport=udp&obfs=tls#Tokyo\"\n")
		b.WriteString("#     socks_port: 21000\n")
		b.WriteString("#     group: 默认分组\n")
		b.WriteString("#     enabled: true\n")
	}
	b.WriteString("\n")

	b.WriteString("# 上游订阅源\n")
	b.WriteString("# upstreams:\n")
	b.WriteString("#   - name: MainFeed\n")
	b.WriteString("#     url: https://example.com/sub\n")
	b.WriteString("#     interval_minutes: 360\n")
	b.WriteString("#     enabled: true\n\n")

	b.WriteString("# 声明式客户端配置导出（format: clash | mihomo | provider | verge-js | verge | v2ray | singbox）\n")
	b.WriteString("# exports:\n")
	b.WriteString("#   - format: mihomo\n")
	b.WriteString("#     output: ./exports/mihomo.yaml\n")
	return b.String()
}

func yamlScalar(s string) string {
	n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
	out, err := yaml.Marshal(n)
	if err != nil {
		return strconv.Quote(s)
	}
	return strings.TrimSpace(string(out))
}

func writeAtomic0600(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".config-*.yaml.tmp")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp config: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp config: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename temp config: %w", err)
	}
	cleanup = false
	return nil
}

// --- AST helpers preserving comments & ${ENV} placeholders ---

func ensureDocMapping(doc *yaml.Node) *yaml.Node {
	if doc.Kind != yaml.DocumentNode {
		doc.Kind = yaml.DocumentNode
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		doc.Content = []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}
	}
	return doc.Content[0]
}

func cloneYAMLNode(n *yaml.Node) *yaml.Node {
	if n == nil {
		return nil
	}
	cp := *n
	if n.Content != nil {
		cp.Content = make([]*yaml.Node, len(n.Content))
		for i, c := range n.Content {
			cp.Content[i] = cloneYAMLNode(c)
		}
	}
	return &cp
}

func expandYAMLNode(n *yaml.Node, isMapKey bool) {
	if n == nil {
		return
	}
	switch n.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, c := range n.Content {
			expandYAMLNode(c, false)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			expandYAMLNode(n.Content[i+1], false)
		}
	case yaml.ScalarNode:
		if isMapKey {
			return
		}
		if n.Tag == "!!str" || strings.Contains(n.Value, "$") {
			exp := ExpandEnv(n.Value)
			if exp != n.Value {
				n.Value = exp
				if n.Style == 0 {
					n.Tag = ""
				}
			}
		}
	}
}

func hasEnvPlaceholder(raw string) bool {
	return strings.Contains(raw, "${") || strings.Contains(raw, "$$")
}

func findMapValue(m *yaml.Node, key string) (*yaml.Node, int) {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil, -1
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1], i
		}
	}
	return nil, -1
}

func hasMapKey(m *yaml.Node, key string) bool {
	v, _ := findMapValue(m, key)
	return v != nil
}

func ensureMapSection(parent *yaml.Node, key string) *yaml.Node {
	if v, _ := findMapValue(parent, key); v != nil && v.Kind == yaml.MappingNode {
		return v
	}
	sec := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	setMapNode(parent, key, sec)
	return sec
}

func pruneEmptySection(parent *yaml.Node, key string) {
	v, _ := findMapValue(parent, key)
	if v != nil && v.Kind == yaml.MappingNode && len(v.Content) == 0 && v.HeadComment == "" && v.LineComment == "" && v.FootComment == "" {
		deleteMapKey(parent, key)
	}
}

func setMapNode(m *yaml.Node, key string, val *yaml.Node) {
	if _, idx := findMapValue(m, key); idx >= 0 {
		m.Content[idx+1] = val
		return
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, val)
}

func setMapScalar(m *yaml.Node, key, val, tag string) {
	if existing, _ := findMapValue(m, key); existing != nil {
		if existing.Kind == yaml.ScalarNode && hasEnvPlaceholder(existing.Value) && ExpandEnv(existing.Value) == val {
			return
		}
		existing.Kind = yaml.ScalarNode
		existing.Tag = tag
		existing.Value = val
		existing.Style = 0
		return
	}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: val},
	)
}

func setMapStr(m *yaml.Node, key, val string) {
	setMapScalar(m, key, val, "!!str")
}

func setMapInt(m *yaml.Node, key string, val int) {
	setMapScalar(m, key, strconv.Itoa(val), "!!int")
}

func setMapBool(m *yaml.Node, key string, val bool) {
	setMapScalar(m, key, strconv.FormatBool(val), "!!bool")
}

func deleteMapKey(m *yaml.Node, key string) {
	if _, idx := findMapValue(m, key); idx >= 0 {
		m.Content = append(m.Content[:idx], m.Content[idx+2:]...)
	}
}

func deleteMapKeyIfNotEnvMatch(m *yaml.Node, key, want string) {
	if existing, idx := findMapValue(m, key); idx >= 0 {
		if existing.Kind == yaml.ScalarNode && hasEnvPlaceholder(existing.Value) && ExpandEnv(existing.Value) == want {
			return
		}
		m.Content = append(m.Content[:idx], m.Content[idx+2:]...)
	}
}

func syncScalarOpt(m *yaml.Node, key, val, defVal string) {
	if val == defVal && !hasMapKey(m, key) {
		return
	}
	if val == "" {
		deleteMapKeyIfNotEnvMatch(m, key, "")
		return
	}
	setMapStr(m, key, val)
}

func syncIntOpt(m *yaml.Node, key string, val, defVal int) {
	if val == defVal && !hasMapKey(m, key) {
		return
	}
	setMapInt(m, key, val)
}

func syncBoolOpt(m *yaml.Node, key string, val, defVal bool) {
	if val == defVal && !hasMapKey(m, key) {
		return
	}
	setMapBool(m, key, val)
}

func setMapStringSlice(m *yaml.Node, key string, vals []string) {
	existing, _ := findMapValue(m, key)
	var oldItems []*yaml.Node
	if existing != nil && existing.Kind == yaml.SequenceNode {
		oldItems = existing.Content
	}
	items := make([]*yaml.Node, len(vals))
	for i, v := range vals {
		if i < len(oldItems) && oldItems[i].Kind == yaml.ScalarNode {
			n := oldItems[i]
			if hasEnvPlaceholder(n.Value) && ExpandEnv(n.Value) == v {
				items[i] = n
				continue
			}
			n.Tag = "!!str"
			n.Value = v
			n.Style = 0
			items[i] = n
			continue
		}
		items[i] = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v}
	}
	setMapNode(m, key, &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: items})
}

func syncStringSliceOpt(m *yaml.Node, key string, vals []string) {
	if len(vals) == 0 {
		deleteMapKey(m, key)
		return
	}
	setMapStringSlice(m, key, vals)
}
