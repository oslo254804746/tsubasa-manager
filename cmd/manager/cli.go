package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/oslo254804746/tsubasa-manager/internal/appconfig"
	"github.com/oslo254804746/tsubasa-manager/internal/config"
	"github.com/oslo254804746/tsubasa-manager/internal/exporter"
	"github.com/oslo254804746/tsubasa-manager/internal/monitor"
	"github.com/oslo254804746/tsubasa-manager/internal/node"
	"github.com/oslo254804746/tsubasa-manager/internal/port"
	"github.com/oslo254804746/tsubasa-manager/internal/process"
	"github.com/oslo254804746/tsubasa-manager/internal/storage"
)

func dispatchCLI(args []string) (handled bool, exitCode int) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return false, 0
	}
	switch args[0] {
	case "init":
		if err := runInitCmd(args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "init 失败: %v\n", err)
			return true, 1
		}
		return true, 0
	case "export":
		if err := runExportCmd(args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "export 失败: %v\n", err)
			return true, 1
		}
		return true, 0
	case "config":
		if err := runConfigCmd(args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "config 失败: %v\n", err)
			return true, 1
		}
		return true, 0
	case "status":
		if err := runStatusCmd(args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "status 失败: %v\n", err)
			return true, 1
		}
		return true, 0
	case "probe":
		if err := runProbeCmd(args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "probe 失败: %v\n", err)
			return true, 1
		}
		return true, 0
	case "version":
		fmt.Printf("tsubasa-manager %s (%s %s/%s)\n", Version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
		return true, 0
	default:
		fmt.Fprintf(os.Stderr, "未知子命令: %q\n可用子命令: init, export, config export, status, probe, version\n", args[0])
		return true, 2
	}
}

func runInitCmd(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	outPath := fs.String("o", "config.yaml", "输出配置文件路径")
	uri := fs.String("uri", "", "可选：预填的 tsubasa:// 节点 URI")
	public := fs.Bool("public", false, "生成公网桥接模式配置（自动生成 API Secret 与默认用户密码）")
	tlsEn := fs.Bool("tls", false, "启用自签名 TLS 包装 SOCKS5/HTTP 入口")
	host := fs.String("host", "", "可选：公网/局域网 publish_host（IP 或域名）")
	user := fs.String("user", "", "可选：默认代理用户名")
	pass := fs.String("password", "", "可选：默认代理密码")
	secret := fs.String("secret", "", "可选：Controller API Bearer Secret")
	force := fs.Bool("force", false, "覆盖已存在的配置文件")
	if err := fs.Parse(args); err != nil {
		return err
	}

	target := strings.TrimSpace(*outPath)
	if target == "" {
		return errors.New("输出路径不能为空")
	}
	if !*force {
		if _, err := os.Stat(target); err == nil {
			return fmt.Errorf("文件 %s 已存在（如需覆盖请追加 --force）", target)
		}
	}
	content := appconfig.RenderTemplate(appconfig.TemplateOptions{
		URI:      *uri,
		Public:   *public,
		TLS:      *tlsEn,
		Host:     *host,
		Username: *user,
		Password: *pass,
		Secret:   *secret,
	})
	if err := writeFileAtomicMode(target, []byte(content), 0o600); err != nil {
		return err
	}
	abs, _ := filepath.Abs(target)
	if abs == "" {
		abs = target
	}
	fmt.Printf("已生成配置文件: %s (权限 0600)\n", abs)
	if *public {
		fmt.Println("提示: 已启用 public 模式并生成认证凭据，请打开配置文件查看 api.secret 与 exposure.users。")
	}
	fmt.Printf("启动命令: tsubasa-manager -config %s\n", target)
	return nil
}

func runConfigCmd(args []string) error {
	if len(args) == 0 || args[0] != "export" {
		return errors.New("用法: tsubasa-manager config export [-data ./data] [-o config.yaml]")
	}
	fs := flag.NewFlagSet("config export", flag.ContinueOnError)
	dataDir := fs.String("data", "./data", "数据目录")
	outPath := fs.String("o", "", "输出 YAML 文件路径（留空则输出至标准输出）")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	paths := config.ResolvePaths(*dataDir)
	if _, err := os.Stat(paths.DBFile); err != nil {
		return fmt.Errorf("数据库文件不存在: %s", paths.DBFile)
	}
	db, err := storage.Open(paths.DBFile, paths.KeyFile)
	if err != nil {
		return fmt.Errorf("打开数据库失败: %w", err)
	}
	defer func() { _ = db.Close() }()

	data, err := appconfig.ExportFromDB(db)
	if err != nil {
		return err
	}
	if strings.TrimSpace(*outPath) == "" {
		_, err = os.Stdout.Write(data)
		return err
	}
	if err := writeFileAtomicMode(*outPath, data, 0o600); err != nil {
		return err
	}
	fmt.Printf("已从 SQLite 导出 YAML 至: %s (权限 0600)\n", *outPath)
	return nil
}

func runExportCmd(args []string) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	configPath := fs.String("config", "", "配置文件路径（默认自动查找 ./config.yaml 或 <data>/config.yaml）")
	dataDir := fs.String("data", "./data", "数据目录")
	format := fs.String("format", "", "导出格式: mihomo | clash | provider | verge-js | v2ray | singbox")
	mode := fs.String("mode", "", "覆盖暴露模式: local | lan | public")
	user := fs.String("user", "", "指定代理用户名（用于嵌入该用户的凭据与订阅 Token）")
	group := fs.String("group", "", "Clash Verge 扩展脚本目标策略组")
	inline := fs.Bool("inline", false, "verge-js 内联模式")
	outPath := fs.String("o", "", "输出文件路径（留空则输出至标准输出）")
	if err := fs.Parse(args); err != nil {
		return err
	}

	origFmt := strings.ToLower(strings.TrimSpace(*format))
	if origFmt == "" {
		return errors.New("请通过 --format 指定导出格式: mihomo | clash | provider | verge-js | v2ray | singbox")
	}

	paths := config.ResolvePaths(*dataDir)
	chosenCfg, explicitCfg := resolveConfigFilePath(*configPath, paths)
	if explicitCfg {
		if _, err := os.Stat(chosenCfg); err != nil {
			return fmt.Errorf("配置文件不存在: %s", chosenCfg)
		}
	}

	_, statErr := os.Stat(paths.DBFile)
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("读取数据库路径失败: %w", statErr)
	}
	if errors.Is(statErr, os.ErrNotExist) && chosenCfg == "" {
		return fmt.Errorf("未找到 config.yaml 或数据库文件 %s", paths.DBFile)
	}
	tmpDir, err := os.MkdirTemp("", "tsubasa-export-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()
	tmpPaths := config.ResolvePaths(tmpDir)
	if statErr == nil {
		if err := storage.CopySnapshot(paths.DBFile, paths.KeyFile, tmpPaths.DBFile, tmpPaths.KeyFile); err != nil {
			return fmt.Errorf("复制数据库快照失败: %w", err)
		}
	}
	db, err := storage.Open(tmpPaths.DBFile, tmpPaths.KeyFile)
	if err != nil {
		return fmt.Errorf("打开临时数据库失败: %w", err)
	}
	defer func() { _ = db.Close() }()

	if chosenCfg != "" {
		store, existed, err := appconfig.LoadOrDefault(chosenCfg, chosenCfg)
		if err != nil {
			return err
		}
		if existed {
			if err := pruneExportSubscriptionNodes(db, store.Config().Upstreams); err != nil {
				return fmt.Errorf("筛选导出订阅节点失败: %w", err)
			}
			if err := store.ApplyToDB(db, port.NewAllocator(db)); err != nil {
				return fmt.Errorf("加载配置 %s 失败: %w", chosenCfg, err)
			}
		}
	}

	cfg, err := db.LoadSettings()
	if err != nil {
		return err
	}
	cfg.Normalize()

	nodes, err := db.ListNodes()
	if err != nil {
		return err
	}

	effMode := strings.ToLower(strings.TrimSpace(*mode))
	if effMode == "" {
		effMode = cfg.ExposureMode
	}

	var dev *storage.Device
	tok := cfg.GlobalSubToken
	if u := strings.TrimSpace(*user); u != "" {
		d, derr := db.GetDeviceByName(u)
		if derr != nil {
			return fmt.Errorf("未找到用户 %q: %w", u, derr)
		}
		dev = &d
		if d.SubToken != "" {
			tok = d.SubToken
		}
	}

	tlsFP := ""
	if cfg.TLSEnabled {
		if _, fp, terr := process.LoadOrGenerateTLSConfig(process.TLSOptions{
			Enabled:     cfg.TLSEnabled,
			SelfSigned:  cfg.TLSSelfSigned,
			CertFile:    cfg.TLSCertFile,
			KeyFile:     cfg.TLSKeyFile,
			SNI:         cfg.TLSSNI,
			PublishHost: cfg.EffectivePublishHost(effMode),
			CertDir:     paths.Certs,
			ReadOnly:    true,
		}); terr == nil {
			tlsFP = fp
		}
	}

	host := cfg.EffectivePublishHost(effMode)
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.SubBaseURL), "/")
	if baseURL == "" {
		_, subPort, err := net.SplitHostPort(cfg.EffectiveSubListen())
		if err != nil || subPort == "" {
			subPort = "18081"
		}
		baseURL = fmt.Sprintf("http://%s", net.JoinHostPort(host, subPort))
	}
	opts := exporter.Options{
		ServerHost:     host,
		ProviderURL:    fmt.Sprintf("%s/sub/provider?token=%s", baseURL, tok),
		TargetGroup:    strings.TrimSpace(*group),
		InlineMode:     *inline,
		ExposureMode:   effMode,
		TLSEnabled:     cfg.TLSEnabled,
		SkipCertVerify: cfg.TLSEnabled && cfg.TLSSelfSigned && strings.TrimSpace(cfg.TLSCertFile) == "",
		TLSServerName:  cfg.TLSSNI,
		TLSFingerprint: tlsFP,
	}
	if dev != nil && (effMode == config.ExposureLAN || effMode == config.ExposurePublic || cfg.LANEnabled) {
		opts.AuthUser = dev.Name
		opts.AuthPassword = dev.SocksKey
	}

	var rendered string
	switch origFmt {
	case "clash":
		rendered, err = exporter.ExportClash(nodes, opts)
	case "mihomo":
		rendered, err = exporter.ExportMihomo(nodes, opts)
	case "provider":
		rendered, err = exporter.ExportProvider(nodes, opts)
	case "verge-js", "verge":
		rendered = exporter.ExportVergeJS(nodes, opts)
	case "v2ray":
		rendered, err = exporter.ExportV2Ray(nodes, opts)
	case "singbox":
		rendered, err = exporter.ExportSingBox(nodes, opts)
	default:
		return fmt.Errorf("不支持的导出格式: %s", origFmt)
	}
	if err != nil {
		return err
	}

	if strings.TrimSpace(*outPath) == "" {
		_, err = os.Stdout.WriteString(rendered)
		return err
	}
	if err := writeFileAtomicMode(*outPath, []byte(rendered), 0o600); err != nil {
		return err
	}
	fmt.Printf("已导出 %s 配置至 %s (%d 字节)\n", origFmt, *outPath, len(rendered))
	return nil
}

// pruneExportSubscriptionNodes drops nodes whose feeds are absent from the export YAML.
// Reconciliation would otherwise leave those nodes in the snapshot with a NULL subscription ID.
func pruneExportSubscriptionNodes(db *storage.DB, upstreams []appconfig.UpstreamEntry) error {
	keep := make(map[string]bool, len(upstreams))
	for _, upstream := range upstreams {
		keep[strings.TrimSpace(upstream.URL)] = true
	}
	subs, err := db.ListSubscriptions()
	if err != nil {
		return err
	}
	for _, sub := range subs {
		if !keep[sub.URL] {
			if err := db.DeleteNodesBySubscription(sub.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func resolveCLIConnection(configPath, apiFlag, secretFlag string) (apiBase, secret string, err error) {
	apiBase = strings.TrimRight(strings.TrimSpace(apiFlag), "/")
	secret = strings.TrimSpace(secretFlag)

	cfgFile := strings.TrimSpace(configPath)
	if cfgFile == "" {
		if _, statErr := os.Stat("config.yaml"); statErr == nil {
			cfgFile = "config.yaml"
		}
	}
	if cfgFile != "" {
		store, existed, lerr := appconfig.LoadOrDefault(cfgFile, cfgFile)
		if lerr != nil {
			return "", "", lerr
		}
		if existed {
			fc := store.Config()
			if apiBase == "" && strings.TrimSpace(fc.API.Listen) != "" {
				apiBase = "http://" + connectableAddr(fc.API.Listen)
			}
			if secret == "" && strings.TrimSpace(fc.API.Secret) != "" {
				secret = strings.TrimSpace(fc.API.Secret)
			}
		}
	}
	if apiBase == "" {
		apiBase = "http://127.0.0.1:18080"
	}
	if secret == "" {
		secret = config.APISecretFromEnv()
	}
	return apiBase, secret, nil
}

func connectableAddr(listen string) string {
	host, p, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil {
		return listen
	}
	if host == "" || host == "0.0.0.0" {
		return net.JoinHostPort("127.0.0.1", p)
	}
	if host == "::" {
		return net.JoinHostPort("::1", p)
	}
	return net.JoinHostPort(host, p)
}

func apiDoJSON(ctx context.Context, method, urlStr, secret string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, method, urlStr, nil)
	if err != nil {
		return err
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	req.Header.Set("Accept", "application/json")
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var errBody struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &errBody) == nil && errBody.Error != "" {
			return fmt.Errorf("HTTP %d: %s", resp.StatusCode, errBody.Error)
		}
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if dst != nil {
		return json.Unmarshal(body, dst)
	}
	return nil
}

type cliNodeView struct {
	node.Node
	Runtime process.RuntimeInfo `json:"runtime"`
}

func runStatusCmd(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "配置文件路径（自动读取 API 地址和 Secret）")
	apiFlag := fs.String("api", "", "Controller API 地址（默认 http://127.0.0.1:18080）")
	secretFlag := fs.String("secret", "", "Controller API Secret")
	if err := fs.Parse(args); err != nil {
		return err
	}
	apiBase, secret, err := resolveCLIConnection(*cfgPath, *apiFlag, *secretFlag)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var meta map[string]any
	if err := apiDoJSON(ctx, http.MethodGet, apiBase+"/api/v1/meta", secret, &meta); err != nil {
		if err2 := apiDoJSON(ctx, http.MethodGet, apiBase+"/api/v1/health", secret, &meta); err2 != nil {
			return fmt.Errorf("无法连接 %s: %w", apiBase, err)
		}
	}
	fmt.Printf("Tsubasa Manager: %v\n", meta["version"])
	fmt.Printf("  API 地址:   %s (auth_mode=%v)\n", apiBase, meta["auth_mode"])
	fmt.Printf("  暴露模式:   %v\n", meta["exposure_mode"])
	fmt.Printf("  TLS 状态:   enabled=%v fingerprint=%v\n", meta["tls_enabled"], meta["tls_fingerprint"])
	fmt.Printf("  引擎状态:   ready=%v version=%v\n", meta["engine_ready"], meta["engine_version"])
	if cp, ok := meta["config_path"].(string); ok && cp != "" {
		fmt.Printf("  配置文件:   %s\n", cp)
	}

	var nodes []cliNodeView
	if err := apiDoJSON(ctx, http.MethodGet, apiBase+"/api/v1/nodes", secret, &nodes); err != nil {
		return fmt.Errorf("获取节点列表失败: %w", err)
	}
	fmt.Printf("\n节点列表 (%d):\n", len(nodes))
	for _, n := range nodes {
		fmt.Printf("  #%-3d %-20s state=%-8s socks=:%-5d tcp_ok=%v udp_ok=%v\n",
			n.ID, n.Name, n.Runtime.State, n.SocksPort, n.LastTCPOK, n.LastUDPOK)
	}
	return nil
}

func runProbeCmd(args []string) error {
	fs := flag.NewFlagSet("probe", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "配置文件路径（自动读取 API 地址和 Secret）")
	apiFlag := fs.String("api", "", "Controller API 地址（默认 http://127.0.0.1:18080）")
	secretFlag := fs.String("secret", "", "Controller API Secret")
	if err := fs.Parse(args); err != nil {
		return err
	}
	target := "all"
	if fs.NArg() > 0 {
		target = strings.TrimSpace(fs.Arg(0))
	}
	apiBase, secret, err := resolveCLIConnection(*cfgPath, *apiFlag, *secretFlag)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var nodes []cliNodeView
	if err := apiDoJSON(ctx, http.MethodGet, apiBase+"/api/v1/nodes", secret, &nodes); err != nil {
		return fmt.Errorf("获取节点列表失败: %w", err)
	}
	var selected []cliNodeView
	if strings.EqualFold(target, "all") {
		selected = nodes
	} else {
		id, perr := strconv.ParseInt(target, 10, 64)
		if perr != nil {
			return fmt.Errorf("无效的目标参数 %q（请传入节点 ID 或 all）", target)
		}
		for _, n := range nodes {
			if n.ID == id {
				selected = append(selected, n)
				break
			}
		}
		if len(selected) == 0 {
			return fmt.Errorf("未找到节点 #%d", id)
		}
	}
	if len(selected) == 0 {
		fmt.Println("当前没有可探测的节点")
		return nil
	}

	okCount := 0
	for _, n := range selected {
		var res monitor.ProbeResult
		err := apiDoJSON(ctx, http.MethodPost, fmt.Sprintf("%s/api/v1/nodes/%d/test", apiBase, n.ID), secret, &res)
		if err != nil {
			fmt.Printf("  #%-3d %-20s ERROR: %v\n", n.ID, n.Name, err)
			continue
		}
		if res.TCPOK || res.UDPOK {
			okCount++
		}
		fmt.Printf("  #%-3d %-20s TCP=%v(%dms %s) UDP=%v(%dms %s)\n",
			n.ID, n.Name,
			res.TCPOK, res.TCPRTTMs, res.TCPError,
			res.UDPOK, res.UDPRTTMs, res.UDPError)
	}
	if okCount == 0 {
		return errors.New("所有探测均失败")
	}
	return nil
}

func resolveConfigFilePath(flagPath string, paths config.Paths) (chosen string, explicit bool) {
	if p := strings.TrimSpace(flagPath); p != "" {
		return p, true
	}
	if _, err := os.Stat("config.yaml"); err == nil {
		return "config.yaml", false
	}
	if _, err := os.Stat(paths.ConfigFile); err == nil {
		return paths.ConfigFile, false
	}
	return "", false
}

func writeFileAtomicMode(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(dir, ".tsubasa-cli-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
