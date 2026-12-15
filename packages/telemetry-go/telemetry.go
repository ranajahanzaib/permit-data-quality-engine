// Package telemetry supplies shared tracing and bounded Prometheus instruments.
package telemetry

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/felixge/httpsnoop"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

var (
	requests         = promauto.NewHistogramVec(prometheus.HistogramOpts{Name: "permitsignal_http_request_seconds", Help: "HTTP request duration.", Buckets: prometheus.DefBuckets}, []string{"method", "route", "status"})
	attempts         = promauto.NewCounterVec(prometheus.CounterOpts{Name: "permitsignal_ingestion_attempts_total", Help: "Ingestion runs by outcome."}, []string{"source", "outcome"})
	stageDuration    = promauto.NewHistogramVec(prometheus.HistogramOpts{Name: "permitsignal_ingestion_stage_seconds", Help: "Pipeline stage duration.", Buckets: prometheus.ExponentialBuckets(0.001, 4, 10)}, []string{"stage", "outcome"})
	processed        = promauto.NewCounterVec(prometheus.CounterOpts{Name: "permitsignal_ingestion_records_total", Help: "Processed records."}, []string{"source"})
	quarantined      = promauto.NewCounterVec(prometheus.CounterOpts{Name: "permitsignal_quarantined_records_total", Help: "Quarantined records."}, []string{"source", "reason"})
	upstreamErrors   = promauto.NewCounterVec(prometheus.CounterOpts{Name: "permitsignal_upstream_errors_total", Help: "Provider request failures."}, []string{"source", "kind"})
	queue            = promauto.NewGaugeVec(prometheus.GaugeOpts{Name: "permitsignal_queue_jobs", Help: "Current jobs by state."}, []string{"state"})
	storage          = promauto.NewGauge(prometheus.GaugeOpts{Name: "permitsignal_raw_storage_bytes", Help: "Bytes of retained raw artifacts recorded in the database."})
	databaseStorage  = promauto.NewGauge(prometheus.GaugeOpts{Name: "permitsignal_database_storage_bytes", Help: "PostgreSQL database size in bytes."})
	storedRuns       = promauto.NewGaugeVec(prometheus.GaugeOpts{Name: "permitsignal_ingestion_runs_stored", Help: "Persisted ingestion runs by source and state."}, []string{"source", "state"})
	storedRecords    = promauto.NewGaugeVec(prometheus.GaugeOpts{Name: "permitsignal_ingestion_records_stored", Help: "Total records processed across persisted runs."}, []string{"source"})
	storedQuarantine = promauto.NewGaugeVec(prometheus.GaugeOpts{Name: "permitsignal_quarantined_records_stored", Help: "Total quarantined records across persisted runs."}, []string{"source"})
)

// Init enables OTLP export when an endpoint is configured and propagates W3C trace context.
func Init(ctx context.Context, service string) (func(context.Context) error, error) {
	otel.SetTextMapPropagator(propagation.TraceContext{})
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" && os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT") == "" {
		return func(context.Context) error { return nil }, nil
	}
	exporter, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, err
	}
	provider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", service))))
	otel.SetTracerProvider(provider)
	http.DefaultTransport = otelhttp.NewTransport(http.DefaultTransport)
	return provider.Shutdown, nil
}

func Start(ctx context.Context, name string) (context.Context, trace.Span) {
	return otel.Tracer("permitsignal").Start(ctx, name)
}

// JobOptions carries only W3C trace context across the durable job queue.
func JobOptions(ctx context.Context, options any) []byte {
	data, err := json.Marshal(options)
	if err != nil {
		return nil
	}
	var object map[string]any
	if json.Unmarshal(data, &object) != nil {
		return nil
	}
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	if len(carrier) > 0 {
		object["traceContext"] = carrier
	}
	data, _ = json.Marshal(object)
	return data
}
func JobContext(ctx context.Context, carrier map[string]string) context.Context {
	return otel.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier(carrier))
}
func Source(span trace.Span, source string) {
	span.SetAttributes(attribute.String("permitsignal.source.id", source))
}
func TraceID(ctx context.Context) string {
	id := trace.SpanContextFromContext(ctx).TraceID()
	if !id.IsValid() {
		return ""
	}
	return id.String()
}
func End(span trace.Span, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "operation failed")
	}
	span.End()
}
func ServeMetrics(bind string) (func(context.Context) error, error) {
	listener, err := net.Listen("tcp", bind)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("/metrics", MetricsHandler())
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	return server.Shutdown, nil
}

func Handler(next http.Handler, routes *http.ServeMux) http.Handler {
	measured := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		_, route := routes.Handler(r)
		if route == "" {
			route = "unmatched"
		}
		if _, path, ok := strings.Cut(route, " "); ok {
			route = path
		}
		span := trace.SpanFromContext(r.Context())
		span.SetName(r.Method + " " + route)
		span.SetAttributes(attribute.String("http.route", route))
		m := httpsnoop.CaptureMetrics(next, w, r)
		if route != "/metrics" {
			requests.WithLabelValues(r.Method, route, strconv.Itoa(m.Code)).Observe(time.Since(start).Seconds())
		}
	})
	return otelhttp.NewHandler(measured, "HTTP request")
}

func MetricsHandler() http.Handler { return promhttp.Handler() }
func RegisterCounter(name, help string, value func() float64) {
	prometheus.MustRegister(prometheus.NewCounterFunc(prometheus.CounterOpts{Name: name, Help: help}, value))
}

func RunResult(source, outcome string, count, rejected int) {
	attempts.WithLabelValues(source, outcome).Inc()
	if count > 0 {
		processed.WithLabelValues(source).Add(float64(count))
	}
	if rejected > 0 {
		quarantined.WithLabelValues(source, "record").Add(float64(rejected))
	}
}
func Stage(name, outcome string, elapsed time.Duration) {
	stageDuration.WithLabelValues(name, outcome).Observe(elapsed.Seconds())
}
func UpstreamError(source, kind string) { upstreamErrors.WithLabelValues(source, kind).Inc() }
func Queue(state string, count float64) { queue.WithLabelValues(state).Set(count) }
func Storage(bytes float64)             { storage.Set(bytes) }
func DatabaseStorage(bytes float64)     { databaseStorage.Set(bytes) }

type RunTotals struct {
	Source, State              string
	Runs, Records, Quarantined float64
}

func StoredRuns(totals []RunTotals) {
	storedRuns.Reset()
	storedRecords.Reset()
	storedQuarantine.Reset()
	records, rejected := map[string]float64{}, map[string]float64{}
	for _, item := range totals {
		storedRuns.WithLabelValues(item.Source, item.State).Set(item.Runs)
		records[item.Source] += item.Records
		rejected[item.Source] += item.Quarantined
	}
	for source, count := range records {
		storedRecords.WithLabelValues(source).Set(count)
	}
	for source, count := range rejected {
		storedQuarantine.WithLabelValues(source).Set(count)
	}
}
