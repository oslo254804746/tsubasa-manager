package api

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxExternalUIBytes     = 50 << 20  // 50 MiB download limit
	maxExternalUIUnpacked  = 200 << 20 // 200 MiB total unpacked limit
	maxExternalUIFiles     = 5000
	maxExternalUIRedirects = 10
)

// EnsureExternalUI guarantees dir contains an index.html when configured.
// If dir is empty it returns ("", nil). If index.html is missing and dlURL is set,
// it downloads (max 50MB, HTTP/HTTPS only) and safely extracts a .zip or .tar.gz/.tgz archive.
func EnsureExternalUI(ctx context.Context, dir, dlURL string) (string, error) {
	dir = strings.TrimSpace(dir)
	dlURL = strings.TrimSpace(dlURL)
	if dir == "" {
		return "", nil
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		absDir = dir
	}
	if fi, err := os.Stat(filepath.Join(absDir, "index.html")); err == nil && !fi.IsDir() {
		return absDir, nil
	}
	if dlURL == "" {
		return "", fmt.Errorf("external_ui 目录 %s 缺少 index.html 且未配置 external_ui_url", absDir)
	}
	parsedURL, err := url.Parse(dlURL)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return "", errors.New("external_ui_url 必须是有效的 HTTP/HTTPS 地址")
	}

	client := &http.Client{
		Timeout: 90 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxExternalUIRedirects {
				return errors.New("下载 external_ui 重定向次数过多")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("external_ui 下载仅支持 HTTP/HTTPS 协议")
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return "", fmt.Errorf("构造 external_ui 下载请求失败: %w", err)
	}
	req.Header.Set("User-Agent", "TsubasaManager/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载 external_ui 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载 external_ui 失败: HTTP %d", resp.StatusCode)
	}

	parentDir := filepath.Dir(absDir)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return "", fmt.Errorf("创建 external_ui 父目录失败: %w", err)
	}
	stageDir, err := os.MkdirTemp(parentDir, ".external-ui-*")
	if err != nil {
		return "", fmt.Errorf("创建 external_ui 临时目录失败: %w", err)
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	archivePath := filepath.Join(stageDir, "bundle.archive")
	headerBuf, err := downloadWithLimit(resp.Body, archivePath, maxExternalUIBytes)
	if err != nil {
		return "", fmt.Errorf("下载 external_ui 归档失败: %w", err)
	}

	extractDir := filepath.Join(stageDir, "extracted")
	if err := os.MkdirAll(extractDir, 0o755); err != nil {
		return "", err
	}

	lowerPath := strings.ToLower(parsedURL.Path)
	lowerCD := strings.ToLower(resp.Header.Get("Content-Disposition"))
	switch {
	case isZipMagic(headerBuf) || strings.HasSuffix(lowerPath, ".zip") || strings.Contains(lowerCD, ".zip"):
		if err := extractExternalUIZip(archivePath, extractDir); err != nil {
			return "", err
		}
	case isGzipMagic(headerBuf) || strings.HasSuffix(lowerPath, ".tar.gz") || strings.HasSuffix(lowerPath, ".tgz") || strings.Contains(lowerCD, ".tar.gz") || strings.Contains(lowerCD, ".tgz"):
		if err := extractExternalUITarGz(archivePath, extractDir); err != nil {
			return "", err
		}
	default:
		return "", errors.New("不支持的 external_ui 归档格式（仅支持 .zip、.tar.gz、.tgz）")
	}

	rootDir, err := findExternalUIRoot(extractDir)
	if err != nil {
		return "", err
	}

	// Atomically swap into absDir with rollback on failure.
	backupDir := ""
	if _, statErr := os.Stat(absDir); statErr == nil {
		backupDir = filepath.Join(parentDir, fmt.Sprintf(".external-ui-bak-%d", time.Now().UnixNano()))
		if err := os.Rename(absDir, backupDir); err != nil {
			return "", fmt.Errorf("备份现有 external_ui 目录失败: %w", err)
		}
	}
	if err := os.Rename(rootDir, absDir); err != nil {
		if backupDir != "" {
			_ = os.Rename(backupDir, absDir)
		}
		return "", fmt.Errorf("部署 external_ui 目录失败: %w", err)
	}
	if backupDir != "" {
		_ = os.RemoveAll(backupDir)
	}
	return absDir, nil
}

func downloadWithLimit(src io.Reader, dstPath string, maxBytes int64) ([]byte, error) {
	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	limited := io.LimitReader(src, maxBytes+1)
	var magic [4]byte
	magicLen := 0
	buf := make([]byte, 32*1024)
	var total int64
	for {
		n, rerr := limited.Read(buf)
		if n > 0 {
			if magicLen < len(magic) {
				cp := copy(magic[magicLen:], buf[:n])
				magicLen += cp
			}
			total += int64(n)
			if total > maxBytes {
				return nil, fmt.Errorf("归档大小超过上限 (%d MiB)", maxBytes>>20)
			}
			if _, werr := f.Write(buf[:n]); werr != nil {
				return nil, werr
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, rerr
		}
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	return magic[:magicLen], nil
}

func isZipMagic(b []byte) bool {
	return len(b) >= 4 && (bytes.Equal(b[:4], []byte{'P', 'K', 0x03, 0x04}) || bytes.Equal(b[:4], []byte{'P', 'K', 0x05, 0x06}) || bytes.Equal(b[:4], []byte{'P', 'K', 0x07, 0x08}))
}

func isGzipMagic(b []byte) bool {
	return len(b) >= 2 && b[0] == 0x1f && b[1] == 0x8b
}

func safeExtractPath(baseDir, entryName string) (string, error) {
	norm := strings.ReplaceAll(entryName, "\\", "/")
	if norm == "" || strings.HasPrefix(norm, "/") {
		return "", fmt.Errorf("拒绝非法压缩包路径: %q", entryName)
	}
	clean := filepath.Clean(filepath.FromSlash(norm))
	if clean == "." {
		return baseDir, nil
	}
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("拒绝路径穿越条目: %q", entryName)
	}
	target := filepath.Join(baseDir, clean)
	rel, err := filepath.Rel(baseDir, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("拒绝越界压缩包路径: %q", entryName)
	}
	return target, nil
}

func extractExternalUIZip(archivePath, destDir string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("打开 zip 归档失败: %w", err)
	}
	defer zr.Close()

	var totalBytes int64
	for i, f := range zr.File {
		if i >= maxExternalUIFiles {
			return errors.New("压缩包文件数量超过安全上限")
		}
		if f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		target, err := safeExtractPath(destDir, f.Name)
		if err != nil {
			return err
		}
		if target == destDir {
			continue
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		written, werr := copyFileLimited(rc, target, maxExternalUIUnpacked-totalBytes)
		_ = rc.Close()
		if werr != nil {
			return werr
		}
		totalBytes += written
	}
	return nil
}

func extractExternalUITarGz(archivePath, destDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("解压 gzip 失败: %w", err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	var totalBytes int64
	count := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("读取 tar 条目失败: %w", err)
		}
		count++
		if count > maxExternalUIFiles {
			return errors.New("压缩包文件数量超过安全上限")
		}
		target, err := safeExtractPath(destDir, hdr.Name)
		if err != nil {
			return err
		}
		if target == destDir {
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			written, werr := copyFileLimited(tr, target, maxExternalUIUnpacked-totalBytes)
			if werr != nil {
				return werr
			}
			totalBytes += written
		default:
			// Ignore symlinks, hardlinks, devices, FIFOs, and PAX headers.
		}
	}
}

func copyFileLimited(src io.Reader, dstPath string, remaining int64) (int64, error) {
	if remaining < 0 {
		return 0, errors.New("解压后体积超过安全上限")
	}
	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, err
	}
	defer out.Close()

	n, err := io.Copy(out, io.LimitReader(src, remaining+1))
	if err != nil {
		return 0, err
	}
	if n > remaining {
		return 0, errors.New("解压后体积超过安全上限")
	}
	if err := out.Close(); err != nil {
		return 0, err
	}
	return n, nil
}

func findExternalUIRoot(extractDir string) (string, error) {
	if fi, err := os.Stat(filepath.Join(extractDir, "index.html")); err == nil && !fi.IsDir() {
		return extractDir, nil
	}
	entries, err := os.ReadDir(extractDir)
	if err != nil {
		return "", err
	}
	var dirs []string
	for _, e := range entries {
		if e.Name() == "__MACOSX" {
			continue
		}
		if e.IsDir() {
			dirs = append(dirs, filepath.Join(extractDir, e.Name()))
		}
	}
	if len(dirs) == 1 {
		if fi, err := os.Stat(filepath.Join(dirs[0], "index.html")); err == nil && !fi.IsDir() {
			return dirs[0], nil
		}
	}
	return "", errors.New("external_ui 归档中未找到 index.html")
}
