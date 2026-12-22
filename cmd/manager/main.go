package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/oslo254804746/tsubasa-manager/internal/api"
	"github.com/oslo254804746/tsubasa-manager/internal/appconfig"
	"github.com/oslo254804746/tsubasa-manager/internal/auth"
	"github.com/oslo254804746/tsubasa-manager/internal/config"
	"github.com/oslo254804746/tsubasa-manager/internal/engine"
	"github.com/oslo254804746/tsubasa-manager/internal/monitor"
	"github.com/oslo254804746/tsubasa-manager/internal/port"
	"github.com/oslo254804746/tsubasa-manager/internal/process"
	"github.com/oslo254804746/tsubasa-manager/internal/storage"
	"github.com/oslo254804746/tsubasa-manager/internal/subscription"
	"github.com/oslo254804746/tsubasa-manager/internal/updater"
)

var Version = "0.2.0"

func main() {
	if handled, code := dispatchCLI(os.Args[1:]); handled {
		if code != 0 {
			os.Exit(code)
		}
		return
	}

	configPath := flag.String("config", "", "YAML 配置文件路径（默认自动查找 ./config.yaml 或 <data>/config.yaml）")
	dataDir := flag.String("data", "./data", "数据目录（存放数据库、密钥、证书、日志、配置和引擎）")
	apiListen := flag.String("api-listen", "", "覆盖 Controller API 监听地址（默认 127.0.0.1:18080）")
	webAddr := flag.String("web", "", "覆盖 Controller API 监听地址（-api-listen 别名）")
	subListen := flag.String("sub-listen", "", "覆盖订阅服务监听地址（默认 127.0.0.1:18081）")
	subAddr := flag.String("sub", "", "覆盖订阅服务监听地址（-sub-listen 别名）")
	noAPI := flag.Bool("no-api", false, "禁用 Controller API 监听")
	noSub := flag.Bool("no-sub", false, "禁用订阅服务监听")
	engineFlag := flag.String("engine", "", "可选：手动指定本地 Yamabiko 可执行文件路径并注册激活")
	noBrowser := flag.Bool("no-browser", false, "禁止自动打开浏览器")
	forceBrowser := flag.Bool("open-browser", false, "当 external_ui 已就绪时自动打开浏览器")
	showVersion := flag.Bool("version", false, "打印版本信息并退出")
	flag.Parse()

	if *showVersion {
		fmt.Printf("tsubasa-manager %s (%s %s/%s)\n", Version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
		return
	}

	paths := config.ResolvePaths(*dataDir)
	for _, dir := range []string{paths.Root, paths.Configs, paths.Certs, paths.Sockets, paths.Logs, paths.Engines, paths.Temp} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			log.Fatalf("初始化目录失败 %s: %v", dir, err)
		}
	}

	chosenCfg, explicitCfg := resolveConfigFilePath(*configPath, paths)
	if explicitCfg {
		if _, err := os.Stat(chosenCfg); err != nil {
			log.Fatalf("指定的配置文件不存在: %s", chosenCfg)
		}
	}
	targetCfgPath := paths.ConfigFile
	if chosenCfg != "" {
		targetCfgPath = chosenCfg
	}
	store, existed, err := appconfig.LoadOrDefault(chosenCfg, targetCfgPath)
	if err != nil {
		log.Fatalf("加载配置文件失败: %v", err)
	}

	_, dbStatErr := os.Stat(paths.DBFile)
	isFreshDB := os.IsNotExist(dbStatErr)

	db, err := storage.Open(paths.DBFile, paths.KeyFile)
	if err != nil {
		log.Fatalf("打开数据库失败: %v", err)
	}
	defer func() { _ = db.Close() }()

	portAlloc := port.NewAllocator(db)
	if existed || isFreshDB {
		if err := store.ApplyToDB(db, portAlloc); err != nil {
			log.Fatalf("应用配置到数据库失败: %v", err)
		}
	}

	authMgr := auth.New(db)
	if err := authMgr.InitFromEnv(); err != nil {
		log.Fatalf("初始化 API Secret 失败: %v", err)
	}

	logs := process.NewLogStore(paths.Logs)
	procMgr := process.NewManager(db, paths, logs)
	subMgr := subscription.NewManager(db, portAlloc)
	mon := monitor.New(db, procMgr)
	upd := updater.New(db, paths)

	cfg, err := db.LoadSettings()
	if err != nil {
		log.Fatalf("读取设置失败: %v", err)
	}
	cfg.Normalize()

	// Engine resolution order:
	// -engine -> cfg.EnginePath -> active DB engine -> DetectSystemBinary -> EngineAutoDownload
	ctx := context.Background()
	resolveEngine(ctx, *engineFlag, cfg, paths, db, upd, procMgr)

	tlsFP, err := procMgr.SyncTLSConfig(cfg)
	if err != nil {
		log.Fatalf("初始化 TLS 配置失败: %v", err)
	}

	externalUIDir := ""
	if strings.TrimSpace(cfg.APIExternalUI) != "" {
		uiDir, uiErr := api.EnsureExternalUI(ctx, cfg.APIExternalUI, cfg.APIExternalUIURL)
		if uiErr != nil {
			log.Printf("警告: 初始化 external_ui 失败: %v", uiErr)
		} else {
			externalUIDir = uiDir
		}
	}

	srv := api.NewServer(Version, paths, db, authMgr, portAlloc, procMgr, logs, subMgr, mon, upd)
	srv.SetConfigStore(store)
	if externalUIDir != "" {
		srv.SetExternalUIDir(externalUIDir)
	}

	webOverride := firstNonEmpty(*apiListen, *webAddr)
	if *noAPI {
		webOverride = "off"
	}
	subOverride := firstNonEmpty(*subListen, *subAddr)
	if *noSub {
		subOverride = "off"
	}

	boundWeb, boundSub, err := srv.Start(webOverride, subOverride)
	if err != nil {
		log.Fatalf("启动 HTTP 服务失败: %v", err)
	}

	if err := procMgr.ApplyStartupMode(cfg); err != nil {
		log.Printf("警告: 应用启动模式失败: %v", err)
	}
	exportedFiles, expErr := srv.RunStaticExports(cfg)
	if expErr != nil {
		log.Printf("警告: 执行静态导出失败: %v", expErr)
	}
	subMgr.StartScheduler()
	if cfg.MonitorEnabled {
		mon.Start()
	}

	logs.Append(0, "manager", "info", fmt.Sprintf("Tsubasa Manager %s 已启动 (mode=%s, api=%s, sub=%s)", Version, cfg.ExposureMode, boundWeb, boundSub))
	_, _ = db.AddEvent("info", "manager", 0, fmt.Sprintf("管理器已启动 (mode=%s, API=%s, Sub=%s)", cfg.ExposureMode, boundWeb, boundSub))

	printStartupSummary(store, existed, cfg, authMgr.AuthMode(), tlsFP, boundWeb, boundSub, externalUIDir, db, procMgr, exportedFiles, paths)

	if *forceBrowser && !*noBrowser && os.Getenv("CI") == "" && boundWeb != "" && externalUIDir != "" {
		openBrowser("http://" + connectableAddr(boundWeb) + "/ui/")
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	log.Println("正在优雅关闭 Tsubasa Manager 及所有 Yamabiko 子进程...")
	mon.Stop()
	subMgr.Stop()
	procMgr.Shutdown()
	shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	srv.Shutdown(shCtx)
	cancel()
	log.Println("关闭完成")
}

func resolveEngine(ctx context.Context, flagPath string, cfg config.Settings, paths config.Paths, db *storage.DB, upd *updater.Updater, procMgr *process.Manager) {
	if p := strings.TrimSpace(flagPath); p != "" {
		rec, err := upd.RegisterLocalBinary(ctx, p, true)
		if err != nil {
			log.Printf("警告: 注册 -engine=%s 失败: %v", p, err)
		} else {
			procMgr.SetActiveEngine(rec.Path, rec.Version)
			return
		}
	}
	if p := strings.TrimSpace(cfg.EnginePath); p != "" {
		rec, err := upd.RegisterLocalBinary(ctx, p, true)
		if err != nil {
			log.Printf("警告: 注册 engine.path=%s 失败: %v", p, err)
		} else {
			procMgr.SetActiveEngine(rec.Path, rec.Version)
			return
		}
	}
	if act, err := db.GetActiveEngineVersion(); err == nil {
		if info, perr := engine.ProbeBinary(ctx, act.Path); perr == nil {
			procMgr.SetActiveEngine(act.Path, info.Version)
			return
		}
	}
	exeDir := ""
	if self, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(self)
	}
	if found := engine.DetectSystemBinary(exeDir, paths.Root, paths.Engines); found != "" {
		if rec, err := upd.RegisterLocalBinary(ctx, found, true); err == nil {
			procMgr.SetActiveEngine(rec.Path, rec.Version)
			log.Printf("已自动检测到 Yamabiko 引擎: %s (%s)", rec.Path, rec.Version)
			return
		}
	}
	if cfg.EngineAutoDownload {
		releases, err := upd.ListReleases(ctx)
		if err != nil {
			log.Printf("警告: 自动下载检查 Yamabiko Releases 失败: %v", err)
			return
		}
		want := strings.TrimSpace(cfg.EngineVersion)
		var target *updater.ReleaseInfo
		for i := range releases {
			r := &releases[i]
			if !r.Compatible || r.Asset == nil {
				continue
			}
			if want == "" || strings.EqualFold(want, "latest") {
				target = r
				break
			}
			if r.TagName == want || r.Version == strings.TrimPrefix(want, "v") {
				target = r
				break
			}
		}
		if target == nil {
			log.Printf("警告: 未找到适用于 %s/%s 的 Yamabiko Release (%s)", runtime.GOOS, runtime.GOARCH, want)
			return
		}
		log.Printf("正在自动下载并校验官方 Yamabiko %s ...", target.TagName)
		rec, err := upd.InstallRelease(ctx, target.TagName, true)
		if err != nil {
			log.Printf("警告: 自动安装 Yamabiko %s 失败: %v", target.TagName, err)
			return
		}
		procMgr.SetActiveEngine(rec.Path, rec.Version)
		log.Printf("已自动安装并激活 Yamabiko %s", rec.Version)
	}
}

func printStartupSummary(
	store *appconfig.Store,
	existed bool,
	cfg config.Settings,
	authMode string,
	tlsFP string,
	boundWeb string,
	boundSub string,
	externalUIDir string,
	db *storage.DB,
	procMgr *process.Manager,
	exported []api.ExportedFile,
	paths config.Paths,
) {
	cfgStatus := "默认内存配置（首次变更将写入）"
	if existed {
		cfgStatus = "已加载"
	}
	log.Printf("Tsubasa Manager %s 已启动", Version)
	log.Printf("  配置文件:     %s (%s)", store.Path(), cfgStatus)
	log.Printf("  数据目录:     %s", paths.Root)
	log.Printf("  暴露模式:     %s (启动策略: %s)", cfg.ExposureMode, cfg.StartupMode)
	if cfg.TLSEnabled {
		log.Printf("  TLS 代理网关: 已启用 (SHA-256=%s)", tlsFP)
	} else {
		log.Printf("  TLS 代理网关: 未启用")
	}
	if boundWeb != "" {
		log.Printf("  Controller API: http://%s/api/v1 (auth_mode=%s)", boundWeb, authMode)
		if externalUIDir != "" {
			log.Printf("  External UI:    http://%s/ui/ (%s)", connectableAddr(boundWeb), externalUIDir)
		}
	} else {
		log.Printf("  Controller API: 已禁用")
	}
	if boundSub != "" {
		log.Printf("  订阅服务地址:   http://%s", boundSub)
	} else {
		log.Printf("  订阅服务地址:   已禁用")
	}
	if engPath, engVer := procMgr.ActiveEngine(); engPath != "" {
		log.Printf("  Yamabiko 引擎:  %s (%s)", engPath, engVer)
	} else {
		log.Printf("  Yamabiko 引擎:  未就绪")
	}
	if nodes, err := db.ListNodes(); err == nil && len(nodes) > 0 {
		bindHost := cfg.EffectiveSocksBindHost()
		log.Printf("  节点端口映射 (%d):", len(nodes))
		for _, n := range nodes {
			if !n.Enabled {
				continue
			}
			rt := procMgr.Runtime(n.ID)
			log.Printf("    #%-3d %-20s %s:%d (%s)", n.ID, n.Name, bindHost, n.SocksPort, rt.State)
		}
	}
	if len(exported) > 0 {
		log.Printf("  静态导出文件 (%d):", len(exported))
		for _, f := range exported {
			log.Printf("    [%s] %s (%d bytes)", f.Format, f.Output, f.Bytes)
		}
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
