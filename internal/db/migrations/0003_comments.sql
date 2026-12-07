ALTER TABLE pages ADD COLUMN viewer_comments INTEGER NOT NULL DEFAULT 0;

CREATE TABLE comments (
    id             INTEGER PRIMARY KEY,
    page_id        INTEGER NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    version_number INTEGER NOT NULL,
    parent_id      INTEGER REFERENCES comments(id) ON DELETE CASCADE,
    author_kind    TEXT    NOT NULL CHECK (author_kind IN ('owner', 'agent', 'viewer')),
    author_label   TEXT    NOT NULL,
    body           TEXT    NOT NULL,
    anchor         TEXT,
    state          TEXT    NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'resolved')),
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL
);
CREATE INDEX comments_page ON comments(page_id, id);
