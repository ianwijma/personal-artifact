CREATE TABLE page_data (
    page_id    INTEGER NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    key        TEXT    NOT NULL,
    value      TEXT    NOT NULL,
    updated_at INTEGER NOT NULL,
    rev        INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY (page_id, key)
);

CREATE TABLE secrets (
    id              INTEGER PRIMARY KEY,
    name            TEXT    NOT NULL UNIQUE,
    ciphertext      BLOB    NOT NULL,
    nonce           BLOB    NOT NULL,
    upstream_base   TEXT    NOT NULL,
    inject_kind     TEXT    NOT NULL CHECK (inject_kind IN ('header', 'query')),
    inject_name     TEXT    NOT NULL,
    inject_template TEXT    NOT NULL,
    rate_per_min    INTEGER NOT NULL DEFAULT 60,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);

CREATE TABLE secret_pages (
    secret_id INTEGER NOT NULL REFERENCES secrets(id) ON DELETE CASCADE,
    page_id   INTEGER NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    PRIMARY KEY (secret_id, page_id)
);
