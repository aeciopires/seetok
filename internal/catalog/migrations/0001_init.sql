-- SPDX-License-Identifier: GPL-3.0-only
-- seetok catalog schema 1 (release 1.0.0)

CREATE TABLE meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
) WITHOUT ROWID;

CREATE TABLE sources (
  id           TEXT PRIMARY KEY,
  tool         TEXT NOT NULL,
  kind         TEXT NOT NULL,
  path         TEXT NOT NULL,
  origin       TEXT NOT NULL,
  status       TEXT NOT NULL,
  format       TEXT NOT NULL DEFAULT '',
  tool_version TEXT NOT NULL DEFAULT '',
  detail       TEXT NOT NULL DEFAULT '',
  last_seen    INTEGER NOT NULL DEFAULT 0,
  last_stats   TEXT NOT NULL DEFAULT '{}',
  total_stats  TEXT NOT NULL DEFAULT '{}'
);

CREATE TABLE source_files (
  id         TEXT PRIMARY KEY,
  source_id  TEXT NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
  rel_path   TEXT NOT NULL,
  device     INTEGER NOT NULL DEFAULT 0,
  inode      INTEGER NOT NULL DEFAULT 0,
  size       INTEGER NOT NULL DEFAULT 0,
  mtime      INTEGER NOT NULL DEFAULT 0,
  offset     INTEGER NOT NULL DEFAULT 0,
  head_hash  TEXT NOT NULL DEFAULT '',
  wal_size   INTEGER NOT NULL DEFAULT 0,
  wal_mtime  INTEGER NOT NULL DEFAULT 0,
  high_water TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX source_files_source ON source_files(source_id);

CREATE TABLE snapshots (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  trigger     TEXT NOT NULL,
  status      TEXT NOT NULL,
  started_at  INTEGER NOT NULL,
  finished_at INTEGER,
  error       TEXT NOT NULL DEFAULT '',
  per_source  TEXT NOT NULL DEFAULT '{}'
);

CREATE TABLE projects (
  id   TEXT PRIMARY KEY,
  path TEXT NOT NULL
);

CREATE TABLE events (
  key            TEXT PRIMARY KEY,
  tool           TEXT NOT NULL,
  provider       TEXT NOT NULL,
  model          TEXT NOT NULL,
  model_raw      TEXT NOT NULL DEFAULT '',
  project_id     TEXT NOT NULL,
  session_id     TEXT NOT NULL,
  ts             INTEGER NOT NULL, -- unix milliseconds, UTC
  input          INTEGER NOT NULL,
  output         INTEGER NOT NULL,
  cache_read     INTEGER NOT NULL,
  cache_write_5m INTEGER NOT NULL,
  cache_write_1h INTEGER NOT NULL,
  reasoning      INTEGER NOT NULL,
  rio            INTEGER NOT NULL,
  ttl_known      INTEGER NOT NULL,
  web_search     INTEGER NOT NULL,
  web_fetch      INTEGER NOT NULL,
  tier           TEXT NOT NULL DEFAULT '',
  speed          TEXT NOT NULL DEFAULT '',
  geo            TEXT NOT NULL DEFAULT '',
  sidechain      INTEGER NOT NULL DEFAULT 0,
  ctx_peak       INTEGER NOT NULL DEFAULT 0,
  cost           INTEGER,
  rcost          INTEGER,
  price_status   TEXT NOT NULL,
  ptv            TEXT NOT NULL DEFAULT ''
);
CREATE INDEX events_ts ON events(ts);
CREATE INDEX events_tool_ts ON events(tool, ts);
CREATE INDEX events_model_ts ON events(model, ts);
CREATE INDEX events_project_ts ON events(project_id, ts);
CREATE INDEX events_session ON events(session_id);

CREATE TABLE event_origins (
  key          TEXT PRIMARY KEY REFERENCES events(key) ON DELETE CASCADE,
  source_id    TEXT NOT NULL,
  file_id      TEXT NOT NULL,
  offset       INTEGER NOT NULL,
  row_ref      TEXT NOT NULL,
  format       TEXT NOT NULL,
  tool_version TEXT NOT NULL,
  snapshot_id  INTEGER NOT NULL,
  collected_at INTEGER NOT NULL
);
CREATE INDEX event_origins_source ON event_origins(source_id);

CREATE TABLE rollup_hourly (
  bucket_utc          INTEGER NOT NULL, -- unix seconds of the UTC hour
  tool                TEXT NOT NULL,
  provider            TEXT NOT NULL,
  model               TEXT NOT NULL,
  project_id          TEXT NOT NULL,
  session_id          TEXT NOT NULL,
  events              INTEGER NOT NULL,
  input               INTEGER NOT NULL,
  output              INTEGER NOT NULL, -- billed output
  cache_read          INTEGER NOT NULL,
  cache_write_5m      INTEGER NOT NULL,
  cache_write_1h      INTEGER NOT NULL,
  reasoning           INTEGER NOT NULL,
  web_search          INTEGER NOT NULL,
  cost_pico           INTEGER NOT NULL,
  cost_unknown_events INTEGER NOT NULL,
  cost_partial_events INTEGER NOT NULL,
  PRIMARY KEY (bucket_utc, tool, provider, model, project_id, session_id)
) WITHOUT ROWID;

CREATE TABLE price_tables (
  version    TEXT PRIMARY KEY,
  layers     TEXT NOT NULL,
  applied_at INTEGER NOT NULL
);

CREATE TABLE currency_rates (
  code    TEXT PRIMARY KEY,
  per_usd TEXT NOT NULL,
  as_of   INTEGER NOT NULL,
  source  TEXT NOT NULL
);
