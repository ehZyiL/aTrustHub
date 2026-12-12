#!/usr/bin/env bash
# 校验 publish-releases.sh 的文件名映射：哪些产物会被登记、平台/架构是否对、
# 测试包与 debug/unsigned APK 是否被排除。用 PUBLISH_DRY_RUN 跑，不联网。
set -euo pipefail

app_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
script="$app_root/scripts/publish-releases.sh"
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work/dist"

# 与真实产物同名，内容无关（dry-run 只算摘要）。
for name in \
  connect-hub-windows-amd64.zip \
  connect-hub-setup-windows-amd64.exe \
  connect-hub-linux-amd64.tar.gz \
  connect-hub-macos-arm64.dmg \
  connect-hub-macos-amd64.tar.gz \
  connect-hub-android-release.apk \
  connect-hub-android-debug.apk \
  connect-hub-android-release-unsigned.apk \
  connect-hub-windows-amd64-capture.zip; do
  printf 'x' >"$work/dist/$name"
done

out=$(PUBLISH_DRY_RUN=1 bash "$script" "$work/dist" 0.4.0-beta.1 2>&1)

fail() {
  printf 'FAIL: %s\n--- 输出 ---\n%s\n' "$1" "$out" >&2
  exit 1
}

# 5 个桌面产物 + 1 个安卓 release APK。
grep -q '共发布 6 个产物' <<<"$out" || fail "应发布 6 个产物"
grep -q '共发布 6 个产物，版本 0.4.0-beta.1，渠道 beta' <<<"$out" || fail "预发布版本应进 beta 渠道"
grep -q '(android arm64 apk' <<<"$out" || fail "安卓 release APK 应映射成 android arm64 apk"
grep -q 'releases/connect-hub-desktop/0.4.0-beta.1/android-arm64/connect-hub-android-release.apk' <<<"$out" ||
  fail "安卓产物的 R2 键不对"

for skipped in connect-hub-android-debug.apk connect-hub-android-release-unsigned.apk connect-hub-windows-amd64-capture.zip; do
  if grep -q "$skipped" <<<"$out"; then
    fail "不该发布：$skipped"
  fi
done

printf 'publish-releases 映射检查通过（6 个产物，安卓 arm64 apk 已登记，测试包与 debug/unsigned 已排除）\n'
