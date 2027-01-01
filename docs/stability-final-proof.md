# Stability evidence for 31 December 2026

**Partial production proof.** Local synthetic data and fake providers only.
No external load, customer data, actual device, signing key or release.
Starting main was `4cdd8675c3dc62003a242be87d3c9bd84151c9ce` (#246).
It already contained #244 including the #242 outbox. #238 and #75 were
left alone. The new drafts #247, #248 and #249 touched separate files.
No new migration, package, finance rule, public ranking or switching policy.

The original local runner disconnected during the full race suite.
The source was recovered through GitHub from the recorded edits. The local
measurements below describe the implementation before recovery, not an
independent benchmark of the GitHub tree. Use the PR checks for exact
candidate verification. A second run without competing tests and with
GC tracking remains pending. No SLA or capacity score is established.

## Failure and recovery matrix

| Scenario | Observation and protection | Reproduction |
|---|---|---|
| Queue pressure | A new alert after 300 waiting returned success without a row. Now a duplicate succeeds, a new one returns an error and a different chat can enqueue. The event page cannot acknowledge a failed insert. | TestAlertPressureCannotAcknowledgeAnUnqueuedEvent |
| Unknown result | Two reads could return the same work. Transactions claim up to eight different heads. Attempts fence replies. A worker dying after handoff leaves a 45 s lease against a 15 s request timeout. | TestAlertDispatchLease, TestStoppingWhileSendingKeepsTheAlert |
| Provider outage | Restore a recorded pause on restart. Expire in pages of 512 even with sending disabled. Reject malformed successes. Clear text on terminal results. | TestAlertPauseAcrossRestart, TestTelegramRefusals, TestOldAlertsExpire, TestMalformedSuccessIsUnknown |
| Noisy neighbour | Drain completed sends without waiting on a slow request. Read one 100-event page per hotel per turn. One 30 s timer retries failed pages. No HTTP inside the claim transaction. | TestOwnerAlertDeliveryIsolation, TestOneBusyHotelDoesNotHoldUpOthers, TestEveryHotelAlert |
| Poll cancellation | A cancelled poll could take the next request. Check cancellation under the lock and recheck connectivity before enqueue. | TestCancelledPollCannotConsumeWork, TestHubKeepsFewQuestionsOpen |
| Missing replication prefix | The old replica accepted 1,3 without 2. Roll back invalid batches, reject a damaged checkpoint, ignore committed prefixes and never compact past the last submitted revision. | TestReplicaRejectsMissingPredecessor, TestCompactionReplayAndRestore, TestReplicaMatchesSource |
| Availability | Keep the hotel PC authoritative and preserve the stale results guard. Exercise disconnection, concurrent holds and revocation. | TestSearchNeverSaysFreeFromAnOldCopy, TestEdgeHotelOnlineOfflineBooking, TestConcurrentHoldsNeverOverbook, TestPairingNewMachineRevokesOld, TestLongOutageThenSyncOnce |
| Migration interruption | A test child exits inside SQLite after schema and data changes. Reopen and verify old columns, rows and migration count. Apply twice, verify one upgrade and integrity. | TestMigrationCrashRecovery |
| Mains evidence | Three independent observations 15 s apart confirm a transition 30 s after the first observation, up to 45 s from the preceding poll in the simulation. Missing, conflicting, repeated, future, stale and non-independent readings give unknown. | TestMainsEvidenceOffline |

The meter adapter stays disconnected. Require a context-aware probe, a 4 s
deadline and readings 10–20 s apart. One monitor owns each local journal.
A single SQLite write records UTC observation, sample count, incident,
sequence and pending transition. Loss and recovery share an incident.
Reopening preserves the head. Only an in-order acknowledgement removes
it. At 64 pending records the simulator reports pressure. Further transitions
while full cannot be guaranteed. There is no cloud sender for this adapter.
Separate approval, an independently powered meter, backup LAN and edge,
clock validation and a technician are required. Never treat Tuya silence
as evidence of mains failure.

Watch the existing owner Alerts and restricted System health screens for
queue age, refusals, full chats and overdue replies. Check bot status,
connection and pause before replay. Server acceptance does not prove reading.
A lost acknowledgement can duplicate a send. Stable event IDs protect local
enqueue. The retry wake is in memory, so after restart a source event still
outside the outbox may need another push or write. Direct alerts without a
source event have no automatic replay on enqueue error. Keep the six-hour
source limit separate from the usual twelve-hour queue lifetime and seven-day
terminal metadata cleanup. Owner preferences and billing rules still apply.

## Local observations

Linux 6.18.64 amd64, AMD EPYC 9V74, nine visible CPUs, 10,206,448 KiB
memory, 4.9 GiB tmpfs fixtures, no dedicated cgroup. Go 1.27.5,
modernc.org/sqlite v1.38.2, CGO_ENABLED=0. Separate cloud and generator
processes sharing the host, GOMAXPROCS=2 and GOMEMLIMIT=1300MiB each.
These are Go settings only. Production SQLite settings retained.
Loopback fake SMS, HMS_OPEN_HOTELS=100, four signups at once, 200 real
edge contexts in hmsload, zero stand-ins or idle hotels, 30 rooms per hotel,
desk interval 30 s, offered views/searches/bookings 10/6/1 per second.
Fresh setup followed by 65 s measured and 10 s for final pushes.

| Operation | Baseline n | p50 / p95 / p99 ms | Candidate n | p50 / p95 / p99 ms |
|---|---:|---:|---:|---:|
| State browse | 81 | invalid, wrong path | 83 | 9.3 / 49.4 / 179.6 |
| Online hold and confirm | 51 | 67.7 / 707.8 / 947.8 | 51 | 134.5 / 1202.3 / 1359.5 |
| Home | 54 | 16.9 / 242.7 / 837.8 | 46 | 18.1 / 181.4 / 420.1 |
| Hotel | 399 | 29.8 / 296.8 / 596.1 | 377 | 28.6 / 505.1 / 838.0 |
| Hotel with dates | 195 | 31.2 / 307.3 / 557.8 | 195 | 27.7 / 418.3 / 757.9 |
| Dates | 119 | 12.4 / 104.9 / 160.5 | 127 | 11.8 / 111.9 / 371.0 |
| Two rooms | 75 | 10.5 / 102.6 / 171.1 | 61 | 10.7 / 104.5 / 266.4 |
| Suggestions | 60 | 5.2 / 145.0 / 182.3 | 65 | 5.1 / 113.0 / 425.0 |

An intermediate run exited 1 with 50 HTTP 404s, three desk outcomes unknown
at cutoff and five interrupted reads. The old tool counted these 404s as
success. The correct path is /hotels/Lagos. That failed run reconciled 418
desk, 418 payments and 51 online. The corrected run above completed 1,005
HTTP operations (15.46/s), with no reported request errors or cutoffs.
It produced 433 desk bookings with 433 individual cash payments and 51
online vs 441/441/51 on baseline. Every hotel had desk activity. Comparing
booking, folio line, room and room type rows at matching positions found no
differences, duplicate nonempty booking request IDs, overlapping confirmed
rooms or incorrect desk payments in either run. This is a limited source audit.

| Cloud sample | Baseline | Candidate |
|---|---:|---:|
| Cold setup seconds before readiness checks | 98 | 145 |
| Average / busiest five-second CPU as % of one core | 73 / 125 | 63 / 135 |
| RSS start / end / high water MiB | 265 / 201 / 267 | 213 / 187 / 251 |
| Open FDs min–max | 560–836 | 552–828 |
| OS threads min–max | 10–11 | 11–11 |
| Aggregate cloud WAL peak / last sample bytes including setup | 231609736 / 18815184 | 227732752 / 15860760 |

The race suite was active during the candidate run. The corrected workload
also did real state page work. Setup, page and booking tails worsened and
suggestions missed 100 ms. Date search p95 stayed under 150 ms. No busy
or locked log lines appeared, which cannot rule out internal retries. WAL
size is sampled. Short runs cannot establish leak freedom.

**Dispatch.** TestAlertBurst512 preloaded 32 chats, checked 512 accepted
in order in the healthy fake, one attempt each and no message bodies retained.
Worker start to fake HTTP receipt, excluding enqueue and external delivery,
p50/p95/p99 ms across three profiled runs after load stopped were
237.6/395.1/408.2, 243.4/394.4/409.3 and 453.3/736.7/746.7. SQLite VM
execution accounted for 38.7% cumulative CPU samples. With competing builds
and load, p95 was 2585 ms before draining completed replies and 3111 ms
after. The 1 s target under contention remains open.

**Recovery.** The Linux process drill recovered all 121 and then 240
acknowledged bookings after abrupt stops (1.9 and 1.2 s), backed up with
the desk open (0.1 s), restored 240 bookings and the payment (3.4 s), and
rejected a populated destination and damaged backup. Timings do not define
RPO or RTO. An offline PC can contain changes newer than the cloud revision.
Preserve it and its WAL before recovery.

## Reproduction and gates

Use throwaway fixtures with Go 1.27, Python Playwright and CHROMIUM set
to the test browser. The original local pass covered Chromium 138 at 360 and
1280 px, 7 capacity, 5 monitor, 3 reconciliation and 6 drill harness tests,
vet, tidy, module verification and Linux and Windows amd64 and arm64 builds.
The full local race invocation was interrupted. Require the complete GitHub
race suite and both platform drills before merging.

```sh
test -z "$(gofmt -l .)" && go mod tidy -diff && go mod verify && go vet ./...
go test -count=1 -race -timeout 90m ./...
go test -count=3 -v -run '^TestAlertBurst512$' ./internal/cloud
go test -count=1 -tags uicheck -run '^TestFreeRoomsBrowser$' ./internal/e2e
python3 -B tools/loadtest/test_capacity.py
python3 -B tools/loadtest/test_monitor.py
python3 -B tools/loadtest/test_reconcile.py
python3 -B tools/drill/test_drill.py
work=$(mktemp -d)
CGO_ENABLED=0 go build -buildvcs=false -o "$work/hms" ./cmd/hms
CGO_ENABLED=0 go build -buildvcs=false -o "$work/hmsload" ./cmd/hmsload
python3 tools/drill/drill.py "$work/hms"
```

Use ephemeral keys only for TestArtifactVerification and TestInstallAndRollback.
Do not set real signing secrets or publish any build. In an isolated environment
with unused ports use separate terminals sharing the fresh work path above.
Set CLOUD_PID to the synthetic process ID. Stop the cloud gracefully after the
generator exits and before the read-only audit.

```sh
env -i PATH="$PATH" HOME="$work" GOMAXPROCS=2 GOMEMLIMIT=1300MiB \
  HMS_SECRET="$(openssl rand -hex 32)" HMS_OPEN_HOTELS=100 \
  HMS_TERMII_URL=http://127.0.0.1:18091 HMS_TERMII_SENDER=fake \
  HMS_TERMII_KEY=fake HMS_OTP_DAILY_CAP=1000000 \
  "$work/hms" cloud -data "$work/cloud" -listen 127.0.0.1:8090 \
  -public-url http://127.0.0.1:8090 -trust-proxy -backup-dir off
env -i PATH="$PATH" HOME="$work" GOMAXPROCS=2 GOMEMLIMIT=1300MiB \
  "$work/hmsload" -fake-sms -cloud http://127.0.0.1:8090 -data "$work/hotels" \
  -hotels 200 -light 0 -idle 0 -rooms 30 -duration 65s -activity 30s \
  -pid "$CLOUD_PID" -views 10 -searches 6 -bookings 1 -signups 4
python3 -B tools/loadtest/reconcile.py "$work/cloud" "$work/hotels" --hotels 200
```

The audit requires stopped copies with WAL files and all-real fresh fixtures.
Compare the aggregate counts with the client table separately. A loss on both
sides needs independent client evidence. Keep failed traces private. Never upload
databases, pairing codes or raw logs. The generator permits only numeric
loopback, rejects off-origin redirects, bounds in-flight traffic at 128 per
stream and retains at most 32,768 uniform samples per request type. Counts
and maxima stay exact. Review unknown outcomes even on exit zero.

**T173 pending.** Use the [two-machine procedure](operational-proof.md)
only on owner-approved staging, with a fresh dedicated cgroup v2,
memory.max 2147483648, CPU quota twice the period, swap.max and
swap.current zero, SSH forwards and a separate generator. Start the
monitor before hmsload. Extend the monitor if setup exceeds one hour.

```sh
python3 tools/loadtest/monitor.py --pid "$STAGING_PID" --data-dir "$STAGING_DATA_DIR" \
  --out soak-monitor.csv --seconds 90000 --interval 15
./hmsload -fake-sms -cloud http://127.0.0.1:8090 -data ./synthetic-hotels \
  -hotels 200 -light 0 -idle 0 -rooms 30 -duration 24h -views 20 -bookings 4 \
  -searches 20 -signups 8
```

Beside a run on one machine, `tools/loadtest/faults.sh <work folder>` cuts
every hotel's line for a while, copies the databases in use and sends slow
readers, and writes memory and open files to `res/faults.csv` (T243).

Reject OOM, process changes, swap, sustained saturation, unbounded growth,
failed business checks and unresolved unknowns. Investigate memory peaks at
80%. Record cancellation, reconnect, hot tenant and backup windows separately.
A fixed stock of nights fills during a soak. Report conflicts and accepted
rates separately. Before certification add sustained POS, kitchen, stock,
monthly reports, maps, owner/admin, slow clients, notifications and backup
load together. Capture heap, GC, goroutines, SQLite waits, checkpoints, disk,
queue age, indexed lookup and report tails. The local mix did not measure
these together. Require independent security review, old/new pairing and
a staged signed upgrade before rollout.

**T174 pending.** Follow the [pilot checklist](pilot-checklist.md) with the
authorised technician on a dedicated Windows PC with backup power. Compare
verified backup hashes and reconciled records before and after recovery.
Agree RPO and RTO with the operator. CI cannot clear this gate.

## Rollout and rollback

Canary on synthetic data first. Compare revision, oldest pending age,
provider refusals, memory, disk and response tails before expanding.
Keep the old binary and a verified consistent backup. No schema downgrade
is needed. On regression stop new writes for the pilot, stop workers
cleanly, retain current databases and WALs, record pending leases and
reconcile acknowledged writes. Allow leases to resolve. Prefer a forward fix
for a gap or a full queue. The older binary can acknowledge either incorrectly.
Resume it only after ensuring continuity and preserving pending work for
replay. Never replace newer financial records with an old snapshot. Restore
into a separate empty folder and reconcile before switching. Never run two
dispatchers against different copies of the same queue.
