#!/usr/bin/env bash
set -euo pipefail

# Build OpenWrt 25.12+ / ImmortalWrt .apk (apk-tools v3 / ADB format) packages
# without needing the OpenWrt SDK.

if [ "$(id -u)" -ne 0 ] && [ "${IN_FAKEROOT:-0}" != "1" ]; then
  if command -v fakeroot >/dev/null 2>&1; then
    exec env IN_FAKEROOT=1 fakeroot bash "$0" "$@"
  fi
  echo "build-apk.sh: must run as root or with fakeroot so files are owned by root:root" >&2
  exit 1
fi

DIST_DIR="${1:-dist}"
RAW_VER="${VERSION:-0.1.0}"
APK="${APK:-apk}"

command -v "$APK" >/dev/null 2>&1 || {
  echo "build-apk.sh: apk-tools >= 3.0 not found (set APK=/path/to/apk or run deploy/openwrt/install-apk-tools.sh)" >&2
  exit 1
}

APK_VER_OUT="$("$APK" --version 2>/dev/null || true)"
case "$APK_VER_OUT" in
  *"apk-tools "[3-9].*|apk\ [3-9].*) ;;
  *)
    echo "build-apk.sh: '$APK' ($APK_VER_OUT) is not apk-tools >= 3.0 (needed for OpenWrt v3 'apk mkpkg')" >&2
    exit 1
    ;;
esac

normalize_apk_version() {
  local v="${1#v}"
  if [[ "$v" =~ ^([0-9]+\.[0-9]+\.[0-9]+)-r([0-9]+)$ ]]; then
    echo "${BASH_REMATCH[1]}-r${BASH_REMATCH[2]}"
  elif [[ "$v" =~ ^([0-9]+\.[0-9]+\.[0-9]+)$ ]]; then
    echo "${BASH_REMATCH[1]}-r1"
  elif [[ "$v" =~ ^([0-9]+\.[0-9]+\.[0-9]+)-(alpha|beta|pre|rc)\.?([0-9]+)$ ]]; then
    echo "${BASH_REMATCH[1]}_${BASH_REMATCH[2]}${BASH_REMATCH[3]}-r1"
  else
    echo "0.1.0-r0"
  fi
}

APK_VER="$(normalize_apk_version "$RAW_VER")"
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
INIT_FILE="${SCRIPT_DIR}/xdu-aircon.init"
ENV_FILE="${SCRIPT_DIR}/xdu-aircon.env"

build_one() {
  local bin_path="$1"
  local apk_arch="$2"

  if [ ! -f "$bin_path" ]; then
    echo "Missing binary: $bin_path" >&2
    return 1
  fi

  local work
  work="$(mktemp -d)"
  trap 'rm -rf "$work"' RETURN

  local root="$work/root"
  local meta="$root/lib/apk/packages"
  mkdir -p "$root/usr/bin" "$root/etc/init.d" "$root/etc/xdu-aircon" "$meta" "$work/scripts"

  install -m 0755 "$bin_path" "$root/usr/bin/xdu-aircon"
  install -m 0755 "$INIT_FILE" "$root/etc/init.d/xdu-aircon"
  install -m 0644 "$ENV_FILE" "$root/etc/xdu-aircon/env"

  (cd "$root" && find . \( -type f -o -type l \) | sed 's|^\./|/|' | LC_ALL=C sort) > "$work/pkg.list"
  mv "$work/pkg.list" "$meta/xdu-aircon.list"

  echo "/etc/xdu-aircon/env" > "$meta/xdu-aircon.conffiles"
  local env_sha
  env_sha="$(sha256sum "$root/etc/xdu-aircon/env" | cut -d' ' -f1)"
  echo "/etc/xdu-aircon/env ${env_sha}" > "$meta/xdu-aircon.conffiles_static"

  chmod 0755 "$root/lib" "$root/lib/apk" "$meta" "$root/usr" "$root/usr/bin" "$root/etc" "$root/etc/init.d" "$root/etc/xdu-aircon"
  chmod 0644 "$meta/xdu-aircon.list" "$meta/xdu-aircon.conffiles" "$meta/xdu-aircon.conffiles_static"

  cat > "$work/scripts/post-install" <<'EOF'
#!/bin/sh
[ "$IPKG_NO_SCRIPT" = "1" ] && exit 0
if [ -z "$IPKG_INSTROOT" ] && [ -x /etc/init.d/xdu-aircon ]; then
  /etc/init.d/xdu-aircon enable
  /etc/init.d/xdu-aircon restart
fi
exit 0
EOF

  cat > "$work/scripts/post-upgrade" <<'EOF'
#!/bin/sh
[ "$IPKG_NO_SCRIPT" = "1" ] && exit 0
if [ -z "$IPKG_INSTROOT" ] && [ -x /etc/init.d/xdu-aircon ]; then
  if /etc/init.d/xdu-aircon enabled 2>/dev/null; then
    /etc/init.d/xdu-aircon restart
  fi
fi
exit 0
EOF

  cat > "$work/scripts/pre-deinstall" <<'EOF'
#!/bin/sh
[ "$IPKG_NO_SCRIPT" = "1" ] && exit 0
if [ -z "$IPKG_INSTROOT" ] && [ -x /etc/init.d/xdu-aircon ]; then
  /etc/init.d/xdu-aircon stop || true
  /etc/init.d/xdu-aircon disable || true
fi
exit 0
EOF

  chmod 0755 "$work/scripts/post-install" "$work/scripts/post-upgrade" "$work/scripts/pre-deinstall"

  local out_apk="${DIST_DIR}/xdu-aircon_${APK_VER}_${apk_arch}.apk"
  SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-0}" "$APK" mkpkg \
    --info "name:xdu-aircon" \
    --info "version:${APK_VER}" \
    --info "description:XDU dormitory air-conditioner scheduler and lightweight web controller" \
    --info "arch:${apk_arch}" \
    --info "license:MIT AND MPL-2.0" \
    --info "origin:xdu-aircon" \
    --info "url:https://github.com/ZYar-er/xdu-aircon" \
    --info "maintainer:ZYar-er <https://github.com/ZYar-er/xdu-aircon>" \
    --info "depends:ca-bundle" \
    --script "post-install:$work/scripts/post-install" \
    --script "post-upgrade:$work/scripts/post-upgrade" \
    --script "pre-deinstall:$work/scripts/pre-deinstall" \
    --files "$root" \
    --output "$out_apk"

  rm -rf "$work"
  trap - RETURN
  echo "Built $out_apk"
}

build_one "${DIST_DIR}/xdu-aircon-lite-linux-amd64" "x86_64"
build_one "${DIST_DIR}/xdu-aircon-lite-linux-arm64" "aarch64_cortex-a53"
build_one "${DIST_DIR}/xdu-aircon-lite-linux-arm64" "aarch64_cortex-a72"
build_one "${DIST_DIR}/xdu-aircon-lite-linux-arm64" "aarch64_generic"
build_one "${DIST_DIR}/xdu-aircon-lite-linux-armv7" "arm_cortex-a7_neon-vfpv4"
build_one "${DIST_DIR}/xdu-aircon-lite-linux-mipsle" "mipsel_24kc"
build_one "${DIST_DIR}/xdu-aircon-lite-linux-mips" "mips_24kc"
