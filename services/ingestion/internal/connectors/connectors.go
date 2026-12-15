package connectors

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const maxResponseBytes = 8 << 20

type Source struct {
	ID                string  `json:"id"`
	Municipality      string  `json:"municipality"`
	Provider          string  `json:"provider"`
	DatasetID         string  `json:"datasetId"`
	Endpoint          string  `json:"endpoint"`
	MetadataEndpoint  string  `json:"metadataEndpoint"`
	IdentityField     string  `json:"identityField"`
	CSVResourceURL    string  `json:"csvResourceUrl"`
	CSVIdentityField  string  `json:"csvIdentityField"`
	RequestsPerSecond float64 `json:"requestsPerSecond"`
}

type Field struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Nullable *bool  `json:"nullable,omitempty"`
}
type Schema struct {
	Provider          string   `json:"provider"`
	Fields            []Field  `json:"fields"`
	IdentityField     string   `json:"identityField,omitempty"`
	ProviderUpdatedAt string   `json:"providerUpdatedAt,omitempty"`
	Capabilities      []string `json:"capabilities"`
	Warnings          []string `json:"warnings,omitempty"`
}
type Record map[string]any
type Page struct {
	Records    []Record `json:"records"`
	NextCursor string   `json:"nextCursor,omitempty"`
	Complete   bool     `json:"complete"`
	Raw        []byte   `json:"-"`
	MediaType  string   `json:"-"`
}

type Connector interface {
	Discover(context.Context) (Schema, []byte, error)
	FetchPage(context.Context, string, int) (Page, error)
}

// DecodeRawPage reconstructs the provider-neutral records represented by an
// immutable connector response. It is intentionally bounded and strict so a
// raw replay cannot silently process a different envelope shape.
func DecodeRawPage(provider string, raw []byte) ([]Record, error) {
	if len(raw) == 0 || len(raw) > maxResponseBytes {
		return nil, fmt.Errorf("raw page must be between 1 byte and %d bytes", maxResponseBytes)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	switch provider {
	case "Socrata":
		var records []Record
		if err := decoder.Decode(&records); err != nil {
			return nil, fmt.Errorf("decode Socrata raw page: %w", err)
		}
		if records == nil {
			return nil, fmt.Errorf("Socrata raw page must be a record array")
		}
		if err := ensureJSONEOF(decoder); err != nil {
			return nil, err
		}
		return records, nil
	case "ArcGIS REST":
		var envelope struct {
			Features []struct {
				Attributes Record         `json:"attributes"`
				Geometry   map[string]any `json:"geometry"`
			} `json:"features"`
			Error *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := decoder.Decode(&envelope); err != nil {
			return nil, fmt.Errorf("decode ArcGIS raw page: %w", err)
		}
		if envelope.Error != nil {
			return nil, fmt.Errorf("ArcGIS raw page contains provider error %d: %s", envelope.Error.Code, envelope.Error.Message)
		}
		if envelope.Features == nil {
			return nil, fmt.Errorf("ArcGIS raw page is missing features")
		}
		if err := ensureJSONEOF(decoder); err != nil {
			return nil, err
		}
		records := make([]Record, 0, len(envelope.Features))
		for i, feature := range envelope.Features {
			if feature.Attributes == nil {
				return nil, fmt.Errorf("ArcGIS feature %d has no attributes", i)
			}
			if feature.Geometry != nil {
				feature.Attributes["__geometry"] = feature.Geometry
			}
			records = append(records, feature.Attributes)
		}
		return records, nil
	case "CARTO":
		var envelope struct {
			Rows []Record `json:"rows"`
		}
		if err := decoder.Decode(&envelope); err != nil {
			return nil, fmt.Errorf("decode CARTO raw page: %w", err)
		}
		if envelope.Rows == nil {
			return nil, fmt.Errorf("CARTO raw page is missing rows")
		}
		if err := ensureJSONEOF(decoder); err != nil {
			return nil, err
		}
		return envelope.Rows, nil
	case "CKAN":
		var envelope struct {
			Success bool `json:"success"`
			Result  *struct {
				Records []Record `json:"records"`
			} `json:"result"`
			Error string `json:"error"`
		}
		if err := decoder.Decode(&envelope); err != nil {
			return nil, fmt.Errorf("decode CKAN raw page: %w", err)
		}
		if !envelope.Success || envelope.Result == nil || envelope.Result.Records == nil {
			return nil, fmt.Errorf("CKAN raw page has no successful records envelope: %s", envelope.Error)
		}
		if err := ensureJSONEOF(decoder); err != nil {
			return nil, err
		}
		return envelope.Result.Records, nil
	default:
		return nil, fmt.Errorf("raw replay is unsupported for provider %q", provider)
	}
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("raw page contains trailing JSON data")
	}
	return nil
}

type ErrorKind string

const (
	Unavailable  ErrorKind = "unavailable"
	UpstreamHTTP ErrorKind = "upstream_http"
	Malformed    ErrorKind = "malformed_response"
	Unsupported  ErrorKind = "unsupported_capability"
	CircuitOpen  ErrorKind = "circuit_open"
)

type ProviderError struct {
	Kind    ErrorKind
	Status  int
	Message string
	Cause   error
}

func (e *ProviderError) Error() string {
	if e.Status > 0 {
		return fmt.Sprintf("%s: HTTP %d: %s", e.Kind, e.Status, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Kind, e.Message)
}
func (e *ProviderError) Unwrap() error { return e.Cause }

func New(source Source) (Connector, error) {
	guard := guardFor(source)
	// Include rate-limit waits between attempts in the overall request budget.
	client := &http.Client{Transport: &resilientTransport{base: http.DefaultTransport, guard: guard, source: source.ID}, Timeout: 15*time.Second + requestAttempts*guard.interval, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return errors.New("provider redirect rejected") }}
	switch source.Provider {
	case "Socrata":
		return &socrata{source: source, client: client}, nil
	case "ArcGIS REST":
		return &arcgis{source: source, client: client}, nil
	case "CARTO":
		return &carto{source: source, client: client}, nil
	case "CKAN":
		return &ckan{source: source, client: client}, nil
	default:
		return nil, &ProviderError{Kind: Unsupported, Message: "provider is not implemented: " + source.Provider}
	}
}

func getJSON(ctx context.Context, client *http.Client, rawURL string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "PermitSignal-ingestion/0.1")
	resp, err := client.Do(req)
	if err != nil {
		var providerErr *ProviderError
		if errors.As(err, &providerErr) {
			return nil, 0, providerErr
		}
		return nil, 0, &ProviderError{Kind: Unavailable, Message: "provider request failed", Cause: err}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, resp.StatusCode, &ProviderError{Kind: Unavailable, Message: "provider response interrupted", Cause: err}
	}
	if len(body) > maxResponseBytes {
		return nil, resp.StatusCode, &ProviderError{Kind: Malformed, Message: "provider response exceeded 8 MiB limit"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, &ProviderError{Kind: UpstreamHTTP, Status: resp.StatusCode, Message: "provider rejected the request"}
	}
	return body, resp.StatusCode, nil
}
func decode(raw []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(target); err != nil {
		return &ProviderError{Kind: Malformed, Message: "invalid JSON response"}
	}
	return nil
}
func addQuery(raw string, values url.Values) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	q := u.Query()
	for k, vs := range values {
		for _, v := range vs {
			q.Add(k, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}
func pageSize(n int) int {
	if n < 1 {
		return 1
	}
	if n > 1000 {
		return 1000
	}
	return n
}
func parseOffset(cursor string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(cursor)
	if err != nil || n < 0 {
		return 0, &ProviderError{Kind: Malformed, Message: "invalid pagination cursor"}
	}
	return n, nil
}
func extractColumnNames(cols []struct {
	FieldName    string `json:"fieldName"`
	DataTypeName string `json:"dataTypeName"`
}) []Field {
	out := make([]Field, 0, len(cols))
	for _, c := range cols {
		if c.FieldName != "" && !strings.HasPrefix(c.FieldName, ":") {
			out = append(out, Field{Name: c.FieldName, Type: c.DataTypeName})
		}
	}
	return out
}

// Socrata SODA adapter. A stable key is ordered when the source registry has verified one.
type socrata struct {
	source Source
	client *http.Client
}

func (c *socrata) Discover(ctx context.Context) (Schema, []byte, error) {
	raw, _, err := getJSON(ctx, c.client, c.source.MetadataEndpoint)
	if err != nil {
		return Schema{}, nil, err
	}
	var meta struct {
		Name          string      `json:"name"`
		RowsUpdatedAt json.Number `json:"rowsUpdatedAt"`
		RowIdentifier any         `json:"rowIdentifier"`
		UniqueKeyID   any         `json:"uniqueKeyId"`
		Columns       []struct {
			FieldName    string `json:"fieldName"`
			DataTypeName string `json:"dataTypeName"`
		} `json:"columns"`
	}
	if err = decode(raw, &meta); err != nil {
		return Schema{}, nil, err
	}
	schema := Schema{Provider: "Socrata", Fields: extractColumnNames(meta.Columns), Capabilities: []string{"metadata discovery", "SoQL pagination"}}
	if meta.RowsUpdatedAt != "" {
		schema.ProviderUpdatedAt = meta.RowsUpdatedAt.String()
	}
	if c.source.IdentityField != "" && !strings.Contains(strings.ToLower(c.source.IdentityField), "verify") {
		schema.IdentityField = c.source.IdentityField
		schema.Capabilities = append(schema.Capabilities, "configured identity ordering")
	} else {
		schema.Warnings = append(schema.Warnings, "source identity has not been verified; offset pagination can be unstable during source updates")
	}
	return schema, raw, nil
}
func (c *socrata) FetchPage(ctx context.Context, cursor string, limit int) (Page, error) {
	offset, err := parseOffset(cursor)
	if err != nil {
		return Page{}, err
	}
	values := url.Values{"$limit": {strconv.Itoa(pageSize(limit))}, "$offset": {strconv.Itoa(offset)}}
	if c.source.IdentityField != "" && !strings.Contains(strings.ToLower(c.source.IdentityField), "verify") {
		values.Set("$order", c.source.IdentityField)
	}
	requestURL, err := addQuery(c.source.Endpoint, values)
	if err != nil {
		return Page{}, err
	}
	raw, _, err := getJSON(ctx, c.client, requestURL)
	if err != nil {
		return Page{}, err
	}
	var records []Record
	if err = decode(raw, &records); err != nil {
		return Page{}, err
	}
	next := offset + len(records)
	return Page{Records: records, Raw: raw, NextCursor: strconv.Itoa(next), Complete: len(records) < pageSize(limit)}, nil
}

// ArcGIS REST adapter uses the advertised object ID ordering and transfer-aware offset pagination.
type arcgis struct {
	source        Source
	client        *http.Client
	objectIDField string
	fields        []Field
}

func (c *arcgis) Discover(ctx context.Context) (Schema, []byte, error) {
	raw, _, err := getJSON(ctx, c.client, c.source.MetadataEndpoint)
	if err != nil {
		return Schema{}, nil, err
	}
	var meta struct {
		ObjectIDField string `json:"objectIdField"`
		Fields        []struct {
			Name     string `json:"name"`
			Type     string `json:"type"`
			Nullable *bool  `json:"nullable"`
		} `json:"fields"`
		AdvancedQueryCapabilities struct {
			SupportsPagination bool `json:"supportsPagination"`
		} `json:"advancedQueryCapabilities"`
		EditingInfo struct {
			DataLastEditDate int64 `json:"dataLastEditDate"`
		} `json:"editingInfo"`
	}
	if err = decode(raw, &meta); err != nil {
		return Schema{}, nil, err
	}
	c.objectIDField = meta.ObjectIDField
	for _, f := range meta.Fields {
		c.fields = append(c.fields, Field{Name: f.Name, Type: f.Type, Nullable: f.Nullable})
	}
	schema := Schema{Provider: "ArcGIS REST", Fields: c.fields, IdentityField: c.objectIDField, Capabilities: []string{"layer metadata", "object ID ordering", "geometry extraction"}}
	if meta.AdvancedQueryCapabilities.SupportsPagination {
		schema.Capabilities = append(schema.Capabilities, "offset pagination advertised")
	}
	if c.objectIDField == "" {
		schema.Warnings = append(schema.Warnings, "layer does not advertise an object ID field")
	}
	if meta.EditingInfo.DataLastEditDate > 0 {
		schema.ProviderUpdatedAt = time.UnixMilli(meta.EditingInfo.DataLastEditDate).UTC().Format(time.RFC3339)
	}
	return schema, raw, nil
}
func (c *arcgis) FetchPage(ctx context.Context, cursor string, limit int) (Page, error) {
	if c.objectIDField == "" {
		return Page{}, &ProviderError{Kind: Unsupported, Message: "ArcGIS layer has no discovered object ID field"}
	}
	offset, err := parseOffset(cursor)
	if err != nil {
		return Page{}, err
	}
	values := url.Values{"where": {"1=1"}, "outFields": {"*"}, "returnGeometry": {"true"}, "resultOffset": {strconv.Itoa(offset)}, "resultRecordCount": {strconv.Itoa(pageSize(limit))}, "orderByFields": {c.objectIDField + " ASC"}, "f": {"json"}}
	requestURL, err := addQuery(c.source.Endpoint, values)
	if err != nil {
		return Page{}, err
	}
	raw, _, err := getJSON(ctx, c.client, requestURL)
	if err != nil {
		return Page{}, err
	}
	var result struct {
		Features []struct {
			Attributes map[string]any `json:"attributes"`
			Geometry   map[string]any `json:"geometry"`
		} `json:"features"`
		Exceeded bool `json:"exceededTransferLimit"`
		Error    *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err = decode(raw, &result); err != nil {
		return Page{}, err
	}
	if result.Error != nil {
		return Page{}, &ProviderError{Kind: UpstreamHTTP, Status: result.Error.Code, Message: result.Error.Message}
	}
	records := make([]Record, 0, len(result.Features))
	for _, feature := range result.Features {
		record := Record(feature.Attributes)
		if feature.Geometry != nil {
			record["__geometry"] = feature.Geometry
		}
		records = append(records, record)
	}
	next := offset + len(records)
	complete := len(records) < pageSize(limit) && !result.Exceeded
	return Page{Records: records, Raw: raw, NextCursor: strconv.Itoa(next), Complete: complete}, nil
}

// CARTO is intentionally fixed to a validated table name and read-only SELECT requests.
type carto struct {
	source Source
	client *http.Client
	fields []Field
	table  string
}

var sqlIdentifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (c *carto) Discover(ctx context.Context) (Schema, []byte, error) {
	if !sqlIdentifier.MatchString(c.source.DatasetID) {
		return Schema{}, nil, &ProviderError{Kind: Unsupported, Message: "CARTO table identifier is not a safe SQL identifier"}
	}
	c.table = c.source.DatasetID
	requestURL, err := addQuery(c.source.Endpoint, url.Values{"q": {"SELECT * FROM " + c.table + " LIMIT 0"}, "format": {"JSON"}})
	if err != nil {
		return Schema{}, nil, err
	}
	raw, _, err := getJSON(ctx, c.client, requestURL)
	if err != nil {
		return Schema{}, nil, err
	}
	var result struct {
		Fields map[string]struct {
			Type   string `json:"type"`
			PGType string `json:"pgtype"`
		} `json:"fields"`
	}
	if err = decode(raw, &result); err != nil {
		return Schema{}, nil, err
	}
	for name, typ := range result.Fields {
		c.fields = append(c.fields, Field{Name: name, Type: typ.PGType})
	}
	schema := Schema{Provider: "CARTO", Fields: c.fields, IdentityField: "cartodb_id", Capabilities: []string{"read-only SQL", "schema discovery", "keyset pagination"}}
	return schema, raw, nil
}
func (c *carto) FetchPage(ctx context.Context, cursor string, limit int) (Page, error) {
	if c.table == "" {
		return Page{}, &ProviderError{Kind: Unsupported, Message: "discover CARTO schema before fetching records"}
	}
	id := int64(0)
	if cursor != "" {
		n, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || n < 0 {
			return Page{}, &ProviderError{Kind: Malformed, Message: "invalid CARTO cursor"}
		}
		id = n
	}
	query := fmt.Sprintf("SELECT * FROM %s WHERE cartodb_id > %d ORDER BY cartodb_id ASC LIMIT %d", c.table, id, pageSize(limit))
	requestURL, err := addQuery(c.source.Endpoint, url.Values{"q": {query}, "format": {"JSON"}})
	if err != nil {
		return Page{}, err
	}
	raw, _, err := getJSON(ctx, c.client, requestURL)
	if err != nil {
		return Page{}, err
	}
	var result struct {
		Rows []Record `json:"rows"`
	}
	if err = decode(raw, &result); err != nil {
		return Page{}, err
	}
	maxID := id
	for _, row := range result.Rows {
		value, ok := row["cartodb_id"]
		if !ok {
			return Page{}, &ProviderError{Kind: Malformed, Message: "CARTO row did not contain cartodb_id"}
		}
		var n int64
		switch v := value.(type) {
		case json.Number:
			var parseErr error
			n, parseErr = v.Int64()
			if parseErr != nil {
				return Page{}, &ProviderError{Kind: Malformed, Message: "CARTO cartodb_id was not an integer"}
			}
		case string:
			var parseErr error
			n, parseErr = strconv.ParseInt(v, 10, 64)
			if parseErr != nil {
				return Page{}, &ProviderError{Kind: Malformed, Message: "CARTO cartodb_id was not an integer"}
			}
		default:
			return Page{}, &ProviderError{Kind: Malformed, Message: "CARTO cartodb_id had an unsupported type"}
		}
		if n > maxID {
			maxID = n
		}
	}
	next := strconv.FormatInt(maxID, 10)
	return Page{Records: result.Rows, Raw: raw, NextCursor: next, Complete: len(result.Rows) < pageSize(limit)}, nil
}

// CKAN resolves the package's active DataStore resource before paging records.
type ckan struct {
	source     Source
	client     *http.Client
	resourceID string
	fields     []Field
	csv        *csvFileSnapshot
}

func (c *ckan) Discover(ctx context.Context) (Schema, []byte, error) {
	raw, _, err := getJSON(ctx, c.client, c.source.MetadataEndpoint)
	if err != nil {
		return Schema{}, nil, err
	}
	var pkg struct {
		Success bool `json:"success"`
		Result  struct {
			Resources []struct {
				ID        string `json:"id"`
				Name      string `json:"name"`
				Datastore bool   `json:"datastore_active"`
				Format    string `json:"format"`
				URL       string `json:"url"`
			} `json:"resources"`
		} `json:"result"`
	}
	if err = decode(raw, &pkg); err != nil {
		return Schema{}, nil, err
	}
	if !pkg.Success {
		return Schema{}, nil, &ProviderError{Kind: Malformed, Message: "CKAN package_show returned success=false"}
	}
	c.resourceID = ""
	c.Close()
	c.fields = nil
	var csvURL string
	for _, resource := range pkg.Result.Resources {
		if strings.EqualFold(resource.Format, "csv") && resource.URL == c.source.CSVResourceURL {
			csvURL = resource.URL
		}
		if resource.Datastore {
			if c.resourceID == "" {
				c.resourceID = resource.ID
			}
		}
	}
	schema := Schema{Provider: "CKAN", Capabilities: []string{"package discovery", "resource discovery"}}
	fallback := func() (Schema, []byte, error) {
		if csvURL == "" {
			schema.Warnings = append(schema.Warnings, "no reviewed CSV fallback resource is configured")
			return schema, raw, nil
		}
		csvSchema, csvErr := c.loadCSV(ctx, csvURL)
		if csvErr != nil {
			return Schema{}, nil, csvErr
		}
		return ckanSchemaMetadata(csvSchema, raw)
	}
	if c.resourceID == "" {
		return fallback()
	}
	endpoint := strings.TrimRight(c.source.Endpoint, "/") + "/datastore_search"
	requestURL, err := addQuery(endpoint, url.Values{"resource_id": {c.resourceID}, "limit": {"1"}})
	if err != nil {
		return Schema{}, nil, err
	}
	sample, sampleStatus, err := getJSON(ctx, c.client, requestURL)
	if err != nil {
		if csvURL != "" && ctx.Err() == nil {
			return fallback()
		}
		return Schema{}, nil, err
	}
	var result struct {
		Success bool `json:"success"`
		Result  struct {
			Fields []struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			} `json:"fields"`
		} `json:"result"`
	}
	if err = decode(sample, &result); err != nil {
		if csvURL != "" {
			return fallback()
		}
		return Schema{}, nil, err
	}
	if !result.Success {
		if csvURL != "" {
			return fallback()
		}
		return Schema{}, nil, &ProviderError{Kind: Malformed, Message: "CKAN datastore_search returned success=false"}
	}
	for _, field := range result.Result.Fields {
		c.fields = append(c.fields, Field{Name: field.ID, Type: field.Type})
	}
	hasIdentity := false
	for _, field := range c.fields {
		if field.Name == "_id" {
			hasIdentity = true
		}
	}
	if !hasIdentity {
		if csvURL != "" {
			return fallback()
		}
		return Schema{}, nil, &ProviderError{Kind: Unsupported, Message: "CKAN DataStore has no _id field"}
	}
	schema.Fields = c.fields
	schema.IdentityField = "_id"
	schema.Capabilities = append(schema.Capabilities, "DataStore pagination")
	_ = sampleStatus
	return ckanSchemaMetadata(schema, raw)
}

// Include the discovered fields in the fingerprint so DataStore and CSV schema changes are retained.
func ckanSchemaMetadata(schema Schema, raw []byte) (Schema, []byte, error) {
	fields := append([]Field(nil), schema.Fields...)
	sort.Slice(fields, func(i, j int) bool { return fields[i].Name < fields[j].Name })
	metadata, err := json.Marshal(struct {
		Package json.RawMessage `json:"package"`
		Fields  []Field         `json:"fields"`
	}{json.RawMessage(raw), fields})
	return schema, metadata, err
}
func (c *ckan) FetchPage(ctx context.Context, cursor string, limit int) (Page, error) {
	if c.csv != nil {
		return c.csv.page(cursor, limit)
	}
	if c.resourceID == "" {
		return Page{}, &ProviderError{Kind: Unsupported, Message: "CKAN package has no usable DataStore or configured CSV resource"}
	}
	offset, err := parseOffset(cursor)
	if err != nil {
		return Page{}, err
	}
	endpoint := strings.TrimRight(c.source.Endpoint, "/") + "/datastore_search"
	requestURL, err := addQuery(endpoint, url.Values{"resource_id": {c.resourceID}, "limit": {strconv.Itoa(pageSize(limit))}, "offset": {strconv.Itoa(offset)}})
	if err != nil {
		return Page{}, err
	}
	raw, _, err := getJSON(ctx, c.client, requestURL)
	if err != nil {
		return Page{}, err
	}
	var result struct {
		Success bool `json:"success"`
		Result  struct {
			Records []Record `json:"records"`
			Total   int      `json:"total"`
		} `json:"result"`
	}
	if err = decode(raw, &result); err != nil {
		return Page{}, err
	}
	if !result.Success {
		return Page{}, &ProviderError{Kind: Malformed, Message: "CKAN datastore_search returned success=false"}
	}
	next := offset + len(result.Result.Records)
	return Page{Records: result.Result.Records, Raw: raw, NextCursor: strconv.Itoa(next), Complete: next >= result.Result.Total || len(result.Result.Records) < pageSize(limit)}, nil
}
