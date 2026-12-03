#!/usr/bin/env bash
set -euo pipefail

app_root=$(cd -- "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
namespace=(--net)
if (( EUID != 0 )); then
  namespace=(--user --map-root-user --net)
fi
test_dir=$(mktemp -d "${TMPDIR:-/tmp}/connect-hub-lan-share.XXXXXX")
trap 'rm -rf -- "$test_dir"' EXIT
cd "$app_root"
export GOWORK=off
go test -mod=readonly -c -o "$test_dir/relay.test" ./internal/relay/process
go build -mod=readonly -o "$test_dir/connect-hub-relay" ./cmd/app-relay

unshare "${namespace[@]}" bash -euo pipefail -s -- "$test_dir" "${1:-1}" <<'ISOLATED'
test_dir=$1
rounds=$2
join_net=$(readlink /proc/self/ns/net)
unshare --net sleep infinity &
share_pid=$!
cleanup() {
  kill "$share_pid" 2>/dev/null || true
  wait "$share_pid" 2>/dev/null || true
}
trap cleanup EXIT
for attempt in {1..50}; do
  share_net=$(readlink "/proc/$share_pid/ns/net")
  if [[ $share_net != "$join_net" ]]; then
    break
  fi
  sleep 0.02
done
if [[ $share_net == "$join_net" ]]; then
  printf 'Sharing network namespace did not start\n' >&2
  exit 1
fi

ip link add join0 type veth peer name share0 netns "$share_pid"
ip address add 10.75.0.2/24 dev join0
ip link set lo up
ip link set join0 up
nsenter --target "$share_pid" --net ip address add 10.75.0.1/24 dev share0
nsenter --target "$share_pid" --net ip link set lo up
nsenter --target "$share_pid" --net ip link set share0 up

export CONNECT_HUB_TEST_PEER_PID=$share_pid
export CONNECT_HUB_TEST_RELAY="$test_dir/connect-hub-relay"
"$test_dir/relay.test" -test.run '^TestLANShareNamespace$' -test.v -test.count "$rounds"
ISOLATED
