package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

var privacyFieldPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,127}$`)

func (s *server) getPrivacyPolicy(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var fields []string
	var revision int64
	var updated time.Time
	if err := s.db.QueryRow(ctx, `SELECT redacted_fields,revision,updated_at FROM privacy_policy WHERE singleton`).Scan(&fields, &revision, &updated); err != nil {
		writeError(w, 503, "privacy policy unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"redactedFields": fields, "revision": revision, "updatedAt": updated})
}

func (s *server) putPrivacyPolicy(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	var request struct {
		Fields []string `json:"redactedFields"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF || request.Fields == nil || len(request.Fields) > 100 {
		writeError(w, 400, "invalid privacy policy")
		return
	}
	seen := map[string]bool{}
	fields := make([]string, 0, len(request.Fields))
	for _, field := range request.Fields {
		if !privacyFieldPattern.MatchString(field) {
			writeError(w, 400, "invalid field name")
			return
		}
		key := strings.ToLower(strings.ReplaceAll(field, "_", ""))
		if key == "sourceid" || key == "municipalityid" {
			writeError(w, 400, "structural identifiers cannot be redacted")
			return
		}
		if !seen[key] {
			seen[key] = true
			fields = append(fields, field)
		}
	}
	sort.Strings(fields)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "privacy policy unavailable")
		return
	}
	defer tx.Rollback(context.Background())
	var revision int64
	if err = tx.QueryRow(ctx, `UPDATE privacy_policy SET redacted_fields=$1 WHERE singleton RETURNING revision`, fields).Scan(&revision); err != nil {
		writeError(w, 503, "privacy policy unavailable")
		return
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details)
  VALUES($1,'privacy.policy_updated','privacy','global',jsonb_build_object('revision',$2::bigint,'fieldCount',$3::int))`,
		principalFromRequest(r).Username, revision, len(fields)); err != nil {
		writeError(w, 503, "privacy policy audit unavailable")
		return
	}
	if tx.Commit(ctx) != nil {
		writeError(w, 503, "privacy policy unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"redactedFields": fields, "revision": revision})
}

// Job options can contain upstream cursors. Keep only operational settings in responses.
func (j jobSummary) MarshalJSON() ([]byte, error) {
	type plain jobSummary
	copy := plain(j)
	copy.ErrorMessage = nil
	var options map[string]json.RawMessage
	if json.Unmarshal(j.Options, &options) == nil {
		safe := map[string]json.RawMessage{}
		for _, key := range []string{"maxPages", "pageSize", "mode", "replayRunId"} {
			if value, ok := options[key]; ok {
				safe[key] = value
			}
		}
		copy.Options, _ = json.Marshal(safe)
	} else {
		copy.Options = json.RawMessage("{}")
	}
	return json.Marshal(copy)
}
