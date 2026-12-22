# Tsubasa Manager

**Node manager & local/LAN SOCKS5 subscription bridge for the Tsubasa protocol.**  
[简体中文](README.md) | English | [Clash Verge Rev Guide](docs/clash-guide.md) | [Server Setup](docs/server-setup.md) | [Installation](docs/install.md)

Tsubasa Manager is a single self-contained executable (Go + embedded Vue 3 / Naive UI + pure-Go SQLite) that orchestrates official **Yamabiko** external subprocesses so existing proxy clients (**Clash Verge Rev**, **Mihomo**, **OpenClash**, **v2rayNG**, **sing-box**) can use Tsubasa exits **without patching or replacing their cores**.

> **License Boundary:** Tsubasa Manager is **MIT-licensed**. Upstream **Tsubasa** and **Yamabiko** use **PolyForm Noncommercial 1.0.0** and are **never** imported, copied, or bundled into this repository or release binaries. Yamabiko runs purely as an independent external subprocess (auto-downloaded with SHA-256 verification or imported locally in the UI). See [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md).

---

## How It Works

Because Mihomo / Clash / sing-box / v2rayNG do not natively implement `type: tsubasa`, Tsubasa Manager bridges each Tsubasa exit to a persistent local (or LAN) standard **SOCKS5** port (`21000–21999`), then automatically publishes ready-to-import client subscriptions and TUN anti-loop rules:

```text
Browser / Apps
      │
      ▼
Clash Verge Rev / Mihomo / sing-box / v2rayNG   ◄── Auto-synced subscription (:18081, Token auth)
      │  Standard SOCKS5 (TCP + UDP)                (includes server IP DIRECT / route-exclude-address)
      ▼
127.0.0.1:2100x  ──►  yamabiko subprocess       ◄── Managed by Tsubasa Manager (:18080, Session auth)
      │  Tsubasa UDP + FEC/HARQ + Obfs              (TSUBASA_PASSWORD passed via env var only)
      ▼
Remote tsubasa-tun exit server (:15300)
```

- **Always-on (`manual` / `all`)**: Clash talks directly to the `yamabiko` subprocess SOCKS5 port — zero extra proxy hop through Manager.
- **On-demand (`on_demand`)**: Manager holds the stable `21000–21999` port, lazily spawns `yamabiko` on the first TCP/HTTP/UDP connection (`singleflight` coalesced), and automatically reaps idle processes.
- **When Tsubasa shines**: It cannot beat physical speed-of-light RTT on an already clean link, but on **high-RTT, packet-lossy, drop-window, or evening-congested routes** where plain TCP stalls or times out, Tsubasa's UDP + adaptive FEC/HARQ + `streams` + multi-path ECMP (`paths`) keeps throughput and connections alive.

---

## Web UI & Clash Verge Rev Showcase

### 1. Overview Dashboard
Real-time node health, application-layer throughput chart, Yamabiko `/status` RTT/loss telemetry, and event stream:

![Tsubasa Manager Overview](docs/images/ui-overview.png)

### 2. Node Management & Engine Manager
Import `tsubasa://` share links, Base64 lists, Yamabiko TOML, or QR codes; persistent SOCKS5 port allocation (`21000–21999`), one-click start/stop/probe, and SHA-256 verified official Yamabiko binary management:

![Node Management](docs/images/ui-nodes.png)

![Engine Management](docs/images/ui-engine.png)

### 3. Multi-Client Subscription Distribution
One-click export for **Clash Verge Rev**, **Mihomo**, **OpenClash**, **v2rayNG**, and **sing-box**, supporting both loopback (`127.0.0.1`) and LAN multi-device sharing modes:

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

- **Single Binary, Zero Runtime Deps**: Embedded Vue 3 + Naive UI frontend, pure-Go SQLite (`modernc.org/sqlite`), AES-256-GCM at-rest secret encryption.
- **Full Node Lifecycle**: Official `tsubasa://` URI, Base64, Yamabiko TOML, and QR image import; automatic `nodes` -> single-node `exits` conversion with explicit compatibility warnings; persistent SOCKS5 (`21000–21999`) & control port (`22000–22999`) allocation.
- **Three Runtime Modes**: `manual`, `all`, and `on_demand` (stable frontend supporting TCP CONNECT, HTTP CONNECT, and SOCKS5 `UDP ASSOCIATE`, `singleflight` startup coalescing, and idle auto-reap).
- **Multi-Client Subscription Distribution**: Clash YAML, Mihomo YAML (with `tun.route-exclude-address`), Proxy Provider, idempotent Clash Verge Rev extend script (`verge.js`), v2rayNG Base64 `socks://`, and sing-box v1.14 JSON.
- **LAN Sharing & Device Auth**: Uses Yamabiko's `[socks-keys]` (`yb_` 256-bit Crockford Base32 + CRC-32) with 2-second hot-reload and independent per-device subscription tokens.
- **Strict Secret Isolation**: Passwords are never written to TOML, CLI args, exported subscriptions, or logs — injected solely via `TSUBASA_PASSWORD`. Admin (`:18080`) and subscription (`:18081`) auth are strictly isolated.

---

## Quick Start

### Windows (Zero Setup)

1. Download `tsubasa-manager-windows-amd64.exe` into a dedicated folder (e.g. `D:\tsubasa-manager\`).
2. Double-click to run — it automatically opens http://127.0.0.1:18080 and initializes `./data`.
3. Set an admin password (at least 6 characters).
4. Open **Engine Management** (`引擎管理`) -> click **Check Official Releases** to download & SHA-256 verify `yamabiko.exe` (or place `yamabiko.exe` next to the binary).
5. Open **Node Management** (`节点管理`) -> import your `tsubasa://...` node link -> click **Start**.
6. Open **Subscription Distribution** (`订阅分发`) -> copy the **Clash Verge Rev** subscription URL or **Extend Script (JS)** into Clash Verge Rev.

### Linux / macOS / Build From Source

Requires Go `1.26+` and Node.js `22+` (e.g. via `mise` / `nvm`):

```bash
# 1. Install frontend dependencies & build embedded static assets
cd web && npm ci && npm run build && cd ..

# 2. Build for current platform (or run bash scripts/build-all.sh for all targets)
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o dist/tsubasa-manager ./cmd/manager

# 3. Run unit tests with race detector
go test -race ./...

# 4. Run locally
./dist/tsubasa-manager -data ./data -no-browser
```

### Docker

```bash
docker compose up -d --build
```

Default compose binds `127.0.0.1:18080` (Admin UI) and `127.0.0.1:18081` (Subscription Server) with data persisted in `./data`.

---

## Documentation

- [`docs/clash-guide.md`](docs/clash-guide.md) — Step-by-step Clash Verge Rev / Mihomo / OpenClash integration & TUN anti-loop guide (with screenshots)
- [`docs/install.md`](docs/install.md) — Windows, Linux, Docker installation & LAN sharing guide
- [`docs/server-setup.md`](docs/server-setup.md) — Companion `tsubasa-tun` exit server setup (including systemd & `exit.toml`)
- [`docs/api.md`](docs/api.md) — REST, SSE & subscription endpoints
- [`docs/architecture.md`](docs/architecture.md) — System & security isolation architecture
- [`docs/research.md`](docs/research.md) — Upstream `v310.29` protocol & client format research notes
- [`docs/test-report.md`](docs/test-report.md) — Unit tests, E2E integration, and native Windows + Clash Verge Rev verification report
- [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) — Third-party dependencies & license notices
