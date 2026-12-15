# Incident alerting

Apply migrations with `make migrate`, then run the alert service with `docker compose up -d alerts` or `make alerts` on the host. The service evaluates enabled sources every 30 seconds and delivers queued notifications. Multiple instances coordinate through a database lock and leased notification rows.

## Detection policies

The default policies are enabled. Notifications require at least one configured channel. Administrators can update policies with `PUT /v1/alert-policies/{kind}`. Read policies with `GET /v1/alert-policies`. A complete update includes `enabled`, `threshold`, `cooldownSeconds` and `channels`.

| Kind | Threshold and evidence |
| --- | --- |
| `source_unavailable` | Consecutive failed completed runs, default 3 |
| `stale_source` | Hours since the last successful or partial run, or source creation, default 48 |
| `breaking_schema` | Field removal, type change or stricter nullability, threshold 1 |
| `volume_change` | Absolute percentage change between comparable successful runs, default 50 |
| `completeness_degradation` | Drop in required-field completeness percentage points between runs, default 15 |
| `confidence_degradation` | Drop in mean record confidence points between observations, default 15 |
| `worker_failure` | Existing worker failure incidents, threshold 1 |

Volume comparisons require the same run mode and page count and a nonzero previous volume. Schema comparisons use the latest distinct metadata fingerprints and require field metadata for supported providers. A breaking change remains active until a subsequent change is assessed or an operator resolves it. Missing evidence leaves the condition unchanged. A recovered condition resolves its generated incident. A manually resolved incident stays resolved while the same condition remains active. A later breach after recovery opens a new incident.

For example, a policy update body can be

```json
{"enabled":true,"threshold":3,"cooldownSeconds":3600,"channels":["webhook:ops","email:operations"]}
```

Cookie-authenticated writes require an allowed Origin and an administrator session. The incident timeline is available at `GET /v1/incidents/{incidentID}/timeline`. Use `limit` (1–200) and the returned `nextBefore` as the `before` cursor to retrieve older events.

## Configure delivery

Set destination definitions in the alert service environment. Policy channels reference these names, and cannot supply arbitrary URLs or addresses.

- `ALERT_WEBHOOKS` is a JSON object mapping names to HTTPS URLs, such as `{"ops":"https://alerts.example.org/permit"}`. Redirects are rejected.
- `ALERT_EMAILS` is a JSON object mapping names to arrays of recipient addresses, such as `{"operations":["ops@example.org"]}`.
- `ALERT_SMTP_ADDRESS` is the SMTP host and port, and `ALERT_SMTP_FROM` is the sender address. The server must support STARTTLS.
- `ALERT_SMTP_USERNAME` and `ALERT_SMTP_PASSWORD` are optional SMTP credentials.

Keep destination URLs and credentials in the deployment's secret store. Webhooks receive a JSON incident summary. Email contains the same summary. Raw record values are excluded. Failed deliveries retry with backoff up to five attempts. Delivery is at least once, so receivers should deduplicate retries using `notificationId`. Queued, sent and failed deliveries appear in the incident timeline. Cooldown controls repeat notifications per active incident and defaults to one hour.

## Verification

Run the ingestion and API Go tests. Set `TEST_ALERTS_DATABASE_URL` to an isolated PostgreSQL database to run the policy and delivery integration test. It creates and removes a temporary schema.
