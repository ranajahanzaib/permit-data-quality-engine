package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"time"
)

// previewQuality evaluates an isolated sample without publishing or storing it.
func (s *server) previewQuality(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 65536)
	body, err := io.ReadAll(r.Body)
	if err != nil || !json.Valid(body) {
		writeError(w, 400, "invalid preview")
		return
	}
	base := os.Getenv("QUALITY_ENGINE_URL")
	if base == "" {
		base = "http://127.0.0.1:18182"
	}
	req, err := http.NewRequestWithContext(r.Context(), "POST", base+"/v1/process", bytes.NewReader(body))
	if err != nil {
		writeError(w, 503, "quality preview unavailable")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		writeError(w, 503, "quality preview unavailable")
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		writeError(w, 422, "quality preview rejected")
		return
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil || !json.Valid(data) {
		writeError(w, 503, "quality preview unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}
