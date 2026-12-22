# Tsubasa Manager 测试与验收报告

测试日期：2026-12-22  
测试环境：Linux x86_64 (`go 1.26.0` / `node v22.23.5`) 与原生 Windows AMD64 (`go 1.26.0` / `node v22.22.2`)  
外部验证引擎：官方 `yamabiko 310.29`（经 `SHA256SUMS-310.29` 校验）、`tsubasa v310.29`（回环出口 `testexit` + 真实公网新加坡 VPS `tsubasa-tun 310.29`）、`mihomo v1.19.35`、Clash Verge Rev、`sing-box v1.14.10`

---

## 1. Go 单元测试（`go test -race ./...`）

全部通过，零竞态告警：

| 测试包 | 覆盖内容 | 结果 |
| --- | --- | --- |
| `internal/node` | 官方 `tsubasa://` 解析/编码往返、`look`/`obfs` 互斥、`via` 与未知参数显式警告、Base64 批量导入、TOML `nodes -> exits` 自动转换与警告 | PASS |
| `internal/engine` | `yb_` 256-bit Crockford Base32 密钥生成与 CRC-32 校验、TOML 顶层键顺序、不含明文密码、`[socks-keys]` 渲染、`via` 拒绝校验 | PASS |
| `internal/exporter` | Clash / Mihomo / Proxy Provider / v2rayNG / sing-box 输出格式合法性、重复节点名去重、`route-exclude-address` 与直连防回环规则、零服务器密码泄露 | PASS |
| `internal/auth` | SQLite AES-256-GCM 密文落盘与解密往返、管理员会话与订阅 Token 严格隔离、端口分配唯一性、敏感信息脱敏正则 | PASS |
| `internal/process` | `on_demand` 按需代理 `singleflight` 并发 TCP CONNECT 合并（仅启动一次后端）、SOCKS5 `UDP ASSOCIATE` 双向回显转发 | PASS |
| `internal/subscription` | 增量更新保留自定义名称/标签/端口、空列表与 HTTP 500 自动回滚保护、SSRF 防护拦截回环地址 | PASS |

---

## 2. 真实端到端集成测试（Linux 隔离目录与端口）

使用临时目录 `/tmp/tsubasa-e2e/`（测试完成后已清理，未修改本仓库 `go.mod`）运行真实 `yamabiko 310.29`、`tsubasa v1.310.29` 回环出口、`mihomo v1.19.35` 和 `sing-box v1.14.10`，17 项全部通过：

1. **回环出口就绪**：`testexit`（`-fec -obfs -streams`）启动，监听 UDP `127.0.0.1:15390`。
2. **认证隔离**：无效 Token / 管理员 Token 访问 `/sub/*` 返回 `401`；订阅 Token 访问 `/api/v1/*` 返回 `401`。
3. **批量导入**：5 条 `tsubasa://` 链接批量导入并分配持久化端口（Node-1 `id=1`, `port=23100`）。
4. **多节点并发启动与资源占用**：5 个 `yamabiko 310.29` 实例同时在线（`online=5`），总 RSS 内存 **408.3 MiB**（含 Manager 主进程）。
5. **真实代理 TCP 与 SOCKS5 UDP ASSOCIATE 回显**：经 Node-1 实际请求 HTTP 服务 `tcp_ok=true (8ms)`，经 SOCKS5 `UDP ASSOCIATE` 至非回环测试地址 `198.51.100.1:9999` 收到 `testexit` 回显 `udp_ok=true (1ms)`。
6. **异常退出自动恢复**：`SIGKILL` 杀掉 Node-1 子进程后自动重启恢复：`PID 54821 -> 54870 (restarts=1)`。
7. **真实 `mihomo -t` 校验**：`/sub/clash` 与 `/sub/mihomo` 均通过 `mihomo v1.19.35 -t`（且不含服务器密码）。
8. **真实 Mihomo Proxy Provider 链路**：独立 `mihomo` 加载 HTTP `proxy-providers`（`/sub/provider`），真实 HTTP 请求经 `mihomo -> yamabiko -> testexit -> HTTP server` 返回 `TSUBASA_E2E_OK`。
9. **Clash Verge Rev 扩展脚本幂等性**：Node.js 连续执行 `/sub/verge.js` 3 次，确认 `proxy-groups[].use`、直连防回环规则和 `tun.route-exclude-address` 均无重复项。
10. **sing-box 与 v2rayNG 格式校验**：`/sub/singbox` 通过 `sing-box 1.14.10 check`；`/sub/v2ray` Base64 解码为标准 `socks://` URI 且不含服务器密码。
11. **局域网设备密钥热重载与吊销**：创建设备 `phone1` 生成合法 61 位 `yb_` 密钥并写入 `[socks-keys]`，**保持 Yamabiko PID `54914` 不变**完成热更新；吊销后立即从 TOML 移除。
12. **上游订阅失败回滚**：拉取有效订阅（节点数 `5 -> 6`）后切换至空订阅并刷新，节点数仍保持 `6`，未被清空。
13. **日志脱敏**：检索最近 500 条日志，无服务器密码或完整订阅 Token 泄露。
14. **优雅退出无孤儿进程**：发送 `SIGTERM` 关闭 Manager 后 `pgrep` 检查零残留 `yamabiko` 子进程。
15. **重启端口持久化**：重启 Manager 后 Node-1 端口仍保持 `23100`。
16. **按需启动 (`on_demand`)**：切换至按需模式后，首次请求懒启动后端并同时通过 TCP（`379ms`，含冷启动）和 UDP 回显（`1ms`）。
17. **按需空闲自动回收**：超过 `idle_timeout_sec=10` 后节点自动从 `running` 回收至 `sleeping` 状态，释放后端进程。

> 说明：步骤 5 中最初向 `127.0.0.1:<sinkPort>` 发送 UDP 探测超时，是因为 `testexit` 的 `relay.Server` 与 Yamabiko gVisor netstack 默认不对回环目标走隧道 UDP；改用非回环测试地址 `198.51.100.1:9999`（与真实公网 UDP 一致）后立即回显成功（`1ms`）。

---

## 3. 原生 Windows 实机冒烟与真实跨境公网联调（Clash Verge Rev）

在原生 Windows AMD64 桌面主机上编译并运行 `tsubasa-manager.exe`，对接部署在真实公网新加坡轻量 VPS（Ubuntu 26.04.1 LTS x86_64）的官方 `tsubasa-tun 310.29`（UDP `15300`，`gateway=true`、`streams=true`、`fec=true`、`obfs=true`、`multi=true`），完成完整闭环验收：

### 发现并当场修复的 2 个实机问题
1. **Windows 嵌入式 SPA 静态资源路径分隔符 Bug（`internal/api/server.go`）**：原代码使用 `filepath.Clean(req.URL.Path)` 检查 `embed.FS` 文件存在性，在 Windows 下会将 `/` 转为反斜杠 `\`，导致 `/assets/*.js` 与 `/assets/*.css` 全部匹配失败并误回退返回 `index.html`（触发浏览器严格 MIME 校验白屏）。改为跨平台的 `path.Clean("/" + req.URL.Path)` 后彻底修复。
2. **订阅分发页分段标签渲染 Bug（`web/src/views/DistributionView.vue`）**：在 `naive-ui@2.45.3` 下，自闭合无子节点的 `<n-tab-pane name="..." tab="..." />` 会因上游 `normalizeSlots(undefined)` 生成空默认插槽覆盖 `tab` 属性，导致客户端切换栏文字空白。改为标准无面板的 `<n-tab name="...">Label</n-tab>` 后全部 5 个客户端标签正常渲染。

### 实机功能与跨境链路测试结果
- **桌面浏览器全页面验收（Chrome）**：完成首次初始化 `/setup`、登录态 SQLite 持久化、「引擎管理」一键 SHA-256 校验下载并激活 `yamabiko 310.29`（`windows/amd64`, `fec gfni`）、「节点管理」导入与启停、「网络监控」实时遥测曲线、「订阅分发」5 客户端导出与预览，全部页面零 Console / Network 报错。
- **真实 Clash Verge Rev 端到端链路验证**（Windows 物理网卡直连新加坡 VPS，对照组直连 SSH TCP 22 因跨境链路劣化超时失败）：
  - **Clash Verge Rev 接入**：导入 Manager 导出的订阅后，节点以 `Socks5 / UDP` 形式正常显示，URLTest 实测延迟 `321 ms`（与同机 `VLESS + Reality` 的 `328 ms` 处于同一物理 RTT 水平）。
  - **经 Clash 代理端口（`127.0.0.1:7897`）实测**：
    - 出口 IP 与 Cloudflare Trace：确认落地新加坡 VPS（`loc=SG`、`colo=SIN`、`tls=TLSv1.3`）。
    - HTTP 204 连续 3 次探测：全部返回 `204`（`648 ms` / `653 ms` / `651 ms`，稳定约 2 个 RTT）。
    - **10 MB 下载实测**（`speed.cloudflare.com/__down?bytes=10000000`）：`10,000,000 B` 耗时 `4.19 s`，平均 **`2.39 MB/s`（约 `19.08 Mbps`）**。
    - **流量闭环核对**：测速前后本机 `yamabiko` 控制口 `/status` 的 `bytes_down` 精准增长 `+10.37 MB`，确认 Clash 流量 100% 经由本地 SOCKS5 桥接端口与 Tsubasa 隧道转发。

---

## 4. 跨平台交叉编译与交付产物

| 文件名 | 平台/格式 | 大小 | SHA-256 |
| --- | --- | --- | --- |
| `dist/tsubasa-manager-linux-amd64` | ELF 64-bit x86-64, statically linked | 16 MB | 见 `dist/SHA256SUMS.txt` |
| `dist/tsubasa-manager-linux-arm64` | ELF 64-bit ARM aarch64, statically linked | 15 MB | 见 `dist/SHA256SUMS.txt` |
| `dist/tsubasa-manager-windows-amd64.exe` | PE32+ executable (console) x86-64 | 16 MB | 见 `dist/SHA256SUMS.txt` |
