# Cells in QGIS — vector tiles and offline archives

The land-use cell product (declared · observed · change · subsidy · LiDAR
statistics) as **H3 cell polygons with every attribute**, in two forms:

| Form | URL | Use |
|---|---|---|
| **QGIS project** | `{PUBLIC_URL}/api/v1/ne/mvt.qgs?bbox=w,s,e,n` (or `kg=`, `adm=`, `share=`) | **start here**: one small `.qgs` — double-click and QGIS opens on that view with the live cell layer styled and a legend, basemaps underneath |
| Vector tiles (MVT) | `{PUBLIC_URL}/api/v1/ne/mvt/{z}/{x}/{y}.pbf` | live layer, always current (what the project uses) |
| PMTiles archive | `{PUBLIC_URL}/api/v1/ne/pmtiles?bbox=w,s,e,n` (`&format=zip`: with style and project) | one file per area, works offline |
| **Cells as a plain vector layer** | `{PUBLIC_URL}/api/v1/ne/mvt/cells.geojson?bbox=w,s,e,n` (`&f=` the matching cells · `&f=…&veil=1` the rest) | one view as GeoJSON polygons with every attribute: identify, attribute table, **processing tools** (in the project, off at first) |
| Companion layers | `…/ne/mvt/ogc` (trees by extent, OGC API Features) · `…/ne/mvt/trees.geojson?bbox=` (or `?adm=<code>`: the trees of one area, an upload included) · `…/ne/mvt/trees/14/{x}/{y}.pbf` · `…/ne/mvt/relief/{z}/{x}/{y}.png` · `…/ne/mvt/pic/{declared\|observed\|sub\|subc\|roads\|trees\|treesh}/{z}/{x}/{y}.png` | what the page draws around the cells: tree crowns, hillshade, the page's own pictures (used by the project) |
| Style (QML) | `{PUBLIC_URL}/api/v1/ne/mvt.qml?for=tiles` / `?for=ogr` (`&share=` for a state of the page) | the legend alone, for a layer you added yourself / for an archive |

TileJSON: `/api/v1/ne/mvt.json` (lists every field). Zoom 9–15. Same data at the
same zoom in both forms; an archive is just the tiles of one box, packed. Tiles
are seam-free: a hexagon on a tile edge is in both tiles, QGIS clips it.

If you have a key, send it as a **header**: `X-Export-Key: <key>` or `Authorization:
Bearer <key>` (QGIS: an *HTTP header* authentication configuration on the
connection). A key does not belong in a URL or a file: links, tile URLs and project
files carry a **link token** instead (`lt=…`) — it counts for your key without
showing it, only for the table, the area or the download it was made for, and it
expires. The map's export menu writes link tokens into everything it hands out;
`POST {PUBLIC_URL}/api/v1/token` (see the API text) makes them for your own
URLs. `?key=…` on a URL still works for scripts and old projects. Anonymous use
works too — that is the demo budget. If a layer stops loading
(QGIS log: `429`), take a **free key**: `curl -X POST {PUBLIC_URL}/api/v1/key`, or on
the map *link ▾ → get a free key* and download the project again — a `.qgs` made
with a key carries a link token for its area on every layer. No sign-up; nothing about you or the key is
stored.

## Where the data comes from, by zoom

Zooms 9–11 (res 7–9) are read from a **national table** — every res-9 cell of
Austria folded once from the declared/observed product and the change log,
refreshed a few times a day. They answer instantly anywhere and carry the
declared, observed, diff and change aggregates — and the **trees** of every
hexagon (count, density, tallest, mean height, 5 m height bands), taken once per
generation from {OBS_NAME}'s national table. Zooms 12–15 come from the
detailed index of the area (built on first use, kept) and add the peer columns:
subsidy, LiDAR, Natura 2000. So an *overview* archive can span the whole country;
a *fine* archive is one area at a time.

## Detail by zoom

| zoom | H3 res | cell edge | what a feature is |
|---|---|---|---|
| 9 | 7 | ~1.2 km | aggregate: counts, percentages, dominant classes of the res-12 cells inside |
| 10 | 8 | ~460 m | aggregate |
| 11 | 9 | ~174 m | aggregate |
| 12 | 10 | ~66 m | aggregate |
| 13 | 11 | ~25 m | aggregate |
| 14–15 | 12 | ~9.4 m | the cell itself with all attributes |

Layer id is `cells`. Every feature carries `h3` (string) and `res`.

**res 12 (z ≥ 14) attributes** — `d` declared group, `dsh` declared share,
`as` observed verdict, `sub` subsidy class, `scov` subsidy cover, `n2k`/`n2kt`
Natura 2000 flag/type, `chg` change (confirmed/candidate), `cont`/`cont_open`
contribution counters, `het`, `edge`, `nutz`, `rd`/`rd_min` road distance,
`wat`/`wat_min` water distance, plus epochs `srtm_epoch`, `sub_year`,
`sub_release`. Trees: `tn` tree tops (LiDAR apices ≥ 3 m) in the cell, `ht` the
tallest and `ht_mean` their mean height (m). Field meanings and units match the filter grammar in
`/api/v1/docs/ne.md` and the unit-stats envelope (`/api/v1/docs/stats-envelope.md`).

**aggregates (z 9–13)** — `n` cells (`n_all`, `match_pct`, `approx`, `sample` with `f=`, see below), `area_ha`, `d` dominant declared group +
`d_pct`, `d_known_pct`, one `d_<group>_pct` per group, `o` dominant observed +
`o_pct`, `o_known_pct`, `diff_pct` (declared ≠ observed), `chg_conf`, `chg_cand`,
`chg_pct`, `sub_pct`, and the same epochs.

**trees, at every zoom** — one figure set from the country down to the cell,
the same apices throughout ({OBS_NAME}'s LiDAR tree tops ≥ 3 m; the national
sum equals its `/trees/stats`):

| attribute | meaning |
|---|---|
| `tn` | tree tops in the hexagon (z 14+: in the cell) |
| `tn_ha` | per hectare of the hexagon (aggregates) |
| `ht` | tallest tree, m |
| `ht_p90` · `ht_p25` | top height (9 of 10 tree tops stand below) and lower storey (a quarter stand below), m, from the band counts — the two figures the page's height colours (`;trees=h`) draw: close together = even-aged, far apart = layered |
| `mix` · `mos` · `sth` · `mos_year` | only with `?hm=1` on the tile address (a project from a `;trees=m` link sets it): height mosaic in % of what is usual at that altitude and stand height (low = neighbours alike, high = mixed), the measured ratio, stand height in m, flight year; no value = absent |
| `ht_mean` | mean tree height, m — exact from z 12; at z 9–11 from the band counts (± 0.3 m) |
| `tn_3` `tn_5` `tn_10` … `tn_50` `tn_55` | tree tops per height band: 3–5 m, 5–10 m, then 5 m steps, `tn_55` = 55 m and taller; a band without a tree is absent (aggregates) |

The bands add up to `tn`. At z 9–11 count, tallest and bands are {OBS_NAME}'s
own figures, hexagon for hexagon; from z 12 (and under a filter) count, tallest
and mean are exact and a band can be off by ~1 %: the height lists come in 0.5 m
steps, so tree tops exactly on a band edge are split 1/3 below · 2/3 above. Under a filter with a height term (`ht=30..`) the
aggregates count only the tree tops inside it, like the unit stats. Where an
area's height lists have not arrived yet (z 12+, minutes after first use) a
hexagon carries `tn` and `ht` only. A share of trees ≥ 30 m in QGIS:
`("tn_30"+"tn_35"+"tn_40"+"tn_45"+"tn_50"+"tn_55") / "tn"` with `coalesce(…,0)` around each band.

## Filtered layers — the map's veil in QGIS

Append `f=<expr>` — the same expression as the map's filter chips, `/api/v1/ne/filter`
and `/api/v1/ne/stats/unit` (`;f=` of a share link; the link ▾ menu writes it for
you) — and the layer holds only what the map leaves un-veiled:

| zoom | with `f=` |
|---|---|
| 14–15 (res 12) | exactly the matching cells; the rest is absent |
| 12–13 (res 10–11) | hexagons with ≥ 1 matching cell; aggregates over the **matching** cells; `n` = matching, `n_all` = every cell, `match_pct`, `area_ha` = the matching share of the hexagon |
| 9–11 (res 7–9) | the same, folded from the national 1-in-49 sample (one res-12 cell per res-10 cell): counts ×49, `approx=true`, `sample=49`; every term applies, `k>=` not |

`&veil=1` next to `f=` turns a tile into the **complement** — the cells the
filter leaves out (zoom 12+; empty below).

**A selection as the mask.** `u=<selection>` — the unit part of a share link:
`kg=67401`, `adm=61253`, `kg=67401;adm=PG555597879B` (their union), `sel=…` — keeps
only the cells **inside** it, by the very membership `/api/v1/ne/stats/unit` counts
(a cell belongs by its centre). Alone or next to `f=`: the layer is then the selection
inside the filter, the cells the map leaves un-veiled and the legend's bars count.
Zoom 12–15 are cell-exact; zoom 9–11 are folded from the 1-in-49 sample
(`approx=true`) because only cells know their membership. `&veil=1` with `u=` is
everything else — outside the selection or failing the filter — also without `f=`.
Without `f=` it answers at zoom 9–11 too: the hexagons whose sampled cells lie
mostly outside the selection.

**Everything an export hands out follows the selection**, so a project, an archive
or a copied URL made from a state of the map holds what the map shows un-veiled:

| export | with a selection |
|---|---|
| cell tiles `mvt/{z}/{x}/{y}.pbf?u=…` | the selection's cells (`&veil=1`: the rest) |
| tree tiles `mvt/trees/14/{x}/{y}.pbf?u=…` | the trees whose **cell** is in the selection |
| `mvt/trees.geojson?bbox=…&u=…` (or `u=` alone: the selection's own box, ≤ 40 km²) | the same trees as points |
| `mvt/ogc?u=…` (trees by extent) | the same trees; the canvas is cut to the selection's box first, every link of the source keeps `u=` |
| `mvt/cells.geojson?bbox=…&u=…` | the selection's cells of the view (`match=true`; `&veil=1`: the rest) |
| `pmtiles?kg=…` / `adm=…` / `share=#kg=…;adm=…` (or `bbox=…&u=…`) | an archive of the selection's cells only — not of its bounding box; the metadata records it (`selection`) |

A tree belongs by the cell its top stands in — the membership of the cell layer and
of the unit stats — so the crowns end exactly where the cells do; `f=` and `ht=`
apply on top, as before. A box outside the selection is answered empty. `u=` takes
one selection (a KG list, an area, their union, `sel=`); a single cell (`h3=`), a
box and an uploaded outline are not selections here — an archive of those stays
the box, the trees of an upload are `trees.geojson?adm=<code>`.

A project (`mvt.qgs?share=…`, also `kg=` / `adm=`) of a link with a selection carries
`u=` in its cell layer, its far-zoom matches, its veil, **its tree layers** (*… · in
the selection*) and its analysis layers (*Cells of the selection*). Without a filter
it gets a **Selection veil** over the pictures and the tree sheet, as the map veils
what lies outside; with a filter the same layer lies over the *Filter veil* at a
lighter weight, so what is outside the selection reads a step whiter than what merely
fails the filter inside it, and with a thin line along its edge (also over the photo).
The veils step back for the layers under them, by the page's own table: photo, tree
heights and roads stay legible. The *INVEKOS* fields lie over the filter veil, a little
fainter, unless the filter itself asks about subsidy data. The selection veil is a **polygon layer**: the selection's
own outline (`mvt/veil.geojson?u=…`, one polygon per area, exact at every scale), drawn
with QGIS's *inverted polygons* renderer — see [Veils as masks](#veils-as-masks). The project beside
an archive (`&format=zip`) reads the cut cells from the file and asks the live tree
layers with the same `u=`.

Not cut: the pictures (`mvt/pic/…`: land use, tree sheet, subsidy, roads) and the
relief — they are the map's background and lie under the veil. A set expression whose
outline cannot be composed falls back to hexagon veils (`u=…&veil=1` on the cell tiles,
one hexagon coarse far out).

`/api/v1/ne/mvt.json?f=…` is a TileJSON with the filter in its tile URL (for
MapLibre and scripts; QGIS wants the `{z}/{x}/{y}` template, the project carries
it); `/api/v1/ne/pmtiles?…&f=…` (or a `share=` whose hash
carries `;f=`) builds the archive of the matching cells only — its metadata records
the filter. Tiles of different filters are cached apart, so a filtered layer costs the
same as the plain one once rendered.

## Spikes and place names — the map's annotation layers

The map's two annotation sheets are layers of every export, as **points with fields**
(style them, label them, join them):

| Layer | What | Fields |
|---|---|---|
| **spots** — *Where the matches are* | a selection × filter result as the map's spike map: one point per place, the spike's height = the matching cells there | `cells`, `area_ha`, `h_max` (m, tallest tree — filters with a height term), `res` (H3 resolution of the place), `stand` (a connected stand, not a group), `rank` (1 = the fullest), `rel` (0…1 against the fullest), `name` (nearest settlement inside the place's own Gemeinde, else the Gemeinde), `exact` |
| **places** — *Place names* | the names a map of that zoom prints | `name`, `kind` (`toponym` · `gemeinde` · `kg`), `class` (`settlement` · `summit` · `area` · `water` · `glacier` · `field`), `rank` (0 = printed first), `elev` (m), `code` (Gemeinde / KG code) |

```
GET /api/v1/ne/mvt/spots.geojson?u=<selection>&f=<filter>     every level in one file; from_scale / to_scale = the map scales a level is for
GET /api/v1/ne/mvt/spots/{z}/{x}/{y}.pbf?u=…&f=…              the level of the zoom, layer "spots" (z 5–14)
GET /api/v1/ne/mvt/places.geojson?bbox=w,s,e,n                the names of a view (depth by its width; &r=0…8 sets it)
GET /api/v1/ne/mvt/places/{z}/{x}/{y}.pbf                     layer "places" (z 6–14), more names as the zoom closes in
```

`share=<the map's hash>` stands for `u=` + `f=`. Spots read a **finished count** and never
start one: `pending: true` (an empty collection) means the map has not counted this
selection × filter yet — open the link there, then reload. A large selection is first
answered from the 1-in-49 sample (`exact: false`, groups only) and turns exact when the
cell-exact pass has landed.

In the **project** the spikes are *Where the matches are · \<filter\>* (from `spots.geojson`:
one fetch, a rule shows the level of the map scale; a spike is a marker and would be cut at
a tile edge), the names are *Place names* (live tiles, labels only) plus *Place names of
this view (points)* in the vector group for the attribute table. Both start ticked when
the link carries `;spots` / `;names`. An **archive** holds them as its layers `spots` (the
stands) and `places` (its deepest zoom) in every tile of that zoom; the project beside it
reads both from the file and thins them by `rank` far out.

## QGIS — the project (recommended)

`{PUBLIC_URL}/api/v1/ne/mvt.qgs?bbox=15.02,47.20,15.06,47.24` — save, double-click.
Instead of `bbox=` give `kg=`, `adm=` (Gemeinde / Natura 2000 site) or **`share=` with
the landing page's hash**: the link ▾ menu → *QGIS → project* writes exactly that.
A share hash carries the view (`;at=`), the profile (`;v=obs`) and the overlays
(`;change ;diff ;trees ;subsidy ;roads ;relief ;ortho`), and the project mirrors
them: it opens on the same extent, with the same things switched on.

What is in the file (some tens of KB of XML, nothing downloaded in advance).
**Every layer of ours is fetched from this service** — cells, pictures, trees,
relief — with a link token on each URL if you had a key, so one identity covers
the whole map; without a key the same URLs work anonymously. The token is valid
around the view the project was made for (the view and about as much again on
every side, at least some 20 km) for three months; beyond that the layers go on
loading, anonymously — export the project again for another area. **Passing the
map on:** send the link of the view (the chain icon; it is also in *Project →
Properties → Metadata*), not the file — whoever opens the link exports a project
of their own. A file you forward keeps counting for you, within its area, until
it expires. Only the two foreign
basemaps (basemap.at, OpenStreetMap) are asked directly. Top to bottom:

- **Trees · crowns by height** — every tree as a ring of its crown, as on the
  page (on with `;trees`, visible below 1:34 000). From a `;trees=h` link the
  rings, the cell sheet and the far hexagons come in the page's height ramp
  for a light page (olive low → violet tall; 5 m classes, top height `ht_p90`
  for hexagons) over a ground veiled in the paper colour. Live tiles
  (`mvt/trees/14/{x}/{y}.pbf[?ht=lo..hi][&f=…]`, zoom 14 — zoom 12–14 with a height term from 40 m up —, layer `trees`): they load
  wherever the map goes. Identify a ring: `h` (m), `crown_d` (m), `crown_m2`,
  `species`, `vitality`. One legend entry per height band (3–5 · 5–15 · 15–25 ·
  25–35 · ≥ 35 m). In a filtered project the trees follow the filter as on the
  page (*… · in the filter*): a tree is there when the cell its top stands in
  passes (`f=`, the same cells as the veil), and a `ht` term limits the trees
  by their own height. The same holds for *Trees as points (current view)*.
  From a link with a selection both hold only the trees of the selection's
  cells (`u=`, *… · in the selection*).
- **Trees · every cell with a tree (as on the map)** — between the far
  hexagons and the rings (zoom 11, 1:272 900, up to 1:34 000): every cell that holds a
  tree top, coloured by its tallest tree — the page's own sheet as a picture
  (`mvt/pic/trees/{z}/{x}/{y}.png`; from a `;trees=h` link
  `mvt/pic/treesh/…` in the height ramp, with the layer *Tree heights · ground
  veil* under it). It lies right under the cell layer; with a filter the
  *Filter veil* lies over it, so a cell that fails the filter shows no tree,
  as on the page. The figures behind a pixel are the cell's `tn` and `ht`
  (identify the cell layer). A `503` + `Retry-After` means the tile's data is
  still being fetched — QGIS asks again on the next pan.
- **Roads and rail** — the page's road and rail ink as a picture
  (`mvt/pic/roads/{z}/{x}/{y}.png`, zoom 11–16), opacity from `;roads=<0.1–1>`.
- **Subsidy claims (INVEKOS)** — the claimed fields as the page draws them
  (`mvt/pic/sub/…`; under `;change` their lineage, `mvt/pic/subc/…`). Pictures
  only: the outlines themselves are not handed out. On with `;subsidy`.
- **Declared ≠ observed · marks as on the map** — the page's three corroborated kinds of difference, by its own rule
  (`mvt/pic/dif/{z}/{x}/{y}.png`, zoom 11–16; `mvt/pic/difraw/…` for `;diff=raw`). Solid marks up to zoom 15 (to about 1:13,000 on a 96 dpi canvas),
  rings and hatch from zoom 16, where the page changes too (about 2.5 m of ground per screen pixel). On with `;diff`. The outlines
  *declared ≠ observed (this cell, main use)* of the cell layer mark every cell whose main use differs, many more:
  they are off here, tick them to look at those (the offline archive, which has no pictures, uses them).
- **Terrain relief** — the hillshade of {OBS_NAME}, relayed
  (`mvt/relief/{z}/{x}/{y}.png`, zoom 10–17, native detail to 13; headers `X-Tileset-Version` and `ETag` — revalidate with `If-None-Match`; outside Austria and no data transparent; attribution: BEV ALS DTM (CC BY 4.0), border © OpenStreetMap contributors (ODbL)), flat ground re-centred on neutral grey (128) and
  blended *overlay* like the page (`?raw=1` = the tile untouched). On with `;relief`.
  The page's other relief modes are layers too, ticked by `;relief=bare`, `=traces`, `=slope` or `=height` (`:0.7` = strength):
  *Bare ground*, *Terrain traces* (`mvt/traces`, z 7–16), *Slope* (`mvt/slope`, z 7–13, six classes) and *Height*
  (`mvt/height`, z 7–13, terrain-RGB: metres = −10000 + value × 0.1; the colours span the ground of the saved view: *Properties › Symbology* to change). They lie under the veils and
  marks. Bare ground has fixed contrast here, the page sets it by the view.
  Once {OBS_NAME} offers its hillshade of the **1 m terrain model** the project holds two layers that hand over at
  1:100,000: *Terrain relief · 1 m, close in* and *Terrain relief · 25 m, far out*. The 1 m tiles (WebP, 512 px,
  zoom 12–16, light from four sides) are {OBS_NAME}'s, relayed like the 25 m ones under your key or link token
  (`mvt/ground/relief/{z}/{x}/{y}.webp?v=<version>`; one unit per tile). Flat ground is grey 180 there: the layer's
  brightness (54) and contrast (19) lift it to white, then it is *multiplied*, the same shading as on the page.
  *Slope* and *Terrain traces* get a 1 m layer the same way (`mvt/ground/slope`, `mvt/ground/traces`), *Height* reads
  `mvt/ground/height` (zoom 7–13), each from the day {OBS_NAME} has the whole country. No tile there = 204. With the current `v=` a tile
  is good for a year, without it for five minutes; a project made before a rebuild goes on with the new tiles.
- **Cells · click for details** — the live vector-tile layer
  (`mvt/{z}/{x}/{y}.pbf`, zoom 9–15, the filter `?f=` in the URL). **The layer
  for the identify tool ⓘ**: click a hexagon, every attribute. It also draws
  the outlines — *change · confirmed / candidate* (z ≥ 13; *in the area* on
  aggregates below), *declared ≠ observed*, *subsidy cells · class* (off) — the
  *trees · mean height* tint of the stocked hexagons (≥ 20 tree tops per ha) at
  zoom 9–10 (9–13 without the tree picture; the offline archive and the bare
  `.qml` colour each cell with `tn > 0` by its tallest tree `ht` instead), in the crowns' colours like the map's far-out sheet, and the group
  fills (*declared · group* by `d`, *observed · group* by `o`). While the
  pictures below are in charge the fills cover the aggregates up to zoom 10
  only (QGIS draws zoom 11 from 1:272 900 in); with a filter they paint the matching cells at every zoom. Styles run
  to zoom 24.
- **Filter veil** — only with a filter: the map's own veil as a picture
  (`mvt/pic/flt/{z}/{x}/{y}.png?f=…`, zoom 10–16): every cell that fails the
  filter whitened, cell for cell, from 1:400 000 in — the same pattern, edge
  and weight as on the page. The weight is the layer's opacity; change it
  there. The layer *Veiled cells · click for details* above it holds the
  veiled cells as clear vector tiles (`?f=…&veil=1`, from 1:140 000 in):
  identify one to see why it fails. As polygons: [Veils as masks](#veils-as-masks).
  With a filter that limits the trees, or a selection (any area, an upload
  included), the
  layer **Trees · crowns by height · all (under the veil)** keeps every crown
  in sight below the veil, as the map does; the crowns that pass lie on
  top in heavier rings, and no ring is drawn smaller than 1.3 mm. A height term from 40 m up
  (`ht>=43`) leaves few enough trees for the tree tiles to answer at zoom
  12–13 as well (`mvt/trees/12…14/…?ht=40..` and higher): the project then
  marks **every matching tree as a dot** out to 1:140 000.
- **Filter veil · far zooms** and **Cells in the filter · far zooms** — farther
  out than 1:400 000 (zoom < 10) a hexagon is an aggregate of 49 to 100 000
  cells: everything is whitened, and each hexagon that holds matching cells is
  a **dot at its centre whose area is the share that passes** (`match_pct`;
  never smaller than 0.7 mm), in the colours of the legend. Identify a dot for
  `n` of `n_all`. The cell layer itself starts at zoom 11 in a filtered project
  (one identify answer per click: the dot layer far out, the cell layer close up).
- **Vector data of this view (analysis)** — a collapsed group, all off at
  first. The view as **plain vector layers**, one fetch each (they do not grow
  when you pan): what the attribute table, *select by expression* and the
  processing tools accept — a vector-tile layer cannot be their input.
  - **Trees as points (current view)** — the trees as real points that
    **follow the map**: an OGC API Features source (`mvt/ogc`, collection
    `trees`) which QGIS reads by the canvas extent, page by page, into its own
    local cache — panning fetches the new part, nothing is downloaded twice.
    Visible below 1:15 000; a **graduated renderer on `h`** in the page's bands
    and greens (to recolour: *Layer styling → Colour ramp →* any ramp — the
    rings follow; the ring's diameter is the crown in metres on the ground).
    Fields: `id`, `name` (a label such as `26 m spruce`), `h` (m), `crown_d`
    (m), `species`, `vitality`, `frame` (a short token such as `p0`: which
    revision of the positions this copy shows — leave it alone, it travels
    back with an edit so the edit lands on the same tree). A `ht` term of the
    filter limits them.
    **To take trees into the field** (KML for Locus Map, GPX, GeoPackage, CSV):
    tick the layer, zoom to the stand, right-click → *Export → Save features
    as…* and tick *Extent → Map canvas extent*. The file holds what you see —
    roughly 400 bytes per tree as KML, so a view of a few hundred metres
    (thousands of trees) is a few MB; a whole municipality is not a field
    file. Keep `id` and the position unchanged: they are what names the tree
    when observations come back.
  - **Cells as polygons** — `mvt/cells.geojson?bbox=`, styled like the map
    (groups by the profile of the link, each fill shaded by the group's share;
    change; declared ≠ observed). Fields carry their label and unit as alias;
    extra fields `area_m2`, `lon`, `lat` (centre), `match`. With a filter this
    is **Cells in the filter** (`match=true`) next to **Cells outside the
    filter** (`…&veil=1`) — every cell of the view in exactly one, so
    *Intersection* with the first or *Difference* with the second cuts any
    layer (trees, your own polygons) to what the filter keeps. Resolution
    follows the view: the cells themselves up to 16 km², res-11 aggregates
    (*· 25 m*) up to 110 km², res-10 (*· 66 m*) up to 700 km² (`&res=10|11`
    asks for the coarser one; on aggregates a hexagon is in each layer with
    the cells of that side: `n`, `n_all`, `match_pct`); beyond that the layers
    are left out (`413`) — use an archive.
- **Land use · observed (LiDAR)** / **Land use · declared (register)** — the
  page's own cell picture (`mvt/pic/observed|declared/{z}/{x}/{y}.png`, zoom
  11–16; zoom 11 is zoom 12 halved): dominant group, shade = its share, the second group as an inner
  hexagon from 25 %. Opacities are the page's for the state of the link
  (profile, photo, subsidy); a weight set by hand (`;dec=0.4`, `;obs=0.6`) is taken as it is, and a covering relief
  mode then lies under the land use.
- **Aerial photo** — basemap.at's aerial image (CC BY 4.0; on with `;ortho`,
  opacity from `;ortho=<0.1–1>`).
- **Base map (OpenStreetMap)** — desaturated, on where the sheets above it are opaque: off with the photo and under the
  translucent sheets of `;change`, `;diff` and `;subsidy`, whose colours its streets and names would muddy.

    A tree on terrain too steep for a reliable height has `h` = null and says so in `h_note` (with the
    measured figure). It is drawn grey and no height window keeps it; `include_high_risk=1` or `hr=all` in
    the filter does. In the cell tiles `tn_high_risk` counts these trees: bands + `tn_high_risk` = `tn`.

Project CRS is Web Mercator (EPSG:3857); measurement units m / ha; attribution in
the project and layer metadata. Identify (ⓘ) a hexagon to read every attribute;
the *Layer styling* panel edits the rules (add your own on any field below).

### A layer by hand

1. *Layer → Add Layer → Add Vector Tile Layer* (or Browser panel → *Vector Tiles → New Generic Connection*).
2. Name: `umfeld-at cells`. URL:
   `{PUBLIC_URL}/api/v1/ne/mvt/{z}/{x}/{y}.pbf`
   Min zoom 9, max zoom 15. (A TileJSON URL is **not** accepted as the connection
   URL — paste the `{z}/{x}/{y}` template.)
3. Optional key: *Authentication* → add a configuration of type *HTTP header* with
   `X-Export-Key: <key>` (works everywhere, stays out of the project file's URLs).
   The tile URL the map copies (*link ▾ → tiles*) already ends in `?lt=…`, a link
   token for the area you were looking at — nothing else to configure.
4. Add; the layer opens on the whole world with one grey symbol — zoom to Austria
   (z ≥ 9) and load the style: *Layer styling → ⋯ → Load style* from
   `{PUBLIC_URL}/api/v1/ne/mvt.qml?for=tiles` saved as a file (add `&share=` with a
   hash to get its toggles pre-set). Or style by hand: `d` at z ≥ 14, `d` /
   `diff_pct` / `chg_pct` below; `res` tells aggregates (`res < 12`) from cells
   (`res = 12`).

Tiles are cached server-side; a tile whose source bins do not exist yet answers
`202` with a JSON progress body and `Retry-After` — QGIS retries by itself, the
area fills in within seconds to a minute. `/api/v1/ne/mvt/status?bbox=w,s,e,n`
tells you how much of an area is ready (`status: ready|warming|cold`, `eta_s`);
`&prepare=1` queues the missing parts before you open the layer.

**The trees by hand:** *Layer → Add Layer → Add WFS / OGC API Features Layer →
New*, URL `{PUBLIC_URL}/api/v1/ne/mvt/ogc` (with the *HTTP header* authentication of step 3 if you have a key,
`?ht=20..` for a height range, `&f=…` for the trees of the cells that pass a
filter, `&u=…` for the trees of a selection — percent-encode it: `u=adm%3D61253`), *Connect*, add `trees`, and tick *Only request
features overlapping the view extent*. Zoom in first: a box over 40 km² is
answered `413`. Outside QGIS it is plain GeoJSON:
`…/mvt/ogc/collections/trees/items?bbox=w,s,e,n&limit=10000` (+ `offset=`, or
follow the `next` link).

## QGIS — offline PMTiles

1. Request the archive once:
   `{PUBLIC_URL}/api/v1/ne/pmtiles?bbox=15.02,47.20,15.06,47.24`
   Instead of `bbox=` you can give `kg=`, `h3=`, `adm=` or `share=` exactly as for
   `/api/v1/ne/stats/unit` (a share hash with a view and no unit = that view; a KG,
   an area or a combined selection gives the archive of **its cells only**, see
   *A selection as the mask* — zoom 9–11 are then folded from the 1-in-49 sample), or
   **`bbox=austria`** for the whole country.
   `minz=`/`maxz=` (default 9–14) trim the zoom range; `maxz=11` is the overview
   (res 7–9, ~30 MB for all of Austria, built in seconds); `maxz=15` doubles the
   size at the top level.
   A small archive (a view, a KG) comes back as the file on the first request
   (well under a second). A big one shows a progress page that polls every
   second and turns into the download by itself (JSON for scripts: `202` +
   `Retry-After`); keep the URL. Limits for the fine zooms (z ≥ 12): ≤ 1500 km²
   and ≤ 20 000 tiles → `413` with a hint to split or use `maxz=11`. Archives
   stay 48 h. The landing page's link ▾ menu builds these URLs for you.
2. **Add `&format=zip`** (the link ▾ menu does) and the answer is a folder:
   `x.pmtiles`, **`x.qml`** — its style — and **`x.qgs`**, a project. Unpack, keep
   the three together. Add `&view=<share hash>` to style it by a state of the page.
   - Double-click `x.qgs`: the map as on the page, the cells read from the
     archive; trees, subsidy claims, roads, relief and photo are the live layers
     described above (they need a connection, the cells do not).
   - Or drag `x.pmtiles` into any project: QGIS applies the `.qml` of the same
     name — the same legend as rules (declared / observed groups, change,
     mismatch), not one flat symbol. Without the zip, save
     `{PUBLIC_URL}/api/v1/ne/mvt.qml?for=ogr` next to the archive under its name.
3. How QGIS reads it: there is no native PMTiles *vector-tile* source; the file
   opens through GDAL (≥ 3.8, in every QGIS ≥ 3.34) as a plain vector layer
   `cells` — one zoom level, the finest in the file by default (`maxz`, res 12
   with every attribute). Other zooms: *Add Vector Layer → open options*
   `ZOOM_LEVEL=11`, or a second archive with `maxz=11`.
4. **Tile seams.** A hexagon on a tile edge is stored in both tiles, and GDAL cuts
   each copy at the edge — with an outlined symbol the cut shows as a grid. The
   project opens the archive with the open option **`CLIP=NO`** (whole hexagons, no
   seam); when you add the file by hand set `CLIP=NO` in *Add Vector Layer → open
   options*. The `.qml` fills outline in their own colour, so a dragged-in archive
   shows no seam in the fills either. Edge cells are then listed twice (same `h3`).
5. The file also holds the TileJSON metadata (fields, bounds, attribution).

`/api/v1/ne/pmtiles/jobs` lists your recent archives (status, progress, size).

## Trees by email

The way back from a field trip: export the trees of a view, walk them with a
phone app, change what is wrong, mail the file. Each edit becomes a tree report
at {OBS_NAME} — the same reports the map's tree card sends.

1. **Subscribe once.** Ask for a key (`/api/v1/feedback`). From the address you
   will send from, mail **{TREES_MAIL}** with the subject `subscribe <your key>`.
   The answer explains the rest; it is the only mail that names the key.
   A key is personal: one that is already in use by another address is answered
   with what to do (`stop` from the old address, or ask for a key of your own).
2. **Export.** In QGIS save *Trees as points (current view)* as KML (or CSV).
   Locus Map and similar apps import the KML: each tree is a point named
   `26 m spruce`, its `id` / `h` / `species` in the description.
3. **Edit the name** of a tree — leave the table in the description alone, it holds the id:

   | Name | Report |
   |---|---|
   | `Fichte` · `Picea abies` · `Fi` | species (German, English, Latin, forestry code) |
   | `25 m` | height you measured or estimate |
   | `bhd 40 cm` | stem diameter |
   | `gefällt 2025` · `windwurf` · `tot` · `gebrochen` · `käfer` · `weg` | what happened since the flight, date optional (`2025`, `8.2025`, `14.8.2025`) |
   | `kein baum` | a mast or a pole, not a tree |
   | `gleicher baum` · `same tree` · `zwiesel` · `doppelt` | a second top of the tree beside it — one tree, several tops |
   | `passt` | the ring is this tree |

   Combine freely (`Fichte 25 m bhd 40 cm`). A new point of your own named
   `Eiche 15 m` adds a tree the map misses (when a tree stands at that spot the
   report goes to it). In a table (CSV, QGIS) the columns `species`, `height`,
   `dbh`, `state`, `date`, `note` are read as well.

   **Same tree.** A big crown often carries several tops. Name every extra top
   `gleicher baum`; it is bound to the tallest tree of the file whose crown
   touches it and that is not named so itself — so send the whole folder. One
   rule, the map's too: the taller top stays. If you named the taller one, the
   lower one is reported instead and the receipt says so. No tree beside it in
   the file → the row is refused. A top that readers merged is no longer in
   the next export (its crown is part of its tree's); on the map it stays as a
   dotted ring, and that is where *its own tree* undoes a merge.

   **Comment.** Type below the table in the description, or fill a `note`
   column: it becomes the tree's note at {OBS_NAME} (public — no names, no phone
   numbers; a value that looks like an e-mail address or a
   phone number is left out and the receipt counts it). Columns and fields
   that are not read (`Baumnummer`, `Pflege` …) travel in the note of every
   tree you edited, as `key: value · key: value`; on an untouched tree they
   are ignored, as are the fields a phone app adds (altitude, accuracy, time).
4. **Mail the file** to {TREES_MAIL} as `.kmz`, `.kml` or `.csv` — the whole
   folder, untouched points are ignored. A mail holds 1 MB: about 20 000 trees
   as KMZ (Locus Map: *export → KML, compress to KMZ*), about 800 as plain KML/CSV.
5. **Receipt.** One answer per mail: points, edits, unchanged, refused and why.
   A second one only when {OBS_NAME} refuses a row (an unknown species comes
   back with suggestions).

Subjects: `undo` + the same file takes its edits back · `help` · `stop` ends the
subscription. Only subscribed addresses are answered. Limits: 3 attachments per
mail, 20 000 points per file, a daily number of edits per key.

What a phone app does to the export (Locus Map): the fields move into an HTML
table in the description (still read), the placemark ids and the folder are
dropped, altitude and a timestamp are added, the CSV columns are `name, lat,
lon, alt, acc, time, desc, attachments, custom_coords`. Points carry no symbol
in the KML, so the app draws its default icon.

Nothing of this is kept here: no file, no tree, no report — a mail is deleted
when its receipt is out; of your address only a keyed hash stays, until `stop`.

## Notes

- Coordinates WGS 84 (EPSG:4326 source, Web Mercator tiles). Hex geometry is the
  exact H3 cell boundary.
- Tiles are gzip-encoded on the wire (`Content-Encoding: gzip`) — every tile client
  handles that; `curl --compressed` for scripts.
- Attribution: the BEV notice from `/api/v1/license`, {OBS_NAME},
  {SUB_NAME}, OpenStreetMap contributors, EEA Natura 2000. Include it on
  maps you publish.
- Over the demo limit: a free key (`POST /api/v1/key`, see the top of this page).
  Heavier use still: ask for a key via `/api/v1/feedback`; such keys get a daily budget suited to
  the work (`429` + `Retry-After` when spent, `403` outside the agreed area).

### Veils as masks

Both veils of a project are also **polygons**, so the selection and the filter can cut other data:

```
GET /api/v1/ne/mvt/veil.geojson?u=<selection>                 the selection's outline, one feature per area
GET /api/v1/ne/mvt/veil.geojson?bbox=w,s,e,n&f=<filter>[&u=]  the cells that pass (inside the selection with u=), dissolved
        &inverse=1                                           the complement instead: what the veil covers
```

- `u=` alone: the outline the map draws (municipality, district, state, protected area, upload: their own
  boundary; a cadastral municipality: the union of its cells). Properties `code`, `name`, `kind`, `area_ha`.
  A selection with `∩` / `−` is composed; `422` when that is not possible.
- `bbox=&f=`: one MultiPolygon of the matching 9 m cells (`cells`, `area_ha`, `filter`); with `u=` only the
  cells of the selection — **selection × filter, the combined mask**. Box ≤ 700 km² (`413` beyond; `503` +
  `Retry-After` while the area is being indexed).
- In the project: *Selection veil* is the first form; the layer *Selection × filter · outline (mask) · this
  view* (group *Vector data of this view*, unticked) is the second. Both are drawn with *inverted polygons*, so
  the layer's geometry is the kept part and the paint is the veil. Use the layer as the overlay of
  *Processing ▸ Clip* (keep) or *Difference* (cut away), as a mask in *Clip raster by mask layer*, for *Zonal
  statistics*, or as the atlas coverage layer of a print layout; switch the renderer to *Single symbol* to
  see the kept part itself.

### A sparse filter result at mid scales

Between 1:400 000 and 1:34 000 a cell is smaller than a pixel; the *Filter veil* picture shows each matching cell as a
hole grown to a visible size, exactly as the page does. Closer in, the cells and crowns themselves show; farther out, the far-zoom dots.
