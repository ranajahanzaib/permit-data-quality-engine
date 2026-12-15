package pipeline

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// Requires a migrated test database and an S3-compatible service with bucket creation permission.
func TestStorageLifecycleIntegration(t *testing.T) {
	dsn, endpoint := os.Getenv("TEST_DATABASE_URL"), os.Getenv("TEST_S3_ENDPOINT")
	if dsn == "" || endpoint == "" {
		t.Skip("set TEST_DATABASE_URL and TEST_S3_ENDPOINT to run")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cfg := Config{DatabaseURL: dsn, S3Endpoint: endpoint, S3Bucket: "storage-test-" + uuid.NewString(), S3AccessKey: os.Getenv("TEST_S3_ACCESS_KEY"), S3SecretKey: os.Getenv("TEST_S3_SECRET_KEY"), S3UseSSL: os.Getenv("TEST_S3_USE_SSL") == "true"}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s3, err := minio.New(endpoint, &minio.Options{Creds: credentials.NewStaticV4(cfg.S3AccessKey, cfg.S3SecretKey, ""), Secure: cfg.S3UseSSL, BucketLookup: minio.BucketLookupPath})
	if err != nil {
		t.Fatal(err)
	}
	if err = s3.MakeBucket(ctx, cfg.S3Bucket, minio.MakeBucketOptions{}); err != nil {
		t.Fatal(err)
	}
	source, run := "storage-test-"+uuid.NewString(), uuid.NewString()
	key, orphan := source+"/"+run+"/page-000001.json", source+"/"+run+"/page-000002.json"
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		_ = s3.RemoveObject(cleanup, cfg.S3Bucket, key, minio.RemoveObjectOptions{})
		_ = s3.RemoveObject(cleanup, cfg.S3Bucket, orphan, minio.RemoveObjectOptions{})
		_ = s3.RemoveBucket(cleanup, cfg.S3Bucket)
		_, _ = pool.Exec(cleanup, `DELETE FROM raw_object_lifecycle_actions WHERE source_id=$1`, source)
		_, _ = pool.Exec(cleanup, `DELETE FROM raw_retention_policies WHERE source_id=$1`, source)
		_, _ = pool.Exec(cleanup, `DELETE FROM pipeline_stages WHERE run_id=$1`, run)
		_, _ = pool.Exec(cleanup, `DELETE FROM raw_artifacts WHERE source_id=$1`, source)
		_, _ = pool.Exec(cleanup, `DELETE FROM ingestion_runs WHERE id=$1`, run)
		_, _ = pool.Exec(cleanup, `DELETE FROM audit_events WHERE target_type='source' AND target_id=$1`, source)
		_, _ = pool.Exec(cleanup, `DELETE FROM sources WHERE id=$1`, source)
	}()
	if _, err = pool.Exec(ctx, `INSERT INTO sources(id,municipality,provider,dataset_id,endpoint,metadata_endpoint)
	  VALUES($1,'Test','CKAN','test','https://example.org','https://example.org')`, source); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO ingestion_runs(id,source_id,mode,state) VALUES($1,$2,'snapshot','succeeded')`, run, source); err != nil {
		t.Fatal(err)
	}
	for _, object := range []string{key, orphan} {
		if _, err = s3.PutObject(ctx, cfg.S3Bucket, object, bytes.NewReader([]byte("{}")), 2, minio.PutObjectOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = pool.Exec(ctx, `INSERT INTO raw_artifacts(run_id,source_id,object_key,sha256,byte_length,page_number,created_at)
	  VALUES($1,$2,$3,'digest',2,1,now()-interval '31 days')`, run, source, key); err != nil {
		t.Fatal(err)
	}
	_, err = measureStage(ctx, pool, run, "fetch", 1, func(ctx context.Context) (int, stageCounts, error) { return 2, stageCounts{records: 2}, nil })
	if err != nil {
		t.Fatal(err)
	}
	var stageCount int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM pipeline_stages WHERE run_id=$1 AND status='succeeded' AND records=2 AND records_per_second>0`, run).Scan(&stageCount); err != nil || stageCount != 1 {
		t.Fatalf("stage metrics %d: %v", stageCount, err)
	}
	opt := StorageOptions{Action: "report", Source: source, GraceHours: 24, MaxObjects: 100}
	report, err := StorageMaintenance(ctx, cfg, opt)
	if err != nil || report.Referenced != 1 || report.Orphans != 1 {
		t.Fatalf("report %+v: %v", report, err)
	}
	info, err := s3.StatObject(ctx, cfg.S3Bucket, orphan, minio.StatObjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := deleteCandidate(ctx, pool, s3, cfg.S3Bucket, storageCandidate{key: orphan, source: source, action: "orphan", size: info.Size, modified: info.LastModified}, false)
	if err != nil || !deleted {
		t.Fatalf("orphan deletion %v: %v", deleted, err)
	}
	if deleted, err = deleteCandidate(ctx, pool, s3, cfg.S3Bucket, storageCandidate{key: key, source: source, action: "orphan"}, false); err != nil || deleted {
		t.Fatalf("referenced object removed %v: %v", deleted, err)
	}
	opt.Action, opt.Days, opt.Apply = "policy", 30, true
	if _, err = StorageMaintenance(ctx, cfg, opt); err != nil {
		t.Fatal(err)
	}
	opt.Action = "retain"
	opt.Apply = false
	report, err = StorageMaintenance(ctx, cfg, opt)
	if err != nil || report.Candidates != 1 || report.Deleted != 0 {
		t.Fatalf("retention preview %+v: %v", report, err)
	}
	opt.Apply = true
	report, err = StorageMaintenance(ctx, cfg, opt)
	if err != nil || report.Deleted != 1 {
		t.Fatalf("retention %+v: %v", report, err)
	}
	var removed bool
	if err = pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM raw_artifacts WHERE object_key=$1`, key).Scan(&removed); err != nil || !removed {
		t.Fatalf("lineage tombstone %v: %v", removed, err)
	}
}
