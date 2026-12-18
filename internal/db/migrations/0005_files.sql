-- Page permissions and page file storage (D43-D46).

-- Space separated app permissions of the page, e.g. "microphone". Empty = none.
ALTER TABLE pages ADD COLUMN allow TEXT NOT NULL DEFAULT '';
-- Per-page file storage limits in MB. NULL = the server default.
ALTER TABLE pages ADD COLUMN files_max_file_mb INTEGER;
ALTER TABLE pages ADD COLUMN files_max_page_mb INTEGER;

-- Files stored by a page at run time. The bytes are content blobs (blobs table).
CREATE TABLE page_files (
    page_id      INTEGER NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
    name         TEXT    NOT NULL,
    blob_sha256  TEXT    NOT NULL,
    size         INTEGER NOT NULL,
    content_type TEXT    NOT NULL,
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    PRIMARY KEY (page_id, name)
);
CREATE INDEX page_files_blob ON page_files(blob_sha256);
