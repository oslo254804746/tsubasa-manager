#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${VERSION:-0.2.0}"
LDFLAGS="-s -w -X main.Version=${VERSION}"

mkdir -p "${ROOT}/dist"
targets=(
  "linux amd64 tsubasa-manager-linux-amd64"
  "linux arm64 tsubasa-manager-linux-arm64"
  "windows amd64 tsubasa-manager-windows-amd64.exe"
  "darwin amd64 tsubasa-manager-darwin-amd64"
  "darwin arm64 tsubasa-manager-darwin-arm64"
)

out_files=()
for t in "${targets[@]}"; do
  read -r goos goarch out <<<"${t}"
  echo "==> Building ${out} (${goos}/${goarch})..."
  CGO_ENABLED=0 GOOS="${goos}" GOARCH="${goarch}" \
    go build -C "${ROOT}" -trimpath -ldflags="${LDFLAGS}" -o "${ROOT}/dist/${out}" ./cmd/manager
  out_files+=("${out}")
done

if command -v sha256sum >/dev/null 2>&1; then
  (cd "${ROOT}/dist" && sha256sum "${out_files[@]}" > SHA256SUMS.txt)
else
  (cd "${ROOT}/dist" && shasum -a 256 "${out_files[@]}" > SHA256SUMS.txt)
fi

echo "==> Done:"
ls -lh "${ROOT}/dist"
