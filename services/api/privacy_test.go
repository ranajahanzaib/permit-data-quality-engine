package main

import (
	"encoding/json"
	"testing"
)

func TestJobSummaryOmitsPrivateErrorsAndCursors(t *testing.T) {
	message := "private upstream response"
	job := jobSummary{ErrorMessage: &message, Options: json.RawMessage(`{"maxPages":2,"startCursor":"private cursor","backfillKey":"private key","pageSize":100}`)}
	data, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err = json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	if result["errorMessage"] != nil {
		t.Fatal("error message exposed")
	}
	options := result["options"].(map[string]any)
	if len(options) != 2 || options["maxPages"] != float64(2) {
		t.Fatalf("unexpected options: %v", options)
	}
}

func TestPrivacyPolicyWriteRequiresAdministrator(t *testing.T) {
	for _, r := range []role{roleDataEngineer, roleQualityReviewer, roleReadOnlyAnalyst} {
		if roleMayAccess(r, "PUT", "/v1/privacy/policy") {
			t.Fatalf("%s can change privacy policy", r)
		}
	}
	if !roleMayAccess(roleAdministrator, "PUT", "/v1/privacy/policy") {
		t.Fatal("administrator cannot change privacy policy")
	}
}
