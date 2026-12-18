package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

func (s *server) qualityViolations(w http.ResponseWriter, r *http.Request) {
	limit, err := parseLimit(r.URL.Query().Get("limit"))
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	source, severity := r.URL.Query().Get("source"), r.URL.Query().Get("severity")
	if len(source) > 128 || (severity != "" && severity != "error" && severity != "warning" && severity != "info") {
		writeError(w, 400, "invalid violation filter")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT jsonb_build_object('sourceId',p.source_id,'sourceRecordId',p.source_record_id,
		'municipalityId',p.municipality_id,'permitNumber',p.permit_number,'violation',v)
		FROM public_permits p CROSS JOIN LATERAL jsonb_array_elements(p.violations) v
		WHERE ($1='' OR p.source_id=$1) AND ($2='' OR v->>'severity'=$2)
		ORDER BY p.last_seen_at DESC,p.source_id,p.source_record_id,v->>'rule_id' LIMIT $3`, source, severity, limit)
	if err != nil {
		writeError(w, 503, "quality violations unavailable")
		return
	}
	defer rows.Close()
	items := make([]json.RawMessage, 0)
	for rows.Next() {
		var item []byte
		if err = rows.Scan(&item); err != nil {
			writeError(w, 503, "quality violations unavailable")
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		writeError(w, 503, "quality violations unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (s *server) qualityCompleteness(w http.ResponseWriter, r *http.Request) {
	source := r.URL.Query().Get("source")
	if len(source) > 128 {
		writeError(w, 400, "invalid source filter")
		return
	}
	limit := 100
	if value := r.URL.Query().Get("limit"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 500 {
			writeError(w, 400, "limit must be between 1 and 500")
			return
		}
		limit = n
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	latest := r.URL.Query().Get("latest")
	if latest != "" && latest != "true" {
		writeError(w, 400, "invalid latest filter")
		return
	}
	table := "source_field_completeness_snapshots"
	if latest == "true" {
		table = "(SELECT DISTINCT ON (source_id,field_name) * FROM source_field_completeness_snapshots ORDER BY source_id,field_name,observed_at DESC,id DESC) snapshots"
	}
	rows, err := s.db.Query(ctx, `SELECT jsonb_build_object('sourceId',source_id,'field',field_name,
		'observedAt',observed_at,'populated',populated,'total',total,
		'ratio',CASE WHEN total=0 THEN NULL ELSE populated::double precision/total END,'runId',run_id)
		FROM `+table+` WHERE ($1='' OR source_id=$1)
		ORDER BY observed_at DESC,id DESC LIMIT $2`, source, limit)
	if err != nil {
		writeError(w, 503, "quality completeness unavailable")
		return
	}
	defer rows.Close()
	items := make([]json.RawMessage, 0)
	for rows.Next() {
		var item []byte
		if err = rows.Scan(&item); err != nil {
			writeError(w, 503, "quality completeness unavailable")
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		writeError(w, 503, "quality completeness unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (s *server) qualityTrends(w http.ResponseWriter, r *http.Request) {
	days := 30
	if raw := r.URL.Query().Get("days"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 365 {
			writeError(w, 400, "days must be between 1 and 365")
			return
		}
		days = value
	}
	source := r.URL.Query().Get("source")
	if len(source) > 128 {
		writeError(w, 400, "invalid source filter")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT jsonb_build_object('day',date_trunc('day',finished_at)::date,
		'sourceId',$2::text,'runs',count(*),'succeeded',count(*) FILTER (WHERE state='succeeded'),
		'partial',count(*) FILTER (WHERE state='partial'),'failed',count(*) FILTER (WHERE state='failed'),
		'recordsFetched',sum(records_fetched),'recordsProcessed',sum(records_processed),
		'recordsQuarantined',sum(records_quarantined))
		FROM ingestion_runs WHERE finished_at>=now()-($1::int * interval '1 day') AND ($2='' OR source_id=$2)
		GROUP BY date_trunc('day',finished_at)::date ORDER BY date_trunc('day',finished_at)::date`, days, source)
	if err != nil {
		writeError(w, 503, "quality trends unavailable")
		return
	}
	defer rows.Close()
	items := make([]json.RawMessage, 0)
	for rows.Next() {
		var item []byte
		if err = rows.Scan(&item); err != nil {
			writeError(w, 503, "quality trends unavailable")
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		writeError(w, 503, "quality trends unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"days": days, "items": items, "observedAt": time.Now().UTC()})
}
