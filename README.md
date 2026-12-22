# Tsubasa Manager

**Node manager and local/LAN subscription bridge for the Tsubasa protocol.**  
中文文档请见 [`README.zh-CN.md`](README.zh-CN.md)。

Tsubasa Manager is a single self-contained executable (Go + embedded Vue 3 / Naive UI + pure-Go SQLite) that orchestrates official **Yamabiko** client subprocesses so existing proxy clients (**Clash Verge Rev**, **Mihomo**, **OpenClash**, **v2rayNG**, **sing-box**) can use Tsubasa exits without patching their cores.

> **License Boundary:** Tsubasa Manager is **MIT-licensed**. Upstream **Tsubasa** and **Yamabiko** use **PolyForm Noncommercial 1.0.0** and are **never** imported, copied, or bundled into this repository or release binaries. Yamabiko runs purely as an independent external subprocess. See [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md).

## Highlights

- **Single Binary, Zero Runtime Deps**: Embedded web UI, pure-Go SQLite (`modernc.org/sqlite`), AES-256-GCM at-rest secret encryption.
- **Full Node Lifecycle**: Official `tsubasa://` URI, Base64, Yamabiko TOML, and QR image import; automatic `nodes` -> single-node `exits` conversion with explicit compatibility warnings; persistent SOCKS5 (`21000-21999`) & control port (`22000-22999`) allocation.
- **Three Runtime Modes**: `manual`, `all`, and `on_demand` (stable frontend supporting TCP CONNECT, HTTP CONNECT, and SOCKS5 `UDP ASSOCIATE`, `singleflight` startup coalescing, and idle auto-reap).
- **Multi-Client Subscription Distribution**: Clash YAML, Mihomo YAML (with `tun.route-exclude-address`), Proxy Provider, idempotent Clash Verge Rev extend script (`verge.js`), v2rayNG Base64 `socks://`, and sing-box v1.14 JSON.
- **LAN Sharing & Device Auth**: Uses Yamabiko's `[socks-keys]` (`yb_` 256-bit Crockford Base32 + CRC-32) with 2-second hot-reload and independent per-device subscription tokens.
- **Honest Telemetry & Real Probing**: Reads measured RTT, inbound raw loss estimate, and FEC recovery counts straight from Yamabiko `/status` without fabricating unexposed counters; probes traverse the real SOCKS5 proxy.
- **Strict Secret Isolation**: Passwords are never written to TOML, CLI args, exported subscriptions, or logs — injected solely via `TSUBASA_PASSWORD`. Admin (`:18080`) and subscription (`:18081`) auth are completely separate.

## Quick Start

```bash
# Build frontend + Linux (amd64/arm64) + Windows (amd64) binaries
bash scripts/build-all.sh

# Run Go unit tests with race detector
go test -race ./...

# Run locally (auto-detects yamabiko in PATH or current directory)
./dist/tsubasa-manager-linux-amd64 -data ./data -no-browser
```

On Windows, double-click `tsubasa-manager-windows-amd64.exe` — it starts on `127.0.0.1:18080` and opens your default browser automatically.

## Documentation

- [`docs/install.md`](docs/install.md) — Installation & Docker guide
- [`docs/clash-guide.md`](docs/clash-guide.md) — Clash Verge Rev / Mihomo / OpenClash & TUN anti-loop guide
- [`docs/server-setup.md`](docs/server-setup.md) — Companion `tsubasa-tun` server guide
- [`docs/api.md`](docs/api.md) — REST, SSE & subscription endpoints
- [`docs/architecture.md`](docs/architecture.md) — System & security architecture
- [`docs/research.md`](docs/research.md) — Upstream v310.29 research notes
- [`docs/test-report.md`](docs/test-report.md) — Test & verification report
- [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) — Third-party licenses & notices