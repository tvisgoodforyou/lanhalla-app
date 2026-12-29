#!/bin/bash
# Uses the download for Linux the way an organiser does: linux/test.sh <file.tar.gz> [32]
# With 32 it tests the 32-bit program for a Raspberry Pi. On another processor,
# Linux then needs qemu-user-static.
# It needs curl and ss, and the ports 8420 and 8430 to 8433.
set -euo pipefail
work=$(mktemp -d)
tar -xzf "$1" -C "$work"
app=$work/lanhalla/lanhalla
home=$work/lanhalla
if [ -d "$home/program" ]; then home=$home/program/${2:-64}; fi
if [ "${2:-}" = 32 ]; then app=$home/lanhalla; fi
media=$home/spelbeeld/mediamtx
tunnel=$home/tunnel/cloudflared
data="$work/data with a space"
SERVER=
trap '[ -z "$SERVER" ] || kill -9 $SERVER 2>/dev/null || true; rm -rf "$work"' EXIT
fail() { echo "FAILED: $*" >&2; [ ! -f "$work/log" ] || cat "$work/log" >&2; exit 1; }
until_ok() { for _ in $(seq 300); do if "$@" >/dev/null 2>&1; then return; fi; sleep 0.1; done; fail "$*"; }
start() {
  # setsid: a group of its own, like a program that was started in a terminal
  setsid "$app" -no-browser -data "$data" > "$work/log" 2>&1 & SERVER=$!
  until_ok curl -sf http://127.0.0.1:8420/api/public
}
stopped() { ! kill -0 $SERVER 2>/dev/null; }
media_runs() { pgrep -f "$media " ; }
media_gone() { ! media_runs; }
tunnel_runs() { pgrep -f "$tunnel " ; }
tunnel_gone() { ! tunnel_runs; }

J='Content-Type: application/json'
admin() { curl -sf -b "$work/c" -H "$J" "$@"; }
login() { curl -sf -c "$work/c" -H "$J" -d '{"password":"only for this test"}' "http://localhost:8420/api/admin/$1" > /dev/null; }
cast_runs() { admin http://localhost:8420/api/admin/state | grep -q '"running":true'; }

# systemd knows who keeps the PC awake. A container does not have it.
awake() { [ ! -d /run/systemd/system ] || systemd-inhibit --list | grep -q 'Lanhalla.* idle .*block'; }
asleep() { [ ! -d /run/systemd/system ] || ! awake; }

start
awake || fail "the PC can go to sleep: $(systemd-inhibit --list)"
curl -sf http://localhost:8420/api/admin/status | grep -q '"passwordSet":false' || fail "there is a password already"
[ "$(stat -c %a "$data")" = 700 ] || fail "other users can open the data"
login password
echo "ok: it starts"

admin -X PUT -d '{"on":true}' http://localhost:8420/api/admin/cast > /dev/null
until_ok cast_runs
open=$(ss -Hltun | awk '{print $1, $5}' | grep -E ':843[0-3]$' | sort)
[ "$(grep -v ' 127.0.0.1:' <<< "$open" | grep -cv '^udp .*:8432$')" = 0 ] || fail "open to the network: $open"
grep -q '^udp .*:8432$' <<< "$open" || fail "the port for the pictures is closed: $open"
echo "ok: the game view runs, and only UDP 8432 is open for it"

admin -X PUT -d '{"name":"Test","lang":"nl","brand":"#112233","accent":"#FFD23F","plate":"none"}' http://localhost:8420/api/admin/org > /dev/null
admin -X PUT -d '{"name":"Test","from":"2030-01-01","to":"2030-01-02","place":""}' http://localhost:8420/api/admin/edition > /dev/null
admin -d '{}' http://localhost:8420/api/admin/setup-done > /dev/null
code=$(admin -d '{"name":"Test"}' http://localhost:8420/api/admin/players | sed 's/.*"code":"\([^"]*\)".*/\1/')
curl -sf -c "$work/p" -H "$J" -d "{\"code\":\"$code\"}" http://127.0.0.1:8420/api/login > /dev/null
curl -sf -b "$work/p" -o "$work/spelbeeld.exe" http://127.0.0.1:8420/api/cast/program
[ "$(head -c 2 "$work/spelbeeld.exe")" = MZ ] || fail "the program for players is not for Windows"
echo "ok: a player logs in and downloads the program for Windows"

admin -d '{}' http://localhost:8420/api/admin/quit > /dev/null
wait $SERVER || fail "it stopped with an error"
media_gone || fail "MediaMTX is still running"
until_ok asleep
echo "ok: Stop Lanhalla, and the PC can sleep again"

start; login login
until_ok cast_runs
kill -HUP $SERVER
wait $SERVER || fail "it stopped with an error"
media_gone || fail "MediaMTX is still running"
echo "ok: closing the terminal"

# Cloudflare may refuse an address, so only the program itself counts here.
start; login login
tunnel_gone || fail "cloudflared runs before anyone asked for it"
until_ok cast_runs
admin -X PUT -d '{"on":true}' http://localhost:8420/api/admin/outside/quick > /dev/null
until_ok tunnel_runs
kill -9 $SERVER
wait $SERVER 2>/dev/null || true
until_ok media_gone
until_ok tunnel_gone
until_ok asleep
echo "ok: MediaMTX and cloudflared also stop after a crash, and the PC can sleep again"

setsid "$app" -no-browser -data "$data" -reset-password > "$work/log" 2>&1 & SERVER=$!
until_ok curl -sf http://127.0.0.1:8420/api/public
curl -sf http://localhost:8420/api/admin/status | grep -q '"passwordSet":false' || fail "the password is still there"
kill -INT $SERVER
wait $SERVER || fail "it stopped with an error"
echo "ok: a new password, and Ctrl+C"

start; login password
until_ok cast_runs
admin -X DELETE -d '{"name":"Test"}' http://localhost:8420/api/admin/everything > /dev/null
empty() { curl -sf http://localhost:8420/api/admin/status | grep -q '"passwordSet":false'; }
until_ok empty
curl -sf http://localhost:8420/api/public | grep -q '"name":""' || fail "the organisation is still there"
[ ! -e "$data/cast.json" ] || fail "the settings of the game view are still there"
media_gone || fail "MediaMTX is still running"
kill -INT $SERVER
wait $SERVER || fail "it stopped with an error"
echo "ok: starting all over, in the same program"
