CREATE OR REPLACE FUNCTION privacy_match_key(value text) RETURNS text
LANGUAGE sql IMMUTABLE AS $$ SELECT lower(regexp_replace(coalesce(value,''),'[^[:alnum:]]','','g')) $$;
CREATE INDEX IF NOT EXISTS permits_match_prefix_idx ON canonical_permits
 (municipality_id, left(privacy_match_key(permit_number),4));
CREATE INDEX IF NOT EXISTS permits_fingerprint_idx ON canonical_permits(municipality_id,content_fingerprint);

CREATE INDEX IF NOT EXISTS permits_match_parcel_idx ON canonical_permits
 (municipality_id,privacy_match_key(record #>> '{fields,parcel_identifier}'));
CREATE OR REPLACE FUNCTION privacy_match_record(value jsonb) RETURNS jsonb
LANGUAGE sql IMMUTABLE AS $$
 SELECT jsonb_build_object('contract_version',value->'contract_version','source_id',value->'source_id',
  'municipality_id',value->'municipality_id','source_record_id',value->'source_record_id',
  'permit_number',value->'permit_number','content_fingerprint',value->'content_fingerprint',
  'mapping_version',value->'mapping_version','unmapped_fields','{}'::jsonb,'field_lineage','{}'::jsonb,
  'fields',coalesce((SELECT jsonb_object_agg(key,CASE WHEN jsonb_typeof(v)='string'
    THEN to_jsonb(left(v#>>'{}',512)) ELSE v END) FROM jsonb_each(coalesce(value->'fields','{}')) e(key,v)
    WHERE key IN ('permit_number','parent_permit_number','normalized_address','original_address',
      'parcel_identifier','issuance_date','permit_category','latitude','longitude','work_description',
      'declared_valuation','currency')),'{}'::jsonb))
$$;

CREATE TABLE IF NOT EXISTS permit_merges (
 id bigserial PRIMARY KEY,
 review_id bigint REFERENCES duplicate_reviews(id) ON DELETE CASCADE,
 winner_source text NOT NULL, winner_record text NOT NULL,
 other_source text NOT NULL, other_record text NOT NULL,
 field_sources jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(field_sources)='object'),
 created_by text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
 reversed_by text, reversed_at timestamptz,
 FOREIGN KEY(winner_source,winner_record) REFERENCES canonical_permits(source_id,source_record_id) ON DELETE CASCADE,
 FOREIGN KEY(other_source,other_record) REFERENCES canonical_permits(source_id,source_record_id) ON DELETE CASCADE,
 CHECK (ROW(winner_source,winner_record)<>ROW(other_source,other_record))
);
CREATE OR REPLACE FUNCTION guard_permit_merge() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM pg_advisory_xact_lock(793146202);
 IF NEW.reversed_at IS NULL AND EXISTS (
   SELECT 1 FROM permit_merges m WHERE m.id<>NEW.id AND m.reversed_at IS NULL AND
    ((m.winner_source,m.winner_record) IN ((NEW.winner_source,NEW.winner_record),(NEW.other_source,NEW.other_record))
     OR (m.other_source,m.other_record) IN ((NEW.winner_source,NEW.winner_record),(NEW.other_source,NEW.other_record)))
 ) THEN RAISE EXCEPTION 'record already belongs to an active merge'; END IF;
 IF NEW.reversed_at IS NULL AND NOT EXISTS (
   SELECT 1 FROM canonical_permits a,canonical_permits b
   WHERE (a.source_id,a.source_record_id)=(NEW.winner_source,NEW.winner_record)
     AND (b.source_id,b.source_record_id)=(NEW.other_source,NEW.other_record)
     AND a.municipality_id=b.municipality_id
 ) THEN RAISE EXCEPTION 'merge requires matching jurisdictions'; END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS guard_permit_merge ON permit_merges;
CREATE TRIGGER guard_permit_merge BEFORE INSERT OR UPDATE ON permit_merges
 FOR EACH ROW EXECUTE FUNCTION guard_permit_merge();

CREATE OR REPLACE FUNCTION resolution_record(base jsonb, other jsonb, choices jsonb)
RETURNS jsonb LANGUAGE plpgsql IMMUTABLE AS $$
DECLARE result jsonb:=base; k text; v jsonb; prop text;
BEGIN
 FOR k,v IN SELECT key,value FROM jsonb_each(choices) LOOP
   IF v='"other"'::jsonb THEN
     FOREACH prop IN ARRAY ARRAY['fields','field_lineage'] LOOP
       IF coalesce(other->prop,'{}') ? k THEN
         result:=jsonb_set(result,ARRAY[prop,k],other->prop->k,true);
       ELSE
         result:=result #- ARRAY[prop,k];
       END IF;
     END LOOP;
     IF k='permit_number' THEN result:=jsonb_set(result,'{permit_number}',coalesce(other->'permit_number','null')); END IF;
   END IF;
 END LOOP;
 RETURN result;
END $$;

-- The base projection remains available to trusted review operations.
DO $$ BEGIN
 IF to_regclass('privacy_base_permits') IS NULL THEN
   ALTER VIEW public_permits RENAME TO privacy_base_permits;
 END IF;
END $$;
CREATE OR REPLACE VIEW public_permits AS
 SELECT b.source_id,b.source_record_id,b.municipality_id,
   CASE WHEN m.id IS NOT NULL AND m.field_sources->>'permit_number'='other'
     THEN o.permit_number ELSE b.permit_number END AS permit_number,
   b.content_fingerprint,b.mapping_version,b.contract_version,
   CASE WHEN m.id IS NULL THEN b.record ELSE resolution_record(b.record,o.record,m.field_sources) END AS record,
   b.violations,b.confidence,
   CASE WHEN m.id IS NOT NULL AND (m.field_sources ? 'latitude' OR m.field_sources ? 'longitude')
     THEN CASE WHEN m.field_sources->>'latitude'='other' AND m.field_sources->>'longitude'='other' THEN o.geom ELSE b.geom END ELSE b.geom END AS geom,
   b.first_seen_at,b.last_seen_at,b.last_run_id,b.raw_artifact_id,b.internal_record_id
 FROM privacy_base_permits b
 LEFT JOIN permit_merges m ON (m.winner_source,m.winner_record)=(b.source_id,b.internal_record_id) AND m.reversed_at IS NULL
 LEFT JOIN privacy_base_permits o ON (o.source_id,o.internal_record_id)=(m.other_source,m.other_record)
 WHERE NOT EXISTS(SELECT 1 FROM permit_merges x WHERE x.reversed_at IS NULL
   AND (x.other_source,x.other_record)=(b.source_id,b.internal_record_id));

CREATE OR REPLACE FUNCTION refresh_resolution_search() RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 DELETE FROM public_permit_search;
 INSERT INTO public_permit_search(source_id,source_record_id,search_text)
 SELECT source_id,source_record_id,lower(concat_ws(E'\n',source_id,municipality_id,permit_number)) FROM public_permits;
END $$;
CREATE OR REPLACE FUNCTION resolution_search_trigger() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM refresh_resolution_search();
 UPDATE privacy_policy SET revision=revision+1 WHERE singleton;
 RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS resolution_search ON permit_merges;
CREATE TRIGGER resolution_search AFTER INSERT OR UPDATE OR DELETE ON permit_merges
 FOR EACH STATEMENT EXECUTE FUNCTION resolution_search_trigger();
CREATE OR REPLACE FUNCTION resolution_record_search_trigger() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF EXISTS(SELECT 1 FROM permit_merges m WHERE m.reversed_at IS NULL
   AND ((m.winner_source,m.winner_record)=(NEW.source_id,NEW.source_record_id)
     OR (m.other_source,m.other_record)=(NEW.source_id,NEW.source_record_id))) THEN
   PERFORM refresh_resolution_search();
 END IF;
 RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS resolution_record_search ON canonical_permits;
CREATE TRIGGER resolution_record_search AFTER INSERT OR UPDATE ON canonical_permits
 FOR EACH ROW EXECUTE FUNCTION resolution_record_search_trigger();
SELECT refresh_resolution_search();

CREATE TABLE IF NOT EXISTS source_schema_reviews (
 source_id text NOT NULL REFERENCES sources(id), schema_hash text NOT NULL,
 fields jsonb NOT NULL, changes jsonb NOT NULL DEFAULT '[]',
 state text NOT NULL CHECK(state IN ('pending','approved','replayed')),
 run_id uuid REFERENCES ingestion_runs(id), reviewed_by text, reviewed_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(source_id,schema_hash)
);
CREATE TABLE IF NOT EXISTS source_schema_baselines (
 source_id text PRIMARY KEY REFERENCES sources(id), schema_hash text NOT NULL, fields jsonb NOT NULL
);
CREATE OR REPLACE FUNCTION resolve_schema_after_replay() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.mode='raw_replay' AND NEW.state='succeeded' AND NEW.records_quarantined=0 AND OLD.state IS DISTINCT FROM NEW.state THEN
   UPDATE source_schema_reviews SET state='replayed'
     WHERE source_id=NEW.source_id AND schema_hash=NEW.metadata_sha256 AND state='approved';
   IF FOUND THEN
     INSERT INTO source_schema_baselines(source_id,schema_hash,fields)
       SELECT source_id,schema_hash,fields FROM source_schema_reviews
       WHERE source_id=NEW.source_id AND schema_hash=NEW.metadata_sha256
       ON CONFLICT(source_id) DO UPDATE SET schema_hash=excluded.schema_hash,fields=excluded.fields;
     UPDATE incidents SET status='resolved',resolved_at=now(),updated_at=now()
      WHERE source_id=NEW.source_id AND kind='schema_review' AND status<>'resolved'
       AND details->>'schemaHash'=NEW.metadata_sha256;
   END IF;
 END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS resolve_schema_after_replay ON ingestion_runs;
CREATE TRIGGER resolve_schema_after_replay AFTER UPDATE OF state ON ingestion_runs
 FOR EACH ROW EXECUTE FUNCTION resolve_schema_after_replay();

CREATE TABLE IF NOT EXISTS distribution_policies (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 min_samples integer NOT NULL DEFAULT 20 CHECK(min_samples>=2),
 variation_threshold double precision NOT NULL DEFAULT 0.30 CHECK(variation_threshold>0 AND variation_threshold<=1),
 volume_z_threshold double precision NOT NULL DEFAULT 3 CHECK(volume_z_threshold>0),
 history_runs integer NOT NULL DEFAULT 10 CHECK(history_runs BETWEEN 5 AND 100)
);
INSERT INTO distribution_policies(singleton) VALUES(true) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS run_distributions (
 run_id uuid PRIMARY KEY REFERENCES ingestion_runs(id) ON DELETE CASCADE,
 source_id text NOT NULL REFERENCES sources(id), mode text NOT NULL, pages integer NOT NULL,
 sample_count bigint NOT NULL, distributions jsonb NOT NULL, observed_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS run_distributions_source_idx ON run_distributions(source_id,observed_at DESC);
CREATE TABLE IF NOT EXISTS distribution_violations (
 run_id uuid NOT NULL REFERENCES ingestion_runs(id) ON DELETE CASCADE,
 rule_id text NOT NULL, field text NOT NULL, baseline_run_id uuid REFERENCES ingestion_runs(id),
 evidence jsonb NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(run_id,rule_id,field)
);
CREATE OR REPLACE FUNCTION validate_run_distribution() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE policy distribution_policies%ROWTYPE; histogram jsonb; n bigint; prior run_distributions%ROWTYPE;
 field_name text; variation double precision; avg_count double precision; sd double precision; samples int;
BEGIN
 IF NEW.mode='raw_replay' OR NEW.state NOT IN ('succeeded','partial') OR OLD.state=NEW.state THEN RETURN NEW; END IF;
 SELECT * INTO policy FROM distribution_policies WHERE singleton;
 SELECT count(*) INTO n FROM canonical_permits WHERE last_run_id=NEW.id;
 WITH bins AS (
   SELECT coalesce(nullif(record #>> '{fields,permit_category}',''),'__missing__') AS category,
     CASE WHEN confidence->>'score' IS NULL THEN 'missing'
       WHEN (confidence->>'score')::float8<20 THEN '0-20'
       WHEN (confidence->>'score')::float8<40 THEN '20-40'
       WHEN (confidence->>'score')::float8<60 THEN '40-60'
       WHEN (confidence->>'score')::float8<80 THEN '60-80' ELSE '80-100' END AS band
   FROM canonical_permits WHERE last_run_id=NEW.id
 ), counts AS (
   SELECT 'permit_category' AS field,category AS bucket,count(*) AS n FROM bins GROUP BY category
   UNION ALL SELECT 'confidence',band,count(*) FROM bins GROUP BY band
 ), fields AS (
   SELECT field,jsonb_object_agg(bucket,counts.n) AS bins FROM counts GROUP BY field
 ) SELECT coalesce(jsonb_object_agg(field,bins),'{}') INTO histogram FROM fields;
 INSERT INTO run_distributions(run_id,source_id,mode,pages,sample_count,distributions)
 VALUES(NEW.id,NEW.source_id,NEW.mode,NEW.pages_fetched,n,histogram) ON CONFLICT(run_id) DO NOTHING;
 SELECT * INTO prior FROM run_distributions WHERE source_id=NEW.source_id AND mode=NEW.mode
   AND pages=NEW.pages_fetched AND run_id<>NEW.id AND sample_count>=policy.min_samples
   ORDER BY observed_at DESC,run_id DESC LIMIT 1;
 IF n>=policy.min_samples AND prior.run_id IS NOT NULL THEN
   FOREACH field_name IN ARRAY ARRAY['permit_category','confidence'] LOOP
     SELECT coalesce(sum(abs(coalesce((histogram->field_name->>k)::float8,0)/n
       -coalesce((prior.distributions->field_name->>k)::float8,0)/prior.sample_count)),0)/2 INTO variation
     FROM (SELECT jsonb_object_keys(coalesce(histogram->field_name,'{}')) AS k
       UNION SELECT jsonb_object_keys(coalesce(prior.distributions->field_name,'{}'))) keys;
     IF variation>=policy.variation_threshold THEN
       INSERT INTO distribution_violations(run_id,rule_id,field,baseline_run_id,evidence)
       VALUES(NEW.id,'distribution.total_variation',field_name,prior.run_id,
        jsonb_build_object('variation',variation,'threshold',policy.variation_threshold,'samples',n,'baselineSamples',prior.sample_count))
       ON CONFLICT DO NOTHING;
     END IF;
   END LOOP;
 END IF;
 SELECT count(*),avg(sample_count),stddev_samp(sample_count) INTO samples,avg_count,sd FROM (
   SELECT sample_count FROM run_distributions WHERE source_id=NEW.source_id AND mode=NEW.mode
    AND pages=NEW.pages_fetched AND run_id<>NEW.id ORDER BY observed_at DESC,run_id DESC LIMIT policy.history_runs
 ) history;
 IF samples>=5 AND sd>0 AND abs(n-avg_count)/sd>=policy.volume_z_threshold THEN
   INSERT INTO distribution_violations(run_id,rule_id,field,evidence)
   VALUES(NEW.id,'distribution.volume_zscore','records',jsonb_build_object('observed',n,'mean',avg_count,
     'standardDeviation',sd,'zScore',abs(n-avg_count)/sd,'threshold',policy.volume_z_threshold))
   ON CONFLICT DO NOTHING;
 END IF;
 IF EXISTS(SELECT 1 FROM distribution_violations WHERE run_id=NEW.id) THEN
   INSERT INTO incidents(source_id,kind,severity,status,fingerprint,title,details)
   VALUES(NEW.source_id,'distribution_anomaly','warning','open','distribution:'||NEW.id,
     'Distribution change requires review',jsonb_build_object('runId',NEW.id))
   ON CONFLICT(fingerprint) WHERE status IN ('open','acknowledged') DO NOTHING;
 END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS validate_run_distribution ON ingestion_runs;
CREATE TRIGGER validate_run_distribution AFTER UPDATE OF state ON ingestion_runs
 FOR EACH ROW EXECUTE FUNCTION validate_run_distribution();
