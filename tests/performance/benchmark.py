"""Measure a disposable local pipeline and its published analytical queries."""
import concurrent.futures
import http.cookiejar
import json
import os
from pathlib import Path
import platform
import resource
import statistics
import subprocess
import sys
import time
from urllib.request import HTTPCookieProcessor, Request, build_opener, urlopen

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "integration"))
from harness import API, CHICAGO, SEATTLE, Fixture, ROOT, free_port, stop, wait_http
from permitsignal_analytics.publisher import publish
from permitsignal_analytics.query_service import query


def timed(work):
    start = time.perf_counter()
    value = work()
    return value, time.perf_counter() - start


def latency(work, count=30):
    work()
    samples = [timed(work)[1] * 1000 for _ in range(count)]
    ordered = sorted(samples)
    return {"requests": count, "medianMs": statistics.median(samples),
            "p95Ms": ordered[min(count - 1, (95 * count + 99) // 100 - 1)]}


def hardware():
    if sys.platform == "darwin":
        result = subprocess.run(["sysctl", "-n", "machdep.cpu.brand_string"], text=True, capture_output=True)
        cpu = result.stdout.strip() or platform.processor() or platform.machine()
    elif Path("/proc/cpuinfo").exists():
        cpu = next((line.split(":", 1)[1].strip() for line in Path("/proc/cpuinfo").read_text().splitlines()
                    if line.startswith("model name")), platform.processor())
    else:
        cpu = platform.processor()
    return {"cpu": cpu, "logicalCpus": os.cpu_count(),
            "memoryBytes": os.sysconf("SC_PAGE_SIZE") * os.sysconf("SC_PHYS_PAGES")}


def main():
    count = int(os.environ.get("BENCH_INGEST_RECORDS", "200"))
    if not 2 <= count <= 2000:
        raise ValueError("BENCH_INGEST_RECORDS must be between 2 and 2000")
    with Fixture() as fixture:
        fixture.rows = {
            "chicago": [{"id": str(i), "permit_": f"P-{i}", "issue_date": "2025-01-01"} for i in range(count)],
            "seattle": [{"id": str(i), "permitnum": f"S-{i}"} for i in range(count)],
        }
        def ingest(source):
            result = fixture.command("ingest", "--page-size", "1000", "--max-pages", "2", source)
            return json.loads(result.stdout)[0]["recordsProcessed"]

        sequential, sequential_seconds = timed(lambda: [ingest(source) for source in (CHICAGO, SEATTLE)])
        def concurrent_ingest():
            with concurrent.futures.ThreadPoolExecutor(max_workers=2) as pool:
                return list(pool.map(ingest, (CHICAGO, SEATTLE)))
        parallel, parallel_seconds = timed(concurrent_ingest)
        if sequential != [count, count] or parallel != [count, count]:
            raise RuntimeError(f"Unexpected processed counts: {sequential}, {parallel}")
        snapshot, publish_seconds = timed(lambda: publish(fixture.dsn, fixture.tmp / "snapshots"))
        analytical = latency(lambda: query(snapshot.parent, "canonical_permits", snapshot.name, CHICAGO, 100, 0))
        port = free_port()
        env = {**fixture.env, "API_BIND": f"127.0.0.1:{port}", "PERMITSIGNAL_COOKIE_SECURE": "false"}
        for role in ("ADMIN", "DATA_ENGINEER", "QUALITY_REVIEWER", "ANALYST"):
            env[f"PERMITSIGNAL_{role}_PASSWORD"] = "disposable-benchmark-password"
        subprocess.run(["go", "build", "-o", str(fixture.tmp / "api"), "."], cwd=API, env=env, check=True)
        api = subprocess.Popen([str(fixture.tmp / "api")], env=env, stdout=subprocess.DEVNULL)
        try:
            base = f"http://127.0.0.1:{port}"
            wait_http(base + "/healthz", api)
            cookies = http.cookiejar.CookieJar()
            client = build_opener(HTTPCookieProcessor(cookies))
            request = Request(base + "/v1/auth/login", data=json.dumps(
                {"username": "admin", "password": "disposable-benchmark-password"}).encode(),
                headers={"Content-Type": "application/json"})
            with client.open(request):
                pass
            def api_request():
                with client.open(base + "/v1/permits?limit=50") as response:
                    response.read()
            api_latency = latency(api_request)
        finally:
            stop(api)
        print(json.dumps({
            "commit": subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip(),
            "platform": platform.platform(), "architecture": platform.machine(), "hardware": hardware(),
            "recordsPerSource": count, "sourceCount": 2, "pageSize": 1000,
            "sequentialIngestion": {"processed": sum(sequential), "seconds": sequential_seconds,
                                    "recordsPerSecond": sum(sequential) / sequential_seconds},
            "concurrentIngestion": {"processed": sum(parallel), "seconds": parallel_seconds,
                                    "recordsPerSecond": sum(parallel) / parallel_seconds, "workers": 2},
            "publicationSeconds": publish_seconds, "analyticalQuery": analytical, "apiQuery": api_latency,
            "harnessPeakRss": resource.getrusage(resource.RUSAGE_SELF).ru_maxrss,
            "rssUnit": "bytes" if sys.platform == "darwin" else "KiB",
            "method": "Sequential initial load followed by concurrent identical reprocessing; query timings include one warm-up.",
        }, indent=2))


if __name__ == "__main__":
    main()
