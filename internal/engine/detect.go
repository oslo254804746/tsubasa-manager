package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var reVersionLine = regexp.MustCompile(`^yamabiko\s+([^\s]+)\s+\(wire protocol\s+(\d+);\s+[^\s]+\s+([^/\s]+)/([^;\s]+);\s+fec\s+([^)\s]+)\)`)

// ProbeBinary validates that path is a genuine Yamabiko executable by running `-version`.
func ProbeBinary(ctx context.Context, path string) (EngineInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return EngineInfo{}, fmt.Errorf("引擎文件不可访问: %w", err)
	}
	if info.IsDir() {
		return EngineInfo{}, fmt.Errorf("路径是目录而非可执行文件: %s", path)
	}
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(pctx, path, "-version")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return EngineInfo{}, fmt.Errorf("执行 -version 失败: %w (%s)", err, strings.TrimSpace(out.String()))
	}
	line := strings.TrimSpace(out.String())
	if first, _, ok := strings.Cut(line, "\n"); ok {
		line = strings.TrimSpace(first)
	}
	if !strings.HasPrefix(line, "yamabiko ") {
		return EngineInfo{}, fmt.Errorf("不是有效的 Yamabiko 可执行文件（输出: %q）", line)
	}
	res := EngineInfo{
		Path:    path,
		RawLine: line,
	}
	if m := reVersionLine.FindStringSubmatch(line); len(m) == 6 {
		res.Version = m[1]
		res.WireProtocol, _ = strconv.Atoi(m[2])
		res.OS = m[3]
		res.Arch = m[4]
		res.FECKernel = m[5]
	} else {
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			res.Version = fields[1]
		}
	}
	return res, nil
}

// FileSHA256 computes the lowercase hex SHA-256 digest of a file.
func FileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// DetectSystemBinary searches PATH and common directories for an installed yamabiko binary.
func DetectSystemBinary(extraDirs ...string) string {
	names := []string{"yamabiko", "yamabiko.exe"}
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	for _, dir := range extraDirs {
		if dir == "" {
			continue
		}
		for _, n := range names {
			p := dir + string(os.PathSeparator) + n
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
				return p
			}
		}
	}
	return ""
}
