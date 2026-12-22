# 安装与使用教程

## 1. Windows AMD64（零门槛体验）

1. 从 Release 页面或本地编译的 `dist/` 获取 `tsubasa-manager-windows-amd64.exe`（或 `dist/tsubasa-manager.exe`），放入独立文件夹（例如 `D:\tsubasa-manager\`）。
2. 双击运行：
   - 自动在当前目录创建 `data\`（保存加密 SQLite 数据库、`.master.key`、日志与生成配置）。
   - 默认监听 `127.0.0.1:18080`（管理面板）与 `127.0.0.1:18081`（独立订阅服务），并自动打开浏览器访问 http://127.0.0.1:18080。
3. 首次打开设置管理员密码（至少 6 位）。
4. **准备 Yamabiko 引擎（二选一）**：
   - **界面一键安装（推荐）**：进入左侧 **「引擎管理」** → 点击右上角 **「检查官方更新」** → 选择最新版本一键下载并自动完成 `SHA256SUMS` 校验与激活；
   - **手动放置**：从 [AFK-in-RL/yamabiko Releases](https://github.com/AFK-in-RL/yamabiko/releases) 下载 `yamabiko-*-windows-amd64.zip`，解压后将 `yamabiko.exe` 放在同一目录（或在「引擎管理」填写本地路径离线校验导入）。

![引擎管理界面](images/ui-engine.png)

5. 进入 **「节点管理」→「批量/链接导入」**，粘贴 `tsubasa://...` 链接或识别二维码图片 → 点击 **「启动」** → 点击 **「测速」** 确认连通。
6. 进入 **「订阅分发」**，复制 Clash Verge Rev 订阅地址或扩展脚本并导入 Clash Verge Rev 即可使用（详见 [`clash-guide.md`](clash-guide.md)）。

> 也可通过命令行参数自定义数据目录与监听地址：
> ```powershell
> .\tsubasa-manager-windows-amd64.exe -data .\data -web 127.0.0.1:18080 -sub 127.0.0.1:18081 -no-browser
> ```

---

## 2. 从源码构建（Windows / Linux / macOS）

构建依赖：**Go 1.26+** 与 **Node.js 22+**（推荐使用 `mise` 或 `nvm` 管理版本，避免旧版 Node 导致 Vite 6 构建异常）。

### Linux / macOS

```bash
# 构建前端并交叉编译全平台二进制（Linux AMD64/ARM64 + Windows AMD64）
bash scripts/build-all.sh

# 运行单元测试
go test -race ./...
```

### Windows PowerShell

```powershell
# 1. 构建前端静态资源（若使用 mise 管理 Node 22）
Set-Location web
mise exec node@22 '--' npm ci
mise exec node@22 '--' npm run build
Set-Location ..

# 2. 编译内嵌前端的单文件 Go 可执行程序
$env:CGO_ENABLED = "0"
go build -trimpath -ldflags="-s -w -X main.Version=0.1.0" -o dist/tsubasa-manager.exe ./cmd/manager

# 3. 启动
.\dist\tsubasa-manager.exe -data .\data
```

---

## 3. Linux AMD64 / ARM64 运行

```bash
chmod +x tsubasa-manager-linux-amd64
./tsubasa-manager-linux-amd64 -data ./data -no-browser
```

后台部署可参考 `deploy/tsubasa-manager.service`（本程序不会擅自安装系统服务或开机自启）。

如需通过环境变量预置初始管理员密码（例如无头服务器）：

```bash
TSUBASA_MANAGER_PASSWORD='YourStrongPassword' ./tsubasa-manager-linux-amd64 -data ./data -no-browser
```

---

## 4. Docker 部署

```bash
docker compose up -d --build
```

默认仅映射 `127.0.0.1:18080` 与 `127.0.0.1:18081`，数据持久化在 `./data`。  
镜像遵循许可证隔离原则，**不内置** Yamabiko 二进制；启动容器后在 Web 界面「引擎管理」一键下载校验官方 Yamabiko 即可。

---

## 5. 局域网共享步骤

1. 在 **「设备管理」** 中开启 **「局域网共享开关」**，选择本机内网 IPv4（例如 `192.168.1.100`），点击「保存并应用」。
2. 点击 **「添加授权设备」**（如 `iphone`），系统自动生成 256-bit `yb_...` 密钥与独立订阅 Token，并热更新至运行中的 Yamabiko 实例（无需重启子进程）。
3. 在 **「订阅分发」** 切换为 **「局域网共享模式」** 并选择对应设备，手机客户端扫码即可导入。
4. **安全提醒**：局域网 SOCKS5 传输段本身**未加密**，仅限可信内网使用，切勿将端口映射到公网。
