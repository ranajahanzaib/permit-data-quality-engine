package pipeline

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/ranajahanzaib/permit-data-quality-engine/services/ingestion/internal/connectors"
)

func TestReadConfidenceProfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profile.json")
	if err := os.WriteFile(path, []byte(`{"version":"v2","weights":{"provenance":0.3},"required_completeness_fields":["permit_number"],"freshness_policy":"unobserved"}`), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := ReadConfidenceProfile(path)
	if err != nil || p.Version != "v2" || len(p.RequiredFields) != 1 {
		t.Fatalf("profile: %+v, %v", p, err)
	}
	if _, err = ReadConfidenceProfile(path + "-missing"); err == nil {
		t.Fatal("expected missing file error")
	}
}

func TestQualityJSONAndErrorClassification(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/score" || r.Method != "POST" {
			t.Error("unexpected request")
		}
		if r.URL.Query().Get("fail") != "" {
			http.Error(w, "invalid", 422)
			return
		}
		fmt.Fprint(w, `{"score":82}`)
	}))
	defer server.Close()
	var result struct {
		Score int `json:"score"`
	}
	if err := qualityJSON(context.Background(), server.Client(), server.URL, "/v1/score", map[string]any{}, &result); err != nil || result.Score != 82 {
		t.Fatalf("score %v: %v", result, err)
	}
	upstream := fmt.Errorf("discovery: %w", &connectors.ProviderError{Kind: connectors.Unavailable, Message: "offline"})
	if errorClass(upstream) != "upstream_unavailable" {
		t.Fatal(errorClass(upstream))
	}
	if errorClass(context.Canceled) != "ingestion_error" || errorClass(errors.New("database")) != "ingestion_error" {
		t.Fatal("local failures must remain local")
	}
	if err := qualityJSON(context.Background(), server.Client(), server.URL, "/v1/score?fail=1", nil, nil); err == nil {
		t.Fatal("expected service error")
	}
}
