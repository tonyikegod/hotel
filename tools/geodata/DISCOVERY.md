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
