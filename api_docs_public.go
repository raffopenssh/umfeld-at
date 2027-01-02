// api_docs_public.go — documentation for the PUBLIC tier (api_tiers.go).
//
// The public API serves context layers around a place in Austria and no
// cadastre. These docs are written from scratch for that surface; the full
// (private) reference in api_docs.go is served under the private prefix/ with its paths
// rewritten. Keep this text in sync with publicExactPaths/publicPrefixPaths.
package main

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
)

// publicBaseURL — scheme+host for examples; uses the request host so the text
// is right before and after the VM rename.
func publicBaseURL(r *http.Request) string {
	if r == nil || r.Host == "" {
		if u := publicURL(); u != "" {
			return u
		}
		return "http://localhost:8000"
	}
	scheme := "https"
	if strings.HasPrefix(r.Host, "localhost") || strings.HasPrefix(r.Host, "127.") {
		scheme = "http"
	}
	return scheme + "://" + r.Host
}

func publicLLMText(r *http.Request) string {
	rp := strings.NewReplacer("{BASE}", publicBaseURL(r), "{STAGE_NOTE}", serviceStageNote, "{STAGE}", serviceStage, "{FILTER_REF}", neFilterRefText(), "{METHOD}", publicMethodText(), "{FACTS}", publicLLMFacts())
	return rp.Replace(publicLLMTemplate)
}

// publicRefText — /api/v1/docs/reference.txt: the long form llm.txt points into (every endpoint with
// its answer shape, binary layouts, the landing page inventory, the peer contract). llm.txt
// (api_docs_llm.go) is the short guide; a new capability gets a line there and its detail here.
func publicRefText(r *http.Request) string {
	rp := strings.NewReplacer("{NE}", publicNELLMSection, "{BASE}", publicBaseURL(r), "{STAGE_NOTE}", serviceStageNote, "{STAGE}", serviceStage, "{SEARCH_REF}", neSearchRefText(), "{FILTER_REF}", neFilterRefText(), "{METHOD}", publicMethodText())
	return neSpliceCoverage(rp.Replace(publicRefTemplate))
}

const publicRefTemplate = `# umfeld-at — REFERENCE: every public endpoint in long form — stage: {STAGE}
base: {BASE}      docs: /api/v1/docs/reference.txt (this file)      licence: /api/v1/license (per source)
START WITH /api/v1/docs/llm.txt — the short guide (area × filter → figures, cells, trees; uploads; the free key).
This file is what that guide points into: answer shapes, binary layouts, the landing page piece by piece, the
contract for peers that report cells. stage {STAGE}: {STAGE_NOTE} — pin to what you read, send breakage to /api/v1/feedback.
JSON, CORS *, gzip, ETag + Cache-Control. No key, no login. Please keep ≤ 5 req/s sustained per client.
Over the demo limit (429)? POST /api/v1/key → a free key, no sign-up, nothing stored — see "Fair use" below.

## What this is

This API answers "what is AROUND this point?" for any WGS84 coordinate in Austria:
  · municipality (Statistik Austria Gemeinde, Bezirk, Bundesland)
  · land price estimate (Statistik Austria Baugrundstücks-/Boden-/Pachtpreise, modelled)
  · Natura 2000 sites (EEA) and national parks / protected areas (WDPA)
  · OpenStreetMap proximity: nearest road, major road, rail, transit stop, water,
    settlement, remoteness score; raw OSM geometries for a bbox
  · official geographic names (BEV DLM-Namen: Almen, farmsteads, Rieden, peaks, waters)
  · legal references from RIS (Landesrecht) per Katastralgemeinde code
  · register lookups: Gemeinde / PLZ / Ortschaft / KG names and codes
  · NE cells: declared land use per H3 cell and LAND-USE CHANGE over time (section "NE cells" below —
    API, plus the landing page GET / whose every piece a client can rebuild: see "Landing page")
  · THE MAP (GET /, section "The map" next): Austria at res 12 (~300 m² cells) — declared use, LiDAR-observed
    use, change between digests, register-vs-LiDAR diff, INVEKOS subsidy claims, every tree, relief, orthophoto,
    roads — plus a filter over ~60 per-cell fields (height, slope, aspect, elevation, canopy, NDVI, subsidy class,
    Natura 2000, distance to road/water, remoteness, …) at every zoom, and the monthly change pass that feeds it.

  The cadastre itself stays client-side: parcels, footprints and land use come straight
  from the official BEV vector tile cadastre (VTC, CC BY 4.0). vtcseamless
  (https://github.com/raffopenssh/vtcseamless, open source, MIT; Go module + CLI +
  bevdirect-serve) stitches the tiles into seamless parcel geometries in your client;
  Python: https://github.com/raffopenssh/vtcseamless-py (bevdirect-serve client + ne_cells + this API).
  You then send us a point plus the parcel features you already hold (see /api/v1/context).

## How the data was made

{METHOD}
## The map — GET / (everything below is also a URL; no clicks needed)

  The landing page is the service. One hexagon per H3 cell, Austria at res 7 (dots) → res 12 (~300 m², the
  "full" tiles, ;full). Every picture is one PROFILE × any OVERLAYS, each with an endpoint ("Landing page" in
  the NE section is the exhaustive inventory; this is the short form). Open any state by writing the hash:

    {BASE}/#v=obs;full;relief;f=ht=40..55,sl>=26.6,as=s;screen;at=741,2406,9.3
      → the observed profile at full resolution with hillshade, filtered to cells holding a 40–55 m tree on a
        ≥ 26.6° south-facing slope, full screen, centred at viewBox 741,2406 at 9.3× (lod=2 tiles from 8×, lod=0
        from 110×, lod=1 from 300×).
    {BASE}/#kg=63349;change;open            confirmed change of a KG, card open
    {BASE}/#q=kohlschwarz;full;trees;relief;z=400   one hill: every tree as a ring of its crown over the relief
    {BASE}/#adm=AT1103112;subsidy;f=n2k,scov>=50    a Natura 2000 site, the land under subsidy claim
    {BASE}/#pt=15.0857,47.0665;full;diff;roads;ortho=0.4   a point: register vs LiDAR, roads, photo under

  Profiles (exactly one; key v)     declared  use digested by peers from the BEV tiles · darker = seen more often ·
                                              gold = reported in the last 6 h        glyph · glyph/tile?lod=&i=&j=
                                    observed  use the LiDAR and satellite see ({OBS_NAME})   glyph/tile?v=obs
  Overlays (any mix, any profile)   ;change   cells whose declared use moved between digests, confirmed / candidate,
                                              aged fresh → ash; the time strip replays by pass, by day, play walks
                                              the days (;t=2, ;t=2..3, ;t=2@d1..d2, ;t=@d1..d2)   tile?v=chg&t= · stats · glyph/passes
                                    ;diff     register vs LiDAR TODAY: structures declared · none flown (solid),
                                              flown · none declared (chequer), declared forest · no trees (ring);
                                              ;diff=raw lifts the corroboration        tile?v=dif · glyph/cell → pic_dif
                                    ;subsidy  INVEKOS Schläge as drawn ({SUB_NAME}); with ;change their lineage vs
                                              the previous year: new / redrawn / gone   tile?v=sub|subc · glyph/sub
                                    ;trees    every tree apex as a ring of its crown, greener = taller   tile?v=tree
                                    ;relief   hillshade, 25 m DTM ({OBS_NAME} tiles)
                                    ;ortho[=op] basemap.at orthophoto under the cells (≥110×)
                                    ;roads[=op] OSM roads + rail, one ink: wider = higher rank, darker = more remote   tile?v=rd
                                    ;f=<expr> FILTER — cells failing the expression are veiled, the readout counts the
                                              rest; cell-exact at the near tiles, from the national 1-in-49 sample
                                              farther out, so every term works at every zoom   filter · glyph/fidx · glyph/fnat
  Selection                         #kg= #adm= (Gemeinde, Bezirk, Land, protected area PA…/PG…, Natura 2000 site; lists combine: #kg=a,b;adm=c = one area; set operations: #sel=PG….61253-k67401 — , ∪ · . ∩ · - −, see the find box below) #h3= #pt=lon,lat #q=<name> #cell=x,y ;tree=lon,lat (one tree, picked)
                                    ;note=N (a note on a place: its card, the map set so that place, box=w,s,e,n and spikes are in sight)
  View                              ;full ;screen ;z=<zoom> ;at=x,y,z ;open ;below ;card=fx,fy
  Card / peek                       the cell under the pointer: declared split, observed split, structures, change,
                                    diff, subsidy, trees — glyph/cell?lon=&lat=  ·  cell/{h3} (the rows)
  Link ▾ / export                   the hash verbatim is an export: stats/unit?share=<hash>&format=json|flat|csv — one row
                                    per unit (KG, admin unit, h3, bbox, point) with the SAME filter applied, federated with
                                    {OBS_NAME} and {SUB_NAME}; QGIS: mvt.qgs?share= (project) · mvt/{z}/{x}/{y}.pbf (+ ?f=) · pmtiles?share=

{SEARCH_REF}

  Filter grammar  f=<group>(,<group>)*  group=<term>(|<term>)*  term=<field><op><value>
    , = AND between groups · | = OR inside a group · >=a <=b a..b a.. ..b · sets =m1+m2 · flags bare (n2k) ·
    field=unk = cells without a value · k>=n keeps match clusters ≥ n cells · unknown terms ignored one by one
    (ignored[]), never an error · plain phrasing works in the page ("trees between 10 and 20 m", "facing southeast
    to southwest", "slope at least 15 %") · member labels accepted (chg=confirmed). Same grammar everywhere:
    /api/v1/ne/filter?bbox=|kg=|adm=&f= · /api/v1/ne/stats/unit?…&f= · /api/v1/ne/mvt.json?f= · the hash ;f=.
  Filter fields (JSON with histograms: /api/v1/ne/filter/fields; core = held in every bin, ext = extended plane):
{FILTER_REF}

  The change pass behind the picture: {MAP_NAME} re-digests every KG of the universe from the BEV tiles about
  once a MONTH (whole-KG reports, ~200–650 KGs a day, all 7 850 in ~30 days) next to {OBS_NAME}'s observers;
  a chunk whose digest moves and is sighted again on a later pass (or by a second observer) is CONFIRMED change,
  once = candidate. The strip under the map, /ne/glyph/passes and /ne/stats count by pass (k-th sighting) with
  share seen, ETA of the open pass and the figures per day; public figures count confirmed only.
  Self-check: /ne/glyph/passes → passes[] k=2 share, eta; /ne/stats → change.confirmed.cells, by_day.

## Your own area — upload an outline, then ask for it by code (no key, no account)

Any outline of yours (a forest stand, a farm, a project site, a route with a buffer) becomes an AREA like a
Gemeinde or a protected site: every endpoint that takes adm= takes its code, and #adm=<code> selects it on the map.

  POST {BASE}/api/v1/ne/glyph/upload?name=<label>      body = the file itself (raw or gzip; or multipart field "file")
       formats  GeoJSON · KML / KMZ · GPX · WKT / EWKT · coordinate list (lon,lat per line) · zipped Shapefile (.prj read)
       CRS      WGS 84, Austrian MGI (GK M28/M31/M34, BMN, Lambert), ETRS89 UTM 32/33, Web Mercator — detected
       shapes   polygons as they are; lines and points are buffered; parts are unioned (one area per file)
       limits   8 MB per file · inside Austria · 10 files in a row, then one every 20 s per client address
       → 201 {"c":"uk_…" OWNER code, "r":"ur_…" READ code, "h":"u_…" handle, "n": name, "ha", "bbox":[w,s,e,n], "expires"}
       errors   422 with one sentence (unreadable, outside Austria) · 413 too large · 429 slow down
  One file = one area with its own codes. Several areas: upload each, then combine them by code (below).

  The codes — treat them like passwords of that one outline:
    uk_…  OWNER   read + share + delete. Keep it; never put it in a link you pass on.
    ur_…  READ    read only (derived from the owner code) — the one for your own scripts, sheets and QGIS.
    us_…  SHARE   read only, made on request, revocable: POST …/glyph/upload/share?c=<owner> → {"s":"us_…"} ·
                  DELETE the same URL = the share stops working. Map link for others: {BASE}/#adm=us_…
    u_…   handle  what the map shows in its own address bar; opens nothing (403) outside the uploading browser.
  GET    …/glyph/upload?c=<any code>     the stored outline back as GeoJSON (WGS 84)
  DELETE …/glyph/upload?c=<owner>        gone, with its share
  POST   …/glyph/upload/name?c=<owner>&name=<label>   a new label (≤ 64 characters); codes and outline stay
  Stored sealed (encrypted under the code itself), kept 30 days after the last use, then deleted. There is no
  list and no lookup by name; answers to requests naming a code are private, no-store.

  What to ask with the code (CODE = ur_… or us_…):
    GET /api/v1/ne/stats/unit?adm=CODE&format=json|flat|csv[&f=<filter>]
          ONE row for the area: area_ha, declared_ha.* and observed_ha.* per land-use class, diff_ha.*,
          change_ha.*, canopy.cover_pct, height.*, ndvi.mean, structures_n, natura2000_ha, subsidy.*, and the
          TREES: trees_n, trees.per_ha, trees.height_mean_m, trees.tallest_m, trees_height_n.<band> (3_5 … 55_up),
          trees_high_risk_n (height uncertain on steep terrain: counted, in no band, not the tallest; hr=all in f= takes them in).
          f= narrows it to matching cells (f=forest, f=ht>=25, …; grammar below). Fields: /api/v1/docs/stats-envelope.md
    GET /api/v1/ne/mvt/trees.geojson?adm=CODE[&ht=lo..hi][&f=<filter>]
          EVERY TREE of the area as a point: h (m), crown_d (m), crown_m2, species, vitality, frame. A tree
          belongs when the centre of its res-12 cell lies inside — the same cells stats/unit counts.
          Area box ≤ 40 km² (larger → 413: split the outline, or page …/ne/mvt/ogc/collections/trees/items?bbox=).
          "truncated":true = a piece is still being read at the source — ask again.
    GET /api/v1/ne/filter?adm=CODE&f=<filter>          how much of the area matches (national sample, approx)
    GET /api/v1/ne/mvt.qgs?adm=CODE                    a QGIS project opening on the area (cells, trees, relief)
    GET /api/v1/ne/pmtiles?adm=CODE                    the area's cells as an offline PMTiles archive
    GET /api/v1/ne/mvt/cells.geojson?bbox=<the upload's bbox>   the cells as polygons (clip with your outline)
    Combine and compare — sel= on stats/unit, mvt.qgs, pmtiles (, ∪ · . ∩ · - −; a KG is k<code>):
      sel=CODE.PA…          your area inside a protected area        sel=CODE-k61115   your area without one KG
      sel=CODE1,CODE2       two uploads as one unit                  share=<map hash>  whatever the map shows
    On the map: {BASE}/#adm=CODE;trees=h (tree heights) · ;f=forest (filter) · ;chg (change) — any state token.

  Recipe — the trees of my forest:
    curl -s --data-binary @stand.kml '{BASE}/api/v1/ne/glyph/upload?name=stand'      # keep "r" (and "c")
    curl -s '{BASE}/api/v1/ne/stats/unit?adm=ur_…&format=flat'                       # trees_n, height bands, canopy
    curl -s '{BASE}/api/v1/ne/mvt/trees.geojson?adm=ur_…&ht=25..' -o tall.geojson    # the trees ≥ 25 m as points
    curl -s -X DELETE '{BASE}/api/v1/ne/glyph/upload?c=uk_…'                         # when done
  In the browser the same is the paper clip in the find box (or files dropped on the map; several files =
  several areas, combined), then link ▾ for the exports.

## Keys and conventions

  lon, lat        WGS84 decimal degrees (lon 9–17.5, lat 46–49.1). lon first.
  gemeinde_code   5-digit Statistik Austria Gemeindekennziffer, string ("61630")
  district_code   first 3 digits of gemeinde_code ("616") · state code = first digit
  kg_code         5-digit zero-padded Katastralgemeinde code ("01503"). Only used as a
                  key for legal refs and toponyms; we never resolve a point to a KG.
  Every response: meta.license {license, license_url, attribution, dataset, modified}
                  + headers Link: <…>; rel="license" and X-Data-Attribution. They
                  differ per endpoint — store and show them with the data.
  Pagination:     limit / offset where listed; meta.total.
  ?pretty=1       indents JSON. Errors: {"error": "..."} with 4xx/5xx; 503 + Retry-After
                  means a dataset is still loading after a restart — retry, don't cache.

## The one call: GET /api/v1/context

  GET /api/v1/context?lon=15.0857&lat=47.0665
  GET /api/v1/context?lon=15.0857&lat=47.0665&area_sqm=812&building_count=1
        &footprint_area_sqm=140&landuse_areas=41:140,52:672&kg=63349
  GET /api/v1/context?lon=…&lat=…&include=municipality,natura2000&radius_m=800

  Everything below bundled for one point, one round trip. Blocks (include=,
  default all; legal only when kg= is given):
    municipality    {gemeinde_code, name, district_code, district_name, state}
    land_price      Statistik-Austria-calibrated estimate — needs area_sqm; honours
                    building_count, footprint_count, footprint_area_sqm,
                    building_period (pre1960|y1960_1990|post1991), compactness (0–1),
                    landuse_areas=NS:m²,… (your Benützungsart split) or landuse_codes=51,52,
                    typology (urban|suburban|rural_settled|rural_agrarian), year
    natura2000      {in_natura2000, sites[{sitecode, sitename, sitetype, site_type_label, area_ha, habitats[]}]}
    protected_area  {in_protected_area, sites[{name, desig, desig_eng, desig_type, iucn_cat, rep_area}]}
    osm             the osm{} metrics block (see OSM below); area_sqm refines road_on_parcel
    toponyms        {radius_m, total, rows[]} names within radius_m (default 500, max 2000),
                    filters layer=, f_code= as in /toponyms/near; limit (default 20, max 50)
    legal           RIS refs for kg_code (filters context=, type=, law=) + details link
  data.sources[]   which datasets answered; data.missing{block: reason} for blocks that
                   could not be served (dataset not loaded, outside Austria, area_sqm absent).
  A block is never a reason for a failed request. Typical latency 5–40 ms.

## A position, however it is written

GET /api/v1/coord?q=<text>[&near=lon,lat]
    Reads one position from what people really paste and answers WGS 84:
    decimal degrees in either order, decimal comma ("48,2082 16,3738"), degrees + minutes
    (N 48° 12.492' E 016° 22.428'), degrees minutes seconds (48°12'29.5"N 16°22'25.7"E, O = Ost),
    geo: URIs, map links (Google Maps incl. maps.app.goo.gl short links, Apple Maps,
    OpenStreetMap, Bing), Plus codes (8FWR695F+7G; short "695F+7G Wien" is completed from the
    named Gemeinde, else from near=),
    UTM (33U 601000 5340000), MGRS/UTMREF (33U XP 01000 40000), Maidenhead locators (JN88EE),
    Austrian grids by name (EPSG:31256 2000 340000 · M34 … · BMN M34 … · Lambert …) and bare
    metre pairs — every Austrian system that puts the pair inside Austria is returned.
    → {results:[{lon, lat, system, text, acc_m?, outside?}], note?}   most likely first;
    results is empty when the text is not a position. what3words is declined (keyed service).

## Municipalities & register lookups (Statistik Austria, EDM)

GET /api/v1/search/municipalities?contains_lon=&contains_lat=     Gemeinde containing a point
GET /api/v1/search/municipalities?q=Gerasdorf | ?id=61630 | ?district=617 | ?state=Steiermark | ?list=all&limit=5000
    rows: gemeinde_code, name, district_code, district_name, state, lon, lat (centre)
    format=geojson → official Statistik Austria polygons
GET /api/v1/search/gadm?q= | ?contains_lon=&contains_lat=            GADM v4.1 Austria (legacy; CC BY-SA 2.0, share-alike)
GET /api/v1/lookup?q=Kofla | ?q=8580 | ?q=Wien&type=gemeinde | ?q=61630&type=kg | ?q=Pflegalm&type=toponym
    Diacritics-insensitive autocomplete across 2 092 Gemeinden, 7 850 KG names/codes,
    16 988 Ortschaften, 2 236 PLZ (federal EDM register). Shorthand: ?kg= ?plz= ?gemeinde= ?ortschaft=.
    rows: {type, code, name, plz[], gemeinde_code, gemeinde_name, kg_code, kg_number}.
    type=kg returns the KG's code and name only — it is a register row, not cadastre.
GET /api/v1/search/address_osm?q=Innsbruck+Hauptplatz&limit=3        Nominatim geocoding (OSM, 1 req/s)

## KG universe — GET /api/v1/kgs (the contract: kg_count = 7850)

GET /api/v1/kgs                      ALL Katastralgemeinden in ONE gzipped list (~520 KB gz / 1.8 MB).
    → data{kg_count: 7850, kg_count_contract: 7850, universe_hash, universe_hash_recipe,
           generated_at, peer_check{service: "{OBS_NAME}", agree, checked_at, …},
           kgs[{kg_code, kg_name, gemeinde_code, gemeinde_name, district_code, district_name,
                state_code, state_name, bbox[min_lon,min_lat,max_lon,max_lat], centroid[lon,lat]}]}
    universe_hash = sha256(join(sorted(kg_code), "\n")) hex — the fingerprint of the SET of
    codes; it is also the ETag of this response and the header X-KG-Universe-Hash. Recompute it
    from your own list: equal hash ⇒ same universe. {OBS_NAME} serves the same 7 850
    (/api/v1/kgs?processed_only=0 there); peer_check (re-verified hourly) and the header
    X-KG-Universe-Peer-Agree say whether the two agree right now. The ETag only changes when the
    SET of codes changes or the peers disagree — never because checked_at moved.
    Fetch once, revalidate with If-None-Match (304), Cache-Control max-age 3600.
    kg_count ≠ 7850 or a changed universe_hash means the universe changed — treat as a new epoch.
GET /api/v1/kgs?fields=codes         {codes:[…]} only (~60 KB) — enough to compute the hash
GET /api/v1/kgs?codes=63349,01004    subset (request order kept, unknown codes dropped → count)
                                     unpadded "1004" is accepted and answered as "01004"; kg_code in
                                     the list is ALWAYS 5 digits — pad before hashing (universe_hash)
GET /api/v1/kgs?district=Voitsberg | ?district_code=616 | ?gemeinde_code=61631 | ?state=Steiermark | ?state=6
    district= is an EXACT, case-insensitive Bezirk name (or the 3-digit code). Bezirk "Waidhofen
    an der Thaya" exists twice (322 + 325); district_code picks one.
    This replaces the old states → districts → /search/kg loop; register keys only, no parcel data.
    bbox (since 2026-10-27, data.bbox_revision = 2, header X-KG-BBox-Revision): the envelope of the
    BEV VGD Katastralgemeinde polygon (+0.0001°) unioned with the previous bbox — the same KG
    outline the declared NE layer (NEC1) is cut from. Earlier lists (revision 1) carried
    parcel-derived envelopes that were narrower for most KGs. Nothing shrank: bbox_new ⊇ bbox_old
    for every KG; kg_count and universe_hash are unchanged; the ETag gained a "-b2" suffix so a
    cached copy revalidates once. If you planned work from the old bbox, process only the slivers:
GET /api/v1/kgs/bbox_changes         every KG whose bbox widened: {kg_code, bbox_old, bbox_new,
                                     max_delta_deg, slivers[≤4 × [w,s,e,n]]} (slivers = bbox_new − bbox_old,
                                     disjoint rectangles). ?min_delta=0.001 keeps KGs where an edge moved
                                     ≥ that many degrees (0.001° ≈ 75–110 m; 6 239 KGs), ?codes=, ?state=,
                                     ?district_code=, ?gemeinde_code=, ?fields=codes. Header
                                     X-KG-BBox-Revision; data.from_generated_at = the list you had.

## Land prices (Statistik Austria, modelled)

GET /api/v1/land_prices/point?lon=&lat=&area_sqm=[&building_count=&footprint_area_sqm=&landuse_areas=&compactness=&year=]
    Gemeinde resolved from the point, then the same model as /predict. Returns
    {municipality, estimate{class, buy_eur_per_sqm, buy_total_eur, rent_eur_per_ha_year,
    rent_eur_per_year, baseline_eur_per_sqm, baseline_source, baseline_year, factors{size,
    shape, typology}, confidence, building{…} when footprint_area_sqm given}}.
GET /api/v1/land_prices/predict?gemeinde_code=61630&area_sqm=750&building_count=1&compactness=0.6
    Same model, Gemeinde given explicitly. Pure function of its parameters.
GET /api/v1/land_prices/gemeinde/61630 · /bezirk/616 · /bundesland/6 (or /bundesland/Steiermark, /AT)
    The published Statistik Austria series for that area: statistik_austria{value, year}
    for the requested ?year= (default 2024; interpolated/extrapolated with the fitted
    CAGR when the year is not observed), series{…: {year: value}} with every year we
    hold, bauland_cagr / trends_cagr. Gemeinde: Baugrundstückspreise. Bezirk: Bauland,
    Häuser, Wohnungen (+ by Bauperiode). Bundesland: Acker-/Grünland buy + rent.
    Model: class from your features (built → bauland_built; NS 40–47/91 unbuilt →
    bauland_zoned; 51/62 → ackerland; 50/52–55/58/61 → gruenland; 56/57 → wald), then
    price = SA baseline(year) × calibration × f_size × f_shape × f_typology. These are
    model outputs, not valuations; 89 % of Gemeinden within ±25 % of SA for 2024.

## Protected areas

GET /api/v1/natura2000/point?lon=&lat=                 EEA Natura 2000 sites containing the point
GET /api/v1/natura2000/site/AT1205A00[?geometry=1]     one site (+ MultiPolygon)
GET /api/v1/natura2000/search?q=Wachau | ?type=A|B|C | ?list=all&limit=400
    A = Birds Directive (SPA), B = Habitats Directive, C = both. habitats[] are tags
    inferred from the site name (moor, floodplain, river, lake, forest, alpine, …).
GET /api/v1/search/protected_area?contains_lon=&contains_lat= | ?q=Nationalpark | ?near_lon=&near_lat=
    43 WDPA areas (national parks etc.); format=geojson gives each area as its H3 res-12 cell membership (cells whose centre lies inside, exact to a ~17 m cell).

## OpenStreetMap proximity (ODbL)

GET /api/v1/osm/point?lon=&lat=[&area_sqm=]
    osm{}: dist_road_m + road_fclass/name, road_on_parcel (needs area_sqm), dist_major_road_m
    + major_road_fclass/name/ref, dist_rail_m, dist_transit_m + transit_fclass/name,
    dist_train_station_m + train_station_name, dist_water_m + water_fclass/name,
    dist_settlement_m + settlement_fclass/name, remoteness 0..100 (0 central, 100 remote;
    weights road/5 km .30, major road/20 km .15, transit/10 km .30, settlement/15 km .25).
GET /api/v1/osm/geometry?bbox=west,south,east,north[&cat=road,rail,water,transit,place][&major=1][&limit=]
    GeoJSON FeatureCollection of raw OSM geometries to draw context fast. Line props:
    cat, fclass, name, ref, major; point props: cat, fclass, name, train_station,
    population. Lines are ≤24-vertex chunks sharing endpoints. Public tier: bbox only.
GET /api/v1/osm/stats                                   import date, counts
    Attribution: "© OpenStreetMap contributors", ODbL. A database you redistribute that
    merges osm{} fields becomes share-alike — keep OSM-derived columns separable.

## Geographic names — BEV DLM-Namen (CC BY 4.0)

233k official names in seven layers: siedlung (settlements down to single farms and
Alm huts), gebiet, gelaende (peaks, passes, valleys), gletscher, gewaesser, sonstige
(huts, chapels, castles, ruins, caves), ried (104k Riednamen — field names). Points,
positional accuracy ±50 m. Every row: id (BEV GLOBALID, stable), layer, f_code, f_name,
name, variant/minority-language names, elevation_m?, kg_code, kg_name, gemeinde_code,
gemeinde_name, district_*, state_*, lon, lat, stichtag, currency_year.
GET /api/v1/toponyms/near?lon=&lat=[&radius=500][&layer=siedlung,ried][&f_code=]     what is this place called
GET /api/v1/toponyms/view?bbox=w,s,e,n[&r=0..8][&n=160]                              the names a map of this extent would print (towns, summits, ranges, waters; thinned)
GET /api/v1/toponyms/search?q=Lignitzalpe[&layer=&kg=&gemeinde=&district=&state=&near=lon,lat&radius=&bbox=&min_score=]
    Fuzzy (trigram, stemmed: "Liegnitzalm" finds "Lignitzalpe"), score 1.0 exact … 0.55.
    Names repeat nationally ("Hochalm" = 1 099 rows) — constrain by area or near=.
    /toponyms/view rows: [lon, lat, name, class, elevation_m, row, notes, topics]; row = id for /toponyms/{row}
    (this index only), notes = how many published notes the place has,
    topics = theirs as bits (1 history, 2 nature, 4 research, 8 trees, 16 names). /toponyms/{id} carries them as notes[].

## Notes on places — read them, suggest them (CC BY 4.0)

A short plain text on what is worth knowing about a place: history, use, the origin of a name. Pinned to an
official name or to ANY coordinate in Austria. A person reads every suggestion before it is shown.
GET  /api/v1/notes?bbox=w,s,e,n | ?id={toponym id} | ?lon=&lat=[&radius=]  [&format=geojson]      published notes
GET  /api/v1/notes?n=12   one note + versions[] {rev, since, why, current}; a note keeps its number, rev counts its versions
GET  /api/v1/notes/sources         the source list {key, short, cite, url?, doi?, type?, pdf?, rev, since, notes}
GET  /api/v1/notes/sources?key=GW  one source + versions[] {rev, since, why, current, fields: what it changed}
POST /api/v1/notes        {"id":"{toponym id}","text":"… 1619 [AZ 7].","lang":"de","sources":{"AZ":"Admont 1700. Urbar. Admont"}}
                          {"id":"{toponym id}","text":"…","source":"…"}      one source for the whole note, no brackets
                          {"lon":14.6,"lat":47.6,"title":"old lime kiln","text":"…"}      any spot
                          {"notes":[…]} or a GeoJSON FeatureCollection (points, the same fields as properties): up to 500
                          {"replaces":12,"rev":1,"text":"…","source":"…","why":"what changed"}      a correction
    → 202 {notes:[{n, id, name, state, error?}], receipt}; state = waiting | published | known | refused.
    Before you send (what reviewers had to repair most often):
      1. Send it with "dry":true first; read error, hint, flags and unsourced[], repair, then send without it.
      2. Name a source ONCE: in brackets, or in source — not both. With brackets leave source out, unless the whole
         note rests on something no bracket names. What only repeats a bracket's source is dropped (hint says so).
      3. A bracket stands at the END of its sentence, before the full stop: "um 600 n. Chr. besiedelt [AZ 7]." Do not
         split text at every full stop: "n. Chr.", "St. Gallenkirch", "z. B." are no sentence ends.
      4. No parcel numbers anywhere, evidence quotes included: refused. Quote other words of the same page.
      5. One note per place. Say each thing once: two drafts on one subject are merged into one text, not strung together.
      6. All languages of a note say the same, sentence for sentence, with the same brackets.
      7. The key's citation is what readers see: author, year, title, place, and url. "Wikipedia, X" only if nothing better.
    text 8–1500 characters, plain; source ≤ 400; title ≤ 80 (bare spots). Prefer id over lon/lat when the
    place has a name: find it with /toponyms/near or /search and check gemeinde — same-named places are common.
    A correction becomes the next version once a person has read it; until then the note stays as it is. Send the
    WHOLE new text and source, and the rev you read: if the note has changed since, it is refused with
    "changed meanwhile" — read it again. Place, title and language are kept. why ≤ 200, shown with the note.
    Do not send a second note to correct a first one. Many at once: {"notes":[{"replaces":12,"rev":1,…},…],"why":"…"}.
    "dry":true beside the note(s) stores nothing and shows each note as it would be read: state, error, hint, sources[],
    parts[], chars (counted without brackets), flags (what the reviewer is told), unsourced[] = sentences without a [source].
    Sources. source = what the WHOLE note rests on, when no bracket says it. What ONE sentence rests on stands in brackets behind it, in text:
      "Farmed since 1619 [AZ 7]. Bare by 1743 [GW 38, 79; Müller 1987, S. 12]." Prefer brackets; they do not count
      against the 1500 characters. Full words always work. A short name + page works when it is in /notes/sources; to
      add one, define it once beside the note(s): "sources":{"Mü87":"Müller 1987. Forstgeschichte. Graz"} or
      {"Mü87":{"cite","url","doi","type","pdf"}} (key 2–16 letters/digits, one source per key for good; url https; type =
      archive study | peer-reviewed | thesis | report | map/photo | measurement | newspaper; pdf:true = pages count the file). Look in the list first. Never invent a page.
      A listed source is corrected like a note, in the same POST, with or without notes beside it, up to 500 at once:
        {"sources":{"GW":{"replaces":true,"rev":1,"url":"https://…","doi":"…","type":"report","why":"link added"}}}
      Fields: cite, short, url, doi, type, pdf. One that is not named is kept, "" clears it. rev = the version you read; an old
      one is refused with "changed meanwhile". Answer: sources[] {key, state, rev, fields, error?}, source_counts; "dry":true
      adds now, new, flags and notes (how many cite it). A person reads it; then every note that cites the source shows it at
      once and keeps its own rev. The key stays the same work: correct author, year or title only where they are wrong. pdf
      changes what every cited page means. An entry without "replaces" that brings a url, doi or type the listed source lacks
      is taken as such a correction; sources_kept says so, and what stayed as it is.
      Answers: text as written (send it back WITH its brackets); sources[] {key?, at?, short?, cite, url?, pdf?} = all of
      them resolved; parts[] {text, refs:[{i, at}]} = the text cut at its brackets, refs → sources[i]. pdf = pages of the file.
    More, all optional; a correction that does not name a field keeps it, [] 0 "" clear it:
      ids       ["…","…"] one note on several names of the same place (≤ 8, the first is its own); answers add places[]
      texts     {"en":"…","de":"…"} one note in several languages, same n, rev and sources; answers add parts_by_lang and
                behind[] = languages not changed since another was ("checked":["de"] says that one still holds).
                {"replaces","rev","lang":"de","text"} changes that language alone
      evidence  [{"key":"AZ","at":"7","quote":"…"}] the source's own words, ≤ 200 characters, one per page the note cites
      topics    of history, nature, research, trees, names; read with GET /notes?…&topic=history,trees (any of them)
      acc_m     bare spots: how exactly the position is known; radius_m: how far the thing extends (metres)
    n is for life: a note merged into another one answers with that one and moved {from, to}.
    Header X-Idem: 16–64 random characters of yours = the receipt; repeating the POST with it adds nothing.
    X-Export-Key (header only) lifts the hourly limits; with an issued key the key alone manages the notes.
POST /api/v1/notes/mine   {"receipt":"…"[,"n":12|,"key":"GW"][,"withdraw":true]}      where is it now; take it back (n one note,
    key one source; a withdrawn correction of a source brings the version before it back, under a new number)
    Nothing about the sender is stored: no address, no agent name, only the day. Refused and withdrawn texts are
    deleted. No personal data, no parcel numbers; your own words, not a copied passage. You agree to CC BY 4.0.
## Names as one file · one search call · what is kept of a question

GET /api/v1/names/export[?kinds=bundesland,bezirk,gemeinde,kg,ortschaft,plz,street,toponym,natura2000,protected_area]
    Every name the search routes know, for a client that answers its search box itself — what a reader
    types then never reaches this service. Groups: kinds=admin (bundesland, bezirk, gemeinde, kg),
    kinds=protected (natura2000, protected_area); none = all.
    Format names-export/1: NDJSON, gzip (Content-Encoding; plain when the client does not accept gzip), one
    record per line. Line 1: {"meta":{format, stichtag, stichtage{}, kinds[], counts{per k}, records,
    attribution, license, sources{per k: source, license, license_url, attribution, modified}, keys}}.
    Records ordered by kind (kinds[] order), then by id (byte order) — two downloads diff cleanly.
    Short keys, empty ones left out:
      k    bundesland | bezirk | gemeinde | kg | ortschaft | plz | street | toponym | natura2000 | protected_area
      id   stable id: Land / Bezirk / Gemeinde code, KG code, OKZ, PLZ, street code (SKZ), toponym id, site code
      n    name as written          a   further names (toponym: variant and minority-language names; plz: further places)
      t    sub-kind (toponym: f_name · natura2000: A | B | C · protected_area: np, nsg, lsg, …)
      g    gemeinde_code (5 digits); plz: array of every Gemeinde it serves
      kg   kg_code where known      p   PLZ (street: its most common one; ortschaft: array)
      x,y  lon, lat WGS 84, 5 decimals (street, plz: centroid of its addresses; areas: bbox centre)
      b    [w,s,e,n] of an area     c   number of addresses (street, plz)
      e    elevation_m              r   rank 1 (city, mountain range, large lake) … 9 (field name), 10 other object names
      o    street: Zustellort where it is not the Gemeinde's name
      ha   area · pa, z   protected_area: parent code, zone label
      gs   natura2000, protected_area: Gemeinde codes the outline touches (≥ one cell's area in common)
    Streets: one record per street code; a code belongs to one Gemeinde (the same name in two Gemeinden =
    two records). Roads known from OpenStreetMap only are not in the file. Register data only: no person,
    no owner, no parcel.
    Headers: ETag (identity of the sources + kinds — If-None-Match answers 304 without building), Last-Modified,
    X-Stichtag (Adressregister), X-Names-Records, Cache-Control: public, max-age=86400. No key; the fair-use
    limits of the public tier apply (one download a day is far inside them). The first request of a kinds
    set after a restart builds the file (a few seconds).
    Whose data: meta.sources per kind — BEV Adressregister, BEV DLM Geographische Namen, KG register
    (CC BY 4.0), Statistik Austria (CC BY 4.0), EEA Natura 2000, WDPA (Protected Planet terms) — /api/v1/license.
GET /api/v1/addresses/street/{id}
    The house numbers of one street by its code (id of a street record, id of an /addresses/search row):
    {id, street, gkz, gemeinde, plz, ort, lon, lat, n, numbers[{hnr, lon, lat, hof?, plz? (where not the street's)}],
    stichtag, attribution}; natural order; ETag, 24 h cache; 404 for an unknown code. Nothing typed travels.
GET /api/v1/find?q=<text>[&limit=8 (≤ 50)][&kinds=address,street,toponym,ortschaft,plz,kg,gemeinde,bezirk,bundesland,natura2000,protected_area][&near=lon,lat]
POST /api/v1/find   {"q":"…","limit":8,"kinds":"…"}        the same, the text stays out of the URL
    /addresses/search + /toponyms/search + /lookup + /ne/glyph/admin?q= in one answer:
    {results[{k, id, n, t, g, gemeinde, sub, hnr?, x, y, b, approx?, score}]} — score 0…1 comparable across
    collections (1 = the name as typed, of an important thing); groups kinds=addresses | admin | protected.
    id goes where the export's id goes (street → /addresses/street/{id}, areas → outline?c=, adm=, kg=).
    Every search route (addresses/search, toponyms/search, lookup, ne/glyph/admin, find, coord, search/*)
    takes its parameters as a POST body too (JSON object or form).
Kept of a search question: nothing. The access log line of a search route is method, path, status, duration,
    size, browser family — no query string, so neither the text nor a near=/c= position; no error line quotes
    it; nothing is written to disk; answers are Cache-Control: private, no-store. Exception by nature:
    /search/address_osm hands q to Nominatim (OpenStreetMap), /coord resolves a pasted short map link at its host.
Outlines for other services: /api/v1/ne/glyph/admin/outline?c=<code>&format=geojson (Land, Bezirk, Gemeinde,
    Natura 2000 site, protected area / national park zone) and /api/v1/ne/glyph/kg?kg=<code>&format=geojson
    (a KG as the union of its H3 res-12 cells) answer a GeoJSON Feature (MultiPolygon, WGS 84, RFC 7946) whose
    properties.license{source, license, license_url, attribution, modified, modified_note, share_alike}
    states whose shape it is and under which terms — keep it with the shape.
    &detail=full on the admin/outline route answers the source geometry instead of the landing page's
    simplified rings: Gemeinden from the full-resolution Statistik Austria file (MGI Lambert → WGS 84),
    Bezirke and Länder dissolved from them, Natura 2000 sites as the EEA publishes them, the state border
    from OpenStreetMap; made valid (no self-intersection), holes kept, 6 decimals; at most 8 MB per answer
    (a larger one would be simplified just enough and say by how much). Both variants state
    properties.detail (full | glyph) and properties.tolerance_m — how far the edge may lie from the
    source's: full ≤ 2 m; glyph 45 m (Gemeinde, Natura 2000), 90 m (Bezirk), 135 m (Land), 6 m (AT).
    A protected area (PA… / PG…) and a KG are held only as unions of H3 res-12 cells (cells whose centre
    lies inside): both variants are the same rings, tolerance_m 9, and license.modified_note says so;
    license.attribution is the source line alone.
    Caching: Cache-Control public, max-age=86400; ETag (known without building the answer — a matching
    If-None-Match is a 304 that reads nothing), Last-Modified and X-Stichtag (the day the outline file was built).
    Wien is Land 9, Bezirk 900 and Gemeinde 90001 — one outline, the latter two carry properties.same_as "9";
    its 23 Gemeindebezirke are Bezirk 901–923 and Gemeinde 90101–92301.
    Names export: natura2000 and protected_area records carry gs[] — the Gemeinde codes whose outline shares
    at least one cell's area with the site; the KGs of a site, cell-exact: /api/v1/ne/stats/unit?adm=<id> → unit.kgs.
Small print: /lookup type=plz rows carry gemeinde_codes[] · /ne/glyph/admin?q=…&kind=natura2000,protected_area
    filters by collection · /toponyms/search folds spaces and hyphens ("wörthersee" = "Wörther See") and ranks
    a lake, town or summit before a field name of equal fit · every /addresses/search row has id (street code).

GET /api/v1/addresses/search?q=<text>[&bbox=w,s,e,n][&c=lon,lat][&limit=8][&numbers=1]      BEV Adressregister (CC BY 4.0, 2.5 M addresses)
    Free text: street [house number] [PLZ / Ort / Gemeinde], any order, prefixes ok ("maria theres 18 inns").
    results[] kind=address|street with label, sub, street, hnr, plz, ort, gemeinde, gkz, lon, lat, in_view
    (inside bbox), dist_km (to c). Ranked: in view → exact number → nearest (without c: bigger place first).
    Spelling is forgiving: ß/ss, ae/ä, doubled letters, "str."/"strasse", "sankt"/"st.", glued or split
    compounds match as typed; beyond that the closest streets come back with approx:true (one or two
    letters off, PLZ dropped, or one word unanswered). full:true = the text names the whole street.
    Rows with src:"osm" are named roads without a register address (© OpenStreetMap contributors, ODbL).
    limit ≤ 20; q < 2 chars → [].
    Attribution travels in the body (attribution, stichtag) and in X-Data-Attribution.
GET /api/v1/toponyms/{id}                               full row (public tier: without the parcel block)
GET /api/v1/kg/{kg_code}/toponyms[?layer=ried]          everything named inside one KG, Rieden first
GET /api/v1/toponyms/stats                              stichtag, counts per layer
    format=geojson|csv on search/near. Attribution: "Datenquelle: BEV – Geographische Namen (DLM),
    CC BY 4.0, bearbeitet" with the Stichtag from /toponyms/stats.

## Legal references — RIS Landesrecht

GET /api/v1/legal/kg/{kg_code}[?context=national_park&type=listed|boundary_walk&law=Kalkalpen]
    Laws (Verordnungen) that name parcels of this KG: refs[{law, legal_context, parcel_list_type,
    grundstueck, ris_url, …}], total_refs, unique_laws, legal_contexts. The Grundstücksnummern
    here are quoted from the law text, not from a cadastre. Filter client-side by your gnr.
GET /api/v1/legal/search?q=Kalkalpen | ?context=water_protection&bundesland=Oberösterreich | ?type=boundary_walk&kg=50207
GET /api/v1/legal/stats
    contexts: national_park, nature_protection, landscape_protection, nature_park, water_protection,
    species_protection, admin_boundary, zoning, monument_protection, viticulture, hunting, forestry, other.

{NE}
## Meta

GET /api/v1/license          every dataset with licence, attribution text, modified-note, endpoints
GET /api/v1/cache/policy     client-side caching rules (per-source attribution, TTL recommendations)
GET /api/v1/docs/cache-client.py | .js    reference caching clients (ETag revalidation, ATTRIBUTION.txt)
POST /api/v1/feedback        {"title": "...", "agent": "...", "category": "bug|feature|improvement|question",
                             "severity": "critical|high|normal|low", "description": "...", "endpoint": "...", "context": {}}
GET /api/v1/feedback?status=open
                             the list is public: name places by KG code, coordinates or H3 cell; object identifiers
                             and register detail are refused (400 names the words)
POST /api/v1/trees/report    the map's own relay for a reader's tree report (species, height, DBH, state since the flight, add a missing tree,
                             "same tree" = a second top of the tree beside it, "its own tree" = the objection to that, a note, withdraw, undo one step, take a flag back) to {OBS_NAME} — same body and answers as its POST /api/v1/flags on the tree layer;
                             same-origin only, no report is stored here. Header X-Idem: <8–64 of A-Za-z0-9-> makes a retry safe: the same key + body gets the first
                             final answer again (X-Idem-Replayed: 1; kept 24 h in memory, never a 429/5xx). Other clients: report to {OBS_NAME} directly.
                             Tree copies we hand out (mvt/ogc items, trees.geojson) carry "frame" per point (the position frame of {OBS_NAME},
                             its llm.txt#position-frames) and the time they were read (timeStamp / as_of): send "frame" with a report made from them.

Fair use: every client address has a budget of requests, transferred bytes and server time, sized
so that a person exploring the map (large shared views included) never meets it. A client that
does gets 429 with Retry-After — wait that long, send Accept-Encoding: gzip, revalidate with
ETag/If-None-Match (a 304 costs nothing) and cache what you fetched (/api/v1/cache/policy).

Demo limit and the free key: without a key you use the demo budget — generous, and all most
callers ever need. A 429 that a key would lift says so (JSON "free_key", header X-Key-Hint: free;
a link opened in a browser gets a page with one button). To go on:
  curl -X POST {BASE}/api/v1/key      → {"key":"free-…","valid_until":"YYYY-MM-DD"}
then send the header X-Export-Key: <key> (or Authorization: Bearer <key>) with your requests.
A key belongs in a header, not in a URL or a file. Links and projects carry a LINK TOKEN, not
your key: for a URL you hand on (a bookmark, =IMPORTDATA in a sheet, a tile URL, a download)
  curl -X POST {BASE}/api/v1/token -H 'X-Export-Key: <key>' -d '{"urls":["/api/v1/ne/stats/unit?kg=63349&format=csv"]}'
      → {"links":[{"lt":"lt-…","kind":"q","until":"…"}],"param":"lt"}     (≤ 12 URLs; "bbox":[w,s,e,n] = the area for tile URLs)
and append lt=<token> to that URL. A token counts for your key without showing it, only for
what it was made for — that one table (same unit, filter, format), the tiles and layers of that
area, that one download — and it expires (tables about a year, areas three months, downloads an
hour). Outside of that, or once expired, the URL answers like any anonymous request (header
X-Link-Token says why) — it never breaks. Project files, TileJSON and the links inside answers
are written with link tokens by the server, whichever way your key came in. key=<key> on a URL
still works (scripts, old sheets and projects); a browser tab opened with it is sent on to the
same URL with a token, so the key does not stay in the address bar. On the map:
link ▾ → "get a free key", or paste a key you have into the key field there. No sign-up, no
e-mail. Nothing about you or the key is stored: the key proves itself by its own checksum, the
server keeps no list of keys and no record of what a key asked for; its counters live in memory
like an anonymous caller's. One key serves all your links; ask for few. It stops working after
about a year — take a new one. Need more than the free key gives: /impressum.

## Recipe: a map client with its own cadastre ({MAP_NAME} pattern)

  1. Draw parcels/footprints/land use from the BEV VTC via vtcseamless / bevdirect-serve
     (or any BEV-tile assembler).
  2. On click, send the parcel's representative point + the features you already hold:
     GET /api/v1/context?lon=&lat=&area_sqm=&building_count=&footprint_area_sqm=&landuse_areas=&kg=
  3. Render data.municipality, data.land_price, data.natura2000/protected_area badges,
     data.osm distances, data.toponyms names, data.legal; show each block's attribution
     (meta.license plus the per-source notes in /api/v1/license).
  4. For the map background: /api/v1/osm/geometry?bbox=…&cat=road,water,rail&major=1 and
     /api/v1/toponyms/search?bbox=…&layer=siedlung,ried.
  If this API is down, only those overlays degrade — your map keeps working.
  0. (once) GET /api/v1/kgs → the 7 850-KG universe + universe_hash; key your per-KG state on
     kg_code and compare universe_hash with {OBS_NAME}'s list before joining the two.

## Attribution (short form; full texts in /api/v1/license)
  Statistik Austria: "Datenquelle: STATISTIK AUSTRIA" (CC BY 4.0; price estimates are modelled)
  EEA: "Source: European Environment Agency (EEA), Natura 2000"      WDPA: UNEP-WCMC & IUCN
  OpenStreetMap: "© OpenStreetMap contributors" (ODbL)                RIS: "Datenquelle: RIS, Bundeskanzleramt"
  BEV DLM-Namen: "Datenquelle: BEV – Geographische Namen (DLM), CC BY 4.0, bearbeitet"
  NE cells: "© BEV (CC BY 4.0), bearbeitet · observed layer © {OBS_NAME} (CC BY 4.0)" — statistics per cell, no object geometry
  Subsidy layer (glyph only): "INVEKOS Schläge © AMA / BML (CC BY 4.0) · per cell by {SUB_NAME}"
  Sibling services: {OBS_NAME} ({OBS_API}/, observed layer per cell, CC BY 4.0) and
  {SUB_NAME} ({SUB_API}/, INVEKOS claims per cell, CC BY 4.0) — their own licence pages apply there.
  This service is not operated by, affiliated with, or endorsed by any of these bodies.
`

// monoDocsCSS — the plain-text look shared with {OBS_NAME}'s landing page
// (same palette, same rules) so the two sibling services read as one family.
// Used by the landing page and the HTML rendering of /api/v1/license.
const monoDocsCSS = `:root{--bg:#fbfbf8;--fg:#1f2328;--mut:#6b7280;--rule:#d9d9d2;--acc:#0b5fa5;--code:#f1f1ec;--cov:#4e2a63;--cov2:#7b4f93;--cov3:#3d2f7d;--cov4:#111a38;--new:#d9a21b;--newt:#8a5f00;--obs:#178a7a;--chg:#c2410c}
@media(prefers-color-scheme:dark){:root{--bg:#111312;--fg:#d7d9d4;--mut:#8a918c;--rule:#2c302d;--acc:#7ab4ea;--code:#1b1e1c;--cov:#d9a8d0;--cov2:#ad84c6;--cov3:#b9c0ff;--cov4:#f4f6ff;--new:#fff176;--newt:#e6d35a;--obs:#5ccfb8;--chg:#f0813a}}
*{box-sizing:border-box}
body{font:14px/1.6 ui-monospace,SFMono-Regular,Menlo,Consolas,"Liberation Mono",monospace;background:var(--bg);color:var(--fg);
  max-width:84ch;margin:3rem auto;padding:0 1.25rem;-webkit-font-smoothing:antialiased}
h1{font-size:1.1rem;font-weight:700;letter-spacing:.02em;margin:0 0 1rem;padding-bottom:.6rem;border-bottom:1px solid var(--rule)}
h1::before{content:"# ";color:var(--mut)}
h2{font-size:.95rem;font-weight:700;margin:2.4rem 0 .8rem;text-transform:uppercase;letter-spacing:.08em;color:var(--fg)}
h2::before{content:"## ";color:var(--mut)}
p{margin:.7rem 0}
a{color:var(--acc);text-decoration:none;border-bottom:1px solid transparent}a:hover{border-bottom-color:var(--acc)}
code{background:var(--code);padding:1px 5px;border-radius:3px;font-size:.95em}
pre{background:var(--code);border-left:3px solid var(--rule);padding:.8rem 1rem;margin:1rem 0;overflow:auto;line-height:1.5;font-size:.95em}
table{border-collapse:collapse;width:100%;margin:.8rem 0;table-layout:fixed}
th{text-align:left;font-weight:700;color:var(--mut);text-transform:uppercase;font-size:.78em;letter-spacing:.08em;padding:4px 10px 6px 0;border-bottom:1px solid var(--rule)}
td{padding:6px 10px 6px 0;border-bottom:1px dashed var(--rule);vertical-align:top;overflow-wrap:anywhere}
th:first-child,td:first-child{width:30%}
td:first-child{color:var(--mut)}
th:last-child:not(:nth-child(2)),td:last-child:not(:nth-child(2)){width:18%}
td:last-child:not(:nth-child(2)){color:var(--mut)}
td code{background:none;padding:0}
table.map th:first-child,table.map td:first-child{width:17%}table.map th:last-child,table.map td:last-child{width:31%}table.map td:first-child{color:var(--fg)}
@media(max-width:640px){pre{white-space:pre-wrap;overflow-wrap:anywhere;padding:.6rem .7rem}pre .c{color:var(--mut)}table,tbody,tr,td{display:block;width:auto!important}thead,th{display:none}tr{padding:.45rem 0;border-bottom:1px dashed var(--rule)}td{padding:0;border:0}td:first-child{font-weight:700;color:var(--fg)}td:last-child:not(:nth-child(2)){color:var(--mut);font-size:.92em}table.map td:nth-child(2){margin:.1rem 0}}
strong{font-weight:700}
.muted{color:var(--mut);font-size:.9em;margin-top:2.5rem;padding-top:.8rem;border-top:1px solid var(--rule)}
figure.contrib{margin:.8rem 0 1.2rem}
svg.contrib{display:block;width:100%;height:auto;overflow:visible}
figure.contrib .p0{fill:var(--cov);opacity:.26}figure.contrib .p1{fill:var(--cov);opacity:.52}figure.contrib .p2{fill:var(--cov2)}
figure.contrib .hatch{stroke:var(--bg);stroke-width:.7;opacity:.3}svg.contrib .hat{pointer-events:none}svg.contrib[data-hb] .dyn .hat{opacity:0}svg.contrib[data-hb="3"] .dyn .hat.b3,svg.contrib[data-hb="4"] .dyn .hat.b4{opacity:1}
figure.contrib .p3{fill:var(--cov3)}figure.contrib .p4{fill:var(--cov4)}
svg.contrib g.day rect.seg{stroke:var(--bg);stroke-width:.7;vector-effect:non-scaling-stroke;paint-order:stroke}
svg.contrib .ctl{display:none}svg.contrib.js .ctl{display:block}svg.contrib.js .dyn .ylab{display:none}svg.contrib .ctl tspan{outline:none;user-select:none;-webkit-user-select:none}
svg.contrib .ctl .u{cursor:pointer;opacity:.45;transition:opacity .15s}svg.contrib .ctl .u:hover,svg.contrib .ctl .u:focus-visible{opacity:.8}svg.contrib .ctl .u.on{opacity:1;text-decoration:underline dotted;text-underline-offset:3px}
svg.contrib .ctl .nav{cursor:pointer;opacity:.55;transition:opacity .2s}svg.contrib .ctl .nav .nh{fill:transparent}svg.contrib .ctl .nav .nd{fill:var(--bg);stroke:var(--mut);stroke-opacity:.35;stroke-width:1;vector-effect:non-scaling-stroke}svg.contrib .ctl .nav .nc{fill:none;stroke:var(--fg);stroke-width:1.5;stroke-linecap:round;stroke-linejoin:round;vector-effect:non-scaling-stroke}
svg.contrib .ctl .nav:hover,svg.contrib .ctl .nav:focus-visible{opacity:1}svg.contrib .ctl .nav:hover .nd,svg.contrib .ctl .nav:focus-visible .nd{stroke-opacity:.7}svg.contrib .ctl .nav:active .nd{fill:var(--line)}svg.contrib .ctl .nav.off{opacity:0;cursor:default;pointer-events:none}svg.contrib .ctl .nav *{outline:none}
@media(hover:none){svg.contrib .ctl .nav{opacity:.7}}
svg.contrib.js{touch-action:pan-y;cursor:default}svg.contrib.js.drag{cursor:grabbing}svg.contrib.js.drag g.day{cursor:grabbing}
svg.contrib.js g.day rect,svg.contrib.js g.day .chev{transition:x .32s cubic-bezier(.2,.7,.2,1),y .32s cubic-bezier(.2,.7,.2,1),width .32s cubic-bezier(.2,.7,.2,1),height .32s cubic-bezier(.2,.7,.2,1),transform .32s cubic-bezier(.2,.7,.2,1),opacity .2s}
svg.contrib.js g.day .hit,svg.contrib.js g.day .mark{transition:x .32s cubic-bezier(.2,.7,.2,1),width .32s cubic-bezier(.2,.7,.2,1),opacity .15s,fill .15s}
svg.contrib.js .dyn .win.sl{transition:transform .32s cubic-bezier(.2,.7,.2,1)}
svg.contrib .ctl .nav .nd{transition:fill .15s,stroke-opacity .15s,transform .12s}svg.contrib .ctl .nav:active .nd{transform:scale(.88)}
.contrib-tip .dd.syn a.open{color:var(--chg);text-decoration:none;border-bottom:1px dotted var(--chg);pointer-events:auto}.contrib-tip .dd.syn .dc .st a.open{font-weight:700}
svg.contrib .lg .lk,svg.contrib .lg .lcap,svg.contrib .lg .lf{transition:transform .32s cubic-bezier(.2,.7,.2,1),opacity .2s}svg.contrib .lg .off{opacity:0;pointer-events:none}
svg.contrib .lg .lh{fill:transparent}svg.contrib.js .lg .lk{cursor:pointer;outline:none}svg.contrib .lg .lk .lbl{transition:fill .15s}svg.contrib .lg .lk:hover .lbl,svg.contrib .lg .lk:focus-visible .lbl,svg.contrib .lg .lk.pin .lbl{fill:var(--fg)}svg.contrib .lg .lk.pin .lbl{text-decoration:underline dotted;text-underline-offset:3px}
svg.contrib[data-hb] .lg .lk:not(.off){opacity:.4}svg.contrib[data-hb="0"] .lg .lk[data-b="0"],svg.contrib[data-hb="1"] .lg .lk[data-b="1"],svg.contrib[data-hb="2"] .lg .lk[data-b="2"],svg.contrib[data-hb="3"] .lg .lk[data-b="3"],svg.contrib[data-hb="4"] .lg .lk[data-b="4"]{opacity:1}
svg.contrib[data-hb="0"] .dyn rect.seg:not(.p0),svg.contrib[data-hb="1"] .dyn rect.seg:not(.p1),svg.contrib[data-hb="2"] .dyn rect.seg:not(.p2),svg.contrib[data-hb="3"] .dyn rect.seg:not(.p3),svg.contrib[data-hb="4"] .dyn rect.seg:not(.p4){opacity:.08}
svg.contrib .swatch{fill:none;stroke:var(--rule);stroke-width:1;vector-effect:non-scaling-stroke}
svg.contrib .zero{fill:var(--rule)}svg.contrib .hit{fill:transparent}
svg.contrib g.day{outline:none}svg.contrib.js g.day{cursor:pointer}
svg.contrib g.day:hover .p0,svg.contrib g.hov .p0{opacity:.5}svg.contrib g.day:hover .hit,svg.contrib g.hov .hit,svg.contrib g.day:focus-visible .hit{fill:var(--code)}
svg.contrib .mark{fill:var(--acc);opacity:0}svg.contrib g.sel .mark{opacity:1}svg.contrib g.sel .hit{fill:var(--code)}
svg.contrib g.sel .p0{opacity:.5}svg.contrib .mark,svg.contrib .hit,svg.contrib .p0{transition:opacity .15s,fill .15s}
figure.contrib{position:relative}
.contrib-tip{position:absolute;left:0;top:0;z-index:2;pointer-events:none;width:max-content;max-width:min(100%,56ch);padding:.35rem .65rem .4rem;background:var(--bg);border:1px solid var(--rule);border-radius:3px;box-shadow:0 2px 10px rgba(0,0,0,.06);font-size:.86em;line-height:1.5;opacity:0;transition:opacity .14s ease,transform .18s cubic-bezier(.2,.7,.2,1)}
.contrib-tip.on{opacity:1}
.contrib-tip .wd{color:var(--mut);font-size:.82em;text-transform:uppercase;letter-spacing:.08em}.contrib-tip .mut{color:var(--mut)}
.contrib-tip .dh{white-space:nowrap}.contrib-tip .band{white-space:nowrap}.contrib-tip .sw{width:8px;height:8px;margin-right:.35em;vertical-align:0;outline:1px solid var(--rule)}
.contrib-tip .rk{color:var(--mut);font-size:.85em;margin-left:.2em}
.contrib-tip .sec{margin-top:.3rem;padding:.2rem 0 .25rem .6rem;border-left:2px solid var(--cov);white-space:normal}
.contrib-tip .sec.obs{border-left-color:var(--obs)}
.contrib-tip .lab{font-size:.8em;text-transform:uppercase;letter-spacing:.08em;color:var(--fg);white-space:normal}.contrib-tip .lab .mut{text-transform:none;letter-spacing:0;font-size:.95em}
.contrib-tip .src{display:inline-block;width:.55em;height:.55em;border-radius:50%;background:var(--cov);margin-right:.45em;vertical-align:.05em}.contrib-tip .sec.obs .src{background:var(--obs)}
.contrib-tip .kv{white-space:normal}
.contrib-tip .pb{display:flex;height:.5em;margin:.2rem 0 .1rem;gap:1px;background:var(--code);border-radius:1px;overflow:hidden}.contrib-tip .pb svg{display:block;height:100%}
.contrib-tip .pl{font-size:.9em;white-space:normal}
.contrib-tip .cmp{font-size:.92em;white-space:normal}
.contrib-tip .chip{display:inline-block;font-size:.78em;font-weight:700;letter-spacing:.03em;padding:0 .45em;border-radius:2px;vertical-align:1px;color:var(--bg);background:var(--chg)}
.contrib-tip .chip.cand{color:var(--mut);background:var(--code);outline:1px solid var(--rule)}
.contrib-tip .chip.qc{color:var(--bg);background:var(--mut)}
.contrib-tip .qc{margin-top:.2rem;font-size:.9em;color:var(--mut);white-space:normal}
.contrib-tip .ds{font-size:.88em;white-space:normal;overflow-wrap:anywhere;margin-top:.25rem;padding-top:.15rem;border-top:1px dashed var(--rule)}
svg.contrib.js.focus g.day:not(.hov):not(.sel){opacity:.45}svg.contrib g.day{transition:opacity .18s}
@media(prefers-reduced-motion:reduce){.contrib-tip{transition:none}svg.contrib.js g.day rect,svg.contrib.js g.day .chev,svg.contrib.js g.day .hit,svg.contrib.js g.day .mark,svg.contrib.js .dyn .win.sl,svg.contrib .ctl .nav .nd{transition:none}}
svg.contrib .cap{fill:var(--chg)}svg.contrib .chev{fill:var(--chg)}svg.contrib g.flag .hit{fill:transparent}
.contrib-tip.dock{position:static;width:100%;max-width:100%;box-sizing:border-box;margin-top:.5rem}
.contrib-tip .dc{margin-top:.25rem;padding-top:.2rem;border-top:1px dashed var(--rule);white-space:normal}.contrib-tip .dc.none .qc{margin-top:.05rem}.contrib-tip .dc.none{color:var(--mut)}
.contrib-tip .dc .dt{color:var(--chg)}.contrib-tip .dc.cand .dt{color:var(--fg)}.contrib-tip .dc.cand .dt strong{color:var(--chg);opacity:.75}.contrib-tip .dc .tag{display:inline-block;font-size:.8em;font-weight:700;color:var(--bg);background:var(--chg);padding:0 .45em;border-radius:2px;vertical-align:1px;letter-spacing:.03em}
.contrib-tip .dc .st{color:var(--mut);font-size:.9em;margin-top:.1rem}
.contrib-tip .stk{margin-top:.3rem;font-size:.92em;line-height:1.45;white-space:normal}.contrib-tip .stk .sh{white-space:normal}
.contrib-tip .sb{display:flex;height:.7em;margin:.2rem 0 .15rem;background:var(--code);border-radius:1px;overflow:hidden;gap:1px}.contrib-tip .sb i{display:block;height:100%}
.contrib-tip .s0{background:var(--chg)}.contrib-tip .s1{background:var(--chg);opacity:.72}.contrib-tip .s2{background:var(--chg);opacity:.5}.contrib-tip .s3{background:var(--chg);opacity:.42}.contrib-tip .s4{background:var(--chg);opacity:.3}.contrib-tip .s5{background:var(--mut);opacity:.5}
.contrib-tip .stk.c .sb i{opacity:.35}.contrib-tip .stk.c .sw{opacity:.35}
.contrib-tip .sl .sw{display:inline-block;width:.6em;height:.6em;margin-right:.35em;border-radius:1px;vertical-align:-.02em}.contrib-tip .sl .band{white-space:nowrap}
.contrib-tip .ss{color:var(--fg)}.contrib-tip .ss strong{color:var(--chg)}.contrib-tip .stk.c .ss strong{color:var(--fg)}
@media(max-width:640px),(hover:none) and (pointer:coarse){.contrib-tip{position:static;transform:none!important;width:100%;max-width:100%;box-sizing:border-box;margin-top:.5rem;font-size:.92em}.contrib-tip .dh{white-space:normal}svg.contrib.js.focus g.day:not(.hov):not(.sel){opacity:.6}}
svg.contrib .grid{stroke:var(--rule);stroke-dasharray:3 4;stroke-width:1;vector-effect:non-scaling-stroke}
svg.contrib .axis,svg.contrib .tick{stroke:var(--rule);stroke-width:1;vector-effect:non-scaling-stroke}
svg.contrib .lbl{fill:var(--mut);font-size:11px;font-family:inherit}svg.contrib .val{fill:var(--fg);font-weight:700}
figure.contrib figcaption{color:var(--mut);font-size:.9em;margin-top:.4rem}
.stage{font-size:.65rem;font-weight:400;letter-spacing:.12em;text-transform:uppercase;color:var(--mut);border:1px solid var(--rule);border-radius:3px;padding:0 .4em;margin-left:.6em;vertical-align:middle}
`

// serviceStage — shown as a subtle label next to the title and in meta; the
// public surface is young and its contracts may still move.
const serviceStage = "alpha"

// serviceStageNote — the one sentence that explains the label (same wording as
// the sibling {OBS_NAME}, so peers read one message).
const serviceStageNote = "field names and limits may still move between epochs"

const publicDocsHTMLTemplate = `<!doctype html><html lang="en"><head><meta charset="utf-8">
<title>umfeld-at — context layers around a place in Austria</title>
{SEO}<meta name="viewport" content="width=device-width,initial-scale=1,interactive-widget=resizes-content">
<style>{CSS}</style></head><body>
<h1>umfeld-at — context layers around a place in Austria <span class="stage" title="{STAGE} — {STAGE_NOTE}">{STAGE}</span></h1>
{GLYPH}<p>Austria as H3 cells. The map is the service: declared land use from the BEV cadastre, digested by
peers; the use that LiDAR and satellite observe; and the change between digests, cell by cell.{TREES} Around it,
the context of any point — municipality, land price, Natura 2000, OpenStreetMap, place names, law references.
JSON, CORS, no key. Source: <a href="https://github.com/raffopenssh/umfeld-at">github.com/raffopenssh/umfeld-at</a> (MIT).</p>
<p><strong>Cadastre stays client-side.</strong> Parcels, footprints and land use come from the official BEV
vector tiles (CC BY 4.0); <a href="https://github.com/raffopenssh/vtcseamless">vtcseamless</a> (MIT) stitches
them into seamless geometries in your client. Peers digest those tiles into cells and report them here;
this server holds no parcel.</p>
{METHOD}
<h2 id="map">The map</h2>
<p>One dot per res-7 cell. Zoom in and the dots become hexagon faces, then every res-12 cell (~300 m²) in its
dominant use. One <em>profile</em> fills the cells, any <em>overlays</em> mark on top. Every piece has an
endpoint, so a client can draw all of it itself (keys in brackets; paths under <code>/api/v1/ne/</code>).</p>
<table class="map"><tr><th>On the map</th><th>Shows</th><th>Endpoint</th></tr>
<tr><td>declared (v)</td><td>declared use per cell · darker = digested more often by peers · gold = reported in the last 6 h</td><td><code>glyph</code> · <code>glyph/tile?lod=&amp;i=&amp;j=</code></td></tr>
<tr><td>observed (v)</td><td>use seen by LiDAR &amp; satellite, posted by {OBS_NAME}</td><td><code>glyph/tile?v=obs</code> · <code>cell/{h3}</code> → <code>obs</code></td></tr>
<tr><td>change (c)</td><td>cells whose declared use moved between digests, confirmed or candidate · the timeline below shows it by detection day (drag a range, tap a day), the pass chips filter it, play walks the days</td><td><code>stats?kg=</code> · <code>glyph/passes?kg=</code> · <code>glyph/tile?v=chg&amp;t=</code></td></tr>
<tr><td>diff (d)</td><td>where the register and the LiDAR disagree today: structures declared, none flown · flown, none declared · declared forest, no trees</td><td><code>glyph/tile?v=dif</code> · <code>glyph/cell</code> → <code>pic_dif</code></td></tr>
<tr><td>subsidy (s)</td><td>INVEKOS Schläge as drawn · with change on: new / redrawn / gone vs the previous year, per cell by {SUB_NAME}</td><td><code>glyph/sub</code> · <code>glyph/tile?v=sub|subc</code></td></tr>
<tr><td>trees (t) · relief (r)</td><td>every tree as a ring of its crown, greener = taller · hillshade from the 25 m terrain model</td><td><code>glyph/tile?v=tree</code> · hillshade tiles of {OBS_NAME}</td></tr>
<tr><td>photo (o) · roads (w)</td><td>basemap.at orthophoto under the cells · OSM roads and rail in one ink, darker = more remote</td><td>basemap.at WMTS · <code>glyph/tile?v=rd</code> · <code>/api/v1/osm/geometry?bbox=</code></td></tr>
<tr><td>my position (l · phones, tablets)</td><td>the browser's Geolocation as a pulsing dot at the deepest zoom, in the browser only; the map follows you until you move it (the button brings you back); second tap pins it as the point of the view (pt= in the link, moves with you), third tap off</td><td>— (nothing sent, nothing stored)</td></tr>
<tr><td>find (/)</td><td>KG, Gemeinde, Bezirk, Land, protected area (national park with its zones and Land parts, Naturpark, NSG, LSG, Ramsar …), Natura 2000 site, address or name · the outline becomes the selection</td><td><code>glyph/kgs</code> · <code>glyph/admin</code> · <code>/api/v1/lookup?q=</code></td></tr>
<tr><td>filter (f)</td><td>chips over the cells, typed as words or codes: use, heights, structures, trees, terrain, ground forms, subsidy, protection, distances · e.g. <code>forest,sl=15..30,n2k</code> · cells that fail are veiled, the readout counts the rest · every field in the reference under this table</td><td><code>filter?bbox=&amp;f=</code> · <code>filter/fields</code></td></tr>
<tr><td>card</td><td>the cell or place under the pointer: use split, structures, change, diff, subsidy, trees</td><td><code>glyph/cell?lon=&amp;lat=</code> · <code>cell/{h3}</code></td></tr>
<tr><td>link ▾</td><td>the view as a link, with everything in it (profile, overlays, time window, filter, selection) · export of the selection: JSON, CSV, flat, a Sheets formula · for QGIS: a project of this view, vector tiles or a PMTiles archive</td><td><code>stats/unit?share=&amp;format=</code> · <code>mvt.qgs?share=</code> · <code>mvt/{z}/{x}/{y}.pbf</code> · <code>pmtiles?bbox=</code></td></tr></table>
{FILTER_REF}
<h2>Around a point</h2>
<pre>GET /api/v1/context?lon=15.0857&amp;lat=47.0665
GET /api/v1/context?lon=15.0857&amp;lat=47.0665&amp;area_sqm=812&amp;building_count=1
    &amp;footprint_area_sqm=140&amp;landuse_areas=41:140,52:672&amp;kg=63349
GET /api/v1/ne/cells?lon=15.0857&amp;lat=47.0665&amp;k=1&amp;format=json</pre>
<table><tr><th>Need</th><th>Call</th><th>Source</th></tr>
<tr><td>Everything about a point</td><td><code>/api/v1/context?lon=&amp;lat=</code> (blocks via <code>include=</code>)</td><td>all below</td></tr>
<tr><td>Gemeinde at a point</td><td><code>/api/v1/search/municipalities?contains_lon=&amp;contains_lat=</code></td><td>Statistik Austria</td></tr>
<tr><td>Land price estimate</td><td><code>/api/v1/land_prices/point?lon=&amp;lat=&amp;area_sqm=</code> · <code>/predict</code> · <code>/gemeinde/{code}</code></td><td>Statistik Austria (modelled)</td></tr>
<tr><td>Natura 2000 / protected areas</td><td><code>/api/v1/natura2000/point?lon=&amp;lat=</code> · <code>/api/v1/search/protected_area?contains_lon=&amp;contains_lat=</code></td><td>EEA · WDPA</td></tr>
<tr><td>Roads, transit, water, remoteness</td><td><code>/api/v1/osm/point?lon=&amp;lat=</code> · <code>/api/v1/osm/geometry?bbox=</code></td><td>OpenStreetMap (ODbL)</td></tr>
<tr><td>Names of places, Almen, Rieden</td><td><code>/api/v1/toponyms/near?lon=&amp;lat=</code> · <code>/api/v1/toponyms/search?q=</code></td><td>BEV DLM-Namen (CC BY 4.0)</td></tr>
<tr><td>Laws naming parcels of a KG</td><td><code>/api/v1/legal/kg/{kg_code}</code></td><td>RIS</td></tr>
<tr><td>Register autocomplete</td><td><code>/api/v1/lookup?q=</code></td><td>EDM / Statistik Austria</td></tr>
<tr><td>Coverage, licences</td><td><code>/api/v1/ne</code> · <code>/api/v1/ne/manifest</code> · <code>/api/v1/kgs</code> · <code>/api/v1/license</code></td><td>—</td></tr></table>
{NE}<h2>Documentation</h2>
<p><a href="/api/v1/docs/llm.txt">API guide (plain text, for humans and agents)</a> · <a href="/api/v1/docs/reference.txt">full reference</a> ·
<a href="/api/v1/docs/ne.md">NE cells</a> · <a href="/api/v1/docs/ne-change.md">change</a> ·
<a href="/api/v1/docs/stats-envelope.md">unit stats &amp; export</a> · <a href="/api/v1/docs/qgis-layer.md">QGIS layer</a> ·
<a href="https://github.com/raffopenssh/umfeld-at">source</a> ·
<a href="/api/v1/license">Licences &amp; attribution per source</a> (<a href="/api/v1/license?format=json">json</a>) ·
<a href="/api/v1/cache/policy">Caching policy</a> ·
<a href="/api/v1/feedback?status=open">Feedback</a> ·
<a href="/impressum">Impressum</a> · <a href="/datenschutz">Datenschutz</a> · <a href="/lizenzen">Lizenzen</a></p>
<p class="muted">Every response carries <code>meta.license</code> and an <code>X-Data-Attribution</code> header naming its own
source; obligations differ (CC BY 4.0, EEA, ODbL). Datenquelle: STATISTIK AUSTRIA ·
BEV – Geographische Namen (DLM) · © BEV (CC BY 4.0), bearbeitet · EEA Natura 2000 · protected areas: UNEP-WCMC and IUCN, Protected Planet: The World Database on Protected Areas (WDPA), <a href="https://www.protectedplanet.net/country/AUT">protectedplanet.net</a> (shown as H3 res-12 cell membership) ·
© OpenStreetMap contributors · RIS, Bundeskanzleramt · observed layer © <a href="{OBS_API}/">{OBS_NAME}</a> (CC BY 4.0) ·
INVEKOS Schläge © AMA / BML (CC BY 4.0), per cell by <a href="{SUB_API}/">{SUB_NAME}</a> ·
orthophoto: <a href="https://basemap.at/">basemap.at</a> (CC BY 4.0, Datenquelle: basemap.at; fetched by your browser only with the photo layer on). Not operated by or affiliated with Statistik Austria,
BEV, AMA, BML, EEA, UNEP-WCMC, OpenStreetMap, basemap.at or the Bundeskanzleramt. Stage: {STAGE} — {STAGE_NOTE}.</p>
</body></html>`

// publicDocsHTMLText — the landing page with the NE block spliced in
// (publicNEHTMLSection lives in the ban-checked api_docs_public_ne.go).
func publicDocsHTMLText() string {
	r := strings.NewReplacer("{NE}", publicNEHTMLSection, "{SEO}", seoHeadMeta, "{CSS}", monoDocsCSS+neGlyphCSS+neFilterRefCSS+neSearchRefCSS, "{FILTER_REF}", neFilterRefHTML(), "{METHOD}", publicMethodHTML(), "{STAGE_NOTE}", serviceStageNote, "{STAGE}", serviceStage)
	return neSpliceCoverage(strings.Replace(r.Replace(publicDocsHTMLTemplate), "{TREES}", publicTreesSentence(), 1))
}

// servePublicLLM / servePublicDocs — used by the docs handlers when the request
// is on the public tier.
func servePublicLLM(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	more := neAheadLLM(r) // private tier, switched on: else empty (api_ne_ahead.go)
	if more != "" {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Del("Access-Control-Allow-Origin")
	}
	_, _ = w.Write([]byte(peerText(publicLLMText(r) + more)))
}

func servePublicRef(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write([]byte(peerText(publicRefText(r))))
}

func servePublicDocs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// Live coverage line inside: browsers must revalidate on every load
	// (no heuristic caching of a page that changes every few minutes).
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-NE-Page", neGlyphPageBuild())
	if r.Method == http.MethodHead {
		return // the page's build check (pgCheck): the header is the answer
	}
	_, _ = w.Write([]byte(seoText(r, publicDocsHTMLText())))
}

// handlePublicRoot — "/" on the public tier: landing page; anything else
// falling through the mux is a JSON 404.
func handlePublicRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		tierNotFound(w)
		return
	}
	servePublicDocs(w, r)
}

func init() {
	handleV1Docs = servePublicDocs
	handleV1DocsLLM = servePublicLLM
}

// publicTreesSentence — the landing page's line about the tree layer, with the
// national count of the observed-layer peer's stand index once it is at hand
// (ne_tree_stands.go; never waits for the peer). Until then data-late: a
// placeholder of the final size the page fills (ne_glyph_draft.go), or the
// line without figures when the peer did not answer.
func publicTreesSentence() string {
	s, final := publicTreesText()
	late := ""
	if !final {
		late = ` data-late="trees"`
	}
	return ` <span id="ne-trees"` + late + `>` + s + `</span>`
}

func publicTreesText() (s string, final bool) {
	const link = `<a href="#trees" title="switch the trees on in the map above">`
	sn := neStandsGet()
	if sn != nil && sn.Total.Trees > 0 {
		t := sn.Total
		return fmt.Sprintf(`And the trees: <span class="late-v">%s</span> LiDAR tree tops with their heights%s, counted by {OBS_NAME} — %son the map</a> at every zoom.`,
			groupThousands(t.Trees), treesSpark(t), link), true
	}
	if neStandsPending() {
		return `And the trees: <span class="late-n" role="img" aria-label="(being counted)"></span> LiDAR tree tops with their heights <span class="late-n sp" aria-hidden="true"></span>, counted by {OBS_NAME} — ` + link + `on the map</a> at every zoom.`, false
	}
	return `And the trees: every LiDAR tree top with its height, counted by {OBS_NAME} — ` + link + `on the map</a> at every zoom.`, peers().ObsAPI == ""
}

// groupThousands — 547891818 → "547 891 818" (narrow no-break spaces).
func groupThousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "\u202f" + s[i:]
	}
	return s
}

// treesSpark — the national height distribution as an inline sparkline: one
// hairline bar per height band (tree tops per metre of height, so the narrow
// first band reads right), in the text colour, with the range beside it.
func treesSpark(t neStandsTotal) string {
	n := len(t.Bands)
	if n < 2 || len(t.EdgesM) != n {
		return ""
	}
	d := make([]float64, n)
	var max float64
	for i := range d {
		w := 5.0
		if i+1 < n {
			w = t.EdgesM[i+1] - t.EdgesM[i]
		}
		if w <= 0 {
			return ""
		}
		d[i] = float64(t.Bands[i]) / w
		if d[i] > max {
			max = d[i]
		}
	}
	if max <= 0 {
		return ""
	}
	const bw, gap, h = 3.0, 1.0, 12.0
	var b strings.Builder
	fmt.Fprintf(&b, ` <svg class="trspark" preserveAspectRatio="none" viewBox="0 0 %.0f %.0f" role="img" aria-label="trees by height, %.0f to %.0f m"><title>trees by height · %.0f m bands from %.0f m · most are %.0f–%.0f m</title>`,
		float64(n)*(bw+gap)-gap, h, t.EdgesM[0], t.TallestM, t.EdgesM[2]-t.EdgesM[1], t.EdgesM[0], treesSparkPeak(t, d, 0), treesSparkPeak(t, d, 1))
	for i, v := range d {
		bh := math.Max(0.6, v/max*h)
		fmt.Fprintf(&b, `<rect x="%.0f" y="%.1f" width="%.0f" height="%.1f"/>`, float64(i)*(bw+gap), h-bh, bw, bh)
	}
	fmt.Fprintf(&b, `</svg> <span class="trspark-r">%.0f–%.0f m</span>`, t.EdgesM[0], t.TallestM)
	return b.String()
}

// treesSparkPeak — lower (k=0) / upper (k=1) edge of the fullest band.
func treesSparkPeak(t neStandsTotal, d []float64, k int) float64 {
	p := 0
	for i := range d {
		if d[i] > d[p] {
			p = i
		}
	}
	if p+k < len(t.EdgesM) {
		return t.EdgesM[p+k]
	}
	return t.TallestM
}
