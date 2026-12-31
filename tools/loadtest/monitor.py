#!/usr/bin/env python3
"""Capture low-overhead Linux process/cgroup evidence for an isolated VPS soak.

Run on the *staging* server, not the load-generator machine. This reads only
/proc and cgroup v2 counters plus disk usage. It never changes or kills a
process. A restart, missing hard memory cap, swap, OOM or short run is a
failed continuous-run measurement (keep the evidence, then start a new run).
"""
import argparse
import csv
import os
from pathlib import Path
import sys
import time

FIELDS = ("utc", "elapsed_s", "pid", "rss_bytes", "fd_count", "threads",
          "cpu_ticks", "memory_current", "memory_peak", "memory_max",
          "swap_max", "oom_kill", "cpu_usage_usec", "cpu_throttled_usec",
          "disk_free_bytes", "cpu_max", "swap_current", "oom", "memory_high_events")


def keyvalues(path):
    return dict(line.split(None, 1) for line in path.read_text().splitlines() if line.strip())


def identity(proc):
    # comm may contain embedded spaces and parentheses. Fields following
    # the final ')' start with stat field 3; starttime is field 22.
    tail = (proc / "stat").read_text().rsplit(")", 1)[1].split()
    return tail[19], int(tail[11]) + int(tail[12])


def locate_group(proc, root=Path("/sys/fs/cgroup")):
    for line in (proc / "cgroup").read_text().splitlines():
        if line.startswith("0::"):
            group = (root / line[3:].lstrip("/")).resolve()
            if group != root.resolve() and root.resolve() in group.parents:
                return group
    raise ValueError("a dedicated cgroup v2 is required")


def validate_limits(group, expected):
    maximum = (group / "memory.max").read_text().strip()
    swap = (group / "memory.swap.max").read_text().strip()
    if maximum != str(expected) or swap != "0":
        raise ValueError(f"expected memory.max={expected} and swap=0, found {maximum}, {swap}")
    quota, period = (group / "cpu.max").read_text().split()
    if quota == "max" or int(period) <= 0 or int(quota) != 2 * int(period):
        raise ValueError("expected an exact 2 CPU quota in cpu.max")
    if int((group / "memory.swap.current").read_text()) != 0:
        raise ValueError("swap is already in use")
    return maximum, swap


def sample(proc, group, start_id, expected, disk):
    current_id, ticks = identity(proc)
    if current_id != start_id:
        raise ValueError("process identity changed")
    if locate_group(proc) != group:
        raise ValueError("process moved to a different cgroup")
    maximum, swap = validate_limits(group, expected)
    status = keyvalues(proc / "status")
    cpu = keyvalues(group / "cpu.stat")
    mem = keyvalues(group / "memory.events")
    if int(mem["oom"]) or int(mem["oom_kill"]):
        raise ValueError("OOM event in this cgroup")
    fs = os.statvfs(disk)
    return dict(rss_bytes=int(status["VmRSS:"].split()[0]) * 1024,
                fd_count=len(list((proc / "fd").iterdir())), threads=int(status["Threads:"]),
                cpu_ticks=ticks, memory_current=int((group / "memory.current").read_text()),
                memory_peak=int((group / "memory.peak").read_text()), memory_max=maximum,
                swap_max=swap, oom_kill=int(mem["oom_kill"]), cpu_usage_usec=cpu["usage_usec"],
                cpu_throttled_usec=cpu.get("throttled_usec", "unavailable"),
                disk_free_bytes=fs.f_bavail * fs.f_frsize,
                cpu_max=(group / "cpu.max").read_text().strip(),
                swap_current=int((group / "memory.swap.current").read_text()),
                oom=int(mem["oom"]), memory_high_events=int(mem["high"]))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--pid", type=int, required=True)
    parser.add_argument("--data-dir", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True, help="new CSV; refuses to overwrite")
    parser.add_argument("--seconds", type=int, default=86400)
    parser.add_argument("--interval", type=int, default=15)
    parser.add_argument("--memory-bytes", type=int, default=2 * 1024**3)
    args = parser.parse_args()
    if min(args.pid, args.seconds, args.interval, args.memory_bytes) <= 0:
        parser.error("PID, duration, interval and memory cap must be positive")
    if args.interval > args.seconds:
        parser.error("sample interval must not exceed duration")
    proc = Path("/proc") / str(args.pid)
    if not args.data_dir.is_dir():
        parser.error("data directory does not exist")
    try:
        group = locate_group(proc)
        start_id, _ = identity(proc)
        baseline = int(keyvalues(group / "memory.events")["oom_kill"])
        if baseline != 0:
            raise ValueError("use a fresh test cgroup with no previous OOM kills")
        start = time.monotonic()
        with args.out.open("x", newline="") as file:
            writer = csv.DictWriter(file, fieldnames=FIELDS)
            writer.writeheader()
            while True:
                elapsed = time.monotonic() - start
                row = sample(proc, group, start_id, args.memory_bytes, args.data_dir)
                row.update(utc=time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
                           elapsed_s=round(elapsed, 3), pid=args.pid)
                writer.writerow(row)
                file.flush()
                if row["oom_kill"] != baseline or row["swap_current"] != 0:
                    raise ValueError("OOM kill during measurement")
                if elapsed >= args.seconds:
                    break
                time.sleep(min(args.interval, args.seconds - elapsed))
        print("Monitoring duration completed. Reconcile application results separately.")
    except (OSError, KeyError, ValueError, IndexError) as exc:
        print(f"monitor failed: {exc}; retain any partial CSV", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
