#!/usr/bin/env bash
set -euo pipefail

bundle=$(cd -- "${1:?pass the Linux bundle directory}" && pwd)
export XDG_DATA_HOME
XDG_DATA_HOME=$(mktemp -d "${TMPDIR:-/tmp}/connect-hub-desktop-entry.XXXXXXXX")
trap 'rm -rf -- "$XDG_DATA_HOME"' EXIT

entry="$XDG_DATA_HOME/applications/connect-hub.desktop"
legacy_entry="$XDG_DATA_HOME/applications/easyconnect-hub.desktop"
legacy_icon="$XDG_DATA_HOME/icons/hicolor/48x48/apps/easyconnect-hub.png"

# 预置改名前旧版本写入的桌面入口和图标，验证升级安装会一并清理，不残留双入口。
mkdir -p "$XDG_DATA_HOME/applications" "$XDG_DATA_HOME/icons/hicolor/48x48/apps"
printf '[Desktop Entry]\nName=Legacy Entry\n' > "$legacy_entry"
printf 'legacy-icon' > "$legacy_icon"

"$bundle/install-desktop-entry.sh"
test ! -e "$legacy_entry"
test ! -e "$legacy_icon"
rg -qx 'Name=Connect Hub' "$entry"
rg -Fqx "Exec=\"$bundle/start.sh\"" "$entry"
rg -qx 'Icon=connect-hub' "$entry"
rg -qx 'StartupWMClass=connect-hub' "$entry"
if command -v desktop-file-validate >/dev/null 2>&1; then
  desktop-file-validate "$entry"
fi
for size in 16 24 32 48 64 128 256; do
  icons="icons/hicolor/${size}x${size}/apps"
  cmp "$bundle/share/$icons/connect-hub.png" "$XDG_DATA_HOME/$icons/connect-hub.png"
done

# 注销时连同可能残留的改名前旧入口一起清理。
mkdir -p "$XDG_DATA_HOME/icons/hicolor/48x48/apps"
printf '[Desktop Entry]\nName=Legacy Entry\n' > "$legacy_entry"
printf 'legacy-icon' > "$legacy_icon"
"$bundle/install-desktop-entry.sh" --remove
test ! -e "$entry"
test ! -e "$legacy_entry"
test ! -e "$legacy_icon"
for size in 16 24 32 48 64 128 256; do
  test ! -e "$XDG_DATA_HOME/icons/hicolor/${size}x${size}/apps/connect-hub.png"
done
printf 'PASS desktop menu entry and seven icon sizes installed and removed (legacy cleaned)\n'
