# Decisions

Append only.

| # | Date | Decision | Written into |
|---|---|---|---|
| D1 | 2026-12-07 | Viewers: the owner, plus share links for others. Private by default. | docs/report.html |
| D2 | 2026-12-07 | Pilot plannotator/artifact-server before deciding to build. Done: ran v0.1.2 locally. | docs/report.html |
| D3 | 2026-12-07 | Build our own server. Do not adopt or fork artifact-server. | docs/report.html, docs/spec.md |
| D4 | 2026-12-07 | Server language: Go. | docs/report.html, docs/spec.md |
| D5 | 2026-12-07 | No login provider on the homelab. The gallery gets its own simple owner login; no OIDC for now. | docs/report.html, docs/spec.md |
| D6 | 2026-12-07 | Each page gets its own sub-address. Wildcard certificate comes from cert-manager with DNS, already available. | docs/report.html, docs/spec.md |
| D7 | 2026-12-07 | Default file storage: cluster volume. S3-style stays available as one setting. | docs/report.html, docs/spec.md |
| D8 | 2026-12-07 | Agents use CLI + skill only. No MCP server for now. | docs/report.html, docs/spec.md |
| D9 | 2026-12-07 | No gallery previews in release 1. Title and tags only. | docs/spec.md |
| D10 | 2026-12-07 | Replaces D6. Page link is `<domain>/page/<pageid>`. One domain, no sub-address per page, no wildcard certificate. User: "we are the ones using it, so we have control". Lead's reading (not the user's words): keep the cheap locked-frame header on page content by default, with a setting to turn it off. | docs/report.html, docs/spec.md |
| D11 | 2026-12-07 | Pages may load scripts only from the same CDN list as Claude (cdnjs, jsDelivr, unpkg, Tailwind CDN, jQuery) and fonts from Google Fonts. One setting to add sites or open it up. | docs/report.html, docs/spec.md |
| D12 | 2026-12-07 | A2UI (component-based pages) goes on the explore-later list. Not in release 1. | docs/report.html, docs/spec.md |
| D13 | 2026-12-07 | CLI install: GitHub releases plus `go install`. | docs/spec.md |
| D14 | 2026-12-07 | The skill publishes to the own server only when asked. It does not replace the built-in Artifact tool. | docs/spec.md |
| D15 | 2026-12-07 | Pages may load outside images and media and call outside websites for data. Only scripts and fonts are limited (D11). | docs/spec.md |
| D16 | 2026-12-07 | No build starts until the user has read docs/spec.md. | — |
| D17 | 2026-12-07 | Replaces D12. A2UI is dropped completely. Not needed. | docs/report.html, docs/spec.md |
| D19 | 2026-12-07 | Comments from share-link viewers: a per-page setting, off by default. | docs/spec.md |
| D20 | 2026-12-07 | New version while a page is open: show a reload bar, do not reload by itself. | docs/spec.md |
| D21 | 2026-12-07 | Version compare is Confluence-style: the page with added text marked green and removed text marked red. No image comparison, no headless browser. | docs/report.html, docs/spec.md |
| D22 | 2026-12-07 | Export uses the browser's own print (clean print view, save as PDF). No image export, no Chromium container. | docs/report.html, docs/spec.md |
| D23 | 2026-12-07 | Page data store: one shared store per page. No per-viewer data. | docs/spec.md |
| D24 | 2026-12-07 | Secret-hiding proxy works only when the owner is logged in. Shared viewers cannot use the key. | docs/spec.md |
| D25 | 2026-12-07 | The owner's own visits count as views. | docs/spec.md |
| D26 | 2026-12-07 | With viewer comments on, share-link viewers see all comments and can reply. | docs/spec.md |
| D27 | 2026-12-07 | Goal: reach an MVP as fast as possible with all milestones (M1-M7) implemented, so we can start using and testing it. Speed to a working whole comes before polish. | — |
| D28 | 2026-12-07 | Page identity: creating a page never takes a chosen ID; the server always returns a new random page ID. Updating an existing page needs that ID passed explicitly. Title, tags and files can all change under it. A change of only title, tags or expiry updates the page and makes no new version. (User: "when you create a page, you get an ID back. If you want to update an existing page, you need to pass the ID. The rest can all change.") | docs/spec.md, skill, README |
| D29 | 2026-12-07 | Restoring a page that was trashed for being idle resets its idle clock (`last_viewed_at` = now). | docs/spec.md |
| D30 | 2026-12-07 | Docker image size: fail line is 60 MB (was 40 MB). S3 support stays (D7). | docs/spec.md |
| D31 | 2026-12-07 | Three addresses per page, all with the same permissions: `/page/<id>` = framed view (app bar on top, page below; the default that `pa publish` prints and the gallery and share links open), `/full/<id>` = full page (page edge to edge with only a round menu button top right), `/embed/<id>/` = bare content with no app UI (what the frame loads; replaces the old raw `/page/<id>/`). | docs/spec.md, skill, README |
| D32 | 2026-12-07 | Both framed and full page are app-owned shells around the page in a frame, so every action works in both. Framed bar: its right-most button is "Full page". Full page: the button is a menu with the same actions plus "Framed view". The button does not need to be in the same spot in both views. | docs/spec.md |
| D33 | 2026-12-07 | Bar and menu actions. Everyone: title, version, comments, print, switch view, copy embed link. Owner also: overview, share (incl. public), versions with rollback and compare, trash, details. Owner and viewer get the same bar; the owner just has more options. The separate review screen folds into the comments panel. Look: dark, calm bar as in the approved mockups. | docs/spec.md |
| D18 | 2026-12-07 | Every feature in the report's features table is in scope for the product (Core, Next and Later rows alike), so the product is complete. | docs/report.html, docs/spec.md |
| D34 | 2026-12-13 | Mobile top bar (framed view): title, version pill and comments button stay visible; every other action sits in an overflow ("more") menu. All desktop functions stay reachable on mobile. (Mockup "A: Overflow menu".) | docs/spec.md |
| D35 | 2026-12-13 | Mobile comments: a bottom sheet with a collapsed composer that expands when tapped; the post bar stays visible above the keyboard. (Mockup "C: Sheet with collapsed composer".) | docs/spec.md |
| D36 | 2026-12-13 | Mobile, comment from selected text: a "Comment on selection" bar at the bottom of the screen while text is selected. The native selection menu stays; no custom selection. (Mockup "A: Bar at the bottom".) | docs/spec.md |
| D37 | 2026-12-13 | Replaces D9: the pages overview shows a preview image per page. | docs/spec.md; internal/gallery/templates/list.html (sandboxed frame), internal/content/page.go (preview not a visit) |
| D38 | 2026-12-13 | Admin area redesign follows mock-up direction C, "Sidebar gallery", on all screens (login, pages overview, page settings, trash, tokens, secrets): dark UI based on the viewer bar color `#1b1e25`, left sidebar for navigation, pages overview as a card grid (preview, linked title, views, updated date, version, tags, buttons Open page and Settings). | docs/spec.md; internal/gallery/ (templates, static/style.css) |
| D39 | 2026-12-13 | Project logo: "Page Monolith" (logo round 3, concept 6): one tall thick page standing on a base slab with LEDs at its foot, in the viewer bar colors (`#1b1e25` base, `#7aa2ff` accent). Replaces the blue "PA" square. | assets/icon.svg; internal/gallery/static/icon.svg; internal/content/shell/icon.svg; admin templates and viewer shell (logo, favicon) |
| D40 | 2026-12-13 | Every URL of an app-owned static file carries a hash of the file's content (`/static/style-<hash>.css`, `/_pa/assets/runtime-<hash>.js`), so a changed file gets a new URL and an unchanged file keeps its URL. Hashed URLs are served `immutable` for a year. No hand-kept version numbers. Stored markdown pages keep linking the plain `markdown.css` and `chroma.css`; the links are swapped for the hashed names when the page is served, and the plain names answer `no-cache`. Exception: the vendored mermaid file keeps its pinned release in the name. | docs/spec.md; internal/asset/; internal/gallery/; internal/content/; internal/runtime/; internal/diff/; internal/markdown/ |
| D41 | 2026-12-14 | Brave iOS bug brave-browser #62629 (fetch with a string URL fails in the sandboxed page iframe): worked around in the injected `runtime.js`, which turns string URLs into `URL` objects before calling fetch. The iframe sandbox stays without `allow-same-origin`. | internal/runtime/runtime.js |
| D42 | 2026-12-14 | A page can fetch its own files: every `/embed/` response carries `Access-Control-Allow-Origin: *` (never credentials) and answers `OPTIONS` preflights. Cause of "Load failed" on `fetch("status.json")` in every browser: the locked frame's opaque origin makes the page's own files cross-origin. The iframe sandbox stays without `allow-same-origin`. | docs/spec.md section 8; internal/content/page.go; skills/personal-artifacts/references/pages.md |
