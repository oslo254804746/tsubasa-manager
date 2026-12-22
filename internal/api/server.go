package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/oslo254804746/tsubasa-manager/internal/auth"
	"github.com/oslo254804746/tsubasa-manager/internal/config"
	"github.com/oslo254804746/tsubasa-manager/internal/engine"
	"github.com/oslo254804746/tsubasa-manager/internal/exporter"
	"github.com/oslo254804746/tsubasa-manager/internal/monitor"
	"github.com/oslo254804746/tsubasa-manager/internal/node"
	"github.com/oslo254804746/tsubasa-manager/internal/port"
	"github.com/oslo254804746/tsubasa-manager/internal/process"
	"github.com/oslo254804746/tsubasa-manager/internal/storage"
	"github.com/oslo254804746/tsubasa-manager/internal/subscription"
	"github.com/oslo254804746/tsubasa-manager/internal/updater"
	"github.com/oslo254804746/tsubasa-manager/internal/webembed"
	qrcode "github.com/skip2/go-qrcode"
)

// Server coordinates the Web Admin HTTP server and the independent Subscription HTTP server.
type Server struct {
	version string
	paths   config.Paths
	db      *storage.DB
	auth    *auth.Manager
	ports   *port.Allocator
	proc    *process.Manager
	logs    *process.LogStore
	subs    *subscription.Manager
	mon     *monitor.Monitor
	upd     *updater.Updater
	hub     *Hub

	mu         sync.Mutex
	webSrv     *http.Server
	subSrv     *http.Server
	subListen  string
	webListen  string
}

// NewServer wires together all domain services and HTTP servers.
func NewServer(version string, paths config.Paths, db *storage.DB, am *auth.Manager, pa *port.Allocator, pm *process.Manager, logs *process.LogStore, sm *subscription.Manager, mon *monitor.Monitor, upd *updater.Updater) *Server {
	s := &Server{
		version: version,
		paths:   paths,
		db:      db,
		auth:    am,
		ports:   pa,
		proc:    pm,
		logs:    logs,
		subs:    sm,
		mon:     mon,
		upd:     upd,
		hub:     NewHub(),
	}
	logs.SetPublisher(func(e process.LogEntry) {
		s.hub.Broadcast("log", e)
	})
	pm.SetCallbacks(func(nodeID int64, info process.RuntimeInfo) {
		s.hub.Broadcast("node_state", info)
	}, func(level, source string, nodeID int64, msg string) {
		if ev, err := db.AddEvent(level, source, nodeID, msg); err == nil {
			s.hub.Broadcast("event", ev)
		}
	})
	sm.SetCallbacks(func(level, source string, nodeID int64, msg string) {
		if ev, err := db.AddEvent(level, source, nodeID, msg); err == nil {
			s.hub.Broadcast("event", ev)
		}
	}, func() {
		if cfg, err := db.LoadSettings(); err == nil && cfg.StartupMode == config.StartupOnDemand {
			_ = pm.ApplyStartupMode(cfg)
		}
	})
	mon.SetCallback(func(snap monitor.OverviewSnapshot) {
		s.hub.Broadcast("overview", snap)
	})
	return s
}

// Start binds and starts both the admin server and the subscription server.
func (s *Server) Start(webOverride, subOverride string) (webAddr, subAddr string, err error) {
	cfg, err := s.db.LoadSettings()
	if err != nil {
		return "", "", err
	}
	webListen := cfg.WebListen
	if webOverride != "" {
		webListen = webOverride
	}
	subListen := cfg.EffectiveSubListen()
	if subOverride != "" {
		subListen = subOverride
	}

	wln, err := net.Listen("tcp", webListen)
	if err != nil {
		return "", "", fmt.Errorf("监听 Web 管理端口 %s 失败: %w", webListen, err)
	}
	webSrv := &http.Server{
		Handler:           s.buildAdminRouter(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      0, // allow SSE streams
		IdleTimeout:       60 * time.Second,
	}
	go func() { _ = webSrv.Serve(wln) }()

	sln, err := net.Listen("tcp", subListen)
	if err != nil {
		_ = webSrv.Close()
		return "", "", fmt.Errorf("监听订阅服务端口 %s 失败: %w", subListen, err)
	}
	subSrv := &http.Server{
		Handler:           s.buildSubRouter(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go func() { _ = subSrv.Serve(sln) }()

	s.mu.Lock()
	s.webSrv = webSrv
	s.subSrv = subSrv
	s.webListen = wln.Addr().String()
	s.subListen = sln.Addr().String()
	s.mu.Unlock()
	return wln.Addr().String(), sln.Addr().String(), nil
}

// RestartSubListener rebinds the subscription server when LAN mode or sub_listen changes.
func (s *Server) RestartSubListener(listenAddr string) error {
	sln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return fmt.Errorf("重新绑定订阅端口 %s 失败: %w", listenAddr, err)
	}
	newSrv := &http.Server{
		Handler:           s.buildSubRouter(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go func() { _ = newSrv.Serve(sln) }()

	s.mu.Lock()
	old := s.subSrv
	s.subSrv = newSrv
	s.subListen = sln.Addr().String()
	s.mu.Unlock()

	if old != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = old.Shutdown(ctx)
		cancel()
	}
	return nil
}

// Shutdown gracefully stops both HTTP servers.
func (s *Server) Shutdown(ctx context.Context) {
	s.mu.Lock()
	w := s.webSrv
	sb := s.subSrv
	s.mu.Unlock()
	if w != nil {
		_ = w.Shutdown(ctx)
	}
	if sb != nil {
		_ = sb.Shutdown(ctx)
	}
}

func (s *Server) buildAdminRouter() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(securityHeaders)

	r.Route("/api/v1", func(ar chi.Router) {
		// Public endpoints
		ar.Get("/health", s.handleHealth)
		ar.Get("/auth/status", s.handleAuthStatus)
		ar.Post("/auth/setup", s.handleAuthSetup)
		ar.Post("/auth/login", s.handleAuthLogin)

		// Admin-authenticated endpoints (subscription tokens CANNOT authorize here)
		ar.Group(func(pr chi.Router) {
			pr.Use(s.requireAdmin)

			pr.Post("/auth/logout", s.handleAuthLogout)
			pr.Put("/auth/password", s.handleChangePassword)

			pr.Get("/overview", s.handleOverview)
			pr.Get("/telemetry/history", s.handleTelemetryHistory)
			pr.Get("/events", s.handleSSE)

			pr.Get("/nodes", s.handleListNodes)
			pr.Post("/nodes", s.handleCreateNode)
			pr.Post("/nodes/import", s.handleImportNodes)
			pr.Post("/nodes/batch", s.handleBatchNodes)
			pr.Get("/nodes/{id}", s.handleGetNode)
			pr.Put("/nodes/{id}", s.handleUpdateNode)
			pr.Delete("/nodes/{id}", s.handleDeleteNode)
			pr.Post("/nodes/{id}/duplicate", s.handleDuplicateNode)
			pr.Post("/nodes/{id}/start", s.handleStartNode)
			pr.Post("/nodes/{id}/stop", s.handleStopNode)
			pr.Post("/nodes/{id}/restart", s.handleRestartNode)
			pr.Post("/nodes/{id}/test", s.handleTestNode)
			pr.Post("/nodes/{id}/speedtest", s.handleSpeedtestNode)
			pr.Get("/nodes/{id}/toml", s.handleNodeTOML)
			pr.Get("/nodes/{id}/share", s.handleNodeShare)
			pr.Get("/nodes/{id}/logs", s.handleNodeLogs)

			pr.Get("/subscriptions", s.handleListSubs)
			pr.Post("/subscriptions", s.handleCreateSub)
			pr.Post("/subscriptions/refresh-all", s.handleRefreshAllSubs)
			pr.Put("/subscriptions/{id}", s.handleUpdateSub)
			pr.Delete("/subscriptions/{id}", s.handleDeleteSub)
			pr.Post("/subscriptions/{id}/refresh", s.handleRefreshSub)
			pr.Get("/subscriptions/{id}/history", s.handleSubHistory)

			pr.Get("/export/preview", s.handleExportPreview)
			pr.Get("/export/qr", s.handleExportQR)

			pr.Get("/devices", s.handleListDevices)
			pr.Post("/devices", s.handleCreateDevice)
			pr.Put("/devices/{id}", s.handleUpdateDevice)
			pr.Delete("/devices/{id}", s.handleDeleteDevice)
			pr.Post("/devices/{id}/rotate", s.handleRotateDevice)
			pr.Get("/network/interfaces", s.handleLANInterfaces)

			pr.Get("/engine/status", s.handleEngineStatus)
			pr.Get("/engine/releases", s.handleEngineReleases)
			pr.Post("/engine/install", s.handleEngineInstall)
			pr.Post("/engine/activate", s.handleEngineActivate)
			pr.Post("/engine/import-local", s.handleEngineImportLocal)
			pr.Delete("/engine/versions/{version}", s.handleEngineDeleteVersion)

			pr.Get("/logs", s.handleGetLogs)
			pr.Delete("/logs", s.handleClearLogs)
			pr.Get("/logs/download", s.handleDownloadLogs)

			pr.Get("/settings", s.handleGetSettings)
			pr.Put("/settings", s.handleUpdateSettings)
			pr.Post("/settings/rotate-sub-token", s.handleRotateSubToken)
		})
	})

	// Serve embedded Vue 3 SPA
	distFS, err := webembed.DistFS()
	if err == nil {
		fileServer := http.FileServer(http.FS(distFS))
		r.NotFound(func(w http.ResponseWriter, req *http.Request) {
			if strings.HasPrefix(req.URL.Path, "/api/") {
				writeError(w, http.StatusNotFound, "接口不存在")
				return
			}
			clean := strings.TrimPrefix(path.Clean("/"+req.URL.Path), "/")
			if clean == "" || clean == "." {
				clean = "index.html"
			}
			if _, statErr := fs.Stat(distFS, clean); statErr != nil {
				// SPA fallback
				indexBytes, rerr := fs.ReadFile(distFS, "index.html")
				if rerr != nil {
					http.NotFound(w, req)
					return
				}
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = w.Write(indexBytes)
				return
			}
			fileServer.ServeHTTP(w, req)
		})
	}
	return r
}

func (s *Server) buildSubRouter() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(securityHeaders)

	r.Get("/sub/clash", s.handleSubExport("clash"))
	r.Get("/sub/mihomo", s.handleSubExport("mihomo"))
	r.Get("/sub/provider", s.handleSubExport("provider"))
	r.Get("/sub/verge.js", s.handleSubExport("verge"))
	r.Get("/sub/v2ray", s.handleSubExport("v2ray"))
	r.Get("/sub/singbox", s.handleSubExport("singbox"))
	return r
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.auth.AuthenticateAdmin(r) {
			writeError(w, http.StatusUnauthorized, "未登录或会话已过期")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// --- Helpers ---

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4<<20))
	return dec.Decode(dst)
}

func parseID(r *http.Request) (int64, error) {
	return strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
}

func (s *Server) safeErr(err error) string {
	if err == nil {
		return ""
	}
	secrets, _ := s.db.ListAllSecrets()
	return auth.Redact(err.Error(), secrets)
}

// --- Auth & Health ---

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	engPath, engVer := s.proc.ActiveEngine()
	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ok",
		"version":        s.version,
		"engine_ready":   engPath != "",
		"engine_version": engVer,
		"os":             runtime.GOOS,
		"arch":           runtime.GOARCH,
	})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	initDone, _ := s.auth.IsInitialized()
	authed := s.auth.AuthenticateAdmin(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"initialized":   initDone,
		"authenticated": authed,
	})
}

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	if err := s.auth.SetupPassword(body.Password); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	tok, exp, err := s.auth.Login(body.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	auth.SetSessionCookie(w, tok, exp)
	_, _ = s.db.AddEvent("info", "auth", 0, "已初始化管理员密码并登录")
	writeJSON(w, http.StatusOK, map[string]any{"token": tok, "expires_at": exp.Format(time.RFC3339)})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	tok, exp, err := s.auth.Login(body.Password)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	auth.SetSessionCookie(w, tok, exp)
	writeJSON(w, http.StatusOK, map[string]any{"token": tok, "expires_at": exp.Format(time.RFC3339)})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	tok := auth.ExtractSessionToken(r)
	s.auth.Logout(tok)
	auth.ClearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	if err := s.auth.ChangePassword(body.CurrentPassword, body.NewPassword); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	_, _ = s.db.AddEvent("info", "auth", 0, "管理员密码已更新")
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// --- Overview, History & SSE ---

func (s *Server) handleOverview(w http.ResponseWriter, _ *http.Request) {
	snap := s.mon.Snapshot()
	events, _ := s.db.ListEvents(20)
	runtimes := s.proc.AllRuntimes()
	engPath, engVer := s.proc.ActiveEngine()
	writeJSON(w, http.StatusOK, map[string]any{
		"snapshot":       snap,
		"events":         events,
		"runtimes":       runtimes,
		"engine_ready":   engPath != "",
		"engine_version": engVer,
	})
}

func (s *Server) handleTelemetryHistory(w http.ResponseWriter, r *http.Request) {
	nodeID, _ := strconv.ParseInt(r.URL.Query().Get("node_id"), 10, 64)
	minutes, _ := strconv.Atoi(r.URL.Query().Get("minutes"))
	if minutes <= 0 || minutes > 10080 {
		minutes = 60
	}
	since := time.Now().Add(-time.Duration(minutes) * time.Minute).Unix()
	samples, err := s.db.QueryTrafficSamples(nodeID, since, 720)
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	writeJSON(w, http.StatusOK, samples)
}

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch := s.hub.Subscribe()
	defer s.hub.Unsubscribe(ch)

	// Send initial snapshot immediately
	if b, err := json.Marshal(s.mon.Snapshot()); err == nil {
		_, _ = fmt.Fprintf(w, "event: overview\ndata: %s\n\n", b)
		flusher.Flush()
	}

	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-ch:
			_, _ = w.Write(msg)
			flusher.Flush()
		case <-ping.C:
			_, _ = w.Write([]byte(": ping\n\n"))
			flusher.Flush()
		}
	}
}

// --- Nodes ---

type nodeView struct {
	node.Node
	Runtime   process.RuntimeInfo   `json:"runtime"`
	Telemetry *monitor.NodeTelemetry `json:"telemetry,omitempty"`
}

func (s *Server) toNodeView(n node.Node) nodeView {
	nv := nodeView{
		Node:    n.Redacted(),
		Runtime: s.proc.Runtime(n.ID),
	}
	if t, ok := s.mon.NodeStats(n.ID); ok {
		cp := t
		nv.Telemetry = &cp
	}
	return nv
}

func (s *Server) handleListNodes(w http.ResponseWriter, _ *http.Request) {
	list, err := s.db.ListNodes()
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	out := make([]nodeView, 0, len(list))
	for _, n := range list {
		out = append(out, s.toNodeView(n))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetNode(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的节点 ID")
		return
	}
	n, err := s.db.GetNode(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "节点不存在")
		return
	}
	writeJSON(w, http.StatusOK, s.toNodeView(n))
}

func (s *Server) handleCreateNode(w http.ResponseWriter, r *http.Request) {
	var in node.Node
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	in.ApplyDefaults()
	if strings.TrimSpace(in.Name) == "" {
		in.Name = fmt.Sprintf("%s:%d", in.ServerHost, in.ServerPort)
	}
	if in.Region == "" {
		in.Region = node.InferRegion(in.Name)
	}
	in.CustomName = true
	in.SourceKey = node.ComputeSourceKey(in)
	if err := engine.ValidateNodeForYamabiko(in); err != nil && in.Via == "" {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg, err := s.db.LoadSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	sp, cp, err := s.ports.AllocatePair(cfg)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	in.SocksPort = sp
	in.ControlPort = cp
	created, err := s.db.CreateNode(in)
	s.ports.Release(sp, cp)
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	if cfg.StartupMode == config.StartupOnDemand && created.Enabled && created.Via == "" {
		_ = s.proc.ApplyStartupMode(cfg)
	}
	_, _ = s.db.AddEvent("info", "node", created.ID, fmt.Sprintf("新增节点 %s (SOCKS:%d)", created.Name, created.SocksPort))
	writeJSON(w, http.StatusCreated, s.toNodeView(created))
}

func (s *Server) handleUpdateNode(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的节点 ID")
		return
	}
	existing, err := s.db.GetNode(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "节点不存在")
		return
	}
	var in node.Node
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	in.ID = id
	// Preserve existing secrets & ports if omitted by client
	if in.Password == "" {
		in.Password = existing.Password
	}
	if in.Via == "" && existing.Via != "" && !in.HasVia {
		// Explicit clear if HasVia sent false; keep if Password empty alone
		in.Via = ""
	} else if in.Via == "" && existing.Via != "" {
		in.Via = existing.Via
	}
	if in.SocksPort <= 0 {
		in.SocksPort = existing.SocksPort
	}
	if in.ControlPort <= 0 {
		in.ControlPort = existing.ControlPort
	}
	if in.Name != existing.Name {
		in.CustomName = true
	} else {
		in.CustomName = existing.CustomName
	}
	in.SubscriptionID = existing.SubscriptionID
	in.SourceKey = node.ComputeSourceKey(in)
	in.ImportWarnings = existing.ImportWarnings
	in.ApplyDefaults()
	if in.Region == "" {
		in.Region = node.InferRegion(in.Name)
	}
	if err := engine.ValidateNodeForYamabiko(in); err != nil && in.Via == "" {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := s.db.UpdateNode(in)
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	// If currently running, restart to apply updated TOML/env cleanly
	if rt := s.proc.Runtime(id); rt.State == process.StateRunning {
		go func() {
			_ = s.proc.RestartNode(id)
		}()
	}
	writeJSON(w, http.StatusOK, s.toNodeView(updated))
}

func (s *Server) handleDeleteNode(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的节点 ID")
		return
	}
	n, err := s.db.GetNode(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "节点不存在")
		return
	}
	s.proc.RemoveNode(id)
	if err := s.db.DeleteNode(id); err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	_, _ = s.db.AddEvent("info", "node", id, fmt.Sprintf("删除节点 %s 并回收端口 %d", n.Name, n.SocksPort))
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleDuplicateNode(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的节点 ID")
		return
	}
	src, err := s.db.GetNode(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "节点不存在")
		return
	}
	cfg, _ := s.db.LoadSettings()
	sp, cp, err := s.ports.AllocatePair(cfg)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	src.ID = 0
	src.Name = src.Name + " (副本)"
	src.CustomName = true
	src.SubscriptionID = nil
	src.SocksPort = sp
	src.ControlPort = cp
	src.SourceKey = node.ComputeSourceKey(src)
	created, err := s.db.CreateNode(src)
	s.ports.Release(sp, cp)
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	writeJSON(w, http.StatusCreated, s.toNodeView(created))
}

func (s *Server) handleImportNodes(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Content   string `json:"content"`
		GroupName string `json:"group_name"`
		Preview   bool   `json:"preview"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	parsed, warnings, err := node.ParseBatch(body.Content)
	if err != nil {
		writeError(w, http.StatusBadRequest, s.safeErr(err))
		return
	}
	if body.Preview {
		previews := make([]node.ParsedNode, 0, len(parsed))
		for _, pn := range parsed {
			previews = append(previews, node.ParsedNode{
				Node:     pn.Node.Redacted(),
				Warnings: pn.Warnings,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"nodes":    previews,
			"warnings": warnings,
			"count":    len(previews),
		})
		return
	}

	cfg, err := s.db.LoadSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	created := make([]nodeView, 0, len(parsed))
	for _, pn := range parsed {
		sp, cp, err := s.ports.AllocatePair(cfg)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("节点 %s 端口分配失败: %v", pn.Node.Name, err))
			continue
		}
		n := pn.Node
		if strings.TrimSpace(body.GroupName) != "" {
			n.GroupName = strings.TrimSpace(body.GroupName)
		}
		n.SocksPort = sp
		n.ControlPort = cp
		c, err := s.db.CreateNode(n)
		s.ports.Release(sp, cp)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("保存节点 %s 失败: %v", n.Name, s.safeErr(err)))
			continue
		}
		created = append(created, s.toNodeView(c))
	}
	if cfg.StartupMode == config.StartupOnDemand {
		_ = s.proc.ApplyStartupMode(cfg)
	}
	_, _ = s.db.AddEvent("info", "node", 0, fmt.Sprintf("批量导入完成，成功 %d 个节点", len(created)))
	writeJSON(w, http.StatusCreated, map[string]any{
		"nodes":    created,
		"warnings": warnings,
		"count":    len(created),
	})
}

func (s *Server) handleBatchNodes(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs    []int64 `json:"ids"`
		Action string  `json:"action"` // start | stop | restart | delete | enable | disable
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	results := make(map[int64]string)
	for _, id := range body.IDs {
		switch body.Action {
		case "start":
			if err := s.proc.StartNode(id); err != nil {
				results[id] = s.safeErr(err)
			} else {
				results[id] = "ok"
			}
		case "stop":
			if err := s.proc.StopNode(id); err != nil {
				results[id] = s.safeErr(err)
			} else {
				results[id] = "ok"
			}
		case "restart":
			if err := s.proc.RestartNode(id); err != nil {
				results[id] = s.safeErr(err)
			} else {
				results[id] = "ok"
			}
		case "delete":
			s.proc.RemoveNode(id)
			if err := s.db.DeleteNode(id); err != nil {
				results[id] = s.safeErr(err)
			} else {
				results[id] = "ok"
			}
		case "enable", "disable":
			if n, err := s.db.GetNode(id); err == nil {
				n.Enabled = body.Action == "enable"
				_, _ = s.db.UpdateNode(n)
				if !n.Enabled {
					_ = s.proc.StopNode(id)
				}
				results[id] = "ok"
			} else {
				results[id] = "not found"
			}
		default:
			writeError(w, http.StatusBadRequest, "不支持的批量操作: "+body.Action)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (s *Server) handleStartNode(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的节点 ID")
		return
	}
	if err := s.proc.StartNode(id); err != nil {
		writeError(w, http.StatusBadRequest, s.safeErr(err))
		return
	}
	writeJSON(w, http.StatusOK, s.proc.Runtime(id))
}

func (s *Server) handleStopNode(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的节点 ID")
		return
	}
	if err := s.proc.StopNode(id); err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	writeJSON(w, http.StatusOK, s.proc.Runtime(id))
}

func (s *Server) handleRestartNode(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的节点 ID")
		return
	}
	if err := s.proc.RestartNode(id); err != nil {
		writeError(w, http.StatusBadRequest, s.safeErr(err))
		return
	}
	writeJSON(w, http.StatusOK, s.proc.Runtime(id))
}

func (s *Server) handleTestNode(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的节点 ID")
		return
	}
	n, err := s.db.GetNode(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "节点不存在")
		return
	}
	cfg, _ := s.db.LoadSettings()
	var body struct {
		ProbeURL  string `json:"probe_url"`
		UDPTarget string `json:"udp_target"`
		UDPMode   string `json:"udp_mode"` // dns | echo
	}
	_ = decodeJSON(r, &body)
	probeURL := strings.TrimSpace(body.ProbeURL)
	if probeURL == "" {
		probeURL = cfg.ProbeURL
	}
	udpTarget := strings.TrimSpace(body.UDPTarget)
	if udpTarget == "" {
		udpTarget = cfg.UDPProbeTarget
	}
	udpMode := strings.TrimSpace(body.UDPMode)
	if udpMode == "" {
		udpMode = "dns"
	}

	proxyAddr := fmt.Sprintf("127.0.0.1:%d", n.SocksPort)
	res := monitor.ProbeResult{NodeID: id, TestedAt: time.Now().UTC().Format(time.RFC3339)}
	tcpRTT, tcpErr := monitor.TestNodeTCP(r.Context(), proxyAddr, monitor.ProxyAuth{}, probeURL)
	res.TCPRTTMs = tcpRTT
	if tcpErr == nil {
		res.TCPOK = true
	} else {
		res.TCPError = s.safeErr(tcpErr)
	}
	udpRTT, udpErr := monitor.TestNodeUDP(r.Context(), proxyAddr, monitor.ProxyAuth{}, udpTarget, udpMode)
	res.UDPRTTMs = udpRTT
	if udpErr == nil {
		res.UDPOK = true
	} else {
		res.UDPError = s.safeErr(udpErr)
	}
	_ = s.db.UpdateNodeProbe(id, &res.TCPOK, res.TCPRTTMs, &res.UDPOK, res.UDPRTTMs, nil)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSpeedtestNode(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的节点 ID")
		return
	}
	n, err := s.db.GetNode(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "节点不存在")
		return
	}
	cfg, _ := s.db.LoadSettings()
	var body struct {
		SpeedURL string `json:"speed_url"`
	}
	_ = decodeJSON(r, &body)
	speedURL := strings.TrimSpace(body.SpeedURL)
	if speedURL == "" {
		speedURL = cfg.SpeedtestURL
	}
	proxyAddr := fmt.Sprintf("127.0.0.1:%d", n.SocksPort)
	mbps, err := monitor.TestNodeSpeed(r.Context(), proxyAddr, monitor.ProxyAuth{}, speedURL)
	if err != nil {
		writeError(w, http.StatusBadGateway, s.safeErr(err))
		return
	}
	_ = s.db.UpdateNodeProbe(id, nil, 0, nil, 0, &mbps)
	writeJSON(w, http.StatusOK, map[string]any{
		"node_id":       id,
		"download_mbps": mbps,
		"tested_at":     time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleNodeTOML(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的节点 ID")
		return
	}
	n, err := s.db.GetNode(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "节点不存在")
		return
	}
	cfg, _ := s.db.LoadSettings()
	acc, _ := s.proc.BuildAccessConfig(cfg)
	opts := engine.RenderOptions{
		SocksListen: fmt.Sprintf("%s:%d", cfg.EffectiveSocksBindHost(), n.SocksPort),
		ControlAddr: fmt.Sprintf("127.0.0.1:%d", n.ControlPort),
		Access:      acc,
		IncludeLAN:  cfg.LANEnabled,
	}
	text, err := engine.RenderYamabikoTOML(n, opts)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"toml": text})
}

func (s *Server) handleNodeShare(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的节点 ID")
		return
	}
	n, err := s.db.GetNode(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "节点不存在")
		return
	}
	uri := node.EncodeURI(n)
	if r.URL.Query().Get("qr") == "1" {
		png, err := qrcode.Encode(uri, qrcode.Medium, 256)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(png)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"uri": uri, "name": n.Name})
}

func (s *Server) handleNodeLogs(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的节点 ID")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 200
	}
	writeJSON(w, http.StatusOK, s.logs.Query(id, limit))
}

// --- Subscriptions (Upstream) ---

func (s *Server) handleListSubs(w http.ResponseWriter, _ *http.Request) {
	subs, err := s.db.ListSubscriptions()
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	writeJSON(w, http.StatusOK, subs)
}

func (s *Server) handleCreateSub(w http.ResponseWriter, r *http.Request) {
	var in storage.Subscription
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	if strings.TrimSpace(in.Name) == "" || strings.TrimSpace(in.URL) == "" {
		writeError(w, http.StatusBadRequest, "订阅名称和地址不能为空")
		return
	}
	if !strings.HasPrefix(in.URL, "http://") && !strings.HasPrefix(in.URL, "https://") {
		writeError(w, http.StatusBadRequest, "订阅地址必须以 http:// 或 https:// 开头")
		return
	}
	created, err := s.db.CreateSubscription(in)
	if err != nil {
		writeError(w, http.StatusConflict, s.safeErr(err))
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateSub(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的订阅 ID")
		return
	}
	var in storage.Subscription
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	in.ID = id
	updated, err := s.db.UpdateSubscription(in)
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteSub(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的订阅 ID")
		return
	}
	if err := s.db.DeleteSubscription(id); err != nil {
		writeError(w, http.StatusNotFound, "订阅不存在")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleRefreshSub(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的订阅 ID")
		return
	}
	res, err := s.subs.Refresh(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, res)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRefreshAllSubs(w http.ResponseWriter, r *http.Request) {
	list, err := s.db.ListSubscriptions()
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	results := make([]subscription.RefreshResult, 0, len(list))
	for _, sub := range list {
		if !sub.Enabled {
			continue
		}
		res, _ := s.subs.Refresh(r.Context(), sub.ID)
		results = append(results, res)
	}
	writeJSON(w, http.StatusOK, results)
}

func (s *Server) handleSubHistory(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的订阅 ID")
		return
	}
	hist, err := s.db.ListSubscriptionHistory(id, 50)
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	writeJSON(w, http.StatusOK, hist)
}

// --- Distribution & Export ---

func (s *Server) buildExportOptions(r *http.Request, cfg config.Settings, mode, token string, dev *storage.Device) exporter.Options {
	host := cfg.EffectivePublishHost(mode)
	_, subPort, err := net.SplitHostPort(cfg.EffectiveSubListen())
	if err != nil {
		subPort = "18081"
	}
	baseURL := fmt.Sprintf("http://%s:%s", host, subPort)
	opts := exporter.Options{
		ServerHost:   host,
		ProviderURL:  fmt.Sprintf("%s/sub/provider?token=%s", baseURL, token),
		TargetGroup:  r.URL.Query().Get("group"),
		ProviderName: r.URL.Query().Get("provider"),
		InlineMode:   r.URL.Query().Get("inline") == "1",
	}
	if dev != nil && strings.EqualFold(mode, "lan") {
		opts.AuthUser = dev.Name
		opts.AuthPassword = dev.SocksKey
	} else if dev != nil && cfg.LANEnabled {
		opts.AuthUser = dev.Name
		opts.AuthPassword = dev.SocksKey
	}
	return opts
}

func (s *Server) renderFormat(format string, nodes []node.Node, opts exporter.Options) (content, contentType string, err error) {
	switch format {
	case "clash":
		content, err = exporter.ExportClash(nodes, opts)
		contentType = "text/yaml; charset=utf-8"
	case "mihomo":
		content, err = exporter.ExportMihomo(nodes, opts)
		contentType = "text/yaml; charset=utf-8"
	case "provider":
		content, err = exporter.ExportProvider(nodes, opts)
		contentType = "text/yaml; charset=utf-8"
	case "provider-snippet":
		content = exporter.ExportProviderSnippet(nodes, opts)
		contentType = "text/yaml; charset=utf-8"
	case "verge":
		content = exporter.ExportVergeJS(nodes, opts)
		contentType = "application/javascript; charset=utf-8"
	case "v2ray":
		content = exporter.ExportV2Ray(nodes, opts)
		contentType = "text/plain; charset=utf-8"
	case "singbox":
		content, err = exporter.ExportSingBox(nodes, opts)
		contentType = "application/json; charset=utf-8"
	default:
		err = fmt.Errorf("未知格式: %s", format)
	}
	return content, contentType, err
}

func (s *Server) handleExportPreview(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.db.LoadSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	nodes, err := s.db.ListNodes()
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "clash"
	}
	mode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("mode")))
	if mode == "" {
		if cfg.LANEnabled {
			mode = "lan"
		} else {
			mode = "local"
		}
	}
	tok := cfg.GlobalSubToken
	var dev *storage.Device
	if devIDStr := r.URL.Query().Get("device_id"); devIDStr != "" {
		if did, err := strconv.ParseInt(devIDStr, 10, 64); err == nil && did > 0 {
			if d, derr := s.db.GetDevice(did); derr == nil && d.Enabled {
				dev = &d
				tok = d.SubToken
			}
		}
	}
	opts := s.buildExportOptions(r, cfg, mode, tok, dev)
	content, _, err := s.renderFormat(format, nodes, opts)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	_, subPort, _ := net.SplitHostPort(cfg.EffectiveSubListen())
	if subPort == "" {
		subPort = "18081"
	}
	pathMap := map[string]string{
		"clash":            "/sub/clash",
		"mihomo":           "/sub/mihomo",
		"provider":         "/sub/provider",
		"provider-snippet": "/sub/provider",
		"verge":            "/sub/verge.js",
		"v2ray":            "/sub/v2ray",
		"singbox":          "/sub/singbox",
	}
	subURL := fmt.Sprintf("http://%s:%s%s?token=%s", opts.ServerHost, subPort, pathMap[format], tok)
	if mode == "lan" {
		subURL += "&mode=lan"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"format":      format,
		"mode":        mode,
		"server_host": opts.ServerHost,
		"sub_url":     subURL,
		"content":     content,
		"snippet":     exporter.ExportProviderSnippet(nodes, opts),
	})
}

func (s *Server) handleExportQR(w http.ResponseWriter, r *http.Request) {
	targetURL := r.URL.Query().Get("url")
	if targetURL == "" {
		writeError(w, http.StatusBadRequest, "缺少 url 参数")
		return
	}
	png, err := qrcode.Encode(targetURL, qrcode.Medium, 256)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(png)
}

func (s *Server) handleSubExport(format string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := r.URL.Query().Get("token")
		scope, ok := s.auth.AuthenticateSubscription(tok)
		if !ok {
			writeError(w, http.StatusUnauthorized, "订阅 Token 无效或已被吊销")
			return
		}
		cfg, err := s.db.LoadSettings()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "读取配置失败")
			return
		}
		nodes, err := s.db.ListNodes()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "读取节点失败")
			return
		}
		mode := r.URL.Query().Get("mode")
		if mode == "" {
			if cfg.LANEnabled || scope.Device != nil {
				mode = "lan"
			} else {
				mode = "local"
			}
		}
		// Never expose credentials via unauthenticated loopback requests
		opts := s.buildExportOptions(r, cfg, mode, tok, scope.Device)
		if strings.EqualFold(mode, "lan") && scope.Device == nil {
			opts.AuthPassword = ""
		}
		content, ctype, err := s.renderFormat(format, nodes, opts)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		w.Header().Set("Content-Type", ctype)
		w.Header().Set("Profile-Update-Interval", "1")
		w.Header().Set("Subscription-Userinfo", "upload=0; download=0; total=0")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(content))
	}
}

// --- Devices & LAN ---

func (s *Server) handleListDevices(w http.ResponseWriter, _ *http.Request) {
	devs, err := s.db.ListDevices()
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	writeJSON(w, http.StatusOK, devs)
}

func (s *Server) handleCreateDevice(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		Note string `json:"note"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if !engine.ValidDeviceName(body.Name) {
		writeError(w, http.StatusBadRequest, "设备名仅支持字母、数字、- 和 _（1..64 位）")
		return
	}
	skey, err := engine.GenerateSocksKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	subTok, err := config.RandomHex(24)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	dev, err := s.db.CreateDevice(storage.Device{
		Name:     body.Name,
		SocksKey: skey,
		SubToken: subTok,
		Note:     body.Note,
		Enabled:  true,
	})
	if err != nil {
		writeError(w, http.StatusConflict, "创建设备失败（名称可能已存在）")
		return
	}
	_ = s.proc.SyncSocksAccessToRunning()
	_, _ = s.db.AddEvent("info", "device", 0, "创建授权设备 "+dev.Name+"（已同步热更新）")
	writeJSON(w, http.StatusCreated, dev)
}

func (s *Server) handleUpdateDevice(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的设备 ID")
		return
	}
	cur, err := s.db.GetDevice(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "设备不存在")
		return
	}
	var body struct {
		Note    *string `json:"note"`
		Enabled *bool   `json:"enabled"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	if body.Note != nil {
		cur.Note = *body.Note
	}
	if body.Enabled != nil {
		cur.Enabled = *body.Enabled
	}
	updated, err := s.db.UpdateDevice(cur)
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	_ = s.proc.SyncSocksAccessToRunning()
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleRotateDevice(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的设备 ID")
		return
	}
	cur, err := s.db.GetDevice(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "设备不存在")
		return
	}
	skey, err := engine.GenerateSocksKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	subTok, err := config.RandomHex(24)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	cur.SocksKey = skey
	cur.SubToken = subTok
	updated, err := s.db.UpdateDevice(cur)
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	_ = s.proc.SyncSocksAccessToRunning()
	_, _ = s.db.AddEvent("info", "device", 0, "轮换设备密钥: "+cur.Name)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteDevice(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "无效的设备 ID")
		return
	}
	dev, err := s.db.GetDevice(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "设备不存在")
		return
	}
	if err := s.db.DeleteDevice(id); err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	_ = s.proc.SyncSocksAccessToRunning()
	_, _ = s.db.AddEvent("info", "device", 0, "吊销并删除设备: "+dev.Name)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleLANInterfaces(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, config.ListLANInterfaces())
}

// --- Engine Management ---

func (s *Server) handleEngineStatus(w http.ResponseWriter, _ *http.Request) {
	versions, _ := s.db.ListEngineVersions()
	engPath, engVer := s.proc.ActiveEngine()
	writeJSON(w, http.StatusOK, map[string]any{
		"active_path":    engPath,
		"active_version": engVer,
		"os":             runtime.GOOS,
		"arch":           runtime.GOARCH,
		"versions":       versions,
		"detected_path":  engine.DetectSystemBinary(s.paths.Root, filepath.Dir(s.paths.Root)),
	})
}

func (s *Server) handleEngineReleases(w http.ResponseWriter, r *http.Request) {
	releases, err := s.upd.ListReleases(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, s.safeErr(err))
		return
	}
	writeJSON(w, http.StatusOK, releases)
}

func (s *Server) handleEngineInstall(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TagName  string `json:"tag_name"`
		Activate bool   `json:"activate"`
	}
	if err := decodeJSON(r, &body); err != nil || body.TagName == "" {
		writeError(w, http.StatusBadRequest, "请指定要安装的 tag_name")
		return
	}
	rec, err := s.upd.InstallRelease(r.Context(), body.TagName, body.Activate)
	if err != nil {
		writeError(w, http.StatusBadGateway, s.safeErr(err))
		return
	}
	if rec.Active {
		s.proc.SetActiveEngine(rec.Path, rec.Version)
	}
	_, _ = s.db.AddEvent("info", "engine", 0, fmt.Sprintf("已安装并校验官方 Yamabiko %s", rec.Version))
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleEngineActivate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Version string `json:"version"`
	}
	if err := decodeJSON(r, &body); err != nil || body.Version == "" {
		writeError(w, http.StatusBadRequest, "请指定要切换的版本")
		return
	}
	rec, err := s.upd.ActivateVersion(r.Context(), body.Version)
	if err != nil {
		writeError(w, http.StatusBadRequest, s.safeErr(err))
		return
	}
	s.proc.SetActiveEngine(rec.Path, rec.Version)
	_, _ = s.db.AddEvent("info", "engine", 0, fmt.Sprintf("已切换引擎版本至 %s", rec.Version))
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleEngineImportLocal(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path     string `json:"path"`
		Activate bool   `json:"activate"`
	}
	if err := decodeJSON(r, &body); err != nil || strings.TrimSpace(body.Path) == "" {
		writeError(w, http.StatusBadRequest, "请提供本地 Yamabiko 可执行文件路径")
		return
	}
	rec, err := s.upd.RegisterLocalBinary(r.Context(), body.Path, body.Activate)
	if err != nil {
		writeError(w, http.StatusBadRequest, s.safeErr(err))
		return
	}
	if rec.Active {
		s.proc.SetActiveEngine(rec.Path, rec.Version)
	}
	_, _ = s.db.AddEvent("info", "engine", 0, fmt.Sprintf("已导入本地 Yamabiko %s", rec.Version))
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleEngineDeleteVersion(w http.ResponseWriter, r *http.Request) {
	ver := chi.URLParam(r, "version")
	if err := s.db.DeleteEngineVersion(ver); err != nil {
		writeError(w, http.StatusBadRequest, s.safeErr(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// --- Logs ---

func (s *Server) handleGetLogs(w http.ResponseWriter, r *http.Request) {
	nodeID, _ := strconv.ParseInt(r.URL.Query().Get("node_id"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 300
	}
	writeJSON(w, http.StatusOK, s.logs.Query(nodeID, limit))
}

func (s *Server) handleClearLogs(w http.ResponseWriter, r *http.Request) {
	nodeID, _ := strconv.ParseInt(r.URL.Query().Get("node_id"), 10, 64)
	s.logs.Clear(nodeID)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleDownloadLogs(w http.ResponseWriter, r *http.Request) {
	nodeID, _ := strconv.ParseInt(r.URL.Query().Get("node_id"), 10, 64)
	data, err := s.logs.ReadRawFile(nodeID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	filename := "tsubasa-manager.log"
	if nodeID > 0 {
		filename = fmt.Sprintf("node-%d.log", nodeID)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	_, _ = w.Write(data)
}

// --- Settings ---

func (s *Server) handleGetSettings(w http.ResponseWriter, _ *http.Request) {
	cfg, err := s.db.LoadSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	engPath, engVer := s.proc.ActiveEngine()
	cfg.ActiveEnginePath = engPath
	cfg.ActiveEngineVersion = engVer
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	prev, err := s.db.LoadSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	var in config.Settings
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式无效")
		return
	}
	in.GlobalSubToken = prev.GlobalSubToken
	in.AdminPasswordHash = prev.AdminPasswordHash
	if in.SocksAllowCIDRs == nil {
		in.SocksAllowCIDRs = []string{}
	}
	if in.SocksNoKeyIPs == nil {
		in.SocksNoKeyIPs = []string{}
	}
	if err := in.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.db.SaveSettings(in); err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}

	// Apply dynamic changes (subscription listener, LAN SOCKS hot-reload, startup mode)
	if prev.EffectiveSubListen() != in.EffectiveSubListen() {
		if err := s.RestartSubListener(in.EffectiveSubListen()); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if prev.LANEnabled != in.LANEnabled {
		// Resident instances must rebind between 127.0.0.1 and LAN bind IP
		nodes, _ := s.db.ListNodes()
		for _, n := range nodes {
			if rt := s.proc.Runtime(n.ID); rt.State == process.StateRunning {
				_ = s.proc.RestartNode(n.ID)
			}
		}
	} else {
		_ = s.proc.SyncSocksAccessToRunning()
	}
	if prev.StartupMode != in.StartupMode {
		_ = s.proc.ApplyStartupMode(in)
	}
	_, _ = s.db.AddEvent("info", "settings", 0, "系统设置已更新")
	writeJSON(w, http.StatusOK, in)
}

func (s *Server) handleRotateSubToken(w http.ResponseWriter, _ *http.Request) {
	tok, err := config.RandomHex(24)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.db.SaveGlobalSubToken(tok); err != nil {
		writeError(w, http.StatusInternalServerError, s.safeErr(err))
		return
	}
	_, _ = s.db.AddEvent("info", "settings", 0, "已轮换全局订阅 Token")
	writeJSON(w, http.StatusOK, map[string]string{"global_sub_token": tok})
}

// Unused guard
var _ = errors.Is
