ALTER TABLE canonical_permits ADD COLUMN IF NOT EXISTS raw_artifact_id bigint REFERENCES raw_artifacts(id);
CREATE INDEX IF NOT EXISTS canonical_permits_raw_artifact_idx ON canonical_permits(raw_artifact_id) WHERE raw_artifact_id IS NOT NULL;

-- Existing one-page runs can be linked without guessing a record's page.
WITH single_page_runs AS (
  SELECT run_id,min(id) AS artifact_id
  FROM raw_artifacts
  GROUP BY run_id
  HAVING count(*)=1
)
UPDATE canonical_permits p
SET raw_artifact_id=a.artifact_id
FROM single_page_runs a
WHERE p.raw_artifact_id IS NULL AND p.last_run_id=a.run_id;
