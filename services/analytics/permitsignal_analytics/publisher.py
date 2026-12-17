from __future__ import annotations

import hashlib
import json
import os
import re
import shutil
import tempfile
from datetime import UTC, datetime
from pathlib import Path
from typing import Any
from uuid import uuid4

import duckdb
import polars as pl
import psycopg
from psycopg.rows import dict_row

from .datasets import CANONICAL_SCHEMA, DATASETS
from .telemetry import publication

QUERY = """
SELECT source_id, source_record_id, municipality_id, permit_number,
       content_fingerprint, mapping_version, contract_version,
       record->'fields' AS fields, violations, confidence,
       ST_X(geom) AS longitude, ST_Y(geom) AS latitude,
       first_seen_at, last_seen_at, last_run_id
FROM public_permits
ORDER BY municipality_id, source_id, source_record_id
"""
BATCH_SIZE = 5000
SCHEMA_VERSION = "analytics-2.0.0"
TYPES = {"str": pl.String, "int": pl.Int64, "float": pl.Float64, "bool": pl.Boolean, "time": pl.Datetime("us", "UTC")}


def _json(value: Any) -> str:
    return json.dumps(value, sort_keys=True, separators=(",", ":"), default=str)


def _to_row(row: dict[str, Any]) -> dict[str, Any]:
    fields = row.pop("fields") or {}
    confidence = row.pop("confidence") or {}
    violations = row.pop("violations") or []
    if row.get("last_run_id") is not None:
        row["last_run_id"] = str(row["last_run_id"])
    return {
        **row, "permit_fields_json": _json(fields), "violations_json": _json(violations),
        "confidence_json": _json(confidence), "confidence_score": confidence.get("score"),
        "confidence_completeness": confidence.get("completeness"),
        "confidence_validation": confidence.get("validation"), "confidence_provenance": confidence.get("provenance"),
        "confidence_freshness": confidence.get("freshness"), "methodology_version": confidence.get("methodology_version"),
    }


def _sha256(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def _partition_key(value: str) -> str:
    # Keep normal identifiers readable and encode all other values without path traversal.
    return value if re.fullmatch(r"[A-Za-z0-9_-]+", value) and not value.startswith("encoded-") else "encoded-" + value.encode().hex()


def _coerce(row: dict, schema: dict) -> dict:
    result = {}
    for key, kind in schema.items():
        value = row.get(key)
        if value is not None:
            if kind == "time":
                value = value.astimezone(UTC)
            elif kind == "int":
                value = int(value)
            elif kind == "float":
                value = float(value)
            elif kind == "str":
                value = str(value)
        result[key] = value
    return result


def _schema_fields(provider: str, raw: dict | None) -> dict | None:
    if not isinstance(raw, dict):
        return None
    fields = {}
    if provider == "Socrata" and isinstance(raw.get("columns"), list):
        for column in raw["columns"]:
            if isinstance(column, dict) and column.get("fieldName"):
                fields[column["fieldName"]] = (column.get("dataTypeName"), None)
    elif provider in ("ArcGIS REST", "CKAN") and isinstance(raw.get("fields"), list):
        for column in raw["fields"]:
            if isinstance(column, dict) and column.get("name"):
                fields[column["name"]] = (column.get("type"), column.get("nullable"))
    elif provider == "CARTO" and isinstance(raw.get("fields"), dict):
        for name, column in raw["fields"].items():
            if isinstance(column, dict):
                fields[name] = (column.get("pgtype") or column.get("type"), None)
    return fields or None


def _schema_change(row: dict) -> dict:
    before = _schema_fields(row["provider"], row.get("previous_schema"))
    after = _schema_fields(row["provider"], row.get("schema"))
    changes = []
    if row["change_kind"] == "initial":
        risk = "initial"
    elif before is None or after is None:
        risk = "field_detail_unavailable"
    else:
        for name in sorted(before.keys() | after.keys()):
            a, b = before.get(name), after.get(name)
            def detail(field):
                return {"name": name, "type": field[0], "nullable": field[1]}
            if a is None:
                changes.append({"name": name, "kind": "added", "after": detail(b)})
            elif b is None:
                changes.append({"name": name, "kind": "removed", "before": detail(a)})
            else:
                if a[0] != b[0]:
                    changes.append({"name": name, "kind": "type_changed", "before": detail(a), "after": detail(b)})
                if a[1] is not None and b[1] is not None and a[1] != b[1]:
                    changes.append({"name": name, "kind": "nullability_changed", "before": detail(a), "after": detail(b)})
        kinds = {change["kind"] for change in changes}
        required = any((c["kind"] == "added" and c["after"]["nullable"] is not True) or
                       (c["kind"] == "nullability_changed" and c["after"]["nullable"] is False) for c in changes)
        risk = ("breaking" if kinds & {"removed", "type_changed"} else
                "potentially_breaking" if required else "additive" if changes else "none")
    return {**row, "risk": risk, "field_change_count": len(changes), "field_changes_json": _json(changes)}


def _write_dataset(connection, root: Path, name: str, spec: dict) -> int:
    schema = spec["schema"]
    frame_schema = {key: TYPES[kind] for key, kind in schema.items()}
    month_column = "reporting_month" if name == "canonical_permits" else "observation_month"
    time_column = "last_seen_at" if name == "canonical_permits" else "observed_at"
    total, batch = 0, 0
    dataset_root = root / name
    dataset_root.mkdir()
    with connection.cursor(name="publish_" + name) as cursor:
        cursor.execute(QUERY if name == "canonical_permits" else spec["sql"])
        while rows := cursor.fetchmany(BATCH_SIZE):
            records = []
            for row in rows:
                data = (_to_row(dict(row)) if name == "canonical_permits" else
                        _schema_change(dict(row)) if name == "schema_change_history" else dict(row))
                records.append(_coerce(data, schema))
            frame = pl.DataFrame(records, schema=frame_schema, strict=False)
            frame = frame.with_columns(pl.col(time_column).dt.strftime("%Y-%m").fill_null("unknown").alias(month_column))
            partitions = ["municipality_id", month_column] if name == "canonical_permits" else [month_column]
            for values, partition in frame.partition_by(partitions, as_dict=True, maintain_order=True).items():
                path = dataset_root
                for key, value in zip(partitions, values, strict=True):
                    path = path / f"{key}={_partition_key(str(value) if value is not None else 'unknown')}"
                path.mkdir(parents=True, exist_ok=True)
                # Keep partition columns in the file so their original values survive path encoding.
                partition.write_parquet(path / f"part-{batch:08d}.parquet", compression="zstd")
            total += len(records)
            batch += 1
    return total


@publication
def publish(dsn: str, root: Path) -> Path:
    """Publish all datasets from one repeatable-read transaction with an atomic rename."""
    root.mkdir(parents=True, exist_ok=True)
    snapshot_id = datetime.now(UTC).strftime("%Y%m%dT%H%M%SZ") + "-" + uuid4().hex[:8]
    final_dir = root / snapshot_id
    temp_dir = Path(tempfile.mkdtemp(prefix=f".{snapshot_id}-", dir=root))
    try:
        with psycopg.connect(dsn, row_factory=dict_row) as connection:
            connection.execute("SET TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY")
            connection.execute("SET LOCAL TIME ZONE 'UTC'")
            privacy_revision = connection.execute("SELECT revision FROM privacy_policy WHERE singleton").fetchone()["revision"]
            counts = {name: _write_dataset(connection, temp_dir, name, spec) for name, spec in DATASETS.items()}

        parquet_glob = str(temp_dir / "canonical_permits" / "**" / "*.parquet")
        with duckdb.connect() as analytical_db:
            by_source = analytical_db.execute(
                "SELECT municipality_id,source_id,count(*),round(avg(confidence_score),2) "
                "FROM read_parquet(?,hive_partitioning=false) GROUP BY 1,2 ORDER BY 1,2", [parquet_glob]
            ).fetchall() if counts["canonical_permits"] else []
            violations = analytical_db.execute(
                "SELECT json_extract_string(v.value,'$.severity') AS severity,count(*) "
                "FROM read_parquet(?,hive_partitioning=false) p,json_each(p.violations_json) v GROUP BY 1 ORDER BY 1",
                [parquet_glob]
            ).fetchall() if counts["canonical_permits"] else []
        artifacts = [
            {"path": file.relative_to(temp_dir).as_posix(), "sha256": _sha256(file), "bytes": file.stat().st_size}
            for file in sorted(temp_dir.rglob("*.parquet"))
        ]
        manifest = {
            "snapshotId": snapshot_id, "createdAt": datetime.now(UTC).isoformat(), "schemaVersion": SCHEMA_VERSION,
            "privacyRevision": privacy_revision,
            "recordCount": counts["canonical_permits"], "partitioning": ["municipality_id", "reporting_month"],
            "datasets": {name: {"rows": count, "partitioning": ["municipality_id", "reporting_month"] if name == "canonical_permits" else ["observation_month"]}
                         for name, count in counts.items()},
            "summary": {
                "byMunicipalityAndSource": [dict(zip(["municipalityId","sourceId","records","averageConfidence"], row, strict=True)) for row in by_source],
                "violationsBySeverity": [dict(zip(["severity","violations"], row, strict=True)) for row in violations],
            }, "artifacts": artifacts,
        }
        (temp_dir / "manifest.json").write_text(json.dumps(manifest, indent=2, sort_keys=True) + "\n")
        if final_dir.exists():
            raise FileExistsError(f"snapshot already exists: {final_dir}")
        os.replace(temp_dir, final_dir)
        return final_dir
    except Exception:
        shutil.rmtree(temp_dir, ignore_errors=True)
        raise
