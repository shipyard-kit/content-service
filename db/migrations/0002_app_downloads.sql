-- Cumulative app download statistics (Cloudflare D1 / SQLite).
-- Direct sources: cf_dl (Cloudflare CDN), cn_cdn (Aliyun CDN), gh_release (GitHub Releases lifetime snapshot at day_utc='cumulative').
-- Reserved store sources: app_store, testflight, google_play, ms_store.

CREATE TABLE IF NOT EXISTS app_downloads_daily (
  app_id      TEXT NOT NULL,
  day_utc     TEXT NOT NULL,
  source      TEXT NOT NULL,
  downloads   INTEGER NOT NULL DEFAULT 0,
  updated_at  TEXT NOT NULL,
  PRIMARY KEY (app_id, day_utc, source)
);

CREATE INDEX IF NOT EXISTS idx_app_downloads_daily_day ON app_downloads_daily(day_utc);

CREATE TABLE IF NOT EXISTS app_downloads_totals (
  app_id          TEXT PRIMARY KEY,
  total           INTEGER NOT NULL DEFAULT 0,
  direct_total    INTEGER NOT NULL DEFAULT 0,
  store_total     INTEGER NOT NULL DEFAULT 0,
  breakdown_json  TEXT NOT NULL DEFAULT '{}',
  since_date      TEXT NOT NULL DEFAULT '',
  updated_at      TEXT NOT NULL
);
