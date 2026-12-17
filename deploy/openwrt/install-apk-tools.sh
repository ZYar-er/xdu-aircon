#!/usr/bin/env bash
set -euo pipefail

# Build and install Alpine/OpenWrt apk-tools v3 locally for `apk mkpkg`.
# Uses -Ddefault_library=static so `apk` needs no extra shared libapk path,
# while keeping libc dynamic so `fakeroot` works without root privileges.

PREFIX="${1:-$HOME/.local}"
APK_TOOLS_VER="${APK_TOOLS_VER:-v3.0.8}"

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

echo "Cloning apk-tools ${APK_TOOLS_VER}..."
git clone --depth 1 --branch "$APK_TOOLS_VER" https://github.com/alpinelinux/apk-tools.git "$WORK/src"

meson setup "$WORK/build" "$WORK/src" \
  -Ddefault_library=static \
  -Ddocs=disabled \
  -Dhelp=disabled \
  -Dlua=disabled \
  -Dpython=disabled \
  -Dtests=disabled \
  -Dzstd=enabled

ninja -C "$WORK/build" src/apk

mkdir -p "$PREFIX/bin"
install -m 0755 "$WORK/build/src/apk" "$PREFIX/bin/apk"
echo "Installed $("$PREFIX/bin/apk" --version) to $PREFIX/bin/apk"
