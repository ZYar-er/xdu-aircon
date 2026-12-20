#!/usr/bin/env bash
set -euo pipefail

DIST_DIR="${1:-dist}"
RAW_VER="${VERSION:-0.1.0}"
PKG_VER="${RAW_VER#v}"
# OpenWrt opkg version cannot start with non-digit; fallback cleanly for dev builds
if ! echo "$PKG_VER" | grep -Eq '^[0-9]'; then
  PKG_VER="0.1.0-${PKG_VER}"
fi

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
INIT_FILE="${SCRIPT_DIR}/xdu-aircon.init"
ENV_FILE="${SCRIPT_DIR}/xdu-aircon.env"

build_one() {
  local bin_path="$1"
  local opkg_arch="$2"

  if [ ! -f "$bin_path" ]; then
    echo "Missing binary: $bin_path" >&2
    return 1
  fi

  local work
  work="$(mktemp -d)"
  trap 'rm -rf "$work"' RETURN

  mkdir -p "$work/data/usr/bin" "$work/data/etc/init.d" "$work/data/etc/xdu-aircon" "$work/control"

  install -m 0755 "$bin_path" "$work/data/usr/bin/xdu-aircon"
  install -m 0755 "$INIT_FILE" "$work/data/etc/init.d/xdu-aircon"
  install -m 0644 "$ENV_FILE" "$work/data/etc/xdu-aircon/env"

  local installed_size
  installed_size="$(du -sk "$work/data" | awk '{print $1}')"

  cat > "$work/control/control" <<EOF
Package: xdu-aircon
Version: ${PKG_VER}
Architecture: ${opkg_arch}
Maintainer: ZYar-er <https://github.com/ZYar-er/xdu-aircon>
Section: utils
Priority: optional
Depends: ca-bundle
Installed-Size: ${installed_size}
Description: XDU dormitory air-conditioner scheduler and lightweight web controller.
EOF

  cat > "$work/control/conffiles" <<'EOF'
/etc/xdu-aircon/env
EOF

  cat > "$work/control/postinst" <<'EOF'
#!/bin/sh
if [ -z "$IPKG_INSTROOT" ]; then
  /etc/init.d/xdu-aircon enable
  /etc/init.d/xdu-aircon restart
fi
exit 0
EOF

  cat > "$work/control/prerm" <<'EOF'
#!/bin/sh
if [ -z "$IPKG_INSTROOT" ]; then
  /etc/init.d/xdu-aircon stop || true
  /etc/init.d/xdu-aircon disable || true
fi
exit 0
EOF

  chmod 0644 "$work/control/control" "$work/control/conffiles"
  chmod 0755 "$work/control/postinst" "$work/control/prerm"

  printf "2.0\n" > "$work/debian-binary"

  GZIP=-9 tar --format=ustar --numeric-owner --owner=0 --group=0 -C "$work/control" -czf "$work/control.tar.gz" .
  GZIP=-9 tar --format=ustar --numeric-owner --owner=0 --group=0 -C "$work/data" -czf "$work/data.tar.gz" .

  local out_ipk="${DIST_DIR}/xdu-aircon_${PKG_VER}_${opkg_arch}.ipk"
  GZIP=-9 tar --format=ustar --numeric-owner --owner=0 --group=0 -C "$work" -czf "$out_ipk" ./debian-binary ./control.tar.gz ./data.tar.gz

  rm -rf "$work"
  trap - RETURN
  echo "Built $out_ipk"
}

build_one "${DIST_DIR}/xdu-aircon-lite-linux-amd64" "x86_64"
build_one "${DIST_DIR}/xdu-aircon-lite-linux-arm64" "aarch64_cortex-a53"
build_one "${DIST_DIR}/xdu-aircon-lite-linux-arm64" "aarch64_cortex-a72"
build_one "${DIST_DIR}/xdu-aircon-lite-linux-arm64" "aarch64_generic"
build_one "${DIST_DIR}/xdu-aircon-lite-linux-armv7" "arm_cortex-a7_neon-vfpv4"
build_one "${DIST_DIR}/xdu-aircon-lite-linux-mipsle" "mipsel_24kc"
build_one "${DIST_DIR}/xdu-aircon-lite-linux-mips" "mips_24kc"
