# Tsubasa Manager REST & 订阅 API 文档

## 1. 服务端口与认证模型

| 服务 | 默认监听地址 | 认证方式 |
| --- | --- | --- |
| Web 管理面板与 REST API | `http://127.0.0.1:18080` | Cookie (`tsubasa_session`) 或 `Authorization: Bearer <admin_token>` |
| 订阅分发服务 | `http://127.0.0.1:18081` | Query 参数 `?token=<global_sub_token 或 device.sub_token>` |

> 管理员会话 Token **不能**用于访问 `/sub/*`，订阅 Token **不能**用于访问 `/api/v1/*`。

## 2. 公开接口（`/api/v1`）

- `GET /api/v1/health` — 健康检查，返回版本、引擎状态、OS/架构
- `GET /api/v1/auth/status` — 返回 `{ initialized, authenticated }`
- `POST /api/v1/auth/setup` — 首次初始化管理员密码 `{ password }`（>= 6 位）
- `POST /api/v1/auth/login` — 登录并下发 HttpOnly Cookie 与 Bearer Token `{ password }`

## 3. 管理接口（需管理员会话）

### 认证与概览
- `POST /api/v1/auth/logout` — 退出登录并销毁会话
- `PUT /api/v1/auth/password` — 修改密码 `{ current_password, new_password }`
- `GET /api/v1/overview` — 仪表盘汇总快照、最近事件、运行状态与引擎版本
- `GET /api/v1/telemetry/history?node_id=0&minutes=60` — 历史流量/RTT/丢包采样（`node_id=0` 为全局）
- `GET /api/v1/events` — SSE 实时推送流（事件类型：`overview`、`node_state`、`event`、`log`）

### 节点管理
- `GET /api/v1/nodes` — 列出所有节点（不含明文 `password`/`via`）
- `POST /api/v1/nodes` — 新增节点并自动分配持久化端口
- `GET /api/v1/nodes/{id}` — 获取单个节点详情与运行态
- `PUT /api/v1/nodes/{id}` — 更新节点（密码留空则保留原值；运行中节点自动重启应用）
- `DELETE /api/v1/nodes/{id}` — 停止进程、删除节点并回收端口
- `POST /api/v1/nodes/{id}/duplicate` — 复制节点（分配新端口）
- `POST /api/v1/nodes/import` — `{ content, group_name, preview }` 支持 `tsubasa://`、多行、Base64、Yamabiko TOML 预览与导入，并返回兼容性警告
- `POST /api/v1/nodes/batch` — `{ ids, action }` (`start|stop|restart|delete|enable|disable`)
- `POST /api/v1/nodes/{id}/start|stop|restart` — 实例启停与重启
- `POST /api/v1/nodes/{id}/test` — 真实通过节点 SOCKS5 探测 TCP HTTP 与 UDP ASSOCIATE（可选 `{ probe_url, udp_target, udp_mode: "dns"|"echo" }`）
- `POST /api/v1/nodes/{id}/speedtest` — 通过节点代理进行有界下载测速（上限 10MB / 12s）
- `GET /api/v1/nodes/{id}/toml` — 预览生成的单节点 `exits` 模式 TOML（无明文密码）
- `GET /api/v1/nodes/{id}/share?qr=1` — 获取 `tsubasa://` 分享链接或 QR PNG 图片
- `GET /api/v1/nodes/{id}/logs?limit=200` — 获取节点最近脱敏日志

### 上游订阅管理
- `GET /api/v1/subscriptions` — 列出订阅源
- `POST /api/v1/subscriptions` — 新增订阅 `{ name, url, interval_minutes, enabled }`
- `PUT /api/v1/subscriptions/{id}` — 更新订阅
- `DELETE /api/v1/subscriptions/{id}` — 删除订阅（保留已有节点）
- `POST /api/v1/subscriptions/{id}/refresh` — 手动刷新（增量更新，失败或空列表回滚）
- `POST /api/v1/subscriptions/refresh-all` — 刷新全部启用订阅
- `GET /api/v1/subscriptions/{id}/history` — 查看同步历史记录

### 订阅预览与导出
- `GET /api/v1/export/preview?format=clash|mihomo|provider|verge|v2ray|singbox&mode=local|lan&device_id=&group=&inline=0|1` — 预览生成的配置、订阅 URL 和 Provider 引用片段
- `GET /api/v1/export/qr?url=...` — 生成订阅 URL 二维码 PNG

### 设备与局域网共享
- `GET /api/v1/devices` — 列出授权设备
- `POST /api/v1/devices` — 创建设备（自动生成 `yb_` 256-bit 密钥与独立订阅 Token，热更新运行中实例）
- `PUT /api/v1/devices/{id}` — 启停设备或修改备注
- `POST /api/v1/devices/{id}/rotate` — 轮换设备密钥与订阅 Token
- `DELETE /api/v1/devices/{id}` — 吊销并删除设备（热更新运行中实例）
- `GET /api/v1/network/interfaces` — 枚举本机局域网 IP

### 引擎管理
- `GET /api/v1/engine/status` — 当前激活引擎、已安装版本列表与自动检测路径
- `GET /api/v1/engine/releases` — 查询 `AFK-in-RL/yamabiko` 官方 GitHub Releases
- `POST /api/v1/engine/install` — `{ tag_name, activate }` 校验 SHA-256 下载并原子安装
- `POST /api/v1/engine/activate` — `{ version }` 切换版本（失败自动回滚）
- `POST /api/v1/engine/import-local` — `{ path, activate }` 离线导入并校验本地引擎
- `DELETE /api/v1/engine/versions/{version}` — 移除非激活版本记录

### 日志与系统设置
- `GET /api/v1/logs?node_id=0&limit=300` — 查询脱敏日志
- `DELETE /api/v1/logs?node_id=0` — 清空日志
- `GET /api/v1/logs/download?node_id=0` — 下载日志文件
- `GET /api/v1/settings` — 获取管理器设置（含当前全局订阅 Token）
- `PUT /api/v1/settings` — 更新设置（自动热重载订阅监听器与运行模式）
- `POST /api/v1/settings/rotate-sub-token` — 轮换全局订阅 Token

## 4. 订阅分发接口（`:18081`，需 `?token=`）

- `GET /sub/clash?token=...` — Clash 完整订阅 YAML
- `GET /sub/mihomo?token=...` — Mihomo 完整配置 YAML（含 `tun.route-exclude-address`）
- `GET /sub/provider?token=...` — Clash Proxy Provider YAML
- `GET /sub/verge.js?token=...&group=&inline=0|1` — Clash Verge Rev 幂等扩展脚本
- `GET /sub/v2ray?token=...` — Base64 编码的 v2rayNG `socks://` 节点列表
- `GET /sub/singbox?token=...` — sing-box v1.14 JSON 配置
