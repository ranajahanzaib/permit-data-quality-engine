package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var sourceIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,127}$`)

type sourceRecord struct {
	sourceConfiguration
	Enabled bool `json:"enabled"`
}

type sourceConfiguration struct {
	ID                string          `json:"id"`
	Municipality      string          `json:"municipality"`
	Provider          string          `json:"provider"`
	DatasetID         string          `json:"datasetId"`
	Endpoint          string          `json:"endpoint"`
	MetadataEndpoint  string          `json:"metadataEndpoint"`
	IdentityField     string          `json:"identityField"`
	CSVResourceURL    string          `json:"csvResourceUrl,omitempty"`
	CSVIdentityField  string          `json:"csvIdentityField,omitempty"`
	Mapping           json.RawMessage `json:"mapping,omitempty"`
	RequestsPerSecond float64         `json:"requestsPerSecond,omitempty"`
}

type sourceRequest struct {
	sourceConfiguration
	Enabled *bool `json:"enabled,omitempty"`
}

type sourcePatch struct {
	Municipality      *string         `json:"municipality,omitempty"`
	Provider          *string         `json:"provider,omitempty"`
	DatasetID         *string         `json:"datasetId,omitempty"`
	Endpoint          *string         `json:"endpoint,omitempty"`
	MetadataEndpoint  *string         `json:"metadataEndpoint,omitempty"`
	IdentityField     *string         `json:"identityField,omitempty"`
	CSVResourceURL    *string         `json:"csvResourceUrl,omitempty"`
	CSVIdentityField  *string         `json:"csvIdentityField,omitempty"`
	Mapping           json.RawMessage `json:"mapping,omitempty"`
	RequestsPerSecond *float64        `json:"requestsPerSecond,omitempty"`
	Enabled           *bool           `json:"enabled,omitempty"`
}

func (s *server) listSources(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	rows, err := s.db.Query(ctx, `SELECT id,municipality,provider,dataset_id,endpoint,metadata_endpoint,configuration,enabled FROM sources ORDER BY id`)
	if err != nil {
		writeError(w, 503, "source registry unavailable")
		return
	}
	defer rows.Close()
	items := make([]sourceRecord, 0)
	for rows.Next() {
		item, scanErr := scanSource(rows)
		if scanErr != nil {
			writeError(w, 503, "source registry unavailable")
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		writeError(w, 503, "source registry unavailable")
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

type sourceScanner interface{ Scan(...any) error }

func scanSource(row sourceScanner) (sourceRecord, error) {
	var item sourceRecord
	var raw []byte
	err := row.Scan(&item.ID, &item.Municipality, &item.Provider, &item.DatasetID, &item.Endpoint, &item.MetadataEndpoint, &raw, &item.Enabled)
	if err != nil {
		return item, err
	}
	if len(raw) > 0 && string(raw) != "{}" && string(raw) != "null" {
		if err = json.Unmarshal(raw, &item.sourceConfiguration); err != nil {
			return item, err
		}
	}
	return item, nil
}

func (s *server) getSource(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	item, err := scanSource(s.db.QueryRow(ctx, `SELECT id,municipality,provider,dataset_id,endpoint,metadata_endpoint,configuration,enabled FROM sources WHERE id=$1`, r.PathValue("sourceID")))
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 404, "source not found")
		return
	}
	if err != nil {
		writeError(w, 503, "source registry unavailable")
		return
	}
	writeJSON(w, 200, item)
}

func (s *server) createSource(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request sourceRequest
	if err := decoder.Decode(&request); err != nil {
		writeError(w, 400, "invalid source configuration")
		return
	}
	enabled := true
	if request.Enabled != nil {
		enabled = *request.Enabled
	}
	item := sourceRecord{sourceConfiguration: request.sourceConfiguration, Enabled: enabled}
	if len(item.Mapping) == 0 || string(item.Mapping) == "null" {
		writeError(w, 400, "a field mapping is required for new sources")
		return
	}
	if err := validateSource(item.sourceConfiguration); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	raw, _ := json.Marshal(item.sourceConfiguration)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "source registry unavailable")
		return
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO sources(id,municipality,provider,dataset_id,endpoint,metadata_endpoint,configuration,enabled)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, item.ID, item.Municipality, item.Provider, item.DatasetID, item.Endpoint, item.MetadataEndpoint, raw, item.Enabled)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			writeError(w, 409, "source already exists")
		} else {
			writeError(w, 503, "source registry unavailable")
		}
		return
	}
	if err = auditSourceMutation(ctx, tx, principalFromRequest(r).Username, "source.created", item.ID); err != nil {
		writeError(w, 503, "source audit unavailable")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		writeError(w, 503, "source registry unavailable")
		return
	}
	writeJSON(w, 201, item)
}

func (s *server) updateSource(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("sourceID")
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var patch sourcePatch
	if err := decoder.Decode(&patch); err != nil {
		writeError(w, 400, "invalid source configuration")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		writeError(w, 503, "source registry unavailable")
		return
	}
	defer tx.Rollback(ctx)
	item, err := scanSource(tx.QueryRow(ctx, `SELECT id,municipality,provider,dataset_id,endpoint,metadata_endpoint,configuration,enabled FROM sources WHERE id=$1 FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, 404, "source not found")
		return
	}
	if err != nil {
		writeError(w, 503, "source registry unavailable")
		return
	}
	applySourcePatch(&item, patch)
	if err = validateSource(item.sourceConfiguration); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	raw, _ := json.Marshal(item.sourceConfiguration)
	_, err = tx.Exec(ctx, `UPDATE sources SET municipality=$2,provider=$3,dataset_id=$4,endpoint=$5,metadata_endpoint=$6,configuration=$7,enabled=$8 WHERE id=$1`,
		id, item.Municipality, item.Provider, item.DatasetID, item.Endpoint, item.MetadataEndpoint, raw, item.Enabled)
	if err != nil {
		writeError(w, 503, "source registry unavailable")
		return
	}
	if err = auditSourceMutation(ctx, tx, principalFromRequest(r).Username, "source.updated", id); err != nil {
		writeError(w, 503, "source audit unavailable")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		writeError(w, 503, "source registry unavailable")
		return
	}
	writeJSON(w, 200, item)
}

func applySourcePatch(item *sourceRecord, patch sourcePatch) {
	if patch.Municipality != nil {
		item.Municipality = *patch.Municipality
	}
	if patch.Provider != nil {
		item.Provider = *patch.Provider
	}
	if patch.DatasetID != nil {
		item.DatasetID = *patch.DatasetID
	}
	if patch.Endpoint != nil {
		item.Endpoint = *patch.Endpoint
	}
	if patch.MetadataEndpoint != nil {
		item.MetadataEndpoint = *patch.MetadataEndpoint
	}
	if patch.IdentityField != nil {
		item.IdentityField = *patch.IdentityField
	}
	if patch.CSVResourceURL != nil {
		item.CSVResourceURL = *patch.CSVResourceURL
	}
	if patch.CSVIdentityField != nil {
		item.CSVIdentityField = *patch.CSVIdentityField
	}
	if patch.Mapping != nil {
		item.Mapping = patch.Mapping
	}
	if patch.RequestsPerSecond != nil {
		item.RequestsPerSecond = *patch.RequestsPerSecond
	}
	if patch.Enabled != nil {
		item.Enabled = *patch.Enabled
	}
}

func validateSource(source sourceConfiguration) error {
	if !sourceIDPattern.MatchString(source.ID) || strings.TrimSpace(source.Municipality) == "" ||
		strings.TrimSpace(source.Provider) == "" || strings.TrimSpace(source.DatasetID) == "" ||
		strings.TrimSpace(source.IdentityField) == "" {
		return errors.New("source identity, municipality, provider, dataset and record identity are required")
	}
	for name, raw := range map[string]string{"endpoint": source.Endpoint, "metadataEndpoint": source.MetadataEndpoint} {
		u, err := url.ParseRequestURI(raw)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
			return fmt.Errorf("%s must be an HTTP or HTTPS URL without credentials", name)
		}
	}
	if (source.CSVResourceURL == "") != (source.CSVIdentityField == "") ||
		(source.CSVResourceURL != "" && source.Provider != "CKAN") {
		return errors.New("CSV fallback requires a CKAN source, resource URL and identity field")
	}
	if len(source.Mapping) > 0 {
		var mapping struct {
			Version string `json:"version"`
			Fields  []struct {
				Source   string `json:"source"`
				Target   string `json:"target"`
				Operator string `json:"operator"`
			} `json:"fields"`
		}
		if json.Unmarshal(source.Mapping, &mapping) != nil || mapping.Version == "" || len(mapping.Fields) == 0 || len(mapping.Fields) > 100 {
			return errors.New("mapping requires a version and between 1 and 100 fields")
		}
		seen := map[string]bool{}
		targets := map[string]bool{}
		for _, target := range strings.Fields("permit_number parent_permit_number original_permit_type permit_category original_status standardized_status work_description building_use construction_activity application_date issuance_date expiration_date completion_date source_modified_at original_address normalized_address street_number street_name unit municipality administrative_region postal_code country parcel_identifier latitude longitude declared_valuation currency permit_fee valuation_type") {
			targets[target] = true
		}
		operators := map[string]bool{"copy": true, "trim": true, "normalize_whitespace": true, "uppercase": true, "date_only": true, "decimal_string": true, "currency_usd": true, "currency_cad": true}
		for _, f := range mapping.Fields {
			if strings.TrimSpace(f.Source) == "" || !targets[f.Target] || seen[f.Target] || !operators[f.Operator] {
				return errors.New("invalid or duplicate mapping field")
			}
			seen[f.Target] = true
		}
	}
	switch source.Provider {
	case "Socrata", "ArcGIS REST", "CARTO", "CKAN":
	default:
		return errors.New("provider must be Socrata, ArcGIS REST, CARTO or CKAN")
	}
	if source.RequestsPerSecond < 0 || source.RequestsPerSecond > 100 ||
		(source.RequestsPerSecond > 0 && source.RequestsPerSecond < 0.01) {
		return errors.New("requestsPerSecond must be zero or between 0.01 and 100")
	}
	return nil
}

func auditSourceMutation(ctx context.Context, tx pgx.Tx, actor, action, id string) error {
	_, err := tx.Exec(ctx, `INSERT INTO audit_events(actor,action,target_type,target_id,details) VALUES($1,$2,'source',$3,'{}'::jsonb)`, actor, action, id)
	return err
}
