# Offline national geography index

The visitor never downloads this database. The server opens the finished index read-only, and falls back to the original GeoJSON sequence (then approximate town search) when the SQLite file is absent. Restart the application only through normal deployment after validating the new index. Keep the old index for rollback.

## Build on a staging machine or at low traffic

Obtain the licensed Nigeria layers from https://grid3.org/geospatial-data-nigeria:
state, LGA and operational ward boundaries, Settlement Extents v4.1 or later,
and Settlement Names. Keep each original file and its version/licence metadata.
The settlement extent licence is CC BY-SA 4.0; verify the other layers' own terms.
Do not assume settlement blocks are official named neighbourhoods. Do not
redistribute a combined database without verifying all relevant licences.

Use GDAL to inspect actual layer names and field names before conversion:

    ogrinfo -ro -so -al INPUT.gpkg
    ogr2ogr -f GeoJSONSeq -t_srs EPSG:4326 OUTPUT.geojsonseq INPUT.gpkg LAYER_NAME

The importer requires explicit field names instead of guessing schema. The
following example uses the existing Nigerian map and location index:

    python3 tools/geodata/build_index.py       --output /var/lib/hms/geodata/nigeria-geography.db       --osm /var/lib/hms/geodata/nigeria-boundaries.geojsonseq       --osm-points /var/lib/hms/guide/osm-index.db

Add each verified layer using repeated flags, replacing placeholders:

    --layer state STATE_NAME_FIELD 'GRID3 State Boundaries, version' 'VERIFIED LICENCE' state.geojsonseq
    --layer lga LGA_NAME_FIELD 'GRID3 LGA Boundaries, version' 'VERIFIED LICENCE' lga.geojsonseq
    --layer local_admin WARD_NAME_FIELD 'GRID3 Operational Wards, version' 'VERIFIED LICENCE' wards.geojsonseq
    --layer extent - 'GRID3 Settlement Extents v4.1' 'CC BY-SA 4.0' extents.geojsonseq
    --layer point SETTLEMENT_NAME_FIELD 'GRID3 Settlement Names, version' 'VERIFIED LICENCE' names.geojsonseq

The input files must be WGS84 (longitude, latitude). Source attribution is
retained per record. Empty and invalid geometries are counted and excluded;
a corrupt input aborts the build, and no index replaces the previous one
until SQLite reports a successful integrity check.

## Acceptance

- Review source counts, duplicate/conflict coverage, all 37 state/FCT names
  and LGA completeness. Do not use the raw polygon count as geographic accuracy.
- Test precise and coarse readings around known public landmarks, state and
  neighbourhood edges. Named point estimates must never become verified polygons.
- Run `go test ./internal/cloud -run 'TestOfflineBoundary|TestIndexedGeography'`
  and `go test ./internal/cloud -run '^$' -bench BenchmarkIndexedGeography -benchmem`.
- Measure actual production-like p50/p95 lookup, memory and full /api/nearest
  response times using representative real geometry. Target p95 lookup under
  50 ms, with no increase to the landing page download size apart from small JS
  changes. The synthetic SQL-only benchmark is not a production SLA.
- Keep the old data version and deploy only after CI passes. Set
  HMS_GEOGRAPHY_DB to the exact index path if using a non-default path.
