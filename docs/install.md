# 安装与使用教程

## 1. Windows AMD64（零门槛体验）

1. 从 Release 页面或 `dist/` 获取 `tsubasa-manager-windows-amd64.exe`，放入独立文件夹（例如 `D:\tsubasa-manager\`）。
2. **可选准备 Yamabiko 引擎**：从 [AFK-in-RL/yamabiko Releases](https://github.com/AFK-in-RL/yamabiko/releases) 下载 `yamabiko-*-windows-amd64.zip`，解压后将 `yamabiko.exe` 放在同一目录；也可启动 Manager 后在网页「引擎管理」页面点击一键校验下载。
3. 双击 `tsubasa-manager-windows-amd64.exe`：
   - 自动在当前目录创建 `data\`（保存加密 SQLite 数据库、`.master.key`、日志与生成配置）。
   - 默认自动打开浏览器访问 `http://127.0.0.1:18080`。
4. 首次打开设置管理员密码（至少 6 位）。
5. 进入「节点管理」→「批量/链接导入」，粘贴 `tsubasa://...` 链接或识别二维码图片 → 点击「启动」→ 点击「测速」确认 TCP/UDP 均连通。
6. 进入「订阅分发」，复制 Clash Verge Rev 订阅地址或扩展脚本并导入 Clash Verge Rev 即可使用。

> 也可通过命令行指定参数：
> ```powershell
> .\tsubasa-manager-windows-amd64.exe -data .\data -web 127.0.0.1:18080 -sub 127.0.0.1:18081 -no-browser
> ```

## 2. Linux AMD64 / ARM64

```bash
chmod +x tsubasa-manager-linux-amd64
./tsubasa-manager-linux-amd64 -data ./data -no-browser
```

后台部署可参考 `deploy/tsubasa-manager.service`（本程序不会擅自安装系统服务或开机自启）。

如需通过环境变量预置初始管理员密码（例如无头服务器）：

```bash
TSUBASA_MANAGER_PASSWORD='YourStrongPassword' ./tsubasa-manager-linux-amd64 -data ./data -no-browser
```

## 3. Docker 部署

```bash
docker compose up -d --build
```

默认仅映射 `127.0.0.1:18080` 与 `127.0.0.1:18081`，数据持久化在 `./data`。  
镜像遵循许可证隔离原则，**不内置** Yamabiko 二进制；启动容器后在 Web 界面「引擎管理」一键下载校验官方 Yamabiko 即可。

## 4. 局域网共享步骤

1. 在「设备管理」中开启「局域网共享开关」，选择本机内网 IPv4（例如 `192.168.1.100`），点击「保存并应用」。
2. 点击「添加授权设备」（如 `iphone`），系统自动生成 256-bit `yb_...` 密钥与独立订阅 Token，并热更新至运行中的 Yamabiko 实例。
3. 在「订阅分发」切换为「局域网共享模式」并选择对应设备，手机扫码即可导入。
4. 安全提醒：局域网 SOCKS5 段**未加密**，仅限可信内网使用，切勿将端口映射到公网。
