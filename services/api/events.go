package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"time"
)

type eventPosition struct {
	At time.Time `json:"at"`
	ID int64     `json:"id"`
}

type eventCursor struct {
	Activity  eventPosition `json:"activity"`
	Jobs      eventPosition `json:"jobs"`
	Stages    eventPosition `json:"stages"`
	Incidents eventPosition `json:"incidents"`
}

type streamEvent struct {
	At      time.Time
	ID      int64
	Stream  string
	Name    string
	Payload map[string]any
}

func (s *server) events(w http.ResponseWriter, r *http.Request) {
	since := time.Now().UTC().Add(-time.Minute)
	cursor := eventCursor{
		Activity: eventPosition{At: since}, Jobs: eventPosition{At: since},
		Stages: eventPosition{At: since}, Incidents: eventPosition{At: since},
	}
	if raw := r.Header.Get("Last-Event-ID"); raw != "" {
		data, err := base64.RawURLEncoding.DecodeString(raw)
		if err != nil || json.Unmarshal(data, &cursor) != nil {
			writeError(w, 400, "invalid event cursor")
			return
		}
		oldest := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
		newest := time.Now().UTC().Add(24 * time.Hour)
		for _, position := range []eventPosition{cursor.Activity, cursor.Jobs, cursor.Stages, cursor.Incidents} {
			if position.ID < 0 || position.At.Before(oldest) || position.At.After(newest) {
				writeError(w, 400, "invalid event cursor")
				return
			}
		}
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, 500, "event streaming is unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	poll := time.NewTicker(2 * time.Second)
	defer poll.Stop()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		case <-poll.C:
			ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
			items, err := s.readEvents(ctx, cursor)
			cancel()
			if err != nil {
				return
			}
			for _, item := range items {
				switch item.Stream {
				case "activity":
					cursor.Activity = eventPosition{At: item.At, ID: item.ID}
				case "jobs":
					cursor.Jobs = eventPosition{At: item.At, ID: item.ID}
				case "stages":
					cursor.Stages = eventPosition{At: item.At, ID: item.ID}
				case "incidents":
					cursor.Incidents = eventPosition{At: item.At, ID: item.ID}
				}
				state, _ := json.Marshal(cursor)
				id := base64.RawURLEncoding.EncodeToString(state)
				data, _ := json.Marshal(item.Payload)
				if _, err = fmt.Fprintf(w, "id: %s\nevent: %s\ndata: %s\n\n", id, item.Name, data); err != nil {
					return
				}
				flusher.Flush()
			}
		}
	}
}

func (s *server) readEvents(ctx context.Context, cursor eventCursor) ([]streamEvent, error) {
	items := make([]streamEvent, 0, 100)
	appendRows := func(query, stream, name string, args ...any) error {
		rows, err := s.db.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item streamEvent
			var raw []byte
			item.Stream, item.Name = stream, name
			if err = rows.Scan(&item.ID, &item.At, &raw); err != nil {
				return err
			}
			if err = json.Unmarshal(raw, &item.Payload); err != nil {
				return err
			}
			items = append(items, item)
		}
		if err = rows.Err(); err != nil {
			return err
		}
		return nil
	}
	if err := appendRows(`SELECT id,occurred_at,jsonb_build_object('id',id,'actor',actor,'action',action,'targetType',target_type,'targetId',target_id,'details',details)
		FROM audit_events WHERE (occurred_at,id)>($1,$2) ORDER BY occurred_at,id LIMIT 100`, "activity", "activity", cursor.Activity.At, cursor.Activity.ID); err != nil {
		return nil, err
	}
	if err := appendRows(`SELECT id,changed_at,payload FROM (
		SELECT id,updated_at AS changed_at,
		jsonb_build_object('id',id,'sourceId',source_id,'state',state,'attempts',attempts,'errorClass',error_class) AS payload FROM ingestion_jobs
	) jobs WHERE (changed_at,id)>($1,$2) ORDER BY changed_at,id LIMIT 100`, "jobs", "ingestion", cursor.Jobs.At, cursor.Jobs.ID); err != nil {
		return nil, err
	}
	if err := appendRows(`SELECT id,changed_at,payload FROM (
		SELECT id,coalesce(finished_at,started_at) AS changed_at,
		jsonb_build_object('runId',run_id,'stage',stage,'status',status,'records',records,'processed',processed,'quarantined',quarantined,'recordsPerSecond',records_per_second,'errorClass',error_class) AS payload
		FROM pipeline_stages
	) stages WHERE changed_at IS NOT NULL AND (changed_at,id)>($1,$2) ORDER BY changed_at,id LIMIT 100`, "stages", "ingestion", cursor.Stages.At, cursor.Stages.ID); err != nil {
		return nil, err
	}
	if err := appendRows(`SELECT id,updated_at,jsonb_build_object('id',id,'sourceId',source_id,'kind',kind,'severity',severity,'status',status,'title',title,'updatedAt',updated_at)
		FROM incidents WHERE (updated_at,id)>($1,$2) ORDER BY updated_at,id LIMIT 100`, "incidents", "incident", cursor.Incidents.At, cursor.Incidents.ID); err != nil {
		return nil, err
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].At.Equal(items[j].At) {
			if items[i].Stream == items[j].Stream {
				return items[i].ID < items[j].ID
			}
			return items[i].Stream < items[j].Stream
		}
		return items[i].At.Before(items[j].At)
	})
	return items, nil
}
