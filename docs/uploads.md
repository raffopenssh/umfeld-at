# Temporary uploads · positions in the find box

Two additions to the find box on `/`. Code: `ne_glyph_upload.go` (server), `geo_upload*.go`
(parsers, CRS, polygon build), `ne_glyph_upfind.go` (page: button, CSS, JS), `coord_parse.go`
(`/api/v1/coord`). Tests: `TestGlyphUpload*`, `TestGeoUpload*`, `FuzzGeoUpload`, `TestCoord*`.

## 1. Upload — your own outline, private until shared

**UX.** A paper clip (Lucide `paperclip`) in the open find box — empty, while a text is typed, and
in the add box; one or several files dropped anywhere on the page; a file or GeoJSON / KML / WKT text pasted into the box. Progress is the box itself: one
line of text and a 2 px bar on its lower edge (`reading … → uploading … 63 % → reading the outline …
→ name · area`), then the outline is selected like any other area and the card steps beside it.
Errors are one sentence in the box (tap to dismiss).
**Several files / the add box** (`upGo` → `upOne` per file → `upPlan`, pure, `TestGlyphUploadPlan`): every
file is its own request, its own sealed upload with its own codes, and its own tag in the box — there is
no batch endpoint. Several files combine (∪); in the add box (the **+**, or the emptied box over a
selection) they join what is selected by the joiner (∪ ∩ −); over an edited member the first takes its
place. ≤ 10 files per go (the server's burst per address); files that fail are named in a hint, the
rest are added. The card line reads *private · this browser
only* with the link icon, *remove*; **the link icon (card and tool bar) is the share link**: the
first click makes it, every click copies it; then the card says *shared by link* · *stop sharing*.

**Formats.** GeoJSON, KML, KMZ, GPX, WKT/EWKT, plain coordinate lists, zipped Shapefile (`.prj`
read), each optionally gzipped (text formats are gzipped by the page). Lines and points are
buffered; parts are unioned and simplified to ≤ 12 000 vertices. CRS: WGS 84, the Austrian MGI
systems (GK M28/M31/M34, BMN, Lambert), ETRS89 UTM 32/33, Web Mercator — detected from `.prj`,
`crs`, SRID or the coordinate range. Outside Austria → 422 with a sentence.

**Codes** (lowercase base32, no cookies):

| code | who has it | does |
|---|---|---|
| `uk_`+26 owner | the uploading browser only (localStorage `neg-up`); never in the address bar | read, share, unshare, delete |
| `u_`+16 handle | the address bar (`#adm=u_…`); a hash of the owner code | nothing: the server answers 403 |
| `ur_`+26 read | derived from the owner code; in the owner's export links | read |
| `us_`+26 share | minted on request, in the share link; revocable, a new one each time | read |

The page's one `fetch` swaps the handle for the owner code on same-origin API paths only
(`upSub`); export links carry the share or read code (`upX`).

**Server.** An upload is one more `adm` outline kind (`upload`): `glyph/admin/outline?c=` and
the unit stats (`neStatsUnitAdm`) dispatch on `neUpIsCode`. Peers never receive a code — an
upload unit sends them cell lists like a bbox unit. Routes: `POST|GET|DELETE
/api/v1/ne/glyph/upload[?c=&name=]`, `POST|DELETE /api/v1/ne/glyph/upload/share?c=<owner>`,
`POST /api/v1/ne/glyph/upload/name?c=<owner>&name=` (`neUpRename`: owner only — 403 for read / share codes;
rewrites the owner, read and share records, codes unchanged, drops cached masks).

**Rename in place.** In the card of an own upload the title is the field (`upTitle`, `upEdit` in
`ne_glyph_upfind.go`): tap the name or the pencil (in a combination every own upload in the title has its own — `upTitle` over the set's members; own = `upOwn`: by handle or by the share / read code of an upload this browser holds, since a shared upload's address carries `us_…`), F2 / Enter on the focused title; Enter or leaving the
field saves, Esc cancels; optimistic (`upName`), taken back when the server refuses; 16 px on touch (no
focus zoom); `recard` holds still while the field is in the card.

**As a selection in exports.** `neStatsUnitToken` writes an upload as `adm=<code>`, so `u=` works in masks,
`veil.geojson`, the `.qgs`, PMTiles and the tree routes like any other area. A cached mask revalidates every
upload code it names (`neUpGet`) — a revoked share ends at once. `neStatsLink` never writes a code; the
public jobs list shows `upload` in its place.

**API use** is documented for clients in `llm.txt` § *Your own area* (upload → codes → `stats/unit?adm=`,
`mvt/trees.geojson?adm=` = the area's trees as points, `sel=`, QGIS, PMTiles). `trees.geojson?adm=` takes any
adm code; membership = the unit's own (`unit.member` on the tree's res-12 cell centre), never cached per code.

**Security.** Store `data/uploads/` (0700): one AES-256-GCM sealed file per code, named by a
hash of the code, the key derived from the code — the disk alone opens nothing. Sliding TTL of
30 days after the last use (owner use also keeps its read/share copies); caps 5 000 files /
512 MB; body 8 MB, inflate 32 MB, 200 zip members, 1.5 M coordinates; 10 uploads then one per
20 s per client address; 3 parses at a time. Every answer to a request naming a code is
`private, no-store`, `Referrer-Policy: no-referrer`, noindex, without CORS (`apiMiddleware`), and
the request log masks codes (`neUpRedact`). `unit.key` in stats answers is the handle or
`upload`, never a code (`neUpKeyOut`). The tile warmer ignores hashes naming uploads. LRU 64,
line `ne_glyph_upload` on `debug/inflight`.

**Triage.** `ls data/uploads | wc -l`; `debug/inflight` → `ne_glyph_upload`; log lines
`glyph/upload`. Deleting `data/uploads/` loses every upload and nothing else.

## 2. Positions — whatever people paste

`GET /api/v1/coord?q=&near=lon,lat` (public, documented in `llm.txt`). The find box shows the
reading(s) as the only rows (pin icon, WGS 84 text, the system as sub-line); plain decimal
degrees are read in the page without a request (`crdLocal`), anything else that could be a
position (`crdMaybe`) is asked for once per text.

Read: decimal degrees (either order, decimal comma), degrees + minutes, DMS, hemisphere letters
and words (O = Ost), `geo:` URIs, map links (Google, Apple, OpenStreetMap, Bing, generic
`lat=&lon=`, our own `#pt=`), Plus codes (full; short ones completed from the Gemeinde / Bezirk
/ Land named after them, else from the view), UTM, MGRS/UTMREF, Maidenhead, Austrian grids by
name (`EPSG:n`, `M34`, `GK`, `BMN`, `Lambert`, `RW/HW`) and bare metre pairs — every Austrian
system that lands inside Austria is a row.

No keyed services: what3words is recognised and declined with a sentence. Short map links
(`maps.app.goo.gl`, `goo.gl/maps`, `g.co/kgs`, `maps.apple/p`, `osm.org/go`) are resolved by
reading ONE `Location` header from an allow-listed host — never followed, never fetched as a
page; one per 2 s per client address (`crdResolve`).
