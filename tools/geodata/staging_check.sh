#!/bin/bash
# Tries a branch on the server beside the live one, without touching it (#278).
#
#     sudo bash staging_check.sh [branch]
#
# It builds the branch in a new folder and runs it on a copy of the hotel list,
# with the real map and the real borders read only. It runs inside a network of
# its own: it can reach no guest, no bank and no message service, and nobody can
# reach it. It gets none of the live settings or keys, runs at the lowest
# priority on one processor, and its folder is deleted at the end.
set -euo pipefail
BRANCH=${1:-feat/geographic-discovery-integration}
SRC=${SRC:-/opt/hms-src} DATA=${DATA:-/var/lib/hms} GO=${GO:-/usr/local/go/bin/go}
[ "$(id -u)" = 0 ] || { echo "Run it with sudo."; exit 1; }
free=$(df -Pm /var/tmp | awk 'NR==2{print $4}'); mem=$(awk '/MemAvailable/{print int($2/1024)}' /proc/meminfo)
[ "$free" -ge 3000 ] || { echo "Only $free MB of disk is free in /var/tmp; 3000 is needed."; exit 1; }
[ "$mem" -ge 500 ] || { echo "Only $mem MB of memory is free; 500 is needed. Try at a quiet hour."; exit 1; }
work=$(mktemp -d /var/tmp/hms-staging.XXXXXX); chmod 700 "$work"
trap 'rm -rf "$work"' EXIT
live() { systemctl is-active hms 2>/dev/null || true; }
before=$(live)
echo "1. Building $BRANCH beside the live program"
git clone -q --no-checkout --reference "$SRC" --dissociate "$(git -C "$SRC" remote get-url origin)" "$work/src"
git -C "$work/src" checkout -q "origin/$BRANCH"
git -C "$work/src" log -1 --format='   %H %s'
(cd "$work/src" && GOMAXPROCS=1 CGO_ENABLED=0 GOFLAGS=-trimpath nice -n 19 ionice -c3 "$GO" build -o "$work/hms" ./cmd/hms)
echo "2. Trying it, cut off from every network"
set +e
env -i PATH="$PATH" HOME="$work" nice -n 19 ionice -c3 unshare -n bash -c 'ip link set lo up && exec "$@"' _ \
	python3 "$work/src/tools/geodata/staging_check.py" --hms "$work/hms" --work "$work" --guide "$DATA/guide/guide.db" \
	--map "$DATA/map/nigeria.pmtiles" --geography "$DATA/geodata/nigeria-geography.db"
result=$?
set -e
echo "3. The live service: $before before, $(live) now. The copy is deleted."
exit $result
