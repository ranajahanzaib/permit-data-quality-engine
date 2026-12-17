package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

type matchPair struct {
	Left           json.RawMessage `json:"left"`
	Right          json.RawMessage `json:"right"`
	ls, lr, rs, rr string
}
type matchResult struct {
	Score          float64 `json:"score"`
	Classification string  `json:"classification"`
}

func comparePairs(ctx context.Context, pairs []matchPair) ([]json.RawMessage, error) {
	body, err := json.Marshal(pairs)
	if err != nil {
		return nil, err
	}
	base := os.Getenv("QUALITY_ENGINE_URL")
	if base == "" {
		base = "http://127.0.0.1:18182"
	}
	req, err := http.NewRequestWithContext(ctx, "POST", base+"/v1/duplicates/compare-batch", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("matching service unavailable")
	}
	var results []json.RawMessage
	if err = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&results); err != nil {
		return nil, err
	}
	if len(results) != len(pairs) {
		return nil, fmt.Errorf("invalid matching response")
	}
	return results, nil
}

// discoverDuplicates evaluates bounded, indexed candidate blocks in a single transaction.
func (s *server) discoverDuplicates(w http.ResponseWriter, r *http.Request) {
	source := r.URL.Query().Get("source")
	if len(source) > 128 {
		writeError(w, 400, "invalid source")
		return
	}
	blockLimit := 100
	if raw := os.Getenv("MATCH_CANDIDATES_PER_RECORD"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 1 || n > 1000 {
			writeError(w, 503, "invalid matching configuration")
			return
		}
		blockLimit = n
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		writeError(w, 503, "candidate discovery unavailable")
		return
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(793146201)`); err != nil {
		writeError(w, 503, "candidate discovery unavailable")
		return
	}
	var ls, lr, rs, rr string
	var saved, examined int
	capped := map[string]bool{}
	for {
		rows, e := tx.Query(ctx, `SELECT a.source_id,a.source_record_id,b.source_id,b.source_record_id,privacy_match_record(a.record),privacy_match_record(b.record),b.truncated
   FROM canonical_permits a CROSS JOIN LATERAL (
     SELECT q.*,count(*) OVER()>$5 AS truncated FROM (
     SELECT p.source_id,p.source_record_id,p.record FROM canonical_permits p
     WHERE ($6='' OR a.source_id=$6 OR p.source_id=$6) AND p.municipality_id=a.municipality_id AND (p.source_id,p.source_record_id)>(a.source_id,a.source_record_id)
       AND (p.content_fingerprint=a.content_fingerprint
        OR (length(privacy_match_key(a.permit_number))>=4 AND
          left(privacy_match_key(p.permit_number),4)=left(privacy_match_key(a.permit_number),4))
        OR (nullif(privacy_match_key(a.record #>> '{fields,parcel_identifier}'),'') IS NOT NULL AND
          privacy_match_key(p.record #>> '{fields,parcel_identifier}')=privacy_match_key(a.record #>> '{fields,parcel_identifier}')))
     ORDER BY p.source_id,p.source_record_id LIMIT ($5::int+1)
     ) q ORDER BY q.source_id,q.source_record_id LIMIT $5
   ) b
   WHERE (a.source_id,a.source_record_id,b.source_id,b.source_record_id)>($1,$2,$3,$4)
   ORDER BY a.source_id,a.source_record_id,b.source_id,b.source_record_id LIMIT 150`, ls, lr, rs, rr, blockLimit, source)
		if e != nil {
			writeError(w, 503, "candidate discovery unavailable")
			return
		}
		pairs := []matchPair{}
		for rows.Next() {
			var p matchPair
			var truncated bool
			if e = rows.Scan(&p.ls, &p.lr, &p.rs, &p.rr, &p.Left, &p.Right, &truncated); e != nil {
				rows.Close()
				writeError(w, 503, "candidate discovery unavailable")
				return
			}
			if truncated {
				capped[p.ls+"\x00"+p.lr] = true
			}
			pairs = append(pairs, p)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			writeError(w, 503, "candidate discovery unavailable")
			return
		}
		if len(pairs) == 0 {
			break
		}
		examined += len(pairs)
		if examined > 100000 {
			writeError(w, 409, "candidate limit exceeded; narrow source data before discovery")
			return
		}
		results, e := comparePairs(ctx, pairs)
		if e != nil {
			writeError(w, 503, "matching service unavailable")
			return
		}
		for i, raw := range results {
			var m matchResult
			if json.Unmarshal(raw, &m) != nil || m.Score < 0 || m.Score > 100 {
				writeError(w, 503, "invalid matching response")
				return
			}
			if m.Classification == "distinct" {
				continue
			}
			p := pairs[i]
			tag, e := tx.Exec(ctx, `INSERT INTO duplicate_reviews(left_source_id,left_record_id,right_source_id,right_record_id,score,evidence,algorithm_version)
     VALUES($1,$2,$3,$4,$5,$6,'probabilistic-1.0.0')
     ON CONFLICT(left_source_id,left_record_id,right_source_id,right_record_id) DO UPDATE
      SET score=excluded.score,evidence=excluded.evidence,algorithm_version=excluded.algorithm_version,last_observed_at=now()
      WHERE duplicate_reviews.status='pending'`, p.ls, p.lr, p.rs, p.rr, m.Score, raw)
			if e != nil {
				writeError(w, 503, "candidate discovery unavailable")
				return
			}
			saved += int(tag.RowsAffected())
		}
		last := pairs[len(pairs)-1]
		ls, lr, rs, rr = last.ls, last.lr, last.rs, last.rr
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details)
 VALUES($1,'duplicates.discovered','duplicate_review','batch',jsonb_build_object('examined',$2::int,'saved',$3::int))`, principalFromRequest(r).Username, examined, saved); err != nil || tx.Commit(ctx) != nil {
		writeError(w, 503, "candidate discovery unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"examined": examined, "truncatedBlocks": len(capped), "rowsAffected": saved, "algorithmVersion": "probabilistic-1.0.0"})
}
