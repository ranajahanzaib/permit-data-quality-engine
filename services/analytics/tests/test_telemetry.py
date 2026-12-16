import threading
import time
from http.server import ThreadingHTTPServer
from urllib.request import Request, urlopen

from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import SimpleSpanProcessor
from opentelemetry.sdk.trace.export.in_memory_span_exporter import InMemorySpanExporter

from permitsignal_analytics.query_service import Handler


def test_http_trace_context_and_metrics(tmp_path, monkeypatch):
    exporter = InMemorySpanExporter()
    provider = TracerProvider()
    provider.add_span_processor(SimpleSpanProcessor(exporter))
    # Use the handler's tracer with an isolated provider.
    import permitsignal_analytics.query_service as service
    monkeypatch.setattr(service, "current_privacy_revision", lambda: 1)
    original = service.tracer
    service.tracer = provider.get_tracer("test")
    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    server.snapshot_root = tmp_path
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        base = f"http://127.0.0.1:{server.server_port}"
        request = Request(base + "/v1/analytics/snapshots",
                          headers={"traceparent": "00-12345678901234567890123456789012-1234567890123456-01"})
        with urlopen(request) as response:
            assert response.status == 200
            response.read()
        for _ in range(100):
            spans = exporter.get_finished_spans()
            if spans:
                break
            time.sleep(0.01)
        assert len(spans) == 1
        assert f"{spans[0].context.trace_id:032x}" == "12345678901234567890123456789012"
        assert f"{spans[0].parent.span_id:016x}" == "1234567890123456"
        with urlopen(base + "/metrics") as response:
            metrics = response.read().decode()
        assert 'permitsignal_analytics_http_seconds_count{route="/v1/analytics/snapshots",status="200"}' in metrics
    finally:
        server.shutdown()
        server.server_close()
        thread.join()
        service.tracer = original
        provider.shutdown()
