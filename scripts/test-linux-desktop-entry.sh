#!/usr/bin/env bash
set -euo pipefail

bundle=$(cd -- "${1:?pass the Linux bundle directory}" && pwd)
export XDG_DATA_HOME
XDG_DATA_HOME=$(mktemp -d "${TMPDIR:-/tmp}/connect-hub-desktop-entry.XXXXXXXX")
trap 'rm -rf -- "$XDG_DATA_HOME"' EXIT

entry="$XDG_DATA_HOME/applications/easyconnect-hub.desktop"
"$bundle/install-desktop-entry.sh"
rg -qx 'Name=Connect Hub' "$entry"
rg -Fqx "Exec=\"$bundle/start.sh\"" "$entry"
rg -qx 'Icon=easyconnect-hub' "$entry"
if command -v desktop-file-validate >/dev/null 2>&1; then
  desktop-file-validate "$entry"
fi
for size in 16 24 32 48 64 128 256; do
  icons="icons/hicolor/${size}x${size}/apps"
  cmp "$bundle/share/$icons/connect-hub.png" "$XDG_DATA_HOME/$icons/easyconnect-hub.png"
done

"$bundle/install-desktop-entry.sh" --remove
test ! -e "$entry"
for size in 16 24 32 48 64 128 256; do
  test ! -e "$XDG_DATA_HOME/icons/hicolor/${size}x${size}/apps/easyconnect-hub.png"
done
printf 'PASS desktop menu entry and seven icon sizes installed and removed\n'
