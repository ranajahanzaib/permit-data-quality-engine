package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

var runIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func (s *server) runDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("runID")
	if !runIDPattern.MatchString(id) {
		writeError(w, 400, "invalid run identifier")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var raw []byte
	err := s.db.QueryRow(ctx, `SELECT to_jsonb(item) FROM (
		SELECT id::text AS id,source_id AS "sourceId",state,mode,replay_of_run_id::text AS "replayOfRunId",
		started_at AS "startedAt",finished_at AS "finishedAt",pages_fetched AS "pagesFetched",
		records_fetched AS "recordsFetched",records_processed AS "recordsProcessed",
		records_quarantined AS "recordsQuarantined",trace_id AS "traceId",error_class AS "errorClass",NULL::text AS "errorMessage"
		FROM ingestion_runs WHERE id=$1::uuid
	) item`, id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 404, "run not found")
		return
	}
	if err != nil {
		writeError(w, 503, "run detail unavailable")
		return
	}
	writeJSON(w, 200, json.RawMessage(raw))
}

func (s *server) runLogs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("runID")
	if !runIDPattern.MatchString(id) {
		writeError(w, 400, "invalid run identifier")
		return
	}
	limit, err := parseLimit(r.URL.Query().Get("limit"))
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var exists bool
	if err = s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ingestion_runs WHERE id=$1::uuid)`, id).Scan(&exists); err != nil {
		writeError(w, 503, "run logs unavailable")
		return
	}
	if !exists {
		writeError(w, 404, "run not found")
		return
	}
	rows, err := s.db.Query(ctx, `SELECT jsonb_build_object(
		'id',id,'at',coalesce(finished_at,started_at),'stage',stage,'sequence',sequence,
		'status',status,'durationMs',duration_ms,'records',records,'processed',processed,
		'quarantined',quarantined,'recordsPerSecond',records_per_second,'errorClass',error_class,
		'message',CASE WHEN error_class IS NULL THEN stage||' stage '||status ELSE stage||' stage failed ('||error_class||')' END)
		FROM pipeline_stages WHERE run_id=$1::uuid ORDER BY sequence,id LIMIT $2`, id, limit)
	if err != nil {
		writeError(w, 503, "run logs unavailable")
		return
	}
	defer rows.Close()
	items := make([]json.RawMessage, 0)
	for rows.Next() {
		var item []byte
		if err = rows.Scan(&item); err != nil {
			writeError(w, 503, "run logs unavailable")
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		writeError(w, 503, "run logs unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (s *server) permitDetail(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var raw []byte
	err := s.db.QueryRow(ctx, `SELECT jsonb_build_object(
		'sourceId',source_id,'sourceRecordId',source_record_id,'municipalityId',municipality_id,
		'permitNumber',permit_number,'record',record,'violations',violations,'confidence',confidence,
		'mappingVersion',mapping_version,'contractVersion',contract_version,
		'firstSeenAt',first_seen_at,'lastSeenAt',last_seen_at,'lastRunId',last_run_id)
		FROM public_permits WHERE source_id=$1 AND source_record_id=$2`,
		r.PathValue("sourceID"), r.PathValue("recordID")).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 404, "canonical record not found")
		return
	}
	if err != nil {
		writeError(w, 503, "permit detail unavailable")
		return
	}
	writeJSON(w, 200, json.RawMessage(raw))
}

func (s *server) permitVersions(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if value := r.URL.Query().Get("limit"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 200 {
			writeError(w, 400, "limit must be between 1 and 200")
			return
		}
		limit = n
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var exists bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM public_permits WHERE source_id=$1 AND source_record_id=$2)`,
		r.PathValue("sourceID"), r.PathValue("recordID")).Scan(&exists); err != nil {
		writeError(w, 503, "permit versions unavailable")
		return
	}
	if !exists {
		writeError(w, 404, "canonical record not found")
		return
	}
	rows, err := s.db.Query(ctx, `SELECT to_jsonb(v) FROM (
		SELECT v.id,v.source_id AS "sourceId",p.source_record_id AS "sourceRecordId",observed_at AS "observedAt",
		v.content_fingerprint AS "contentFingerprint",v.mapping_version AS "mappingVersion",
		v.contract_version AS "contractVersion",privacy_redact_json(v.fields) AS fields,v.run_id AS "runId"
		FROM canonical_permit_versions v JOIN public_permits p ON (p.source_id,p.internal_record_id)=(v.source_id,v.source_record_id) WHERE p.source_id=$1 AND p.source_record_id=$2
		ORDER BY observed_at DESC,v.id DESC LIMIT $3
	) v`, r.PathValue("sourceID"), r.PathValue("recordID"), limit)
	if err != nil {
		writeError(w, 503, "permit versions unavailable")
		return
	}
	defer rows.Close()
	items := make([]json.RawMessage, 0)
	for rows.Next() {
		var item []byte
		if err = rows.Scan(&item); err != nil {
			writeError(w, 503, "permit versions unavailable")
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		writeError(w, 503, "permit versions unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (s *server) permitConfidenceHistory(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var exists bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM public_permits WHERE source_id=$1 AND source_record_id=$2)`,
		r.PathValue("sourceID"), r.PathValue("recordID")).Scan(&exists); err != nil {
		writeError(w, 503, "confidence history unavailable")
		return
	}
	if !exists {
		writeError(w, 404, "canonical record not found")
		return
	}
	s.confidenceHistory(w, r, false)
}
