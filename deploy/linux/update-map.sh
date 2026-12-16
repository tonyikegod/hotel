#!/usr/bin/env bash
# update-map.sh: fetch a fresh map of Nigeria for the platform's own map (T75).
#
# install-vps.sh installs this as hms-map-update and runs it every month (the
# hms-map.timer), as the hms user. By hand:
#     sudo systemctl start hms-map     # then: journalctl -u hms-map -n 20
#
# It cuts Nigeria (about 1.3 GB) out of the free daily world map that
# Protomaps builds from OpenStreetMap, checks it, and only then puts it in
# place of the old one. HMS notices by itself. If anything goes wrong the old
# map stays.
set -euo pipefail

DATA=${DATA:-/var/lib/hms}
TOOL=${TOOL:-/usr/local/lib/hms/pmtiles}
SOURCE=${SOURCE:-https://build.protomaps.com}
MIN_BYTES=${MIN_BYTES:-700000000}
MAP=$DATA/map/nigeria.pmtiles
NEW=$DATA/map/new.pmtiles

stop() { echo "The map was not changed: $*" >&2; exit 1; }

# good FILE: whole, big enough, and drawn the way our pages expect (version 4).
good() {
	local info
	[ "$(stat -c %s "$1" 2>/dev/null || echo 0)" -ge "$MIN_BYTES" ] || { echo "$1 is too small"; return 1; }
	"$TOOL" verify "$1" >/dev/null 2>&1 || { echo "$1 is damaged"; return 1; }
	info=$("$TOOL" show "$1" 2>/dev/null) || { echo "$1 can't be read"; return 1; }
	grep -q '^tile type: mvt' <<<"$info" && grep -q '^tile compression: gzip' <<<"$info" && grep -q '^version 4\.' <<<"$info" ||
		{ echo "$1 is a different kind of map"; return 1; }
}

if [ "${1:-}" = "--check" ]; then good "$2"; exit; fi

mkdir -p "$DATA/map"
rm -f "$NEW"
free=$(df --output=avail -B1 "$DATA/map" | tail -1)
[ "$free" -gt 5000000000 ] || stop "less than 5 GB of disk space is free"

day=""
for n in 1 2 3 4 5 6 7; do
	d=$(date -u -d "$n day ago" +%Y%m%d)
	if curl -sf -m 30 -r 0-0 -o /dev/null "$SOURCE/$d.pmtiles"; then day=$d; break; fi
done
[ -n "$day" ] || stop "no world map from the last week could be reached"

trap 'rm -f "$NEW"' EXIT
"$TOOL" extract --quiet "$SOURCE/$day.pmtiles" "$NEW" --bbox=2.6,4.2,14.7,13.9 || stop "the download failed"
why=$(good "$NEW") || stop "$why"
chmod 644 "$NEW"
mv -f "$NEW" "$MAP"
echo "The map of Nigeria is now from $day ($(du -h "$MAP" | cut -f1))."
