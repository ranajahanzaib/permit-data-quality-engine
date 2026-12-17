import os
from pathlib import Path
from types import SimpleNamespace
from uuid import uuid4

import psycopg
from psycopg import sql
import pytest

from permitsignal_analytics import publisher
from permitsignal_analytics.datasets import DATASETS
from permitsignal_analytics.query_service import query, snapshots


@pytest.mark.skipif(not os.getenv("TEST_ANALYTICS_DATABASE_URL"), reason="requires an isolated PostgreSQL test database")
def test_publish_and_query_history(monkeypatch, tmp_path):
    dsn = os.environ["TEST_ANALYTICS_DATABASE_URL"]
    schema = "analytics_test_" + uuid4().hex
    root = Path(__file__).resolve().parents[3]
    with psycopg.connect(dsn, autocommit=True) as connection:
        connection.execute(sql.SQL("CREATE SCHEMA {}").format(sql.Identifier(schema)))
    try:
        def scoped_connect(*args, **kwargs):
            connection = psycopg.connect(*args, **kwargs)
            connection.execute(sql.SQL("SET search_path TO {}, public").format(sql.Identifier(schema)))
            return connection

        with scoped_connect(dsn) as connection:
            connection.execute((Path(__file__).parent / "analytics_fixture.sql").read_text())
            connection.execute((root / "database/migrations/0010_analytics_history.sql").read_text())
            connection.execute("ALTER TABLE sources ADD COLUMN enabled boolean DEFAULT true; ALTER TABLE canonical_permits ADD COLUMN raw_artifact_id bigint; CREATE TABLE raw_artifacts(id bigint)")
            connection.execute((root / "database/migrations/0013_privacy_controls.sql").read_text())
            connection.execute("UPDATE canonical_permits SET content_fingerprint='f2',record='{ \"fields\": { \"permit_number\": \"P2\" } }' WHERE source_id='city'")
            connection.execute("UPDATE ingestion_runs SET state='running' WHERE source_id='city'")
            connection.execute("UPDATE ingestion_runs SET state='succeeded' WHERE source_id='city'")
        monkeypatch.setattr(publisher, "psycopg", SimpleNamespace(connect=scoped_connect))
        snapshot = publisher.publish(dsn, tmp_path)
        assert len(snapshots(tmp_path)) == 1
        for name in DATASETS:
            result = query(tmp_path, name, snapshot.name, "city", 100, 0)
            assert result["items"], name
            assert all("fields_json" not in row and "permit_fields_json" not in row for row in result["items"])
        versions = query(tmp_path, "record_versions", snapshot.name, "city", 1, 0)
        assert versions["nextOffset"] == 1
        assert query(tmp_path, "record_versions", snapshot.name, "city", 1, 1)["items"]
        summary = query(tmp_path, "source-summary", snapshot.name, "city", 10, 0)
        assert summary["items"][0]["records"] == 1
        changes = query(tmp_path, "schema_change_history", snapshot.name, "city", 10, 0)["items"]
        assert changes[1]["risk"] == "breaking" and changes[1]["field_change_count"] == 1
        assert not query(tmp_path, "canonical_permits", snapshot.name, "absent", 10, 0)["items"]
        assert query(tmp_path, "duplicate_analysis", snapshot.name, "other", 10, 0)["items"][0]["source_id"] == "city"
        with pytest.raises(ValueError):
            query(tmp_path, "../../etc", snapshot.name, None, 10, 0)
        with pytest.raises(ValueError):
            query(tmp_path, "canonical_permits", "../escape", None, 10, 0)
        with scoped_connect(dsn) as connection:
            connection.execute("UPDATE privacy_policy SET redacted_fields=ARRAY['permit_number','source_record_id'] WHERE singleton")
            revision = connection.execute("SELECT revision FROM privacy_policy").fetchone()[0]
            public_id, number, record = connection.execute("SELECT source_record_id,permit_number,record FROM public_permits").fetchone()
            assert public_id.startswith("redacted-") and number is None
            assert record["source_record_id"] == public_id and "permit_number" not in record["fields"]
        assert not snapshots(tmp_path, revision)
        with pytest.raises(FileNotFoundError):
            query(tmp_path, "canonical_permits", snapshot.name, None, 10, 0, revision)
        from permitsignal_analytics import privacy
        monkeypatch.setattr(privacy, "psycopg", SimpleNamespace(connect=scoped_connect))
        assert privacy.purge(dsn, tmp_path) == [snapshot.name]
        assert snapshot.exists()
        assert privacy.purge(dsn, tmp_path, apply=True) == [snapshot.name]
        assert not snapshot.exists()

    finally:
        with psycopg.connect(dsn, autocommit=True) as connection:
            connection.execute(sql.SQL("DROP SCHEMA {} CASCADE").format(sql.Identifier(schema)))
