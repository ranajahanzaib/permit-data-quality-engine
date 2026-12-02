package main

import (
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPasswordDerivationMatchesPBKDF2SHA256(t *testing.T) {
	want, _ := hex.DecodeString("120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b")
	if got := derivePassword("password", []byte("salt"), 1); !equalBytes(got, want) {
		t.Fatalf("PBKDF2 output %x, want %x", got, want)
	}
}

func TestRoleAuthorizationMatrix(t *testing.T) {
	cases := []struct {
		role         role
		method, path string
		want         bool
	}{
		{roleReadOnlyAnalyst, http.MethodGet, "/v1/runs", true},
		{roleReadOnlyAnalyst, http.MethodPost, "/v1/runs/abc/replay", false},
		{roleDataEngineer, http.MethodPost, "/v1/sources/a/sync", true},
		{roleDataEngineer, http.MethodPost, "/v1/duplicates/discover", true},
		{roleDataEngineer, http.MethodPatch, "/v1/duplicates/1", false},
		{roleDataEngineer, http.MethodPatch, "/v1/incidents/3", false},
		{roleQualityReviewer, http.MethodPatch, "/v1/incidents/3", true},
		{roleQualityReviewer, http.MethodPatch, "/v1/duplicates/1", true},
		{roleQualityReviewer, http.MethodPost, "/v1/duplicates/discover", false},
		{roleQualityReviewer, http.MethodPut, "/v1/sources/a/schedule", false},
		{roleAdministrator, http.MethodDelete, "/v1/anything", true},
	}
	for _, item := range cases {
		if got := roleMayAccess(item.role, item.method, item.path); got != item.want {
			t.Errorf("%s %s %s got %t want %t", item.role, item.method, item.path, got, item.want)
		}
	}
}

func TestAuthMiddlewareRejectsMissingSessionBeforeHandler(t *testing.T) {
	called := false
	handler := (&server{}).authMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/runs", nil))
	if response.Code != http.StatusUnauthorized || called {
		t.Fatalf("status=%d handlerCalled=%t", response.Code, called)
	}
}

func TestMutationOriginAllowsConfiguredWebOriginAndRejectsExternalOrigin(t *testing.T) {
	s := &server{allowedOrigins: []string{"https://permitsignal.example"}}
	for _, test := range []struct {
		origin string
		want   bool
	}{{"https://permitsignal.example", true}, {"http://localhost:3007", true}, {"https://attacker.example", false}, {"http://localhost.evil.example:3007", false}, {"", false}} {
		r := httptest.NewRequest(http.MethodPost, "/v1/sources/x/sync", nil)
		r.Header.Set("Origin", test.origin)
		if got := s.validMutationOrigin(r); got != test.want {
			t.Errorf("origin %q got %t want %t", test.origin, got, test.want)
		}
	}
}

func equalBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var different byte
	for i := range a {
		different |= a[i] ^ b[i]
	}
	return different == 0
}

func TestParseLimitIsBounded(t *testing.T) {
	if n, err := parseLimit(""); err != nil || n != 50 {
		t.Fatalf("default: got %d, %v", n, err)
	}
	for _, value := range []string{"0", "101", "-1", "many"} {
		if _, err := parseLimit(value); err == nil {
			t.Errorf("accepted invalid limit %q", value)
		}
	}
	if n, err := parseLimit("100"); err != nil || n != 100 {
		t.Fatalf("maximum: got %d, %v", n, err)
	}
}
func TestCursorRoundTripAndRejectMalformed(t *testing.T) {
	want := permitCursor{SourceID: "chicago-building-permits", RecordID: "source/record-22"}
	encoded, err := encodeCursor(want)
	if err != nil {
		t.Fatal(err)
	}
	var got permitCursor
	if err = decodeCursor(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("got %#v, want %#v", got, want)
	}
	if err = decodeCursor("***", &got); err == nil {
		t.Fatal("malformed cursor was accepted")
	}
}

func TestSearchIsTrimmedAndBounded(t *testing.T) {
	if got, err := parseSearch("  chicago  "); err != nil || got != "chicago" {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := parseSearch(string(make([]byte, 101))); err == nil {
		t.Fatal("accepted oversized search")
	}
}

func TestMetricsExposeObservedRequestCounter(t *testing.T) {
	requestCount.Store(12)
	response := httptest.NewRecorder()
	metrics(response, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(response.Body.String(), "permitsignal_api_requests_total 12") {
		t.Fatalf("unexpected metrics body: %s", response.Body.String())
	}
}

func TestSyncOptionsHaveBoundedDefaults(t *testing.T) {
	got, err := normalizeSyncRequest(syncRequest{})
	if err != nil || got != (syncRequest{MaxPages: 1, PageSize: 100, Mode: "snapshot"}) {
		t.Fatalf("defaults: got %#v, %v", got, err)
	}
	got, err = normalizeSyncRequest(syncRequest{MaxPages: 10000, PageSize: 1000})
	if err != nil || got.MaxPages != 10000 || got.PageSize != 1000 {
		t.Fatalf("bounds: got %#v, %v", got, err)
	}
	if _, err = normalizeSyncRequest(syncRequest{MaxPages: 10001, PageSize: 100}); err == nil {
		t.Fatal("accepted oversized page count")
	}
	if _, err = normalizeSyncRequest(syncRequest{MaxPages: 1, PageSize: 1001}); err == nil {
		t.Fatal("accepted oversized page size")
	}
}

func TestSyncModesValidateBackfillAndKeepCheckpointIdentity(t *testing.T) {
	got, err := normalizeSyncRequest(syncRequest{Mode: "full_refresh", MaxPages: 2, PageSize: 50})
	if err != nil || got.Mode != "full_refresh" {
		t.Fatalf("full refresh rejected: %#v %v", got, err)
	}
	generated, err := normalizeSyncRequest(syncRequest{Mode: "backfill", StartCursor: "0"})
	if err != nil {
		t.Fatalf("valid backfill rejected: %v", err)
	}
	generatedAgain, err := normalizeSyncRequest(syncRequest{Mode: "backfill", StartCursor: "0"})
	if err != nil || generated.BackfillKey != generatedAgain.BackfillKey {
		t.Fatalf("omitted backfill key is not idempotent: %q != %q (%v)", generated.BackfillKey, generatedAgain.BackfillKey, err)
	}
	got, err = normalizeSyncRequest(syncRequest{Mode: "backfill", StartCursor: "100", BackfillKey: "historic-2020"})
	if err != nil || got.BackfillKey != "historic-2020" {
		t.Fatalf("backfill stream key changed: %#v %v", got, err)
	}
	for _, request := range []syncRequest{{Mode: "unknown"}, {Mode: "backfill"}, {Mode: "snapshot", StartCursor: "10"}, {Mode: "backfill", StartCursor: "1", BackfillKey: "bad/key"}} {
		if _, err = normalizeSyncRequest(request); err == nil {
			t.Errorf("accepted invalid sync request %#v", request)
		}
	}
}

func TestReplayRejectsMalformedRunIdentifierBeforeDatabaseAccess(t *testing.T) {
	request := httptest.NewRequest("POST", "/v1/runs/not-a-run/replay", strings.NewReader(`{"maxPages":2}`))
	request.SetPathValue("runID", "not-a-run")
	response := httptest.NewRecorder()
	(&server{}).enqueueReplay(response, request)
	if response.Code != 400 {
		t.Fatalf("got status %d, want 400: %s", response.Code, response.Body.String())
	}
}

func TestIncidentStatusTransitionsAreExplicit(t *testing.T) {
	for _, transition := range [][2]string{{"open", "open"}, {"open", "acknowledged"}, {"acknowledged", "open"}, {"acknowledged", "resolved"}, {"resolved", "open"}} {
		if !validIncidentTransition(transition[0], transition[1]) {
			t.Errorf("rejected valid transition %s -> %s", transition[0], transition[1])
		}
	}
	for _, transition := range [][2]string{{"open", "resolved"}, {"resolved", "acknowledged"}, {"unknown", "open"}} {
		if validIncidentTransition(transition[0], transition[1]) {
			t.Errorf("accepted invalid transition %s -> %s", transition[0], transition[1])
		}
	}
}

func TestScheduleOptionsAreBounded(t *testing.T) {
	got, err := normalizeScheduleRequest(scheduleRequest{Enabled: true})
	if err != nil || got.IntervalSeconds != 86400 || got.MaxPages != 1 || got.PageSize != 100 {
		t.Fatalf("unexpected schedule defaults: %#v, %v", got, err)
	}
	got, err = normalizeScheduleRequest(scheduleRequest{Enabled: true, IntervalSeconds: 2592000, MaxPages: 10000, PageSize: 1000})
	if err != nil || got.IntervalSeconds != 2592000 || got.MaxPages != 10000 || got.PageSize != 1000 {
		t.Fatalf("unexpected schedule maximums: %#v, %v", got, err)
	}
	for _, request := range []scheduleRequest{{IntervalSeconds: 59}, {IntervalSeconds: 2592001}, {MaxPages: 10001}, {PageSize: 1001}} {
		if _, err = normalizeScheduleRequest(request); err == nil {
			t.Errorf("accepted invalid schedule options: %#v", request)
		}
	}
}
