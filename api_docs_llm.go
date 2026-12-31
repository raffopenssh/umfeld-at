// api_docs_llm.go — /api/v1/docs/llm.txt: the SHORT guide every agent reads first.
//
// One idea: AREA × FILTER → OUTPUT, with a worked example, the upload flow and the free key.
// Rules for editing: one line per call, no answer shapes beyond the fields a caller needs to
// go on, no history, no rationale. Detail belongs in /api/v1/docs/reference.txt
// (publicRefTemplate + the NE section) and the .md docs; a new capability = one line here
// + its long form there. The field list ({FILTER_REF}) and the method note ({METHOD}) are
// generated, so they cannot drift from the page. TestLLMGuide keeps it short and whole.
package main

import (
	"fmt"
	"strings"
)

// publicLLMFacts — the live inventory under "In short": what is held right now. Never waits:
// coverage is a memo, the tree totals a snapshot of the observed-layer peer's stand index;
// a figure that is not at hand is left out.
func publicLLMFacts() string {
	var b strings.Builder
	b.WriteString("  What is held right now\n")
	c := neCoverageStats(false)
	cells, _ := c["cells"].(int)
	built, _ := c["built"].(int)
	if cells > 0 {
		fmt.Fprintf(&b, "    %s cells of ~300 m² (H3 res 12) covering %s of 7 850 Katastralgemeinden — all of Austria, 83 900 km²\n", neFmtInt(cells), neFmtInt(built))
	} else {
		b.WriteString("    ~278 million cells of ~300 m² (H3 res 12) covering all 7 850 Katastralgemeinden — all of Austria, 83 900 km²\n")
	}
	if sn := neStandsGet(); sn != nil && sn.Total.Trees > 0 {
		t := sn.Total
		fmt.Fprintf(&b, "    %s trees, each a LiDAR tree top ≥ 3 m with height, crown and position: mean %.1f m, %s of 30 m and more, %s of 40 m and more, tallest %.0f m\n",
			neFmtInt(int(t.Trees)), t.MeanM, neFmtInt(int(t.Ge30)), neFmtInt(int(t.Ge40)), t.TallestM)
	} else {
		b.WriteString("    ~550 million trees, each a LiDAR tree top ≥ 3 m with height, crown and position\n")
	}
	fmt.Fprintf(&b, "    %d filter fields per cell (use, heights, trees, terrain, vegetation, subsidy, protection, pattern, distances), all combinable\n", len(neFiltCatalogue()))
	if neGlyphAdminLoad() == nil {
		f := neGlyphAdmin.f
		fmt.Fprintf(&b, "    areas by name: 7 850 KGs · %s Gemeinden · %d Bezirke · %d Natura 2000 sites · %s protected areas and park zones · any polygon you upload\n",
			neFmtInt(len(f["gem"])), len(f["bz"]), len(f["n2k"]), neFmtInt(len(f["pa"])))
	}
	b.WriteString("    change: every KG re-read from the cadastre about monthly; a difference seen twice is confirmed change, per cell and per day\n")
	b.WriteString("    around a point: 2.5 M addresses · 233 k official place names · land prices per Gemeinde · OSM roads, rail, water · Landesrecht per KG")
	return b.String()
}

const publicLLMTemplate = `# umfeld-at — land use, trees, terrain, subsidies and change for ANY area of Austria, cell by cell — stage: {STAGE}
base {BASE} · this guide /api/v1/docs/llm.txt · long form of every call /api/v1/docs/reference.txt · licences /api/v1/license
JSON · CORS * · gzip · ETag. No key, no login. Hit a limit (429)? POST /api/v1/key → free key (§6). Stage {STAGE}: {STAGE_NOTE}.

## 0 In short — what an agent can do here

  Ask about ANY piece of Austria — a Gemeinde, a national-park zone, a Natura 2000 site, a hexagon, your own uploaded polygon, or any
  union / intersection / difference of those — narrow it with a filter over 50+ measured values per cell, and get back figures,
  the matching cells, or every single tree as a point. Open data in, CC BY out, no key. One GET per answer.
{FACTS}
  Typical questions, one call each (§4):
    "how much forest steeper than 30° is in this Gemeinde, and how much of it is under subsidy claim?"     stats/unit?adm=…&f=forest,sl>=30
    "every tree over 40 m in the park zone inside Admont, as points"                                        trees.geojson?…&u=sel%3D…&ht=40..
    "which cells are declared forest but the LiDAR sees no trees?"                                          filter?…&f=ver=forest_loss
    "tall structures outside settlements, more than 250 m from a road"                                      f=hb>=12,d=acker+gruen+wald,rd>=250
    "organic grassland inside Natura 2000 for my uploaded farm outline"                                     stats/unit?adm=ur_…&f=n2k,bio,sub=gruenland
    "what changed in the cadastre of this Bezirk since October?"                                            ne/stats?district=…
    "what is at 47.56 N 14.63 E?"                                                                           context?lon=&lat= · ne/where?pt=
  How fast (server time, measured; repeats are cached and answer in milliseconds; send Accept-Encoding: gzip)
    name → code, address, position, point context, one cell with every value     1–20 ms
    count of matching cells: a Gemeinde, a 2.5° box, all Austria (1-in-49 sample)  0.1–0.6 s
    figures for a KG or an area of a few km², with or without filter              1–4 s the first time
    figures for a large Gemeinde (300 km²) or a Bezirk WITH a filter               25–30 s the first time (cell-exact, peers asked for the same cells);
                                                                                  without filter: from the sample at once, exact a minute later
    matching cells of a 0.1° box (~80 km², ~250 k cells scanned)                   1.5–3 s
    all cells of 12 km² as polygons with every field                              ~3 s, 30 MB before gzip — keep boxes small, or use f=
    all trees of 20 km² as points (~40 k trees)                                    4–8 s the first time, 10 MB before gzip
    upload a polygon → usable as an area                                          < 1 s
  Bounds to plan with: exact cell lists ≤ 0.1° box · trees ≤ 40 km² per call · a unit ≤ 300 KGs (a Bezirk yes, a Land no: go by Bezirk) ·
  anonymous budget is generous; a free key (§6) lifts it.

## 1 What it holds

Austria as H3 res-12 cells (~300 m² each). Per cell 50+ values:
  declared use (official cadastre, BEV) · observed use (LiDAR + satellite) · the verdict between the two · change between monthly digests
  every tree top ≥ 3 m (height, crown, species) · object and structure heights · slope, aspect, elevation · canopy, NDVI, forest loss
  INVEKOS subsidy claim (class, crop, organic, lineage) · Natura 2000 · distance to road / water, remoteness
One question = AREA (§2) × FILTER (§3) → OUTPUT (§4). The map at GET / is the same question written as a URL hash (§5).
Beside the cells: what is around a POINT — municipality, land price, protection, OSM proximity, place names, law (§7).

## 2 AREA — one of

  kg=67401[,67404]     Katastralgemeinde, 5 digits
  adm=<code>           Bezirk 612 · Gemeinde 61253 · Natura 2000 site AT2210000 · protected area PA…/PG… · your upload ur_…
  sel=<expr>           set operations on those codes:  ,  ∪   .  ∩   -  −   (∪ binds first, then left to right; a KG is k67401)
                       (a Land, adm=6, is an area on the map only — for data go Bezirk by Bezirk)
                       sel=PG555597879B.61253 park zone inside a Gemeinde · sel=61253-k67401 · sel=ur_….AT2210000 your area inside a site
  h3=<cell, res 5–12> · bbox=w,s,e,n (≤ 0.1°) · pt=lon,lat (its res-7 cell)
  share=<map hash>     a map link's hash verbatim, URL-encoded: its area AND its filter

Name → code
  GET /api/v1/ne/glyph/admin?q=gesäuse            → results[{c, n, kind, t, ha, bbox, parent, zone}]  Land · Bezirk · Gemeinde · Natura 2000 · protected areas + zones
  GET /api/v1/lookup?q=admont&type=kg             → data[{code, name, gemeinde_code}]                 KGs (without type: + PLZ, Ortschaft, Gemeinde)
  GET /api/v1/addresses/search?q=hauptstr 12 linz → results[{label, lon, lat}]                        2.5 M addresses, typo-tolerant
  GET /api/v1/toponyms/search?q=Hochtor           → peaks, waters, huts, field names with lon, lat
  GET /api/v1/coord?q=<anything pasted>           → results[{lon, lat}]   degrees, DMS, map links, Plus codes, UTM/MGRS, Austrian grids
  GET|POST /api/v1/find?q=&limit=8[&kinds=]       → results[{k, id, n, t, g, gemeinde, sub, x, y, b, score}]  all five merged and ranked in one call; POST {"q":…} keeps the text out of the URL
  ?kind=natura2000,protected_area narrows /ne/glyph/admin?q= · every /addresses/search row has id = street code · /lookup type=plz rows have gemeinde_codes[]

Names without asking (a search box that sends us no typed text)
  GET /api/v1/names/export[?kinds=toponym,ortschaft,plz,street,protected,admin]   every name as one file: gzip NDJSON, line 1 {"meta":{stichtag, counts, sources}},
      then {k, id, n, t, g, kg, x, y, b, c, e, r} per name (~400 k records, ~15 MB); ETag + If-None-Match → 304, 24 h cache, X-Stichtag; no key, fair-use limits only
  GET /api/v1/addresses/street/{id}               → {street, gkz, numbers[{hnr, lon, lat, hof}]}   house numbers by street code (id of a street record / search row); 24 h cache
  outline of an id, degrees + its licence block: /api/v1/ne/glyph/admin/outline?c=<id>&format=geojson (Land, Bezirk, Gemeinde, Natura 2000, protected area) · /api/v1/ne/glyph/kg?kg=<code>&format=geojson
      &detail=full → source geometry for point-in-polygon tests (Statistik Austria, EEA; ≤ 8 MB per answer, holes kept, valid rings); default = the landing page's simplified rings
      properties.tolerance_m = how far the edge may lie from the source's (full ≤ 2; default 45 Gemeinde / Natura 2000, 90 Bezirk, 135 Land; protected areas PA…/PG… and KGs are H3 cell unions, 9, in both variants) · properties.detail full|glyph
      cache: max-age=86400, ETag + If-None-Match → 304 without a read, Last-Modified, X-Stichtag (day the outline file was built) — one conditional request a day per code
      Wien: Land 9 = Bezirk 900 = Gemeinde 90001 (same outline, properties.same_as); its Gemeindebezirke are Bezirk 901–923 / Gemeinde 90101–92301 · names export: natura2000 / protected_area records carry gs[] = Gemeinde codes the outline touches
  Kept of a search question (q on any route above): nothing — the log line is path + status + duration, nothing is stored, answers are no-store.

Your own polygon (no key, no account)
  POST /api/v1/ne/glyph/upload?name=<label>   body = the file: GeoJSON · KML/KMZ · GPX · WKT · lon,lat lines · zipped Shapefile (≤ 8 MB, CRS detected,
                                              lines/points buffered, parts unioned, must lie in Austria)
       → 201 {"r":"ur_…", "c":"uk_…", "ha", "bbox"}     r = READ code: use it as adm=ur_… or inside sel= · c = OWNER code: keep it secret
  POST   /api/v1/ne/glyph/upload/share?c=uk_…  → {"s":"us_…"} a read code to hand on (DELETE the same URL revokes it)
  GET    /api/v1/ne/glyph/upload?c=<code>      the outline back as GeoJSON     DELETE …?c=uk_…  removes it     POST …/upload/name?c=uk_…&name=  relabels
  Sealed under its code, deleted 30 days after the last use; 422 = unreadable or outside Austria; several areas = several uploads, joined in sel=.

## 3 FILTER — f=<expr>, the same text everywhere (URL-encode > and =)

  f = group(,group)*   group = term(|term)*      , AND · | OR
  term: field>=n · field<=n · field=lo..hi · field=a+b (set) · field (flag) · field=unk (no value) · k>=n (match clusters ≥ n cells)
        hr=all (take in tree heights that are uncertain on steep terrain; without it they count as trees but match no height term)
        heights compare in 0.5 m steps: 44.75 m rounds to 45 and passes ht>=45
        rd / wat (distance to a road / to water) are classes: under 25, 25–50, 50–100, 100–250, 250–500, 500–1000, 1000 m and more; a limit
        snaps to the nearest edge, rd<=250 = under 250 m; forest roads, tracks, driveways, service roads do not count as roads
  words expand (forest, steep, giants = ht>=45, organic, remote, protected, changed …); unknown terms come back in ignored[], never an error.
  ht>=40 · d=wald,sl>=20,as=s+sw+se · n2k,scov>=50 · d=acker+gruen,sub=none · ver=forest_loss|loss>=2020 · hb>=12,rd>=250
  Fields (plane ext = extended; live catalogue with national histograms: GET /api/v1/ne/filter/fields):
{FILTER_REF}
## 4 OUTPUT — what to ask for an AREA (+ f=)

  figures   GET /api/v1/ne/stats/unit?<area>[&f=][&format=json|flat|csv][&keys=<prefix>,…]
            ONE ROW: cells_n area_ha unit_area_ha match_pct · declared_ha.<use> observed_ha.<use> diff_ha.<verdict> change_ha.<state> ·
            trees_n trees.per_ha trees.height_mean_m trees.tallest_m trees_height_n.<band> trees_high_risk_n · canopy.* height.* terrain.* ndvi.* ·
            subsidy_ha.<class> subsidy.claimed_pct natura2000_ha · peers' own figures as srtm.* / sub.* · unit.bbox · link (the map)
            kg=a,b = one row each; sel=/share= = one row. csv is ready for =IMPORTDATA. A very large unit answers from a 1-in-49
            sample first (coverage.approx=true) and cell-exact a minute later. Columns: /api/v1/docs/stats-envelope.md
  count     GET /api/v1/ne/filter?bbox=|kg=|adm=&f=                  → {cells, match, ha, by_d}   how much matches, fast (box ≤ 2.5°)
  cells     GET /api/v1/ne/filter?bbox=<≤0.1°>&f=&format=h3|cells|geojson      the matching cells: ids / hexagons
            GET /api/v1/ne/mvt/cells.geojson?bbox=&f=[&u=<area>]     hexagons with EVERY field per cell (≤ 16 km²; &res=11 ≤ 110, &res=10 ≤ 700 km²)
            GET /api/v1/ne/mvt/veil.geojson?bbox=&f=[&u=<area>]      area × filter as ONE polygon (a mask; ≤ 700 km²; &inverse=1 = the rest; u= alone = the area's outline)
            GET /api/v1/ne/cell/{h3} · /api/v1/ne/cells?bbox=|ids=|lon=&lat=    the stored declared / observed rows
  spots     GET /api/v1/ne/mvt/spots.geojson?u=<area>&f=            where the matches are: a point per place {cells, area_ha, h_max, name, rank} (a finished count; else pending:true. exact:false = estimate, cells_n null = too rare for it)
  Austria   GET /api/v1/ne/glyph/area?u=at&f=                      the figures of the whole country inside a filter, at once (1-in-49 sample, approx)
  names     GET /api/v1/ne/mvt/places.geojson?bbox=                 the place names a map of the view prints {name, kind, class, rank, elev}
  trees     GET /api/v1/ne/mvt/trees.geojson?bbox=|adm=[&ht=lo..hi][&f=][&u=<area>]   points {h, crown_d, crown_m2, species, vitality, frame}
            box ≤ 40 km² (413 above): cut unit.bbox into boxes and pass u=<area> with each, or page
            GET /api/v1/ne/mvt/ogc/collections/trees/items?bbox=&ht=&u=&limit=&offset=      (OGC API Features, next links)
  one spot  GET /api/v1/ne/where?pt=lon,lat[&f=]&format=txt          every value of that cell, and term by term why f does or does not match
  change    GET /api/v1/ne/changes?adm=|sel=|kg=|gemeinde=[&near=0..15000][&since=2026-10-01][&status=confirmed|candidate][&min_m2=]
            what changed in or near an area, nearest first: one row per run of touching cells {id, centre, cells, status, first_seen, distance_m,
            d_lu_m2 by use}; cells = null for a very long run (use bbox, cells_n); next_cursor → &cursor=. Dates = first SEEN by us, not built. adm=at = the country. pending:true → ask again
            GET /api/v1/ne/stats?kg=|gemeinde=|district=|state=|adm=|sel=      the sums of an area (by day); an unknown area is a 400 / 404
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
  layers  v=obs (observed instead of declared) · change · diff (register vs LiDAR) · subsidy · trees | trees=h (height colours) | trees=m (height mosaic: neighbouring trees alike or mixed; filter mix, % of usual) · relief[=bare|traces|slope|height][:0.1-1 strength] · ortho · roads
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
  GET /api/v1/notes?bbox=|id=|lon=&lat=     notes on places · POST /api/v1/notes {"id"|"lon","lat","text","source"} suggests one (a person reads it first; receipt to follow or withdraw; {"replaces":n,"rev"} = a correction; a sentence's source in brackets behind it: "… 1619 [AZ 7].", short names: /notes/sources, corrected in the same POST: "sources":{"GW":{"replaces":true,"rev","url"}}; name a source once, in brackets OR in source; "dry":true = a preview, send that first and mend its hint and flags; optional topics, texts per language, evidence, ids, acc_m, radius_m: reference.txt)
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
