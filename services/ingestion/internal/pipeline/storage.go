package pipeline

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

type StorageOptions struct {
	Action, Source, After        string
	Days, GraceHours, MaxObjects int
	Apply                        bool
}

type StorageResult struct {
	Action     string                   `json:"action"`
	Applied    bool                     `json:"applied"`
	Scanned    int                      `json:"scanned"`
	Bytes      int64                    `json:"bytes"`
	Referenced int                      `json:"referenced"`
	Orphans    int                      `json:"orphans"`
	Unmanaged  int                      `json:"unmanaged"`
	Candidates int                      `json:"candidates"`
	Deleted    int                      `json:"deleted"`
	Skipped    int                      `json:"skipped"`
	NextAfter  string                   `json:"nextAfter,omitempty"`
	BySource   map[string]*StorageUsage `json:"bySource,omitempty"`
	Policies   map[string]int           `json:"retentionDays,omitempty"`
}

type StorageUsage struct {
	Objects    int   `json:"objects"`
	Bytes      int64 `json:"bytes"`
	Referenced int   `json:"referenced"`
	Orphans    int   `json:"orphans"`
}

type storageCandidate struct {
	key, source, action string
	size                int64
	modified            time.Time
}

var rawPageName = regexp.MustCompile(`^page-[0-9]{6,}\.(json|csv)$`)

func managedSource(key string) (string, bool) {
	parts := strings.Split(key, "/")
	if len(parts) != 3 || parts[0] == "" || !rawPageName.MatchString(parts[2]) {
		return "", false
	}
	id, err := uuid.Parse(parts[1])
	if err != nil || id.String() != parts[1] {
		return "", false
	}
	return parts[0], true
}

// StorageMaintenance inventories current objects or applies an explicitly enabled lifecycle policy.
func StorageMaintenance(ctx context.Context, cfg Config, opt StorageOptions) (StorageResult, error) {
	out := StorageResult{Action: opt.Action, Applied: opt.Apply}
	if opt.MaxObjects < 1 || opt.MaxObjects > 1000000 || opt.GraceHours < 1 || opt.GraceHours > 87600 {
		return out, fmt.Errorf("invalid object limit or grace period")
	}
	if opt.Action != "report" && opt.Action != "reconcile" && opt.Action != "retain" && opt.Action != "policy" {
		return out, fmt.Errorf("unknown storage action")
	}
	if opt.Action == "policy" && (opt.Source == "" || opt.Days < 0 || opt.Days > 36500) {
		return out, fmt.Errorf("policy requires a source and days between 0 and 36500")
	}
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return out, err
	}
	defer pool.Close()
	if err = pool.Ping(ctx); err != nil {
		return out, err
	}
	if opt.Action == "policy" {
		var exists bool
		if err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM sources WHERE id=$1)`, opt.Source).Scan(&exists); err != nil {
			return out, err
		}
		if !exists {
			return out, fmt.Errorf("source not found")
		}
		if !opt.Apply {
			return out, nil
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			return out, err
		}
		defer tx.Rollback(context.Background())
		if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, opt.Source); err != nil {
			return out, err
		}
		if opt.Days == 0 {
			_, err = tx.Exec(ctx, `DELETE FROM raw_retention_policies WHERE source_id=$1`, opt.Source)
		} else {
			_, err = tx.Exec(ctx, `INSERT INTO raw_retention_policies(source_id,retention_days) VALUES($1,$2)
			  ON CONFLICT(source_id) DO UPDATE SET retention_days=excluded.retention_days,updated_at=now()`, opt.Source, opt.Days)
		}
		if err != nil {
			return out, err
		}
		_, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details)
		  VALUES('storage-cli','storage.retention_policy','source',$1,jsonb_build_object('days',$2::int))`, opt.Source, opt.Days)
		if err != nil {
			return out, err
		}
		return out, tx.Commit(ctx)
	}
	out.Policies = map[string]int{}
	policyRows, err := pool.Query(ctx, `SELECT source_id,retention_days FROM raw_retention_policies WHERE ($1='' OR source_id=$1)`, opt.Source)
	if err != nil {
		return out, err
	}
	for policyRows.Next() {
		var source string
		var days int
		if err = policyRows.Scan(&source, &days); err != nil {
			policyRows.Close()
			return out, err
		}
		out.Policies[source] = days
	}
	err = policyRows.Err()
	policyRows.Close()
	if err != nil {
		return out, err
	}
	s3, err := minio.New(cfg.S3Endpoint, &minio.Options{Creds: credentials.NewStaticV4(cfg.S3AccessKey, cfg.S3SecretKey, ""), Secure: cfg.S3UseSSL, BucketLookup: minio.BucketLookupPath})
	if err != nil {
		return out, err
	}
	if opt.Apply && opt.Action != "report" {
		// Complete interrupted deletions even when the object is no longer listed.
		rows, queryErr := pool.Query(ctx, `SELECT object_key,source_id,action,byte_length FROM raw_object_lifecycle_actions
		  WHERE completed_at IS NULL AND action=$1 AND ($2='' OR source_id=$2) ORDER BY requested_at LIMIT $3`,
			map[string]string{"reconcile": "orphan", "retain": "retention"}[opt.Action], opt.Source, opt.MaxObjects)
		if queryErr != nil {
			return out, queryErr
		}
		pending := []storageCandidate{}
		for rows.Next() {
			var c storageCandidate
			if err = rows.Scan(&c.key, &c.source, &c.action, &c.size); err != nil {
				rows.Close()
				return out, err
			}
			pending = append(pending, c)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return out, err
		}
		for _, c := range pending {
			deleted, e := deleteCandidate(ctx, pool, s3, cfg.S3Bucket, c, true)
			if e != nil {
				return out, e
			}
			if deleted {
				out.Deleted++
			} else {
				out.Skipped++
			}
		}
	}
	if opt.Action == "retain" {
		rows, e := pool.Query(ctx, `SELECT a.object_key,a.source_id,a.byte_length FROM raw_artifacts a
		  JOIN raw_retention_policies p ON p.source_id=a.source_id
		  WHERE a.deleted_at IS NULL AND a.deletion_requested_at IS NULL
		    AND a.created_at < now() - p.retention_days * interval '1 day'
		    AND ($1='' OR a.source_id=$1) AND a.object_key>$2 ORDER BY a.object_key LIMIT $3`, opt.Source, opt.After, opt.MaxObjects)
		if e != nil {
			return out, e
		}
		candidates := []storageCandidate{}
		for rows.Next() {
			c := storageCandidate{action: "retention"}
			if e = rows.Scan(&c.key, &c.source, &c.size); e != nil {
				rows.Close()
				return out, e
			}
			candidates = append(candidates, c)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return out, e
		}
		for _, c := range candidates {
			out.Scanned++
			out.Candidates++
			out.Bytes += c.size
			out.NextAfter = c.key
			if opt.Apply {
				deleted, e := deleteCandidate(ctx, pool, s3, cfg.S3Bucket, c, false)
				if e != nil {
					return out, e
				}
				if deleted {
					out.Deleted++
				} else {
					out.Skipped++
				}
			}
		}
		if len(candidates) < opt.MaxObjects {
			out.NextAfter = ""
		}
		return out, nil
	}
	out.BySource = map[string]*StorageUsage{}
	listCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	prefix := ""
	if opt.Source != "" {
		prefix = opt.Source + "/"
	}
	objects := s3.ListObjects(listCtx, cfg.S3Bucket, minio.ListObjectsOptions{Recursive: true, Prefix: prefix, StartAfter: opt.After})
	cutoff := time.Now().Add(-time.Duration(opt.GraceHours) * time.Hour)
	for object := range objects {
		if object.Err != nil {
			return out, object.Err
		}
		out.Scanned++
		out.Bytes += object.Size
		out.NextAfter = object.Key
		source, managed := managedSource(object.Key)
		if !managed {
			out.Unmanaged++
		} else {
			var referenced bool
			if err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM raw_artifacts WHERE object_key=$1)`, object.Key).Scan(&referenced); err != nil {
				return out, err
			}
			usage := out.BySource[source]
			if usage == nil {
				usage = &StorageUsage{}
				out.BySource[source] = usage
			}
			usage.Objects++
			usage.Bytes += object.Size
			if referenced {
				out.Referenced++
				usage.Referenced++
			} else {
				out.Orphans++
				usage.Orphans++
				if !object.LastModified.IsZero() && object.LastModified.Before(cutoff) {
					out.Candidates++
					if opt.Action == "reconcile" && opt.Apply {
						c := storageCandidate{key: object.Key, source: source, action: "orphan", size: object.Size, modified: object.LastModified}
						deleted, e := deleteCandidate(ctx, pool, s3, cfg.S3Bucket, c, false)
						if e != nil {
							return out, e
						}
						if deleted {
							out.Deleted++
						} else {
							out.Skipped++
						}
					}
				}
			}
		}
		if out.Scanned >= opt.MaxObjects {
			return out, nil
		}
	}
	if err = listCtx.Err(); err != nil {
		return out, err
	}
	out.NextAfter = ""
	return out, nil
}

// The source lock is also held by ingestion and replay. Persist intent before
// deleting so interrupted operations can be resumed without losing lineage.
func deleteCandidate(ctx context.Context, pool *pgxpool.Pool, s3 *minio.Client, bucket string, c storageCandidate, resume bool) (bool, error) {
	source, ok := managedSource(c.key)
	if !ok || source != c.source {
		return false, fmt.Errorf("invalid managed object key")
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Release()
	var locked bool
	if err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1,0))`, c.source).Scan(&locked); err != nil || !locked {
		return false, err
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock(hashtextextended($1,0))`, c.source)
	}()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(context.Background())
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM sources WHERE id=$1)`, c.source).Scan(&exists); err != nil {
		return false, err
	}
	if !exists {
		return false, nil
	}
	if resume {
		var pending bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM raw_object_lifecycle_actions
		  WHERE object_key=$1 AND action=$2 AND completed_at IS NULL)`, c.key, c.action).Scan(&pending); err != nil {
			return false, err
		}
		if !pending {
			return false, nil
		}
	}
	var artifactID *int64
	var artifactSource string
	var eligible bool
	err = tx.QueryRow(ctx, `SELECT id,a.source_id,coalesce(deleted_at IS NULL AND created_at < now() - p.retention_days * interval '1 day',false)
	  FROM raw_artifacts a LEFT JOIN raw_retention_policies p ON p.source_id=a.source_id
	  WHERE a.object_key=$1`, c.key).Scan(&artifactID, &artifactSource, &eligible)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	} else if err != nil {
		return false, err
	}
	if c.action == "orphan" && artifactID != nil {
		if resume {
			if _, err = tx.Exec(ctx, `UPDATE raw_object_lifecycle_actions SET completed_at=now(),outcome='skipped_reference' WHERE object_key=$1`, c.key); err != nil {
				return false, err
			}
			if err = tx.Commit(ctx); err != nil {
				return false, err
			}
		}
		return false, nil
	}
	if c.action == "retention" && (artifactID == nil || artifactSource != c.source || (!eligible && !resume)) {
		return false, nil
	}
	if c.action == "orphan" && !resume {
		info, statErr := s3.StatObject(ctx, bucket, c.key, minio.StatObjectOptions{})
		if statErr != nil {
			return false, statErr
		}
		if info.Size != c.size || info.LastModified.Unix() != c.modified.Unix() {
			return false, nil
		}
	}
	if !resume {
		var tag pgconn.CommandTag
		if tag, err = tx.Exec(ctx, `INSERT INTO raw_object_lifecycle_actions(object_key,source_id,action,byte_length)
		  VALUES($1,$2,$3,$4) ON CONFLICT(object_key) DO NOTHING`, c.key, c.source, c.action, c.size); err != nil {
			return false, err
		}
		if tag.RowsAffected() == 0 {
			return false, nil
		}
		if c.action == "retention" {
			if _, err = tx.Exec(ctx, `UPDATE raw_artifacts SET deletion_requested_at=coalesce(deletion_requested_at,now()) WHERE id=$1`, artifactID); err != nil {
				return false, err
			}
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return false, err
	}
	if err = s3.RemoveObject(ctx, bucket, c.key, minio.RemoveObjectOptions{}); err != nil {
		return false, err
	}
	tx, err = conn.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(context.Background())
	if c.action == "retention" {
		if _, err = tx.Exec(ctx, `UPDATE raw_artifacts SET deleted_at=coalesce(deleted_at,now()) WHERE object_key=$1`, c.key); err != nil {
			return false, err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE raw_object_lifecycle_actions SET completed_at=now(),outcome='deleted' WHERE object_key=$1`, c.key); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
