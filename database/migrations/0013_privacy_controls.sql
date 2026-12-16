CREATE TABLE IF NOT EXISTS privacy_policy (
  singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
  redacted_fields text[] NOT NULL,
  secret uuid NOT NULL DEFAULT gen_random_uuid(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO privacy_policy(singleton,redacted_fields) VALUES(true,ARRAY[
  'applicant_name','owner_name','contact_name','contractor_name','email','email_address',
  'phone','phone_number','telephone','mobile','ssn','social_security_number'
]) ON CONFLICT DO NOTHING;

CREATE OR REPLACE FUNCTION privacy_field_key(value text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT AS $$ SELECT lower(regexp_replace(value,'[^a-zA-Z0-9]','','g')) $$;
CREATE OR REPLACE FUNCTION privacy_field_hidden(field_name text) RETURNS boolean
LANGUAGE sql STABLE AS $$
  SELECT EXISTS(SELECT 1 FROM privacy_policy p,unnest(p.redacted_fields) f
    WHERE privacy_field_key(f)=privacy_field_key(field_name))
$$;
CREATE OR REPLACE FUNCTION privacy_redact_json(value jsonb) RETURNS jsonb
LANGUAGE plpgsql STABLE AS $$
DECLARE result jsonb;
BEGIN
  IF jsonb_typeof(value)='object' THEN
    SELECT coalesce(jsonb_object_agg(key,privacy_redact_json(val)),'{}'::jsonb)
      INTO result FROM jsonb_each(value) AS e(key,val) WHERE NOT privacy_field_hidden(key);
  ELSIF jsonb_typeof(value)='array' THEN
    SELECT coalesce(jsonb_agg(privacy_redact_json(val) ORDER BY ord),'[]'::jsonb)
      INTO result FROM jsonb_array_elements(value) WITH ORDINALITY AS e(val,ord);
  ELSE result := value;
  END IF;
  RETURN result;
END $$;
CREATE OR REPLACE FUNCTION privacy_public_record(value jsonb) RETURNS jsonb
LANGUAGE sql STABLE AS $$
  SELECT (value - 'fields' - 'unmapped_fields' - 'field_lineage' - 'permit_number') ||
    jsonb_build_object(
      'permit_number',CASE WHEN privacy_field_hidden('permit_number') THEN NULL ELSE value->'permit_number' END,
      'fields',privacy_redact_json(coalesce(value->'fields','{}'::jsonb)),
      'unmapped_fields','{}'::jsonb,
      'field_lineage',coalesce((SELECT jsonb_object_agg(key,val - 'original_value')
        FROM jsonb_each(coalesce(value->'field_lineage','{}'::jsonb)) e(key,val)
        WHERE NOT privacy_field_hidden(key)),'{}'::jsonb))
$$;
CREATE OR REPLACE FUNCTION privacy_public_violations(value jsonb) RETURNS jsonb
LANGUAGE sql STABLE AS $$
  SELECT coalesce(jsonb_agg(jsonb_build_object('rule_id',v->'rule_id',
    'rule_version',v->'rule_version','severity',v->'severity','field',v->'field',
    'resolution_status',v->'resolution_status')),'[]'::jsonb)
  FROM jsonb_array_elements(CASE WHEN jsonb_typeof(value)='array' THEN value ELSE '[]'::jsonb END) v
$$;
CREATE OR REPLACE FUNCTION privacy_public_id(source text, record_id text, permit text) RETURNS text
LANGUAGE sql STABLE AS $$
  SELECT CASE WHEN privacy_field_hidden('source_record_id') OR
    (privacy_field_hidden('permit_number') AND record_id=permit)
    THEN 'redacted-' || encode(sha256(convert_to(p.secret::text || ':' || length(source)::text || ':' || source || ':' || record_id,'UTF8')),'hex')
    ELSE record_id END FROM privacy_policy p WHERE singleton
$$;
CREATE OR REPLACE VIEW public_permits AS
 SELECT source_id,privacy_public_id(source_id,source_record_id,permit_number) AS source_record_id,municipality_id,
   CASE WHEN privacy_field_hidden('permit_number') THEN NULL ELSE permit_number END AS permit_number,
   content_fingerprint,mapping_version,contract_version,
   jsonb_set(privacy_public_record(record),'{source_record_id}',to_jsonb(privacy_public_id(source_id,source_record_id,permit_number))) AS record,
   privacy_public_violations(violations) AS violations,confidence,
   CASE WHEN privacy_field_hidden('latitude') OR privacy_field_hidden('longitude') THEN NULL ELSE geom END AS geom,
   first_seen_at,last_seen_at,last_run_id,raw_artifact_id,source_record_id AS internal_record_id
 FROM canonical_permits;

CREATE TABLE IF NOT EXISTS privacy_record_retention (
  source_id text PRIMARY KEY REFERENCES sources(id),
  retention_days integer NOT NULL CHECK (retention_days BETWEEN 1 AND 36500),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS privacy_source_deletions (
  source_id text PRIMARY KEY REFERENCES sources(id),
  requested_at timestamptz NOT NULL DEFAULT now(),
  completed_at timestamptz
);
CREATE OR REPLACE FUNCTION privacy_remove_versions() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  DELETE FROM canonical_permit_versions WHERE source_id=OLD.source_id AND source_record_id=OLD.source_record_id;
  RETURN OLD;
END $$;
DROP TRIGGER IF EXISTS privacy_remove_versions ON canonical_permits;
CREATE TRIGGER privacy_remove_versions AFTER DELETE ON canonical_permits
 FOR EACH ROW EXECUTE FUNCTION privacy_remove_versions();
CREATE OR REPLACE FUNCTION privacy_block_deleted_source() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF EXISTS(SELECT 1 FROM privacy_source_deletions WHERE source_id=NEW.source_id) THEN
    RAISE EXCEPTION 'source is subject to a deletion request';
  END IF;
  RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS privacy_block_deleted_source ON canonical_permits;
CREATE TRIGGER privacy_block_deleted_source BEFORE INSERT OR UPDATE ON canonical_permits
 FOR EACH ROW EXECUTE FUNCTION privacy_block_deleted_source();
DROP TRIGGER IF EXISTS privacy_block_deleted_source ON raw_artifacts;
CREATE TRIGGER privacy_block_deleted_source BEFORE INSERT ON raw_artifacts
 FOR EACH ROW EXECUTE FUNCTION privacy_block_deleted_source();
CREATE OR REPLACE FUNCTION privacy_block_reenable() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.enabled AND EXISTS(SELECT 1 FROM privacy_source_deletions WHERE source_id=NEW.id) THEN
    RAISE EXCEPTION 'source is subject to a deletion request';
  END IF;
  RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS privacy_block_reenable ON sources;
CREATE TRIGGER privacy_block_reenable BEFORE UPDATE OF enabled ON sources
 FOR EACH ROW EXECUTE FUNCTION privacy_block_reenable();
ALTER TABLE privacy_policy ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 1;
CREATE OR REPLACE FUNCTION privacy_bump_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.redacted_fields IS DISTINCT FROM OLD.redacted_fields THEN
    NEW.revision := OLD.revision+1;
    NEW.updated_at := now();
  END IF;
  RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS privacy_bump_revision ON privacy_policy;
CREATE TRIGGER privacy_bump_revision BEFORE UPDATE ON privacy_policy
 FOR EACH ROW EXECUTE FUNCTION privacy_bump_revision();
CREATE OR REPLACE FUNCTION privacy_invalidate_deleted_records() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  UPDATE privacy_policy SET revision=revision+1 WHERE singleton;
  RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS privacy_invalidate_deleted_records ON canonical_permits;
CREATE TRIGGER privacy_invalidate_deleted_records BEFORE DELETE ON canonical_permits
 FOR EACH STATEMENT EXECUTE FUNCTION privacy_invalidate_deleted_records();

-- Only the public projection is indexed for search.
CREATE EXTENSION IF NOT EXISTS pg_trgm;
DROP INDEX IF EXISTS canonical_permits_record_gin_idx;
CREATE TABLE IF NOT EXISTS public_permit_search (
  source_id text NOT NULL, source_record_id text NOT NULL, search_text text NOT NULL,
  PRIMARY KEY(source_id,source_record_id)
);
CREATE INDEX IF NOT EXISTS public_permit_search_text_idx
  ON public_permit_search USING gin(search_text gin_trgm_ops);

CREATE OR REPLACE FUNCTION privacy_sync_search() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  -- Serialize projection writes with policy replacements.
  PERFORM 1 FROM privacy_policy WHERE singleton FOR SHARE;
  IF TG_OP <> 'INSERT' THEN
    DELETE FROM public_permit_search WHERE source_id=OLD.source_id
      AND source_record_id=privacy_public_id(OLD.source_id,OLD.source_record_id,OLD.permit_number);
  END IF;
  IF TG_OP <> 'DELETE' THEN
    INSERT INTO public_permit_search(source_id,source_record_id,search_text)
    VALUES(NEW.source_id,privacy_public_id(NEW.source_id,NEW.source_record_id,NEW.permit_number),
      lower(concat_ws(E'\n',NEW.source_id,NEW.municipality_id,
        CASE WHEN privacy_field_hidden('permit_number') THEN NULL ELSE NEW.permit_number END)))
    ON CONFLICT(source_id,source_record_id) DO UPDATE SET search_text=excluded.search_text;
  END IF;
  RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS privacy_sync_search ON canonical_permits;
CREATE TRIGGER privacy_sync_search AFTER INSERT OR DELETE OR UPDATE OF
  source_id,source_record_id,municipality_id,permit_number ON canonical_permits
  FOR EACH ROW EXECUTE FUNCTION privacy_sync_search();

CREATE OR REPLACE FUNCTION privacy_rebuild_search() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  DELETE FROM public_permit_search;
  INSERT INTO public_permit_search(source_id,source_record_id,search_text)
    SELECT source_id,source_record_id,lower(concat_ws(E'\n',source_id,municipality_id,permit_number))
    FROM public_permits;
  RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS privacy_rebuild_search ON privacy_policy;
CREATE TRIGGER privacy_rebuild_search AFTER UPDATE OF redacted_fields ON privacy_policy
  FOR EACH ROW WHEN (OLD.redacted_fields IS DISTINCT FROM NEW.redacted_fields)
  EXECUTE FUNCTION privacy_rebuild_search();
DELETE FROM public_permit_search;
INSERT INTO public_permit_search(source_id,source_record_id,search_text)
  SELECT source_id,source_record_id,lower(concat_ws(E'\n',source_id,municipality_id,permit_number))
  FROM public_permits;
