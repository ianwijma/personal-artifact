CREATE TABLE tokens (
    id           INTEGER PRIMARY KEY,
    label        TEXT NOT NULL UNIQUE,
    prefix       TEXT NOT NULL,
    hash         TEXT NOT NULL,
    created_at   INTEGER NOT NULL,
    last_used_at INTEGER,
    revoked_at   INTEGER
);
CREATE INDEX tokens_hash ON tokens(hash);

CREATE TABLE sessions (
    id_hash      TEXT PRIMARY KEY,
    created_at   INTEGER NOT NULL,
    expires_at   INTEGER NOT NULL,
    last_seen_at INTEGER NOT NULL,
    user_agent   TEXT NOT NULL DEFAULT ''
);

CREATE TABLE pages (
    id                 INTEGER PRIMARY KEY,
    slug               TEXT NOT NULL UNIQUE,
    title              TEXT NOT NULL DEFAULT '',
    current_version    INTEGER NOT NULL DEFAULT 0,
    share_mode         TEXT NOT NULL DEFAULT 'private'
                       CHECK (share_mode IN ('private','link','password','public')),
    password_hash      TEXT NOT NULL DEFAULT '',
    share_epoch        INTEGER NOT NULL DEFAULT 1,
    expires_at         INTEGER,
    idle_exempt        INTEGER NOT NULL DEFAULT 0,
    trashed_at         INTEGER,
    trash_reason       TEXT CHECK (trash_reason IS NULL OR trash_reason IN ('manual','expired','idle')),
    last_viewed_at     INTEGER,
    created_at         INTEGER NOT NULL,
    updated_at         INTEGER NOT NULL,
    created_by_token   INTEGER REFERENCES tokens(id),
    updated_by_token   INTEGER REFERENCES tokens(id)
);

CREATE TABLE versions (
    id            INTEGER PRIMARY KEY,
    page_id       INTEGER NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    number        INTEGER NOT NULL,
    manifest_hash TEXT NOT NULL,
    kind          TEXT NOT NULL CHECK (kind IN ('html','markdown','site')),
    entry         TEXT NOT NULL,
    title         TEXT NOT NULL DEFAULT '',
    size_bytes    INTEGER NOT NULL DEFAULT 0,
    file_count    INTEGER NOT NULL DEFAULT 0,
    token_id      INTEGER REFERENCES tokens(id),
    created_at    INTEGER NOT NULL,
    UNIQUE (page_id, number)
);

CREATE TABLE version_files (
    version_id   INTEGER NOT NULL REFERENCES versions(id) ON DELETE CASCADE,
    path         TEXT NOT NULL,
    blob_sha256  TEXT NOT NULL,
    size         INTEGER NOT NULL,
    content_type TEXT NOT NULL,
    role         TEXT NOT NULL DEFAULT 'source' CHECK (role IN ('source','rendered')),
    PRIMARY KEY (version_id, path)
);
CREATE INDEX version_files_blob ON version_files(blob_sha256);

CREATE TABLE blobs (
    sha256     TEXT PRIMARY KEY,
    size       INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);

CREATE TABLE page_tags (
    page_id INTEGER NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    tag     TEXT NOT NULL,
    PRIMARY KEY (page_id, tag)
);
