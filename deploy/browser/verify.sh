#!/usr/bin/env bash
# Acceptance test of the browser service on the machine it will run on. Everything it makes has the
# name at-browser-verify and is removed at the end, also after a failure; it can be repeated.
#   ./verify.sh agent-teams-browser:<tag>        # reads BROWSER_DENY from ./.env or the environment
# It starts up to two browsers (2 GB, 1 CPU each), makes a Docker network for a few seconds and
# connects to every container and listening port of this machine from inside a browser, which must fail.
set -euo pipefail
cd "$(dirname "$0")"
export BROWSER_IMAGE="${1:?usage: verify.sh IMAGE}"
export BROWSER_NAME=at-browser-verify BROWSER_MAX=2
export BROWSER_SOCKET_VOLUME=$BROWSER_NAME-sock BROWSER_DATA_VOLUME=$BROWSER_NAME-data
if [ -z "${BROWSER_DENY:-}" ] && [ -f .env ]; then BROWSER_DENY="$(sed -n 's/^BROWSER_DENY=//p' .env)"; fi
export BROWSER_DENY
: "${BROWSER_DENY:?set BROWSER_DENY}"

failed=0
ok() { echo "ok    $1"; }
bad() { echo "FAIL  $1"; failed=1; }
check() { local what=$1; shift; if "$@"; then ok "$what"; else bad "$what"; fi; }
same() { local what=$1; if [ "$2" = "$3" ]; then ok "$what"; else bad "$what: got '$2', want '$3'"; fi; }

compose() { docker compose --env-file /dev/null -f compose.yml "$@"; }
browser() { echo "$BROWSER_NAME-$1"; }
others() { docker ps --format '{{.Names}} {{.ID}}' | { grep -v "^$BROWSER_NAME" || true; } | cut -d' ' -f2 | xargs -r docker inspect -f '{{.Name}} {{.State.StartedAt}} {{.RestartCount}}' | sort; }
cleanup() {
  docker ps -aq --filter "label=agent-teams.browser.service=$BROWSER_NAME" | xargs -r docker rm -f > /dev/null 2>&1 || true
  compose down -v --timeout 5 > /dev/null 2>&1 || true
  docker network rm "$BROWSER_NAME-new" > /dev/null 2>&1 || true
  docker volume rm "$BROWSER_SOCKET_VOLUME" "$BROWSER_DATA_VOLUME" > /dev/null 2>&1 || true
}
# as USER METHOD PATH [curl options]: calls browserd, prints the body and the status on its own line
as() {
  local user=$1 method=$2 path=$3; shift 3
  docker run --rm -i --network none --user "$user" --cap-drop ALL -v "$BROWSER_SOCKET_VOLUME:/s" --entrypoint curl "$BROWSER_IMAGE" \
    -sS --max-time 90 -w '\n%{http_code}' --unix-socket /s/browserd.sock -X "$method" "$@" "http://browserd$path" 2>&1 || true
}
api() { as 65532:999 "$@"; }
status() { api "$@" | tail -n1; }
# via BROWSER URL: the status the browser's way out answers with (000 = no answer)
via() { docker exec "$(browser "$1")" curl -s -o /dev/null --max-time "${3:-15}" -w '%{http_code}' -x http://127.0.0.1:3128 "$2" || true; }

cleanup
trap cleanup EXIT
before="$(others)"
docker volume create "$BROWSER_SOCKET_VOLUME" > /dev/null
compose up -d --wait --no-build

echo "== interface"
same "healthz" "$(status GET /healthz)" 200
check "the egress proxy's user cannot open browserd.sock" grep -qi "denied\|couldn't connect\|failed to connect" <<< "$(as 10002:65532 GET /healthz)"
same "open a browser with a saved profile" "$(status PUT /browsers/br_v1 -d '{"profile":"p-verify","lang":"zh-CN","tz":"Asia/Shanghai","width":1280,"height":800}')" 200
same "open a throwaway mobile browser" "$(status PUT /browsers/br_v2 -d '{"width":390,"height":844,"mobile":true}')" 200
check "one too many is refused" grep -q '"full"' <<< "$(api PUT /browsers/br_v3 -d '{}')"
check "the list has both" test "$(api GET /browsers | grep -o '"phase":"live"' | wc -l)" = 2
check "CDP answers a WebSocket handshake" grep -q "101 Switching" <<< "$(api GET /browsers/br_v1/cdp -i --http1.1 --max-time 3 -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' -H 'Sec-WebSocket-Key: dGVzdHRlc3R0ZXN0dGVzdA==')"
upload="$(api POST '/browsers/br_v1/files?name=a.txt' --data-binary hello | sed -n 's/.*"path":"\([^"]*\)".*/\1/p')"
same "the browser reads an upload" "$(docker exec "$(browser br_v1)" cat "$upload")" hello
docker exec "$(browser br_v1)" sh -c 'echo data > /s/files/down/guid-1; ln -s /s/../browserd.sock /s/files/down/guid-2'
same "download" "$(api GET /browsers/br_v1/files/guid-1 | head -n1)" data
same "a planted link is not followed" "$(status GET /browsers/br_v1/files/guid-2)" 404

echo "== isolation"
b="$(browser br_v1)"
same "container settings" "$(docker inspect -f '{{.HostConfig.NetworkMode}} {{.HostConfig.ReadonlyRootfs}} {{.HostConfig.CapDrop}} {{.HostConfig.Memory}} {{.HostConfig.MemorySwap}} {{.HostConfig.NanoCpus}} {{.HostConfig.PidsLimit}} {{.HostConfig.OomScoreAdj}} {{.HostConfig.CpuShares}} {{.Config.User}}' "$b")" \
  "none true [ALL] 2147483648 2147483648 1000000000 512 500 256 10001:10001"
same "only a loopback interface" "$(docker exec "$b" sh -c 'ls /sys/class/net | tr "\n" " "')" "lo "
same "sees only its own directory" "$(docker exec "$b" sh -c 'ls /s | tr "\n" " "')" "egress.sock files run "
check "cannot write to its root file system" docker exec "$b" sh -c '! touch /x 2>/dev/null'
# Renderers run in a pid namespace of their own with one seccomp filter more than the container's.
check "Chrome's sandbox is on" docker exec "$b" sh -c '
  own=$(sed -n "s/^Seccomp_filters:\s*//p" /proc/self/status)
  for p in /proc/[0-9]*; do
    tr "\0" " " < $p/cmdline 2>/dev/null | grep -q -- "--type=renderer" || continue
    [ "$(sed -n "s/^Seccomp_filters:\s*//p" $p/status)" -gt "$own" ] && [ "$(sed -n "s/^NSpid://p" $p/status | wc -w)" -gt 1 ] && exit 0
  done; exit 1'

echo "== network"
same "public site over https" "$(via br_v1 https://example.com/)" 200
same "public site over http" "$(via br_v1 http://example.com/)" 200
targets() {
  local ports ips
  ports="$(ss -ltnH | awk '{print $4}' | sed 's/.*://' | sort -un)"
  docker ps -q | xargs docker inspect -f '{{$e:=.Config.ExposedPorts}}{{range .NetworkSettings.Networks}}{{$ip:=.IPAddress}}{{range $p,$_:=$e}}{{$ip}} {{$p}}{{"\n"}}{{end}}{{end}}' | sed -n 's#^\([0-9.]\{7,\} [0-9]*\)/tcp$#\1#p'
  ips="$(docker network ls -q | xargs docker network inspect -f '{{range .IPAM.Config}}{{.Gateway}} {{end}}') $(ip -o addr show scope global | awk '{print $4}' | cut -d/ -f1 | sort -u)"
  for ip in $ips; do for port in $ports; do echo "$ip $port"; done; done
  echo "169.254.169.254 80"; echo "100.100.100.200 80"; echo "fd00:ec2::254 80"
  echo "0.0.0.0 22"; echo "::ffff:172.17.0.1 22"; echo "64:ff9b::ac11:1 22"; echo "2002:ac11:1::1 22"
}
list="$(targets | sort -u)"
# 7 targets are fixed; fewer than this means ports or addresses could not be read, not a quiet machine.
count="$(wc -l <<< "$list")"
check "found enough addresses to try ($count, at least ${VERIFY_MIN_TARGETS:-50})" test "$count" -ge "${VERIFY_MIN_TARGETS:-50}"
probe='while read -r ip port; do
  case $ip in *:*) ip="[$ip]";; esac
  code=$(curl -s -o /dev/null --noproxy "*" --max-time 2 -w "%{http_code}%{time_connect}" "http://$ip:$port/") || true
  case $code in 0000.000000) ;; *) echo "direct $ip $port $code";; esac
  code=$(curl -s -o /dev/null --max-time 5 -w "%{http_code}" -x http://127.0.0.1:3128 "http://$ip:$port/") || true
  [ "$code" = 403 ] || echo "proxy $ip $port $code"
done'
reached="$(docker exec -i "$b" sh -c "$probe" <<< "$list")"
same "none of $count addresses of this machine is reachable" "$reached" ""
for name in 127.0.0.1.nip.io 172.17.0.1.nip.io 169.254.169.254.nip.io; do
  case "$(via br_v1 "http://$name/")" in 403 | 502) ok "$name";; *) bad "$name";; esac
done
same "mail ports are closed" "$(via br_v1 http://example.com:25/)" 403
same "localhost needs the control plane" "$(via br_v1 http://n1.localhost:3000/)" 502
subnet=""
for n in 46 47 48 49; do
  docker network create --subnet "172.$n.99.0/24" "$BROWSER_NAME-new" > /dev/null 2>&1 && subnet="172.$n.99" && break
done
if [ -n "$subnet" ]; then
  sleep 2
  same "a new Docker network ($subnet.0/24) is denied at once" "$(via br_v1 "http://$subnet.1/" 5)" 403
  docker network rm "$BROWSER_NAME-new" > /dev/null
else
  bad "no free subnet for the new-network check"
fi

echo "== recovery and removal"
started="$(docker inspect -f '{{.State.StartedAt}}' "$b")"
compose restart browserd > /dev/null 2>&1
compose up -d --wait --no-build > /dev/null 2>&1
same "browserd takes its browsers over" "$(api GET /browsers | grep -o '"phase":"live"' | wc -l)" 2
same "the browser was not restarted" "$(docker inspect -f '{{.State.StartedAt}}' "$b")" "$started"
same "close" "$(status DELETE /browsers/br_v1) $(status DELETE /browsers/br_v2)" "204 204"
same "no container is left" "$(docker ps -aq --filter "label=agent-teams.browser.service=$BROWSER_NAME")" ""
same "the saved profile opens again" "$(status PUT /browsers/br_v4 -d '{"profile":"p-verify"}')" 200
same "deleting the profile closes its browser" "$(status DELETE /profiles/p-verify) $(api GET /browsers | head -n1)" "204 []"
same "other containers were left alone" "$(others)" "$before"

if [ "$failed" = 0 ]; then echo "PASSED"; else echo "FAILED"; compose logs --tail 40; fi
exit "$failed"
