# Normalization engine

The Rust workspace lives in `engines/quality-engine`. Its `permit-normalization` crate applies versioned `MappingConfig` files to source JSON records using a closed set of operators: copy, trim, normalize whitespace, uppercase, parse common date forms to date-only ISO values, exact decimal text normalization, and explicit USD/CAD source currency constants.

Mappings are stored under `configs/mappings/` and selected by a fixed source ID in the quality-engine server. The HTTP `POST /v1/process` endpoint loads the configured mapping when the request omits an override. Explicit mapping overrides are restricted to canonical field names and predefined operators. Unknown source fields are returned in `unmapped_fields`; mapped fields retain source-field name, original value, transformation ID, and mapping version.

The content fingerprint hashes source identity and the full observed source field set, including unmapped values, using stable key ordering and SHA-256. This makes changes to fields that do not yet have a mapping visible to downstream drift/review workflows. It is a content fingerprint, not an authentication signature.

Money remains a decimal string; the normalizer does not parse it through binary floating point. Dates remain date-only strings when the source contains date-only values. If a date cannot be normalized, its source value is retained and a validation finding is emitted.

## Current limitations

Address parsing is not implemented; address components are mapped only where a source supplies corresponding fields. Permit-category mappings are not inferred: source labels remain in the raw record, and unmapped categories trigger a review warning. The Go ingestion worker calls the Rust quality service and stores raw provider pages in the configured S3-compatible object store before canonical publication.
