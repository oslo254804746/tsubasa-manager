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
	"syscall"
	"time"

	"github.com/oslo254804746/tsubasa-manager/internal/api"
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

var Version = "0.1.0"

func main() {
	dataDir := flag.String("data", "./data", "数据目录（存放数据库、密钥、日志、配置和引擎）")
	webAddr := flag.String("web", "", "覆盖 Web 管理面板监听地址（默认 127.0.0.1:18080）")
	subAddr := flag.String("sub", "", "覆盖订阅服务监听地址（默认 127.0.0.1:18081）")
	engineFlag := flag.String("engine", "", "可选：手动指定本地 Yamabiko 可执行文件路径并注册激活")
	noBrowser := flag.Bool("no-browser", false, "禁止自动打开浏览器")
	forceBrowser := flag.Bool("open-browser", false, "启动后自动打开浏览器")
	showVersion := flag.Bool("version", false, "打印版本信息并退出")
	flag.Parse()

	if *showVersion {
		fmt.Printf("tsubasa-manager %s (%s %s/%s)\n", Version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
		return
	}

	paths := config.ResolvePaths(*dataDir)
	for _, dir := range []string{paths.Root, paths.Configs, paths.Sockets, paths.Logs, paths.Engines, paths.Temp} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			log.Fatalf("初始化目录失败 %s: %v", dir, err)
		}
	}

	db, err := storage.Open(paths.DBFile, paths.KeyFile)
	if err != nil {
		log.Fatalf("打开数据库失败: %v", err)
	}
	defer func() { _ = db.Close() }()

	authMgr := auth.New(db)
	if err := authMgr.InitFromEnv(); err != nil {
		log.Fatalf("初始化管理员密码失败: %v", err)
	}

	logs := process.NewLogStore(paths.Logs)
	portAlloc := port.NewAllocator(db)
	procMgr := process.NewManager(db, paths, logs)
	subMgr := subscription.NewManager(db, portAlloc)
	mon := monitor.New(db, procMgr)
	upd := updater.New(db, paths)

	// Load or auto-detect active Yamabiko engine
	ctx := context.Background()
	if *engineFlag != "" {
		rec, err := upd.RegisterLocalBinary(ctx, *engineFlag, true)
		if err != nil {
			log.Printf("警告: 注册 -engine=%s 失败: %v", *engineFlag, err)
		} else {
			procMgr.SetActiveEngine(rec.Path, rec.Version)
		}
	} else if act, err := db.GetActiveEngineVersion(); err == nil {
		if info, perr := engine.ProbeBinary(ctx, act.Path); perr == nil {
			procMgr.SetActiveEngine(act.Path, info.Version)
		}
	} else {
		exeDir := ""
		if self, err := os.Executable(); err == nil {
			exeDir = filepath.Dir(self)
		}
		if found := engine.DetectSystemBinary(exeDir, paths.Root, paths.Engines); found != "" {
			if rec, err := upd.RegisterLocalBinary(ctx, found, true); err == nil {
				procMgr.SetActiveEngine(rec.Path, rec.Version)
				log.Printf("已自动检测到 Yamabiko 引擎: %s (%s)", rec.Path, rec.Version)
			}
		}
	}

	srv := api.NewServer(Version, paths, db, authMgr, portAlloc, procMgr, logs, subMgr, mon, upd)
	boundWeb, boundSub, err := srv.Start(*webAddr, *subAddr)
	if err != nil {
		log.Fatalf("启动 HTTP 服务失败: %v", err)
	}

	cfg, _ := db.LoadSettings()
	_ = procMgr.ApplyStartupMode(cfg)
	subMgr.StartScheduler()
	mon.Start()

	logs.Append(0, "manager", "info", fmt.Sprintf("Tsubasa Manager %s 已启动 — Web: http://%s | 订阅: http://%s", Version, boundWeb, boundSub))
	_, _ = db.AddEvent("info", "manager", 0, fmt.Sprintf("管理器已启动 (Web: %s, Sub: %s)", boundWeb, boundSub))
	log.Printf("Tsubasa Manager %s 已启动", Version)
	log.Printf("  Web 管理面板: http://%s", boundWeb)
	log.Printf("  订阅服务地址: http://%s", boundSub)
	log.Printf("  数据存储目录: %s", paths.Root)

	if (*forceBrowser || defaultOpenBrowser()) && !*noBrowser && os.Getenv("CI") == "" {
		openBrowser("http://" + boundWeb)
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
