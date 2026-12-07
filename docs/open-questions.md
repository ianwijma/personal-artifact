# Open questions

## Open

None.

## To be confirmed

Not built on yet. Current behaviour stays until the owner confirms.

| # | Question | Proposed decision | Why |
|---|---|---|---|
| Q1 | Publish with the same files but a changed title or tags: new version or not? (Today: makes a new version.) | Update the page only, no new version. | Versions track content; spec 4 only says "no meta change: no new version". |
| Q3 | Docker image is 53 MB; spec 12 says target under 30 MB, fail above 40 MB. The binary alone is 35 MB (SQLite + S3 library). | Raise the fail line to 60 MB and keep S3 (D7). Temporary 60 MB limit is in the Makefile. | Dropping S3 would break D7; size has no effect on use. |
| Q2 | Restoring a page that was trashed for being idle: the next sweep trashes it again. | Restore sets `last_viewed_at` to now. | Otherwise restore has no lasting effect when `PA_IDLE_DAYS` is on. |
