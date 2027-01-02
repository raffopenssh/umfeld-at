// api_docs_public_ne.go — public documentation of the NE read API.
//
// Two renderings: the `## NE cells` section of the public llm.txt
// (publicNELLMSection, spliced into publicLLMTemplate) and
// GET /api/v1/docs/ne.md — the stored contract docs/ne-cells.md rendered
// through the public vocabulary (nePublicDocText). Both are covered by
// TestNEPublicWordBan together with this file: the public vocabulary is
// KG, unit (land unit), register, structure, declared / observed.
package main

import (
	_ "embed"
	"fmt"
	"log"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

//go:embed docs/ne-cells.md
var neContractMD string

//go:embed docs/ne-change.md
var neChangeMD string

//go:embed docs/stats-envelope.md
var neStatsEnvelopeMD string

//go:embed docs/qgis-layer.md
var neQGISLayerMD string

// serveNEQGISLayerDoc — /api/v1/docs/qgis-layer.md (public: MVT + PMTiles setup).
func serveNEQGISLayerDoc(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write([]byte(peerText(neQGISLayerMD)))
}

// serveNEStatsEnvelopeDoc — /api/v1/docs/stats-envelope.md (public, same text on both tiers).
func serveNEStatsEnvelopeDoc(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write([]byte(peerText(neStatsEnvelopeMD)))
}

const publicNELLMSection = `
## NE cells — declared land-use statistics per H3 cell (tokenless, H3-keyed)

Complementary to {OBS_NAME} ({OBS_API}/ — the OBSERVED layer per
cell: LiDAR heights, tree apices, structures, NDVI, forest loss, terrain; same H3 res-12 ids;
GET /api/v1/cells?bbox= | ?lon=&lat=&k= | /api/v1/cells/{h3} | /api/v1/kg/{code}/cells, spec
/api/v1/docs/llm.txt#cells there). We serve the DECLARED layer (lu = BEV survey, bev = bevdirect
baseline) and the obs rows srtm posts to us opaque. Join = cell_id, client-side. Contract:
/api/v1/docs/ne.md · attribution "© BEV (CC BY 4.0), bearbeitet · observed
layer © {OBS_NAME} (CC BY 4.0)". Rate: 20 r/s per client (burst 60) → 429
(+ the fair-use budgets of llm.txt §Meta).

GET /api/v1/ne                              frozen{} pin, endpoints, counts, dictionary ids
GET /api/v1/ne/manifest[?fields=digests]    per-KG status/digests (ETag; digests ≈ 60 KB gz)
GET /api/v1/ne/manifest?since=<generated_at>   delta: only kgs with updated_at ≥ since + counters + frozen + queue, delta:true; cursor = generated_at
                                            of your last answer; older than retention_s (7 d) → full body, delta:false (replace).
                                            updated_at = latest built_at or obs.counts_at (last blank_n/nodata_n recount), whichever is later
GET /api/v1/ne/{kg}[?layers=lu,bev,obs][&format=json]   whole-KG container (application/vnd.ne-cells,
                                            ETag "ne-<lu digest>-<obs digest|->", Range, 304; unbuilt → 404 + Retry-After)
    layers=declared                         THE CURRENT DECLARED LAYER: per cell the peers' chunk-log view (latest confirmed
                                            version, else baseline) → the peer's bevdirect build → the frozen index epoch (lu).
                                            On /{kg} one NEC1 section (header source chunks@<state>, view{…}, register bytes
                                            zero, X-NE-Declared-Source), on /cells /cell /chunk the same rows (bin|json; zstd →
                                            400), json carries declared:"view". ETag carries the view state, max-age=300.
                                            lu = the frozen index epoch (immutable); lu,declared together → 400.
                                            A logged res-10 chunk is authoritative for its cell set: a bev/lu cell the
                                            logged build no longer holds is served only from a neighbour KG whose rows
                                            cover it; if no KG's view holds it, the old row comes back with
                                            flags.superseded:true (bin: flags bit 7, serve time only) — never a hole.
                                            Superseded cells are not in the set /{kg}/declared serves (nor the manifest's
                                            declared{}); they vanish for good once a neighbour's rows or a new bev take them.
GET /api/v1/ne/{kg}/head                    section headers only
GET /api/v1/ne/dict/{id}                    zstd dictionary (16 KB, immutable) named by X-NE-Dict
GET /api/v1/ne/chunk/{h3_res9}              THE primitive: all rows of one res-9 cell (343 res-12 children)
    format=zstd (default) stored frames pass-through, X-NE-Frames: kg:layer:off:len:rows:row_bytes, X-NE-Dict
    format=bin  rows deduped across KGs, X-NE-Rows: lu=30:n;k=29:n[;obs=rb:n]   format=json columnar
    X-NE-KGs: 63330:0.80,63333:0.20 (share of the chunk per KG) · ETag immutable per digest tuple
GET /api/v1/ne/cell/{h3}                    res 12 → {cell, kgs:{kg:share}, lu:{…}, k:{…}|null, obs:{…}|null}
                                            obs ({OBS_NAME}'s observed row, CC BY 4.0): cover{geb,bau,acker,gruen,wald,wasser,
                                            verkehr,alpen,sonst} fractions (= obs_lu[9]), obs_bld_cover, obs_bld_n, h_mean/h_p90/h_max m,
                                            tree_n, tree_h_max, crown_frac, ndvi_mean/amp, dh_mean m (0 = not measured again
                                            where the cell was scanned once — the filter field dh is empty there), flight_years[], verdict, elev_mean,
                                            slope_mean/p90 °, aspect_dom, roughness, tri, tpi, dtm_change, hansen_loss_year, phenology
                                            (null = not measured) + row_hex/record_bytes/fields as posted; units: srtm /api/v1/cells/dict
                                            res 10 → K record + children[]; res 9 → 302 to /chunk
GET /api/v1/ne/cells?ids=a,b,…              ≤ 512 ids (res 9/10/12 mixed), format=bin (default) | json
GET /api/v1/ne/cells?lon=&lat=[&k=0..3]     res-12 cell of the point + k rings
GET /api/v1/ne/cells?bbox=w,s,e,n[&list=1]  res-12 cells whose CENTRE is in the box (span ≤ 0.05°, ≤ 16 384 cells
                                            else 413 {split:[4 sub-boxes]}); list=1 → {chunks:[res-9…], etags:[…]}
POST /api/v1/ne/cells {"ids":[…]}           ≤ 16 384 ids
GET /api/v1/context?lon=&lat=&include=ne    block ne = /ne/cell of the point (missing.ne when unbuilt)
GET /api/v1/ne/stats[?kg=A,B|gemeinde=|district=|state=]   CHANGE over time (gemeinde/district/state take the GKZ
                                            prefix 5/3/1 digits or a name substring; Wien Gemeindebezirke 901–923 → kg=): change{since, confirmed{cells, d_lu_m2[9],
                                            d_str_cover_m2, d_str_n, transitions_m2{"green>structure":…}}, candidate{…}, by_day{}};
                                            no filter → national. m², additive; confirmed = the new cell statistics were
                                            sighted twice (next pass or a second observer); candidate = once.
                                            adm= (Gemeinde, Bezirk, Land, site, an upload's code) and sel= take an outline: the changed
                                            cells whose centre lies inside. An area that is not understood is a 400 / 404, never national.
GET /api/v1/ne/changes?adm=|sel=|kg=|gemeinde=[&near=0..15000][&since=][&status=confirmed|candidate|mixed][&min_m2=]
                       [&limit=1..1000][&cursor=]   WHAT CHANGED in or near an area: one row per run of touching changed cells, nearest
                                            first {id, centre, bbox, cells_n, cells[] (compacted H3, null beyond 400), cells_inside,
                                            distance_m (0 = a cell inside, else metres from the nearest cell centre to the outline),
                                            status, confirmed_n, candidate_n, first_seen, last_change, last_confirmed, moved_m2,
                                            d_lu_m2{use: m²}, candidate_d_lu_m2{…}, d_str_cover_m2, d_str_n}; total, by_status, next_cursor.
                                            since= compares last_change; min_m2= compares moved_m2 (ground whose declared use moved).
                                            id = the cell seen changed first: it stays while the run grows. Cells excluded by quality
                                            control are not listed. Dates say when a change was SEEN, not when anything was built.
                                            adm=at = the whole country. pending: true + job → ask again. An upload's answer is private.
GET /api/v1/ne/glyph                        landing-page glyph data: one row per H3 res-7 cell of Austria, fields[] =
                                            [x, y, chunks, passes_sum, reports, age_h, observed, change_cells, kg] ([x, y]
                                            only when not digested yet); kgs[] names, kg_codes[]; w/h = viewBox; 5 min cache.
                                            First minute after a restart: 503 glyph_not_built + retry_after (the digest history is
                                            still being counted; draft=1 and part=late are the landing page's own, no contract).
GET /api/v1/ne/glyph/kgs                    the glyph's search index: every KG of the universe as
                                            [code, name, gemeinde, district, x0, y0, x1, y1, gkz] (bbox in viewBox units; gkz = Statistik
                                            Austria Gemeindekennzahl, Bezirk = gkz[0:3], Land = gkz[0]); 1 h cache.
GET /api/v1/ne/glyph/admin                  outline collections the find box selects like a KG: bl[] Bundesländer (c = 1 digit),
                                            bz[] Bezirke (3), gem[] Gemeinden (5; Statistik Austria, CC BY 4.0), n2k[] Natura 2000
                                            sites (c = SITECODE, t = A birds · B habitats · C both, ha; EEA), pa[] protected areas (WDPA without its
                                            Natura 2000 rows; c = PA<site id> or PG<id>[zone letter][Land digit] for a park merged across
                                            Länder, its zones (p = parent, z = zone label) and its Land parts (zk = l); t = np bsp wild
                                            nup nsg ssg ram ruh lnsg lsg pfl glt loc; ha, bl = Land digits, in = the park it lies in,
                                            x2 = Natura 2000 site of the same outline; its outline
                                            is its H3 res-12 cell membership).
                                            Every row {c, n, bbox}
                                            (viewBox units); kinds{} = label + notice per collection; 1 h cache.
GET /api/v1/ne/glyph/admin?q=<name|code>[&limit=50]   name → area code without the list: {q, total, results[≤ 20: {c, n, kind, bbox (degrees
                                            w,s,e,n), t?, ha?, parent?, zone?}]} — every word of q must be in the name (umlauts folded),
                                            or q is the start of a code; exact names first. c goes into adm= / sel= / #adm=.
GET /api/v1/ne/glyph/admin/outline?c=701    one unit's outline: {c, kind, n, d (SVG path, M…Z per ring, evenodd), bbox, notice};
                                            c = any code of the index (701, 10310, AT1103112); 24 h cache.
                                            &format=geojson → a GeoJSON Feature instead (MultiPolygon, degrees, RFC 7946) with
                                            properties.license{source, license, license_url, attribution, modified, share_alike}.
GET /api/v1/ne/glyph/tile?lod=0|1|2&i=&j=[&v=obs|tree|chg|dif|rd|sub|subc][&raw=1][&t=] full-resolution PNG tile (lon/lat grid 0.025° / 0.01° / 0.1°): one hexagon
                                            per res-12 cell, dominant group (alpha = dominance), unknown use = neutral;
                                            v=obs → the OBSERVED land use per cell ({OBS_NAME}'s obs_lu, same palette
                                            and dominance rule; cells without an observed row stay transparent),
                                            v=tree → canopy layer over v=obs: every wooded cell in the observed teal, deeper
                                            by the band of its tallest tree (cells without a tree transparent), v=chg → candidate/confirmed
                                            change, aged: fresh = full change hue, a year old = ash (opacity floor .18; the scale
                                            shrinks to the history there is while it is < 1 year, epoch = first change day);
                                            &t= limits it to a window (grammar below; header adds ;win=); header X-NE-Tile n=;lu=9 sums (observed sums under v=obs|tree);unk=;obs=cells painted;trees=Σ tree_n;tmax=tallest (v=flt: match=;trees= apices of the matching cells, inside a height term when tx= equals match=)
                                            tree (0.5 m);th=5 bands of cells by tallest tree (<5,5–15,15–25,25–35,35+ m);
                                            chg=confirmed,candidate;dlu=9 m².
                                            v=dif (lod 0/1 only, 400 at lod 2) → DIFF: the declared row vs the observed row of the
                                            SAME cell, today — not change. One hue (magenta), the mark is the kind: solid =
                                            structures declared, none in the LiDAR (declared ≥ 20 %, observed cover < 5 %);
                                            chequer = structures in the LiDAR, none declared (observed ≥ 20 %, declared < 5 %,
                                            nDSM rise ≥ 2 m between the two flights — only in cells scanned twice; under a crown
                                            cover ≥ 25 % only where the flight also counted a building, the rise there is tree growth otherwise); ring = declared forest, currently no trees
                                            (declared forest ≥ ½, observed grass/crop/alpine/building land/other ≥ ½, a Hansen loss
                                            year or an nDSM drop ≤ −2 m, no QA'd tree apex in the cell — a cut or a young stand is
                                            forest by design, the mark says what stands there today). Only cells with status ok
                                            (land ≥ 90 %, ≥ ½ in the KG, declared use known, LiDAR verdict known) are compared;
                                            vocabulary differences (crop vs grass, alpine pasture, roads, water, 24 % of cells) are
                                            never drawn. raw=1 drops the corroboration of the chequer and ring kinds (noisier).
                                            Header adds obs=rows joined;dif=solid,chequer,ring counts;cmp=cells compared;[raw=1;]
                                            als=earliest dominant flight year,latest newest year of the KGs the tile reads;mix=KGs
                                            whose newest flight year covers < 90 % ({OBS_NAME} als{} per KG, refreshed daily).
                                            v=rd (lod 0/1 only, 400 at lod 2) → ROADS: OSM roads and rail (our osm_proximity.db,
                                            the lines /api/v1/osm/geometry serves; ODbL, X-Data-Attribution set) drawn
                                            server-side in one achromatic warm-grey ink — no hue carries meaning, colour-blind
                                            safe — width = rank (major = motorway–secondary, roads = tertiary/residential/
                                            unclassified, service ways dashed, rail with white ties at lod 1), WEIGHT =
                                            remoteness: every road samples a 250 m grid of the distance to the nearest major
                                            road, transit stop and settlement (the remoteness of /api/v1/osm/point without
                                            its road term, 0 central … 100 remote) and its ink runs from half the class
                                            weight in a city to one and a half times in the back country (+ up to .5 px) —
                                            the town mesh stays a light web, the one track far from anything is the darkest
                                            line; rail and the casing are not weighed; reads unchanged in greyscale. A pale
                                            casing under every line so it reads on a dark fill or the photo; anti-aliased,
                                            paletted PNG (32 alpha × 8 ink/casing mixes). No cells are read (n=0). Header adds
                                            rd=lines;rdc=major,roads,service,rail;km=length inside the tile (clipped, tiles add
                                            up);rm=length-weighted mean remoteness of the roads in the box;rmb=road km by band
                                            <25,25–50,50–75,≥75 (rm/rmb absent while the grid is still building, seconds after
                                            a start). 204 + down=1 while the OSM db is not open.
                                            v=sub → INVEKOS subsidy claims ({SUB_NAME}, AMA Schläge, CC BY 4.0): at every lod
                                            every Schlag of the year as drawn (their IVP1 outline bins, 0.5 m simplified), ochre fill
                                            ≈ .47 + edge, hatched = dubious hand-drawn outline, GLÖZ landscape element = edge only;
                                            v=subc → the claims' lineage vs the previous year filled like the change cells but ochre:
                                            new ≈ .64 + bold edge, redrawn (modified/split_merged/partial) ≈ .47 + hairline, gone ≈ .39
                                            hatched + dotted edge, same = nothing. Hexagon fallback when an outline bin is missing
                                            (wash by claimed share / lineage as outlines of runs of cells); lod=2 = the same from the
                                            16 bins of the 0.1° box (f=1 accepted, ignored).
                                            204 + X-NE-Tile down=1 while the peer is down. Meta adds sub=cells;cov=Σ share (1/255);
                                            cls=8 cov-weighted sums (none acker gruenland alm wein dauerkultur gloez sonst);bio=Σ,unknown;
                                            dub=cells with rel<150;chg=same,modified,split_merged,partial,new,gone;dcov=Σ Δshare;
                                            cells=res-12 cells in the box;year=;prev=;rel=release
                                            [;pn=Schläge of the year anchored (first vertex) in the box;pchg=6 counts by lineage kind;
                                            pha=Σ m²;pnew=Σ m² new;pgone=Σ prev m² gone — present iff painted from outlines].
GET /api/v1/ne/glyph/sub                    the subsidy overview: {year, prev_year, release, n, cov[], cls[], bio[], dcov[], chg[],
                                            cls2[], shr[]} in the cells[] order of /ne/glyph (1/255 of the res-7 cell; bio 255 =
                                            unknown; chg = share of the claimed area with a lineage event; cls2 second class, shr =
                                            dominant class share of the claimed area); 24 h; 503 no-store while the peer is down.
                                            Source {SUB_API}/api/v1/invekos/h3?res=7 — the raw per-cell
                                            columns are theirs; we paint and sum, keep nothing on disk.
GET /api/v1/ne/glyph/passes[?kg=]           change over time, by PASS (not by calendar: a confirmed change is dated by the day a
                                            peer re-digested that land, so the pass is the honest unit until a pass is complete):
                                            {scope: national|kg, epoch, passes[]: {k (2 = second sighting …), share of the held
                                            chunks seen k times, first, done (date the share passed 99.5 %) | eta, eta_day,
                                            rate_per_day (exponential tail), confirmed, candidate, d_lu_m2[9], d_str_n, from, to,
                                            by_day{day: {cells, d_str_n, d_lu_m2[9]}}, candidate_by_day{}}, cells[] rows
                                            [cell_index, pass, day_index, confirmed, candidate] + days[] (national only), curve}.
                                            Window grammar (t= on tile/cell, ;t= in the share link): t=2 one pass · t=2..3 passes
                                            · t=2@d1..d2 days of a pass · t=@d1..d2 calendar across passes. 5 min memo.
GET /api/v1/ne/where?pt=lon,lat|lon=&lat=|cell=<res-12>|share=<glyph hash or URL>[&f=][&format=txt|json][&n=24][&ar=][&fields=all|a,b]
                                            WHERE — one call that names a spot the way the landing page's ?dbg panel does
                                            (the panel's body IS this text): the point (lon/lat both orders, viewBox xy),
                                            the view a share link describes (zoom, LOD, full, flags, bbox, centre, the LOD
                                            tile keys in view, toggles that cannot show at that zoom, dropped tokens), the
                                            point's tile keys per LOD + tile URL, the res-12 cell with its H3 ancestry r7–r11,
                                            chunk9, bboxes, res-7 frame row, kgs, the decoded declared row, chg, pic_obs/pic_dif,
                                            every OBS row held (field by field + the layer's source/epoch/built_at/digest),
                                            the filter-index bin (key, state, row, n, every catalogue field's value + raw +
                                            source, the apex height list), the peer's cells block as parsed (when cached: epoch
                                            + the raw row) and its URL, and — with f= or a share ;f= (also f=off:…, reported
                                            held) — the verdict term by term (value, raw, ✓/✗), cell_match, and the matching
                                            cells of the view (clipped to 0.1°, nearest first, n ≤ 200) with the terms'
                                            values; urls{} = the same spot at {OBS_NAME} (landscape?bbox= of the cell and its
                                            res-7 parent, kg/{kg}/cells) and here (cell, glyph/cell?dbg=1, stats/unit, filter,
                                            the glyph link and its ?dbg twin). share= takes the hash verbatim, a full URL, or a
                                            percent-encoded one; the point is pt= > share pt= > at= centre > h3= > cell=x,y >
                                            kg=; ar= = the viewport's h/w for the view bbox (the page passes it). Never cached;
                                            format=txt (or Accept: text/plain) is the panel's text, format=json the structure.
                                            This is the self-debug entry for {OBS_NAME}: its observers curl it for a cell they
                                            posted and see which of their numbers reached which column, with which epoch, and
                                            why a filter does or does not pick the cell. Triage: OBS row absent → the KG was not
                                            uploaded by the NE writer yet; fidx srtm epoch older than the OBS row → the bin predates
                                            the post (rebuilt on demand, delete-safe); ht_list vs tree_h_max → §9a lists rule.
GET /api/v1/ne/glyph/cell?lon=&lat=|cell=[&t=] the res-12 cell under a point: public cell doc + its hexagon in viewBox units
                                            + pic_obs = what the v=obs tile shows there, in words ({dom, dom_pct (5 % steps),
                                            second?, tree?: {band 0–4, h_m, n}} | {unknown:true} | null = no observed row) — the
                                            pixel, not the row; the decoded observed row is in /ne/cell/{h3}.obs.
                                            &sub=1 adds sub{claimed, claimed_pct, class, bio (true|false|null unknown), reliable,
                                            vs_prev (same|modified|split_merged|partial|new|gone), d_claimed_pct, year, prev_year,
                                            release, schlag?} from the subsidy layer (sub:null + sub_unavailable:true while the peer
                                            is down); schlag = the outline under the cell centre {area_ha, class, bio, reliable,
                                            vs_prev, d_area_ha? (vs best-linked predecessor), prev_area_ha? (gone), clipped?}.
GET /api/v1/ne/filter?bbox=w,s,e,n|kg=|adm=&f=[&format=count|cells|h3|geojson]
                                            FILTER cells by their numbers (docs/ne-filter.md). bbox span ≤ 0.1° (16 bins) is
                                            cell-exact; format=count also takes a box up to 2.5° or adm= (Gemeinde 5 digits /
                                            Natura 2000 site) — answered from the national 1-in-49 sample (one res-12 cell per
                                            res-10 cell, counts ×49: approx:true, sample:49, no cell list, k>= not applied);
                                            wider boxes with a cell list → 413. f = ",“-separated AND groups of "|"-separated OR terms: field=member[+member]
                                            (sets), field>=n · field<=n · field=lo..hi (numbers, physical units), bare field
                                            (flags), field=unk (no value); rd and wat (distance to a road / to water) are classes with
                                            edges 25 50 100 250 500 1000 m: a limit snaps to the nearest edge, rd<=250 = under
                                            250 m, rd>=250 = the rest, words says the edge used; forest roads, tracks, driveways
                                            and other service roads are no roads for rd; k>=n (keep only match clusters ≥ n cells), hr=all (take in tree
                                            heights that are uncertain on steep terrain; ht/htmax/hc skip them otherwise); named words
                                            (steep, forest, settlement, protected, changed, …) expand to terms; unknown terms are
                                            reported in ignored[], never an error. count: {cells, match, ha, by_d{group: n},
                                            bins, partial_bins, expr (canonical), words, link (the landing page with ;f=)};
                                            cells: + cells_h3[] (res 12, ≤ 65 536); h3: + h3[] compacted; geojson: FeatureCollection
                                            of hexagons (≤ 4 096). 5 min cache; no-store while a bin is still building.
                                            view=1 (count, bbox): what a map view needs in one ~0.3 KB answer — + trees, why[]
                                            per AND group {t, words, alone (cells of the box meeting it alone), without (cells
                                            meeting all the others), without_f}, profile {cells, declared[9], observed[9], …}
                                            (cells per dominant group) and, with near=lon,lat and no match in the box, nearest
                                            {lon, lat, m, deg[, approx]}. It never waits for a bin (partial_bins > 0 → ask again)
                                            and leaves attribution/notice to the headers.
                                            &ov=chg,dif,rd,sub|subc[&t=<window>][&raw=1] adds ov{}: per overlay the sums of the
                                            box in the grammar of that tile's X-NE-Tile header (exact cell centres in the box).
GET /api/v1/ne/filter/fields                the field catalogue: {fields[]: {id, label, about, kind (num|set|bits|flag|bucket|sites),
                                            unit, plane (core|ext), dtype, scale, nodata, members[], labels[], edges[], min, max,
                                            source, group}, words{}, presets[], grammar, bin_deg, histogram{field: {known,
                                            unknown, bins[], edges[]?}} (national cell counts per field from the 1-in-49 sample,
                                            ×49; numbers: 16 bins with edges in the field's unit; buckets (rd, wat): one count per class,
                                            edges[i] = where class i starts, the last is open; from a 100 m grid, so 25-50 and
                                            50-100 m are 0 here and counted under 0-25 or 100-250; sets: one count per member; bits: cells holding the bit; flags: [off, on]; hist=0 omits), sample{k,
                                            state, rows, built}}. 1 h cache.
GET /api/v1/ne/stats/unit?kg=|h3=|bbox=|adm=|pt=|share=[&f=][&format=json|flat|csv][&keys=][&peers=srtm,sub|none][&year=]
                                            ONE ROW PER UNIT (docs: /api/v1/docs/stats-envelope.md): declared/observed/diff/change/
                                            subsidy/protection aggregates of the cell set + the same unit's envelopes from {OBS_NAME}
                                            and {SUB_NAME} ("peers"). Units: kg (≤ 50, one envelope each), h3 res 5–12
                                            (exact descendants), bbox ≤ 0.1°, adm = Gemeinde (5 digits), Bezirk (3), protected area (PA…/PG…) or Natura 2000 site, pt = the
                                            res-7 cell under a point, share = the landing page's #hash verbatim (kg= h3= adm= pt= f=; f=off:… = no filter) —
                                            share link and export are one URL. A unit wider than 48 bins (a large Gemeinde, a
                                            Natura 2000 site, a Bezirk) is answered from the national 1-in-49 sample: counts and
                                            hectares ×49, coverage.approx=true, coverage.sample=49, kg.* empty — and, without f=, computed cell-exact
                                            in the background (coverage.exact="pending"; ask again a minute later). A share naming several areas
                                            (#kg=a,b;adm=c) is ONE unit, their union: every cell once whatever the overlap (combine=0 = one row each); #sel=a.b-c (also ?sel=) is one unit by set operations — , ∪ · . ∩ · - − (§7). f= filters the cells (grammar above; unit_cells_n /
                                            unit_area_ha / unit_trees_n keep the whole unit; the peers get the SAME matching cells as a cell list — POST NEI1,
                                            stats-envelope.md §6 — so every column of the row is filtered; a peer without cell-list
                                            support shows available=false with the reason, never whole-unit figures). figures{} is
                                            flat and scalar: cells_n area_ha declared_ha.<group> observed_ha.<group> diff_ha.<verdict>
                                            change_n/_ha.<none|candidate|confirmed> subsidy_ha.<class> subsidy.claimed_pct natura2000_ha
                                            terrain.* height.* canopy.* kg.dominant gemeinde.* … ; flat = one object with srtm.<key> and
                                            sub.<key> merged in; csv = header + one row per unit (=IMPORTDATA / Power Query); keys= prefix
                                            filter. Same cells as /ne/filter (exact centres and areas); kg= and h3= agree with srtm cell
                                            for cell. ETag, 10 min cache; first call on a cold area builds the bins (seconds).
GET /api/v1/ne/glyph/trees[?res=8|9|10&bbox=w,s,e,n | ?u=<unit>]
                                            the trees wherever single crowns are not drawn, from {OBS_NAME}'s national stand
                                            index (LiDAR tree tops >= 3 m per H3 hexagon; CC BY 4.0). No parameter: {gen, cell_ha,
                                            total{trees, hexes, tallest_m, mean_height_m, ge_30m, ge_40m, edges_m[], bands[]},
                                            trees[], tallest_m[], mean_m[], p90_m[], p25_m[] (top height / lower storey: 9 of 10 /
                                            a quarter of the tops stand below)} — one entry per cells[] entry of /ne/glyph (res 7);
                                            ETag = gen. ?bands=1: the height bands per cell, binary "NTB1" · n u32 · bands u32 ·
                                            4 reserved · n × bands nibbles (low first) = the cell's tops per band of total.edges_m, of 15 = its fullest band.
                                            With res= and bbox= (res 8: <= 1.4 deg2, res 9: <= 0.2 deg2, res 10:
                                            <= 0.035 deg2; larger = 413; &hb=1 appends p90 u8[n] · p25 u8[n] in 0.25 m, magic "NTH3"): binary, little endian, "NTH2" · n u32 · res u32 ·
                                            cell_ha f32 · w f32 · s f32 · e f32 · n f32 · trees u32[n] · lon u16[n] · lat u16[n]
                                            · tallest_m u8[n] · mean u8[n] (0.25 m); lon = w + u/65535*(e-w), lat = s +
                                            u/65535*(n-s) with w,s,e,n from the header (the asked box, grown to hold every
                                            centre).
                                            ?u=<unit> — one unit's trees as JSON: {gen, trees, hexes, tallest_m, mean_height_m,
                                            edges_m[], bands[]}; bands[i] = tree tops from edges_m[i] up to the next edge, the
                                            last band is open (edges 3, 5, 10, 15 … m). <unit> is the unit token of a share
                                            link, the same one /ne/stats/unit takes as share=, URL-encoded:
                                              u=kg%3D63330          one KG (= trees_n of /ne/stats/unit?kg=; hexes 0)
                                              u=adm%3D6             a Land (1–9); longer adm codes = Bezirk, Gemeinde
                                              u=adm%3DAT1209000     a Natura 2000 site (its site code)
                                              u=kg%3D63330%2C63331%3Badm%3D60101
                                                                    several KGs and admin units combined (kg=a,b;adm=c), or by set operations (sel=PG….61253)
                                            404 = a unit the index cannot answer (h3 cell, box, a combination holding a
                                            site, an outline too detailed); 400 = not a unit token; 502/503 = index not at
                                            hand, retry later. Cached 1 h, changes with gen. The page draws the card row
                                            "trees ▂▅▇▅▂ 3–53 m · mean 19.4 m · 142 634 trees" from it.
                                            For your own areas ask {OBS_NAME} directly (/api/v1/trees/summary | stands | hexes).
GET /api/v1/ne/glyph/fnat?f=<expr>[&res=9&bbox=w,s,e,n]
                                            the filter away from full resolution → {f, canon, words, exact, sample?, coarse[]
                                            (fields folded), skipped[] (terms with no answer here), ignored[], cells, match,
                                            rows, state, share[] (0..254 per cells[] entry of /ne/glyph, 255 = no row; null when
                                            nothing folds), n[] (cells per hexagon; Σ share/254·n = match), units}. An
                                            expression of d / o / chg terms only (one AND group) folds EXACTLY over the national
                                            res-7 table (exact=true). Every other expression evaluates every term over the
                                            national 1-in-49 sample (one res-12 cell per res-10 cell, every column of
                                            /filter/fields): exact=false, sample=49, counts ×49; only k>= is skipped (clusters
                                            are a full-resolution notion). res=9&bbox= (≤ 2.5°) returns the res-9 fold of the
                                            sample as binary NSF9: 'NSF9' u32 n, u16 lon[n] (9+q/65535·9 °E), u16 lat[n]
                                            (46+q/65535·4 °N), u8 match[n], u8 n[n] (sample rows, ×49 for cells), u16 trees[n]
                                            (tree apices of the matching rows, ×49 for a tree guess); header
                                            X-NE-Sample: 49. 1 h cache; 503 + Retry-After until the first national pass.
GET /api/v1/ne/glyph/fidx?i=&j=&p=core|ext|all
                                            the per-bin index the page filters on (bin = 0.025° cell, w = i·0.025, s = j·0.025;
                                            same grid as LOD-0 tiles): application/vnd.ne-fidx, NFX1 — "NFX1" u8 ver u16 ncol
                                            u32 n u32 hlen, JSON header {state, bbox, origin (res-12 H3 of local IJ (0,0)),
                                            a[6|12] (IJ → viewBox polynomial), hex[6] (hexagon offsets), cols[{id,dt}], n2k[]
                                            (site codes for n2ks), unk, res_px}, IJ rows as runs (u16 nrows, per row i32 j,
                                            u16 nruns, per run i32 i0 u16 len), then planar columns in cols[] order (u8 | u16 LE).
                                            ETag "<state>-<plane>"; &e=<state> (from X-NE-Fidx-State / the tile's X-NE-Tile) makes
                                            it immutable. Core ≈ 150 KB gz per urban bin; built on first request (≈ 3 s) from the
                                            NE store + peers (srtm cells, INVEKOS h3, Natura 2000, OSM) and kept on disk.
GET /api/v1/ne/mvt/{z}/{x}/{y}.pbf          the cells as VECTOR TILES for QGIS / MapLibre (docs: /api/v1/docs/qgis-layer.md):
                                            layer "cells", H3 polygons, res 7 at z 9 … res 12 at z 14–15 with every attribute
                                            (declared, observed, diff, change, subsidy, LiDAR, epochs); below res 12 aggregates
                                            (n, area_ha, dominant d/o + pct, diff_pct, chg_*, sub_pct). TileJSON: /api/v1/ne/mvt.json.
                                            z 9–11 come from a national table (instant anywhere, no peer columns); z 12+ from the
                                            area's index: 202 + Retry-After + progress JSON while its bins are being built;
                                            /api/v1/ne/mvt/status?bbox=w,s,e,n[&prepare=1] tells readiness. Gzip on the wire.
                                            &f=<filter> (grammar above, the map's ;f=) = the veil for QGIS: z ≥ 14 only matching cells;
                                            z 12–13 hexagons with ≥ 1 match, aggregates over the matching cells + n_all, match_pct,
                                            area_ha = the matching share; z 9–11 the same from the national 1-in-49 sample (approx=true,
                                            sample=49; every term, k>= excepted). &f=…&veil=1 = the complement, the veiled cells (z 12+). /api/v1/ne/mvt.json?f= = a TileJSON with the filter baked in.
                                            ?u=<selection> (kg=…, adm=…, kg=…;adm=…, sel=… — a share link's unit part): only
                                            the cells inside it, the cells stats/unit counts; with f= the selection inside
                                            the filter; &veil=1 = everything else.
GET /api/v1/ne/mvt/cells.geojson?bbox=w,s,e,n[&f=][&veil=1][&res=10|11]
                                            the cells of ONE VIEW as GeoJSON polygons, every attribute of the tiles + area_m2, lon,
                                            lat, match — a plain vector layer for identify, the attribute table and processing tools.
                                            f= the matching cells, f=…&veil=1 the rest (together: the view). res 12 up to 16 km²,
                                            res-11 aggregates up to 110 km², res-10 up to 700 km², larger → 413.
GET /api/v1/ne/mvt/veil.geojson?u=<selection> | ?bbox=w,s,e,n&f=[&u=]   [&inverse=1]
                                            the map's veils as POLYGONS (masks for clip / difference / zonal statistics): u= alone = the
                                            selection's outline, one feature per area; bbox=&f= = the 9 m cells that pass (inside the
                                            selection with u=) dissolved into one MultiPolygon, box ≤ 700 km²; inverse=1 = the veiled part.
GET /api/v1/ne/mvt/pic/flt/{z}/{x}/{y}.png?f=   the filter veil as a picture, cell for cell as on the map (z 10–16, 512 px)
GET /api/v1/ne/mvt/trees.geojson?bbox=w,s,e,n|adm=<code>[&ht=lo..hi][&f=][&u=]
                                            the TREES of one box or ONE AREA as points (h, crown_d, crown_m2, species, vitality, frame),
                                            box ≤ 40 km². adm= = a Gemeinde, a site, or an upload's code: trees whose res-12 cell centre
                                            lies inside — the cells stats/unit?adm= counts (llm.txt § Your own area).
                                            u=<selection> (kg=…, adm=…, kg=…;adm=…, percent-encoded) cuts ANY of the companions to a
                                            selection, like the cell tiles: tree tiles, trees.geojson, ogc items, cells.geojson;
                                            /ne/pmtiles?kg=|adm=|share= of a selection holds its cells only (qgis-layer.md).
GET /api/v1/ne/mvt/spots.geojson?u=<selection>&f=<filter> | ?share=<hash>
                                            WHERE THE MATCHES ARE, the map's spike map as points: per place cells, area_ha, h_max, res,
                                            stand, rank, rel, name; every level in one file (from_scale / to_scale). Reads a finished
                                            count; "pending": true while the cells are being counted (what it carries then is an estimate).
                                            "exact": false without pending = an estimate for a selection too large to count; cells_n null =
                                            the estimate saw none, which is no zero. A filter of change states only (chg=conf) is exact.
GET /api/v1/ne/glyph/spots?u=at&f=<filter>  the same over ALL OF AUSTRIA as JSON, at once, from the national 1-in-49 sample
                                            ("national": true, "exact": false: counts are sample x 49, small places are missed).
GET /api/v1/ne/glyph/area?u=at[&f=<filter>]  the FIGURES of all of Austria inside a filter (area, declared, observed, change, trees,
                                            subsidy), at once, from the same sample ("national": true, "approx": true, counts x 49).
GET /api/v1/ne/mvt/spots/{z}/{x}/{y}.pbf?u=&f=   the same as vector tiles, the level of the zoom (layer "spots", z 5–14)
GET /api/v1/ne/mvt/places.geojson?bbox=w,s,e,n[&r=0..8]  ·  /ne/mvt/places/{z}/{x}/{y}.pbf (layer "places", z 6–14)
                                            the PLACE NAMES a map prints: name, kind (toponym · gemeinde · kg), class (settlement · summit ·
                                            area · water · glacier · field), rank (0 first), elev, code. Archives (/ne/pmtiles) carry both
                                            as layers "spots" and "places"; projects carry them as layers (qgis-layer.md).
GET /api/v1/ne/mvt/ogc                      the TREES as points BY EXTENT — OGC API Features (collection "trees"):
                                            /collections/trees/items?bbox=w,s,e,n[&limit=][&offset=][&ht=lo..hi], box ≤ 40 km², pages ≤ 50 000
                                            with a next link. Properties name, h (m), crown_d (m), species, vitality; id = the position.
                                            In QGIS: Layer → Add WFS / OGC API Features layer, or the project's "Trees as points
                                            (current view)" — it follows the canvas, so "save features as…" writes what is in view.
GET /api/v1/ne/mvt.qgs?bbox=|kg=|adm=|share=[&f=]
                                            a QGIS PROJECT (.qgs, a few KB): opens on the box (share= with ;at= = the page's view),
                                            the live tile layer with a legend of the page's toggles (declared/observed · change ·
                                            diff · trees · subsidy · roads, ticked as the hash says), relief ({OBS_NAME}), basemap.at
                                            orthophoto, OSM. /api/v1/ne/mvt.qml?for=tiles|ogr[&share=] = the style alone (ogr: sidecar
                                            for a PMTiles archive opened through GDAL — QGIS has no native PMTiles vector source).
GET /api/v1/ne/pmtiles?bbox=|austria|kg=|h3=|adm=|share=[&minz=9&maxz=14][&f=]
                                            the same tiles for one area as a PMTiles v3 archive (offline QGIS); bbox=austria&maxz=11
                                            = the national overview (~30 MB). 202 + progress (HTML page for browsers, JSON for
                                            scripts) while building — the URL turns into the download; 413 above 1500 km² / 20 000 tiles at z ≥ 12,
                                            kept 48 h. /api/v1/ne/pmtiles/jobs lists recent archives. A key goes in the header X-Export-Key; links carry a link token (lt=).
GET /api/v1/ne/glyph/kg?kg=                 the KG's outline at res 12 (union of its majority cells, holes kept) as an SVG
                                            path d in viewBox units + bbox + cells; 404 until the KG is held; 1 h cache.
                                            &format=geojson → the same outline as a GeoJSON Feature in degrees with properties.license.
Landing page GET / — the third way into land-use change, next to /ne/stats (figures) and layers=chg (cells).
  This is the complete inventory of what it shows and the endpoint behind each piece, so a client (e.g. a map
  viewer, a settlement explorer) can show ALL of it itself. HTML for humans; never scrape it — use the JSON named.
  1 Map glyph (data /ne/glyph, 5 min): one dot per H3 res-7 cell, fields [x,y,chunks,passes_sum,reports,age_h,observed,
    change_cells,kg]. Meaning: ink depth = passes_sum/chunks (how often peers digested that land, α = alpha·coverage
    raised to depth); tint = age_h < fresh_hours (6) → fresh report, fading by age; hairline = [x,y] only (never
    digested). hex{} = hexagon outline per cell for seamless faces when zoomed. Palette, one hue per meaning:
    plum = coverage depth, gold = fresh, teal = observed, vermilion = change; blue is UI only; CVD-safe.
  2 Picture = one PROFILE × any OVERLAYS (same data, one picture). Profile (what fills every cell, exactly one):
    "declared" (ink depth) or "observed" (observed > 0 → teal, same depth ramp; layer {OBS_NAME} posts) — a
    radio pair under the figure, the active word takes its colour, a dot-loader trails it while its tiles load,
    key v flips; hold a word (or Shift V) for its opacity.
    Every layer has the same panel (hold its button, rest the mouse on it, right click): opacity, auto until set by hand, and
    the looks of trees, relief and roads. Overlays (marks on top, each independent, any combination, on either profile): "change"
    (change_cells > 0 → vermilion dot, larger = more cells; candidate-only cells are hollow rings; pulse icon, key c), subsidy
    (tractor, key s), trees (key t), relief (key r), photo (lucide earth, key o) — five same-sized icons after the pair, pressed = coloured + underlined, pulsing
    while their tiles load; a toggle never changes the profile and never moves the view. Every layer holds at
    every level of detail it has (dots, hex faces, full-resolution tiles with &v=obs|chg|sub|subc); z-order
    bottom → top: photo (under everything) → profile fill (dimmed to .4 under change, .8 under the subsidy claims) → change → subsidy →
    relief → trees. The card reorders its sources: change first when on, then the profile's source.
  2a Full resolution ("full" button, ;full in the link): the declared product at native res 12 as PNG tiles
    from /ne/glyph/tile — enabled only once the view is zoomed ≥ 8× (the button never moves the view);
    LOD by zoom: lod=2 (0.1° tiles) from 8×, lod=0 (0.025°) from 110× (earlier on a screen so wide or dense that a lod=2 pixel would show), lod=1 (0.01°) from 300×, up to 900×;
    the res-7 dots/faces step back under it and the pointer picks the res-12 cell via /ne/glyph/cell?lon=&lat=.
    Under full res the selected KG / pinned res-7 cell shows as a white veil (55 %) over everything else
    instead of an outline; for a KG the veil follows its exact res-12 outline (/ne/glyph/kg), not the res-7 hexagons.
    The observed profile at full res paints each cell's observed use (same colours as declared). The in-view legend
    is one block per layer on, in z-order: profile head + use bar, CHANGE (Δ bar, confirmed/candidate, sighting
    period), DIFF, SUBSIDY, relief note, TREES (one line: count, mean, heights as a sparkline, range — from the apex tiles, any profile).
    With a selection every block counts the selection's cells in view; with a filter as well the legend opens with the result:
    the selection inside the filter (cells of all, area, share, trees), and the blocks count the part of it in view.
    Relief (view-bar icon, ;relief in the link, key r): {OBS_NAME}'s hillshade XYZ tiles
    (GET {OBS_WEB}/tiles/hillshade/{z}/{x}/{y}.png, 25 m DTM; alpha = inside Austria and terrain available; attribution = its TileJSON "attribution": BEV ALS DTM CC BY 4.0, border © OpenStreetMap contributors ODbL) blended faintly over the
    cells under full res, full weight at the coarse tiles and fading out by 300× where the 25 m cells would only show
    their seams; legend adds the source line. Any view, no data of ours. Close in, once {OBS_NAME} offers it, the browser takes the
    hillshade of the 1 m terrain model instead ({OBS_WEB}/tiles/hillshade-1m.json), as AVIF or WebP; a QGIS project then has it from 1:100,000 in, relayed under the
    caller's key: GET /api/v1/ne/mvt/ground/{relief|slope|traces|height}/{z}/{x}/{y}.webp (512 px, 204 = no ground there or not offered yet).
    Photo (view-bar earth icon, ;ortho[=op] in the link, key o): basemap.at's orthophoto WMTS
    (GET https://mapsneu.wien.gv.at/basemap/bmaporthofoto30cm/normal/google3857/{z}/{y}/{x}.jpeg, CC BY 4.0 'basemap.at',
    fetched by the browser) laid UNDER the base at the near tiles (≥110×, LOD 0/1); the layer's weight is the reader's
    or auto (.5, more under change, subsidy or trees); the profile fills step back with the slider (to .675 at the default) so the photo reads through from the first tap. Legend adds the
    source line with the percentage. Any profile, any overlay, no data of ours.
    Roads (view-bar route icon, ;roads[=op] in the link, key w; near tiles only, ≥110× — the icon fades below): OSM
    roads and rail (tile?v=rd above) over the fills, subsidy and change marks, under the relief and the trees — one
    quiet ink, wider = higher rank, DARKER = MORE REMOTE (far from a town, a stop, a main road — the ink weight,
    never a hue, so it reads for every kind of colour vision and in greyscale), dashed = service ways, ties = rail;
    the whole layer weighed by the same panel (auto .7, .85 over the photo; looks: roads, roads + names, names). Legend adds "roads · n km of ways and rail in view · by rank · OpenStreetMap · op %"
    (km = the tiles on screen, clipped so they add up); the reading of the ink is a one-time tap hint, not a legend
    line.
    My position (view-bar locate icon after roads, phones and tablets only; key l everywhere): the browser's own
    Geolocation, drawn as a pulsing dot in the found point's ink with the reported accuracy as a halo. Tap 1: watch +
    fly to the dot at the deepest zoom the fix's accuracy allows (tree crowns are tappable there) — nothing is written
    (not in the link, not in the recent list, never sent: the server sees only the tile requests of the view). The dot
    glides from fix to fix and the map follows: it re-centres when you near the edge, waits while a tree's card is
    open, and stops following once you drag or pinch the map — the button then brings your position back first. The
    screen stays awake while it is on. Tap 2: deepest zoom, pinned as the point of the view — from then on it is pt= in
    the link exactly like a searched address, and the point keeps moving with you. Still no coordinate is sent: which
    KG a point lies in (yours or a searched address's) is worked out in the browser from KG outlines fetched by KG code.
    Copying a link while your position is on, or opening / re-sharing a link that carries one (pt= with pn=position),
    reports nothing to the server — such a view is in nobody's list of shared links, only in the link you hand on. Tap 3: off — watch cleared, point
    and card gone. A phone put away pauses it; taking it out again within 30 minutes resumes without a tap.
    Outside Austria, denied or timed out → off with a hint.
    Filter (funnel icon after the find box, ;f= in the link, key f shows/hides the row, F = full screen): a chip row
    under the status line — each chip one AND group, the input adds a condition (type words, fields, members:
    suggestions list presets → words → fields → members; click a chip to edit it, × removes, Escape in the row
    clears). Cells that do NOT meet the expression are veiled (page colour .55, .7 under the photo) over the data
    overlays and under relief/trees, matching clusters get a hairline, at the near tiles (≥110×); farther out
    EVERY term still works: the res-7 hexagons (overview) and the res-9 cells (full resolution, wider than the
    cell-exact window) are veiled by the share of their cells that match, from the national 1-in-49 sample
    (/ne/glyph/fnat; the readout says "≈ m of n cells · … · 1-in-49 sample", exact for d / o / chg-only
    expressions); only a bare k>= says "zoom in". Readout "m of n cells · ha", legend row "filter <words> · m of n · ha"
    (+ "all passes" when a time window is set and the filter uses chg: the filter counts change over all passes,
    the window only shapes the change layer beneath), card row per cell with the cell's values for the terms.
    Grammar = /api/v1/ne/filter (above); unknown terms are not errors — they stay in the input with a hint and
    ignored[]; member labels are accepted (chg=confirmed). The index behind it is /api/v1/ne/glyph/fidx, one
    blob per 0.025° bin, evaluated and painted in a Worker — a chip change repaints from memory, no request.
    Time (the strip under the view bar, on with change; ;t= in the link; keys < > step, space plays): change by
    pass — a hairline track, one dot per pass (size = confirmed cells, fill = share of Austria seen that often,
    dashed while the pass is open, with its ETA), click a pass → its days, the calendar icon → every pass by day /
    week / month / quarter; drag the track to scrub a range. The map ages the change (fresh hue → ash over the
    history there is, up to a year), play walks day by day, the window growing from the first bin with a date label
    riding on the head; pause (the button, space) catches the tiles, card and legend up; the window's figures
    (confirmed / candidate, redeclared ha, structures, lost » gained bar) read under the track. A place with no
    history yet gets the calendar from the epoch. Scope follows the selection (Austria / the KG).
    Diff (git-compare icon, ;diff in the link, key d; near tiles only, ≥110× — the icon fades below): where the
    register and the LiDAR disagree about the same cell, today; distinct from change (the register over time).
    Nothing is drawn where they agree; the profile fill steps back to .4 under the marks like under change.
    Three kinds, one hue, the mark names the kind (tile?v=dif above): solid "structures declared · none in the
    LiDAR", chequer "structures in the LiDAR · none declared", ring "declared forest · currently no trees".
    Its time axis is the LiDAR epoch, shown as an age: legend head "flown 2022 · 4 y ago" (a range "2010–2022"
    when the tiles span KGs of different years). Legend block: the kinds in view with counts, then "n of m cells
    compared · k marked · corroborated only | all cells of these kinds" (that last word toggles raw — ;diff=raw —
    the uncorroborated cells of the chequer and ring kinds) and "n KGs with mixed flight years". Card row DIFF
    (res-12 cells, with the overlay on): "LiDAR sees <group> · register says <group> · flown 2022" — or
    "agree · <group>" or "not compared · <why>"; the open block names the kind with its figures (nDSM ±m between
    the flights, forest loss year, flight years of the KG). Cell doc: /ne/glyph/cell carries pic_dif {status,
    agree, kind, kind_raw, declared{dom,dom_pct}, observed{dom,dom_pct}, reflown, als_cell{oldest,newest}, dh_m (both
    only where the cell was laser-scanned twice — elsewhere no height change was measured), loss_year,
    als{kg,newest,oldest,dominant_share,mixed,precision}} whenever an observed row exists.
    Subsidy (tractor icon, ;subsidy in the link, key s; with the change overlay on it switches to the vs-previous-year variant):
    INVEKOS claims per cell from {SUB_NAME} (AMA Schläge, CC BY 4.0, aggregated there per H3 cell).
    Without change: ochre dots / hex faces by claimed share wide out, and in full resolution every Schlag as drawn
    (hatched = dubious outline, GLÖZ = edge only), the profile fill steps back; with change: the claims' lineage vs
    the previous year filled in ochre over the vermilion change fills (full = new · half = redrawn · hatched = gone).
    Either profile. Legend block (without change):
    "n % of the land in view claimed (year-release) · bio n % | bio unknown · dubious drawing n % · m Schläge · ha"
    + class bar; (change): "k of m Schläge moved · Δ claimed ±ha" + new (+ha) / gone (−ha) / redrawn / same counts;
    last line the attribution. Cards: one SUBSIDY row — res-12 "claimed n % · class · bio · drawn reliably |
    dubious drawing · vs <year>: same|new|gone|redrawn · Schlag x ha (±Δ)" or "not claimed", res-7 "claimed n % of
    the cell · class n % · class2 n % · bio n %", KG = sum over its res-7 cells. Hover peek = what the picture
    shows there: the Schlag "x ha · class · bio · dubious drawing [· vs <year>: kind ±ha]" when one is under
    the cell, else the cell reading.
    Peer down → "subsidy layer unavailable". Data: /ne/glyph/sub, tile?v=sub|subc, cell?sub=1.
    Hover peek under full res (with a KG or cell selected): one line per source for the cell under the cursor —
    a declared bar + its top groups + structures, under v=obs the observed pixel in words (pic_obs), with ;change
    the change state. The KG is not repeated (the selection names it).
  3 Cell card (hover/tap/arrow keys; ⋯ expands; collapsed = one line per source, sources ordered by the view):
    KG · Gemeinde (kgs[] / kg_codes[] index of /ne/glyph), chunks of 343, reports, passes per chunk as a depth bar
    (pass bands), last report age; a CHANGE section — confirmed cells at once, then async from /ne/stats?kg= the
    KG's Δ per group, candidates, since, digests and the qc line (pipeline/jitter/coverage excluded, clustered/isolated);
    every legend lists all of its bar's groups (first few, the rest behind …); and a live OBSERVED section fetched straight from {OBS_NAME}
    (GET {OBS_WEB}/api/v1/kg/{code}/cells?format=json → summary{cover_ha, cells_observed,
    structures_n, trees_n, terrain} shown at once, then per-tile cells for the hexagon) — lon/lat of a dot =
    lon = ((x−pad)/scale + minx)/kx, lat = −((y−pad)/scale + miny) with proj{} of /ne/glyph.
  Self-check for a client that claims to show land-use change: 1 depth + fresh + undigested, 2 observed and confirmed
    change as separate views, 3 per-cell card with declared AND observed side by side, 6 find a KG, 6/7 highlight a KG
    and a cell and share that exact view, 8–10 the daily digest with pass bands, QC and confirmed m². If one is
    missing, people miss it.
  4 Zoom/pan: pinch, double-tap, ctrl+scroll, drag; keys + − 0 Esc; exact cell pick at 24×. Static SVG works without
    script; prefers-reduced-motion drops the transitions.
  5 Tour (teaser): ~14 cells worth a look now — fresh report, confirmed change, deep passes, spread across the country
    — inlined as data-picks; the cursor visits six, any input stops it. Same scoring is yours from /ne/glyph fields.
  6 Find ("find", key /): one box, five sources merged into one keyboard-navigable list (↓↑ Enter, Tab/→ takes the
    ghost completion, Esc closes): KGs (name / Gemeinde / district / 5-digit code, /ne/glyph/kgs, local, instant);
    Gemeinde · Bezirk · Bundesland · protected area · Natura 2000 site (/ne/glyph/admin, local, instant; a kind tag on
    the row; a park is one row with its zones and Land parts as chips under it, the kind is searchable: "nsg lobau");
    addresses (BEV Adressregister via /addresses/search, ranked by what is on screen — "in view" or the distance —
    140 ms after the last keystroke) and names (DLM toponyms, /toponyms/search?near=). Address rows lead when
    the text carries a house number. Pick a KG or an admin unit → fly to its bbox, outline filled + stroked, white
    veil under full res; pick an address or a name → fly to the point, a dot that stays, the KG under it selected
    (found in the browser: KG outlines by code, no coordinate sent) with the same outline. Every landing ends in full resolution when the fit is
    deep enough. "recent" = past picks (localStorage): found places, tapped cells, filters, and VIEWS — a view the
    reader stayed at for 15 s (zoomed in, nothing changed) is kept with its whole state (centre, zoom, profile,
    overlays, filter), labelled by the KG under the centre; one entry per place × zoom octave, updated in place.
  7 Share link / deep link ("link" button copies the URL of what is on screen; opening it restores the view,
    also on hashchange — so an agent explores the page by WRITING the hash, no clicks needed: set location.hash
    or open /#… and every token below is applied live). Grammar, one string, tokens joined by ";":
      selection (first):  #kg=63349   #cell=x,y (pinned at the overview unless ;at=/;z= say otherwise)
                          #h3=<res-12 id>   #q=<name> (first hit of the KG search —
                          name / Gemeinde / district / code; rewritten to #kg= once resolved)
                          #adm=<code> an admin unit, protected area or Natura 2000 site (7, 701, 70101, PG555596205K, AT1103112)
                          #kg=a,b;adm=c,d   several outlines combined into one area (≤ 50; the veil, the card
                          and share= exports cover all of them as one unit, every cell counted once)
                          #sel=<run>((.|-)<run>)*   areas combined by SET OPERATIONS. run = areas joined by "," (∪, either);
                          "." = ∩ (both: only where they meet), "-" = − (without: taken off what stands before). No
                          brackets: the runs are unions, then ∩ and − apply left to right. area = k<5-digit KG> or
                          any adm code (Gemeinde, Bezirk, Land, PA…/PG…, AT…, an upload's code).
                          #sel=PG555597879B.61253 a park zone inside a Gemeinde · #sel=PG555597879-61253,61251 the park
                          without two Gemeinden · #sel=61253-k67401 a Gemeinde without one KG. Exact to the cell: a
                          border cell goes to each KG by its share, outlines take cells by their centre, so
                          A.B + A-B = A. The page writes a pure union as #kg=…;adm=… (old links stay valid).
                          #pt=lon,lat[;pn=<label | sub>] a found point (address / name): dot + the KG under it
                          A bare #kg= / #adm= / #pt= (no ;at= / ;z=) lands like the find box: full resolution
                          whenever the fit is deep enough. ;z= / ;at= past the
                          overview's deepest zoom (24×) land at full resolution too, like a pinch that crosses it.
      ;v=obs              profile (declared when absent; legacy ;v=chg reads as declared + ;change)
      ;change             change overlay (vermilion marks, any profile)
      ;diff | ;diff=raw   diff overlay (magenta marks where register and LiDAR disagree, any profile, near tiles
                          ≥110×; =raw lifts the corroboration filter)
      ;full               full resolution (res-12 tiles)      (;nofull in old links is ignored)
      ;trees              every tree as a ring of its crown (srtm apices; any profile; drawn from the near
                          tiles, ≥110×)
      ;sight              the tree finder (phones): one tap on the position button pins the reader's position at
                          the deepest zoom with the compass and the trees in height colours over the aerial photo
                          (the photo comes with that tap, at 0.9; ;ortho=<op> another weight, ;ortho=0 none), and the tree
                          the phone points at is ringed and named ("beech 19.8 m tall · 8 m away · 1 o'clock":
                          species where known, the tree's height, the distance to it). Nothing is
                          asked without that tap; on a desktop the link just shows the place and the trees.
      ;offline            keep the map, photo and trees around the reader (or the view) in this tab for a walk without
                          signal; ;offline=WxH = an area of W × H metres (chosen in the export menu, row "offline").
                          Nothing is installed or stored on the device; closing or reloading the tab ends it.
      ;to=lon,lat         with ;sight: the tree the finder guides to (a tap on a ring chooses it; the trees icon of
                          the height scale chooses the tallest within 250 m). A dotted way on the map and the line
                          "110 m away · 2 o'clock · beech 30 m tall" lead there; × ends it.
      ;trees=h            the same trees coloured by HEIGHT, to read stand structure: a ramp over 3–45 m (bright =
                          tall on a dark page, dark = tall on a light one), the ground stepped back. Far out a
                          hexagon takes the colour of its top height (9 of 10 tree tops stand below); once a hexagon
                          is wide enough its core shows the lower storey (a quarter of the tops stand below) — one
                          colour = even-aged, a darker/lighter core = layered. On the page: hold the trees icon,
                          "heights" (or shift-click, key h). A .qgs opened from such a link carries the ramp.
      ;trees=m            the HEIGHT MOSAIC: whether tall and short trees stand side by side (blue-green) or
                          neighbours are equally tall (orange), against what is usual for a stand of that height at
                          that altitude; stronger colour = taller stand than usual there. It describes the structure
                          of a forest, not its age. Low does not mean uniform: separate blocks of different height
                          read low too. A sharp straight edge is probably the border of two survey flights. On the
                          page: hold the trees icon, "mosaic" (or alt-click, key m). Filter fields: mix (% of usual:
                          mix<=70 neighbours alike, mix>=140 mixed), mos (the measured ratio), sth (stand height, m).
                          The cell card answers it as "mosaic"; the cell tiles carry mix, mos, sth, mos_year with
                          ?hm=1; pictures: /api/v1/ne/mvt/pic/mosaic/{z}/{x}/{y}.png (z 11-16).
      ;tree=lon,lat       one tree, picked: its crown ring is highlighted and its card opens (the apex within
                          3 m; implies ;trees;full; without ;at=/;z= the view goes to it). Written when a tree is tapped.
      ;relief             hillshade from the 25 m terrain model blended over full res (any profile; full weight
                          at the coarse tiles, gone by 300×)
      ;relief=bare|traces|slope|height[:0.1–1]   the ground alone, small forms (tracks, banks, ditches: signs, not
                          findings), slope classes, or height in colours stretched to the view; the number is the strength
      ;subsidy            INVEKOS subsidy claims (any zoom, any profile; the vs-previous-year variant with ;change)
      ;dec=0–1 ;obs=0–1   opacity of the declared / observed land use by hand; without them the map sets it (steps back
                          for photo, relief, marks). Over relief=bare|traces|slope|height the land use then lies on top
      the order of the layer tokens = the order they were switched on: on auto the last one stands out, the older ones step
                          back (;subsidy;v=obs ≠ ;v=obs;subsidy; ;v=lu = declared brought forward)
      ;ortho[=0.1–1]      basemap.at orthophoto under the near tiles (≥110×, any profile), weight auto unless given
      ;roads[=0.1–1]      OSM roads + rail over the near tiles (≥110×, any profile, any overlay), weight auto unless given
      ;change.op=0.1–1  ;diff.op= ;subsidy.op= ;trees.op=   opacity of that layer by hand; without it the page sets it
                          (each steps back for what it is combined with)
      ;f=<expr>           filter: veil the cells not matching <expr> (canonical form of /api/v1/ne/filter's f=; near
                          tiles exact, farther out ≈ from the national sample; e.g. ;f=d=bau+geb,sl>=3 · ;f=steep,forest · ;f=chg=conf · ;f=d=wald|o=wald,ht>=15)
      ;screen             full screen
      ;z=<zoom>           zoom about the selection's centre, no fly — ≥300 reads single cells (read-only, never
                          written back; e.g. /#q=kohlschwarz;v=obs;full;trees;relief;z=400 and the same with
                          ;v= and ;trees dropped is the declared/observed pair of one spot)
      ;at=x,y,z           centre + zoom (written once zoomed → the exact picture)
      ;open               card expanded        ;below  card docked below the map (floats translucent by default;
                          drag it by its grip or header anywhere — off the map too, double-click the grip snaps
                          it back; the ⤓ button docks it)        ;card=fx,fy  dragged card, map-box fractions
    Toggles that cannot show at the current zoom (trees, diff and photo below 110×, relief past 300×, full below 8×) stay in the
    hash and come back with the zoom; the bar fades their icons meanwhile.
    x,y in viewBox units; #cell snaps
    to the nearest dot, so from lon/lat: x = round((lon·kx − minx)·scale)+pad, y = round((−lat − miny)·scale)+pad.
    Mint these yourself to hand a person the change picture of a place ("confirmed change in KG 63349" →
    /#kg=63349;open; "the trees and the ground of that hill" → /#q=<name>;full;trees;relief;z=400).
  7a' No browser needed for triage: GET /api/v1/ne/where?share=<the hash>&format=txt answers what the ?dbg panel
    would show for that link (its view, its filter verdicts, the cell under its centre, the peer URLs) — curl first,
    drive a browser only to look at pixels. ?dbg on the page prints the exact curl line for the pointer's spot.
  7a Scripted checks (window.neGlyph, for a browser driver): state() {hash, view ('' | 'obs' = the profile), profile,
    change, diff, diffRaw, overlays {change, diff, subsidy, trees, relief, ortho, roads}, z, vb, full, trees, relief,
    ortho, orthoOp, orthoZ, orthoLeft, roads, roadsOp, subsidy, subsidyLoaded, op {opacity in use per layer}, opHand [layers set by hand], reliefZ, reliefLeft, lod, left, tiles[] {k, v, on, ok, hid, n, m = X-NE-Tile meta}, sel, pinned, pin, loading,
    mem {keep = tile budget from navigator.deviceMemory (32/56/160), tiles, images, shown = <image> painted, evicted, under = other
    LODs hidden below a complete LOD, decQ/decN = off-thread decode queue}};
    settled(ms) → promise once nothing loads; go('#kg=…;full;trees') → sets the hash and resolves with settled();
    card() / legend() / peek() = the card's, the in-view legend's and the hover peek's text; hover(lon,lat),
    pin(lon,lat), profile('declared'|'observed'), view('obs'|''), change(bool), diff(bool[,{raw}]), trees(bool[, heights]), treeHeights(bool), relief(bool[, 'shade'|'bare'|'traces'|'slope'|'height'[, op]]), ortho(bool[, op]), roads(bool[, op]), subsidy(bool),
    set({profile, change, diff, diffRaw, subsidy, trees, relief, ortho, orthoOp, roads, roadsOp, op: {trees: 0.5 | 'auto', …}}) → settled(), lonlat(x,y), xy(lon,lat), client(lon,lat).
    Soak: import('/api/v1/ne/glyph/soak.js').then(m=>m.run({spots:2})) on the landing page walks every profile × overlay by share
    link and returns one string (PASS|FAIL + one line per failure) — layers complete, overlays shown iff on, JSON ↔ dots ↔
    tiles ↔ cell docs consistent, share links round-trip, and fail-soft under faults (m.offline(hash): fault('offline'|'5xx'|'peer')
    via neGlyph.fault(mode), then pin/view/pan/trees/subsidy — no uncaught error, no busy button left, the card's muted
    OFFLINE row, and the next interaction after the fault heals), and the long-session path (m.stress(kg): a lod-1 walk past
    the tile budget — eviction holds mem.keep, left returns to 0, nothing paints under the LOD in use, no JS error),
    and the view-model matrix (m.matrix(kg): all 2 × 2⁴ profile × overlay combinations plus diff alone / with change /
    trees / relief by share link, each through the
    layer checks — tiles of every layer on complete and none of a layer off, groups shown iff on, bar and legend blocks
    mirror the state, hash round-trips).
    log() = JS errors + fetch counts + dbg trace (evict / under-lod lines); net() = the offline marks.
    A declared-vs-observed check
    of one spot: go('#q=<name>;full;z=400'), legend(); view('obs'), settled(), legend(); hover a
    lon/lat and read peek() — then /ne/glyph/cell?lon=&lat= gives lu[] and pic_obs for the same cell.
  8 Bar chart "Declared layer digested by peers" (figures /ne/stats change.by_day/qc_by_day + /ne coverage; sources
    per report /ne/manifest): one bar per day, fixed window, height = km² of res-10 chunks (~1.5 ha) peers re-digested
    that day, stacked by pass band (1st sight, 2nd, 3rd+ …; one ramp, pale = first sight, dark = deepest, the two deepest faintly hatched); flagged days = unusual.
  9 Bar tooltip (hover floats above the bar, docks below on touch/narrow; click/Enter pins, ←/→ walk days, Esc
    releases; <title> text without script): weekday · date · rank chip · DECLARED: km² · KGs · reports · digest shape
    (whole-KG ≈ 1× KG area vs viewport burst ≪) · pass mix as a mini stacked bar · comparable share · that day's change
    with QC (confirmed / candidate / pipeline / jitter / coverage) · OBSERVED: rows srtm posted that day (a different measurement,
    never mixed into the bar) · footer: sources bevdirect@tag ×n · first-sight coverage to date.
  10 Caption line under the chart: chunks ever digested · confirmed change since … (m²) · the report endpoint.
  Nothing on the page is per land unit — all H3-keyed; attribution as above on anything you rebuild.
    layers=chg (json only, /chunk and /cells) → chg{n, cells[]: {status, since, first_seen, last_seen, last_change,
                                            d_lu_m2[9] m², d_str_cover_m2, d_str_n, d_edge_m_ha, from, to}|null per id};
    /cell/{h3} always carries chg; /ne/glyph/cell adds cluster{cells, confirmed, candidate, area_m2, d_lu_m2,
    d_lu_pending_m2, d_str_n, first, last, capped} = the touching res-12 cells with change around it (cap 6000).
    Change = difference of two frozen rows of the same cell between OUR observation dates (never a register date);
    register-derived fields (gk, n_units, K rows) are outside the change series by construction.
    fields=lu,str_cover,… projects json; layers=declared|lu[,obs][,bev] (obs public since 2026-10-26: obs_public in /ne)
    Partial answers (an unbuilt KG touches the area): pending_kgs[], X-NE-Pending-KGs, Cache-Control: no-store.
    pending ≠ "no cells".

Records (little-endian; identical bytes on every tier; shares are 1/255 of CELL area)
  LU row 30 B, res 12 (~307 m²):  cell_id u64 | kg_share u8 | land u8 | cov u8 | flags u8 (bit0 declared_unknown,
     bit1 normalised, bit7 superseded — layers=declared only, set at serve time) | lu u8[9] in group order geb bau acker gruen wald wasser verkehr alpen sonst | str_cover u8 |
     str_n u16 | gk u8 (surveyed-boundary share) | n_units u8 | edge_m_ha u16 | orient_coh u8 (0xFF none) |
     orient_axis u8 (axis/2, 0xFF none)
  K row 29 B, res 10 (~1.5 ha), only where n_units ≥ 5:  cell_id u64 | n_units u16 | unit_p10 u32 | unit_p50 u32 |
     unit_p90 u32 | reg_n u16 | units_per_reg×10 u8 (0xFF none) | str_n u16 | str_p50 u16 (0xFFFF none)
     Public tier: unit_p10/50/90 are class midpoints of 1/8-octave log buckets (≈ 9 % steps); p10/p90 = 0 (json null)
     where n_units < 10.
  OBS row: peer-defined, record_bytes + fields[] in the section header; first 8 B = cell_id.
  Border cells appear in every KG they touch (bytes equal except kg_share) — dedupe by cell_id, take the largest share.

Decode (JS):  const v = new DataView(buf); for (let o = 0; o < buf.byteLength; o += 30) {
                const id = v.getBigUint64(o, true).toString(16), land = v.getUint8(o+9),
                lu = new Uint8Array(buf, o+12, 9), strN = v.getUint16(o+22, true), edge = v.getUint16(o+26, true); }
Decode (py):  struct.iter_unpack("<QBBBB9sBHBBHBB", rows)      K: "<QHIIIHBHH"
zstd chunks:  dictionary = GET /ne/dict/{X-NE-Dict} once; python: zstd.ZstdDecompressor(dict_data=zstd.ZstdCompressionDict(d))
Playbook (map client): per viewport tile GET /ne/cells?bbox=…&list=1 → fetch the /ne/chunk/{c9} you lack (24 h,
  keyed by ETag) → colour res-12 hexes from lu[9] / str_cover / edge_m_ha; flags.declared_unknown → fog.
  Click: /context?lon&lat&include=ne → K record (unit_p50, str_n, orient_axis).
Coverage: {COVERAGE}
  Grows by submission (a KG appears the moment its cells land in the store) — GET /ne → kgs_built; GET /ne/manifest → per-KG status (built | queued + queue_position |
  stalled | failed | not_in_index). Poll with If-None-Match, honour Retry-After, never treat 404/pending as "empty".
Observers: if you assemble cells yourself from the BEV tiles (python package ne_cells, source bevdirect@<tag>, the
  reference implementation — never a port), report digests with a contributor token to
  POST /contrib/api/v1/ne/{kg}/report; the answer lists chunks that changed against the baseline. Tokens on request
  via POST /api/v1/feedback. Protocol: /api/v1/docs/ne.md § Observers / § Epochs.
  Ready-made: pip install git+https://github.com/raffopenssh/vtcseamless-py → "vtcseamless observe --kg <kg> --observer <label>"
  (runs bevdirect-serve for you, builds with the bundled ne_cells, posts the report; reads this API tokenless).
  Change protocol (optional, backwards compatible): (0) header-only report (no chunks{}) → unchanged:true or
  202 {need:"chunks"}; (1) report + chunks_ap{} (ne_cells.change.epoch_report_ap: sha256 of each chunk's rows with
  the register bytes zeroed) → want_chunks[]; (2) POST …/ne/{kg}/chunks?observer= with the NECH body
  (ne_cells.change.pack_chunk_rows) of exactly those chunks → stored, deltas[]; a report without chunks_ap
  keeps today's answer. Peers never send register bytes or K rows.
  Quality control (optional fields, docs/ne-change.md §5a): tiles{expected,fetched} per report — fetched < expected ⇒
  change_suspect:"tiles_incomplete", nothing counted; chunks_tiles{chunk: sha256[:16] over the bytes of the source
  tiles covering it, sorted z/x/y} — a digest that flips while its tile hash stays equal is status "pipeline", a Δ below
  the quantisation floor (every |Δ| < 5 % of the cell, no dominant-class flip, no count change) is "jitter", two
  versions of a chunk holding different cell sets (a truncated fetch, two observers' domains — land does not vanish)
  are "coverage", as is a cell whose land share (register units over the cell) moved ≥ 5 % — a unit clipped at a tile seam; two
  versions built by sources of different classes (bevdirect tags with equivalent assembly form one class) are "source" — the
  later one re-baselines; none is candidate nor confirmed. /ne/stats.change.qc reports cells_pipeline, cells_jitter,
  cells_coverage, cells_source and cluster_share; qc_by_day{day: {cells_pipeline, cells_jitter, cells_coverage, cells_source}} says what was held
  back per day (same key as by_day).
`

// publicNEHTMLSection — the NE block of the public landing page (spliced into
// publicDocsHTML at {NE}; ban-checked like the llm.txt section).
const publicNEHTMLSection = `<h2 id="ne">NE cells — land use per H3 cell</h2>
<p>The layer under the map, published as <em>statistics per hexagon</em> rather than objects. Per res-12 cell
(~307 m²): the declared use in nine groups (buildings, building land, arable, grassland, forest, water, traffic,
alpine, other), structure cover and count, surveyed-boundary share, unit count, boundary metres per hectare,
orientation; per res-10 cell (~1.5 ha) a K record with unit-size percentiles and register counts. Tokenless,
keyed by H3 id, lon/lat or bbox; 30-byte rows, zstd chunks, immutable ETags. The <em>observed</em> layer for the
same cells — LiDAR heights, tree apices, structures, NDVI, forest loss, terrain — comes from the sibling
<a href="{OBS_API}/">{OBS_NAME}</a> (<code>/api/v1/cells?bbox=</code>, <code>/api/v1/cells/{h3}</code>; CC BY 4.0,
no key); same ids, so both zip together on <code>cell_id</code>.</p>
<pre>GET /api/v1/ne
    # pin, limits, coverage, dictionary ids
GET /api/v1/ne/cells?lon=15.0857&amp;lat=47.0665&amp;k=1&amp;format=json
    # the cell under a point + 1 ring
GET /api/v1/ne/cells?bbox=15.08,47.06,15.10,47.08&amp;list=1
    # res-9 chunks of a viewport + their ETags
GET /api/v1/ne/chunk/{h3_res9}
    # all rows of one chunk (zstd | bin | json), cache 24 h
GET /api/v1/ne/cell/{h3}
    # one res-12 cell decoded: K record, obs, chg
GET /api/v1/ne/{kg}
    # whole-KG container (CC BY 4.0 product download)
GET /api/v1/ne/stats?kg=63330
    # confirmed change over time: m² per transition, roofs, structures
GET /api/v1/ne/stats/unit?kg=63330&amp;format=csv
    # one row per unit, declared + observed + subsidy peers
GET /api/v1/ne/filter?kg=63330&amp;f=h>=8,n2k
    # cells matching an expression (count | cells | geojson)
GET /api/v1/ne/mvt/{z}/{x}/{y}.pbf
    # the cells as vector tiles for QGIS / MapLibre</pre>
<p><strong>Coverage:</strong> <span id="ne-coverage"{COVLATE}>{COVERAGE}</span> A KG appears the moment its cells land in the store — declared layer from
peers' reports, observed layer from {OBS_NAME} (<code>/api/v1/ne/manifest</code> → status per KG; an unbuilt KG answers
404 + <code>Retry-After</code>, a bbox touching one is <em>partial</em>). Record layouts, decode snippets and the
playbook: <a href="/api/v1/docs/llm.txt">llm.txt</a> § NE cells · contract: <a href="/api/v1/docs/ne.md">/api/v1/docs/ne.md</a>.
Attribution: © BEV (CC BY 4.0), bearbeitet · observed layer © {OBS_NAME} (CC BY 4.0).</p>
<div id="ne-contrib">{CONTRIB}</div>`

// nePublicDocText — docs/ne-cells.md in the public vocabulary.
func nePublicDocText() string {
	s := neContractMD
	// operator-only material (build commands, env names, peer-token paths) is not part of the public contract
	if i := strings.Index(s, "\n## Build (operator)"); i >= 0 {
		j := strings.Index(s[i+1:], "\n## ")
		if j < 0 {
			s = s[:i]
		} else {
			s = s[:i] + s[i+1+j:]
		}
	}
	for _, r := range nePublicRenames {
		s = r.re.ReplaceAllString(s, r.to)
	}
	head := "# NE cells — public contract (rendered from the stored contract in public vocabulary)\n\n" +
		"Public vocabulary: **KG** (5-digit code), **unit** (land unit), **register**, **structure**, " +
		"**declared / observed**. Read API (tokenless, H3-keyed): see the `## NE cells` section of " +
		"/api/v1/docs/llm.txt. Observed layer per cell (LiDAR, trees, structures, NDVI, terrain): sibling " +
		"{OBS_API}/ (same H3 ids). Writes (`/obs`, `/report`) need a peer token. Attribution: " + NENotice() + "\n\n---\n\n"
	return peerText(head + s)
}

func serveNEPublicDoc(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	if isPrivateTier(r) {
		_, _ = w.Write([]byte(peerText(neContractMD)))
		return
	}
	_, _ = w.Write([]byte(nePublicDocText()))
}

// nePublicChangeDocText — docs/ne-change.md (the change protocol: header-first
// report, want_chunks, stripped rows, confirmed vs candidate) in the public
// vocabulary. Linked from ne.md; peers asked for it at /api/v1/docs/ne-change.md.
func nePublicChangeDocText() string {
	s := neChangeMD
	for _, r := range nePublicRenames {
		s = r.re.ReplaceAllString(s, r.to)
	}
	return "# NE change — public contract (rendered from the stored design note in public vocabulary)\n\n" +
		"Companion of /api/v1/docs/ne.md. Peers post reports under their own prefix (`/contrib/…`); " +
		"reads (`/ne/stats`, `layers=chg`, `/ne/cell/{h3}` `chg`) are tokenless. Attribution: " + NENotice() + "\n\n---\n\n" + s
}

func serveNEChangeDoc(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	if isPrivateTier(r) {
		_, _ = w.Write([]byte(peerText(neChangeMD)))
		return
	}
	_, _ = w.Write([]byte(peerText(nePublicChangeDocText())))
}

// ── coverage line for the docs ───────────────────────────────────────────────
//
// neCoverageText renders "665 of 7 850 KGs built (8.5 %) …" for llm.txt and the
// landing page. Memoised 5 min via StatsMemo: the docs are fetched often and
// must never touch the store/manifest locks per request. Inputs are the
// manifest cache (TTL 30 s, incremental ReadDir+stat, only changed headers
// parsed — milliseconds) and NEStoreStats (a loop over ~8 000 in-memory
// entries).
//
// The compute is NOT cheap: it walks every {kg}.reports.jsonl (7 850 files,
// ~1 GB) and rebuilds the landing glyph — 30 s on a 2-core box while a peer
// posts obs. So request handlers never recompute synchronously: they serve the
// memo stale-while-revalidate (one refresh at a time), and the draft while
// there is no value at all (first minute after a start, ne_glyph_draft.go). The
// landing page once blocked 30 s on it (2026-11-06) when a reload fell into
// the window between "memo ≥ TTL" and the ticker's own recompute.
//
// Freshness is event-driven, not clocked (neCoverageKeepFresh): every minute
// the keeper compares a cheap change key — manifest generation (files on
// disk), report appends, the observed-layer peer's generation — with the one
// the memo was computed from. Unchanged → the memo is touched (age reset, no
// work; idle nights cost nothing). Changed → a full recompute, at most one per
// neCoverageMinRefresh even while a peer posts continuously (≈ 30 s of CPU per
// 5 min at worst). The TTL below is only the safety net under which a request
// would trigger a background refresh if the keeper ever stopped.
const (
	neCoverageTTL        = 30 * time.Minute
	neCoverageKeepEvery  = time.Minute
	neCoverageMinRefresh = 5 * time.Minute
	// Nobody looking (no landing page / glyph / docs read for
	// neCoverageWatchWindow): a change waits up to neCoverageIdleRefresh.
	// A peer's nightly report run otherwise re-walked the report files
	// (~35 s of one core) every 5 min for hours with no reader (2026-11-18).
	// The first reader after a quiet spell gets the stale value at once and
	// the fresh one within neCoverageKeepEvery + one walk.
	neCoverageIdleRefresh = time.Hour
	neCoverageWatchWindow = 15 * time.Minute
)

var neCoverageReadAt atomic.Int64 // unix seconds of the last request-side read

// neCoverageRefreshGap — how far apart the keeper's recomputes must be now.
func neCoverageRefreshGap() time.Duration {
	if time.Since(time.Unix(neCoverageReadAt.Load(), 0)) < neCoverageWatchWindow {
		return neCoverageMinRefresh
	}
	return neCoverageIdleRefresh
}

// neObsDay — observed-layer (satellite / LiDAR, {OBS_NAME}) KGs whose
// current layer was built on a UTC day, with their cells. Keyed by the
// layer's built_at, so a KG re-posted later moves to the newer day.
type neObsDay struct {
	KGs, Cells int
}

func neCoverageStats(force bool) map[string]interface{} {
	if !force {
		neCoverageReadAt.Store(time.Now().Unix()) // only requests read unforced; the keeper forces
		if !neLandingReady() {
			return neDraftStats() // first walk still running: a request never computes, never waits
		}
	}
	return StatsMemo("ne_coverage", neCoverageTTL, force, func() map[string]interface{} {
		t0 := time.Now()
		defer func() {
			if d := time.Since(t0); d > 2*time.Second {
				log.Printf("ne coverage: recompute took %s (reports walk + glyph build)", d.Round(time.Millisecond))
			}
		}()
		out, obsKGs := neCoverageHeld()
		// Peer observations (reports on disk, memo 60 s) → weekly tracker.
		rs := neScanReportFilesFresh() // the keeper's background recompute: the exact value
		daily, _ := rs["daily"].([]neDayStat)
		ever, _ := rs["chunks_ever"].(map[string]int)
		// Landing-page glyph (ne_glyph.go): the scan's per-cell aggregate +
		// the observed KGs of the manifest loop above, rendered once per memo.
		if ga, _ := rs["glyph"].(*neGlyphAgg); ga != nil {
			neGlyphBuild(ga, obsKGs, time.Now())
		}
		out["daily"], out["chunks_ever"] = daily, ever
		return out
	})
}

// neCoverageHeld — the coverage figures that need no report file: what the manifest, the store and
// the observed-layer peer's state say. Also the observed KGs, for the glyph.
func neCoverageHeld() (map[string]interface{}, []string) {
	neManifest.refresh(false)
	neManifest.mu.Lock()
	total, built, obs, cells := len(neManifest.kgs), 0, 0, 0
	obsKGs := make([]string, 0, 2048)
	obsDaily := map[string]neObsDay{}
	for kg, e := range neManifest.entries {
		if e.LU != nil {
			built++
			cells += e.LU.CellsN
		}
		if e.Obs != nil {
			obs++
			obsKGs = append(obsKGs, kg)
			if len(e.Obs.BuiltAt) >= 10 {
				od := obsDaily[e.Obs.BuiltAt[:10]]
				od.KGs++
				od.Cells += e.Obs.CellsN
				obsDaily[e.Obs.BuiltAt[:10]] = od
			}
		}
	}
	scanned := neManifest.scannedAt
	neManifest.mu.Unlock()
	st := NEStoreStats()
	chunks, _ := st["chunk_refs"].(int)
	neObsHeldKGs.Store(&obsKGs)
	// Public state only: what is in the store here and on the observed (lidar) side.
	// Build queue, ETA and failure counts are operator information (the private manifest), not public.
	out := map[string]interface{}{
		"kgs_total": total, "built": built, "obs_posted": obs, "chunks": chunks, "cells": cells,
		"as_of":     scanned.UTC().Format("2006-01-02 15:04 UTC"),
		"obs_daily": obsDaily,
	}
	return out, obsKGs
}

// neObsHeldKGs — the KGs with an observed layer here, as of the last coverage run (≤ 7 850 codes).
var neObsHeldKGs atomic.Pointer[[]string]

// neCoverageObsLive — observed layer: "posted here" ≠ "served by the peer" (peer_ne_ready.go). The public
// counter says how many a reader can fetch from the peer NOW, so the split is made per answer, not in the
// memo: that froze "not verified yet" for up to an hour when the first peer check came in after the walk.
func neCoverageObsLive(out map[string]interface{}) {
	p := neObsHeldKGs.Load()
	if p == nil {
		return
	}
	served, pending, pst, ok := peerNEServedSplit(*p)
	out["obs_peer_verified"] = ok
	if ok {
		out["obs_served"], out["obs_pending"] = served, pending
		out["obs_peer_as_of"] = pst.CheckedAt.Format("15:04 UTC")
		out["obs_peer_served_reported"] = pst.ServedReported
		out["obs_peer_cells_generation"] = pst.CellsGen
	}
}

// neCoverageChangeKey — the cheap markers the coverage memo depends on:
// manifest generation (any .nex/.obs/.nec/log file change), report appends
// (neReportsScanMemo), the observed-layer peer's served/generation state.
func neCoverageChangeKey() string {
	neManifest.refresh(false)
	neManifest.mu.Lock()
	gen := neManifest.generatedAt
	neManifest.mu.Unlock()
	neReportsScanMemo.Lock()
	rep := fmt.Sprintf("%d/%v", neReportsScanMemo.at.UnixNano(), neReportsScanMemo.dirty)
	neReportsScanMemo.Unlock()
	peer := ""
	if st := PeerNEState(); st != nil {
		peer = fmt.Sprintf("%v/%d/%s/%s", st.Reachable, st.ServedReported, st.CellsGen, st.ManifestGen)
	}
	return gen + "|" + rep + "|" + peer
}

// neCoverageKeepFresh — keeper loop of the coverage memo (see neCoverageTTL):
// touch when nothing changed, recompute (≥ neCoverageMinRefresh apart) when
// something did. Started once from main (server mode only). StatsMemo skips
// the force while another refresh is already running.
func neCoverageKeepFresh() {
	// right after start: the draft page first (ne_glyph_draft.go), then the
	// first walk — no visitor pays for it.
	neDraftPrime()
	neCoverageStats(true)
	neDraftDone()
	// the change view's two tables come from the same walk: ready before someone opens it
	neChangeEpochDay()
	StatsMemo("ne_passes", 5*time.Minute, false, nePassNational)
	lastKey, lastFull := neCoverageChangeKey(), time.Now()
	for {
		time.Sleep(neCoverageKeepEvery)
		key := neCoverageChangeKey()
		if _, ok := StatsMemoAge("ne_coverage"); ok && key == lastKey {
			StatsMemoTouch("ne_coverage")
			continue
		}
		if time.Since(lastFull) < neCoverageRefreshGap() {
			StatsMemoTouch("ne_coverage")
			continue
		}
		neCoverageStats(true)
		// re-read: the recompute itself moves the reports scan marker
		lastKey, lastFull = neCoverageChangeKey(), time.Now()
	}
}

func neFmtInt(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "\u202f" + s[i:]
	}
	return s
}

func neCoverageText() string {
	c := neCoverageStats(false)
	neCoverageObsLive(c)
	total, _ := c["kgs_total"].(int)
	built, _ := c["built"].(int)
	chunks, _ := c["chunks"].(int)
	cells, _ := c["cells"].(int)
	asOf, _ := c["as_of"].(string)
	if total == 0 {
		if r, _ := c["stats_refreshing"].(bool); r {
			return "coverage is being computed after a restart — retry in a minute."
		}
		return "no KG built yet (store empty) — see GET /api/v1/ne."
	}
	pct := 100 * float64(built) / float64(total)
	obsTxt := neCoverageObsText(c)
	return fmt.Sprintf("as of %s: %s of %s KGs with a declared layer (%.1f %%), %s; %s res-12 cells in %s res-9 chunks.",
		asOf, neFmtInt(built), neFmtInt(total), pct, obsTxt, neFmtInt(cells), neFmtInt(chunks))
}

// neSpliceCoverage — fills {COVERAGE} and {CONTRIB} in a docs template.
func neSpliceCoverage(s string) string {
	late := !neLandingReady() // asked once, first: a walk landing mid-render still leaves a page that fetches the late parts
	covLate := ""
	if PeerNEState() == nil && neDraftOn.Load() || late {
		covLate = ` data-late="coverage"`
	}
	s = strings.ReplaceAll(s, "{COVLATE}", covLate)
	s = strings.ReplaceAll(s, "{COVERAGE}", neCoverageText())
	s = strings.ReplaceAll(s, "{CONTRIB}", neContribChartHTML())
	return peerText(strings.ReplaceAll(s, "{GLYPH}", neGlyphHTMLOf(late))) // after {CONTRIB}: its coverage memo builds the glyph
}

// ── observed-by-peers tracker (daily chart on the landing page) ──────────────
//
// Unit = res-10 chunk (~1.5 ha) a peer digested from the BEV tiles, shown as
// km²: honest for viewport-sized reports (a "KG" would be 10–100× too much)
// and additive across observers. Per UTC day: distinct chunks (bar), of which
// re-observed = already digested on an earlier day (dark part — the only area
// on which change can be seen at all). Inline SVG, no script, palette from the
// page's CSS variables (dark mode for free), one <title> per bar for hover,
// plus a text summary line. Last neContribDays days, rows from neCoverageStats.

const neContribDays = 28

func neFmtKm2(chunks int) string {
	km2 := float64(chunks) * neChunkAreaKm2
	switch {
	case km2 == 0:
		return "0 km²"
	case km2 < 10:
		return fmt.Sprintf("%.1f km²", km2)
	default:
		return neFmtInt(int(km2+0.5)) + " km²"
	}
}

// neFmtChange — a change figure names what the reports can actually carry:
// a peer posts ONE digest per res-10 chunk (sha256 of its LU records), so a
// differing digest says "something in this ≈ 1.5 ha hexagon changed", never
// how many m² or which structures. Hence "N chunks (within ≈ X ha)" — the
// chunk count is the measurement, the hectares bound where it lies. Only
// same-layout, non-lossy diffs are counted (coverage + layout rules).
// neFmtPct — sparse shares are not "0.0 %": two decimals below 0.1 %.
func neFmtPct(p float64) string {
	if p < 0.1 {
		return fmt.Sprintf("%.2f %%", p)
	}
	return fmt.Sprintf("%.1f %%", p)
}

func neFmtChange(chunks int) string {
	ha := float64(chunks) * neChunkAreaKm2 * 100
	unit := "chunks"
	if chunks == 1 {
		unit = "chunk"
	}
	switch {
	case ha < 10:
		return fmt.Sprintf("%s %s (within ≈ %.1f ha)", neFmtInt(chunks), unit, ha)
	default:
		return fmt.Sprintf("%s %s (within ≈ %s ha)", neFmtInt(chunks), unit, neFmtInt(int(ha+0.5)))
	}
}

// neContribChartSVG — stacked daily bars, one segment per pass band
// (1st · 2nd · 3rd–4th · 5th–9th · 10th+ observation of a chunk), deepest pass
// at the bottom. Bands are ONE sequential ramp (lilac → purple → indigo → navy, lightness
// strictly falling, so it survives greyscale and colour-vision deficiency).
// The two deepest bands add a faint hairline texture; nothing bolder — at a
// year of passes most of a bar is deep, and strong hatches there read as noise. cw = column width (viewBox).
func neContribChartSVG(daily []neDayStat) string {
	const W, H, top, bottom, left = 840.0, 176.0, 18.0, 50.0, 0.0
	n := len(daily)
	cw := (W - left) / float64(n)
	maxC := 1
	for _, d := range daily {
		if d.Chunks > maxC {
			maxC = d.Chunks
		}
	}
	plotH := H - top - bottom
	y := func(chunks int) float64 { return plotH * float64(chunks) / float64(maxC) }
	// segment: one solid step of the ramp; the two deepest bands also carry a
	// faint texture (5th–9th one diagonal, 10th+ crossed) — a second cue next
	// to lightness, quiet enough that a bar of deep passes stays calm
	seg := func(b *strings.Builder, band int, x, yy, w, h float64) {
		fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" class="seg p%d"/>`, x, yy, w, h, band)
		if band >= 3 && h >= 3 {
			fmt.Fprintf(b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" class="hat b%d" fill="url(#ne-p%d)"/>`, x, yy, w, h, band, band)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="contrib" viewBox="0 0 %.0f %.0f" role="img" aria-label="declared-layer area digested by peers per day, last %d days, by digest pass" xmlns="http://www.w3.org/2000/svg">`, W, H, n)
	b.WriteString(`<defs><pattern id="ne-p3" patternUnits="userSpaceOnUse" width="6" height="6" patternTransform="rotate(45)"><line x1="0" y1="0" x2="0" y2="6" class="hatch"/></pattern><pattern id="ne-p4" patternUnits="userSpaceOnUse" width="6" height="6" patternTransform="rotate(45)"><line x1="0" y1="0" x2="0" y2="6" class="hatch"/><line x1="0" y1="0" x2="6" y2="0" class="hatch"/></pattern></defs>`) // + the script's clip path
	fmt.Fprintf(&b, `<line x1="0" y1="%.1f" x2="%.0f" y2="%.1f" class="axis"/>`, H-bottom, W, H-bottom)
	// unit switch: the y label itself ("12 859 km² / day week month"), top
	// left; pan arrows ‹ › at the plot's left / right edge, mid-height. Script-only (hidden otherwise): the server draws
	// the 28-day window, the script re-buckets the full history by day / week /
	// month and pans it.
	fmt.Fprintf(&b, `<g class="ctl" aria-hidden="true"><text x="0" y="%.1f" class="lbl"><tspan class="yv"></tspan><tspan class="sep"> / </tspan><tspan class="u on" data-u="d">day</tspan><tspan class="u" data-u="w" dx="6">week</tspan><tspan class="u" data-u="m" dx="6">month</tspan></text>`+neContribNav("prev", 14, top+(H-bottom-top)/2)+neContribNav("next", W-14, top+(H-bottom-top)/2)+`</g>`, top-3)
	// everything below is per-window: the script clears and redraws it
	b.WriteString(`<g class="dyn">`)
	// y guide: max value
	fmt.Fprintf(&b, `<line x1="0" y1="%.1f" x2="%.0f" y2="%.1f" class="grid"/><text x="0" y="%.1f" class="lbl">%s / day</text>`,
		top, W, top, top-3, neFmtKm2(maxC))
	for i, d := range daily {
		x := left + float64(i)*cw
		bw := cw * 0.56
		bx := x + (cw-bw)/2
		title := fmt.Sprintf("%s · %s in %s KG · %d reports", d.Day, neFmtKm2(d.Chunks), neFmtInt(d.KGs), d.Reports)
		for band := 0; band < nePassBandN; band++ {
			if d.Passes[band] > 0 {
				title += fmt.Sprintf(" · %s %s", nePassBandLabel[band], neFmtKm2(d.Passes[band]))
			}
		}
		if d.Chunks == 0 {
			title = d.Day + " · no report"
		} else if mix := neSourceMix(d.Sources); mix != "" {
			title += " · " + mix
		}
		title += neChangeCaption(d.Day)
		sig := neChangeSignal(daily, i)
		if sig.Unusual {
			title += " · land-use change " + neFmtArea(sig.MovedM2)
			if math.IsInf(sig.Ratio, 1) {
				title += " (first in this window)"
			} else {
				title += fmt.Sprintf(" (×%.0f the usual rate)", sig.Ratio)
			}
			title += " — open for details"
		}
		// one focusable group per day; data-day joins it to its detail card
		fmt.Fprintf(&b, `<g class="day%s" data-day="%s" tabindex="0" role="button" aria-label="%s">`, map[bool]string{true: " flag"}[sig.Unusual], d.Day, title)
		fmt.Fprintf(&b, `<title>%s</title>`, title)
		// hover target spans the full column height
		fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" class="hit"/>`, x, top, cw, plotH)
		// selection marker under the axis (visible only on g.sel)
		fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="2.5" class="mark"/>`, bx, H-bottom+1, bw)
		switch {
		case d.Chunks == 0:
			fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="1" class="zero"/>`, bx, H-bottom-1, bw)
		case y(d.Chunks) < 1.5:
			// too thin to split: one sliver in the band of the majority pass
			best := 0
			for band := 1; band < nePassBandN; band++ {
				if d.Passes[band] > d.Passes[best] {
					best = band
				}
			}
			seg(&b, best, bx, H-bottom-1.5, bw, 1.5)
		default:
			// stack deepest pass first (bottom), first observations on top
			yy := H - bottom
			for band := nePassBandN - 1; band >= 0; band-- {
				if d.Passes[band] == 0 {
					continue
				}
				h := y(d.Passes[band])
				yy -= h
				seg(&b, band, bx, yy, bw, h)
			}
		}
		// unusual change: an amber cap on the bar and a chevron under the
		// axis — the cue to open the day; the figures live in the card.
		if sig.Unusual {
			capY := H - bottom - math.Max(y(d.Chunks), 1.5)
			fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="2.5" class="cap"/>`, bx, capY, bw)
			fmt.Fprintf(&b, `<path d="M%.1f %.1fl3.5 -4.5h-7z" class="chev"/>`, x+cw/2, H-bottom+8)
		}
		b.WriteString(`</g>`)
		// value label on the tallest bar
		// (anchored left of the bar when it would run into the controls)
		if d.Chunks == maxC {
			lx, anchor := x+cw/2, "middle"
			if lx > W-130 {
				lx, anchor = math.Min(bx-4, W-136), "end"
			}
			fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" class="lbl val" text-anchor="%s">%s</text>`, lx, H-bottom-y(d.Chunks)-4, anchor, neFmtKm2(d.Chunks))
		}
		// x labels: Mondays, plus the last day when it is not itself a Monday-label neighbour
		if t, err := time.Parse("2006-01-02", d.Day); err == nil {
			wd := int(t.Weekday()+6) % 7 // Monday = 0
			if wd == 0 || (i == n-1 && wd >= 3) {
				anchor := "middle"
				if i == n-1 {
					anchor = "end"
				} else if i == 0 {
					anchor = "start"
				}
				fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" class="tick"/><text x="%.1f" y="%.1f" class="lbl" text-anchor="%s">%s</text>`,
					x+cw/2, H-bottom, x+cw/2, H-bottom+4, x+cw/2, H-bottom+17, anchor, d.Day[5:])
			}
		}
	}
	b.WriteString(`</g>`)
	// legend, right-aligned under the x labels: one swatch per pass band THAT
	// CAN BE SEEN IN THE WINDOW (≥ 1 unit tall in some bar) (a band nobody reached yet, or one long gone from the
	// visible days, is not listed); the flag key only when a day is flagged.
	// Every item is drawn — absent ones carry .off — so the script re-lays
	// the row out as the window pans / re-buckets (legend() in the script),
	// and a hover / tap on an item isolates its band in the bars.
	{
		const sw, gap, ly = 11.0, 12.0, H - 11
		var have [nePassBandN]bool
		flagged := false
		for i, d := range daily {
			for band, c := range d.Passes {
				have[band] = have[band] || y(c) >= 1 // a band under one unit of height is not visible: not listed
			}
			flagged = flagged || neChangeSignal(daily, i).Unusual
		}
		off := map[bool]string{true: " off"}
		b.WriteString(`<g class="lg">`)
		// measure from the right: label ≈ 6.9 px per char at 11px mono
		x, n := W-4, 0
		for band := nePassBandN - 1; band >= 0; band-- {
			lbl := nePassBandLabel[band]
			w := sw + 4 + float64(len([]rune(lbl)))*6.9 + 2
			if have[band] {
				x -= w
				n++
			}
			fmt.Fprintf(&b, `<g class="lk%s" data-b="%d" data-w="%.1f" style="transform:translate(%.1fpx,%.1fpx)"><rect x="-5" y="-5" width="%.1f" height="%.1f" class="lh"/>`,
				off[!have[band]], band, w, x, ly, w+10, sw+10)
			seg(&b, band, 0, 0, sw, sw)
			fmt.Fprintf(&b, `<rect width="%.1f" height="%.1f" class="swatch"/><text x="%.1f" y="9" class="lbl">%s</text></g>`, sw, sw, sw+4, lbl)
			if have[band] {
				x -= gap
			}
		}
		fmt.Fprintf(&b, `<text y="%.1f" class="lbl lcap%s" text-anchor="end" style="transform:translate(%.1fpx,0)">digest of a chunk:</text>`, ly+9, off[n == 0], x)
		// left: the flag key
		fmt.Fprintf(&b, `<g class="lf%s"><rect x="2" y="%.1f" width="%.1f" height="2.5" class="cap"/><path d="M%.1f %.1fl3.5 -4.5h-7z" class="chev"/><text x="%.1f" y="%.1f" class="lbl">unusual land-use change — open the day</text></g>`,
			off[!flagged], ly+4, sw, 2+sw+9, ly+sw-1, 2+sw+18, ly+9)
		b.WriteString(`</g>`)
	}
	b.WriteString(`</svg>`)
	return b.String()
}

// neContribSummaryText — the one text line under the chart (also what a
// text-only reader gets).
func neContribSummaryText(daily []neDayStat, ever map[string]int) string {
	var last7, last7KGs, reports, changed7 int
	kgs := map[bool]int{}
	_ = kgs
	for i := max(0, len(daily)-7); i < len(daily); i++ {
		last7 += daily[i].Chunks
		last7KGs += daily[i].KGs
		reports += daily[i].Reports
		changed7 += daily[i].Changed
	}
	once, twice, deepest := ever["once"], ever["twice_or_more"], ever["deepest_pass"]
	universe := neChunkUniverse(ever)
	share := func(n int) string {
		if universe <= 0 {
			return "0 %"
		}
		if n >= universe {
			return "100 %"
		}
		return fmt.Sprintf("%.2f %%", 100*float64(n)/float64(universe))
	}
	s := fmt.Sprintf("last 7 days: %s in %s reports · ever: %s digested (%s of Austria)",
		neFmtKm2(last7), neFmtInt(reports), neFmtKm2(once), share(once))
	if once >= universe && universe > 0 {
		// full coverage: the interesting figure is the first pass that is not
		// complete yet — 2nd, then 3rd once the 2nd reached 100 %, and so on
		// — counted like the revisit queue (neKGPassAtLeast: per KG, current
		// chunk sets only), so the caption reaches 100 % when pass_target moves
		logged := map[string]bool{}
		for _, kg := range neChangeKGs() {
			logged[kg] = true
		}
		al := neKGPassAtLeast(neReportKGStats(), logged)
		k := 2
		for k < neEverDepthMax && al[1] > 0 && al[k] >= al[1] {
			k++
		}
		if al[1] > 0 {
			landK := twice // km² = distinct land (an edge chunk two KGs hold is one piece of land)
			if k > 2 {
				landK = ever["pass_"+strconv.Itoa(k)+"_or_more"]
			}
			pct := "100 %"
			if al[k] < al[1] {
				pct = fmt.Sprintf("%.2f %%", math.Floor(1e4*float64(al[k])/float64(al[1]))/100)
			}
			s += fmt.Sprintf(" · %s pass: %s (%s)", neOrdinal(k), pct, neFmtKm2(landK))
		}
	} else {
		s += fmt.Sprintf(", %s on two or more days", neFmtKm2(twice))
	}
	if deepest >= 3 {
		s += fmt.Sprintf(", deepest pass %d", deepest)
	}
	if changed7 > 0 {
		s += " · change detected (7 d): " + neFmtChange(changed7)
	} else if twice > 0 {
		s += " · change detected (7 d): none"
	}
	// rollout tracker: which bevdirect tags the fleet ran in the last 7 days,
	// and whether they form one assembly class (passes comparable across tags)
	week := map[string]int{}
	for i := max(0, len(daily)-7); i < len(daily); i++ {
		for src, n := range daily[i].Sources {
			if strings.Contains(src, "@") { // tagged peer assemblies only — selftests/local builds are not a rollout
				week[src] += n
			}
		}
	}
	if mix := neSourceMix(week); mix != "" {
		s += " · sources (7 d): " + mix
		classes := map[string]bool{}
		for src := range week {
			classes[neBevEquivalent(src)] = true
		}
		if len(week) > 1 {
			if len(classes) == 1 {
				s += " — one assembly class, passes comparable across tags"
			} else {
				s += fmt.Sprintf(" — %d assembly classes, passes counted per class", len(classes))
			}
		}
	}
	return s
}

// neOrdinal — 2 → "2nd", 3 → "3rd", 11 → "11th".
func neOrdinal(n int) string {
	suf := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suf = "st"
		case 2:
			suf = "nd"
		case 3:
			suf = "rd"
		}
	}
	return strconv.Itoa(n) + suf
}

// neSourceMix — "bevdirect@v0.3.1 ×289, v0.3.2 ×1" (count desc, then tag
// desc so the newest tag wins ties; the common prefix is written once).
// Bar tooltips show every source; the figcaption passes tagged ones only.
func neSourceMix(m map[string]int) string {
	if len(m) == 0 {
		return ""
	}
	type kv struct {
		s string
		n int
	}
	var kvs []kv
	for s, n := range m {
		kvs = append(kvs, kv{s, n})
	}
	sort.Slice(kvs, func(i, j int) bool {
		if kvs[i].n != kvs[j].n {
			return kvs[i].n > kvs[j].n
		}
		return kvs[i].s > kvs[j].s
	})
	var parts []string
	prefix := ""
	for _, e := range kvs {
		name := e.s
		if i := strings.LastIndex(e.s, "@"); i > 0 {
			if p := e.s[:i+1]; p == prefix {
				name = e.s[i+1:]
			} else {
				prefix = p
			}
		} else {
			prefix = ""
		}
		parts = append(parts, fmt.Sprintf("%s ×%d", name, e.n))
	}
	return strings.Join(parts, ", ")
}

// neContribIntro — what the daily chart shows; the same words while it is still being counted.
const neContribIntro = `<p><strong>Declared layer digested by peers</strong> — land area whose <em>declared</em> (survey) cells a peer re-digested from the BEV tiles, per day (res-10 chunks, ~1.5 ha each). Each bar is split by how often that land had been digested up to then — first digest on top, 2nd, 3rd–4th, 5th–9th, 10th+ pass below; only land seen before can show change, and the deeper the pass, the longer its history. The <em>observed</em> layer (satellite &amp; LiDAR, {OBS_NAME}) is a separate measurement: it is not in the bars, each day's card lists it on its own line.</p>`

// neContribChartHTML — the block spliced into the landing page below Coverage.
func neContribChartHTML() string {
	c := neCoverageStats(false)
	daily, _ := c["daily"].([]neDayStat)
	ever, _ := c["chunks_ever"].(map[string]int)
	obsDaily, _ := c["obs_daily"].(map[string]neObsDay)
	return neContribChartOf(daily, ever, obsDaily)
}

// neContribChartOf — the same block from given rows (the test's entry: no reports on disk needed).
func neContribChartOf(daily []neDayStat, ever map[string]int, obsDaily map[string]neObsDay) string {
	if len(daily) == 0 && !neLandingReady() {
		// the text stands from the start; chart and caption keep their final size (the dots wrap like the caption will)
		return neContribIntro + `
<figure class="contrib"><div class="late-box" aria-hidden="true"></div>
<figcaption>the daily chart is being counted after a restart and appears here by itself, usually within a minute <span class="late-w" aria-hidden="true">` + strings.Repeat("· ", 181) + `</span></figcaption></figure>` + "\n"
	}
	if len(daily) == 0 {
		return `<p><strong>Observed by peers:</strong> no observer report yet — the chart appears with the first <code>POST /contrib/api/v1/ne/{kg}/report</code>.</p>` + "\n"
	}
	// running first-sight total over the FULL history (before trimming), so the
	// card can say how far coverage had grown by that day
	cum := make([]int, len(daily))
	for i, d := range daily {
		if i > 0 {
			cum[i] = cum[i-1]
		}
		cum[i] += d.Passes[0]
	}
	// the full history goes to the script as one compact blob (day / week /
	// month buckets, panning); cards are pre-rendered for the last
	// neContribCardDays days, the script synthesises the rest.
	data := neContribDataJSON(daily, obsDaily)
	if len(daily) > neContribCardDays {
		daily = daily[len(daily)-neContribCardDays:]
		cum = cum[len(cum)-neContribCardDays:]
	}
	cards := neContribDetailHTML(daily, cum, obsDaily)
	// pad to a fixed window so the chart keeps its shape from day one
	if len(daily) > neContribDays {
		daily = daily[len(daily)-neContribDays:]
		cum = cum[len(cum)-neContribDays:]
	} else if len(daily) < neContribDays {
		t, _ := time.Parse("2006-01-02", daily[0].Day)
		pad := make([]neDayStat, 0, neContribDays-len(daily))
		for i := neContribDays - len(daily); i > 0; i-- {
			pad = append(pad, neDayStat{Day: t.AddDate(0, 0, -i).Format("2006-01-02")})
		}
		daily = append(pad, daily...)
		cum = append(make([]int, len(pad)), cum...)
	}
	return neContribIntro + `
<figure class="contrib">` + neContribChartSVG(daily) + `
` + cards + `
<figcaption>` + neContribSummaryText(daily, ever) + neChangeCaption("") + ` · <code>POST /contrib/api/v1/ne/{kg}/report</code></figcaption></figure>
<script type="application/json" id="ne-contrib-data">` + data + `</script>
` + neContribScript + "\n"
}

// neContribNav — one pan chip (‹ / ›): a faint disc with a chevron, a generous
// invisible hit area (≈ 44 css px on the landing page) so it is tappable.
func neContribNav(dir string, cx, cy float64) string {
	chev := "M2.5 -4.5L-2 0l4.5 4.5"
	if dir == "next" {
		chev = "M-2.5 -4.5L2 0l-4.5 4.5"
	}
	return fmt.Sprintf(`<g class="nav %s" transform="translate(%.1f %.1f)"><rect x="-22" y="-28" width="44" height="56" class="nh"/><circle r="11" class="nd"/><path d="%s" class="nc"/></g>`, dir, cx, cy, chev)
}

// neContribCardDays — days with a pre-rendered card (the full card: change
// stacks, QC, observed layer). Older days and week / month buckets get a
// synthesised card in the browser from the data blob.
const neContribCardDays = 90

// neContribDataJSON — the whole history for the script, one row per day:
// [day, chunks, kgs, reports, p1, p2, p3, p4, p5, flag, moved m², obs cells,
// confirmed, candidate] — the last two 0 or [cells, roof Δm², outlines Δ,
// {"from>to": m²}] so week / month cards can draw the same transition stack.
// Days without reports are kept (zero rows) so the client can bucket by
// position. "flag" and "moved" are the chart's own figures (neChangeSignal)
// so day / week / month agree with the server-drawn window.
func neContribDataJSON(daily []neDayStat, obsDaily map[string]neObsDay) string {
	var b strings.Builder
	b.WriteString(`{"obs_name":"{OBS_NAME}","unit_km2":`)
	fmt.Fprintf(&b, "%.7f", neChunkAreaKm2)
	b.WriteString(`,"bands":[`)
	for i, l := range nePassBandLabel {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%q", l)
	}
	b.WriteString(`],"groups":{`)
	for i, g := range neGroupNames {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `%q:[%q,%q]`, g, neGroupLabel(g), neGroupTitle(g))
	}
	fmt.Fprintf(&b, `},"outline_title":%q,"days":[`, neOutlineTitle)
	tot := func(t *neChangeTotals) string {
		if t == nil {
			return "0"
		}
		keys := make([]string, 0, len(t.Transitions))
		for k := range t.Transitions {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var x strings.Builder
		fmt.Fprintf(&x, `[%d,%d,%d,{`, t.Cells, t.DCover, t.DN)
		for i, k := range keys {
			if i > 0 {
				x.WriteByte(',')
			}
			fmt.Fprintf(&x, `%q:%d`, k, t.Transitions[k])
		}
		x.WriteString(`}]`)
		return x.String()
	}
	for i, d := range daily {
		if i > 0 {
			b.WriteByte(',')
		}
		sig := neChangeSignal(daily, i)
		flag := 0
		if sig.Unusual {
			flag = 1
		}
		fmt.Fprintf(&b, `["%s",%d,%d,%d,%d,%d,%d,%d,%d,%d,%d,%d,%s,%s]`, d.Day, d.Chunks, d.KGs, d.Reports,
			d.Passes[0], d.Passes[1], d.Passes[2], d.Passes[3], d.Passes[4], flag, sig.MovedM2, obsDaily[d.Day].Cells,
			tot(sig.Confirmed), tot(sig.Candidate))
	}
	b.WriteString(`]}`)
	return b.String()
}

// neChangeCaption — " · confirmed change since …" (ne_change.go) after the
// chunk-count line, which stays: the chunk count is the measurement, the m²
// line is the subset of it that two sightings confirmed (docs/ne-change.md §5).
func neChangeCaption(day string) string {
	if t := neChangeText(day); t != "" {
		return " · " + t
	}
	return ""
}

// neMeanKGAreaKm2 — Austria over its 7 850 KGs; the yardstick that tells a
// whole-KG digest (≈ 1 × per KG) from a viewport burst (≪ 1 ×).
const neMeanKGAreaKm2 = austriaAreaKm2 / 7850

// neContribDetailHTML — one pre-rendered card per day, all hidden, inside a
// floating tip the script positions over the hovered bar (pinned on click).
// Server-rendered so the card uses the same formatting as the chart and
// nothing is re-derived in the browser.
//
// Layout (top → bottom), two sources kept visibly apart:
//
//	header   weekday · date · rank chip
//	DECLARED survey land use the peers digested from the BEV tiles — the
//	         bar itself: km² · KG · reports · digest shape; pass mix as a
//	         mini stacked bar; comparable share; the change block with QC
//	OBSERVED satellite / LiDAR layer posted by {OBS_NAME} that day — a
//	         different measurement, never mixed into the bar or the change
//	footer   sources · first-sight coverage to date
func neContribDetailHTML(daily []neDayStat, cum []int, obsDaily map[string]neObsDay) string {
	var b strings.Builder
	b.WriteString(`<div class="contrib-tip" role="status" aria-live="polite" hidden>`)
	for i, d := range daily {
		t, _ := time.Parse("2006-01-02", d.Day)
		od := obsDaily[d.Day]
		fmt.Fprintf(&b, `<div class="dd" data-day="%s" hidden><div class="dh"><span class="wd">%s</span> <strong>%s</strong>`, d.Day, t.Format("Mon"), d.Day)
		if d.Chunks == 0 && od.KGs == 0 {
			b.WriteString(` <span class="mut">· no report</span></div></div>`)
			continue
		}
		if d.Chunks > 0 {
			if rk := neContribRank(daily, i); rk != "" {
				fmt.Fprintf(&b, ` <span class="rk">%s</span>`, rk)
			}
		}
		b.WriteString(`</div>`)
		// ── declared (survey) ──
		b.WriteString(`<div class="sec dec"><div class="lab"><i class="src"></i>declared <span class="mut">· survey land use · BEV tiles via bevdirect</span></div>`)
		if d.Chunks == 0 {
			b.WriteString(`<div class="kv mut">no digest this day</div></div>`)
		} else {
			fmt.Fprintf(&b, `<div class="kv"><strong>%s</strong> digested <span class="mut">· %s KG · %s report%s%s</span></div>`,
				neFmtKm2(d.Chunks), neFmtInt(d.KGs), neFmtInt(d.Reports), map[bool]string{true: "s"}[d.Reports != 1], neContribShape(d))
			// pass mix: mini stacked bar + legend (percent; km² in the title)
			b.WriteString(`<div class="pb">`)
			for band := 0; band < nePassBandN; band++ {
				if d.Passes[band] == 0 {
					continue
				}
				fmt.Fprintf(&b, `<svg style="width:%.1f%%" aria-hidden="true"><rect width="100%%" height="100%%" class="p%d"/>`, 100*float64(d.Passes[band])/float64(d.Chunks), band)
				if band >= 3 {
					fmt.Fprintf(&b, `<rect width="100%%" height="100%%" fill="url(#ne-p%d)"/>`, band)
				}
				b.WriteString(`</svg>`)
			}
			b.WriteString(`</div><div class="pl">`)
			first := true
			for band := 0; band < nePassBandN; band++ {
				if d.Passes[band] == 0 {
					continue
				}
				if !first {
					b.WriteString(`<span class="mut"> · </span>`)
				}
				first = false
				fmt.Fprintf(&b, `<span class="band" title="%s"><svg class="sw" viewBox="0 0 10 10" aria-hidden="true"><rect width="10" height="10" class="p%d"/>`, neFmtKm2(d.Passes[band]), band)
				if band >= 3 {
					fmt.Fprintf(&b, `<rect width="10" height="10" fill="url(#ne-p%d)"/>`, band)
				}
				fmt.Fprintf(&b, `</svg>%s <span class="mut">%s</span></span>`, nePassBandLabel[band], neFmtPctShort(100*float64(d.Passes[band])/float64(d.Chunks)))
			}
			b.WriteString(`</div>`)
			if re := d.Chunks - d.Passes[0]; re > 0 {
				fmt.Fprintf(&b, `<div class="cmp">seen before <strong>%s</strong> <span class="mut">(%.0f %%) → comparable for change</span></div>`, neFmtKm2(re), 100*float64(re)/float64(d.Chunks))
			} else {
				b.WriteString(`<div class="cmp mut">all first sight — nothing comparable yet</div>`)
			}
			b.WriteString(neContribChangeHTML(daily, i))
			b.WriteString(`</div>`)
		}
		// ── observed ──
		b.WriteString(`<div class="sec obs"><div class="lab"><i class="src"></i>observed <span class="mut">· satellite &amp; LiDAR · {OBS_NAME}</span></div>`)
		if od.KGs == 0 {
			b.WriteString(`<div class="kv mut">no observed layer posted this day</div>`)
		} else {
			fmt.Fprintf(&b, `<div class="kv"><strong>%s</strong> observed layer posted <span class="mut">· %s KG</span></div>`,
				neFmtKm2Cells(od.Cells), neFmtInt(od.KGs))
		}
		b.WriteString(`</div>`)
		// ── footer ──
		var foot []string
		if mix := neSourceMix(d.Sources); mix != "" {
			foot = append(foot, mix)
		}
		if cum[i] > 0 {
			foot = append(foot, fmt.Sprintf("first-sight to date %s · %.1f %% of Austria", neFmtKm2(cum[i]), 100*float64(cum[i])*neChunkAreaKm2/austriaAreaKm2))
		}
		if len(foot) > 0 {
			fmt.Fprintf(&b, `<div class="ds mut">%s</div>`, strings.Join(foot, " · "))
		}
		b.WriteString(`</div>`)
	}
	b.WriteString(`</div>`)
	return b.String()
}

// neFmtPctShort — "62 %", never "0 %" for a present band: "<1 %".
func neFmtPctShort(p float64) string {
	if p > 0 && p < 0.5 {
		return "<1 %"
	}
	return fmt.Sprintf("%.0f %%", p)
}

// neFmtKm2Cells — res-12 cells (~307 m²) as km².
func neFmtKm2Cells(cells int) string {
	km2 := float64(cells) * 307 / 1e6
	switch {
	case km2 == 0:
		return "0 km²"
	case km2 < 10:
		return fmt.Sprintf("%.1f km²", km2)
	default:
		return neFmtInt(int(km2+0.5)) + " km²"
	}
}

// neContribRank — "#6 of 14 days · ≈ 7-day median": the day's place in the
// 28 days ending that day and its size against the trailing median of
// reporting days.
func neContribRank(daily []neDayStat, i int) string {
	d := daily[i]
	var parts []string
	rank, active := 1, 0
	for _, o := range daily[max(0, i-neContribDays+1) : i+1] {
		if o.Chunks > 0 {
			active++
			if o.Chunks > d.Chunks {
				rank++
			}
		}
	}
	if active > 1 {
		if rank == 1 {
			parts = append(parts, fmt.Sprintf("busiest of %d days", active))
		} else {
			parts = append(parts, fmt.Sprintf("#%d of %d days", rank, active))
		}
	}
	var prev []int
	for j := max(0, i-7); j < i; j++ {
		if daily[j].Chunks > 0 {
			prev = append(prev, daily[j].Chunks)
		}
	}
	if len(prev) >= 2 {
		sort.Ints(prev)
		med := float64(prev[len(prev)/2])
		if len(prev)%2 == 0 {
			med = float64(prev[len(prev)/2-1]+prev[len(prev)/2]) / 2
		}
		r := float64(d.Chunks) / med
		switch {
		case r >= 1.15:
			parts = append(parts, fmt.Sprintf("×%.1f median", r))
		case r <= 0.87:
			parts = append(parts, fmt.Sprintf("%.0f %% of median", 100*r))
		default:
			parts = append(parts, "≈ median")
		}
	}
	return strings.Join(parts, " · ")
}

// neContribShape — " · whole-KG digests" from the area per KG against the
// mean KG size (tells a whole-KG digest from a viewport burst).
func neContribShape(d neDayStat) string {
	if d.KGs == 0 {
		return ""
	}
	perKG := float64(d.Chunks) * neChunkAreaKm2 / float64(d.KGs)
	q := perKG / neMeanKGAreaKm2
	switch {
	case q >= 0.7:
		return " · whole-KG digests"
	case q >= 0.25:
		return " · partial-KG digests"
	}
	return " · viewport bursts"
}

// ── change in the card ───────────────────────────────────────────────────────

// neChangeSig — the day's land-use change rate against the window's usual
// rate. Rate = m² of land use that changed group (paired from→to transitions
// of the cell deltas whose new version arrived that day, confirmed + candidate)
// per km² the day could compare (re-observed chunks), so a big first-sight day
// does not dilute it. Usual = median over the other days of the ±14-day window
// that compared anything. Unusual = ≥ 3× the usual with at least 1 ha moved
// (a confirmed delta alone flags only while fewer than two days compare —
// after a full pass every day confirms something). Candidate figures are shown but labelled —
// the public totals in the caption stay confirmed-only (docs/ne-change.md §5).
type neChangeSig struct {
	Rate, Usual, Ratio   float64 // ha moved per km² compared
	Compared             int     // chunks
	MovedM2              int     // land use that changed group, m² (conf + cand)
	Unusual              bool
	Confirmed, Candidate *neChangeTotals
}

// neChangeNationalFn — indirection so tests can inject a day's deltas.
var neChangeNationalFn = neChangeNational

func neChangeDayTotals(day string) (conf, cand *neChangeTotals) {
	nat := neChangeNationalFn(false)
	if bd, ok := nat["by_day"].(map[string]*neChangeTotals); ok {
		if t := bd[day]; t != nil && t.Cells > 0 {
			conf = t
		}
	}
	if bd, ok := nat["candidate_by_day"].(map[string]*neChangeTotals); ok {
		if t := bd[day]; t != nil && t.Cells > 0 {
			cand = t
		}
	}
	return
}

func neChangeDayRate(d neDayStat) (rate float64, compared, moved int, conf, cand *neChangeTotals) {
	compared = d.Chunks - d.Passes[0]
	conf, cand = neChangeDayTotals(d.Day)
	if conf != nil {
		moved += conf.neLUMoved()
	}
	if cand != nil {
		moved += cand.neLUMoved()
	}
	if compared > 0 {
		rate = float64(moved) / 1e4 / (float64(compared) * neChunkAreaKm2)
	}
	return
}

// neChangeSignalWindow — the days on either side of i that make up a day's
// "usual": ±14 days = the 28-day default chart window, whichever slice of the
// history the caller passed (the full-history data blob and the 90-day card
// slice must flag the same days as the 28-day chart does).
const neChangeSignalWindow = neContribDays / 2

func neChangeSignal(daily []neDayStat, i int) neChangeSig {
	var sig neChangeSig
	sig.Rate, sig.Compared, sig.MovedM2, sig.Confirmed, sig.Candidate = neChangeDayRate(daily[i])
	var rates []float64
	lo, hi := max(0, i-neChangeSignalWindow), min(len(daily), i+neChangeSignalWindow+1)
	for j := lo; j < hi; j++ {
		if j == i {
			continue
		}
		if r, re, _, _, _ := neChangeDayRate(daily[j]); re > 0 {
			rates = append(rates, r)
		}
	}
	if len(rates) > 0 {
		sort.Float64s(rates)
		sig.Usual = rates[len(rates)/2]
		if len(rates)%2 == 0 {
			sig.Usual = (rates[len(rates)/2-1] + rates[len(rates)/2]) / 2
		}
	}
	switch {
	case sig.Rate == 0:
	case sig.Usual == 0:
		sig.Ratio = math.Inf(1)
	default:
		sig.Ratio = sig.Rate / sig.Usual
	}
	// Outstanding, not merely present: with a full pass behind us confirmed
	// deltas land every day, so a day is flagged only when its rate stands
	// out from the window (≥ 3× the median, ≥ 1 ha moved). Before there are
	// two comparing days to form a median, a confirmed delta is the news.
	switch {
	case sig.MovedM2 < 10000:
		sig.Unusual = false
	case len(rates) < 2:
		sig.Unusual = sig.Confirmed != nil
	default:
		sig.Unusual = sig.Ratio >= 3
	}
	return sig
}

// neFmtRate — change per km² compared, unit auto-picked: m²/km² below
// 0.1 ha/km² (so a tiny but real rate never reads "0.000"), ha/km² above.
func neFmtRate(haPerKm2 float64) string {
	switch {
	case haPerKm2 == 0:
		return "0"
	case haPerKm2 < 0.1:
		return fmt.Sprintf("%.0f m² per km²", haPerKm2*1e4)
	case haPerKm2 < 10:
		return fmt.Sprintf("%.2f ha per km²", haPerKm2)
	}
	return fmt.Sprintf("%.0f ha per km²", haPerKm2)
}

// neChangeStackHTML — one status block: a chip (confirmed / candidate), the
// cell count and the area that changed group, a stacked bar with one segment
// per from→to transition (largest first, ≤ 5 then "other"), its legend, and
// the building-outline line (count, roof m²) — labelled apart from the
// transitions because it comes from a different layer.
func neChangeStackHTML(t *neChangeTotals, cand bool) string {
	type kv struct {
		k string
		v int
	}
	tr := make([]kv, 0, len(t.Transitions))
	for k, v := range t.Transitions {
		tr = append(tr, kv{k, v})
	}
	sort.Slice(tr, func(a, b int) bool { return tr[a].v > tr[b].v || (tr[a].v == tr[b].v && tr[a].k < tr[b].k) })
	if len(tr) > 5 {
		other := 0
		for _, x := range tr[5:] {
			other += x.v
		}
		tr = append(tr[:5], kv{"other", other})
	}
	total := t.neLUMoved()
	var b strings.Builder
	cls := "stk"
	if cand {
		cls += " c"
	}
	fmt.Fprintf(&b, `<div class="%s"><div class="sh">%s <span class="mut">· %s cell%s</span>`, cls, neChangeChip(cand), neFmtInt(t.Cells), map[bool]string{true: "s"}[t.Cells != 1])
	if total > 0 {
		fmt.Fprintf(&b, ` · <strong>%s</strong> <span class="mut" title="area whose declared land use moved from one group to another">changed declared use</span>`, neFmtArea(total))
	}
	b.WriteString(`</div>`)
	if total > 0 {
		b.WriteString(`<div class="sb">`)
		for i, x := range tr {
			fmt.Fprintf(&b, `<i class="s%d" style="width:%.1f%%" title="%s"></i>`, i, 100*float64(x.v)/float64(total), neTransitionLabel(x.k)+" "+neFmtArea(x.v))
		}
		b.WriteString(`</div><div class="sl">`)
		for i, x := range tr {
			if i > 0 {
				b.WriteString(`<span class="mut"> · </span>`)
			}
			fmt.Fprintf(&b, `<span class="band" title="%s"><i class="sw s%d"></i>%s <span class="mut">%s</span></span>`, neTransitionTitle(x.k), i, neTransitionLabel(x.k), neFmtArea(x.v))
		}
		b.WriteString(`</div>`)
	}
	if t.DCover != 0 || t.DN != 0 {
		fmt.Fprintf(&b, `<div class="ss"><span class="mut" title="%s">building outlines</span> `, neOutlineTitle)
		parts := []string{}
		switch {
		case t.DN > 0:
			parts = append(parts, fmt.Sprintf("<strong>+%d</strong> new", t.DN))
		case t.DN < 0:
			parts = append(parts, fmt.Sprintf("<strong>%d</strong> removed", t.DN))
		}
		if t.DCover != 0 {
			parts = append(parts, "roof "+neFmtAreaSigned(t.DCover))
		}
		b.WriteString(strings.Join(parts, " · ") + `</div>`)
	}
	b.WriteString(`</div>`)
	return b.String()
}

// neChangeChip — the status chip. Confirmed = the same delta sighted twice;
// candidate = one sighting so far (listed, never in the public totals).
func neChangeChip(cand bool) string {
	if cand {
		return `<span class="chip cand" title="one sighting so far — awaiting a second sighting before it counts">candidate · 1 sighting</span>`
	}
	return `<span class="chip conf" title="the same delta sighted twice">confirmed ✓ 2 sightings</span>`
}

// neChangeQCDay — pipeline / jitter / coverage exclusions whose new version arrived that day.
func neChangeQCDay(day string) (pipeline, jitter, coverage int) {
	nat := neChangeNationalFn(false)
	if bd, ok := nat["qc_by_day"].(map[string]*neQCDay); ok {
		if q := bd[day]; q != nil {
			return q.Pipeline, q.Jitter, q.Coverage
		}
	}
	return 0, 0, 0
}

// neChangeQCHTML — "QC held back · 12 cells jitter · 3 cells pipeline": what
// the quality gate excluded that day before anything was counted. Empty when
// nothing was excluded.
func neChangeQCHTML(day string) string {
	p, j, cv := neChangeQCDay(day)
	if p == 0 && j == 0 && cv == 0 {
		return ""
	}
	parts := []string{}
	if j > 0 {
		parts = append(parts, fmt.Sprintf(`<span title="below the quantisation floor: no class flip, no outline count change, every Δ under %.0f %% of the cell">%s cell%s jitter</span>`, 100*neQCFloorShare, neFmtInt(j), map[bool]string{true: "s"}[j != 1]))
	}
	if p > 0 {
		parts = append(parts, fmt.Sprintf(`<span title="same source tiles on both sides: the build changed, not the land">%s cell%s pipeline</span>`, neFmtInt(p), map[bool]string{true: "s"}[p != 1]))
	}
	if cv > 0 {
		parts = append(parts, fmt.Sprintf(`<span title="the two digests hold different cell sets: a truncated fetch or two observers' domains, not land">%s cell%s coverage</span>`, neFmtInt(cv), map[bool]string{true: "s"}[cv != 1]))
	}
	return `<div class="qc"><span class="chip qc">QC</span> held back <span class="mut">· </span>` + strings.Join(parts, `<span class="mut"> · </span>`) + `</div>`
}

// neContribChangeHTML — the change section of a day's declared-layer block. States:
// nothing comparable · compared, nothing differed · digests differed but no
// land use moved (register-only) · land use changed. The last is drawn as
// bars: the headline (area moved, status chip, chunk count, unusual tag),
// the rate against the usual rate when there is one, one stacked bar per
// status (confirmed in colour, candidate muted) of the area that changed
// group, split by from→to transition, the structure line, and the QC line.
func neContribChangeHTML(daily []neDayStat, i int) string {
	d := daily[i]
	if d.Chunks == 0 {
		return ""
	}
	sig := neChangeSignal(daily, i)
	qc := neChangeQCHTML(d.Day)
	switch {
	case sig.Compared == 0:
		return `<div class="dc none">no change possible — all first sight</div>`
	case d.Changed == 0:
		return fmt.Sprintf(`<div class="dc none">no change detected in %s compared</div>`, neFmtKm2(sig.Compared))
	case sig.Confirmed == nil && sig.Candidate == nil:
		if qc != "" {
			return fmt.Sprintf(`<div class="dc none">%s differed — nothing passed QC%s</div>`, neFmtChange(d.Changed), qc)
		}
		return fmt.Sprintf(`<div class="dc none">%s differed — cell deltas not derived yet (log pending)</div>`, neFmtChange(d.Changed))
	case sig.MovedM2 == 0 && (sig.Confirmed == nil || sig.Confirmed.DN == 0 && sig.Confirmed.DCover == 0) && (sig.Candidate == nil || sig.Candidate.DN == 0 && sig.Candidate.DCover == 0):
		return fmt.Sprintf(`<div class="dc none">%s differed — register rows only, no land use moved%s</div>`, neFmtChange(d.Changed), qc)
	}
	var b strings.Builder
	cls := "cand"
	if sig.Confirmed != nil {
		cls = "conf"
	}
	fmt.Fprintf(&b, `<div class="dc %s"><div class="dt"><strong>land use changed</strong> on %s <span class="mut" title="%s">· in %s chunks</span>`, cls, neFmtArea(sig.MovedM2), neFmtChange(d.Changed), neFmtInt(d.Changed))
	switch {
	case !sig.Unusual:
	case math.IsInf(sig.Ratio, 1):
		b.WriteString(` <span class="tag">first in window</span>`)
	case sig.Ratio >= 100:
		b.WriteString(` <span class="tag">≫ usual</span>`)
	default:
		fmt.Fprintf(&b, ` <span class="tag">×%.0f usual</span>`, sig.Ratio)
	}
	b.WriteString(`</div>`)
	if sig.Rate > 0 || sig.Usual > 0 {
		fmt.Fprintf(&b, `<div class="st">rate %s compared · usual %s</div>`, neFmtRate(sig.Rate), neFmtRate(sig.Usual))
	}
	if sig.Confirmed != nil {
		b.WriteString(neChangeStackHTML(sig.Confirmed, false))
	}
	if sig.Candidate != nil {
		b.WriteString(neChangeStackHTML(sig.Candidate, true))
	}
	b.WriteString(qc)
	b.WriteString(`</div>`)
	return b.String()
}

func neAbs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// neContribScript — progressive enhancement of the chart (source of truth is
// this const; `node --check` it after edits, docs/ne-change.md §6d):
//
//	· redraws the bars from the #ne-contrib-data blob (full history) by day /
//	  week / month — the switch sits inside the chart (top right), bars keep
//	  their slot share so a longer unit shows more, thinner columns;
//	· pans: ‹ › (half a window), horizontal wheel / shift+wheel, drag,
//	  ArrowLeft/Right past the edge; the window is padded to a minimum width
//	  (28 days · 26 weeks · 24 months) so the shape holds from day one;
//	· hover floats the bucket's card above its bar when it fits, else docks it
//	  below (always docked on touch/narrow screens); click/Enter pins a day
//	  (again or Esc releases); clicking a week/month whose card is in view
//	  opens its days (touch: second tap); the card's flagged days link down;
//	· cards: the server's pre-rendered day cards where they exist, otherwise
//	  synthesised from the blob (same classes, same ramp).
//
// Without script the server's 28-day window and its <title> tooltips remain.
const neContribScript = `<script>(function(){
var fig=document.querySelector('figure.contrib');if(!fig)return;
var svg=fig.querySelector('svg.contrib'),tip=fig.querySelector('.contrib-tip'),dyn=svg&&svg.querySelector('g.dyn'),el=document.getElementById('ne-contrib-data');
if(!svg||!tip||!dyn||!el)return;
var D;try{D=JSON.parse(el.textContent)}catch(e){return}
if(!D.days||!D.days.length)return;
var NS='http://www.w3.org/2000/svg',W=840,H=176,TOP=18,BOT=50,PAD=28,PW=W-2*PAD,PLOT=H-TOP-BOT,KM2=D.unit_km2,BANDS=D.bands,NB=BANDS.length;
var rows=D.days,cards={},hoverable=window.matchMedia('(hover:hover)').matches;
[].forEach.call(tip.querySelectorAll('.dd'),function(c){cards[c.dataset.day]=c});
var MON=['Jan','Feb','Mar','Apr','May','Jun','Jul','Aug','Sep','Oct','Nov','Dec'],WD=['Sun','Mon','Tue','Wed','Thu','Fri','Sat'];
function ymd(s){return new Date(Date.UTC(+s.slice(0,4),+s.slice(5,7)-1,+(s.slice(8,10)||1)))}
function iso(t){return t.toISOString().slice(0,10)}
function thin(n){return String(n).replace(/\B(?=(\d{3})+(?!\d))/g,'\u202f')}
function km2(c){var v=c*KM2;return v===0?'0 km²':v<10?v.toFixed(1)+' km²':thin(Math.round(v))+' km²'}
function km2c(cells){var v=cells*307/1e6;return v<10?v.toFixed(1)+' km²':thin(Math.round(v))+' km²'}
function area(m){return m<1e4?m+' m²':m<1e6?(m/1e4).toFixed(1)+' ha':(m/1e6).toFixed(2)+' km²'}
function pct(p){return p>0&&p<.5?'<1 %':Math.round(p)+' %'}
function esc(s){return String(s).replace(/[&<>"]/g,function(c){return{'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;'}[c]})}
// ── buckets: day · ISO week (keyed by its Monday) · month ─────────────────
function keyOf(day,u){if(u==='d')return day;if(u==='m')return day.slice(0,7);var t=ymd(day);t.setUTCDate(t.getUTCDate()-(t.getUTCDay()+6)%7);return iso(t)}
function blank(k,u){return{key:k,days:u==='d'?[k]:[],c:0,k:0,r:0,p:[0,0,0,0,0],flag:[],moved:0,obs:0,obsDays:0,active:0,conf:null,cand:null}}
function addTot(a,t){if(!t)return a;a=a||{cells:0,cover:0,n:0,tr:{}};a.cells+=t[0];a.cover+=t[1];a.n+=t[2];for(var k in t[3])a.tr[k]=(a.tr[k]||0)+t[3][k];return a}
function buckets(u){var out=[],by={};
 rows.forEach(function(r){var k=keyOf(r[0],u),b=by[k];if(!b){b=by[k]=blank(k,u);b.days=[];out.push(b)}
  b.days.push(r[0]);b.c+=r[1];b.k=Math.max(b.k,r[2]);b.r+=r[3];for(var i=0;i<NB;i++)b.p[i]+=r[4+i];if(r[9])b.flag.push(r[0]);b.moved+=r[10];if(r[11]){b.obs+=r[11];b.obsDays++}if(r[1])b.active++;b.conf=addTot(b.conf,r[12]);b.cand=addTot(b.cand,r[13])});
 var min=u==='d'?28:u==='w'?26:24;
 while(out.length<min){var t=ymd(out[0].key);if(u==='d')t.setUTCDate(t.getUTCDate()-1);else if(u==='w')t.setUTCDate(t.getUTCDate()-7);else t.setUTCMonth(t.getUTCMonth()-1);
  var k=u==='m'?iso(t).slice(0,7):iso(t);var b=blank(k,u);b.pad=true;out.unshift(b)}
 return out}
function span(b){var u=state.u;if(u==='d')return b.key;if(u==='m'){var t=ymd(b.key);return MON[t.getUTCMonth()]+' '+t.getUTCFullYear()}
 var a=ymd(b.key),z=new Date(a);z.setUTCDate(z.getUTCDate()+6);return iso(a)+' → '+iso(z).slice(5)}
function head(b){var u=state.u;if(u==='d')return WD[ymd(b.key).getUTCDay()];if(u==='m')return 'month';
 var t=ymd(b.key),d=new Date(Date.UTC(t.getUTCFullYear(),0,4));d.setUTCDate(d.getUTCDate()-(d.getUTCDay()+6)%7);var wk=1+Math.round((t-d)/6048e5);return 'week '+wk}
// ── state + drawing ────────────────────────────────────────────────────────
var state={u:'d',end:null},all=[],vis=[],groups={},gone={},order=[],N=28,cw=30,bw=16.8,SLIDE=360;
// the plot is clipped so columns can scroll in and out past its edges
var defs=svg.querySelector('defs'),cp=mk('clipPath','',defs);cp.setAttribute('id','ne-cclip');attrs(mk('rect','',cp),{x:PAD-1,y:-40,width:PW+2,height:H+80});dyn.setAttribute('clip-path','url(#ne-cclip)');
function mk(tag,cls,parent){var e=document.createElementNS(NS,tag);if(cls)e.setAttribute('class',cls);(parent||dyn).appendChild(e);return e}
function attrs(e,a){for(var k in a)e.setAttribute(k,a[k])}
function unitWord(){return{d:'day',w:'week',m:'month'}[state.u]}
function winN(){return state.u==='d'?28:state.u==='w'?26:24}
function newGroup(b,x){var g=mk('g','day');g.setAttribute('tabindex','0');g.setAttribute('role','button');
 g.hit=mk('rect','hit',g);g.mark=mk('rect','mark',g);g.zero=mk('rect','zero',g);g.segs=[];g.hat=[];
 for(var i=NB-1;i>=0;i--){g.segs[i]=mk('rect','seg p'+i,g);if(i>=3){g.hat[i]=mk('rect','hat b'+i,g);g.hat[i].setAttribute('fill','url(#ne-p'+i+')')}}
 g.cap=mk('rect','cap',g);g.chev=mk('path','chev',g);g.chev.setAttribute('d','M0 0l3.5 -4.5h-7z');
 // grow from the axis so a new column animates into place
 var yy=H-BOT;[g.hit].forEach(function(r){attrs(r,{x:x,y:TOP,width:cw,height:PLOT})});
 attrs(g.mark,{x:x,y:yy+1,width:bw,height:2.5});attrs(g.zero,{x:x,y:yy-1,width:bw,height:0});
 for(i=0;i<NB;i++){attrs(g.segs[i],{x:x,y:yy,width:bw,height:0});if(g.hat[i])attrs(g.hat[i],{x:x,y:yy,width:bw,height:0})}
 attrs(g.cap,{x:x,y:yy,width:bw,height:0});g.chev.style.transform='translate('+(x+cw/2)+'px,'+(yy+8)+'px)';
 g.addEventListener('mouseenter',function(){if(!drag.moved)show(g.key)});
 g.addEventListener('focus',function(){show(g.key)});
 g.addEventListener('blur',function(){if(!pinned)hide()});
 g.addEventListener('click',function(e){e.preventDefault();if(drag.moved)return;click(g)});
 g.addEventListener('keydown',function(e){var k=e.key,i=order.indexOf(g.key);
  if(k==='Enter'||k===' '){e.preventDefault();click(g)}
  else if(k==='ArrowLeft'){e.preventDefault();if(i>0){groups[order[i-1]].focus();if(pinned)pin(order[i-1])}else if(pan(-1))groups[order[0]].focus()}
  else if(k==='ArrowRight'){e.preventDefault();if(i<order.length-1){groups[order[i+1]].focus();if(pinned)pin(order[i+1])}else if(pan(1))groups[order[order.length-1]].focus()}
  else if(k==='Escape'){e.preventDefault();pin(null)}});
 return g}
// setX — shift a column horizontally (its heights stay): the scroll of a leaving column
function setX(g,x){var bx=x+(cw-bw)/2;attrs(g.hit,{x:x});attrs(g.mark,{x:bx});attrs(g.zero,{x:bx});
 for(var i=0;i<NB;i++){attrs(g.segs[i],{x:bx});if(g.hat[i])attrs(g.hat[i],{x:bx})}attrs(g.cap,{x:bx});g.chev.style.transform='translate('+(x+cw/2)+'px,'+(H-BOT+8)+'px)'}
// leave — slide an element out by dx and drop it once the transition is over (a pan
// back in time revives a column from gone instead of growing a new one)
function leave(e,dx,key){if(e.leaveT)clearTimeout(e.leaveT);e.leaveT=setTimeout(function(){if(e.parentNode)e.parentNode.removeChild(e);if(key)delete gone[key]},SLIDE+40);
 if(key){gone[key]=e;setX(e,PAD+(e.idx-dx)*cw)}else e.style.transform='translate('+(-dx*cw)+'px,0)'}
// render(k): k = columns panned (+ later, − earlier); columns and labels enter from
// the side they come from and leave towards the other, like a strip scrolling under the plot
// legend: only the pass bands present in the window, re-laid out from the right as it pans / re-buckets; the flag key only when a visible bin is flagged. Hover or focus an item = isolate its band in the bars; tap / Enter pins it (again, Escape or a band that left the window releases).
var lgK=[].slice.call(svg.querySelectorAll('.lg .lk')),lgPin=-1;
function lgIso(i){if(i<0)svg.removeAttribute('data-hb');else svg.setAttribute('data-hb',i);lgK.forEach(function(e){e.classList.toggle('pin',+e.dataset.b===lgPin)})}
lgK.forEach(function(e){var i=+e.dataset.b;e.setAttribute('tabindex','0');e.setAttribute('role','button');
 e.addEventListener('pointerenter',function(ev){if(ev.pointerType!=='touch')lgIso(i)});e.addEventListener('pointerleave',function(){lgIso(lgPin)});
 e.addEventListener('focus',function(){lgIso(i)});e.addEventListener('blur',function(){lgIso(lgPin)});
 e.addEventListener('pointerdown',function(ev){ev.stopPropagation()});
 e.addEventListener('click',function(ev){ev.stopPropagation();lgPin=lgPin===i?-1:i;lgIso(lgPin)});
 e.addEventListener('keydown',function(ev){if(ev.key==='Enter'||ev.key===' '){ev.preventDefault();lgPin=lgPin===i?-1:i;lgIso(lgPin)}else if(ev.key==='Escape'){lgPin=-1;lgIso(-1)}})});
function legend(have,anyF){var x=W-4,n=0,by={};lgK.forEach(function(e){by[e.dataset.b]=e});
 for(var i=NB-1;i>=0;i--){var e=by[i];if(!e)continue;var on=!!have[i];e.classList.toggle('off',!on);e.setAttribute('aria-hidden',on?'false':'true');e.setAttribute('tabindex',on?'0':'-1');if(on){x-=+e.dataset.w;e.style.transform='translate('+x.toFixed(1)+'px,'+(H-11)+'px)';x-=12;n++}}
 if(lgPin>=0&&!have[lgPin]){lgPin=-1;lgIso(-1)}
 var c=svg.querySelector('.lg .lcap');if(c){c.style.transform='translate('+x.toFixed(1)+'px,0)';c.classList.toggle('off',!n)}
 var f=svg.querySelector('.lg .lf');if(f)f.classList.toggle('off',!anyF)}
function render(k){k=k||0;
 all=buckets(state.u);N=winN();
 if(state.end==null||state.end>all.length-1)state.end=all.length-1;if(state.end<N-1)state.end=N-1;
 vis=all.slice(state.end-N+1,state.end+1);cw=PW/N;bw=cw*(state.u==='d'?.56:state.u==='w'?.46:.38);
 var maxC=1;vis.forEach(function(b){if(b.c>maxC)maxC=b.c});var y=function(c){return PLOT*c/maxC};
 // static per window: y guide, labels (slide out with the columns when panning)
 [].forEach.call(dyn.querySelectorAll('.win'),function(e){if(k&&e.classList.contains('sl'))leave(e,k);else dyn.removeChild(e)});
 var keep={},fresh=[],pass=0;
 vis.forEach(function(b,i){var key=state.u+':'+b.key,x=PAD+i*cw,bx=x+(cw-bw)/2,g=groups[key];keep[key]=1;
  if(!g){g=gone[key];if(g){clearTimeout(g.leaveT);g.leaveT=0;delete gone[key];groups[key]=g}
   else{g=groups[key]=newGroup(b,bx);g.key=key;if(k){fresh.push([g,b,i,PAD+(i+k)*cw])}else void g.getBoundingClientRect()}}
  g.idx=i;
  g.bucket=b;g.classList.toggle('flag',b.flag.length>0);g.classList.toggle('pad',!!b.pad);
  g.setAttribute('aria-label',label(b));
  attrs(g.hit,{x:x,width:cw});attrs(g.mark,{x:bx,width:bw});
  var yy=H-BOT,thin=b.c>0&&y(b.c)<1.5;attrs(g.zero,{x:bx,width:bw,height:b.c===0?1:0});
  var best=0;for(var k=1;k<NB;k++)if(b.p[k]>b.p[best])best=k;
  for(k=NB-1;k>=0;k--){var h=thin?(k===best?1.5:0):y(b.p[k]);if(b.c===0)h=0;yy-=h;attrs(g.segs[k],{x:bx,y:yy,width:bw,height:h});if(g.hat[k])attrs(g.hat[k],{x:bx,y:yy,width:bw,height:h>=3?h:0})}
  var on=b.flag.length>0,capY=H-BOT-Math.max(y(b.c),1.5);attrs(g.cap,{x:bx,y:on?capY:H-BOT,width:bw,height:on?2.5:0});
  g.chev.style.transform='translate('+(x+cw/2)+'px,'+(H-BOT+8)+'px)';g.chev.style.opacity=on?1:0;
  if(b.c===maxC&&b.c>0){var t=mk('text','lbl val win sl'),cx=x+cw/2,right=cx>W-130;attrs(t,{x:right?Math.min(bx-4,W-136):cx,y:H-BOT-y(b.c)-4,'text-anchor':right?'end':'middle'});t.textContent=km2(b.c)}
  var xl=xlabel(b,i);if(xl){var ln=mk('line','tick win sl');attrs(ln,{x1:x+cw/2,y1:H-BOT,x2:x+cw/2,y2:H-BOT+4});var tx=mk('text','lbl win sl');attrs(tx,{x:x+cw/2,y:H-BOT+17,'text-anchor':i===N-1?'end':i===0?'start':'middle'});tx.textContent=xl}
 });
 var have=[],anyF=false;vis.forEach(function(b){for(var i=0;i<NB;i++)if(b.p[i]&&y(b.p[i])>=1)have[i]=1;if(b.flag.length)anyF=true});legend(have,anyF);
 order=vis.map(function(b){return state.u+':'+b.key});
 // entering columns and labels start one pan away and slide into place
 if(k){var slin=[].filter.call(dyn.querySelectorAll('.win.sl'),function(e){return !e.leaveT});
  slin.forEach(function(e){e.style.transform='translate('+(k*cw)+'px,0)'});fresh.forEach(function(f){setX(f[0],f[3])});
  void dyn.getBoundingClientRect();
  slin.forEach(function(e){e.style.transform=''});fresh.forEach(function(f){setX(f[0],PAD+f[2]*cw)})}
 // columns that left the window scroll out (and are dropped after the slide)
 for(var key in groups)if(!keep[key]){var g=groups[key];delete groups[key];if(k)leave(g,k,key);else if(g.parentNode)g.parentNode.removeChild(g)}
 // keep DOM order = time order (focus walk)
 order.forEach(function(k){dyn.appendChild(groups[k])});
 var gl=mk('line','grid win');attrs(gl,{x1:PAD,y1:TOP,x2:W-PAD,y2:TOP});dyn.insertBefore(gl,dyn.firstChild);
 svg.querySelector('.ctl .yv').textContent=km2(maxC);
 // controls
 [].forEach.call(svg.querySelectorAll('.ctl .u'),function(t){t.classList.toggle('on',t.dataset.u===state.u)});
 svg.querySelector('.ctl .prev').classList.toggle('off',state.end<=N-1);
 svg.querySelector('.ctl .next').classList.toggle('off',state.end>=all.length-1);
 if(pinned&&!groups[pinned])pinned=null;if(shown&&!groups[shown]){tip.hidden=true;shown=null}
 if(pinned)pin(pinned)}
function xlabel(b,i){var u=state.u,t=ymd(b.key);
 if(u==='d'){var wd=(t.getUTCDay()+6)%7;return wd===0||(i===N-1&&wd>=3)?b.key.slice(5):''}
 if(u==='w'){if(t.getUTCDate()<=7||i===0)return MON[t.getUTCMonth()]+(t.getUTCMonth()===0||i===0?' '+t.getUTCFullYear():'');return ''}
 return MON[t.getUTCMonth()]+(t.getUTCMonth()===0||i===0?' '+t.getUTCFullYear():'')}
function label(b){if(b.c===0)return span(b)+' · no report';var s=span(b)+' · '+km2(b.c)+' in '+thin(b.k)+' KG · '+b.r+' reports';
 if(b.flag.length)s+=' · unusual land-use change'+(state.u==='d'?'':' on '+b.flag.length+(b.flag.length===1?' day':' days'));return s}
// ── cards: pre-rendered for recent days, synthesised for the rest ──────────
function glab(k){var g=D.groups[k];return g?g[0]:k}
function gtit(k){var g=D.groups[k];return g?g[1]:''}
function trLab(k){var i=k.indexOf('>');return i<0?(k==='other'?'other transitions':glab(k)):glab(k.slice(0,i))+' → '+glab(k.slice(i+1))}
function trTit(k){var i=k.indexOf('>');return i<0?(k==='other'?'all smaller transitions together':gtit(k)):'from '+gtit(k.slice(0,i))+' · to '+gtit(k.slice(i+1))}
function stack(t,cand){var tr=[],total=0;for(var k in t.tr){tr.push([k,t.tr[k]]);total+=t.tr[k]}
 tr.sort(function(a,b){return b[1]-a[1]||(a[0]<b[0]?-1:1)});
 if(tr.length>5){var o=0;tr.slice(5).forEach(function(x){o+=x[1]});tr=tr.slice(0,5);tr.push(['other',o])}
 var h='<div class="stk'+(cand?' c':'')+'"><div class="sh">'+(cand?'<span class="chip cand" title="one sighting so far — awaiting a second sighting before it counts">candidate · 1 sighting</span>':'<span class="chip conf" title="the same delta sighted twice">confirmed ✓ 2 sightings</span>')+' <span class="mut">· '+thin(t.cells)+' cell'+(t.cells===1?'':'s')+'</span>';
 if(total>0)h+=' · <strong>'+area(total)+'</strong> <span class="mut" title="area whose declared land use moved from one group to another">changed declared use</span>';
 h+='</div>';
 if(total>0){h+='<div class="sb">';tr.forEach(function(x,i){h+='<i class="s'+i+'" style="width:'+(100*x[1]/total).toFixed(1)+'%" title="'+esc(trLab(x[0])+' '+area(x[1]))+'"></i>'});
  h+='</div><div class="sl">';tr.forEach(function(x,i){h+=(i?'<span class="mut"> · </span>':'')+'<span class="band" title="'+esc(trTit(x[0]))+'"><i class="sw s'+i+'"></i>'+esc(trLab(x[0]))+' <span class="mut">'+area(x[1])+'</span></span>'});h+='</div>'}
 if(t.cover||t.n){var parts=[];if(t.n>0)parts.push('<strong>+'+t.n+'</strong> new');else if(t.n<0)parts.push('<strong>'+t.n+'</strong> removed');
  if(t.cover)parts.push('roof '+(t.cover>0?'+':'−')+area(Math.abs(t.cover)));h+='<div class="ss"><span class="mut" title="'+esc(D.outline_title||'')+'">building outlines</span> '+parts.join(' · ')+'</div>'}
 return h+'</div>'}
var syn={};
function card(g){var b=g.bucket,u=state.u;if(u==='d'&&cards[b.key])return cards[b.key];var k=u+':'+b.key;if(syn[k])return syn[k];
 var d=document.createElement('div');d.className='dd syn';d.hidden=true;var h='';
 h+='<div class="dh"><span class="wd">'+esc(head(b))+'</span> <strong>'+esc(span(b))+'</strong>';
 if(b.c===0&&b.obs===0){d.innerHTML=h+' <span class="mut">· no report</span></div>';tip.appendChild(d);return syn[k]=d}
 if(u!=='d')h+=' <span class="rk">'+b.active+' of '+b.days.length+' days reporting</span>';
 h+='</div><div class="sec dec"><div class="lab"><i class="src"></i>declared <span class="mut">· survey land use · BEV tiles via bevdirect</span></div>';
 if(b.c===0)h+='<div class="kv mut">no digest</div>';
 else{h+='<div class="kv"><strong>'+km2(b.c)+'</strong> digested <span class="mut">· up to '+thin(b.k)+' KG a day · '+thin(b.r)+' report'+(b.r===1?'':'s')+'</span></div><div class="pb">';
  for(var i=0;i<NB;i++)if(b.p[i])h+='<svg style="width:'+(100*b.p[i]/b.c).toFixed(1)+'%" aria-hidden="true"><rect width="100%" height="100%" class="p'+i+'"/>'+(i>=3?'<rect width="100%" height="100%" fill="url(#ne-p'+i+')"/>':'')+'</svg>';
  h+='</div><div class="pl">';var f=true;
  for(i=0;i<NB;i++)if(b.p[i]){h+=(f?'':'<span class="mut"> · </span>')+'<span class="band" title="'+km2(b.p[i])+'"><svg class="sw" viewBox="0 0 10 10" aria-hidden="true"><rect width="10" height="10" class="p'+i+'"/>'+(i>=3?'<rect width="10" height="10" fill="url(#ne-p'+i+')"/>':'')+'</svg>'+esc(BANDS[i])+' <span class="mut">'+pct(100*b.p[i]/b.c)+'</span></span>';f=false}
  h+='</div>';var re=b.c-b.p[0];
  h+=re>0?'<div class="cmp">seen before <strong>'+km2(re)+'</strong> <span class="mut">('+Math.round(100*re/b.c)+' %) → comparable for change</span></div>':'<div class="cmp mut">all first sight — nothing comparable yet</div>';
  if(b.moved>0){h+='<div class="dc '+(b.conf?'conf':'cand')+'"><div class="dt"><strong>land use changed</strong> on '+area(b.moved);
   if(b.flag.length)h+=' <span class="tag">unusual</span>';h+='</div>';
   if(u!=='d')h+='<div class="st">'+(b.flag.length?'stands out on '+b.flag.map(function(x){return'<a href="#" class="open" data-day="'+x+'">'+x.slice(5)+'</a>'}).join(', '):'no day stands out')+'</div>';
   if(b.conf)h+=stack(b.conf,false);if(b.cand)h+=stack(b.cand,true);h+='</div>'}
  else if(re>0)h+='<div class="dc none">no change detected in '+km2(re)+' compared</div>';
  h+='</div>'}
 h+='<div class="sec obs"><div class="lab"><i class="src"></i>observed <span class="mut">· satellite &amp; LiDAR · '+esc(D.obs_name||'peer')+'</span></div>';
 h+=b.obs?'<div class="kv"><strong>'+km2c(b.obs)+'</strong> observed layer posted'+(u!=='d'?' <span class="mut">· on '+b.obsDays+' day'+(b.obsDays===1?'':'s')+'</span>':'')+'</div>':'<div class="kv mut">no observed layer posted</div>';
 h+='</div>';if(u!=='d')h+='<div class="ds mut">'+(hoverable?'click':'tap again')+' to open the days</div>';
 d.innerHTML=h;tip.appendChild(d);
 [].forEach.call(d.querySelectorAll('a.open'),function(a){a.addEventListener('click',function(e){e.preventDefault();e.stopPropagation();drill(a.dataset.day,a.dataset.day)})});
 return syn[k]=d}
// ── tip placement (unchanged behaviour) ──────────────────────────────────
var pinned=null,shown=null,hideT=0,cur=null;
function place(g){tip.classList.remove('dock');if(getComputedStyle(tip).position!=='absolute'){tip.style.transform='';return}
 var fr=fig.getBoundingClientRect(),hit=g.hit.getBoundingClientRect(),top=hit.bottom;
 [].forEach.call(g.querySelectorAll('rect'),function(r){if(r===g.hit||r===g.mark||+r.getAttribute('height')===0)return;var b=r.getBoundingClientRect();if(b.top<top)top=b.top});
 var w=tip.offsetWidth,h=tip.offsetHeight,x=hit.left+hit.width/2-fr.left-w/2,y=top-fr.top-h-8;
 if(y<0){tip.classList.add('dock');tip.style.transform='';return}
 x=Math.max(0,Math.min(x,fr.width-w));tip.style.transform='translate('+Math.round(x)+'px,'+Math.round(y)+'px)'}
function show(key){clearTimeout(hideT);var g=groups[key];if(!g)return;
 if(cur)cur.hidden=true;cur=card(g);cur.hidden=false;shown=key;
 var fresh=tip.hidden;tip.hidden=false;if(fresh)tip.classList.remove('on');place(g);
 if(fresh){tip.style.transition='none';void tip.offsetWidth;tip.style.transition=''}
 tip.classList.add('on');svg.classList.add('focus');order.forEach(function(k){groups[k].classList.toggle('hov',k===key)})}
function hide(){if(pinned){show(pinned);return}order.forEach(function(k){groups[k].classList.remove('hov')});tip.classList.remove('on');svg.classList.remove('focus');
 hideT=setTimeout(function(){tip.hidden=true;shown=null},180)}
function pin(key){pinned=key;order.forEach(function(k){var on=k===key;groups[k].classList.toggle('sel',on);groups[k].setAttribute('aria-pressed',on?'true':'false')});if(key)show(key);else hide()}
function click(g){var key=g.key;
 if(state.u==='d'){pin(pinned===key?null:key);g.focus({preventScroll:true});return}
 // aggregate bar: open its days once the card is in view (hover users at once, touch users on the second tap)
 if(pinned===key||(hoverable&&shown===key)){var b=g.bucket;drill(b.days.length?b.days[b.days.length-1]:b.key,null,b.days.length);return}
 pin(key);g.focus({preventScroll:true})}
function drill(lastDay,pinDay,n){state.u='d';pinned=null;var days=buckets('d'),i=-1;days.forEach(function(b,j){if(b.key===lastDay)i=j});
 state.end=i<0?null:Math.min(days.length-1,i+Math.floor((28-(n||1))/2));render();
 if(pinDay&&groups['d:'+pinDay]){pin('d:'+pinDay);groups['d:'+pinDay].focus({preventScroll:true})}}
function pan(k){var e=Math.max(N-1,Math.min(all.length-1,state.end+k));if(e===state.end)return false;k=e-state.end;state.end=e;render(k);return true}
// ── controls: unit switch, arrows, wheel, drag ────────────────────────────
svg.classList.add('js');svg.querySelector('.ctl').removeAttribute('aria-hidden');
[].forEach.call(svg.querySelectorAll('.ctl .u'),function(t){t.setAttribute('role','button');t.setAttribute('tabindex','0');t.setAttribute('aria-label','per '+{d:'day',w:'week',m:'month'}[t.dataset.u]);
 var go=function(){if(state.u===t.dataset.u)return;state.u=t.dataset.u;state.end=null;pinned=null;tip.hidden=true;shown=null;render()};
 t.addEventListener('click',go);t.addEventListener('keydown',function(e){if(e.key==='Enter'||e.key===' '){e.preventDefault();go()}})});
[['prev',-1],['next',1]].forEach(function(p){var t=svg.querySelector('.ctl .'+p[0]);t.setAttribute('role','button');t.setAttribute('tabindex','0');t.setAttribute('aria-label',p[0]==='prev'?'earlier':'later');
 var go=function(){pan(p[1]*Math.max(1,Math.floor(N/2)))};
 t.addEventListener('click',go);t.addEventListener('keydown',function(e){if(e.key==='Enter'||e.key===' '){e.preventDefault();go()}})});
var acc=0;
svg.addEventListener('wheel',function(e){var dx=Math.abs(e.deltaX)>Math.abs(e.deltaY)?e.deltaX:(e.shiftKey?e.deltaY:0);if(!dx)return;
 var canL=state.end>N-1,canR=state.end<all.length-1;if((dx<0&&!canL)||(dx>0&&!canR))return;e.preventDefault();
 acc+=dx;var px=cw*svg.getBoundingClientRect().width/W,k=Math.trunc(acc/px);if(k){acc-=k*px;pan(k)}},{passive:false});
var drag={x:0,moved:false,on:false,start:0};
svg.addEventListener('pointerdown',function(e){if(e.button!==0||e.target.closest('.ctl'))return;drag.on=true;drag.moved=false;drag.x=e.clientX;drag.y=e.clientY;drag.start=state.end;drag.id=e.pointerId});
svg.addEventListener('pointermove',function(e){if(!drag.on)return;var dx=e.clientX-drag.x,dy=e.clientY-drag.y;if(!drag.moved&&(Math.abs(dx)<6||Math.abs(dx)<Math.abs(dy)))return;
 if(!drag.moved){drag.moved=true;svg.classList.add('drag');try{svg.setPointerCapture(drag.id)}catch(x){}}
 var px=cw*svg.getBoundingClientRect().width/W,e2=Math.max(N-1,Math.min(all.length-1,drag.start-Math.round(dx/px)));if(e2!==state.end){var dk=e2-state.end;state.end=e2;render(dk)}});
function dragEnd(){if(!drag.on)return;drag.on=false;svg.classList.remove('drag');if(drag.moved)setTimeout(function(){drag.moved=false},0)}
svg.addEventListener('pointerup',dragEnd);svg.addEventListener('pointercancel',dragEnd);
svg.addEventListener('mouseleave',hide);svg.addEventListener('touchstart',function(){},{passive:true});
document.addEventListener('keydown',function(e){if(e.key==='Escape'&&pinned)pin(null)});
document.addEventListener('click',function(e){if(pinned&&!fig.contains(e.target))pin(null)});
window.addEventListener('resize',function(){if(shown&&groups[shown])place(groups[shown])});
// first draw replaces the server's 28-day window with the same picture
while(dyn.firstChild)dyn.removeChild(dyn.firstChild);
render();
})();</script>`

// neCoverageObsText — the observed-layer clause of the coverage line (see peer_ne_ready.go).
func neCoverageObsText(c map[string]interface{}) string { return peerText(neCoverageObsText0(c)) }

func neCoverageObsText0(c map[string]interface{}) string {
	// Observed layer wording: the number a reader can rely on is what the peer
	// SERVES (its ne_ready), not what it has posted here. Pending = poll later.
	obs, _ := c["obs_posted"].(int)
	obsTxt := fmt.Sprintf("%s with an observed layer posted by {OBS_NAME} (publication state there not verified yet)", neFmtInt(obs))
	if peerNEPending() {
		obsTxt = fmt.Sprintf("%s with an observed layer posted by {OBS_NAME} (what is live there is being checked)", neFmtInt(obs))
	}
	if ok, _ := c["obs_peer_verified"].(bool); ok {
		served, _ := c["obs_served"].(int)
		pending, _ := c["obs_pending"].(int)
		peerAsOf, _ := c["obs_peer_as_of"].(string)
		obsTxt = fmt.Sprintf("%s with an observed layer live at {OBS_NAME}", neFmtInt(served))
		if pending > 0 {
			obsTxt += fmt.Sprintf(" (%s more already shared with us, awaiting publication there — poll, not a gap)", neFmtInt(pending))
		}
		obsTxt += fmt.Sprintf(" [peer state %s]", peerAsOf)
	}
	return obsTxt
}
