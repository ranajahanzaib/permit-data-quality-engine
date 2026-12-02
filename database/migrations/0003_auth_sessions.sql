CREATE TABLE IF NOT EXISTS auth_sessions (
  token_sha256 text PRIMARY KEY CHECK (length(token_sha256)=64),
  username text NOT NULL,
  role text NOT NULL CHECK (role IN ('administrator','data_engineer','quality_reviewer','read_only_analyst')),
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS auth_sessions_expiry_idx ON auth_sessions(expires_at);
