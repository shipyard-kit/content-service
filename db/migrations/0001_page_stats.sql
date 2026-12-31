-- Cumulative page view statistics for docs, blogs, and ebooks.
-- CN and EN pages are stored independently under their canonical URL paths.
-- Safe to apply idempotently on Cloudflare D1 (SQLite).

CREATE TABLE IF NOT EXISTS page_stats_daily (
    path       TEXT    NOT NULL,
    day_utc    TEXT    NOT NULL,
    source     TEXT    NOT NULL,
    views      INTEGER NOT NULL,
    updated_at TEXT    NOT NULL,
    PRIMARY KEY (path, day_utc, source)
);

CREATE INDEX IF NOT EXISTS idx_page_stats_daily_path
    ON page_stats_daily (path);

CREATE INDEX IF NOT EXISTS idx_page_stats_daily_day_utc
    ON page_stats_daily (day_utc);

CREATE TABLE IF NOT EXISTS page_stats_totals (
    path           TEXT    PRIMARY KEY,
    human_total    INTEGER NOT NULL DEFAULT 0,
    bot_total      INTEGER NOT NULL DEFAULT 0,
    ai_bot_total   INTEGER NOT NULL DEFAULT 0,
    crawler_total  INTEGER NOT NULL DEFAULT 0,
    breakdown_json TEXT    NOT NULL DEFAULT '{}',
    since_date     TEXT    NOT NULL DEFAULT '',
    updated_at     TEXT    NOT NULL
);
