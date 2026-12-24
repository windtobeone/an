# 生产环境部署手册（零 Git 源码）

本手册面向无图形化界面的 Linux 生产主机（物理机、家庭小主机、树莓派 / ARM 盒子或 VMware 虚拟机），提供 **Docker 全栈部署** 与 **宿主机原生部署（systemd）** 两种零源码、免编译的生产落地方式。

所有生产产物均由 GitHub Actions 自动构建并发布至 **GHCR（多架构容器镜像）** 与 **GitHub Releases（多架构独立发行包 + SHA-256 校验清单 + 一键安装脚本）**，生产机无需安装 Git、Go 或 Node.js。

---

## 1. 部署模式对比与选型

| 维度 | 模式 A：Docker 全栈部署 (`--mode docker`) | 模式 B：宿主机原生部署 (`--mode host`) |
| :--- | :--- | :--- |
| **生产机前置依赖** | Docker Engine + Docker Compose v2 | 系统 `adb`（`android-tools`）+ `systemd` |
| **默认网络监听** | Caddy 暴露 `18443` (HTTPS) + `18080` (HTTP) | Go 服务默认仅监听 **`127.0.0.1:8080`** |
| **HTTPS / WebCodecs** | 内置 Caddy 自签 HTTPS，开箱启用 WebCodecs | 接入宿主机已有反代（Tailscale Serve / Caddy / Nginx），或加 `--with-caddy` |
| **USB 设备直通** | 非 Root `1000:0` + `device_cgroup_rules: c 189:* rmw` | 低权限系统用户 `awd` + `plugdev` 组 + `udev` 规则 |
| **架构支持** | `linux/amd64` + `linux/arm64` | `linux/amd64` + `linux/arm64`（二进制内嵌前端静态资源） |
| **离线安装支持** | 支持私有镜像 / `docker load` | 原生支持 `--archive <本地tar.gz>` 离线直装 |
| **适用场景** | **推荐首选**：追求一站式隔离、内置 HTTPS 与 ADB | 宿主机已有 Nginx / Caddy / Tailscale Serve 或追求极致轻量 |

---

## 2. 通过 GitHub Actions 自动构建与发版

仓库内置 [.github/workflows/release.yml](../.github/workflows/release.yml)，支持两种触发方式：

### 2.1 方式一：推送版本 Tag（正式发版）

```bash
git tag v1.0.0
git push origin v1.0.0
```

推送后 GitHub Actions 将自动执行：
1. **质量门禁**：运行 Go `go vet` / `go test -race`、前端 `npm ci` / `npm test` / `npm run build` 以及 `install.sh` 语法检查。
2. **构建并推送多架构容器镜像**：发布 `linux/amd64` + `linux/arm64` 镜像到 `ghcr.io/windtobeone/an`（打 `v1.0.0`、`v1.0`、`latest`、`sha-xxxxxxx` 标签）。
3. **打包并发布 GitHub Release**：生成 `amd64`/`arm64` 原生发行包（内嵌前端与 SHA-256 校验过的 `scrcpy-server.jar`）、`SHA256SUMS.txt`、`docker-compose.prod.yml`、`Caddyfile`、`Caddyfile.host` 与 `install.sh`。

### 2.2 方式二：GitHub 页面手动触发（`Run workflow`）

进入 GitHub 仓库页面 → **Actions** → 左侧选择 **Release** → 点击 **Run workflow**：
- 填写 `version`（例如 `v1.0.0`）：自动创建该版本 Tag、发布 GitHub Release 并推送对应版本及 `latest` 的多架构 GHCR 镜像。
- `version` 留空：仅构建并推送 `ghcr.io/windtobeone/an:latest` 与 `:sha-xxxxxxx` 多架构镜像，不创建 Release。

> [!NOTE]
> **首次发布 GHCR 镜像权限检查**：公开仓库首次推送容器镜像到 GHCR 后，如生产机执行 `docker pull` 提示 `unauthorized`，请在 GitHub 仓库主页右侧 **Packages** → 点击 `an` → **Package settings** → **Change package visibility** 切换为 **Public**，之后生产机即可免登录拉取。

---

## 3. 模式 A：Docker 生产机一键部署

### 3.1 前置要求
- Linux 生产机已安装 Docker 与 Docker Compose v2（`docker compose version` 可正常输出）。
- 如使用 USB 直通手机，请确认宿主机未常驻 `adb server` 抢占 USB 接口（可用 `pkill adb` 或 `adb kill-server` 释放）。

### 3.2 一键安装（无需 Git）

```bash
# 安装最新版本（默认目录 /opt/android-web-debugger）
curl -fsSL https://github.com/windtobeone/an/releases/latest/download/install.sh \
  | sudo bash -s -- --mode docker
```

常用参数示例：
```bash
# 指定版本与部署目录
curl -fsSL https://github.com/windtobeone/an/releases/v1.0.0/download/install.sh \
  | sudo bash -s -- --mode docker --version v1.0.0 --dir /opt/android-web-debugger

# 国内网络环境下指定 GitHub 下载加速前缀与镜像仓库前缀
curl -fsSL https://<你的代理前缀>/https://github.com/windtobeone/an/releases/latest/download/install.sh \
  | sudo bash -s -- --mode docker \
      --gh-proxy https://<你的代理前缀>/ \
      --registry ghcr.io/windtobeone/an
```

### 3.3 目录结构与首次访问

安装完成后会在 `/opt/android-web-debugger` 生成：
```text
/opt/android-web-debugger
├── docker-compose.yml   # 来自 Release 的 docker-compose.prod.yml（直接引用 GHCR 镜像）
├── Caddyfile            # Caddy 反向代理与 On-Demand TLS 门禁配置
└── .env                 # 自动生成（权限 0600，升级时不会被覆盖）
```

1. **查看自动生成的登录令牌**：
   ```bash
   sudo cat /opt/android-web-debugger/.env
   ```
2. **访问工作台**：
   - HTTPS（推荐，启用 WebCodecs 硬件解码）：`https://<生产机IP>:18443`
   - HTTP（自动降级 MSE 解码）：`http://<生产机IP>:18080`
3. **自定义端口、域名或口令**：编辑 `/opt/android-web-debugger/.env`（例如修改 `AUTH_TOKEN`、`HTTPS_PORT`、`TLS_ALLOWED_HOSTS`、`ALLOWED_ORIGINS`），然后生效：
   ```bash
   cd /opt/android-web-debugger && sudo docker compose up -d
   ```

### 3.4 Docker 模式升级、回滚与卸载

```bash
# 升级到最新镜像（保留 .env 与 adb_keys 手机授权卷）
cd /opt/android-web-debugger && sudo docker compose pull && sudo docker compose up -d

# 指定/回滚到某一历史版本
sed -i 's/^AWD_VERSION=.*/AWD_VERSION=v1.0.0/' /opt/android-web-debugger/.env
cd /opt/android-web-debugger && sudo docker compose pull && sudo docker compose up -d

# 卸载（默认保留 .env 与 adb_keys 卷；追加 --purge 将同时删除数据卷）
sudo /opt/android-web-debugger/install.sh --mode docker --uninstall
```

---

## 4. 模式 B：宿主机原生一键部署（systemd）

宿主机模式直接运行 Go 单文件二进制（**内置前端静态资源**），默认仅监听 **`127.0.0.1:8080`**，不对外裸奔明文端口，适合配合生产机现有的 **Tailscale Serve / Caddy / Nginx** 提供 HTTPS 入口。

### 4.1 前置要求：安装 `adb`

```bash
# Ubuntu / Debian
sudo apt update && sudo apt install -y adb curl

# RHEL / Rocky / CentOS / Fedora
sudo dnf install -y android-tools curl
```

### 4.2 一键安装（在线或离线）

#### 方式 1：在线一键安装（自动识别 `amd64` / `arm64` 并强制校验 `SHA256SUMS.txt`）
```bash
curl -fsSL https://github.com/windtobeone/an/releases/latest/download/install.sh \
  | sudo bash -s -- --mode host
```

#### 方式 2：宿主机同时自动配置 Caddy 自签 HTTPS（需宿主机已安装 `caddy`）
```bash
curl -fsSL https://github.com/windtobeone/an/releases/latest/download/install.sh \
  | sudo bash -s -- --mode host --with-caddy
```

#### 方式 3：离线发行包安装（生产机完全无法直连 GitHub 时）
在有网机器上从 GitHub Releases 下载对应架构包（例如 `android-web-debugger_v1.0.0_linux_amd64.tar.gz`）和 `install.sh` 拷到生产机，然后执行：
```bash
sudo bash install.sh --mode host --archive ./android-web-debugger_v1.0.0_linux_amd64.tar.gz
```

### 4.3 安装产物路径与权限模型

| 路径 | 权限 / 属主 | 用途 |
| :--- | :--- | :--- |
| `/usr/local/bin/android-web-debugger` | `0755 root:root` | Go 单文件后端（内嵌前端） |
| `/usr/local/share/android-web-debugger/scrcpy-server.jar` | `0644 root:root` | 经 SHA-256 校验的 `scrcpy-server v5.0.1` |
| `/etc/android-web-debugger/env` | `0600 root:root` | 环境变量与 `AUTH_TOKEN`（升级不覆盖） |
| `/var/lib/android-web-debugger/.android` | `0700 awd:awd` | `adbkey` 持久化目录（避免重启重新授权） |
| `/etc/systemd/system/android-web-debugger.service` | `0644 root:root` | 非 Root `awd` 用户 systemd 托管服务 |
| `/etc/udev/rules.d/51-android-web-debugger.rules` | `0644 root:root` | 允许 `plugdev` 组访问常见 Android USB 设备 |

查看自动生成的 `AUTH_TOKEN` 并确认服务健康：
```bash
sudo cat /etc/android-web-debugger/env
curl -fsS http://127.0.0.1:8080/api/health
```

### 4.4 接入反向代理与 HTTPS（激活 WebCodecs）

宿主机模式默认仅监听 `127.0.0.1:8080`，按你的生产机环境任选以下一种入口方案：

#### 方案 1：Tailscale Serve（家庭主机外网访问最推荐）
自动签发可信 HTTPS 证书、免公网端口映射，直接转发本机回环：
```bash
sudo tailscale serve --bg http://127.0.0.1:8080
```
如需配置跨源白名单，将 Tailscale MagicDNS 域名填入 `/etc/android-web-debugger/env` 的 `ALLOWED_ORIGINS=https://<node>.<tailnet>.ts.net` 并重启服务。

#### 方案 2：宿主机 Caddy（自签或公网 ACME HTTPS）
安装时追加 `--with-caddy` 会自动安装 `/etc/android-web-debugger/Caddyfile` 并启动 `android-web-debugger-caddy.service`；如果接入你已有的 Caddy 配置，参考以下站点块：
```caddyfile
adb.example.com {
	@internal path /internal /internal/*
	handle @internal {
		respond 404
	}
	handle {
		reverse_proxy 127.0.0.1:8080 {
			flush_interval -1
		}
	}
}
```

#### 方案 3：宿主机 Nginx
```nginx
server {
    listen 443 ssl http2;
    server_name adb.example.com;

    # ssl_certificate / ssl_certificate_key 按实际证书填写
    client_max_body_size 512m;

    # 阻断外部访问内部接口
    location ^~ /internal {
        return 404;
    }

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header X-Forwarded-Host $http_host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;

        # WebSocket 支持与低延迟流禁缓冲
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_buffering off;
        proxy_read_timeout 3600s;
        proxy_send_timeout 3600s;
    }
}
```

#### 方案 4：纯局域网直连（无反代，HTTP + MSE）
如生产机仅在受控内网直连且不装反代，修改 `/etc/android-web-debugger/env`：
```dotenv
LISTEN_ADDR=0.0.0.0:18080
```
执行 `sudo systemctl restart android-web-debugger` 后通过 `http://<生产机IP>:18080` 访问。

### 4.5 宿主机模式升级与卸载

```bash
# 升级到最新版本（自动保留 /etc/android-web-debugger/env 与 adbkey）
curl -fsSL https://github.com/windtobeone/an/releases/latest/download/install.sh \
  | sudo bash -s -- --mode host

# 卸载（默认保留配置文件与 adbkey；追加 --purge 将一并删除）
sudo /usr/local/share/android-web-debugger/install.sh --mode host --uninstall
```

---

## 5. 日常运维与排障速查

### 5.1 服务状态与日志
```bash
# Docker 模式
cd /opt/android-web-debugger
sudo docker compose ps
sudo docker compose logs -f --tail 100

# 宿主机模式
sudo systemctl status android-web-debugger
sudo journalctl -u android-web-debugger -f -n 100
```

### 5.2 更换访问口令（`AUTH_TOKEN`）
口令长度必须 **≥ 16 字节**，更换后所有旧登录 Cookie 会立即失效：
```bash
# 生成 48 位新口令
openssl rand -hex 24

# Docker 模式修改 /opt/android-web-debugger/.env 后重启：
cd /opt/android-web-debugger && sudo docker compose up -d

# 宿主机模式修改 /etc/android-web-debugger/env 后重启：
sudo systemctl restart android-web-debugger
```

### 5.3 USB 设备未识别排查
1. **宿主机模式**：插入手机后执行 `sudo -u awd HOME=/var/lib/android-web-debugger ANDROID_USER_HOME=/var/lib/android-web-debugger/.android adb devices -l`。若提示 `no permissions`，检查是否重新插拔以触发新 `udev` 规则（`sudo udevadm control --reload-rules && sudo udevadm trigger`），或把该手机的 `lsusb` Vendor ID 追加到 `/etc/udev/rules.d/51-android-web-debugger.rules`。
2. **Docker 模式**：确认宿主机本身没有运行占用 USB 的 `adb server`（`ps aux | grep adb`），并在容器内验证 `sudo docker exec android-web-debugger adb devices -l`。
3. **小米手机可看画面但不能点击**：确保手机开发者选项中同时打开 **USB 调试** 与 **USB 调试（安全设置）**。

