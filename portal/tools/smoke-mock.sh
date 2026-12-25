#!/bin/sh
# Starts nasportal in mock mode (HTTPS :5001, HTTP :5000), checks the main
# endpoints with curl and measures the resident memory (RSS).
# Working files go to run/ inside the project.
set -eu
cd "$(dirname "$0")/.."
BIN=./build/nasportal
[ -x "$BIN" ] || { echo "run make first" >&2; exit 1; }
mkdir -p run
B=https://localhost:5001
JAR=run/smoke.jar
rm -f "$JAR"

$BIN --mock --state-dir run/mock-data > run/smoke-server.log 2>&1 &
PID=$!
trap 'kill $PID 2>/dev/null' EXIT
sleep 2

ok() { printf '  %-44s %s\n' "$1" "$2"; }
code() { curl -sk -o /dev/null -w '%{http_code}' "$@"; }

echo "Endpoints:"
ok "HTTP :5000 -> HTTPS redirect" "$(curl -s -o /dev/null -w '%{http_code} %{redirect_url}' http://localhost:5000/)"
ok "GET /api/system without login (401)" "$(code $B/api/system)"
ok "POST /api/login wrong password (401)" "$(code -H 'Content-Type: application/json' -d '{"username":"admin","password":"x"}' $B/api/login)"
ok "POST /api/login gast (401, wie falsch)" "$(code -H 'Content-Type: application/json' -d '{"username":"gast","password":"gast"}' $B/api/login)"
CSRF=$(curl -sk -c "$JAR" -H 'Content-Type: application/json' -d '{"username":"admin","password":"admin"}' $B/api/login |
  sed -n 's/.*"csrf":"\([^"]*\)".*/\1/p')
ok "POST /api/login admin (CSRF token)" "${CSRF:+received}"
ok "GET /api/system" "$(code -b "$JAR" $B/api/system)"
ok "GET /api/hardware" "$(code -b "$JAR" $B/api/hardware)"
ok "POST /api/hardware without CSRF (403)" "$(code -b "$JAR" -H 'Content-Type: application/json' -d '{"command":"beep"}' $B/api/hardware)"
ok "POST /api/hardware fan 45" "$(code -b "$JAR" -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' -d '{"command":"fan","value":45}' $B/api/hardware)"
ok "POST /api/hardware fan 5 (400)" "$(code -b "$JAR" -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' -d '{"command":"fan","value":5}' $B/api/hardware)"
for p in storage services containers vms updates apps shares snapshots network logs accounts tasks stacks jobs audit system/settings shares/manage \
         "history?metric=cpu,mem,net,disk,temp,fan,fs&range=24h" "history?metric=cpu&range=30d" "events?range=7d" system/info \
         meldungen meldungen/einstellungen katalog sicherung account/totp \
         updates/images energie netzwerk/einstellungen einrichtung; do
  ok "GET /api/$p" "$(code -b "$JAR" $B/api/$p)"
done
timeout 5 curl -skN -b "$JAR" $B/api/events > run/smoke-sse.txt 2>/dev/null || true
ok "SSE /api/events in 5 s" "$(grep -c '^event: sample' run/smoke-sse.txt) sample, $(grep -c '^event: hardware' run/smoke-sse.txt) hardware"

echo "Memory:"
ok "RSS idle" "$(awk '/VmRSS/{print $2" kB"}' /proc/$PID/status)"
for i in 1 2 3 4 5 6 7 8; do (timeout 10 curl -skN -b "$JAR" $B/api/events >/dev/null 2>&1 &); done
for r in $(seq 1 20); do
  pids=""
  for p in system storage services containers vms updates apps hardware; do
    curl -sk -b "$JAR" -o /dev/null $B/api/$p & pids="$pids $!"
  done
  curl -sk -H 'Accept-Encoding: gzip' -o /dev/null $B/ & pids="$pids $!"
  wait $pids   # not plain "wait": that would also wait for the server
done
ok "RSS after load (8 SSE + 180 requests)" "$(awk '/VmRSS/{print $2" kB"}' /proc/$PID/status)"
ok "peak RSS (VmHWM)" "$(awk '/VmHWM/{print $2" kB"}' /proc/$PID/status)"
