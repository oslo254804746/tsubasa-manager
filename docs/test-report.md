# Tsubasa Manager 测试与验收报告

测试日期：2026-12-22  
测试环境：Linux x86_64 (`go 1.26.0` / `node v22.23.5`)  
外部验证引擎：官方 `yamabiko 310.29`（经 `SHA256SUMS-310.29` 校验）、`tsubasa v1.310.29`（独立临时回环出口 `testexit`）、`mihomo v1.19.35`、`sing-box v1.14.10`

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

## 2. 真实端到端集成测试（隔离目录与端口）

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

## 3. 前端构建与 Web UI 验证

- **类型检查与构建**：`cd web && npm run build`（`vue-tsc --noEmit && vite build`）通过，零错误，产物内嵌至 `internal/webembed/dist/`。
- **实时浏览器验证**：
  - 使用内建浏览器访问 `http://127.0.0.1:18280`，确认自动跳转至 `/setup`（`初始化 Tsubasa Manager`），以及初始化后跳转 `/login`（`1280×712`），布局清晰、中文排版正常、无重叠或截断、错误提示 Toast 正常。
  - **环境限制说明**：在远程浏览器沙盒中，自动化提交密码表单的 `POST /api/v1/auth/setup` 与 `POST /api/v1/auth/login` 被外部浏览器沙盒代理返回 `HTTP 403 Forbidden`（已通过源码检索确认本项目及 `chi/v5` 均未产生任何 `403` 响应，且使用 `curl` 携带完整 `Origin` / `Referer` / `Sec-Fetch-*` 浏览器请求头调用两接口均返回 `HTTP/1.1 200 OK`）。因此受沙盒限制，登录后 9 个视图的浏览器交互截图未在沙盒浏览器内完成。
- **全路由与接口实测补充**：使用 Bearer Token 对运行中服务全部 9 个前端路由（`/`、`/nodes`、`/subscriptions`、`/distribution`、`/monitor`、`/devices`、`/engine`、`/logs`、`/settings`）、全部核心管理 API 及 6 种导出预览格式（`clash`、`mihomo`、`provider`、`verge`、`v2ray`、`singbox`）逐一验证，全部返回 `HTTP 200 OK`。

---

## 4. 跨平台交叉编译与交付产物

| 文件名 | 平台/格式 | 大小 | SHA-256 |
| --- | --- | --- | --- |
| `dist/tsubasa-manager-linux-amd64` | ELF 64-bit x86-64, statically linked | 16 MB | 见 `dist/SHA256SUMS.txt` |
| `dist/tsubasa-manager-linux-arm64` | ELF 64-bit ARM aarch64, statically linked | 15 MB | 见 `dist/SHA256SUMS.txt` |
| `dist/tsubasa-manager-windows-amd64.exe` | PE32+ executable (console) x86-64 | 16 MB | 见 `dist/SHA256SUMS.txt` |

> **平台验证边界说明**：`tsubasa-manager-windows-amd64.exe` 已在 Linux 环境下成功交叉编译并通过 `file` 格式校验（`PE32+ x86-64`），其中包含 `CREATE_NO_WINDOW`、Job Object 防孤儿进程与启动自动打开浏览器逻辑，但本机为 Linux VM，**尚未在原生 Windows 桌面主机上进行双击启动与托盘/杀软实机冒烟测试**，建议在 Windows 主机执行最终验证。
