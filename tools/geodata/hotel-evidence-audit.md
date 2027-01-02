# Stage-only nationwide hotel evidence: validation and handoff

This is a review workflow, not hotel pin publication. State containment does not
prove a hotel's identity, and street, landmark and settlement references must
never become a verified hotel pin. The generated sidecar contains no coordinates.

## Automated gate

From the repository root:

```sh
python3 -m unittest discover -s tools/geodata -p 'test_hotel_evidence.py' -v
```

The synthetic test exercises all four stages, a wrong-state candidate, a unique
landmark, an ambiguous cluster, exclusion of archived hotels, mutually exclusive
coverage, coordinate-free sidecar integrity and refusal to overwrite output.
It hashes every input before and after the run.

## Nationwide VPS gate (operator only)

Use consistent, read-only staging copies of the guide database, OSM feature
index, #276 accelerated geography index and original GRID3 settlement-name
GeoJSON sequence. Never use the live guide database. Use a fresh private output
directory with enough free disk. Confirm the selected matching run ID is
present and complete in the staged guide database before executing.

Set the environment variables below to actual staging paths; no production
activation or configuration change is part of this audit.

```sh
set -eu
umask 077
: "${STAGE:?staged snapshot root}"
: "${GEOGRAPHY:?accelerated geographical SQLite file}"
: "${OSM_INDEX:?staged OSM SQLite file}"
: "${SETTLEMENTS:?original GRID3 settlement name GeoJSON sequence}"
: "${RUN_ID:?completed staged matching run ID}"
: "${OUT:?new private results directory}"
mkdir "$OUT"

sha256sum "$STAGE/guide/guide.db" "$GEOGRAPHY" "$OSM_INDEX" "$SETTLEMENTS" > "$OUT/inputs.before.sha256"

python3 tools/geodata/audit_hotel_matches.py --stage "$STAGE" \
  --geography "$GEOGRAPHY" --osm-index "$OSM_INDEX" --run "$RUN_ID" --output "$OUT/audit"
python3 tools/geodata/match_hotel_evidence.py --stage "$STAGE" \
  --geography "$GEOGRAPHY" --osm-index "$OSM_INDEX" --audit "$OUT/audit" --output "$OUT/match"
python3 tools/geodata/match_hierarchy.py --stage "$STAGE" \
  --geography "$GEOGRAPHY" --settlements "$SETTLEMENTS" --audit "$OUT/audit" \
  --match "$OUT/match" --output "$OUT/hierarchy"
python3 tools/geodata/consolidate_hotel_evidence.py --stage "$STAGE" \
  --audit "$OUT/audit" --match "$OUT/match" --hierarchy "$OUT/hierarchy" --output "$OUT/consolidated"

sha256sum -c "$OUT/inputs.before.sha256"
```

Record the exact Git head, input versions, hashes (keep private), input and
output counts, elapsed time and peak RAM. Check the four summary.json files
and SQLite quick_check, reconcile one evidence row per non-archived hotel,
and manually review a representative set of wrong-state, conflicting,
ambiguous, missing and strong-evidence records across all states/FCT. The
synthetic test is not evidence of nationwide geographic accuracy. Report the
actual aggregate evidence and unresolved counts in the PR; do not publish
private raw audit CSVs or promote any candidate without authorized review.

Only after the nationwide gate and required CI pass on the intended head
should this PR be considered ready for merge. #278 must apply its own
publication and stale-record checks before consuming this staged evidence.
