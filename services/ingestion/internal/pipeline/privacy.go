package pipeline

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

type PrivacyOptions struct {
	Action, Source string
	Days           int
	DaysSet, Apply bool
}
type PrivacyResult struct {
	Action     string `json:"action"`
	Source     string `json:"source"`
	Applied    bool   `json:"applied"`
	Records    int64  `json:"records"`
	RawObjects int64  `json:"rawObjects"`
}

var privacySourcePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$`)

// PrivacyMaintenance previews by default. Source erasure can be resumed after
// interruption and holds the same source lock as ingestion and replay.
func PrivacyMaintenance(ctx context.Context, cfg Config, opt PrivacyOptions) (PrivacyResult, error) {
	out := PrivacyResult{Action: opt.Action, Source: opt.Source, Applied: opt.Apply}
	if !privacySourcePattern.MatchString(opt.Source) || (opt.Action != "policy" && opt.Action != "prune" && opt.Action != "erase") {
		return out, fmt.Errorf("privacy requires a source and action policy, prune, or erase")
	}
	if opt.Action == "policy" && (!opt.DaysSet || opt.Days < 0 || opt.Days > 36500) {
		return out, fmt.Errorf("policy requires explicit days between 0 and 36500")
	}
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return out, err
	}
	defer pool.Close()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return out, err
	}
	defer conn.Release()
	var exists, locked bool
	if err = conn.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM sources WHERE id=$1)`, opt.Source).Scan(&exists); err != nil {
		return out, err
	}
	if !exists {
		return out, fmt.Errorf("source not found")
	}
	if err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1,0))`, opt.Source).Scan(&locked); err != nil {
		return out, err
	}
	if !locked {
		return out, fmt.Errorf("source is active; retry after ingestion finishes")
	}
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(c, `SELECT pg_advisory_unlock(hashtextextended($1,0))`, opt.Source)
	}()
	if opt.Action == "policy" {
		if !opt.Apply {
			return out, nil
		}
		tx, e := conn.Begin(ctx)
		if e != nil {
			return out, e
		}
		defer tx.Rollback(context.Background())
		if opt.Days == 0 {
			_, e = tx.Exec(ctx, `DELETE FROM privacy_record_retention WHERE source_id=$1`, opt.Source)
		} else {
			_, e = tx.Exec(ctx, `INSERT INTO privacy_record_retention(source_id,retention_days) VALUES($1,$2)
    ON CONFLICT(source_id) DO UPDATE SET retention_days=excluded.retention_days,updated_at=now()`, opt.Source, opt.Days)
		}
		if e != nil {
			return out, e
		}
		if _, e = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details)
   VALUES('privacy-cli','privacy.retention_policy','source',$1,jsonb_build_object('days',$2::int))`, opt.Source, opt.Days); e != nil {
			return out, e
		}
		return out, tx.Commit(ctx)
	}
	if opt.Action == "prune" {
		var days int
		if err = conn.QueryRow(ctx, `SELECT retention_days FROM privacy_record_retention WHERE source_id=$1`, opt.Source).Scan(&days); err != nil {
			return out, fmt.Errorf("record retention policy unavailable")
		}
		if err = conn.QueryRow(ctx, `SELECT count(*) FROM canonical_permits WHERE source_id=$1 AND last_seen_at < now()-$2*interval '1 day'`, opt.Source, days).Scan(&out.Records); err != nil {
			return out, err
		}
		if !opt.Apply {
			return out, nil
		}
		tx, e := conn.Begin(ctx)
		if e != nil {
			return out, e
		}
		defer tx.Rollback(context.Background())
		tag, e := tx.Exec(ctx, `DELETE FROM canonical_permits WHERE source_id=$1 AND last_seen_at < now()-$2*interval '1 day'`, opt.Source, days)
		if e != nil {
			return out, e
		}
		out.Records = tag.RowsAffected()
		if _, e = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details)
   VALUES('privacy-cli','privacy.records_pruned','source',$1,jsonb_build_object('records',$2::bigint))`, opt.Source, out.Records); e != nil {
			return out, e
		}
		return out, tx.Commit(ctx)
	}
	if cfg.S3Endpoint == "" || cfg.S3Bucket == "" {
		return out, fmt.Errorf("erase requires object storage configuration")
	}
	s3, err := minio.New(cfg.S3Endpoint, &minio.Options{Creds: credentials.NewStaticV4(cfg.S3AccessKey, cfg.S3SecretKey, ""), Secure: cfg.S3UseSSL, BucketLookup: minio.BucketLookupPath})
	if err != nil {
		return out, err
	}
	if err = conn.QueryRow(ctx, `SELECT count(*) FROM canonical_permits WHERE source_id=$1`, opt.Source).Scan(&out.Records); err != nil {
		return out, err
	}
	if err = conn.QueryRow(ctx, `SELECT count(*) FROM raw_artifacts WHERE source_id=$1 AND deleted_at IS NULL`, opt.Source).Scan(&out.RawObjects); err != nil {
		return out, err
	}
	if !opt.Apply {
		return out, nil
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(context.Background())
	for _, statement := range []string{
		`INSERT INTO privacy_source_deletions(source_id) VALUES($1) ON CONFLICT DO NOTHING`,
		`UPDATE sources SET enabled=false WHERE id=$1`,
		`UPDATE source_schedules SET enabled=false,updated_at=now() WHERE source_id=$1`,
		`UPDATE ingestion_jobs SET state='cancelled',finished_at=now(),options='{}',error_message=NULL WHERE source_id=$1 AND state IN ('queued','running')`,
		`UPDATE ingestion_jobs SET options='{}',error_message=NULL WHERE source_id=$1`,
		`UPDATE ingestion_runs SET error_message=NULL WHERE source_id=$1`,
		`DELETE FROM source_mode_checkpoints WHERE source_id=$1`,
		`DELETE FROM source_checkpoints WHERE source_id=$1`,
		`DELETE FROM ingestion_dead_letter_records WHERE source_id=$1`,
		`DELETE FROM canonical_permit_versions WHERE source_id=$1`,
		`DELETE FROM canonical_permits WHERE source_id=$1`,
		`UPDATE raw_artifacts SET deletion_requested_at=coalesce(deletion_requested_at,now()) WHERE source_id=$1 AND deleted_at IS NULL`,
	} {
		if _, err = tx.Exec(ctx, statement, opt.Source); err != nil {
			return out, err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE privacy_policy SET revision=revision+1 WHERE singleton`); err != nil {
		return out, err
	}
	if err = tx.Commit(ctx); err != nil {
		return out, err
	}
	// Include unreferenced pages and all object versions under this source.
	if err = removeObjectVersions(ctx, s3, cfg.S3Bucket, opt.Source+"/", false); err != nil {
		return out, err
	}
	tx, err = conn.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, `UPDATE raw_artifacts SET deleted_at=coalesce(deleted_at,now()) WHERE source_id=$1`, opt.Source); err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, `UPDATE raw_object_lifecycle_actions SET completed_at=coalesce(completed_at,now()),outcome='deleted' WHERE source_id=$1 AND completed_at IS NULL`, opt.Source); err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, `UPDATE privacy_source_deletions SET completed_at=now() WHERE source_id=$1`, opt.Source); err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details)
  VALUES('privacy-cli','privacy.source_erased','source',$1,jsonb_build_object('records',$2::bigint,'rawObjects',$3::bigint))`, opt.Source, out.Records, out.RawObjects); err != nil {
		return out, err
	}
	return out, tx.Commit(ctx)
}

// removeObjectVersions removes managed objects, including noncurrent versions
// and delete markers. Listing in batches makes interrupted deletion resumable.
func removeObjectVersions(ctx context.Context, s3 *minio.Client, bucket, prefix string, exact bool) error {
	for {
		listCtx, cancel := context.WithCancel(ctx)
		objects := make([]minio.ObjectInfo, 0, 1000)
		for object := range s3.ListObjects(listCtx, bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true, WithVersions: true}) {
			if object.Err != nil {
				cancel()
				return object.Err
			}
			if exact && object.Key != prefix {
				break
			}
			objects = append(objects, object)
			if len(objects) == 1000 {
				break
			}
		}
		cancel()
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(objects) == 0 {
			return nil
		}
		for _, object := range objects {
			if _, ok := managedSource(object.Key); !ok {
				return fmt.Errorf("unrecognized object under source prefix; review storage before completing deletion")
			}
			if err := s3.RemoveObject(ctx, bucket, object.Key, minio.RemoveObjectOptions{VersionID: object.VersionID}); err != nil {
				return err
			}
		}
	}
}
