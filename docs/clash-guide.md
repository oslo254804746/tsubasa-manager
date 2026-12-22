# Clash Verge Rev / Mihomo / OpenClash 图文接入教程

Mihomo 内核原生不支持 `type: tsubasa`，因此 Tsubasa Manager 通过独立管理的 Yamabiko 子进程提供本地或局域网 SOCKS5 桥接端口（`21000–21999`），再自动生成标准 Clash / Mihomo 订阅与幂等扩展脚本。

---

## 前置检查

开始接入前，请先在 Tsubasa Manager（默认 http://127.0.0.1:18080）确认：

1. **引擎就绪**：「引擎管理」已激活官方 `yamabiko`（例如 `310.29`）。
2. **节点运行中**：「节点管理」中至少有一个节点处于绿色 **「运行中」** 状态（或已在「系统设置」开启 **按需启动** 模式），且记下或确认其分配的本地端口（如 `21000`）。

![节点管理状态确认](images/ui-nodes.png)

---

## 方式一：完整订阅导入（适合单独使用 Tsubasa 节点）

1. 打开 Manager 左侧 **「订阅分发」**，上方选择 **Clash Verge Rev** → **完整订阅 YAML**。
2. 点击「订阅地址」旁的 **复制** 按钮（格式如 `http://127.0.0.1:18081/sub/clash?token=...`）。

![订阅分发 - 完整订阅 YAML](images/ui-distribution.png)

3. 打开 **Clash Verge Rev** → 左侧 **「订阅」** → 粘贴该 URL → 点击 **「导入」** 并选中启用。
4. 切换到 **「代理」** 页面，即可看到自动生成的 `Tsubasa` 策略组、`♻️ 自动选择 (URLTest)`、`⚡ 故障转移 (Fallback)` 以及具体的 `Socks5 / UDP` 节点。

---

## 方式二：Clash Verge Rev 幂等扩展脚本（推荐给已有机场订阅的用户）

如果你原本在 Clash Verge Rev 里已经在使用其他机场订阅，不希望切换整套分流规则，直接用扩展脚本把 Tsubasa 节点无侵入合并进去即可：

1. 在 Manager **「订阅分发」** 选择 **Clash Verge Rev** → **Clash Verge 扩展脚本 (JS)**。
2. （可选）填写原订阅中你希望注入的目标策略组名（例如 `🚀 节点选择`）；留空时脚本会自动匹配第一个 `select` 类型策略组。
3. 点击右上角 **「一键复制配置」**。

![订阅分发 - Clash Verge 扩展脚本](images/ui-distribution-verge.png)

4. 在 **Clash Verge Rev** 中找到你正在使用的原订阅 → 右键该订阅卡片 → 点击 **「编辑扩展脚本」**（或全局扩展脚本）→ 粘贴保存并重新应用订阅。
5. 切回 **「代理」** 页面，即可看到 Tsubasa 节点（`Socks5 / UDP`）与你原有的其他节点（例如 `VLESS` / `Trojan` / `SS`）并排显示并可直接测延迟和切换：

![Clash Verge Rev 代理列表效果](images/clash-verge-proxies.png)

### 扩展脚本特性
- **完全幂等**：重复执行或更新原订阅时不会产生重复的 `proxy-provider`、重复策略组引用、重复规则或重复 TUN 排除网段。
- **自动同步节点变更**：默认通过 HTTP `proxy-providers` 指向本地 `127.0.0.1:18081/sub/provider`，你在 Manager 中新增/删除节点后 Clash 刷新 Provider 即可同步（也支持勾选「内联模式」直接静态写入）。
- **零密码泄露**：脚本中只包含本地/局域网 SOCKS5 端口与只读订阅 Token，不包含任何 Tsubasa 服务器密码。

---

## 方式三：Proxy Provider 片段（Mihomo / OpenClash）

1. 在「订阅分发」切换到 **Mihomo** 或 **OpenClash** → 选择 **Proxy Provider 片段**。
2. 复制页面下方的「配套引用片段」，合并到现有 Mihomo / OpenClash 配置的 `proxy-providers`、`proxy-groups`、`rules` 与 `tun.route-exclude-address` 中即可。
3. 如果 OpenClash 运行在旁路由/软路由上，而 Tsubasa Manager 运行在同局域网 PC 上，请先在 Manager「设备管理」开启 **局域网共享模式** 并创建独立授权设备，再切换至「局域网共享模式」导出对应设备配置。

---

## 关键：防止 TUN 路由回环

启用 Clash / Mihomo **TUN 模式** 时，如果 `yamabiko` 发往远端 Tsubasa 服务器的 UDP/TCP 流量又被系统虚拟网卡抓回 Clash，会导致隧道无限嵌套回环而彻底断网。

Tsubasa Manager 已自动执行两层防回环保护：
1. 在 `rules` 最顶部前置所有节点的 `IP-CIDR,<server>/32,DIRECT,no-resolve` / `IP-CIDR6` / `DOMAIN` 直连规则。
2. 在 Mihomo 完整配置与 Clash Verge 扩展脚本中自动将服务器 IP 写入 `tun.route-exclude-address`。

> **全局模式（Global）提醒**：全局模式会跳过 `rules` 分流规则，因此启用 **TUN + 全局模式** 时依赖 `tun.route-exclude-address` 排除远端服务器 IPv4/IPv6；请确认你的 Clash Verge Rev 配置中未手动覆盖掉脚本写入的 `tun.route-exclude-address`。

---

## 常见问题排查

- **Clash 里测延迟超时，但 Manager 节点显示「运行中」**：
  1. 先在 Manager「网络监控」或「节点管理」点击 **「测速」**，确认 Manager 自身经 `yamabiko` 到远端的 TCP/UDP 探测正常；
  2. 检查是否同时开启了 Clash TUN 模式但未应用防回环规则（导致 `yamabiko` 到服务器的 UDP 包被打回 TUN）；
  3. 检查远端服务器防火墙/云厂商安全组是否已放行对应 **UDP 端口**（默认 `15300`）。
- **延迟和直连 VLESS/TCP 差不多正常吗？**
  - **正常**。空载 URLTest 反映的是物理光缆 + BGP 路由的往返 RTT 下限，任何协议都无法突破光速。Tsubasa 的优势主要体现在**高 RTT + 丢包、晚高峰拥塞、特定包长丢弃或直连 TCP 易断流**场景下的持续吞吐与稳定性（可在节点编辑中适当调大 `paths` 如 `2–4` 或 `fec.min` 进一步调优，无需修改服务端）。
