#!/bin/sh
# Live progress of the hotel position finder (T110), on either server.
#
#   tools/locate/monitor.sh [DATA_DIR] [SECONDS]
#
# Every SECONDS (default 15) it prints where the run stands, then the CPU and
# memory of every hms process on this machine. Ctrl-C stops the monitor only;
# the run goes on. Add "| tee -a locate-monitor.log" to keep a record.
DATA="${1:-${HMS_DATA:-/var/lib/hms}}"
EVERY="${2:-15}"
HMS="${HMS_BIN:-$(command -v hms || echo ./hms)}"
while :; do
  echo "== $(TZ=Africa/Lagos date '+%Y-%m-%d %H:%M:%S') WAT"
  "$HMS" locate status -data "$DATA" || echo "(could not read $DATA/guide)"
  # pid, CPU %, memory in MB, how long it has run, what it is
  ps -eo pid=,pcpu=,rss=,etime=,args= | awk '$5 ~ /hms$/ && ($6=="locate" || $6=="cloud" || $6=="directory") {printf "   hms %-9s pid %-7s CPU %5s%%  memory %5.0f MB  running %s\n", $6, $1, $2, $3/1024, $4}'
  sleep "$EVERY"
done
