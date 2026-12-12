#!/usr/bin/env bash
# 把一次构建的安装包发布到 Cloudflare R2，并在 cf-auth 登记版本。
#
# 为什么上传与登记分两步：字节走 R2（大文件不经过 Worker），登记只提交
# 元数据；Worker 会先确认对象真的在桶里再入库，避免客户端拿到 404 的下载链接。
#
# 用法：publish-releases.sh <dist-dir> <version> [notes-file]
# 需要：CLOUDFLARE_API_TOKEN、CLOUDFLARE_ACCOUNT_ID、R2_BUCKET、
#      RELEASE_ENDPOINT、RELEASE_TOKEN；PRODUCT 可选（默认 connect-hub-desktop）。
# 设 PUBLISH_DRY_RUN=1 只打印计划，不联网。
set -euo pipefail

usage() {
  printf 'usage: %s <dist-dir> <version> [notes-file]\n' "${0##*/}" >&2
  exit 2
}

dist_dir=${1:-}
version=${2:-}
notes_file=${3:-}
[[ -n "$dist_dir" && -n "$version" ]] || usage
[[ -d "$dist_dir" ]] || { printf '产物目录不存在：%s\n' "$dist_dir" >&2; exit 1; }

product=${PRODUCT:-connect-hub-desktop}
dry_run=${PUBLISH_DRY_RUN:-0}

# 预发布版本进 beta 渠道：渠道写错会让测试包直接推给全部用户。
channel=stable
if [[ "$version" == *-* ]]; then
  channel=beta
fi

# 版本号会参与 R2 键与服务端校验，先在本地挡住明显写错的输入。
if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  printf '版本号不合法：%s\n' "$version" >&2
  exit 1
fi

notes=""
if [[ -n "$notes_file" && -f "$notes_file" ]]; then
  notes=$(cat "$notes_file")
fi

# Cloudflare 凭据不在这里校验：wrangler 自己会读 CLOUDFLARE_API_TOKEN（CI）
# 或本地 `wrangler login` 存的 OAuth token。脚本再检查一遍只会把本地调试挡住，
# 而且它也验证不了 token 是否有效。
required=(R2_BUCKET RELEASE_ENDPOINT RELEASE_TOKEN)
if [[ "$dry_run" != "1" ]]; then
  for name in "${required[@]}"; do
    if [[ -z "${!name:-}" ]]; then
      printf '缺少环境变量：%s\n' "$name" >&2
      exit 1
    fi
  done
fi

# 便携包、安装包、dmg、tar.gz、APK 各对应一种发布形态。
# - 测试包（-capture）与抓包自测包永不发布；
# - 安卓只发布签名的 release APK：debug 包和 unsigned 候选都不能直接装；
# - 安卓不做自动更新（需要 REQUEST_INSTALL_PACKAGES 与「未知来源」授权），
#   登记它只是为了在 cf-auth 的历史版本页给出免登录下载入口。
mapping() {
  local name=$1
  case "$name" in
    *-capture*) return 1 ;;
    *-debug.apk) return 1 ;;
    *-unsigned.apk) return 1 ;;
    connect-hub-android-release.apk) printf 'android apk' ;;
    connect-hub-setup-windows-*.exe) printf 'windows exe' ;;
    connect-hub-windows-*.zip) printf 'windows zip' ;;
    connect-hub-linux-*.tar.gz) printf 'linux tar.gz' ;;
    connect-hub-macos-*.dmg) printf 'darwin dmg' ;;
    connect-hub-macos-*.tar.gz) printf 'darwin tar.gz' ;;
    *) return 1 ;;
  esac
}

artifact_arch() {
  local stem=$1
  stem=${stem%.tar.gz}
  stem=${stem%.zip}
  stem=${stem%.dmg}
  stem=${stem%.exe}
  printf '%s' "${stem##*-}"
}

count=0
shopt -s nullglob
for file in "$dist_dir"/*; do
  name=${file##*/}
  mapped=$(mapping "$name") || continue
  read -r platform format <<<"$mapped"
  arch=$(artifact_arch "$name")
  # 安卓产物只有 arm64 一种，文件名里不带架构后缀。
  if [[ "$platform" == "android" ]]; then
    arch=arm64
  fi
  if [[ ! "$arch" =~ ^(amd64|arm64|386)$ ]]; then
    printf '跳过无法识别架构的产物：%s\n' "$name" >&2
    continue
  fi
  size=$(wc -c <"$file" | tr -d ' ')
  sha=$(sha256sum "$file" | awk '{print $1}')
  key="releases/${product}/${version}/${platform}-${arch}/${name}"

  if [[ "$dry_run" == "1" ]]; then
    printf '[dry-run] %s -> %s/%s (%s %s %s %s bytes %s)\n' \
      "$name" "${R2_BUCKET:-<R2_BUCKET>}" "$key" "$platform" "$arch" "$format" "$size" "$sha"
    count=$((count + 1))
    continue
  fi

  printf '上传 %s -> %s/%s\n' "$name" "$R2_BUCKET" "$key"
  npx --yes wrangler@4 r2 object put "${R2_BUCKET}/${key}" --file="$file" --remote >/dev/null

  payload=$(PRODUCT="$product" VERSION="$version" CHANNEL="$channel" PLATFORM="$platform" \
    ARCH="$arch" FILE_NAME="$name" FORMAT="$format" SIZE="$size" SHA="$sha" NOTES="$notes" \
    python3 - <<'PY'
import json, os
print(json.dumps({
    "product": os.environ["PRODUCT"],
    "version": os.environ["VERSION"],
    "channel": os.environ["CHANNEL"],
    "platform": os.environ["PLATFORM"],
    "arch": os.environ["ARCH"],
    "fileName": os.environ["FILE_NAME"],
    "format": os.environ["FORMAT"],
    "size": int(os.environ["SIZE"]),
    "sha256": os.environ["SHA"],
    "notes": os.environ["NOTES"][:2000],
}))
PY
)

  curl --fail-with-body -sS -X POST "$RELEASE_ENDPOINT" \
    -H 'Content-Type: application/json' \
    -H "X-Release-Token: ${RELEASE_TOKEN}" \
    --data "$payload" >/dev/null
  printf '已登记 %s/%s %s\n' "$platform" "$arch" "$name"
  count=$((count + 1))
done

if [[ "$count" -eq 0 ]]; then
  printf '没有找到可发布的安装包（目录：%s）\n' "$dist_dir" >&2
  exit 1
fi

# 版本说明单独登记一次：它是版本级信息，同一版本发几个文件都只写一份。
# 接口地址从发布地址推出来（.../desktop-updates/publish → .../desktop-updates/notes）。
if [[ -n "$notes" && "$dry_run" != "1" ]]; then
  notes_payload=$(PRODUCT="$product" VERSION="$version" CHANNEL="$channel" NOTES="$notes" python3 - <<'PYNOTES'
import json, os
print(json.dumps({
    "product": os.environ["PRODUCT"],
    "version": os.environ["VERSION"],
    "channel": os.environ["CHANNEL"],
    "notes": os.environ["NOTES"][:8000],
}))
PYNOTES
)
  if ! curl --fail-with-body -sS -X POST "${RELEASE_ENDPOINT%/*}/notes" \
    -H 'Content-Type: application/json' \
    -H "X-Release-Token: ${RELEASE_TOKEN}" \
    --data "$notes_payload" >/dev/null; then
    printf '版本说明登记失败（安装包已发布，可稍后重跑本脚本补齐）\n' >&2
    exit 1
  fi
  printf '已登记更新日志（%d 字）\n' "${#notes}"
fi

printf '共发布 %d 个产物，版本 %s，渠道 %s\n' "$count" "$version" "$channel"
