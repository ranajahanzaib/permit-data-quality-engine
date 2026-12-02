from __future__ import annotations

import hashlib
import json
import os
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


QUERY = """
SELECT source_id, source_record_id, municipality_id, permit_number,
       content_fingerprint, mapping_version, contract_version,
       record->'fields' AS fields, violations, confidence,
       ST_X(geom) AS longitude, ST_Y(geom) AS latitude,
       first_seen_at, last_seen_at, last_run_id
FROM canonical_permits
ORDER BY municipality_id, source_id, source_record_id
"""


def _json(value: Any) -> str:
    return json.dumps(value, sort_keys=True, separators=(",", ":"), default=str)


def _to_row(row: dict[str, Any]) -> dict[str, Any]:
    fields = row.pop("fields") or {}
    confidence = row.pop("confidence") or {}
    violations = row.pop("violations") or []
    if row.get("last_run_id") is not None:
        row["last_run_id"] = str(row["last_run_id"])
    return {
        **row,
        "permit_fields_json": _json(fields),
        "violations_json": _json(violations),
        "confidence_json": _json(confidence),
        "confidence_score": confidence.get("score"),
        "confidence_completeness": confidence.get("completeness"),
        "confidence_validation": confidence.get("validation"),
        "confidence_provenance": confidence.get("provenance"),
        "confidence_freshness": confidence.get("freshness"),
        "methodology_version": confidence.get("methodology_version"),
    }


def _sha256(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def publish(dsn: str, root: Path) -> Path:
    """Publish an immutable snapshot and its manifest using an atomic directory rename."""
    root.mkdir(parents=True, exist_ok=True)
    snapshot_id = datetime.now(UTC).strftime("%Y%m%dT%H%M%SZ") + "-" + uuid4().hex[:8]
    final_dir = root / snapshot_id
    temp_dir = Path(tempfile.mkdtemp(prefix=f".{snapshot_id}-", dir=root))
    try:
        with psycopg.connect(dsn, row_factory=dict_row) as connection:
            records = [_to_row(dict(row)) for row in connection.execute(QUERY).fetchall()]
        frame = pl.DataFrame(records, infer_schema_length=None, strict=False) if records else pl.DataFrame(
            schema={"source_id": pl.String, "source_record_id": pl.String, "municipality_id": pl.String,
                    "permit_number": pl.String, "content_fingerprint": pl.String, "mapping_version": pl.String,
                    "contract_version": pl.String, "permit_fields_json": pl.String, "violations_json": pl.String,
                    "confidence_json": pl.String, "longitude": pl.Float64, "latitude": pl.Float64,
                    "first_seen_at": pl.Datetime("us", "UTC"), "last_seen_at": pl.Datetime("us", "UTC"),
                    "last_run_id": pl.String, "confidence_score": pl.Float64,
                    "confidence_completeness": pl.Float64, "confidence_validation": pl.Float64,
                    "confidence_provenance": pl.Float64, "confidence_freshness": pl.Float64,
                    "methodology_version": pl.String})
        if records:
            frame = frame.with_columns(
                pl.col("municipality_id").fill_null("unknown").alias("municipality_id"),
                pl.col("last_seen_at").dt.strftime("%Y-%m").fill_null("unknown").alias("reporting_month"),
            )
        else:
            frame = frame.with_columns(pl.lit("unknown").alias("reporting_month"))
        dataset_root = temp_dir / "canonical_permits"
        dataset_root.mkdir()
        if records:
            partitions = frame.partition_by(["municipality_id", "reporting_month"], as_dict=True)
            for (municipality, reporting_month), partition in partitions.items():
                partition_path = dataset_root / f"municipality_id={municipality}" / f"reporting_month={reporting_month}"
                partition_path.mkdir(parents=True, exist_ok=True)
                partition.drop(["municipality_id", "reporting_month"]).write_parquet(partition_path / "part-00000.parquet", compression="zstd")

        parquet_glob = str(dataset_root / "**" / "*.parquet")
        with duckdb.connect() as analytical_db:
            by_source = analytical_db.execute(
                "SELECT municipality_id, source_id, count(*) AS records, round(avg(confidence_score), 2) AS average_confidence "
                "FROM read_parquet(?, hive_partitioning=true) GROUP BY 1,2 ORDER BY 1,2", [parquet_glob]
            ).fetchall() if records else []
            violation_rows = analytical_db.execute(
                "SELECT json_extract_string(v.value, '$.severity') AS severity, count(*) AS violations "
                "FROM read_parquet(?) p, json_each(p.violations_json) AS v GROUP BY 1 ORDER BY 1", [parquet_glob]
            ).fetchall() if records else []

        artifacts = []
        for file in sorted(dataset_root.rglob("*.parquet")):
            artifacts.append({"path": file.relative_to(temp_dir).as_posix(), "sha256": _sha256(file), "bytes": file.stat().st_size})
        manifest = {
            "snapshotId": snapshot_id,
            "createdAt": datetime.now(UTC).isoformat(),
            "recordCount": frame.height,
            "schemaVersion": "canonical-permit-1.0.0",
            "partitioning": ["municipality_id", "reporting_month"],
            "summary": {
                "byMunicipalityAndSource": [dict(zip(["municipalityId", "sourceId", "records", "averageConfidence"], row, strict=True)) for row in by_source],
                "violationsBySeverity": [dict(zip(["severity", "violations"], row, strict=True)) for row in violation_rows],
            },
            "artifacts": artifacts,
        }
        (temp_dir / "manifest.json").write_text(json.dumps(manifest, indent=2, sort_keys=True) + "\n")
        if final_dir.exists():
            raise FileExistsError(f"snapshot already exists: {final_dir}")
        os.replace(temp_dir, final_dir)
        return final_dir
    except Exception:
        shutil.rmtree(temp_dir, ignore_errors=True)
        raise
