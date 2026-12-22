#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DASH_DIR="${ROOT}/dashboard"
DIST_DIR="${ROOT}/dist"
ZIP_NAME="tsubasa-dashboard.zip"
ZIP_PATH="${DIST_DIR}/${ZIP_NAME}"

if [[ ! -d "${DASH_DIR}" ]]; then
  echo "ERROR: dashboard directory not found at ${DASH_DIR}" >&2
  exit 1
fi

if [[ "${SKIP_BUILD:-0}" != "1" ]]; then
  if [[ "${SKIP_INSTALL:-0}" != "1" ]]; then
    echo "==> Installing dashboard dependencies..."
    (cd "${DASH_DIR}" && npm ci)
  fi
  echo "==> Building dashboard..."
  (cd "${DASH_DIR}" && npm run build)
fi

if [[ ! -f "${DASH_DIR}/dist/index.html" ]]; then
  echo "ERROR: ${DASH_DIR}/dist/index.html not found; build may have failed" >&2
  exit 1
fi

mkdir -p "${DIST_DIR}"
rm -f "${ZIP_PATH}"

echo "==> Packaging ${ZIP_NAME}..."
if command -v zip >/dev/null 2>&1; then
  (cd "${DASH_DIR}/dist" && zip -r -q "${ZIP_PATH}" .)
else
  python3 - "${DASH_DIR}/dist" "${ZIP_PATH}" <<'PY'
import os
import sys
import zipfile

src_dir, zip_path = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(zip_path, "w", compression=zipfile.ZIP_DEFLATED) as zf:
    for root, dirs, files in os.walk(src_dir):
        dirs.sort()
        for name in sorted(files):
            full = os.path.join(root, name)
            arc = os.path.relpath(full, src_dir)
            zf.write(full, arc)
PY
fi

if command -v sha256sum >/dev/null 2>&1; then
  HASH_LINE="$(cd "${DIST_DIR}" && sha256sum "${ZIP_NAME}")"
else
  HASH_LINE="$(cd "${DIST_DIR}" && shasum -a 256 "${ZIP_NAME}")"
fi

if [[ -f "${DIST_DIR}/SHA256SUMS.txt" ]]; then
  grep -vE "[[:space:]]${ZIP_NAME}$" "${DIST_DIR}/SHA256SUMS.txt" > "${DIST_DIR}/SHA256SUMS.txt.tmp" || true
  mv "${DIST_DIR}/SHA256SUMS.txt.tmp" "${DIST_DIR}/SHA256SUMS.txt"
  echo "${HASH_LINE}" >> "${DIST_DIR}/SHA256SUMS.txt"
else
  echo "${HASH_LINE}" > "${DIST_DIR}/SHA256SUMS.txt"
fi

echo "==> Done:"
ls -lh "${ZIP_PATH}"
echo "==> SHA256: ${HASH_LINE}"
