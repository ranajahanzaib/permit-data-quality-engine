"""Versioned analytical datasets. Queries return only the listed columns."""
from __future__ import annotations

DATASETS = {
    "record_versions": {
        "schema": {"source_id":"str","source_record_id":"str","version_id":"int","observed_at":"time","content_fingerprint":"str",
                   "mapping_version":"str","contract_version":"str","fields_json":"str","run_id":"str"},
        "order": ["source_id","source_record_id","observed_at","version_id"],
        "sql": """SELECT v.source_id,p.source_record_id,v.id AS version_id,v.observed_at,v.content_fingerprint,
                 v.mapping_version,v.contract_version,privacy_redact_json(v.fields)::text AS fields_json,v.run_id::text
                 FROM canonical_permit_versions v JOIN public_permits p ON (p.source_id,p.internal_record_id)=(v.source_id,v.source_record_id) ORDER BY v.source_id,p.source_record_id,observed_at,v.id""",
    },
    "quality_violations": {
        "schema": {"source_id":"str","source_record_id":"str","observed_at":"time","rule_id":"str","rule_version":"str",
                   "severity":"str","field":"str","resolution_status":"str"},
        "order": ["source_id","source_record_id","observed_at","rule_id"],
        "sql": """SELECT p.source_id,p.source_record_id,p.last_seen_at AS observed_at,
                 v->>'rule_id' AS rule_id,v->>'rule_version' AS rule_version,v->>'severity' AS severity,
                 v->>'field' AS field,v->>'resolution_status' AS resolution_status
                 FROM public_permits p CROSS JOIN LATERAL jsonb_array_elements(p.violations) v
                 ORDER BY p.source_id,p.source_record_id,p.last_seen_at,v->>'rule_id'""",
    },
    "source_health_history": {
        "schema": {"source_id":"str","observation_id":"int","observed_at":"time","window_start":"time","window_end":"time",
                   "methodology_version":"str","score":"float","provisional":"bool","dimensions_json":"str"},
        "order": ["source_id","observed_at","observation_id"],
        "sql": """SELECT source_id,id AS observation_id,observed_at,window_start,window_end,methodology_version,
                 score,provisional,dimensions::text AS dimensions_json FROM source_reliability_snapshots
                 ORDER BY source_id,observed_at,id""",
    },
    "field_completeness_history": {
        "schema": {"source_id":"str","observation_id":"int","observed_at":"time","run_id":"str","field_name":"str",
                   "populated":"int","total":"int","completeness_pct":"float"},
        "order": ["source_id","observed_at","observation_id"],
        "sql": """SELECT source_id,id AS observation_id,observed_at,run_id::text,field_name,populated,total,
                 100.0*populated/nullif(total,0) AS completeness_pct
                 FROM source_field_completeness_snapshots ORDER BY source_id,observed_at,id""",
    },
    "schema_change_history": {
        "schema": {"source_id":"str","observed_at":"time","run_id":"str","metadata_sha256":"str",
                   "previous_sha256":"str","change_kind":"str","risk":"str","field_change_count":"int","field_changes_json":"str"},
        "order": ["source_id","observed_at","run_id"],
        "sql": """WITH ordered AS (
                 SELECT r.source_id,r.id,r.finished_at,r.metadata_sha256,s.provider,ss.schema,
                   lag(r.metadata_sha256) OVER (PARTITION BY r.source_id ORDER BY r.finished_at,r.id) AS previous
                   ,lag(ss.schema) OVER (PARTITION BY r.source_id ORDER BY r.finished_at,r.id) AS previous_schema
                 FROM ingestion_runs r JOIN sources s ON s.id=r.source_id
                 LEFT JOIN schema_snapshots ss ON ss.source_id=r.source_id AND ss.schema_sha256=r.metadata_sha256
                 WHERE r.mode<>'raw_replay' AND r.finished_at IS NOT NULL AND r.metadata_sha256 IS NOT NULL
                 ) SELECT source_id,finished_at AS observed_at,id::text AS run_id,metadata_sha256,provider,schema,previous_schema,
                   previous AS previous_sha256,CASE WHEN previous IS NULL THEN 'initial' ELSE 'changed' END AS change_kind
                 FROM ordered WHERE previous IS NULL OR previous<>metadata_sha256 ORDER BY source_id,finished_at,id""",
    },
    "ingestion_performance_history": {
        "schema": {"source_id":"str","observed_at":"time","run_id":"str","mode":"str","state":"str","duration_seconds":"float",
                   "pages":"int","fetched":"int","processed":"int","quarantined":"int","records_per_second":"float"},
        "order": ["source_id","observed_at","run_id"],
        "sql": """SELECT source_id,finished_at AS observed_at,id::text AS run_id,mode,state,
                 extract(epoch FROM (finished_at-started_at)) AS duration_seconds,pages_fetched AS pages,
                 records_fetched AS fetched,records_processed AS processed,records_quarantined AS quarantined,
                 records_processed::double precision/nullif(extract(epoch FROM (finished_at-started_at)),0) AS records_per_second
                 FROM ingestion_runs WHERE mode<>'raw_replay' AND finished_at IS NOT NULL
                 ORDER BY source_id,finished_at,id""",
    },
    "confidence_distributions": {
        "schema": {"source_id":"str","observed_at":"time","methodology_version":"str","score_band":"str","observations":"int"},
        "order": ["source_id","observed_at","methodology_version","score_band"],
        "sql": """WITH scores AS (
                 SELECT source_id,date_trunc('day',observed_at) AS day,methodology_version,
                   nullif(confidence->>'score','')::double precision AS score FROM record_confidence_snapshots
                 ) SELECT source_id,day AS observed_at,methodology_version,
                   CASE WHEN score IS NULL OR score<0 OR score>100 THEN 'unscored'
                        WHEN score<20 THEN '0-<20' WHEN score<40 THEN '20-<40' WHEN score<60 THEN '40-<60'
                        WHEN score<80 THEN '60-<80' ELSE '80-100' END AS score_band,count(*) AS observations
                 FROM scores GROUP BY 1,2,3,4 ORDER BY 1,2,3,4""",
    },
    "duplicate_analysis": {
        "schema": {"source_id":"str","right_source_id":"str","observed_at":"time","status":"str","algorithm_version":"str",
                   "pairs":"int","average_score":"float"},
        "order": ["source_id","right_source_id","observed_at","status","algorithm_version"],
        "sql": """SELECT left_source_id AS source_id,right_source_id,date_trunc('day',last_observed_at) AS observed_at,
                 status,algorithm_version,count(*) AS pairs,avg(score) AS average_score FROM duplicate_reviews
                 GROUP BY 1,2,3,4,5 ORDER BY 1,2,3,4,5""",
    },
}

CANONICAL_SCHEMA = {
    "source_id":"str","source_record_id":"str","municipality_id":"str","permit_number":"str",
    "content_fingerprint":"str","mapping_version":"str","contract_version":"str","permit_fields_json":"str",
    "violations_json":"str","confidence_json":"str","longitude":"float","latitude":"float",
    "first_seen_at":"time","last_seen_at":"time","last_run_id":"str","confidence_score":"float",
    "confidence_completeness":"float","confidence_validation":"float","confidence_provenance":"float",
    "confidence_freshness":"float","methodology_version":"str",
}
DATASETS = {"canonical_permits": {"schema":CANONICAL_SCHEMA,"order":["municipality_id","source_id","source_record_id"]}, **DATASETS}
