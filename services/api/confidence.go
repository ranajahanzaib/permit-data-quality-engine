package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

// confidenceHistory returns immutable observations. A pair of versions selects
// the latest observation for each version and reports the score difference.
func (s *server) recordConfidenceHistory(w http.ResponseWriter, r *http.Request) {
	s.confidenceHistory(w, r, false)
}
func (s *server) sourceReliabilityHistory(w http.ResponseWriter, r *http.Request) {
	s.confidenceHistory(w, r, true)
}
func (s *server) confidenceHistory(w http.ResponseWriter, r *http.Request, source bool) {
	limit := 50
	if value := r.URL.Query().Get("limit"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 200 {
			writeError(w, 400, "limit must be between 1 and 200")
			return
		}
		limit = n
	}
	from, to := r.URL.Query().Get("from"), r.URL.Query().Get("to")
	if (from == "") != (to == "") || len(from) > 128 || len(to) > 128 {
		writeError(w, 400, "both from and to methodology versions are required")
		return
	}
	table := "record_confidence_snapshots"
	where := "source_id=$1 AND source_record_id=(SELECT internal_record_id FROM public_permits WHERE source_id=$1 AND source_record_id=$2)"
	args := []any{r.PathValue("sourceID"), r.PathValue("recordID")}
	if source {
		table = "source_reliability_snapshots"
		where = "source_id=$1 AND $2::text=''"
		args[1] = ""
	}
	projection := "to_jsonb(h) || jsonb_build_object('source_record_id',$2::text)"
	if source {
		projection = "to_jsonb(h)"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if from != "" {
		args = append(args, from, to)
		query := "SELECT " + projection + " FROM (SELECT DISTINCT ON (methodology_version) * FROM " + table +
			" WHERE " + where + " AND methodology_version IN ($3,$4) ORDER BY methodology_version,observed_at DESC,id DESC) h"
		rows, err := s.db.Query(ctx, query, args...)
		if err != nil {
			writeError(w, 503, "confidence history unavailable")
			return
		}
		defer rows.Close()
		items := map[string]json.RawMessage{}
		scores := map[string]*float64{}
		for rows.Next() {
			var raw []byte
			if err = rows.Scan(&raw); err != nil {
				writeError(w, 503, "confidence history unavailable")
				return
			}
			var item struct {
				Version    string   `json:"methodology_version"`
				Score      *float64 `json:"score"`
				Confidence struct {
					Score *float64 `json:"score"`
				} `json:"confidence"`
			}
			if err = json.Unmarshal(raw, &item); err != nil {
				writeError(w, 503, "confidence history unavailable")
				return
			}
			items[item.Version] = raw
			if !source {
				item.Score = item.Confidence.Score
			}
			scores[item.Version] = item.Score
		}
		if rows.Err() != nil {
			writeError(w, 503, "confidence history unavailable")
			return
		}
		var delta *float64
		if scores[from] != nil && scores[to] != nil {
			value := *scores[to] - *scores[from]
			delta = &value
		}
		writeJSON(w, 200, map[string]any{"fromVersion": from, "toVersion": to, "observations": items, "scoreDelta": delta})
		return
	}
	args = append(args, limit)
	query := "SELECT " + projection + " FROM (SELECT * FROM " + table + " WHERE " + where + " ORDER BY observed_at DESC,id DESC LIMIT $3) h"
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		writeError(w, 503, "confidence history unavailable")
		return
	}
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			writeError(w, 503, "confidence history unavailable")
			return
		}
		items = append(items, raw)
	}
	if rows.Err() != nil {
		writeError(w, 503, "confidence history unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}
