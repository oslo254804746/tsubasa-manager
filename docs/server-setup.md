# 服务端配套部署指南

Tsubasa Manager 只管理客户端侧的 Yamabiko 实例。远端 VPS 需要运行官方 `tsubasa-tun` 出口服务（注意：`tsubasa-server` 仅用于单 UDP 服务转发，不能替代代理出口）。

---

## 1. 环境前置要求（Linux VPS）

- 具备 `/dev/net/tun`、`CAP_NET_ADMIN` 以及 `nft` 或 `iptables`（主流 Ubuntu / Debian 云主机默认具备）。
- 在云厂商安全组 / 防火墙（以及本机 `ufw` / `firewalld`）放行目标 **UDP 端口**（默认 **UDP `15300`**）。
- 建议使用与客户端 Yamabiko 一致的主版本（当前推荐 **`v310.29`**，wire protocol 2）。

---

## 2. 生产推荐：下载校验 + systemd 托管部署（Linux AMD64）

### Step 1：下载并校验官方 Release

```bash
VERSION=310.29
mkdir -p /tmp/tsubasa-install && cd /tmp/tsubasa-install
curl -fsSL -O "https://github.com/AFK-in-RL/tsubasa/releases/download/v${VERSION}/SHA256SUMS-${VERSION}"
curl -fsSL -O "https://github.com/AFK-in-RL/tsubasa/releases/download/v${VERSION}/tsubasa-${VERSION}-linux-amd64.tar.gz"
grep "tsubasa-${VERSION}-linux-amd64.tar.gz" "SHA256SUMS-${VERSION}" | sha256sum -c -

tar -xzf "tsubasa-${VERSION}-linux-amd64.tar.gz"
install -m 0755 "tsubasa-${VERSION}-linux-amd64/tsubasa-tun" /usr/local/bin/tsubasa-tun
install -d -m 0755 /etc/tsubasa
install -m 0644 "tsubasa-${VERSION}-linux-amd64/deploy/systemd/tsubasa-tun.service" /etc/systemd/system/tsubasa-tun.service
```

*(ARM64 VPS 请将上述 `linux-amd64` 替换为 `linux-arm64`。)*

### Step 2：写入配置文件 `/etc/tsubasa/exit.toml`

不包含密码，直接对齐 Tsubasa Manager 默认节点参数：

```toml
mode        = "server"
listen      = ":15300"
tun-addr    = "10.9.0.1/24"
gateway     = true
streams     = true
fec         = true
obfs        = true
obfs-prefix = "tls"
multi       = true
```

> `gateway = true` 会在启动时自动开启 `net.ipv4.ip_forward = 1` 并配置 NAT 转发，收到 `SIGTERM` 停止时自动还原，无需手写 `iptables`。

### Step 3：写入高强度随机密码到 `/etc/tsubasa/tun.env`（`chmod 600`）

```bash
PSK=$(openssl rand -hex 20)
cat <<EOF > /etc/tsubasa/tun.env
TSUBASA_PASSWORD=${PSK}
TSUBASA_FLAGS=-config /etc/tsubasa/exit.toml
EOF
chmod 600 /etc/tsubasa/tun.env
echo "导入链接: tsubasa://${PSK}@<你的VPS公网IP>:15300?transport=udp&obfs=tls#My-Tsubasa-Node"
unset PSK
```

### Step 4：启动并验证服务

```bash
systemctl daemon-reload
systemctl enable --now tsubasa-tun
systemctl status tsubasa-tun --no-pager
ss -ulnp | grep 15300
```

确认日志出现类似 `tsubasa-tun server [udp]: [::]:15300 <- wire | tsub0 -> kernel | gateway=true multi=true` 即表示部署成功。将上一步打印的 `tsubasa://...` 链接复制到 Tsubasa Manager「节点管理」→「批量/链接导入」即可使用。

---

## 3. 快速命令行临时测试

如果只想临时在前台跑一次验证，可直接运行：

```bash
read -rs -p 'Tsubasa password > ' pw
echo
TSUBASA_PASSWORD="$pw" /usr/local/bin/tsubasa-tun -mode server -listen :15300 \
  -tun-addr 10.9.0.1/24 -gateway -streams -fec -obfs
unset pw
```

---

## 4. 服务端必须一致 vs 客户端可调参数

| 类别 | 参数 | 说明 |
| --- | --- | --- |
| **服务端必须一致** | 服务器地址/端口、密码、`transport`、`obfs`、`look`/`look-name`、`tcp-sni`、`fec.enabled`、`cc.enabled` | 任一项不一致会导致握手或传输失败 |
| **客户端可独立调整** | `paths`、`mtu`、`tun-mtu`、`tun-addr`、`fec.gen`、`fec.min`、`fec.target`、`fec.harq`、`streams.tcp`、`streams.udp`、`reorder`、`reorder-hold`、`reorder-depth`、`keepalive`、`pmtu`、`calibrate`、`window`、`policy`、`max-rate`、`conn-window`、`hop` | 无需修改 VPS 即可在 Manager 节点编辑页按本地网络质量调优 |

---

## 5. UDP 传输开关与多客户端说明

- **Mihomo 的 `udp: true`** 表示允许 Clash 向 Yamabiko 发送 SOCKS5 UDP 请求。
- **Yamabiko 的 `[streams] udp = false`**（推荐默认）表示 UDP 作为 IP 包通过隧道传输，可享受 **FEC/HARQ 丢包纠错**（要求服务端开启 `gateway = true`）；设为 `true` 时作为流上数据报发送，无同等级包级纠错。
- **多客户端接入**：开启 `multi = true` 后支持多台客户端同时接入同一 VPS，各客户端使用不同的 `tun-addr`（如 `10.9.0.2/24`、`10.9.0.3/24`），生产多用户场景可进一步配合上游 `peers.toml` 分配独立凭据。
