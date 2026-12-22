package updater

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/oslo254804746/tsubasa-manager/internal/config"
	"github.com/oslo254804746/tsubasa-manager/internal/engine"
	"github.com/oslo254804746/tsubasa-manager/internal/storage"
)

const (
	officialRepoAPI = "https://api.github.com/repos/AFK-in-RL/yamabiko/releases"
	maxArchiveBytes = 100 << 20
	maxBinaryBytes  = 80 << 20
)

var trustedDownloadHosts = map[string]bool{
	"api.github.com":                               true,
	"github.com":                                   true,
	"objects.githubusercontent.com":                true,
	"release-assets.githubusercontent.com":         true,
	"github-releases.githubusercontent.com":        true,
}

// ReleaseAsset describes a downloadable GitHub release asset.
type ReleaseAsset struct {
	Name        string `json:"name"`
	DownloadURL string `json:"download_url"`
	Size        int64  `json:"size"`
	Digest      string `json:"digest,omitempty"`
}

// ReleaseInfo summarizes one official Yamabiko release.
type ReleaseInfo struct {
	TagName     string         `json:"tag_name"`
	Version     string         `json:"version"`
	Name        string         `json:"name"`
	PublishedAt string         `json:"published_at"`
	Body        string         `json:"body"`
	Asset       *ReleaseAsset  `json:"asset,omitempty"`
	Checksums   *ReleaseAsset  `json:"checksums,omitempty"`
	Compatible  bool           `json:"compatible"`
}

// Updater manages official Yamabiko release checks, verified downloads, switching, and rollback.
type Updater struct {
	db     *storage.DB
	paths  config.Paths
	client *http.Client
}

// New creates a Yamabiko engine updater.
func New(db *storage.DB, paths config.Paths) *Updater {
	_ = os.MkdirAll(paths.Engines, 0o700)
	_ = os.MkdirAll(paths.Temp, 0o700)
	return &Updater{
		db:    db,
		paths: paths,
		client: &http.Client{
			Timeout: 120 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 6 {
					return errors.New("重定向次数过多")
				}
				if req.URL.Scheme != "https" || !trustedDownloadHosts[strings.ToLower(req.URL.Hostname())] {
					return fmt.Errorf("拒绝跳转到非可信来源: %s", req.URL.Hostname())
				}
				return nil
			},
		},
	}
}

// ListReleases fetches recent official Yamabiko releases and matches assets to the current OS/arch.
func (u *Updater) ListReleases(ctx context.Context) ([]ReleaseInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, officialRepoAPI+"?per_page=10", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "TsubasaManager/1.0")
	resp, err := u.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("查询 GitHub Releases 失败: HTTP %d", resp.StatusCode)
	}
	var raw []struct {
		TagName     string `json:"tag_name"`
		Name        string `json:"name"`
		PublishedAt string `json:"published_at"`
		Body        string `json:"body"`
		Draft       bool   `json:"draft"`
		Assets      []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
			Size               int64  `json:"size"`
			Digest             string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&raw); err != nil {
		return nil, err
	}

	out := make([]ReleaseInfo, 0, len(raw))
	for _, r := range raw {
		if r.Draft {
			continue
		}
		ver := strings.TrimPrefix(r.TagName, "v")
		wantName := expectedAssetName(ver, runtime.GOOS, runtime.GOARCH)
		info := ReleaseInfo{
			TagName:     r.TagName,
			Version:     ver,
			Name:        r.Name,
			PublishedAt: r.PublishedAt,
			Body:        r.Body,
		}
		for _, a := range r.Assets {
			if a.Name == wantName {
				info.Asset = &ReleaseAsset{
					Name:        a.Name,
					DownloadURL: a.BrowserDownloadURL,
					Size:        a.Size,
					Digest:      a.Digest,
				}
				info.Compatible = true
			}
			if a.Name == "SHA256SUMS-"+ver {
				info.Checksums = &ReleaseAsset{
					Name:        a.Name,
					DownloadURL: a.BrowserDownloadURL,
					Size:        a.Size,
					Digest:      a.Digest,
				}
			}
		}
		out = append(out, info)
	}
	return out, nil
}

func expectedAssetName(ver, goos, goarch string) string {
	ext := ".tar.gz"
	if goos == "windows" {
		ext = ".zip"
	}
	return fmt.Sprintf("yamabiko-%s-%s-%s%s", ver, goos, goarch, ext)
}

// InstallRelease downloads a verified official Yamabiko release, probes it, and activates it atomically.
func (u *Updater) InstallRelease(ctx context.Context, tagName string, activate bool) (storage.EngineVersion, error) {
	releases, err := u.ListReleases(ctx)
	if err != nil {
		return storage.EngineVersion{}, err
	}
	var target *ReleaseInfo
	for i := range releases {
		if releases[i].TagName == tagName || releases[i].Version == strings.TrimPrefix(tagName, "v") {
			target = &releases[i]
			break
		}
	}
	if target == nil || target.Asset == nil {
		return storage.EngineVersion{}, fmt.Errorf("未找到适用于 %s/%s 的官方 Yamabiko 版本 %s", runtime.GOOS, runtime.GOARCH, tagName)
	}
	if target.Checksums == nil && target.Asset.Digest == "" {
		return storage.EngineVersion{}, errors.New("官方 Release 缺少 SHA256SUMS 校验文件，已拒绝安装")
	}

	// Verify download URLs are trusted HTTPS GitHub hosts.
	if err := validateTrustedURL(target.Asset.DownloadURL); err != nil {
		return storage.EngineVersion{}, err
	}

	expectedSHA := strings.TrimPrefix(strings.ToLower(target.Asset.Digest), "sha256:")
	if target.Checksums != nil {
		if err := validateTrustedURL(target.Checksums.DownloadURL); err != nil {
			return storage.EngineVersion{}, err
		}
		sumBytes, err := u.downloadBytes(ctx, target.Checksums.DownloadURL, 1<<20)
		if err != nil {
			return storage.EngineVersion{}, fmt.Errorf("下载校验文件失败: %w", err)
		}
		parsedSHA, ok := parseSHA256Sums(string(sumBytes), target.Asset.Name)
		if !ok {
			return storage.EngineVersion{}, fmt.Errorf("校验文件中未找到 %s 的摘要", target.Asset.Name)
		}
		expectedSHA = parsedSHA
	}

	tmpDir, err := os.MkdirTemp(u.paths.Temp, "yb-install-*")
	if err != nil {
		return storage.EngineVersion{}, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	archivePath := filepath.Join(tmpDir, filepath.Base(target.Asset.Name))
	gotSHA, err := u.downloadFileWithSHA(ctx, target.Asset.DownloadURL, archivePath, maxArchiveBytes)
	if err != nil {
		return storage.EngineVersion{}, fmt.Errorf("下载归档失败: %w", err)
	}
	if !strings.EqualFold(gotSHA, expectedSHA) {
		return storage.EngineVersion{}, fmt.Errorf("SHA-256 校验失败: 预期 %s，实际 %s", expectedSHA, gotSHA)
	}

	binName := "yamabiko"
	if runtime.GOOS == "windows" {
		binName = "yamabiko.exe"
	}
	destDir := filepath.Join(u.paths.Engines, target.Version)
	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return storage.EngineVersion{}, err
	}
	stageBin := filepath.Join(tmpDir, binName)
	if strings.HasSuffix(target.Asset.Name, ".zip") {
		err = extractFromZip(archivePath, binName, stageBin)
	} else {
		err = extractFromTarGz(archivePath, binName, stageBin)
	}
	if err != nil {
		return storage.EngineVersion{}, fmt.Errorf("解压失败: %w", err)
	}
	if err := os.Chmod(stageBin, 0o755); err != nil {
		return storage.EngineVersion{}, err
	}

	info, err := engine.ProbeBinary(ctx, stageBin)
	if err != nil {
		return storage.EngineVersion{}, fmt.Errorf("校验解压后的引擎失败: %w", err)
	}
	binSHA, err := engine.FileSHA256(stageBin)
	if err != nil {
		return storage.EngineVersion{}, err
	}

	finalBin := filepath.Join(destDir, binName)
	if err := copyFileAtomic(stageBin, finalBin, 0o755); err != nil {
		return storage.EngineVersion{}, err
	}

	prevActive, hasPrev := u.getActive()
	rec := storage.EngineVersion{
		Version:      info.Version,
		Path:         finalBin,
		SHA256:       binSHA,
		WireProtocol: info.WireProtocol,
		FECKernel:    info.FECKernel,
		Source:       "official",
		InstalledAt:  time.Now().UTC().Format(time.RFC3339),
	}
	if rec.Version == "" {
		rec.Version = target.Version
	}
	if err := u.db.UpsertEngineVersion(rec); err != nil {
		return storage.EngineVersion{}, err
	}
	if activate {
		if _, err := u.ActivateVersion(ctx, rec.Version); err != nil {
			if hasPrev {
				_, _ = u.db.SetActiveEngineVersion(prevActive.Version)
			}
			return storage.EngineVersion{}, fmt.Errorf("激活新版本失败（已回滚）: %w", err)
		}
		rec.Active = true
	}
	return rec, nil
}

// RegisterLocalBinary verifies an existing local Yamabiko executable and registers it.
func (u *Updater) RegisterLocalBinary(ctx context.Context, binPath string, activate bool) (storage.EngineVersion, error) {
	abs, err := filepath.Abs(strings.TrimSpace(binPath))
	if err != nil {
		return storage.EngineVersion{}, err
	}
	info, err := engine.ProbeBinary(ctx, abs)
	if err != nil {
		return storage.EngineVersion{}, err
	}
	sha, err := engine.FileSHA256(abs)
	if err != nil {
		return storage.EngineVersion{}, err
	}
	ver := info.Version
	if ver == "" {
		ver = "local-" + sha[:8]
	}
	rec := storage.EngineVersion{
		Version:      ver,
		Path:         abs,
		SHA256:       sha,
		WireProtocol: info.WireProtocol,
		FECKernel:    info.FECKernel,
		Source:       "local",
		InstalledAt:  time.Now().UTC().Format(time.RFC3339),
	}
	if err := u.db.UpsertEngineVersion(rec); err != nil {
		return storage.EngineVersion{}, err
	}
	if activate {
		if _, err := u.ActivateVersion(ctx, ver); err != nil {
			return storage.EngineVersion{}, err
		}
		rec.Active = true
	}
	return rec, nil
}

// ActivateVersion probes a registered version and marks it active (keeps previous active on error).
func (u *Updater) ActivateVersion(ctx context.Context, version string) (storage.EngineVersion, error) {
	versions, err := u.db.ListEngineVersions()
	if err != nil {
		return storage.EngineVersion{}, err
	}
	var target *storage.EngineVersion
	for i := range versions {
		if versions[i].Version == version {
			target = &versions[i]
			break
		}
	}
	if target == nil {
		return storage.EngineVersion{}, fmt.Errorf("未找到已安装的引擎版本 %s", version)
	}
	if _, err := engine.ProbeBinary(ctx, target.Path); err != nil {
		return storage.EngineVersion{}, fmt.Errorf("目标引擎验证失败，保持原版本不变: %w", err)
	}
	return u.db.SetActiveEngineVersion(version)
}

func (u *Updater) getActive() (storage.EngineVersion, bool) {
	v, err := u.db.GetActiveEngineVersion()
	if err != nil {
		return storage.EngineVersion{}, false
	}
	return v, true
}

func validateTrustedURL(raw string) error {
	pu, err := url.Parse(raw)
	if err != nil || pu.Scheme != "https" {
		return errors.New("仅允许通过 HTTPS 从可信官方仓库下载")
	}
	if !trustedDownloadHosts[strings.ToLower(pu.Hostname())] {
		return fmt.Errorf("非可信下载域名: %s", pu.Hostname())
	}
	return nil
}

func (u *Updater) downloadBytes(ctx context.Context, dlURL string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "TsubasaManager/1.0")
	resp, err := u.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

func (u *Updater) downloadFileWithSHA(ctx context.Context, dlURL, dest string, limit int64) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "TsubasaManager/1.0")
	resp, err := u.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	w := io.MultiWriter(f, h)
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return "", err
	}
	if n > limit {
		return "", errors.New("下载文件超出大小限制")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func parseSHA256Sums(content, targetFile string) (string, bool) {
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := strings.ToLower(fields[0])
		name := strings.TrimPrefix(fields[1], "*")
		if name == targetFile && len(sum) == 64 {
			return sum, true
		}
	}
	return "", false
}

func extractFromTarGz(archivePath, targetBase, dest string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		clean := filepath.Clean(hdr.Name)
		if strings.Contains(clean, "..") || hdr.Typeflag != tar.TypeReg {
			continue
		}
		if filepath.Base(clean) == targetBase {
			out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
			if err != nil {
				return err
			}
			_, cerr := io.Copy(out, io.LimitReader(tr, maxBinaryBytes))
			_ = out.Close()
			return cerr
		}
	}
	return fmt.Errorf("归档中未找到 %s", targetBase)
}

func extractFromZip(archivePath, targetBase, dest string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		clean := filepath.Clean(f.Name)
		if strings.Contains(clean, "..") || f.FileInfo().IsDir() {
			continue
		}
		if strings.EqualFold(filepath.Base(clean), targetBase) {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
			if err != nil {
				_ = rc.Close()
				return err
			}
			_, cerr := io.Copy(out, io.LimitReader(rc, maxBinaryBytes))
			_ = out.Close()
			_ = rc.Close()
			return cerr
		}
	}
	return fmt.Errorf("ZIP 中未找到 %s", targetBase)
}

func copyFileAtomic(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".bin-*")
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
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(dst)
		if err2 := os.Rename(tmpName, dst); err2 != nil {
			return err
		}
	}
	cleanup = false
	return nil
}
