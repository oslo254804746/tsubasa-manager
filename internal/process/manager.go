package process

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/oslo254804746/tsubasa-manager/internal/auth"
	"github.com/oslo254804746/tsubasa-manager/internal/config"
	"github.com/oslo254804746/tsubasa-manager/internal/engine"
	"github.com/oslo254804746/tsubasa-manager/internal/node"
	"github.com/oslo254804746/tsubasa-manager/internal/port"
	"github.com/oslo254804746/tsubasa-manager/internal/storage"
)

const (
	StateStopped  = "stopped"
	StateStarting = "starting"
	StateRunning  = "running"
	StateSleeping = "sleeping" // on-demand frontend bound, backend idle
	StateError    = "error"
)

// RuntimeInfo reports live state of a managed node instance.
type RuntimeInfo struct {
	NodeID       int64  `json:"node_id"`
	State        string `json:"state"`
	PID          int    `json:"pid"`
	StartedAt    string `json:"started_at"`
	UptimeSec    int64  `json:"uptime_sec"`
	RestartCount int    `json:"restart_count"`
	LastError    string `json:"last_error"`
	RSSBytes     uint64 `json:"rss_bytes"`
	ControlAddr  string `json:"control_addr"`
	BackendSocks string `json:"backend_socks"`
	OnDemand     bool   `json:"on_demand"`
}

type managedInstance struct {
	nodeID       int64
	nodeName     string
	configPath   string
	socketPath   string
	controlAddr  string
	socksListen  string
	backendSocks string
	onDemand     bool

	cmd          *exec.Cmd
	ctrlClient   *engine.ControlClient
	state        string
	startedAt    time.Time
	lastError    string
	restartCount int
	stopping     bool
	cancelWait   context.CancelFunc
	doneCh       chan struct{}
}

// Manager supervises Yamabiko child processes and optional on-demand frontends.
type Manager struct {
	db       *storage.DB
	paths    config.Paths
	logs     *LogStore
	onChange func(nodeID int64, info RuntimeInfo)
	onEvent  func(level, source string, nodeID int64, msg string)

	mu         sync.RWMutex
	instances  map[int64]*managedInstance
	frontends  map[int64]*OnDemandProxy
	tlsCfg     *tls.Config
	tlsFP      string
	enginePath string
	engineVer  string
	shutting   bool

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// NewManager creates a process supervisor.
func NewManager(db *storage.DB, paths config.Paths, logs *LogStore) *Manager {
	_ = os.MkdirAll(paths.Configs, 0o700)
	_ = os.MkdirAll(paths.Sockets, 0o700)
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		db:        db,
		paths:     paths,
		logs:      logs,
		instances: make(map[int64]*managedInstance),
		frontends: make(map[int64]*OnDemandProxy),
		ctx:       ctx,
		cancel:    cancel,
	}
	m.wg.Add(1)
	go m.reaperLoop()
	return m
}

// SetCallbacks attaches optional hooks for runtime changes and persistent events.
func (m *Manager) SetCallbacks(onChange func(int64, RuntimeInfo), onEvent func(string, string, int64, string)) {
	m.mu.Lock()
	m.onChange = onChange
	m.onEvent = onEvent
	m.mu.Unlock()
}

// SetActiveEngine registers the allowed, verified Yamabiko executable path.
func (m *Manager) SetActiveEngine(path, version string) {
	m.mu.Lock()
	m.enginePath = path
	m.engineVer = version
	m.mu.Unlock()
}

// ActiveEngine returns the currently registered executable path and version.
func (m *Manager) ActiveEngine() (path, version string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.enginePath, m.engineVer
}

// Kind implements engine.Engine metadata.
func (m *Manager) Kind() string { return "yamabiko-process" }

// Version implements engine.Engine metadata.
func (m *Manager) Version() string {
	_, v := m.ActiveEngine()
	return v
}

// SyncTLSConfig loads or generates the gateway TLS certificate and applies it to all active frontends.
func (m *Manager) SyncTLSConfig(s config.Settings) (string, error) {
	s.Normalize()
	cfg, fp, err := LoadOrGenerateTLSConfig(TLSOptions{
		Enabled:     s.TLSEnabled,
		SelfSigned:  s.TLSSelfSigned,
		CertFile:    s.TLSCertFile,
		KeyFile:     s.TLSKeyFile,
		SNI:         s.TLSSNI,
		PublishHost: s.EffectivePublishHost(s.ExposureMode),
		CertDir:     m.paths.Certs,
	})
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	m.tlsCfg = cfg
	m.tlsFP = fp
	frontends := make([]*OnDemandProxy, 0, len(m.frontends))
	for _, fe := range m.frontends {
		frontends = append(frontends, fe)
	}
	m.mu.Unlock()
	for _, fe := range frontends {
		fe.SetTLSConfig(cfg)
	}
	return fp, nil
}

// TLSFingerprint returns the active gateway certificate's lowercase SHA-256 hex fingerprint.
func (m *Manager) TLSFingerprint() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.tlsFP
}

// NeedsFrontendGateway reports whether nodes must be fronted by Manager's unified SOCKS5/HTTP gateway proxy.
func NeedsFrontendGateway(s config.Settings, acc engine.AccessConfig) bool {
	s.Normalize()
	return s.StartupMode == config.StartupOnDemand ||
		s.ExposureMode == config.ExposurePublic ||
		s.TLSEnabled ||
		acc.HasCustomPasswords()
}

// BuildAccessConfig loads exposure mode, access CIDRs, user credentials, and legacy yb_ device keys from SQLite.
func (m *Manager) BuildAccessConfig(s config.Settings) (engine.AccessConfig, error) {
	s.Normalize()
	allow, err := engine.ParsePrefixList(s.SocksAllowCIDRs)
	if err != nil {
		return engine.AccessConfig{}, err
	}
	noKey, err := engine.ParsePrefixList(s.SocksNoKeyIPs)
	if err != nil {
		return engine.AccessConfig{}, err
	}
	users := make([]engine.ProxyUser, 0)
	keys := make(map[string]string)
	devs, err := m.db.ListDevices()
	if err != nil {
		return engine.AccessConfig{}, err
	}
	for _, dev := range devs {
		if !dev.Enabled || dev.SocksKey == "" {
			continue
		}
		users = append(users, engine.ProxyUser{
			Username: dev.Name,
			Password: dev.SocksKey,
		})
		if engine.ValidDeviceName(dev.Name) && engine.ValidateSocksKey(dev.SocksKey) == nil {
			keys[dev.Name] = dev.SocksKey
		}
	}
	return engine.AccessConfig{
		Mode:  s.ExposureMode,
		Users: users,
		Keys:  keys,
		Allow: allow,
		NoKey: noKey,
	}, nil
}

// ApplyStartupMode reconciles running processes/frontends when Manager boots or settings change.
func (m *Manager) ApplyStartupMode(s config.Settings) error {
	s.Normalize()
	nodes, err := m.db.ListNodes()
	if err != nil {
		return err
	}
	acc, err := m.BuildAccessConfig(s)
	if err != nil {
		return err
	}
	useGateway := NeedsFrontendGateway(s, acc)

	switch s.StartupMode {
	case config.StartupAll:
		if !useGateway {
			m.closeAllFrontends()
		}
		for _, n := range nodes {
			if n.Enabled && n.Via == "" {
				if err := m.StartNode(n.ID); err != nil {
					m.logSystem("warn", n.ID, fmt.Sprintf("自动启动节点 %s 失败: %v", n.Name, err))
				}
			}
		}
	case config.StartupOnDemand:
		for _, n := range nodes {
			if n.Enabled && n.Via == "" {
				if err := m.ensureFrontend(n, s); err != nil {
					m.logSystem("warn", n.ID, fmt.Sprintf("绑定按需入口 %s 失败: %v", n.Name, err))
				}
			}
		}
	default: // manual
		if !useGateway {
			m.closeAllFrontends()
		} else {
			m.mu.RLock()
			var idleFE []int64
			for id := range m.frontends {
				inst := m.instances[id]
				if inst == nil || (inst.state != StateRunning && inst.state != StateStarting) {
					idleFE = append(idleFE, id)
				}
			}
			m.mu.RUnlock()
			for _, id := range idleFE {
				m.closeFrontend(id)
			}
		}
	}
	return nil
}

func (m *Manager) ensureFrontend(n node.Node, s config.Settings) error {
	s.Normalize()
	acc, err := m.BuildAccessConfig(s)
	if err != nil {
		return err
	}
	listenAddr := fmt.Sprintf("%s:%d", s.EffectiveSocksBindHost(), n.SocksPort)

	m.mu.RLock()
	inst := m.instances[n.ID]
	existing := m.frontends[n.ID]
	tlsCfg := m.tlsCfg
	m.mu.RUnlock()

	if s.TLSEnabled && tlsCfg == nil {
		if _, err := m.SyncTLSConfig(s); err != nil {
			return err
		}
		m.mu.RLock()
		tlsCfg = m.tlsCfg
		m.mu.RUnlock()
	}

	// If a direct instance is occupying the public port, stop it first.
	if inst != nil && !inst.onDemand && inst.state == StateRunning && inst.socksListen == listenAddr {
		_ = m.stopInstance(n.ID)
	}
	if existing != nil {
		if existing.listenAddr == listenAddr {
			existing.SetAccess(acc)
			existing.SetTLSConfig(tlsCfg)
			if s.StartupMode == config.StartupOnDemand {
				m.mu.Lock()
				if cur := m.instances[n.ID]; cur != nil && cur.socksListen != listenAddr {
					cur.onDemand = true
				}
				m.mu.Unlock()
			}
			return nil
		}
		m.closeFrontend(n.ID)
	}

	nodeID := n.ID
	proxy := NewOnDemandProxy(nodeID, listenAddr, acc, func(ctx context.Context) (string, error) {
		return m.startOnDemandBackend(ctx, nodeID)
	}, func(level, msg string) {
		m.logNode(nodeID, level, msg)
	})
	proxy.SetTLSConfig(tlsCfg)
	if err := proxy.Start(m.ctx); err != nil {
		return err
	}
	m.mu.Lock()
	m.frontends[nodeID] = proxy
	m.mu.Unlock()
	m.emitChange(nodeID)
	if s.StartupMode == config.StartupOnDemand {
		m.logNode(nodeID, "info", fmt.Sprintf("按需代理入口已就绪: %s（空闲 %ds 自动回收，TLS=%v）", listenAddr, s.IdleTimeoutSec, tlsCfg != nil))
	} else {
		m.logNode(nodeID, "info", fmt.Sprintf("网关代理入口已就绪: %s（模式=%s，TLS=%v）", listenAddr, s.ExposureMode, tlsCfg != nil))
	}
	return nil
}

func (m *Manager) startOnDemandBackend(ctx context.Context, nodeID int64) (string, error) {
	m.mu.RLock()
	inst := m.instances[nodeID]
	m.mu.RUnlock()
	if inst != nil && inst.state == StateRunning && inst.backendSocks != "" {
		return socksDialAddr(inst.backendSocks), nil
	}
	n, err := m.db.GetNode(nodeID)
	if err != nil {
		return "", err
	}
	if !n.Enabled {
		return "", errors.New("节点已禁用")
	}
	s, err := m.db.LoadSettings()
	if err != nil {
		return "", err
	}
	s.Normalize()
	ephemeralPort, err := port.AllocateEphemeralLoopback()
	if err != nil {
		return "", err
	}
	backendAddr := fmt.Sprintf("127.0.0.1:%d", ephemeralPort)
	onDemand := s.StartupMode == config.StartupOnDemand
	if err := m.launchInstance(ctx, n, s, backendAddr, onDemand, false); err != nil {
		return "", err
	}
	return backendAddr, nil
}

func (m *Manager) closeFrontend(nodeID int64) {
	m.mu.Lock()
	p := m.frontends[nodeID]
	delete(m.frontends, nodeID)
	m.mu.Unlock()
	if p != nil {
		p.Close()
		m.emitChange(nodeID)
	}
}

func (m *Manager) closeAllFrontends() {
	m.mu.Lock()
	list := make([]*OnDemandProxy, 0, len(m.frontends))
	for id, p := range m.frontends {
		list = append(list, p)
		delete(m.frontends, id)
	}
	m.mu.Unlock()
	for _, p := range list {
		p.Close()
		m.emitChange(p.nodeID)
	}
}

// StartNode launches a node instance explicitly (fronted by gateway when required).
func (m *Manager) StartNode(nodeID int64) error {
	n, err := m.db.GetNode(nodeID)
	if err != nil {
		return err
	}
	s, err := m.db.LoadSettings()
	if err != nil {
		return err
	}
	s.Normalize()
	acc, err := m.BuildAccessConfig(s)
	if err != nil {
		return err
	}
	if NeedsFrontendGateway(s, acc) {
		if err := m.ensureFrontend(n, s); err != nil {
			return err
		}
		_, err := m.startOnDemandBackend(m.ctx, nodeID)
		if err != nil && s.StartupMode != config.StartupOnDemand {
			m.mu.RLock()
			inst := m.instances[nodeID]
			running := inst != nil && (inst.state == StateRunning || inst.state == StateStarting)
			m.mu.RUnlock()
			if !running {
				m.closeFrontend(nodeID)
			}
		}
		return err
	}
	socksListen := fmt.Sprintf("%s:%d", s.EffectiveSocksBindHost(), n.SocksPort)
	return m.launchInstance(m.ctx, n, s, socksListen, false, s.LANEnabled)
}

func (m *Manager) launchInstance(ctx context.Context, n node.Node, s config.Settings, socksListen string, onDemand bool, includeLAN bool) error {
	m.mu.RLock()
	engPath := m.enginePath
	existing := m.instances[n.ID]
	shutting := m.shutting
	m.mu.RUnlock()

	if shutting {
		return errors.New("管理器正在关闭")
	}
	if engPath == "" {
		return errors.New("尚未配置可用的 Yamabiko 引擎，请在「引擎管理」中安装或导入")
	}
	if existing != nil && (existing.state == StateRunning || existing.state == StateStarting) {
		return nil
	}
	if err := engine.ValidateNodeForYamabiko(n); err != nil {
		return err
	}

	acc, err := m.BuildAccessConfig(s)
	if err != nil {
		return err
	}
	ctrlAddr, sockPath := m.chooseControlAddr(n)
	opts := engine.RenderOptions{
		SocksListen: socksListen,
		ControlAddr: ctrlAddr,
		Access:      acc,
		IncludeLAN:  includeLAN,
	}
	tomlContent, err := engine.RenderYamabikoTOML(n, opts)
	if err != nil {
		return err
	}
	cfgPath := filepath.Join(m.paths.Configs, fmt.Sprintf("node-%d.toml", n.ID))
	if err := engine.WriteFileAtomic(cfgPath, []byte(tomlContent)); err != nil {
		return fmt.Errorf("写入配置失败: %w", err)
	}
	if sockPath != "" {
		_ = os.Remove(sockPath)
	}

	// Safe exec: only the registered, probed active engine path; password ONLY in env.
	waitCtx, cancelWait := context.WithCancel(m.ctx)
	cmd := exec.Command(engPath, "-config", cfgPath)
	cmd.Env = append(filteredEnv(os.Environ(), "TSUBASA_PASSWORD"), "TSUBASA_PASSWORD="+n.Password)
	configureCmd(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancelWait()
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancelWait()
		return err
	}

	inst := &managedInstance{
		nodeID:       n.ID,
		nodeName:     n.Name,
		configPath:   cfgPath,
		socketPath:   sockPath,
		controlAddr:  ctrlAddr,
		socksListen:  socksListen,
		backendSocks: socksListen,
		onDemand:     onDemand,
		cmd:          cmd,
		ctrlClient:   engine.NewControlClient(ctrlAddr),
		state:        StateStarting,
		startedAt:    time.Now(),
		cancelWait:   cancelWait,
		doneCh:       make(chan struct{}),
	}
	if existing != nil {
		inst.restartCount = existing.restartCount
	}

	if err := cmd.Start(); err != nil {
		cancelWait()
		return fmt.Errorf("启动 Yamabiko 失败: %w", err)
	}
	assignProcessToJob(cmd)

	m.mu.Lock()
	m.instances[n.ID] = inst
	m.mu.Unlock()
	m.emitChange(n.ID)
	m.logNode(n.ID, "info", fmt.Sprintf("已启动 Yamabiko PID=%d (SOCKS=%s, Control=%s)", cmd.Process.Pid, socksListen, ctrlAddr))

	go m.pipeLogs(n.ID, stdout, "info")
	go m.pipeLogs(n.ID, stderr, "info")
	go m.waitLoop(waitCtx, inst)

	// Wait briefly until control /healthz and SOCKS port respond.
	readyCtx, cancelReady := context.WithTimeout(ctx, 15*time.Second)
	defer cancelReady()
	if err := m.waitReady(readyCtx, inst); err != nil {
		m.logNode(n.ID, "error", fmt.Sprintf("节点就绪检查超时: %v", err))
		_ = m.stopInstance(n.ID)
		m.mu.Lock()
		if cur := m.instances[n.ID]; cur != nil {
			cur.state = StateError
			cur.lastError = err.Error()
		}
		m.mu.Unlock()
		m.emitChange(n.ID)
		return err
	}

	m.mu.Lock()
	if cur := m.instances[n.ID]; cur == inst && !cur.stopping {
		cur.state = StateRunning
		cur.lastError = ""
	}
	m.mu.Unlock()
	m.emitChange(n.ID)
	return nil
}

func (m *Manager) chooseControlAddr(n node.Node) (ctrlAddr, sockPath string) {
	if supportsUnixControl() {
		cand := filepath.Join(m.paths.Sockets, fmt.Sprintf("n%d.sock", n.ID))
		if len(cand) <= 95 {
			return "unix:" + cand, cand
		}
	}
	return fmt.Sprintf("127.0.0.1:%d", n.ControlPort), ""
}

func (m *Manager) waitReady(ctx context.Context, inst *managedInstance) error {
	tick := time.NewTicker(120 * time.Millisecond)
	defer tick.Stop()
	var lastErr error
	for {
		select {
		case <-inst.doneCh:
			m.mu.RLock()
			le := inst.lastError
			m.mu.RUnlock()
			if le != "" {
				return errors.New(le)
			}
			return errors.New("Yamabiko 进程提前退出，请查看节点日志")
		case <-ctx.Done():
			if lastErr != nil {
				return fmt.Errorf("等待就绪超时: %w", lastErr)
			}
			return errors.New("等待 Yamabiko 控制接口就绪超时")
		case <-tick.C:
			if err := inst.ctrlClient.Healthz(ctx); err != nil {
				lastErr = err
				continue
			}
			d := net.Dialer{Timeout: 300 * time.Millisecond}
			c, err := d.DialContext(ctx, "tcp", socksDialAddr(inst.socksListen))
			if err != nil {
				lastErr = err
				continue
			}
			_ = c.Close()
			return nil
		}
	}
}

func socksDialAddr(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return listen
	}
	if host == "0.0.0.0" || host == "" {
		return net.JoinHostPort("127.0.0.1", port)
	}
	if host == "::" {
		return net.JoinHostPort("::1", port)
	}
	return listen
}

func (m *Manager) waitLoop(waitCtx context.Context, inst *managedInstance) {
	err := inst.cmd.Wait()
	close(inst.doneCh)
	if inst.socketPath != "" {
		_ = os.Remove(inst.socketPath)
	}

	m.mu.Lock()
	cur := m.instances[inst.nodeID]
	stopping := inst.stopping || m.shutting || waitCtx.Err() != nil
	uptime := time.Since(inst.startedAt)
	if cur == inst {
		if stopping {
			cur.state = StateStopped
		} else {
			cur.state = StateError
			if err != nil {
				cur.lastError = fmt.Sprintf("进程异常退出: %v", err)
			} else {
				cur.lastError = "进程意外退出"
			}
		}
	}
	m.mu.Unlock()
	m.emitChange(inst.nodeID)

	if stopping || inst.onDemand {
		return
	}

	// Exponential backoff auto-recovery for unexpected crashes in resident mode.
	s, serr := m.db.LoadSettings()
	if serr != nil {
		return
	}
	maxRetries := s.MaxRetries
	if uptime >= 60*time.Second {
		inst.restartCount = 0
	}
	if inst.restartCount >= maxRetries {
		m.logNode(inst.nodeID, "error", fmt.Sprintf("已达到最大重试次数 (%d)，停止自动重启", maxRetries))
		return
	}
	attempt := inst.restartCount + 1
	delay := time.Duration(1<<min(attempt, 5)) * time.Second
	if delay > 60*time.Second {
		delay = 60 * time.Second
	}
	m.logNode(inst.nodeID, "warn", fmt.Sprintf("节点异常退出，将在 %v 后进行第 %d/%d 次重启", delay, attempt, maxRetries))

	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-m.ctx.Done():
		return
	case <-waitCtx.Done():
		return
	case <-timer.C:
	}

	m.mu.Lock()
	if m.shutting || m.instances[inst.nodeID] != inst || inst.stopping {
		m.mu.Unlock()
		return
	}
	inst.restartCount = attempt
	inst.state = StateStopped
	m.mu.Unlock()

	if n, err := m.db.GetNode(inst.nodeID); err == nil && n.Enabled {
		s.Normalize()
		if acc, aerr := m.BuildAccessConfig(s); aerr == nil && NeedsFrontendGateway(s, acc) {
			if err := m.ensureFrontend(n, s); err != nil {
				m.logNode(inst.nodeID, "error", fmt.Sprintf("自动重启入口失败: %v", err))
				return
			}
			ep, perr := port.AllocateEphemeralLoopback()
			if perr != nil {
				m.logNode(inst.nodeID, "error", fmt.Sprintf("自动重启分配回环端口失败: %v", perr))
				return
			}
			backendAddr := fmt.Sprintf("127.0.0.1:%d", ep)
			if err := m.launchInstance(m.ctx, n, s, backendAddr, false, false); err != nil {
				m.logNode(inst.nodeID, "error", fmt.Sprintf("自动重启失败: %v", err))
			}
			return
		}
		socksListen := fmt.Sprintf("%s:%d", s.EffectiveSocksBindHost(), n.SocksPort)
		if err := m.launchInstance(m.ctx, n, s, socksListen, false, s.LANEnabled); err != nil {
			m.logNode(inst.nodeID, "error", fmt.Sprintf("自动重启失败: %v", err))
		}
	}
}

func (m *Manager) pipeLogs(nodeID int64, r io.Reader, defaultLevel string) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 256<<10)
	for sc.Scan() {
		line := sc.Text()
		secrets, _ := m.db.ListAllSecrets()
		redacted := auth.Redact(line, secrets)
		level := defaultLevel
		lower := strings.ToLower(redacted)
		if strings.Contains(lower, "error") || strings.Contains(lower, "fatal") || strings.Contains(lower, "failed") {
			level = "error"
		} else if strings.Contains(lower, "warn") {
			level = "warn"
		}
		m.logs.Append(nodeID, fmt.Sprintf("node-%d", nodeID), level, redacted)
	}
}

// StopNode stops a running Yamabiko instance cleanly.
// In on_demand mode it leaves the frontend bound; otherwise it also closes the frontend to release the port.
func (m *Manager) StopNode(nodeID int64) error {
	err := m.stopInstance(nodeID)
	if s, serr := m.db.LoadSettings(); serr == nil && s.StartupMode != config.StartupOnDemand {
		m.closeFrontend(nodeID)
	}
	return err
}

func (m *Manager) stopInstance(nodeID int64) error {
	m.mu.Lock()
	inst := m.instances[nodeID]
	if inst == nil {
		m.mu.Unlock()
		return nil
	}
	inst.stopping = true
	if inst.cancelWait != nil {
		inst.cancelWait()
	}
	m.mu.Unlock()

	if inst.ctrlClient != nil {
		qctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = inst.ctrlClient.Quit(qctx)
		cancel()
	}
	select {
	case <-inst.doneCh:
	case <-time.After(2 * time.Second):
		terminateProcess(inst.cmd)
		select {
		case <-inst.doneCh:
		case <-time.After(2 * time.Second):
			killProcess(inst.cmd)
			<-inst.doneCh
		}
	}
	if inst.socketPath != "" {
		_ = os.Remove(inst.socketPath)
	}
	m.mu.Lock()
	if m.instances[nodeID] == inst {
		inst.state = StateStopped
		inst.restartCount = 0
	}
	m.mu.Unlock()
	m.emitChange(nodeID)
	m.logNode(nodeID, "info", "节点进程已停止")
	return nil
}

// RestartNode stops and restarts a node instance.
func (m *Manager) RestartNode(nodeID int64) error {
	_ = m.StopNode(nodeID)
	return m.StartNode(nodeID)
}

// RemoveNode stops any process and frontend and deletes its generated config file.
func (m *Manager) RemoveNode(nodeID int64) {
	m.mu.Lock()
	fe := m.frontends[nodeID]
	delete(m.frontends, nodeID)
	m.mu.Unlock()
	if fe != nil {
		fe.Close()
	}
	_ = m.stopInstance(nodeID)
	m.mu.Lock()
	delete(m.instances, nodeID)
	m.mu.Unlock()
	_ = os.Remove(filepath.Join(m.paths.Configs, fmt.Sprintf("node-%d.toml", nodeID)))
}

// Status returns the live control status for a running node instance.
func (m *Manager) Status(ctx context.Context, nodeID int64) (*engine.ControlStatus, error) {
	m.mu.RLock()
	inst := m.instances[nodeID]
	m.mu.RUnlock()
	if inst == nil || inst.state != StateRunning || inst.ctrlClient == nil {
		return nil, errors.New("node not running")
	}
	return inst.ctrlClient.Status(ctx)
}

// Runtime returns the current RuntimeInfo snapshot for a node.
func (m *Manager) Runtime(nodeID int64) RuntimeInfo {
	m.mu.RLock()
	inst := m.instances[nodeID]
	fe := m.frontends[nodeID]
	m.mu.RUnlock()
	if inst != nil && (inst.state == StateRunning || inst.state == StateStarting) {
		pid := 0
		if inst.cmd != nil && inst.cmd.Process != nil {
			pid = inst.cmd.Process.Pid
		}
		return RuntimeInfo{
			NodeID:       nodeID,
			State:        inst.state,
			PID:          pid,
			StartedAt:    inst.startedAt.UTC().Format(time.RFC3339),
			UptimeSec:    int64(time.Since(inst.startedAt).Seconds()),
			RestartCount: inst.restartCount,
			LastError:    inst.lastError,
			RSSBytes:     readProcessRSSBytes(pid),
			ControlAddr:  inst.controlAddr,
			BackendSocks: inst.backendSocks,
			OnDemand:     inst.onDemand,
		}
	}
	if fe != nil {
		return RuntimeInfo{
			NodeID:   nodeID,
			State:    StateSleeping,
			OnDemand: true,
		}
	}
	if inst != nil {
		return RuntimeInfo{
			NodeID:       nodeID,
			State:        inst.state,
			RestartCount: inst.restartCount,
			LastError:    inst.lastError,
		}
	}
	return RuntimeInfo{NodeID: nodeID, State: StateStopped}
}

// AllRuntimes returns snapshots for all known nodes.
func (m *Manager) AllRuntimes() map[int64]RuntimeInfo {
	m.mu.RLock()
	ids := make(map[int64]bool, len(m.instances)+len(m.frontends))
	for id := range m.instances {
		ids[id] = true
	}
	for id := range m.frontends {
		ids[id] = true
	}
	m.mu.RUnlock()
	out := make(map[int64]RuntimeInfo, len(ids))
	for id := range ids {
		out[id] = m.Runtime(id)
	}
	return out
}

// RunningCount returns how many Yamabiko child processes are currently running.
func (m *Manager) RunningCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	count := 0
	for _, inst := range m.instances {
		if inst.state == StateRunning || inst.state == StateStarting {
			count++
		}
	}
	return count
}

// SyncSocksAccessToRunning hot-updates [socks] / [socks-keys] on running direct instances
// (picked up within 2s by Yamabiko watchSocksAccess) and updates gateway frontends immediately.
func (m *Manager) SyncSocksAccessToRunning() error {
	s, err := m.db.LoadSettings()
	if err != nil {
		return err
	}
	s.Normalize()

	m.mu.RLock()
	hasTLS := m.tlsCfg != nil
	m.mu.RUnlock()
	if s.TLSEnabled != hasTLS {
		if _, err := m.SyncTLSConfig(s); err != nil {
			return err
		}
	}

	acc, err := m.BuildAccessConfig(s)
	if err != nil {
		return err
	}

	m.mu.RLock()
	tlsCfg := m.tlsCfg
	frontends := make([]*OnDemandProxy, 0, len(m.frontends))
	for _, fe := range m.frontends {
		frontends = append(frontends, fe)
	}
	running := make([]*managedInstance, 0, len(m.instances))
	for _, inst := range m.instances {
		if !inst.onDemand && inst.state == StateRunning && m.frontends[inst.nodeID] == nil {
			running = append(running, inst)
		}
	}
	m.mu.RUnlock()

	for _, fe := range frontends {
		fe.SetAccess(acc)
		fe.SetTLSConfig(tlsCfg)
	}
	for _, inst := range running {
		n, err := m.db.GetNode(inst.nodeID)
		if err != nil {
			continue
		}
		opts := engine.RenderOptions{
			SocksListen: inst.socksListen,
			ControlAddr: inst.controlAddr,
			Access:      acc,
			IncludeLAN:  s.LANEnabled,
		}
		tomlContent, err := engine.RenderYamabikoTOML(n, opts)
		if err != nil {
			continue
		}
		if err := engine.WriteFileAtomic(inst.configPath, []byte(tomlContent)); err != nil {
			m.logNode(inst.nodeID, "warn", fmt.Sprintf("热更新 SOCKS 访问规则失败: %v", err))
		}
	}
	return nil
}

// ResolveLocalProbeAddr returns a loopback non-TLS SOCKS5 address for probing or speedtests.
// If the node is sleeping behind an on-demand/gateway frontend, it wakes the backend first.
func (m *Manager) ResolveLocalProbeAddr(ctx context.Context, nodeID int64) (string, error) {
	m.mu.RLock()
	inst := m.instances[nodeID]
	fe := m.frontends[nodeID]
	m.mu.RUnlock()

	if inst != nil && inst.state == StateRunning && inst.backendSocks != "" {
		return socksDialAddr(inst.backendSocks), nil
	}
	if fe != nil {
		return m.startOnDemandBackend(ctx, nodeID)
	}
	n, err := m.db.GetNode(nodeID)
	if err != nil {
		return "", err
	}
	if inst != nil && inst.state == StateRunning {
		return fmt.Sprintf("127.0.0.1:%d", n.SocksPort), nil
	}
	return "", errors.New("节点未运行")
}

func (m *Manager) reaperLoop() {
	defer m.wg.Done()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-tick.C:
			s, err := m.db.LoadSettings()
			if err != nil || s.StartupMode != config.StartupOnDemand {
				continue
			}
			idleLimit := time.Duration(s.IdleTimeoutSec) * time.Second
			m.mu.RLock()
			var toStop []int64
			for id, fe := range m.frontends {
				inst := m.instances[id]
				if inst != nil && inst.onDemand && inst.state == StateRunning {
					if fe.ActiveConns() == 0 && time.Since(fe.LastActive()) >= idleLimit {
						toStop = append(toStop, id)
					}
				}
			}
			m.mu.RUnlock()
			for _, id := range toStop {
				m.logNode(id, "info", fmt.Sprintf("节点空闲超过 %ds，按需自动回收", s.IdleTimeoutSec))
				_ = m.stopInstance(id)
			}
		}
	}
}

// Shutdown cleanly terminates all frontends and Yamabiko subprocesses.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	m.shutting = true
	m.mu.Unlock()
	m.cancel()
	m.closeAllFrontends()

	m.mu.RLock()
	ids := make([]int64, 0, len(m.instances))
	for id := range m.instances {
		ids = append(ids, id)
	}
	m.mu.RUnlock()

	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(nodeID int64) {
			defer wg.Done()
			_ = m.StopNode(nodeID)
		}(id)
	}
	wg.Wait()
	m.wg.Wait()
}

func (m *Manager) logNode(nodeID int64, level, msg string) {
	secrets, _ := m.db.ListAllSecrets()
	safe := auth.Redact(msg, secrets)
	m.logs.Append(nodeID, fmt.Sprintf("node-%d", nodeID), level, safe)
	m.mu.RLock()
	fn := m.onEvent
	m.mu.RUnlock()
	if fn != nil {
		fn(level, "process", nodeID, safe)
	}
}

func (m *Manager) logSystem(level string, nodeID int64, msg string) {
	m.logNode(nodeID, level, msg)
}

func (m *Manager) emitChange(nodeID int64) {
	m.mu.RLock()
	fn := m.onChange
	m.mu.RUnlock()
	if fn != nil {
		fn(nodeID, m.Runtime(nodeID))
	}
}

func filteredEnv(env []string, dropKey string) []string {
	prefix := dropKey + "="
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// TotalRSSBytes returns the summed RSS memory of Manager and all running Yamabiko processes.
func (m *Manager) TotalRSSBytes() uint64 {
	total := readProcessRSSBytes(os.Getpid())
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, inst := range m.instances {
		if inst.state == StateRunning && inst.cmd != nil && inst.cmd.Process != nil {
			total += readProcessRSSBytes(inst.cmd.Process.Pid)
		}
	}
	return total
}
