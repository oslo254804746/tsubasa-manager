#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${VERSION:-0.1.0}"
LDFLAGS="-s -w -X main.Version=${VERSION}"

echo "==> Building frontend..."
(cd "${ROOT}/web" && npm run build)

mkdir -p "${ROOT}/dist"
targets=(
  "linux amd64 tsubasa-manager-linux-amd64"
  "linux arm64 tsubasa-manager-linux-arm64"
  "windows amd64 tsubasa-manager-windows-amd64.exe"
)

for t in "${targets[@]}"; do
  read -r goos goarch out <<<"${t}"
  echo "==> Building ${out} (${goos}/${goarch})..."
  CGO_ENABLED=0 GOOS="${goos}" GOARCH="${goarch}" \
    go build -C "${ROOT}" -trimpath -ldflags="${LDFLAGS}" -o "${ROOT}/dist/${out}" ./cmd/manager
done

(cd "${ROOT}/dist" && sha256sum tsubasa-manager-linux-amd64 tsubasa-manager-linux-arm64 tsubasa-manager-windows-amd64.exe > SHA256SUMS.txt)
echo "==> Done:"
ls -lh "${ROOT}/dist"
