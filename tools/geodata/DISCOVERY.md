# Geographic discovery integration

The geography database resolves the guest's location, independently of hotel stock. Approved current hotel pins remain the only source of distance measurements. Guests with stale or >500 m uncertainty readings are prompted to retry or choose a destination; no location goes into a URL. A hotel listing may match an actual address/city or a settlement-backed hint, not a business name alone. When the specific district has no matches, only independently resolved broader geographic labels can be used.

The optional discovery sidecar is built from the earlier staged audit/hierarchy/consolidation directories:

```sh
python3 tools/geodata/build_discovery_index.py \
  --stage /path/to/stage \
  --hierarchy /path/to/hierarchy-report \
  --consolidated /path/to/consolidation-report \
  --output /path/to/hotel-discovery.staging.db
```

It contains no coordinates, only identity fields, LGA and settlement hints from non-conflicting settlement evidence. Candidate-coordinate-only LGAs are not used. Runtime checks the current guide record, publication, claim status, and absence of an approved location before returning a hint. No routing distances or booking claims come from this file. Area hints link to the wider state listing, not a misleading complete locality listing.

Configure `HMS_DISCOVERY_DB` (default `/var/lib/hms/geodata/hotel-discovery.db`) and `HMS_GEOGRAPHY_DB` (default `/var/lib/hms/geodata/nigeria-geography.db`) with complete read-only snapshots accessible to the service. The optional discovery index is loaded once per guide store; activate or replace it atomically and restart the service only after release validation and CI. The guide DB and routing coordinates are never written by the sidecar builder. Remove the sidecar and restart to disable hints.

Verification: synthetic sidecar tests, JavaScript syntax, targeted Go cloud and guide tests, real geography database regression tests, and mobile browser/field tests. Test that drafts, claimed hotels, stale identities, name-only hits, rough GPS, conflicting localities and unapproved positions do not appear as verified pins. Preserve distance ordering, date/guest/availability search, and direct booking eligibility. Full end-to-end speed and location precision must be measured before claims of parity with other platforms.

## Names of small settlements (optional)

Search reads the towns, villages and neighbourhoods of our own map by itself. The borders file has many more settlements, which it can use once the file has a table of their names:

```sh
cp /var/lib/hms/geodata/nigeria-geography.db /var/lib/hms/geodata/names.staging.db
python3 tools/geodata/optimize_index.py /var/lib/hms/geodata/names.staging.db --names-only
```

Check the copy, move it into place, then restart the service. Without the table nothing changes.

## Trial on the server

```sh
git -C /opt/hms-src fetch origin
git -C /opt/hms-src show origin/feat/geographic-discovery-integration:tools/geodata/staging_check.sh > /root/staging_check.sh
sudo bash /root/staging_check.sh 2>&1 | tee /root/staging-278.txt
```

It builds the branch beside the live program and runs it on a copy of the hotel list, cut off from every network, with none of the live settings, on one processor at the lowest priority. It asks the questions above, times 300 searches, suggestions and positions, tries a missing and a broken borders file, and deletes the copy. It needs 3 GB of disk and 500 MB of free memory. Run it at a quiet hour.

## Going back

Nothing here changes a hotel, a booking or the database schema. To go back, revert the merge commit on `main` in a pull request; the server installs it like any other change. Bus stops already read stay in `map_places` with `hotel=3`, which older versions do not read. To switch off only the optional parts, remove `hotel-discovery.db` or the borders file and restart the service.
