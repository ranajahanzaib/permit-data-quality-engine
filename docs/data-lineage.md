# Data lineage

The pipeline links each current canonical record to its source identity, processing run and, when known, the exact raw artifact page. Field lineage identifies the source field, transformation and mapping version. Raw artifacts record an object key, byte length and SHA-256 digest of the provider response.

## Ingestion lifecycle

```mermaid
sequenceDiagram
  participant W as Worker or CLI
  participant P as Provider
  participant S as Object storage
  participant Q as Quality engine
  participant D as PostgreSQL
  W->>P: Discover metadata and identity
  W->>D: Create run and store schema snapshot
  loop Bounded pages
    W->>P: Fetch page
    P-->>W: Raw bytes and records
    W->>S: Store exact response and digest
    W->>D: Begin page transaction
    loop Records
      W->>Q: Normalize, validate and score
      Q-->>W: Canonical record and findings
      W->>D: Upsert record with artifact reference
    end
    W->>D: Commit artifact metadata and checkpoint
  end
  W->>D: Finish run
```

Object upload precedes the database transaction. A failed transaction can leave an unreferenced object; the [storage maintenance command](pipeline-storage.md) can reconcile unreferenced objects and apply raw retention. Record and checkpoint changes for a page commit together. Checkpoints are scoped to the source and synchronization mode. Full refresh does not infer deletions from missing records.

## Inspect and replay

Open a record in the workbench's Data Lineage workspace or use the authenticated `GET /v1/lineage/{sourceID}/{recordID}` endpoint. The response includes transformation identifiers, quality findings and artifact integrity metadata. Original field values, addresses and raw bytes are excluded from the lineage response. Full canonical records and stored raw objects can contain personal information and require restricted access.

Operators can queue replay from run history or through `POST /v1/runs/{runID}/replay`. A worker verifies the stored object's length and SHA-256, decodes the provider envelope and processes it with the current mapping and quality contract. Replay creates a new linked run and updates canonical records without copying raw artifacts or advancing source checkpoints. Mapping selection, partial-record replay and a replay diff review are unavailable.

Older single-page runs can be backfilled to their sole artifact. Multi-page records without an explicit link remain unlinked because the page cannot be safely inferred. A digest detects changes to captured bytes; it does not establish the publisher's authenticity.
