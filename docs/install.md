# 安装、Config-First 快速开始与部署指南

> 自 `v0.2.0` 起，Tsubasa Manager 核心变为 **100% 纯 Go（零 Node.js 构建依赖）** 的 **Config-First** 管理服务，默认不内嵌前端，通过 Clash/Mihomo 风格的 External Controller API（[`openapi.yaml`](openapi.yaml)）配合独立可选的 `dashboard/` 使用。

## 1. Config-First 快速开始（推荐）

### 步骤 1：一键生成 `config.yaml`

使用 `init` 子命令生成带中文注释的配置文件（文件权限自动设为 `0600`）：

```bash
# 本机模式（默认监听 127.0.0.1:18080 与 127.0.0.1:18081，回环免密）
./tsubasa-manager init -o config.yaml --uri "tsubasa://PASSWORD@203.0.113.1:15300?transport=udp&obfs=tls#Tokyo"
```

关键字段示例（支持 `${VAR}` 与 `${VAR:-default}` 环境变量展开）：

```yaml
startup_mode: on_demand
idle_timeout_sec: 300
monitor_enabled: true

engine:
  auto_download: true      # 未检测到本地 yamabiko 时自动拉取官方 Release 并校验 SHA-256
  version: latest
  # path: /usr/local/bin/yamabiko

api:
  enabled: true            # 设为 false 可进入纯无头（Headless）模式
  listen: 127.0.0.1:18080
  # secret: ${TSUBASA_API_SECRET}   # 非回环监听时必填
  cors_origins:
    - "*"
  # external_ui: ./ui
  # external_ui_url: "https://github.com/oslo254804746/tsubasa-manager/releases/latest/download/tsubasa-dashboard.zip"

subscription:
  enabled: true
  listen: 127.0.0.1:18081
  # token: ${TSUBASA_SUB_TOKEN}
  # base_url: https://edge.example.com:18081

exposure:
  mode: local              # local | lan | public
  bind_addr: 0.0.0.0
  # publish_host: 192.168.1.10
  tls:
    enabled: false
    self_signed: false

nodes:
  - name: Tokyo
    uri: "tsubasa://${TSUBASA_NODE_PW}@203.0.113.1:15300?transport=udp&obfs=tls#Tokyo"
    socks_port: 21000
    group: 默认分组
    enabled: true

# 声明式静态客户端配置导出（启动及配置变更/订阅刷新后自动原子更新）
exports:
  - format: mihomo         # clash | mihomo | provider | verge-js | verge | v2ray | singbox
    output: ./exports/mihomo.yaml
```

### 步骤 2：启动服务

```bash
./tsubasa-manager -config config.yaml -data ./data
```

配置文件顶层需使用 YAML 映射。若要显式使用空配置，请写 `{}`。固定的 `socks_port` 会优先预留，其余节点自动分配。若通过面板修改了 `file:` 引入的节点，受影响的文件条目可能展开为独立节点，原文件保持不变。

引擎解析顺序：`-engine` 参数 → `engine.path` → SQLite 已激活引擎 → 系统自动检测 → 若 `engine.auto_download: true` 则自动从 `AFK-in-RL/yamabiko` 下载并强制校验 `SHA256SUMS`。

---

## 2. 纯无头模式（Headless）与 CLI 子命令

对于路由器、CI、服务器或仅需本地桥接的场景，可直接关闭 Controller API 与订阅服务，仅靠 `config.yaml` 与静态 `exports:` 运行：

```yaml
api:
  enabled: false
subscription:
  enabled: false
exports:
  - format: mihomo
    output: ./exports/mihomo.yaml
  - format: verge-js
    output: ./exports/verge.js
    inline: true
```

也可用启动参数临时覆盖：

```bash
./tsubasa-manager -config config.yaml -no-api -no-sub
```

### CLI 子命令速查

| 命令 | 说明 |
| --- | --- |
| `tsubasa-manager init [-o config.yaml] [--uri "..."] [--public] [--tls] [--host "..."] [--user "..."] [--password "..."] [--secret "..."] [--force]` | 生成 `config.yaml` 模板（`--public` 自动生成 `api.secret` 与默认用户密码） |
| `tsubasa-manager export [-config config.yaml] [-data ./data] --format mihomo\|clash\|provider\|verge-js\|v2ray\|singbox [--mode local\|lan\|public] [--user alice] [--group "..."] [--inline] [-o file]` | 在临时数据库中导出客户端配置，已有数据库仅用于读取快照。启用网关 TLS 时不支持 `v2ray`。不指定 `-o` 输出到 stdout |
| `tsubasa-manager config export [-data ./data] [-o config.yaml]` | 从现有 SQLite 数据库导出声明式 YAML 配置（便于从 `v0.1` 迁移） |
| `tsubasa-manager status [-config config.yaml] [-api http://127.0.0.1:18080] [-secret "..."]` | 查询运行中实例元数据、TLS 状态、引擎与节点列表 |
| `tsubasa-manager probe [-config config.yaml] [-api http://127.0.0.1:18080] [-secret "..."] [node-id\|all]` | 触发节点 TCP HTTP + UDP ASSOCIATE 实测探测 |
| `tsubasa-manager version` | 打印版本号、Go 版本及 OS/架构 |

### 守护进程常用标志

`-config`（默认自动查找 `./config.yaml` 或 `<data>/config.yaml`）、`-data`（默认 `./data`）、`-api-listen`（别名 `-web`）、`-sub-listen`（别名 `-sub`）、`-no-api`、`-no-sub`、`-engine`、`-no-browser`、`-open-browser`、`-version`。

---

## 3. 公网 Bridge + TLS SOCKS5/HTTP 部署指南

当希望把 `tsubasa-manager` 部署在公网中转机或家庭公网服务器上，供多端通过**自定义用户名/密码 + TLS** 安全接入时，使用 `public` 模式：

```bash
# 一键生成公网 Bridge + 自签名 ECDSA P-256 TLS 配置
./tsubasa-manager init -o config.yaml --public --tls --host edge.example.com --user alice
```

生成后请检查并确认：
1. **认证必填**：
   - `api.listen: 0.0.0.0:18080` 时 `api.secret` 必须非空（也可使用 `TSUBASA_API_SECRET`）。
   - `exposure.mode: public` 时 `exposure.users` 必须至少包含一个 `enabled: true` 且带密码（`>= 6` 位或合法 `yb_` 密钥）的用户。
2. **防火墙放行**：按需放行节点 SOCKS5 端口区间（默认 `21000–21999`，或为节点固定 `socks_port` 后仅放行对应端口）；若远程使用订阅或面板，再放行 `18081` / `18080`（建议配合反向代理 HTTPS 使用）。
3. **TLS 证书选择**：
   - **自签名模式**（默认）：`tls.enabled: true` + `tls.self_signed: true`，自动在 `data/certs/` 生成 10 年期 ECDSA P-256 证书并打印 `SHA-256` 指纹；导出 Clash/Mihomo 时自动附带 `skip-cert-verify: true` 与 `fingerprint`。
   - **自有正式证书**：配置 `tls.cert_file`、`tls.key_file` 与 `tls.sni`（此时导出不会设置 `skip-cert-verify: true`）。
4. **防回环地址**：在 `public` 模式下，导出的 `DIRECT` 规则、`tun.route-exclude-address` 与 `sing-box` `route.rules` 会自动改为绕过 `exposure.publish_host`（远程 Bridge），而非后端 `tsubasa-tun` 出口 IP。
5. **UDP 安全提醒（RFC 1928）**：SOCKS5 `UDP ASSOCIATE` 在协议层使用独立裸 UDP 端口，因此在 TLS 模式下仅 TCP 控制通道、RFC 1929 认证、TCP `CONNECT` 与 HTTP `CONNECT` 受 TLS 保护，**UDP 转发数据包本身未经 TLS/DTLS 加密**；`sing-box` 导出在 TLS 模式下会自动切换为 `type: "http"` + `tls`（TCP HTTP CONNECT over TLS）。

---

## 4. 可选：启用标准 Dashboard（`dashboard/`）

默认核心不包含前端，可通过以下任意方式接入管理界面：

1. **核心托管（`api.external_ui` / `/ui/`）**：
   ```yaml
   api:
     external_ui: ./ui
     external_ui_url: "https://github.com/oslo254804746/tsubasa-manager/releases/latest/download/tsubasa-dashboard.zip"
   ```
   启动后访问 `http://127.0.0.1:18080/ui/`（`GET /` 自动重定向），若本机回环免密则零登录直连。也可配合 `-open-browser` 在桌面端自动打开浏览器。
2. **独立静态部署 / 本地开发**：
   可将静态产物托管至 GitHub Pages 或 Nginx。跨域连接时请设置 `api.secret` 并在面板输入同一密钥。若本机回环后端需要免密跨域，须明确配置可信来源，例如 `api.cors_origins: ["https://dashboard.example.com"]`。通配符仅在已设置密钥时有效。
   ```bash
   cd dashboard && npm ci && npm run build
   ```
3. **第三方工具 / TUI**：参考 [`openapi.yaml`](openapi.yaml) 与 [`api.md`](api.md) 直接对接 `/api/v1/*`。

![引擎管理界面](images/ui-engine.png)

---

## 5. 从源码构建（核心零 Node.js 依赖）

构建纯 Go 核心仅需 **Go 1.26+**（无需安装 Node.js）：

```bash
# 仅构建纯 Go 核心
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o dist/tsubasa-manager ./cmd/manager

# 或使用交叉编译脚本（纯 Go，无需 Node.js）
bash scripts/build-all.sh

# 运行全量单元测试（含竞态检测）
go test -race ./...
```

如需一并构建可选的独立标准 Dashboard，需 **Node.js 22+**：

```bash
cd dashboard && npm ci && npm run build
```

Windows PowerShell 示例：

```powershell
$env:CGO_ENABLED = "0"
go build -trimpath -ldflags="-s -w" -o dist/tsubasa-manager.exe ./cmd/manager
.\dist\tsubasa-manager.exe init -o config.yaml
.\dist\tsubasa-manager.exe -config config.yaml -data .\data
```

### GitHub Actions 构建与发布

推送到 `dev`、`main` 或创建 PR 时，CI 会分别检查 Go 核心和 Dashboard。核心包含 Linux amd64/arm64、macOS amd64/arm64 和 Windows amd64 五个版本。面板单独打包为 `tsubasa-dashboard.zip`。

推送版本标签后，Release 工作流复用 CI。两个检查均通过后，工作流校验构建产物并发布到 GitHub Releases，同时附上 `SHA256SUMS.txt`。带后缀的标签（如 `v0.2.0-rc.1`）标记为预发布，`v0.2.0` 这样的标签发布正式版。发布说明优先使用 `docs/releases/<标签>.md`，缺省时由 GitHub 生成。

---

## 6. Linux systemd、Docker 与局域网共享

### Linux systemd

后台部署可参考 `deploy/tsubasa-manager.service`（本程序不会擅自安装系统服务或开机自启）。

### Docker 部署

```bash
docker compose up -d --build
```

默认将 `./data` 挂载到容器 `/data`。需要面板写回时，请把配置放在挂载目录中的 `./data/config.yaml`，单文件挂载可能阻止原子替换。可通过环境变量 `TSUBASA_API_SECRET` 预设 Controller API Secret。镜像遵循许可证边界，**不内置** Yamabiko 二进制；通过 `engine.auto_download: true` 或在面板「引擎管理」中一键校验下载即可。

### 局域网共享

1. 将 `exposure.mode` 设为 `lan`，`exposure.bind_addr` 设为 `0.0.0.0`（或内网网卡 IP），`exposure.publish_host` 设为本机局域网 IPv4（例如 `192.168.1.100`）。
2. 在 `exposure.users` 或面板「设备管理」中添加授权用户/设备（支持自定义用户名/密码或自动生成 256-bit `yb_` 密钥及独立订阅 Token）。
3. 导出配置时选择 `mode=lan` 并指定对应用户/设备；**未启用 TLS 时**局域网 SOCKS5 流量未加密，仅限可信内网使用。
