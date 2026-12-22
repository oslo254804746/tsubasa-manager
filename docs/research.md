# Tsubasa Manager 上游源码研究与关键技术决策

研究基准日期：2026-12-22  
研究对象：`AFK-in-RL/tsubasa@v310.29`、`AFK-in-RL/yamabiko@v310.29`、`MetaCubeX/mihomo@v1.19.35`、`2dust/v2rayNG`、`SagerNet/sing-box@v1.14.10`

## 1. 许可证边界与隔离架构

| 上游项目 | 许可证 | 集成方式 |
| --- | --- | --- |
| `AFK-in-RL/tsubasa` | PolyForm Noncommercial 1.0.0 | **不引入 `go.mod`，不复制源码** |
| `AFK-in-RL/yamabiko` | PolyForm Noncommercial 1.0.0 | **独立外部子进程调用**，由用户自行下载或经 Manager 从官方 GitHub Releases 校验下载，不随仓库打包分发 |
| `MetaCubeX/mihomo` | GPL-3.0 | 仅输出兼容的 YAML 配置、Proxy Provider 与 Clash Verge Rev 扩展脚本，不修改/不合并内核 |
| `tsubasa-manager`（本项目） | MIT License | 管理编排、配置生成、订阅分发与 Web UI |

> 商业使用或重新分发 Tsubasa/Yamabiko 二进制须单独向原作者核实授权。

## 2. 官方 `tsubasa://` 分享链接格式（源自 `yamabiko@v310.29/internal/subscribe/subscribe.go`）

标准格式：

```text
tsubasa://PASSWORD@host:port?transport=udp|tcp|faketcp|faketcp-auto&obfs=tls|none&sni=HOST&look=quic|tls&via=RELAY_KEY#Name
```

校验规则：
- `host:port` 必填，端口范围 `1..65535`；名称缺省时取 `host:port`。
- `transport` 默认 `udp`，合法值：`udp`、`tcp`、`faketcp`、`faketcp-auto`。
- `obfs` 合法值：`""`、`none`、`tls`；当非空且不为 `none` 时 `Obfs = true`。
- `look` 合法值：`""`、`quic`（用于 `udp`/`faketcp-auto`）、`tls`（用于 `tcp`/`faketcp`）；设置 `look` 时必须同时提供 `sni`，且与 `obfs=tls` 互斥。
- `via` 为中继链密钥，与 `transport=tcp` 不兼容。

**关键限制（必须在导入和启动时显式提示，禁止静默丢弃）：**
1. Yamabiko `v310.29` 在 `socks-listen` 模式下**不支持 `nodes = [...]`**，会拒绝启动（`socks-listen needs exits/server; nodes are not supported in socks mode yet`）。因此 Manager 必须将每个节点转换为单节点 `exits = ["node=host:port"]` 配置。
2. Yamabiko `v310.29` 的 `exits` 模式不支持 `via` 中继链字段。Manager 解析时保留 `via` 并记录 `import_warnings`，在尝试启动该节点时给出明确错误。
3. 任意未知 query 参数均记录到 `import_warnings` 中供用户审阅。

## 3. Yamabiko `v310.29` TOML 配置与运行约束

参考 `internal/yamabiko/fields.go`、`configvalidate.go`、`socksmode.go`、`main.go`：

- **键顺序约束**：所有顶层键（`exits`、`socks-listen`、`control`、`tun-addr`、`tun-mtu`、`mtu`、`transport`、`tcp-sni`、`tcp-insecure`、`look`、`look-name`、`max-rate`、`conn-window`、`window`、`policy`、`calibrate`、`pmtu`、`reorder`、`reorder-hold`、`reorder-depth`、`paths`、`keepalive`、`hop`、`verbose`）必须写在任何 `[section]` 之前。
- **凭据安全**：密码**严禁**写入生成的 TOML，也**严禁**出现在命令行参数中；统一通过子进程环境变量 `TSUBASA_PASSWORD` 传入。
- **参数兼容性**：
  - `look != ""` 时必须设置 `look-name`，`[obfs] enabled = false`，不能设置 `tcp-sni`，且 `look` 需与 `transport` 匹配（`quic` 对应 `udp`/`auto`/`faketcp-auto`，`tls` 对应 `tcp`/`faketcp`）。
  - `paths > 1` 仅支持 UDP 类传输（`udp`、`auto`、`faketcp-auto`）。
  - `socks-listen` 与 `gateway.enabled = true`、`[lanes]` 互斥；`tun-addr` 在 SOCKS 模式下默认 `10.9.0.2/24`。
  - `streams.tcp` 默认 `true`；`streams.udp` 默认 `false`（UDP 以 IP 包走隧道以保留 FEC/HARQ 纠错；设为 `true` 时作为流数据报发送，无同等级包级纠错）。
- **区分服务端必须一致的参数与客户端可独立调整的参数**：
  - 服务端需一致：服务器地址/端口、密码、`transport`、`obfs`、`look`/`look-name`、`tcp-sni`、`fec.enabled`、`cc.enabled`、`via`。
  - 客户端可独立调整：`paths`、`mtu`、`tun-mtu`、`tun-addr`、`fec.gen`、`fec.min`、`fec.target`、`fec.harq`、`streams.tcp`、`streams.udp`、`reorder`、`reorder-hold`、`reorder-depth`、`keepalive`、`pmtu`、`calibrate`、`window`、`policy`、`max-rate`、`conn-window`、`hop`、`apps.smart-dns`。

## 4. 控制接口 IPC 与 `localGuard` 细节

源自 `internal/yamabiko/controlsock.go`、`control.go`：
- `control` 支持 `unix:<path>`（Linux/Unix 下路径不超过 107 字节；Manager 在 Unix 下当路径 `<= 95` 字节时优先使用 `unix:`，否则回退 `127.0.0.1:<control_port>`；Windows 使用 `127.0.0.1:<control_port>`）。
- **重要细节**：`localGuard` 即使在 Unix Domain Socket 连接上也会校验 `originIsLoopback("http://" + r.Host)`。因此 Go `http.Client` 通过 Unix Socket 拨号时，请求 URL 的 Host **必须使用 `http://127.0.0.1/...`**，否则会返回 `403 Forbidden`。
- 使用的端点：`GET /healthz`、`GET /status`、`GET /metrics`、`POST /quit`。

## 5. 遥测指标真实性定义（源自 `tsubasa@v310.29/metrics/metrics.go` 与 `internal/fec/fec.go`）

`GET /status` 返回的 `stats` 字段语义如下：
- `loss_pct`：**FEC 解码器统计的入站原始链路丢包率估计值（%）**；FEC 关闭或无流量时为 `0`。
- `delivered`：已向上层交付的应用数据报总数。
- `recovered`：`delivered` 中由 FEC 重建恢复的数据报数量。
- `bytes_up` / `bytes_down`：**应用层有效载荷字节数**（非含冗余包的底层 UDP 线路字节数）。
- `rtt_ms`、`min_rtt_ms`、`btlbw_mbps`、`max_wire`、`window_lo`、`window_hi`、`secured`（后量子密钥状态）、`hops`。
- `paths`（当 `paths > 1` 时存在）：`[{id, active, dead, rtt_ms, loss?, sent, received}]`。

**当前上游 v310.29 未单独暴露的指标（UI 明确标注“上游未暴露/目标估计”，绝不伪造）：**
- 独立的 HARQ 重传恢复计数（`recovered` 为 FEC 重建计数）。
- 底层原始冗余字节数 / 真实冗余流量比例（仅展示应用层有效载荷流量 `bytes_up`/`bytes_down`）。
- 实测恢复后的剩余丢包率计数器（仅展示配置的 `fec.target` 作为残余丢包率**目标值**）。
- 可基于真实计数器计算的指标：`fec_recovery_ratio = recovered / delivered`。

## 6. 局域网共享与 `[socks-keys]` 热重载

源自 `internal/socks/key.go`、`internal/yamabiko/socksaccess.go`：
- 官方密钥格式：前缀 `yb_` + 58 位小写 Crockford Base32 字符（字母表 `0123456789abcdefghjkmnpqrstvwxyz`，无填充），编码 `32 随机字节 || BigEndian(CRC32-IEEE(32 随机字节))`，共 36 字节、61 字符。
- 认证方式：局域网客户端通过 SOCKS5 RFC 1929 用户名/密码（或 HTTP Proxy-Authorization）提交密钥作为密码（任意用户名）。
- 热重载：`watchSocksAccess` 每 2 秒轮询配置文件变更，修改 `[socks]` / `[socks-keys]` 并原子写回后无需重启 Yamabiko 即可生效。
- 安全限制：SOCKS5 局域网通信本身**未加密**，仅适合可信局域网，严禁将未认证的 SOCKS5 暴露到公网。

## 7. 客户端订阅格式核验

- **Mihomo / Clash Verge Rev / OpenClash**：原生内核不支持 `type: tsubasa`，必须导出 `type: socks5` + `udp: true`。使用 `IP-CIDR`/`IP-CIDR6`/`DOMAIN` `DIRECT` 规则置顶防回环，Mihomo 输出同时包含 `tun.route-exclude-address`。完整配置不依赖 `GEOIP` 数据库以确保独立 `mihomo -t` 可通过。
- **v2rayNG**（源自 `2dust/v2rayNG` `SocksFmt.kt`）：
  - 有认证：`socks://<base64url(user:pass)>@host:port#<escaped_name>`
  - 无认证：`socks://host:port#<escaped_name>`
  - 订阅为上述多行链接的 Base64 编码。
- **sing-box v1.14**（源自 `SagerNet/sing-box` `option/simple.go`）：使用 `"type": "socks", "version": "5"` 出站，`selector`/`urltest` 策略组，`route.rules` 中使用 `ip_is_private` 与服务器直连规则，不使用已弃用的 `block`/`dns` 出站类型。

## 8. 官方 Release 资产格式（`AFK-in-RL/yamabiko`）

- 校验文件：`SHA256SUMS-<ver>`，每行格式 `<sha256_hex> *<filename>`。
- 归档文件：`yamabiko-<ver>-linux-amd64.tar.gz`、`yamabiko-<ver>-linux-arm64.tar.gz`、`yamabiko-<ver>-windows-amd64.zip`、`yamabiko-<ver>-darwin-amd64.tar.gz`、`yamabiko-<ver>-darwin-arm64.tar.gz`。
- `-version` 输出：`yamabiko <ver> (wire protocol <n>; go<x> <os>/<arch>; fec <kernel>)`。

## 9. 架构与开发决策

1. **后端**：Go 1.24 + `chi/v5` + 纯 Go SQLite（`modernc.org/sqlite`）+ `embed` 内嵌 Vue 3 构建产物，实现单可执行文件零运行时依赖。
2. **双端口隔离**：默认 Web 管理面板监听 `127.0.0.1:18080`（管理员会话认证），订阅服务监听 `127.0.0.1:18081`（独立订阅 Token / 设备 Token 认证）；两类凭据严格隔离。
3. **运行模式**：完整实现 `manual`（手动）、`all`（全部启动）和 `on_demand`（按需启动，Manager 持有稳定 SOCKS5/HTTP/UDP ASSOCIATE 入口，`singleflight` 合并首连并支持空闲回收）。
4. **Windows 无弹窗进程树管理**：`CREATE_NO_WINDOW | CREATE_NEW_PROCESS_GROUP` + Job Object `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` 确保不弹出 CMD 窗口且无孤儿进程。
5. **Tsubasa Go SDK 扩展口**：定义 `internal/engine.Engine` 接口，当前实现 `YamabikoProcessEngine`，未来可接入基于 `relay.NewPacketClient`/`OpenStream`/`OpenUDP`/`Stats` 的原生实现（需先解决 PolyForm 非商业许可问题）。
