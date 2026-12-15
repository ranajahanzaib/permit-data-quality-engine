# Connector development

A municipality using an existing provider can be added through the registry and a versioned mapping. The Go connector selects the provider by name and the Rust engine loads the mapping by source ID. No core engine changes are needed for fields supported by the canonical contract.

## Onboard a municipality

1. Review the official dataset, reuse terms, privacy implications, update cadence and coverage. Record the catalog and terms links in [data sources](data-sources.md). Confirm that the resource exposes a stable record identity and that the endpoint is the official one.
2. Add a unique entry to `configs/sources/registry.json`. Use an existing provider name exactly as supported by `connectors.New`: `Socrata`, `ArcGIS REST`, `CARTO` or `CKAN`. Include the municipality, region, country, title, dataset ID, catalog URL, record and metadata endpoints, identity, coverage, terms, freshness limitations, mapping version and mapping path. Keep endpoint URLs fixed and reviewed.
3. Discover the schema from the ingestion module. The command below reads metadata without ingesting records. Replace the example ID with the new entry's ID.

   ```sh
   cd services/ingestion
   go run ./cmd/ingestion discover city-building-permits
   ```

4. Review the returned fields and identity. Socrata requires a reviewed identity field in the registry and orders by it; entries containing “verify” are refused for ingestion. ArcGIS uses the layer object ID, CARTO uses `cartodb_id`, and CKAN DataStore uses `_id`. Confirm stability across updates or resource replacement. For CKAN CSV resources, configure the reviewed URL and stable identity as described in [connector resilience](connector-resilience.md). If no stable identity exists, leave ingestion disabled until it is resolved.
5. Create the referenced file under `configs/mappings/`. Set `sourceId` to the registry ID and `version` to the same value as `mappingVersion`. Add one mapping per canonical target, using actual provider field names and supported operators. See the [schema](canonical-schema.md) and [normalization](normalization.md) guides. Currency operators supply explicit constants; avoid deriving modification times from permit dates.
6. Add representative normalization and connector tests, including missing identity, unexpected values and pagination boundaries. Run the relevant Go and Rust tests. Review unmapped fields and validation findings before publishing.
7. Start the [local stack](deployment.md), run `make seed` from the repository root, then ingest one bounded page. Inspect the run, source schema and record lineage in the workbench. Review the source terms and raw storage before increasing the bounds.

   ```sh
   make ingest SOURCE_ID=city-building-permits MAX_PAGES=1 PAGE_SIZE=25
   ```

8. Document source exceptions and review the registry and mapping together. Enable a schedule only after inspecting the bounded run. A new provider or a new canonical field requires code changes and is outside this configuration-only path.

## Connector contract

Go implementations expose `Discover` and `FetchPage`. Discovery returns provider metadata, fields, capabilities and the identity field. Fetching returns normalized record envelopes, the exact response bytes, a next cursor and a completion flag. JSON requests have a 15-second timeout and an 8 MiB body limit. CSV snapshots have separate bounded download limits. Requests reject redirects. Socrata and ArcGIS use offset pagination, CARTO uses a keyset, and CKAN uses DataStore offsets or checksum-pinned CSV cursors. Offset pages can shift when upstream data changes. A full refresh does not delete missing records.
