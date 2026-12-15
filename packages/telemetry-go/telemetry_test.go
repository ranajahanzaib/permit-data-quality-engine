package telemetry

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestHTTPTracePropagationAndBoundedMetrics(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	defer provider.Shutdown(context.Background())
	downstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("traceparent"), "00-12345678901234567890123456789012-") {
			t.Errorf("missing propagated trace: %q", r.Header.Get("traceparent"))
		}
		w.WriteHeader(204)
	}))
	defer downstream.Close()
	client := &http.Client{Transport: otelhttp.NewTransport(http.DefaultTransport), Timeout: time.Second}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /records/{id}", func(w http.ResponseWriter, r *http.Request) {
		req, _ := http.NewRequestWithContext(r.Context(), "GET", downstream.URL, nil)
		response, err := client.Do(req)
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		response.Body.Close()
		w.WriteHeader(204)
	})
	server := httptest.NewServer(Handler(mux, mux))
	defer server.Close()
	req, _ := http.NewRequest("GET", server.URL+"/records/private-id", nil)
	req.Header.Set("traceparent", "00-12345678901234567890123456789012-1234567890123456-01")
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 204 {
		t.Fatal(response.StatusCode)
	}
	spans := exporter.GetSpans()
	if len(spans) != 2 || spans[1].Parent.SpanID().String() != "1234567890123456" {
		t.Fatalf("unexpected spans: %+v", spans)
	}
	recorder := httptest.NewRecorder()
	MetricsHandler().ServeHTTP(recorder, httptest.NewRequest("GET", "/metrics", nil))
	body, _ := io.ReadAll(recorder.Result().Body)
	if !strings.Contains(string(body), `route="/records/{id}"`) || strings.Contains(string(body), "private-id") {
		t.Fatalf("unexpected metrics: %s", body)
	}
}

func TestJobContextSurvivesQueueSerialization(t *testing.T) {
	otel.SetTextMapPropagator(propagation.TraceContext{})
	ctx := JobContext(context.Background(), map[string]string{
		"traceparent": "00-12345678901234567890123456789012-1234567890123456-01",
	})
	data := JobOptions(ctx, map[string]any{"maxPages": 1})
	var options struct {
		MaxPages     int               `json:"maxPages"`
		TraceContext map[string]string `json:"traceContext"`
	}
	if err := json.Unmarshal(data, &options); err != nil {
		t.Fatal(err)
	}
	restored := JobContext(context.Background(), options.TraceContext)
	if options.MaxPages != 1 || TraceID(restored) != "12345678901234567890123456789012" {
		t.Fatalf("invalid restored context: %s", data)
	}
}
