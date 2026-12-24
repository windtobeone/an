# Android Web Debugger

轻量级容器化 Android 远程投屏与键鼠调试工作台（Go + Vue 3 + scrcpy v5.0.1 + Caddy），专为无图形界面的 Linux 主机与 VMware 虚拟机开发调试设计。

详细架构与 API 契约请参阅：[docs/ARCHITECTURE.md](./docs/ARCHITECTURE.md)。  
生产机零源码部署手册（Docker / 宿主机双模式 + GitHub Actions 发版）请参阅：[docs/DEPLOYMENT.md](./docs/DEPLOYMENT.md)。

## 生产机一键部署（零 Git 拉取，支持内网直连 + VPS FRP 穿透，amd64 / arm64）

```bash
# 模式 A：内网 Docker 一键部署（内置 :18443 自签 HTTPS，不传 FRP 参数则纯内网运行）
curl -fsSL https://github.com/windtobeone/an/releases/latest/download/install.sh \
  | sudo FRP_SERVER=adb.example.com FRP_PORT=7000 FRP_TOKEN="你的frpToken" FRP_REMOTE_PORT=18081 \
    bash -s -- --mode docker

# 模式 B：内网宿主机 systemd 一键部署（单文件二进制，可选同机托管 frpc）
curl -fsSL https://github.com/windtobeone/an/releases/latest/download/install.sh \
  | sudo FRP_SERVER=adb.example.com FRP_PORT=7000 FRP_TOKEN="你的frpToken" FRP_REMOTE_PORT=18081 \
    bash -s -- --mode host
```

> VPS 端模板（纯净 Caddy / 宿主机 Nginx 共存 + Fail2ban）、离线包安装、纯回环监听配置与排障详见 [docs/DEPLOYMENT.md](./docs/DEPLOYMENT.md)。

## 本地开发 / 源码构建（Docker Compose）

### 1. 手机端准备（以小米 MIUI / HyperOS 为例）
1. 进入 `设置 -> 我的设备 -> 全部参数与信息`，连续点击 `MIUI/OS 版本` 开启开发者模式。
2. 进入 `设置 -> 更多设置 -> 开发者选项`，开启：
   - **USB 调试**
   - **USB 调试（安全设置）**（关键：未开启时仅可看画面，无法鼠标点击）
   - 建议开启：**不锁定屏幕（充电时保持唤醒）**

### 2. 三种 ADB 连接方式（适配 VMware 开发）

#### 方式 A：无线 ADB（VMware 桥接网络最推荐）
1. 手机通过 USB 临时连接一次，执行 `adb tcpip 5555`（或使用 Android 11+ 无线调试）。
2. 在 `.env` 或 `docker-compose.yml` 中配置 `ADB_CONNECT_ADDR=<手机局域网IP>:5555`。

#### 方式 B：复用宿主机 ADB Server（适合 VMware USB 透传）
在宿主机 / 虚拟机 OS 层启动监听：
```bash
adb -a -P 5037 nodaemon server
```
并在 `docker-compose.yml` 中设置 `ADB_SERVER_SOCKET=tcp:host.docker.internal:5037`。

#### 方式 C：容器直通 USB（当前默认启用，非特权最小权限）
`deploy/docker-compose.yml` 默认以非 root 用户（`1000:0`）+ `cap_drop: [ALL]` + `device_cgroup_rules: ["c 189:* rmw"]` 挂载 `/dev/bus/usb:/dev/bus/usb`（无需 `privileged: true`）。在 VMware 中只需通过 `虚拟机 -> 可移动设备 -> 连接小米手机` 将 USB 透传进虚拟机即可（确保虚拟机 OS 本身未运行 `adb server` 抢占 USB 接口）。如通过自定义域名访问 HTTPS，可在 `deploy/.env` 中配置 `TLS_ALLOWED_HOSTS`。

### 3. 配置访问令牌并启动服务

服务默认开启 **Fail-Closed 令牌鉴权**，启动前先生成 `deploy/.env`（已加入 `.gitignore`，切勿提交）：

```bash
cd deploy
cp .env.example .env
# 生成 24 字节强随机令牌并写入 .env
sed -i "s/^AUTH_TOKEN=.*/AUTH_TOKEN=$(openssl rand -hex 24)/" .env
chmod 600 .env
docker compose up -d --build
```

- **HTTPS 入口（推荐，激活 WebCodecs 极速硬解）**：`https://<主机IP>:18443`（首次访问自签证书点击“高级 -> 继续前往”，输入 `AUTH_TOKEN` 即可解锁；可通过 `HTTPS_PORT` 环境变量覆盖）
- **HTTP 入口（自动降级 MSE 解码）**：`http://<主机IP>:18080`（可通过 `HTTP_PORT` 环境变量覆盖）

