package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	telemetry "github.com/ranajahanzaib/permit-data-quality-engine/packages/telemetry-go"
	"github.com/ranajahanzaib/permit-data-quality-engine/services/ingestion/internal/connectors"
	"github.com/ranajahanzaib/permit-data-quality-engine/services/ingestion/internal/registry"
)

const (
	jobLeaseDuration     = 30 * time.Second
	jobHeartbeatInterval = time.Second
	jobPollInterval      = 2 * time.Second
	jobMaxAttempts       = 3
)

type JobOptions struct {
	MaxPages     int               `json:"maxPages"`
	PageSize     int               `json:"pageSize"`
	Mode         string            `json:"mode,omitempty"`
	StartCursor  string            `json:"startCursor,omitempty"`
	BackfillKey  string            `json:"backfillKey,omitempty"`
	ReplayRunID  string            `json:"replayRunId,omitempty"`
	TraceContext map[string]string `json:"traceContext,omitempty"`
}

type Job struct {
	ID       int64
	SourceID string
	Options  JobOptions
}

// RunWorker claims one job per source, heartbeats leases while work is active,
// recovers expired leases, and exits when its context is cancelled.
func RunWorker(ctx context.Context, cfg Config, sources registry.Registry, workerID string) error {
	if workerID == "" {
		workerID = fmt.Sprintf("worker-%d", os.Getpid())
	}
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err = pool.Ping(ctx); err != nil {
		return err
	}
	metricsCtx, stopMetrics := context.WithCancel(ctx)
	defer stopMetrics()
	go observeWorker(metricsCtx, pool)
	for {
		job, found, err := claimJob(ctx, pool, workerID)
		if err != nil {
			return err
		}
		if found {
			source, enabled, sourceErr := workerSource(ctx, pool, sources, job.SourceID)
			if sourceErr != nil {
				_ = finishJob(context.Background(), pool, job.ID, workerID, "failed", errors.New("source configuration is unavailable"))
				continue
			}
			if !enabled {
				_ = finishJob(context.Background(), pool, job.ID, workerID, "failed", errors.New("source is disabled"))
				continue
			}
			if source.ID == "" {
				_ = finishJob(context.Background(), pool, job.ID, workerID, "failed", errors.New("source is missing from the configured registry"))
				continue
			}
			if job.Options.MaxPages == 0 {
				job.Options.MaxPages = 1
			}
			if job.Options.PageSize == 0 {
				job.Options.PageSize = 100
			}
			jobCfg := cfg
			jobCfg.MaxPages, jobCfg.PageSize, jobCfg.JobID = job.Options.MaxPages, job.Options.PageSize, job.ID
			jobCfg.SyncMode, jobCfg.StartCursor, jobCfg.BackfillKey = job.Options.Mode, job.Options.StartCursor, job.Options.BackfillKey
			err = executeJob(ctx, pool, workerID, job, source, jobCfg)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("ingestion job %d failed: %s", job.ID, safeError(err))
			}
			continue
		}
		timer := time.NewTimer(jobPollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func workerSource(ctx context.Context, pool *pgxpool.Pool, configured registry.Registry, sourceID string) (registry.Entry, bool, error) {
	var source registry.Entry
	var enabled bool
	var raw []byte
	err := pool.QueryRow(ctx, `SELECT enabled,configuration FROM sources WHERE id=$1`, sourceID).Scan(&enabled, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		source, enabled = configured.Find(sourceID)
		return source, enabled, nil
	}
	if err != nil {
		return registry.Entry{}, false, err
	}
	if err = json.Unmarshal(raw, &source); err != nil {
		return registry.Entry{}, false, err
	}
	if source.ID == "" {
		source, _ = configured.Find(sourceID)
	}
	if source.ID != sourceID || source.Provider == "" || source.MetadataEndpoint == "" {
		return registry.Entry{}, false, errors.New("invalid source configuration")
	}
	return source, enabled, nil
}

func observeWorker(ctx context.Context, pool *pgxpool.Pool) {
	refresh := func() {
		queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		counts := map[string]float64{"queued": 0, "running": 0, "failed": 0, "succeeded": 0, "cancelled": 0}
		rows, err := pool.Query(queryCtx, "SELECT state,count(*) FROM ingestion_jobs GROUP BY state")
		if err != nil {
			return
		}
		for rows.Next() {
			var state string
			var count float64
			if err = rows.Scan(&state, &count); err != nil {
				rows.Close()
				return
			}
			counts[state] = count
		}
		rows.Close()
		if rows.Err() != nil {
			return
		}
		for state, count := range counts {
			telemetry.Queue(state, count)
		}
		runs, err := pool.Query(queryCtx, `SELECT source_id,state,count(*)::double precision,
		  coalesce(sum(records_processed),0)::double precision,
		  coalesce(sum(records_quarantined),0)::double precision FROM ingestion_runs GROUP BY source_id,state`)
		if err != nil {
			return
		}
		var totals []telemetry.RunTotals
		for runs.Next() {
			var item telemetry.RunTotals
			if err = runs.Scan(&item.Source, &item.State, &item.Runs, &item.Records, &item.Quarantined); err != nil {
				runs.Close()
				return
			}
			totals = append(totals, item)
		}
		runs.Close()
		if runs.Err() == nil {
			telemetry.StoredRuns(totals)
		}
		var bytes float64
		if err = pool.QueryRow(queryCtx, "SELECT coalesce(sum(byte_length),0)::double precision FROM raw_artifacts WHERE deleted_at IS NULL").Scan(&bytes); err == nil {
			telemetry.Storage(bytes)
		}
		if err = pool.QueryRow(queryCtx, "SELECT pg_database_size(current_database())::double precision").Scan(&bytes); err == nil {
			telemetry.DatabaseStorage(bytes)
		}
	}
	refresh()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			refresh()
		}
	}
}

func executeJob(parent context.Context, pool *pgxpool.Pool, workerID string, job Job, source registry.Entry, cfg Config) (err error) {
	parent = telemetry.JobContext(parent, job.Options.TraceContext)
	parent, span := telemetry.Start(parent, "worker.job")
	telemetry.Source(span, source.ID)
	defer func() { telemetry.End(span, err) }()
	jobCtx, cancelJob := context.WithCancel(parent)
	heartbeatCtx, stopHeartbeat := context.WithCancel(parent)
	heartbeatDone := make(chan struct{})
	go heartbeatLease(heartbeatCtx, pool, workerID, job.ID, cancelJob, heartbeatDone)
	var runErr error
	if job.Options.ReplayRunID != "" {
		_, runErr = ReplayRaw(jobCtx, source, cfg, job.Options.ReplayRunID, job.Options.MaxPages)
	} else {
		_, runErr = Ingest(jobCtx, source, cfg)
	}
	stopHeartbeat()
	<-heartbeatDone
	cancelJob()
	if parent.Err() != nil {
		return parent.Err()
	}
	if runErr != nil {
		if retryableJobError(runErr) {
			requeued, retryErr := retryJobLater(context.Background(), pool, job.ID, workerID, runErr)
			if retryErr != nil {
				return errors.Join(runErr, retryErr)
			}
			if requeued {
				return runErr
			}
		}
		state := "failed"
		terminalErr := runErr
		if errors.Is(runErr, context.Canceled) {
			state = "cancelled"
			terminalErr = nil
		}
		if finishErr := finishJob(context.Background(), pool, job.ID, workerID, state, terminalErr); finishErr != nil {
			return errors.Join(runErr, finishErr)
		}
		return runErr
	}
	return finishJob(context.Background(), pool, job.ID, workerID, "succeeded", nil)
}

func retryableJobError(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, errQualityUnavailable) {
		return true
	}
	var providerErr *connectors.ProviderError
	if !errors.As(err, &providerErr) {
		return false
	}
	switch providerErr.Kind {
	case connectors.Unavailable, connectors.CircuitOpen:
		return true
	case connectors.UpstreamHTTP:
		return providerErr.Status == 429 || providerErr.Status >= 500
	default:
		return false
	}
}

func retryJobLater(ctx context.Context, pool *pgxpool.Pool, jobID int64, workerID string, runErr error) (bool, error) {
	var providerErr *connectors.ProviderError
	var minimumDelay float64
	if errors.As(runErr, &providerErr) && providerErr.Kind == connectors.CircuitOpen {
		minimumDelay = 30
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE ingestion_jobs SET state='queued',lease_owner=NULL,lease_until=NULL,
	  available_at=now() + (greatest($6::double precision,least(60,power(2,attempts)::int) + random())) * interval '1 second',
	  error_class=$3,error_message=$4 WHERE id=$1 AND lease_owner=$2 AND state='running'
	  AND attempts<$5 AND cancel_requested_at IS NULL`, jobID, workerID, errorClass(runErr), safeError(runErr), jobMaxAttempts, minimumDelay)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, tx.Commit(ctx)
	}
	details, _ := json.Marshal(map[string]any{"jobId": jobID, "errorClass": errorClass(runErr)})
	if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details)
	  VALUES($1,'job.retry_scheduled','ingestion_job',$2,$3)`, workerID, fmt.Sprint(jobID), details); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func heartbeatLease(ctx context.Context, pool *pgxpool.Pool, workerID string, jobID int64, cancel context.CancelFunc, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(jobHeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			queryCtx, stop := context.WithTimeout(ctx, 5*time.Second)
			tag, err := pool.Exec(queryCtx, `UPDATE ingestion_jobs SET lease_until=now()+$3::interval WHERE id=$1 AND state='running' AND lease_owner=$2 AND cancel_requested_at IS NULL`, jobID, workerID, jobLeaseDuration.String())
			stop()
			if err != nil || tag.RowsAffected() != 1 {
				cancel()
				return
			}
		}
	}
}

func claimJob(ctx context.Context, pool *pgxpool.Pool, workerID string) (Job, bool, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return Job{}, false, err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `UPDATE pipeline_stages s SET status=CASE WHEN j.cancel_requested_at IS NULL THEN 'failed' ELSE 'cancelled' END,
	  finished_at=now(),duration_ms=greatest(0,extract(epoch FROM (now()-s.started_at))*1000)::bigint,
	  error_class=CASE WHEN j.cancel_requested_at IS NULL THEN 'worker_lease_expired' ELSE 'cancelled' END
	  FROM ingestion_runs r JOIN ingestion_jobs j ON j.id=r.job_id
	  WHERE s.run_id=r.id AND s.status='running' AND r.state='running' AND j.state='running' AND j.lease_until<now()`)
	if err != nil {
		return Job{}, false, err
	}
	_, err = tx.Exec(ctx, `UPDATE ingestion_runs r SET state=CASE WHEN j.cancel_requested_at IS NULL THEN 'failed' ELSE 'cancelled' END,finished_at=now(),error_class=CASE WHEN j.cancel_requested_at IS NULL THEN 'worker_lease_expired' ELSE 'cancelled' END,error_message='worker lease expired before run completion' FROM ingestion_jobs j WHERE r.job_id=j.id AND r.state='running' AND j.state='running' AND j.lease_until < now()`)
	if err != nil {
		return Job{}, false, err
	}
	_, err = tx.Exec(ctx, `UPDATE ingestion_jobs SET state=CASE WHEN cancel_requested_at IS NOT NULL THEN 'cancelled' WHEN attempts >= $1 THEN 'failed' ELSE 'queued' END,lease_owner=NULL,lease_until=NULL,finished_at=CASE WHEN cancel_requested_at IS NOT NULL OR attempts >= $1 THEN now() ELSE NULL END,error_class=CASE WHEN cancel_requested_at IS NULL THEN 'worker_lease_expired' ELSE 'cancelled' END,error_message='worker lease expired' WHERE state='running' AND lease_until < now()`, jobMaxAttempts)
	if err != nil {
		return Job{}, false, err
	}
	_, err = tx.Exec(ctx, `WITH created AS (
		INSERT INTO incidents(source_id,kind,severity,status,fingerprint,title,details)
		SELECT j.source_id,'worker_failure','critical','open','ingestion-job:'||j.id,'Worker lease exhausted for ingestion job '||j.id,jsonb_build_object('jobId',j.id,'errorClass',j.error_class,'errorMessage',j.error_message)
		FROM ingestion_jobs j WHERE j.state='failed' AND j.error_class='worker_lease_expired'
		AND NOT EXISTS (SELECT 1 FROM incidents i WHERE i.fingerprint='ingestion-job:'||j.id)
		RETURNING id,fingerprint,details
	) INSERT INTO audit_events(actor,action,target_type,target_id,details)
	SELECT 'worker-recovery','incident.opened','incident',created.id::text,created.details FROM created`)
	if err != nil {
		return Job{}, false, err
	}
	if err = enqueueDueSchedule(ctx, tx); err != nil {
		return Job{}, false, err
	}
	var job Job
	var rawOptions []byte
	err = tx.QueryRow(ctx, `SELECT j.id,j.source_id,j.options FROM ingestion_jobs j WHERE j.state='queued' AND j.available_at<=now() AND NOT EXISTS (SELECT 1 FROM ingestion_jobs active WHERE active.source_id=j.source_id AND active.state='running' AND active.lease_until>now()) ORDER BY j.requested_at,j.id FOR UPDATE OF j SKIP LOCKED LIMIT 1`).Scan(&job.ID, &job.SourceID, &rawOptions)
	if errors.Is(err, pgx.ErrNoRows) {
		if err = tx.Commit(ctx); err != nil {
			return Job{}, false, err
		}
		return Job{}, false, nil
	}
	if err != nil {
		return Job{}, false, err
	}
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, job.SourceID); err != nil {
		return Job{}, false, err
	}
	var active bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ingestion_jobs WHERE source_id=$1 AND state='running' AND lease_until>now())`, job.SourceID).Scan(&active); err != nil {
		return Job{}, false, err
	}
	if active {
		if err = tx.Commit(ctx); err != nil {
			return Job{}, false, err
		}
		return Job{}, false, nil
	}
	if err = json.Unmarshal(rawOptions, &job.Options); err != nil {
		return Job{}, false, err
	}
	_, err = tx.Exec(ctx, `UPDATE ingestion_jobs SET state='running',lease_owner=$2,lease_until=now()+$3::interval,started_at=COALESCE(started_at,now()),finished_at=NULL,attempts=attempts+1,error_class=NULL,error_message=NULL WHERE id=$1`, job.ID, workerID, jobLeaseDuration.String())
	if err != nil {
		return Job{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Job{}, false, err
	}
	return job, true, nil
}

func enqueueDueSchedule(ctx context.Context, tx pgx.Tx) error {
	var sourceID string
	var intervalSeconds, maxPages, pageSize int
	err := tx.QueryRow(ctx, `SELECT ss.source_id,ss.interval_seconds,ss.max_pages,ss.page_size FROM source_schedules ss JOIN sources s ON s.id=ss.source_id WHERE ss.enabled AND s.enabled AND ss.next_run_at<=now() AND NOT EXISTS (SELECT 1 FROM ingestion_jobs j WHERE j.source_id=ss.source_id AND (j.state='queued' OR (j.state='running' AND j.lease_until>now()))) ORDER BY ss.next_run_at,ss.source_id FOR UPDATE OF ss SKIP LOCKED LIMIT 1`).Scan(&sourceID, &intervalSeconds, &maxPages, &pageSize)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	options, _ := json.Marshal(JobOptions{MaxPages: maxPages, PageSize: pageSize})
	var jobID int64
	if err = tx.QueryRow(ctx, `INSERT INTO ingestion_jobs(source_id,state,requested_by,options) VALUES($1,'queued','schedule',$2) RETURNING id`, sourceID, options).Scan(&jobID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE source_schedules SET next_run_at=now()+($2::int * interval '1 second'),last_job_id=$3,updated_at=now() WHERE source_id=$1`, sourceID, intervalSeconds, jobID); err != nil {
		return err
	}
	details, _ := json.Marshal(map[string]any{"sourceId": sourceID, "scheduleIntervalSeconds": intervalSeconds, "maxPages": maxPages, "pageSize": pageSize})
	_, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details) VALUES('scheduler','job.scheduled','ingestion_job',$1,$2)`, fmt.Sprint(jobID), details)
	return err
}

func finishJob(ctx context.Context, pool *pgxpool.Pool, jobID int64, workerID, state string, runErr error) error {
	var class, message any
	if runErr != nil {
		class, message = errorClass(runErr), safeError(runErr)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var sourceID string
	err = tx.QueryRow(ctx, `UPDATE ingestion_jobs SET state=$3,finished_at=now(),lease_owner=NULL,lease_until=NULL,error_class=$4,error_message=$5 WHERE id=$1 AND state='running' AND lease_owner=$2 RETURNING source_id`, jobID, workerID, state, class, message).Scan(&sourceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return tx.Commit(ctx)
	}
	if err != nil {
		return err
	}
	if state == "failed" {
		fingerprint := fmt.Sprintf("ingestion-job:%d", jobID)
		details, _ := json.Marshal(map[string]any{"jobId": jobID, "errorClass": class, "errorMessage": message})
		var incidentID int64
		err = tx.QueryRow(ctx, `SELECT id FROM incidents WHERE fingerprint=$1 AND status IN ('open','acknowledged','resolved') ORDER BY CASE status WHEN 'open' THEN 0 WHEN 'acknowledged' THEN 1 ELSE 2 END,updated_at DESC LIMIT 1 FOR UPDATE`, fingerprint).Scan(&incidentID)
		if errors.Is(err, pgx.ErrNoRows) {
			err = tx.QueryRow(ctx, `INSERT INTO incidents(source_id,kind,severity,status,fingerprint,title,details) VALUES($1,'worker_failure','error','open',$2,$3,$4) RETURNING id`, sourceID, fingerprint, fmt.Sprintf("Ingestion job %d failed", jobID), details).Scan(&incidentID)
		} else if err == nil {
			_, err = tx.Exec(ctx, `UPDATE incidents SET source_id=$2,kind='worker_failure',severity='error',status='open',title=$3,details=$4,opened_at=now(),updated_at=now(),resolved_at=NULL WHERE id=$1`, incidentID, sourceID, fmt.Sprintf("Ingestion job %d failed", jobID), details)
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details) VALUES($1,'incident.opened','incident',$2,$3)`, workerID, fmt.Sprint(incidentID), details)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
