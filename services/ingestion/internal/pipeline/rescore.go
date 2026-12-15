package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ConfidenceProfile is the versioned input accepted by the quality service.
type ConfidenceProfile struct {
	Version        string             `json:"version"`
	Weights        map[string]float64 `json:"weights"`
	RequiredFields []string           `json:"required_completeness_fields"`
}

func ReadConfidenceProfile(path string) (ConfidenceProfile, error) {
	var p ConfidenceProfile
	data, err := os.ReadFile(path)
	if err != nil {
		return p, err
	}
	if len(data) > 65536 {
		return p, errors.New("confidence profile exceeds 64 KiB")
	}
	err = json.Unmarshal(data, &p)
	return p, err
}

func qualityJSON(ctx context.Context, client *http.Client, base, path string, input any, output any) error {
	body, err := json.Marshal(input)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("quality service returned HTTP %d", resp.StatusCode)
	}
	if output == nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if err != nil {
		return err
	}
	if len(data) > 2<<20 {
		return errors.New("quality response exceeded 2 MiB")
	}
	return json.Unmarshal(data, output)
}

// Rescore creates or resumes a durable, source-locked job. Each score and its
// checkpoint commit together. Resuming requires the original job ID.
func Rescore(ctx context.Context, dsn, qualityURL, sourceID, jobID string, profile ConfidenceProfile) (id string, err error) {
	if dsn == "" || qualityURL == "" {
		return "", errors.New("DATABASE_URL and QUALITY_ENGINE_URL are required")
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return "", err
	}
	defer conn.Close(context.Background())
	if jobID != "" {
		if _, err = uuid.Parse(jobID); err != nil {
			return "", errors.New("invalid rescore job ID")
		}
		var stored []byte
		err = conn.QueryRow(ctx, `SELECT source_id,p.profile FROM confidence_rescore_jobs j
			JOIN confidence_profiles p ON p.version=j.profile_version WHERE j.id=$1`, jobID).Scan(&sourceID, &stored)
		if err != nil {
			return "", err
		}
		if err = json.Unmarshal(stored, &profile); err != nil {
			return "", err
		}
	}
	if sourceID == "" || profile.Version == "" {
		return "", errors.New("source and profile version are required")
	}
	if err = qualityJSON(ctx, client, qualityURL, "/v1/profiles/validate", profile, nil); err != nil {
		return "", err
	}
	var locked bool
	if err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1,0))`, sourceID).Scan(&locked); err != nil {
		return "", err
	}
	if !locked {
		return "", errors.New("source is already being processed")
	}
	// The connection owns the advisory lock until it closes.
	if jobID == "" {
		id = uuid.NewString()
		data, marshalErr := json.Marshal(profile)
		if marshalErr != nil {
			return "", marshalErr
		}
		tx, beginErr := conn.Begin(ctx)
		if beginErr != nil {
			return "", beginErr
		}
		defer tx.Rollback(context.Background())
		if _, err = tx.Exec(ctx, `INSERT INTO confidence_profiles(version,profile) VALUES($1,$2) ON CONFLICT DO NOTHING`, profile.Version, data); err != nil {
			return "", err
		}
		var matches bool
		if err = tx.QueryRow(ctx, `SELECT profile=$2::jsonb FROM confidence_profiles WHERE version=$1`, profile.Version, data).Scan(&matches); err != nil {
			return "", err
		}
		if !matches {
			return "", errors.New("profile version already exists with different settings")
		}
		if _, err = tx.Exec(ctx, `INSERT INTO confidence_rescore_jobs(id,source_id,profile_version,state) VALUES($1,$2,$3,'running')`, id, sourceID, profile.Version); err != nil {
			return "", err
		}
		if err = tx.Commit(ctx); err != nil {
			return "", err
		}
	} else {
		id = jobID
		var state string
		if err = conn.QueryRow(ctx, `SELECT state FROM confidence_rescore_jobs WHERE id=$1`, id).Scan(&state); err != nil {
			return id, err
		}
		if state == "succeeded" {
			return id, nil
		}
		if _, err = conn.Exec(ctx, `UPDATE confidence_rescore_jobs SET state='running',finished_at=NULL,error_class=NULL WHERE id=$1`, id); err != nil {
			return id, err
		}
	}
	fmt.Fprintf(os.Stderr, "running rescore job %s\n", id)
	defer func() {
		if err != nil {
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = conn.Exec(cleanup, `UPDATE confidence_rescore_jobs SET state='failed',finished_at=now(),error_class='rescore_error' WHERE id=$1`, id)
		}
	}()
	for {
		var cursor *string
		if err = conn.QueryRow(ctx, `SELECT cursor_record_id FROM confidence_rescore_jobs WHERE id=$1`, id).Scan(&cursor); err != nil {
			return id, err
		}
		rows, queryErr := conn.Query(ctx, `SELECT source_record_id,record,violations FROM canonical_permits
			WHERE source_id=$1 AND ($2::text IS NULL OR source_record_id>$2)
			ORDER BY source_record_id LIMIT 100`, sourceID, cursor)
		if queryErr != nil {
			return id, queryErr
		}
		type item struct {
			key                string
			record, violations json.RawMessage
		}
		var batch []item
		for rows.Next() {
			var item item
			if err = rows.Scan(&item.key, &item.record, &item.violations); err != nil {
				rows.Close()
				return id, err
			}
			batch = append(batch, item)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return id, err
		}
		if len(batch) == 0 {
			break
		}
		for _, item := range batch {
			var score json.RawMessage
			input := map[string]any{"record": item.record, "violations": item.violations, "profile": profile}
			if err = qualityJSON(ctx, client, qualityURL, "/v1/score", input, &score); err != nil {
				return id, err
			}
			tx, beginErr := conn.Begin(ctx)
			if beginErr != nil {
				return id, beginErr
			}
			if _, err = tx.Exec(ctx, `SELECT set_config('permitsignal.rescore_job_id',$1,true)`, id); err == nil {
				_, err = tx.Exec(ctx, `UPDATE canonical_permits SET confidence=$3 WHERE source_id=$1 AND source_record_id=$2`, sourceID, item.key, []byte(score))
			}
			if err == nil {
				_, err = tx.Exec(ctx, `UPDATE confidence_rescore_jobs SET cursor_record_id=$2,processed=processed+1 WHERE id=$1`, id, item.key)
			}
			if err != nil {
				_ = tx.Rollback(context.Background())
				return id, err
			}
			if err = tx.Commit(ctx); err != nil {
				return id, err
			}
		}
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return id, err
	}
	defer tx.Rollback(context.Background())
	if _, err = tx.Exec(ctx, `SELECT capture_source_reliability($1,NULL,$2)`, sourceID, id); err != nil {
		return id, err
	}
	if _, err = tx.Exec(ctx, `UPDATE confidence_rescore_jobs SET state='succeeded',finished_at=now() WHERE id=$1`, id); err != nil {
		return id, err
	}
	err = tx.Commit(ctx)
	return id, err
}
