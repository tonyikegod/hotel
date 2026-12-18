#!/usr/bin/env bash
# import-hotels.sh: put the collected hotels on the platform's directory (T85).
# install-vps.sh installs it as hms-hotels. Run it as root on the VPS:
#
#     hms-hotels            back up, try it on a private copy, show the real
#                           numbers, ask, then put the hotels on the site.
#                           Run it again whenever the file has newer hotels.
#     hms-hotels status     where every record stands, and by state
#     hms-hotels photos     bring in the downloaded photos. They stay private
#                           until a person approves each one, with permission.
#     hms-hotels off        hide the directory at once. Nothing is deleted.
#     hms-hotels on         show it again
#     hms-hotels undo       hide it and bring the directory back as it was
#                           before the last run
#
# What it can't touch: hotels that joined, their logins, bookings, payments and
# settings are in other database files. They are backed up first, only read
# after that, and counted before and after.
set -euo pipefail

DOMAIN=${DOMAIN:-ghms.ng}
DATA=${DATA:-/var/lib/hms}
ENVF=${ENVF:-/etc/hms/env}
HMS=${HMS:-/usr/local/bin/hms}
UNIT=${UNIT:-/etc/systemd/system/hms.service}
SOURCE=${SOURCE:-/root/ghms-import-staging}
TEST_PORT=${TEST_PORT:-18093}
REPORT=${REPORT:-/root/ghms-hotels-report.txt}
LAST=${LAST:-/etc/hms/hotels-backup}
STAMP=$(date +%Y%m%d-%H%M%S)
PORT=${PORT:-$(grep -oE -- '-listen [0-9.]*:[0-9]+' "$UNIT" 2>/dev/null | grep -oE '[0-9]+$' || echo 8090)}
TOOLS="" STAGE="" TESTPID="" PAUSED=""

say() { printf '\n==> %s\n' "$*"; }
die() { printf '\nSTOPPED: %s\n' "$*" >&2; exit 1; }
as_hms() { (cd / && runuser -u hms -- "$@"); }
guide() { as_hms "$HMS" directory -data "${1}" "${@:2}"; }

clean() {
	[ -z "$TESTPID" ] || { kill "$TESTPID" 2>/dev/null || true; wait "$TESTPID" 2>/dev/null || true; }
	[ -z "$STAGE" ] || rm -rf "$STAGE"
	[ -z "$TOOLS" ] || rm -rf "$TOOLS"
	[ -z "$PAUSED" ] || systemctl start $PAUSED >/dev/null 2>&1 || true
}
trap clean EXIT

[ "$(id -u)" -eq 0 ] || die "run this as root"
[ -x "$HMS" ] || die "HMS isn't installed here. This is for the ghms.ng server"
[ -f "$DATA/control.db" ] || die "$DATA/control.db isn't here. This is for the ghms.ng server"
exec 9>"/run/lock/hms-hotels" || true
flock -n 9 || die "hms-hotels is already running in another window"

# Nothing else may restart HMS or start an import meanwhile. What was running is
# started again at the end.
for x in hms-update.timer hms-directory.timer; do
	if systemctl is-active -q "$x" 2>/dev/null; then PAUSED="$PAUSED $x"; systemctl stop "$x" || true; fi
done
! systemctl is-active -q hms-update.service 2>/dev/null || die "HMS is updating itself right now. Run this again in five minutes"
TOOLS=$(mktemp -d)
cat > "$TOOLS/t.py" <<'PY'
import sys, os, sqlite3, json, re, html, time, urllib.request, urllib.parse, urllib.error

def copy(src, dst):
    """A whole copy of a database, taken safely while a program uses it."""
    a = sqlite3.connect('file:' + urllib.parse.quote(src) + '?mode=ro', uri=True, timeout=60)
    b = sqlite3.connect(dst)
    a.backup(b); a.close()
    b.execute('pragma journal_mode=delete')
    ok = b.execute('pragma integrity_check').fetchone()[0]
    b.close()
    if ok != 'ok': sys.exit('the copy of ' + src + ' is damaged: ' + ok[:200])

def kept(data):
    """What must never go down: hotels that joined, and their bookings and money."""
    n = {}
    c = sqlite3.connect('file:' + data + '/control.db?mode=ro', uri=True, timeout=60)
    for t in ('tenants', 'owners', 'payments', 'subscriptions', 'listings'):
        n[t] = c.execute('select count(*) from ' + t).fetchone()[0]
    n['payment settings'] = c.execute("select count(*) from tenants where paystack_subaccount!=''").fetchone()[0]
    c.close()
    n['bookings'] = 0
    d = data + '/tenants'
    for f in sorted(os.listdir(d)) if os.path.isdir(d) else []:
        if f.endswith('.db'):
            h = sqlite3.connect('file:' + d + '/' + f + '?mode=ro', uri=True, timeout=60)
            n['bookings'] += h.execute('select count(*) from bookings').fetchone()[0]; h.close()
    return n

def photos(folder):
    good = other = hotels = 0
    if not os.path.isdir(folder): return print('  There is no photo folder yet.')
    for e in os.scandir(folder):
        if not e.is_dir(): continue
        mine = 0
        for f in os.scandir(e.path):
            x = os.path.splitext(f.name)[1].lower()
            if x in ('.jpg', '.jpeg', '.png') and not f.name.startswith('.'): mine += 1
            elif x in ('.webp', '.avif', '.gif', '.heic'): other += 1
        good += mine; hotels += mine > 0
    print(f'  {good:,} photos of {hotels:,} hotels have arrived' + (f', and {other:,} in a format we can\'t use yet' if other else '') + '.')

def site(base, host, db):
    """Open the pages a guest would, and compare them with the records."""
    g = sqlite3.connect('file:' + db + '?mode=ro', uri=True, timeout=60)
    want = dict(g.execute("select state,count(*) from hotels where lifecycle='published' and tenant_id is null group by state"))
    total, bad = sum(want.values()), []
    op = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    def get(path):
        r = urllib.request.Request(base + path, headers={'Host': host, 'User-Agent': 'hms-hotels check', 'X-Forwarded-For': '127.0.0.1'})
        for again in range(3):
            try:
                with op.open(r, timeout=30) as a: return html.unescape(a.read().decode())
            except urllib.error.HTTPError as e:
                if e.code == 429 and again < 2: time.sleep(61); continue
                return 'ERROR %d' % e.code
            except OSError as e: return 'ERROR %s' % e
    def check(what, ok, why=''):
        print(('  GOOD  ' if ok else '  BAD   ') + what + ('' if ok else ': ' + why)); ok or bad.append(what)
    home = get('/')
    check(f'the home page says {total:,} hotels', f'{total:,} hotel' in home and 'Hotels by state' in home, home[:80].replace('\n', ' '))
    s = get('/directory')
    n = len(re.findall(r'<li><a href="/directory/', s))
    check('states come 12 to a page, 4 pages', n == 12 and 'Page 1 of 4' in s and get('/directory?page=4').count('<li><a href="/directory/') == 1, f'{n} on the first page')
    check('each state shows its real total', json.loads(get('/api/directory/states') or '{}') == want, 'the totals differ from the records')
    if want:
        st = max(want, key=want.get); u = '/directory/' + urllib.parse.quote(st)
        one, two = get(u), get(u + '?page=2')
        names = lambda p: re.findall(r'<h2><a href="(/directory/hotel/\d+/[^"]*)">([^<]+)</a>', p)
        a, b = names(one), names(two)
        check(f'{st} opens, 24 hotels to a page', len(a) == min(24, want[st]) and (want[st] <= 24 or b and a[0] != b[0]), f'{len(a)} hotels on the page')
        if a:
            h = get(a[0][0])
            check('a hotel has its own page, as directory only', 'online booking is not available' in h and '"@type":"Hotel"' in h.replace(' ', '') and 'canonical' in h, h[:80])
            check('nobody can book it or pay for it', 'View rooms' not in h and 'Book now' not in h and 'name="pay"' not in h, 'a booking button is on the page')
            hid = a[0][0].split('/')[3]
            c = get('/claim/' + hid)
            check('a claim never asks for a phone number', 'type="tel"' not in c and 'name="phone"' not in c, 'there is a phone box')
            f = get('/find?q=' + urllib.parse.quote(a[0][1] + ' ' + st.replace('FCT', 'Abuja')))
            check('search finds it', a[0][1] in f, a[0][1])
            check('the site map lists hotels', get('/sitemap-directory/0.xml').count('<loc>') > 0)
    print(f'\n  {"Everything is right." if not bad else "PROBLEMS: " + "; ".join(bad)}')
    sys.exit(1 if bad else 0)

w = sys.argv[1]
if w == 'copy': copy(sys.argv[2], sys.argv[3])
elif w == 'kept': print(json.dumps(kept(sys.argv[2])))
elif w == 'same':
    a, b = json.loads(sys.argv[2]), json.loads(sys.argv[3])
    less = [k for k in a if b[k] < a[k]]
    print('  ' + ', '.join(f'{v:,} {k}' for k, v in b.items()))
    if less: sys.exit('FEWER THAN BEFORE: ' + ', '.join(less))
elif w == 'photos': photos(sys.argv[2])
elif w == 'site': site(*sys.argv[2:5])
elif w == 'env':
    f, pairs = sys.argv[2], [x.split('=', 1) for x in sys.argv[3:]]
    L = open(f).read().split('\n')
    for k, v in pairs:
        at = [i for i, l in enumerate(L) if re.match(r'\s*#?\s*' + k + '=', l)]
        for i in reversed(at[1:]): del L[i]
        if at: L[at[0]] = k + '=' + v
        else: L.insert(len(L) - (L[-1] == ''), k + '=' + v)
    with open(f, 'r+') as o: o.seek(0); o.write('\n'.join(L)); o.truncate()
PY
t() { python3 "$TOOLS/t.py" "$@"; }

restart() {
	systemctl restart hms
	for _ in $(seq 40); do
		curl -fs "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1 && return 0
		sleep 1
	done
	return 1
}

# show 1|0: the directory on or off, and the old settings back if HMS won't start.
show() {
	cp -p "$ENVF" "$ENVF.before-hotels"
	if [ "$1" = 1 ]; then t env "$ENVF" HMS_DIRECTORY=1 HMS_DIRECTORY_CLAIMS=1; else t env "$ENVF" HMS_DIRECTORY=0; fi
	restart && return 0
	cp -p "$ENVF.before-hotels" "$ENVF"
	restart || true
	die "HMS didn't start with the new settings, so the old ones are back. Send this: journalctl -u hms -n 30"
}

guide "$DATA" -counts >/dev/null 2>&1 || die "this server's HMS is older than this command. Run: sudo hms-update"

case "${1:-run}" in
status)
	guide "$DATA" -counts
	grep -qE '^\s*HMS_DIRECTORY=1' "$ENVF" && echo "The directory is ON for the public." || echo "The directory is OFF for the public."
	exit ;;
off) show 0; echo "The directory is hidden. Nothing was deleted. Show it again with: hms-hotels on"; exit ;;
on) show 1; echo "The directory is public again."; exit ;;
undo)
	B=$(cat "$LAST" 2>/dev/null) && [ -f "$B/guide/guide.db" ] || die "there is no earlier run to undo"
	echo "This hides the directory and brings it back as it was before the last run: $B"
	echo "Claims, reports and checks made on listed hotels since then are put aside with it."
	read -r -p "Type YES to undo: " a < /dev/tty; [ "$a" = YES ] || die "nothing was changed"
	systemctl stop hms-directory.service 2>/dev/null || true
	t env "$ENVF" HMS_DIRECTORY=0
	systemctl stop hms
	mkdir -p "$DATA/guide/undone-$STAMP"
	for f in "$DATA"/guide/guide.db*; do mv "$f" "$DATA/guide/undone-$STAMP/"; done
	install -o hms -g hms -m 640 "$B/guide/guide.db" "$DATA/guide/guide.db"
	chown -R hms:hms "$DATA/guide/undone-$STAMP"
	restart || die "HMS didn't start. Send this: journalctl -u hms -n 30"
	echo "Undone. What was there is kept in $DATA/guide/undone-$STAMP"
	exit ;;
photos)
	[ -d "$SOURCE/images" ] || die "there is no folder $SOURCE/images"
	need=$(( $(du -sk "$SOURCE/images" | cut -f1) * 2 + 2000000 )); free=$(df --output=avail -k "$DATA" | tail -1)
	[ "$free" -gt "$need" ] || die "not enough space: $((need / 1048576)) GB needed, $((free / 1048576)) GB free"
	IN=$DATA/guide/inbox/photos; rm -rf "$IN"
	say "Copying the photos to where HMS can read them"
	cp -r "$SOURCE/images" "$IN"; chown -R hms:hms "$IN"; chmod -R u+rwX,go-rwx "$IN"
	guide "$DATA" -photo-list photos
	say "Checking each photo. 12,000 take about half an hour"
	guide "$DATA" -import images -file photos.jsonl || { rm -rf "$IN"; die "the photos weren't all read. Run it again: it goes on where it stopped"; }
	rm -rf "$IN" "$DATA/guide/inbox/photos.jsonl"
	echo
	echo "No photo is public. Approve them in the admin, Hotel guide, Photos, when you have the hotel's or the owner's permission."
	exit ;;
run | --yes) ;;
*) die "use: hms-hotels [status|photos|off|on|undo]" ;;
esac

# ---- put the hotels on the site ----
exec > >(tee "$REPORT") 2>&1
echo "Hotels for $DOMAIN, $(date)"
DB=$SOURCE/hotels.sqlite3
[ -s "$DB" ] || die "there is no hotel file at $DB, or it is empty"
free=$(df --output=avail -k "$DATA" | tail -1)
[ "$free" -gt 3000000 ] || die "less than 3 GB is free on this server"

say "1. A whole copy of the hotel file"
t copy "$DB" "$TOOLS/hotels.sqlite" || die "the hotel file isn't complete. If it is still being sent, wait for it to finish and run this again"
python3 - "$TOOLS/hotels.sqlite" <<'PY'
import sqlite3, sys
print(f"  Sound. {sqlite3.connect(sys.argv[1]).execute('select count(*) from hotels').fetchone()[0]:,} hotels in the file.")
PY
t photos "$SOURCE/images"

say "2. Back up everything first"
B=$DATA/backups/before-hotels-$STAMP
install -d -o hms -g hms -m 750 "$DATA/backups" "$B" "$B/tenants" "$B/guide"
t copy "$DATA/control.db" "$B/control.db"
for db in "$DATA"/tenants/*.db; do if [ -f "$db" ]; then t copy "$db" "$B/tenants/$(basename "$db")"; fi; done
t copy "$DATA/guide/guide.db" "$B/guide/guide.db"
install -m 600 "$ENVF" "$B/env"
chown -R hms:hms "$B"; chown root:root "$B/env"
BEFORE=$(t kept "$DATA")
echo "  Saved and checked: $B"
t same "$BEFORE" "$(t kept "$B")" || die "the backup doesn't match the live data"

say "3. Try it all on a private copy"
STAGE=$DATA/hotels-test-$STAMP
install -d -o hms -g hms -m 750 "$STAGE" "$STAGE/guide" "$STAGE/guide/inbox"
install -o hms -g hms -m 640 "$B/guide/guide.db" "$STAGE/guide/guide.db"
install -o hms -g hms -m 640 "$TOOLS/hotels.sqlite" "$STAGE/guide/inbox/hotels-$STAMP.sqlite"
guide "$STAGE" -import hotels -file "hotels-$STAMP.sqlite" || die "the file couldn't be imported. Nothing on the site was changed"
guide "$STAGE" -publish-ready -basis "Trial on a private copy" -control "$B/control.db" || die "nothing on the site was changed"
echo
# A server of its own: no keys, no guests, nothing it could send.
(cd / && exec runuser -u hms -- env -i PATH="$PATH" HOME="$STAGE" HMS_SECRET="$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')" HMS_DIRECTORY=1 HMS_DIRECTORY_CLAIMS=1 \
	"$HMS" cloud -data "$STAGE" -listen "127.0.0.1:$TEST_PORT" -domain "$DOMAIN" -public-url "https://$DOMAIN" -trust-proxy -backup-dir off) >"$TOOLS/test.log" 2>&1 &
TESTPID=$!
for _ in $(seq 40); do curl -fs "http://127.0.0.1:$TEST_PORT/healthz" >/dev/null 2>&1 && break; sleep .5; done
t site "http://127.0.0.1:$TEST_PORT" "$DOMAIN" "$STAGE/guide/guide.db" || { tail -5 "$TOOLS/test.log"; die "the test copy isn't right. Nothing on the site was changed"; }
kill "$TESTPID" 2>/dev/null || true; wait "$TESTPID" 2>/dev/null || true; TESTPID=""
guide "$STAGE" -counts

BASIS="Facts only (name, address, facilities, kinds of room). Started with hms-hotels --yes on $(date +%F)"
if [ "${1:-run}" != --yes ]; then
	echo
	echo "PUBLIC is what $DOMAIN will show. The others stay private until someone puts the fact right or decides,"
	echo "in the admin: Hotel guide, Publishing. Each is listed as directory only, not as verified or registered."
	echo "Only facts are shown: names, addresses, facilities and kinds of room."
	echo "No photo, price, review or phone number is. By going on you confirm you may publish them."
	read -r -p "Type YES to put these hotels on $DOMAIN now: " a < /dev/tty || a=""
	[ "$a" = YES ] || die "nothing on the site was changed. The backup is in $B"
	BASIS="Facts only (name, address, facilities, kinds of room). The owner confirmed on the server on $(date +%F) that they may be published"
fi

say "4. The real thing"
install -d -o hms -g hms -m 750 "$DATA/guide/inbox"
install -o hms -g hms -m 640 "$TOOLS/hotels.sqlite" "$DATA/guide/inbox/hotels-$STAMP.sqlite"
echo "$B" > "$LAST"
guide "$DATA" -import hotels -file "hotels-$STAMP.sqlite" || die "the import stopped. Guests see no change. Undo it with: hms-hotels undo"
guide "$DATA" -publish-ready -basis "$BASIS" -control "$DATA/control.db" || die "publishing stopped. Undo it with: hms-hotels undo"
rm -f "$DATA/guide/inbox/hotels-$STAMP.sqlite"
show 1

say "5. Check the live server"
if ! t site "http://127.0.0.1:$PORT" "$DOMAIN" "$DATA/guide/guide.db"; then
	show 0
	die "the live pages weren't right, so the directory was hidden again. Undo the rest with: hms-hotels undo"
fi
echo
echo "Hotels that joined, and their bookings and money:"
t same "$BEFORE" "$(t kept "$DATA")" || { show 0; die "something is missing, so the directory was hidden again. The backup is in $B"; }

say "6. Done"
guide "$DATA" -counts
cat <<EOF

The hotels are on https://$DOMAIN
  To hide them at once:     hms-hotels off
  To go back as before:     hms-hotels undo
  After the file grows:     hms-hotels        (updates, never doubles)
  This report is kept in    $REPORT
EOF
