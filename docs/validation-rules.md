# Validation rules

The `permit-validation` crate evaluates source identity, permit number availability, date formats and temporal order, valuation format/sign/currency, coordinate ranges and coordinate pairing, plus unmapped permit taxonomy status. Findings include rule ID/version, severity, field, observed value, expectation, explanation, and open resolution state.

`ValidationPolicy` supports versioned per-rule enable/disable and severity overrides. The HTTP process endpoint accepts a policy object; it does not accept user-supplied executable code. Baseline checks currently remain compiled into the engine. The JSON ruleset under `configs/quality-rules/` documents the same baseline and policy intent.

Findings are stored with canonical records and support review. The current pipeline does not quarantine records based on severity; valid source identities are published with their findings and confidence data. Geographic checks validate latitude/longitude ranges and coordinate pairing. Jurisdiction containment checks are unavailable until reviewed boundary data is configured.
