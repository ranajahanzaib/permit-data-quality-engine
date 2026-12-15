"""Tracing and metrics for analytical publication and queries."""
from functools import wraps
import os
import time

from opentelemetry import trace
from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
from opentelemetry.propagate import set_global_textmap
from opentelemetry.sdk.resources import Resource
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import BatchSpanProcessor
from opentelemetry.trace.propagation.tracecontext import TraceContextTextMapPropagator
from prometheus_client import Counter, Histogram

tracer = trace.get_tracer("permitsignal-analytics")
http_duration = Histogram("permitsignal_analytics_http_seconds", "Analytical HTTP request duration.",
                          ["route", "status"])
publication_duration = Histogram("permitsignal_publication_seconds", "Snapshot publication duration.",
                                 ["outcome"])
publications = Counter("permitsignal_publications_total", "Snapshot publications.", ["outcome"])


def initialize():
    set_global_textmap(TraceContextTextMapPropagator())
    if os.getenv("OTEL_EXPORTER_OTLP_ENDPOINT") or os.getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"):
        provider = TracerProvider(resource=Resource.create({"service.name": "permitsignal-analytics"}))
        provider.add_span_processor(BatchSpanProcessor(OTLPSpanExporter()))
        trace.set_tracer_provider(provider)


def publication(fn):
    @wraps(fn)
    def wrapped(*args, **kwargs):
        start = time.perf_counter()
        outcome = "failed"
        try:
            with tracer.start_as_current_span("analytics.publish"):
                result = fn(*args, **kwargs)
            outcome = "succeeded"
            return result
        finally:
            publications.labels(outcome).inc()
            publication_duration.labels(outcome).observe(time.perf_counter() - start)
    return wrapped
