#!/usr/bin/env bash
set -euo pipefail

# Android Web Debugger — Zero-Git Production Installer (Docker & Host systemd)
# Supports linux/amd64 and linux/arm64 with mandatory SHA-256 verification.

REPO="windtobeone/an"
MODE=""
VERSION="latest"
VERSION_EXPLICIT=0
INSTALL_DIR="/opt/android-web-debugger"
ARCHIVE_PATH=""
GH_PROXY=""
REGISTRY=""
WITH_CADDY=0
UNINSTALL=0
PURGE=0

HOST_BIN="/usr/local/bin/android-web-debugger"
HOST_SHARE="/usr/local/share/android-web-debugger"
HOST_ETC="/etc/android-web-debugger"
HOST_STATE="/var/lib/android-web-debugger"
HOST_SERVICE="/etc/systemd/system/android-web-debugger.service"
HOST_CADDY_SERVICE="/etc/systemd/system/android-web-debugger-caddy.service"
HOST_UDEV="/etc/udev/rules.d/51-android-web-debugger.rules"
SERVICE_USER="awd"

usage() {
  cat <<'EOF'
Android Web Debugger 生产部署脚本（零 Git 源码）

用法:
  sudo bash install.sh --mode <docker|host> [选项]

必选参数:
  --mode <docker|host>    部署模式：docker（容器全栈含 Caddy）或 host（宿主机 systemd）

常用选项:
  --version <ver>         指定发布版本（如 v1.0.0），默认 latest
  --dir <path>            Docker 模式部署目录，默认 /opt/android-web-debugger
  --archive <file>        Host 模式使用本地离线 tar.gz 安装（无需访问 GitHub）
  --gh-proxy <url>        GitHub 下载加速前缀（如 https://proxy.example.com/）
  --registry <image>      Docker 镜像仓库地址（默认 ghcr.io/<repo>）
  --repo <owner/name>     GitHub 仓库名（默认 windtobeone/an）
  --with-caddy            Host 模式同时配置宿主机 Caddy 自签 HTTPS（需宿主机已装 caddy）
  --uninstall             卸载当前模式的服务（默认保留配置、.env 与 adbkey）
  --purge                 配合 --uninstall 一并删除配置与数据卷/adbkey
  -h, --help              显示此帮助信息
EOF
}

log() {
  printf '[awd-install] %s\n' "$*"
}

die() {
  printf '[awd-install] ERROR: %s\n' "$*" >&2
  exit 1
}

require_root() {
  if [ "$(id -u)" -ne 0 ]; then
    die "请使用 root 或 sudo 运行本脚本"
  fi
}

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || die "缺少依赖命令: $1"
}

detect_arch() {
  case "$(uname -m)" in
    x86_64|amd64) echo "amd64" ;;
    aarch64|arm64) echo "arm64" ;;
    *) die "不支持的 CPU 架构: $(uname -m)（支持 amd64 / arm64）" ;;
  esac
}

gen_token() {
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -hex 24
  else
    od -An -tx1 -N24 /dev/urandom | tr -d ' \n'
  fi
}

release_url() {
  local asset="$1"
  local base
  if [ "$VERSION" = "latest" ]; then
    base="https://github.com/${REPO}/releases/latest/download/${asset}"
  else
    base="https://github.com/${REPO}/releases/download/${VERSION}/${asset}"
  fi
  if [ -n "$GH_PROXY" ]; then
    printf '%s/%s' "${GH_PROXY%/}" "$base"
  else
    printf '%s' "$base"
  fi
}

download_file() {
  local asset="$1"
  local dest="$2"
  local url
  url="$(release_url "$asset")"
  log "下载 ${asset} ..."
  curl -fsSL --retry 3 --connect-timeout 15 -o "$dest" "$url" || die "下载失败: $url"
}

verify_sha256() {
  local sums_file="$1"
  local target_dir="$2"
  local asset="$3"
  local expected
  expected="$(awk -v f="$asset" '$2 == f || $2 == "*"f {print $1; exit}' "$sums_file")"
  [ -n "$expected" ] || die "SHA256SUMS.txt 中未找到 ${asset} 的校验和"
  (
    cd "$target_dir"
    printf '%s  %s\n' "$expected" "$asset" | sha256sum -c - >/dev/null
  ) || die "${asset} SHA-256 校验失败，已中止安装"
  log "SHA-256 校验通过: ${asset}"
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --mode) MODE="${2:-}"; shift 2 ;;
    --version) VERSION="${2:-}"; VERSION_EXPLICIT=1; shift 2 ;;
    --dir) INSTALL_DIR="${2:-}"; shift 2 ;;
    --archive) ARCHIVE_PATH="${2:-}"; shift 2 ;;
    --gh-proxy) GH_PROXY="${2:-}"; shift 2 ;;
    --registry) REGISTRY="${2:-}"; shift 2 ;;
    --repo) REPO="${2:-}"; shift 2 ;;
    --with-caddy) WITH_CADDY=1; shift ;;
    --uninstall) UNINSTALL=1; shift ;;
    --purge) PURGE=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "未知参数: $1（使用 --help 查看用法）" ;;
  esac
done

case "$MODE" in
  docker|host) ;;
  *) usage; die "必须指定 --mode docker 或 --mode host" ;;
esac

if [ -z "$REGISTRY" ]; then
  REGISTRY="ghcr.io/$(printf '%s' "$REPO" | tr '[:upper:]' '[:lower:]')"
fi

require_root

TMPDIR="$(mktemp -d)"
trap 'rm -rf "$TMPDIR"' EXIT

# ---------------------------------------------------------------------------
# Docker Deployment Mode
# ---------------------------------------------------------------------------
install_docker() {
  require_cmd docker
  require_cmd curl
  require_cmd sha256sum
  docker compose version >/dev/null 2>&1 || die "需要 Docker Compose v2（docker compose 命令不可用）"

  download_file "SHA256SUMS.txt" "$TMPDIR/SHA256SUMS.txt"
  download_file "docker-compose.prod.yml" "$TMPDIR/docker-compose.prod.yml"
  download_file "Caddyfile" "$TMPDIR/Caddyfile"
  verify_sha256 "$TMPDIR/SHA256SUMS.txt" "$TMPDIR" "docker-compose.prod.yml"
  verify_sha256 "$TMPDIR/SHA256SUMS.txt" "$TMPDIR" "Caddyfile"

  mkdir -p "$INSTALL_DIR"
  install -m 0644 "$TMPDIR/docker-compose.prod.yml" "$INSTALL_DIR/docker-compose.yml"
  install -m 0644 "$TMPDIR/Caddyfile" "$INSTALL_DIR/Caddyfile"

  if [ -f "${BASH_SOURCE[0]:-}" ]; then
    install -m 0755 "${BASH_SOURCE[0]}" "$INSTALL_DIR/install.sh"
  elif download_file "install.sh" "$TMPDIR/install.sh" 2>/dev/null; then
    verify_sha256 "$TMPDIR/SHA256SUMS.txt" "$TMPDIR" "install.sh"
    install -m 0755 "$TMPDIR/install.sh" "$INSTALL_DIR/install.sh"
  fi

  local env_file="${INSTALL_DIR}/.env"
  if [ ! -f "$env_file" ]; then
    local tok
    tok="$(gen_token)"
    umask 077
    cat >"$env_file" <<EOF
# Android Web Debugger 生产环境配置（0600 权限，升级时不会覆盖）
AUTH_TOKEN=${tok}
AWD_IMAGE=${REGISTRY}
AWD_VERSION=${VERSION}
HTTP_PORT=18080
HTTPS_PORT=18443
# ALLOWED_ORIGINS=https://adb.example.com
# TLS_ALLOWED_HOSTS=adb.example.com
# ADB_CONNECT_ALLOW_CIDRS=10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,fc00::/7
# ADB_SERVER_SOCKET=
# ADB_CONNECT_ADDR=
EOF
    chmod 600 "$env_file"
    log "已生成新配置文件（权限 0600）: ${env_file}"
  else
    chmod 600 "$env_file"
    if [ "$VERSION_EXPLICIT" -eq 1 ]; then
      if grep -q '^AWD_VERSION=' "$env_file"; then
        sed -i "s|^AWD_VERSION=.*|AWD_VERSION=${VERSION}|" "$env_file"
      else
        printf '\nAWD_VERSION=%s\n' "$VERSION" >>"$env_file"
      fi
    fi
    log "保留已有配置文件: ${env_file}"
  fi

  log "拉取多架构镜像并启动容器..."
  (
    cd "$INSTALL_DIR"
    docker compose pull
    docker compose up -d
  )

  log "等待 android-web-debugger 健康检查就绪..."
  local ok=0
  for _ in $(seq 1 30); do
    if [ "$(docker inspect -f '{{.State.Health.Status}}' android-web-debugger 2>/dev/null || echo starting)" = "healthy" ]; then
      ok=1
      break
    fi
    sleep 1
  done
  [ "$ok" -eq 1 ] || die "容器启动超时，请检查: cd ${INSTALL_DIR} && docker compose logs"

  local http_port https_port
  http_port="$(sed -n 's/^HTTP_PORT=//p' "$env_file" | tr -d '\r\n')"
  https_port="$(sed -n 's/^HTTPS_PORT=//p' "$env_file" | tr -d '\r\n')"
  http_port="${http_port:-18080}"
  https_port="${https_port:-18443}"

  cat <<EOF

====================================================================
Android Web Debugger (Docker 模式) 部署完成！
  部署目录 : ${INSTALL_DIR}
  HTTPS入口: https://<生产机IP>:${https_port}  (推荐，支持 WebCodecs)
  HTTP 入口: http://<生产机IP>:${http_port}   (自动降级 MSE)
  查看令牌 : sudo cat ${env_file}
  升级命令 : cd ${INSTALL_DIR} && sudo docker compose pull && sudo docker compose up -d
====================================================================
EOF
}

uninstall_docker() {
  require_cmd docker
  if [ -f "${INSTALL_DIR}/docker-compose.yml" ]; then
    log "停止并移除容器..."
    if [ "$PURGE" -eq 1 ]; then
      (cd "$INSTALL_DIR" && docker compose down -v)
      rm -rf "$INSTALL_DIR"
      log "已彻底卸载并清理 ${INSTALL_DIR} 及数据卷"
    else
      (cd "$INSTALL_DIR" && docker compose down)
      log "已停止容器，保留配置与数据卷（${INSTALL_DIR}/.env、adb_keys）"
    fi
  else
    log "未在 ${INSTALL_DIR} 找到 docker-compose.yml，跳过"
  fi
}

# ---------------------------------------------------------------------------
# Host Native (systemd) Deployment Mode
# ---------------------------------------------------------------------------
write_udev_rules() {
  cat >"$HOST_UDEV" <<'EOF'
# Android Web Debugger — allow plugdev group non-root USB access for ADB devices
SUBSYSTEM=="usb", ATTR{bInterfaceClass}=="ff", ATTR{bInterfaceSubClass}=="42", ATTR{bInterfaceProtocol}=="01", MODE="0660", GROUP="plugdev", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="18d1", MODE="0660", GROUP="plugdev", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="2717", MODE="0660", GROUP="plugdev", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="04e8", MODE="0660", GROUP="plugdev", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="12d1", MODE="0660", GROUP="plugdev", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="22d9", MODE="0660", GROUP="plugdev", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="2a70", MODE="0660", GROUP="plugdev", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="2d95", MODE="0660", GROUP="plugdev", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="22b8", MODE="0660", GROUP="plugdev", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="0fce", MODE="0660", GROUP="plugdev", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="0b05", MODE="0660", GROUP="plugdev", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="2970", MODE="0660", GROUP="plugdev", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="05c6", MODE="0660", GROUP="plugdev", TAG+="uaccess"
SUBSYSTEM=="usb", ATTR{idVendor}=="0e8d", MODE="0660", GROUP="plugdev", TAG+="uaccess"
EOF
  chmod 0644 "$HOST_UDEV"
  if command -v udevadm >/dev/null 2>&1; then
    udevadm control --reload-rules || true
    udevadm trigger --subsystem-match=usb || true
  fi
}

setup_host_caddy() {
  require_cmd caddy
  mkdir -p "$HOST_ETC"
  if [ ! -f "${HOST_ETC}/Caddyfile" ]; then
    install -m 0644 "${HOST_SHARE}/Caddyfile.host" "${HOST_ETC}/Caddyfile"
    log "已安装宿主机 Caddyfile: ${HOST_ETC}/Caddyfile"
  else
    log "保留已有宿主机 Caddyfile: ${HOST_ETC}/Caddyfile"
  fi

  local caddy_bin
  caddy_bin="$(command -v caddy)"
  cat >"$HOST_CADDY_SERVICE" <<EOF
[Unit]
Description=Android Web Debugger Caddy Reverse Proxy
After=network-online.target android-web-debugger.service
Wants=network-online.target

[Service]
Type=simple
ExecStart=${caddy_bin} run --config ${HOST_ETC}/Caddyfile --adapter caddyfile
ExecReload=${caddy_bin} reload --config ${HOST_ETC}/Caddyfile --adapter caddyfile --force
Restart=on-failure
RestartSec=3s
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
EOF
  chmod 0644 "$HOST_CADDY_SERVICE"
  systemctl daemon-reload
  systemctl enable --now android-web-debugger-caddy.service
  systemctl restart android-web-debugger-caddy.service
  log "宿主机 Caddy 反向代理已启动（HTTPS :18443 / HTTP :18080 -> 127.0.0.1:8080）"
}

install_host() {
  require_cmd tar
  require_cmd systemctl
  if ! command -v adb >/dev/null 2>&1; then
    die "未检测到 adb，请先安装：Ubuntu/Debian 执行 'sudo apt install -y adb'，RHEL/Rocky 执行 'sudo dnf install -y android-tools'"
  fi

  local arch tarball_path
  arch="$(detect_arch)"

  if [ -n "$ARCHIVE_PATH" ]; then
    [ -f "$ARCHIVE_PATH" ] || die "离线包不存在: $ARCHIVE_PATH"
    tarball_path="$ARCHIVE_PATH"
    log "使用本地离线发行包: ${tarball_path}"
  else
    require_cmd curl
    require_cmd sha256sum
    download_file "SHA256SUMS.txt" "$TMPDIR/SHA256SUMS.txt"
    local asset_name
    asset_name="$(awk -v suffix="_linux_${arch}.tar.gz" '{f=$2; sub(/^\*/, "", f); if (length(f) >= length(suffix) && substr(f, length(f) - length(suffix) + 1) == suffix) {print f; exit}}' "$TMPDIR/SHA256SUMS.txt")"
    [ -n "$asset_name" ] || die "SHA256SUMS.txt 中未找到 linux_${arch} 发行包"
    download_file "$asset_name" "$TMPDIR/$asset_name"
    verify_sha256 "$TMPDIR/SHA256SUMS.txt" "$TMPDIR" "$asset_name"
    tarball_path="$TMPDIR/$asset_name"
  fi

  local extract_dir="$TMPDIR/pkg"
  mkdir -p "$extract_dir"
  tar -xzf "$tarball_path" -C "$extract_dir"

  [ -f "$extract_dir/android-web-debugger" ] || die "发行包缺少 android-web-debugger 二进制"
  [ -f "$extract_dir/scrcpy-server.jar" ] || die "发行包缺少 scrcpy-server.jar"
  [ -f "$extract_dir/android-web-debugger.service" ] || die "发行包缺少 android-web-debugger.service"

  # Ensure plugdev group and low-privilege system user exist
  if ! getent group plugdev >/dev/null 2>&1; then
    groupadd --system plugdev
  fi
  if ! id -u "$SERVICE_USER" >/dev/null 2>&1; then
    useradd --system --no-create-home --home-dir "$HOST_STATE" \
      --shell /usr/sbin/nologin --groups plugdev "$SERVICE_USER"
    log "已创建低权限系统用户: ${SERVICE_USER}"
  else
    usermod -a -G plugdev "$SERVICE_USER" >/dev/null 2>&1 || true
  fi

  mkdir -p "$HOST_SHARE" "$HOST_ETC" "${HOST_STATE}/.android"
  chown -R "${SERVICE_USER}:${SERVICE_USER}" "$HOST_STATE"
  chmod 0700 "$HOST_STATE" "${HOST_STATE}/.android"

  install -m 0755 "$extract_dir/android-web-debugger" "$HOST_BIN"
  install -m 0644 "$extract_dir/scrcpy-server.jar" "${HOST_SHARE}/scrcpy-server.jar"
  if [ -f "$extract_dir/Caddyfile.host" ]; then
    install -m 0644 "$extract_dir/Caddyfile.host" "${HOST_SHARE}/Caddyfile.host"
  fi
  if [ -f "${BASH_SOURCE[0]:-}" ]; then
    install -m 0755 "${BASH_SOURCE[0]}" "${HOST_SHARE}/install.sh"
  elif [ -f "$TMPDIR/SHA256SUMS.txt" ] && download_file "install.sh" "$TMPDIR/install.sh" 2>/dev/null; then
    verify_sha256 "$TMPDIR/SHA256SUMS.txt" "$TMPDIR" "install.sh"
    install -m 0755 "$TMPDIR/install.sh" "${HOST_SHARE}/install.sh"
  fi

  install -m 0644 "$extract_dir/android-web-debugger.service" "$HOST_SERVICE"
  write_udev_rules

  local env_file="${HOST_ETC}/env"
  if [ ! -f "$env_file" ]; then
    local tok
    tok="$(gen_token)"
    umask 077
    cat >"$env_file" <<EOF
# Android Web Debugger 宿主机生产配置（0600 权限，升级时不会覆盖）
# 默认仅监听回环地址 127.0.0.1:8080，请配合 Caddy / Nginx / Tailscale Serve 暴露 HTTPS
LISTEN_ADDR=127.0.0.1:8080
AUTH_TOKEN=${tok}
SCRCPY_SERVER_PATH=${HOST_SHARE}/scrcpy-server.jar
HOME=${HOST_STATE}
ANDROID_USER_HOME=${HOST_STATE}/.android
DEFAULT_MAX_SIZE=1080
DEFAULT_BIT_RATE=4000000
DEFAULT_MAX_FPS=60
# ALLOWED_ORIGINS=https://adb.example.com
# TLS_ALLOWED_HOSTS=adb.example.com
# ADB_CONNECT_ALLOW_CIDRS=10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,fc00::/7
# ADB_SERVER_SOCKET=
# ADB_CONNECT_ADDR=
EOF
    chmod 0600 "$env_file"
    chown root:root "$env_file"
    log "已生成宿主机配置文件（权限 0600）: ${env_file}"
  else
    chmod 0600 "$env_file"
    log "保留已有宿主机配置文件: ${env_file}"
  fi

  systemctl daemon-reload
  systemctl enable android-web-debugger.service
  systemctl restart android-web-debugger.service

  local listen_addr
  listen_addr="$(sed -n 's/^LISTEN_ADDR=//p' "$env_file" | tr -d '\r\n')"
  listen_addr="${listen_addr:-127.0.0.1:8080}"
  local probe_host="${listen_addr%:*}"
  local probe_port="${listen_addr##*:}"
  if [ -z "$probe_host" ] || [ "$probe_host" = "0.0.0.0" ] || [ "$probe_host" = "::" ] || [ "$probe_host" = "[::]" ]; then
    probe_host="127.0.0.1"
  fi

  if command -v curl >/dev/null 2>&1; then
    local ok=0
    for _ in $(seq 1 15); do
      if curl -fsS "http://${probe_host}:${probe_port}/api/health" >/dev/null 2>&1; then
        ok=1
        break
      fi
      sleep 1
    done
    [ "$ok" -eq 1 ] || die "服务健康检查未通过，请查看: sudo journalctl -u android-web-debugger -n 50"
  fi

  if [ "$WITH_CADDY" -eq 1 ]; then
    setup_host_caddy
  fi

  cat <<EOF

====================================================================
Android Web Debugger (宿主机 systemd 模式) 部署完成！
  监听地址 : ${listen_addr} (健康检查已通过)
  配置文件 : ${env_file}
  查看令牌 : sudo cat ${env_file}
  服务状态 : sudo systemctl status android-web-debugger
  实时日志 : sudo journalctl -u android-web-debugger -f
  反代示例 : Tailscale Serve -> sudo tailscale serve --bg http://${listen_addr}
====================================================================
EOF
}

uninstall_host() {
  require_cmd systemctl
  systemctl disable --now android-web-debugger-caddy.service 2>/dev/null || true
  systemctl disable --now android-web-debugger.service 2>/dev/null || true
  rm -f "$HOST_SERVICE" "$HOST_CADDY_SERVICE" "$HOST_BIN" "$HOST_UDEV"
  rm -rf "$HOST_SHARE"
  systemctl daemon-reload
  if command -v udevadm >/dev/null 2>&1; then
    udevadm control --reload-rules || true
  fi
  if [ "$PURGE" -eq 1 ]; then
    rm -rf "$HOST_ETC" "$HOST_STATE"
    log "已彻底卸载并清理 ${HOST_ETC} 与 ${HOST_STATE}"
  else
    log "已卸载服务与二进制，保留配置与 adbkey（${HOST_ETC}、${HOST_STATE}）"
  fi
}

if [ "$MODE" = "docker" ]; then
  if [ "$UNINSTALL" -eq 1 ]; then
    uninstall_docker
  else
    install_docker
  fi
else
  if [ "$UNINSTALL" -eq 1 ]; then
    uninstall_host
  else
    install_host
  fi
fi
