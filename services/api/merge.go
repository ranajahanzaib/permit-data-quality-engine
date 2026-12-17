package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

var mergeFields = map[string]bool{
	"permit_number": true, "parent_permit_number": true, "original_permit_type": true, "permit_category": true,
	"original_status": true, "standardized_status": true, "work_description": true, "building_use": true,
	"construction_activity": true, "application_date": true, "issuance_date": true, "expiration_date": true,
	"completion_date": true, "source_modified_at": true, "original_address": true, "normalized_address": true,
	"street_number": true, "street_name": true, "unit": true, "municipality": true, "administrative_region": true,
	"postal_code": true, "country": true, "parcel_identifier": true, "latitude": true, "longitude": true,
	"declared_valuation": true, "currency": true, "permit_fee": true, "valuation_type": true,
}

func decodeBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	return d.Decode(dst) == nil && d.Decode(&struct{}{}) == io.EOF
}
func (s *server) mergeDuplicate(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("reviewID"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, 400, "invalid review")
		return
	}
	var req struct {
		Winner string            `json:"winner"`
		Fields map[string]string `json:"fieldSources"`
	}
	if !decodeBody(w, r, &req) || (req.Winner != "left" && req.Winner != "right") || req.Fields == nil {
		writeError(w, 400, "invalid merge")
		return
	}
	for k, v := range req.Fields {
		if !mergeFields[k] || (v != "winner" && v != "other") {
			writeError(w, 400, "invalid field selection")
			return
		}
	}
	_, lat := req.Fields["latitude"]
	_, lon := req.Fields["longitude"]
	if lat != lon || req.Fields["latitude"] != req.Fields["longitude"] {
		writeError(w, 400, "coordinates must be selected together")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "merge unavailable")
		return
	}
	defer tx.Rollback(context.Background())
	var ls, lr, rs, rr, status string
	err = tx.QueryRow(ctx, `SELECT left_source_id,left_record_id,right_source_id,right_record_id,status FROM duplicate_reviews WHERE id=$1 FOR UPDATE`, id).Scan(&ls, &lr, &rs, &rr, &status)
	if err == pgx.ErrNoRows {
		writeError(w, 404, "review not found")
		return
	}
	if err != nil {
		writeError(w, 503, "merge unavailable")
		return
	}
	if status != "confirmed_duplicate" {
		writeError(w, 409, "confirm duplicate before merging")
		return
	}
	if req.Winner == "right" {
		ls, lr, rs, rr = rs, rr, ls, lr
	}
	fields, _ := json.Marshal(req.Fields)
	var mergeID int64
	err = tx.QueryRow(ctx, `INSERT INTO permit_merges(review_id,winner_source,winner_record,other_source,other_record,field_sources,created_by)
 VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`, id, ls, lr, rs, rr, fields, principalFromRequest(r).Username).Scan(&mergeID)
	if err != nil {
		writeError(w, 409, "records cannot be merged")
		return
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details) VALUES($1,'merge.created','merge',$2,jsonb_build_object('reviewId',$3::bigint))`, principalFromRequest(r).Username, strconv.FormatInt(mergeID, 10), id); err != nil || tx.Commit(ctx) != nil {
		writeError(w, 503, "merge unavailable")
		return
	}
	writeJSON(w, 201, map[string]any{"id": mergeID})
}
func (s *server) reverseMerge(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("mergeID"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, 400, "invalid merge")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "merge unavailable")
		return
	}
	defer tx.Rollback(context.Background())
	actor := principalFromRequest(r).Username
	tag, err := tx.Exec(ctx, `UPDATE permit_merges SET reversed_at=now(),reversed_by=$2 WHERE id=$1 AND reversed_at IS NULL`, id, actor)
	if err != nil {
		writeError(w, 503, "merge unavailable")
		return
	}
	if tag.RowsAffected() == 0 {
		writeError(w, 409, "active merge not found")
		return
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id) VALUES($1,'merge.reversed','merge',$2)`, actor, strconv.FormatInt(id, 10)); err != nil || tx.Commit(ctx) != nil {
		writeError(w, 503, "merge unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"id": id, "reversed": true})
}
func (s *server) listMerges(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT jsonb_build_object('id',m.id,'reviewId',m.review_id,'winnerSource',m.winner_source,
 'winnerRecord',a.source_record_id,'otherSource',m.other_source,'otherRecord',b.source_record_id,
 'fieldSources',m.field_sources,'createdBy',m.created_by,'createdAt',m.created_at,
 'reversedBy',m.reversed_by,'reversedAt',m.reversed_at)
 FROM permit_merges m JOIN privacy_base_permits a ON (a.source_id,a.internal_record_id)=(m.winner_source,m.winner_record)
 JOIN privacy_base_permits b ON (b.source_id,b.internal_record_id)=(m.other_source,m.other_record)
 ORDER BY m.id DESC LIMIT 200`)
	if err != nil {
		writeError(w, 503, "merge history unavailable")
		return
	}
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var raw []byte
		if rows.Scan(&raw) != nil {
			writeError(w, 503, "merge history unavailable")
			return
		}
		items = append(items, raw)
	}
	if rows.Err() != nil {
		writeError(w, 503, "merge history unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}
