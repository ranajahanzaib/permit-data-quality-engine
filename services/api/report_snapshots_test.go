package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestReportSnapshotDownloadChecksIntegrity(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PERMITSIGNAL_REPORTS_DIR", root)
	const id = "123e4567-e89b-12d3-a456-426614174000"
	dir := filepath.Join(root, id)
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	content := []byte("<html>report</html>")
	sum := sha256.Sum256(content)
	manifest := reportManifest{SnapshotID: id, GeneratedAt: "2026-01-01T00:00:00Z", Reports: []string{"municipality-reliability"}, Formats: []string{"html"},
		Artifacts: map[string]reportArtifact{"municipality-reliability.html": {SHA256: hex.EncodeToString(sum[:]), Bytes: int64(len(content))}}}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{"manifest.json": data, "municipality-reliability.html": content} {
		if err = os.WriteFile(filepath.Join(dir, name), body, 0644); err != nil {
			t.Fatal(err)
		}
	}
	request := func(name, format string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/", nil)
		r.SetPathValue("snapshotID", id)
		r.SetPathValue("report", name)
		r.SetPathValue("format", format)
		w := httptest.NewRecorder()
		(&server{}).downloadReport(w, r)
		return w
	}
	if w := request("municipality-reliability", "html"); w.Code != 200 || w.Body.String() != string(content) {
		t.Fatalf("download %d %s", w.Code, w.Body.String())
	}
	if w := request("../snapshot", "html"); w.Code != 404 {
		t.Fatalf("traversal status %d", w.Code)
	}
	if err = os.WriteFile(filepath.Join(dir, "municipality-reliability.html"), []byte("<html>tampered!!!</html>"), 0644); err != nil {
		t.Fatal(err)
	}
	if w := request("municipality-reliability", "html"); w.Code != 503 {
		t.Fatalf("tamper status %d", w.Code)
	}
	w := httptest.NewRecorder()
	(&server{}).reportSnapshots(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 {
		t.Fatalf("list status %d", w.Code)
	}
}
