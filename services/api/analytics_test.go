package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAnalyticalQueryProxy(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/analytics/query/record_versions" || r.URL.Query().Get("source") != "city" || r.URL.Query().Get("limit") != "2" {
			t.Errorf("unexpected upstream request %s", r.URL.String())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"items":[],"nextOffset":null}`))
	}))
	defer upstream.Close()
	t.Setenv("ANALYTICS_URL", upstream.URL)
	request := func(dataset, params string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/v1/analytics/query/"+dataset+params, nil)
		r.SetPathValue("dataset", dataset)
		w := httptest.NewRecorder()
		(&server{}).analyticalQuery(w, r)
		return w
	}
	if w := request("record_versions", "?source=city&limit=2"); w.Code != 200 || w.Body.String() != `{"items":[],"nextOffset":null}` || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("proxy response %d %s", w.Code, w.Body.String())
	}
	for _, params := range []string{"?limit=0", "?limit=501", "?offset=-1", "?offset=1000001", "?snapshot=../bad", "?sql=select", "?limit=1&limit=2"} {
		if w := request("record_versions", params); w.Code != 400 {
			t.Errorf("%s returned %d", params, w.Code)
		}
	}
	if w := request("unknown", ""); w.Code != 404 {
		t.Errorf("unknown dataset returned %d", w.Code)
	}
}

func TestAnalyticalServiceUnavailable(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("invalid response"))
	}))
	defer upstream.Close()
	t.Setenv("ANALYTICS_URL", upstream.URL)
	w := httptest.NewRecorder()
	(&server{}).analyticalSnapshots(w, httptest.NewRequest("GET", "/v1/analytics/snapshots", nil))
	if w.Code != 503 {
		t.Fatalf("invalid upstream response returned %d", w.Code)
	}
}
