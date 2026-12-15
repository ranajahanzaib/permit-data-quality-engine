package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var reportIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var reportNames = map[string]bool{
	"municipality-reliability": true, "weekly-source-health": true, "data-quality-assessment": true,
	"field-completeness": true, "schema-evolution": true, "confidence-distribution": true,
	"duplicate-resolution": true, "ingestion-performance": true,
}
var reportFormats = map[string]string{
	"html": "text/html; charset=utf-8", "pdf": "application/pdf", "csv": "text/csv; charset=utf-8", "parquet": "application/vnd.apache.parquet",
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
