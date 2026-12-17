package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type schemaChange struct {
	Field  string `json:"field"`
	Kind   string `json:"kind"`
	Before any    `json:"before"`
	After  any    `json:"after"`
}

// schemaChanges compares authoritative provider metadata. Unknown shapes require review.
func schemaChanges(before, after map[string]any, identity string) ([]schemaChange, bool) {
	changes := []schemaChange{}
	breaking := false
	if before == nil || after == nil {
		return append(changes, schemaChange{Field: "*", Kind: "unavailable"}), true
	}
	keys := map[string]bool{}
	for k := range before {
		keys[k] = true
	}
	for k := range after {
		keys[k] = true
	}
	names := make([]string, 0, len(keys))
	for k := range keys {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		a, old := before[k]
		b, newOK := after[k]
		if reflect.DeepEqual(a, b) {
			continue
		}
		kind := "changed"
		risk := false
		switch {
		case !old:
			kind = "added"
			if v, ok := b.([]any); ok && len(v) > 1 && v[1] == false {
				risk = true
			}
		case !newOK:
			kind = "removed"
			risk = true
		default:
			av, _ := a.([]any)
			bv, _ := b.([]any)
			if len(av) == 0 || len(bv) == 0 || !reflect.DeepEqual(av[0], bv[0]) {
				kind = "type_changed"
				risk = true
			} else if len(av) > 1 && len(bv) > 1 && av[1] == true && bv[1] == false {
				kind = "nullability_changed"
				risk = true
			}
		}
		if k == identity && old {
			risk = true
		}
		breaking = breaking || risk
		changes = append(changes, schemaChange{k, kind, a, b})
	}
	return changes, breaking
}

func checkSchemaReview(ctx context.Context, pool *pgxpool.Pool, source, provider, hash, run, identity string, metadata []byte) (bool, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(context.Background())
	var normalized []byte
	if err = tx.QueryRow(ctx, `SELECT incident_schema_fields($1,$2::jsonb)`, provider, metadata).Scan(&normalized); err != nil {
		return false, err
	}
	var current map[string]any
	if len(normalized) > 0 && string(normalized) != "null" {
		if err = json.Unmarshal(normalized, &current); err != nil {
			return false, err
		}
	}
	if current != nil {
		current["__identity__"] = []any{identity, nil}
		normalized, err = json.Marshal(current)
		if err != nil {
			return false, err
		}
	}
	var baselineHash string
	var baselineBytes []byte
	err = tx.QueryRow(ctx, `SELECT schema_hash,fields FROM source_schema_baselines WHERE source_id=$1 FOR UPDATE`, source).Scan(&baselineHash, &baselineBytes)
	if err != nil {
		// A pre-existing source uses its last stored schema as the initial baseline.
		if !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
		var priorIdentity string
		err = tx.QueryRow(ctx, `SELECT ss.schema_sha256,incident_schema_fields($2,ss.schema),
		  coalesce(CASE WHEN $2='ArcGIS REST' THEN ss.schema->>'objectIdField' END,$3) FROM schema_snapshots ss
    JOIN ingestion_runs r ON r.source_id=ss.source_id AND r.metadata_sha256=ss.schema_sha256
    WHERE ss.source_id=$1 AND r.state IN ('succeeded','partial') AND r.mode<>'raw_replay'
    ORDER BY r.finished_at DESC,r.id DESC LIMIT 1`, source, provider, identity).Scan(&baselineHash, &baselineBytes, &priorIdentity)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
		if err != nil {
			baselineHash = hash
			baselineBytes = normalized
		} else if len(baselineBytes) > 0 {
			var prior map[string]any
			if err = json.Unmarshal(baselineBytes, &prior); err != nil {
				return false, err
			}
			if prior != nil {
				prior["__identity__"] = []any{priorIdentity, nil}
				baselineBytes, err = json.Marshal(prior)
				if err != nil {
					return false, err
				}
			}
		}
		if len(baselineBytes) == 0 {
			baselineBytes = []byte("null")
		}
		if _, err = tx.Exec(ctx, `INSERT INTO source_schema_baselines(source_id,schema_hash,fields) VALUES($1,$2,$3::jsonb) ON CONFLICT DO NOTHING`, source, baselineHash, baselineBytes); err != nil {
			return false, err
		}
	}
	if baselineHash == hash {
		return false, tx.Commit(ctx)
	}
	var before map[string]any
	if err = json.Unmarshal(baselineBytes, &before); err != nil {
		return false, err
	}
	changes, breaking := schemaChanges(before, current, identity)
	if !breaking {
		if len(normalized) == 0 {
			normalized = []byte("null")
		}
		_, err = tx.Exec(ctx, `UPDATE source_schema_baselines SET schema_hash=$2,fields=$3::jsonb WHERE source_id=$1`, source, hash, normalized)
		if err != nil {
			return false, err
		}
		return false, tx.Commit(ctx)
	}
	if len(normalized) == 0 {
		normalized = []byte("null")
	}
	details, _ := json.Marshal(changes)
	if _, err = tx.Exec(ctx, `INSERT INTO source_schema_reviews(source_id,schema_hash,fields,changes,state,run_id)
 VALUES($1,$2,$3::jsonb,$4,'pending',$5) ON CONFLICT(source_id,schema_hash) DO UPDATE SET run_id=excluded.run_id
 WHERE source_schema_reviews.state='pending'`, source, hash, normalized, details, run); err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO incidents(source_id,kind,severity,status,fingerprint,title,details)
 VALUES($1,'schema_review','error','open','schema-review:'||$1||':'||$2,'Schema change requires review',
 jsonb_build_object('schemaHash',$2::text,'changes',$3::jsonb))
 ON CONFLICT(fingerprint) WHERE status IN ('open','acknowledged') DO NOTHING`, source, hash, details); err != nil {
		return false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("schema review unavailable: %w", err)
	}
	return true, nil
}
