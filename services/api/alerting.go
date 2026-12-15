package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

type alertPolicy struct {
	Kind            string    `json:"kind"`
	Enabled         bool      `json:"enabled"`
	Threshold       float64   `json:"threshold"`
	CooldownSeconds int       `json:"cooldownSeconds"`
	Channels        []string  `json:"channels"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

var alertChannelPattern = regexp.MustCompile(`^(webhook|email):[A-Za-z0-9_-]{1,64}$`)
var alertThresholdMax = map[string]float64{
	"source_unavailable": 100, "stale_source": 8760, "breaking_schema": 1, "volume_change": 10000,
	"completeness_degradation": 100, "confidence_degradation": 100, "worker_failure": 1,
}

func validAlertPolicy(p alertPolicy) bool {
	max, ok := alertThresholdMax[p.Kind]
	if !ok || math.IsNaN(p.Threshold) || math.IsInf(p.Threshold, 0) || p.Threshold <= 0 || p.Threshold > max ||
		p.CooldownSeconds < 60 || p.CooldownSeconds > 2592000 || len(p.Channels) > 20 {
		return false
	}
	if (p.Kind == "source_unavailable" || p.Kind == "breaking_schema" || p.Kind == "worker_failure") && math.Trunc(p.Threshold) != p.Threshold {
		return false
	}
	seen := map[string]bool{}
	for _, ch := range p.Channels {
		if !alertChannelPattern.MatchString(ch) || seen[ch] {
			return false
		}
		seen[ch] = true
	}
	return true
}

func (s *server) alertPolicies(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT kind,enabled,threshold,cooldown_seconds,channels,updated_at FROM alert_policies ORDER BY kind`)
	if err != nil {
		writeError(w, 503, "alert policies unavailable")
		return
	}
	defer rows.Close()
	items := make([]alertPolicy, 0)
	for rows.Next() {
		var p alertPolicy
		if err = rows.Scan(&p.Kind, &p.Enabled, &p.Threshold, &p.CooldownSeconds, &p.Channels, &p.UpdatedAt); err != nil {
			writeError(w, 503, "alert policies unavailable")
			return
		}
		items = append(items, p)
	}
	if rows.Err() != nil {
		writeError(w, 503, "alert policies unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (s *server) updateAlertPolicy(w http.ResponseWriter, r *http.Request) {
	var p alertPolicy
	p.Kind = r.PathValue("kind")
	var input struct {
		Enabled         *bool     `json:"enabled"`
		Threshold       *float64  `json:"threshold"`
		CooldownSeconds *int      `json:"cooldownSeconds"`
		Channels        *[]string `json:"channels"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(&struct{}{}) != io.EOF || input.Enabled == nil || input.Threshold == nil || input.CooldownSeconds == nil || input.Channels == nil {
		writeError(w, 400, "invalid alert policy")
		return
	}
	p.Enabled, p.Threshold, p.CooldownSeconds, p.Channels = *input.Enabled, *input.Threshold, *input.CooldownSeconds, *input.Channels
	if !validAlertPolicy(p) {
		writeError(w, 400, "invalid alert policy")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "alert policy unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if err = tx.QueryRow(ctx, `UPDATE alert_policies SET enabled=$2,threshold=$3,cooldown_seconds=$4,channels=$5,updated_at=now()
		WHERE kind=$1 RETURNING updated_at`, p.Kind, p.Enabled, p.Threshold, p.CooldownSeconds, p.Channels).Scan(&p.UpdatedAt); errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 404, "alert policy not found")
		return
	} else if err != nil {
		writeError(w, 503, "alert policy unavailable")
		return
	}
	details, _ := json.Marshal(p)
	if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details) VALUES($1,'alert_policy.updated','alert_policy',$2,$3)`,
		principalFromRequest(r).Username, p.Kind, details); err != nil {
		writeError(w, 503, "alert policy audit unavailable")
		return
	}
	if tx.Commit(ctx) != nil {
		writeError(w, 503, "alert policy unavailable")
		return
	}
	writeJSON(w, 200, p)
}

func (s *server) incidentTimeline(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("incidentID"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, 400, "invalid incident identifier")
		return
	}
	limit := 100
	before := int64(0)
	if raw := r.URL.Query().Get("limit"); raw != "" {
		limit, err = strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > 200 {
			writeError(w, 400, "invalid timeline limit")
			return
		}
	}
	if raw := r.URL.Query().Get("before"); raw != "" {
		before, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || before < 1 {
			writeError(w, 400, "invalid timeline cursor")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var exists bool
	if err = s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM incidents WHERE id=$1)`, id).Scan(&exists); err != nil {
		writeError(w, 503, "incident timeline unavailable")
		return
	}
	if !exists {
		writeError(w, 404, "incident not found")
		return
	}
	rows, err := s.db.Query(ctx, `SELECT id,event_type,details,occurred_at FROM incident_timeline
		WHERE incident_id=$1 AND ($2::bigint=0 OR id<$2) ORDER BY id DESC LIMIT $3`, id, before, limit+1)
	if err != nil {
		writeError(w, 503, "incident timeline unavailable")
		return
	}
	defer rows.Close()
	type event struct {
		ID         int64           `json:"id"`
		Type       string          `json:"type"`
		Details    json.RawMessage `json:"details"`
		OccurredAt time.Time       `json:"occurredAt"`
	}
	items := make([]event, 0)
	for rows.Next() {
		var e event
		if rows.Scan(&e.ID, &e.Type, &e.Details, &e.OccurredAt) != nil {
			writeError(w, 503, "incident timeline unavailable")
			return
		}
		items = append(items, e)
	}
	if rows.Err() != nil {
		writeError(w, 503, "incident timeline unavailable")
		return
	}
	var nextBefore *int64
	if len(items) > limit {
		items = items[:limit]
		last := items[len(items)-1].ID
		nextBefore = &last
	}
	writeJSON(w, 200, map[string]any{"items": items, "nextBefore": nextBefore})
}
