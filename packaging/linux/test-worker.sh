#!/usr/bin/env bash
set -euo pipefail

# 与 packaging/windows/test-worker.ps1 保持同一套契约：
#   1) capabilities_probe 证明包里的 worker 说 v7、且带桌面许可门禁（desktop_license_v1）；
#   2) 授权版 worker 对 license_begin 必须回挑战，并且对没有签名的会话直接拒绝。
# 两条都不涉及凭据、DNS 或 VPN 连接，所以「拒绝发生在触网之前」是可验证的。
bundle_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
worker=${1:-}
if [[ -z "$worker" ]]; then
  # 内部程序在 core/ 里；平铺位置留给开发目录，旧文件名留给改名前的包。
  for candidate in core/connect-hub-worker connect-hub-worker core/easyconnect-worker easyconnect-worker; do
    if [[ -x "$bundle_dir/$candidate" ]]; then
      worker="$bundle_dir/$candidate"
      break
    fi
  done
  worker=${worker:-$bundle_dir/core/connect-hub-worker}
fi
test -x "$worker" || { printf 'Worker binary not found: %s\n' "$worker" >&2; exit 1; }

expected_version=7

# 1) 能力探测：一次往返既能证明 protocol v7，也证明这个包内置了许可公钥。
set +e
capabilities=$(printf '%s\n' '{"version":7,"session":"bundle-check","type":"capabilities_probe"}' | "$worker" 2>/dev/null)
status=$?
set -e
if (( status != 0 )) || [[ -z "$capabilities" ]]; then
  printf 'Worker protocol mismatch: rebuild the standalone worker with GOWORK=off and replace the complete bundle.\n' >&2
  exit 1
fi
for expected in "\"version\":$expected_version" '"session":"bundle-check"' '"type":"capabilities"' \
  '"worker_v7"' '"desktop_license_v1"'; do
  if [[ "$capabilities" != *"$expected"* ]]; then
    printf 'Worker capability reply mismatch: %s\n' "$capabilities" >&2
    exit 1
  fi
done

# 2) 许可门禁：授权版必须发挑战，并且拒绝没有签名的会话。
set +e
challenge=$(printf '%s\n' '{"version":7,"session":"bundle-check","type":"license_begin"}' | "$worker" 2>/dev/null)
status=$?
set -e
if (( status != 1 )) || [[ "$challenge" != *'"type":"license_challenge"'* || "$challenge" != *'"challengeId"'* ]]; then
  printf 'Worker license handshake mismatch: %s\n' "${challenge:-<no reply>}" >&2
  exit 1
fi

printf 'Worker protocol v%s with desktop license guard verified; challenge issued and ungranted sessions refused.\n' "$expected_version"
