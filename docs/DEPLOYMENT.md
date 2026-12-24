# 生产环境双端部署手册（内网主机 + 公网 VPS 穿透，零 Git 源码）

本手册说明如何在 **内网 Linux 生产机（接 Android 手机）** 与 **公网 VPS（如甲骨文 VPS）** 上零源码、免编译部署 Android Web Debugger，实现：
- **内网低延迟直连**：服务内置双监听自签 HTTPS（`https://<内网IP>:18443`），无需额外内网 Caddy 容器即可直接启用 WebCodecs 硬件解码（20–30ms 流畅度）；
- **外网安全远程访问**：内网机通过 `frpc`（强制 TLS 反向隧道）主动连出至公网 VPS（`frps` + Caddy 或宿主机既有 Nginx），由 VPS 终结正规 HTTPS/WSS 证书并前置限流与 Fail2ban 防护；
- **零端口冲突共存**：默认端口与 NetOps Bastion (`/root/pr`：`8080`/`9443`/`18080`) 完全错开，可直接共用同一台内网主机与同一台 VPS 上的同一个 `frps`（`TCP 7000`）。

---

## 1. 端口与双端网络规划

| 节点 | 运行组件 | 监听 / 放行端口 | 说明 |
| :--- | :--- | :--- | :--- |
| **公网 VPS** | `frps` + `Caddy`（纯净 VPS）<br>或 `frps` + 宿主机既有 `Nginx` | 公网入站 `TCP 80, 443, 7000`<br>内部回环 `127.0.0.1:18081` | `80/443` 提供公网 HTTPS/WSS；`7000` 接收 `frpc` TLS 隧道（**若 VPS 已为 `/root/pr` 跑着 `frps:7000`，直接复用即可，仅新增 Nginx/Caddy 站点指向 `127.0.0.1:18081`**） |
| **内网 Linux 主机** | `android-web-debugger` + 可选 `frpc`<br>（Docker 或宿主机 systemd） | `127.0.0.1:18081`（给 `frpc` / 本机反代）<br>`0.0.0.0:18443`（内网直连自签 HTTPS） | Docker 模式采用 `network_mode: host` 共享内网路由，配合非 Root `1000:0` + USB cgroup 直通；宿主机模式由低权限 `awd` 用户 + `udev` 规则运行 |

### 内网机两种部署模式选型

| 维度 | 模式 A：Docker 一键部署 (`--mode docker`) | 模式 B：宿主机原生部署 (`--mode host`) |
| :--- | :--- | :--- |
| **生产机依赖** | Docker Engine + Docker Compose v2 | 系统 `adb`（`android-tools`）+ `systemd` |
| **内网直连 HTTPS** | 内置双监听 `0.0.0.0:18443` 开箱即用 | 内置双监听 `0.0.0.0:18443` 开箱即用（可设空关闭，仅留 `127.0.0.1:18081`） |
| **FRP 公网穿透** | 传入 `FRP_SERVER` / `FRP_TOKEN` 自动启用 `--profile frp` | 传入 `FRP_SERVER` / `FRP_TOKEN` 自动校验安装 `frpc` 并托管为 systemd 服务 |
| **架构与离线支持** | `linux/amd64` + `linux/arm64`（GHCR 免登录拉取） | `linux/amd64` + `linux/arm64`（支持 `--archive` 离线包直装） |

---

## 2. 通过 GitHub Actions 自动构建与发版

仓库内置 [.github/workflows/release.yml](../.github/workflows/release.yml)，支持两种触发方式：

1. **推送版本 Tag（正式发版）**：
   ```bash
   git tag v1.0.0
   git push origin v1.0.0
   ```
2. **GitHub 页面手动触发（`Run workflow`）**：
   进入仓库 **Actions** → **Release** → **Run workflow**：
   - 填写 `version`（如 `v1.0.0`）：同时推送 GHCR `v1.0.0` + `v1.0` + `latest` 多架构镜像并发布 GitHub Release（含 `amd64`/`arm64` 宿主机发行包、`SHA256SUMS.txt`、`docker-compose.prod.yml`、`frpc.toml.example`、`vps-deploy-templates.tar.gz`、`install.sh`）；
   - `version` 留空：仅构建并推送 `ghcr.io/windtobeone/an:latest` 与 `:sha-xxxxxxx` 多架构镜像。

> [!NOTE]
> 首次推送到 GHCR 后，如生产机 `docker pull` 提示 `unauthorized`，请在 GitHub 仓库主页右侧 **Packages** → `an` → **Package settings** 将可见性设为 **Public**（仅需设置一次）。

---

## 3. 公网 VPS 端部署（需要外网访问时配置）

先将子域名（如 `adb.example.com`）的 `A` 记录解析到 VPS 公网 IP，并在云厂商安全组 / OCI Security List 与系统防火墙放行 `TCP 80, 443, 7000`。

在 VPS 上拉取模板包（无需 Git）：
```bash
mkdir -p /opt/awd-vps && cd /opt/awd-vps
curl -fsSL https://github.com/windtobeone/an/releases/latest/download/vps-deploy-templates.tar.gz | tar -xz
```

按 VPS 现状三选一：

### 方案 3.1：VPS 已在跑 `/root/pr` 的 `frps` + 宿主机 Nginx（最推荐，零新增容器）

无需再启动第二个 `frps`！直接复用现有 `TCP 7000` 和现有 `auth.token`：
1. 确保全局 `/etc/nginx/conf.d/websocket.conf` 已定义 `$connection_upgrade`（与 `/root/pr` 共用），并在 `/etc/nginx/conf.d/awd_limits.conf` 添加登录限流区：
   ```nginx
   limit_req_zone $binary_remote_addr zone=awd_login:10m rate=10r/m;
   ```
2. 复制 `/opt/awd-vps/nginx-awd.conf.example` 为 `/etc/nginx/sites-available/android-web-debugger` 并软链至 `sites-enabled/`：
   - 修改 `server_name` 为你的域名（如 `adb.example.com`）并填写证书路径（多网卡 VPS 按实际网卡 IP 修改 `listen <网卡IP>:80;` / `443 ssl http2;`）；
   - 确认保留 `client_max_body_size 512m;`、`proxy_request_buffering off;`、`location ^~ /internal { return 444; }`、`proxy_pass http://127.0.0.1:18081;` 与 WebSocket 86400s 长连接超时；
   - **不要在 Nginx 层额外添加 `Content-Security-Policy`**：后端已输出包含 `media-src 'self' blob:` 的精确 CSP，Nginx 只需保留 HSTS 即可。
3. 校验并重载 Nginx：
   ```bash
   sudo nginx -t && sudo systemctl reload nginx
   ```
4. 可选启用 Fail2ban 精确封禁（仅封 `http,https`，绝不连带封 `7000` 隧道）：
   ```bash
   sudo cp /opt/awd-vps/fail2ban-awd-auth.filter.example /etc/fail2ban/filter.d/awd-auth.conf
   sudo cp /opt/awd-vps/fail2ban-awd-scan.filter.example /etc/fail2ban/filter.d/awd-scan.conf
   sudo cp /opt/awd-vps/fail2ban-awd.jail.example /etc/fail2ban/jail.d/android-web-debugger.conf
   sudo systemctl reload fail2ban
   sudo fail2ban-client status awd-auth awd-scan
   ```

### 方案 3.2：VPS 已有宿主机 Nginx，但尚未部署 `frps`（含多网卡策略路由避坑）

```bash
cd /opt/awd-vps
cp frps.nginx.toml.example frps.toml
chmod 600 frps.toml
# 生成强随机 frp token 并填入 frps.toml（多网卡 VPS 将 bindAddr 改为目标网卡内网 IP）
openssl rand -hex 24
docker compose -f docker-compose.nginx.yml up -d
```
确认 `7000` 已监听后，按 **方案 3.1** 配置宿主机 Nginx 站点与 Fail2ban 即可。

### 方案 3.3：纯净独立 VPS（`80/443/7000` 均空闲，使用 `frps + Caddy` 自动 HTTPS）

```bash
cd /opt/awd-vps
cp frps.toml.example frps.toml
cp Caddyfile.example Caddyfile
chmod 600 frps.toml
# 1) 编辑 frps.toml 填入 openssl rand -hex 24 生成的 auth.token
# 2) 编辑 Caddyfile 将首行改为你的已解析域名（如 adb.example.com）
docker compose up -d
docker compose logs -f caddy frps
```

---

## 4. 内网生产机部署 — 模式 A：Docker 一键部署（推荐）

### 4.1 前置要求
- 内网机已安装 Docker Engine 与 Docker Compose v2；
- 若使用 USB 直通手机，确认宿主机未运行抢占 USB 的 `adb server`（可用 `adb kill-server` 释放）。

### 4.2 一键安装命令（无需 Git）

1. **仅内网直连部署**（内置 `https://<内网IP>:18443` 自签 HTTPS，无需额外 Caddy）：
   ```bash
   curl -fsSL https://github.com/windtobeone/an/releases/latest/download/install.sh \
     | sudo bash -s -- --mode docker
   ```
2. **同时开启 `frpc` 公网穿透**（传入 VPS 地址与与 VPS `frps.toml` 一致的 Token）：
   ```bash
   curl -fsSL https://github.com/windtobeone/an/releases/latest/download/install.sh \
     | sudo FRP_SERVER=adb.example.com FRP_PORT=7000 FRP_TOKEN="你的frpToken" FRP_REMOTE_PORT=18081 \
       bash -s -- --mode docker
   ```
   > 也支持命令行参数形式：`bash -s -- --mode docker --frp-server adb.example.com --frp-token "你的frpToken"`；国内网络可追加 `--gh-proxy https://<代理前缀>/`。

### 4.3 目录结构、查看令牌与运维

安装目录默认为 `/opt/android-web-debugger`：
```text
/opt/android-web-debugger
├── docker-compose.yml   # 来自 Release 的 docker-compose.prod.yml（network_mode: host + frpc profile）
├── .env                 # 0600 权限，自动生成 AUTH_TOKEN（升级不覆盖）
├── frpc.toml            # 0600 权限，启用 FRP 时生成（升级不覆盖）
└── install.sh           # 本地保留的运维/卸载脚本副本
```

```bash
# 查看自动生成的登录令牌 AUTH_TOKEN
sudo cat /opt/android-web-debugger/.env

# 查看运行状态与 frpc 隧道日志（出现 "start proxy success" 即穿透就绪）
cd /opt/android-web-debugger
sudo docker compose --profile frp ps
sudo docker logs --tail 30 android-web-frpc

# 升级到最新镜像（保留 .env、frpc.toml、adb_keys 与自签证书卷）
cd /opt/android-web-debugger
sudo docker compose --profile frp pull && sudo docker compose --profile frp up -d

# 卸载（默认保留 .env / frpc.toml / adb_keys；追加 --purge 彻底清理）
sudo /opt/android-web-debugger/install.sh --mode docker --uninstall
```

---

## 5. 内网生产机部署 — 模式 B：宿主机原生一键部署（systemd）

宿主机模式直接运行内嵌前端的 Go 单文件二进制，默认监听 **`LISTEN_ADDR=127.0.0.1:18081`**（供 `frpc` 或本机反代）+ **`TLS_LISTEN_ADDR=0.0.0.0:18443`**（内网直连自签 HTTPS）。若希望关闭内网直连端口仅留回环，安装时加 `--tls-listen-addr ""` 或事后在 `/etc/android-web-debugger/env` 清空 `TLS_LISTEN_ADDR` 即可。

### 5.1 前置要求：安装 `adb`
```bash
# Ubuntu / Debian
sudo apt update && sudo apt install -y adb curl

# RHEL / Rocky / CentOS / Fedora
sudo dnf install -y android-tools curl
```

### 5.2 一键安装命令（在线 / 带 `frpc` / 离线包）

1. **纯内网原生部署（默认仅本机回环 `127.0.0.1:18081` + 内网 HTTPS `:18443`）**：
   ```bash
   curl -fsSL https://github.com/windtobeone/an/releases/latest/download/install.sh \
     | sudo bash -s -- --mode host
   ```
   > 若生产机仅通过本机已有 Nginx/Caddy/Tailscale Serve 暴露，希望彻底只监听 `127.0.0.1:8080`（关闭内置 TLS 端口）：
   > ```bash
   > curl -fsSL https://github.com/windtobeone/an/releases/latest/download/install.sh \
   >   | sudo LISTEN_ADDR=127.0.0.1:8080 TLS_LISTEN_ADDR="" bash -s -- --mode host
   > ```
2. **原生部署 + 自动安装 `frpc` 穿透服务**（自动下载并校验官方 `frpc v0.61.1` SHA-256，注册为 `android-web-debugger-frpc.service`）：
   ```bash
   curl -fsSL https://github.com/windtobeone/an/releases/latest/download/install.sh \
     | sudo FRP_SERVER=adb.example.com FRP_PORT=7000 FRP_TOKEN="你的frpToken" FRP_REMOTE_PORT=18081 \
       bash -s -- --mode host
   ```
3. **离线发行包部署**（生产机无外网时）：
   ```bash
   sudo bash install.sh --mode host --archive ./android-web-debugger_v1.0.0_linux_amd64.tar.gz
   ```

### 5.3 安装路径与日常运维

| 路径 | 权限 / 属主 | 用途 |
| :--- | :--- | :--- |
| `/usr/local/bin/android-web-debugger` | `0755 root:root` | Go 单文件后端（内嵌前端） |
| `/usr/local/share/android-web-debugger/scrcpy-server.jar` | `0644 root:root` | 经 SHA-256 校验的 `scrcpy-server v5.0.1` |
| `/etc/android-web-debugger/env` | `0600 root:root` | 运行配置与 `AUTH_TOKEN`（升级不覆盖） |
| `/etc/android-web-debugger/frpc.toml` | `0640 root:awd` | `frpc` 隧道配置（启用 FRP 时生成，升级不覆盖） |
| `/var/lib/android-web-debugger/.android` | `0700 awd:awd` | `adbkey` 持久化目录 |
| `/var/lib/android-web-debugger/certs` | `0700 awd:awd` | 自动生成的自签 HTTPS 证书（`server.key` `0600`） |
| `/etc/systemd/system/android-web-debugger.service` | `0644 root:root` | 主服务（非 Root `awd` 用户） |
| `/etc/systemd/system/android-web-debugger-frpc.service` | `0644 root:root` | `frpc` 隧道服务（启用 FRP 时安装） |
| `/etc/udev/rules.d/51-android-web-debugger.rules` | `0644 root:root` | Android USB `plugdev` 非 Root 访问规则 |

常用命令：
```bash
# 查看登录令牌与服务状态
sudo cat /etc/android-web-debugger/env
sudo systemctl status android-web-debugger android-web-debugger-frpc
sudo journalctl -u android-web-debugger -f -n 100
sudo journalctl -u android-web-debugger-frpc -f -n 50

# 如不走 VPS FRP，也可直接配合 Tailscale Serve 暴露本机回环
sudo tailscale serve --bg http://127.0.0.1:18081

# 升级（保留现有 env、frpc.toml、adbkey 与自签证书）
curl -fsSL https://github.com/windtobeone/an/releases/latest/download/install.sh \
  | sudo bash -s -- --mode host

# 卸载（默认保留配置与数据；追加 --purge 彻底清理）
sudo /usr/local/share/android-web-debugger/install.sh --mode host --uninstall
```

---

## 6. 上线验证与常见排障

1. **验证双通道访问**：
   - **内网直连**：访问 `https://<内网IP>:18443`（首次信任自签证书后输入 `AUTH_TOKEN`，激活 WebCodecs 满帧硬解）。
   - **外网穿透**：先确认内网 `frpc` 日志出现 `login to server success` 与 `start proxy success`，再访问 `https://adb.example.com`。跨国 VPS 中继建议在顶栏“连接与画质”调至 `720p / 2 Mbps / 30 FPS` 以降低抖动。
2. **自定义公网域名 WebSocket 校验**：VPS Nginx/Caddy 已透传 `Host` 与 `X-Forwarded-Proto: https`，同源 WebSocket 默认自动放行；如需额外允许其他来源域名，可在 `.env` / `/etc/android-web-debugger/env` 添加 `ALLOWED_ORIGINS=https://adb.example.com` 并重启服务。
3. **更换 `AUTH_TOKEN`**：生成 `openssl rand -hex 24`（≥16 字节）替换配置并重启服务，旧会话 Cookie 立即失效。
4. **USB 设备未识别**：
   - 宿主机模式：重插手机触发新 `udev` 规则，执行 `sudo -u awd HOME=/var/lib/android-web-debugger ANDROID_USER_HOME=/var/lib/android-web-debugger/.android adb devices -l` 验证。
   - Docker 模式：确保宿主机无 `adb server` 抢占 USB，并在容器内执行 `sudo docker exec android-web-debugger adb devices -l`。
   - 小米手机能看画面但无法点击：确保开发者选项同时开启 **USB 调试** 与 **USB 调试（安全设置）**。
