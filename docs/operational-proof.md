# Operational proof (T167, T173, T174)

Branch starts at main d5e559c (30 Dec 2026). This PR is independent of
accounting, discovery and mapping agents; no production business rules,
database schema, release keys, prices, or actual deployments change.

## What changed

- The one-machine capacity runner now refuses a work directory with existing
  data or results; it never deletes them. It checks for occupied loopback
  ports and launches the platform using a clean environment. The memory cap
  and zero swap are confirmed in a fresh dedicated cgroup **before** hms
  starts, rather than once hms has already chosen its pool. CPU affinity
  uses available numbered cores. It retains partial logs on failure and
  exits unsuccessfully for missing final measurement, failed load/log capture,
  platform exit or OOM. A completed run is not proof of successful transactions.
- The recovery drill now requires at least 120 and 240 distinct acknowledged
  bookings respectively, checks that work is in flight before a planned
  process stop, rejects unexpected worker failures and HTTP errors, checks
  all acknowledged booking totals and restored payment balance, refuses
  unfinished backup, and leaves isolated synthetic logs if a drill fails.
  It is process interruption, **not** a physical power-loss test.
- A read-only Linux cgroup monitor records timestamp, process identity,
  RSS, FD count, threads, CPU ticks and cgroup CPU, current/peak/hard memory,
  swap, OOM kills and disk free space. It refuses overwriting existing CSV,
  missing/wrong resource cap, migration to another group, changed PID
  identity or OOM. A failure leaves partial evidence. No service is started
  or stopped by the monitor.
- The Drill workflow runs harness safety tests and builds/drills pure-Go
  Windows and Linux on PRs that touch these files. Tag release remains
  separate and requires the owner's signing key and authorization.

## Locally verified (synthetic harness tests, no Go build)

From repo root:

    bash -n tools/loadtest/capacity.sh
    python3 tools/loadtest/test_capacity.py -v
    python3 tools/drill/test_drill.py -v
    python3 tools/loadtest/test_monitor.py -v

7 capacity, 6 recovery and 4 monitor tests passed locally. They use fake
executables, an isolated temporary directory, loopback ports and fake proc/
cgroup fixtures, not the hotel app or a real VPS. The actual Go build and
Windows/Linux application recovery drill must pass in GitHub Actions;
do not claim either from the harness tests. The earlier 10-minute pure-Go
capacity runs and earlier actual Actions drill remain documented in
docs/agent2-core-reliability-completion.md.

## Repeat a safe one-machine capacity run (T167)

On an isolated Linux test machine with enough disk, build the actual
release driver, not devsqlite. Use a new work directory each time.

    WORK=$(mktemp -d)
    git rev-parse HEAD > "$WORK/commit"
    CGO_ENABLED=0 go build -o "$WORK/hms" ./cmd/hms
    CGO_ENABLED=0 go build -o "$WORK/hmsload" ./cmd/hmsload
    REAL=200 LIGHT=0 IDLE=0 ROOMS=30 CORES=2 MEMMAX=2G DUR=10m tools/loadtest/capacity.sh "$WORK"

Requires cgroup v2 with memory controller, noninteractive sudo authorization
for a dedicated fresh test cgroup and free loopback ports 8090/18091.
No production host, DB or credentials. Preserve the whole res directory,
commit, CPU/disk details, observed latency/error table and memory peak.
A requested count is not an actual connection measurement until the load
tool has confirmed setup. The load tool runs on the same machine, and
light stand-ins cannot book. This is **not T173 sign-off**.

## Real 24-hour two-machine staging plan (T173; needs owner)

1. Owner provisions and explicitly identifies a nonproduction Linux staging
   VPS sized 2 GiB and 2 cores (or dedicated service cgroup with exactly
   2147483648 bytes, zero swap), and a separate load generator. No real
   customer records, provider keys, DNS, production URL, or email/SMS
   delivery. Permit only private/SSH access. Use a fresh test directory and
   freshly built matching commit binaries. Record Go version, build hash,
   OS, CPU, storage, limits, config, synthetic population and request mix.
2. Have the authorized operator start the **staging-only** hms cloud in a
   new dedicated cgroup v2 with memory.max=2147483648, memory.swap.max=0,
   2 CPU quota, no live credentials, loopback bind 127.0.0.1:8090,
   fake Termii URL http://127.0.0.1:18091 and no real payment/email/alerts.
   Set test-only HMS_SECRET, HMS_TERMII_SENDER=fake, HMS_TERMII_KEY=fake,
   appropriate synthetic OTP cap. Supply approved isolated backup location.
   Do not use the one-machine runner for this stage; its backup is disabled
   and the generator is local. Verify the service PID and effective CPU/
   memory constraints from the host before beginning.
3. On the load machine, use SSH to the approved staging host only, with
   forwarding bound to loopback on both ends and ExitOnForwardFailure:

       ssh -N -o ExitOnForwardFailure=yes \
         -L 127.0.0.1:8090:127.0.0.1:8090 \
         -R 127.0.0.1:18091:127.0.0.1:18091 STAGING_HOST

   Substitute the authorized staging host. The reverse tunnel lets the
   staging server reach the fake SMS server started by hmsload on the
   load machine. Ensure ports free and test the tunnel before setup. Never
   set this to ghms.ng or a real hotel. Confirm that all public URLs/host
   routing in the synthetic service are appropriate for this tunnel.
4. Calibrate a separate short run first using hmsload, e.g. 200 real
   clients, 30 rooms, 20 page/s, 4 bookings/s, 20 searches/s. Increase only
   when safe. For the 24h steady-state run use a fresh synthetic setup
   or a deliberately preserved matching test setup; don't reuse partial
   failed setup blindly. Start the monitor as soon as platform is ready
   on staging and retain its CSV outside the service data directory:

       python3 tools/loadtest/monitor.py --pid STAGING_PID \
         --data-dir STAGING_DATA_DIR --out soak-monitor.csv \
         --seconds 86400 --interval 15

   The timer must cover the entire measured portion, not just setup. If
   setup takes time, start/extend monitoring to cover at least 24 hours
   after all clients are confirmed online. On the load machine:

       ./hmsload -fake-sms -cloud http://127.0.0.1:8090 \
         -data ./synthetic-hotels -hotels 200 -light 0 -idle 0 -rooms 30 \
         -duration 24h -views 20 -bookings 4 -searches 20 -signups 8

   Use pipefail or redirect output and retain exit status, full table,
   error breakdown, actual requests and elapsed measured time. Record
   load machine resources separately. The monitor checks the process
   lifetime, cgroup cap and OOM; it does not check business correctness.
5. During the run, use an approved backup and isolated simulated client
   reconnect/network outage in separately labeled intervals, preserving
   uptime for the continuous platform test. Do separate deliberate
   server restart/fault and restore runs so they don't masquerade as an
   uninterrupted 24 hours. The hmsload generator currently has no built-in
   remote fault schedule; owner/operator must arrange explicit safe fault
   exercises and record times/outcomes. Do not disrupt live operations.
6. Record 24h p50/p95/p99, work counts, actual errors, cgroup data, disk/
   backup size, restart/reconnect result, DB integrity checks on safe copies
   and independently reconcile expected bookings/payments/replication.
   The current load tool's metrics alone do not prove ledger integrity.
   Have accounting and booking owners review discrepancies. No OOM, no
   unaccounted errors, no double booking, lost acknowledged record, or
   unnoticed memory growth. Proposed sustained memory budget <=80% cap;
   if not met report supported capacity instead of silently lowering gates.
   Capture commit and exact command, actual run start/end, test-data only
   and result. Do not close T173 without real VPS evidence and 24h duration.

## Release and real hardware (T01, T09, T174; owner gates)

Follow docs/pilot-checklist.md, existing signed release workflow and
documented backup/restore. Verify a signed artifact against owner-controlled
trusted public key and checksum before an authorized release. Do not
generate a production signing key as a test, tag/publish or deploy without
approval. Use a consenting hotel and test contacts, approved printer and
Windows 10/11 spare PC, also Linux staging. Record actual service installer,
upgrade, rollback compatible version or verified backup restore, power
loss with technician, recovered acknowledged bookings/payment, offline
booking pause and sync recovery, RPO/RTO, device and authorized provider
sandbox results. Actual hardware and provider credentials are not
available in this chat. Leave T01/T09/T173/T174 open. Keep live pricing,
provider payments/refunds and commercial settings untouched.
