"""Verify trace propagation against the local monitoring stack."""
import http.cookiejar
import json
import os
from pathlib import Path
import subprocess
import sys
import time
from urllib.error import URLError
from urllib.request import HTTPCookieProcessor, Request, build_opener, urlopen
from uuid import uuid4

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "integration"))
from harness import API, CHICAGO, ROOT, Fixture, free_port, stop, wait_http


def trace_with_services(trace_id, expected):
    for _ in range(90):
        try:
            with urlopen(f"http://127.0.0.1:16686/api/traces/{trace_id}", timeout=2) as response:
                traces = json.load(response)["data"]
            if traces:
                trace = traces[0]
                services = {p["serviceName"] for p in trace["processes"].values()}
                if expected <= services:
                    return trace
        except (OSError, URLError):
            pass
        time.sleep(1)
    raise AssertionError(f"Trace {trace_id} did not include {sorted(expected)}")


def main():
    os.environ["OTEL_EXPORTER_OTLP_ENDPOINT"] = "http://127.0.0.1:4318"
    os.environ["TEST_QUALITY_OTLP_ENDPOINT"] = "http://127.0.0.1:4317"
    with Fixture() as fixture:
        result = fixture.ingest()
        trace_id = fixture.query("SELECT trace_id FROM ingestion_runs WHERE id=%s", (result["runId"],))[0][0]
        assert trace_id, "ingestion did not persist its trace ID"
        trace = trace_with_services(trace_id, {"permitsignal-ingest", "permitsignal-quality"})
        assert any(span.get("references") for span in trace["spans"]), "missing parent relationships"

        analytics_port, api_port = free_port(), free_port()
        env = {**fixture.env, "ANALYTICS_BIND": f"127.0.0.1:{analytics_port}",
               "ANALYTICS_SNAPSHOT_DIR": str(fixture.tmp),
               "ANALYTICS_URL": f"http://127.0.0.1:{analytics_port}",
               "API_BIND": f"127.0.0.1:{api_port}",
               "PERMITSIGNAL_ADMIN_PASSWORD": "local-test-password",
               "PERMITSIGNAL_DATA_ENGINEER_PASSWORD": "local-test-password",
               "PERMITSIGNAL_QUALITY_REVIEWER_PASSWORD": "local-test-password",
               "PERMITSIGNAL_ANALYST_PASSWORD": "local-test-password",
               "PERMITSIGNAL_ALLOWED_ORIGINS": f"http://127.0.0.1:{api_port}",
               "PERMITSIGNAL_COOKIE_SECURE": "false"}
        subprocess.run(["go", "build", "-o", str(fixture.tmp / "api"), "."], cwd=API, env=env, check=True)
        analytics = subprocess.Popen([sys.executable, "-m", "permitsignal_analytics.query_service"],
                                     cwd=ROOT / "services/analytics", env=env, stdout=subprocess.DEVNULL)
        fixture.stack.callback(stop, analytics)
        wait_http(f"http://127.0.0.1:{analytics_port}/healthz", analytics)
        api = subprocess.Popen([str(fixture.tmp / "api")], env=env, stdout=subprocess.DEVNULL)
        fixture.stack.callback(stop, api)
        base = f"http://127.0.0.1:{api_port}"
        wait_http(base + "/healthz", api)
        opener = build_opener(HTTPCookieProcessor(http.cookiejar.CookieJar()))
        login = Request(base + "/v1/auth/login",
                        data=json.dumps({"username": "admin", "password": "local-test-password"}).encode(),
                        headers={"Content-Type": "application/json"})
        with opener.open(login) as response:
            assert response.status == 200
        trace_id = uuid4().hex
        request = Request(base + "/v1/analytics/snapshots",
                          headers={"traceparent": f"00-{trace_id}-1234567890123456-01"})
        with opener.open(request) as response:
            assert response.status == 200
        trace_with_services(trace_id, {"permitsignal-api", "permitsignal-analytics"})

        worker = subprocess.Popen([str(fixture.tmp / "ingestion"), "worker", "--registry", str(fixture.registry)],
                                  env=env, cwd=ROOT, stdout=subprocess.DEVNULL)
        fixture.stack.callback(stop, worker)
        trace_id = uuid4().hex
        request = Request(base + f"/v1/sources/{CHICAGO}/sync",
                          data=json.dumps({"maxPages": 1, "pageSize": 100}).encode(),
                          headers={"Content-Type": "application/json", "Origin": base,
                                   "traceparent": f"00-{trace_id}-1234567890123456-01"})
        with opener.open(request) as response:
            assert response.status == 202
            job_id = json.load(response)["id"]
        for _ in range(60):
            if worker.poll() is not None:
                raise AssertionError("worker exited before completing the job")
            state = fixture.query("SELECT state FROM ingestion_jobs WHERE id=%s", (job_id,))[0][0]
            if state == "succeeded":
                break
            if state in ("failed", "cancelled"):
                raise AssertionError(f"queued job ended in state {state}")
            time.sleep(1)
        else:
            raise AssertionError("queued job did not finish")
        trace_with_services(trace_id, {"permitsignal-api", "permitsignal-worker", "permitsignal-quality"})
    print("Verified ingestion and analytics trace propagation.")


if __name__ == "__main__":
    main()
