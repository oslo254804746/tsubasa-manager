# Tsubasa Manager

**纯 Go Config-First 的 Tsubasa 节点编排核心、统一 SOCKS5/HTTP(+TLS) 代理网关与多客户端订阅桥接平台**  
简体中文 | [English](README.en.md) | [Clash Verge Rev 接入教程](docs/clash-guide.md) | [服务端部署指南](docs/server-setup.md) | [安装与部署教程](docs/install.md)

Tsubasa Manager (`v0.2.0`) 是一个采用类似 Clash/Mihomo **三层解耦架构**的独立管理器：核心为 **100% 纯 Go 二进制（零 Node.js 构建依赖）**，以 `config.yaml` 为单一事实源，提供统一的本机 / 局域网 / 公网 Bridge 网关（支持自定义用户名/密码、`yb_` 密钥与 TLS 1.2+ 加密包装），并通过标准 **External Controller API（[`docs/openapi.yaml`](docs/openapi.yaml)）** 对接独立可选的标准 Web 面板（`dashboard/`）或任意第三方工具。通过编排官方 **Yamabiko** 外部子进程，让 **Clash Verge Rev、Mihomo、OpenClash、v2rayNG、sing-box** 等现有代理客户端**无需修改或替换内核**，即可直接使用 Tsubasa 协议节点。

> **许可证边界**：本项目采用 **MIT License**；上游 **Tsubasa** 与 **Yamabiko** 采用 **PolyForm Noncommercial 1.0.0** 非商业许可证，本项目**不引入、不修改、不打包**上游源码或二进制文件，仅在运行时调用外部独立 `yamabiko` 子进程（支持 `engine.auto_download: true` 自动校验官方 Release SHA-256 下载或本地导入）。详见 [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md)。

---

## 三层解耦架构与工作原理

由于 Mihomo / Clash / sing-box / v2rayNG 内核原生不支持 `type: tsubasa`，Tsubasa Manager 为每个 Tsubasa 出口节点分配持久化的标准 **SOCKS5 / HTTP CONNECT（可选 TLS）** 桥接端口（`21000–21999`），再通过独立订阅服务或声明式静态 `exports:` 自动生成各客户端配置与防 TUN 回环规则：

```text
  可选标准 Dashboard (dashboard/ | GitHub Pages | /ui/) / 第三方 TUI & 脚本
                   │  Authorization: Bearer <api.secret>  (CORS + PNA)
                   ▼
  ┌─────────────────────────────────────────────────────────────────────┐
  │ 1. 纯 Go 核心层: tsubasa-manager (零 Node.js 依赖)                   │
  │    - config.yaml 单一事实源 (${ENV} 展开 + AST 保留注释原子 0600 写回) │
  │    - Controller API (:18080) / 独立订阅服务 (:18081, Token 严格隔离)   │
  │    - CLI: init / export / config export / status / probe / version  │
  └────────────────────────────┬────────────────────────────────────────┘
                               │ 环境变量注入 TSUBASA_PASSWORD + 回环 IPC
  ┌────────────────────────────▼────────────────────────────────────────┐
  │ 2. 统一前端网关层: local | lan | public Bridge                       │
  │    - RFC 1929 自定义用户名/密码 + yb_ 密钥 + HTTP Basic 鉴权           │
  │    - 可选 TLS 1.2+ 包装 (自定义证书或 ECDSA P-256 自签名 + 指纹导出)    │
  │    - on_demand 按需懒启动与空闲回收 / 直连零额外跳数模式自动分流         │
  └────────────────────────────┬────────────────────────────────────────┘
                               │ 标准 SOCKS5 (TCP + UDP)
                               ▼
                     yamabiko 外部子进程 (exits 单节点)
                               │ Tsubasa UDP + FEC/HARQ + 混淆
                               ▼
                     远端 tsubasa-tun 出口服务器 (:15300)
```

- **直连零跳模式**（`manual` / `all`，且非 `public`、无 TLS、无自定义非 `yb_` 密码）：Clash 直接连接 `yamabiko` 子进程 SOCKS5 端口，无二次转发开销。
- **统一网关模式**（启用 `on_demand`、`public` Bridge、TLS 或自定义密码时自动切换）：由 Manager 持有 `21000–21999` 稳定入口执行鉴权、TLS 终止与懒启动（`singleflight` 合并 + 空闲自动回收），后端 `yamabiko` 仅监听随机回环端口。
- **Tsubasa 协议适用场景**：在低丢包顺畅链路上空载延迟与 VLESS+Reality 基本一致；但在**高延迟 + 丢包、晚高峰拥塞、特定包长丢弃（drop window）或直连 TCP 易超时**的劣化线路上，Tsubasa 的 UDP + 自适应 FEC/HARQ + `streams` + 多路径优选（`paths`）能显著提升吞吐与稳定性。

---

## 界面与使用效果预览

以下截图展示独立可选的 **Standard Dashboard**（`dashboard/`）与 Clash Verge Rev 实机接入效果：

### 1. 控制台概览
实时展示在线节点数、应用层上下行速率曲线、Yamabiko `/status` 实测 RTT / 丢包 / FEC 恢复统计与最近运行事件：

![控制台概览](docs/images/ui-overview.png)

### 2. 节点管理与引擎管理
支持 `tsubasa://` 分享链接、Base64、Yamabiko TOML 与二维码图片导入，自动分配持久化 SOCKS5 端口（`21000–21999`）；内置官方 Yamabiko 引擎管理，支持 SHA-256 强制校验一键下载与离线导入：

![节点管理](docs/images/ui-nodes.png)

![引擎管理](docs/images/ui-engine.png)

### 3. 多客户端订阅分发
一键切换 **Clash Verge Rev / Mihomo / OpenClash / v2rayNG / sing-box**，支持「本机（`local`）」「局域网（`lan`）」「公网 Bridge（`public`）」三种模式与 TLS 状态展示，绝不在导出配置中泄露 Tsubasa 原始密码：

![订阅分发 - 完整订阅 YAML](docs/images/ui-distribution.png)

如果 Clash Verge Rev 中**已有其他机场订阅**，可切换到 **「Clash Verge 扩展脚本 (JS)」**，一键复制幂等扩展脚本，无侵入注入 Tsubasa 节点并自动写入 `tun.route-exclude-address` 与防回环直连规则：

![订阅分发 - Clash Verge Rev 幂等扩展脚本](docs/images/ui-distribution-verge.png)

### 4. Clash Verge Rev 实机接入效果
将完整订阅 URL 或扩展脚本导入 Clash Verge Rev 后，Tsubasa 节点会以标准 `Socks5 / UDP` 节点以及 `URLTest` / `Fallback` 策略组的形式直接生效，可与现有 `VLESS` 等节点并存分流：

![Clash Verge Rev 实机效果](docs/images/clash-verge-proxies.png)

### 5. 网络监控（诚实遥测）
所有 RTT、入站原始丢包率、FEC 重建恢复数与后量子加密（`PQ`）状态均直接读取自 Yamabiko `/status` 控制接口；上游 `v310.29` 未暴露的计数器明确标注，绝不伪造指标：

![网络监控](docs/images/ui-monitor.png)

---

## 核心特性

- **纯 Go 核心与 Config-First 单一事实源**：核心无 Node.js 构建依赖，以 `config.yaml` 为权威配置（支持 `${VAR}` / `${VAR:-default}` 展开），API 变更通过 YAML AST 保留注释与占位符原子写回（`0600`），SQLite 专注运行态与密文存储；支持 `api.enabled: false` 纯无头模式与声明式静态 `exports:`。
- **完整的 CLI 工具链**：内置 `init`、`export`、`config export`、`status`、`probe`、`version` 子命令，支持从 `v0.1` SQLite 数据库一键迁移到 YAML。
- **Clash/Mihomo 风格 External Controller API**：采用 `api.secret` 无状态 Bearer 鉴权（回环免密、非回环强制 Secret），内置 CORS 与 Private Network Access 支持，提供完整 **[OpenAPI 3.0.3 规范](docs/openapi.yaml)**；可选通过 `api.external_ui` / `api.external_ui_url` 将 `dashboard/` 挂载于 `/ui/`，或通过独立托管多后端切换管理。
- **公网 Bridge 与可选 TLS 代理网关**：支持 `local` / `lan` / `public` 三种暴露模式、RFC 1929 自定义用户名/密码与 `yb_` 密钥、HTTP CONNECT Basic 认证以及 **TLS 1.2+ 包装**（自有证书或自动生成 10 年期 ECDSA P-256 自签名证书与 SHA-256 指纹）。`public` 模式下强制至少启用一个用户，防回环规则自动改为绕过远程 Bridge 地址；注：依 RFC 1928 规范，`UDP ASSOCIATE` 独立 UDP 转发包本身不经 TLS/DTLS 加密，详见 [`docs/architecture.md`](docs/architecture.md)。
- **多客户端订阅分发**：支持 Clash YAML、Mihomo YAML（含 `tun.route-exclude-address` / TLS 指纹）、Proxy Provider、幂等 Clash Verge Rev 扩展脚本（`verge.js`）、v2rayNG Base64 `socks://`（仅限未启用网关 TLS 时）与 sing-box v1.12+/v1.14 JSON（TLS 启用时自动输出 HTTP CONNECT over TLS）。
- **引擎自动校验与严格安全隔离**：支持 `engine.auto_download: true` 启动自动拉取并校验官方 Yamabiko `SHA256SUMS`；节点密码与 `api.secret` 使用 AES-256-GCM 加密存储，节点密码仅经 `TSUBASA_PASSWORD` 环境变量传入子进程；Controller API 与订阅 Token 严格隔离。

---

## 快速上手

### 1. Config-First 一键初始化（本机模式）

```bash
# 生成带注释的 config.yaml（默认 engine.auto_download: true，权限 0600）
./tsubasa-manager init -o config.yaml --uri "tsubasa://PASSWORD@203.0.113.1:15300?transport=udp&obfs=tls#Tokyo"

# 启动核心服务（自动检测或 SHA-256 校验下载 yamabiko）
./tsubasa-manager -config config.yaml -data ./data

# 通过 CLI 查看状态、执行探测或离线导出配置
./tsubasa-manager status -config config.yaml
./tsubasa-manager probe -config config.yaml all
./tsubasa-manager export -config config.yaml --format mihomo -o ./mihomo.yaml
```

### 2. 一键开启公网 Bridge + TLS SOCKS5/HTTP

```bash
# 自动生成 api.secret、默认用户密码与 ECDSA P-256 自签名 TLS 配置
./tsubasa-manager init -o config.yaml --public --tls --host edge.example.com --user alice
./tsubasa-manager -config config.yaml -data ./data
```

### 3. 可选：启用标准 Dashboard（`dashboard/`）

- **挂载到核心 `/ui/`**：在 `config.yaml` 中设置 `api.external_ui: ./ui`（可同时配置 `api.external_ui_url` 指向 `tsubasa-dashboard.zip` Release 资源），访问 `http://127.0.0.1:18080/ui/` 即可。
- **独立运行 / 多后端管理**：在 `dashboard/` 目录执行 `npm ci && npm run build` 托管静态页面（或部署到 GitHub Pages），跨域连接请设置 `api.secret`。如需本机免密跨域，请在 `api.cors_origins` 中明确列出面板来源（含协议和端口），例如 `["http://localhost:5173"]`。

### 4. 从源码构建（核心零 Node.js 依赖）

仅需 **Go 1.26+** 即可构建核心程序：

```bash
# 纯 Go 编译当前平台核心（或运行 bash scripts/build-all.sh 交叉编译全平台）
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o dist/tsubasa-manager ./cmd/manager

# 运行全量测试（含竞态检测）
go test -race ./...
```

如需构建独立标准 Dashboard，需 **Node.js 22+**：`cd dashboard && npm ci && npm run build`。

### 5. Docker 部署

```bash
docker compose up -d --build
```

数据持久化在 `./data`（支持挂载 `./config.yaml:/data/config.yaml` 与通过 `TSUBASA_API_SECRET` 设置密钥），详见 [`docs/install.md`](docs/install.md)。

---

## 文档导航

- [`docs/openapi.yaml`](docs/openapi.yaml) — Controller API v1 & 订阅服务完整 OpenAPI 3.0.3 规范
- [`docs/api.md`](docs/api.md) — Controller API、Bearer 鉴权、CORS/PNA 与订阅分发文档
- [`docs/install.md`](docs/install.md) — Config-First 快速开始、无头模式、CLI、Public Bridge + TLS 与 Docker 部署教程
- [`docs/architecture.md`](docs/architecture.md) — 三层解耦架构、统一网关、YAML 单一事实源与安全边界设计
- [`docs/clash-guide.md`](docs/clash-guide.md) — Clash Verge Rev / Mihomo / OpenClash 图文接入与防 TUN 回环指南
- [`docs/server-setup.md`](docs/server-setup.md) — 远端 `tsubasa-tun` 服务端配套部署指南（含官方 systemd 配置）
- [`docs/research.md`](docs/research.md) — 上游源码研究记录（基于 `v310.29`）
- [`docs/test-report.md`](docs/test-report.md) — 单元测试、真实 E2E 与 Windows 实机验证报告
- [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) — 第三方依赖与许可证声明
