package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

var errRecordTooLarge = errors.New("quality payload exceeds the size limit")
var errQualityUnavailable = errors.New("quality service unavailable")

func sourceRecordIdentity(row map[string]any, field string) (string, bool) {
	var id string
	switch value := row[field].(type) {
	case string:
		id = value
	case json.Number:
		id = value.String()
	case float64:
		id = fmt.Sprint(value)
	default:
		return "", false
	}
	if strings.TrimSpace(id) == "" || len(id) > 1024 {
		return "", false
	}
	return id, true
}

func recordDeadLetter(ctx context.Context, tx pgx.Tx, sourceID, runID string, artifactID int64, index int, reason string) error {
	_, err := tx.Exec(ctx, `INSERT INTO ingestion_dead_letter_records(source_id,run_id,raw_artifact_id,row_index,reason)
	  VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, sourceID, runID, artifactID, index, reason)
	return err
}
