CREATE TABLE IF NOT EXISTS monitors (
  id serial PRIMARY KEY,
  name varchar(200) NOT NULL,
  type varchar(20) NOT NULL,
  target varchar(2000) NOT NULL,
  interval_s integer NOT NULL,
  timeout_s double precision NOT NULL,
  enabled boolean NOT NULL,
  config json NOT NULL,
  status varchar(10) NOT NULL,
  last_checked_at timestamptz,
  created_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS check_results (
  id serial PRIMARY KEY,
  monitor_id integer NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
  ts timestamptz NOT NULL,
  ok boolean NOT NULL,
  latency_ms double precision,
  status_code integer,
  error text
);
CREATE INDEX IF NOT EXISTS ix_check_results_monitor_id ON check_results (monitor_id);
CREATE INDEX IF NOT EXISTS ix_check_results_ts ON check_results (ts);
CREATE TABLE IF NOT EXISTS daily_uptime (
  monitor_id integer NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
  day date NOT NULL,
  checks integer NOT NULL,
  up integer NOT NULL,
  PRIMARY KEY (monitor_id, day)
);
CREATE TABLE IF NOT EXISTS daily_visits (
  monitor_id integer NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
  day date NOT NULL,
  visits integer NOT NULL,
  views integer NOT NULL,
  PRIMARY KEY (monitor_id, day)
);
CREATE TABLE IF NOT EXISTS incidents (
  id serial PRIMARY KEY,
  monitor_id integer NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
  started_at timestamptz NOT NULL,
  resolved_at timestamptz,
  cause text,
  acknowledged boolean NOT NULL
);
CREATE INDEX IF NOT EXISTS ix_incidents_monitor_id ON incidents (monitor_id);
CREATE TABLE IF NOT EXISTS monitor_tags (
  id serial PRIMARY KEY,
  monitor_id integer NOT NULL REFERENCES monitors(id) ON DELETE CASCADE,
  tag varchar(50) NOT NULL,
  UNIQUE (monitor_id, tag)
);
CREATE INDEX IF NOT EXISTS ix_monitor_tags_monitor_id ON monitor_tags (monitor_id);
CREATE TABLE IF NOT EXISTS maintenance_windows (
  id serial PRIMARY KEY,
  monitor_id integer REFERENCES monitors(id) ON DELETE CASCADE,
  starts_at timestamptz NOT NULL,
  ends_at timestamptz NOT NULL,
  reason varchar,
  created_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS ix_maintenance_windows_monitor_id ON maintenance_windows (monitor_id);
CREATE TABLE IF NOT EXISTS notification_channels (
  id serial PRIMARY KEY,
  name varchar(200) NOT NULL,
  type varchar(20) NOT NULL,
  config json NOT NULL,
  enabled boolean NOT NULL,
  created_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS notification_log (
  id serial PRIMARY KEY,
  channel_id integer NOT NULL REFERENCES notification_channels(id) ON DELETE CASCADE,
  event varchar(50) NOT NULL,
  ok boolean NOT NULL,
  error text,
  ts timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS ix_notification_log_channel_id ON notification_log (channel_id);
CREATE INDEX IF NOT EXISTS ix_notification_log_ts ON notification_log (ts);
CREATE TABLE IF NOT EXISTS api_keys (
  id serial PRIMARY KEY,
  name varchar(200) NOT NULL,
  prefix varchar(8) NOT NULL,
  key_hash varchar(64) NOT NULL,
  created_at timestamptz NOT NULL,
  last_used_at timestamptz,
  revoked boolean NOT NULL
);
CREATE TABLE IF NOT EXISTS audit_log (
  id serial PRIMARY KEY,
  ts timestamptz NOT NULL,
  method varchar(10) NOT NULL,
  path varchar(2000) NOT NULL,
  status_code integer NOT NULL,
  actor varchar(200),
  client_ip varchar(255) NOT NULL,
  duration_ms double precision NOT NULL
);
CREATE INDEX IF NOT EXISTS ix_audit_log_ts ON audit_log (ts);
