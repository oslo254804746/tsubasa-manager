# Tsubasa Manager

**Tsubasa 协议节点管理器与本地/局域网代理订阅分发平台**

Tsubasa Manager 是一个单文件、内嵌 Web 管理面板的独立管理器，通过编排官方 **Yamabiko** 外部子进程，让 Clash Verge Rev、Mihomo、OpenClash、v2rayNG 和 sing-box 无需替换内核即可直接使用 Tsubasa 协议节点。

> 许可证提示：本项目采用 MIT License；上游 **Tsubasa** 与 **Yamabiko** 采用 **PolyForm Noncommercial 1.0.0** 非商业许可证，本项目**不引入、不修改、不打包**上游源码或二进制文件。详见 [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md)。

## 核心特性

- **零门槛单文件**：Go 后端 + 内嵌 Vue 3 + Naive UI 前端，内置纯 Go SQLite，无需安装 Node.js 或数据库。
- **完整的节点管理**：支持 `tsubasa://` 分享链接、多行、Base64、Yamabiko TOML 及二维码图片导入；自动将 `nodes` 转换为单节点 `exits` 模式并对 `via` 等不兼容参数给出明确警告。
- **自动端口与生命周期管理**：持久化分配 SOCKS5（`21000-21999`）与控制端口（`22000-22999`）；支持手动、全部启动、**按需启动**（含 `singleflight` 首连合并、TCP/UDP ASSOCIATE 代理与空闲回收）、异常指数退避重启及退出清理孤儿进程。
- **多客户端订阅分发**：
  - Clash 完整订阅 YAML
  - Mihomo 完整订阅 YAML（含 `tun.route-exclude-address`）
  - Clash Proxy Provider
  - 幂等 Clash Verge Rev 扩展脚本（重复执行不产生重复配置）
  - v2rayNG Base64 `socks://` 订阅
  - sing-box v1.14 JSON 配置
- **局域网共享与设备授权**：复用 Yamabiko 官方 `[socks-keys]`（`yb_` 256-bit 密钥）热重载，支持独立设备订阅 Token 与一键吊销。
- **诚实遥测与真实测速**：所有延迟、丢包估计、FEC 重建计数均来自 Yamabiko `/status`；主动测速真实经过 SOCKS5 代理完成 TCP 与 UDP ASSOCIATE 探测。
- **安全性优先**：节点密码以 AES-256-GCM 密文存储，仅通过 `TSUBASA_PASSWORD` 环境变量传给子进程，绝不写入 TOML、命令行或导出订阅；管理面板（`18080`）与订阅服务（`18081`）认证严格隔离。

## Windows 快速上手

```text
下载并解压 tsubasa-manager-windows-amd64.exe
  → 放入同目录的 yamabiko.exe（或在界面「引擎管理」一键校验下载）
  → 双击运行（自动打开 http://127.0.0.1:18080）
  → 设置管理员密码 → 导入 tsubasa:// 节点 → 启动节点
  → 在「订阅分发」复制 Clash Verge Rev 订阅或扩展脚本直接使用
```

## 从源码构建

```bash
# 1. 构建前端与全平台二进制（Linux AMD64/ARM64 + Windows AMD64）
bash scripts/build-all.sh

# 2. 运行后端单元测试
go test -race ./...

# 3. Docker 部署
docker compose up -d --build
```

## 文档导航

- [`docs/install.md`](docs/install.md) — 安装、Docker 与局域网共享教程
- [`docs/clash-guide.md`](docs/clash-guide.md) — Clash Verge Rev / Mihomo / OpenClash 接入与防 TUN 回环指南
- [`docs/server-setup.md`](docs/server-setup.md) — 远端 `tsubasa-tun` 服务端配套配置指南
- [`docs/api.md`](docs/api.md) — REST、SSE 与订阅分发 API 文档
- [`docs/architecture.md`](docs/architecture.md) — 架构与安全隔离设计文档
- [`docs/research.md`](docs/research.md) — 上游源码研究记录（基于 v310.29）
- [`docs/test-report.md`](docs/test-report.md) — 单元测试、真实 E2E 与浏览器验证报告
- [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) — 第三方依赖与许可证声明
