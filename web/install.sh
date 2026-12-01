#!/bin/sh
# group-ping agent 一键安装脚本
# 用法:
#   curl -fsSL __GP_SERVER__/install.sh | sudo sh -s -- --token <TOKEN>
#   curl -fsSL __GP_SERVER__/install.sh | sudo sh -s -- uninstall
set -e

SERVER="__GP_SERVER__"
TOKEN=""
ACTION="install"
INSTALL_DIR="/usr/local/bin"
BIN="$INSTALL_DIR/group-ping-agent"
CONF_DIR="/etc/group-ping"
CONF="$CONF_DIR/agent.json"
SERVICE="group-ping-agent"

while [ $# -gt 0 ]; do
  case "$1" in
    --token) TOKEN="$2"; shift 2 ;;
    --server) SERVER="$2"; shift 2 ;;
    uninstall|--uninstall) ACTION="uninstall"; shift ;;
    *) echo "未知参数: $1"; exit 1 ;;
  esac
done

info() { printf '\033[32m[group-ping]\033[0m %s\n' "$*"; }
err()  { printf '\033[31m[group-ping]\033[0m %s\n' "$*" >&2; exit 1; }

[ "$(id -u)" -eq 0 ] || err "请使用 root 运行（在 sh 前加 sudo）"

has_systemd() { command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; }
has_openrc()  { command -v rc-service >/dev/null 2>&1; }

uninstall() {
  if has_systemd; then
    systemctl disable --now "$SERVICE" 2>/dev/null || true
    rm -f "/etc/systemd/system/$SERVICE.service"
    systemctl daemon-reload
  elif has_openrc; then
    rc-service "$SERVICE" stop 2>/dev/null || true
    rc-update del "$SERVICE" default 2>/dev/null || true
    rm -f "/etc/init.d/$SERVICE"
  fi
  rm -f "$BIN"
  rm -rf "$CONF_DIR"
  info "已卸载"
}

if [ "$ACTION" = "uninstall" ]; then uninstall; exit 0; fi

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$(uname -m)" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  armv7*|armv6*|arm) ARCH="arm" ;;
  i386|i686) ARCH="386" ;;
  mips) ARCH="mips" ;;
  mipsel|mipsle) ARCH="mipsle" ;;
  riscv64) ARCH="riscv64" ;;
  *) err "不支持的架构: $(uname -m)" ;;
esac
[ "$OS" = "linux" ] || err "该脚本仅支持 Linux（当前: $OS）"

URL="$SERVER/download/group-ping-agent-$OS-$ARCH"
info "下载 Agent: $URL"
TMP="$(mktemp)"
if command -v curl >/dev/null 2>&1; then
  curl -fsSL "$URL" -o "$TMP" || err "下载失败"
elif command -v wget >/dev/null 2>&1; then
  wget -qO "$TMP" "$URL" || err "下载失败"
else
  err "需要 curl 或 wget"
fi
chmod +x "$TMP"

# 停止旧服务后替换二进制
if has_systemd; then systemctl stop "$SERVICE" 2>/dev/null || true; fi
if has_openrc; then rc-service "$SERVICE" stop 2>/dev/null || true; fi
mkdir -p "$INSTALL_DIR"
mv -f "$TMP" "$BIN"

if [ -f "$CONF" ] && [ -z "$TOKEN" ]; then
  info "检测到已有配置，跳过注册（仅升级二进制）"
else
  [ -n "$TOKEN" ] || err "缺少 --token 参数"
  info "注册节点..."
  "$BIN" register -server "$SERVER" -token "$TOKEN" -config "$CONF"
fi

if has_systemd; then
  cat > "/etc/systemd/system/$SERVICE.service" <<EOF
[Unit]
Description=group-ping agent
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=$BIN run -config $CONF
Restart=always
RestartSec=5
AmbientCapabilities=CAP_NET_RAW
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload
  systemctl enable --now "$SERVICE"
  info "已通过 systemd 启动: systemctl status $SERVICE"
elif has_openrc; then
  cat > "/etc/init.d/$SERVICE" <<EOF
#!/sbin/openrc-run
name="group-ping-agent"
command="$BIN"
command_args="run -config $CONF"
command_background=true
pidfile="/run/$SERVICE.pid"
output_log="/var/log/$SERVICE.log"
error_log="/var/log/$SERVICE.log"
depend() { need net; }
EOF
  chmod +x "/etc/init.d/$SERVICE"
  rc-update add "$SERVICE" default
  rc-service "$SERVICE" restart
  info "已通过 OpenRC 启动"
else
  nohup "$BIN" run -config "$CONF" >/var/log/$SERVICE.log 2>&1 &
  info "未检测到 systemd/OpenRC，已在后台运行（重启后需手动启动）"
fi

info "安装完成 🎉 节点将在几秒内出现在后台"
