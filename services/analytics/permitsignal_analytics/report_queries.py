"""Versioned, aggregate-only queries for report snapshots."""

# Column types describe the portable CSV and Parquet schemas as well as the layouts.
REPORTS = {
    "municipality-reliability": {
        "title": "Municipality reliability",
        "method": "Mean of recorded source reliability scores in the period. Provisional observations are counted separately; missing scores are excluded from the mean.",
        "columns": {"municipality": "str", "observations": "int", "scored": "int", "provisional": "int", "average_score": "float"},
        "metric": "average_score",
        "sql": """
          SELECT s.municipality, count(*) AS observations, count(h.score) AS scored,
                 count(*) FILTER (WHERE h.provisional) AS provisional, avg(h.score) AS average_score
          FROM source_reliability_snapshots h JOIN sources s ON s.id=h.source_id
          WHERE h.observed_at >= %(start)s AND h.observed_at < %(end)s
            AND (%(source)s::text IS NULL OR h.source_id=%(source)s)
          GROUP BY s.municipality ORDER BY s.municipality
        """,
    },
    "weekly-source-health": {
        "title": "Weekly source health",
        "method": "Completed non-replay runs grouped by UTC week of completion. Success includes partial runs; cancellations are shown separately.",
        "columns": {"week": "str", "source_id": "str", "runs": "int", "successful": "int", "failed": "int", "cancelled": "int", "success_pct": "float"},
        "metric": "success_pct",
        "sql": """
          SELECT to_char(date_trunc('week',r.finished_at AT TIME ZONE 'UTC'),'YYYY-MM-DD') AS week,
                 r.source_id, count(*) AS runs,
                 count(*) FILTER (WHERE r.state IN ('succeeded','partial')) AS successful,
                 count(*) FILTER (WHERE r.state='failed') AS failed,
                 count(*) FILTER (WHERE r.state='cancelled') AS cancelled,
                 100.0 * count(*) FILTER (WHERE r.state IN ('succeeded','partial')) / count(*) AS success_pct
          FROM ingestion_runs r WHERE r.finished_at >= %(start)s AND r.finished_at < %(end)s
            AND r.mode <> 'raw_replay' AND r.state IN ('succeeded','partial','failed','cancelled')
            AND (%(source)s::text IS NULL OR r.source_id=%(source)s)
          GROUP BY 1,2 ORDER BY 1,2
        """,
    },
    "data-quality-assessment": {
        "title": "Data quality assessment",
        "method": "Current canonical records last seen in the period, grouped by source. Violations count findings, including multiple findings per record.",
        "columns": {"source_id": "str", "municipality": "str", "records": "int", "with_violations": "int", "violations": "int", "average_confidence": "float"},
        "metric": "with_violations",
        "sql": """
          SELECT p.source_id,p.municipality_id AS municipality,count(*) AS records,
                 count(*) FILTER (WHERE jsonb_array_length(p.violations)>0) AS with_violations,
                 sum(jsonb_array_length(p.violations)) AS violations,
                 avg(nullif(p.confidence->>'score','')::double precision) AS average_confidence
          FROM canonical_permits p WHERE p.last_seen_at >= %(start)s AND p.last_seen_at < %(end)s
            AND (%(source)s::text IS NULL OR p.source_id=%(source)s)
          GROUP BY 1,2 ORDER BY 1,2
        """,
    },
    "field-completeness": {
        "title": "Field completeness",
        "method": "Current canonical records last seen in the period. Each of five required fields uses all selected records as its denominator. Null, missing and blank values are incomplete.",
        "columns": {"source_id": "str", "field_name": "str", "populated": "int", "total": "int", "completeness_pct": "float"},
        "metric": "completeness_pct",
        "sql": """
          SELECT p.source_id,f.field_name,
                 count(*) FILTER (WHERE nullif(btrim(p.record->'fields'->>f.field_name),'') IS NOT NULL) AS populated,
                 count(*) AS total,
                 100.0 * count(*) FILTER (WHERE nullif(btrim(p.record->'fields'->>f.field_name),'') IS NOT NULL) / count(*) AS completeness_pct
          FROM canonical_permits p CROSS JOIN
            (VALUES ('permit_number'),('application_date'),('issuance_date'),('original_address'),('permit_category')) f(field_name)
          WHERE p.last_seen_at >= %(start)s AND p.last_seen_at < %(end)s
            AND (%(source)s::text IS NULL OR p.source_id=%(source)s)
          GROUP BY 1,2 ORDER BY 1,2
        """,
    },
    "schema-evolution": {
        "title": "Schema evolution",
        "method": "Changes in consecutive recorded metadata fingerprints for non-replay runs, by UTC completion day. A fingerprint change can reflect metadata edits and does not establish a breaking schema change.",
        "columns": {"day": "str", "source_id": "str", "observations": "int", "fingerprint_changes": "int"},
        "metric": "fingerprint_changes",
        "sql": """
          WITH ordered AS (
            SELECT source_id,finished_at,metadata_sha256,
                   lag(metadata_sha256) OVER (PARTITION BY source_id ORDER BY finished_at,id) AS previous
            FROM ingestion_runs WHERE mode <> 'raw_replay' AND metadata_sha256 IS NOT NULL
              AND finished_at IS NOT NULL AND finished_at < %(end)s
              AND (%(source)s::text IS NULL OR source_id=%(source)s)
          )
          SELECT to_char(finished_at AT TIME ZONE 'UTC','YYYY-MM-DD') AS day,source_id,count(*) AS observations,
                 count(*) FILTER (WHERE previous IS NOT NULL AND previous<>metadata_sha256) AS fingerprint_changes
          FROM ordered WHERE finished_at >= %(start)s GROUP BY 1,2 ORDER BY 1,2
        """,
    },
    "confidence-distribution": {
        "title": "Confidence distribution",
        "method": "Latest recorded confidence observation per source record in the period. Scores are grouped into 20-point bands; 100 is included in the final band. Methodology versions are kept separate.",
        "columns": {"source_id": "str", "methodology_version": "str", "score_band": "str", "records": "int"},
        "metric": "records",
        "sql": """
          WITH latest AS (
            SELECT DISTINCT ON (source_id,source_record_id) source_id,methodology_version,
                   nullif(confidence->>'score','')::double precision AS score
            FROM record_confidence_snapshots WHERE observed_at >= %(start)s AND observed_at < %(end)s
              AND (%(source)s::text IS NULL OR source_id=%(source)s)
            ORDER BY source_id,source_record_id,observed_at DESC,id DESC
          )
          SELECT source_id,methodology_version,
                 CASE WHEN score IS NULL OR score<0 OR score>100 THEN 'unscored'
                      WHEN score<20 THEN '0-<20' WHEN score<40 THEN '20-<40'
                      WHEN score<60 THEN '40-<60' WHEN score<80 THEN '60-<80'
                      ELSE '80-100' END AS score_band,count(*) AS records
          FROM latest GROUP BY 1,2,3 ORDER BY 1,2,3
        """,
    },
    "duplicate-resolution": {
        "title": "Duplicate resolution",
        "method": "Current review status for pairs last observed in the period. Each pair is counted once. A source filter matches either side of the pair.",
        "columns": {"left_source_id": "str", "right_source_id": "str", "status": "str", "pairs": "int", "average_score": "float"},
        "metric": "pairs",
        "sql": """
          SELECT left_source_id,right_source_id,status,count(*) AS pairs,avg(score) AS average_score
          FROM duplicate_reviews WHERE last_observed_at >= %(start)s AND last_observed_at < %(end)s
            AND (%(source)s::text IS NULL OR left_source_id=%(source)s OR right_source_id=%(source)s)
          GROUP BY 1,2,3 ORDER BY 1,2,3
        """,
    },
    "ingestion-performance": {
        "title": "Ingestion performance",
        "method": "Completed non-replay runs by UTC completion day and source. Duration includes the whole run. Throughput divides processed records by summed run duration; concurrent runs are not wall-clock throughput.",
        "columns": {"day": "str", "source_id": "str", "runs": "int", "processed": "int", "quarantined": "int", "failed": "int", "average_seconds": "float", "p95_seconds": "float", "records_per_second": "float"},
        "metric": "records_per_second",
        "sql": """
          SELECT to_char(r.finished_at AT TIME ZONE 'UTC','YYYY-MM-DD') AS day,r.source_id,count(*) AS runs,
                 sum(r.records_processed) AS processed,sum(r.records_quarantined) AS quarantined,
                 count(*) FILTER (WHERE r.state='failed') AS failed,
                 avg(extract(epoch FROM (r.finished_at-r.started_at))) AS average_seconds,
                 percentile_cont(0.95) WITHIN GROUP (ORDER BY extract(epoch FROM (r.finished_at-r.started_at))) AS p95_seconds,
                 sum(r.records_processed)::double precision / nullif(sum(extract(epoch FROM (r.finished_at-r.started_at))),0) AS records_per_second
          FROM ingestion_runs r WHERE r.finished_at >= %(start)s AND r.finished_at < %(end)s
            AND r.mode <> 'raw_replay' AND r.state IN ('succeeded','partial','failed','cancelled')
            AND (%(source)s::text IS NULL OR r.source_id=%(source)s)
          GROUP BY 1,2 ORDER BY 1,2
        """,
    },
}
