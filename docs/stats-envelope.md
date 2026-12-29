# Stats envelope — one row per spatial unit, three services

`stats-envelope/1` is the shared answer shape of

| service | endpoint | figures |
|---|---|---|
| umfeld-at | `GET {PUBLIC_URL}/api/v1/ne/stats/unit` | declared · observed · diff · change · subsidy · protection per H3 cell set, **plus the two peers' envelopes for the same unit** |
| {OBS_NAME} | `GET {OBS_WEB}/api/v1/stats/unit` | observed cover, consistency, terrain, heights, canopy, ALS epochs |
| {SUB_NAME} | `GET {SUB_API}/api/v1/stats/unit` | INVEKOS claims, classes, crops, lineage vs previous year, Gemeinde payments |

Same unit keys, same top level, flat scalar figures, so a spreadsheet row, an agent or a chart reads
any of the three — or all three through umfeld-at — without walking cells.

## 1. Unit keys

```
?kg=63330[,63331…]      5-digit KG code(s), ≤ 50 → one envelope per code ("units":[…] when > 1)
?h3=871e108d9ffffff     H3 cell, res 5–12: every res-12 descendant (the hierarchy is exact here)
?bbox=w,s,e,n           WGS84; cells whose centre lies inside (half-open); span ≤ 0.1°
```
umfeld-at additionally takes the landing page's own keys, so **the share link and the export are one
URL logic** — whatever `#…` a user copies from the map is a valid `share=` and vice versa:
```
?adm=61630              Gemeinde (5 digits, union of its KGs) · ?adm=606 Bezirk · ?adm=AT2205000  Natura 2000 site · ?adm=PA… / PG…  protected area (its H3 res-12 cell membership: cells whose centre lies inside)
?combine=1              several kg= / adm= units as ONE unit, their union (kind "combined", key "kg=a,b;adm=c")
?sel=PG555597879B.61253 areas combined by set operations: "," ∪ · "." ∩ · "-" − ; a KG is k<code> (kind "combined", key "sel=…")
?pt=15.1,47.12          the res-7 cell under a point
?share=%23kg%3D63330%3Bf%3Dforest   the map's hash verbatim (kg= h3= adm= pt= and f= are read, view tokens ignored)
?f=<expr>               the glyph filter (same grammar as /api/v1/ne/filter): figures cover the MATCHING cells,
                        unit_cells_n / unit_area_ha / unit_trees_n keep the whole unit; the peers are asked for the SAME matching
                        cells (§6 cell list), so srtm.* / sub.* are filtered too
```
**Combined units.** A `share=` naming several areas (`#kg=a,b;adm=c,d` — the map's combined selection) is
ONE unit: the union of their cells. Every cell counts once whatever the overlap — a KG inside a listed
Gemeinde adds nothing, a Natura 2000 site partly inside a listed KG adds only its part outside, two KGs
sharing a border cell hold it whole between them. So `area_ha` of a combination is never the sum of its
members' rows unless they are disjoint. `combine=0` keeps the members apart (one row each, overlaps in each).
A unit holds up to 300 KGs (a Bezirk fits, a Bundesland does not — pass its Bezirke).

**Set operations.** `sel=<run>((.|-)<run>)*` (as a parameter or inside `share=`) combines areas beyond the
union: a run is areas joined by `,` (∪), `.` intersects (∩), `-` takes off (−); no brackets — runs first, then
left to right. An area is `k<KG>` or any `adm` code. The answer is one row (`unit.kind` `combined`, `unit.key`
`sel=…`, `unit.name` with the signs). Membership is per cell and exact for shared cells: a cell on a KG border
is split by the KGs' shares and the expression is asked per share; an outline (protected area, Natura 2000
site, upload) owns the cells whose centre lies inside. So `A.B` and `A-B` add up to `A` in every figure, a
KG taken off its Gemeinde leaves exactly the other KGs, and two different KGs never intersect. Areas that
do not meet answer 404 `nothing left`.

**Exact and approximate.** A unit up to 48 bins (0.025°) is answered cell-exact at once; a combined unit is
measured by its members' boxes, not their hull (two small KGs far apart stay exact). A larger unit is
answered at once from the national 1-in-49 sample (`coverage.approx: true`) and — with or without `f=` — computed
cell-exact in the background (a single unit's table waits up to 12 s for it, so most answers are exact at once): `coverage.exact: "pending"` says so, the answer is not cacheable, and the same
URL returns the exact figures (no `approx`) a minute or so later.

## 2. Envelope

```json
{"schema":"stats-envelope/1","service":"umfeld-at",
 "unit":{"kind":"kg|h3|bbox|gemeinde|bezirk|natura2000|combined","key":"63330","name":"Kohlschwarz","bbox":[w,s,e,n],"res":12,"cells_n":52478,"area_ha":1593.37,"kgs":["63330"]},
 "source":"umfeld-at@ne-fidx1","epoch":"YYYY-MM",
 "coverage":{"complete":true,"cells_known":52478,"cells_total":52478,"bins":12,"bins_missing":0,"note":"…"},
 "filter":{"f":"d=wald","words":"forest","ignored":[],"note":"…"},          ← only with f=
 "figures":{ flat, dotted keys, scalars only — §3 },
 "peers":{"{OBS_NAME}":{ their envelope },"{SUB_NAME}":{ their envelope }},   ← umfeld-at only
 "attribution":"…","license":"CC-BY-4.0","computed_at":"YYYY-MM-DDThh:mm:ssZ","age_s":0,
 "link":"{PUBLIC_URL}/#kg=63330"}
```
Rules every service keeps: `figures` is **flat** (dotted keys), values are `number | string | bool | null`;
the unit is in the key suffix (`_ha _n _m _deg _pct _eur _year`); no data → `200` with
`coverage.complete=false` and empty figures (rows never break); `area_ha` and `cells_n` mean the same
thing everywhere (umfeld-at and the observed-layer peer agree cell for cell on `kg=` and `h3=` — same res-12 set, border
cells weighted by the KG share; {SUB_NAME} clips its own polygons, so its `area_ha` is the unit
polygon's, not a cell sum).

## 3. umfeld-at figures

```
cells_n area_ha cells_declared_n cells_observed_n            [unit_cells_n unit_area_ha unit_trees_n match_pct with f=]
declared_ha.<geb|bau|acker|gruen|wald|wasser|verkehr|alpen|sonst|undeclared>  declared.dominant     share-weighted from the declared view (log → bev → lu)
observed_ha.<same groups|unknown>                                                               share-weighted from the peer's observed rows
diff_ha.<consistent|forest_loss|forest_gain|sealed_new|structure_new|green_new|unknown>  diff.consistent_pct    register vs LiDAR, per cell today
change_n.<none|candidate|confirmed>  change_ha.<same>  change.log_versions  change.log_since   the register over time (confirmed = digest seen twice)
subsidy_ha.<acker|gruenland|alm|wein|dauerkultur|gloez|sonst>  subsidy.claimed_ha .claimed_pct .bio_ha .bio_pct .known_pct   INVEKOS class × claimed share per cell
natura2000_ha natura2000_pct  structures_n structures.cover_ha
terrain.elev_mean_m terrain.slope_mean_deg height.p90_mean_m canopy.cover_pct ndvi.mean       area-weighted means over cells with a value
trees_n                                              (exact 0.25 m heights where coverage.trees names the peer: ht>=45 leaves a 44.75 m tree out;
                                                     the map's card counts in 0.5 m steps, rounded to nearest, and takes it in)
                                                     tree apices (≥ 3 m) of the counted cells, each cell whole; under a height term (ht=, htmax=, hc=) only the apices inside it
trees.per_ha trees.height_mean_m trees.tallest_m     the same apices: per ha of area_ha, mean height (1 decimal), the tallest (0.25 m steps; not with coverage.approx)
trees_height_n.<3_5|5_10|10_15|…|50_55|55_up>        apices per height band (lo ≤ h < hi m) — the bands + trees_high_risk_n add up to trees_n
trees_high_risk_n                                    of trees_n: height uncertain — the crown stands on terrain too steep for "surface minus terrain" to be its height.
                                                     Counted as trees and in the mean, never in trees.tallest_m, the bands or a height term.
                                                     hr=all in f= (or &include_high_risk=1) takes these heights in
trees_owned_n                                        kg units: the apices of the cells this KG owns (a border cell belongs to ONE KG) — the count that adds up over KGs
                                                     kg= / h3= / bbox= units and every f= unit carry {OBS_NAME}'s own figures for the very same cells (exact heights;
                                                     coverage.trees names the source) — identical to srtm.trees*. A KG's trees_n counts border cells in every KG
                                                     touching them: sum trees_owned_n, not trees_n, over KGs. Other units (Gemeinde, Bezirk, site, combined) and any
                                                     unit while the peer is not asked or down: counted here from the cells' apex lists (0.5 m steps — count, mean and
                                                     tallest to that step, a band up to ~1 % off, absent while a cell's list is missing); srtm.trees_owned_n is then
                                                     the peer's sum over the KGs
kg.dominant kg.n kg.name gemeinde.code gemeinde.name bezirk.name bundesland.name             where the unit sits (h3 / bbox / Natura: the dominant KG)
```
Every per-cell number comes from the filter index bins (`/api/v1/ne/glyph/fidx`) joined with the cells'
declared/observed rows — `/api/v1/ne/filter`, the map's filter chips and this endpoint count the same
cells (exact H3 centres, exact cell areas).

Peer envelopes are passed through unchanged under `peers.<service>`. For a Gemeinde the peers answer
per KG; umfeld-at sums their additive figures (`_ha _n _eur`), recomputes `_pct` from `area_ha` and
drops means, codes and names (`coverage.note` says so; `units_n` counts the members).

## 4. Formats

```
format=json   the envelope (default); several units → {"schema","service","units":[…]}
format=flat   ONE flat object: unit.kind unit.key unit.name unit.bbox coverage.complete [filter] <figures> srtm.<key> sub.<key> link
format=csv    header row + one row per unit (text/csv, UTF-8, no BOM); every answer carries a telling file name (unit, filter, day); &download=1 makes it a download
keys=a,b      only these keys (prefix match: keys=declared_ha,srtm.cover_ha,sub.claimed)
peers=srtm,sub|none   which peers to ask (default both; none with f=)      year=   passed to {SUB_NAME}
```
Google Sheets: `=IMPORTDATA("{PUBLIC_URL}/api/v1/ne/stats/unit?kg=63330&format=csv")`
(the map's ▾ next to the link button copies this formula for the current view). Excel: Power Query →
From Web, same URL. Several KGs in one sheet: `kg=63330,63331,…` → one row each.

With a key: send it as the header `X-Export-Key`. A link or a sheet formula carries a **link
token**, not your key — the map's menu appends one (`&lt=…`) by itself; for your own URL,
`POST {PUBLIC_URL}/api/v1/token` with the header and `{"urls":["/api/v1/ne/stats/unit?kg=63330&format=csv"]}`
returns it. The token counts for your key for exactly that table (unit, filter, format) and
expires after about a year; a sheet with a lapsed or altered link keeps loading, as an anonymous
request (`X-Link-Token` names the reason).

Caching: `ETag`, `Cache-Control: max-age=600` (`no-store` while a bin is still building or a peer was
down), CORS `*`, gzip. First call on a cold area builds the index bins (seconds; a Gemeinde up to a
minute); afterwards milliseconds. Answers carry standard `RateLimit-*` headers.

## 5. Peer envelopes

Both peers answer the same keys (`h3= kg= bbox=`, and a cell list, §6) with the same envelope, `format=json|flat|csv`,
`keys=`, and an unknown unit → 200 with `coverage.complete=false`. The observed-layer peer
({OBS_NAME}) carries `source "{OBS_NAME}@<version>"`, `unit.res 12`, `unit.cells_n`, shared
`cover_ha.<geb..sonst>`, `consistency_ha/_n.<verdict>`, terrain, heights and `als.*`. The subsidy
peer ({SUB_NAME}) carries `source "invekos@<release>"`, `epoch` = claim year, `class_ha.<cls>`,
`top_snar.<1..5>.*`, `lineage_ha.<…>` and `gemeinde.*` from the Transparenzdatenbank (dominant
Gemeinde + `gemeinde.n` for units spanning several). umfeld-at calls them with a 5 s timeout,
≤ 2 req/s, memoised 10 min; a peer that is down shows as `peers.<service>.available=false` and the
row keeps the other columns.

## 6. Cell lists — a filtered unit at the peers

With `f=` umfeld-at knows the matching cells and the peers do not (the grammar spans all three
services' columns). So the peers are asked for an explicit cell set instead of a unit key:

```
POST {peer}/api/v1/stats/unit?format=json&unit=cells[&scale=49][&year=]
Content-Type: application/octet-stream · Content-Encoding: gzip
body (gzip'd):  "NEI1" · u32 n · n × u64 little-endian H3 res-12 cell ids, sorted ascending
```
The answer is the ordinary envelope over exactly those cells: `unit.kind="cells"`, `unit.key` =
a short hash of the list, `unit.cells_n` = n × scale, `unit.area_ha` = Σ cell areas × scale, every
`_ha`/`_n` figure summed over the listed cells (× `scale`), means and `_pct` unweighted by scale.
`scale` is 49 when the list is the national 1-in-49 sample (one res-12 cell per res-10 cell —
each listed cell stands for its 48 siblings; the peer may read the siblings' own rows instead of
multiplying if it prefers). Unknown cells are counted in `coverage.cells_known` only when the peer
holds a row; the border weighting of `kg=` does not apply (every listed cell counts 1). Limits:
≤ 1 M ids (8 MB raw), the usual rate limits. Ids are unique (duplicates are a client bug; peers
may drop them). A peer that needs time for a large list may answer `202` with
`{"status":"computing","retry_after_s":N}` and a `Retry-After` header; umfeld-at re-POSTs the same
body after that delay for up to ~25 s — or, when the 202 carries `unit.key`, polls
`GET …?unit=cells&key=<unit.key>[&scale=][&year=]` instead (same 200/202 answers, no re-upload;
a 400/404/405 on that form falls back to re-POSTing) — then reports `available=false` with
"still computing … retry in Ns" (a later call picks up the finished answer). A peer that does not
support cell lists answers 404/405/415 and umfeld-at reports `peers.<service>.available=false`
with the reason — it never substitutes the whole-unit envelope for a filtered one.
