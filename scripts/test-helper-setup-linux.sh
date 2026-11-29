#!/usr/bin/env bash
set -euo pipefail

# Exercise the real maintenance scripts inside a disposable chroot. systemctl
# and the helper are fixtures: no host systemd, network or installation changes.
app_root=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)
test_root=$(mktemp -d "${TMPDIR:-/tmp}/easyconnect-helper-setup.XXXXXXXX")
trap 'rm -rf -- "$test_root"' EXIT
mkdir -p "$test_root"/{usr/bin,usr/local/libexec,etc/systemd/system,run,dev}
mkdir -p "$test_root/bundle/core"
ln -s usr/bin "$test_root/bin"
printf 'root:x:0:0:root:/root:/bin/bash\ndesktop:x:1000:1000:Desktop:/home/desktop:/bin/bash\n' > "$test_root/etc/passwd"
printf 'root:x:0:\ndesktop:x:1000:\n' > "$test_root/etc/group"
printf 'passwd: files\ngroup: files\n' > "$test_root/etc/nsswitch.conf"
for tool in bash dirname install getent stat flock mktemp rm mv cat mkdir chmod ln; do
  tool_path=$(command -v "$tool")
  cp -L "$tool_path" "$test_root/usr/bin/$tool"
  while read -r library; do
    # cp --parents 会照抄父目录的模式，而 /usr/lib64 这类目录是 0555：
    # 之后的拷贝和 trap 里的 rm 都会失败。这里自己建目录、用默认权限。
    mkdir -p "$test_root$(dirname "$library")"
    cp -L "$library" "$test_root$library"
  done < <(ldd "$tool_path" | awk '/=> \// {print $3} /^[[:space:]]*\// {print $1}')
done
mv "$test_root/usr/bin/rm" "$test_root/usr/bin/rm.real"
cat > "$test_root/usr/bin/rm" <<'MOCK'
#!/bin/bash
# 删除 control.sock 的那一刻，套接字单元必须已经停下，否则新的监听节点会被
# 直接抹掉（enable --now 对 active 单元是空操作）。
for argument in "$@"; do
  if [[ $argument == */control.sock ]]; then
    if [[ -f /sockactive ]]; then
      printf 'rm-socket active\n' >> /rmlog
    else
      printf 'rm-socket inactive\n' >> /rmlog
    fi
  fi
done
exec /usr/bin/rm.real "$@"
MOCK
chmod +x "$test_root/usr/bin/rm"
cp "$app_root/packaging/linux/"{install-capture-helper.sh,uninstall-capture-helper.sh,connect-hub-capture@.service,connect-hub-capture@.socket} "$test_root/bundle/"
for tool in ip nft busctl systemd-run; do
  printf '#!/bin/bash\nexit 0\n' > "$test_root/usr/bin/$tool"
  chmod +x "$test_root/usr/bin/$tool"
done
cat > "$test_root/usr/bin/systemctl" <<'MOCK'
#!/bin/bash
set -euo pipefail
printf '%s\n' "$*" >> /calls
case "$1" in
  list-units) cat /running ;;
  list-unit-files) cat /enabled ;;
  is-active)
    for argument in "$@"; do unit_arg=$argument; done
    if [[ ${unit_arg:-} == *.socket ]]; then [[ -f /sockactive ]]; else [[ -f /active ]]; fi
    ;;
  is-enabled)
    while IFS= read -r line; do
      if [[ ${line%% *} == "${2:-}" ]]; then
        printf 'enabled\n'
        exit 0
      fi
    done < /enabled
    printf 'disabled\n'
    exit 1
    ;;
  stop)
    for argument in "$@"; do unit_arg=$argument; done
    if [[ ${unit_arg:-} == *.socket ]]; then
      rm -f /sockactive
      # RemoveOnStop=yes：套接字单元停下时节点就没了。这里用真实 rm，
      # 免得测试自己的记录包装把 systemd 的动作当成安装脚本的动作。
      /usr/bin/rm.real -f /run/connect-hub-capture-1000/control.sock
    else
      rm -f /active
    fi
    ;;
  enable)
    for argument in "$@"; do unit_arg=$argument; done
    if [[ ${unit_arg:-} == *.socket ]]; then
      : > /sockactive
      # 单元被（重新）启用时 systemd 会重新创建监听节点。
      if [[ -d /run/connect-hub-capture-1000 ]]; then : > /run/connect-hub-capture-1000/control.sock; fi
    else
      : > /active
    fi
    ;;
  disable)
    if [[ ${KEEP_ENABLED:-0} == 1 ]]; then exit 0; fi
    shift
    lines=()
    while IFS= read -r line; do lines+=("$line"); done < /enabled
    : > /enabled
    for line in "${lines[@]}"; do
      if [[ -z $line ]]; then continue; fi
      drop=0
      for target in "$@"; do
        if [[ ${line%% *} == "$target" ]]; then drop=1; fi
      done
      if [[ $drop == 0 ]]; then printf '%s\n' "$line" >> /enabled; fi
    done
    ;;
  daemon-reload|reset-failed) ;;
  *) exit 99 ;;
esac
MOCK
chmod +x "$test_root/usr/bin/systemctl"
cat > "$test_root/bundle/core/connect-hub-capture" <<'MOCK'
#!/bin/bash
if [[ ${1:-} == --protocol-version ]]; then
  printf '%s\n' "${CANDIDATE_PROTOCOL:-11}"
  exit 0
fi
printf 'new-helper %s\n' "$*" >> /calls
MOCK
chmod +x "$test_root/bundle/core/connect-hub-capture"
cat > "$test_root/check.sh" <<'CHECK'
#!/bin/bash
set -euo pipefail
[[ ${EASYCONNECT_SETUP_SANDBOX:-} == 1 && -f /.setup-sandbox ]] || exit 99
unit=connect-hub-capture@1000.service
socket_unit=connect-hub-capture@1000.socket
helper=/usr/local/libexec/connect-hub-capture
template=/etc/systemd/system/connect-hub-capture@.service
socket_template=/etc/systemd/system/connect-hub-capture@.socket
reset_case() {
  rm -rf -- /usr/local/libexec /etc/systemd/system /run/connect-hub-capture /run/easyconnect-hub-capture
  mkdir -p /usr/local/libexec /etc/systemd/system
  rm -f /active /sockactive
  rm -f /rmlog
  : > /calls
  : > /running
  : > /enabled
}
old_helper() {
  cat > "$helper" <<'OLD'
#!/bin/bash
printf 'old-helper %s\n' "$*" >> /calls
[[ ${RECOVER_FAIL:-0} == 0 ]]
OLD
  chmod +x "$helper"
}
expect_failure() {
  local expected=$1
  shift
  local actual=0
  "$@" >/result 2>&1 || actual=$?
  [[ $actual == "$expected" ]] || { cat /result; printf 'Expected exit %s, got %s\n' "$expected" "$actual"; exit 1; }
}
passed() { printf 'PASS %s\n' "$1"; }

reset_case
bash /bundle/install-capture-helper.sh --uid 1000 >/result
[[ -x $helper && -f $template && -f $socket_template && -f /sockactive ]]
[[ ! -e /active ]]
[[ $(cat "$helper") == "$(cat /bundle/core/connect-hub-capture)" ]]
calls=$(cat /calls)
[[ $calls == *"enable --now $socket_unit"* ]]
# 只有套接字单元被启用：服务由它按需拉起，不能再开机常驻。
[[ $calls != *"enable --now $unit"* ]]
passed 'fresh install enables the socket unit only'

reset_case
old_helper
: > /active
printf 'connect-hub-capture@1000.service enabled\n' > /enabled
mkdir -p /run/connect-hub-capture-1000
: > /run/connect-hub-capture-1000/control.sock
bash /bundle/install-capture-helper.sh --uid 1000 >/result
calls=$(cat /calls)
[[ $calls == *"stop $unit"*"old-helper --uid=1000 --recover"*"disable $unit"* ]]
# 迁移后旧服务不得再开机启用，套接字单元接管并重新建立节点。
[[ -z $(cat /enabled) ]]
[[ -e /run/connect-hub-capture-1000/control.sock ]]
[[ $(cat "$helper") == "$(cat /bundle/core/connect-hub-capture)" ]]
passed 'upgrade stops the resident service and hands lifetime to the socket'

reset_case
old_helper
expected=$(cat "$helper")
export RECOVER_FAIL=1
expect_failure 1 bash /bundle/install-capture-helper.sh --uid 1000
unset RECOVER_FAIL
[[ $(cat "$helper") == "$expected" && ! -e $template && ! -e /active && ! -e /sockactive ]]
passed 'failed recovery preserves old executable and stops installation'

reset_case
old_helper
expected=$(cat "$helper")
printf 'connect-hub-capture@2000.service loaded active running\n' > /running
expect_failure 1 bash /bundle/install-capture-helper.sh --uid 1000
[[ $(cat "$helper") == "$expected" && ! -e $template ]]
[[ $(cat /calls) != *"old-helper"* ]]
passed 'another user prevents shared upgrade'

# 迁移后每个已安装用户都长期持有一个 active 的 socket 单元；只凭它阻塞升级
# 会让多用户机器永远无法更新，所以这里必须放行。
reset_case
old_helper
printf 'connect-hub-capture@2000.socket loaded active listening\n' > /running
bash /bundle/install-capture-helper.sh --uid 1000 >/result
[[ $(cat "$helper") == "$(cat /bundle/core/connect-hub-capture)" ]]
[[ $(cat /calls) == *"enable --now $socket_unit"* ]]
passed 'another user socket does not block an upgrade'

# 已经有 socket 激活安装在跑时再升级：必须先停掉监听单元，否则删节点之后
# enable --now 对 active 单元是空操作，套接字就永久丢失了。
reset_case
: > /sockactive
mkdir -p /run/connect-hub-capture-1000
: > /run/connect-hub-capture-1000/control.sock
bash /bundle/install-capture-helper.sh --uid 1000 >/result
calls=$(cat /calls)
stop_line=0
enable_line=0
lineno=0
while IFS= read -r line; do
  lineno=$((lineno + 1))
  if [[ $line == "stop $socket_unit" ]]; then stop_line=$lineno; fi
  if [[ $line == "enable --now $socket_unit" ]]; then enable_line=$lineno; fi
done < /calls
[[ -n $stop_line && -n $enable_line && $stop_line -lt $enable_line ]]
# 关键不变量：删节点时监听单元必须已经停下。
[[ $(cat /rmlog) == *"rm-socket inactive"* ]]
[[ -e /run/connect-hub-capture-1000/control.sock ]]
passed 'upgrade over a listening socket stops it before replacing the node'

# disable 没生效时必须中止迁移，不能留下开机常驻的旧服务。
reset_case
old_helper
printf 'connect-hub-capture@1000.service enabled\n' > /enabled
export KEEP_ENABLED=1
expect_failure 1 bash /bundle/install-capture-helper.sh --uid 1000
unset KEEP_ENABLED
[[ $(cat /calls) != *"enable --now $socket_unit"* ]]
passed 'a still-enabled legacy unit aborts the migration'

reset_case
old_helper
expected=$(cat "$helper")
: > /active
export CANDIDATE_PROTOCOL=8
expect_failure 1 bash /bundle/install-capture-helper.sh --uid 1000
unset CANDIDATE_PROTOCOL
[[ $(cat "$helper") == "$expected" && -f /active && ! -s /calls ]]
passed 'old candidate protocol is refused before stopping existing service'

# 旧的（改名前的）助手必须先被撤掉，否则两个特权服务会抢同一套网络规则。
reset_case
legacy=/usr/local/libexec/easyconnect-hub-capture
legacy_template=/etc/systemd/system/easyconnect-hub-capture@.service
cat > "$legacy" <<'OLD'
#!/bin/bash
printf 'legacy-helper %s\n' "$*" >> /calls
OLD
chmod +x "$legacy"
: > "$legacy_template"
: > /active
bash /bundle/install-capture-helper.sh --uid 1000 >/result
calls=$(cat /calls)
[[ ! -e $legacy && ! -e $legacy_template ]]
[[ -x $helper && -f $template && -f /sockactive ]]
[[ $calls == *"legacy-helper --uid=1000 --recover"* ]]
[[ $calls == *"enable --now $socket_unit"* ]]
passed 'upgrade removes the pre-rename helper before installing the new one'

reset_case
old_helper
: > "$template"
printf 'connect-hub-capture@2000.service enabled\n' > /enabled
bash /bundle/uninstall-capture-helper.sh --uid 1000 >/result
[[ -x $helper && -f $template ]]
calls=$(cat /calls)
[[ $calls == *"stop $socket_unit"*"old-helper --uid=1000 --recover"*"disable $socket_unit $unit"* ]]
passed 'uninstall preserves another installed user'

reset_case
old_helper
: > "$template"
printf 'connect-hub-capture@2000.socket enabled\n' > /enabled
bash /bundle/uninstall-capture-helper.sh --uid 1000 >/result
[[ -x $helper && -f $template ]]
passed 'uninstall preserves another user that only has a socket'

reset_case
old_helper
: > "$template"
: > "$socket_template"
bash /bundle/uninstall-capture-helper.sh --uid 1000 >/result
[[ ! -e $helper && ! -e $template && ! -e $socket_template ]]
[[ $(cat /calls) == *"stop $socket_unit"*"old-helper --uid=1000 --recover"*"disable $socket_unit $unit"*"daemon-reload"* ]]
passed 'last-user uninstall recovers before removal'

reset_case
old_helper
: > "$template"
export RECOVER_FAIL=1
expect_failure 1 bash /bundle/uninstall-capture-helper.sh --uid 1000
unset RECOVER_FAIL
[[ -x $helper && -f $template ]]
[[ $(cat /calls) != *"disable $unit"* ]]
passed 'failed uninstall recovery preserves files and enabled state'

reset_case
mkdir -m 0755 /run/connect-hub-capture
exec {held_lock}>/run/connect-hub-capture/installer.lock
flock -n "$held_lock"
expect_failure 75 bash /bundle/install-capture-helper.sh --uid 1000
expect_failure 75 bash /bundle/uninstall-capture-helper.sh --uid 1000
exec {held_lock}>&-
[[ ! -e $helper && ! -s /calls ]]
passed 'concurrent maintenance is rejected'

reset_case
mkdir -m 0755 /run/connect-hub-capture
ln -s /calls /run/connect-hub-capture/installer.lock
expect_failure 1 bash /bundle/install-capture-helper.sh --uid 1000
expect_failure 1 bash /bundle/uninstall-capture-helper.sh --uid 1000
[[ ! -s /calls ]]
passed 'symlink lock is rejected'
CHECK
: > "$test_root/.setup-sandbox"
export EASYCONNECT_SETUP_SANDBOX=1
unshare --user --map-root-user chroot "$test_root" /bin/bash /check.sh
