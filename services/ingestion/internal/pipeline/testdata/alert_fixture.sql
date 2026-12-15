CREATE TABLE sources(id text PRIMARY KEY,provider text NOT NULL,enabled boolean NOT NULL DEFAULT true,created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE ingestion_runs(id uuid PRIMARY KEY,source_id text,mode text,state text,finished_at timestamptz,
  records_fetched bigint,pages_fetched bigint,metadata_sha256 text);
CREATE TABLE source_reliability_snapshots(id bigserial PRIMARY KEY,source_id text,observed_at timestamptz,dimensions jsonb,provisional boolean);
CREATE TABLE source_field_completeness_snapshots(id bigserial PRIMARY KEY,source_id text,run_id uuid,observed_at timestamptz,populated bigint,total bigint);
CREATE TABLE schema_snapshots(source_id text,schema_sha256 text,schema jsonb);
CREATE TABLE incidents(id bigserial PRIMARY KEY,source_id text,kind text,severity text,status text DEFAULT 'open',fingerprint text,
  title text,details jsonb DEFAULT '{}',opened_at timestamptz DEFAULT now(),updated_at timestamptz DEFAULT now(),
  assigned_to text,resolved_at timestamptz,UNIQUE(fingerprint,status));
