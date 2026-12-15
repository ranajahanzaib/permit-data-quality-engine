"""Disposable PostgreSQL, object-store and local service fixtures for verification."""
from contextlib import ExitStack
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import threading
import time
from urllib.parse import parse_qs, urlsplit
from urllib.request import urlopen
from uuid import uuid4

import psycopg
from psycopg import sql
from psycopg.conninfo import make_conninfo

ROOT = Path(__file__).resolve().parents[2]
INGESTION = ROOT / "services/ingestion"
API = ROOT / "services/api"
ENGINE = ROOT / "engines/quality-engine/target/debug/quality-engine-server"
CHICAGO = "chicago-building-permits"
SEATTLE = "seattle-building-permits"


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def wait_http(url, process):
    for _ in range(150):
        if process.poll() is not None:
            raise RuntimeError(f"Service exited with {process.returncode}: {url}")
        try:
            with urlopen(url, timeout=1):
                return
        except OSError:
            time.sleep(0.1)
    raise RuntimeError(f"Service did not become ready: {url}")


def stop(process):
    if process.poll() is None:
        process.terminate()
        try:
            process.wait(timeout=10)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()


class Fixture:
    def __init__(self):
        self.rows = {
            "chicago": [{"id": "1", "permit_": "P-1", "issue_date": "2025-01-01"},
                        {"id": "2", "permit_": "P-2", "issue_date": "2025-01-02"}],
            "seattle": [{"id": "1", "permitnum": "S-1"}],
        }
        self.extra_column = False
        self.drop_permit_column = False
        self.stack = ExitStack()

    def __enter__(self):
        try:
            self.tmp = Path(self.stack.enter_context(tempfile.TemporaryDirectory()))
            admin = os.environ.get("TEST_DATABASE_URL", "postgres://permitsignal:local-development-only@127.0.0.1:5432/permitsignal?sslmode=disable")
            name = "permit_test_" + uuid4().hex
            with psycopg.connect(admin, autocommit=True) as conn:
                conn.execute(sql.SQL("CREATE DATABASE {}").format(sql.Identifier(name)))
            def drop():
                with psycopg.connect(admin, autocommit=True) as conn:
                    conn.execute(sql.SQL("DROP DATABASE {} WITH (FORCE)").format(sql.Identifier(name)))
            self.stack.callback(drop)
            self.dsn = make_conninfo(admin, dbname=name)
            with psycopg.connect(self.dsn, autocommit=True) as conn:
                for migration in sorted((ROOT / "database/migrations").glob("*.sql")):
                    conn.execute(migration.read_text(), prepare=False)
            fixture = self
            class Handler(BaseHTTPRequestHandler):
                def do_GET(self):
                    url = urlsplit(self.path)
                    parts = url.path.strip("/").split("/")
                    if len(parts) != 2 or parts[0] not in fixture.rows:
                        self.send_error(404)
                        return
                    city, resource = parts
                    if resource == "meta":
                        names = ["id", "permit_", "issue_date", "permitnum"]
                        if fixture.drop_permit_column:
                            names.remove("permit_")
                        if fixture.extra_column:
                            names.append("new_field")
                        body = {"columns": [{"fieldName": n, "dataTypeName": "text"} for n in names]}
                    elif resource == "rows":
                        query = parse_qs(url.query)
                        offset = int(query.get("$offset", [0])[0])
                        limit = int(query.get("$limit", [100])[0])
                        body = fixture.rows[city][offset:offset + limit]
                    else:
                        self.send_error(404)
                        return
                    data = json.dumps(body).encode()
                    self.send_response(200)
                    self.send_header("Content-Type", "application/json")
                    self.send_header("Content-Length", str(len(data)))
                    self.end_headers()
                    self.wfile.write(data)
                def log_message(self, *_):
                    pass
            self.http = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
            self.stack.callback(self.http.server_close)
            threading.Thread(target=self.http.serve_forever, daemon=True).start()
            self.stack.callback(self.http.shutdown)
            provider = f"http://127.0.0.1:{self.http.server_port}"
            registry = {"sources": [
                {"id": source, "municipality": city.title(), "provider": "Socrata",
                 "datasetId": city, "identityField": "id", "endpoint": f"{provider}/{city}/rows",
                 "metadataEndpoint": f"{provider}/{city}/meta"}
                for source, city in [(CHICAGO, "chicago"), (SEATTLE, "seattle")]
            ]}
            self.registry = self.tmp / "registry.json"
            self.registry.write_text(json.dumps(registry))
            port = free_port()
            self.quality_url = f"http://127.0.0.1:{port}"
            self.env = {**os.environ, "DATABASE_URL": self.dsn, "PERMITSIGNAL_ROOT": str(ROOT),
                        "GOCACHE": str(ROOT / ".cache/go-build"), "GOMODCACHE": str(ROOT / ".cache/go-mod"),
                        "GOPATH": str(ROOT / ".cache/go-path"),
                        "QUALITY_ENGINE_BIND": f"127.0.0.1:{port}", "QUALITY_ENGINE_URL": self.quality_url,
                        "S3_ENDPOINT": os.environ.get("TEST_S3_ENDPOINT", "127.0.0.1:8333"),
                        "S3_ACCESS_KEY": os.environ.get("TEST_S3_ACCESS_KEY", "permitsignal"),
                        "S3_SECRET_KEY": os.environ.get("TEST_S3_SECRET_KEY", "local-development-secret"),
                        "S3_BUCKET": "permit-test-" + uuid4().hex, "S3_USE_SSL": "false"}
            subprocess.run(["go", "build", "-o", str(self.tmp / "ingestion"), "./cmd/ingestion"],
                           cwd=INGESTION, env=self.env, check=True)
            self.stack.callback(self.clean_bucket)
            quality_env = {**self.env}
            if endpoint := os.environ.get("TEST_QUALITY_OTLP_ENDPOINT"):
                quality_env["OTEL_EXPORTER_OTLP_ENDPOINT"] = endpoint
            process = subprocess.Popen([str(ENGINE)], env=quality_env, stdout=subprocess.DEVNULL)
            self.stack.callback(stop, process)
            wait_http(self.quality_url + "/healthz", process)
            self.command("seed")
            return self
        except BaseException:
            self.stack.close()
            raise

    def __exit__(self, *args):
        return self.stack.__exit__(*args)

    def clean_bucket(self):
        subprocess.run(["go", "run", str(ROOT / "tests/integration/cleanup_bucket.go")],
                       cwd=INGESTION, env=self.env, check=True)

    def command(self, command, *args, check=True):
        return subprocess.run([str(self.tmp / "ingestion"), command, "--registry", str(self.registry), *args],
                              env=self.env, cwd=ROOT, text=True, capture_output=True, check=check)

    def ingest(self, source=CHICAGO, check=True):
        result = self.command("ingest", "--page-size", "1000", "--max-pages", "2", source, check=check)
        if result.returncode:
            return result
        return json.loads(result.stdout)[0]

    def query(self, statement, params=None):
        with psycopg.connect(self.dsn, autocommit=True) as conn:
            return conn.execute(statement, params).fetchall()

    def execute(self, statement, params=None):
        with psycopg.connect(self.dsn, autocommit=True) as conn:
            conn.execute(statement, params, prepare=False)
