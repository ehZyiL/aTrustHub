#!/usr/bin/env bash
set -euo pipefail

# 打包自检脚本，与 packaging/windows/test-worker.ps1 保持同一套契约：
# - 模式参数：第二个位置参数或环境变量 EXPECTED_LICENSE，取值为 yes / no / 空（自动识别）。
# - 共用第 1 步：capabilities_probe 返回 worker IPC v8 且带 worker_v8，许可能力与模式严格一致。
# - yes（渠道授权包）：license_begin 返回挑战，无签名许可的会话被拒绝（exit 1）。
# - no（自用包）：不带 desktop_license_v1，license_begin 无应答且 exit 1；非法 start 配置本地拒绝。
bundle_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
worker=${1:-}
expected_license=${2:-${EXPECTED_LICENSE:-}}
case "$expected_license" in
  yes|no|"") ;;
  *) printf 'Invalid expected license mode: %s (use yes, no or empty)\n' "$expected_license" >&2; exit 1 ;;
esac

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

expected_version=8

# 1) 能力探测：一次往返既能证明 protocol v8，也能核对是否带许可门禁。
set +e
capabilities=$(printf '%s\n' '{"version":8,"session":"bundle-check","type":"capabilities_probe"}' | "$worker" 2>/dev/null)
status=$?
set -e
if (( status != 0 )) || [[ -z "$capabilities" ]]; then
  printf 'Worker protocol mismatch: rebuild the standalone worker with GOWORK=off and replace the complete bundle.\n' >&2
  exit 1
fi
for expected in "\"version\":$expected_version" '"session":"bundle-check"' '"type":"capabilities"' '"worker_v8"'; do
  if [[ "$capabilities" != *"$expected"* ]]; then
    printf 'Worker capability reply mismatch: %s\n' "$capabilities" >&2
    exit 1
  fi
done

has_license=0
if [[ "$capabilities" == *'"desktop_license_v1"'* ]]; then has_license=1; fi
self_use=0
if [[ "$expected_license" == no ]]; then
  if (( has_license != 0 )); then
    printf 'Worker capability reply unexpectedly advertises desktop_license_v1 for self-use bundle: %s\n' "$capabilities" >&2
    exit 1
  fi
  self_use=1
elif [[ "$expected_license" == yes ]]; then
  if (( has_license != 1 )); then
    printf 'Worker capability reply missing desktop_license_v1 for licensed bundle: %s\n' "$capabilities" >&2
    exit 1
  fi
else
  if (( has_license == 0 )); then self_use=1; fi
fi

if (( self_use == 1 )); then
  # 自用分支：无许可握手，license_begin 拒绝且无帧；非法配置在本地拒绝。
  set +e
  begin_out=$(printf '%s\n' '{"version":8,"session":"bundle-check","type":"license_begin"}' | "$worker" 2>/dev/null)
  begin_status=$?
  set -e
  if (( begin_status != 1 )) || [[ -n "$begin_out" ]]; then
    printf 'Self-use worker must refuse license_begin silently with exit 1: status=%s out=%s\n' "$begin_status" "${begin_out:-<none>}" >&2
    exit 1
  fi

  set +e
  cfg_out=$(printf '%s\n' '{"version":8,"session":"bundle-check","type":"start","config":{}}' | "$worker" 2>/dev/null)
  cfg_status=$?
  set -e
  if (( cfg_status != 1 )) || [[ "$cfg_out" != *'"version":'"$expected_version"* || "$cfg_out" != *'"type":"error"'* ]]; then
    printf 'Self-use worker invalid config rejection mismatch: status=%s out=%s\n' "$cfg_status" "${cfg_out:-<none>}" >&2
    exit 1
  fi
  printf 'Worker protocol v%s self-use mode verified: no license gate, license_begin refused, invalid config rejected locally.\n' "$expected_version"
  exit 0
fi

# 2) 许可门禁：授权版必须发挑战，并且拒绝没有签名的会话。
set +e
challenge=$(printf '%s\n' '{"version":8,"session":"bundle-check","type":"license_begin"}' | "$worker" 2>/dev/null)
status=$?
set -e
if (( status != 1 )) || [[ "$challenge" != *'"type":"license_challenge"'* || "$challenge" != *'"challengeId"'* ]]; then
  printf 'Worker license handshake mismatch: %s\n' "${challenge:-<no reply>}" >&2
  exit 1
fi

printf 'Worker protocol v%s with desktop license guard verified; challenge issued and ungranted sessions refused.\n' "$expected_version"
