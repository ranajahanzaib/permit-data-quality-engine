package main

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"time"
)

var schemaHashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (s *server) schemaReviews(w http.ResponseWriter, r *http.Request) {
	source := r.URL.Query().Get("source")
	if len(source) > 128 {
		writeError(w, 400, "invalid source")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT jsonb_build_object('sourceId',r.source_id,'schemaHash',r.schema_hash,'state',r.state,
 'runId',r.run_id,'fields',r.fields,'changes',r.changes,'baselineHash',b.schema_hash,'baselineFields',b.fields,
 'reviewedBy',r.reviewed_by,'reviewedAt',r.reviewed_at)
 FROM source_schema_reviews r LEFT JOIN source_schema_baselines b USING(source_id)
 WHERE ($1='' OR r.source_id=$1) ORDER BY r.created_at DESC LIMIT 200`, source)
	if err != nil {
		writeError(w, 503, "schema reviews unavailable")
		return
	}
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var raw []byte
		if rows.Scan(&raw) != nil {
			writeError(w, 503, "schema reviews unavailable")
			return
		}
		items = append(items, raw)
	}
	if rows.Err() != nil {
		writeError(w, 503, "schema reviews unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}
func (s *server) approveSchema(w http.ResponseWriter, r *http.Request) {
	source, hash := r.PathValue("sourceID"), r.PathValue("hash")
	var req struct {
		Approve bool `json:"approve"`
	}
	if source == "" || len(source) > 128 || !schemaHashPattern.MatchString(hash) || !decodeBody(w, r, &req) || !req.Approve {
		writeError(w, 400, "explicit schema approval required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "schema approval unavailable")
		return
	}
	defer tx.Rollback(context.Background())
	var run string
	err = tx.QueryRow(ctx, `UPDATE source_schema_reviews SET state='approved',reviewed_by=$3,reviewed_at=now()
 WHERE source_id=$1 AND schema_hash=$2 AND state='pending' RETURNING run_id::text`, source, hash, principalFromRequest(r).Username).Scan(&run)
	if err != nil {
		writeError(w, 409, "pending schema review not found")
		return
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details)
 VALUES($1,'schema.approved','source',$2,jsonb_build_object('schemaHash',$3::text,'runId',$4::text))`, principalFromRequest(r).Username, source, hash, run); err != nil || tx.Commit(ctx) != nil {
		writeError(w, 503, "schema approval unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"sourceId": source, "schemaHash": hash, "runId": run, "nextAction": "replay"})
}
func (s *server) distributionViolations(w http.ResponseWriter, r *http.Request) {
	source := r.URL.Query().Get("source")
	if len(source) > 128 {
		writeError(w, 400, "invalid source")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT jsonb_build_object('runId',v.run_id,'sourceId',r.source_id,'ruleId',v.rule_id,
 'field',v.field,'baselineRunId',v.baseline_run_id,'evidence',v.evidence,'createdAt',v.created_at)
 FROM distribution_violations v JOIN ingestion_runs r ON r.id=v.run_id WHERE ($1='' OR r.source_id=$1)
 ORDER BY v.created_at DESC,v.run_id LIMIT 200`, source)
	if err != nil {
		writeError(w, 503, "distribution history unavailable")
		return
	}
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var raw []byte
		if rows.Scan(&raw) != nil {
			writeError(w, 503, "distribution history unavailable")
			return
		}
		items = append(items, raw)
	}
	if rows.Err() != nil {
		writeError(w, 503, "distribution history unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

type distributionPolicy struct {
	MinSamples         int     `json:"minSamples"`
	VariationThreshold float64 `json:"variationThreshold"`
	VolumeZThreshold   float64 `json:"volumeZThreshold"`
	HistoryRuns        int     `json:"historyRuns"`
}

func (s *server) getDistributionPolicy(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var p distributionPolicy
	if err := s.db.QueryRow(ctx, `SELECT min_samples,variation_threshold,volume_z_threshold,history_runs FROM distribution_policies WHERE singleton`).Scan(&p.MinSamples, &p.VariationThreshold, &p.VolumeZThreshold, &p.HistoryRuns); err != nil {
		writeError(w, 503, "distribution policy unavailable")
		return
	}
	writeJSON(w, 200, p)
}
func (s *server) putDistributionPolicy(w http.ResponseWriter, r *http.Request) {
	var p distributionPolicy
	if !decodeBody(w, r, &p) || p.MinSamples < 2 || p.MinSamples > 1000000 || p.VariationThreshold <= 0 || p.VariationThreshold > 1 || p.VolumeZThreshold <= 0 || p.VolumeZThreshold > 100 || p.HistoryRuns < 5 || p.HistoryRuns > 100 {
		writeError(w, 400, "invalid distribution policy")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "distribution policy unavailable")
		return
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, `UPDATE distribution_policies SET min_samples=$1,variation_threshold=$2,volume_z_threshold=$3,history_runs=$4 WHERE singleton`, p.MinSamples, p.VariationThreshold, p.VolumeZThreshold, p.HistoryRuns); err != nil {
		writeError(w, 503, "distribution policy unavailable")
		return
	}
	raw, _ := json.Marshal(p)
	if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details)
 VALUES($1,'distribution.policy_updated','distribution','global',$2)`, principalFromRequest(r).Username, raw); err != nil || tx.Commit(ctx) != nil {
		writeError(w, 503, "distribution policy unavailable")
		return
	}
	writeJSON(w, 200, p)
}
