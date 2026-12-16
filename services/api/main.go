package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	telemetry "github.com/ranajahanzaib/permit-data-quality-engine/packages/telemetry-go"
)

type server struct {
	db             *pgxpool.Pool
	users          map[string]authUser
	dummyUser      authUser
	secureCookie   bool
	allowedOrigins []string
	loginMu        sync.Mutex
	loginAttempts  map[string]loginThrottle
}
type overview struct {
	SourceCount          int64      `json:"sourceCount"`
	CanonicalRecordCount int64      `json:"canonicalRecordCount"`
	RunCount             int64      `json:"runCount"`
	SucceededRunCount    int64      `json:"succeededRunCount"`
	PartialRunCount      int64      `json:"partialRunCount"`
	FailedRunCount       int64      `json:"failedRunCount"`
	AverageConfidence    *float64   `json:"averageConfidence"`
	LatestRunAt          *time.Time `json:"latestRunAt"`
	ObservedAt           time.Time  `json:"observedAt"`
}
type run struct {
	ID                 string     `json:"id"`
	SourceID           string     `json:"sourceId"`
	State              string     `json:"state"`
	Mode               string     `json:"mode"`
	ReplayOfRunID      *string    `json:"replayOfRunId"`
	StartedAt          time.Time  `json:"startedAt"`
	FinishedAt         *time.Time `json:"finishedAt"`
	PagesFetched       int64      `json:"pagesFetched"`
	RecordsFetched     int64      `json:"recordsFetched"`
	RecordsProcessed   int64      `json:"recordsProcessed"`
	RecordsQuarantined int64      `json:"recordsQuarantined"`
}
type permitSummary struct {
	SourceID       string    `json:"sourceId"`
	SourceRecordID string    `json:"sourceRecordId"`
	MunicipalityID string    `json:"municipalityId"`
	PermitNumber   *string   `json:"permitNumber"`
	Confidence     *float64  `json:"confidence"`
	ViolationCount int       `json:"violationCount"`
	LastSeenAt     time.Time `json:"lastSeenAt"`
}
type duplicateReview struct {
	ID                  int64           `json:"id"`
	Status              string          `json:"status"`
	Score               float64         `json:"score"`
	AlgorithmVersion    string          `json:"algorithmVersion"`
	Evidence            json.RawMessage `json:"evidence"`
	Notes               string          `json:"notes"`
	ReviewedBy          *string         `json:"reviewedBy"`
	ReviewedAt          *time.Time      `json:"reviewedAt"`
	FirstObservedAt     time.Time       `json:"firstObservedAt"`
	LastObservedAt      time.Time       `json:"lastObservedAt"`
	LeftSourceID        string          `json:"leftSourceId"`
	LeftRecordID        string          `json:"leftRecordId"`
	LeftMunicipalityID  string          `json:"leftMunicipalityId"`
	LeftPermitNumber    *string         `json:"leftPermitNumber"`
	LeftCategory        *string         `json:"leftCategory"`
	LeftIssuanceDate    *string         `json:"leftIssuanceDate"`
	RightSourceID       string          `json:"rightSourceId"`
	RightRecordID       string          `json:"rightRecordId"`
	RightMunicipalityID string          `json:"rightMunicipalityId"`
	RightPermitNumber   *string         `json:"rightPermitNumber"`
	RightCategory       *string         `json:"rightCategory"`
	RightIssuanceDate   *string         `json:"rightIssuanceDate"`
}
type reportSourceSummary struct {
	SourceID            string     `json:"sourceId"`
	MunicipalityID      string     `json:"municipalityId"`
	RecordCount         int64      `json:"recordCount"`
	ScoredRecordCount   int64      `json:"scoredRecordCount"`
	UnscoredRecordCount int64      `json:"unscoredRecordCount"`
	LowConfidenceCount  int64      `json:"lowConfidenceCount"`
	AverageConfidence   *float64   `json:"averageConfidence"`
	LastSeenAt          *time.Time `json:"lastSeenAt"`
}
type page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"nextCursor,omitempty"`
}
type runCursor struct {
	StartedAt time.Time `json:"startedAt"`
	ID        string    `json:"id"`
}
type permitCursor struct {
	SourceID string `json:"sourceId"`
	RecordID string `json:"recordId"`
}
type syncRequest struct {
	MaxPages    int    `json:"maxPages"`
	PageSize    int    `json:"pageSize"`
	Mode        string `json:"mode,omitempty"`
	StartCursor string `json:"startCursor,omitempty"`
	BackfillKey string `json:"backfillKey,omitempty"`
	ReplayRunID string `json:"replayRunId,omitempty"`
}
type jobSummary struct {
	ID                int64           `json:"id"`
	SourceID          string          `json:"sourceId"`
	State             string          `json:"state"`
	Attempts          int             `json:"attempts"`
	RequestedAt       time.Time       `json:"requestedAt"`
	StartedAt         *time.Time      `json:"startedAt"`
	FinishedAt        *time.Time      `json:"finishedAt"`
	LeaseUntil        *time.Time      `json:"leaseUntil"`
	CancelRequestedAt *time.Time      `json:"cancelRequestedAt"`
	Options           json.RawMessage `json:"options"`
	ErrorClass        *string         `json:"errorClass"`
	ErrorMessage      *string         `json:"errorMessage"`
}
type incident struct {
	ID           int64           `json:"id"`
	SourceID     *string         `json:"sourceId"`
	Municipality *string         `json:"municipality"`
	Kind         string          `json:"kind"`
	Severity     string          `json:"severity"`
	Status       string          `json:"status"`
	Fingerprint  string          `json:"fingerprint"`
	Title        string          `json:"title"`
	Details      json.RawMessage `json:"details"`
	OpenedAt     time.Time       `json:"openedAt"`
	UpdatedAt    time.Time       `json:"updatedAt"`
	AssignedTo   *string         `json:"assignedTo"`
	ResolvedAt   *time.Time      `json:"resolvedAt"`
}
type sourceSchedule struct {
	SourceID        string     `json:"sourceId"`
	Configured      bool       `json:"configured"`
	Enabled         bool       `json:"enabled"`
	IntervalSeconds int        `json:"intervalSeconds"`
	MaxPages        int        `json:"maxPages"`
	PageSize        int        `json:"pageSize"`
	NextRunAt       time.Time  `json:"nextRunAt"`
	LastJobID       *int64     `json:"lastJobId"`
	UpdatedAt       *time.Time `json:"updatedAt"`
}
type scheduleRequest struct {
	Enabled         bool `json:"enabled"`
	IntervalSeconds int  `json:"intervalSeconds"`
	MaxPages        int  `json:"maxPages"`
	PageSize        int  `json:"pageSize"`
}

var requestCount atomic.Uint64

func init() {
	telemetry.RegisterCounter("permitsignal_api_requests_total", "Total HTTP requests handled by this process.", func() float64 {
		return float64(requestCount.Load())
	})
}

func main() {
	shutdown, err := telemetry.Init(context.Background(), "permitsignal-api")
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = shutdown(ctx)
	}()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("DATABASE_URL is required")
	}
	bind := os.Getenv("API_BIND")
	if bind == "" {
		bind = "127.0.0.1:8080"
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err = pool.Ping(ctx); err != nil {
		log.Fatal(err)
	}
	users, err := loadAuthUsers()
	if err != nil {
		log.Fatal(err)
	}
	s := &server{db: pool, users: users, dummyUser: makeDummyAuthUser(), secureCookie: strings.EqualFold(os.Getenv("PERMITSIGNAL_COOKIE_SECURE"), "true"), allowedOrigins: parseAllowedOrigins(os.Getenv("PERMITSIGNAL_ALLOWED_ORIGINS")), loginAttempts: map[string]loginThrottle{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/auth/login", s.login)
	mux.HandleFunc("POST /v1/auth/logout", s.logout)
	mux.HandleFunc("GET /v1/auth/me", s.me)
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /readyz", s.health)
	mux.HandleFunc("GET /metrics", metrics)
	mux.HandleFunc("GET /v1/overview", s.overview)
	mux.HandleFunc("GET /v1/privacy/policy", s.getPrivacyPolicy)
	mux.HandleFunc("PUT /v1/privacy/policy", s.putPrivacyPolicy)
	mux.HandleFunc("GET /v1/events", s.events)
	mux.HandleFunc("GET /v1/sources", s.listSources)
	mux.HandleFunc("POST /v1/sources", s.createSource)
	mux.HandleFunc("GET /v1/sources/{sourceID}", s.getSource)
	mux.HandleFunc("PATCH /v1/sources/{sourceID}", s.updateSource)
	mux.HandleFunc("GET /v1/runs", s.runs)
	mux.HandleFunc("GET /v1/runs/{runID}", s.runDetail)
	mux.HandleFunc("GET /v1/runs/{runID}/logs", s.runLogs)
	mux.HandleFunc("GET /v1/runs/{runID}/stages", s.runStages)
	mux.HandleFunc("POST /v1/runs/{runID}/replay", s.enqueueReplay)
	mux.HandleFunc("GET /v1/permits", s.permits)
	mux.HandleFunc("GET /v1/permits/{sourceID}/{recordID}", s.permitDetail)
	mux.HandleFunc("GET /v1/permits/{sourceID}/{recordID}/versions", s.permitVersions)
	mux.HandleFunc("GET /v1/permits/{sourceID}/{recordID}/confidence", s.permitConfidenceHistory)
	mux.HandleFunc("GET /v1/permits/{sourceID}/{recordID}/lineage", s.recordLineage)
	mux.HandleFunc("GET /v1/permits/export.csv", s.exportPermitsCSV)
	mux.HandleFunc("GET /v1/lineage/{sourceID}/{recordID}", s.recordLineage)
	mux.HandleFunc("GET /v1/quality/summary", s.qualitySummary)
	mux.HandleFunc("GET /v1/quality/violations", s.qualityViolations)
	mux.HandleFunc("GET /v1/quality/completeness", s.qualityCompleteness)
	mux.HandleFunc("GET /v1/quality/trends", s.qualityTrends)
	mux.HandleFunc("GET /v1/confidence/records/{sourceID}/{recordID}", s.recordConfidenceHistory)
	mux.HandleFunc("GET /v1/confidence/sources/{sourceID}", s.sourceReliabilityHistory)
	mux.HandleFunc("GET /v1/reports/quality", s.qualityReport)
	mux.HandleFunc("GET /v1/reports", s.reportSnapshots)
	mux.HandleFunc("POST /v1/reports", s.createReport)
	mux.HandleFunc("GET /v1/reports/snapshots", s.reportSnapshots)
	mux.HandleFunc("GET /v1/reports/snapshots/{snapshotID}/{report}/{format}", s.downloadReport)
	mux.HandleFunc("GET /v1/analytics/snapshots", s.analyticalSnapshots)
	mux.HandleFunc("GET /v1/analytics/query/{dataset}", s.analyticalQuery)
	mux.HandleFunc("GET /v1/schemas", s.schemaSnapshots)
	mux.HandleFunc("GET /v1/schemas/{sourceID}/diff", s.schemaDiff)
	mux.HandleFunc("GET /v1/geography", s.geographicCoverage)
	mux.HandleFunc("GET /v1/duplicates", s.duplicateReviews)
	mux.HandleFunc("POST /v1/duplicates/discover", s.discoverDuplicates)
	mux.HandleFunc("PATCH /v1/duplicates/{reviewID}", s.updateDuplicateReview)
	mux.HandleFunc("POST /v1/sources/{sourceID}/sync", s.enqueueSync)
	mux.HandleFunc("GET /v1/sources/{sourceID}/schedule", s.getSchedule)
	mux.HandleFunc("PUT /v1/sources/{sourceID}/schedule", s.putSchedule)
	mux.HandleFunc("GET /v1/jobs/{jobID}", s.getJob)
	mux.HandleFunc("GET /v1/dead-letters/jobs", s.deadLetterJobs)
	mux.HandleFunc("GET /v1/dead-letters/records", s.deadLetterRecords)
	mux.HandleFunc("POST /v1/jobs/{jobID}/cancel", s.cancelJob)
	mux.HandleFunc("POST /v1/jobs/{jobID}/retry", s.retryJob)
	mux.HandleFunc("GET /v1/incidents", s.incidents)
	mux.HandleFunc("GET /v1/incidents/{incidentID}/timeline", s.incidentTimeline)
	mux.HandleFunc("GET /v1/alert-policies", s.alertPolicies)
	mux.HandleFunc("PUT /v1/alert-policies/{kind}", s.updateAlertPolicy)
	mux.HandleFunc("PATCH /v1/incidents/{incidentID}", s.updateIncident)
	address := bind
	if strings.HasPrefix(bind, "0.0.0.0:") {
		address = "127.0.0.1:" + strings.TrimPrefix(bind, "0.0.0.0:")
	}
	log.Printf("PermitSignal API listening on %s", address)
	server := &http.Server{Addr: bind, Handler: telemetry.Handler(s.authMiddleware(countRequests(secureHeaders(mux))), mux), ReadHeaderTimeout: 5 * time.Second}
	stopCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-stopCtx.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
	}()
	if err = server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func (s *server) enqueueSync(w http.ResponseWriter, r *http.Request) {
	sourceID := r.PathValue("sourceID")
	if sourceID == "" || len(sourceID) > 128 {
		writeError(w, 400, "invalid source identifier")
		return
	}
	request := syncRequest{MaxPages: 1, PageSize: 100}
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, 400, "invalid sync options")
			return
		}
	}
	request, err := normalizeSyncRequest(request)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "could not enqueue synchronization")
		return
	}
	defer tx.Rollback(ctx)
	var enabled bool
	if err = tx.QueryRow(ctx, `SELECT enabled FROM sources WHERE id=$1 FOR UPDATE`, sourceID).Scan(&enabled); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, 404, "source not found")
		} else {
			writeError(w, 503, "could not enqueue synchronization")
		}
		return
	}
	if !enabled {
		writeError(w, 409, "source is disabled")
		return
	}
	var existing jobSummary
	err = tx.QueryRow(ctx, `SELECT id,source_id,state,attempts,requested_at,started_at,finished_at,lease_until,cancel_requested_at,options,error_class,error_message FROM ingestion_jobs WHERE source_id=$1 AND (state='queued' OR (state='running' AND lease_until>now())) ORDER BY requested_at,id LIMIT 1`, sourceID).Scan(&existing.ID, &existing.SourceID, &existing.State, &existing.Attempts, &existing.RequestedAt, &existing.StartedAt, &existing.FinishedAt, &existing.LeaseUntil, &existing.CancelRequestedAt, &existing.Options, &existing.ErrorClass, &existing.ErrorMessage)
	if err == nil {
		var existingRequest syncRequest
		if json.Unmarshal(existing.Options, &existingRequest) != nil {
			writeError(w, 503, "could not read active synchronization options")
			return
		}
		if existingRequest.ReplayRunID != "" {
			writeError(w, 409, "source already has an active raw replay")
			return
		}
		existingRequest, err = normalizeSyncRequest(existingRequest)
		if err != nil {
			writeError(w, 503, "could not read active synchronization options")
			return
		}
		if !reflect.DeepEqual(existingRequest, request) {
			writeError(w, 409, "source already has an active synchronization with different options")
			return
		}
		if err = tx.Commit(ctx); err != nil {
			writeError(w, 503, "could not read active synchronization")
			return
		}
		writeJSON(w, 200, existing)
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 503, "could not enqueue synchronization")
		return
	}
	options := telemetry.JobOptions(ctx, request)
	actor := principalFromRequest(r).Username
	err = tx.QueryRow(ctx, `INSERT INTO ingestion_jobs(source_id,state,requested_by,options) VALUES($1,'queued',$2,$3) RETURNING id,source_id,state,attempts,requested_at,started_at,finished_at,lease_until,cancel_requested_at,options,error_class,error_message`, sourceID, actor, options).Scan(&existing.ID, &existing.SourceID, &existing.State, &existing.Attempts, &existing.RequestedAt, &existing.StartedAt, &existing.FinishedAt, &existing.LeaseUntil, &existing.CancelRequestedAt, &existing.Options, &existing.ErrorClass, &existing.ErrorMessage)
	if err != nil {
		writeError(w, 503, "could not enqueue synchronization")
		return
	}
	details, _ := json.Marshal(map[string]any{"jobId": existing.ID, "mode": request.Mode, "maxPages": request.MaxPages, "pageSize": request.PageSize})
	if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details) VALUES($1,'sync.queued','source',$2,$3)`, actor, sourceID, details); err != nil {
		writeError(w, 503, "sync audit unavailable")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		writeError(w, 503, "could not enqueue synchronization")
		return
	}
	writeJSON(w, 202, existing)
}

func (s *server) enqueueReplay(w http.ResponseWriter, r *http.Request) {
	runID := strings.TrimSpace(r.PathValue("runID"))
	compactRunID := strings.ReplaceAll(runID, "-", "")
	if len(runID) != 36 || len(compactRunID) != 32 || runID[8] != '-' || runID[13] != '-' || runID[18] != '-' || runID[23] != '-' {
		writeError(w, 400, "invalid run identifier")
		return
	}
	if _, err := hex.DecodeString(compactRunID); err != nil {
		writeError(w, 400, "invalid run identifier")
		return
	}
	request := struct {
		MaxPages int `json:"maxPages"`
	}{MaxPages: 100}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, 400, "invalid replay options")
		return
	}
	if request.MaxPages == 0 {
		request.MaxPages = 100
	}
	if request.MaxPages < 1 || request.MaxPages > 10000 {
		writeError(w, 400, "maxPages must be 1–10000")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "could not enqueue replay")
		return
	}
	defer tx.Rollback(ctx)
	var sourceID string
	var hasArtifacts, unavailable bool
	err = tx.QueryRow(ctx, `SELECT r.source_id,EXISTS(SELECT 1 FROM raw_artifacts a WHERE a.run_id=r.id),
	  EXISTS(SELECT 1 FROM (SELECT deleted_at,deletion_requested_at FROM raw_artifacts WHERE run_id=r.id ORDER BY page_number LIMIT $2) pages
	    WHERE deleted_at IS NOT NULL OR deletion_requested_at IS NOT NULL)
	  FROM ingestion_runs r JOIN sources s ON s.id=r.source_id WHERE r.id=$1 AND s.enabled FOR UPDATE OF s`, runID, request.MaxPages).Scan(&sourceID, &hasArtifacts, &unavailable)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 404, "run not found or source disabled")
		return
	}
	if err != nil {
		writeError(w, 503, "could not inspect source run")
		return
	}
	if !hasArtifacts {
		writeError(w, 409, "source run has no immutable raw pages to replay")
		return
	}
	if unavailable {
		writeError(w, 409, "source run contains raw pages removed by retention")
		return
	}
	var active bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ingestion_jobs WHERE source_id=$1 AND (state='queued' OR (state='running' AND lease_until>now())))`, sourceID).Scan(&active); err != nil {
		writeError(w, 503, "could not inspect source activity")
		return
	}
	if active {
		writeError(w, 409, "source already has an active ingestion job")
		return
	}
	actor := principalFromRequest(r).Username
	options := telemetry.JobOptions(ctx, map[string]any{"maxPages": request.MaxPages, "pageSize": 100, "mode": "raw_replay", "replayRunId": runID})
	var job jobSummary
	err = tx.QueryRow(ctx, `INSERT INTO ingestion_jobs(source_id,state,requested_by,options) VALUES($1,'queued',$2,$3) RETURNING id,source_id,state,attempts,requested_at,started_at,finished_at,lease_until,cancel_requested_at,options,error_class,error_message`, sourceID, actor, options).Scan(&job.ID, &job.SourceID, &job.State, &job.Attempts, &job.RequestedAt, &job.StartedAt, &job.FinishedAt, &job.LeaseUntil, &job.CancelRequestedAt, &job.Options, &job.ErrorClass, &job.ErrorMessage)
	if err != nil {
		writeError(w, 503, "could not enqueue replay")
		return
	}
	details, _ := json.Marshal(map[string]any{"jobId": job.ID, "maxPages": request.MaxPages})
	if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details) VALUES($1,'run.replay_queued','run',$2,$3)`, actor, runID, details); err != nil {
		writeError(w, 503, "replay audit unavailable")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		writeError(w, 503, "could not enqueue replay")
		return
	}
	writeJSON(w, 202, job)
}

func (s *server) getSchedule(w http.ResponseWriter, r *http.Request) {
	sourceID := r.PathValue("sourceID")
	if sourceID == "" || len(sourceID) > 128 {
		writeError(w, 400, "invalid source identifier")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	var schedule sourceSchedule
	err := s.db.QueryRow(ctx, `SELECT s.id,ss.source_id IS NOT NULL,COALESCE(ss.enabled,false),COALESCE(ss.interval_seconds,86400),COALESCE(ss.max_pages,1),COALESCE(ss.page_size,100),COALESCE(ss.next_run_at,now()+interval '1 day'),ss.last_job_id,ss.updated_at FROM sources s LEFT JOIN source_schedules ss ON ss.source_id=s.id WHERE s.id=$1`, sourceID).Scan(&schedule.SourceID, &schedule.Configured, &schedule.Enabled, &schedule.IntervalSeconds, &schedule.MaxPages, &schedule.PageSize, &schedule.NextRunAt, &schedule.LastJobID, &schedule.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 404, "source not found")
		return
	}
	if err != nil {
		writeError(w, 503, "source schedule unavailable")
		return
	}
	writeJSON(w, 200, schedule)
}

func (s *server) putSchedule(w http.ResponseWriter, r *http.Request) {
	sourceID := r.PathValue("sourceID")
	if sourceID == "" || len(sourceID) > 128 {
		writeError(w, 400, "invalid source identifier")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var request scheduleRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeError(w, 400, "invalid schedule options")
		return
	}
	request, err := normalizeScheduleRequest(request)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "schedule update unavailable")
		return
	}
	defer tx.Rollback(ctx)
	var sourceEnabled bool
	if err = tx.QueryRow(ctx, `SELECT enabled FROM sources WHERE id=$1 FOR UPDATE`, sourceID).Scan(&sourceEnabled); errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 404, "source not found")
		return
	}
	if err != nil {
		writeError(w, 503, "schedule update unavailable")
		return
	}
	if request.Enabled && !sourceEnabled {
		writeError(w, 409, "source is disabled")
		return
	}
	var schedule sourceSchedule
	err = tx.QueryRow(ctx, `INSERT INTO source_schedules(source_id,enabled,interval_seconds,max_pages,page_size,next_run_at,updated_at) VALUES($1,$2,$3,$4,$5,now()+($3::int * interval '1 second'),now()) ON CONFLICT(source_id) DO UPDATE SET enabled=excluded.enabled,interval_seconds=excluded.interval_seconds,max_pages=excluded.max_pages,page_size=excluded.page_size,next_run_at=now()+(excluded.interval_seconds * interval '1 second'),updated_at=now() RETURNING source_id,true,enabled,interval_seconds,max_pages,page_size,next_run_at,last_job_id,updated_at`, sourceID, request.Enabled, request.IntervalSeconds, request.MaxPages, request.PageSize).Scan(&schedule.SourceID, &schedule.Configured, &schedule.Enabled, &schedule.IntervalSeconds, &schedule.MaxPages, &schedule.PageSize, &schedule.NextRunAt, &schedule.LastJobID, &schedule.UpdatedAt)
	if err != nil {
		log.Print("schedule upsert failed")
		writeError(w, 503, "schedule update unavailable")
		return
	}
	details, _ := json.Marshal(map[string]any{"enabled": schedule.Enabled, "intervalSeconds": schedule.IntervalSeconds, "maxPages": schedule.MaxPages, "pageSize": schedule.PageSize})
	if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details) VALUES($1,'schedule.updated','source',$2,$3)`, principalFromRequest(r).Username, sourceID, details); err != nil {
		writeError(w, 503, "schedule audit unavailable")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		log.Print("schedule transaction commit failed")
		writeError(w, 503, "schedule update unavailable")
		return
	}
	writeJSON(w, 200, schedule)
}

func normalizeScheduleRequest(request scheduleRequest) (scheduleRequest, error) {
	if request.IntervalSeconds == 0 {
		request.IntervalSeconds = 86400
	}
	if request.MaxPages == 0 {
		request.MaxPages = 1
	}
	if request.PageSize == 0 {
		request.PageSize = 100
	}
	if request.IntervalSeconds < 60 || request.IntervalSeconds > 2592000 {
		return request, errors.New("schedule interval must be between 60 and 2592000 seconds")
	}
	if request.MaxPages < 1 || request.MaxPages > 10000 {
		return request, errors.New("max pages must be between 1 and 10000")
	}
	if request.PageSize < 1 || request.PageSize > 1000 {
		return request, errors.New("page size must be between 1 and 1000")
	}
	return request, nil
}

func (s *server) getJob(w http.ResponseWriter, r *http.Request) {
	id, err := parseJobID(r.PathValue("jobID"))
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	var job jobSummary
	err = s.db.QueryRow(ctx, `SELECT id,source_id,state,attempts,requested_at,started_at,finished_at,lease_until,cancel_requested_at,options,error_class,error_message FROM ingestion_jobs WHERE id=$1`, id).Scan(&job.ID, &job.SourceID, &job.State, &job.Attempts, &job.RequestedAt, &job.StartedAt, &job.FinishedAt, &job.LeaseUntil, &job.CancelRequestedAt, &job.Options, &job.ErrorClass, &job.ErrorMessage)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 404, "job not found")
		return
	}
	if err != nil {
		writeError(w, 503, "job status unavailable")
		return
	}
	writeJSON(w, 200, job)
}

func (s *server) cancelJob(w http.ResponseWriter, r *http.Request) {
	id, err := parseJobID(r.PathValue("jobID"))
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "job cancellation unavailable")
		return
	}
	defer tx.Rollback(ctx)
	var job jobSummary
	err = tx.QueryRow(ctx, `UPDATE ingestion_jobs SET state='cancelled',finished_at=now(),lease_owner=NULL,lease_until=NULL WHERE id=$1 AND state='queued' RETURNING id,source_id,state,attempts,requested_at,started_at,finished_at,lease_until,cancel_requested_at,options,error_class,error_message`, id).Scan(&job.ID, &job.SourceID, &job.State, &job.Attempts, &job.RequestedAt, &job.StartedAt, &job.FinishedAt, &job.LeaseUntil, &job.CancelRequestedAt, &job.Options, &job.ErrorClass, &job.ErrorMessage)
	if err == nil {
		actor := principalFromRequest(r).Username
		details, _ := json.Marshal(map[string]any{"jobId": job.ID, "state": job.State})
		if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details) VALUES($1,'job.cancelled','job',$2,$3)`, actor, strconv.FormatInt(job.ID, 10), details); err != nil {
			writeError(w, 503, "job cancellation audit unavailable")
			return
		}
		if err = tx.Commit(ctx); err != nil {
			writeError(w, 503, "job cancellation unavailable")
			return
		}
		writeJSON(w, 200, job)
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 503, "job cancellation unavailable")
		return
	}
	err = tx.QueryRow(ctx, `UPDATE ingestion_jobs SET cancel_requested_at=COALESCE(cancel_requested_at,now()) WHERE id=$1 AND state='running' AND lease_until>now() RETURNING id,source_id,state,attempts,requested_at,started_at,finished_at,lease_until,cancel_requested_at,options,error_class,error_message`, id).Scan(&job.ID, &job.SourceID, &job.State, &job.Attempts, &job.RequestedAt, &job.StartedAt, &job.FinishedAt, &job.LeaseUntil, &job.CancelRequestedAt, &job.Options, &job.ErrorClass, &job.ErrorMessage)
	if err == nil {
		actor := principalFromRequest(r).Username
		details, _ := json.Marshal(map[string]any{"jobId": job.ID, "cancelRequestedAt": job.CancelRequestedAt})
		if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details) VALUES($1,'job.cancel_requested','job',$2,$3)`, actor, strconv.FormatInt(job.ID, 10), details); err != nil {
			writeError(w, 503, "job cancellation audit unavailable")
			return
		}
		if err = tx.Commit(ctx); err != nil {
			writeError(w, 503, "job cancellation unavailable")
			return
		}
		writeJSON(w, 202, job)
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 503, "job cancellation unavailable")
		return
	}
	err = tx.QueryRow(ctx, `SELECT id,source_id,state,attempts,requested_at,started_at,finished_at,lease_until,cancel_requested_at,options,error_class,error_message FROM ingestion_jobs WHERE id=$1`, id).Scan(&job.ID, &job.SourceID, &job.State, &job.Attempts, &job.RequestedAt, &job.StartedAt, &job.FinishedAt, &job.LeaseUntil, &job.CancelRequestedAt, &job.Options, &job.ErrorClass, &job.ErrorMessage)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 404, "job not found")
		return
	}
	if err != nil {
		writeError(w, 503, "job status unavailable")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		writeError(w, 503, "job status unavailable")
		return
	}
	writeJSON(w, 409, job)
}

func (s *server) retryJob(w http.ResponseWriter, r *http.Request) {
	id, err := parseJobID(r.PathValue("jobID"))
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "job retry unavailable")
		return
	}
	defer tx.Rollback(ctx)
	var sourceID, state string
	var options json.RawMessage
	err = tx.QueryRow(ctx, `SELECT source_id,state,options FROM ingestion_jobs WHERE id=$1 FOR UPDATE`, id).Scan(&sourceID, &state, &options)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 404, "job not found")
		return
	}
	if err != nil {
		writeError(w, 503, "job retry unavailable")
		return
	}
	if state != "failed" {
		writeError(w, 409, "only failed jobs can be retried")
		return
	}
	var lockedSource string
	if err = tx.QueryRow(ctx, `SELECT id FROM sources WHERE id=$1 FOR UPDATE`, sourceID).Scan(&lockedSource); err != nil {
		writeError(w, 503, "job retry unavailable")
		return
	}
	var active bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ingestion_jobs WHERE source_id=$1 AND (state='queued' OR (state='running' AND lease_until>now())))`, sourceID).Scan(&active); err != nil {
		writeError(w, 503, "job retry unavailable")
		return
	}
	if active {
		writeError(w, 409, "source already has an active synchronization")
		return
	}
	var job jobSummary
	actor := principalFromRequest(r).Username
	err = tx.QueryRow(ctx, `INSERT INTO ingestion_jobs(source_id,state,requested_by,options) VALUES($1,'queued',$2,$3) RETURNING id,source_id,state,attempts,requested_at,started_at,finished_at,lease_until,cancel_requested_at,options,error_class,error_message`, sourceID, actor, options).Scan(&job.ID, &job.SourceID, &job.State, &job.Attempts, &job.RequestedAt, &job.StartedAt, &job.FinishedAt, &job.LeaseUntil, &job.CancelRequestedAt, &job.Options, &job.ErrorClass, &job.ErrorMessage)
	if err != nil {
		writeError(w, 503, "job retry unavailable")
		return
	}
	details, _ := json.Marshal(map[string]any{"jobId": job.ID, "sourceJobId": id})
	if _, err = tx.Exec(ctx, `UPDATE ingestion_dead_letter_jobs SET retry_job_id=$2,retried_at=now() WHERE job_id=$1`, id, job.ID); err != nil {
		writeError(w, 503, "job retry unavailable")
		return
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details) VALUES($1,'job.retried','job',$2,$3)`, actor, strconv.FormatInt(job.ID, 10), details); err != nil {
		writeError(w, 503, "job retry audit unavailable")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		writeError(w, 503, "job retry unavailable")
		return
	}
	writeJSON(w, 202, job)
}

func (s *server) incidents(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "open"
	}
	if status != "open" && status != "acknowledged" && status != "resolved" && status != "all" {
		writeError(w, 400, "invalid incident status")
		return
	}
	severity := r.URL.Query().Get("severity")
	if severity != "" && severity != "info" && severity != "warning" && severity != "error" && severity != "critical" {
		writeError(w, 400, "invalid incident severity")
		return
	}
	limit, err := parseLimit(r.URL.Query().Get("limit"))
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT i.id,i.source_id,s.municipality,i.kind,i.severity,i.status,i.fingerprint,i.title,i.details,i.opened_at,i.updated_at,i.assigned_to,i.resolved_at FROM incidents i LEFT JOIN sources s ON s.id=i.source_id WHERE ($1='all' OR i.status=$1) AND ($2='' OR i.severity=$2) ORDER BY CASE i.severity WHEN 'critical' THEN 0 WHEN 'error' THEN 1 WHEN 'warning' THEN 2 ELSE 3 END,i.updated_at DESC,i.id DESC LIMIT $3`, status, severity, limit)
	if err != nil {
		writeError(w, 503, "incidents unavailable")
		return
	}
	defer rows.Close()
	items := make([]incident, 0)
	for rows.Next() {
		var item incident
		if err = rows.Scan(&item.ID, &item.SourceID, &item.Municipality, &item.Kind, &item.Severity, &item.Status, &item.Fingerprint, &item.Title, &item.Details, &item.OpenedAt, &item.UpdatedAt, &item.AssignedTo, &item.ResolvedAt); err != nil {
			writeError(w, 503, "incidents unavailable")
			return
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		writeError(w, 503, "incidents unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items, "observedAt": time.Now().UTC()})
}

type incidentUpdate struct {
	Status          *string `json:"status"`
	AssignedTo      *string `json:"assignedTo"`
	ClearAssignment bool    `json:"clearAssignment"`
}

func (s *server) updateIncident(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("incidentID"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, 400, "invalid incident identifier")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var request incidentUpdate
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&request); err != nil {
		writeError(w, 400, "invalid incident update")
		return
	}
	if request.Status == nil && request.AssignedTo == nil && !request.ClearAssignment {
		writeError(w, 400, "incident update is empty")
		return
	}
	if request.Status != nil && *request.Status != "open" && *request.Status != "acknowledged" && *request.Status != "resolved" {
		writeError(w, 400, "invalid incident status")
		return
	}
	if request.AssignedTo != nil {
		value := strings.TrimSpace(*request.AssignedTo)
		if len(value) > 128 {
			writeError(w, 400, "assignee is too long")
			return
		}
		request.AssignedTo = &value
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "incident update unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT set_config('permitsignal.actor',$1,true)`, principalFromRequest(r).Username); err != nil {
		writeError(w, 503, "incident update unavailable")
		return
	}
	var before incident
	err = tx.QueryRow(ctx, `SELECT i.id,i.source_id,s.municipality,i.kind,i.severity,i.status,i.fingerprint,i.title,i.details,i.opened_at,i.updated_at,i.assigned_to,i.resolved_at FROM incidents i LEFT JOIN sources s ON s.id=i.source_id WHERE i.id=$1 FOR UPDATE OF i`, id).Scan(&before.ID, &before.SourceID, &before.Municipality, &before.Kind, &before.Severity, &before.Status, &before.Fingerprint, &before.Title, &before.Details, &before.OpenedAt, &before.UpdatedAt, &before.AssignedTo, &before.ResolvedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 404, "incident not found")
		return
	}
	if err != nil {
		writeError(w, 503, "incident update unavailable")
		return
	}
	newStatus := before.Status
	if request.Status != nil {
		newStatus = *request.Status
		if !validIncidentTransition(before.Status, newStatus) {
			writeError(w, 409, "invalid incident status transition")
			return
		}
	}
	var assignee any
	if request.ClearAssignment {
		assignee = nil
	} else if request.AssignedTo != nil {
		if *request.AssignedTo == "" {
			assignee = nil
		} else {
			assignee = *request.AssignedTo
		}
	} else {
		assignee = before.AssignedTo
	}
	var updated incident
	err = tx.QueryRow(ctx, `UPDATE incidents SET status=$2,assigned_to=$3,updated_at=now(),resolved_at=CASE WHEN $2='resolved' THEN COALESCE(resolved_at,now()) ELSE NULL END WHERE id=$1 RETURNING id,source_id,kind,severity,status,fingerprint,title,details,opened_at,updated_at,assigned_to,resolved_at`, id, newStatus, assignee).Scan(&updated.ID, &updated.SourceID, &updated.Kind, &updated.Severity, &updated.Status, &updated.Fingerprint, &updated.Title, &updated.Details, &updated.OpenedAt, &updated.UpdatedAt, &updated.AssignedTo, &updated.ResolvedAt)
	if err != nil {
		writeError(w, 503, "incident update unavailable")
		return
	}
	updated.Municipality = before.Municipality
	action := "incident.assigned"
	if newStatus != before.Status {
		action = "incident.status_changed"
	}
	details, _ := json.Marshal(map[string]any{"fromStatus": before.Status, "toStatus": newStatus, "assignedTo": assignee})
	if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details) VALUES($1,$2,'incident',$3,$4)`, principalFromRequest(r).Username, action, strconv.FormatInt(id, 10), details); err != nil {
		writeError(w, 503, "incident audit unavailable")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		writeError(w, 503, "incident update unavailable")
		return
	}
	writeJSON(w, 200, updated)
}

func validIncidentTransition(from, to string) bool {
	return from == to || (from == "open" && to == "acknowledged") ||
		(from == "acknowledged" && (to == "open" || to == "resolved")) ||
		(from == "resolved" && to == "open")
}

func parseJobID(raw string) (int64, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 1 {
		return 0, errors.New("invalid job identifier")
	}
	return id, nil
}

func normalizeSyncRequest(request syncRequest) (syncRequest, error) {
	if request.MaxPages == 0 {
		request.MaxPages = 1
	}
	if request.PageSize == 0 {
		request.PageSize = 100
	}
	request.Mode = strings.TrimSpace(request.Mode)
	if request.Mode == "" {
		request.Mode = "snapshot"
	}
	if request.MaxPages < 1 || request.MaxPages > 10000 || request.PageSize < 1 || request.PageSize > 1000 {
		return request, errors.New("maxPages must be 1–10000 and pageSize 1–1000")
	}
	switch request.Mode {
	case "snapshot", "full_refresh":
		if request.StartCursor != "" || request.BackfillKey != "" {
			return request, errors.New("startCursor and backfillKey are valid only for backfill mode")
		}
	case "backfill":
		if len(request.StartCursor) == 0 || len(request.StartCursor) > 1024 {
			return request, errors.New("backfill mode requires a startCursor of at most 1024 characters")
		}
		request.BackfillKey = strings.TrimSpace(request.BackfillKey)
		if request.BackfillKey == "" {
			fingerprint := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d", request.StartCursor, request.MaxPages, request.PageSize)))
			request.BackfillKey = fmt.Sprintf("bf-%x", fingerprint[:30])
		}
		if len(request.BackfillKey) > 64 {
			return request, errors.New("backfillKey must be at most 64 characters")
		}
		for _, r := range request.BackfillKey {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.') {
				return request, errors.New("backfillKey may contain only letters, numbers, dot, underscore, and hyphen")
			}
		}
	default:
		return request, errors.New("mode must be snapshot, full_refresh, or backfill")
	}
	return request, nil
}

func countRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requestCount.Add(1); next.ServeHTTP(w, r) })
}

func metrics(w http.ResponseWriter, r *http.Request) {
	telemetry.MetricsHandler().ServeHTTP(w, r)
}

func (s *server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.db.Ping(ctx); err != nil {
		writeError(w, 503, "database unavailable")
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}
func (s *server) overview(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var v overview
	v.ObservedAt = time.Now().UTC()
	err := s.db.QueryRow(ctx, `SELECT (SELECT count(*) FROM sources), (SELECT count(*) FROM public_permits), (SELECT count(*) FROM ingestion_runs), (SELECT count(*) FROM ingestion_runs WHERE state='succeeded'), (SELECT count(*) FROM ingestion_runs WHERE state='partial'), (SELECT count(*) FROM ingestion_runs WHERE state='failed'), (SELECT avg((confidence->>'score')::double precision) FROM public_permits), (SELECT max(started_at) FROM ingestion_runs)`).Scan(&v.SourceCount, &v.CanonicalRecordCount, &v.RunCount, &v.SucceededRunCount, &v.PartialRunCount, &v.FailedRunCount, &v.AverageConfidence, &v.LatestRunAt)
	if err != nil {
		writeError(w, 503, "operational summary unavailable")
		return
	}
	writeJSON(w, 200, v)
}
func (s *server) runs(w http.ResponseWriter, r *http.Request) {
	limit, err := parseLimit(r.URL.Query().Get("limit"))
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	var cursor *runCursor
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		var value runCursor
		if err = decodeCursor(raw, &value); err != nil || value.ID == "" {
			writeError(w, 400, "invalid run cursor")
			return
		}
		cursor = &value
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	query := `SELECT id::text,source_id,state,mode,replay_of_run_id::text,started_at,finished_at,pages_fetched,records_fetched,records_processed,records_quarantined FROM ingestion_runs`
	args := []any{}
	if cursor != nil {
		query += ` WHERE (started_at,id)<($1,$2::uuid)`
		args = append(args, cursor.StartedAt, cursor.ID)
	}
	query += fmt.Sprintf(` ORDER BY started_at DESC,id DESC LIMIT $%d`, len(args)+1)
	args = append(args, limit+1)
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		writeError(w, 503, "run history unavailable")
		return
	}
	defer rows.Close()
	items := make([]run, 0, limit+1)
	for rows.Next() {
		var item run
		if err = rows.Scan(&item.ID, &item.SourceID, &item.State, &item.Mode, &item.ReplayOfRunID, &item.StartedAt, &item.FinishedAt, &item.PagesFetched, &item.RecordsFetched, &item.RecordsProcessed, &item.RecordsQuarantined); err != nil {
			writeError(w, 503, "run history unavailable")
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		writeError(w, 503, "run history unavailable")
		return
	}
	next := ""
	if len(items) > limit {
		last := items[limit-1]
		next, err = encodeCursor(runCursor{StartedAt: last.StartedAt, ID: last.ID})
		if err != nil {
			writeError(w, 500, "cursor encoding failed")
			return
		}
		items = items[:limit]
	}
	writeJSON(w, 200, page[run]{Items: items, NextCursor: next})
}
func (s *server) permits(w http.ResponseWriter, r *http.Request) {
	limit, err := parseLimit(r.URL.Query().Get("limit"))
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	var cursor *permitCursor
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		var value permitCursor
		if err = decodeCursor(raw, &value); err != nil || value.SourceID == "" {
			writeError(w, 400, "invalid permit cursor")
			return
		}
		cursor = &value
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	query := `SELECT source_id,municipality_id,permit_number,NULLIF(confidence->>'score','')::double precision,jsonb_array_length(violations),last_seen_at,source_record_id FROM public_permits`
	args := []any{}
	search, err := parseSearch(r.URL.Query().Get("q"))
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if search != "" {
		args = append(args, "%"+strings.ToLower(search)+"%")
		query += ` WHERE (source_id,source_record_id) IN (SELECT source_id,source_record_id FROM public_permit_search WHERE search_text LIKE $1)`
	}
	if cursor != nil {
		separator := ` WHERE `
		if search != "" {
			separator = ` AND `
		}
		query += separator + fmt.Sprintf(`(source_id,source_record_id)>($%d,$%d)`, len(args)+1, len(args)+2)
		args = append(args, cursor.SourceID, cursor.RecordID)
	}
	query += fmt.Sprintf(` ORDER BY source_id,source_record_id LIMIT $%d`, len(args)+1)
	args = append(args, limit+1)
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		writeError(w, 503, "permit summaries unavailable")
		return
	}
	defer rows.Close()
	type keyed struct {
		permitSummary
		RecordID string
	}
	items := make([]keyed, 0, limit+1)
	for rows.Next() {
		var item keyed
		if err = rows.Scan(&item.SourceID, &item.MunicipalityID, &item.PermitNumber, &item.Confidence, &item.ViolationCount, &item.LastSeenAt, &item.RecordID); err != nil {
			writeError(w, 503, "permit summaries unavailable")
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		writeError(w, 503, "permit summaries unavailable")
		return
	}
	next := ""
	if len(items) > limit {
		last := items[limit-1]
		next, err = encodeCursor(permitCursor{SourceID: last.SourceID, RecordID: last.RecordID})
		if err != nil {
			writeError(w, 500, "cursor encoding failed")
			return
		}
		items = items[:limit]
	}
	response := page[permitSummary]{Items: make([]permitSummary, 0, len(items)), NextCursor: next}
	for _, item := range items {
		item.permitSummary.SourceRecordID = item.RecordID
		response.Items = append(response.Items, item.permitSummary)
	}
	writeJSON(w, 200, response)
}

// exportPermitsCSV streams the privacy-limited permit summary fields used by
// the explorer. A repeatable-read transaction keeps the exported rows and
// declared count consistent while keyset pagination avoids buffering the
// complete dataset in application memory.
func (s *server) exportPermitsCSV(w http.ResponseWriter, r *http.Request) {
	search, err := parseSearch(r.URL.Query().Get("q"))
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		writeError(w, 503, "permit export unavailable")
		return
	}
	defer tx.Rollback(ctx)
	filter := ""
	args := []any{}
	if search != "" {
		filter = ` WHERE (source_id,source_record_id) IN (SELECT source_id,source_record_id FROM public_permit_search WHERE search_text LIKE $1)`
		args = append(args, "%"+strings.ToLower(search)+"%")
	}
	var total int64
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM public_permits`+filter, args...).Scan(&total); err != nil {
		writeError(w, 503, "permit export unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="permitsignal-permit-summaries.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Export-Record-Count", strconv.FormatInt(total, 10))
	w.WriteHeader(http.StatusOK)
	csvWriter := csv.NewWriter(w)
	if err = csvWriter.Write([]string{"source_id", "source_record_id", "municipality_id", "permit_number", "confidence", "violation_count", "last_seen_at"}); err != nil {
		return
	}
	csvWriter.Flush()
	if err = csvWriter.Error(); err != nil {
		log.Print("permit CSV export header write failed")
		return
	}
	flusher, _ := w.(http.Flusher)
	var lastSourceID, lastRecordID string
	written := int64(0)
	for written < total {
		pageWritten := int64(0)
		pageArgs := append([]any(nil), args...)
		pageFilter := filter
		if written > 0 {
			separator := " WHERE "
			if pageFilter != "" {
				separator = " AND "
			}
			pageFilter += separator + fmt.Sprintf(`(source_id,source_record_id)>($%d,$%d)`, len(pageArgs)+1, len(pageArgs)+2)
			pageArgs = append(pageArgs, lastSourceID, lastRecordID)
		}
		pageArgs = append(pageArgs, 500)
		query := `SELECT source_id,source_record_id,municipality_id,permit_number,NULLIF(confidence->>'score','')::double precision,jsonb_array_length(violations),last_seen_at FROM public_permits` + pageFilter + fmt.Sprintf(` ORDER BY source_id,source_record_id LIMIT $%d`, len(pageArgs))
		rows, queryErr := tx.Query(ctx, query, pageArgs...)
		if queryErr != nil {
			log.Printf("permit CSV export query failed after %d rows", written)
			return
		}
		for rows.Next() {
			var sourceID, recordID, municipalityID string
			var permitNumber *string
			var confidence *float64
			var violationCount int
			var lastSeen time.Time
			if err = rows.Scan(&sourceID, &recordID, &municipalityID, &permitNumber, &confidence, &violationCount, &lastSeen); err != nil {
				rows.Close()
				log.Printf("permit CSV export scan failed after %d rows", written)
				return
			}
			confidenceValue, permitValue := "", ""
			if confidence != nil {
				confidenceValue = strconv.FormatFloat(*confidence, 'f', -1, 64)
			}
			if permitNumber != nil {
				permitValue = *permitNumber
			}
			record := []string{sourceID, recordID, municipalityID, permitValue, confidenceValue, strconv.Itoa(violationCount), lastSeen.UTC().Format(time.RFC3339Nano)}
			for i := range record {
				record[i] = safeCSVCell(record[i])
			}
			if err = csvWriter.Write(record); err != nil {
				rows.Close()
				log.Printf("permit CSV export write failed after %d rows", written)
				return
			}
			lastSourceID, lastRecordID = sourceID, recordID
			written++
			pageWritten++
		}
		rowsErr := rows.Err()
		rows.Close()
		if rowsErr != nil || pageWritten == 0 && written < total {
			log.Printf("permit CSV export stopped after %d of %d rows", written, total)
			return
		}
		csvWriter.Flush()
		if err = csvWriter.Error(); err != nil {
			log.Printf("permit CSV export flush failed after %d rows", written)
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
}

func safeCSVCell(value string) string {
	trimmed := strings.TrimLeft(value, " \t\r\n\x00\x0b\x0c")
	if len(trimmed) > 0 && strings.ContainsRune("=+-@", rune(trimmed[0])) {
		return "'" + value
	}
	return value
}

func (s *server) recordLineage(w http.ResponseWriter, r *http.Request) {
	sourceID, recordID := r.PathValue("sourceID"), r.PathValue("recordID")
	if sourceID == "" || recordID == "" || len(sourceID) > 128 || len(recordID) > 256 {
		writeError(w, 400, "invalid canonical record identifier")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var record, artifact, processingRun, artifactRun []byte
	err := s.db.QueryRow(ctx, `SELECT jsonb_build_object(
	 'sourceId',p.source_id,'sourceRecordId',p.source_record_id,'municipalityId',p.municipality_id,
	 'permitNumber',p.permit_number,'contentFingerprint',p.content_fingerprint,'mappingVersion',p.mapping_version,
	 'contractVersion',p.contract_version,'lastSeenAt',p.last_seen_at,'fieldLineage',
	 (SELECT COALESCE(jsonb_object_agg(k,jsonb_build_object('sourceField',v->>'source_field','transformationId',v->>'transformation_id','mappingVersion',v->>'mapping_version')),'{}'::jsonb) FROM jsonb_each(COALESCE(p.record->'field_lineage','{}'::jsonb)) AS f(k,v)),
	 'violations',(SELECT COALESCE(jsonb_agg(jsonb_build_object('ruleId',v->>'rule_id','ruleVersion',v->>'rule_version','severity',v->>'severity','field',v->>'field','expected',v->>'expected','explanation',v->>'explanation','resolutionStatus',v->>'resolution_status')),'[]'::jsonb) FROM jsonb_array_elements(COALESCE(p.violations,'[]'::jsonb)) AS v),
	 'confidence',jsonb_build_object('score',p.confidence->'score','provenance',p.confidence->'provenance','completeness',p.confidence->'completeness','validation',p.confidence->'validation','freshness',p.confidence->'freshness','methodologyVersion',COALESCE(p.confidence->>'methodology_version',p.confidence->>'methodologyVersion'))),
	 CASE WHEN a.id IS NULL THEN NULL ELSE jsonb_build_object('id',a.id,'runId',a.run_id,'sourceId',a.source_id,'objectKey',a.object_key,'sha256',a.sha256,'byteLength',a.byte_length,'pageNumber',a.page_number,'createdAt',a.created_at,'deletionRequestedAt',a.deletion_requested_at,'deletedAt',a.deleted_at) END,
	 jsonb_build_object('id',pr.id,'sourceId',pr.source_id,'mode',pr.mode,'state',pr.state,'startedAt',pr.started_at,'finishedAt',pr.finished_at,'replayOfRunId',pr.replay_of_run_id),
	 CASE WHEN ar.id IS NULL THEN NULL ELSE jsonb_build_object('id',ar.id,'sourceId',ar.source_id,'mode',ar.mode,'state',ar.state,'startedAt',ar.started_at,'finishedAt',ar.finished_at,'replayOfRunId',ar.replay_of_run_id) END
	 FROM public_permits p
	 LEFT JOIN raw_artifacts a ON a.id=p.raw_artifact_id
	 JOIN ingestion_runs pr ON pr.id=p.last_run_id
	 LEFT JOIN ingestion_runs ar ON ar.id=a.run_id
	 WHERE p.source_id=$1 AND p.source_record_id=$2`, sourceID, recordID).Scan(&record, &artifact, &processingRun, &artifactRun)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 404, "canonical record not found")
		return
	}
	if err != nil {
		log.Print("record lineage query failed")
		writeError(w, 503, "record lineage unavailable")
		return
	}
	response := map[string]any{"record": json.RawMessage(record), "processingRun": json.RawMessage(processingRun)}
	if len(artifact) > 0 {
		response["rawArtifact"] = json.RawMessage(artifact)
		response["sourceRun"] = json.RawMessage(artifactRun)
	} else {
		response["rawArtifact"] = nil
		response["sourceRun"] = nil
	}
	writeJSON(w, 200, response)
}
func (s *server) qualitySummary(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT v->>'severity',count(*) FROM public_permits p CROSS JOIN LATERAL jsonb_array_elements(p.violations) AS v GROUP BY 1 ORDER BY 1`)
	if err != nil {
		writeError(w, 503, "quality summary unavailable")
		return
	}
	defer rows.Close()
	counts := map[string]int64{}
	for rows.Next() {
		var severity string
		var count int64
		if err = rows.Scan(&severity, &count); err != nil {
			writeError(w, 503, "quality summary unavailable")
			return
		}
		counts[severity] = count
	}
	if rows.Err() != nil {
		writeError(w, 503, "quality summary unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"violationsBySeverity": counts, "observedAt": time.Now().UTC()})
}

func (s *server) qualityReport(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		writeError(w, 503, "quality report unavailable")
		return
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT source_id,municipality_id,count(*),count(confidence->>'score'),
	 count(*) FILTER (WHERE confidence->>'score' IS NULL),
	 count(*) FILTER (WHERE NULLIF(confidence->>'score','')::double precision<50),
	 avg(NULLIF(confidence->>'score','')::double precision),max(last_seen_at)
	 FROM public_permits GROUP BY source_id,municipality_id ORDER BY municipality_id,source_id`)
	if err != nil {
		writeError(w, 503, "quality report unavailable")
		return
	}
	sources := make([]reportSourceSummary, 0)
	for rows.Next() {
		var item reportSourceSummary
		if err = rows.Scan(&item.SourceID, &item.MunicipalityID, &item.RecordCount, &item.ScoredRecordCount, &item.UnscoredRecordCount, &item.LowConfidenceCount, &item.AverageConfidence, &item.LastSeenAt); err != nil {
			rows.Close()
			writeError(w, 503, "quality report unavailable")
			return
		}
		sources = append(sources, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		writeError(w, 503, "quality report unavailable")
		return
	}
	rows.Close()
	violations := map[string]int64{}
	severityRows, err := tx.Query(ctx, `SELECT v->>'severity',count(*) FROM public_permits p CROSS JOIN LATERAL jsonb_array_elements(p.violations) AS v GROUP BY 1 ORDER BY 1`)
	if err != nil {
		writeError(w, 503, "quality report unavailable")
		return
	}
	for severityRows.Next() {
		var severity string
		var count int64
		if err = severityRows.Scan(&severity, &count); err != nil {
			severityRows.Close()
			writeError(w, 503, "quality report unavailable")
			return
		}
		violations[severity] = count
	}
	if err = severityRows.Err(); err != nil {
		severityRows.Close()
		writeError(w, 503, "quality report unavailable")
		return
	}
	severityRows.Close()
	runStates := map[string]int64{}
	runRows, err := tx.Query(ctx, `SELECT state,count(*) FROM ingestion_runs GROUP BY state ORDER BY state`)
	if err != nil {
		writeError(w, 503, "quality report unavailable")
		return
	}
	for runRows.Next() {
		var state string
		var count int64
		if err = runRows.Scan(&state, &count); err != nil {
			runRows.Close()
			writeError(w, 503, "quality report unavailable")
			return
		}
		runStates[state] = count
	}
	if err = runRows.Err(); err != nil {
		runRows.Close()
		writeError(w, 503, "quality report unavailable")
		return
	}
	runRows.Close()
	var total, scored, unscored int64
	var average *float64
	var weightedConfidence float64
	for _, item := range sources {
		total += item.RecordCount
		scored += item.ScoredRecordCount
		unscored += item.UnscoredRecordCount
		if item.AverageConfidence != nil {
			weightedConfidence += *item.AverageConfidence * float64(item.ScoredRecordCount)
		}
	}
	if scored > 0 {
		value := weightedConfidence / float64(scored)
		average = &value
	}
	if err = tx.Commit(ctx); err != nil {
		writeError(w, 503, "quality report unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{
		"report":      "current_quality_snapshot",
		"generatedAt": time.Now().UTC(),
		"scope":       "Currently stored canonical records and retained ingestion runs; this is not a historical trend or forecast.",
		"totals":      map[string]any{"recordCount": total, "scoredRecordCount": scored, "unscoredRecordCount": unscored, "averageConfidence": average},
		"sources":     sources, "violationsBySeverity": violations, "runsByState": runStates,
	})
}

func (s *server) duplicateReviews(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "pending"
	}
	if status != "all" && status != "pending" && status != "confirmed_duplicate" && status != "legitimate_revision" && status != "related_distinct" && status != "conflicting_representation" && status != "dismissed" {
		writeError(w, 400, "invalid review status")
		return
	}
	limit, err := parseLimit(r.URL.Query().Get("limit"))
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT d.id,d.status,d.score,d.algorithm_version,d.evidence,d.notes,d.reviewed_by,d.reviewed_at,d.first_observed_at,d.last_observed_at,
	 d.left_source_id,l.source_record_id,l.municipality_id,COALESCE(l.permit_number,l.record #>> '{fields,permit_number}'),l.record #>> '{fields,permit_category}',l.record #>> '{fields,issuance_date}',
	 d.right_source_id,rr.source_record_id,rr.municipality_id,COALESCE(rr.permit_number,rr.record #>> '{fields,permit_number}'),rr.record #>> '{fields,permit_category}',rr.record #>> '{fields,issuance_date}'
	 FROM duplicate_reviews d JOIN public_permits l ON (l.source_id,l.internal_record_id)=(d.left_source_id,d.left_record_id)
	 JOIN public_permits rr ON (rr.source_id,rr.internal_record_id)=(d.right_source_id,d.right_record_id)
	 WHERE ($1='all' OR d.status=$1) ORDER BY CASE WHEN d.status='pending' THEN 0 ELSE 1 END,d.score DESC,d.last_observed_at DESC,d.id DESC LIMIT $2`, status, limit)
	if err != nil {
		writeError(w, 503, "duplicate reviews unavailable")
		return
	}
	defer rows.Close()
	items := make([]duplicateReview, 0, limit)
	for rows.Next() {
		var item duplicateReview
		if err := rows.Scan(&item.ID, &item.Status, &item.Score, &item.AlgorithmVersion, &item.Evidence, &item.Notes, &item.ReviewedBy, &item.ReviewedAt, &item.FirstObservedAt, &item.LastObservedAt,
			&item.LeftSourceID, &item.LeftRecordID, &item.LeftMunicipalityID, &item.LeftPermitNumber, &item.LeftCategory, &item.LeftIssuanceDate,
			&item.RightSourceID, &item.RightRecordID, &item.RightMunicipalityID, &item.RightPermitNumber, &item.RightCategory, &item.RightIssuanceDate); err != nil {
			writeError(w, 503, "duplicate reviews unavailable")
			return
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		writeError(w, 503, "duplicate reviews unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items, "observedAt": time.Now().UTC()})
}

func (s *server) discoverDuplicates(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "candidate discovery unavailable")
		return
	}
	defer tx.Rollback(ctx)
	result, err := tx.Exec(ctx, `WITH records AS (
	 SELECT source_id,source_record_id,municipality_id,
	   lower(regexp_replace(coalesce(record #>> '{fields,permit_number}',permit_number,''),'[^[:alnum:]]','','g')) AS permit_key,
	   lower(regexp_replace(coalesce(record #>> '{fields,parcel_identifier}',''),'[^[:alnum:]]','','g')) AS parcel_key,
	   record #>> '{fields,issuance_date}' AS issuance_date,
	   lower(coalesce(record #>> '{fields,permit_category}','')) AS category
	 FROM canonical_permits
	), candidates AS (
	 SELECT a.source_id AS left_source_id,a.source_record_id AS left_record_id,b.source_id AS right_source_id,b.source_record_id AS right_record_id,
	   CASE WHEN a.permit_key<>'' AND a.permit_key=b.permit_key THEN 100.00 WHEN a.parcel_key<>'' AND a.parcel_key=b.parcel_key AND a.issuance_date IS NOT NULL AND a.issuance_date=b.issuance_date THEN 78.00 ELSE 68.00 END AS score,
	   jsonb_build_object('permitNumberAgreement',a.permit_key<>'' AND a.permit_key=b.permit_key,'parcelAgreement',a.parcel_key<>'' AND a.parcel_key=b.parcel_key,'issuanceDateAgreement',a.issuance_date IS NOT NULL AND a.issuance_date=b.issuance_date,'categoryAgreement',a.category<>'' AND a.category=b.category,'addressUsedForAutomaticMatching',false) AS evidence
	 FROM records a JOIN records b ON a.municipality_id=b.municipality_id AND ROW(a.source_id,a.source_record_id)<ROW(b.source_id,b.source_record_id)
	 WHERE (a.permit_key<>'' AND a.permit_key=b.permit_key)
	    OR (a.parcel_key<>'' AND a.parcel_key=b.parcel_key AND (a.issuance_date IS NOT NULL AND a.issuance_date=b.issuance_date OR a.category<>'' AND a.category=b.category))
	)
	INSERT INTO duplicate_reviews(left_source_id,left_record_id,right_source_id,right_record_id,score,evidence,algorithm_version)
	SELECT left_source_id,left_record_id,right_source_id,right_record_id,score,evidence,'blocking-v1' FROM candidates
	ON CONFLICT(left_source_id,left_record_id,right_source_id,right_record_id) DO UPDATE SET score=excluded.score,evidence=excluded.evidence,last_observed_at=now()
	WHERE duplicate_reviews.status='pending'`)
	if err != nil {
		writeError(w, 503, "candidate discovery unavailable")
		return
	}
	actor := principalFromRequest(r).Username
	details, _ := json.Marshal(map[string]any{"rowsAffected": result.RowsAffected(), "algorithmVersion": "blocking-v1"})
	if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details) VALUES($1,'duplicates.discovered','duplicate_review','batch',$2)`, actor, details); err != nil {
		writeError(w, 503, "candidate discovery audit unavailable")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		writeError(w, 503, "candidate discovery unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"candidatesObserved": result.RowsAffected(), "algorithmVersion": "blocking-v1", "observedAt": time.Now().UTC()})
}

func (s *server) updateDuplicateReview(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("reviewID"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, 400, "invalid duplicate review identifier")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request struct {
		Status string `json:"status"`
		Notes  string `json:"notes"`
	}
	if err = decoder.Decode(&request); err != nil {
		writeError(w, 400, "invalid review decision")
		return
	}
	if request.Status != "confirmed_duplicate" && request.Status != "legitimate_revision" && request.Status != "related_distinct" && request.Status != "conflicting_representation" && request.Status != "dismissed" {
		writeError(w, 400, "invalid review decision")
		return
	}
	if len(request.Notes) > 2000 {
		writeError(w, 400, "review notes must be 2000 characters or fewer")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "duplicate review unavailable")
		return
	}
	defer tx.Rollback(ctx)
	var item duplicateReview
	var evidence []byte
	err = tx.QueryRow(ctx, `UPDATE duplicate_reviews SET status=$2,notes=$3,reviewed_by=$4,reviewed_at=now() WHERE id=$1 RETURNING id,status,score,algorithm_version,evidence,notes,reviewed_by,reviewed_at,first_observed_at,last_observed_at,left_source_id,left_record_id,right_source_id,right_record_id`, id, request.Status, strings.TrimSpace(request.Notes), principalFromRequest(r).Username).Scan(&item.ID, &item.Status, &item.Score, &item.AlgorithmVersion, &evidence, &item.Notes, &item.ReviewedBy, &item.ReviewedAt, &item.FirstObservedAt, &item.LastObservedAt, &item.LeftSourceID, &item.LeftRecordID, &item.RightSourceID, &item.RightRecordID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 404, "duplicate review not found")
		return
	}
	if err != nil {
		writeError(w, 503, "duplicate review unavailable")
		return
	}
	item.Evidence = evidence
	if err = tx.QueryRow(ctx, `SELECT l.source_record_id,r.source_record_id FROM public_permits l, public_permits r
	  WHERE (l.source_id,l.internal_record_id)=($1,$2) AND (r.source_id,r.internal_record_id)=($3,$4)`,
		item.LeftSourceID, item.LeftRecordID, item.RightSourceID, item.RightRecordID).Scan(&item.LeftRecordID, &item.RightRecordID); err != nil {
		writeError(w, 503, "duplicate review unavailable")
		return
	}
	details, _ := json.Marshal(map[string]any{"status": item.Status, "score": item.Score})
	if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details) VALUES($1,'duplicates.reviewed','duplicate_review',$2,$3)`, item.ReviewedBy, strconv.FormatInt(id, 10), details); err != nil {
		writeError(w, 503, "duplicate review audit unavailable")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		writeError(w, 503, "duplicate review unavailable")
		return
	}
	writeJSON(w, 200, item)
}
func parseLimit(raw string) (int, error) {
	if raw == "" {
		return 50, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > 100 {
		return 0, errors.New("limit must be between 1 and 100")
	}
	return n, nil
}
func parseSearch(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	if len(value) > 100 {
		return "", errors.New("search must be 100 characters or fewer")
	}
	return value, nil
}
func encodeCursor(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}
func decodeCursor(raw string, target any) error {
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}
