ALTER TABLE pages ADD COLUMN share_expires_at INTEGER;
ALTER TABLE pages ADD COLUMN views_total INTEGER NOT NULL DEFAULT 0;

CREATE TABLE page_views_daily (
    page_id INTEGER NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    day     TEXT    NOT NULL,
    views   INTEGER NOT NULL DEFAULT 0,
    uniques INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (page_id, day)
);
