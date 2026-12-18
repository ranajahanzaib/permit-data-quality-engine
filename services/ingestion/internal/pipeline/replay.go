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

// ReplayRaw reruns the current quality contract against the immutable pages of
// a previous run. It creates a linked run and never reads or changes cursors.
func ReplayRaw(ctx context.Context, source registry.Entry, cfg Config, originalRunID string, maxPages int) (result RunResult, err error) {
	ctx, span := telemetry.Start(ctx, "ingestion.replay")
	telemetry.Source(span, source.ID)
	defer func() {
		outcome := result.State
		if err != nil || outcome == "" {
			outcome = "failed"
		}
		telemetry.RunResult(source.ID, outcome, result.Processed, result.Quarantined)
		telemetry.End(span, err)
	}()
	if maxPages < 1 || maxPages > 10000 {
		return result, fmt.Errorf("max replay pages must be between 1 and 10000")
	}
	originalID, err := uuid.Parse(originalRunID)
	if err != nil {
		return result, fmt.Errorf("invalid source run identifier")
	}
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return result, err
	}
	defer pool.Close()
	if err = pool.Ping(ctx); err != nil {
		return result, err
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return result, err
	}
	defer conn.Release()
	var locked bool
	if err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1,0))`, source.ID).Scan(&locked); err != nil {
		return result, err
	}
	if !locked {
		return result, fmt.Errorf("another ingestion is already active for source %s", source.ID)
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtextextended($1,0))`, source.ID)
	}()

	var erased bool
	if err = conn.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM privacy_source_deletions WHERE source_id=$1)`, source.ID).Scan(&erased); err != nil {
		return result, err
	}
	if erased {
		return result, fmt.Errorf("source is subject to a deletion request")
	}
	var originalSource, metadataHash string
	var metadata []byte
	err = pool.QueryRow(ctx, `SELECT r.source_id,COALESCE(r.metadata_sha256,''),s.schema FROM ingestion_runs r LEFT JOIN schema_snapshots s ON s.source_id=r.source_id AND s.schema_sha256=r.metadata_sha256 WHERE r.id=$1`, originalID).Scan(&originalSource, &metadataHash, &metadata)
	if errors.Is(err, pgx.ErrNoRows) {
		return result, fmt.Errorf("source run not found")
	}
	if err != nil {
		return result, err
	}
	if originalSource != source.ID {
		return result, fmt.Errorf("source run does not belong to source %s", source.ID)
	}
	var unavailable bool
	if err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM (
	  SELECT deleted_at,deletion_requested_at FROM raw_artifacts WHERE run_id=$1 ORDER BY page_number LIMIT $2
	  ) pages WHERE deleted_at IS NOT NULL OR deletion_requested_at IS NOT NULL)`, originalID, maxPages).Scan(&unavailable); err != nil {
		return result, err
	}
	if unavailable {
		return result, fmt.Errorf("source run contains raw pages removed by retention")
	}
	var pending bool
	if err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM source_schema_reviews WHERE source_id=$1 AND schema_hash=$2 AND state='pending')`, source.ID, metadataHash).Scan(&pending); err != nil {
		return result, err
	}
	if pending {
		return result, fmt.Errorf("schema change requires approval before replay")
	}
	if metadataHash == "" || len(metadata) == 0 {
		return result, fmt.Errorf("source run has no stored metadata snapshot")
	}
	identityField, err := replayIdentityField(source.Provider, metadata, source.IdentityField)
	if err != nil {
		return result, err
	}

	s3, err := minio.New(cfg.S3Endpoint, &minio.Options{Creds: credentials.NewStaticV4(cfg.S3AccessKey, cfg.S3SecretKey, ""), Secure: cfg.S3UseSSL, BucketLookup: minio.BucketLookupPath})
	if err != nil {
		return result, err
	}
	if err = ensureBucket(ctx, s3, cfg.S3Bucket); err != nil {
		return result, err
	}
	runID := uuid.New()
	result = RunResult{RunID: runID.String(), SourceID: source.ID, Mode: "raw_replay", State: "running"}
	var jobID any
	if cfg.JobID > 0 {
		jobID = cfg.JobID
	}
	if _, err = pool.Exec(ctx, `INSERT INTO ingestion_runs(id,source_id,job_id,mode,state,metadata_sha256,replay_of_run_id,trace_id) VALUES($1,$2,$3,'raw_replay','running',$4,$5,nullif($6,''))`, runID, source.ID, jobID, metadataHash, originalID, telemetry.TraceID(ctx)); err != nil {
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
		_, _ = pool.Exec(context.Background(), `UPDATE ingestion_runs SET state=$2,finished_at=now(),records_fetched=$3,records_processed=$4,pages_fetched=$5,error_class=$6,error_message=$7,records_quarantined=$8 WHERE id=$1`, runID, state, result.Fetched, result.Processed, result.Pages, errorClass(err), safeError(err), result.Quarantined)
	}()
	var totalArtifacts int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM raw_artifacts WHERE run_id=$1`, originalID).Scan(&totalArtifacts); err != nil {
		return result, err
	}
	rows, err := pool.Query(ctx, `SELECT object_key,sha256,byte_length,page_number,id,media_type,identity_field,(deleted_at IS NOT NULL OR deletion_requested_at IS NOT NULL) FROM raw_artifacts WHERE run_id=$1 ORDER BY page_number LIMIT $2`, originalID, maxPages)
	if err != nil {
		return result, err
	}
	type artifact struct {
		key, checksum string
		length        int64
		page          int
		id            int64
		mediaType     string
		identity      *string
		deleted       bool
	}
	artifacts := make([]artifact, 0, maxPages)
	for rows.Next() {
		var a artifact
		if err = rows.Scan(&a.key, &a.checksum, &a.length, &a.page, &a.id, &a.mediaType, &a.identity, &a.deleted); err != nil {
			rows.Close()
			return result, err
		}
		artifacts = append(artifacts, a)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return result, err
	}
	rows.Close()
	var approvedReview bool
	if err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM source_schema_reviews WHERE source_id=$1 AND schema_hash=$2 AND state='approved')`, source.ID, metadataHash).Scan(&approvedReview); err != nil {
		return result, err
	}
	if approvedReview && len(artifacts) != totalArtifacts {
		return result, fmt.Errorf("schema review replay requires all stored pages")
	}
	if len(artifacts) == 0 {
		return result, fmt.Errorf("source run has no raw pages to replay")
	}
	var reviewTx pgx.Tx
	if approvedReview {
		reviewTx, err = pool.Begin(ctx)
		if err != nil {
			return result, err
		}
		defer reviewTx.Rollback(context.Background())
	}
	quality := &http.Client{Timeout: 30 * time.Second}
	for _, a := range artifacts {
		pageIdentity := identityField
		if a.identity != nil && *a.identity != "" {
			pageIdentity = *a.identity
		}
		records, readStageErr := measureStage(ctx, pool, runID.String(), "replay_read", a.page, func(ctx context.Context) ([]connectors.Record, stageCounts, error) {
			if a.deleted {
				return nil, stageCounts{}, fmt.Errorf("raw artifact page %d has been removed by retention", a.page)
			}
			if a.length < 1 || a.length > 8<<20 {
				return nil, stageCounts{}, fmt.Errorf("raw artifact page %d has invalid byte length", a.page)
			}
			object, getErr := s3.GetObject(ctx, cfg.S3Bucket, a.key, minio.GetObjectOptions{})
			if getErr != nil {
				return nil, stageCounts{}, fmt.Errorf("read raw artifact page %d: %w", a.page, getErr)
			}
			raw, readErr := io.ReadAll(io.LimitReader(object, (8<<20)+1))
			closeErr := object.Close()
			if readErr != nil {
				return nil, stageCounts{}, fmt.Errorf("read raw artifact page %d: %w", a.page, readErr)
			}
			if closeErr != nil {
				return nil, stageCounts{}, fmt.Errorf("close raw artifact page %d: %w", a.page, closeErr)
			}
			if int64(len(raw)) != a.length {
				return nil, stageCounts{}, fmt.Errorf("raw artifact page %d length mismatch", a.page)
			}
			digest := sha256.Sum256(raw)
			if !strings.EqualFold(hex.EncodeToString(digest[:]), a.checksum) {
				return nil, stageCounts{}, fmt.Errorf("raw artifact page %d checksum mismatch", a.page)
			}
			var records []connectors.Record
			var decodeErr error
			if source.Provider == "CKAN" && a.mediaType == "text/csv" {
				records, decodeErr = connectors.DecodeCSVPage(raw)
			} else {
				records, decodeErr = connectors.DecodeRawPage(source.Provider, raw)
			}
			if decodeErr != nil {
				return nil, stageCounts{}, fmt.Errorf("decode raw artifact page %d: %w", a.page, decodeErr)
			}
			return records, stageCounts{records: len(records)}, nil
		})
		if readStageErr != nil {
			return result, readStageErr
		}
		pageProcessed, pageQuarantined := 0, 0
		_, stageErr := measureStage(ctx, pool, runID.String(), "replay_process", a.page, func(ctx context.Context) (struct{}, stageCounts, error) {
			tx := reviewTx
			if tx == nil {
				var beginErr error
				tx, beginErr = pool.Begin(ctx)
				if beginErr != nil {
					return struct{}{}, stageCounts{records: len(records)}, beginErr
				}
			}

			for rowIndex, row := range records {
				if _, valid := sourceRecordIdentity(row, pageIdentity); !valid {
					err = recordDeadLetter(ctx, tx, source.ID, runID.String(), a.id, rowIndex, "invalid_identity")
					if err != nil {
						break
					}
					pageQuarantined++
					continue
				}
				if err = processReplayRecord(ctx, tx, quality, cfg.QualityURL, source, pageIdentity, runID, a.id, row, reviewTx != nil); err != nil {
					if errors.Is(err, errRecordTooLarge) {
						err = recordDeadLetter(ctx, tx, source.ID, runID.String(), a.id, rowIndex, "quality_payload_too_large")
						if err == nil {
							pageQuarantined++
							continue
						}
					}
					break
				}
				pageProcessed++
			}
			if err != nil {
				_ = tx.Rollback(ctx)
				return struct{}{}, stageCounts{records: len(records)}, err
			}
			if reviewTx == nil {
				if err = tx.Commit(ctx); err != nil {
					return struct{}{}, stageCounts{records: len(records)}, err
				}
			}
			return struct{}{}, stageCounts{records: len(records), processed: pageProcessed, quarantined: pageQuarantined}, nil
		})
		if stageErr != nil {
			return result, stageErr
		}
		result.Processed += pageProcessed
		result.Quarantined += pageQuarantined
		result.Pages++
		result.Fetched += len(records)
	}
	if reviewTx != nil {
		if result.Quarantined > 0 {
			return result, fmt.Errorf("schema review replay contains quarantined records")
		}
		if err = reviewTx.Commit(ctx); err != nil {
			return result, err
		}
	}
	result.Complete = len(artifacts) == totalArtifacts
	if !result.Complete {
		result.State = "partial"
	}
	return result, nil
}

func replayIdentityField(provider string, metadata []byte, configured string) (string, error) {
	switch provider {
	case "Socrata":
		field := strings.TrimSpace(configured)
		if field == "" || strings.Contains(strings.ToLower(field), "verify") {
			return "", fmt.Errorf("source has no verified configured identity; replay refused")
		}
		return field, nil
	case "ArcGIS REST":
		var snapshot struct {
			ObjectIDField string `json:"objectIdField"`
		}
		if err := json.Unmarshal(metadata, &snapshot); err != nil {
			return "", fmt.Errorf("invalid stored ArcGIS metadata snapshot: %w", err)
		}
		if snapshot.ObjectIDField == "" {
			return "", fmt.Errorf("stored ArcGIS metadata has no object ID field")
		}
		return snapshot.ObjectIDField, nil
	case "CARTO":
		return "cartodb_id", nil
	case "CKAN":
		return "_id", nil
	default:
		return "", fmt.Errorf("raw replay is unsupported for provider %q", provider)
	}
}

func processReplayRecord(ctx context.Context, tx pgx.Tx, quality *http.Client, qualityURL string, source registry.Entry, identityField string, runID uuid.UUID, artifactID int64, row connectors.Record, strict bool) error {
	recordID, valid := sourceRecordIdentity(row, identityField)
	if !valid {
		return fmt.Errorf("record has invalid source identity")
	}
	body, _ := json.Marshal(map[string]any{"source_id": source.ID, "municipality_id": strings.ToLower(strings.ReplaceAll(source.Municipality, " ", "-")), "source_record_id": recordID, "raw_record": row, "mapping": source.Mapping})
	if len(body) > 2_000_000 {
		return errRecordTooLarge
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(qualityURL, "/")+"/v1/process", bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := quality.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: request failed", errQualityUnavailable)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusRequestEntityTooLarge {
		return errRecordTooLarge
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if response.StatusCode == 429 || response.StatusCode >= 500 {
			return fmt.Errorf("%w: HTTP %d", errQualityUnavailable, response.StatusCode)
		}
		return fmt.Errorf("quality engine returned HTTP %d", response.StatusCode)
	}
	var processed canonicalResponse
	responseBytes, err := io.ReadAll(io.LimitReader(response.Body, (2<<20)+1))
	if err != nil {
		return err
	}
	if len(responseBytes) > 2<<20 {
		return errRecordTooLarge
	}
	if err = json.Unmarshal(responseBytes, &processed); err != nil {
		return err
	}
	if strict {
		var violations []struct {
			Severity string `json:"severity"`
		}
		if err = json.Unmarshal(processed.Violations, &violations); err != nil {
			return err
		}
		for _, v := range violations {
			if v.Severity == "error" || v.Severity == "critical" {
				return fmt.Errorf("schema review replay failed validation")
			}
		}
	}
	var identity canonicalIdentity
	if err = json.Unmarshal(processed.Record, &identity); err != nil {
		return err
	}
	if identity.SourceRecordID != recordID {
		return fmt.Errorf("quality engine identity mismatch")
	}
	_, err = tx.Exec(ctx, `INSERT INTO canonical_permits(source_id,source_record_id,municipality_id,permit_number,content_fingerprint,mapping_version,contract_version,record,violations,confidence,last_run_id,raw_artifact_id,geom) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,permitsignal_safe_point($8::jsonb #>> '{fields,longitude}',$8::jsonb #>> '{fields,latitude}')) ON CONFLICT(source_id,source_record_id) DO UPDATE SET municipality_id=excluded.municipality_id,permit_number=excluded.permit_number,content_fingerprint=excluded.content_fingerprint,mapping_version=excluded.mapping_version,contract_version=excluded.contract_version,record=excluded.record,violations=excluded.violations,confidence=excluded.confidence,last_run_id=excluded.last_run_id,raw_artifact_id=excluded.raw_artifact_id,geom=excluded.geom`, source.ID, recordID, identity.MunicipalityID, identity.PermitNumber, identity.ContentFingerprint, identity.MappingVersion, identity.ContractVersion, []byte(processed.Record), coalesceJSON(processed.Violations), coalesceJSON(processed.Confidence), runID, artifactID)
	return err
}
