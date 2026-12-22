# Tsubasa Manager 架构设计文档

## 1. 总体架构

```text
                    ┌──────────────────────────────────────────┐
                    │             Tsubasa Manager              │
                    │  ┌────────────────────────────────────┐  │
                    │  │   内嵌 Vue 3 + Naive UI Web 面板    │  │
                    │  │  (默认 127.0.0.1:18080, 会话认证)   │  │
                    │  └─────────────────┬──────────────────┘  │
                    │                    │ REST + SSE          │
                    │  ┌─────────────────▼──────────────────┐  │
                    │  │  SQLite (AES-256-GCM 凭据加密)      │  │
                    │  │  节点 / 订阅 / 设备 / 流量 / 事件   │  │
                    │  └───────┬───────────────────┬────────┘  │
                    │          │                   │           │
                    │  ┌───────▼───────┐   ┌───────▼────────┐  │
                    │  │ 独立订阅服务   │   │ 进程监管与按需  │  │
                    │  │ 127.0.0.1:    │   │ SOCKS5/UDP 代理 │  │
                    │  │ 18081 (Token) │   │ (21000-21999)  │  │
                    │  └───────┬───────┘   └───────┬────────┘  │
                    └──────────┼───────────────────┼───────────┘
                               │                   │
                 Clash / Mihomo / v2rayNG     TSUBASA_PASSWORD
                 OpenClash / sing-box         环境变量注入 + IPC
                               │                   │
                               ▼           ┌───────▼────────┐
                         现有代理客户端     │ Yamabiko 子进程 │
                         (无需改内核)       │ (exits 单节点)  │
                                           └───────┬────────┘
                                                   │ Tsubasa UDP/TCP
                                                   ▼
                                            远端 Tsubasa 出口
```

## 2. 模块划分

| 目录 | 职责 |
| --- | --- |
| `cmd/manager` | 程序入口、命令行参数、Windows 自动打开浏览器、优雅退出信号处理 |
| `internal/config` | 管理器默认配置、端口区间校验、运行目录解析、局域网网卡枚举 |
| `internal/storage` | 纯 Go SQLite (`modernc.org/sqlite`)、WAL、Schema 迁移、`.master.key` 驱动的 AES-256-GCM 加密存储 |
| `internal/auth` | bcrypt 管理员密码、会话 Cookie/Bearer 认证、独立订阅/设备 Token 鉴权、敏感信息正则与精确脱敏 |
| `internal/node` | 节点领域模型（区分服务端必须一致与客户端可调参数）、官方 `tsubasa://` 解析/编码、Base64/TOML 批量导入、地区推断 |
| `internal/port` | 线程安全端口分配器，结合 DB 占用记录与操作系统 TCP/UDP 探测，支持持久化与回收 |
| `internal/engine` | `Engine` 扩展接口、`yb_` Crockford Base32 + CRC-32 密钥生成校验、Yamabiko TOML 渲染（不含密码）、Unix/TCP 控制 IPC 客户端、二进制探活 |
| `internal/process` | 跨平台进程组/Job Object 管理、日志环形缓冲与轮转、指数退避自动恢复、常驻模式 `[socks-keys]` 热同步、按需代理前端（TCP/HTTP/UDP ASSOCIATE + `singleflight` + 空闲回收） |
| `internal/subscription` | 带 SSRF 防护与体积/重定向限制的安全拉取、增量更新保留自定义名称/端口/标签、空列表/异常回滚保护、定时调度器 |
| `internal/exporter` | Clash、Mihomo、Proxy Provider、幂等 Verge JS 扩展脚本、v2rayNG Base64 `socks://`、sing-box v1.14 JSON 导出器 |
| `internal/monitor` | 2s 周期控制接口采集、真实速率/今日流量/内存统计、10s 降采样入库、TCP/UDP ASSOCIATE/下载速度实测器 |
| `internal/updater` | 仅限 GitHub 官方源的 Release 检查、SHA-256 强制校验、安全解压、`-version` 校验、原子切换与失败回滚 |
| `internal/api` | 双端口 HTTP 服务（管理 API + SSE + 内嵌 SPA，独立 Token 订阅服务） |
| `internal/webembed` | `//go:embed all:dist` 嵌入前端构建产物 |
| `web/` | Vue 3 + TypeScript + Vite + Pinia + Tailwind + Naive UI + ECharts 管理控制台 |

## 3. 安全与隔离设计

1. **双服务双凭据隔离**：管理接口 (`18080`) 仅接受管理员会话 Cookie/Bearer，订阅接口 (`18081`) 仅接受 `?token=`（全局 Token 或设备 Token），两者互不可用。
2. **密码零落盘到 TOML**：节点密码仅以 AES-256-GCM 密文存于 SQLite，启动 Yamabiko 子进程时通过 `TSUBASA_PASSWORD` 环境变量传入，不出现在命令行参数、TOML 文件、导出订阅或日志中。
3. **IPC 回环校验兼容**：Unix 下优先使用 `control = "unix:<path>"`（路径 `<= 95` 字节），并在 Go `http.Client` 请求中使用 `http://127.0.0.1/...` 作为 Host 以满足 Yamabiko `localGuard`。
4. **防孤儿进程**：Linux 使用 `Setpgid` + `Pdeathsig(SIGKILL)`；Windows 使用 `CREATE_NO_WINDOW | CREATE_NEW_PROCESS_GROUP` + Job Object `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`。
5. **诚实遥测**：所有展示的丢包率、RTT、交付/重建数据报数均来自 Yamabiko `/status`；上游 `v310.29` 未暴露的字段（如独立 HARQ 计数、底层冗余字节数、实测残余丢包率计数器）均显式标注，不伪造数据。

## 4. 未来扩展：`Engine` 接口与 Tsubasa Go SDK

`internal/engine.Engine` 已预留统一抽象接口。当前默认实现为独立的 `YamabikoProcessEngine`。若未来上游提供兼容的商业/开源授权或独立使用场景，可新增基于 `relay.NewPacketClient`、`OpenStream`、`OpenUDP`、`Stats` 的进程内适配器，而无需重写 API、订阅分发或前端界面。
