import json
from datetime import UTC, datetime

import polars as pl
import pytest

from permitsignal_analytics.publisher import SCHEMA_VERSION, _partition_key, _schema_change
from permitsignal_analytics.query_service import query, snapshots


def test_schema_change_risk_and_details():
    def change(before, after):
        return _schema_change({
            "provider": "ArcGIS REST", "change_kind": "changed",
            "previous_schema": {"fields": before}, "schema": {"fields": after},
        })

    before = [{"name": "id", "type": "text", "nullable": True}]
    after = [{"name": "id", "type": "integer", "nullable": False}, {"name": "new", "type": "text", "nullable": True}]
    result = change(before, after)
    assert result["risk"] == "breaking"
    assert [c["kind"] for c in json.loads(result["field_changes_json"])] == ["type_changed", "nullability_changed", "added"]
    assert change(before, [*before, {"name": "required", "type": "text", "nullable": False}])["risk"] == "potentially_breaking"
    assert change(before, [*before, {"name": "optional", "type": "text", "nullable": True}])["risk"] == "additive"
    assert change(before, [])["risk"] == "field_detail_unavailable"
    assert _partition_key("../unsafe") != "../unsafe"


def test_query_snapshot_bounds_and_private_columns(tmp_path):
    snapshot_id = "20260101T000000Z-1234abcd"
    directory = tmp_path / snapshot_id
    dataset = directory / "record_versions"
    dataset.mkdir(parents=True)
    file = dataset / "part.parquet"
    pl.DataFrame([{
        "source_id": "city", "source_record_id": "p1", "version_id": 1,
        "observed_at": datetime(2026, 1, 1, tzinfo=UTC), "content_fingerprint": "f",
        "mapping_version": "m", "contract_version": "c", "fields_json": '{"secret":"value"}', "run_id": "run",
    }]).write_parquet(file)
    (directory / "manifest.json").write_text(json.dumps({
        "snapshotId": snapshot_id, "createdAt": "2026-01-01T00:00:00+00:00", "schemaVersion": SCHEMA_VERSION,
        "datasets": {"record_versions": {"rows": 1}},
        "artifacts": [{"path": "record_versions/part.parquet", "bytes": file.stat().st_size}],
    }))
    assert snapshots(tmp_path)[0]["snapshotId"] == snapshot_id
    result = query(tmp_path, "record_versions", None, "city", 1, 0)
    assert result["items"][0]["source_record_id"] == "p1"
    assert "fields_json" not in result["items"][0]
    assert result["nextOffset"] is None
    with pytest.raises(ValueError):
        query(tmp_path, "record_versions", snapshot_id, None, 501, 0)
    file.write_bytes(b"invalid")
    with pytest.raises(ValueError):
        query(tmp_path, "record_versions", snapshot_id, None, 1, 0)
