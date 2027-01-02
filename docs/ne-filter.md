# Glyph filter — AND/OR groups over cells at LOD 0/1

Status: **live**. Code map: `docs/ne-glyph.md` Files row *FILTER* + JS map *Filter*; caching:
`docs/payload-caching-contract.md` §Filter index; client-facing: `llm.txt` (`/api/v1/ne/filter`, `/filter/fields`,
`/glyph/fidx`). What shipped differs from the design below in three places — (1) the veil is a **server tile**
(`v=flt`, §8 step 3b, since 2026-11-03) on the glyph's LOD-0/1/2 grid like every other layer; the Worker still
holds the bins the page needs cell-exact (tree points, the card/peek `at`); before that the Worker painted one PNG
per view tile; (2) chips are the AND groups themselves — click a chip to edit it in the input, there is no popover; typed
input gets suggestions (presets → words → fields → members), member *labels* are accepted on input
(`chg=confirmed`, `sub=vineyard`) and canonicalised to ids; (3) `k>=n` is capped at 4 096, groups at 64, the
string at 2 048 chars; nothing is an error — unparsable terms land in `ignored[]` and stay in the input with a hint.
Tests: `ne_filter_test.go` (parse/canonical/words table, bounds quantisation, evaluator vs brute-force reference,
cluster filter, NFX1 round trip + corruption, affine/quadratic fit, **JS parity** — the Worker's parser,
canonical form, words and masks must equal Go's over 50 expressions on a synthetic bin, run through `node`
with `testdata/ne_filter_harness.js` — endpoints incl. 304/immutable/413/404, public surface + protocol
names) and `TestNEPublicWordBan` over the five files.

Changes (mobile / full screen pass): (4) the veil also paints at **LOD 2 while the view spans ≤ 36
bins** (`fltLOD()`, `FLT_BINS`) — a phone at `z=100` sits just under `HI_LOD0` yet shows every cell; at LOD 2 a
tile lists only the bins the view touches (a 0.1° tile holds 16 × 0.4 MB), the Worker updates a tile's bin list on
`want`. (5) The painter **rasterises in JS** (`fillHex` scanline per hexagon + a DDA hairline into one `ImageData`,
then `putImageData` → PNG): canvas `moveTo/lineTo` per vertex took 19 s for a 16-bin tile under software
rasterisation (300 k path ops), the JS fill takes ~150 ms. The PNG and its `<image>` are grown by `FLT_R`=0.2 units
so sheets of neighbouring tiles overlap (no dotted seam). (6) The card row re-asks the Worker while bins are
loading and `fltCardFix()` re-renders once they land; suggestion headers sit above the items they head; on a phone
the row is 14 px like the find list, the input 16 px (no iOS zoom), the list spans the row and opens upward when
the row is in the lower half; `fltAdd` drops the keyboard on coarse pointers. (7) `neFidxVer`=2: bins built before
e8d7338 lacked the log-only res-9 chunks and their state hash had not moved.

(8) **Overview preview** (`ne_glyph_fnat.go`, `fv*` in `ne_glyph_filt.go`): below full resolution the filter
is no longer dead. `GET /api/v1/ne/glyph/fnat?f=<expr>` folds the `d` / `o` / `chg` terms (the only ones the
national res-7 table `ne_mvt_nat.go` holds) and answers, per hexagon of the glyph frame, the share of its
res-12 cells that match (`share[]` 0..254, 255 = no digest, plus `n[]` digested cells) — within an OR group the
member counts add, across AND groups the share is the minimum (an upper bound, `exact=false`); an OR group
with an unfoldable member is skipped whole; `k>=` is skipped; `skipped[]` names the terms that apply at full
resolution only. The page veils the res-7 dots and hex faces by share (8 opacity buckets, `.62` max), the
readout reads "m of n cells · ha · Austria | k hexagons in view · overview · <terms> at full resolution",
the res-7 card gets a "filter n % of the cells" row, and the funnel button dims when nothing folds (e.g. a
bare `sl>=15`). Cached in `neGlyphTileLRU` under table state + canonical form, `max-age` 1 h, 503 without the
table. Test `TestNEFnatEval`. Debug: `?dbgveil` + `window.__fv(lon,lat)` (`docs/ne-glyph.md` §Agent toolkit).

(10) **Every match shows at every zoom** (2026-11-04): the veil tile carries `hl=` = screen px per tile px
the client downscales it by (`fltHL(lod)` = `LOD px × 10 / (W/vb.w)`, integer 1..16, in the tile key so a
step refetches the LOD's tiles). The server grows every matching hole to one screen pixel at least
(`neFltMinR` = hl/2 tile px, chamfer distance transform `neFltGrow`, O(pixels)) and rings it with one tile
pixel of the accent hairline. Nothing is toggled and nothing inflates: a cell narrower than a pixel becomes
that pixel, never more; adjacent cells merge as the screen would merge them; the ring is a crisp 1 px at
hl=1 and an eighth of a pixel (a faint tint after the downscale) at hl=8, so style and growth fade
continuously with the zoom — the sparse `ht=40..50` and the dense `ht=35..45` read the same way.

(12) **Cold view: progress + block-first builds** (2026-11-04): a desktop view at z≈9 asks ~440 bins
(≈ 30 peer blocks); the pool builds ~0.7 s a bin, 3 at a time, so the first open of a region is minutes,
not seconds. Two fixes. The status note (`tN`, the same one that counts tiles) now reads `filter · indexing
310 of 440 bins …` while any veil tile reports `pend>0` (`fltProg()`, summed from `X-NE-Tile bins=/pend=`
over the tiles in view; `hiStatus` keeps the note up until the last bin lands) — before, only the funnel
pulsed. And the pool worker prefers a queued bin whose peer block is already parsed over the newest
stamp (`neFidxSrtmBlk.has`), consuming a block whole before the next fetch; with newest-first over a
16-block cache a 72-block session fetched 210 blocks (600 MB from the peer). The block cache grew to
48 blocks. What remains is the build itself (~0.7 s/bin on two cores): a region is slow once, then disk.
Later the same day the note was cut to what is left — `filter · indexing · 130 bins left …`, then
`filter · 7 tiles left …` when every bin is in but a tile has not landed (`1188 of 1188 bins +7 tiles`
said nothing); those 7 were 429s from the API bucket that nothing re-asked — see ne-glyph.md
*Nothing failed is cached for good* (`hiRetry`, the glyph's own tile bucket).

(9) **The veil in QGIS and in the row** (2026-11-03): `f=` on `/ne/mvt/{z}/{x}/{y}.pbf`, `mvt.json`
and `/ne/pmtiles` (or the `;f=` of a `share=`) renders only matching cells (res 12) / hexagons with ≥ 1
match (aggregates over the matching cells, `n_all`, `match_pct`; res 7–9 from the sample, `approx`) —
`neMVTRenderFromBlobs` takes the bin mask (`bin.eval`, so `k>=` applies), `neMVTRenderSample` the
`neFiltMatcher` over the sample rows near the tile; cache keys carry the canonical form (+ sample state).
`/ne/stats/unit?f=` now asks both peers with the matching **cell list** (`POST … NEI1`,
`docs/stats-envelope.md` §6, `neStatsPeerFetchCells`; `scale=49` on sampled units) so `srtm.*`/`sub.*`
columns are filtered like ours; the export menu puts `;f=` on the tile URL and the archive link
(`xF()`). Tests `TestNEMVTFilter`, `TestNESampFnat` (sample tiles).

(13) **and / or switch** (2026-11-11): the row shows one chip per *term*; the word before a chip (and
before the input, for the next condition) is the switch — plain text with a dotted underline and the export
menu's chevron, opening a two-line menu (`fltJMenu`: and · both must hold / or · either is enough). The grammar
is unchanged (`,` = and, `|` = or, or binds tighter: `a,b|c` = a and (b or c)), so every older link reads as
before; no bracket is drawn around an or-run, and / or read in the same ink. `fltTermsOf` flattens the Worker's
`groups[].terms[]`, `fltJoin` writes them back; removing the head of an or-run hands its *and* to the next
term. Typing `or …` / `and …` flips the switch; `o` / `a` on a focused chip too. Order: `flt.f` stays the
canonical form (terms sorted inside a group — tile and cache keys), `flt.disp` keeps the reader's order for
the chips, the link (`;f=`) and the held filter; the `k>=` chip keeps a fixed *and* and stays last.

(14) **edit in place** (2026-11-13): a tap on a chip no longer copies its text into the add-input at the
end of the row (it read as "… and <a second condition>", and a 6 em input cut the value off on a phone).
`fltEdit` moves the input row `.gf-add` INTO the chip list where the chip was (`.gf-add.ed`: the chip's pill,
focus ring, tick `.gf-ok`); `fltChips` rebuilds the siblings around it so focus and the phone keyboard
survive a Worker answer. The joiner inside the pill is the chip's own (applied with the edit); the
add-input and its joiner do not exist meanwhile. The value part is preselected (`ht>=|20|`). Enter / tick /
a press outside = apply when changed (`fltEdDone`), Esc = as it was, a tap on another chip = apply and
edit that one. `fltInW`: the edit input is as wide as its text; the add-input's row item grows with what
is typed and wraps to its own line.

Original design (kept as the rationale):

Status at design time: **design, nothing built.** Scope: one filter component on the landing glyph that veils every
res-12 cell *not* matching a boolean expression over object height · slope · aspect · elevation ·
subsidy type · Natura 2000 site · protected area · declared/observed use, plus three derived terms
(contiguity · heterogeneity · edge). Budget: **a chip change repaints in < 100 ms on a 2019 laptop**,
< 250 ms on a phone; the first open of a region may take longer and shows the loading indicator.
Reads first: `docs/ne-glyph.md` (view model, §Area selection, §Paint budget), `docs/invekos-subsidy-layer.md`
(peer bin contract we copy), `docs/ne-public-api.md` §12 (what the obs row carries).

## 0. The one decision

**Data to the client once, predicate + veil on the client, in a Worker.** No server round trip per chip.

- A server tile per filter expression would need `tiles × expressions` cache keys, a 30–60 ms render each
  on a 2-core box, and 12–20 fetches per toggle — never < 100 ms cold, and the subsidy tiles already
  showed what a peer-dependent render chain costs.
- Instead the server serves, per **0.025° bin** (= LOD-0 tile = the subsidy peer' aligned bin), one
  immutable **filter index** (`fidx`, §3): every res-12 cell of the bin with ~14 quantised bytes.
  The client holds the bins in view in typed arrays and evaluates any expression over ~200 k cells in
  ≈ 3 ms; the veil is rasterised per LOD tile in an `OffscreenCanvas` (≈ 2–4 ms per tile) and shown
  as `<image>` elements in an `.ov-flt` SVG group exactly like the other overlays — nothing new in the
  scene graph, pan/zoom are free.
- Everything slow is **async and shown**: a bin index that is not in the server LRU is built on
  demand (50–300 ms, §3c) — the profile word trails dots, the filter chip pulses, tiles whose bins
  are missing stay *unveiled* (never wrongly veiled) until the index arrives.

## 1. UX — chips and one popover, no form

### 1a. Where it lives

The filter is a **selection**, not an overlay: it reuses the area-selection model of `ne-glyph.md`
§Area selection (`{idx, a, row, d, b}` + `drawSelD` + `showSel`) so the veil, the card and the
legend already know what to do with "a set of cells". A filter can coexist with a KG / admin
selection: the veil is then the intersection (cells inside the outline AND matching).

Tool bar `.glyph-tools`: a new **funnel** button (lucide *filter*, `.gt-f`, key `f`) after find.
Pressed = the **chip row** `.glyph-filt` slides in under the view bar (above the time strip), one line:

```
[ ⛉ filter ]  [ height ≥ 8 m ×]  [ slope 15–30° ×]  ( or ) [ N2K ×]   [+ add]   ⟳ 12 % of cells · 1 034 ha   [clear]
```

- **On a phone** chips that would wrap rest as one pill that reads them all (`fltFold`, docs/ne-glyph.md *The map comes first*).
- **A chip = one term.** Click a chip → its popover opens anchored to the chip (edit the range in
  place); `×` removes it; drag a chip across the `( or )` divider to move it between groups.
- **Groups:** the chip row is `A ∧ B ∧ …` by default. Tapping the hairline `∧` between two chips
  turns it into `∨` and the two chips sink into a bracketed group `( A ∨ B )`. Groups are one level deep
  (conjunction of disjunctions, §2) — enough for every real question ("steep AND (N2K OR nature
  reserve)", "tall structures AND (Acker OR Grünland)") and still readable as chips.
- **`+ add`** opens *the* popover (`.gf-pop`, one `mkPop` instance like photo/roads) listing the
  fields in two columns — *measured* (height · slope · aspect · elevation) · *declared / claimed*
  (use · subsidy class · bio · Natura 2000 · protected area) · *pattern* (contiguity · heterogeneity ·
  edge). Pick one → the popover becomes that field's editor: a **two-thumb hairline range** with the
  live histogram of the cells in view behind it (so the reader sees where the mass is), or a row of
  toggle pills for categorical fields (aspect compass rose with 8 sectors + flat; use groups as the
  legend swatches; subsidy classes; N2K = *any site* or a named site from the find box).
  Committing = release of the thumb / tap outside. There is no *apply* button: **every move of a
  thumb repaints** (`input` event → Worker, result ≤ 1 frame later).
- **Readout** at the row's end: `n % of the cells in view · x ha` + the declared-use bar of the
  matching cells (same `legend()` bars). While bins load: `⟳ building index …` and the figure is
  marked *partial*.
- **Hover a chip** = that single term is previewed alone for the duration (the veil shows what the
  term alone would keep, 120 ms delay, like the find rows preview outlines). Keyboard: chips are
  focusable, `Del` removes, `Enter` opens, `Esc` closes the popover, then the row (`Esc` chain of
  `main` keydown: pop → filter row → pin → full → selection → zoom → full screen).
- **Below `HI_MIN`** (LOD 2, overview): the filter row stays, the chips stay in the link; the res-7
  picture is veiled by the **overview preview** (change (8) above: d / o / chg terms via `/ne/glyph/fnat`),
  the readout names the terms that wait for full resolution; the funnel icon takes `off` only when
  nothing folds.
- **Hints**, once each (`setX.h`): first chip → *veiled = does not match · the un-veiled land is
  what you asked for*; first `∨` → *one of these is enough*.
- **Presets** (rows at the top of the empty popover, each one link; `neFiltPresets`; those about trees lead while trees are on): *steep south-facing
  farmland* · *tall structures outside settlements* · *N2K land under subsidy claim* …; two for giant forest away from roads: single trees
  (`hrel>=100`, `bench<=20`) and whole stands (`sth>=30`, `bench<=5`: stricter, also drops gentle ground). `rd` skips
  forest roads, `bench` drops only the road's own cells. They are
  ordinary expressions (§2) — nothing special in code.

### 1b. The veil

Same white veil as a KG selection (`svg.glyph .veil`), but per cell: a tile-sized bitmap where
non-matching cells are white, matching cells transparent, hexagons drawn at their true size, edges
aliased on purpose (the data is cells). Compositing order: **above every data overlay and the
roads, below relief and trees** (relief shades the veil too, so the land stays legible; trees stay
visible everywhere because they are not what is being filtered — unless a tree term is active, see
§6). Over the photo (`;ortho`) the veil steps back and the land-use fills thin out, so the photo stays legible.

Fading: the `.ov-flt` group transitions opacity .25 s on toggle; a *re-evaluation* swaps bitmaps
without transition (a thumb drag must feel instantaneous, no cross-fade smear).

Weights (2026-12-30): one table for page and project, `neVeilWeight` in `ne_veil_weights.go`. The filter's
veil is .72 alone, .55 over tree heights in colour, .50 over the photo; a selection's veil over it .36, .30 when
heights, photo or subsidy are on too. The claimed fields lie **over** the filter's veil at .60 as long as the
filter does not ask about the subsidy data itself — docs/ne-glyph.md *Veils stack*.

### 1c. Card and legend

- **Filter × selection** (2026-12-03): the legend's profile and trees blocks count the selection inside the
  filter, cell-exact (`area?u=&f=&full=1`), and every export agrees — docs/ne-glyph.md *In view × selection*.

- The in-view legend gets a **filter block** (`.lg12` after the profile bar, before overlays):
  the expression in words (`height ≥ 8 m · slope 15–30° · (Natura 2000 or protected)`), the match
  figures, the declared-use bar of the match. Matching cells inside a selection: *of the KG* appended.
- The res-12 cell card gets one row `filter · matches | veiled` with the first failing term named
  (`veiled · slope 7° < 15°`) — the reader learns the numbers by pointing.
- `recard()` re-renders on every evaluation (same path as today).

## 2. State, grammar, and the same grammar for agents

One expression language, three surfaces: the chip row (humans), the share link `;f=` (both), and
`GET /api/v1/ne/filter?…&f=` (agents, §2c). What a human builds with chips an agent can paste (and `/api/v1/ne/stats/unit?…&f=` turns into one row of figures — the ▾ next to the link button), and
vice versa — the explorer is the API.

State: `ft = {on, groups: [[term, …], …], hov}`; `ft.groups` is a **conjunction of disjunctions**.
A term is `{f, op, a, b}` (range) or `{f, set}` (set/flag).

Every field has a plain sentence in `ne_filter_about.go` (landing page reference, `about` in `/filter/fields`; `TestNEFilterAbout`).

### 2a. Field catalogue — everything a cell knows (v1 ⊂ what we hold; ★ = peer column, §4)

| `f` | kind | meaning | source / column |
|---|---|---|---|
| **structures** | | | |
| `hb` ★ | m | tallest structure in the cell | obs peer `bld_h_max` |
| `hbm` ★ | m | median structure height | obs peer `bld_h_p50` |
| `bn` | count | structures in the cell | obs `obs_bld_n` |
| `bcov` | % | structure cover | obs `obs_bld_cover` |
| `roof` ★ | set `flat pitched` | dominant roof form | obs peer `roof_dom` |
| `stor` ★ | count | storeys of the tallest structure | obs peer `stories_max` |
| **trees / vegetation** | | | |
| `ht` | m | **a tree of that height in the cell** — any apex of the cell's height list inside the range (§9a; lower bound alone = tallest ≥ a) | obs `tree_h` lists, `tree_h_max` as the floor |
| `htmax` | m | tallest tree (the `ht` rule before 2026-11-04) | obs `tree_h_max` (virtual field over the `ht` column) |
| `hrel` / `grow` | % / years | height for the site · typical growing time, not an age (`ne_tree_site.go`) | derived from `ht el sl sl90` |
| `mix` / `mos` / `sth` | % of usual / ratio / m | height mosaic, its measured ratio, stand height (`docs/ne-height-mosaic.md`) | obs peer, plane `hm` |
| `bench` / `ditch` / `hollow` / `micro` | % of the cell / % / % / cm | level strips, long narrow hollows, low ground without outflow, ground roughness (§10) | obs peer, plane `gnd`, only once served |
| `tn` | count | tree apices in the cell | obs `tree_n` |
| `canopy` | % | crown cover | obs `crown_frac` |
| `hc` ★ | m | canopy p90 | obs peer `canopy_h_p90` |
| `ndvi` | −1..1 | NDVI mean (`ndva` = amplitude) | obs `ndvi_mean / ndvi_amp` |
| `phen` | set `forest crop pasture seasonal bare` | phenology | obs `phenology` |
| `loss` | year | forest loss year (Hansen) | obs `hansen_loss_year` |
| **any object** | | | |
| `h` | m | object height p90 (`hmax` = max, `hmean`) | obs `h_p90 / h_max / h_mean` |
| `rough` | m | unevenness of the **surface** model (DSM) in a 3-pixel window, averaged per segment: under trees the whole canopy from above with crown edges and gaps (not only tree tops), on open land roughly the ground (p50 0.9, p99 4) | obs `roughness` |
| `dh` | m | nDSM change between flights — nodata where the cell was scanned once (`ne_als_gate.go`) | obs `dh_mean` |
| **terrain** | | | |
| `sl` | ° | slope mean (`sl90` = p90) | obs `slope_mean / slope_p90`; ★ obs peer for cells without obs |
| `as` | set `n ne e se s sw w nw flat` | dominant aspect | obs `aspect_dom` (★ `aspect_deg` for 16 sectors) |
| `el` | m a.s.l. | elevation mean | obs `elev_mean` |
| `tpi` | m | topographic position (− hollow · + ridge) | obs `tpi` |
| `tri` | m | **ground** ruggedness (bare terrain; p50 0.3, p99 1.4, word `rugged` = `tri>=1`, about 3 % of cells) | obs `tri` |
| `dtm` | m | ground change between flights — nodata where scanned once | obs `dtm_change` |
| `als` | year set | LiDAR flight year | obs `flight_years` |
| **use** | | | |
| `d` | set `geb bau acker gruen wald wasser verkehr alpen sonst` | declared dominant group (`dsh` = its share %) | declared row (log → bev → lu) |
| `o` | set, same | observed dominant group (`osh`) | obs `obs_lu[9]` |
| `ver` | set `consistent forest_loss forest_gain sealed_new structure_new green_new` | the observed-layer peer's declared-vs-observed verdict | obs `verdict` |
| `chg` | set `conf cand` or flag | change seen in the register | `ne_change.go` |
| **subsidy** | | | |
| `sub` | set `acker gruenland alm wein dauerkultur gloez sonst none` | INVEKOS class | the subsidy peer `cls` |
| `scov` | % | claimed share | `cov` |
| `bio` | flag | organic | `bio` |
| `srel` | flag `dubious` | hand-drawn outline reliability < 150 | `rel` |
| `schg` | set `same modified split partial new gone` | claim lineage vs previous year | `chg` |
| `snar` ★ | set of codes or names (`mais`, `wein`) | the crop / Schlagnutzungsart | the subsidy peer `snar`, labels from `/snar_codes` |
| `oepul` ★ | set of measure bits | ÖPUL measures | the subsidy peer `oepul` |
| **protection** | | | |
| `n2k` | flag or set of `AT…` site codes; `n2kt` set `a b c` | Natura 2000 | ours |
| `pa` | flag or set `np ls ns` | protected area (national park · Landschafts- · Naturschutz) | ours (§6 licence) |
| **nearby** (we hold OSM) | | | |
| `rd` | m, classes | distance to the nearest road. Forest roads, tracks, driveways and other service roads do not count (`neRoadClassOf` drops service, living street, pedestrian, busway; tracks are not imported, `osmDrivableClasses`), so a cell far from a road can still lie beside a forest road | `osm_proximity.db` lines; classes under 25, 25–50, 50–100, 100–250, 250–500, 500–1000, 1000 m and more |
| `wat` | m, classes | distance to the nearest stream, river or lake (line or area) | same classes |
| **pattern** (derived, server) | | | |
| `cont` | cells 1–64+ | patch size of the same declared group | §3b |
| `het` | 0–6 | distinct declared groups among the 6 neighbours | |
| `edge` | 0–6 | neighbours of another declared group | |
| `k` | cells | *post*-filter: keep only match clusters ≥ n cells (client BFS over the IJ lattice) | §3d |

Ranges are closed `a..b`; `a..` / `..b` open one side; `>=8` ≡ `8..`, `<=8` ≡ `..8`. Sets are
`+`-joined. Flags bare. `unk` is a member of every set and every range (`h=unk` = no LiDAR here);
otherwise an unknown value **never matches**. Distance classes (`rd`, `wat`): a limit snaps to the nearest
edge (halfway = the upper one) and the words show the edge used. A lower limit starts there, an upper limit
stops there, so `rd<=250` (under 250 m) and `rd>=250` share no cell and together hold every known one
(`neFiltBucketSpan`, `bucketSpan` in the Worker; before 2026-12-31 an upper limit also took the class above
its edge). An upper limit keeps at least the first class, one above 1000 means under 1000 m, and both ends on
one edge mean the class that starts there (`rd=50` = 50–100 m). Units are the field's; the popover shows them.
Human-facing labels (`steep`, `south-facing`, `tall structures`, `organic`) are **named ranges** in
one table `FT_WORDS` — `steep` ≡ `sl>=20`, `tall` ≡ `hb>=12` — used by presets, the find box (§2b)
and the words in the legend; the hash always carries the numeric form.

**Hash token** (same `;`-separated hash as every other token, `curHash`/`applyHash`):

```
;f=<group>(,<group>)*          group = <term>(|<term>)*          term = <f><op><val>
;f=h>=8,sl=15..30,n2k|pa=np    →  h ≥ 8 ∧ 15 ≤ slope ≤ 30 ∧ (N2K ∨ national park)
;f=d=acker+gruen,as=s+sw+se,el=..900,cont>=7
;f=hb>=12,sub=none,k>=3        →  tall structures on unclaimed land, clusters of ≥ 3 cells
```

`,` AND between groups · `|` OR inside a group · `..` ranges · `+` sets · flags bare. All characters
hash- and query-safe, no `%` encoding. **`;f=` absent = no filter.** Unknown field names / malformed
terms are ignored one by one (`dbg: filter term ignored`) and the rest applies — the "reserved
token" posture. **Incomplete terms** — a real field without a usable value (`ht`, `trees`, `d=`,
`sl>=`, `d=nope`) — are never a filter of their own: Go (`neFiltIncompleteOf`) and the Worker
(`incompleteOf`) list them as `incomplete[{term,field,start,example,values}]` next to `ignored`.
The page completes them with the field's natural term (`neFiltExample`/`fltExample`: the lowest
named word that covers the field — `ht` → `ht>=20` *tall-trees*, `d` → `d=acker+gruen`
*farmland* — else a third of the range / the first member), applies it at once, writes the complete
link and marks the chip `.gf-c.asm` (dashed, 8 s) with a fading `.gf-note` *assumed from ht ·
tap to change*. The landing page carries a collapsed **filter reference** (`api_docs_filter_ref.go`,
`<details id="filter-fields">` (one block with the search reference, `api_docs_search_ref.go`; the filter half starts at `#filter-ref`), generated from the catalogue: every field, its values, aliases,
words, presets); the suggestion list's last row *all fields ↓* (`fltRefGo`) opens it. `curHash` writes the **canonical form** (fields sorted inside a group, groups in
creation order, numbers minimal) so equal filters give equal links and equal Worker cache keys.

Key `f` toggles the row; `;f=` present ⇒ row open on load. `neGlyph.state().filter = {expr, groups,
cells, match, ha, partial}`; hook `neGlyph.filter(expr|null)`.

### 2b. Typing instead of clicking — the find box takes expressions

The find box (`/`) already routes KGs, places, addresses, names. It learns a fourth kind, **filter**:
a query that parses as one or more terms (`sl>=20 as=s`), or whose words are in `FT_WORDS`
(`steep south-facing vineyards`, `tall buildings outside settlements`), shows a *filter* row at the
top with the chips it would create and the live match count in view; `Enter` applies. Mixed queries
work (`Gschnaidt steep forest` → fly to the KG, then filter). Agents get the same via the hash.

### 2c. Agents — the filter as an endpoint

```
GET /api/v1/ne/filter?bbox=w,s,e,n&f=<expr>[&format=count|cells|bin|geojson|h3][&lod=0|1]
GET /api/v1/ne/filter?kg=63330&f=…            KG as the bulk key (its bbox, cells of that KG only)
GET /api/v1/ne/stats/unit?kg=|h3=|bbox=|adm=|share=&f=<expr>   the same filter as ONE ROW of aggregates (docs/stats-envelope.md): figures over the matching cells, unit_* for the whole unit — the export of a filtered view
GET /api/v1/ne/filter/fields                  the catalogue above as JSON: id, kind, unit, range, members, source, coverage, histogram (national, res-7)
```

Same grammar, same `fidx` bins, same evaluator (the Go twin of the worker; `TestNEFilterTwin`
runs both on a fixture bin and demands identical masks). `count` → `{cells, match, ha, by_d[9],
partial_bins}` in ~5 ms a bin; `cells` → H3 ids (≤ 65 536, else 413 → split); `bin` → the matching
rows of the fidx (columns requested via `cols=`); `geojson` → cell hexagons ≤ 4 096; `h3` → ids
compacted (`h3.compact`) for the smallest answer. bbox span ≤ 0.1° (16 bins) per call; the tokenless
20 r/s bucket applies. The answer carries the share link (`"link":"https://example.org/#…;f=…"`)
so an agent can hand its finding to a human, and the page's legend offers *copy as API call* so a
human can hand the question to an agent. Public tier rules (invariant 1): keyed by bbox/KG/H3, word
ban, `NENotice()` attribution + peer attributions when their columns were read. `llm.txt` §7 gets the
grammar and three worked examples.

## 3. Data — the filter index (`fidx`) per 0.025° bin

### 3a. What we already hold (nothing to ask for)

| Field | Where | Coverage |
|---|---|---|
| declared dominant group + share | `neStore.declaredRow` via the view (log → bev → lu) | every built KG (7 850) |
| observed group shares, `obs_bld_cover`, `h_mean/p90/max` (0.5 m), `tree_n`, `tree_h_max`, `crown_frac` | posted NEO1 rows, 41-B v2.4 (`neObsFieldsV41`) | 6 854 of 7 850 KGs have obs; `kgs_obs_on_bev` 3 347 are the ones joined to the bev cell set |
| `elev_mean` (u16 m), `slope_mean`, `slope_p90` (u8 °), `aspect_dom` (8 + flat), `tpi`, `tri` | same rows | same |
| change state of a cell (confirmed / candidate, day) | `ne_change.go` deltas per KG | every KG with ≥ 2 sightings |
| subsidy `cls cov bio rel chg dcov` | the subsidy peer H3 bins already in `neSubLRU` | national, per release |
| Natura 2000 site polygons + codes/types | `data/natura2000_at.geojson.gz`, `ne_glyph_admin.json.gz` | national |
| national parks (WDPA) | `data/protected_areas_h3mask.geojson` | national; H3 res-12 membership |

So height/slope/aspect/elevation **do not need a peer call at all** for ~87 % of KGs — they come out
of the obs rows we already read for `v=obs` tiles. The peers are asked only for the fields the
41-byte row cannot carry (§4).

### 3b. Layout — `GET /api/v1/ne/glyph/fidx?i=&j=[&e=<state>]` (public, tokenless, allow-listed)

One bin (0.025° × 0.025°, `w = i·0.025`, `s = j·0.025`, same index as the LOD-0 tile). Binary,
`application/vnd.ne-fidx`, gzip-listed, **immutable per state** (`Cache-Control: public, max-age=31536000, immutable`
when `e=` is present; `max-age=300` without), strong `ETag` = the state hash, `X-NE-Fidx: n=;unk=;srtm=;sub=;built_ms=`.

```
"NFX1" u8 ver  u16 ncol  u32 n            n = cells in the bin
header JSON (u16 len): {"state":…, "ij":{"origin":h3, "a":[6 or 12 floats]}, "cols":[…], "unk":255,
                        "sub":{"year":2025,"release":…}|null, "srtm":{"epoch":…}|null, "n2k":["AT…",…], "pa":[…]}
rows:  nrow u16, then per row: j i16, nruns u8, (i0 i16, len u8)*      ← cell order = row-major in H3 local IJ
cols:  ncol × n bytes, one column after the other (byte-planar, so gzip sees runs)
```

Cells are addressed by **H3 local IJ coordinates** (`cellToLocalIj` from a bin-centre origin; a bin is
~3 km, far below where the local frame breaks). Row-major runs replace per-cell positions entirely
(~1 KB instead of 70 KB per bin) **and** give the client adjacency for free: the 6 neighbours are
`(i±1,j)`, `(i,j±1)`, `(i+1,j−1)`, `(i−1,j+1)` — a `Map(i<<16|j → ordinal)` built once per bin.
The pixel centre of a cell is `P(i,j)` from the header's polynomial `a` (affine; the server verifies
the residual against the true H3 centres and upgrades to quadratic when any cell is off by > 0.3 px
at LOD 1 — never seen in a 3 km bin, but checked). Hexagon vertices are the 6 fixed offsets scaled by
the LOD, like `neGlyphTileGeomOf/poly` does on the server.

Columns (u8 unless noted; `255` = unknown/no row, `254` = saturated). **Two planes**: the *core*
plane every client needs (≈ 20 B/cell) and the *ext* plane (`&cols=ext`, fetched lazily the first
time a chip from it is added) — a reader who only ever filters slopes never downloads NDVI:

| plane | cols |
|---|---|
| core | `d dsh o osh` · `h90 hmax hb ht` (0.5 m) · `bn bcov` · `sl sl90 as` · `el` (u16) · `sub scov sbio` · `n2k pa` (bitfields, indices into header lists) · `chg` · `cont het edge` |
| ext | `hmean hbm hc tn canopy ndvi ndva phen loss dh tpi tri rough dtm als ver srel schg snar(u16) snar2(u16) oepul roof stor rd wat` |

Coding: heights 0.5 m; shares ×255; slope °; aspect 0–7 N…NW, 8 flat; `n2k` bit 0 inside, bits 1–2
type, bits 3–7 index into `n2k[]` (≤ 31 sites a bin); `pa` bits 0–3 kind, 4–7 index; `chg` 0/1/2
none/candidate/confirmed; `cont` 6 bits capped 64 + bit 7 *touches halo*; `rd`/`wat` distance
buckets 0·25·50·100·250·500·1000+ m (3 bits each, one byte); peer bytes verbatim.

Size: byte-planar columns + IJ runs under the wire gzip → **core ≈ 5–7 B/cell = 80–120 KB a full
farmland bin, 25–50 KB alpine; ext ≈ +60 %**. A desktop view at LOD 1 touches 4–6 bins, LOD 0
12–20 → first open ≈ 0.5–2 MB core, then everything is local and immutable-cached by the browser
(`e=` in the URL, one year). The same view already moves 3–5 MB of PNG tiles. Phones (`deviceMemory
≤ 4`) fetch the view's bins only, no ring. Brotli beats gzip ~25 % on planar bytes: the fidx handler
pre-encodes `br` per LRU entry when the client accepts it (the only route that does — the global gzip
middleware is bypassed for `application/vnd.ne-fidx`, documented in `payload-caching-contract.md`).

`cont/het/edge` are computed server-side over the bin **plus a one-cell-row halo** (the neighbours
across the bin edge are read, so `het`/`edge` are exact everywhere; `cont` is exact up to 64 or marks
*touches halo* when the flood fill left the bin — the client treats bit 7 as "≥ 64" for `cont≥` terms and
as unknown for `cont≤`). Same declared row the tiles read, so a filter never disagrees with the picture.

### 3c. Server build, cache, disk

`neFidxBuild(i,j)`: `neBBoxCells` of the bin + a one-cell halo → `neCollect(lu, obs, bevFirst)`
(the `v=obs` path, 20–60 ms a bin warm) → subsidy bin from `neSubLRU` (or one peer fetch) → peer
ext columns (§4, one fetch per peer per bin per epoch) → N2K / PA membership by point-in-polygon
of the cell centre against polygons whose bbox touches the bin (rings pre-indexed per bin lazily,
~2 ms) → road/water distance from `osm_proximity.db` rtree (one query per bin, distance transform
on a 25 m grid, ~10 ms) → derived terms (one flood fill over ~17 k cells, < 5 ms) →
`cellToLocalIj` + affine fit. **Target: 60–200 ms a bin cold, 2–8 ms from the LRU.**

Caches, all bounded and on `the debug inflight page` (invariant 10):
- RAM LRU `ne_fidx` 48 MB (≈ 400 bins, a working session), single-flight per bin.
- **Disk** `data/ne_fidx/{e}/{i}_{j}.zst` — derived, rebuildable, never committed, **capped at 8 GB**
  (oldest state dirs removed first, then LRU by atime); a cold start serves a bin from disk in ~3 ms
  instead of rebuilding. All of Austria at core+ext ≈ 12 k bins × ~150 KB ≈ 1.8 GB *if* every bin
  were ever asked — it will not be; the cap holds either way. Peer bytes live inside the fidx, so a
  peer is asked for a bin **once per epoch**, not once per reader.
- The agent endpoint (§2c) reads the same LRU/disk, so humans warm agents and agents warm humans.

**State hash `e`** = `neGlyphTileState` of every KG the bin touches (log/bev/obs generation) ⊕
subsidy release ⊕ observed-layer columns epoch ⊕ N2K/PA/OSM file hashes ⊕ `NFX` version. The landing JSON
(`/ne/glyph`) carries `fidx_state` so the client mints immutable URLs from the first byte; a report
or obs POST changes the state → new URL, old entries age out of both caches.

Warm path: when the filter row opens, the client asks the bins **of the view first, then one ring**
(the `hiWant` shape), ≤ 4 in flight, aborted on view change like `hiView`. Server side a low-priority
goroutine prebuilds bins of the last 24 h of LOD 0/1 *tile* requests (off by `NE_FIDX_WARM=0`,
bounded by the caches, idle-only: it yields while any request is in flight).

### 3d. Client evaluation and paint

One `Worker` (`ne_glyph_filter.js`, served next to `soak.js`) owns the bins:

1. `load(bin)` → parse → `{ij→ordinal map, cols: Uint8Array per column, pos: Float32Array centres
   in frame units}`; posted back as a transferable so the main thread never parses.
2. `eval(expr)` → `Uint8Array match` per bin; a term compiles to a closure over one column
   (`col[k] >= a && col[k] <= b`, `mask & (1<<col[k])`); groups short-circuit. 200 k cells ≈ 3 ms.
   Hover-preview of one chip = `eval` of that term alone, same path.
3. `paint(tileSpec, lod)` → the veil bitmap of one LOD tile: `OffscreenCanvas` of the tile's pixel
   size (as `neGlyphLODs`), white fill, then `clearRect`-free: draw the **matching** cells as
   `destination-out` hexagon paths (`Path2D` per bin reused, `translate` per cell) — the veil is the
   complement. ~2.7 k hexes at LOD 1 ≈ 2 ms, ~17 k at LOD 0 ≈ 6 ms; `transferToImageBitmap()`, posted
   back, set on `<image>` via a blob URL (the `hiDecode` queue, so a burst lands over frames).
   A tile whose bins are not all loaded is **not painted** (no veil) and counted in `partial`.
4. The main thread keeps `ft.tiles[key] = {bitmap, expr}`; a new `expr` invalidates all, a pan paints
   only new tiles. `HI_KEEP` applies (same eviction list, veil images count ¼ — 1-bit alpha).

Budget per chip change at LOD 0, 16 tiles on screen: eval 3 ms + paint 16 × 6 ms = ~100 ms in the
Worker *total*, but tiles come back one by one and the first appears after ~10 ms; the main thread
does nothing but swap hrefs. On a thumb drag we coalesce to one `eval` per frame and drop stale results
(`seq` counter) — the same `whl`/`wheelFlush` posture.

Readout = `Σ match` over cells whose centre lies in the view box (the worker returns per-bin counts
and the declared-group histogram of the match; ha = cells × 303.5 m², Austria's mean cell), `partial` = any bin missing.

## 1d. The funnel is a switch, not a drawer (2026-11-04)

Clicking the funnel (or `f`) with a filter on switches the filter **off**: veil, legend row, chip row
and the `f=` token go, the expression is kept in `flt.held` (`fltToggle`, `ne_glyph_filt.go`) and the
link reads `;f=off:<expr>`. The funnel then shows a faint fill (`.gt-flt.held`, title *filter off ·
click to bring back …*); the next click/`f` restores exactly that expression. Any other clear (Escape,
the row's ×) also fills `flt.held`, so the funnel can bring back what was just cleared. A link with
`f=off:…` lands held (`applyHash`), `unitHash()`/`xF()` drop it from exports and the tile URL, and the
server's share parser (`neStatsParseShare`) treats it as no filter. With nothing held the funnel still
shows/hides the empty row for typing.

## 4. Peer requests — exact columns, pull-on-demand, nothing re-posted

Principle: **we pull one aligned bin from a peer once per epoch and keep the bytes in the fidx**;
a peer never ships Austria, never re-POSTs, never sees a per-reader request. Both peers already have
the shape (aligned 0.025° bins, `format=bin`, sorted H3 ids, strong ETag, immutable per release) —
we ask each for **extra columns on the existing endpoint**.
Both peers answer a whole **0.1° block** (16 bins) in one body (`&block=1`: subsidy peer → `neSubLRU`,
observed-layer peer → `NEXB` container, `neFidxSrtmBlk` RAM cache 768 bins (48 blocks, ≈ 60 MB) / 15 min, single flight per
block); a bin miss fetches its block once, the 15 sibling bins of the same view then build without a
peer request (≈ 80 ms a bin). Same bytes on the wire as 16 single bins, 1/16 of the requests, no disk. A missing column is `255/65535` (*unknown*,
never matches), so the filter ships before they do and degrades to "no data" chips, never to errors.

**Block generations (2026-11-10, `ne_glyph_fidx_blocks.go`).** The observed-layer peer rebuilds blocks
without a new product epoch (the sweep-strip fix: 199 bins got obs rows, `X-Cells-Epoch` stayed
`2026-10`). The epoch alone therefore does not key a bin's srtm input any more: we poll the peer's
manifest `GET /api/v1/cells/blocks` (one `gen` per block = its `X-Cells-Gen` / ETag; 45 KB gz, every
10 min with `If-None-Match`, 304 when nothing moved; `NE_FIDX_BLOCKS=0` off), persist bi/bj → gen in
`data/ne_fidx/blocks.json`, and put the gen of the block a bin lies in into `neFidxState` (`;blk=`).
A gen change moves the state of exactly those 16 bins, drops the parsed block from `neFidxSrtmBlk`
(a cached body whose `gen` is not the manifest's is a miss anyway) and queues a **refresh build** of
every bin of the block we hold (a blob on disk at any state, or asked for in the last 24 h): the
build pool drains that queue with one worker whenever no live request is queued, so the refetch is
bounded by the pool, not by the next tile or obs POST that happens to touch the bin. Bins never built
stay unbuilt (first touch fetches, as before). Bandwidth: one block body per changed block we hold;
nothing for the others. `/debug/inflight` → `ne_fidx.blocks` (`changed`, `refresh_queued/done/pending`);
the `?dbg` WHERE panel prints `gen=` (cached body) next to `manifest_gen=`. MVT bin states memoise on
the manifest's `generation` too (`neMVTStateEpochs`). A peer without the manifest (404) keeps the
epoch + 15 min TTL rule.

**Blocks the peer is rebuilding (2026-11-22, `neFidxPend` in `ne_glyph_fidx_blocks.go`).** The peer
never builds inside a request. While it rebuilds a block it answers the *previous* generation at once
(200, `X-Cells-Stale: 1`, `X-Cells-Gen` = the body's gen, `X-Cells-Gen-Current`, `Retry-After: 120`)
— while its manifest already lists the *new* gen (`current: 0`), and the manifest ETag does not move
when a block becomes current. Filed under the manifest gen such a body would pass for current for
good. So a stale answer makes the block **pending**: the served gen stands in for the manifest's in
every state hash (`neFidxBlockGen`; `neFidxBlockGenRaw` = the manifest's), bins and veil tiles built
before the peer's rebuild keep hitting, the parsed body stays valid in the block LRU, and
`neFidxPendLoop` (30 s tick, ≤ 8 blocks, only ones past their `Retry-After`) asks again with
`If-None-Match` — a 304 moves no bytes. The first current answer ends it: the state moves to the
manifest gen once and the held bins of the block are queued for a refresh build. Pending is memory
only (a restart rebuilds a touched bin once). `503` + `Retry-After` (nothing stored for the block and
field set) parks that block for the given time — no request, no doubling, and neither "peer down"
nor a failed tree-set fetch is booked. `/debug/inflight` → `ne_fidx.blocks.rebuilding`
(`pending`, `building`, `stale_answers`, `not_modified`, `became_current`, `http_503`).

**Peer debounce + content hash (2026-11-25, §8.1d).** `gen` at the peer is input-keyed, not
content-keyed; since 2026-11-25 15:40 UTC it debounces rebuilds (a stale block is rebuilt once its
target gen stood still for 30 min, ≤ 4 h after it went stale) and lists per block `served_gen` (what a
request gets now), `chash` (sha256[:24] of the body served for the asked field set) and `hold_until`.
We follow:

- The manifest is polled **for the field set we pull** (`?fields=` = `neTreeHFields()`; chash is per
  field set, `fh` + tree mode is remembered so hashes of two sets are never compared).
- `neFidxBlockGenRaw` = **`served_gen`** (target `gen` only from a peer without the column or for a
  block with nothing stored). A held block — target moved, previous generation serves — changes
  nothing here: no pull, no state move.
- Served gen moved, **chash equal** to the one on record → no pull: `neFidxBlockRelabel` moves the
  content table (`Gen`/`GenT`) and the parsed bins (as copies) to the new gen; effective gens, states,
  disk files and tiles stay. chash different or unknown → as before (drop the parsed block, refresh
  the held bins; §8.1c still spares the bins whose own bytes did not change).
- A manifest poll drops the pending entry of every block whose served gen moved; while a fresh
  manifest with `served_gen` is on hand (< 30 min) `neFidxPendLoop` sends **no** per-block recheck.
  As a fallback the recheck honours `Retry-After` in full on `X-Cells-Hold: 1` (≤ 4 h 15 min; 10 min
  otherwise) and is conditional only while all 16 bins of the block are still parsed (a 304 with
  nothing on hand would fall through to 16 single-bin requests — a hold outlives the LRU TTL).
- `/debug/inflight` → `ne_fidx.blocks`: `served_gen` (manifest has the column), `held_at_peer`,
  `same_content` (blocks taken over without a pull), `relabelled_bins`.

**Bin content generations (2026-11-25, §8.1c, `ne_glyph_fidx_eff.go`).** A block gen moves when *any*
of its 16 bins was re-run at the peer — also when the re-run reproduced the same bytes. Measured
2026-11-24 (peer tree QC + obs re-uploads): 953 block rebuilds in 57 manifest polls; block 101/473 moved
gen 13 times and each of its bins was rebuilt and written ~24 times (once on the previous generation,
once on the current one), of which 20 were byte-identical in every column — the 2 GB disk cache, the
browsers' `e=` copies and the veil tiles turned over with them. So every parsed block body is digested
**per bin** — `D` = ids + the fixed columns we ask for, `T` = the apex lists — and `;blk=` in a bin's
state is its **effective gen**: the block gen under which the present `D` (list-less state) or `(D, T)`
(`;th2` state) first appeared. Rules:

- The table covers a bin only at the block gen whose body we parsed (`Gen` / `GenT`). When the manifest
  moves, the state falls back to the new block gen (it moves, as before — unknown content), the held bins
  are queued for a refresh, and `neFidxGet` fetches the block **before** it builds (`neFidxEffCovers`):
  same bytes → the state is the old one again, the blob comes from the LRU / disk (`neFidxHave`),
  no build, no file (`ne_fidx.eff_spared_builds`).
- A built bin is filed under the effective gen of the body it was built **from** (`neFidxSrtm.effC/effT`
  → `bin.effC/effT` → `neFidxStateBlk`), never under what the table says when the build ends.
  Only a bin built without a peer body takes the state at the end of its build.
- Veil tiles: `neFidxBoxState` reads `neFidxBlockEff` — the block gen while all 16 bins sit on it,
  else a digest of the 16 effective gens.
- `data/ne_fidx/bin_eff.json` (≈ 2 MB, written 5 s after a change) carries the table across a restart;
  without it bins whose content is older than their block's gen rebuild once. The header's `srtm.gen`
  is the effective gen (a regenerated block leaves the blob byte-identical).
- Inflight: `ne_fidx.eff {bins, cap, on_older_gen, regen_same, regen_moved, first_seen}` —
  `regen_same` ≫ `regen_moved` = the peer rebuilds blocks without changing our bins (what the
  churn was); `ne_fidx.in_flight` must be 0 when idle.
- **Blocks the manifest does not list** (2026-11-25, 'indexing · 324 bins left' over a view across the border):
  the peer answers them anyway (null rows, with an `X-Cells-Gen`). No state has a gen for such a block, so the
  built bin is filed with `;blk=` empty — never under the body's gen (it was then built on every request and its
  veil tiles never finished). Triage: `curl -sD- -o/dev/null '/api/v1/ne/glyph/fidx?i=&j='` twice — `built_ms` must
  repeat. Test `TestFidxBlockNotInManifestBuiltOnce`.
- Tests (`ne_glyph_fidx_eff_test.go`, staged build + staged peer via `neFidxBuildFn` /
  `neFidxSrtmFetchFn`): state moves mid-build and comes back (the flight leak of b1ab64d), a body
  parsed mid-build does not label the bin, four regenerations to the same bytes = one build / one file.

What it costs them, worst case (every bin of Austria asked once): 12 k bins × one request × ~20–60 KB
≈ 0.3–0.7 GB egress **per epoch**, stored per release like their H3 tiles (obs peer: ≈ 8 B/cell × 273 M
cells ≈ 2 GB raw, ~0.5 GB zstd on disk — or zero if computed from the H3B products they already keep,
~40 ms a bin). Realistically a few hundred bins a week. Compare: a NEO1 v2.5 re-POST would move
~3 GB each way and rewrite every `.nex` — **not asked for**.

### 4a. the observed-layer peer — what the 41-byte obs row cannot carry

`GET /api/v1/cells?bbox=<aligned bin>&format=bin&fields=…` exists. Add these per res-12 cell:

| field | type | meaning |
|---|---|---|
| `bld_h_max` | u8, 0.5 m, 0 none, 255 unknown | tallest QA'd structure (`h_robust_m`) |
| `bld_h_p50` | u8, 0.5 m | median structure height |
| `stories_max` | u8 | storeys of the tallest structure |
| `roof_dom` | u8 `0 unknown 1 flat 2 pitched` | dominant roof form |
| `canopy_h_p90` | u8, 0.5 m | canopy p90 — splits *object height* into structure vs tree |
| `aspect_deg` | u8, 2° steps, 255 flat/unknown | aspect in degrees (16-sector rose) |
| `slope_mean slope_p90 elev_mean aspect_deg` | as NEO1 | **for every cell with DTM**, not only cells with an obs row (996 KGs have no NEO1; terrain exists everywhere) |

Shape: one call per aligned bin (`w=i·0.025`, `s=j·0.025`, half-open centres), rows sorted by cell id,
`fields=` subset honoured, ≤ 60 KB gz, ≤ 50 ms warm, built from the stored H3B products, stored per
epoch, strong ETag + `X-Cells-Epoch` (we key the fidx state on it), `If-None-Match` → 304. Listed in
`/cells/dict`. Rate: we hold ≤ 4 in flight and ask a bin once per epoch.

### 4b. the subsidy peer — the crop, per cell

`GET /api/v1/invekos/h3?bbox=<bin>&res=12&format=bin` has `cls cov bio rel chg dcov`. Append:

| col | type | meaning |
|---|---|---|
| `snar` | u16 LE | dominant `snar_code` by area (0 none) |
| `snar2` | u16 | second code (0 none) — a half-maize/half-grass cell matches either |
| `oepul` | u8 bitmask | ÖPUL measures on the dominant Schlag; bit table in `/h3/meta`, bit 0 = bio |
| `nutz` | u8 | AMA land-use category of the dominant Schlag where finer than `cls` |

After `dcov`, named in `X-Invekos-Cols`, `X-Invekos-Version` bumped; the six-column prefix unchanged
(their res-7 `cls2/shr` precedent). `res=7` gains `snar` so the overview can name the crop. Cost to
them: +6 B/cell on tiles they already store (~+30 % of ~160 MB) and one rebuild per release.

### 4c. Prompts to paste (one per peer)

**the observed-layer peer**

> umfeld-at is adding a per-cell AND/OR filter to the landing glyph and the same grammar as
> `GET /api/v1/ne/filter` for agents (design: umfeld-at `docs/ne-filter.md` §4a). We read heights,
> slope, aspect and elevation from the NEO1 v2.4 rows you posted, but the 41-byte row cannot tell a
> tall structure from a tall tree and has no terrain for cells you never posted. Please add, on
> `GET /api/v1/cells?bbox=&format=bin&fields=…` for a 0.025°-aligned bin (`w=i·0.025`, `s=j·0.025`,
> half-open, rows sorted by cell id): `bld_h_max` (u8, 0.5 m, 0 none, 255 unknown), `bld_h_p50` (u8),
> `stories_max` (u8), `roof_dom` (u8: 0 unknown 1 flat 2 pitched), `canopy_h_p90` (u8, 0.5 m),
> `aspect_deg` (u8, 2° steps, 255 flat) — and serve `slope_mean slope_p90 elev_mean aspect_deg` for
> **every** cell with DTM, not only cells with an obs row. Built from your stored H3B products, stored
> per epoch, ≤ 60 KB gz, ≤ 50 ms warm, strong ETag + `X-Cells-Epoch`, `If-None-Match` → 304, listed in
> `/cells/dict`. We pull each bin **once per epoch** (≤ 4 in flight) and keep the bytes in our own
> derived index — no re-POST of NEO1, no per-reader traffic to you. Tell us which header to key on.

**the subsidy peer**

> umfeld-at is adding a per-cell AND/OR filter to the glyph + `GET /api/v1/ne/filter` for agents
> (design: `docs/ne-filter.md` §4b); "subsidy type" needs the crop, not only the class. On
> `GET /api/v1/invekos/h3?bbox=&res=12&format=bin` please append after `dcov`: `snar` (u16 LE,
> dominant `snar_code` by area, 0 none), `snar2` (u16, second, 0 none), `oepul` (u8 bitmask of ÖPUL
> measures on the dominant Schlag, bit 0 = bio, table in `/h3/meta`), `nutz` (u8 AMA land-use
> category where finer than `cls`). Name them in `X-Invekos-Cols`, bump `X-Invekos-Version`, keep the
> six-column prefix as is; `res=7` gets `snar`. We fetch `/invekos/snar_codes?year=` once a day for
> labels and pull each bin once per release as today — same bins, same ETag/immutable rules as v1.2.

## 5. Why this stays < 100 ms (and what we measure)

| step | where | cost | bound |
|---|---|---|---|
| chip edit → expr | main | < 1 ms | canonical string, no DOM rebuild (chips are keyed) |
| eval | worker | ~3 ms / 200 k cells | typed arrays, one closure per term |
| paint one tile | worker | 2–6 ms | `Path2D` hexes, `destination-out`, OffscreenCanvas |
| swap | main | < 1 ms / tile | `href` on an existing `<image>`, no layout |
| first paint after a chip | — | **≈ 10–20 ms** | first tile back |
| full screen settled | — | **≈ 60–110 ms** at LOD 0 (16 tiles), 30 ms at LOD 1 | drop stale `seq` |
| bin index cold | server | 50–150 ms | LRU 48 MB, warm-behind-tiles, immutable URL |
| first open of a region | network | 0.5–2 MB | parallel 4, view first, ring after, loader shown |

Measured by the soak (`m.filter(hash)`): `eval` and `paint` timings from the worker's
`performance.now()` ride back in every message and land in `neGlyph.log().filter{evalMs, paintMs p50/max}`;
the check fails above 8 ms eval / 12 ms per tile on the CI box. Server: `X-NE-Fidx: built_ms=` and
the `ne_fidx` LRU hit rate on `the debug inflight page`.

## 6. Open points and later

- **Protected areas:** a `pa` filter bit can be derived from the res-12 membership in the `pa`
  collection (`scripts/pa_h3mask.py`); not built yet. `n2k` (EEA) is the v1 "protected" chip.
- **LOD 2:** a res-7 filter index (`fidx7`, one national file ~16 k rows, histograms per field) would
  let the overview *dim* res-7 cells where no child could match. Cheap, later.
- **Tree terms** (`ht`) veil the trees layer too? v1: the veil goes under trees always; revisit if
  readers ask for "show only the tall trees".
- **Fields we could add from what we hold**, cheap, when asked: distance to the nearest structure
  (declared `geb` cell), distance to a Natura 2000 edge, land price band of the Gemeinde
  (`land_prices`), toponym within n m. One column each; the catalogue endpoint announces them.
- **Server-side mask tiles** stay the fallback if a client cannot run the worker (no `OffscreenCanvas`
  — Safari < 16.4): `GET /ne/glyph/tile?v=flt&lod&i&j&f=<expr>` renders the same veil from the
  same `fidx` (≤ 8 expressions cached per tile). Not built unless needed.

## 7. Build order

1. `ne_filter_expr.go` (grammar: parse → canonical → eval over columns; the Go twin of the worker) +
   `ne_glyph_fidx.go` (builder, RAM/disk caches, handler, `fidx_state`); tests: layout round trip, IJ
   runs cover every cell, affine residual, halo-exact `het/edge`, twin masks identical, word ban.
2. `GET /api/v1/ne/filter` + `/filter/fields` (§2c) on the same evaluator — agents first: it is the
   smallest surface and validates the index before any pixel is drawn.
3. `ne_glyph_filter.js` worker (parse, eval, paint, `k` BFS); `/* ── filter` JS block in `ne_glyph.go`
   (state, `setFilter`, chips, popover via `mkPop`, hash token, key `f`, find-box kind, legend block,
   card row, hook).
4. Soak: `m.filter()`; `layers()` learns `.ov-flt`; `expectOf` reads `f=`.
5. Docs: `llm.txt` §7 grammar + examples, `ne-glyph.md` row + view-model line, `payload-caching-contract.md`
   (br on fidx), this file → status *live*.
6. Peers ship §4 → `hb`/`snar`/… chips leave *unknown*.

## 8. Every term at every zoom — fleet-cheap (**live** 2026-11-03)

Status: **live.** What shipped (step numbers = the plan below): (1) `ne_mvt_samp.go` — the national pass
(`neNatBuild`) also writes the sample: one row per res-10 cell = its res-12 centre child (`neSampIsCentre`,
`neSampRowID`, test `TestNESampRowID`), our columns from the declared view / obs rows / cum (`cont` by union-find
over `GridDisk(1)` same-declared neighbours per KG, bit 7 = touches the KG border; `het`/`edge` 255 when a
neighbour is outside the KG), joined by H3 id with the peers' national samples (`neSampPeerFetch`: conditional
GET, zstd body kept as `samp_<name>.src` + `.etag` + `.meta`; observed-layer NEX1 via `neFidxSrtmParse`, subsidy
`IVS1` via `neSampSubParse`; a missing file → 255/unknown), `n2k/n2ks` by 0.1° bucket + ring fill, `rem` from the
250 m grid, `rd/wat` from the national 100 m distance raster `ne_dist_raster.go` (`data/ne_mvt/dist100.bin`,
2.7 MB zstd, built once per osm db). Image `NSMP`: ids9/lon9/lat9/start9 per res-9 run, `d10` per row, planar
columns in `neFiltFields` order; zstd on disk (`data/ne_mvt/samp.bin`), decoded into an **anonymous mmap**
(off-heap); size line `ne_mvt.sample` on the inflight page; rebuilt with the table or when a peer ETag moves
(`neSampPeersCheck`, hourly). No `pa` column yet (§6). (2) `fnat?f=`: d/o/chg-only one-group expressions keep the
exact table; everything else = `neFnatSample` (`neFiltEval` over the sample, `fold9` cached per state+canonical
form in `neSampFoldLRU`, `fold7` over the frame; `exact:false`, `sample:49`, `k>=` → `skipped[]`);
`&res=9&bbox=` (≤ 2.5°) → `NSF9` binary. (3) Page: `fv9*` block veils res-9 dots in the mid band (full res on,
view wider than `FLT_BINS`), readout "≈ … · 1-in-49 sample" / "n res-9 cells in view", legend row from the same
figures (`fvLegend`), the funnel only dims for a bare `k>=`. (4) `/ne/filter?adm=&format=count` and boxes
0.1°–2.5° (`neSampCountIn`), `/ne/stats/unit` units beyond 48 bins (`neStatsSample`, ×49, `approx:true`),
`/filter/fields` `histogram{}` (`neSampHist`). (3b, **harmonised with the subsidy layer, 2026-11-03**) the
cell-exact veil is a **server tile** `v=flt&f=&th=d` (`ne_glyph_flt_tile.go`) on the glyph's own LOD grid at every LOD
(0/1/2, no `FLT_BINS` cap, no Worker paint): key `flt/lod/i/j/<canon>/<th>/<neFidxBoxState>`, meta `n/match/bins/pend`
(counts only cells centred in the box), palette transparent/veil/accent, hairlines at LOD 1 only; the ring
(`neGlyphFltBleed`: 18 px at LOD 2, 6 px otherwise, ≥ 2 screen px at the LOD's lowest zoom) is painted with the
neighbours' cells (`ring` bins) so resampled image edges never show a seam; the client (`hiTile(t,'flt')`,
`FLT_BLEED`) loads it with the base tiles — same under-LOD cull, eviction and sample bridge (`fv9Show` until the first
exact tile lands); the Worker keeps bins only for tree points and the card's/peek's `at` (`fltWantAt`,
`fltPeekLine` = "filter · matches/outside" in the hover peek, `fltCardRow` in the card). `.ov-flt` opacity .82. (5) Peer block bodies without ids: NEXB v2 (`neFidxBlockParse`:
present bitmap + `ids_xor` over the `neBBoxCells` enumeration, `&ids=1` retry on mismatch, counter
`block_id_fallback`), subsidy `noid` bins (`neSubBlockNoidToIDs`, `ids=1` for an hour after a bad block).
(6) Tests `TestNESampBuild`, `TestNESampFnat` (fold vs brute force, k>= alone, NSF9, counts, histogram),
`TestNESampSubParse`, `TestNESubNoidToIDs`, `TestNEFidxBlockParseV2`; soak `m.filter` z=1 + mid band (needs
`?dbgveil`). Measured on the first build: see the inflight `ne_mvt.sample` line.

Original plan (kept as the rationale):

### 8.0 Plan as written before the build

Measured 2026-11-03: a bin builds in **100–130 ms** when the peer blocks are in RAM, **11 s** when the
observed-layer peer has to build its block (10.6 s on its side); an observed-layer block body is **4.8 MB
per 16 bins** (sorted 8-byte ids + 9 columns, uncompressed); a bin on the wire is 110 KB gz, ~200 KB zstd on
disk; Austria ≈ 16 k bins ≈ 1 000 blocks. The overview veil (`fnat`) folds only `d/o/chg`.

**Rejected:** a full-country fidx prewarm (3–4 GB disk here, 1–5 GB pulled per peer epoch, 30 min CPU) and a
peer-bytes disk cache. The national question needs *joint* rows (AND across fields), not histograms — but a
**1-in-49 sample** is enough for a res-7 share (343 samples a hexagon, ±3 %) and a res-9 mid band (7). The
peers hold their national columns already; sampling is free for them and 20 MB on the wire.

1. **Peers, per epoch** (they store per release anyway): every block **prebuilt** (no cold 10 s); block bodies
   without ids — the cell set is the shared enumeration *all res-12 cells with centre in the half-open bin,
   ascending H3* + a present-bitmap + an id checksum (fallback to ids on mismatch), zstd → ≈ 1 MB a block
   (5× less on every on-demand pull); a **national sample** `…/sample?res=10&format=bin`: one row per res-10
   cell = its res-12 **centre child**, ascending, same columns as the bin, strong ETag = epoch, zstd
   (observed-layer ≈ 20 MB, subsidy sparse ≈ 10 MB); the epoch in one header/endpoint, 304 on `If-None-Match`.
2. **Here:** the national build (`ne_mvt_nat.go`, same 4-min pass over every KG) also writes our columns for
   the centre-child rows (`d dsh o osh h90 hmax ht bn bcov sl sl90 as el chg cont het edge`), joins the two
   peer sample files by H3 id and adds `n2k pa` (point-in-polygon, bbox-indexed), `rem` (250 m grid) and
   `rd wat` from a national 100 m distance raster (20 MB, built once from `osm_proximity.db` — not 5.6 M rtree
   queries) → `data/ne_mvt/samp.bin`: planar columns, **mmap'd** (≈ 225 MB page cache, ~0 heap; size line
   `ne_mvt.sample` on the inflight page), rebuilt with the national table (state ⊕ both peer epochs).
3. `fnat?f=` evaluates **every** term with `neFiltEval` over the sample (5.6 M rows ≈ 20–50 ms, cached per
   canonical form 1 h) and folds to res 7 for the overview and res 9 (`&res=9&bbox=`) for full res beyond
   `FLT_BINS`; `exact:false`, `sample:49`; only `k>=` stays "at full resolution"; `d/o/chg`-only expressions
   keep the exact table. The same store answers `/ne/filter?adm=&format=count`, `/ne/stats/unit?adm=&f=`
   (counts ×49, `approx:true`) and the `/filter/fields` histograms.

Fleet cost: disk +225 MB here, +≈ 1 GB per epoch at the observed-layer peer (prebuilt blocks it builds on demand
today); bandwidth ≈ 30 MB per epoch + on-demand blocks at 1/5 of today's size; RAM ≈ 0 heap. Full-res bins
stay view-driven (2 GB LRU), cold-open ≈ 0.4 s instead of 11 s because the peer side is warm.

## 9. The tree figure — apex height lists in the bins (2026-11-03)

The readout's `· N trees` counts the apices of the matching cells; with a height term (`ht=35..45`) only the
apices **inside** it. `tree_n`/`tree_h_max` cannot answer that, so the observed-layer peer's bins carry, when
`tree_h` is in `fields=`, a ragged column pair: `tree_h_n` (u16, exact apex count per cell, the trees layer's
population h ≥ 3 m; auto-inserted, the fields hash is over the normalised list) and `tree_h` (u8 × 0.5 m, 1..254,
lists back to back in row order, **sorted ascending** within a cell; `columns[]` entry `{dtype:"u8",
shape:"ragged", counts:"tree_h_n"}`). Measured by the peer: glyph block 882 KB → 1.24 MB zstd (+41 %, ≈ 1 B/apex),
sample +8 MB zstd, computed inside their hourly warm (~8 ms/bin). The national res-9 `tree_hh` histogram they
also added is not read (the res-7 overview folds the sample).

Ours (`ne_tree_h.go`): `neTreeH{Off,H}` with `count(k, lo, hi)` = two binary searches; `neFiltApexRange` = the
union of the expression's `ht` terms in raw 0.5 m units (none → every apex counts); `neTreeCounter` = lists when
present (range-limited), else `tn` (u8, 255 → 0) and *not exact*. Carried: NEXB v2 / NEX1 parse (`neFidxSrtm.th`,
the block's lists split per bin by the running `tree_h_n` sum; rows re-sorted by id reorder the lists too) →
`neFidxBin.TH` → blob tail on plane `all` only (`u16 counts[n] · u32 len · lists`, header `th:true`,
`neFidxVer` 4 — the browser planes never carry it) → `v=flt` tile meta `trees=` + `tx=` (matching cells counted
from a list; `tx == match` → exact) → page `fltTreeS`: exact when every tile is, else the sample's ≈ (when the sample
has lists), else — with a height term — the apex layer or nothing. Sample image `NSMP` v2: `th_len` in the header
(−1 = none), tail `u16 counts[n] · lists` after the columns; `fold9Trees` uses the same counter; `NSF9` ends with
a `u8 exact` byte; `fnat?f=` JSON adds `trees[]` (×49) + `trees_exact`.

**Gate — capability, and the lists arrive asynchronously (2026-11-22).** The field list grows by `tree_h` in
**tree mode** (`neTreeHMode`), and the mode now says only *the peer serves the column*: a probe (`neTreeHLoop`,
first after 2 min, 60 s deadline — a cold block may take the peer half a minute) turns it on with one answer that
carries the column; only a 200 **without** the column turns it off (1 h, `neTreeHNoColumn`). Latency never does.
Before, one tree-set fetch slower than 8 s parked the whole mode for an hour and flipped every bin's state twice —
although the peer was as slow without the column (cold block: 34 s with, > 40 s without), so a height term lost
its tree figure for hours for a reason that had nothing to do with trees.

Instead every 0.1° block's tree-set fetch is **its own detached request** (`neTreeHStart`: single flight per block,
≤ 4 in flight, 120 s deadline, UA `…/fidx-trees`, failures blame neither "peer down" nor "no block mode"). The
foreground block fetch (`neFidxSrtmBlockFetch` → `neTreeHAwait`) gives it the **hedge** (2.5 s), then asks the
prebuilt set and builds with that — `bin.noTH`, filed by `neFidxGet` under the **list-less state**, so the `;th`
key stays a miss. While the lists are **owed** (`neTreeHOwed`: fetch in flight, or the block parked after a failed
one — 2 min doubling to 30 min; no free slot = 15 s) `neFidxPeek`/`neFidxGet` answer with that bin and queue
nothing; when the block lands, the bins that were served meanwhile (`neTreeHWant`) are queued for a rebuild at
once. The wait adapts: three lost races in a row → hedge 0 (lists always behind the picture) until one tree-set
answer is fast again. A veil tile over an owed bin under a height term carries `late=N` in `X-NE-Tile`, is
`no-store` and never enters the tile cache; the page re-asks it slowly (3 → 15 s, 40 tries) and the readout says
`· trees …` meanwhile instead of nothing. `neFidxSrtm.thSet` marks a body that answered the tree set (a bin with
no apex is complete, not owed); a prebuilt body never overwrites its tree-set twin (`neFidxSrtmPutMu`).
A bin that came out list-less is not rebuilt for 90 s (`neTreeHTried`) unless its block lands. List-bearing bins live
under the state suffix `;th2` (`neFidxTHSfx`): under the old `;th` the previous gate had also filed list-less bins.
**One total per view:** base/obs tile meta counts only cells whose centre lies in the tile box (the cell list is
padded for the picture; counting the pad read ~2 % high beside the veil's `of N`), and with a filter on the in-view
note reads `⏷ matching of total` from the veil tiles, the funnel (`FLTI`) marking every filtered count.
The mode **survives a restart** (marker `data/ne_fidx/tree_h.on`, `neTreeHRestore` in main). `NE_TREE_H=0|1` pins it. While the mode is off, a bin already built **with** the lists (state `;th`) is served as is from the LRU / disk (`neFidxGetTH` in `neFidxGet` / `neFidxPeek`): a superset, nothing is read that is not there. Inflight: `ne_fidx.tree_h {on, pinned, probes, probe_ok, off_until, hedge_ms, lost_streak, won, hedged, late_landed, late_failed, in_flight, blocks_parked, bins_owed}`. Tests
`TestNETreeHGateAsync`, `TestNETreeHCount`, `TestNEFiltApexRange`, `TestNEFidxTreeHTail`, `TestNEFidxBlockParseRagged`.

## 9a. `ht` = a tree of that height, not the tallest (2026-11-04)

`ht=35..45` used to mean *the tallest apex of the cell is 35–45 m*: a cell with a 50 m giant and three 40 m
trees failed it, and the trees overlay (which draws only apices in the window, `fltTreeRange`) showed nothing
there. Now **`ht` with an upper bound reads the apex height lists of §9**: a cell matches when any apex of its
list lies in the raw window `[ceil(2·lo), floor(2·hi)]` ∩ [1,254] **or** the `tree_h_max` column itself does (the
tallest is a tree too, and the only one known where the cell has no apex ≥ 3 m). With only a lower bound (`ht>=20`,
`tall-trees`, `giants`) the column is exact already (max ≥ a ⇔ some apex ≥ a) and the lists are not consulted;
`ht=unk` stays the column's nodata. Where a store holds no lists (bin built outside tree mode, sample before the
next national pass) the rule degrades to the column, i.e. to the old meaning — the same in every store, so a tile,
the sample, `/ne/filter`, `/ne/stats/unit` and QGIS never disagree with each other for one state.

**`htmax`** (aliases `tallesttree`, `treemax`, `maxtree`) is the old rule, a *virtual* field: `neFiltVirtual`,
`Col:"ht"` — in `neFiltByID`, the catalogue (`neFiltCatalogue()`: `/filter/fields`, the reference, the Worker's
`FIELDS`), never in `neFiltFields` (no blob or sample layout moves). `neFiltField.Lists` marks `ht`;
`neFiltNeedsTH(e)` = a `Lists` term with a finite upper bound. Old links keep working and now say what they
always read as: `;f=ht=35..45` veils every cell without a 35–45 m apex and draws exactly those apices.

Plumbing: `neFiltTermFn` reads `fd.colID()` and, for a `Lists` term with an upper bound on a store that is a
`neFiltTreeLists` (`neFidxBin.TH`, `neSamp.th`), compiles the list test; `neFiltMatcher` lets a store compile its
own terms first (`neFiltTermer` — the sample's u16 `n2ks` column, which the catalogue dtype misread before). The
Worker fetches a third plane **`p=th`** (the tail alone, no column, same lattice: `encode("th")`) when
`needsTH(EXPR)` and the bin's core lacks `hasTH`; a `th` answer without lists marks the bin done (the server tile
has none either). Its `at` row for `ht` reads *tallest 50 m · 4 apices · 3 in range*. The page's `fltTreeRange`
returns raw 0.5 m bounds and `apKeep` compares `round(2·height_m)`, so a 34.8 m apex stays with its matching cell.
`neFiltApexRange` (the readout's tree figure) spans `ht` and `htmax` terms. Tests: `TestNEFiltTreeLists`,
`TestNEFidxTreeHTail` (th plane), the reference evaluator and the JS parity bin carry lists.

**Apex beside its cell (2026-11-22).** The trees layer draws an apex at its refined top; the observed-layer peer
books it on the cell of its crown — up to ~6 m past the hexagon's edge (KG 92124, `ht=35..43`: 156 of 1 345
in-window apices sat on a veiled cell with the matching one 9–16 m away, and vanished when the grip was released).
The Worker's point test (`evalPts`) now answers **3** = own cell veiled, a matching cell centre within 1.6
circumradii (`matchNear`); `apKeep` keeps a 3 when a height window is active (the tree's own height is in it) and
drops it otherwise. Counts and the veil are untouched (they read the lists).

## 10. What the ground shows — `bench` `ditch` `hollow` `micro` (`ne_ground.go`, 2027-01-01)

Four columns the observed-layer peer measures per res-12 cell from the 1 m terrain model. They are hints where to
look (old ways, terraces, ditches, pits), never proof.

| field | peer column | measured |
|---|---|---|
| `bench` | `bench_pct` | % of the cell on level strips 2.5–12 m wide, own slope < 10°, surroundings > 15° |
| `ditch` | `ditch_pct` | % in hollows ≥ 0.3 m deep, ≤ 8 m wide, ≥ 25 m long |
| `hollow` | `hollow_pct` | % in closed hollows, only the part ≥ 0.3 m deep |
| `micro` | `micro_cm` | RMS of the height against its mean within 9 m, cm |

- **They switch themselves on.** `neGndLoop` reads the peer's `/cells/dict` every hour. Once a column is listed, its
  unit string can be read (`neGndCodeOf`) and the national sample carries it with sane values, the field enters
  `/filter/fields` and the parser. Until then the name is unknown, like any typo. Why a field is off:
  `debug/inflight` → `ne_ground.fields` / `.state`. The catalogue is cached for an hour by browsers.
- **Laid over, never stored** in the index bins or `samp.bin` (like the height mosaic): `neFidxBin.gndLay` reads the
  peer's 0.1° blocks (RAM 48 MB, disk in `data/ne_tiles/`), `neSamp.gndLay` joins `data/ne_mvt/samp_gnd.src` by id.
  Our own coding is u16 × 0.1. The page's Worker fetches plane `p=gnd` (503 + Retry-After while a block is coming).
- **Cache key** `~g<hash>` is a hash of the sampled values, not of the peer's tag: a build that changes nothing
  turns no picture over. A block missing or of the peer's previous generation = `hmLate`, key prefix `~c`, never kept
  as final.
- **`hollow` is not "pit".** Peer's figures (2027-01-01): 14.9 % of the Marchfeld cells are above 0, 8.4 % above 50,
  but 0.5 % / 0.0 % in the Graz hills and at Johnsbach. In three 3 × 3 km windows 48–73 % of the area goes away when
  narrow banks are removed: old river arms and fields behind roads. A higher limit does not help (87 % of the area lies
  in cells above 50). Hence the label; never offer it as a finder of pits in plains.
- **Real values looked at (2027-01-01**, three 0.1° blocks, about 272,000 cells each, cells ≥ 20 % drawn on the BEV 1 m
  hillshade, four places per field and block):

  | cells ≥ 20 % | Marchfeld | Graz | Johnsbach | what was hit |
  |---|---|---|---|---|
  | `bench` | 0.5 % | 5.9 % | 3.5 % | follows forest roads and terraces; also bank tops and edges of pits |
  | `ditch` | 0.6 % | 5.7 % | 9.6 % | follows ditches, streams, gullies; in the rock of Johnsbach natural furrows everywhere |
  | `hollow` | 9.1 % | 2.8 % | 0.3 % | whole fields behind banks, on the valley floor near Graz too; pits in part |

  `micro` median 2 / 20 / 40 cm. 20 % is a usable start for `bench` and `ditch`; no limit makes `hollow` a pit finder.
- **Open:** presets and plain words; the line in the cell card and the QGIS column.

## 12. The veil near full zoom — vector tile, supersampled picture, two-layer ring (2026-11-04)

At LOD 0/1 close to full zoom the browser upscales a tile px to several device px (z=900 on a 2× display:
~3.4 for LOD 1); the raster veil's hexagon edges became staircases and its hairline a blurred band.

- **Vector veil** `v=flt&vec=1&sp=<device px per tile px>` (`ne_glyph_flt_vec.go`): the same bins, counts
  and cache key family, but the answer is `image/svg+xml` (`;svg=1` in the meta) — one even-odd path = the sheet
  minus the union outline of the matching clusters (edges shared by two matching cells cancel, across bin borders
  too via a ±1 snap-cell search), painted OVER an accent stroke of width `2/sp` on the same outline: the sheet
  covers the outer half, one device px of the wald green (`neGlyphGroupRGB[4]`, dark theme `#6ebe8c`) remains
  inside every hole, on the cell colour, no feather, no halo. A tile whose outline exceeds `neFltVecMaxEdges`
  falls back to the raster render unnoticed. Edges towards a matching neighbour that lies OUTSIDE the painted box
  (its own edges are never added) are *silent* clip edges (`addSilent`): they close the fill loop (otherwise the
  chain stays open and `Z` draws a chord across the tile — the wedges of 2026-11-07) but are left out of the
  stroke (`loops` writes fill and stroke paths separately; a stroked clip edge was a seam along every tile
  margin, the second artefact of the same day). `TestNEFltVecSilentEdgesNotStroked`. Client: `fltDP(lod)` = device px per tile px from the real svg width ×
  DPR, `fltSP` (powers of √2, 1.41..8, 0 = raster), `fltQ`/`fltKV` add `vec/sp` to the query and the key.
- **Supersampled base / obs tile** `ss=2` (`neGlyphTileRenderSS`, LOD 0/1 only): the paletted picture is painted
  at 2× and box-filtered into an NRGBA PNG of the usual size (`neGlyphDownsampleN`, flat 2×2 blocks copied
  straight) — coverage anti-aliasing on cell edges and the inner hexagon of the second group. Cost measured on the
  2-core VM: +~10 ms filter, 65–90 ms warm render, 110–220 KB per LOD-1 tile (vs 30–60 KB paletted) — accepted,
  it only happens when `fltDP ≥ 1.6` (`hiSS`); a tile already on screen is re-fetched in place (`hiResample`:
  same `<image>`, href swapped after decode, never back down). `ss=3` exists (185 ms, 275 KB) and is not asked for.
- **Ring** (`.cur` / `.hov`): two paths — a glow twin `.cur.g` / `.hov.g` (`curTwin` observer mirrors `d` and
  class; a `<use>` clone would lose `vector-effect` in Blink) in the wald green, 4.5 px, opacity ~.3, under the
  crisp 1.25 px white line; both `non-scaling-stroke`, the `drop-shadow` only under `@media(hover:hover)`.
- Trees overlay: a tree term still switches it on (`fltTreeAuto`); once the reader switched it off by hand
  (`hi.treeOff`, set by a non-quiet `setTree(false)` while a filter is on, cleared with the filter) it stays off.
- **Hover latency** (`hiAt`, `hiGeom`, `hiStubs`): the ring no longer waits for the cell doc. `glyph/cell?geom=1`
  answers in well under a millisecond with the cell under the point and the 36 hexagons of its three rings
  (geometry only); the page keeps them as stubs, draws the hover ring from the stub the moment the pointer crosses
  into it, and asks the doc (`cell=`, cold ones take tens of ms) once per cell, aborted when the pointer moves on;
  a stale doc answer never moves the ring (`onHover` compares the cell under the pointer). One geom request in
  flight at a time; the old 55 ms debounce, which restarted on every move, is gone.

## 13. One set of figures per view, and the way out of an empty one (2026-11-30)

**Was:** the filter row, the legend line and the legend head summed the `X-NE-Tile` headers of whole veil
tiles (a LOD-1 tile is 0.01°), so a 150 m view read "0 of 5.5 k cells" — or "2.0 k of 5.5 k" over a view
with no match at all — and an empty view was a blank veil with no word about it.

**Now:** while a filter is on and the view is ≤ `FZ_SPAN` (0.04°), every figure of the view comes from one
answer of `GET /api/v1/ne/filter?bbox=<view>&f=&view=1&near=<centre>` (`api_ne_filter_view.go`): `fltSum()`
(row, legend line, `neGlyph.filter()`), the legend head and land-use bar (`fzN`, `fzProf`), the in-view note
and the loading line. Exact H3 centres in the box — the same cells `/ne/stats/unit?bbox=` counts (invariant
7b). Wider views keep the tile sums (there a tile is small against the view).

**Overlay blocks too** (`api_ne_filter_ov.go`): the same ask names the overlays that are on —
`&ov=chg,dif,rd,sub|subc[&t=<window>][&raw=1]` (`fzOvQ`, part of the ask's key) — and the answer carries
`ov{chg,dif,rd,sub}`, each the sums of the box in the grammar of that tile's `X-NE-Tile` header. `fzOv(v)`
puts them in place of the tiles' headers in `hiSum` / `subSum`, so the legend's change, diff, roads and
subsidy blocks count the view (subsidy at the near levels only). No request of its own, nothing painted,
nothing written: change = the KGs' logs in the change LRU (changed cells only; veiled by `f=` only when
the expression has a `chg` term, as the tile), diff = one `neCollect` over the box's cells, roads = one
R-tree query clipped to the box, subsidy = the bins in the block cache the subsidy tiles filled (never a
peer request the tiles did not make; peer down → the block says so). The counting rules are shared with
the tiles (`neGlyphChgCount`, `neDifKind`, `neRoadLoad`, `neSubSum`, `neSubPolyCount`); the box differs
from a tile only in membership — exact centre in the half-open box, where the diff tile also counts its
painted rim. Measured for a full 0.04° box (43.7 k cells): +3 ms change, +30 ms diff, ~0 roads; +0.15 KB.

**Empty view → notice** (`ne_glyph_fview.go`, `.glyph-fz`, the card's glass and `.sh` heading, the filter
chips' look): *no match in view · N cells*, one row per condition with its count alone in this view
("none here" names the blocker), then the ways out: **zoom out · nearest 530 m N** widens the view about
its own centre until the nearest match is inside (`fzOut`; more than 12 views away it travels instead),
**without <condition> · N here** drops the one condition that frees the most cells. It compacts, then
hides, when the card rises over it (`fzFit`); ✕ puts it away for that expression.

**Cost.** One ask per settled view (260 ms after the tile pass), aborted by the next, none in a hidden
tab, 24 answers kept in the page, `max-age=300`; ~0.3–0.45 KB gzipped (no attribution/notice body). The
server never builds for it: bins come from `neFidxPeek` (the veil tiles of the same view queued them; a
missing one → `partial_bins`, the page retries ≤ 20 × 1.5 s), per-condition counts run over the box's
cells only, `nearest` is computed only when the box has no match and reads the box's bins + the eight
around the point **if on hand** (`neFidxOnHand`: LRU or disk cache), else the in-RAM national sample
(`approx`). Nothing is written to disk. Measured: 2 ms warm, 40 ms for a 0.02° box, 0.1 s at 0.04°.
Tests: `TestGlyphFilterView` (node harness), `TestNEFilterView`.

## Result block stuck on "counting…" (2026-12-03)

Report: selection ∩ filter (a protected area ∩ a Gemeinde, `f=ht>=40`) read *counting…* until a reload. Four causes, all fixed:

| Cause | Fix | Where |
|---|---|---|
| The declared views shared the 64 MB chunk LRU with the chunks their own build reads → evicted at once; every `/ne/glyph/area` of a multi-KG unit rebuilt them (≈ 1 s warm, 22 s after a restart — past the page's 20 s deadline) | own `neViewLRU` (128 MB, `ne_store.ne_view_lru`), one build per KG at a time | `ne_change_declared.go` (`neDeclViewOf`) |
| Outline membership tested every cell against every vertex (3 s of a 4 s count over a national park) | edges banded by latitude, same formula, identical answers | `ne_ring_idx.go`, `TestNERingIdx` |
| A failed whole-selection ask was cached as "no answer" and never asked again unless the map moved | re-asked by itself (2.5 s, backing off to 20 s); the whole-selection answer that stood in for a failed view ask also fills the result block | `ivAsk` (`ne_glyph.go`) |
| The block waited for the full figures although the filter row's light count (cells · area · trees) had landed | shown as soon as it arrives, marked `…`; the full rows join it | `ivWhole`, `ivRes` |

Measured (same unit, new expression): 4.4 s → 0.9 s; a repeated ask 1 s → 2 ms.

## Tree heights that are not heights — `hr=all` (`ne_tree_risk.go`, 2026-12-28)

A tree height is surface minus terrain under the crown top; on a cliff that terrain is the cliff foot. The
observed-layer peer publishes a rule (`/trees/slope-risk`: field, two thresholds, named exceptions, released
cells). We already hold the field (`sl90`), so the rule is applied **when a height is read** — bins, blocks and
the sample stay as they are, a new rule needs no rebuild and no download.

- Rule: conditional GET every 6 h, disk copy `data/ne_mvt/slope_risk.json`, thresholds never hard-coded. Order:
  class by slope → `exceptions` (one `tree_h` entry of a cell) → `cells_released`. 255 = not rated = counts.
- View: `neFidxBin.risk()` / `neSamp.risk()` → `*neRisk` (nil = every height counts): `high`, `list`, `top`, `count`.
- `ht`, `htmax`, `hc` see reliable heights only; without a height term nothing is filtered. `hr=all` (word
  `uncertain-heights`, canonical last) switches the rule off for the expression and is sent to the peer as
  `include_high_risk=1`. On the page it is ONE switch, `unc.on` (`uncSet`, default off, `;unc` in the link when no
  height term carries `hr=all`), with one sign, a small ring: at the end of the height scale and, beside a height
  term, in the filter row. A height condition set for the first time
  switches it off again (`fltSet`): a search for tall trees starts from reliable heights. `uncF()` writes or strips `hr=all`; never edit it into `flt.f` elsewhere.
- Counts and the mean keep the trees; tallest, bands, rankings, the walk and spikes of `;spots`, *tallest near* do not.
  `trees_high_risk_n` says how many. The peer's totals already leave them out: never subtract again.
- Keys: `expr.riskKey()` instead of `Canonical()` in every cache key; rendered tiles carry the rule hash through
  `neFidxBoxState`. NEVER put it in `neFidxState` (that would rebuild every bin).
- Worker: `RISK` from `/ne/filter/fields` → `height_risk`; parity in `TestNERisk*`.
- **Measured trees** (2026-12-30; live when the document has `exceptions.min_height_m`, `neRiskRules.MinH`; without it
  nothing differs, not even the rule hash). The peer reads steep trees one by one on the 1 m terrain model and names those that
  differ from their cell, from that height up: thousands of rows, so every store finds them by index (`byBin`; `riskNear` in
  the Worker; the sorted x in `neTrsBlock.risk`). Below that height the cell's class is an **estimate for the cell**, and is
  called so (`height_risk.estimate`, the cell card, `?dbg`). One tree's class is its own `h_risk` from `/trees/bbox`, never
  computed from `sl90`: with `data-rk` on the figure the tree card asks for it with a revalidation (`trHiGet`, `trRkSet`:
  the browser's tile may be a day old) and says measured or estimated (`h_risk_source`).
- **Border trees**: once the peer's `/trees/stats` says `border_trees: true` its national sums (hexagons, stands, mosaic) hold
  some 0.06 % trees that no cell and no unit figure has. Take each figure as given: a national sum above the sum of its cells
  is right. Never test the two for equality, never scale one to the other.
- Page: one grey (`AP_UNC`, `neTrsUncertain`), thin and faint: rings are hairlines at 22 %, cells 13 % ink: they say *something is there*, no more. Switch on = height
  colours (sheet tiles `x=pu|lu|du`, `neTrsMode`); the card says *height uncertain (steep
  terrain)*, shows the LiDAR figure as a measurement, and *height is right* reports to the peer (`trHiOk`).

## Giants = 45 m and more (2026-12-29)

- Word `giants` and the preset *tree giants (45 m and more)* are `ht>=45` (was 40). Links hold the canonical term, so old ones keep 40.
- Heights are compared in 0.5 m steps: 44.75 m rounds to 45 and is in. The chip stays `≥ 45 m`; only the card of
  a tree whose own figure lies outside the window it passed says so: *counts as 45 m* (`apAs`).
- Height scale: `ts.lo` may stand at `TS_MAX` while nothing limits above (`tsLoMax`) — one pin (`.glyph-ts.top`), the
  end of the ramp behind it stays lit. Before, two pins lay on each other there and the upper one, which could not move, took the drag.
