#!/bin/bash
# Troubles for a long test (T243): beside capacity.sh, in turn for ever,
#   - every hotel loses its line for 90 s and comes back in the same moment;
#   - a backup of everything while hotels work;
#   - forty people read a page at 300 bytes a second;
#   - nothing for a while, then all of it at once.
# Writes what it did, and the platform's memory and open files, to OUT.
# Test machines only: it stops for a moment every hmsload of this user.
#
#   tools/loadtest/faults.sh <work dir of capacity.sh> [seconds between troubles]
set -euo pipefail
die() { echo "faults: $*" >&2; exit 1; }
L=$(realpath "${1:?usage: faults.sh <work dir of capacity.sh> [seconds]}")
GAP=${2:-900} AWAY=${AWAY:-90}
[[ "$GAP" =~ ^[1-9][0-9]{0,4}$ && "$AWAY" =~ ^[1-9][0-9]{0,3}$ ]] || die "seconds must be a whole number"
[[ -x "$L/hms" && -d "$L/cloud" && -d "$L/res" ]] || die "$L is not the work folder of a running capacity.sh"
OUT="$L/res/faults.csv"
find_one() { # the program started from this work folder, and no other
  for p in $(pgrep -u "$(id -u)" -x "$1" || true); do
    [[ "$(readlink "/proc/$p/exe")" == "$L/$1" ]] && { echo "$p"; return; }
  done
}
CLOUD=$(find_one hms) LOAD=$(find_one hmsload)
[[ -n "$CLOUD" && -n "$LOAD" ]] || die "the platform and the load must both be running"
trap 'kill -CONT "$LOAD" 2>/dev/null || true' EXIT
note() {
  echo "$(date -u +%FT%TZ),$1,$(awk '/VmRSS/{print $2}' "/proc/$CLOUD/status"),$(ls "/proc/$CLOUD/fd" | wc -l)" >> "$OUT"
}
echo "at,what,rss_kb,open_files" > "$OUT"
away() { note "line lost"; kill -STOP "$LOAD"; sleep "$AWAY"; kill -CONT "$LOAD"; note "everybody back"; sleep 10; note "10 s later"; }
backup() { # as the nightly one: a whole copy of each database while it is used
  note "backup begins"
  rm -rf "$L/faults-backup"; mkdir "$L/faults-backup"
  python3 - "$L/cloud" "$L/faults-backup" <<'PY' && note "backup done" || note "BACKUP FAILED"
import pathlib, sqlite3, sys
src, out = map(pathlib.Path, sys.argv[1:])
n = 0
for f in [src / "control.db", *sorted((src / "tenants").glob("*.db"))]:
    to = out / "copy.db"
    to.unlink(missing_ok=True)
    c = sqlite3.connect(f"file:{f}?mode=ro", uri=True, timeout=30)
    c.execute("VACUUM INTO ?", (str(to),))
    c.close()
    d = sqlite3.connect(to)
    if d.execute("PRAGMA quick_check").fetchone()[0] != "ok":
        sys.exit(f"{f.name}: a damaged copy")
    d.close()
    n += 1
print(n, "databases copied and checked")
PY
  rm -rf "$L/faults-backup"
}
slow() {
  note "slow readers"
  for _ in $(seq 40); do curl -s -o /dev/null --noproxy 127.0.0.1 --limit-rate 300 --max-time 60 http://127.0.0.1:8090/ & slowpids+=($!); done
  for p in "${slowpids[@]}"; do wait "$p" || true; done
  slowpids=()
  note "slow readers gone"
}
slowpids=()
while kill -0 "$CLOUD" 2>/dev/null && kill -0 "$LOAD" 2>/dev/null; do
  for what in away backup slow; do
    sleep "$GAP"
    kill -0 "$CLOUD" 2>/dev/null && kill -0 "$LOAD" 2>/dev/null || break 2
    "$what"
  done
done
note "ended" 2>/dev/null || true
