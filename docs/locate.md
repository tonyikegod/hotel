# Finding hotels' positions on the map (T111)

The directory has about 11,000 hotels and none has a checked position yet. The
position finder looks each one up in our own copy of OpenStreetMap and
proposes a position with the evidence for it. **It never approves anything.**
A person approves each position in the hotel checker, as before.

The goal is as many *correct* positions as possible, not a position for every
hotel. A hotel the map can't place stays without one.

## What it promises

- **Offline.** The Nigeria extract is turned once into a small index file.
  Every hotel is then looked up in that file. No outside service is asked, the
  big file is not read again for each hotel, and nothing costs money.
- **Never a town's middle.** A town or city is never given as a hotel's
  place. Positions within 150 m of a town centre we know are refused, and
  "Warri" alone in an address finds nothing.
- **Candidates are kept apart.** Results stay in the run until a super
  administrator applies it. Applying adds them to `pins` as candidates with
  their class and evidence. Only an approved pin goes into `hotels.lat_e6`.
- **Only approved positions measure distance.** "Hotels near me" (T109)
  measures only from positions a person approved. A proposal never shows a
  distance, whatever its class.
- **Records are left alone.** Applying a run changes nothing in `hotels`:
  names, addresses, photos, publication and ownership stay as they were.
  A hotel with an approved position is never looked for. A record that
  changed after it was looked for is left out when the run is applied.
- **It can be undone.** Before applying, the directory database is copied to
  `<data>/guide/backups/before-locate-run-N-<time>.db`. "Take back" removes
  the run's candidates that nobody has decided yet. Positions a person
  approved or rejected stay, because they were a person's decision.

## The classes

| Class | Meaning | Proposed as | Can be approved |
|---|---|---|---|
| **Verified** | A person approved it (the console also counts those exact to the building) | — | (it is approved) |
| **High-confidence hotel match** | The map has a place to stay with this name (or an alternative name) in this town, and nothing points elsewhere. If the name is only nearly the same, the map's street or the web check must also agree. | building | yes, after a look |
| **Approximate: the street** | The hotel's street is on the map in this town, in one place. When the house number is on the map too, the position is that address. | street | yes, as "right street" |
| **Approximate: the area** | Only a part of town named in the address (a suburb, a quarter), or a street the address says the hotel is near. | area | **no**. Open the record and find the exact place. |
| **Conflicting evidence** | Two or more places fit: two hotels of that name far apart, a street or hotel of that name too far from the hotel's part of town, a street in several separate places, the map's street differs from ours, or the web check found it far away. Each place is proposed so a person can choose. | unknown | after choosing one, in the record |
| **Unmatched** | Neither the name nor a street of the address is on the map in this town. Names that are only partly alike are listed in the evidence for a person, never proposed. | — | — |

Each result keeps its evidence: the map element (an
`openstreetmap.org/node/…` link), why it fits, and what agrees with it.

### How a place name is read (T139)

- **States and known towns are never a part of town.** "Abuja" at the end of
  an address used to match Suleja, whose old name it is.
- **The hotel's part of town is a check.** When its town field is a suburb,
  village or town the map has in one place, a street or a hotel of the same
  name must be within 5 km of it (12 km of a town, 20 km of a city). Further
  away is a conflict, with the distance. When the map doesn't have that place,
  a street match says so and scores 30 instead of 40.
  This holds even when the street's name agrees: other parts of town can have
  a street of that name too.
- **A branch is not the main hotel.** "Annex", or a number at the end of a
  name, must agree too, or the match is a conflict.
- **Only the first street is the hotel's own.** If it isn't on the map,
  another street in the address gives the area, never the street.
- **Streets are also looked for** as road, expressway or highway ("Asaba-Agbor
  Hwy" and "Asaba-Agbor Expressway"), and by the map's other and old names.

## A second source: Overture Places (T140)

Overture Places is a free list of places that contains no OpenStreetMap data,
so a hotel both have is better evidence. `hms locate compare` puts it beside a
finished run. **It changes nothing**: no candidate, no position, only a file
for a person. On the scraper VPS (the tool needs Python; it is not part of
hms and nothing of it goes on the main VPS):

```bash
python3 -m venv /root/overture && /root/overture/bin/pip install overturemaps
cd /root && /root/overture/bin/overturemaps download --bbox=2.6,4.2,14.7,13.9 -f geojsonseq --type=place -o nigeria-places.geojsonseq
scp nigeria-places.geojsonseq root@107.174.37.20:/tmp/
```

On the main VPS, with the number of the finished run:

```bash
cd /tmp && sudo -u hms hms locate compare -data /var/lib/hms -run N -file /tmp/nigeria-places.geojsonseq -out /tmp/compare.csv
```

| Second source | Meaning |
|---|---|
| **good** | One place, with the hotel's name and also its phone or street |
| **name only** | One place with the name, nothing else agrees |
| **several** | More than one place fits |
| **doubtful** | It fits, but its point is shared by five or more places, or is far from the hotel's part of town, or it is closed for now |
| **not found** | None |

- Phones that several hotels or places give don't count. Places closed for
  good, abroad, or of another kind are left out.
- Its "confidence" says whether a place exists, not whether its point is right.
  Overture says most points in such lists are worked out from an address, so
  "good" can still be only the right street. Check on the satellite view.

### Its positions as proposals (T141)

On the pilot's 200 hotels (25 December 2026) it had 19 good fits, 17 of them
hotels our own map did not have as "high". So it can also be a run of its own:

```bash
sudo -u hms hms locate overture -data /var/lib/hms -pilot -file /tmp/nigeria-places.geojsonseq   # or -state Lagos, or nothing for all
sudo -u hms hms locate apply -data /var/lib/hms -run N -dry-run     # then without -dry-run
sudo -u hms hms locate undo -data /var/lib/hms -run N               # takes back what nobody decided yet
```

- **Good** fits are proposed as "high", with the source "Overture Places", its
  record's id and the lists it came from.
- **Needs a closer look** (`weak`, T143): a hotel with only the name, or with
  several places of the name. They have a list of their own and must be checked
  one by one, by address or a call. When our own map has the hotel at the same
  place, it is "high" instead. Doubtful ones stay out, with the reason.
- Running it again looks only for hotels without an approved or waiting
  Overture position, so an earlier applied run stays as it is.
- Where our own map has the hotel or its street too, agreement raises the score
  and disagreement makes a conflict. A house number that differs, or a place
  the source is unsure of, lowers it.
- **The person who approves says what they saw:** the hotel's building, or only
  the right street. Without that it can't be approved. After one approval, the
  hotel's other proposals no longer wait.
- **For the owner, before many are published:** the licences are CDLA
  Permissive 2.0, Apache 2.0 (Foursquare, with its notice) and CC0. Joined with
  OpenStreetMap data the ODbL may apply. Credits: overturemaps.org.

**A position right only to the street** is never a place to go to: distances
say "about", and directions, the shared link and the data for search engines
leave the point out. Google Maps then looks for the hotel by name.

## The hotel sends its own place (T144)

In a directory record, **Map position → Ask the hotel → Make a link**. You get
a message to copy, or to open in WhatsApp when the hotel has an approved mobile
number. **You send it yourself**: nothing goes out from the server.

- The hotel opens `/place/…` at its gate, taps "Use my current location",
  checks the pin, and gives a name and role. The link works once, for 14 days,
  and a new one ends the old one. Only a fingerprint of it is kept.
- What it sends waits under **Positions to check → Sent by the hotel**, first in
  the list. A person approves it. It is evidence, not proof: whoever has the
  link can send a position, and it never gives anyone the hotel.
- No link is made for a number that asked not to be messaged. Send it only to
  numbers you know are the hotel's, and don't send the same message to a long
  list: that is spam, and WhatsApp blocks numbers for it.

## The Pin desk (T145)

**Console → Pin desk** gives one hotel at a time beside our own map, for
hotels with a street address and no position. Published ones and big towns
come first; choose a state to stay in it.

- Two people never get the same hotel: it is kept for one person for 20
  minutes, then goes back in line.
- Tap the spot, use a suggestion, find a street, or paste a position. Say
  whether it is the building or only the street, and how you know.
- **It is approved at once,** because a person has just checked it. It is in
  the history under their name, and a record's position can be rejected later.
- "Put aside" (can't find it, wrong address, closed) hides it for two months.
  It changes nothing in the record.
- A hotel without a street address can't be placed until the record has one.
- Don't copy positions from Google Maps: its terms don't allow keeping them.
  "Find" asks our own map first, then the address search (`HMS_GEOCODER_URL`),
  one search for each press.

## Hotels without a position on the public map (T142)

The map in the directory (`/directory`, a state's or a town's page, "Show
map") counts every public hotel, whether or not its place is known:

- **Far out** (up to zoom 7): one number for each state, with all its hotels.
- **Closer in:** one number for each town or part of town, with its hotels
  that have no approved position. Approved ones are pins and leave the number.
- **The number is not a hotel's place,** and the page says so. It opens the
  list. No position is made up or saved: `internal/guide/areas.go` only finds
  the town in the map index, and remembers it while the server runs.
- A town the map doesn't have, or has twice, gets no number. The state's page
  says how many hotels that leaves out; the state's own number has them.
- Only published hotels count, as everywhere in the directory.

## Where every hotel stands (T148)

Hotel checker → Map positions → **Where every hotel stands** gives each hotel
exactly one outcome, the first that fits:

| Outcome | Meaning |
|---|---|
| Needs an audit | The stored position and the approval or address don't agree |
| Building, street approved | A person approved it, and how exact |
| No street address | No position can be approved until it has one |
| Waiting for a person | An address and at least one proposed position |
| Nothing proposed | An address, and no source has it |

So a row adds up to its hotels. "Public hotels" are what guests see in the
directory; "Not public yet" are the other records. Registered hotels are in
neither. What each source proposes is a table of its own, because one hotel
can be in several. Each number opens its list. The rules are in one place,
`outcomesSQL` in `internal/guide/coverage.go`.

## What a review can and can't do (T149)

These hold on every way to decide a position: the lists, the record and the
Pin desk. They are in `decidePin` in `internal/guide/review.go`.

- The checks and the change are one step. Of two people deciding at the same
  moment, one is told it was already done.
- A decision names the version the person saw. When the position, or the
  hotel's name, address or place, changed since then, it is refused.
- For each hotel the person says what they saw: the building, or only the
  street. Two positions of one hotel can't be approved together.
- A hotel with an approved position keeps it. Another takes its place, or it
  leaves the map, only from its record, as a correction with a reason. The
  history says what was there.
- What the source said stays in `evidence` and `proposed_precision`. The
  reviewer's words are in `review_note`. Before T149 they were written over it.

## Where the data comes from

- **OpenStreetMap**, Nigeria extract (for example Geofabrik's
  `nigeria-latest.osm.pbf`). © OpenStreetMap contributors, ODbL 1.0. The
  console and the index carry the attribution.
  **For the owner to decide:** positions taken from OpenStreetMap and
  published on our pages are data derived from the ODbL database. Read the
  ODbL's share-alike terms before publishing many of them, and decide whether
  to keep the attribution on hotel pages that show one.
- **The hotel checker's web check (T90)**, which already proposes positions
  that a hotel's own pages state, with the page. The finder uses these only as
  evidence: one within 300 m agrees, one over 2 km away makes a conflict.
- **Not used:**
  - The public Nominatim service: its policy discourages bulk geocoding, and
    allows one request a second at most, from one machine.
  - Commercial geocoders: they cost money, and their terms limit keeping
    results and using them on other maps. Ask the owner before adding one.
  - AI: no coordinates are made up.

## How it works

1. **`hms locate index`**, on the server with the map file and the memory
   (the scraper VPS). It reads the extract twice with several workers:
   - first the names: places to stay, named streets, addresses with a house
     number, towns, suburbs and other areas, LGAs, landmarks and named
     buildings;
   - then only the points those ways need.

   It writes `osm-index.db`: one row per feature, with a word index. The
   standard library reads the file; there is no new dependency.
2. **A run** is a list of hotels in `locate_items` (migration
   `0009_locate.sql`). Workers take hotels from it in batches. Each result is
   saved as soon as a batch is done. The list survives a restart: hotels taken
   by a worker that stopped go back in line after 5 minutes. A hotel that keeps
   failing is given up after 3 tries, with the reason. One run is open at a
   time. Within a run, each hotel appears once.
3. **Applying** checks each result again (see "What it promises"), copies
   the directory, and adds the candidates in one transaction. The history
   (`audit`) records who did what, with the numbers.
4. **Review** is in the console: Hotel checker → Map positions → Positions
   to check. Choose a class and a state, open each on the map, tick the right
   ones, say for each whether you saw the building or the street, write how
   you checked them and approve. Each is decided exactly as if
   it were done alone (`DecidePin`): the hotel needs a street address, and
   only a building or street position can be approved.

On the VPS the website works through an open run by itself, with the run's
number of workers, resting between batches so guests come first. The
command `hms locate run` does the same from a terminal, on either server.
Both can run at once: each takes its own hotels.

## Install and run

On the **scraper VPS** (Linux, 2 GB of free memory is plenty for Nigeria):

```bash
# the same hms binary as the VPS (GOOS=linux go build -o hms ./cmd/hms)
curl -LO https://download.geofabrik.de/africa/nigeria-latest.osm.pbf
./hms locate index -pbf nigeria-latest.osm.pbf -out osm-index.db -workers 2
scp osm-index.db root@ghms.ng:/var/lib/hms/guide/osm-index.db.new
```

On the **main VPS**:

```bash
sudo chown hms:hms /var/lib/hms/guide/osm-index.db.new
sudo mv /var/lib/hms/guide/osm-index.db.new /var/lib/hms/guide/osm-index.db   # read again by itself
```

`HMS_OSM_INDEX` in `/etc/hms/env` gives another place for the file.

### The pilot (do this first)

In the console: **Hotel checker → Map positions → Look for positions**, keep
"Pilot first" ticked and press Start. That is 200 hotels with a street
address, 50 each from Delta, FCT, Lagos and Rivers, always the same ones. Or
from a terminal:

```bash
sudo -u hms hms locate start -data /var/lib/hms -pilot
sudo -u hms tools/locate/monitor.sh /var/lib/hms 10        # live progress, CPU and memory; Ctrl-C leaves the run going
```

When it has finished:

```bash
sudo -u hms hms locate sample -data /var/lib/hms -run 1 -n 25 -out /tmp/pilot-sample.csv
# open the file; check each row on the map link (satellite view, the hotel's own site, a call);
# write yes, no or unsure in the last column
hms locate accuracy -file /tmp/pilot-sample.csv
sudo -u hms hms locate apply -data /var/lib/hms -run 1 -dry-run   # or "Try applying" in the console
sudo -u hms hms locate apply -data /var/lib/hms -run 1            # or "Apply"
```

Record in the pull request or `docs/decisions.md`:

| Measure | Where it comes from |
|---|---|
| Hotels in each class | `hms locate status`, or the console |
| Wrong high-confidence matches (false matches) | `hms locate accuracy`: the share "wrong" in the row "high" |
| Right street, wrong street | `accuracy`, row "street" |
| Hotels a second, time per hotel | the last lines of `hms locate run`, or "hotels a minute" in the console |
| CPU and memory of the run and of the website | `tools/locate/monitor.sh` |
| Index build time and memory | the last line of `hms locate index` |

Go on with all hotels only if high-confidence matches are almost always
right. If they aren't, take the run back (`hms locate undo -run 1`) and
report the wrong rows.

### Matching on the scraper VPS instead

Matching is light (milliseconds a hotel), so the VPS can do it. To keep even
that off the VPS:

```bash
# VPS: a copy of the directory, made while the website runs
sudo -u hms hms locate copy -data /var/lib/hms -out /tmp/guide-copy.db
# scraper: match against the copy
mkdir -p work/guide && mv guide-copy.db work/guide/guide.db
./hms locate start -data work -pilot          # or -state Lagos, or nothing for all
./hms locate run -data work -index osm-index.db -workers 4
./hms locate export -data work -run 1 -out results.jsonl
# VPS: bring the results in, try, apply
sudo -u hms hms locate import -data /var/lib/hms -file results.jsonl
sudo -u hms hms locate apply -data /var/lib/hms -run N -dry-run
```

The import checks every line: the hotel must exist, a position must be in
Nigeria, and no hotel may appear twice. Applying then leaves out any record
whose name or address changed on the VPS after the copy was made.

### Taking it back

- `hms locate undo -run N`, or "Take back" in the console: removes the
  run's undecided candidates.
- In the worst case, restore the copy from before:
  1. Stop the website: `systemctl stop hms`.
  2. Keep the current files aside: `mv /var/lib/hms/guide/guide.db{,.bad}`,
     and the same for `guide.db-wal` and `guide.db-shm` if they exist.
  3. Copy `backups/before-locate-run-N-….db` to `guide.db`, owned by `hms`.
  4. Start the website again.

  Everything done in the directory after the copy is lost, so this is the
  last resort.

## Measured so far

Measured in the development container, which has 2 CPUs and no access to the
real extract. So these numbers come from made-up maps:

- Matching one hotel against a map of 60,000 street pieces and 5,000 places
  to stay took 2.7 ms (`go test -bench Locate ./internal/guide/`). At that
  rate one worker does all 10,935 hotels in under a minute.
- The tests run the whole path for real:
  - on the matcher: `internal/guide/locate_test.go`;
  - on the commands: `cmd/hms/locate_test.go`;
  - on the console: `internal/cloud/locate_test.go`.

  They cover a restart in the middle of a run, the retries, pause and stop,
  a trial run, applying (records unchanged), review and taking a run back,
  and moving results between servers.

**Measured on the servers (25 December 2026):** the Nigeria extract (704 MB)
was indexed in 57 s with at most 95 MB of memory: 2,269 places to stay, 29,239
street pieces, 5,419 addresses. The first pilot, before T139: high 8, street
37, area 48, conflict 15, not found 92 of 200. In its sample of 98, 18 of the
25 "area" results were the Suleja mistake.

**Not measured yet:** the pilot again with T139, real accuracy (nobody has
checked the sample on a map), and CPU and memory of a run on the VPS. The pilot above is how to measure them. Until it has been
run and checked by hand, treat every class as unproven.
