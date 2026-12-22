# Clash / Mihomo / Clash Verge Rev 接入教程

Mihomo 内核原生不支持 `type: tsubasa`，因此 Tsubasa Manager 通过独立管理的 Yamabiko 子进程提供本地或局域网 SOCKS5 桥接端口（`21000-21999`），再自动生成标准 Clash / Mihomo 订阅与扩展脚本。

## 方式一：完整订阅（推荐给无其他机场订阅的用户）

1. 在 Manager 「订阅分发」选择 **Clash Verge Rev** → **完整订阅 YAML**。
2. 复制订阅地址（例如 `http://127.0.0.1:18081/sub/clash?token=...`）。
3. 打开 Clash Verge Rev → 「订阅」→ 粘贴 URL 导入并启用。
4. 在代理页的 `Tsubasa` 策略组中选择具体节点、`♻️ 自动选择` 或 `⚡ 故障转移`。

## 方式二：Clash Verge Rev 扩展脚本（推荐给已有机场订阅的用户）

1. 在 Manager 「订阅分发」选择 **Clash Verge Rev** → **Clash Verge 扩展脚本 (JS)**。
2. 可选填写原订阅中已有的手动选择组名称（如 `🚀 节点选择`）；留空则自动匹配首个 `select` 策略组。
3. 在 Clash Verge Rev 中右键你的原订阅 → 打开「扩展脚本」→ 粘贴保存并重新应用订阅。
4. 脚本特性：
   - **完全幂等**：重复执行不会产生重复的 `proxy-provider`、重复策略组引用、重复规则或重复 TUN 排除网段。
   - **保留原有规则与节点**：通过 HTTP `proxy-providers`（或可选内联模式）无侵入注入。
   - **不包含任何 Tsubasa 服务器密码**。

## 方式三：Proxy Provider 片段（Mihomo / OpenClash）

选择 **Proxy Provider 片段**，将下方 YAML 合并到现有配置中，即可动态同步 Manager 的节点增删与端口变更。

## 关键：防止 TUN 路由回环

启用 Clash/Mihomo TUN 模式时，如果到 Tsubasa 服务器的 UDP/TCP 流量又被抓回 TUN 网卡，会导致隧道无限回环断网。

Manager 已自动执行两层防回环：
1. 在 `rules` 顶部前置所有节点的 `IP-CIDR,<server>/32,DIRECT,no-resolve` / `IP-CIDR6` / `DOMAIN` 直连规则。
2. 在 Mihomo 完整配置与 Verge 扩展脚本中自动将服务器 IP 写入 `tun.route-exclude-address`。

> **全局模式提醒**：全局模式（Global）会跳过分流规则，因此启用 TUN + 全局模式时必须依赖 `tun.route-exclude-address` 排除服务器 IPv4/IPv6。
