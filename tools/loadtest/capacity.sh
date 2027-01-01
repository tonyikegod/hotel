#!/bin/bash
# One isolated capacity run. See docs/operational-proof.md. Never use a
# hotel's data or production host. Each run requires a new work directory
# containing the two binaries; existing results are never deleted.
# REAL/LIGHT/IDLE, DUR, CORES, ROOMS, VIEWS/BOOKINGS/SEARCHES, OPEN,
# MEMMAX (bytes or K/M/G), GOMEMLIMIT have their usual meanings.
set -euo pipefail
umask 077
die() { echo "capacity: $*" >&2; exit 1; }
L=$(realpath "${1:?usage: capacity.sh <fresh work dir with hms and hmsload>}")
[[ -d "$L" && -x "$L/hms" && -x "$L/hmsload" ]] || die "both binaries must exist and be executable"
[[ "$L" != / ]] || die "use a dedicated work directory"
for name in cloud hotels res; do
  [[ ! -e "$L/$name" && ! -L "$L/$name" ]] || die "$L/$name already exists; use a new directory"
done
REAL=${REAL:-200} LIGHT=${LIGHT:-0} IDLE=${IDLE:-0} DUR=${DUR:-10m} CORES=${CORES:-2} ROOMS=${ROOMS:-10}
OPEN=${OPEN:-1024}
for name in REAL LIGHT IDLE CORES ROOMS OPEN; do
  [[ ${!name} =~ ^(0|[1-9][0-9]{0,5})$ ]] || die "$name must be a bounded nonnegative integer"
done
(( CORES > 0 && ROOMS > 0 && OPEN > 0 )) || die "CORES, ROOMS and OPEN must be positive"
CONN=$((REAL + LIGHT))
(( CONN > 0 )) || die "at least one connected hotel is required"
VIEWS=${VIEWS:-$(python3 -c "print(max(20,$CONN/10))")}
BOOKINGS=${BOOKINGS:-$(python3 -c "print(max(1,$REAL/50))")}
SEARCHES=${SEARCHES:-20}
# No split into floating/overflowing or non-existent CPU numbers. Respect the
# runner's inherited affinity, which need not start at CPU 0.
read -r CLOUDCPUS LOADCPUS < <(python3 - "$CORES" <<'PY'
import os, sys
cpus = sorted(os.sched_getaffinity(0))
n = int(sys.argv[1])
if n > len(cpus):
    sys.exit("not enough CPUs in the process affinity")
print(",".join(map(str, cpus[:n])), ",".join(map(str, cpus[n:] or cpus[:n])))
PY
) || die "could not select CPUs"
MEMBYTES=""
if [[ -n "${MEMMAX:-}" ]]; then
  MEMBYTES=$(python3 - "$MEMMAX" <<'PY'
import re, sys
m = re.fullmatch(r"([1-9][0-9]*)([KMG]?)", sys.argv[1], re.I)
if not m:
    sys.exit("MEMMAX must be positive bytes or K/M/G")
n = int(m[1]) * {"": 1, "K": 1024, "M": 1024**2, "G": 1024**3}[m[2].upper()]
if not 0 < n < 2**63:
    sys.exit("MEMMAX out of range")
print(n)
PY
  ) || die "invalid MEMMAX"
fi
# Refuse rather than accidentally send test traffic to an existing listener.
python3 - <<'PY' || die "test ports 8090 and 18091 must be free"
import socket
for port in (8090, 18091):
    with socket.socket() as s:
        # A connection closed a moment ago holds the port for a minute; only
        # a program still listening is in the way.
        s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        s.bind(("127.0.0.1", port))
PY
ulimit -n "$(ulimit -Hn)"
mkdir "$L/res"
cd "$L"
CPID="" CG="" GATE=""
cleanup() {
  local rc=$?
  trap - EXIT
  if [[ -n "$CPID" ]]; then
    kill "$CPID" 2>/dev/null || true
    wait "$CPID" 2>/dev/null || true
  fi
  if [[ -n "$CG" ]]; then
    sudo -n rmdir "$CG" 2>/dev/null || echo "capacity: remove empty test cgroup $CG manually" >&2
  fi
  [[ -z "$GATE" ]] || rm -f -- "$GATE"
  exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
{
  echo "## $CONN connected requested ($REAL real, $LIGHT light), $IDLE registered only, $ROOMS rooms each"
  echo
  echo "Commit $(cat commit 2>/dev/null || echo unknown), $(uname -sr), $(awk -F: '/model name/{print $2; exit}' /proc/cpuinfo | xargs)"
  echo
  echo "Cloud CPUs $CLOUDCPUS; load CPUs $LOADCPUS; duration requested $DUR; open hotels $OPEN; open-file limit $(ulimit -n)."
  [[ -z "$MEMBYTES" ]] || echo "Requested cgroup limit: $MEMBYTES bytes, no swap."
} > res/summary.md
# The shell child waits before exec. Move it into its own fresh cgroup and
# verify the hard limits BEFORE hms starts and calculates its pool size.
if [[ -n "$MEMBYTES" ]]; then
  [[ -f /sys/fs/cgroup/cgroup.controllers ]] || die "cgroup v2 required"
  candidate="/sys/fs/cgroup/hms-capacity-$$-$RANDOM"
  sudo -n mkdir "$candidate" || die "cannot create isolated cgroup"
  CG="$candidate"
  sudo -n chmod 755 "$CG" # umask 077 above would keep us from reading it back (T243)
  printf '%s\n' "$MEMBYTES" | sudo -n tee "$CG/memory.max" >/dev/null
  printf '0\n' | sudo -n tee "$CG/memory.swap.max" >/dev/null
  [[ $(cat "$CG/memory.max") == "$MEMBYTES" && $(cat "$CG/memory.swap.max") == 0 ]] || die "memory/swap limit did not apply"
  GATE="$L/res/start-cloud"
fi
SECRET=$(python3 -c "import secrets;print(secrets.token_hex(32))")
# Start from a clean environment: never inherit live payment, messaging,
# email, proxy, database, or other credentials from the invoking shell.
(
  if [[ -n "$GATE" ]]; then
    while [[ ! -f "$GATE" ]]; do sleep 0.05; done
  fi
  exec env -i PATH="$PATH" HOME="$HOME" HMS_SECRET="$SECRET" \
    HMS_TERMII_URL=http://127.0.0.1:18091 HMS_TERMII_SENDER=fake HMS_TERMII_KEY=fake HMS_OTP_DAILY_CAP=1000000 \
    GOMAXPROCS="$CORES" GOMEMLIMIT="${GOMEMLIMIT:-}" HMS_OPEN_HOTELS="$OPEN" \
    taskset -c "$CLOUDCPUS" ./hms cloud -data "$L/cloud" -listen 127.0.0.1:8090 \
    -public-url http://127.0.0.1:8090 -trust-proxy -backup-dir off
) > res/cloud.log 2>&1 &
CPID=$!
if [[ -n "$CG" ]]; then
  printf '%s\n' "$CPID" | sudo -n tee "$CG/cgroup.procs" >/dev/null
  grep -qx "$CPID" "$CG/cgroup.procs" || die "platform process did not enter test cgroup"
  touch "$GATE"
fi
# Wait for an actual loopback listener, but never treat an exited child as
# readiness. Logs/results stay in the work directory even on failure.
ready=0
for ((i=0; i<120; i++)); do
  kill -0 "$CPID" 2>/dev/null || die "platform stopped during startup (see res/cloud.log)"
  if python3 -c 'import socket; s=socket.create_connection(("127.0.0.1",8090), .3); s.close()' 2>/dev/null; then ready=1; break; fi
  sleep 0.5
done
(( ready == 1 )) || die "platform was not ready within a minute"
set +e
env -i PATH="$PATH" HOME="$HOME" taskset -c "$LOADCPUS" ./hmsload -fake-sms -cloud http://127.0.0.1:8090 \
  -data "$L/hotels" -hotels "$CONN" -light "$LIGHT" -idle "$IDLE" -rooms "$ROOMS" -signups 8 \
  -duration "$DUR" -views "$VIEWS" -bookings "$BOOKINGS" -searches "$SEARCHES" -pid "$CPID" 2>&1 | tee res/run.txt
codes=("${PIPESTATUS[@]}")
set -e
OK=${codes[0]}
if (( codes[1] != 0 )); then OK=1; fi
{
  sed -n '/^## /,$p' res/run.txt | tail -n +2
  echo
  echo "Disk used by the platform: $(du -sh "$L/cloud" 2>/dev/null | cut -f1 || echo unknown)."
  echo "Database is locked: $(grep -c 'database is locked' res/cloud.log || true). Cloud error lines: $(grep -c 'level=ERROR\| ERROR ' res/cloud.log || true)."
  if (( OK != 0 )); then echo "**Load tool or log capture failed (exit $OK).**"; fi
} >> res/summary.md
# hmsload has printed its terminal table only after the entire timed run.
# It reports application-level errors separately; a completed run is not
# an integrity/latency acceptance verdict.
if ! grep -q '^| Request | Count | Median | 95% | 99% | Slowest |' res/run.txt; then
  echo "**Missing final measurement table.**" >> res/summary.md
  OK=1
fi
if [[ -n "$CG" ]]; then
  peak=$(cat "$CG/memory.peak") || { echo "**Cannot read cgroup peak.**" >> res/summary.md; OK=1; peak=0; }
  oom=$(awk '$1=="oom_kill"{print $2}' "$CG/memory.events")
  [[ "$oom" =~ ^[0-9]+$ ]] || { OK=1; oom=unknown; }
  echo "Memory peak: $((peak / 1048576)) MiB, page cache included; OOM kills: $oom." >> res/summary.md
  [[ "$oom" == 0 ]] || OK=1
fi
if ! kill -0 "$CPID" 2>/dev/null; then
  echo "**The platform stopped during the test.**" >> res/summary.md
  OK=1
fi
if (( OK == 0 )); then
  echo "Run finished. Review the reported errors, latency, memory and independent reconciliation before calling it a pass." >> res/summary.md
else
  echo "**Run failed; retained logs and partial results.**" >> res/summary.md
fi
cat res/summary.md
exit "$OK"
