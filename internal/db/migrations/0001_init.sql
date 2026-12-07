-- 0001_init: the full MVP schema (PLAN.md section 4).
-- All times are unix seconds (UTC).

CREATE TABLE user (
  id            INTEGER PRIMARY KEY,
  username      TEXT    NOT NULL UNIQUE,
  password_hash TEXT    NOT NULL,
  created_at    INTEGER NOT NULL
) STRICT;

CREATE TABLE session (
  token_hash TEXT    PRIMARY KEY,               -- sha256 of the cookie value
  user_id    INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  expires_at INTEGER NOT NULL
) STRICT;

CREATE TABLE api_key (
  id           INTEGER PRIMARY KEY,
  name         TEXT    NOT NULL,
  prefix       TEXT    NOT NULL UNIQUE,         -- shown in the UI to identify the key
  key_hash     TEXT    NOT NULL,                -- sha256 of the full key
  read_only    INTEGER NOT NULL DEFAULT 1 CHECK (read_only IN (0, 1)),
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER
) STRICT;

CREATE TABLE monitor (
  id                   INTEGER PRIMARY KEY,
  name                 TEXT    NOT NULL,
  type                 TEXT    NOT NULL CHECK (type IN ('http', 'tcp', 'ping')),
  target               TEXT    NOT NULL,        -- URL | host:port | host
  interval_s           INTEGER NOT NULL DEFAULT 60 CHECK (interval_s >= 10),
  timeout_s            INTEGER NOT NULL DEFAULT 10 CHECK (timeout_s >= 1 AND timeout_s < interval_s),
  retries              INTEGER NOT NULL DEFAULT 2 CHECK (retries >= 0),
  keyword              TEXT,                    -- http only
  ignore_tls           INTEGER NOT NULL DEFAULT 0 CHECK (ignore_tls IN (0, 1)),
  active               INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)),
  cert_expires_at      INTEGER,                 -- https only
  cert_alert_threshold INTEGER CHECK (cert_alert_threshold IN (14, 7, 1)),
  created_at           INTEGER NOT NULL,
  updated_at           INTEGER NOT NULL
) STRICT;

CREATE TABLE heartbeat (
  monitor_id INTEGER NOT NULL REFERENCES monitor(id) ON DELETE CASCADE,
  time       INTEGER NOT NULL,
  status     INTEGER NOT NULL CHECK (status IN (0, 1, 2)),  -- 0 down, 1 up, 2 pending (Kuma values)
  fail_count INTEGER NOT NULL DEFAULT 0,                    -- failures in a row; restores retries on restart
  latency_ms INTEGER,
  message    TEXT
) STRICT;

CREATE INDEX heartbeat_monitor_time ON heartbeat (monitor_id, time);

CREATE TABLE webhook (
  id         INTEGER PRIMARY KEY,
  name       TEXT    NOT NULL,
  url        TEXT    NOT NULL,
  secret     TEXT,                              -- optional HMAC-SHA256 secret
  active     INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)),
  created_at INTEGER NOT NULL
) STRICT;
