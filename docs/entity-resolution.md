# Entity resolution

The `permit-entity-resolution` crate produces explainable candidate evidence from jurisdiction agreement, permit-number similarity, address similarity, parcel agreement, date agreement, permit-category agreement, and coordinate proximity. The current comparison endpoint returns a score and rationale for human review; it does not merge records.

A shared address is explicitly insufficient evidence for automatic merging. Jurisdiction mismatch suppresses the candidate score. Candidate generation currently uses a jurisdiction plus permit-number prefix, suitable only for the current small dataset. Indexed multi-key candidate generation and parent/child relationship handling are not implemented. Review decisions are audited; the application does not merge records or provide merge reversal because no merge operation is performed.
