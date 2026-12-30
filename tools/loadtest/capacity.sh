#!/bin/bash
# One capacity run at one size (T104), for a machine with nothing else on it:
# its own `hms cloud` on 127.0.0.1 with fake SMS, and cmd/hmsload beside it.
# Never production: hmsload signs up hotels.
#
#   capacity.sh <work dir with hms and hmsload>
#
# REAL    hotels running the real hotel-PC code      (default 200)
# LIGHT   connected hotels played by a light stand-in (default 0; light.go)
# IDLE    registered hotels that never connect        (default 0)
# DUR     how long to measure                         (default 10m)
# VIEWS, BOOKINGS, SEARCHES  per second, over all hotels
# OPEN    HMS_OPEN_HOTELS                            (default 1024, what a 2 GB VPS gets)
# ROOMS   rooms in each real or light hotel         (default 10)
# CORES   processor cores the platform may use        (default 2, as the VPS)
# MEMMAX  memory the platform may use, e.g. 2G: it runs in its own cgroup with
#         no swap, as on a 2 GB VPS, and is killed if it goes over (T167).
#         Needs cgroup v2 and sudo; without them the run says so and stops.
# GOMEMLIMIT  passed to the platform as is (Go's soft memory limit), to compare
#         runs with and without it.
set -u
L=$(realpath "${1:?usage: capacity.sh <work dir>}")
REAL=${REAL:-200} LIGHT=${LIGHT:-0} IDLE=${IDLE:-0} DUR=${DUR:-10m} CORES=${CORES:-2} ROOMS=${ROOMS:-10}
CONN=$((REAL + LIGHT))
VIEWS=${VIEWS:-$(python3 -c "print(max(20,$CONN/10))")} BOOKINGS=${BOOKINGS:-$(python3 -c "print(max(1,$REAL/50))")} SEARCHES=${SEARCHES:-20}
ulimit -n "$(ulimit -Hn)"
rm -rf "$L/cloud" "$L/hotels" "$L/res"; mkdir -p "$L/res"; cd "$L" || exit 1
ALL=$(nproc); LOADCPUS=$([ "$ALL" -gt "$CORES" ] && echo "$CORES-$((ALL - 1))" || echo "0-$((ALL - 1))")
HMS_SECRET=$(python3 -c "import secrets;print(secrets.token_hex(32))") \
HMS_TERMII_URL=http://127.0.0.1:18091 HMS_TERMII_SENDER=fake HMS_TERMII_KEY=fake HMS_OTP_DAILY_CAP=1000000 GOMAXPROCS=$CORES HMS_OPEN_HOTELS=${OPEN:-1024} \
  taskset -c "0-$((CORES - 1))" ./hms cloud -data "$L/cloud" -listen 127.0.0.1:8090 -public-url http://127.0.0.1:8090 -trust-proxy -backup-dir off > res/cloud.log 2>&1 &
CPID=$!
trap 'kill $CPID 2>/dev/null' EXIT
CG=""
if [ -n "${MEMMAX:-}" ]; then
  CG=/sys/fs/cgroup/hms-capacity
  if ! { sudo mkdir -p $CG && echo "$MEMMAX" | sudo tee $CG/memory.max >/dev/null && echo 0 | sudo tee $CG/memory.swap.max >/dev/null && echo $CPID | sudo tee $CG/cgroup.procs >/dev/null; }; then
    echo "Could not hold the platform to $MEMMAX (cgroup v2 and sudo needed)." | tee res/summary.md
    exit 1
  fi
fi
sleep 3
{
  echo "## $CONN hotels connected ($REAL real, $LIGHT light), $IDLE more registered, $ROOMS rooms each"
  echo
  echo "Commit $(cat commit 2>/dev/null || echo unknown), $(uname -sr), $(awk -F: '/model name/{print $2; exit}' /proc/cpuinfo | xargs)"
  echo
  echo "$(nproc) cores, $(free -g | awk '/Mem/{print $2}') GB; platform on $CORES cores${MEMMAX:+, held to $MEMMAX of memory with no swap}${GOMEMLIMIT:+, GOMEMLIMIT=$GOMEMLIMIT}; kept open at most about ${OPEN:-1024} hotels; open-file limit $(ulimit -n)"
} > res/summary.md
taskset -c "$LOADCPUS" ./hmsload -fake-sms -cloud http://127.0.0.1:8090 -data "$L/hotels" -hotels "$CONN" -light "$LIGHT" -idle "$IDLE" -rooms "$ROOMS" -signups 8 \
  -duration "$DUR" -views "$VIEWS" -bookings "$BOOKINGS" -searches "$SEARCHES" -pid $CPID 2>&1 | tee res/run.txt
OK=${PIPESTATUS[0]}
{
  sed -n '/^## /,$p' res/run.txt | tail -n +2
  echo
  echo "Disk used by the platform: $(du -sh "$L/cloud" | cut -f1). \"database is locked\" in its log: $(grep -c 'database is locked' res/cloud.log). Errors in its log: $(grep -c 'level=ERROR\| ERROR ' res/cloud.log)."
  grep 'level=ERROR\| ERROR ' res/cloud.log | sed 's/^[^ ]* [^ ]* //; s/lt[0-9]*/ltNNNN/g; s/tenant=[0-9]*/tenant=N/g; s/[0-9]\{3,\}/N/g' | sort | uniq -c | sort -rn | head -8 | sed 's/^/    /'
  [ "$OK" = 0 ] || { echo; echo "**The load tool stopped early:**"; tail -3 res/run.txt; }
} >> res/summary.md
if [ -n "$CG" ]; then
  # The kernel's own count: the most the platform's memory reached, page
  # cache included, and whether it was killed for going over.
  echo >> res/summary.md
  echo "Memory held to $MEMMAX: most used $(( $(cat $CG/memory.peak 2>/dev/null || echo 0) / 1048576 )) MB (page cache included); killed for memory $(awk '/oom_kill /{print $2}' $CG/memory.events) times." >> res/summary.md
fi
kill -0 $CPID 2>/dev/null || echo "**The platform stopped during the test.**" >> res/summary.md
cat res/summary.md
exit "$OK"
