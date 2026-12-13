#!/usr/bin/env bash
# 清理 GitHub Actions 的缓存，默认只列出、不删除。
#
# 背景：actions/cache 的缓存按 ref 作用域（分支 / 标签各一份），tag 发布建的条目
# 永远不会被别的 tag 命中，只是占配额。仓库缓存上限 10GB，顶满后按 LRU 淘汰，
# 会把正在用的分支缓存挤掉——那等于把刚做好的构建缓存白送给一次随机删除。
#
#   bash scripts/prune-ci-caches.sh                 # 列出：总量 + 各组条目 + 建议删哪些
#   bash scripts/prune-ci-caches.sh --apply         # 真的删（保留最近 KEEP_TAGS 个标签）
#   KEEP_TAGS=1 bash scripts/prune-ci-caches.sh --apply
#
# 需要 `gh` 已登录且有 actions:write 权限。
set -euo pipefail

repo=${REPO:-ehZyiL/aTrustHub}
keep_tags=${KEEP_TAGS:-2}
apply=0
for arg in "$@"; do
  case "$arg" in
    --apply) apply=1 ;;
    -h|--help) sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) printf '未知参数：%s\n' "$arg" >&2; exit 2 ;;
  esac
done

command -v gh >/dev/null || { printf '需要 gh（GitHub CLI）\n' >&2; exit 2; }

tmp=$(mktemp)
trap 'rm -f -- "$tmp"' EXIT
gh api "repos/$repo/actions/caches?per_page=100" --paginate > "$tmp"

python3 - "$tmp" "$keep_tags" "$apply" "$repo" <<'PY'
import json, subprocess, sys
from collections import defaultdict

path, keep_tags, apply, repo = sys.argv[1], int(sys.argv[2]), sys.argv[3] == "1", sys.argv[4]
rows = json.load(open(path, encoding="utf-8")).get("actions_caches", [])
total = sum(c["size_in_bytes"] for c in rows)
print(f"缓存条目 {len(rows)} 个，合计 {total / 1073741824:.2f} GB（仓库上限 10 GB）")

by_ref = defaultdict(list)
for c in rows:
    by_ref[c["ref"]].append(c)

tags = sorted(
    {ref for ref in by_ref if "/tags/" in ref},
    key=lambda r: r.rsplit("/", 1)[-1],
    reverse=True,
)
keep = set(tags[:keep_tags])
doomed = []
for ref in tags:
    if ref in keep:
        continue
    doomed.extend(by_ref[ref])

for ref, items in sorted(by_ref.items()):
    size = sum(c["size_in_bytes"] for c in items) / 1048576
    mark = "保留" if ref not in tags or ref in keep else "删除"
    print(f"  {size:7.0f} MB  {len(items):2d} 条  [{mark}]  {ref}")

if not doomed:
    print("没有需要清理的标签缓存")
    raise SystemExit(0)

freed = sum(c["size_in_bytes"] for c in doomed) / 1048576
print(f"可释放 {freed:.0f} MB（{len(doomed)} 条，标签缓存只保留最近 {keep_tags} 个版本）")
if not apply:
    print("这是预览；确认后加 --apply 执行删除")
    raise SystemExit(0)

for c in doomed:
    subprocess.run(["gh", "api", "-X", "DELETE", f"repos/{repo}/actions/caches/{c['id']}"],
                   check=True, stdout=subprocess.DEVNULL)
print(f"已删除 {len(doomed)} 条")
PY
