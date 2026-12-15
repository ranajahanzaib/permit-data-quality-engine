package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var analyticalSnapshotPattern = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[a-f0-9]{8}$`)

var analyticalDatasets = map[string]bool{
	"canonical_permits": true, "record_versions": true, "quality_violations": true,
	"source_health_history": true, "field_completeness_history": true, "schema_change_history": true,
	"ingestion_performance_history": true, "confidence_distributions": true, "duplicate_analysis": true, "source-summary": true,
}

func (s *server) analyticalSnapshots(w http.ResponseWriter, r *http.Request) {
	s.proxyAnalytics(w, r, "/v1/analytics/snapshots", nil)
}

func (s *server) analyticalQuery(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("dataset")
	if !analyticalDatasets[name] {
		writeError(w, 404, "unknown analytical dataset")
		return
	}
	query := r.URL.Query()
	for key, values := range query {
		if (key != "snapshot" && key != "source" && key != "limit" && key != "offset") || len(values) != 1 {
			writeError(w, 400, "invalid analytical query")
			return
		}
	}
	for key, bounds := range map[string][2]int{"limit": {1, 500}, "offset": {0, 1000000}} {
		if raw, ok := query[key]; ok {
			n, err := strconv.Atoi(raw[0])
			if err != nil || n < bounds[0] || n > bounds[1] {
				writeError(w, 400, "invalid analytical query bounds")
				return
			}
		}
	}
	if len(query.Get("source")) > 128 || (query.Has("snapshot") && !analyticalSnapshotPattern.MatchString(query.Get("snapshot"))) {
		writeError(w, 400, "invalid analytical query")
		return
	}
	s.proxyAnalytics(w, r, "/v1/analytics/query/"+name, query)
}

func (s *server) proxyAnalytics(w http.ResponseWriter, r *http.Request, path string, query url.Values) {
	base := os.Getenv("ANALYTICS_URL")
	if base == "" {
		base = "http://127.0.0.1:18183"
	}
	target, err := url.Parse(strings.TrimRight(base, "/") + path)
	if err != nil {
		writeError(w, 503, "analytical service unavailable")
		return
	}
	target.RawQuery = query.Encode()
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		writeError(w, 503, "analytical service unavailable")
		return
	}
	client := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		writeError(w, 503, "analytical service unavailable")
		return
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, (8<<20)+1))
	if err != nil || len(body) > 8<<20 || !json.Valid(body) {
		writeError(w, 503, "analytical service unavailable")
		return
	}
	if resp.StatusCode != 200 && resp.StatusCode != 400 && resp.StatusCode != 404 && resp.StatusCode != 503 {
		writeError(w, 503, "analytical service unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)
}
