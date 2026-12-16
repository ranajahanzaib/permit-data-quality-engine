package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

func (s *server) runStages(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("runID")
	compact := strings.ReplaceAll(id, "-", "")
	if len(id) != 36 || len(compact) != 32 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' {
		writeError(w, 400, "invalid run identifier")
		return
	}
	if _, err := hex.DecodeString(compact); err != nil {
		writeError(w, 400, "invalid run identifier")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var exists bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ingestion_runs WHERE id=$1::uuid)`, id).Scan(&exists); err != nil {
		writeError(w, 503, "pipeline stages unavailable")
		return
	}
	if !exists {
		writeError(w, 404, "run not found")
		return
	}
	rows, err := s.db.Query(ctx, `SELECT jsonb_build_object(
	  'stage',stage,'sequence',sequence,'status',status,'startedAt',started_at,
	  'finishedAt',finished_at,'durationMs',duration_ms,'records',records,
	  'processed',processed,'quarantined',quarantined,'recordsPerSecond',records_per_second,
	  'errorClass',error_class) FROM pipeline_stages WHERE run_id=$1::uuid ORDER BY sequence,id`, id)
	if err != nil {
		writeError(w, 503, "pipeline stages unavailable")
		return
	}
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var item []byte
		if err = rows.Scan(&item); err != nil {
			writeError(w, 503, "pipeline stages unavailable")
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		writeError(w, 503, "pipeline stages unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}
