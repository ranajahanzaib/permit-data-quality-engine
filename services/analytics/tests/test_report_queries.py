import os
from datetime import UTC, datetime
from uuid import uuid4

import psycopg
from psycopg import sql
from types import SimpleNamespace
import pytest

from permitsignal_analytics.reports import capture


@pytest.mark.skipif(not os.getenv("TEST_REPORT_DATABASE_URL"), reason="requires an isolated PostgreSQL test database")
def test_capture_aggregate_reports_from_database(monkeypatch):
    dsn = os.environ["TEST_REPORT_DATABASE_URL"]
    schema = "report_test_" + uuid4().hex
    with psycopg.connect(dsn, autocommit=True) as connection:
        connection.execute(sql.SQL("CREATE SCHEMA {}").format(sql.Identifier(schema)))
    try:
        def scoped_connect(*args, **kwargs):
            connection = psycopg.connect(*args, **kwargs)
            connection.execute(sql.SQL("SET search_path TO {}").format(sql.Identifier(schema)))
            return connection

        with scoped_connect(dsn) as connection:
            connection.execute("""
                CREATE TABLE sources(id text primary key,municipality text,metadata_endpoint text);
                CREATE TABLE source_reliability_snapshots(source_id text,observed_at timestamptz,score double precision,provisional boolean);
                CREATE TABLE ingestion_runs(id uuid,source_id text,started_at timestamptz,finished_at timestamptz,state text,mode text,
                    metadata_sha256 text,records_processed bigint,records_quarantined bigint);
                CREATE TABLE canonical_permits(source_id text,municipality_id text,last_seen_at timestamptz,
                    violations jsonb,confidence jsonb,record jsonb);
                CREATE TABLE record_confidence_snapshots(id bigint,source_id text,source_record_id text,
                    methodology_version text,confidence jsonb,observed_at timestamptz);
                CREATE TABLE duplicate_reviews(left_source_id text,right_source_id text,status text,score numeric,last_observed_at timestamptz);
                INSERT INTO sources VALUES('city','City','https://example.org/metadata?id=city&token=secret'),
                    ('other','Other','https://example.org/other');
                INSERT INTO source_reliability_snapshots VALUES('city','2026-01-05',80,false),('city','2026-01-06',null,true);
                INSERT INTO ingestion_runs VALUES
                    ('123e4567-e89b-12d3-a456-426614174000','city','2026-01-05 00:00Z','2026-01-05 00:01Z','succeeded','snapshot','a',10,1),
                    ('123e4567-e89b-12d3-a456-426614174001','city','2026-01-06 00:00Z','2026-01-06 00:02Z','failed','snapshot','b',0,0);
                INSERT INTO canonical_permits VALUES('city','city','2026-01-05','[{"severity":"warning"}]','{"score":80}',
                    '{"fields":{"permit_number":"P1","application_date":null}}');
                INSERT INTO record_confidence_snapshots VALUES(1,'city','p1','v1','{"score":80}','2026-01-05');
                INSERT INTO duplicate_reviews VALUES('city','other','pending',75,'2026-01-05');
            """)
        from permitsignal_analytics import reports as report_module
        monkeypatch.setattr(report_module, "psycopg", SimpleNamespace(connect=scoped_connect))
        data = capture(dsn, datetime(2026, 1, 1, tzinfo=UTC), datetime(2026, 2, 1, tzinfo=UTC), "city")
        reports = data["reports"]
        assert reports["municipality-reliability"][0]["average_score"] == 80
        assert reports["weekly-source-health"][0]["success_pct"] == 50
        assert reports["data-quality-assessment"][0]["violations"] == 1
        completeness = {r["field_name"]: r for r in reports["field-completeness"]}
        assert completeness["permit_number"]["completeness_pct"] == 100
        assert completeness["application_date"]["completeness_pct"] == 0
        assert reports["schema-evolution"][1]["fingerprint_changes"] == 1
        assert reports["confidence-distribution"][0]["score_band"] == "80-100"
        assert reports["duplicate-resolution"][0]["pairs"] == 1
        assert reports["ingestion-performance"][0]["processed"] == 10
        assert data["sources"][0]["url"] == "https://example.org/metadata?id=city"
    finally:
        with psycopg.connect(dsn, autocommit=True) as connection:
            connection.execute(sql.SQL("DROP SCHEMA {} CASCADE").format(sql.Identifier(schema)))
