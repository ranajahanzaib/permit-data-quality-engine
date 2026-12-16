# Security and privacy status

## Controls present

- Browser source checks and Go connectors use a fixed registry rather than caller-provided URLs.
- Provider redirects are rejected; request durations and response bodies are bounded.
- CARTO queries use a registry-validated table identifier and fixed read-only SQL templates.
- The quality engine loads mapping paths only under the configured mapping directory and caps request bodies.
- Compose host ports bind to loopback. Postgres, S3 storage, the quality engine, and the Go API are not exposed on public interfaces by default.
- The Go API requires an authenticated session for operational and data routes. Passwords are supplied through environment variables, derived with PBKDF2-HMAC-SHA256 at startup, and compared in constant time.
- Login creates a random opaque session token; only its SHA-256 digest is stored in Postgres. Sessions expire after eight hours, use HttpOnly/SameSite=Strict cookies, and can be revoked at logout. Enable `PERMITSIGNAL_COOKIE_SECURE=true` whenever HTTPS is used.
- Four roles are enforced by API middleware: administrator, data engineer, quality reviewer, and read-only analyst. Data engineers can manage ingestion, schedules, and duplicate candidate discovery; quality reviewers can update incidents and duplicate decisions; administrators can perform all mutations; analysts have read-only access.
- Cookie-authenticated mutations require an allowed `Origin`. The local development allowance is restricted to loopback web ports; deployments should configure `PERMITSIGNAL_ALLOWED_ORIGINS` with exact HTTPS origins.
- Login attempts are rate limited by client address. Sessions, logins, manual syncs, replay requests, schedule changes, job cancellations/retries, incident changes, duplicate discovery, and duplicate decisions are persisted in audit events with the authenticated actor.
- The web app forwards the browser session through fixed server-side routes. Permit list responses contain summary fields and do not include full canonical records or raw payloads.
- Record lineage responses include transformation identifiers and raw artifact integrity metadata while excluding original field values, addresses, and raw response bytes.
- Ingestion logs do not include row content. Raw objects are written to the local S3-compatible service with SHA-256 metadata.

## Material gaps

Local ingestion stores original permit payloads, which can contain names, contact details, precise locations, or other personal information published in source datasets. The API has no raw-record inspection route, but a user with access to the host or local object-store service can access stored objects. Raw object retention is configurable per source and requires an operator-scheduled maintenance command. See [storage lifecycle](pipeline-storage.md). Compose passwords are public local examples; replace them before any deployment. Production use requires HTTPS termination, managed secrets, an approved retention/deletion policy, and a deployment security review.

`DATABASE_URL`, S3 credentials and service URLs use environment variables. `.env.example` contains development defaults, not deployable secrets. Do not commit real credentials. Outbound connector URLs come from the reviewed source registry; source onboarding is currently a code/configuration operation.

The browser source check retrieves metadata and aggregate counts. Record-level ingestion is a separate, explicitly bounded CLI operation. Source reachability is not an availability SLO, and public availability does not grant rights to store or redistribute all dataset fields. Review publisher terms and applicable privacy obligations before ingestion or publication.

Duplicate candidate discovery uses persisted canonical permit numbers or parcel identifiers with corroborating fields. Candidate evidence and human decisions are audited; the workflow never merges records. This deterministic blocking pass is a review aid, not a calibrated probabilistic match service.

Analytics snapshots contain canonical normalized fields and confidence/quality data. Local snapshot directories are ignored by Git; control their filesystem access and deletion in accordance with the source terms and organizational policy.

Field redaction, record retention, and source erasure procedures are documented in [privacy controls](privacy.md).
