package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

func (s *server) deadLetterJobs(w http.ResponseWriter, r *http.Request) { s.deadLetters(w, r, true) }
func (s *server) deadLetterRecords(w http.ResponseWriter, r *http.Request) {
	s.deadLetters(w, r, false)
}

func (s *server) deadLetters(w http.ResponseWriter, r *http.Request, jobs bool) {
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 200 {
			writeError(w, 400, "limit must be between 1 and 200")
			return
		}
		limit = n
	}
	source := r.URL.Query().Get("source")
	if len(source) > 128 {
		writeError(w, 400, "source is too long")
		return
	}
	table, order := "ingestion_dead_letter_records", "created_at DESC,id DESC"
	if jobs {
		table, order = "ingestion_dead_letter_jobs", "failed_at DESC,job_id DESC"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, "SELECT to_jsonb(d) FROM "+table+" d WHERE ($1::text='' OR source_id=$1) ORDER BY "+order+" LIMIT $2", source, limit)
	if err != nil {
		writeError(w, 503, "dead letters unavailable")
		return
	}
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			writeError(w, 503, "dead letters unavailable")
			return
		}
		items = append(items, raw)
	}
	if rows.Err() != nil {
		writeError(w, 503, "dead letters unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}
