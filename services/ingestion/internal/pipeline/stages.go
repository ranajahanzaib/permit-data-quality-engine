package pipeline

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	telemetry "github.com/ranajahanzaib/permit-data-quality-engine/packages/telemetry-go"
)

type stageCounts struct {
	records, processed, quarantined int
}

// Each invocation is recorded independently so a stalled stage remains visible.
func measureStage[T any](ctx context.Context, pool *pgxpool.Pool, runID, name string, sequence int, work func(context.Context) (T, stageCounts, error)) (value T, err error) {
	ctx, span := telemetry.Start(ctx, "pipeline."+name)
	defer func() { telemetry.End(span, err) }()
	var id int64
	err = pool.QueryRow(ctx, `INSERT INTO pipeline_stages(run_id,stage,sequence,status)
	  VALUES($1,$2,$3,'running') RETURNING id`, runID, name, sequence).Scan(&id)
	if err != nil {
		return value, fmt.Errorf("start pipeline stage: %w", err)
	}
	started := time.Now()
	var counts stageCounts
	value, counts, err = work(ctx)
	elapsed := time.Since(started)
	status := "succeeded"
	if err != nil {
		status = "failed"
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			status = "cancelled"
		}
	}
	telemetry.Stage(name, status, elapsed)
	var throughput any
	if elapsed > 0 {
		throughput = float64(counts.records) / elapsed.Seconds()
	}
	finalCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, finishErr := pool.Exec(finalCtx, `UPDATE pipeline_stages SET status=$2,finished_at=now(),
	  duration_ms=$3,records=$4,processed=$5,quarantined=$6,records_per_second=$7,error_class=$8 WHERE id=$1`,
		id, status, elapsed.Milliseconds(), counts.records, counts.processed, counts.quarantined, throughput, errorClass(err))
	if finishErr != nil {
		err = errors.Join(err, fmt.Errorf("finish pipeline stage: %w", finishErr))
	}
	return value, err
}
