-- Audit log of every owner-side change (D52). Kept forever (no pruning yet).
-- actor: "web" (owner session), "token:<label>" or "system" (sweeper).
-- slug stays after the page is purged; page_id then becomes NULL.
-- details: a JSON object. Never passwords, secret values, data values or token values.
CREATE TABLE audit_log (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    at      INTEGER NOT NULL,
    actor   TEXT    NOT NULL,
    action  TEXT    NOT NULL,
    page_id INTEGER REFERENCES pages(id) ON DELETE SET NULL,
    slug    TEXT    NOT NULL DEFAULT '',
    details TEXT    NOT NULL DEFAULT '{}'
);
CREATE INDEX audit_log_page ON audit_log(page_id, at);
CREATE INDEX audit_log_at ON audit_log(at);
CREATE INDEX audit_log_slug ON audit_log(slug, id);
