#!/bin/bash
# Staging-only capacity test (T100). Starts its own isolated `hms cloud` on
# 127.0.0.1 with fake SMS, pinned to one core, and runs cmd/hmsload against
# it at each size in SIZES. It never talks to any other server: do not point
# it at production.
#
#   go build -o /tmp/lt/hms ./cmd/hms && go build -o /tmp/lt/hmsload ./cmd/hmsload
#   SIZES="100 500 1000" DUR=2m tools/loadtest/run.sh /tmp/lt
#
# Results: <dir>/res/summary.txt (p50/p95/p99, CPU, memory, open files,
# failed requests per size). Guest traffic grows with the hotels: page views
# max(20, hotels/10) per second, bookings max(1, hotels/200) per second.
# Hotels are reused between sizes, so run them smallest first.
set -u
L=${1:?usage: run.sh <work dir>}
mkdir -p "$L/res"
rm -rf "$L/cloud" "$L/hotels" "$L"/res/*
cd "$L"
HMS_SECRET=$(python3 -c "import secrets;print(secrets.token_hex(32))") \
HMS_TERMII_URL=http://127.0.0.1:18091 HMS_TERMII_SENDER=fake HMS_TERMII_KEY=fake HMS_OTP_DAILY_CAP=50000 GOMAXPROCS=1 \
  taskset -c 0 "$L/hms" cloud -data "$L/cloud" -listen 127.0.0.1:8090 -public-url http://127.0.0.1:8090 -trust-proxy > "$L/res/cloud.log" 2>&1 &
CPID=$!
trap 'kill $CPID 2>/dev/null' EXIT
sleep 2
for n in ${SIZES:-100 500 1000}; do
  views=$(python3 -c "print(max(20,$n/10))"); books=$(python3 -c "print(max(1,$n/200))")
  echo "=== $n hotels $(date +%T)" | tee -a "$L/res/summary.txt"
  taskset -c 1 "$L/hmsload" -fake-sms -cloud http://127.0.0.1:8090 -data "$L/hotels" -hotels "$n" \
    -duration "${DUR:-2m}" -views "$views" -bookings "$books" -pid $CPID > "$L/res/run-$n.txt" 2>&1
  tail -25 "$L/res/run-$n.txt" >> "$L/res/summary.txt"
  du -sh "$L/cloud" >> "$L/res/summary.txt"
  grep -c "database is locked" "$L/res/cloud.log" | sed 's/^/SQLite "database is locked" in the cloud log: /' >> "$L/res/summary.txt"
done
