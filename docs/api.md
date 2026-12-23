# Tsubasa Manager Controller API & 订阅分发文档

> 完整的机器可读接口规范（含全部 Schema、参数与响应模型）见 **[`openapi.yaml`](openapi.yaml)**（OpenAPI 3.0.3），可直接用于导入 Swagger / Scalar / Postman 或对接第三方 Dashboard、TUI 与自动化脚本。

## 1. 服务端口与 Clash/Mihomo 风格认证模型

| 服务 | 默认监听地址 | 配置项 | 认证方式 |
| --- | --- | --- | --- |
| External Controller API (`/api/v1/*`) | `http://127.0.0.1:18080` | `api.enabled` / `api.listen` / `api.secret` | `Authorization: Bearer <api.secret>`（未设置时仅允许回环免密） |
| 独立订阅分发服务 (`/sub/*`) | `http://127.0.0.1:18081` | `subscription.enabled` / `subscription.listen` | Query 参数 `?token=<global_sub_token 或 device.sub_token>` |

### 核心安全与隔离规则

1. **回环免密，非回环强制 Secret**：
   - `api.secret` 为空（`auth_mode: "none"`）时，Controller API **仅放行**来自回环地址（`127.0.0.1` / `::1` / `localhost`）的请求；若将 `api.listen` 绑定到非回环地址（如 `0.0.0.0:18080`）且未设置 `api.secret`，服务会直接拒绝启动并返回校验错误。
   - `api.secret` 非空（`auth_mode: "secret"`）时，所有受保护接口必须携带 `Authorization: Bearer <api.secret>`（使用 SHA-256 + 常量时间比较）。
   - 加载 YAML 时优先采用非空的 `api.secret`，否则依次读取 `TSUBASA_API_SECRET`、`TSUBASA_MANAGER_PASSWORD`，再校验监听地址。未使用 YAML 的已有实例保留数据库中已设置的密钥。
2. **双凭据严格隔离**：
   - `api.secret` **不能**用于访问 `/sub/*`；
   - 订阅 Token（`global_sub_token` 或 `device.sub_token`）**不能**用于访问 `/api/v1/*`。
3. **Query Token 回退（仅限 3 个端点）**：
   - 仅为兼容不支持自定义请求头的原生 SSE / 文件下载 / 图片客户端，以下 3 个接口在**未提供 `Authorization` 请求头**时额外允许 `?token=<api.secret>`：
     - `GET /api/v1/events`
     - `GET /api/v1/logs/download`
     - `GET /api/v1/export/qr`
   - 订阅 Token 仍会被严格拒绝。
4. **移除旧 Cookie 会话认证**：
   - 旧版 `POST /api/v1/auth/setup`、`POST /api/v1/auth/logout`、`PUT /api/v1/auth/password` 已移除，改由无状态 `Authorization: Bearer <api.secret>` 替代。

### CORS 与 Private Network Access (PNA)

- 同源面板和无 Origin 的 CLI 继续使用原有鉴权。跨域管理时，默认通配符 `"*"` 仅在已设置 `api.secret` 时生效。若需本机免密跨域，必须在 `api.cors_origins` 中列出可信面板的完整来源（如 `["https://dashboard.example.com"]`）。
- 当请求 `Origin` 命中白名单或 `"*"` 时，返回：
  - `Access-Control-Allow-Origin`: 回显请求 `Origin`
  - `Vary: Origin`
  - `Access-Control-Allow-Methods: GET, POST, PUT, PATCH, DELETE, OPTIONS`
  - `Access-Control-Allow-Headers: Authorization, Content-Type, Accept, Cache-Control`
- 当浏览器预检请求携带 `Access-Control-Request-Private-Network: true` 时，自动返回 `Access-Control-Allow-Private-Network: true`，允许公网 HTTPS 托管的 Dashboard 直连本机 `127.0.0.1` 或局域网 Controller API。
- 允许的 `OPTIONS` 预检在鉴权前返回 `204 No Content`，未允许的跨域请求（含预检）返回 `403`。

### 配置写回结果

触发配置写回的操作通过响应头 `X-Tsubasa-Config-Persisted` 报告 YAML 保存状态。值为 `false` 时，SQLite 中的变更已经生效，响应体仍保留操作结果，但重启后可能被原配置覆盖。请检查配置目录是否可写，修复后再次保存设置即可同步当前状态，无需重复创建节点或用户。

`sub_enabled` 和订阅地址的变更立即生效。若新地址绑定失败，保留原设置并恢复原监听。启动时指定的 `-no-sub` 或 `-sub-listen` 在本次运行期间优先于设置。

### `external_ui` 与 `external_ui_url` 托管

- 若在 `config.yaml` 中配置 `api.external_ui`（例如 `./ui`），启动时检测 `<external_ui>/index.html`：
  - 若缺失且配置了 `api.external_ui_url`（HTTP/HTTPS，最大下载 50 MiB，支持 `.zip` / `.tar.gz` / `.tgz`，含路径穿越 / 符号链接 / 解压体积 200 MiB 上限防护，原子替换与回滚），会自动拉取解压。
  - 就绪后，静态前端挂载于 `/ui/`（SPA 回退到 `index.html`），访问 `GET /` 会 `302` 重定向至 `/ui/`。
- 未配置或未就绪时，`GET /` 返回发现信息 JSON：`{ name, version, api: "/api/v1", auth_mode, hint }`；`/ui` 与 `/ui/*` 返回 `404`。

---

## 2. 公开接口（`/api/v1`，无需 Bearer 认证）

- `GET /api/v1/health` — 健康检查与能力元数据
- `GET /api/v1/meta` — 与 `/health` 相同，供外部 Dashboard 进行能力探测，返回：
  - `status` (`"ok"`), `version` (`"0.2.0"`), `api_version` (`"1"`), `auth_mode` (`"none" | "secret"`)
  - `exposure_mode` (`"local" | "lan" | "public"`), `tls_enabled`, `tls_fingerprint`（小写 SHA-256 十六进制）
  - `engine_ready`, `engine_version`, `config_path`, `external_ui_ready`
  - `capabilities`: `["config_writeback", "tls_socks", "external_ui", "static_exports", "public_bridge"]`
  - `os`, `arch`
- `GET /api/v1/auth/status` — 返回 `{ auth_mode, secret_required, initialized: true, authenticated }`
- `POST /api/v1/auth/login` — 校验 `{ secret }`（兼容回退字段 `password`）。不签发 Cookie 或 Session；`auth_mode: "none"` 时仅回环请求返回 `200 { authenticated: true, auth_mode: "none" }`，`auth_mode: "secret"` 时校验通过返回 `200 { authenticated: true, auth_mode: "secret" }`，失败返回 `401`。

---

## 3. 管理接口（需 Bearer `api.secret` 或回环免密）

### 概览、实时流与配置写回

- `GET /api/v1/overview` — 仪表盘汇总快照 `snapshot`、最近 20 条 `events`、各节点 `runtimes`、`engine_ready`、`engine_version`
- `GET /api/v1/telemetry/history?node_id=0&minutes=60` — 历史降采样流量/RTT/丢包/FEC 数据（`node_id=0` 为全局，`minutes` 范围 `1..10080`，最多 720 条）
- `GET /api/v1/events` — SSE 实时推送流（支持 `?token=<api.secret>` 回退；事件类型：`overview`、`node_state`、`event`、`log`，每 20s 发送 `: ping`）
- `GET /api/v1/config/yaml` — 读取当前单一事实源 `config.yaml`（若未落盘则由 SQLite 动态导出），返回 `{ path, yaml }`
- `POST /api/v1/exports/run` — 立即执行 `exports` 中声明的所有静态导出规则，原子写入磁盘并返回 `{ files: [{ format, output, mode, user, bytes }] }`

> 所有写操作（节点增删改/导入/批量删除或启停、订阅增删改、用户/设备增删改/轮换、设置更新、全局订阅 Token 轮换、引擎安装/激活/本地导入）均会自动将变更以**保留注释与 `${ENV}` 占位符**的 AST 方式原子写回 `config.yaml`（权限 `0600`），并重新生成已配置的静态 `exports`。

### 节点管理

- `GET /api/v1/nodes` — 列出所有节点（不含明文 `password`/`via`），附带 `runtime` 与实时 `telemetry`
- `POST /api/v1/nodes` — 新增节点并分配持久化 SOCKS5/控制端口
- `GET /api/v1/nodes/{id}` — 获取单个节点详情与运行态
- `PUT /api/v1/nodes/{id}` — 更新节点（`password` 留空保留原值；运行中节点自动重启应用）
- `DELETE /api/v1/nodes/{id}` — 停止进程/网关前端、删除节点并回收端口
- `POST /api/v1/nodes/{id}/duplicate` — 复制节点为静态节点并分配新端口
- `POST /api/v1/nodes/import` — `{ content, group_name, preview }` 支持 `tsubasa://`、多行、Base64、Yamabiko TOML 预览（`200`）与导入（`201`），并返回兼容性 `warnings`
- `POST /api/v1/nodes/batch` — `{ ids, action }`（`action`: `start | stop | restart | delete | enable | disable`），返回 `{ results: { "<id>": "ok" | "<error>" } }`
- `POST /api/v1/nodes/{id}/start|stop|restart` — 实例启停与重启（非 `on_demand` 模式下 `stop` 会同时关闭网关前端释放端口）
- `POST /api/v1/nodes/{id}/test` — 通过节点本地回环无 TLS 后端 SOCKS5 真实探测 TCP HTTP 与 UDP ASSOCIATE（可选 `{ probe_url, udp_target, udp_mode: "dns" | "echo" }`）
- `POST /api/v1/nodes/{id}/speedtest` — 通过节点本地回环后端执行有界下载测速（上限 10 MiB / 12s，可选 `{ speed_url }`）
- `GET /api/v1/nodes/{id}/toml` — 预览单节点 `exits` 模式 Yamabiko TOML（不含密码）
- `GET /api/v1/nodes/{id}/share?qr=1` — 获取 `tsubasa://` 分享链接 JSON 或 256px PNG 二维码
- `GET /api/v1/nodes/{id}/logs?limit=200` — 获取节点最近脱敏日志

### 上游订阅管理

- `GET /api/v1/subscriptions` — 列出订阅源
- `POST /api/v1/subscriptions` — 新增订阅 `{ name, url, interval_minutes, enabled }`
- `PUT /api/v1/subscriptions/{id}` — 更新订阅
- `DELETE /api/v1/subscriptions/{id}` — 删除订阅
- `POST /api/v1/subscriptions/{id}/refresh` — 手动刷新（增量更新，失败或空列表回滚；成功后若配置了 `exports` 会自动刷新导出文件）
- `POST /api/v1/subscriptions/refresh-all` — 刷新全部启用订阅
- `GET /api/v1/subscriptions/{id}/history` — 查看最近 50 条同步历史记录

### 订阅预览与二维码

- `GET /api/v1/export/preview` — 查询参数：
  - `format`: `clash | mihomo | provider | provider-snippet | verge | verge-js | v2ray | singbox`（默认 `clash`）
  - `mode`: `local | lan | public`（默认读取当前 `exposure_mode`）
  - `device_id` 或 `user`: 可选，指定启用用户以嵌入该用户凭据与独立 `sub_token`
  - `group`: Clash Verge 扩展脚本目标策略组
  - `provider`: Proxy Provider 名称
  - `inline`: `1` 启用 `verge`/`verge-js` 内联模式
  - 返回 `{ format, mode, server_host, tls_enabled, tls_fingerprint, sub_url, content, snippet }`
- `GET /api/v1/export/qr?url=...` — 生成 256px PNG 二维码（支持 `?token=<api.secret>` 回退）

### 代理用户 / 设备管理与局域网枚举

- `GET /api/v1/devices` — 列出所有授权用户/设备（`socks_key` 存储自定义密码或 `yb_` 密钥）
- `POST /api/v1/devices` — 创建用户/设备：
  - `name`（或别名 `username`，仅支持 `[A-Za-z0-9_-]{1,64}`）
  - `password`（可选）：自定义密码（长度 `>= 6` 位）或合法 `yb_` 密钥；留空则自动生成 256-bit `yb_` 密钥
  - `sub_token`（可选）：自定义订阅 Token；留空则自动生成 48 位随机十六进制字符串
  - `note`（可选）、`enabled`（可选，默认 `true`）
  - 创建自定义密码用户且当前存在直连运行的节点时，会自动切换并重启运行节点以挂载统一网关前端
- `PUT /api/v1/devices/{id}` — 更新 `{ note?, enabled?, password?, sub_token? }`（`public` 模式下拒绝禁用最后一个启用用户；若网关模式开关变化会自动重启运行节点）
- `POST /api/v1/devices/{id}/rotate` — 轮换为新的 `yb_` 密钥与订阅 Token 并热同步
- `DELETE /api/v1/devices/{id}` — 吊销并删除用户/设备（`public` 模式下拒绝删除最后一个启用且带凭据的用户）
- `GET /api/v1/network/interfaces` — 枚举本机非回环、非链路本地网卡地址（IPv4 优先）

### 引擎管理

- `GET /api/v1/engine/status` — 当前激活引擎、已安装版本列表、OS/架构与自动检测路径
- `GET /api/v1/engine/releases` — 查询 `AFK-in-RL/yamabiko` 官方 GitHub Releases
- `POST /api/v1/engine/install` — `{ tag_name, activate }` 校验 SHA-256 下载并原子安装
- `POST /api/v1/engine/activate` — `{ version }` 切换版本
- `POST /api/v1/engine/import-local` — `{ path, activate }` 离线导入并校验本地引擎
- `DELETE /api/v1/engine/versions/{version}` — 移除非激活版本记录

### 日志与系统设置

- `GET /api/v1/logs?node_id=0&limit=300` — 查询脱敏日志（`node_id=0` 为全局）
- `DELETE /api/v1/logs?node_id=0` — 清空内存与文件日志
- `GET /api/v1/logs/download?node_id=0` — 下载脱敏日志文件（支持 `?token=<api.secret>` 回退）
- `GET /api/v1/settings` — 获取管理器设置（**响应中始终清空 `api_secret`**）
- `PUT /api/v1/settings` — 增量覆盖合并更新设置（响应中同样清空 `api_secret`）：
  - 既有字段：`web_listen`, `sub_listen`, `socks_port_start`, `socks_port_end`, `control_port_start`, `control_port_end`, `startup_mode`, `idle_timeout_sec`, `max_retries`, `lan_enabled`, `lan_bind_addr`, `lan_publish_host`, `socks_allow_cidrs`, `socks_no_key_ips`, `probe_url`, `udp_probe_target`, `speedtest_url`, `allow_private_sub_urls`, `global_sub_token`（只读，请用轮换接口）, `active_engine_path`, `active_engine_version`
  - 新增字段：
    - Controller API：`api_enabled`, `api_secret`（留空/省略则保留原值）, `clear_api_secret`（仅 `PUT`，设为 `true` 可显式清空，非回环监听时拒绝清空）, `api_cors_origins`, `api_external_ui`, `api_external_ui_url`
    - 订阅服务：`sub_enabled`, `sub_base_url`
    - 监控与引擎：`monitor_enabled`, `engine_path`, `engine_auto_download`, `engine_version`
    - 暴露与 TLS：`exposure_mode`（`local | lan | public`；切至 `public` 必须至少有一个启用且带凭据的用户）, `tls_enabled`, `tls_self_signed`, `tls_cert_file`, `tls_key_file`, `tls_sni`
    - 静态导出：`exports`（`[{ format, output, mode, user, target_group, inline }]`）
  - 变更后自动热同步 TLS 配置、按需重启订阅监听与受影响节点/前端、写回 `config.yaml` 并执行静态导出。
- `POST /api/v1/settings/rotate-sub-token` — 轮换 `global_sub_token` 并写回配置

---

## 4. 独立订阅分发接口（`:18081`，仅限 `?token=`）

所有 `/sub/*` 端点均返回 `Profile-Update-Interval: 1`、`Subscription-Userinfo: upload=0; download=0; total=0` 与 `Cache-Control: no-store`。

- `GET /sub/clash?token=...` — Clash 完整订阅 YAML
- `GET /sub/mihomo?token=...` — Mihomo 完整配置 YAML（含 `tun.route-exclude-address`；启用 TLS 时附带 `tls: true`、`skip-cert-verify`、`fingerprint`）
- `GET /sub/provider?token=...` — Clash Proxy Provider YAML（仅 `proxies`）
- `GET /sub/verge.js?token=...&group=&provider=&inline=0|1` — Clash Verge Rev 幂等扩展脚本
- `GET /sub/v2ray?token=...` — Base64 编码的 v2rayNG `socks://` 节点列表。启用网关 TLS 时此格式不可用，返回 `400`
- `GET /sub/singbox?token=...` — sing-box v1.12+/v1.14 JSON 配置（TLS 关闭时输出 `type: "socks"` `version: "5"`；**TLS 开启时输出 `type: "http"` + `tls`（HTTP CONNECT over TLS）**，因 sing-box 原生 `socks` outbound 不支持 TLS）

通用可选查询参数：
- `mode=local|lan|public` — 覆盖输出模式（在 `lan`/`public` 模式下，使用**全局 Token** 拉取时**不会**嵌入任何用户密码，仅在使用对应**用户/设备 `sub_token`** 拉取时才会嵌入该用户凭据）。
- `public` 模式下，防回环 `DIRECT` 规则、`tun.route-exclude-address` 与 sing-box `route.rules` 会自动改为绕过**远程 Bridge 地址**（`lan_publish_host`），而非后端 `tsubasa-tun` 出口 IP。
