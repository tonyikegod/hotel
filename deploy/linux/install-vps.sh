#!/usr/bin/env bash
# install-vps.sh: install or update the HMS platform (hms cloud) on an Ubuntu
# VPS that may already run other sites behind Caddy.
#
#     sudo bash install-vps.sh            # install, or update to the newest main
#     sudo hms-update                     # the same, once installed (no copying)
#
# Settings (optional, as environment variables):
#     DOMAIN=ghms.ng   PORT=8090   BRANCH=main   AUTO_UPDATE=1
#
# Automatic updates: the install adds a timer that runs "hms-update --auto"
# every 15 minutes. That does nothing unless main on GitHub has a new commit
# whose GitHub checks (tests) have all passed; then it updates as below. While
# a hotel or photo import is running, no update starts: it waits for the end.
# Turn it off with: sudo systemctl disable --now hms-update.timer
#
# What it does, in order. It stops at the first problem.
#   1. Checks the port is free (another site may already use 8080).
#   2. Installs Go into /usr/local/go if needed (checksum checked).
#   3. Downloads the code into /opt/hms-src and builds /usr/local/bin/hms.
#   4. Creates the hms user, /var/lib/hms and /etc/hms/env (with a new
#      HMS_SECRET) if they don't exist. Existing settings are never changed.
#   5. On an update, backs up every database first (/var/lib/hms/backups).
#   6. Writes the systemd service and (re)starts it, then checks it answers.
#   7. Adds the platform to Caddy without touching other sites: on-demand
#      certificates, so each hotel's address gets its own certificate the
#      first time it's visited. Caddy asks HMS (/tls/allow) first, so only
#      real hotel addresses get one. The old Caddyfile is kept, and restored
#      if the new one doesn't validate.
#   8. Says whether DNS for the domain points here yet.
#   9. Installs the hms-update command and the automatic update timer.
#  10. Keeps our own map of Nigeria in /var/lib/hms/map, refreshed monthly. A
#      problem here never stops an update: pages show the outside map instead.
set -euo pipefail

DOMAIN=${DOMAIN:-ghms.ng}
PORT=${PORT:-8090}
BRANCH=${BRANCH:-main}
AUTO_UPDATE=${AUTO_UPDATE:-1}
GITHUB=tonyikegod/hotel
REPO=https://github.com/$GITHUB.git
GOVER=1.24.7
SRC=/opt/hms-src
DATA=/var/lib/hms
ENVF=/etc/hms/env
UNIT=/etc/systemd/system/hms.service
CADDYFILE=/etc/caddy/Caddyfile
STAMP=$(date +%Y%m%d-%H%M%S)
DEPLOYED=/etc/hms/deployed-commit
AUTO=0
[ "${1:-}" = "--auto" ] && AUTO=1
export HOME=${HOME:-/root} # Go needs it for its download cache, also under systemd

say() { printf '\n==> %s\n' "$*"; }
die() { printf '\nSTOPPED: %s\n' "$*" >&2; exit 1; }

[ "$(id -u)" -eq 0 ] || die "run with sudo"

# importing: is the import worker busy? (T88) A hotel or photo import is never
# disturbed: an update changes the program and its databases, so it waits.
importing() {
	case "$(systemctl is-active hms-directory.service 2>/dev/null)" in
	active | activating | reloading | deactivating) return 0 ;;
	esac
	pgrep -f '/hms directory ' >/dev/null 2>&1
}

# checks_passed COMMIT: have all GitHub checks (the tests) passed for it?
checks_passed() {
	curl -fsSL -m 20 -H "Accept: application/vnd.github+json" \
		"https://api.github.com/repos/$GITHUB/commits/$1/check-runs?per_page=100" 2>/dev/null | python3 -c '
import json, sys
try:
    runs = json.load(sys.stdin).get("check_runs", [])
except ValueError:  # GitHub unreachable or no such commit: wait for next time
    sys.exit(1)
ok = runs and all(r["status"] == "completed" and r["conclusion"] in ("success", "skipped", "neutral") for r in runs)
sys.exit(0 if ok else 1)'
}

# Which commit to build: the newest on the branch, fixed now so the one
# checked is the one built.
TARGET=""
if [ -d "$SRC/.git" ]; then
	git -C "$SRC" fetch -q origin "$BRANCH"
	TARGET=$(git -C "$SRC" rev-parse "origin/$BRANCH")
	if [ "$AUTO" = 1 ]; then
		[ "$(cat "$DEPLOYED" 2>/dev/null)" = "$TARGET" ] && exit 0 # up to date: say nothing
		if ! checks_passed "$TARGET"; then
			echo "New code ${TARGET:0:7} hasn't passed its GitHub checks yet (or they failed): not updating."
			exit 0
		fi
		echo "Updating to ${TARGET:0:7}, which passed its GitHub checks."
	elif ! checks_passed "$TARGET"; then
		echo "NOTE: ${TARGET:0:7} hasn't passed its GitHub checks yet (or they failed). Updating anyway, as you ran this by hand."
	fi
fi

if importing; then
	[ "$AUTO" = 1 ] || die "an import is running. Wait until it has finished (Admin, Import centre), then run this again. Nothing was changed."
	echo "An import is running, so this update waits. It is tried again in 15 minutes."
	exit 0
fi

say "1. Is port $PORT free?"
if ss -ltnp "sport = :$PORT" 2>/dev/null | grep -q LISTEN; then
	if ss -ltnp "sport = :$PORT" | grep -q '"hms"'; then
		echo "HMS already uses it (this is an update)."
	else
		ss -ltnp "sport = :$PORT"
		die "port $PORT is used by another program. Run again with PORT=<a free port>, e.g. PORT=8091"
	fi
else
	echo "Free."
fi

say "2. Go $GOVER"
if /usr/local/go/bin/go version 2>/dev/null | grep -q "go$GOVER "; then
	echo "Already installed."
else
	apt-get install -y -qq curl ca-certificates git python3 >/dev/null
	curl -fsSLo /tmp/go.tgz "https://go.dev/dl/go$GOVER.linux-amd64.tar.gz"
	want=$(curl -fsSL 'https://go.dev/dl/?mode=json&include=all' | python3 -c '
import json, sys
v = "go" + sys.argv[1]
for r in json.load(sys.stdin):
    if r["version"] == v:
        for f in r["files"]:
            if f["filename"] == v + ".linux-amd64.tar.gz":
                print(f["sha256"])' "$GOVER")
	[ -n "$want" ] || die "couldn't find Go's checksum"
	echo "$want  /tmp/go.tgz" | sha256sum -c - || die "Go download damaged"
	rm -rf /usr/local/go && tar -C /usr/local -xzf /tmp/go.tgz && rm /tmp/go.tgz
	/usr/local/go/bin/go version
fi

say "3. Code ($BRANCH) and build"
if [ -n "$TARGET" ]; then
	git -C "$SRC" checkout -q -f -B "$BRANCH" "$TARGET"
else
	git clone -q --branch "$BRANCH" "$REPO" "$SRC"
	TARGET=$(git -C "$SRC" rev-parse HEAD)
fi
git -C "$SRC" log -1 --format='Building %h (%ci): %s'
( cd "$SRC" && CGO_ENABLED=0 GOFLAGS=-trimpath /usr/local/go/bin/go build -o /usr/local/bin/hms.new ./cmd/hms )
/usr/local/bin/hms.new doctor -vps >/dev/null 2>&1 || true # it runs (settings may still be empty)
echo "Built."

say "4. User, data folder and settings"
id hms >/dev/null 2>&1 || useradd --system --home "$DATA" --shell /usr/sbin/nologin hms
install -d -o hms -g hms -m 750 "$DATA"
install -d -m 755 /etc/hms
if [ -f "$ENVF" ]; then
	echo "$ENVF exists: left as it is."
else
	umask 077
	cat > "$ENVF" <<EOF
# HMS settings. Only root can read this file. Restart after changes:
#   sudo systemctl restart hms
HMS_SECRET=$(openssl rand -hex 32)
# Payments (Paystack dashboard > Settings > API keys and webhooks):
#HMS_PAYSTACK_SECRET=
#HMS_PAYSTACK_WEBHOOK_SECRET=
# Owner alerts on Telegram:
#HMS_TELEGRAM_TOKEN=
#HMS_TELEGRAM_BOT=@YourBot
# Guest and sign-up SMS (Termii):
#HMS_TERMII_KEY=
#HMS_TERMII_SENDER=
#HMS_TERMII_CHANNEL=dnd
# Email:
#HMS_SMTP_HOST=
#HMS_SMTP_PORT=587
#HMS_SMTP_USER=
#HMS_SMTP_PASS=
#HMS_SMTP_FROM=bookings@$DOMAIN
# Until SMS is approved: show sign-up codes on screen; hotels that join are free.
#HMS_SIGNUP_TEST=1
# The public hotel guide, and claiming a hotel in it (docs/hotel-guide.md):
#HMS_DIRECTORY=1
#HMS_DIRECTORY_CLAIMS=1
# Tells Bing and others at once when directory pages change (docs/seo.md):
#HMS_INDEXNOW=1
# The Contact page:
#HMS_CONTACT_COMPANY=
#HMS_CONTACT_PHONE=
#HMS_CONTACT_WHATSAPP=
#HMS_CONTACT_EMAIL=
#HMS_CONTACT_ADDRESS=
#HMS_CONTACT_HOURS=
EOF
	chmod 600 "$ENVF"
	echo "Created $ENVF with a new HMS_SECRET. Fill in the others later."
fi

say "5. Backup before changing anything"
# No import may start from here until the new version answers. Building took a
# while, so look once more. Whatever happens, the worker's timer comes back.
if systemctl cat hms-directory.timer >/dev/null 2>&1; then
	trap 'systemctl start hms-directory.timer 2>/dev/null || true' EXIT
	systemctl stop hms-directory.timer 2>/dev/null || true
fi
if importing; then
	rm -f /usr/local/bin/hms.new
	[ "$AUTO" = 1 ] || die "an import has just started. Run this again when it has finished. Nothing was changed."
	echo "An import has just started, so this update waits. It is tried again in 15 minutes."
	exit 0
fi
if ls "$DATA"/*.db >/dev/null 2>&1; then
	B="$DATA/backups/before-update-$STAMP"
	install -d -o hms -g hms -m 750 "$B" "$B/tenants" "$B/guide"
	for db in "$DATA"/*.db "$DATA"/tenants/*.db "$DATA"/guide/guide.db; do
		[ -f "$db" ] || continue
		rel=${db#"$DATA"/}
		sqlite3 "$db" ".backup '$B/$rel'" 2>/dev/null || cp -p "$db" "$B/$rel"
	done
	chown -R hms:hms "$B"
	# The directory is large, so only the newest three copies of it are kept.
	ls -d "$DATA"/backups/before-update-*/guide 2>/dev/null | sort -r | tail -n +4 | while read -r old; do rm -f "$old/guide.db"; done
	echo "Saved to $B"
else
	echo "No data yet (first install)."
fi
[ -f /usr/local/bin/hms ] && cp -p /usr/local/bin/hms /usr/local/bin/hms.previous
mv /usr/local/bin/hms.new /usr/local/bin/hms

say "6. Service"
sed -e "s#hms.example.com#$DOMAIN#g" -e "s#127.0.0.1:8080#127.0.0.1:$PORT#" "$SRC/deploy/linux/hms.service" > "$UNIT"
systemctl daemon-reload
systemctl enable -q hms
systemctl restart hms
for _ in $(seq 30); do
	curl -fs "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1 && break
	sleep 1
done
if curl -fs "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1; then
	echo "$TARGET" > "$DEPLOYED"
	echo "HMS ${TARGET:0:7} is running on 127.0.0.1:$PORT."
else
	journalctl -u hms -n 30 --no-pager
	if [ -f /usr/local/bin/hms.previous ]; then
		mv /usr/local/bin/hms.previous /usr/local/bin/hms && systemctl restart hms
		die "the new version didn't start, so the previous one was put back (log above)"
	fi
	die "HMS didn't start (log above)"
fi

say "7. Caddy"
if ! command -v caddy >/dev/null; then
	echo "Caddy is not installed: install it, then run this again."
elif grep -q "ask http://127.0.0.1:$PORT/tls/allow" "$CADDYFILE" 2>/dev/null; then
	echo "Already set up for $DOMAIN."
else
	if grep -q "on_demand_tls" "$CADDYFILE" 2>/dev/null || grep -qE "^[[:space:]]*\{" <(grep -v '^[[:space:]]*#' "$CADDYFILE" | grep -v '^[[:space:]]*$' | head -1); then
		die "the Caddyfile already has global options; add the $DOMAIN blocks by hand (see $SRC/deploy/linux/Caddyfile)"
	fi
	cp -p "$CADDYFILE" "$CADDYFILE.before-hms-$STAMP"
	{
		cat <<EOF
# Added by HMS install-vps.sh ($STAMP). Hotel addresses get their own
# certificate on first visit; HMS confirms each one is a real hotel first.
{
	on_demand_tls {
		ask http://127.0.0.1:$PORT/tls/allow
	}
}

EOF
		cat "$CADDYFILE.before-hms-$STAMP"
		cat <<EOF

# HMS platform ($DOMAIN)
$DOMAIN, www.$DOMAIN {
	encode zstd gzip
	reverse_proxy 127.0.0.1:$PORT
}

*.$DOMAIN {
	tls {
		on_demand
	}
	encode zstd gzip
	reverse_proxy 127.0.0.1:$PORT
}
EOF
	} > "$CADDYFILE"
	if caddy validate --config "$CADDYFILE" --adapter caddyfile >/dev/null 2>&1; then
		caddy fmt --overwrite "$CADDYFILE" >/dev/null 2>&1 || true
		systemctl reload caddy
		echo "Caddy updated and reloaded. The old file is $CADDYFILE.before-hms-$STAMP"
	else
		caddy validate --config "$CADDYFILE" --adapter caddyfile || true
		cp -p "$CADDYFILE.before-hms-$STAMP" "$CADDYFILE"
		die "the new Caddyfile was rejected, so the old one was put back (nothing changed)"
	fi
fi

say "8. DNS"
here=$(curl -fs4 -m 5 https://api.ipify.org 2>/dev/null || hostname -I | awk '{print $1}')
for name in "$DOMAIN" "test.$DOMAIN"; do
	got=$( (getent ahostsv4 "$name" || true) | awk 'NR==1{print $1}') # no record yet is not an error
	if [ "$got" = "$here" ]; then
		echo "$name -> $got  (good)"
	else
		echo "$name -> ${got:-nothing}  (should be $here)"
	fi
done

say "9. Updates from GitHub"
cat > /usr/local/bin/hms-update <<UPDATER
#!/bin/sh
# Updates HMS from GitHub ($GITHUB, $BRANCH) with the newest install script.
# "hms-update --auto" is what the timer runs: it updates only when there is
# new code that passed its GitHub checks.
set -e
git -C $SRC fetch -q origin $BRANCH
git -C $SRC checkout -q -f -B $BRANCH origin/$BRANCH
DOMAIN=$DOMAIN PORT=$PORT BRANCH=$BRANCH AUTO_UPDATE=$AUTO_UPDATE exec bash $SRC/deploy/linux/install-vps.sh "\$@"
UPDATER
chmod 755 /usr/local/bin/hms-update
echo "Update by hand any time with: sudo hms-update"
if [ "$AUTO_UPDATE" = 1 ]; then
	cat > /etc/systemd/system/hms-update.service <<UNITFILE
[Unit]
Description=Update HMS from GitHub when $BRANCH has new code that passed its checks
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
Environment=HOME=/root
Nice=10
ExecStart=/usr/local/bin/hms-update --auto
UNITFILE
	cat > /etc/systemd/system/hms-update.timer <<UNITFILE
[Unit]
Description=Check GitHub for HMS updates every 15 minutes

[Timer]
OnBootSec=5min
OnUnitActiveSec=15min
RandomizedDelaySec=60

[Install]
WantedBy=timers.target
UNITFILE
	systemctl daemon-reload
	systemctl enable -q --now hms-update.timer
	echo "Automatic updates: on (every 15 minutes, only code that passed its checks)."
	echo "See what they did: journalctl -u hms-update -n 50"
fi

say "10. Our own map of Nigeria"
PMTILES=1.31.2
PMTILES_SHA=3ed7dbf4ec2e6dfe5e25b6f70d1ffc932729f93c86db353bf514dd71010a312f
setup_map() {
	local tool=/usr/local/lib/hms/pmtiles map="$DATA/map/nigeria.pmtiles" tmp
	[ "$(uname -m)" = x86_64 ] || { echo "This processor isn't supported for the map yet."; return 1; }
	if [ "$(cat "$tool.version" 2>/dev/null)" != "$PMTILES" ]; then
		tmp=$(mktemp -d) || return 1
		curl -fsSL -m 300 -o "$tmp/t.tgz" "https://github.com/protomaps/go-pmtiles/releases/download/v$PMTILES/go-pmtiles_${PMTILES}_Linux_x86_64.tar.gz" &&
			echo "$PMTILES_SHA  $tmp/t.tgz" | sha256sum -c - >/dev/null &&
			tar xzf "$tmp/t.tgz" -C "$tmp" pmtiles &&
			install -d -m 755 /usr/local/lib/hms &&
			install -m 755 "$tmp/pmtiles" "$tool" &&
			echo "$PMTILES" > "$tool.version" || { rm -rf "$tmp"; echo "The map tool couldn't be installed."; return 1; }
		rm -rf "$tmp"
	fi
	install -m 755 "$SRC/deploy/linux/update-map.sh" /usr/local/bin/hms-map-update || return 1
	install -d -o hms -g hms -m 750 "$DATA/map" || return 1
	cat > /etc/systemd/system/hms-map.service <<UNITFILE || return 1
[Unit]
Description=Fetch a fresh map of Nigeria for HMS
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
User=hms
Group=hms
Environment=DATA=$DATA
Nice=15
IOSchedulingClass=idle
TimeoutStartSec=2h
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=$DATA
PrivateTmp=true
ExecStart=/usr/local/bin/hms-map-update
UNITFILE
	cat > /etc/systemd/system/hms-map.timer <<UNITFILE || return 1
[Unit]
Description=Refresh the HMS map of Nigeria every month

[Timer]
OnCalendar=monthly
RandomizedDelaySec=12h
Persistent=true

[Install]
WantedBy=timers.target
UNITFILE
	systemctl daemon-reload && systemctl enable -q --now hms-map.timer || return 1
	# A map downloaded by hand into /root/map is used, if it is a good one.
	if [ ! -f "$map" ] && [ -f /root/map/nigeria.pmtiles ] && /usr/local/bin/hms-map-update --check /root/map/nigeria.pmtiles; then
		chown hms:hms /root/map/nigeria.pmtiles && chmod 644 /root/map/nigeria.pmtiles && mv /root/map/nigeria.pmtiles "$map" || return 1
		echo "Moved your map from /root/map into place."
	fi
	if [ -f "$map" ]; then
		echo "In use: $(du -h "$map" | cut -f1), from $(date -r "$map" +%F). Refreshed every month."
	else
		systemctl start --no-block hms-map.service || return 1
		echo "Downloading it now in the background (about 1.3 GB). Until then pages show the outside map."
		echo "See how it went: journalctl -u hms-map -n 20"
	fi
}
setup_map || echo "NOTE: our own map isn't set up; pages show the outside map. Everything else is fine."

say "11. Hotel guide imports"
# A worker of its own (T77): it looks for waiting imports every minute, runs
# as the hms user at low priority, and never runs twice at once.
setup_guide() {
	install -d -o hms -g hms -m 750 "$DATA/guide" "$DATA/guide/inbox" || return 1
	install -m 755 "$SRC/deploy/linux/import-hotels.sh" /usr/local/bin/hms-hotels || return 1
	cat > /etc/systemd/system/hms-directory.service <<UNITFILE || return 1
[Unit]
Description=Do waiting HMS hotel guide imports

[Service]
Type=oneshot
User=hms
Group=hms
Nice=15
IOSchedulingClass=idle
MemoryMax=600M
TimeoutStartSec=6h
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
PrivateNetwork=true
ReadWritePaths=$DATA/guide
ExecStart=/usr/local/bin/hms directory -data $DATA -work
UNITFILE
	cat > /etc/systemd/system/hms-directory.timer <<UNITFILE || return 1
[Unit]
Description=Look for waiting HMS hotel guide imports

[Timer]
OnBootSec=3min
OnUnitInactiveSec=1min

[Install]
WantedBy=timers.target
UNITFILE
	systemctl daemon-reload && systemctl enable -q --now hms-directory.timer || return 1
	echo "Put finished export files in $DATA/guide/inbox, then start the import in the admin console."
}
setup_guide || echo "NOTE: the hotel guide's import worker isn't set up. Everything else is fine."
[ "$AUTO" = 1 ] && exit 0

cat <<EOF

Done. Next:
  * If DNS isn't good above, add these at your domain registrar:
        A   $DOMAIN     $here
        A   *.$DOMAIN   $here
  * Create your platform admin login (asks for a password):
        sudo -u hms /usr/local/bin/hms cloud -data $DATA -create-admin you@example.com
  * Fill in Paystack, SMS and email in $ENVF, then: sudo systemctl restart hms
  * Updates now come from GitHub by themselves. To update at once: sudo hms-update
EOF
