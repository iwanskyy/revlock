CREATE TABLE IF NOT EXISTS projects (
  id TEXT PRIMARY KEY,
  token_hash TEXT NOT NULL,
  sentry_key TEXT NOT NULL,
  webhook_secret TEXT NOT NULL,
  bytes INTEGER NOT NULL DEFAULT 0,
  quota INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);
-- The second key of a project, which can only read.
CREATE TABLE IF NOT EXISTS viewers (
  project_id TEXT PRIMARY KEY,
  token_hash TEXT NOT NULL
);
-- Reports about security holes, sent from /security.
CREATE TABLE IF NOT EXISTS reports (
  id TEXT PRIMARY KEY,
  text TEXT NOT NULL,
  reply_to TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
-- Closed: nothing writes here since Revlock has no paid plans. The nightly job clears what is left.
CREATE TABLE IF NOT EXISTS waitlist (
  email TEXT PRIMARY KEY,
  plan TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  removal_hash TEXT
);
CREATE TABLE IF NOT EXISTS links (
  id TEXT PRIMARY KEY,
  token_hash TEXT NOT NULL UNIQUE,
  pubkey TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS webs (
  id TEXT PRIMARY KEY,
  link_id TEXT NOT NULL,
  token_hash TEXT NOT NULL UNIQUE,
  expires_at INTEGER NOT NULL DEFAULT 0, -- 0 for a browser that has been let in, a time for a link nobody opened yet
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_webs_link ON webs(link_id);
CREATE TABLE IF NOT EXISTS pair_codes (
  hash TEXT PRIMARY KEY,
  link_id TEXT NOT NULL,
  expires_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS grants (
  id TEXT PRIMARY KEY,
  link_id TEXT NOT NULL,
  name TEXT NOT NULL,
  host TEXT NOT NULL,
  code_hash TEXT UNIQUE,
  code_expires INTEGER NOT NULL,
  challenge TEXT NOT NULL,
  redirect_uri TEXT NOT NULL,
  access_hash TEXT NOT NULL DEFAULT '',
  access_expires INTEGER NOT NULL DEFAULT 0,
  refresh_hash TEXT NOT NULL DEFAULT '',
  prev_hash TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  used_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_grants_link ON grants(link_id);
CREATE INDEX IF NOT EXISTS idx_grants_access ON grants(access_hash);
CREATE INDEX IF NOT EXISTS idx_grants_refresh ON grants(refresh_hash);
CREATE INDEX IF NOT EXISTS idx_grants_prev ON grants(prev_hash);
