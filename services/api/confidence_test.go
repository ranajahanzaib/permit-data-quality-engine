package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestConfidenceHistoryRejectsInvalidParameters(t *testing.T) {
	s := &server{}
	for _, query := range []string{"limit=0", "limit=201", "limit=abc", "from=v1", "to=v2"} {
		r := httptest.NewRequest(http.MethodGet, "/v1/confidence/sources/test?"+query, nil)
		w := httptest.NewRecorder()
		s.sourceReliabilityHistory(w, r)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d", query, w.Code)
		}
	}
}
