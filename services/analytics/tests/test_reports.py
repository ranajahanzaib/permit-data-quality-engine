import csv
import hashlib
import json
from datetime import UTC, datetime
from decimal import Decimal

import polars as pl
import pytest

from permitsignal_analytics.cli import timestamp
from permitsignal_analytics.report_queries import REPORTS
from permitsignal_analytics.reports import METHODOLOGY, _citation_url, _safe_csv, _value, capture, render


def snapshot():
    reports = {name: [] for name in REPORTS}
    reports["data-quality-assessment"] = [{
        "source_id": "=unsafe", "municipality": "<City>", "records": 2,
        "with_violations": 1, "violations": 3, "average_confidence": 75.5,
    }]
    return {
        "snapshotId": "123e4567-e89b-12d3-a456-426614174000",
        "generatedAt": "2026-01-07T00:00:00+00:00", "methodologyVersion": METHODOLOGY,
        "period": {"start": "2026-01-01T00:00:00+00:00", "end": "2026-02-01T00:00:00+00:00", "source": None},
        "sources": [{"id": "city", "municipality": "<City>", "url": "https://example.org/source"}],
        "reports": reports,
    }


def test_render_all_formats_with_integrity_and_safe_values(tmp_path):
    data = snapshot()
    root = render(data, tmp_path / "first")
    manifest = json.loads((root / "manifest.json").read_text())
    assert len(manifest["artifacts"]) == 1 + 8 * 4
    for name, artifact in manifest["artifacts"].items():
        content = (root / name).read_bytes()
        assert len(content) == artifact["bytes"]
        assert hashlib.sha256(content).hexdigest() == artifact["sha256"]
    assert (root / "data-quality-assessment.pdf").read_bytes().startswith(b"%PDF")
    page = (root / "data-quality-assessment.html").read_text()
    assert "&lt;City&gt;" in page and data["snapshotId"] in page
    with (root / "data-quality-assessment.csv").open(newline="") as f:
        row = next(csv.DictReader(f))
    assert row["source_id"] == "'=unsafe" and row["snapshot_id"] == data["snapshotId"]
    frame = pl.read_parquet(root / "data-quality-assessment.parquet")
    assert frame["records"].to_list() == [2]
    empty = pl.read_parquet(root / "field-completeness.parquet")
    assert empty["row_kind"].to_list() == ["metadata"]
    assert empty["total"].to_list() == [None]
    second = render(json.loads((root / "snapshot.json").read_text()), tmp_path / "second")
    assert (second / "data-quality-assessment.pdf").read_bytes() == (root / "data-quality-assessment.pdf").read_bytes()
    assert json.loads((second / "manifest.json").read_text())["artifacts"] == manifest["artifacts"]
    with pytest.raises(FileExistsError):
        render(data, tmp_path / "first")


def test_validation_and_privacy_helpers(tmp_path):
    assert _citation_url("https://example.org/path?token=secret#part") == "https://example.org/path#part"
    assert _citation_url("https://example.org/path?id=city&token=secret") == "https://example.org/path?id=city"
    assert _citation_url("https://user:pass@example.org/") == ""
    assert _citation_url("file:///private") == ""
    assert _safe_csv("  =1+1") == "'  =1+1"
    assert _safe_csv(-5) == -5
    assert _value(Decimal("1.25")) == 1.25
    assert _value(float("nan")) is None
    assert timestamp("2026-01-01").tzinfo == UTC
    with pytest.raises(ValueError):
        capture("unused", datetime(2026, 1, 1), datetime(2026, 2, 1))
    data = snapshot()
    data["methodologyVersion"] = "unknown"
    with pytest.raises(ValueError):
        render(data, tmp_path)
