package connectors

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestCKANCSVFallbackPagesAndReplay(t *testing.T) {
	const csvData = "\ufeff\"id\",description\r\n1,\"first\nsecond\"\r\n2,last\r\n3,\r\n"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/package":
			fmt.Fprintf(w, `{"success":true,"result":{"resources":[{"id":"r","datastore_active":false,"format":"CSV","url":"https://%s/data"}]}}`, r.Host)
		case "/data":
			fmt.Fprint(w, csvData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	conn, _ := New(Source{Provider: "CKAN", MetadataEndpoint: server.URL + "/package", CSVResourceURL: server.URL + "/data", CSVIdentityField: "id", RequestsPerSecond: 100})
	c := conn.(*ckan)
	c.client.Transport.(*resilientTransport).base = server.Client().Transport
	defer Close(c)
	schema, _, err := c.Discover(context.Background())
	if err != nil || schema.IdentityField != "id" || len(schema.Fields) != 2 {
		t.Fatalf("schema %+v: %v", schema, err)
	}
	first, err := c.FetchPage(context.Background(), "", 1)
	if err != nil || first.Complete || first.MediaType != "text/csv" || first.Records[0]["description"] != "first\nsecond" {
		t.Fatalf("first %+v: %v", first, err)
	}
	decoded, err := DecodeCSVPage(first.Raw)
	if err != nil || len(decoded) != 1 || decoded[0]["id"] != "1" {
		t.Fatalf("replay %v: %v", decoded, err)
	}
	if !bytes.Contains(first.Raw, []byte("\"first\nsecond\"\r\n")) {
		t.Fatal("source bytes not preserved")
	}
	last, err := c.FetchPage(context.Background(), first.NextCursor, 2)
	if err != nil || !last.Complete || len(last.Records) != 2 {
		t.Fatalf("last %+v: %v", last, err)
	}
	if _, err = c.FetchPage(context.Background(), "2", 1); err == nil {
		t.Fatal("accepted a DataStore cursor")
	}
	if _, err = c.FetchPage(context.Background(), "csv:changed:1", 1); err == nil {
		t.Fatal("accepted changed snapshot")
	}
	name := c.csv.file.Name()
	Close(c)
	if _, err = os.Stat(name); !os.IsNotExist(err) {
		t.Fatal("temporary snapshot not removed")
	}
}

func TestCSVIndexRejectsInvalidResources(t *testing.T) {
	for _, input := range []string{"id,id\n1,2\n", "id,name\n1,A\n1,B\n", "name\nA\n", "id,name\n1\n", "id,name\n1,\xff\n"} {
		file, err := os.CreateTemp(t.TempDir(), "csv")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.WriteString(input); err != nil {
			t.Fatal(err)
		}
		_, _, err = indexCSVFile(file, int64(len(input)), "id", "digest")
		file.Close()
		if err == nil {
			t.Errorf("accepted invalid CSV %q", input)
		}
	}
}

func TestCSVRequiresReviewedHTTPSURL(t *testing.T) {
	c := &ckan{source: Source{CSVResourceURL: "http://example.org/data", CSVIdentityField: "id"}}
	if _, err := c.loadCSV(context.Background(), c.source.CSVResourceURL); err == nil {
		t.Fatal("accepted insecure URL")
	}
	if _, err := c.loadCSV(context.Background(), "https://other.example/data"); err == nil {
		t.Fatal("accepted unreviewed URL")
	}
}
