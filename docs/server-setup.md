# 服务端配套配置教程

Tsubasa Manager 只管理客户端侧的 Yamabiko 实例。远端 VPS 需要运行官方 `tsubasa-tun` 出口服务（注意：`tsubasa-server` 仅用于单 UDP 服务转发，不能替代代理出口）。

## 1. 单用户出口示例（Linux VPS）

从 [AFK-in-RL/tsubasa Releases](https://github.com/AFK-in-RL/tsubasa/releases) 下载对应架构的 `tsubasa-tun`，确保服务器具备 `/dev/net/tun`、`CAP_NET_ADMIN` 以及 `nft` 或 `iptables`，并在防火墙放行 **UDP 15300**。

```bash
read -rs -p 'Tsubasa password > ' pw
echo
TSUBASA_PASSWORD="$pw" tsubasa-tun -mode server -listen :15300 \
  -tun-addr 10.9.0.1/24 -gateway -streams -fec -obfs
unset pw
```

或使用官方配置文件 `/etc/tsubasa/exit.toml`（参见上游 `deploy/exit.toml.example`）：

```toml
mode     = "server"
listen   = ":15300"
tun-addr = "10.9.0.1/24"
gateway  = true
streams  = true
fec      = true
obfs     = true
```

## 2. 服务端必须一致 vs 客户端可调参数

| 类别 | 参数 | 说明 |
| --- | --- | --- |
| **服务端必须一致** | 服务器地址/端口、密码、`transport`、`obfs`、`look`/`look-name`、`tcp-sni`、`fec.enabled`、`cc.enabled` | 任一项不一致会导致握手或传输失败 |
| **客户端可独立调整** | `paths`、`mtu`、`tun-mtu`、`tun-addr`、`fec.gen`、`fec.min`、`fec.target`、`fec.harq`、`streams.tcp`、`streams.udp`、`reorder`、`reorder-hold`、`reorder-depth`、`keepalive`、`pmtu`、`calibrate`、`window`、`policy`、`max-rate`、`conn-window`、`hop` | 无需修改 VPS 即可按本地网络质量调优 |

## 3. UDP 传输开关说明

- Mihomo 中的 `udp: true` 表示允许 Clash 向 Yamabiko 发送 SOCKS5 UDP 请求。
- Yamabiko 中的 `[streams] udp = false`（推荐默认）表示 UDP 作为 IP 包通过隧道传输，可享受 **FEC/HARQ 丢包纠错**（要求服务端开启 `-gateway` 并正确转发/NAT）。
- 设为 `true` 时作为流上数据报发送，无同等级包级纠错。

## 4. 多客户端接入提醒

多台客户端同时连接同一 VPS 时，服务端应启用 `multi = true`，各客户端使用不同的 `tun-addr`（默认 `10.9.0.2/24`）或配合 `peers.toml` 分配独立凭据。
