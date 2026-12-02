# Confidence methodology

The configurable profile in `configs/confidence-profiles/default.v1.json` weights provenance (0.30), completeness (0.25), validation (0.30), and freshness (0.15). Completeness checks permit number, application date, issuance date, original address, and canonical permit category. Provenance checks stable source identity and field lineage. Validation decreases for error/critical findings.

Freshness is `null` until a verified source-modification measurement is available. The aggregate score renormalizes weights across observed dimensions and records the methodology version. Permit issue/application dates are not used as source modification time. Scores are calculated during normalization and stored with the canonical record. The system does not retain a history of score changes or provide a historical rescoring workflow.
