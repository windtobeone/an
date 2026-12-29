# Android Web Debugger 开发架构与 API 契约文档

> 本文档为项目的唯一事实源（Single Source of Truth）。前后端实现、网关配置及容器编排必须与本文档保持 100% 同步。

---

## 1. 系统目标与总体架构

构建一个面向无桌面环境（Headless Linux / VMware 虚拟机）的**轻量级容器化 Android Web 调试平台**：
- 在用户浏览器中实时低延迟预览 Android 设备屏幕（基于 `scrcpy-server v5.0.1` + H.264 硬件编码）。
- 在浏览器中通过鼠标、滚轮、键盘及快捷工具栏直接操控设备（毫秒级 `scrcpy` 控制协议注入）。
- 内网自适应传输与解码：**Caddy 自签 HTTPS + WebCodecs (`VideoDecoder`) 硬解**为主通道，同时兼容 **HTTP + MSE (`jmuxer` fMP4)** 自动降级。
- 同一套容器镜像通过环境变量无缝切换三种 ADB 接入模式：**无线 ADB**、**宿主机 ADB Socket 代理**、**容器 USB 直通**。

### 1.1 数据流拓扑（内网直连 + VPS FRP 穿透双通道）

```text
                       ┌────────────────────────────────────────────────────┐
                       │                 公网 VPS（可选外网入口）             │
  外网浏览器 ──HTTPS─► │  Caddy（纯净 VPS） 或 宿主机既有 Nginx（共存/多网卡）  │
  (WebCodecs + WSS)    │    ├─ 443 TLS 终结 + HSTS + 防扫描(444) + 登录限流    │
                       │    └─ reverse_proxy ──► 127.0.0.1:18081            │
                       │                            ▲                       │
                       │                         frps (TLS 强制加密, TCP 7000)│
                       └────────────────────────────▲───────────────────────┘
                                                    │ FRP TLS 反向隧道（内网主动出站）
                       ┌────────────────────────────┴───────────────────────┐
                       │                 内网 Linux 主机（执行端）            │
                       │  frpc（可选，Docker --profile frp / systemd）       │
                       │    └─ 转发 ──► 127.0.0.1:18081 (Go HTTP，仅回环)    │
                       │                                                    │
  内网浏览器 ──HTTPS─► │  Go Backend Service（内置双监听 + 内嵌前端）          │
  (局域网毫秒级直连)    │    ├─ LISTEN_ADDR=127.0.0.1:18081  (给 frpc/本机)  │
                       │    ├─ TLS_LISTEN_ADDR=0.0.0.0:18443 (自动自签 HTTPS)│
                       │    └─ REST / WS Gateway + scrcpy Demuxer + ADB     │
                       └────────────────────────────┬───────────────────────┘
                                                    │
                    ┌───────────────────────────────┼───────────────────────────────┐
                    │                               │                               │
         [Mode 1: 无线 ADB]              [Mode 2: 宿主机 ADB 代理]        [Mode 3: USB 直通]
     adb connect <IP>:<PORT>       ADB_SERVER_SOCKET=tcp:<HOST>:5037  /dev/bus/usb + cgroup 189:*
                    │                               │                               │
                    └───────────────────────────────┼───────────────────────────────┘
                                                    ▼  ADB Smartsocket Tunnel
                                         ┌─────────────────────┐
                                         │   Android Device    │
                                         │  scrcpy-server.jar  │
                                         │  (MediaCodec H.264) │
                                         └─────────────────────┘
```

---

## 2. 目录结构规范

```text
/root/an
├── docs/
│   ├── ARCHITECTURE.md          # 开发架构与 API 契约文档（本文档）
│   └── DEPLOYMENT.md            # 生产环境双模式（Docker / 宿主机）零源码部署手册
├── backend/
│   ├── go.mod
│   ├── go.sum
│   ├── cmd/server/main.go       # 服务入口、路由装配、静态资源托管与优雅退出
│   └── internal/
│       ├── api/
│       │   ├── auth.go          # AUTH_TOKEN 认证、HMAC Cookie、防暴力破解限流与 Origin 校验
│       │   ├── validation.go    # 设备序列号与无线 ADB 目标校验（防 SSRF / 选项注入）
│       │   ├── static.go        # 安全响应头、os.DirFS/内嵌前端静态托管与 Caddy TLS 内部门禁
│       │   ├── handler.go       # REST API 与 WebSocket 网关处理器
│       │   └── handler_test.go  # API、鉴权、SSRF、静态卫生与协议端到端单元测试
│       ├── config/
│       │   └── config.go        # 环境变量配置加载与 Fail-Closed 校验
│       ├── tlsutil/
│       │   ├── tls.go           # 内置 HTTPS 自动自签 ECDSA P-256 证书（全网卡 IP SAN）与加载
│       │   └── tls_test.go      # 自签证书生成、0600 权限与复用单元测试
│       ├── webui/
│       │   └── embed.go         # go:embed 内嵌前端构建产物（支持 STATIC_DIR 覆盖）
│       ├── adb/
│       │   └── manager.go       # ADB 命令封装（设备发现、无线连接、push、forward、截图）
│       └── scrcpy/
│           ├── protocol.go      # scrcpy v5.0.1 线协议常量、帧头解析与控制指令序列化
│           ├── protocol_test.go # 二进制协议编解码单元测试
│           ├── session.go       # SessionManager 与单设备 scrcpy-server 生命周期/优雅关闭
│           ├── session_control.go # 客户端键鼠/剪贴板/配置指令分发与视频帧背压广播
│           └── session_test.go  # 会话并发、背压恢复、参数钳制与关闭单元测试
├── frontend/
│   ├── package.json
│   ├── tsconfig.json
│   ├── vite.config.ts
│   ├── index.html
│   ├── src/
│   │   ├── main.ts
│   │   ├── style.css
│   │   ├── App.vue
│   │   ├── types/
│   │   │   ├── protocol.ts      # 与后端严格对齐的 REST/WS 契约类型
│   │   │   └── jmuxer.d.ts      # JMuxer TypeScript 类型声明
│   │   ├── decoders/
│   │   │   ├── types.ts         # 解码器统一接口与公共回调定义
│   │   │   ├── sps.ts           # H.264 Annex-B SPS 解析器（提取 avc1.PPCCLL）
│   │   │   ├── sps.test.ts      # Annex-B / SPS 解析 Vitest 单元测试
│   │   │   ├── decoders.test.ts # 解码器无黑屏同尺寸自愈与旋转重建 Vitest 单元测试
│   │   │   ├── webcodecs.ts     # WebCodecs VideoDecoder 硬件解码器
│   │   │   └── mse.ts           # JMuxer fMP4 MSE 降级解码器
│   │   ├── utils/
│   │   │   ├── http.ts          # 兼容非 JSON 代理错误页的安全 fetchJSON 封装
│   │   │   ├── http.test.ts     # HTTP 响应解析 Vitest 单元测试
│   │   │   ├── inputMapper.ts   # 浏览器键鼠事件到 Android KeyCode / Touch 映射
│   │   │   ├── inputMapper.test.ts # 键鼠映射与坐标归一化 Vitest 单元测试
│   │   │   ├── streamQuality.ts # 内外网入口识别、画质阶梯与防抖降档计算
│   │   │   └── streamQuality.test.ts # 画质阶梯与内外网分档 Vitest 单元测试
│   │   └── components/
│   │       ├── LoginGate.vue    # 访问令牌解锁页（HttpOnly Cookie 会话，不落 localStorage）
│   │       ├── StreamStage.vue  # 投屏画布、拖拽上传、粘贴捕获、中央引导与贴边物理键舞台
│   │       ├── DeviceDock.vue   # 紧邻手机画布的竖排图标物理快捷键条
│   │       ├── DeviceToolbar.vue# 右侧调试工具栏（APK/文件推送、双向剪贴板与快捷键说明）
│   │       └── LogcatPanel.vue  # 实时 Logcat 日志查看、过滤与导出抽屉
├── .github/workflows/
│   ├── ci.yml                   # GitHub Actions CI（Go vet/race 测试、前端 Vitest/构建、Docker 构建）
│   └── release.yml              # GitHub Actions 双架构发版（GHCR 多架构镜像 + GitHub Release 发行包）
├── deploy/
│   ├── Caddyfile                # 本地开发 Docker Compose Caddy 配置（上游 debugger:8080）
│   ├── Caddyfile.host           # 可选宿主机 Caddy 配置（上游 127.0.0.1:18081）
│   ├── Dockerfile               # 跨架构多阶段构建（内嵌前端 + 非 Root + scrcpy SHA-256 校验）
│   ├── docker-compose.yml       # 本地开发/源码构建编排
│   ├── docker-compose.prod.yml  # 内网生产编排（GHCR 镜像 + 内置双监听 + 可选 frpc profile）
│   ├── frpc.toml.example        # 内网机 frpc TLS 反向隧道模板（remotePort=18081）
│   ├── install.sh               # 生产机双模式（docker / host）+ 可选 frpc 一键部署/升级脚本
│   ├── systemd/
│   │   └── android-web-debugger.service # 宿主机非 Root systemd 托管服务单元
│   └── vps/                     # 公网 VPS 入口模板（纯净 Caddy 模式 / 宿主机 Nginx 共存模式 + Fail2ban）
│       ├── docker-compose.yml
│       ├── docker-compose.nginx.yml
│       ├── frps.toml.example
│       ├── frps.nginx.toml.example
│       ├── Caddyfile.example
│       ├── nginx-awd.conf.example
│       ├── fail2ban-awd-auth.filter.example
│       ├── fail2ban-awd-scan.filter.example
│       └── fail2ban-awd.jail.example
└── README.md                    # 快速部署与 VMware/小米调试指南
```

---

## 3. 底层 `scrcpy v5.0.1` 协议规范（Backend <-> Android）

后端通过 `adb` 在设备端拉起官方 `scrcpy-server-v5.0.1`：
- 推送路径：`/data/local/tmp/scrcpy-server.jar`
- 启动参数：
  ```text
  CLASSPATH=/data/local/tmp/scrcpy-server.jar app_process / com.genymobile.scrcpy.Server 5.0.1 \
    scid=<8位十六进制> log_level=info video=true audio=false control=true \
    tunnel_forward=true video_codec=h264 send_device_meta=true \
    send_frame_meta=true send_dummy_byte=true send_stream_meta=true \
    clipboard_autosync=true stay_awake=true \
    video_codec_options=i-frame-interval=2,max-bframes=0 \
    max_size=<MaxSize> video_bit_rate=<BitRate> max_fps=<MaxFps>
  ```
- **防花屏、无黑屏自愈与跨国弱网调优规范**：
  1. **编码端**：通过 `video_codec_options=i-frame-interval=2,max-bframes=0` 禁用 B 帧并缩短自然关键帧周期至 2 秒。
  2. **服务端分发**：每个 WebSocket 客户端维护独立的 `waitingForKey` 状态；当发送队列满导致任意帧被丢弃时，立即将该客户端标记为 `waitingForKey = true`（丢弃后续 P 帧直到收到完整 `config + IDR`），并节流向设备下发 `RESET_VIDEO`（冷却 2.5 秒，避免公网拥塞时连续重启编码器）；WS 写超时设为 10 秒以容忍跨国 TCP 短时重传。
  3. **前端解码端与无黑屏自愈**：`WebCodecs`（队列背压阈值 `24`，容忍公网 TCP 丢包重传造成的短时帧突发到达）与 `MSE` 解码器在触发背压跳帧或解码器异常时重置 `waitingForKey = true` 并节流发送 `reset_video`（冷却 3 秒）；收到同分辨率 `session` 事件时**不重复赋值 `canvas.width`/`height` 清空画布、也不销毁重建 `JMuxer`**，保留上一帧画面直至新 IDR 无缝覆盖，仅在真实分辨率变化（横竖屏旋转）时调整画布/重建解码器。
- ADB 隧道连接：优先通过 ADB Smartsocket 协议直接建立设备隧道（连接 `ADB_SERVER_SOCKET` 或默认 `127.0.0.1:5037`，依次发送 `host:transport:<serial>` 与 `localabstract:scrcpy_<scid>`），无需额外占用的宿主机 `adb forward` 本地端口，天然兼容容器外部 `ADB_SERVER_SOCKET` 代理模式。

### 3.1 连接握手与视频流协议（`videoSocket` -> Go）

1. **Dummy Byte**：连接 `videoSocket` 后，首先读取 `1` 字节（`0x00`）确认服务端就绪（未就绪则间隔 100ms 重试，最多 50 次）。
2. **Control Socket**：随后立即连接同一端口建立 `controlSocket`（`TCP_NODELAY = true`）。
3. **Device Meta**：从 `videoSocket` 读取 **64 字节** UTF-8 空字符填充的 `device_name`。
4. **Codec ID**：从 `videoSocket` 读取 **4 字节**大端 `uint32`（`0x68323634` = `"h264"`）。
5. **12 字节 Packet Header 循环**：
   - **Session Header（当 `header[0] & 0x80 != 0`）**：
     - `header[4:8]`：`uint32be width`
     - `header[8:12]`：`uint32be height`
     - `header[3] & 0x01`：`client_resized` 标志
     - 说明：每次推流开始或手机横竖屏切换时均会发送该包，后端收到后更新会话分辨率并广播 JSON `session` 事件给前端。
   - **Media Header（当 `header[0] & 0x80 == 0`）**：
     - `header[0:8]`：`uint64be pts_flags`
       - `bit 62` (`1 << 62`)：`PACKET_FLAG_CONFIG`（SPS/PPS 配置包）
       - `bit 61` (`1 << 61`)：`PACKET_FLAG_KEY_FRAME`（IDR 关键帧）
       - 低 61 位：`pts`（微秒）
     - `header[8:12]`：`uint32be payload_size`
     - 紧随其后读取 `payload_size` 字节 H.264 Annex-B 数据。

### 3.2 控制消息协议（Go -> `controlSocket`）

所有数值字段均为**大端序（Big-Endian）**：

| Type ID | 消息名称 | 字节布局 |
| :--- | :--- | :--- |
| `0` | `INJECT_KEYCODE` (14B) | `u8 type(0)` + `u8 action(0=down,1=up)` + `i32 keycode` + `u32 repeat` + `u32 metastate` |
| `1` | `INJECT_TEXT` (5+N B) | `u8 type(1)` + `u32 len` + `utf8 bytes`（限 300 字节内 ASCII） |
| `2` | `INJECT_TOUCH_EVENT` (32B) | `u8 type(2)` + `u8 action` + `u64 pointerId` + `i32 x` + `i32 y` + `u16 width` + `u16 height` + `u16 pressure(0xffff/0)` + `u32 actionButton` + `u32 buttons` |
| `3` | `INJECT_SCROLL_EVENT` (21B) | `u8 type(3)` + `i32 x` + `i32 y` + `u16 width` + `u16 height` + `i16 hscroll(i16fp)` + `i16 vscroll(i16fp)` + `u32 buttons` |
| `4` | `BACK_OR_SCREEN_ON` (2B) | `u8 type(4)` + `u8 action(0=down,1=up)` |
| `5` | `EXPAND_NOTIFICATION_PANEL` (1B) | `u8 type(5)` |
| `7` | `COLLAPSE_PANELS` (1B) | `u8 type(7)` |
| `9` | `SET_CLIPBOARD` (14+N B) | `u8 type(9)` + `u64 sequence` + `u8 paste(0/1)` + `u32 len` + `utf8 bytes` |
| `10` | `SET_DISPLAY_POWER` (2B) | `u8 type(10)` + `u8 on(0=off,1=on)` |
| `11` | `ROTATE_DEVICE` (1B) | `u8 type(11)` |
| `17` | `RESET_VIDEO` (1B) | `u8 type(17)` |

### 3.3 设备上行消息协议（`controlSocket` -> Go）

`scrcpy-server` 通过同一条 `controlSocket` 回传设备上行消息（大端序）：

| Type ID | 消息名称 | 字节布局 |
| :--- | :--- | :--- |
| `0` | `DEVICE_MSG_TYPE_CLIPBOARD` | `u8 type(0)` + `u32 len` + `utf8 bytes`（手机复制内容同步至浏览器） |
| `1` | `DEVICE_MSG_TYPE_ACK_CLIPBOARD` (9B) | `u8 type(1)` + `u64 sequence` |
| `2` | `DEVICE_MSG_TYPE_UHID_OUTPUT` | `u8 type(2)` + `u16 id` + `u16 size` + `bytes` |

---

## 4. REST 与 WebSocket API 契约（Backend <-> Frontend）

### 4.1 REST API

| 方法与路径 | 说明 | 请求体 / 查询参数 | 响应结构 (`application/json`) |
| :--- | :--- | :--- | :--- |
| `GET /api/health` | 健康检查（免鉴权；探测 ADB 存活，异常返回 `503`；已登录时附带 ADB 详情） | 无 | 正常 `200` `{"status":"ok","scrcpyVersion":"5.0.1"}` / ADB 异常 `503` `{"status":"degraded","scrcpyVersion":"5.0.1"}`（已认证时额外返回 `adbVersion`/`adbSocket`） |
| `GET /api/auth/status` | 查询当前鉴权模式与登录态（免鉴权） | 无 | `{"authRequired":true,"authenticated":false}` |
| `POST /api/auth/login` | 校验 `AUTH_TOKEN` 并签发 `HttpOnly` 会话 Cookie（按 IP 限流） | `{"token":"..."}` | `{"ok":true}`（失败返回 `401` / 触发限流返回 `429`） |
| `POST /api/auth/logout` | 清除 `awd_session` 会话 Cookie | 无 | `{"ok":true}` |
| `GET /api/devices` | 列出当前已接入设备（需鉴权） | 无 | `{"devices":[{"serial":"...","state":"device\|offline\|unauthorized","model":"...","product":"...","transport":"usb\|tcp"}]}` |
| `POST /api/devices/connect` | 主动连接无线 ADB 设备（需鉴权，内置 SSRF 与参数校验） | `{"address":"192.168.1.50:5555"}` | `{"ok":true,"message":"connected to 192.168.1.50:5555"}` |
| `POST /api/devices/disconnect` | 断开无线 ADB 设备（需鉴权，校验 `host:port` 格式） | `{"address":"192.168.1.50:5555"}` | `{"ok":true,"message":"..."}` |
| `POST /api/devices/{serial}/tcpip` | 为已连接设备开启 TCP/IP 5555 调试（需鉴权） | `{"port":5555}`（可选） | `{"ok":true,"ip":"192.168.1.50","port":5555}` |
| `GET /api/devices/{serial}/screenshot` | ADB 原生截屏兜底下载（需鉴权） | 无 | `image/png` 二进制流 |
| `POST /api/devices/{serial}/install` | 上传并安装 APK（`adb install -r -d`，需鉴权） | `multipart/form-data`（字段 `file`，最大 512MB） | `{"ok":true,"filename":"app.apk","output":"Success"}` |
| `POST /api/devices/{serial}/push` | 推送普通文件至 `/sdcard/Download/`（需鉴权） | `multipart/form-data`（字段 `file`，最大 512MB） | `{"ok":true,"remotePath":"/sdcard/Download/...","output":"..."}` |

### 4.1.1 访问鉴权、防 CSWSH 与防 SSRF 规范

- **Fail-Closed 启动**：默认强制要求配置 `AUTH_TOKEN`（长度至少 16 字节），否则拒绝启动；仅当显式设置 `ALLOW_UNAUTHENTICATED=true` 时才允许免鉴权本地调试。
- **用途绑定会话 Cookie**：`POST /api/auth/login` 使用 `crypto/subtle.ConstantTimeCompare` 校验令牌，签发 `awd_session`（`HttpOnly; SameSite=Strict; Path=/`，HTTPS 下自动加 `Secure`），签名采用独立域隔离密钥 `HMAC-SHA256(AUTH_TOKEN, "awd-session-cookie-v1")`，有效期 24 小时；REST 与 WebSocket 同时支持 Cookie 与 `Authorization: Bearer <AUTH_TOKEN>`。
- **登录暴力破解防护**：按真实客户端 IP 限流（5 分钟窗口最多 10 次失败，有界内存容量 1024 条目 + TTL 淘汰）；解析 `X-Forwarded-For` 时从右向左仅剥离 `TRUSTED_PROXY_CIDRS` 内可信代理。
- **严格 WebSocket `CheckOrigin`**：拒绝非同源 `Origin`（仅允许与当前请求 `Host` 同源或显式列入 `ALLOWED_ORIGINS`），彻底阻断跨站 WebSocket 劫持（CSWSH）。
- **防 SSRF 与 CLI 选项注入**：`/api/devices/connect` 与 `disconnect` 强制 `host:port` 格式、禁止前导 `-` 及控制字符；`connect` 解析目标 IP（含 IPv4-mapped IPv6 `Unmap`），拦截回环（`127.0.0.0/8`、`::1`）、链路本地/云元数据（`169.254.0.0/16`、`fe80::/10`）、组播/未指定地址及 `localhost`/`host.docker.internal`，默认仅放行私网 LAN + Tailscale CGNAT + IPv6 ULA（可通过 `ADB_CONNECT_ALLOW_CIDRS` 自定义）。
- **并发、错误脱敏与优雅关闭**：上传接口并发上限 `2`（落盘前先校验 `.apk` 后缀与安全文件名，拒绝 `..` 及 Header 特殊字符；错误响应隐藏服务端临时文件路径 `/tmp/awd-upload-*`）；Logcat WebSocket 并发上限 `8`；活跃 `scrcpy` 设备会话上限 `16`；流参数强制钳制在安全区间（`maxSize: 240..2560`、`bitRate: 250000..20000000`、`maxFps: 1..120`、`tcpip port: 1024..65535`）；服务收到 `SIGINT`/`SIGTERM` 时先调用 `sessions.CloseAll()` 清理所有设备 `scrcpy-server` 子进程与客户端连接，再优雅退出 HTTP 服务。
- **HTTP 安全响应头与静态资源卫生**：所有响应统一注入 `X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、`Referrer-Policy: no-referrer` 与严格 `Content-Security-Policy`（`default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; connect-src 'self' ws: wss:; object-src 'none'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'`）。静态托管基于 `os.DirFS` 约束目录边界：点文件（`/.env`、`/.git/*`）、敏感后缀（`.map`/`.pem`/`.key`/`.db` 等）、`/stats.json` 以及不存在的 `/assets/*` 均直接返回 `404`（不走 SPA 回退）；已存在的哈希资源 `/assets/*` 返回 `Cache-Control: public, max-age=31536000, immutable` 与强 `ETag`（支持 `304 Not Modified` 并保留安全头与缓存头）。
- **Caddy On-Demand TLS 内部鉴权门禁**：后端暴露内部接口 `GET /internal/tls-ask?domain=<host>`，仅允许回环或 `TRUSTED_PROXY_CIDRS` 内可信代理访问，仅放行 `localhost`、私网 LAN / Tailscale (`100.64.0.0/10`) / IPv6 ULA IP 及 `TLS_ALLOWED_HOSTS` 白名单域名；Caddy 在公网入口拦截 `/internal/*` 直接返回 `404`，防止被任意域名滥用触发无限自签证书签发。

错误统一格式（HTTP 4xx/5xx）：
```json
{"error": "错误描述信息"}
```

### 4.2 WebSocket 流与控制契约：`GET /ws/stream/{serial}`

支持可选查询参数：`?maxSize=1080&bitRate=4000000&maxFps=60`

#### A. 服务端 -> 客户端（Server -> Client）

1. **Text Frame（JSON 控制/状态事件）**
   - `session`（连接成功及每次分辨率/旋转变化时发送）：
     ```json
     {"type":"session","serial":"xxx","deviceName":"23049RAD8C","codec":"h264","width":1080,"height":2400}
     ```
   - `status`：
     ```json
     {"type":"status","state":"connecting|streaming|stopped|error","message":"..."}
     ```
   - `clipboard`（当手机端触发复制且 `clipboard_autosync=true` 时下发至前端）：
     ```json
     {"type":"clipboard","text":"手机复制的内容"}
     ```
   - `congestion`（后端检测到单个客户端 10 秒窗口内累计发送队列溢出丢帧 ≥ 6 次时，按 15 秒冷却仅向该拥塞客户端单播）：
     ```json
     {"type":"congestion","droppedFrames":6,"windowSec":10}
     ```

2. **Binary Frame（H.264 视频帧，9 字节头部 + Payload）**
   ```text
   +--------+------------------------+----------------------------------+
   | Byte 0 | Bytes 1..8 (uint64 BE) | Bytes 9..End                     |
   | Flags  | PTS (microseconds)     | H.264 Annex-B NAL Unit(s)        |
   +--------+------------------------+----------------------------------+
   Flags bitmask:
     0x01 (bit 0) = isConfig   (SPS / PPS 配置包)
     0x02 (bit 1) = isKeyFrame (IDR 关键帧)
   ```
   > **断线/新订阅优化**：后端缓存最新的 `session` 元信息及最新 `config`（SPS/PPS）包；新客户端加入已存在的会话时，后端立即下发缓存的 `session` + `config` 并向设备发送 `RESET_VIDEO`（type 17）请求立即生成新 IDR 关键帧，保证秒开画面。

#### B. 客户端 -> 服务端（Client -> Server）

全部为 **Text Frame（JSON）**，坐标采用 `[0.0, 1.0]` 归一化浮点值（由后端结合当前实时的 `width x height` 映射为设备像素坐标，彻底避免横竖屏切换瞬间的坐标错位）：

- `touch`（支持单指及双指捏合缩放：`pointerId` 默认 `-2` 为主触控指，`-3` 为虚拟对称第二指 `SC_POINTER_ID_VIRTUAL_FINGER`）：
  ```json
  {"type":"touch","action":"down|move|up","x":0.5,"y":0.5,"pointerId":-2,"buttons":1}
  ```
- `scroll`：
  ```json
  {"type":"scroll","x":0.5,"y":0.5,"hscroll":0,"vscroll":-2.0,"buttons":0}
  ```
- `key`：
  ```json
  {"type":"key","action":"down|up","keycode":4,"repeat":0,"metastate":0}
  ```
- `text`（纯 ASCII 直接注入；含非 ASCII/中文时自动走 `SET_CLIPBOARD + paste=true` 上屏）：
  ```json
  {"type":"text","text":"你好世界"}
  ```
- `clipboard`（浏览器聚焦投屏画面按下 `Ctrl+V` / `Cmd+V` 时自动经隐藏粘贴捕获域读取本地剪贴板文本，并通过 `SET_CLIPBOARD + paste=true` 同步并粘贴至手机）：
  ```json
  {"type":"clipboard","text":"复制内容","paste":true}
  ```
- `action`（快捷系统动作）：
  ```json
  {"type":"action","name":"back|home|recents|power|volume_up|volume_down|rotate|screen_off|screen_on|expand_notifications|collapse_panels|reset_video"}
  ```
- `config`（动态调整流参数并热重启推流）：
  ```json
  {"type":"config","maxSize":1080,"bitRate":4000000,"maxFps":60}
  ```

### 4.3 WebSocket 实时 Logcat 契约：`GET /ws/logcat/{serial}`

支持可选查询参数：`?tail=200`（默认拉取最近 200 行并持续追踪 `adb -s <serial> logcat -v time -T <tail>`）。

- **服务端 -> 客户端（Text Frame JSON）**：
  - 批量日志行（最多每 80ms 或 64 行聚合推送，避免高频日志阻塞 UI）：
    ```json
    {"type":"logs","lines":["12-08 21:28:01.123 I/Tag( 123): msg"]}
    ```
  - 状态事件：
    ```json
    {"type":"status","state":"streaming|stopped|error","message":"..."}
    ```
- **客户端 -> 服务端（Text Frame JSON）**：
  - 清空设备日志缓冲区（执行 `adb -s <serial> logcat -c`）：
    ```json
    {"type":"clear"}
    ```

---

## 5. 环境配置与部署契约

### 5.1 环境变量

| 变量名 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `PORT` | `8080` | Go HTTP/WS 服务默认监听端口（当 `LISTEN_ADDR` 未设置时监听 `:<PORT>`） |
| `LISTEN_ADDR` | 空（生产默认 `127.0.0.1:18081`） | 显式 HTTP 监听地址（`host:port`），优先于 `PORT`；生产环境默认仅绑定回环供 `frpc` 或本机反代回源 |
| `TLS_LISTEN_ADDR` | 空（生产默认 `0.0.0.0:18443`） | 可选内置 HTTPS 双监听地址（启用后内网直连免额外 Caddy 容器即可激活 WebCodecs） |
| `AUTO_SELF_SIGNED_TLS` | `false`（生产默认 `true`） | 当启用 `TLS_LISTEN_ADDR` 且未提供自定义证书时，自动生成含本机全部网卡 IP SAN 的 ECDSA P-256 自签证书并持久化于 `<DATA_DIR>/certs/`（私钥 `0600`） |
| `TLS_CERT_FILE` / `TLS_KEY_FILE` | 空 | 可选自定义 HTTPS 证书与私钥路径（需同时提供） |
| `TLS_EXTRA_HOSTS` | 空 | 逗号分隔的额外自签证书 SAN 域名或 IP（如局域网域名或 Tailscale IP） |
| `DATA_DIR` | `/home/debugger/data` 或 `/var/lib/android-web-debugger` | 运行时持久化数据目录（存放自动生成的自签 TLS 证书 `certs/server.{crt,key}`） |
| `AUTH_TOKEN` | 必填（>=16 字节） | 访问鉴权口令（未配置且未开启 `ALLOW_UNAUTHENTICATED=true` 时拒绝启动） |
| `ALLOW_UNAUTHENTICATED` | `false` | 显式设为 `true` 才允许免鉴权模式（仅限隔离本地开发） |
| `ALLOWED_ORIGINS` | 空 | 逗号分隔的额外 WebSocket/CORS 允许来源白名单（如 `https://adb.example.com`） |
| `TLS_ALLOWED_HOSTS` | 空 | 逗号分隔的额外 Caddy On-Demand TLS 允许签发证书的主机名/域名白名单 |
| `TRUSTED_PROXY_CIDRS` | 私网与回环 CIDR | 解析 `X-Forwarded-For` / `X-Forwarded-Proto` 时可信反向代理网段 |
| `ADB_CONNECT_ALLOW_CIDRS` | 私网/Tailscale/ULA | 允许 `/api/devices/connect` 连接的目标设备网段白名单 |
| `ADB_SERVER_SOCKET` | 空 | 如配置 `tcp:host.docker.internal:5037`，则复用宿主机 `adb server` |
| `ADB_CONNECT_ADDR` | 空 | 启动时自动 `adb connect` 的目标（如 `192.168.1.50:5555`） |
| `SCRCPY_SERVER_PATH` | 自动探测（同目录 / `/app` / `/usr/local/share/...`） | `scrcpy-server` 二进制/JAR 路径 |
| `STATIC_DIR` | 空（默认使用 `go:embed` 内嵌前端） | 可选外部静态目录覆盖路径；若目录存在且含 `index.html` 则优先使用外部目录，否则回退内置前端 |
| `DEFAULT_MAX_SIZE` | `1080` | 默认画面长边上限（px） |
| `DEFAULT_BIT_RATE` | `4000000` | 默认码率（bps） |
| `DEFAULT_MAX_FPS` | `60` | 默认帧率上限 |

### 5.2 双通道接入与解码自适应策略

- **内网直连通道（内置双监听 HTTPS）**：生产模式下 Go 进程原生同时监听 `LISTEN_ADDR=127.0.0.1:18081`（给 `frpc` 或本机反代）与 `TLS_LISTEN_ADDR=0.0.0.0:18443`（`AUTO_SELF_SIGNED_TLS=true`，自动签发并持久化含宿主机全部网卡 IP SAN 的 ECDSA P-256 自签证书，TLS 最低版本 1.2）。内网浏览器访问 `https://<内网IP>:18443` 即可直接激活 WebCodecs 硬解且延迟低至 20–30ms，无需额外维护内网 Caddy 容器。
- **外网穿透通道（FRP TLS 隧道 + VPS 网关）**：内网机可选启用 `frpc`（Docker `--profile frp` 或宿主机 `android-web-debugger-frpc.service`），经 TLS 强制加密隧道连接公网 VPS 上的 `frps`（TCP 7000，支持与 `/root/pr` 复用同一 `frps` 实例，独立映射到 `127.0.0.1:18081`）。VPS 端经 Caddy 或宿主机既有 Nginx 终结正规 HTTPS/WSS 证书、补充 HSTS、放行 `512m` APK 上传、阻断 `/internal/*` 与恶意扫描并启用登录限流与 Fail2ban（仅封 `http,https` 保护 7000 隧道）。
- **本地开发 Caddy 网关**：源码开发编排 `deploy/docker-compose.yml` 保留 Caddy 反向代理（受 `/internal/tls-ask` On-Demand TLS 门禁保护），方便本地测试 HTTPS/HTTP 双入口。
- **前端解码器自动选择与热切换**：
  1. 检测 `window.isSecureContext && typeof VideoDecoder !== 'undefined'`：优先使用 **WebCodecs (`VideoDecoder`)**，通过解析 H.264 SPS NAL 计算精确 `avc1.PPCCLL` Codec String，并自动合并 SPS/PPS + IDR 送入硬件解码渲染至 `<canvas>`。
  2. 否则（或用户手动切换）：降级至 **MSE (`jmuxer`)**，将 H.264 Annex-B 实时封装为 fMP4 送入 `<video>` 播放（非安全上下文下禁用 `WebCodecs` 选项并提示需 HTTPS）。
  3. **运行中热切换与生命周期复位**：`StreamStage` 缓存最新 `SPS/PPS` 配置帧；当用户在投屏过程中切换 `WebCodecs` / `MSE` 时，立即向新解码器回放缓存配置帧并下发 `reset_video` 请求新 IDR 关键帧；收到 `session` 分辨率事件时同步调用 `onSessionResize()` 在后续 `isConfig`/`isKeyFrame` 到达前完成解码器尺寸重置；切换设备下拉框时自动切换或停止流并清空设备剪贴板/Logcat 缓冲；后端采用严格 `m.mu -> s.mu` 锁序防止空闲回收 TOCTOU 竞态，且 WS 断开时立即 `Unsubscribe` 唤醒写协程。

### 5.3 容器最小权限与构建供应链策略

- **非 Root 最小权限 USB 直通**：`deploy/docker-compose.yml` 彻底移除 `privileged: true`，以非特权用户 `user: "1000:0"` 运行 `debugger` 容器，启用 `cap_drop: [ALL]` 与 `security_opt: ["no-new-privileges:true"]`，通过 `device_cgroup_rules: ["c 189:* rmw"]` + `/dev/bus/usb:/dev/bus/usb` 精准授权 USB 字符设备访问与热插拔节点重枚举；ADB 密钥持久化卷挂载至 `/home/debugger/.android`（目录 `0700`，私钥 `0600`）。`caddy` 容器同样启用 `cap_drop: [ALL]` 与 `no-new-privileges:true`。
- **可复现与完整性校验构建**：`deploy/Dockerfile` 采用 `--platform=$BUILDPLATFORM` 原生交叉构建 `linux/amd64` + `linux/arm64` 双架构镜像；前端阶段强制 `npm ci` 并将产物内嵌至 Go 二进制 `backend/internal/webui/dist`；下载 `scrcpy-server-v5.0.1` 后使用固定 `ARG SCRCPY_SHA256` 执行 `sha256sum -c -` 完整性校验，阻断供应链篡改。
- **双模式零源码发布体系（GitHub Actions）**：推送 `v*` Tag 或在 GitHub Actions 手动 `Run workflow` 时，`.github/workflows/release.yml` 自动将 `linux/amd64` + `linux/arm64` 容器镜像发布至 `ghcr.io/windtobeone/an`（版本号 + `latest`），并同步发布 GitHub Release（双架构原生发行包 `tar.gz`、`SHA256SUMS.txt`、`docker-compose.prod.yml`、`frpc.toml.example`、`vps-deploy-templates.tar.gz` 与 `install.sh`）；生产机无需拉取 Git 仓库即可通过 `install.sh --mode docker|host` 一键部署内网主服务及可选 `frpc` 穿透（生产默认 `LISTEN_ADDR=127.0.0.1:18081`、`TLS_LISTEN_ADDR=0.0.0.0:18443`、`FRP_REMOTE_PORT=18081`，与 `/root/pr` 零端口冲突共存，详见 [docs/DEPLOYMENT.md](./DEPLOYMENT.md)）。
- 注意：宿主机/虚拟机 OS 层不得同时运行占用 USB 接口的 `adb server`（除非显式改用 `ADB_SERVER_SOCKET` 代理模式）。

### 5.4 容器健康检查与日志轮转策略

- **健康检查**：`debugger` 服务配置 Docker `healthcheck`（间隔 `15s`、超时 `5s`、重试 `3` 次，探测 `curl -fsS http://127.0.0.1:8080/api/health`）。
- **日志轮转**：`debugger` 与 `caddy` 服务均配置 `json-file` 日志驱动上限 `max-size: "10m"`、`max-file: "3"`，防止长期调试导致磁盘膨胀。

### 5.5 断线自动重连与双指缩放规范

- **断线 / USB 重插自动重连**：非用户主动点击“停止投屏”而导致的推流中断（`stopped` / `error` / WebSocket 断开），前端自动开启指数退避轮询（`1.5s -> 3s -> 5s`，上限 5 秒）请求 `/api/devices`；一旦检测到目标 `serial` 重新进入 `device` 在线状态，立即自动重建推流并恢复交互；用户可随时点击“停止/取消重连”终止重试。
- **双指捏合缩放与移动端原生多点触控**：桌面端按住 `Ctrl` 或 `Alt` 拖动鼠标（或 `Ctrl + 滚轮`）时，同步向后端注入主指（`pointerId: -2`）与中心对称虚拟指（`pointerId: -3`，坐标 `(1-x, 1-y)`）的 `down -> move -> up` 事件并绘制指示圆环；移动端触摸屏支持原生多指触控透传（最多 10 指独立 `pointerId`）且长按事件透传给被控设备（右键返回仅限桌面鼠标右键触发，屏蔽手机浏览器默认长按菜单）。

### 5.6 前端工作台布局规范

- **内外网智能分档与持续拥塞防抖降档（方案 A + B）**：
  1. **入口自动默认档 + 按源隔离记忆**：首次打开页面时按 `location.hostname` 自动区分内网私网/Tailscale（默认 `1080p / 4 Mbps / 60 FPS`）与公网域名（默认 `720p / 2 Mbps / 30 FPS`）；浏览器 `localStorage` 按 `origin` 独立保存用户手动调整的画质偏好，进出内外网互不覆盖。
  2. **四级画质阶梯**：`1080p / 4M / 60` → `720p / 2M / 30` → `720p / 1M / 30` → `540p / 500k / 20`。
  3. **持续拥塞感知 + 60 秒冷却只降不升**：后端对每个客户端独立统计 10 秒窗口发送丢帧（≥ 6 次单播 `congestion` 事件），前端亦统计 10 秒内解码背压（≥ 3 次）。当开启“持续卡顿自动降档”且距上次降档满 60 秒时自动降一档（临时生效不覆盖 `localStorage` 长期偏好，且永不自动升档杜绝乒乓重启）；冷却期内或关闭自动降档时在顶栏下方展示不挡画面的拥塞提示条，提供“一键降档”或“忽略”。
- **贴边物理快捷键条 + 零溢出右侧栏**：将 12 项系统导航与硬件快捷按键收敛为紧邻手机框右侧的单列大号图标 Dock（`DeviceDock.vue`，按钮 `42×38px` / `19px` 图标，增强浅深主题对比度），右侧边栏专注文本发送、双向剪贴板及 APK/文件上传，操作提示收纳进可切换的“?”说明浮层，确保 1080p 屏幕内无垂直溢出滚动条。
- **中央一键开播与悬浮 Toast**：未投屏状态下在手机中央引导卡片直接提供“开始投屏”入口；成功/错误提示采用右上角悬浮 Toast，不推挤主画布产生布局抖动。
- **浅色 / 柔和深色双主题切换**：基于全局 CSS 变量（`data-theme="light" | "dark"`，写入 `localStorage` 持久化），默认采用通透高对比浅灰白工作台（带微点阵舞台背景与深色拟真手机边框），顶栏提供一键切换至提亮版 Slate 蓝灰深色主题。
- **移动端响应式适配（`<= 900px`）**：采用 `100dvh` 动态视口与 `safe-area-inset-bottom` 安全区适配；顶栏自动收敛为紧凑双行（首行固定设备选择/刷新/开始停止，次行收纳设置/工具抽屉/日志/主题/退出，设置浮层自适应宽度）；右侧 `DeviceToolbar` 转为默认收起的底部滑出抽屉（Bottom Sheet），`DeviceDock` 转为画面底部单行横向可滑快捷键条，`LogcatPanel` 转为底部半屏浮层；投屏画布通过 `ResizeObserver` 按远端实时分辨率精确等比居中缩放，杜绝窄屏挤压与横竖屏切换裁切。
