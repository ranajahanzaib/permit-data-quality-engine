package pipeline

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	telemetry "github.com/ranajahanzaib/permit-data-quality-engine/packages/telemetry-go"
	"github.com/ranajahanzaib/permit-data-quality-engine/services/ingestion/internal/connectors"
	"github.com/ranajahanzaib/permit-data-quality-engine/services/ingestion/internal/registry"
)

type Config struct {
	DatabaseURL, S3Endpoint, S3AccessKey, S3SecretKey, S3Bucket, QualityURL string
	SyncMode, StartCursor, BackfillKey                                      string
	S3UseSSL                                                                bool
	MaxPages, PageSize                                                      int
	JobID                                                                   int64
}
type RunResult struct {
	RunID       string `json:"runId"`
	SourceID    string `json:"sourceId"`
	Mode        string `json:"mode"`
	Pages       int    `json:"pages"`
	Fetched     int    `json:"recordsFetched"`
	Processed   int    `json:"recordsProcessed"`
	Quarantined int    `json:"recordsQuarantined"`
	State       string `json:"state"`
	Complete    bool   `json:"complete"`
}
type canonicalResponse struct {
	Record     json.RawMessage `json:"record"`
	Violations json.RawMessage `json:"violations"`
	Confidence json.RawMessage `json:"confidence"`
}
type canonicalIdentity struct {
	SourceID           string  `json:"source_id"`
	MunicipalityID     string  `json:"municipality_id"`
	SourceRecordID     string  `json:"source_record_id"`
	PermitNumber       *string `json:"permit_number"`
	ContentFingerprint string  `json:"content_fingerprint"`
	MappingVersion     string  `json:"mapping_version"`
	ContractVersion    string  `json:"contract_version"`
}

func SeedSources(ctx context.Context, databaseURL string, sources []registry.Entry) error {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err = pool.Ping(ctx); err != nil {
		return err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, source := range sources {
		configuration, marshalErr := json.Marshal(source)
		if marshalErr != nil {
			return marshalErr
		}
		_, err = tx.Exec(ctx, `INSERT INTO sources(id,municipality,provider,dataset_id,endpoint,metadata_endpoint,configuration) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(id) DO UPDATE SET municipality=excluded.municipality,provider=excluded.provider,dataset_id=excluded.dataset_id,endpoint=excluded.endpoint,metadata_endpoint=excluded.metadata_endpoint,configuration=excluded.configuration`, source.ID, source.Municipality, source.Provider, source.DatasetID, source.Endpoint, source.MetadataEndpoint, configuration)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func Ingest(ctx context.Context, source registry.Entry, cfg Config) (result RunResult, err error) {
	ctx, span := telemetry.Start(ctx, "ingestion.run")
	telemetry.Source(span, source.ID)
	defer func() {
		outcome := result.State
		if err != nil || outcome == "" {
			outcome = "failed"
		}
		telemetry.RunResult(source.ID, outcome, result.Processed, result.Quarantined)
		telemetry.End(span, err)
	}()
	if cfg.MaxPages < 1 || cfg.MaxPages > 10000 {
		return result, fmt.Errorf("max pages must be between 1 and 10000")
	}
	if cfg.PageSize < 1 || cfg.PageSize > 1000 {
		return result, fmt.Errorf("page size must be between 1 and 1000")
	}
	syncMode, checkpointKey, initialCursor, modeErr := syncCheckpoint(cfg)
	if modeErr != nil {
		return result, modeErr
	}
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return result, err
	}
	defer pool.Close()
	if err = pool.Ping(ctx); err != nil {
		return result, err
	}
	sourceConn, err := pool.Acquire(ctx)
	if err != nil {
		return result, err
	}
	defer sourceConn.Release()
	var sourceLocked bool
	if err = sourceConn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1,0))`, source.ID).Scan(&sourceLocked); err != nil {
		return result, err
	}
	if !sourceLocked {
		return result, fmt.Errorf("another ingestion is already active for source %s", source.ID)
	}
	defer func() {
		_, _ = sourceConn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtextextended($1,0))`, source.ID)
	}()
	var erased bool
	if err = sourceConn.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM privacy_source_deletions WHERE source_id=$1)`, source.ID).Scan(&erased); err != nil {
		return result, err
	}
	if erased {
		return result, fmt.Errorf("source is subject to a deletion request")
	}
	s3, err := minio.New(cfg.S3Endpoint, &minio.Options{Creds: credentials.NewStaticV4(cfg.S3AccessKey, cfg.S3SecretKey, ""), Secure: cfg.S3UseSSL, BucketLookup: minio.BucketLookupPath})
	if err != nil {
		return result, err
	}
	if err = ensureBucket(ctx, s3, cfg.S3Bucket); err != nil {
		return result, err
	}
	if _, err = pool.Exec(ctx, `INSERT INTO sources(id,municipality,provider,dataset_id,endpoint,metadata_endpoint) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(id) DO UPDATE SET municipality=excluded.municipality,provider=excluded.provider,dataset_id=excluded.dataset_id,endpoint=excluded.endpoint,metadata_endpoint=excluded.metadata_endpoint`, source.ID, source.Municipality, source.Provider, source.DatasetID, source.Endpoint, source.MetadataEndpoint); err != nil {
		return result, err
	}
	c, err := connectors.New(source.ConnectorSource())
	if err != nil {
		return result, err
	}
	defer connectors.Close(c)
	runID := uuid.New()
	result = RunResult{RunID: runID.String(), SourceID: source.ID, Mode: syncMode, State: "running"}
	var jobID any
	if cfg.JobID > 0 {
		jobID = cfg.JobID
	}
	if _, err = pool.Exec(ctx, `INSERT INTO ingestion_runs(id,source_id,job_id,mode,state,trace_id) VALUES($1,$2,$3,$4,'running',nullif($5,''))`, runID, source.ID, jobID, syncMode, telemetry.TraceID(ctx)); err != nil {
		return result, err
	}
	defer func() {
		state := result.State
		if err == nil && state == "running" {
			state = "succeeded"
		}
		if err != nil {
			state = "failed"
			if errors.Is(err, context.Canceled) {
				state = "cancelled"
			}
		}
		result.State = state
		finalCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, finalizeErr := pool.Exec(finalCtx, `UPDATE ingestion_runs SET state=$2,finished_at=now(),records_fetched=$3,records_processed=$4,pages_fetched=$5,error_class=$6,error_message=$7,records_quarantined=$8 WHERE id=$1`, runID, state, result.Fetched, result.Processed, result.Pages, errorClass(err), safeError(err), result.Quarantined)
		if finalizeErr != nil {
			result.State = "failed"
			err = errors.Join(err, fmt.Errorf("finalize ingestion run: %w", finalizeErr))
		}
	}()
	type discoveryResult struct {
		schema   connectors.Schema
		metadata []byte
	}
	discovered, err := measureStage(ctx, pool, runID.String(), "discover", 0, func(ctx context.Context) (discoveryResult, stageCounts, error) {
		schema, metadata, e := c.Discover(ctx)
		return discoveryResult{schema, metadata}, stageCounts{}, e
	})
	schema, metadata := discovered.schema, discovered.metadata
	if err != nil {
		return result, err
	}
	if schema.IdentityField == "" {
		return result, fmt.Errorf("source %s has no verified record identity; ingestion refused", source.ID)
	}
	metadataSum := sha256.Sum256(metadata)
	metadataHash := hex.EncodeToString(metadataSum[:])
	if _, err = pool.Exec(ctx, `UPDATE ingestion_runs SET metadata_sha256=$2 WHERE id=$1`, runID, metadataHash); err != nil {
		return result, err
	}
	if _, err = pool.Exec(ctx, `INSERT INTO schema_snapshots(source_id,run_id,schema_sha256,schema) VALUES($1,$2,$3,$4) ON CONFLICT(source_id,schema_sha256) DO NOTHING`, source.ID, runID, metadataHash, metadata); err != nil {
		return result, err
	}
	blocked, gateErr := checkSchemaReview(ctx, pool, source.ID, source.Provider, metadataHash, runID.String(), schema.IdentityField, metadata)
	if gateErr != nil {
		return result, gateErr
	}
	var cursor, priorState string
	checkpointErr := pool.QueryRow(ctx, `SELECT c.cursor, COALESCE(r.state,'') FROM source_mode_checkpoints c LEFT JOIN ingestion_runs r ON r.id=c.last_run_id WHERE c.source_id=$1 AND c.checkpoint_key=$2`, source.ID, checkpointKey).Scan(&cursor, &priorState)
	if checkpointErr != nil && !errors.Is(checkpointErr, pgx.ErrNoRows) {
		err = checkpointErr
		return result, err
	}
	if checkpointErr != nil || !shouldResumeCheckpoint(priorState) {
		cursor = initialCursor
	}
	if blocked {
		cursor = ""
	}
	quality := &http.Client{Timeout: 30 * time.Second}
	for pageNo := 1; pageNo <= cfg.MaxPages; pageNo++ {
		page, e := measureStage(ctx, pool, runID.String(), "fetch", pageNo, func(ctx context.Context) (connectors.Page, stageCounts, error) {
			page, e := c.FetchPage(ctx, cursor, cfg.PageSize)
			return page, stageCounts{records: len(page.Records)}, e
		})
		if e != nil {
			err = e
			return result, err
		}
		if len(page.Records) == 0 && !blocked {
			result.Complete = true
			break
		}
		mediaType := page.MediaType
		if mediaType == "" {
			mediaType = "application/json"
		}
		extension := "json"
		if mediaType == "text/csv" {
			extension = "csv"
		}
		key := fmt.Sprintf("%s/%s/page-%06d.%s", source.ID, runID.String(), pageNo, extension)
		digest := sha256.Sum256(page.Raw)
		checksum := hex.EncodeToString(digest[:])
		_, e = measureStage(ctx, pool, runID.String(), "upload", pageNo, func(ctx context.Context) (struct{}, stageCounts, error) {
			_, uploadErr := s3.PutObject(ctx, cfg.S3Bucket, key, bytes.NewReader(page.Raw), int64(len(page.Raw)), minio.PutObjectOptions{ContentType: mediaType, UserMetadata: map[string]string{"sha256": checksum, "source-id": source.ID}})
			return struct{}{}, stageCounts{records: len(page.Records)}, uploadErr
		})
		if e != nil {
			err = e
			return result, err
		}
		if blocked {
			_, e = pool.Exec(ctx, `INSERT INTO raw_artifacts(run_id,source_id,object_key,sha256,byte_length,page_number,media_type,identity_field)
			  VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, runID, source.ID, key, checksum, len(page.Raw), pageNo, mediaType, schema.IdentityField)
			if e != nil {
				return result, e
			}
			result.Pages++
			result.Fetched += len(page.Records)
			cursor = page.NextCursor
			if page.Complete || len(page.Records) == 0 {
				result.Complete = true
				break
			}
			continue
		}
		pageProcessed, pageQuarantined := 0, 0
		_, e = measureStage(ctx, pool, runID.String(), "process_commit", pageNo, func(ctx context.Context) (struct{}, stageCounts, error) {
			tx, e := pool.Begin(ctx)
			if e != nil {
				return struct{}{}, stageCounts{records: len(page.Records)}, e
			}
			var rawArtifactID int64

			e = tx.QueryRow(ctx, `INSERT INTO raw_artifacts(run_id,source_id,object_key,sha256,byte_length,page_number,media_type,identity_field) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`, runID, source.ID, key, checksum, len(page.Raw), pageNo, mediaType, schema.IdentityField).Scan(&rawArtifactID)
			for rowIndex, row := range page.Records {
				if e != nil {
					break
				}
				recordID, valid := sourceRecordIdentity(row, schema.IdentityField)
				if !valid {
					e = recordDeadLetter(ctx, tx, source.ID, runID.String(), rawArtifactID, rowIndex, "invalid_identity")
					if e == nil {
						pageQuarantined++
					}
					continue
				}
				body, _ := json.Marshal(map[string]any{"source_id": source.ID, "municipality_id": strings.ToLower(strings.ReplaceAll(source.Municipality, " ", "-")), "source_record_id": recordID, "raw_record": row})
				if len(body) > 2_000_000 {
					e = recordDeadLetter(ctx, tx, source.ID, runID.String(), rawArtifactID, rowIndex, "quality_payload_too_large")
					if e == nil {
						pageQuarantined++
					}
					continue
				}
				request, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(cfg.QualityURL, "/")+"/v1/process", bytes.NewReader(body))
				if reqErr != nil {
					e = reqErr
					break
				}
				request.Header.Set("Content-Type", "application/json")
				response, reqErr := quality.Do(request)
				if reqErr != nil {
					if ctx.Err() != nil {
						e = ctx.Err()
					} else {
						e = fmt.Errorf("%w: request failed", errQualityUnavailable)
					}
					break
				}
				if response.StatusCode == http.StatusRequestEntityTooLarge {
					response.Body.Close()
					e = recordDeadLetter(ctx, tx, source.ID, runID.String(), rawArtifactID, rowIndex, "quality_payload_too_large")
					if e == nil {
						pageQuarantined++
					}
					continue
				}
				if response.StatusCode < 200 || response.StatusCode >= 300 {
					response.Body.Close()
					if response.StatusCode == 429 || response.StatusCode >= 500 {
						e = fmt.Errorf("%w: HTTP %d", errQualityUnavailable, response.StatusCode)
					} else {
						e = fmt.Errorf("quality engine returned HTTP %d", response.StatusCode)
					}
					break
				}
				var processed canonicalResponse
				responseBytes, decodeErr := io.ReadAll(io.LimitReader(response.Body, (2<<20)+1))
				response.Body.Close()
				if decodeErr == nil && len(responseBytes) > 2<<20 {
					e = recordDeadLetter(ctx, tx, source.ID, runID.String(), rawArtifactID, rowIndex, "quality_payload_too_large")
					if e == nil {
						pageQuarantined++
					}
					continue
				}
				if decodeErr == nil {
					decodeErr = json.Unmarshal(responseBytes, &processed)
				}
				if decodeErr != nil {
					e = decodeErr
					break
				}
				var identity canonicalIdentity
				if e = json.Unmarshal(processed.Record, &identity); e != nil {
					break
				}
				if identity.SourceRecordID != recordID {
					e = fmt.Errorf("quality engine identity mismatch")
					break
				}
				_, e = tx.Exec(ctx, `INSERT INTO canonical_permits(source_id,source_record_id,municipality_id,permit_number,content_fingerprint,mapping_version,contract_version,record,violations,confidence,last_run_id,raw_artifact_id,geom) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,permitsignal_safe_point($8::jsonb #>> '{fields,longitude}',$8::jsonb #>> '{fields,latitude}')) ON CONFLICT(source_id,source_record_id) DO UPDATE SET municipality_id=excluded.municipality_id,permit_number=excluded.permit_number,content_fingerprint=excluded.content_fingerprint,mapping_version=excluded.mapping_version,contract_version=excluded.contract_version,record=excluded.record,violations=excluded.violations,confidence=excluded.confidence,last_seen_at=now(),last_run_id=excluded.last_run_id,raw_artifact_id=excluded.raw_artifact_id,geom=excluded.geom`, source.ID, recordID, identity.MunicipalityID, identity.PermitNumber, identity.ContentFingerprint, identity.MappingVersion, identity.ContractVersion, []byte(processed.Record), coalesceJSON(processed.Violations), coalesceJSON(processed.Confidence), runID, rawArtifactID)
				if e == nil {
					pageProcessed++
				}
			}
			if e != nil {
				_ = tx.Rollback(ctx)
				return struct{}{}, stageCounts{records: len(page.Records)}, e
			}
			if _, e = tx.Exec(ctx, `INSERT INTO source_mode_checkpoints(source_id,checkpoint_key,cursor,last_run_id,updated_at) VALUES($1,$2,$3,$4,now()) ON CONFLICT(source_id,checkpoint_key) DO UPDATE SET cursor=excluded.cursor,last_run_id=excluded.last_run_id,updated_at=now()`, source.ID, checkpointKey, page.NextCursor, runID); e != nil {
				_ = tx.Rollback(ctx)
				return struct{}{}, stageCounts{records: len(page.Records)}, e
			}
			if syncMode == "snapshot" {
				if _, e = tx.Exec(ctx, `INSERT INTO source_checkpoints(source_id,cursor,last_run_id,updated_at) VALUES($1,$2,$3,now()) ON CONFLICT(source_id) DO UPDATE SET cursor=excluded.cursor,last_run_id=excluded.last_run_id,updated_at=now()`, source.ID, page.NextCursor, runID); e != nil {
					_ = tx.Rollback(ctx)
					return struct{}{}, stageCounts{records: len(page.Records)}, e
				}
			}
			if e = tx.Commit(ctx); e != nil {
				return struct{}{}, stageCounts{records: len(page.Records)}, e
			}
			return struct{}{}, stageCounts{records: len(page.Records), processed: pageProcessed, quarantined: pageQuarantined}, nil
		})
		if e != nil {
			err = e
			return result, err
		}
		result.Processed += pageProcessed
		result.Quarantined += pageQuarantined
		result.Pages++
		result.Fetched += len(page.Records)
		cursor = page.NextCursor
		if page.Complete {
			result.Complete = true
			break
		}
	}
	if blocked {
		return result, fmt.Errorf("schema change requires approval before publication")
	}
	if !result.Complete {
		result.State = "partial"
	}
	return result, nil
}
func coalesceJSON(raw json.RawMessage) []byte {
	if len(raw) == 0 {
		return []byte(`{}`)
	}
	return raw
}
func shouldResumeCheckpoint(state string) bool {
	return state == "partial" || state == "failed" || state == "running" || state == "cancelled"
}
func syncCheckpoint(cfg Config) (mode, key, initialCursor string, err error) {
	mode = cfg.SyncMode
	if mode == "" {
		mode = "snapshot"
	}
	switch mode {
	case "snapshot":
		key = "snapshot"
	case "full_refresh":
		key = "full_refresh"
	case "backfill":
		if len(cfg.BackfillKey) < 1 || len(cfg.BackfillKey) > 64 {
			return "", "", "", fmt.Errorf("backfill key must be 1–64 characters")
		}
		for _, r := range cfg.BackfillKey {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.') {
				return "", "", "", fmt.Errorf("backfill key may contain only letters, numbers, dot, underscore, and hyphen")
			}
		}
		if len(cfg.StartCursor) > 1024 {
			return "", "", "", fmt.Errorf("start cursor exceeds 1024 characters")
		}
		key = "backfill:" + cfg.BackfillKey
		initialCursor = cfg.StartCursor
	default:
		return "", "", "", fmt.Errorf("sync mode must be snapshot, full_refresh, or backfill")
	}
	if mode != "backfill" && (cfg.StartCursor != "" || cfg.BackfillKey != "") {
		return "", "", "", fmt.Errorf("start cursor and backfill key are valid only for backfill mode")
	}
	return mode, key, initialCursor, nil
}
func ensureBucket(ctx context.Context, client *minio.Client, bucket string) error {
	var lastErr error
	for attempt := 0; attempt < 20; attempt++ {
		exists, err := client.BucketExists(ctx, bucket)
		if err == nil && exists {
			return nil
		}
		if err != nil {
			lastErr = err
		} else if err = client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err == nil {
			return nil
		} else {
			lastErr = err
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return fmt.Errorf("ensure S3 bucket %q: %w", bucket, lastErr)
}
func errorClass(err error) any {
	if err == nil {
		return nil
	}
	if errors.Is(err, errQualityUnavailable) {
		return "quality_unavailable"
	}
	var providerErr *connectors.ProviderError
	if errors.As(err, &providerErr) && providerErr.Kind == connectors.CircuitOpen {
		return "source_circuit_open"
	}
	if errors.As(err, &providerErr) && providerErr.Kind != connectors.Unsupported && !errors.Is(err, context.Canceled) {
		return "upstream_" + string(providerErr.Kind)
	}
	return "ingestion_error"
}
func safeError(err error) any {
	return errorClass(err)
}

func integer(value any) int64 { n, _ := strconv.ParseInt(fmt.Sprint(value), 10, 64); return n }
