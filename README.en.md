# Tsubasa Manager

**Pure-Go, Config-First Tsubasa node orchestrator, unified SOCKS5/HTTP(+TLS) gateway, and multi-client subscription bridge.**  
[简体中文](README.md) | English | [Clash Verge Rev Guide](docs/clash-guide.md) | [Server Setup](docs/server-setup.md) | [Installation](docs/install.md)

Tsubasa Manager (`v0.2.0`) adopts a Clash/Mihomo-style **3-layer decoupled architecture**: a **100% pure-Go core (zero Node.js build dependency)** with `config.yaml` as the single source of truth, a unified Local / LAN / Public Bridge gateway (supporting custom username/password, `yb_` keys, and TLS 1.2+), and a standard **External Controller API ([`docs/openapi.yaml`](docs/openapi.yaml))** consumable by the optional decoupled Standard Dashboard (`dashboard/`) or any third-party tool. By orchestrating official **Yamabiko** external subprocesses, existing proxy clients (**Clash Verge Rev**, **Mihomo**, **OpenClash**, **v2rayNG**, **sing-box**) can use Tsubasa exits **without patching or replacing their cores**.

> **License Boundary:** Tsubasa Manager is **MIT-licensed**. Upstream **Tsubasa** and **Yamabiko** use **PolyForm Noncommercial 1.0.0** and are **never** imported, copied, or bundled into this repository or release binaries. Yamabiko runs purely as an independent external subprocess (auto-downloaded with SHA-256 verification via `engine.auto_download: true` or imported locally). See [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md).

---

## 3-Layer Decoupled Architecture

Because Mihomo / Clash / sing-box / v2rayNG do not natively implement `type: tsubasa`, Tsubasa Manager bridges each Tsubasa exit to a persistent standard **SOCKS5 / HTTP CONNECT (+ optional TLS)** port (`21000–21999`), then publishes ready-to-import client subscriptions or declarative static `exports:` with TUN anti-loop rules:

```text
  Optional Standard Dashboard (dashboard/ | GitHub Pages | /ui/) / 3rd-Party TUIs
                   │  Authorization: Bearer <api.secret>  (CORS + PNA)
                   ▼
  ┌─────────────────────────────────────────────────────────────────────┐
  │ 1. Pure-Go Core: tsubasa-manager (zero Node.js build dep)           │
  │    - config.yaml SSOT (${ENV} expansion + AST-preserving 0600 save) │
  │    - Controller API (:18080) & isolated Sub Server (:18081, Token)  │
  │    - CLI: init / export / config export / status / probe / version  │
  └────────────────────────────┬────────────────────────────────────────┘
                               │ TSUBASA_PASSWORD env var + loopback IPC
  ┌────────────────────────────▼────────────────────────────────────────┐
  │ 2. Unified Frontend Gateway: local | lan | public Bridge            │
  │    - RFC 1929 username/password + yb_ keys + HTTP Basic auth        │
  │    - Optional TLS 1.2+ (custom cert or ECDSA P-256 self-signed)     │
  │    - on_demand lazy start & idle reap / direct zero-hop fast path   │
  └────────────────────────────┬────────────────────────────────────────┘
                               │ Standard SOCKS5 (TCP + UDP)
                               ▼
                     yamabiko subprocess (single-node exits)
                               │ Tsubasa UDP + FEC/HARQ + Obfs
                               ▼
                     Remote tsubasa-tun exit server (:15300)
```

- **Direct zero-hop path** (`manual` / `all` without `public`, TLS, or custom non-`yb_` passwords): Clash talks directly to the `yamabiko` subprocess SOCKS5 port with zero extra hop.
- **Unified gateway path** (automatically engaged for `on_demand`, `public` Bridge, TLS, or custom passwords): Manager holds the stable `21000–21999` listener for auth, TLS termination, and `singleflight`-coalesced lazy startup while `yamabiko` binds only to an ephemeral loopback port.
- **When Tsubasa shines**: It cannot beat physical speed-of-light RTT on a clean link, but on **high-RTT, packet-lossy, drop-window, or evening-congested routes** where plain TCP stalls or times out, Tsubasa's UDP + adaptive FEC/HARQ + `streams` + multi-path ECMP (`paths`) keeps throughput and connections alive.

---

## Web UI & Clash Verge Rev Showcase

The screenshots below showcase the optional standalone **Standard Dashboard** (`dashboard/`) and live Clash Verge Rev integration:

### 1. Overview Dashboard
Real-time node health, application-layer throughput chart, Yamabiko `/status` RTT/loss telemetry, and event stream:

![Tsubasa Manager Overview](docs/images/ui-overview.png)

### 2. Node Management & Engine Manager
Import `tsubasa://` share links, Base64 lists, Yamabiko TOML, or QR codes; persistent SOCKS5 port allocation (`21000–21999`), one-click start/stop/probe, and SHA-256 verified official Yamabiko binary management:

![Node Management](docs/images/ui-nodes.png)

![Engine Management](docs/images/ui-engine.png)

### 3. Multi-Client Subscription Distribution
One-click export for **Clash Verge Rev**, **Mihomo**, **OpenClash**, **v2rayNG**, and **sing-box**, supporting `local`, `lan`, and `public` Bridge modes with TLS status indicators:

![Subscription Distribution - Clash YAML](docs/images/ui-distribution.png)

Already have an existing Clash Verge Rev airport subscription? Switch to **Clash Verge Extend Script (JS)** to merge Tsubasa nodes idempotently without touching your existing rules or leaking Tsubasa passwords:

![Subscription Distribution - Clash Verge Rev Extend Script](docs/images/ui-distribution-verge.png)

### 4. Working Inside Clash Verge Rev
After importing the full subscription or pasting the extend script into Clash Verge Rev, Tsubasa nodes appear immediately alongside your existing proxies with **SOCKS5 + UDP**, `URLTest`, and `Fallback` groups ready to use:

![Clash Verge Rev Proxies](docs/images/clash-verge-proxies.png)

### 5. Honest Telemetry & Network Monitor
Every metric displayed is read directly from Yamabiko's local `/status` control plane (RTT, inbound raw loss estimate, FEC recovery counters, post-quantum `PQ` status) — unexposed upstream counters are explicitly marked rather than fabricated:

![Network Monitor](docs/images/ui-monitor.png)

---

## Core Highlights

- **Pure-Go, Config-First Core**: Zero Node.js dependency to build or run core. `config.yaml` is the single source of truth (`${VAR}` / `${VAR:-default}` expansion) with AST-preserving atomic `0600` write-back that retains comments and placeholders; SQLite holds runtime state and encrypted secrets. Supports headless operation (`api.enabled: false`) and declarative static `exports:`.
- **Full CLI Toolkit**: Built-in `init`, `export`, `config export`, `status`, `probe`, and `version` subcommands (including one-shot migration from `v0.1` SQLite databases to YAML).
- **Clash/Mihomo-Style External Controller API**: Stateless `api.secret` Bearer auth (loopback allowed without secret; mandatory secret on non-loopback binds), CORS + Private Network Access support, complete **[OpenAPI 3.0.3 spec](docs/openapi.yaml)**, and optional `/ui/` hosting via `api.external_ui` / `api.external_ui_url`.
- **Public Bridge & TLS Gateway**: Supports `local`, `lan`, and `public` modes, RFC 1929 custom username/password + `yb_` Crockford Base32 keys + HTTP CONNECT Basic auth, and **TLS 1.2+** (custom cert/key or auto-generated 10-year ECDSA P-256 self-signed cert with SHA-256 fingerprint). `public` mode enforces mandatory credentials and automatically sets anti-loop bypass rules to the remote Bridge host. *Honest note:* per RFC 1928, SOCKS5 `UDP ASSOCIATE` negotiates a separate raw UDP relay socket, so UDP datagrams are not TLS/DTLS-wrapped; see [`docs/architecture.md`](docs/architecture.md).
- **Multi-Client Subscription Export**: Clash YAML, Mihomo YAML (with `tun.route-exclude-address` and TLS fingerprint), Proxy Provider, idempotent `verge.js` extend script, v2rayNG Base64 `socks://` (only without gateway TLS), and sing-box v1.12+/v1.14 JSON (`type: "http"` + `tls` when TLS is enabled).
- **Verified Engine & Secret Isolation**: `engine.auto_download: true` downloads and SHA-256 verifies official Yamabiko releases automatically. Node passwords and `api.secret` are encrypted at rest with AES-256-GCM; node passwords are injected strictly via `TSUBASA_PASSWORD`. Controller API and subscription tokens are strictly isolated.

---

## Quick Start

### 1. Config-First Initialization (Local Mode)

```bash
# Generate a commented config.yaml (mode 0600, engine.auto_download: true)
./tsubasa-manager init -o config.yaml --uri "tsubasa://PASSWORD@203.0.113.1:15300?transport=udp&obfs=tls#Tokyo"

# Start the core daemon (auto-detects or SHA-256 downloads yamabiko)
./tsubasa-manager -config config.yaml -data ./data

# Inspect status, run TCP/UDP probes, or export configs offline
./tsubasa-manager status -config config.yaml
./tsubasa-manager probe -config config.yaml all
./tsubasa-manager export -config config.yaml --format mihomo -o ./mihomo.yaml
```

### 2. Public Bridge + TLS SOCKS5/HTTP

```bash
# Auto-generates api.secret, default user password, and ECDSA P-256 self-signed TLS config
./tsubasa-manager init -o config.yaml --public --tls --host edge.example.com --user alice
./tsubasa-manager -config config.yaml -data ./data
```

### 3. Optional Standard Dashboard (`dashboard/`)

- **Hosted on Core (`/ui/`)**: Set `api.external_ui: ./ui` (and optionally `api.external_ui_url` pointing to the `tsubasa-dashboard.zip` release archive) in `config.yaml`, then open `http://127.0.0.1:18080/ui/`.
- **Standalone / Multi-Backend**: Run `cd dashboard && npm ci && npm run build` (or deploy to GitHub Pages). For cross-origin access, set `api.secret`. For passwordless loopback access, list the exact dashboard origin in `api.cors_origins`, e.g. `["http://localhost:5173"]`.

### 4. Build From Source (Pure Go Core)

Only **Go 1.26+** is required for the core binary (no Node.js needed):

```bash
# Build pure-Go core (or run bash scripts/build-all.sh for cross-platform builds)
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o dist/tsubasa-manager ./cmd/manager

# Run all unit tests with race detector
go test -race ./...
```

To build the optional standalone dashboard as well (requires **Node.js 22+**): `cd dashboard && npm ci && npm run build`.

### 5. Docker

```bash
docker compose up -d --build
```

Persists data under `./data` (optionally mount `./config.yaml:/data/config.yaml` and set `TSUBASA_API_SECRET`). See [`docs/install.md`](docs/install.md) for full details.

---

## Documentation

- [`docs/openapi.yaml`](docs/openapi.yaml) — Complete OpenAPI 3.0.3 specification for the Controller API v1 & Subscription server
- [`docs/api.md`](docs/api.md) — Controller API, Bearer auth, CORS/PNA & subscription endpoints (Chinese)
- [`docs/install.md`](docs/install.md) — Config-First quickstart, headless mode, CLI, Public Bridge + TLS & Docker guide (Chinese)
- [`docs/architecture.md`](docs/architecture.md) — 3-layer decoupled architecture, unified gateway & security boundaries (Chinese)
- [`docs/clash-guide.md`](docs/clash-guide.md) — Step-by-step Clash Verge Rev / Mihomo / OpenClash integration & TUN anti-loop guide (with screenshots)
- [`docs/server-setup.md`](docs/server-setup.md) — Companion `tsubasa-tun` exit server setup (including systemd & `exit.toml`)
- [`docs/research.md`](docs/research.md) — Upstream `v310.29` protocol & client format research notes
- [`docs/test-report.md`](docs/test-report.md) — Unit tests, E2E integration, and native Windows + Clash Verge Rev verification report
- [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) — Third-party dependencies & license notices
