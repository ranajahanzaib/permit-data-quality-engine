"""Read-only, bounded DuckDB queries over published analytical snapshots."""
from __future__ import annotations

import json
import os
import re
import threading
import time
from datetime import date, datetime
from decimal import Decimal
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

import duckdb
import psycopg
from opentelemetry import trace
from opentelemetry.propagate import extract
from opentelemetry.trace import SpanKind
from prometheus_client import CONTENT_TYPE_LATEST, generate_latest
from .telemetry import http_duration, initialize, tracer

from .datasets import DATASETS
from .publisher import SCHEMA_VERSION

SNAPSHOT_ID = re.compile(r"^[0-9]{8}T[0-9]{6}Z-[a-f0-9]{8}$")
# Keep raw fields and JSON payloads out of the operational API.
PRIVATE_COLUMNS = {"fields_json", "permit_fields_json", "violations_json", "confidence_json", "dimensions_json"}
SLOTS = threading.BoundedSemaphore(4)


def current_privacy_revision() -> int:
    dsn = os.environ.get("DATABASE_URL")
    if not dsn:
        raise RuntimeError("privacy policy database is unavailable")
    with psycopg.connect(dsn, connect_timeout=3) as connection:
        row = connection.execute("SELECT revision FROM privacy_policy WHERE singleton").fetchone()
        if row is None:
            raise RuntimeError("privacy policy is unavailable")
        return row[0]


def _json_value(value):
    if isinstance(value, (datetime, date)):
        return value.isoformat()
    if isinstance(value, Decimal):
        return float(value)
    return value


def _manifest(root: Path, snapshot_id: str) -> dict:
    if not SNAPSHOT_ID.fullmatch(snapshot_id):
        raise ValueError("invalid snapshot identifier")
    directory = (root / snapshot_id).resolve()
    if directory.parent != root.resolve():
        raise ValueError("invalid snapshot directory")
    path = directory / "manifest.json"
    if not path.is_file() or path.stat().st_size > 16 * 1024 * 1024:
        raise FileNotFoundError("snapshot not found")
    manifest = json.loads(path.read_text())
    if manifest.get("snapshotId") != snapshot_id:
        raise ValueError("invalid snapshot manifest")
    return manifest


def snapshots(root: Path, privacy_revision: int | None = None) -> list[dict]:
    if not root.exists():
        return []
    result = []
    for path in sorted(root.iterdir(), reverse=True):
        if not SNAPSHOT_ID.fullmatch(path.name) or not path.is_dir():
            continue
        try:
            manifest = _manifest(root, path.name)
            if privacy_revision is not None and manifest.get("privacyRevision") != privacy_revision:
                continue
            result.append({"snapshotId": path.name, "createdAt": manifest["createdAt"],
                           "datasets": list(manifest.get("datasets", {"canonical_permits": {}}))})
        except (ValueError, OSError, KeyError):
            continue
    return sorted(result, key=lambda item: (item["createdAt"], item["snapshotId"]), reverse=True)


@tracer.start_as_current_span("analytics.query")
def query(root: Path, dataset: str, snapshot_id: str | None, source: str | None, limit: int, offset: int, privacy_revision: int | None = None) -> dict:
    if dataset not in DATASETS and dataset != "source-summary":
        raise ValueError("unknown dataset")
    if not 1 <= limit <= 500 or not 0 <= offset <= 1_000_000 or (source is not None and len(source) > 128):
        raise ValueError("invalid query bounds")
    if snapshot_id is None:
        available = snapshots(root, privacy_revision)
        if not available:
            raise FileNotFoundError("no published snapshots")
        snapshot_id = available[0]["snapshotId"]
    manifest = _manifest(root, snapshot_id)
    if privacy_revision is not None and manifest.get("privacyRevision") != privacy_revision:
        raise FileNotFoundError("snapshot no longer meets the current privacy policy")
    name = "canonical_permits" if dataset == "source-summary" else dataset
    available = manifest.get("datasets", {"canonical_permits": {"rows": manifest.get("recordCount", 0)}})
    if name not in available:
        raise FileNotFoundError("dataset not present in snapshot")
    directory = (root / snapshot_id).resolve()
    files = []
    for artifact in manifest.get("artifacts", []):
        relative = artifact.get("path", "")
        if not relative.startswith(name + "/") or not relative.endswith(".parquet"):
            continue
        path = (directory / relative).resolve()
        if not path.is_relative_to(directory / name) or not path.is_file() or path.stat().st_size != artifact.get("bytes"):
            raise ValueError("invalid snapshot artifact")
        files.append(str(path))
    if not files:
        if available[name].get("rows", 0):
            raise ValueError("snapshot artifacts missing")
        return {"snapshotId": snapshot_id, "dataset": dataset, "items": [], "nextOffset": None}
    with duckdb.connect(config={"threads": 2, "memory_limit": "256MB"}) as db:
        hive = "false" if manifest.get("schemaVersion") == SCHEMA_VERSION else "true"
        relation = f"read_parquet(?, hive_partitioning={hive})"
        args = [files]
        where = ""
        if source is not None:
            where = " WHERE (source_id=? OR right_source_id=?)" if name == "duplicate_analysis" else " WHERE source_id=?"
            args.append(source)
            if name == "duplicate_analysis":
                args.append(source)
        if dataset == "source-summary":
            sql = ("SELECT source_id,municipality_id,count(*) AS records,avg(confidence_score) AS average_confidence "
                   f"FROM {relation}{where} GROUP BY 1,2 ORDER BY 1,2 LIMIT ? OFFSET ?")
        else:
            spec = DATASETS[name]
            columns = [col for col in spec["schema"] if col not in PRIVATE_COLUMNS]
            order = ",".join('"' + col + '"' for col in spec["order"])
            sql = f"SELECT {','.join(chr(34)+col+chr(34) for col in columns)} FROM {relation}{where} ORDER BY {order} LIMIT ? OFFSET ?"
        cursor = db.execute(sql, [*args, limit + 1, offset])
        columns = [col[0] for col in cursor.description]
        rows = cursor.fetchall()
    more = len(rows) > limit
    items = [dict(zip(columns, (_json_value(v) for v in row), strict=True)) for row in rows[:limit]]
    return {"snapshotId": snapshot_id, "dataset": dataset, "items": items, "nextOffset": offset + limit if more else None}


class Handler(BaseHTTPRequestHandler):
    server_version = "PermitSignalAnalytics/1"

    def do_GET(self):
        route = urlsplit(self.path).path
        if route == "/metrics":
            body = generate_latest()
            self.send_response(200)
            self.send_header("Content-Type", CONTENT_TYPE_LATEST)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        route = ("/v1/analytics/query/{dataset}" if route.startswith("/v1/analytics/query/")
                 else route if route in ("/healthz", "/v1/analytics/snapshots") else "unmatched")
        parent = extract({key.lower(): value for key, value in self.headers.items()})
        start = time.perf_counter()
        self.response_status = 500
        try:
            with tracer.start_as_current_span("GET " + route, context=parent, kind=SpanKind.SERVER) as span:
                span.set_attribute("http.route", route)
                self.handle_get()
                span.set_attribute("http.response.status_code", self.response_status)
        finally:
            http_duration.labels(route, str(self.response_status)).observe(time.perf_counter() - start)

    def handle_get(self):
        parsed = urlsplit(self.path)
        if not SLOTS.acquire(blocking=False):
            self.send_json(503, {"error": "query capacity reached"})
            return
        try:
            root = self.server.snapshot_root
            if parsed.path == "/healthz":
                result = {"status": "ok"}
            elif parsed.path == "/v1/analytics/snapshots":
                result = {"items": snapshots(root, current_privacy_revision())}
            elif parsed.path.startswith("/v1/analytics/query/"):
                params = parse_qs(parsed.query, keep_blank_values=True)
                if set(params) - {"snapshot", "source", "limit", "offset"} or any(len(v) != 1 for v in params.values()):
                    raise ValueError("invalid query parameters")
                result = query(root, parsed.path.removeprefix("/v1/analytics/query/"),
                               params.get("snapshot", [None])[0], params.get("source", [None])[0],
                               int(params.get("limit", ["100"])[0]), int(params.get("offset", ["0"])[0]), current_privacy_revision())
            else:
                raise FileNotFoundError("endpoint not found")
            self.send_json(200, result)
        except (ValueError, TypeError):
            self.send_json(400, {"error": "invalid analytical query or snapshot"})
        except FileNotFoundError:
            self.send_json(404, {"error": "snapshot or dataset not found"})
        except Exception:
            self.send_json(503, {"error": "analytical query unavailable"})
        finally:
            SLOTS.release()

    def send_json(self, status, data):
        self.response_status = status
        body = json.dumps(data, allow_nan=False, separators=(",", ":")).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, fmt, *args):
        # Avoid logging query parameters, which can contain source identifiers.
        pass


def main():
    initialize()
    host, port = os.getenv("ANALYTICS_BIND", "127.0.0.1:18183").rsplit(":", 1)
    server = ThreadingHTTPServer((host, int(port)), Handler)
    server.snapshot_root = Path(os.getenv("ANALYTICS_SNAPSHOT_DIR", "../../data/published")).resolve()
    server.serve_forever()


if __name__ == "__main__":
    main()
