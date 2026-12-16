package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var reportIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var reportNames = map[string]bool{
	"municipality-reliability": true, "weekly-source-health": true, "data-quality-assessment": true,
	"field-completeness": true, "schema-evolution": true, "confidence-distribution": true,
	"duplicate-resolution": true, "ingestion-performance": true, "current-quality-snapshot": true,
}
var reportFormats = map[string]string{
	"html": "text/html; charset=utf-8", "pdf": "application/pdf", "csv": "text/csv; charset=utf-8", "parquet": "application/vnd.apache.parquet", "json": "application/json",
}

type reportArtifact struct {
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}
type reportManifest struct {
	SnapshotID         string                    `json:"snapshotId"`
	GeneratedAt        string                    `json:"generatedAt"`
	MethodologyVersion string                    `json:"methodologyVersion"`
	Period             json.RawMessage           `json:"period"`
	Reports            []string                  `json:"reports"`
	Formats            []string                  `json:"formats"`
	Artifacts          map[string]reportArtifact `json:"artifacts"`
}

func reportsRoot() string {
	if root := os.Getenv("PERMITSIGNAL_REPORTS_DIR"); root != "" {
		return root
	}
	return filepath.Join("..", "..", "data", "reports")
}

func readReportManifest(root, id string) (reportManifest, error) {
	var m reportManifest
	dir := filepath.Join(root, id)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return m, os.ErrNotExist
	}
	file := filepath.Join(dir, "manifest.json")
	info, err = os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return m, os.ErrNotExist
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return m, err
	}
	if err = json.Unmarshal(data, &m); err != nil || m.SnapshotID != id {
		return m, os.ErrInvalid
	}
	return m, nil
}

func (s *server) reportSnapshots(w http.ResponseWriter, r *http.Request) {
	root := reportsRoot()
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		writeJSON(w, 200, map[string]any{"items": []any{}})
		return
	}
	if err != nil {
		writeError(w, 503, "report snapshots unavailable")
		return
	}
	items := []reportManifest{}
	for _, entry := range entries {
		if !entry.IsDir() || !reportIDPattern.MatchString(entry.Name()) {
			continue
		}
		m, err := readReportManifest(root, entry.Name())
		if err != nil {
			continue
		}
		m.Artifacts = nil
		items = append(items, m)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].GeneratedAt > items[j].GeneratedAt })
	writeJSON(w, 200, map[string]any{"items": items})
}

func (s *server) createReport(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var request struct {
		Report string `json:"report"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil && err != io.EOF {
		writeError(w, 400, "invalid report request")
		return
	}
	if request.Report == "" {
		request.Report = "current-quality-snapshot"
	}
	if request.Report != "current-quality-snapshot" {
		writeError(w, 400, "unsupported report type")
		return
	}
	recorder := httptest.NewRecorder()
	s.qualityReport(recorder, r)
	if recorder.Code != http.StatusOK {
		writeError(w, recorder.Code, "quality snapshot unavailable")
		return
	}
	content := recorder.Body.Bytes()
	var idBytes [16]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		writeError(w, 500, "report identifier unavailable")
		return
	}
	idHex := hex.EncodeToString(idBytes[:])
	id := fmt.Sprintf("%s-%s-%s-%s-%s", idHex[:8], idHex[8:12], idHex[12:16], idHex[16:20], idHex[20:])
	now := time.Now().UTC()
	filename := request.Report + ".json"
	sum := sha256.Sum256(content)
	manifest := reportManifest{SnapshotID: id, GeneratedAt: now.Format(time.RFC3339Nano),
		MethodologyVersion: "current-quality-snapshot", Period: json.RawMessage(`{"kind":"current"}`),
		Reports: []string{request.Report}, Formats: []string{"json"},
		Artifacts: map[string]reportArtifact{filename: {SHA256: hex.EncodeToString(sum[:]), Bytes: int64(len(content))}}}
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		writeError(w, 500, "report manifest unavailable")
		return
	}
	root := reportsRoot()
	if err = os.MkdirAll(root, 0750); err != nil {
		writeError(w, 503, "report storage unavailable")
		return
	}
	staging, err := os.MkdirTemp(root, ".report-")
	if err != nil {
		writeError(w, 503, "report storage unavailable")
		return
	}
	defer os.RemoveAll(staging)
	if err = os.WriteFile(filepath.Join(staging, filename), content, 0640); err == nil {
		err = os.WriteFile(filepath.Join(staging, "manifest.json"), manifestBytes, 0640)
	}
	final := filepath.Join(root, id)
	if err == nil {
		err = os.Rename(staging, final)
	}
	if err != nil {
		writeError(w, 503, "report storage unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	details, _ := json.Marshal(map[string]any{"snapshotId": id, "report": request.Report, "format": "json"})
	if _, err = s.db.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details) VALUES($1,'report.generated','report',$2,$3)`, principalFromRequest(r).Username, id, details); err != nil {
		_ = os.RemoveAll(final)
		writeError(w, 503, "report audit unavailable")
		return
	}
	w.Header().Set("Location", "/v1/reports/snapshots/"+id+"/current-quality-snapshot/json")
	writeJSON(w, 201, map[string]any{"snapshotId": id, "report": request.Report, "format": "json", "generatedAt": now})
}

func (s *server) downloadReport(w http.ResponseWriter, r *http.Request) {
	id, name, format := r.PathValue("snapshotID"), r.PathValue("report"), r.PathValue("format")
	contentType, valid := reportFormats[format]
	if !reportIDPattern.MatchString(id) || !reportNames[name] || !valid {
		writeError(w, 404, "report not found")
		return
	}
	root := reportsRoot()
	m, err := readReportManifest(root, id)
	if err != nil {
		writeError(w, 404, "report not found")
		return
	}
	filename := name + "." + format
	artifact, ok := m.Artifacts[filename]
	if !ok {
		writeError(w, 404, "report not found")
		return
	}
	path := filepath.Join(root, id, filename)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != artifact.Bytes {
		writeError(w, 503, "report artifact unavailable")
		return
	}
	file, err := os.Open(path)
	if err != nil {
		writeError(w, 503, "report artifact unavailable")
		return
	}
	defer file.Close()
	hash := sha256.New()
	if _, err = io.Copy(hash, file); err != nil || !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), artifact.SHA256) {
		writeError(w, 503, "report artifact integrity check failed")
		return
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		writeError(w, 503, "report artifact unavailable")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, filename, info.ModTime(), file)
}
