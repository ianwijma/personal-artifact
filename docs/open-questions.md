# Open questions

## Open

None.

## To be confirmed

Not built on yet. Current behaviour stays until the owner confirms.

| # | Question | Proposed decision | Why |
|---|---|---|---|
| Q1 | Publish with the same files but a changed title or tags: new version or not? (Today: makes a new version.) | Update the page only, no new version. | Versions track content; spec 4 only says "no meta change: no new version". |
| Q2 | Restoring a page that was trashed for being idle: the next sweep trashes it again. | Restore sets `last_viewed_at` to now. | Otherwise restore has no lasting effect when `PA_IDLE_DAYS` is on. |
