# Tsubasa Manager

**Tsubasa 协议节点管理器与本地 / 局域网代理订阅桥接平台**  
简体中文 | [English](README.en.md) | [Clash Verge Rev 接入教程](docs/clash-guide.md) | [服务端部署指南](docs/server-setup.md) | [安装与 Docker 教程](docs/install.md)

Tsubasa Manager 是一个单文件、内嵌 Web 管理面板的独立管理器（Go + Vue 3 + Naive UI + 纯 Go SQLite），通过编排官方 **Yamabiko** 外部子进程，让 **Clash Verge Rev、Mihomo、OpenClash、v2rayNG、sing-box** 等现有代理客户端**无需修改或替换内核**，即可直接使用 Tsubasa 协议节点。

> **许可证边界**：本项目采用 **MIT License**；上游 **Tsubasa** 与 **Yamabiko** 采用 **PolyForm Noncommercial 1.0.0** 非商业许可证，本项目**不引入、不修改、不打包**上游源码或二进制文件，仅在运行时调用外部独立 `yamabiko` 子进程（支持在界面内一键校验官方 Release SHA-256 下载或本地导入）。详见 [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md)。

---

## 工作原理：为什么需要它？

由于 Mihomo / Clash / sing-box / v2rayNG 内核原生不支持 `type: tsubasa`，Tsubasa Manager 为每个 Tsubasa 出口节点分配持久化本地（或局域网）标准 **SOCKS5** 桥接端口（`21000–21999`），再通过独立订阅服务自动生成各客户端可直接导入的配置与防 TUN 回环规则：

```text
浏览器 / 应用程序
       │
       ▼
Clash Verge Rev / Mihomo / sing-box / v2rayNG  ◄── 自动同步订阅 (:18081, 独立 Token 鉴权)
       │  标准 SOCKS5 (TCP + UDP)                  (自动注入服务器 IP 直连 / TUN 防回环排除)
       ▼
127.0.0.1:2100x  ──►  yamabiko 外部子进程       ◄── Tsubasa Manager 编排监管 (:18080, 会话认证)
       │  Tsubasa UDP + FEC/HARQ + 混淆            (节点密码仅通过 TSUBASA_PASSWORD 环境变量注入)
       ▼
远端 tsubasa-tun 出口服务器 (:15300)
```

- **常驻模式（`manual` / `all`）**：Clash 直接连接 `yamabiko` 子进程监听的 SOCKS5 端口，数据面**不经过 Manager 二次转发**，无多余跳数。
- **按需启动模式（`on_demand`）**：平时不常驻 `yamabiko` 以节省内存；Manager 先持有 `21000–21999` 稳定入口，首连触发 `singleflight` 懒启动（支持 TCP/HTTP/UDP ASSOCIATE），空闲超时自动回收。
- **Tsubasa 协议适用场景**：任何协议都无法突破物理光缆 RTT 下限，在低丢包顺畅链路上空载延迟与 VLESS+Reality 基本一致；但在**高延迟 + 丢包、晚高峰拥塞、特定包长丢弃（drop window）或直连 TCP 易卡死/超时**的劣化线路上，Tsubasa 的 UDP + 自适应 FEC/HARQ + `streams` + 多路径源端口优选（`paths`）能显著提升持续吞吐与连接稳定性。

---

## 界面与使用效果预览

### 1. 控制台概览
实时展示在线节点数、应用层上下行速率曲线、Yamabiko `/status` 实测 RTT / 丢包 / FEC 恢复统计与最近运行事件：

![控制台概览](docs/images/ui-overview.png)

### 2. 节点管理与引擎管理
支持 `tsubasa://` 分享链接、Base64、Yamabiko TOML 与二维码图片导入，自动分配持久化 SOCKS5 端口（`21000–21999`）；内置官方 Yamabiko 引擎管理，支持 SHA-256 强制校验一键下载与离线导入：

![节点管理](docs/images/ui-nodes.png)

![引擎管理](docs/images/ui-engine.png)

### 3. 多客户端订阅分发
一键切换 **Clash Verge Rev / Mihomo / OpenClash / v2rayNG / sing-box**，支持「本机模式（`127.0.0.1`）」与「局域网共享模式」，绝不在导出配置中泄露 Tsubasa 原始密码：

![订阅分发 - 完整订阅 YAML](docs/images/ui-distribution.png)

如果 Clash Verge Rev 中**已有其他机场订阅**，可切换到 **「Clash Verge 扩展脚本 (JS)」**，一键复制幂等扩展脚本，无侵入注入 Tsubasa 节点并自动写入 `tun.route-exclude-address` 与服务器直连防回环规则：

![订阅分发 - Clash Verge Rev 幂等扩展脚本](docs/images/ui-distribution-verge.png)

### 4. Clash Verge Rev 实机接入效果
将完整订阅 URL 或扩展脚本导入 Clash Verge Rev 后，Tsubasa 节点会以标准 `Socks5 / UDP` 节点以及 `URLTest` / `Fallback` 策略组的形式直接生效，可与现有 `VLESS` 等节点并存分流：

![Clash Verge Rev 实机效果](docs/images/clash-verge-proxies.png)

### 5. 网络监控（诚实遥测）
所有 RTT、入站原始丢包率、FEC 重建恢复数与后量子加密（`PQ`）状态均直接读取自 Yamabiko `/status` 控制接口；上游 `v310.29` 未暴露的计数器明确标注，绝不伪造指标：

![网络监控](docs/images/ui-monitor.png)

---

## 核心特性

- **零门槛单文件**：Go 后端 + 内嵌 Vue 3 + Naive UI 前端，内置纯 Go SQLite，无需安装 Node.js 或外部数据库。
- **完整的节点生命周期**：支持 `tsubasa://` 分享链接、多行、Base64、Yamabiko TOML 及二维码图片导入；自动将 `nodes` 转换为单节点 `exits` 模式并对 `via` 等不兼容参数给出明确警告。
- **自动端口与进程监管**：持久化分配 SOCKS5（`21000–21999`）与控制端口（`22000–22999`）；支持手动、全部启动、**按需启动**（含 `singleflight` 首连合并、TCP/UDP ASSOCIATE 代理与空闲回收）、异常指数退避重启及退出清理孤儿进程（Windows Job Object / Linux `Pdeathsig`）。
- **多客户端订阅分发**：
  - Clash 完整订阅 YAML
  - Mihomo 完整订阅 YAML（含 `tun.route-exclude-address`）
  - Clash Proxy Provider 片段
  - 幂等 Clash Verge Rev 扩展脚本（重复执行不产生重复配置）
  - v2rayNG Base64 `socks://` 订阅
  - sing-box v1.14 JSON 配置
- **局域网共享与设备授权**：复用 Yamabiko 官方 `[socks-keys]`（`yb_` 256-bit 密钥）2 秒热重载，支持独立设备订阅 Token 与一键吊销。
- **安全性优先**：节点密码以 AES-256-GCM 密文存储，仅通过 `TSUBASA_PASSWORD` 环境变量传给子进程，绝不写入 TOML、命令行、日志或导出订阅；管理面板（`18080`）与订阅服务（`18081`）认证严格隔离。

---

## 快速上手

### Windows 快速体验（推荐）

```text
1. 获取 tsubasa-manager-windows-amd64.exe，放入独立目录（如 D:\tsubasa-manager\）
2. 双击运行（自动打开 http://127.0.0.1:18080 并在同目录初始化 data\）
3. 首次打开设置管理员密码（至少 6 位）
4. 进入「引擎管理」→ 点击「检查官方更新」一键校验下载 yamabiko.exe（或直接放到同目录）
5. 进入「节点管理」→「批量/链接导入」粘贴 tsubasa:// 链接 → 点击「启动」
6. 进入「订阅分发」→ 复制 Clash Verge Rev 完整订阅或扩展脚本导入即可使用
```

### 从源码构建

需要 Go `1.26+` 与 Node.js `22+`（如通过 `mise` / `nvm` 管理）：

```bash
# 1. 安装前端依赖并构建内嵌静态资源至 internal/webembed/dist
cd web && npm ci && npm run build && cd ..

# 2. 编译当前平台二进制（或执行 bash scripts/build-all.sh 交叉编译全平台）
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o dist/tsubasa-manager ./cmd/manager

# 3. 运行 Go 单元测试（含竞态检测）
go test -race ./...

# 4. 启动服务
./dist/tsubasa-manager -data ./data -no-browser
```

### Docker 部署

```bash
docker compose up -d --build
```

默认仅映射 `127.0.0.1:18080` 与 `127.0.0.1:18081`，数据持久化在 `./data`。

---

## 文档导航

- [`docs/clash-guide.md`](docs/clash-guide.md) — Clash Verge Rev / Mihomo / OpenClash 图文接入与防 TUN 回环指南
- [`docs/install.md`](docs/install.md) — Windows / Linux / Docker 安装与局域网共享教程
- [`docs/server-setup.md`](docs/server-setup.md) — 远端 `tsubasa-tun` 服务端配套部署指南（含官方 systemd 配置）
- [`docs/api.md`](docs/api.md) — REST、SSE 与订阅分发 API 文档
- [`docs/architecture.md`](docs/architecture.md) — 系统架构与安全隔离设计文档
- [`docs/research.md`](docs/research.md) — 上游源码研究记录（基于 `v310.29`）
- [`docs/test-report.md`](docs/test-report.md) — 单元测试、真实 E2E 与 Windows 实机验证报告
- [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) — 第三方依赖与许可证声明
