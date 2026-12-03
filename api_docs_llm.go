// api_docs_llm.go — /api/v1/docs/llm.txt: the SHORT guide every agent reads first.
//
// One idea: AREA × FILTER → OUTPUT, with a worked example, the upload flow and the free key.
// Rules for editing: one line per call, no answer shapes beyond the fields a caller needs to
// go on, no history, no rationale. Detail belongs in /api/v1/docs/reference.txt
// (publicRefTemplate + the NE section) and the .md docs; a new capability = one line here
// + its long form there. The field list ({FILTER_REF}) and the method note ({METHOD}) are
// generated, so they cannot drift from the page. TestLLMGuide keeps it short and whole.
package main

const publicLLMTemplate = `# umfeld-at — land use, trees, terrain, subsidies and change for ANY area of Austria, cell by cell — stage: {STAGE}
base {BASE} · this guide /api/v1/docs/llm.txt · long form of every call /api/v1/docs/reference.txt · licences /api/v1/license
JSON · CORS * · gzip · ETag. No key, no login. Hit a limit (429)? POST /api/v1/key → free key (§6). Stage {STAGE}: {STAGE_NOTE}.

## 1 What it holds

Austria as H3 res-12 cells (~300 m² each, 278 M). Per cell ~60 values:
  declared use (official cadastre, BEV) · observed use (LiDAR + satellite) · the verdict between the two · change between monthly digests
  every tree top ≥ 3 m (height, crown, species) · object and structure heights · slope, aspect, elevation · canopy, NDVI, forest loss
  INVEKOS subsidy claim (class, crop, organic, lineage) · Natura 2000 · distance to road / water, remoteness
One question = AREA (§2) × FILTER (§3) → OUTPUT (§4). The map at GET / is the same question written as a URL hash (§5).
Beside the cells: what is around a POINT — municipality, land price, protection, OSM proximity, place names, law (§7).

## 2 AREA — one of

  kg=67401[,67404]     Katastralgemeinde, 5 digits
  adm=<code>           Land 6 · Bezirk 612 · Gemeinde 61253 · Natura 2000 site AT2210000 · protected area PA…/PG… · your upload ur_…
  sel=<expr>           set operations on those codes:  ,  ∪   .  ∩   -  −   (∪ binds first, then left to right; a KG is k67401)
                       sel=PG555597879B.61253 park zone inside a Gemeinde · sel=61253-k67401 · sel=ur_….AT2210000 your area inside a site
  h3=<cell, res 5–12> · bbox=w,s,e,n (≤ 0.1°) · pt=lon,lat (its res-7 cell)
  share=<map hash>     a map link's hash verbatim, URL-encoded: its area AND its filter

Name → code
  GET /api/v1/ne/glyph/admin?q=gesäuse            → results[{c, n, kind, t, ha, bbox, parent, zone}]  Land · Bezirk · Gemeinde · Natura 2000 · protected areas + zones
  GET /api/v1/lookup?q=admont&type=kg             → data[{code, name, gemeinde_code}]                 KGs (without type: + PLZ, Ortschaft, Gemeinde)
  GET /api/v1/addresses/search?q=hauptstr 12 linz → results[{label, lon, lat}]                        2.5 M addresses, typo-tolerant
  GET /api/v1/toponyms/search?q=Hochtor           → peaks, waters, huts, field names with lon, lat
  GET /api/v1/coord?q=<anything pasted>           → results[{lon, lat}]   degrees, DMS, map links, Plus codes, UTM/MGRS, Austrian grids

Your own polygon (no key, no account)
  POST /api/v1/ne/glyph/upload?name=<label>   body = the file: GeoJSON · KML/KMZ · GPX · WKT · lon,lat lines · zipped Shapefile (≤ 8 MB, CRS detected,
                                              lines/points buffered, parts unioned, must lie in Austria)
       → 201 {"r":"ur_…", "c":"uk_…", "ha", "bbox"}     r = READ code: use it as adm=ur_… or inside sel= · c = OWNER code: keep it secret
  POST   /api/v1/ne/glyph/upload/share?c=uk_…  → {"s":"us_…"} a read code to hand on (DELETE the same URL revokes it)
  GET    /api/v1/ne/glyph/upload?c=<code>      the outline back as GeoJSON     DELETE …?c=uk_…  removes it
  Sealed under its code, deleted 30 days after the last use; 422 = unreadable or outside Austria; several areas = several uploads, joined in sel=.

## 3 FILTER — f=<expr>, the same text everywhere (URL-encode > and =)

  f = group(,group)*   group = term(|term)*      , AND · | OR
  term: field>=n · field<=n · field=lo..hi · field=a+b (set) · field (flag) · field=unk (no value) · k>=n (match clusters ≥ n cells)
  words expand (forest, steep, giants, organic, remote, protected, changed …); unknown terms come back in ignored[], never an error.
  ht>=40 · d=wald,sl>=20,as=s+sw+se · n2k,scov>=50 · d=acker+gruen,sub=none · ver=forest_loss|loss>=2020 · hb>=12,rd>=250
  Fields (plane ext = extended; live catalogue with national histograms: GET /api/v1/ne/filter/fields):
{FILTER_REF}
## 4 OUTPUT — what to ask for an AREA (+ f=)

  figures   GET /api/v1/ne/stats/unit?<area>[&f=][&format=json|flat|csv][&keys=<prefix>,…]
            ONE ROW: cells_n area_ha unit_area_ha match_pct · declared_ha.<use> observed_ha.<use> diff_ha.<verdict> change_ha.<state> ·
            trees_n trees.per_ha trees.height_mean_m trees.tallest_m trees_height_n.<band> · canopy.* height.* terrain.* ndvi.* ·
            subsidy_ha.<class> subsidy.claimed_pct natura2000_ha · peers' own figures as srtm.* / sub.* · unit.bbox · link (the map)
            kg=a,b = one row each; sel=/share= = one row. csv is ready for =IMPORTDATA. A very large unit answers from a 1-in-49
            sample first (coverage.approx=true) and cell-exact a minute later. Columns: /api/v1/docs/stats-envelope.md
  count     GET /api/v1/ne/filter?bbox=|kg=|adm=&f=                  → {cells, match, ha, by_d}   how much matches, fast (box ≤ 2.5°)
  cells     GET /api/v1/ne/filter?bbox=<≤0.1°>&f=&format=h3|cells|geojson      the matching cells: ids / hexagons
            GET /api/v1/ne/mvt/cells.geojson?bbox=&f=[&u=<area>]     hexagons with EVERY field per cell (≤ 16 km²; &res=11 ≤ 110, &res=10 ≤ 700 km²)
            GET /api/v1/ne/cell/{h3} · /api/v1/ne/cells?bbox=|ids=|lon=&lat=    the stored declared / observed rows
  trees     GET /api/v1/ne/mvt/trees.geojson?bbox=|adm=[&ht=lo..hi][&f=][&u=<area>]   points {h, crown_d, crown_m2, species, vitality, frame}
            box ≤ 40 km² (413 above): cut unit.bbox into boxes and pass u=<area> with each, or page
            GET /api/v1/ne/mvt/ogc/collections/trees/items?bbox=&ht=&u=&limit=&offset=      (OGC API Features, next links)
  one spot  GET /api/v1/ne/where?pt=lon,lat[&f=]&format=txt          every value of that cell, and term by term why f does or does not match
  change    GET /api/v1/ne/stats?kg=|gemeinde=|district=|state=      confirmed change of the declared use over time (by day, by pass)
  for GIS   GET /api/v1/ne/mvt.qgs?<area>[&f=]  a QGIS project · /api/v1/ne/pmtiles?<area>[&f=]  offline archive (202 + progress until built)
            tiles /api/v1/ne/mvt/{z}/{x}/{y}.pbf[?f=&u=] · TileJSON /api/v1/ne/mvt.json[?f=] — /api/v1/docs/qgis-layer.md
  <area> = kg= | adm= | sel= | h3= | bbox= | share= (§2).   u=<area> = the same text as ONE url-encoded value: u=sel%3DPG555597879B.61253

Worked example — "trees of 40 m and more in the Bewahrungszone of Nationalpark Gesäuse inside the Gemeinde Admont"
  1 codes    GET /api/v1/ne/glyph/admin?q=gesäuse bewahrungszone → c=PG555597879B      GET /api/v1/ne/glyph/admin?q=admont → c=61253
  2 figures  GET /api/v1/ne/stats/unit?sel=PG555597879B.61253&f=ht%3E%3D40&format=flat
             → cells_n 598 of unit_cells_n 48119 · area_ha 18.2 of 1464.8 · trees_height_n.40_45 … · declared_ha.wald · unit.bbox (format=json)
  3 trees    GET /api/v1/ne/mvt/trees.geojson?bbox=14.62,47.53,14.70,47.58&u=sel%3DPG555597879B.61253&ht=40..     (one ≤ 40 km² piece of unit.bbox)
  4 cells    GET /api/v1/ne/mvt/cells.geojson?bbox=14.62,47.53,14.66,47.56&u=sel%3DPG555597879B.61253&f=ht%3E%3D40
  5 the map  {BASE}/#sel=PG555597879B.61253;full;trees=h;f=ht>=40      6 QGIS  /api/v1/ne/mvt.qgs?sel=PG555597879B.61253&f=ht%3E%3D40
  Own polygon instead: curl --data-binary @area.kml '{BASE}/api/v1/ne/glyph/upload?name=a' → r, then adm=ur_… (or sel=ur_….61253) in steps 2–6.

## 5 The map is a URL — {BASE}/#<area>;<token>;…   (set location.hash; no clicks needed)

  area    kg= · adm= · sel= · h3= · pt=lon,lat · q=<name> (first hit)                 unions also as kg=a,b;adm=c
  layers  v=obs (observed instead of declared) · change · diff (register vs LiDAR) · subsidy · trees | trees=h (height colours) · relief · ortho · roads
  filter  f=<expr> (§3) — cells that fail are veiled, the card counts the rest
  view    full (res-12 tiles) · screen · z=<zoom> · at=x,y,zoom · open (card expanded)
  {BASE}/#sel=PG555597879B.61253;full;trees=h;f=ht>=40 · /#kg=63349;change;open · /#adm=AT1103112;subsidy;f=n2k,scov>=50 · /#pt=15.0857,47.0665;full;diff;roads
  Hash → data: share=<hash> on stats/unit, where, mvt.qgs, pmtiles. Data → hash: the "link" of every stats/unit and filter answer.
  The find box takes everything in §2 (names, codes, addresses, positions, a dropped file); its + combines areas into sel=.

## 6 Limits and the free key

  Anonymous use is generous. Beyond it: 429 + Retry-After; if the body has "free_key" (header X-Key-Hint: free) a key lifts it:
  POST /api/v1/key                 → {"key":"free-…","valid_until":"…"}     no body, no sign-up, nothing stored; one key for all your calls
  then send  X-Export-Key: <key>   (or Authorization: Bearer <key>) — in a HEADER, never in a URL or file.
  A URL you hand on (sheet, bookmark, tile URL, QGIS project) carries a link token instead:
  POST /api/v1/token  -H 'X-Export-Key: <key>'  {"urls":["/api/v1/ne/stats/unit?kg=63349&format=csv"]}  → {"links":[{"lt":"lt-…"}]} → append &lt=<lt>
  Be kind: Accept-Encoding: gzip, If-None-Match (304 is free), honour Retry-After, cache (/api/v1/cache/policy). 202 / 503 + Retry-After = being
  built, ask again. Size caps answer 413 and name the cap. More than the free key gives: /impressum.

## 7 Around a point, registers, overlays (not cell-keyed)

  GET /api/v1/context?lon=&lat=[&include=municipality,land_price,natura2000,protected_area,osm,toponyms,legal,ne][&area_sqm=&kg=]   all blocks, one call
  GET /api/v1/search/municipalities?q=|contains_lon=&contains_lat=|district=|state=[&format=geojson]      Gemeinden (Statistik Austria)
  GET /api/v1/kgs[?codes=|gemeinde_code=|district_code=|state=|fields=codes]     all 7 850 KGs: names, hierarchy, bbox, universe_hash
  GET /api/v1/land_prices/point?lon=&lat=&area_sqm= · /predict?gemeinde_code=&area_sqm= · /gemeinde/{code} · /bezirk/{code} · /bundesland/{code}
  GET /api/v1/natura2000/point?lon=&lat= · /search?q= · /site/{sitecode}[?geometry=1]          GET /api/v1/search/protected_area?q=|contains_lon=&contains_lat=
  GET /api/v1/osm/point?lon=&lat=     distances to road, rail, transit, water, settlement + remoteness 0–100
  GET /api/v1/osm/geometry?bbox=w,s,e,n[&cat=road,rail,water,water_area,transit,place][&major=1]      raw OSM geometry as GeoJSON
  GET /api/v1/toponyms/near?lon=&lat=[&radius=] · /search?q= · /{id} · /api/v1/kg/{kg}/toponyms       233 k official names (BEV)
  GET /api/v1/legal/kg/{kg} · /legal/search?q=|context=                                              Landesrecht (RIS) naming land in a KG
  GET /api/v1/search/address_osm?q=    Nominatim (1 req/s)
  Every answer names its source: meta.license / attribution in the body, X-Data-Attribution in the header — keep it with the data.

## 8 Raw cells, tiles, change protocol, reporting (long form: /api/v1/docs/reference.txt)

  GET /api/v1/ne · /ne/manifest · /ne/{kg} · /ne/chunk/{h3 res 9} · POST /api/v1/ne/cells {"ids":[…]}     the stored containers (binary, frozen layouts): /api/v1/docs/ne.md
  GET /api/v1/ne/glyph · /ne/glyph/tile?lod=&i=&j=&v= · /ne/glyph/cell?lon=&lat= · /ne/glyph/passes · /ne/glyph/trees[?u=<area>] · /ne/glyph/admin/outline?c=
                                         what the map draws, piece by piece — rebuild it in your own client from reference.txt § Landing page
  Change: how a moved digest becomes candidate, then confirmed: /api/v1/docs/ne-change.md
  Peers that assemble cells from the BEV tiles themselves report to POST /contrib/api/v1/ne/{kg}/report (token: ask via feedback).
  The cadastre itself (parcels, footprints) is NOT served here: build it client-side from the BEV vector tiles with
  https://github.com/raffopenssh/vtcseamless (Go) or https://github.com/raffopenssh/vtcseamless-py.
  POST /api/v1/feedback {"title","description","category":"bug|feature|improvement|question","agent"} · GET /api/v1/feedback?status=open   (public list)

## 9 How the data was made — read before quoting a figure

{METHOD}

## 10 Attribution (short form; full texts in /api/v1/license)
  NE cells: "© BEV (CC BY 4.0), bearbeitet · observed layer © {OBS_NAME} (CC BY 4.0)" — statistics per cell, no object geometry
  Subsidy: "INVEKOS Schläge © AMA / BML (CC BY 4.0) · per cell by {SUB_NAME}"      Trees, heights, terrain: {OBS_NAME} (CC BY 4.0)
  Statistik Austria: "Datenquelle: STATISTIK AUSTRIA" (CC BY 4.0; prices are modelled)      BEV names / addresses: "Datenquelle: BEV, CC BY 4.0, bearbeitet"
  EEA: "Source: European Environment Agency (EEA), Natura 2000"   WDPA: UNEP-WCMC & IUCN   OSM: "© OpenStreetMap contributors" (ODbL)   RIS: "Datenquelle: RIS, Bundeskanzleramt"
  Sibling services with their own docs and licences: {OBS_NAME} ({OBS_API}/) · {SUB_NAME} ({SUB_API}/).
  Not operated by, affiliated with, or endorsed by any of these bodies.
`
