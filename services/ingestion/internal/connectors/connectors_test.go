package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestSocrataDiscoveryAndStablePage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/meta":
			fmt.Fprint(w, `{"rowsUpdatedAt":1796140247,"columns":[{"fieldName":"id","dataTypeName":"number"},{"fieldName":"permit_","dataTypeName":"text"}]}`)
		case "/rows":
			if r.URL.Query().Get("$order") != "id" || r.URL.Query().Get("$limit") != "2" {
				t.Errorf("missing stable page query: %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `[{"id":1,"permit_":"P1"},{"id":2,"permit_":"P2"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c, err := New(Source{Provider: "Socrata", Endpoint: server.URL + "/rows", MetadataEndpoint: server.URL + "/meta", IdentityField: "id"})
	if err != nil {
		t.Fatal(err)
	}
	schema, _, err := c.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if schema.IdentityField != "id" || len(schema.Fields) != 2 {
		t.Fatalf("unexpected schema: %+v", schema)
	}
	page, err := c.FetchPage(context.Background(), "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Records) != 2 || page.Complete || page.NextCursor != "2" {
		t.Fatalf("unexpected page: %+v", page)
	}
}

func TestDecodeRawPagePreservesProviderRecordSemantics(t *testing.T) {
	tests := []struct {
		provider, raw string
		want          int
	}{
		{"Socrata", `[{"id":1234567890123456789}]`, 1234567890123456789},
		{"ArcGIS REST", `{"features":[{"attributes":{"OBJECTID":7},"geometry":{"x":-78.6,"y":35.8}}]}`, 7},
		{"CARTO", `{"rows":[{"cartodb_id":9}]}`, 9},
		{"CKAN", `{"success":true,"result":{"records":[{"_id":11}]}}`, 11},
	}
	for _, tt := range tests {
		t.Run(tt.provider, func(t *testing.T) {
			records, err := DecodeRawPage(tt.provider, []byte(tt.raw))
			if err != nil {
				t.Fatal(err)
			}
			if len(records) != 1 {
				t.Fatalf("got %d records", len(records))
			}
			if tt.provider == "ArcGIS REST" {
				if records[0]["__geometry"] == nil {
					t.Fatal("geometry was not preserved")
				}
				return
			}
			value, ok := records[0][map[string]string{"Socrata": "id", "CARTO": "cartodb_id", "CKAN": "_id"}[tt.provider]].(json.Number)
			if !ok {
				t.Fatalf("identity type is %T, want json.Number", records[0])
			}
			got, err := value.Int64()
			if err != nil || got != int64(tt.want) {
				t.Fatalf("got %v, want %d", value, tt.want)
			}
		})
	}
}

func TestDecodeRawPageRejectsMalformedOrUnsupportedPayloads(t *testing.T) {
	for _, tt := range []struct{ provider, raw string }{{"CKAN", `{"success":false,"result":{"records":[]}}`}, {"CARTO", `{"unknown":[]}`}, {"ArcGIS REST", `{"error":{"code":400,"message":"bad query"}}`}, {"Other", `[]`}, {"Socrata", `[] {}`}} {
		if _, err := DecodeRawPage(tt.provider, []byte(tt.raw)); err == nil {
			t.Errorf("accepted %s payload %s", tt.provider, tt.raw)
		}
	}
}

func TestProviderRequestPreservesCancellationCause(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := getJSON(ctx, server.Client(), server.URL)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation cause was lost: %v", err)
	}
	var providerError *ProviderError
	if !errors.As(err, &providerError) || providerError.Kind != Unavailable {
		t.Fatalf("unexpected provider error: %#v", err)
	}
}

func TestSocrataWithoutVerifiedIdentityWarns(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"columns":[]}`) }))
	defer server.Close()
	c, _ := New(Source{Provider: "Socrata", Endpoint: server.URL, MetadataEndpoint: server.URL})
	schema, _, err := c.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(schema.Warnings) == 0 {
		t.Fatal("unverified identity must be surfaced")
	}
}

func TestArcGISExtractsGeometryAndHonorsTransferState(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/layer":
			fmt.Fprint(w, `{"objectIdField":"OBJECTID","fields":[{"name":"OBJECTID","type":"esriFieldTypeOID"}]}`)
		case "/query":
			if r.URL.Query().Get("orderByFields") != "OBJECTID ASC" {
				t.Errorf("missing stable object-ID order")
			}
			fmt.Fprint(w, `{"features":[{"attributes":{"OBJECTID":7,"permitnum":"R7"},"geometry":{"x":-78.6,"y":35.8}}],"exceededTransferLimit":false}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c, _ := New(Source{Provider: "ArcGIS REST", Endpoint: server.URL + "/query", MetadataEndpoint: server.URL + "/layer"})
	schema, _, err := c.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if schema.IdentityField != "OBJECTID" {
		t.Fatalf("identity: %s", schema.IdentityField)
	}
	page, err := c.FetchPage(context.Background(), "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if page.Records[0]["__geometry"] == nil || page.Records[0]["permitnum"] != "R7" {
		t.Fatalf("geometry/attributes were not extracted: %#v", page.Records[0])
	}
}

func TestCARTOUsesReadOnlyKeysetQuery(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		switch {
		case strings.HasPrefix(q, "SELECT * FROM permits LIMIT 0"):
			fmt.Fprint(w, `{"fields":{"cartodb_id":{"type":"number","pgtype":"int8"},"address":{"type":"string","pgtype":"varchar"}},"rows":[]}`)
		case strings.Contains(q, "WHERE cartodb_id > 9 ORDER BY cartodb_id ASC LIMIT 2"):
			fmt.Fprint(w, `{"fields":{},"rows":[{"cartodb_id":10,"address":"A"},{"cartodb_id":11,"address":"B"}]}`)
		default:
			t.Errorf("unexpected CARTO query: %s", q)
			http.Error(w, "bad query", 400)
		}
	}))
	defer server.Close()
	c, _ := New(Source{Provider: "CARTO", DatasetID: "permits", Endpoint: server.URL})
	schema, _, err := c.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if schema.IdentityField != "cartodb_id" || len(schema.Fields) != 2 {
		t.Fatalf("unexpected schema: %+v", schema)
	}
	page, err := c.FetchPage(context.Background(), "9", 2)
	if err != nil {
		t.Fatal(err)
	}
	if page.NextCursor != "11" || len(page.Records) != 2 {
		t.Fatalf("unexpected keyset page: %+v", page)
	}
}

func TestCKANDiscoversDataStoreResourceAndPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/package":
			fmt.Fprint(w, `{"success":true,"result":{"resources":[{"id":"resource-1","datastore_active":true}]}}`)
		case "/action/datastore_search":
			if r.URL.Query().Get("resource_id") != "resource-1" {
				t.Errorf("wrong resource")
			}
			if r.URL.Query().Get("limit") == "1" {
				fmt.Fprint(w, `{"success":true,"result":{"fields":[{"id":"_id","type":"int"},{"id":"PERMIT_NUM","type":"text"}],"records":[],"total":4}}`)
			} else {
				fmt.Fprint(w, `{"success":true,"result":{"records":[{"_id":1,"PERMIT_NUM":"T1"},{"_id":2,"PERMIT_NUM":"T2"}],"total":4}}`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c, _ := New(Source{Provider: "CKAN", DatasetID: "permits", Endpoint: server.URL + "/action", MetadataEndpoint: server.URL + "/package"})
	schema, _, err := c.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if schema.IdentityField != "_id" || len(schema.Fields) != 2 {
		t.Fatalf("unexpected schema: %+v", schema)
	}
	page, err := c.FetchPage(context.Background(), "0", 2)
	if err != nil {
		t.Fatal(err)
	}
	if page.NextCursor != "2" || page.Complete || len(page.Records) != 2 {
		t.Fatalf("unexpected DataStore page: %+v", page)
	}
}

func TestCKANMetadataIncludesStableFieldDefinitions(t *testing.T) {
	raw := []byte(`{"success":true,"result":{"id":"package"}}`)
	a := Schema{Fields: []Field{{Name: "z", Type: "text"}, {Name: "_id", Type: "int"}}}
	b := Schema{Fields: []Field{{Name: "_id", Type: "int"}, {Name: "z", Type: "text"}}}
	_, first, err := ckanSchemaMetadata(a, raw)
	if err != nil {
		t.Fatal(err)
	}
	_, second, err := ckanSchemaMetadata(b, raw)
	if err != nil || string(first) != string(second) {
		t.Fatalf("unstable metadata: %s %s %v", first, second, err)
	}
	b.Fields[1].Type = "number"
	_, changed, err := ckanSchemaMetadata(b, raw)
	if err != nil || string(first) == string(changed) {
		t.Fatalf("field change missing: %s %v", changed, err)
	}
	var decoded struct {
		Fields  []Field         `json:"fields"`
		Package json.RawMessage `json:"package"`
	}
	if err = json.Unmarshal(first, &decoded); err != nil || len(decoded.Fields) != 2 || string(decoded.Package) != string(raw) {
		t.Fatalf("invalid metadata: %s %v", first, err)
	}
}

func TestProviderRedirectsAreRejected(t *testing.T) {
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"columns":[]}`) }))
	defer destination.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, destination.URL, http.StatusFound) }))
	defer redirect.Close()
	c, _ := New(Source{Provider: "Socrata", Endpoint: redirect.URL, MetadataEndpoint: redirect.URL})
	_, _, err := c.Discover(context.Background())
	if err == nil {
		t.Fatal("expected redirect rejection")
	}
}

func TestQueryBuilderPreservesConfiguredParameters(t *testing.T) {
	raw, err := addQuery("https://example.org/path?existing=1", url.Values{"limit": {"10"}})
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	if u.Query().Get("existing") != "1" || u.Query().Get("limit") != "10" {
		t.Fatalf("query lost parameters: %s", raw)
	}
}
