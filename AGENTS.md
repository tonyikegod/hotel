# AGENTS.md: how to work on this hotel management system

You are continuing development of a **multi-tenant hotel management system
(HMS) written in Go**. Read this whole file before changing anything. It holds
the product context, the architecture, the rules that must never break, and
recipes for common changes. README.md covers setup and deployment for
operators. BACKLOG.md lists the work still to do.

---

## 1. The product in one minute

- **Who uses it.** Hotels in Nigeria, many of them small, with unreliable
  internet and power. Prices are in naira. The time zone is Africa/Lagos.
- **What it does.**
  - Hotels sign up on the platform and get their own booking page, for
    example `grandview.hms.example.com` or `hms.example.com/h/grandview/`.
  - Guests book and pay online through Paystack.
  - Staff run the hotel day to day: front desk, bills, housekeeping, bar and
    restaurant, kitchen, stock, reports and room power.
- **Scale target.** About 200 hotels on **one small VPS**: 1 to 2 vCPU and
  2 GB RAM. Keep it lightweight and fast.
- **The key promise.** A hotel keeps working when its internet is down.
  While the hotel is offline, **online booking for that hotel stops**, so a
  room can never be sold twice.

## 2. Architecture

There is one Go binary, `hms`, with three subcommands:

| Command | Runs on | Job |
|---|---|---|
| `hms cloud` | The VPS | Serves every hotel's public page, sign-up, the owner dashboard, Paystack, alerts and guest messages. Keeps a copy of each hotel's data. |
| `hms edge` | A PC at the hotel | The hotel server. Serves the staff app on the hotel network. It is the **source of truth** for that hotel's bookings. |
| `hms import` | Either | One-time import of a hotel from the old PHP/MySQL system. |

Each hotel uses one of two **modes**, stored in `tenants.mode` in the control
database:

- **`edge`: the hotel has its own server PC.**
  - That PC owns all writes.
  - The VPS keeps a read-only copy in `data/tenants/<id>.db`.
  - On the VPS, the staff app is disabled for these hotels; it runs on the
    hotel network instead.
- **`cloud`: the hotel has no server PC.**
  - The VPS database is the source of truth, and staff use the app served
    from the VPS.
  - There is no offline mode.

### How online booking reaches an edge hotel

1. **Long poll.** The hotel server keeps a long poll open to the VPS on
   `/edge/v1/poll`: each request is held for up to `link.PollWait` (20s).
2. **Online flag.** A hotel counts as **online** while it has polled within
   `link.Lease` (30s). If it misses that window, its public page shows booking
   as paused.
3. **Booking calls.** A guest booking becomes RPC calls from the VPS to the
   hotel through `cloud.Hub.Call`. The methods are `hold`, `confirm`, `release`
   and `availability`, defined in `internal/link/link.go`. The hotel server
   runs them against its own database and replies on `/edge/v1/reply`.
4. **Hold, pay, confirm.** The VPS places a hold, the guest pays, and then the
   VPS confirms. Retries are safe because `request_id` and the payment
   reference are idempotent.

### How data reaches the VPS copy

- **Change log.** Every write to a replicated table records a row in the
  `changes` table, in the **same transaction** (`logChange` in
  `internal/hotel/changes.go`).
- **Push.** The hotel server pushes changes to `/edge/v1/changes`. The VPS
  applies them with `ApplyChanges`, which is idempotent and keyed on
  `replica_seq`.
- **Whitelist.** Only the tables and columns listed in the `replicated` map
  are copied. Anything else stays at the hotel.
- **Restore.** A replacement PC restores from the VPS copy:
  `hms edge -cloud URL -pair CODE -restore` calls `Snapshot` and then
  `Restore`, which uses `replicatedOrder` (parents first).

### Storage

- **One SQLite file per hotel**, plus `control.db` on the VPS for tenants,
  pairing, payments and alerts.
- **Pragmas:** WAL, `synchronous=FULL`, `busy_timeout` and `foreign_keys`.
  The DSN form is `path?_pragma=...`, with no `file:` prefix.
- **Lazy opening.** The VPS opens each hotel's database the first time it is
  used.
- **Writes** go through `Hotel.write(ctx, fn)`. It holds a per-hotel mutex and
  runs one transaction.

## 3. Repository map

```
cmd/hms/main.go            subcommands, flags, env vars
internal/hotel/            the hotel core: ALL business rules live here
  migrations/NNNN_*.sql    append-only schema migrations (embedded)
  bookings.go              holds, confirm, desk bookings, check-in/out, availability
  folio.go                 bills: lines, payments, voids, totals (incl. taxes)
  rates.go                 weekend rates, seasons, taxes with start/end dates, quotes
  rooms.go housekeeping.go pos.go stock.go staff.go reports.go power.go importdata.go
  changes.go               change log, replication whitelist, snapshot/restore
  hotel_test.go            unit tests with a fake clock
internal/staffapi/         staff JSON API + the staff web app (served by edge AND cloud)
  web/                     index.html, app.js, app.css, alpine.min.js, fonts (no build step)
internal/edge/             hotel server: link loops, staff app, room power scheduler
internal/cloud/            VPS: tenants, public pages, hub, Paystack, alerts, guest SMS/email
  templates/               public pages (html/template)
  owner_web/               owner dashboard
internal/link/             wire protocol shared by cloud and edge
internal/importer/         mysqldump parser + mapper from the old system
internal/tuya/             Tuya local protocol 3.5 / 3.3 client + fake devices for tests
internal/auth/             PBKDF2 password hashing, HMAC-signed tokens
internal/store/            open SQLite, run migrations
internal/sqlitedriver/     modernc.org/sqlite normally; cgo dev driver with -tags devsqlite
internal/devsqlite/        tiny cgo driver over system libsqlite3 (dev/test only)
internal/e2e/              end-to-end tests: real cloud + real edge over httptest
deploy/                    Linux systemd + Caddy, Windows service (WinSW) + installer
```

## 4. Build and test

```bash
# First time, on a machine with internet (go.sum may be missing):
go get modernc.org/sqlite && go mod tidy      # then commit go.mod and go.sum

# Normal build (pure Go, cross-compiles, no C compiler):
go build -o hms ./cmd/hms
GOOS=windows GOARCH=amd64 go build -o hms.exe ./cmd/hms

# Where modernc.org/sqlite can't be downloaded, use the cgo dev driver
# (needs gcc and libsqlite3-dev). Add -tags devsqlite to every build/test:
go build -tags devsqlite -o hms ./cmd/hms

# Before every commit, all of these must pass:
gofmt -l .                                   # must print nothing
go vet ./...
go test -count=1 -race ./...

# Optional: check Tuya against the real tinytuya library
HMS_TINYTUYA_PATH=/path/with/tinytuya go test ./internal/tuya/
```

Run it locally:

```bash
HMS_SECRET=$(openssl rand -hex 32) ./hms cloud -data ./data-cloud -listen :8080 -domain localhost
# sign up a hotel at http://localhost:8080, choose the "Offline + online" plan, copy the pairing code
./hms edge -data ./data-hotel -listen :9090 -cloud http://localhost:8080 -pair CODE -admin-password secret
# staff app: http://localhost:9090   public page: http://localhost:8080/h/<slug>/
```

## 5. Rules that must never break

Read these as hard constraints. If a task seems to need breaking one, stop
and ask the owner.

1. **The hotel works offline.** Nothing the hotel server needs for daily work
   may depend on the internet. That includes no CDN scripts or fonts in the
   staff app; every asset is embedded. Outside services (Paystack, Termii,
   SMTP, Telegram) are called only from the VPS.
2. **Only the hotel server confirms bookings for an edge hotel.** The VPS
   never writes bookings for an edge hotel into its own copy. It goes through
   `Hub.Call`. If the hotel is offline, booking is paused; it is never queued
   and never "confirmed later".
3. **No double booking.**
   - Check availability **inside** the same `h.write` transaction that
     inserts the booking.
   - Never write bookings outside `h.write`.
4. **Every write to a replicated table calls `logChange` in the same
   transaction.**
   - A new replicated table goes into both `replicated` and
     `replicatedOrder`, in parent-first order.
   - A new column on a replicated table goes into the `replicated` whitelist,
     or it will never reach the VPS or a restore.
5. **Secrets never leave the hotel.** These must never be added to
   `replicated`, returned by any API or logged:
   - staff password hashes,
   - Tuya `local_key` values,
   - pairing tokens and settings.

   There is a test for this: `TestPowerDevicesReplicateWithoutKeys`.
6. **Money.**
   - Amounts are `int64` **kobo** (₦1 = 100 kobo). Never use floats for money.
   - Percentages are basis points (`750` = 7.5%), rounded half up:
     `(base*bp+5000)/10000`.
   - Format amounts for display only in the UI and templates.
7. **Dates and times.**
   - Stay dates are `YYYY-MM-DD` in hotel local time; "today" comes from
     `h.Today()`.
   - Timestamps are UTC RFC 3339.
   - Never call `time.Now()` in `internal/hotel`. Use `h.now()` so tests can
     control the clock.
8. **Bills don't change after the fact.**
   - Bill lines are voided with a reason, never deleted.
   - Taxes have `effective_from` and `effective_to`, so adding, changing or
     stopping a tax never changes a stay that started earlier.
   - Any new pricing rule must work the same way.
9. **Repeated requests are safe.**
   - Online holds use `request_id`.
   - Payments use their reference: `recordPayment` ignores a repeated
     reference.
   - Paystack webhooks, hub calls and change pushes can all arrive twice.
10. **Migrations are append-only.**
    - Add `NNNN_name.sql` with the next number. Never edit or rename a
      migration that has shipped. `TestMigrationsAreNumberedWithoutGaps`
      fails on a gap: old unmerged branches may still show numbers that
      main has already renumbered, so check `main`, not other branches.
    - New columns need defaults, plus a backfill `UPDATE` where old rows need
      a value.
    - SQLite `ALTER TABLE` is limited: rebuild the table in the migration if
      you must change a column.
11. **Permissions are checked on every request.**
    - Staff tokens carry the hotel ID (`Claims.TenantID`), and the user's
      permissions are worked out from the database on each request.
    - New routes use `a.with(hotel.Perm…, handler)`, with the permission
      that fits from `internal/hotel/permissions.go` (`hotel.PermAny` for
      anything a signed-in person may do). For something new, add a
      permission there with a plain description and the built-in roles that
      get it by default. Inside a handler, check `st.Can(hotel.Perm…)`,
      never `st.Role`.
    - `internal/e2e/testdata/access_matrix.txt` records which built-in role
      can use each route. A new route must be added to it
      (`UPDATE_ACCESS_MATRIX=1 go test -run TestRoleAccessMatrix ./internal/e2e/`);
      a change to an existing line needs the owner's agreement.
    - Sensitive actions write to `audit_log`, for example voids, price
      changes, staff changes and power switching. Handlers record them with
      `a.record(r, st, action, subject, details)`. Background jobs call
      `Hotel.Audit` with `hotel.Actor{Name: "system"}`.
12. **Dependencies.**
    - Use the Go standard library plus `modernc.org/sqlite` only. Ask the
      owner before adding any dependency.
    - Release builds use no cgo.
    - The frontend is plain HTML, CSS and JS with Alpine.js 3.14, and has no
      build step, no npm and no framework.
    - No inline `<script>` blocks or `on…=` attributes: the content security
      policy blocks them (`internal/websec`). Put code in a `.js` file next
      to the page. Public pages run no script at all. The one exception is
      search-engine data (`<script type="application/ld+json">`), which
      browsers never run.
13. **Performance budget.** Aim for 200 hotels on a small VPS:
    - Nothing should cost CPU per hotel while that hotel is idle. Avoid
      per-hotel timers, so loop over hotels from one goroutine instead.
    - Open databases lazily.
    - Limit and paginate lists.
    - The public hotel page should stay under about 50 KB.
14. **Never call outside services from tests.** Use the fakes in
    `internal/e2e`: Paystack, Termii, SMTP and Telegram. For Tuya, use
    `tuya.StartFake`.

## 6. Recipes

### Add a field to an existing record (example: `guests.id_number`)
1. Add migration `internal/hotel/migrations/0007_guest_id_number.sql`:
   `ALTER TABLE guests ADD COLUMN id_number TEXT NOT NULL DEFAULT '';`
2. Add `"id_number"` to `replicated["guests"]` in `changes.go`, unless it is a
   secret.
3. Update the Go struct, the INSERT/UPDATE and the SELECT/Scan in
   `internal/hotel`.
4. Expose it in `internal/staffapi` and in `web/index.html` and `web/app.js`.
5. If the old system had it, map it in `internal/importer/mapper.go`.
6. Test that it saves, appears in the API, and survives
   `TestReplicaMatchesSource` and restore.

### Add a new feature with its own table
1. Write the migration. Every table gets `id INTEGER PRIMARY KEY`. Tables
   whose rows can change also get `updated_at`; append-only tables such as
   `stock_moves` and `audit_log` only need `created_at`.
2. Add the table to `replicated` and to `replicatedOrder`, after its parents.
3. Put the business logic in a new `internal/hotel/<feature>.go`. Validate
   input with `invalid(...)`, write inside `h.write`, and call `logChange`.
4. Add HTTP handlers in a new `internal/staffapi/<feature>.go` and register
   the routes in `staffapi.go` with the narrowest permission (rule 11). Record important
   actions with `a.record(...)`.
5. Add the UI: a nav entry and page section in `index.html`, and state plus
   methods in `app.js`. Follow the existing patterns: `this.api(...)`,
   `this.run(...)`, toasts and `fmtDate`/money helpers.
6. Add unit tests in `internal/hotel`. Add an e2e test if the cloud or the
   link is involved.
7. Update README.md and the "Next" list.

### Add a new cloud→hotel call
1. Add a `Method...` constant and its params type to `internal/link/link.go`.
2. Handle the method in the edge request dispatcher in `internal/edge/link.go`.
3. Call it from the cloud with `s.hub.Call(ctx, tenantID, method, params,
   &result, timeout)`. Handle the offline error by showing the "paused"
   message, never by guessing.
4. Write an e2e test that covers both the online case and the offline case.

### Add something to the VPS control database
Add the migration in `internal/cloud/migrations/` and its functions in
`control.go`. For a cloud-only setting, add it to `owner.go`, the owner
dashboard (`owner_web/index.html`) and the README.

### Add a message or alert
- **Guest messages:** `internal/cloud/guestmsg.go`.
  - Keep each SMS to one part of 160 characters or fewer, using GSM
    characters only: write "N" instead of "₦".
  - Owners can switch guest messages off with `notify_guests`.
- **Owner alerts:** `internal/cloud/alerts.go`, sent through Telegram.
- Both are queued and retried, and must never block a booking.

## 7. Testing guide

- **`internal/hotel/hotel_test.go`.**
  - `newTestHotel(t, c)` takes a fake clock, `c := &clock{t: ...}`; move time
    with `c.advance(d)`.
  - `seed(t, h, "101", "102")` creates a room type with rooms.
  - Use real dates near the clock, and check exact kobo amounts.
- **`internal/e2e`.**
  - `startCloud(t)` and `startEdge(t, dir, cloudURL, code)` run both servers
    for real.
  - The lease and poll wait are shortened to 400 ms and 250 ms in tests.
  - Fakes: `newFakePaystack`, `newFakeSMTP`, `newFakeTelegram`, a fake Termii,
    and `tuya.StartFake`.
- **`auth.Iterations = 1000`** in test `init()` keeps password hashing fast.
  Production uses 600k iterations.
- **Every bug fix gets a test** that fails before the fix and passes after.

## 8. Definition of done

A change is finished only when all of these hold:

- [ ] `gofmt -l .` prints nothing, `go vet ./...` is clean, and
      `go test -count=1 -race ./...` passes.
- [ ] The new behaviour has tests. If it touches the cloud or the link,
      there is an e2e test.
- [ ] Rules 1–14 still hold. Check replication (rule 4) and secrets (rule 5)
      in particular.
- [ ] Migrations are new files and work on a database that already has data.
- [ ] The UI works in a 1280px-wide window and on a phone. It loads no
      outside assets, and the browser console shows no errors.
- [ ] README.md is updated: features, env vars and the "Next" list.
- [ ] Commits are small, with messages that explain *why*.

## 9. Current state and what's next

**Built and tested:**
- sign-up and pairing;
- online booking that pauses while the hotel is offline;
- holds and confirmation;
- Paystack, including split payments via subaccounts, webhooks and refund
  flags;
- the staff app: front desk, bills, housekeeping, bar and restaurant with
  charge-to-room, kitchen display, stock and reports;
- the owner dashboard;
- Telegram alerts;
- guest SMS and email confirmations;
- weekend, seasonal and tax pricing;
- import from the old MySQL system;
- Tuya room power;
- restoring a hotel PC from the VPS;
- Windows and Linux service files.

**Not yet proven in the real world** (only tested against fakes):
- real Tuya devices,
- real Termii, SMTP and Paystack accounts,
- the Windows installer on a real PC,
- a build with `modernc.org/sqlite` (`go.sum` may be missing; see section 4).

**What's next: see `BACKLOG.md`.** It lists every remaining task (T01–T46),
covering features the old Python system had, launch needs and the roadmap.
Each task has its priority, its dependencies, what to build, and when it
counts as done. It also explains how to claim a task so that two agents never
work on the same one. Do P0 tasks first.

## 10. How to work with the owner

- The owner is a hotel software operator in Nigeria. Write to them in plain
  English, without jargon, and give amounts in naira.
- Ask before making product decisions that are hard to reverse: pricing
  rules, what guests see, anything about money or refunds, deleting data, or
  new dependencies or paid services.
- Never commit secrets: `.env` files, `devices.json`, real API keys,
  databases. `.gitignore` covers the usual ones; check `git status` before
  committing.
- Work on a branch (`feature/<name>` or `fix/<name>`) and open a pull request
  into `main`. Keep `main` deployable.
- If you can't test something for real, say so clearly in the pull request.
