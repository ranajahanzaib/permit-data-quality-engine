package pipeline

import (
	"encoding/json"
	"testing"
)

func TestPartialCheckpointsResumeAndSuccessfulSnapshotsRestart(t *testing.T) {
	for _, state := range []string{"partial", "failed", "running", "cancelled"} {
		if !shouldResumeCheckpoint(state) {
			t.Errorf("state %q should resume", state)
		}
	}
	for _, state := range []string{"succeeded", ""} {
		if shouldResumeCheckpoint(state) {
			t.Errorf("state %q should start a fresh snapshot", state)
		}
	}
}

func TestSyncModesUseIndependentCheckpointStreams(t *testing.T) {
	mode, key, initial, err := syncCheckpoint(Config{})
	if err != nil || mode != "snapshot" || key != "snapshot" || initial != "" {
		t.Fatalf("snapshot checkpoint: %q %q %q %v", mode, key, initial, err)
	}
	mode, key, initial, err = syncCheckpoint(Config{SyncMode: "full_refresh"})
	if err != nil || mode != "full_refresh" || key != "full_refresh" || initial != "" {
		t.Fatalf("full-refresh checkpoint: %q %q %q %v", mode, key, initial, err)
	}
	mode, key, initial, err = syncCheckpoint(Config{SyncMode: "backfill", BackfillKey: "historical-1", StartCursor: "500"})
	if err != nil || mode != "backfill" || key != "backfill:historical-1" || initial != "500" {
		t.Fatalf("backfill checkpoint: %q %q %q %v", mode, key, initial, err)
	}
	if _, _, _, err = syncCheckpoint(Config{SyncMode: "backfill", BackfillKey: "invalid/key", StartCursor: "0"}); err == nil {
		t.Fatal("unsafe backfill key accepted")
	}
}

func TestCanonicalRecordIsStoredWithoutDroppingLineage(t *testing.T) {
	var response canonicalResponse
	if err := json.Unmarshal([]byte(`{"record":{"source_record_id":"row-7","field_lineage":{"permit_number":{"source_field":"permit","mapping_version":"1"}},"fields":{"permit_number":"A-7"}},"violations":[],"confidence":{"score":0.8}}`), &response); err != nil {
		t.Fatal(err)
	}
	var identity canonicalIdentity
	if err := json.Unmarshal(response.Record, &identity); err != nil {
		t.Fatal(err)
	}
	if identity.SourceRecordID != "row-7" {
		t.Fatalf("identity lost: %#v", identity)
	}
	var stored map[string]any
	if err := json.Unmarshal(response.Record, &stored); err != nil {
		t.Fatal(err)
	}
	if _, ok := stored["field_lineage"]; !ok {
		t.Fatal("field lineage was dropped from the stored canonical JSON")
	}
}
