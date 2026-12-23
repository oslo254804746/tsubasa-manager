# Tsubasa Manager 架构设计文档

## 1. 三层解耦总体架构

自 `v0.2.0` 起，Tsubasa Manager 采用类似 Clash/Mihomo 的**三层解耦架构**：核心程序为 **100% 纯 Go（零 Node.js 构建依赖）**，前端标准面板完全拆分为独立可选的 `dashboard/` 项目。

```text
┌──────────────────────────────────────────────────────────────────────┐
│ 3. 控制面与外部面板层（可选解耦）                                       │
│    dashboard/ (独立 Vue 3 SPA, 支持多后端管理 / GitHub Pages / /ui/)  │
│    第三方 TUI / 脚本 / Web UI  ◄── docs/openapi.yaml (OpenAPI 3.0.3) │
└───────────────────────────────┬──────────────────────────────────────┘
                                │ Authorization: Bearer <api.secret>
                                │ CORS + Private Network Access (PNA)
┌───────────────────────────────▼──────────────────────────────────────┐
│ 1. 纯 Go 核心层（tsubasa-manager, 零 Node.js 依赖）                    │
│    - config.yaml 单一事实源（${ENV} 展开 + AST 保留注释原子 0600 写回） │
│    - SQLite 运行态与历史遥测（AES-256-GCM 加密节点密码/Token/Secret）   │
│    - External Controller API (:18080) & 独立订阅服务 (:18081, Token)  │
│    - CLI 工具集（init / export / config export / status / probe）     │
│    - 静态 exports 生成器 + Yamabiko 子进程监管 / SHA-256 自动下载       │
└───────────────────────────────┬──────────────────────────────────────┘
                                │ 回环控制 IPC (unix: / 127.0.0.1)
                                │ + TSUBASA_PASSWORD 环境变量注入
┌───────────────────────────────▼──────────────────────────────────────┐
│ 2. 统一前端网关层（internal/process/ondemand.go + tls.go）              │
│    - 暴露模式：local (仅回环) | lan (局域网) | public (公网 Bridge)    │
│    - 认证协议：RFC 1929 自定义用户名/密码 + yb_ 密钥 + HTTP Basic       │
│    - 可选 TLS 1.2+ 包装：自定义证书或自动生成 ECDSA P-256 自签名证书     │
│    - 懒启动 singleflight / 常驻直连分流（按需模式空闲自动回收）         │
└───────────────────────────────┬──────────────────────────────────────┘
                                │ 标准回环 SOCKS5 (无 TLS)
                                ▼
                     Yamabiko 外部子进程 (exits 单节点)
                                │ Tsubasa UDP/TCP + FEC/HARQ + 混淆
                                ▼
                      远端 tsubasa-tun 出口服务器
```

### 数据面转发路径

- **直连模式**（`startup_mode: manual | all`，且 `exposure.mode` 非 `public`、未启用 TLS、无自定义非 `yb_` 密码）：客户端直接连接 `yamabiko` 子进程监听的 `21000–21999` 端口，零额外跳数，复用 Yamabiko 官方 `[socks-keys]` 热重载。
- **统一网关模式**（命中任一条件：`startup_mode: on_demand`、`exposure.mode: public`、`tls.enabled: true`、或存在自定义非 `yb_` 密码用户）：`tsubasa-manager` 绑定 `21000–21999` 统一网关前端并执行访问控制、RFC 1929 / HTTP Basic 认证与可选 TLS 1.2+ 终止，后端 `yamabiko` 仅监听随机回环端口（`127.0.0.1:<ephemeral>`）且不开启局域网暴露。
  - 仅在 `startup_mode: on_demand` 下启用空闲超时自动回收（`reaperLoop` 严格只回收 `inst.onDemand == true` 的后端实例，绝不误杀常驻后端）。
  - 节点 TCP/UDP 探测与下载测速统一通过 `ResolveLocalProbeAddr` 直连本地无 TLS 回环后端，因此在启用前端 TLS 时依然可以正常工作。

## 2. 模块划分

| 目录 / 文件 | 职责 |
| --- | --- |
| `cmd/manager/main.go` | 守护进程入口、`-config`/`-data`/`-no-api`/`-no-sub`/`-engine`/`-open-browser` 参数解析、配置发现、引擎自动解析与下载、优雅退出 |
| `cmd/manager/cli.go` | Config-First 子命令：`init`、`export`、`config export`、`status`、`probe`、`version` |
| `internal/config` | 默认设置、暴露模式（`local`/`lan`/`public`）、端口区间与 TLS/API 安全规则校验、`IsLoopbackListen`、网卡枚举 |
| `internal/appconfig` | YAML 单一事实源 Schema、`${VAR}` / `${VAR:-default}` 展开、`yaml.Node` AST 保留注释与占位符原子 `0600` 写回、静态节点与上游订阅节点隔离同步 |
| `internal/storage` | 纯 Go SQLite（`modernc.org/sqlite`）、WAL 模式、AES-256-GCM 密文存储（节点密码、`api_secret_enc`、订阅 Token、设备凭据） |
| `internal/auth` | Clash 风格 `api.secret` 常量时间 Bearer 鉴权、回环免密判定、严格隔离的订阅 Token 鉴权、敏感信息正则与精确脱敏 |
| `internal/node` | 节点领域模型、`tsubasa://` 解析/编码、Base64/TOML 批量导入、地区推断 |
| `internal/port` | 线程安全端口分配器，结合 DB 占用记录与 OS TCP/UDP 探测，支持固定端口及 N-way 交换暂存 |
| `internal/engine` | `Engine` 扩展接口、`ProxyUser` / `AccessConfig`、`yb_` Crockford Base32 + CRC-32 密钥校验、Yamabiko TOML 渲染（不含密码）、IPC 客户端 |
| `internal/process` | 跨平台进程监管、Job Object / `Pdeathsig`、日志环形缓冲与轮转、`tls.go`（TLS 1.2+ 证书加载/ECDSA P-256 自签名与 SHA-256 指纹）、`ondemand.go`（统一 SOCKS5/HTTP CONNECT + TLS 网关前端） |
| `internal/subscription` | 带 SSRF 防护与体积/重定向限制的安全拉取、增量更新与空列表回滚、定时调度器 |
| `internal/exporter` | Clash、Mihomo、Proxy Provider、幂等 Verge JS 扩展脚本、v2rayNG Base64 `socks://`、sing-box v1.12+/v1.14 JSON（支持 `public` 防回环绕过远程 Bridge 与 TLS 字段） |
| `internal/monitor` | 2s 周期 Yamabiko `/status` 采集、真实速率/今日流量/内存统计、10s 降采样入库、TCP/UDP ASSOCIATE/下载测速 |
| `internal/updater` | 官方 `AFK-in-RL/yamabiko` Release 查询、SHA-256 强制校验、安全解压、`-version` 校验、原子切换与回滚 |
| `internal/api` | External Controller API (`:18080`)、CORS + PNA、SSE Hub、`external_ui.go` 安全归档拉取与 `/ui/` SPA 托管、独立订阅服务 (`:18081`) |
| `dashboard/` | 完全解耦的标准 Vue 3 + TypeScript + Vite + Naive UI Dashboard（独立构建，不嵌入核心二进制） |

> 注：旧版 `internal/webembed/` 与 `web/` 已在三层解耦中移除，核心二进制不再包含任何前端静态资源，构建核心无需 Node.js。

## 3. 配置与状态分层（单一事实源）

1. **声明式配置（`config.yaml`）**：
   - 存放引擎策略、监听地址、暴露模式、TLS 配置、代理用户、静态节点（`subscription_id IS NULL`）、上游订阅源与静态 `exports` 规则。
   - 支持 `${VAR}` 与 `${VAR:-default}`（`$$` 转义为字面 `$`）。
   - API 发生变更时通过 `gopkg.in/yaml.v3` AST 更新后原子写入（临时文件 + `0600` + `fsync` + `rename`），保留原有注释和未变动的 `${...}` 占位符。
   - 同步时严格区分静态节点与动态上游订阅节点（`subscription_id IS NOT NULL`），更新静态节点不会误删订阅节点。
2. **运行态数据库（`data/tsubasa-manager.db`）**：
   - 存放动态订阅拉取的节点缓存、历史流量/遥测采样、事件日志、已安装引擎版本、同步历史，以及 `.master.key` 加密后的各类密钥密文（`api_secret_enc` 不会明文出现在 `manager_settings` JSON 中）。

## 4. 安全与隔离设计

1. **双服务双凭据严格隔离**：Controller API（`18080`）仅接受 `api.secret` Bearer（或回环免密；SSE/日志下载/QR 支持 `?token=<api.secret>` 回退）；订阅服务（`18081`）仅接受 `?token=`（全局或设备 `sub_token`）。两者互不可用。
2. **非回环与公网安全护栏**：
   - `api.listen` 绑定非回环地址时强制要求配置 `api.secret`，否则拒绝启动。
   - `exposure.mode: public` 强制要求至少配置一个启用且带密码/密钥的用户（拒绝零凭据开放公网代理，并禁止通过 API 禁用或删除最后一个启用用户）。
   - `public` 与 `lan` 模式下，使用全局 `sub_token` 访问 `/sub/*` **绝不会**嵌入任何用户密码。
3. **CORS 与 Private Network Access**：受信任来源的 `OPTIONS` 预检在鉴权前返回 `204`，未设置 Secret 时仅接受同源或明确列出的跨域来源，按 `api.cors_origins` 回显并支持 `Access-Control-Allow-Private-Network: true`，方便 HTTPS 托管仪表盘连接本地回环后端。
4. **TLS 传输与 RFC 1928 UDP ASSOCIATE 说明（诚实边界）**：
   - 统一网关支持自定义 `cert_file` / `key_file` 或自动生成 10 年期 **ECDSA P-256** 自签名证书（`server.crt` `0644` / `server.key` `0600`，自动包含 `127.0.0.1`、`::1`、`localhost`、`publish_host` 与 `sni` SAN，低于 24h 有效期或 SAN 变更时自动重签），强制 `TLS 1.2+` 并暴露小写 SHA-256 指纹。
   - **关于 `UDP ASSOCIATE` over TLS 的诚实说明**：按 RFC 1928 规范，SOCKS5 `UDP ASSOCIATE` 在 TCP 控制通道协商出一个**独立的裸 UDP 转发端口**。因此在 `tls.enabled: true` 时，SOCKS5 握手、RFC 1929 凭据认证、TCP `CONNECT` 数据流与 HTTP `CONNECT` 隧道均受 **TLS 加密保护**，但单独协商的 **UDP 转发数据包本身并未经 TLS 或 DTLS 加密**。
   - 对于 `sing-box` 客户端，由于其原生 `socks` outbound 不支持 TLS，导出器在 TLS 开启时会自动生成 `type: "http"` + `tls`（HTTP CONNECT over TLS，仅 TCP）；Clash / Mihomo 则生成 `type: socks5` + `tls: true` + `udp: true` 并附带 `skip-cert-verify`（自签名时）与 `fingerprint`。
5. **密码零落盘到 TOML**：节点密码仅以 AES-256-GCM 密文存于 SQLite，启动 Yamabiko 子进程时仅通过 `TSUBASA_PASSWORD` 环境变量传入，绝不出现在命令行、TOML、订阅导出或日志中。
6. **IPC 回环校验与防孤儿进程**：Unix 优先使用 `unix:<path>`（`<= 95` 字节）并发送 `Host: 127.0.0.1` 满足 Yamabiko `localGuard`；Linux 使用 `Setpgid` + `Pdeathsig(SIGKILL)`，Windows 使用 Job Object `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`。
7. **External UI 安全解压**：`EnsureExternalUI` 仅允许 HTTP/HTTPS，限制归档下载 `<= 50 MiB`、解压总量 `<= 200 MiB`、文件数 `<= 5000`，拒绝路径穿越（ZipSlip）与符号链接，支持原子替换与回滚。
8. **诚实遥测**：所有 RTT、入站原始丢包率、交付/重建数据报数均直接来自 Yamabiko `/status`；上游 `v310.29` 未暴露的字段（如实测残余丢包计数器）均明确标注，不伪造数据。

## 5. 未来扩展：`Engine` 接口

`internal/engine.Engine` 已预留统一抽象接口。当前默认实现为独立的 `YamabikoProcessEngine`，未来可平滑接入其他兼容协议或 SDK 实现而无需改动 Controller API、订阅导出或前端面板。
