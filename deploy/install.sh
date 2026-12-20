#!/bin/sh
set -eu

REPO="${REPO:-ZYar-er/xdu-aircon}"
VERSION="${VERSION:-latest}"
LOCAL_BIN=""

while [ "$#" -gt 0 ]; do
  case "$1" in
    --binary)
      LOCAL_BIN="$2"
      shift 2
      ;;
    --version)
      VERSION="$2"
      shift 2
      ;;
    *)
      echo "Unknown option: $1" >&2
      exit 1
      ;;
  esac
done

ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) GO_ARCH="amd64" ;;
  aarch64|arm64) GO_ARCH="arm64" ;;
  armv7l|armv7*) GO_ARCH="armv7" ;;
  mipsel*|mips*el) GO_ARCH="mipsle" ;;
  mips*) GO_ARCH="mips" ;;
  *)
    echo "Unsupported architecture: $ARCH" >&2
    exit 1
    ;;
esac

IS_OPENWRT=0
if [ -f /etc/openwrt_release ] || command -v procd >/dev/null 2>&1; then
  IS_OPENWRT=1
fi

if [ "$IS_OPENWRT" -eq 1 ]; then
  BIN_NAME="xdu-aircon-lite-linux-${GO_ARCH}"
  DEST_BIN="/usr/bin/xdu-aircon"
else
  if [ "$GO_ARCH" = "amd64" ] || [ "$GO_ARCH" = "arm64" ]; then
    BIN_NAME="xdu-aircon-linux-${GO_ARCH}"
  else
    BIN_NAME="xdu-aircon-lite-linux-${GO_ARCH}"
  fi
  DEST_BIN="/usr/local/bin/xdu-aircon"
fi

TMP_BIN="$(mktemp)"
trap 'rm -f "$TMP_BIN"' EXIT

if [ -n "$LOCAL_BIN" ]; then
  cp "$LOCAL_BIN" "$TMP_BIN"
else
  if [ "$VERSION" = "latest" ]; then
    URL="https://github.com/${REPO}/releases/latest/download/${BIN_NAME}"
  else
    URL="https://github.com/${REPO}/releases/download/${VERSION}/${BIN_NAME}"
  fi
  echo "Downloading ${URL}..."
  if command -v curl >/dev/null 2>&1; then
    curl -fSL "$URL" -o "$TMP_BIN"
  elif command -v wget >/dev/null 2>&1; then
    wget -O "$TMP_BIN" "$URL"
  else
    echo "Need curl or wget to download binary" >&2
    exit 1
  fi
fi

chmod 0755 "$TMP_BIN"

if [ "$IS_OPENWRT" -eq 1 ]; then
  mv "$TMP_BIN" "$DEST_BIN"
  mkdir -p /etc/xdu-aircon
  if [ ! -f /etc/xdu-aircon/env ]; then
    cat > /etc/xdu-aircon/env <<'EOF'
AIRCON_LISTEN=":8080"
AIRCON_DATA_DIR="/etc/xdu-aircon"
AIRCON_TZ="Asia/Shanghai"
GOGC="20"
GOMEMLIMIT="16MiB"
EOF
  fi
  if [ ! -f /etc/init.d/xdu-aircon ]; then
    cat > /etc/init.d/xdu-aircon <<'EOF'
#!/bin/sh /etc/rc.common
START=95
STOP=10
USE_PROCD=1
PROG=/usr/bin/xdu-aircon
ENV_FILE=/etc/xdu-aircon/env
start_service() {
	AIRCON_LISTEN=":8080"
	AIRCON_DATA_DIR="/etc/xdu-aircon"
	AIRCON_TZ="Asia/Shanghai"
	GOGC="20"
	GOMEMLIMIT="16MiB"
	[ -f "$ENV_FILE" ] && . "$ENV_FILE"
	mkdir -p "$AIRCON_DATA_DIR"
	procd_open_instance
	procd_set_param command "$PROG" -listen "$AIRCON_LISTEN" -data "$AIRCON_DATA_DIR" -tz "$AIRCON_TZ"
	procd_set_param env AIRCON_LISTEN="$AIRCON_LISTEN" AIRCON_DATA_DIR="$AIRCON_DATA_DIR" AIRCON_TZ="$AIRCON_TZ"
	[ -n "$GOGC" ] && procd_append_param env GOGC="$GOGC"
	[ -n "$GOMEMLIMIT" ] && procd_append_param env GOMEMLIMIT="$GOMEMLIMIT"
	procd_set_param respawn "${respawn_threshold:-3600}" "${respawn_timeout:-5}" "${respawn_retry:-5}"
	procd_set_param stdout 1
	procd_set_param stderr 1
	procd_close_instance
}
EOF
    chmod 0755 /etc/init.d/xdu-aircon
  fi
  /etc/init.d/xdu-aircon enable
  /etc/init.d/xdu-aircon restart
  echo "Installed on OpenWrt! Open http://$(uci get network.lan.ipaddr 2>/dev/null || echo '192.168.1.1'):8080"
else
  mv "$TMP_BIN" "$DEST_BIN"
  if command -v systemctl >/dev/null 2>&1; then
    cat > /etc/systemd/system/xdu-aircon.service <<'EOF'
[Unit]
Description=XDU Dormitory Air Conditioner Scheduler & Controller
After=network-online.target time-sync.target
Wants=network-online.target

[Service]
Type=simple
StateDirectory=xdu-aircon
Environment=AIRCON_LISTEN=:8080
Environment=AIRCON_DATA_DIR=/var/lib/xdu-aircon
Environment=AIRCON_TZ=Asia/Shanghai
ExecStart=/usr/local/bin/xdu-aircon
Restart=on-failure
RestartSec=5
NoNewPrivileges=true
PrivateTmp=true

[Install]
WantedBy=multi-user.target
EOF
    systemctl daemon-reload
    systemctl enable --now xdu-aircon
    echo "Installed and started systemd service xdu-aircon (http://localhost:8080)"
  else
    echo "Binary installed to $DEST_BIN"
  fi
fi
