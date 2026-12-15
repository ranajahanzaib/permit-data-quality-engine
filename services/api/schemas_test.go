package main

import (
	"encoding/json"
	"testing"
)

func TestParseSnapshotFieldsByProvider(t *testing.T) {
	tests := []struct {
		provider, body string
		count          int
		name, typ      string
	}{{"Socrata", `{"columns":[{"fieldName":"permit_","dataTypeName":"text"}]}`, 1, "permit_", "text"}, {"ArcGIS REST", `{"fields":[{"name":"OBJECTID","type":"esriFieldTypeOID","nullable":false}]}`, 1, "OBJECTID", "esriFieldTypeOID"}, {"CARTO", `{"fields":{"permit_id":{"pgtype":"text"}}}`, 1, "permit_id", "text"}, {"CKAN", `{"resources":[{"id":"x"}]}`, 0, "", ""}}
	for _, tt := range tests {
		t.Run(tt.provider, func(t *testing.T) {
			fields := parseSnapshotFields(tt.provider, []byte(tt.body))
			if len(fields) != tt.count {
				t.Fatalf("got %d fields, want %d", len(fields), tt.count)
			}
			if tt.count > 0 && (fields[0].Name != tt.name || fields[0].Type != tt.typ) {
				t.Fatalf("got %#v", fields[0])
			}
		})
	}
}

func TestParseCKANFieldMetadata(t *testing.T) {
	fields := parseSnapshotFields("CKAN", []byte(`{"fields":[{"name":"_id","type":"int"}]}`))
	if len(fields) != 1 || fields[0].Name != "_id" || fields[0].Type != "int" {
		t.Fatalf("unexpected fields: %+v", fields)
	}
}

func TestParseMapBoundsValidatesOrderAndCoordinateRanges(t *testing.T) {
	bounds, err := parseMapBounds("-123,37,-121,39")
	if err != nil || bounds == nil || bounds.West != -123 || bounds.North != 39 {
		t.Fatalf("bounds=%#v err=%v", bounds, err)
	}
	for _, raw := range []string{"1,2,3", "181,0,182,1", "0,-91,1,-90", "2,0,1,1", "0,1,1,1", "NaN,0,1,1", "Inf,0,1,1"} {
		if _, err := parseMapBounds(raw); err == nil {
			t.Errorf("accepted invalid bounds %q", raw)
		}
	}
	if _, err = parseMapBounds(""); err != nil {
		t.Fatalf("empty bounds should be omitted: %v", err)
	}
}

func TestGeographyPointFilterUsesBoundedParameters(t *testing.T) {
	bounds := &mapBounds{West: -123, South: 37, East: -121, North: 39}
	filter, args := geographyPointFilter("raleigh", bounds)
	if filter != " AND source_id=$1 AND geom && ST_MakeEnvelope($2,$3,$4,$5,4326)" || len(args) != 5 {
		t.Fatalf("filter=%q args=%#v", filter, args)
	}
	if filter, args = geographyPointFilter("", nil); filter != "" || len(args) != 0 {
		t.Fatalf("unexpected unfiltered query: %q %#v", filter, args)
	}
}

func TestSchemaFieldDiffAndRisk(t *testing.T) {
	no := false
	yes := true
	before := []schemaField{{Name: "a", Type: "text", Nullable: &yes}, {Name: "b", Type: "integer", Nullable: &no}}
	after := []schemaField{{Name: "a", Type: "number", Nullable: &no}, {Name: "c", Type: "text"}}
	changes := diffSchemaFields(before, after)
	if len(changes) != 4 {
		t.Fatalf("got changes %#v", changes)
	}
	if got := schemaRisk(changes); got != "breaking" {
		t.Fatalf("risk=%s", got)
	}
	encoded, err := json.Marshal(changes)
	if err != nil || len(encoded) == 0 {
		t.Fatalf("marshal changes: %s %v", encoded, err)
	}
}

func TestSchemaRiskClassifiesAdditiveAndUnchanged(t *testing.T) {
	yes := true
	if got := schemaRisk([]schemaChange{{Kind: "added", After: &schemaField{Name: "extra", Nullable: &yes}}}); got != "additive" {
		t.Fatalf("got %s", got)
	}
	no := false
	if got := schemaRisk([]schemaChange{{Kind: "added", After: &schemaField{Name: "extra", Nullable: &no}}}); got != "potentially_breaking" {
		t.Fatalf("got %s", got)
	}
	if got := schemaRisk(nil); got != "none" {
		t.Fatalf("got %s", got)
	}
}
