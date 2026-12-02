# Geographic coverage

## Point provenance

The normalization contract stores source-provided latitude and longitude in `record.fields`. Migration `0006_verified_geography.sql` creates `permitsignal_safe_point` and backfills `canonical_permits.geom` only when both values are numeric and lie inside WGS84 longitude and latitude bounds. The ingestion and raw-replay upserts use the same function, so malformed and out-of-range pairs stay out of the spatial index. The pipeline does not geocode addresses or substitute municipality centers.

The authenticated `GET /v1/geography` route returns source-level counts for complete/missing/partial/invalid coordinate pairs, low-confidence mapped records, stored geographic rule findings, and mean confidence. Its map features include the exact stored point, source, municipality, category/status when mapped, issuance date, confidence, and finding count. It excludes permit identifiers, addresses, and raw source payloads. `sourceId` narrows map features; optional `bbox=west,south,east,north` uses the PostGIS spatial index. The response caps output at 5,000 features and reports whether it was truncated. At zoom 0–4, 5–6, and 7–10, PostGIS groups records into progressively finer degree grids and returns cell centroids, counts, mean confidence, and summed stored findings. At zoom 11–24, it returns verified points. The map sends its viewport and zoom and labels aggregate cells with their record counts.

MapLibre GL JS renders server-aggregated cells at low zoom and clusters them for navigation. At closer zoom, the browser requests privacy-limited verified points for its viewport. Category mode asks PostGIS for the most common stored category per source and cell, so broad coverage views retain category information without shipping each permit record. Other map modes color cells or points by confidence, findings, or source; coordinate-quality mode shows validated points while missing/invalid pairs remain in the measured summary. The web proxy forwards viewport, zoom, and map mode to the operational API.

## Boundaries and basemap

No reviewed municipality boundary polygons are installed. The interface marks jurisdiction assessment as unconfigured and does not claim that a point falls inside or outside a municipal jurisdiction. This also means low-confidence geographic clusters cannot yet be compared to official boundaries.

The local default basemap uses the standard OpenStreetMap raster tile URL and displays OpenStreetMap attribution. OpenStreetMap's tile service is best-effort, has no service-level guarantee, and has usage requirements; it should not be treated as a production commercial basemap. Configure a provider or self-hosted tile template and its required attribution using `PERMITSIGNAL_MAP_TILES` and `PERMITSIGNAL_MAP_ATTRIBUTION` in the web build environment. Do not prefetch or bulk-download standard OpenStreetMap tiles. See the [OpenStreetMap tile policy](https://operations.osmfoundation.org/policies/tiles/) and [MapLibre GL JS documentation](https://maplibre.org/maplibre-gl-js/docs/).

## Current limits

Reviewed municipality boundary polygons are not configured, so out-of-jurisdiction status is not evaluated and boundary provenance is unavailable. Spatial snapshots are not retained for historical municipality comparisons.
