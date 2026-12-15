package main

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"
)

type schemaField struct {
	Name     string `json:"name"`
	Type     string `json:"type,omitempty"`
	Nullable *bool  `json:"nullable,omitempty"`
}
type schemaSnapshot struct {
	ID           int64         `json:"id"`
	SourceID     string        `json:"sourceId"`
	Municipality string        `json:"municipality"`
	Provider     string        `json:"provider"`
	RunID        *string       `json:"runId"`
	ObservedAt   time.Time     `json:"observedAt"`
	SHA256       string        `json:"sha256"`
	Fields       []schemaField `json:"fields"`
	FieldDetail  bool          `json:"fieldDetailAvailable"`
}
type schemaChange struct {
	Name   string       `json:"name"`
	Kind   string       `json:"kind"`
	Before *schemaField `json:"before,omitempty"`
	After  *schemaField `json:"after,omitempty"`
}

func (s *server) schemaSnapshots(w http.ResponseWriter, r *http.Request) {
	if sourceID := r.URL.Query().Get("sourceId"); len(sourceID) > 128 {
		writeError(w, 400, "invalid source identifier")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT ss.id,ss.source_id,s.municipality,s.provider,ss.run_id::text,ss.observed_at,ss.schema_sha256,ss.schema FROM schema_snapshots ss JOIN sources s ON s.id=ss.source_id WHERE ($1='' OR ss.source_id=$1) ORDER BY ss.observed_at DESC,ss.id DESC LIMIT 200`, r.URL.Query().Get("sourceId"))
	if err != nil {
		writeError(w, 503, "schema history could not be loaded")
		return
	}
	defer rows.Close()
	items := make([]schemaSnapshot, 0)
	for rows.Next() {
		var item schemaSnapshot
		var raw []byte
		if err = rows.Scan(&item.ID, &item.SourceID, &item.Municipality, &item.Provider, &item.RunID, &item.ObservedAt, &item.SHA256, &raw); err != nil {
			writeError(w, 503, "schema history could not be loaded")
			return
		}
		item.Fields = parseSnapshotFields(item.Provider, raw)
		item.FieldDetail = len(item.Fields) > 0
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		writeError(w, 503, "schema history could not be loaded")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items, "maxItems": 200, "observedAt": time.Now().UTC()})
}

func (s *server) schemaDiff(w http.ResponseWriter, r *http.Request) {
	sourceID := r.PathValue("sourceID")
	if sourceID == "" || len(sourceID) > 128 {
		writeError(w, 400, "invalid source identifier")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT ss.id,ss.source_id,s.municipality,s.provider,ss.run_id::text,ss.observed_at,ss.schema_sha256,ss.schema FROM schema_snapshots ss JOIN sources s ON s.id=ss.source_id WHERE ss.source_id=$1 ORDER BY ss.observed_at DESC,ss.id DESC LIMIT 2`, sourceID)
	if err != nil {
		writeError(w, 503, "schema comparison could not be loaded")
		return
	}
	defer rows.Close()
	items := make([]schemaSnapshot, 0, 2)
	for rows.Next() {
		var item schemaSnapshot
		var raw []byte
		if err = rows.Scan(&item.ID, &item.SourceID, &item.Municipality, &item.Provider, &item.RunID, &item.ObservedAt, &item.SHA256, &raw); err != nil {
			writeError(w, 503, "schema comparison could not be loaded")
			return
		}
		item.Fields = parseSnapshotFields(item.Provider, raw)
		item.FieldDetail = len(item.Fields) > 0
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		writeError(w, 503, "schema comparison could not be loaded")
		return
	}
	if len(items) == 0 {
		writeError(w, 404, "no stored schema snapshots for source")
		return
	}
	result := map[string]any{"sourceId": sourceID, "latest": items[0], "previous": nil, "changes": []schemaChange{}, "risk": "no_baseline", "comparisonAvailable": false}
	if len(items) == 2 {
		result["previous"] = items[1]
		if items[0].FieldDetail && items[1].FieldDetail {
			changes := diffSchemaFields(items[1].Fields, items[0].Fields)
			result["changes"] = changes
			result["comparisonAvailable"] = true
			result["risk"] = schemaRisk(changes)
		} else {
			result["risk"] = "field_detail_unavailable"
		}
	}
	writeJSON(w, 200, result)
}

func parseSnapshotFields(provider string, raw []byte) []schemaField {
	var root map[string]any
	if json.Unmarshal(raw, &root) != nil {
		return nil
	}
	fields := make([]schemaField, 0)
	add := func(name, typ string, nullable *bool) {
		name = strings.TrimSpace(name)
		if name != "" {
			fields = append(fields, schemaField{Name: name, Type: typ, Nullable: nullable})
		}
	}
	switch provider {
	case "Socrata":
		if cols, ok := root["columns"].([]any); ok {
			for _, v := range cols {
				c, _ := v.(map[string]any)
				add(asString(c["fieldName"]), asString(c["dataTypeName"]), nil)
			}
		}
	case "ArcGIS REST", "CKAN":
		if fs, ok := root["fields"].([]any); ok {
			for _, v := range fs {
				f, _ := v.(map[string]any)
				add(asString(f["name"]), asString(f["type"]), asBoolPtr(f["nullable"]))
			}
		}
	case "CARTO":
		if fs, ok := root["fields"].(map[string]any); ok {
			for name, v := range fs {
				f, _ := v.(map[string]any)
				typ := asString(f["pgtype"])
				if typ == "" {
					typ = asString(f["type"])
				}
				add(name, typ, nil)
			}
		}
	}
	sort.Slice(fields, func(i, j int) bool { return fields[i].Name < fields[j].Name })
	return fields
}
func asString(v any) string { s, _ := v.(string); return s }
func asBoolPtr(v any) *bool {
	b, ok := v.(bool)
	if !ok {
		return nil
	}
	return &b
}
func diffSchemaFields(before, after []schemaField) []schemaChange {
	left := map[string]schemaField{}
	right := map[string]schemaField{}
	for _, f := range before {
		left[f.Name] = f
	}
	for _, f := range after {
		right[f.Name] = f
	}
	names := map[string]bool{}
	for n := range left {
		names[n] = true
	}
	for n := range right {
		names[n] = true
	}
	ordered := make([]string, 0, len(names))
	for n := range names {
		ordered = append(ordered, n)
	}
	sort.Strings(ordered)
	changes := make([]schemaChange, 0)
	for _, n := range ordered {
		a, aok := left[n]
		b, bok := right[n]
		switch {
		case !aok:
			cp := b
			changes = append(changes, schemaChange{Name: n, Kind: "added", After: &cp})
		case !bok:
			cp := a
			changes = append(changes, schemaChange{Name: n, Kind: "removed", Before: &cp})
		default:
			if a.Type != b.Type {
				aa, bb := a, b
				changes = append(changes, schemaChange{Name: n, Kind: "type_changed", Before: &aa, After: &bb})
			}
			if a.Nullable != nil && b.Nullable != nil && *a.Nullable != *b.Nullable {
				aa, bb := a, b
				changes = append(changes, schemaChange{Name: n, Kind: "nullability_changed", Before: &aa, After: &bb})
			}
		}
	}
	return changes
}
func schemaRisk(changes []schemaChange) string {
	risk := "none"
	for _, c := range changes {
		if c.Kind == "removed" || c.Kind == "type_changed" {
			return "breaking"
		}
		if c.Kind == "nullability_changed" && c.After != nil && c.After.Nullable != nil && !*c.After.Nullable {
			return "potentially_breaking"
		}
		if c.Kind == "added" && c.After != nil && (c.After.Nullable == nil || !*c.After.Nullable) {
			risk = "potentially_breaking"
		} else if c.Kind == "added" || c.Kind == "nullability_changed" {
			if risk == "none" {
				risk = "additive"
			}
		}
	}
	return risk
}
