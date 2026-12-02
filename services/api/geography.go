package main

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const geographicPointLimit = 5000

type mapBounds struct{ West, South, East, North float64 }
type geographicCoverage struct {
	SourceID                      string   `json:"sourceId"`
	Municipality                  string   `json:"municipality"`
	RecordCount                   int64    `json:"recordCount"`
	GeocodedCount                 int64    `json:"geocodedCount"`
	MissingCoordinateCount        int64    `json:"missingCoordinateCount"`
	PartialCoordinateCount        int64    `json:"partialCoordinateCount"`
	InvalidCoordinateCount        int64    `json:"invalidCoordinateCount"`
	LowConfidenceGeocodedCount    int64    `json:"lowConfidenceGeocodedCount"`
	SpatialValidationFailureCount int64    `json:"spatialValidationFailureCount"`
	AverageConfidence             *float64 `json:"averageConfidence"`
}
type geographicSummary struct {
	RecordCount                   int64    `json:"recordCount"`
	GeocodedCount                 int64    `json:"geocodedCount"`
	MissingCoordinateCount        int64    `json:"missingCoordinateCount"`
	PartialCoordinateCount        int64    `json:"partialCoordinateCount"`
	InvalidCoordinateCount        int64    `json:"invalidCoordinateCount"`
	LowConfidenceGeocodedCount    int64    `json:"lowConfidenceGeocodedCount"`
	SpatialValidationFailureCount int64    `json:"spatialValidationFailureCount"`
	AverageConfidence             *float64 `json:"averageConfidence"`
}
type geographicPoint struct {
	SourceID       string   `json:"sourceId"`
	Municipality   string   `json:"municipality"`
	Category       *string  `json:"category"`
	Status         *string  `json:"status"`
	IssuanceDate   *string  `json:"issuanceDate"`
	Confidence     *float64 `json:"confidence"`
	ViolationCount int      `json:"violationCount"`
	AggregateCount int64    `json:"aggregateCount,omitempty"`
	Longitude      float64  `json:"longitude"`
	Latitude       float64  `json:"latitude"`
}

func (s *server) geographicCoverage(w http.ResponseWriter, r *http.Request) {
	sourceID := strings.TrimSpace(r.URL.Query().Get("sourceId"))
	if len(sourceID) > 128 {
		writeError(w, 400, "invalid source identifier")
		return
	}
	bounds, err := parseMapBounds(r.URL.Query().Get("bbox"))
	if err != nil {
		writeError(w, 400, "bbox must be west,south,east,north within longitude and latitude ranges")
		return
	}
	zoom := 0.0
	if rawZoom := r.URL.Query().Get("zoom"); rawZoom != "" {
		zoom, err = strconv.ParseFloat(rawZoom, 64)
		if err != nil || math.IsNaN(zoom) || math.IsInf(zoom, 0) || zoom < 0 || zoom > 24 {
			writeError(w, 400, "zoom must be between 0 and 24")
			return
		}
	}
	mapMode := strings.TrimSpace(r.URL.Query().Get("mode"))
	if mapMode == "" {
		mapMode = "record-density"
	}
	switch mapMode {
	case "record-density", "confidence", "category", "validation-failures", "coordinate-quality", "source-coverage":
	default:
		writeError(w, 400, "unsupported map mode")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	var totals geographicSummary
	const stats = `SELECT count(*),count(*) FILTER (WHERE geom IS NOT NULL),count(*) FILTER (WHERE NULLIF(btrim(record #>> '{fields,latitude}'),'') IS NULL OR NULLIF(btrim(record #>> '{fields,longitude}'),'') IS NULL),count(*) FILTER (WHERE (NULLIF(btrim(record #>> '{fields,latitude}'),'') IS NULL) <> (NULLIF(btrim(record #>> '{fields,longitude}'),'') IS NULL)),count(*) FILTER (WHERE geom IS NULL AND NULLIF(btrim(record #>> '{fields,latitude}'),'') IS NOT NULL AND NULLIF(btrim(record #>> '{fields,longitude}'),'') IS NOT NULL),count(*) FILTER (WHERE geom IS NOT NULL AND NULLIF(confidence->>'score','')::double precision < 50),count(*) FILTER (WHERE EXISTS (SELECT 1 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(violations)='array' THEN violations ELSE '[]'::jsonb END) v WHERE v->>'rule_id' LIKE 'geo.%')),avg(NULLIF(confidence->>'score','')::double precision) FROM canonical_permits`
	err = s.db.QueryRow(ctx, stats).Scan(&totals.RecordCount, &totals.GeocodedCount, &totals.MissingCoordinateCount, &totals.PartialCoordinateCount, &totals.InvalidCoordinateCount, &totals.LowConfidenceGeocodedCount, &totals.SpatialValidationFailureCount, &totals.AverageConfidence)
	if err != nil {
		writeError(w, 503, "geographic summary unavailable")
		return
	}
	rows, err := s.db.Query(ctx, `SELECT source_id,municipality_id,count(*),count(*) FILTER (WHERE geom IS NOT NULL),count(*) FILTER (WHERE NULLIF(btrim(record #>> '{fields,latitude}'),'') IS NULL OR NULLIF(btrim(record #>> '{fields,longitude}'),'') IS NULL),count(*) FILTER (WHERE (NULLIF(btrim(record #>> '{fields,latitude}'),'') IS NULL) <> (NULLIF(btrim(record #>> '{fields,longitude}'),'') IS NULL)),count(*) FILTER (WHERE geom IS NULL AND NULLIF(btrim(record #>> '{fields,latitude}'),'') IS NOT NULL AND NULLIF(btrim(record #>> '{fields,longitude}'),'') IS NOT NULL),count(*) FILTER (WHERE geom IS NOT NULL AND NULLIF(confidence->>'score','')::double precision < 50),count(*) FILTER (WHERE EXISTS (SELECT 1 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(violations)='array' THEN violations ELSE '[]'::jsonb END) v WHERE v->>'rule_id' LIKE 'geo.%')),avg(NULLIF(confidence->>'score','')::double precision) FROM canonical_permits GROUP BY source_id,municipality_id ORDER BY municipality_id,source_id`)
	if err != nil {
		writeError(w, 503, "geographic source coverage unavailable")
		return
	}
	coverage := make([]geographicCoverage, 0)
	for rows.Next() {
		var item geographicCoverage
		if err = rows.Scan(&item.SourceID, &item.Municipality, &item.RecordCount, &item.GeocodedCount, &item.MissingCoordinateCount, &item.PartialCoordinateCount, &item.InvalidCoordinateCount, &item.LowConfidenceGeocodedCount, &item.SpatialValidationFailureCount, &item.AverageConfidence); err != nil {
			rows.Close()
			writeError(w, 503, "geographic source coverage unavailable")
			return
		}
		coverage = append(coverage, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		writeError(w, 503, "geographic source coverage unavailable")
		return
	}
	rows.Close()

	filter, args := geographyPointFilter(sourceID, bounds)
	var pointCount int64
	if err = s.db.QueryRow(ctx, `SELECT count(*) FROM canonical_permits WHERE geom IS NOT NULL`+filter, args...).Scan(&pointCount); err != nil {
		writeError(w, 503, "geographic point count unavailable")
		return
	}
	aggregateStep := 0.0
	if zoom <= 4 {
		aggregateStep = 1
	} else if zoom <= 6 {
		aggregateStep = .25
	} else if zoom <= 8 {
		aggregateStep = .05
	} else if zoom <= 10 {
		aggregateStep = .01
	}
	aggregated := aggregateStep > 0
	query := `SELECT source_id,municipality_id,NULLIF(record #>> '{fields,permit_category}',''),NULLIF(record #>> '{fields,original_status}',''),NULLIF(record #>> '{fields,issuance_date}',''),NULLIF(confidence->>'score','')::double precision,CASE WHEN jsonb_typeof(violations)='array' THEN jsonb_array_length(violations) ELSE 0 END,ST_X(geom),ST_Y(geom),0::bigint FROM canonical_permits WHERE geom IS NOT NULL` + filter + ` ORDER BY last_seen_at DESC,source_id,source_record_id LIMIT $` + strconv.Itoa(len(args)+1)
	if aggregated {
		category := `NULL::text`
		if mapMode == "category" {
			category = `mode() WITHIN GROUP (ORDER BY COALESCE(NULLIF(record #>> '{fields,permit_category}',''),'Unclassified'))`
		}
		query = `SELECT source_id,municipality_id,` + category + `,NULL::text,NULL::text,avg(NULLIF(confidence->>'score','')::double precision),sum(CASE WHEN jsonb_typeof(violations)='array' THEN jsonb_array_length(violations) ELSE 0 END)::int,ST_X(ST_Centroid(ST_Collect(geom))),ST_Y(ST_Centroid(ST_Collect(geom))),count(*) FROM canonical_permits WHERE geom IS NOT NULL` + filter + ` GROUP BY source_id,municipality_id,ST_SnapToGrid(geom,$` + strconv.Itoa(len(args)+1) + `) ORDER BY count(*) DESC LIMIT $` + strconv.Itoa(len(args)+2)
		args = append(args, aggregateStep)
	}
	args = append(args, geographicPointLimit+1)
	rows, err = s.db.Query(ctx, query, args...)
	if err != nil {
		writeError(w, 503, "geographic points unavailable")
		return
	}
	points := make([]geographicPoint, 0, geographicPointLimit+1)
	for rows.Next() {
		var item geographicPoint
		if err = rows.Scan(&item.SourceID, &item.Municipality, &item.Category, &item.Status, &item.IssuanceDate, &item.Confidence, &item.ViolationCount, &item.Longitude, &item.Latitude, &item.AggregateCount); err != nil {
			rows.Close()
			writeError(w, 503, "geographic points unavailable")
			return
		}
		points = append(points, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		writeError(w, 503, "geographic points unavailable")
		return
	}
	rows.Close()
	truncated := len(points) > geographicPointLimit
	if truncated {
		points = points[:geographicPointLimit]
	}
	writeJSON(w, 200, map[string]any{
		"observedAt": time.Now().UTC(), "summary": totals, "sources": coverage,
		"points": points, "pointCount": pointCount, "pointsReturned": len(points), "truncated": truncated,
		"aggregated": aggregated, "aggregationStepDegrees": aggregateStep, "aggregationMode": mapMode,
		"jurisdictionAssessment": "not_configured",
		"boundaryNote":           "No reviewed jurisdiction boundary dataset is configured; out-of-jurisdiction status is not assessed.",
	})
}

func geographyPointFilter(sourceID string, bounds *mapBounds) (string, []any) {
	filter := ""
	args := make([]any, 0, 5)
	if sourceID != "" {
		args = append(args, sourceID)
		filter += fmt.Sprintf(" AND source_id=$%d", len(args))
	}
	if bounds != nil {
		args = append(args, bounds.West, bounds.South, bounds.East, bounds.North)
		filter += fmt.Sprintf(" AND geom && ST_MakeEnvelope($%d,$%d,$%d,$%d,4326)", len(args)-3, len(args)-2, len(args)-1, len(args))
	}
	return filter, args
}

func parseMapBounds(raw string) (*mapBounds, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) != 4 {
		return nil, fmt.Errorf("bbox needs four coordinates")
	}
	values := [4]float64{}
	for i, part := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("invalid bbox coordinate")
		}
		values[i] = v
	}
	b := &mapBounds{West: values[0], South: values[1], East: values[2], North: values[3]}
	if b.West < -180 || b.East > 180 || b.South < -90 || b.North > 90 || b.West >= b.East || b.South >= b.North {
		return nil, fmt.Errorf("bbox outside valid ranges")
	}
	return b, nil
}
