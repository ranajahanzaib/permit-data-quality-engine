CREATE TABLE IF NOT EXISTS duplicate_reviews (
  id bigserial PRIMARY KEY,
  left_source_id text NOT NULL,
  left_record_id text NOT NULL,
  right_source_id text NOT NULL,
  right_record_id text NOT NULL,
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','confirmed_duplicate','legitimate_revision','related_distinct','conflicting_representation','dismissed')),
  score numeric(5,2) NOT NULL CHECK (score BETWEEN 0 AND 100),
  evidence jsonb NOT NULL DEFAULT '{}'::jsonb,
  algorithm_version text NOT NULL,
  notes text NOT NULL DEFAULT '',
  reviewed_by text,
  reviewed_at timestamptz,
  first_observed_at timestamptz NOT NULL DEFAULT now(),
  last_observed_at timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (left_source_id,left_record_id) REFERENCES canonical_permits(source_id,source_record_id) ON DELETE CASCADE,
  FOREIGN KEY (right_source_id,right_record_id) REFERENCES canonical_permits(source_id,source_record_id) ON DELETE CASCADE,
  CHECK (ROW(left_source_id,left_record_id) < ROW(right_source_id,right_record_id)),
  UNIQUE(left_source_id,left_record_id,right_source_id,right_record_id)
);
CREATE INDEX IF NOT EXISTS duplicate_reviews_status_idx ON duplicate_reviews(status,score DESC,last_observed_at DESC);
CREATE INDEX IF NOT EXISTS canonical_permits_permit_block_idx ON canonical_permits(municipality_id,lower(regexp_replace(coalesce(record #>> '{fields,permit_number}',permit_number,''),'[^[:alnum:]]','','g')));
CREATE INDEX IF NOT EXISTS canonical_permits_parcel_block_idx ON canonical_permits(municipality_id,lower(regexp_replace(coalesce(record #>> '{fields,parcel_identifier}',''),'[^[:alnum:]]','','g')));
