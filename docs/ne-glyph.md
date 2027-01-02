# The landing glyph — code map

Read this before touching `ne_glyph*.go`; it replaces reading the 200 KB file. Narrative and
decisions: `docs/ne-change.md` §6a–6c, time strip + ageing §6e; subsidy layer: `docs/invekos-subsidy-layer.md`.

## Files

| File | Holds |
|---|---|
| `ne_glyph.go` | Go: res-7 frame (`neGlyphFrame`, `neGlyphLoadFrame` from `data/ne_glyph_austria_r7.json`, hex fit `neGlyphHexFit`), per-cell aggregate from the reports scan (`neGlyphAgg.add/fold`, `neGlyphBuild`), the SVG (`neGlyphSVG`: `g.dt` dot paths `.e .h .n .o .ch .ca .c` as `M x y h0` strokes, bucketed opacity), the JSON (`neGlyphJSON`: `cells[] = [x,y,chunks,passes,reports,age,obs,chg,kg,bands,cand]`, `kg_codes[]`, `proj{}`), KG search index (`neGlyphKGIndex`). Then the page: `neGlyphHTML()` (figure, tool bar, view bar), `neGlyphCSS` (one string, ~150 lines of rules), `neGlyphScript` (one IIFE, ~800 one-line functions; see map below). |
| `ne_glyph_tile.go` | Full resolution: `neGlyphLODs` `{0.025°,40px}` `{0.01°,100px}` `{0.1°,10px}` (indices 0/1/2; LOD 1 = nearest), `neGlyphTileGeomOf/poly` (hex → tile pixels via `neGlyphProj`), `neFillPoly` scanline, `neGlyphTileRender` (switch on view: base / `obs` / `tree` / `chg` / `sub` / `subc`), `neGlyphTileMeta.String` → `X-NE-Tile`, `handleNEGlyphTile` (LRU `ne_glyph_tiles` 64 MB, key `view/lod/i/j[/day]`, meta trailer joined to the PNG), `handleNEGlyphCell` (lon/lat or `cell=`, public cell doc + `pic_obs` [+ `sub` with `sub=1`]), `handleNEGlyphKG` (KG outline at res 12). |
| `ne_change_passes.go` | Passes per KG / national (`passes`, `table`, `neChangeWin`/`neParseWin`, `cumWin`), `/ne/glyph/passes`; `ne_glyph_tile.go` ages chg tiles (`neGlyphAgeScale`, `neGlyphChgIdx`). |
| `ne_glyph_sub.go` | Subsidy layer: peer fetch + LRUs (H3 bins, overview, IVP1 outline bins), `v=sub|subc` painting (bins + outlines, one cut at every LOD, `docs/invekos-subsidy-layer.md` §LOD 2), `/ne/glyph/sub` overview, `neSubCellAt`. |
| `ne_glyph_dif.go` | DIFF overlay (`v=dif`, LOD 0/1): declared row vs observed row of the same cell, today — `neDifStatus` (ok/edge/mixed…), `neDifKind` (the three corroborated kinds of ne-change.md §6d, `raw` lifts the corroboration), `neGlyphDifRender` (solid / chequer / ring, one hue `neGlyphDifRGB`), `neGlyphDifMeta` → `;obs=;dif=k1,k2,k3;cmp=;[raw=1;]als=y0,y1;mix=`, the lidar epoch table `neDifAlsOf` (the observed-layer peer's `kgs?fields=codes,als`, one conditional GET per hour — `If-None-Match` with the peer's ETag, a 304 keeps table and stamp, `neDifEpochStamp` in the tile key, `no-store` until loaded), `neGlyphPicDif` (cell doc `pic_dif`), `NEGlyphDifStats`. |
| `ne_glyph_roads.go` | ROADS overlay (`v=rd`, LOD 0/1): OSM roads + rail from `data/osm_proximity.db` (`osm_lines` cat road/rail, the same rows `/api/v1/osm/geometry` serves) drawn server-side — `neRoadClassOf` (major · road · minor=service/pedestrian/living_street/busway dashed · rail), `neRoadInk(cls, attr, lod)` the ONE place class + per-line attributes become ink (`neRoadAttr.Remote` = mean remoteness 0–100 of the chunk's vertices from `remoteGridGet()` → `neRoadRemoteGain` .5 + r/100 on alpha (clamp .92) and + ≤ .5 px width, roads only; −1 = grid not ready → class base; each line's weight rides in the coverage via the stroke's `gain`, one composite per class), `neRoadStroke` signed-distance AA stroke with max-blend coverage (joins never darken, dashes cut along the arc with soft ends), `neRoadComposite` src-over, passes casing → minor → rail (+ white ties at LOD 1) → road → major, `neRoadQuantize` → 256-colour palette (32 alpha × 8 ink/casing mixes; ~75 KB a dense LOD-1 tile vs 360 KB NRGBA), meta `;rd=;rdc=major,road,minor,rail;km=` (`clipLenM`: length inside the box so tiles add up) `;rm=;rmb=<25,25–50,50–75,≥75 km` (length-weighted mean / bands of the roads' remoteness, absent until the grid is ready), 204 `down=1` without the db. Achromatic by design (colour-blind safe); `ne_glyph_roads_test.go`. |
| `ne_glyph_subpoly.go` | Subsidy outlines at LOD 0/1: IVP1 decoder (`neSubPolyParse`), bin units → tile px (`neSubPolyMapOf`), `neFillRings` (even-odd, holes, active edges) / `neStrokeRings`, `neGlyphSubPaintPolys` (declared fills / change fills by kind + Schlag counts), `neSubSchlagAt` (cell card). |
| `ne_glyph.go` `linkSafe` · `copyLink` | The COPIED link (and every `?f=` the export menu mints, and the envelope's `link`, `neStatsLink`) percent-encodes `< > \| " '` and spaces — mail clients and messengers stop linkifying a URL at `>` (Gmail cut `…f=as=s,sl>=11.3…` after `sl`). The hash in the address bar stays readable (`fltHashEnc`), both forms open: `applyHash` decodes `f=`, the server unescapes `share=`/`f=`. |
| `ne_glyph.go` `hashTokens` · `applyHash` | SHARE LINK PARSING is lenient by design: tokens are read one by one, every token the page understands applies, the rest is dropped and named once (`showHint` *link: ignored …*, `dbg: hash dropped`) — never the whole link. `hashTokens` normalises `#`, `#!`, `#/` prefixes, a fully percent-encoded hash (`%3B`, `%3D` — messengers do that), `&` as a fallback separator, blank and duplicate tokens (the last wins). Per token: keys case-insensitive, `kg=` pads to 5 digits, `pt=` takes integers and `lat,lon` the wrong way round (swapped when that lands in Austria; outside Austria dropped), `pn=`/`q=` decode `+` and survive bad `%`, `h3=` any case, `adm=` any case, `z=`/`at=` zoom clamped to `HI_ZMAX`, `ortho=`/`roads=` clamped 0.1–1, `t=` malformed drops only `t=`, `v=`/`v=d`/`v=lu` = declared, `f=` incomplete terms are completed, `f=off:<expr>` lands as a held (switched-off) filter (ne-filter.md §1d). `pn` without `pt` is dropped. Only a link with nothing usable returns false. |
| `ne_glyph_export.go` · `api_ne_stats_unit.go` · `ne_mvt_jobs.go` | EXPORT: the link button is a split control `.gt-kk` = `.gt-k` (copy the share link, unchanged) + `.gt-kx` ▾ (menu `.gt-xm`, a small popover — left-anchored on desktop, right-anchored ≤ 640 px — with two rows and a URL line: EXPORT JSON · CSV (download) · flat · Sheets formula `=IMPORTDATA(…csv)`; QGIS `tiles` (copies the MVT URL) · `PMTiles` (archive link, z 9–14, of the selected KG/area via `share=` or else the current view via `bbox=`; `xArchMB` = km² × 0.17 MB (measured 0.15–0.17) is the size shown in the title); optional key field, localStorage `ne.key`, appended as `&key=`). Every unit entry is a LINK to `/api/v1/ne/stats/unit?share=<unitHash()>&format=…&src=glyph` — `unitHash()` keeps only `kg= h3= adm= pt= f=` of `curHash()`, so the export is the share link rendered by another endpoint (`docs/stats-envelope.md`). **Without a unit the table covers the current view** (`xUnit()` → `bbox=<xViewBox()>[&f=]`, label *the view*; beyond `XBINS`=48 bins of 0.025° the server answers from the national sample and the label reads *≈ the view*). The PMTiles link offers every cell (z 9–14) up to `XKM2`=1 500 km² (the server's `nePMTMaxKm2`), farther out the z ≤ 11 *overview* archive of the view (`maxz=11`, any area); the QGIS row works anywhere, and with a filter on, `xF()` puts `?f=` on the tile URL and `&f=` on a `bbox=` archive (a `share=` archive carries `;f=` already) — QGIS and Excel see the veil (`docs/qgis-layer.md` §Filtered layers, `docs/stats-envelope.md` §6). Open menu = `;export` in the share hash (restored by `applyHash`). `xOpen` measures: when the bar sits in the lower half (full screen, phone keyboard) the menu opens upward (`.gt-kk.up`) and is nudged inside the viewport. **File names** (`ne_export_name.go`, `neExportStem`): every file is named like the recent list labels the view — `umfeld-at-<cells|stats>-<view-KG-Gemeinde | KG-code-name | Gemeinde-… >[-observed-change-diff-trees-relief-photo-roads-subsidy][-f-<filter>][-z9-14]-<day>.<ext>` (ASCII-folded; JSON/flat carry it as `inline` so *save as* gets it too; the zip's inner files share the stem). **Every export click also lands in the recent list** (`vpKeep(ex)`: a `view` entry for the current hash without `;export`, whatever the zoom or selection; `it.ex` = the formats, shown as *exported .qgs CSV* and kept when a later dwell refreshes the entry). Nothing fetches on open; the endpoint counts (`export_gate.go`, line `export_gate` on /debug/inflight). **Link tokens** (`export_link.go`, docs/accounts.md §Link tokens): no href, copied string or file holds the key — `xTok` asks `POST /api/v1/token` (key in a header) when the ▾ is pointed at / the menu opens, `xK` appends `lt=`, `xTokWait` holds a click that beats the answer; the key field (`key […]`) stays, masked. **The box** (`xBox`, state `xb`) shows what it copies: at rest the *link to this view* (`xLink` = share link without `;export`, plus `;key=<key>` in the fragment when this browser holds one — the activation link of `xTake`, said in title and hint; an upload in view → its share link via `copyLink`, no key); a mouse resting `XBD`=170 ms on a format, or keyboard focus on it, turns the box into that address (`xBoxS`, with `lt=`), leaving the menu turns it back; touch has no hover, the box is the view. |
| `ne_glyph_treerep.go` · `ne_glyph_treematch.go` · `api_tree_report.go` | TREE REPORTS (observed-layer peer contract 2026-11-11): the tree card is one flow — `species` (one-tap chips: recents, one species of the model class, common Austrian trees, `other…` = dict search — **species search** `trSearch` (`ne_glyph_treematch.go`, pure, `TestGlyphTreeMatch` over `testdata/tree_taxa_rev2.json`): the peer's dict rev 2 rows `[taxon,de,en,class,rank,codes,alt]` in rank order; German / English / scientific names, other names, forestry + EPPO codes, Latin abbreviations `P. abies` · `PiAb` · `PicAbi`, the peer's normalisation (ß, umlauts also as ae/oe/ue, × , hyphens/dots/spaces), one or two typos as a last resort; order = match step, then `trPri`: named on trees in view → the reader's recents → named ≥ 3× nationally (`/trees/taxa/top`) → rank; **no species yet** (2026-12-14) = a muted `—` in the value's place (as the empty dbh; `button.nil`) followed by the guesses as questions — faint, each with a `?`, no boxes (`button.gs`; boxed they read as equal buttons, plain as the tree's species); `other…` turns the dash into the search box with × and leaves the SAME guesses in the same order under it until a key is pressed (`trOpts`; none marked, Enter on an empty box takes nothing), then the matches — the chip Enter takes carries `↵` (↑/↓ move it), a chip names the matched code/other name in grey when the shown name did not match), `height` / `dbh` (one row each in the card's label column, `.rw.mr`, equal steppers under each other at every width; typing one hides the other, `set` beside the input, methods on the line below; steppers − / + in 1 m / 1 cm, the number opens the keyboard prefilled with what is known; step taps rest 1.3 s then ONE report, with `too_tall`/`too_short` batched when ≥ 2 m and ≥ 10 % off the LiDAR height), the **`today` row** (`trToday`, every tree card, collapsed too — built like the species row: muted one-tap chips `looks right · felled · not a tree · other…`, `other…` = the full list in two lines, once said the word itself in bold and a tap reopens the list with it marked = tap again takes it back). Two kinds of answer in it: a **state** since the flight on a real tree (`state`: felled=`logged` · windthrow · burnt · dead, standing · broken · infested · gone · still standing — the list is the peer's `taxa/dict` `states.values`, `standing` only offered against a reported state; `{identity,state}` → `tree{state,state_date}` onto the row without a refetch, `state:null` takes the reader's back; `when?` beside it = an optional date kept as precise as entered, `2025` · `8.2025` · `14.8.2025` or ISO → `YYYY[-MM[-DD]]`, `trWhenParse`, never future; a changed tree's ring is struck through once in `trDraw`, still selectable; the delta poll keeps state-only trees) and a **wrong apex** (flags: `looks right`, `not a tree` = this apex alone, `{lon,lat,claim:spurious,observed{h_m}}`, no `expected`; `linear` = a straight chain of false trees, mostly a power line the LiDAR picked up — ONE flag near its middle with `expected{absent:true,hint:"linear"}`, the term stays *linear* because it trains the peer's detector; `misplaced` in the expanded card; **`same tree`** (in `other…`) = a second top of a big crown: `trSame` lists the apices whose crowns touch (`trSameList`, ≤ 25 m, nearest five) — one → sent at once, several → the footer asks `same tree as — tap its ring, or` + chips, the candidates lit on the canvas, a tap on a ring answers (`trPickTap`, hooked in the tap handler). The flag goes on the LOWER of the two, `{lon,lat,claim:spurious,observed,expected{absent:true,hint:"crown",of:{lon,lat[,tree_id]}}}`; if that is the other apex the card moves to it. Drawn as the dotted ring + one hairline to its tree (`trTie`, from `/flags` `expected.spurious.of`, everybody's), peek word `trFlagWord`. **Note**: one public line per tree (`trNote`, chip `note…` at the end of the `today` row, `maxlength` = the peer's `limits.note_chars`, else 280, e-mail/phone-like text refused); `{identity,note}` / `note:null`, read from `note` in the bbox blocks, the delta and history). **Hidden rows**: a chain the peer already hides (`/flags` subject with `expected.spurious.hint=linear`, no apex within 3 m) is a row of its own (`kd` 4, `trLinRow` from `apFlags`), drawn as three faint points; its card (`trLinCard`) has one chip `real trees` → `{lon,lat,claim:looks_right,note:"auto-linear <id> wrong"}` (id read once with `group=report`), toggle + undo like any flag; it never enters a share link. Expanded card only (`.xo`): `misplaced`, versions/history (method, date, state, `by`) and withdraw. **Undo**: after every send the footer carries a muted dotted `undo` + lucide undo-2 icon (`button.u`, `data-a=un`) directly behind the words, collapsed card too; `trUndo` is ONE step back at the peer. In full screen the card folds by itself (`MN_AUTO`): a send re-arms the clock at the answer and the undo carries it as a draining hairline (`button.u .cd`, `mnCd`); a folded card shows the chevron only (no ×: it would deselect the tree). **Slow loads**: a late cell answer never replaces a later pick (`hi.pkN`), a cell pick cancels a link's pending tree (`hi.want`), a partial apex tile only pins the exact tree (≤ 0.5 m), and a pinned tree whose tile reloads is re-bound to the new rows (`hi.re`, `apRe`). Tree sends (`reported — thank you`, `already reported`, `tree added`, `already added`, and a `withdrawn` that wrote a version) → `{identity, retract:"last"}`: the peer hides the reader's latest version, the one before is current again (latest was the add → the tree goes, `trGone`; latest was a withdraw → it is taken back, the tree is the reader's again); a `too_tall`/`too_short` flag that went out with the measure is withdrawn in the same batch. LiDAR flags (`flagged · …`) → the same `{lon,lat,layer,claim,reporter}` with `retract:true` (`trFlagBack`; always with layer + claim — a bare `{lon,lat,retract}` is a tree withdraw); the pressed chip in the `lidar` row is a toggle (tap again = withdraw). `trTally` applies the peer's `tally` (state AFTER the write; n 0 = mark gone). Answers: `✓ undone` / `✓ flag withdrawn`, no second undo (one step per send); 403 `not_yours` → `not your report/flag — nothing withdrawn`. History shows `undo of vN` and dims the hidden version. `withdraw` (expanded card) stays `retract:true` = everything the reader said. Hold the map (`pressTracker`, `neGlyphPressJS`: 500 ms still within 10 px, one pointer, fires on the timer with the START point — time + movement decide, never the hit target; `TestGlyphPressTracker`) or right-click = the tree is ADDED at once at the pressed spot (`claim:missing`, `client_id` UUID, nearby median height as `estimate`, DBH empty) with `undo`; a hold ON an existing tree still drafts there but does not send — the card offers `this one` (open that tree) / `second stem here`; a short tap is untouched; 409 near an apex → `this one` / `second stem here`; 409/404 candidates → chooser. Every POST goes through the relay `POST /api/v1/trees/report` (adds `X-Reporter-Key` from `UMFELD_PEER_OBS_REPORTER_KEY`, forces `layer=trees`, default `claim=tree`, 1 r/s burst 10, ≤ 50 items; counters on `debug/inflight` → `tree_report`). Reads stay direct at the peer: `trees/bbox` blocks `user`/`added`/`reported` (`trIngest`), delta `trees/taxa?since=` every 45 s (`trSync`), `taxa/dict`, `taxa/history`. **Marks on the map** (`trDraw` → `trInk`, one vocabulary, always at the tree's own crown radius — the ring `apDraw` gives it, at every zoom — paper white over a soft paper halo, never a dark rim, no red): solid ring = named, measured or confirmed · dotted ring (`trDots`) = in doubt (no LiDAR apex, or the apex reported wrong) · **centre dot = yours** (`TR.mine`: tree ids, `client_id`s, positions, and `f<lon,lat>` for flags, written by `trTally`) — others' marks are the bare ring · one stroke = changed since the flight. `trKey()` adds the signs on screen with counts to the legend's trees block (`.trk`). `neGlyph.treeDraft(lon,lat)` = the hold without the send. localStorage: `neg-tr` (my trees), `neg-sp`, `neg-tm`, `neg-trh`. |
| `ne_glyph_upfind.go` · `ne_glyph_upload.go` · `coord_parse.go` | UPLOAD + POSITIONS (`docs/uploads.md`): paper clip `.gt-u` + status `.gt-um` in the find box (`neGlyphUploadBtn/CSS/JS`), `upGo` (gzip, XHR progress, `.upl/.upw/.upe` on the tool bar), `upSub` in the page's `fetch`, `upNest` card line, `upLink` (the link icon mints + copies the share link); `crdItems`/`crdAsk` put a typed position first and alone in the list. `fitPl`: after a fly to a selection (`fitBox(side)`) the card is placed again and steps aside if the selection landed under it. |
| `ne_glyph_filt.go` · `ne_glyph_fidx.go` · `ne_filter_expr.go` · `ne_glyph_filter.js` · `api_ne_filter.go` | FILTER (`docs/ne-filter.md`): the funnel button `.gt-flt` after the find box + the chip row `.glyph-filt` (`neGlyphFiltBtn/HTML/CSS/JS`, spliced into `neGlyphHTML`, `neGlyphCSS`, `neGlyphScript` before `applyHash()`); the per-0.025°-bin index `fidx` (NFX1: IJ runs + planar u8/u16 columns, header polynomial IJ → viewBox, `neFidxBuild` from NE store + observed-peer cells + INVEKOS h3 + Natura 2000 + OSM distances + chunk log; LRU `ne_fidx` 48 MB → disk `data/ne_fidx/<state>/` 2 GB → build; `handleNEGlyphFidx` ETag `"<state>-<plane>"`, `neFidxWarmLoop` warms bins the tile handler saw); the grammar twin (`neFiltParse/Canonical/Words/Eval`, mirrored byte-for-byte by the Worker — `TestNEFilterJSParity` runs both over one synthetic bin); the Worker (parse · evaluate · `k` BFS; holds bins for tree points and the card/peek `at` — since 2026-11-03 the veil itself is the **server tile** `v=flt&f=` (`ne_glyph_flt_tile.go`, ring `neGlyphFltBleed` painted with the neighbours' cells, `FLT_BLEED` on the client) loaded by `hiTile` like any layer at every LOD, hover peek line `fltPeekLine`); near full zoom the veil is a **vector** tile `vec=1&sp=` and base/obs tiles come supersampled `ss=2` (`hiSS`/`hiResample`, ring twins `.cur.g`/`.hov.g` — `docs/ne-filter.md` §12); the agent endpoint `/api/v1/ne/filter` + `/filter/fields`. **Overview preview** `ne_glyph_fnat.go`: `/api/v1/ne/glyph/fnat?f=` folds `d`/`o`/`chg` terms over the national res-7 table (`ne_mvt_nat.go`) → `share[]`/`n[]` per frame cell; the page veils the res-7 dots and hex faces by share while full resolution is off (`fv*` in `neGlyphFiltJS`), other terms are named in the readout as "at full resolution". · **§8 national sample** (`ne_mvt_samp.go`, `ne_glyph_fnat.go` `neFnatSample`/`neFnat9`, page `fv9*` + `fvLegend`): every term folds at every zoom from the 1-in-49 sample, res-9 veil in the mid band, only a bare `k>=` says zoom in · **§9 tree figure** (`ne_tree_h.go`): apex height lists from the peer's bins (`tree_h_n`+`tree_h`; tree mode = the peer serves the column, the lists of a block arrive by a detached fetch and never hold the veil — tile meta `late=`, readout `· trees …`), `v=flt` meta `trees= tx=`, readout exact inside the height term when every tile has lists, else ≈ from the sample · **§9a `ht` = a tree of that height** (any apex in the window, `htmax` = the tallest-tree rule; Worker plane `p=th`, `apKeep` quantised to 0.5 m so the overlay draws exactly the counted apices) |
| `ne_glyph_fview.go` · `api_ne_filter_view.go` | FILTER VIEW (`docs/ne-filter.md` §13): view-exact figures for row + legend from `/ne/filter?view=1`, the *no match in view* notice (`.glyph-fz`), `fzOut` zoom-out to the nearest match; hook `neGlyph.filterView()` |
| `ne_glyph_where.go` · `ne_glyph_dbg.go` · `ne_where.go` | **WHERE panel (`?dbg`) = `GET /api/v1/ne/where`** — top-right `pre.glyph-dbgw` naming the spot under the pointer for peer triage (an observed-layer seam, a wrong class). The panel's body is the **text of `/api/v1/ne/where?pt=&share=<curHash()>&ar=<vb.h/vb.w>&format=txt`** (`neWhereText`), verbatim — what a person reads an agent curls; the page prefixes only its client facts (viewBox xy, live z/lod/full, the doc it holds under the pointer) and the curl line. The endpoint (`handleNEWhere`, public, no-store): point from `pt= lon=&lat= cell= share=` (share = the hash, a full URL or a percent-encoded one; `neWhereParseShare`: pt > at= centre > h3 > cell=x,y > kg), the view from `at=`/`z=` (`neGlyphUnproj`, LOD thresholds mirrored in `neWhere*` consts — keep in step with `HI_LOD0/HI_LOD1/ZMAX0/HI_MIN`), the cell block `neGlyphCellDbg` + `neCellDoc` + `pic_obs/pic_dif`, the fidx row (`neWhereBinRow`: lattice lookup, one cgo call; `neWhereVals`: every catalogue field as value/raw/source, `ht_list`), the peer's cells block from `neFidxSrtmBlk` (LRU only, never a fetch), the filter verdict per term (`neWhereTerms` = `neFiltTermFn` on the row) and the view's matches nearest first (`neWhereMatches`, box clipped to 0.1°, `n` ≤ 200), peer + own URLs. Hover follows (220 ms), click pins, Esc unpins, click on the panel copies; `window.neGlyphWhere(lon,lat)` pins from the console and returns the curl URL. Documented in llm.txt (§ glyph endpoints, §7a'). |
| `ne_glyph_warm.go` · `opn` in `ne_glyph.go` | WARM (§warm below): shared links (link icon clicked) replayed after a restart so copied links stay fast — the link icon beacons the hash + the last two minutes of glyph GETs; a direct open adds its first 25 s of glyph GETs for its device class. Old text: the page beacons its first 25 s of glyph GETs on a direct open (`POST /api/v1/ne/glyph/opened`, no `?trace`/`?dbg`/`?warm`), the server keeps ≤ 150 hashes × 2 device classes × ≤ 500 URLs 30 days in `data/ne_glyph_opened.json` and replays them 30 min after start as `ua=umfeld-warm`. |
| `ne_glyph_test.go` | Hex fit, SVG shape, tile meta, word ban is in `api_ne_public_test.go` (`TestNEPublicWordBan` scans `ne_glyph*.go`). |
| `api_docs_public_ne.go` | `llm.txt` NE section: glyph endpoints + the landing inventory §1–9 (share-link grammar §7, scripted checks §7a). Update with every behaviour change. |
| `api_license.go`, `api_docs_public.go` | Sources `ne`, `invekos`, sibling services, footer. |

Routes: `api_ne.go` switch `rest == "glyph" | "glyph/kgs" | "glyph/tile" | "glyph/cell" | "glyph/kg" | "glyph/sub" | "glyph/fidx" | "glyph/filter.js" | "glyph/opened"` (+ `filter`, `filter/fields` before `neParseReq`, own `format=` vocabulary);
public via the `/api/v1/ne/` prefix + `publicAllowListGolden` (`api_tiers_test.go`).

## Page anatomy

Tool bar `.glyph-tools`: find `/`, recent (places · cells · filters · dwell views: `vpKeep`, 15 s after the last state change while zoomed in, whole hash stored, restored through `applyHash`), link, full screen (no separators between them) · status
slot `.gt-n`. Recent (`neg-hist`, localStorage, 10 rows) keeps places (KG · admin · point · cell · res 12)
AND filters: every expression the Worker accepted lands as `{k:'f',f:canon,n:words}` (the build-up steps
collapse into the finished one, prefix rule in `pushHist`); a tap on a filter row re-applies it (`fltSet`). The list shows where one has BEEN: what is on screen now (the view, the active filter, the selected KG/area — `vpCur`) is stored but not listed; a view appears, stamped with the moment of leaving (`vpLeft`), once the reader moves on, and leaving through the list keeps the view one left (`goHist` → `vpKeep`). Kept views carry no `;screen` (`noScr`) — going to one keeps the frame one is in. The list is placed by `boxSide()` (`.lft`/`.up`, `--gl-h` = room left on screen, never past the right edge); long kinds are shortened in the chip column (`HKIND`: N2000, Land). The full-res button `tD` (`.gt-d`) is still wired (busy spinner, aria state, soak)
but `hidden`: full resolution is automatic (`hiAuto`), the status slot took its room.
**In-view note / card** (`iv`, `ivNote/ivShow/ivPlace/ivClose/ivToggle`): with a **floating** card
(desktop) nothing picked meant no legend at all. Once the tiles are in, the loading note in `.gt-n`
settles into `ⓘ in view · 9 706 k cells` (`.gt-n.iv`, lucide info, a button; the bar's switch says declared / observed; under a filter it is `ⓘ in view` alone — *One home per figure* below; away while a unit's card is open, `ivCardUp`); tapping it
opens the in-view legend as the floating card in that corner (`.glyph-tip.iv`, no grip, dock + × kept)
and the note steps away while the card is up; ×, Esc, dismiss close it and the note returns. Nothing
shows before the picture is complete (`hi.left || hiLeftBy()`); once up it stays through pans. Hover
cards take the spot and the in-view card returns in `hide()`. Dock ⇒ the sheet (carries the legend
itself), float back ⇒ in-view card again. Share token `;info`. Phones / `;below` (docked) never see
the note. Hook: `state().info`, `state().infoNote`, `info(true|false|undefined=toggle)`.
`change` and `diff` carry a `.gt-t` word after the icon under the same rule as find's label (phones /
coarse pointers show it, a desktop bar is icons only). View bar `.glyph-view` (`gv`) = **profile** radio pair `.gv-p` (`declared`
`.gv-b[data-v=""]` · sep · `observed` `.gv-b[data-v=obs]`) · gap · **overlay**
toggles `.gv-o` (`.gv-t.gv-chg` lucide *activity* (a pulse = change over time) · `.gv-dif` lucide *git-compare* (two sides of one cell) · `.gv-sub` tractor · `.gv-tree` · `.gv-relief` · `.gv-ortho` lucide *earth* (the photo) · `.gv-rd` lucide *route* (roads); the two opacity popovers `.gv-op.gv-op-ot` / `.gv-op.gv-op-rd` sit in `.glyph-side`, absolutely positioned, never in the flow, one `mkPop` factory drives both);
`aria-pressed`, `off` = cannot show at this zoom, `busy` = pulsing while its tiles load; the profile
words trail dot loaders in the 2ch slots). Card `.glyph-tip` (`tip`, `inner`): floats
(`--float:1`) or docks (`.dock`), `.open` shows the `.dt` detail blocks; rows `.rw > .lb + .vl`
(label / one-line value, `…` by `text-overflow`), legends `.lg` of `.it` items with `sw()`
swatches, bars `.pb` of `seg()`, notes `.nt` (`.kv` figures, `.mut` muted, `.dx` indented),
section heads `.sh` (`.lg12` = in-view legend block appended to every card).

SVG layers (bottom → top): `.hx` hex-face tiles (built client-side at zoom ≥ 1.7, `buildHex`,
one `<g data-b>` per 560-unit tile with paths `.h .n .e .o .ca .c` [+ `.s`]) · `.dt` dots ·
`.hi` full-res group (`hiLayer`: [`<g class="ov ov-ortho">` the photo, inserted first by `otLayer`,] `<g class="b">` base, then one `<g class="ov ov-<v>">` per overlay
view in z-order `obs chg dif sub subc rd rel tree`, each with three LOD sub-groups `data-lod=0|1|2`,
stacked 2 → 0 → 1) · selection veil / outline · cursor hexagon `.c12`. Classes on `svg.glyph`:
`v-obs` (profile) `v-chg v-dif v-sub v-rd v-tree v-rel v-ortho` (overlays, independent) `hi hi-near on` (`hi-near` =
LOD 0/1 in use, set by `hiCull`).

## View model — one profile × any overlays

The picture is **one required profile** (what fills every cell) plus **independent overlays**
(marks on top). A toggle never changes the profile and never moves the view; what cannot show at
the current zoom fades (`off`) and stays in the link. State: `view` (`'' | 'obs'`, the profile) ·
`cg.on` change · `df.on`/`df.raw` diff · `sb.on` subsidy · `hi.tree` trees · `rl.on` relief. Everything else (CSS classes,
bar, hash, legend, card order, tile wants) is derived — `neGlyph.state()` returns
`{profile, overlays:{change,diff,subsidy,trees,relief}}` and `dbg` logs every `set*`.

| | **declared** (fill = declared use, `bev`-first) | **observed** (`;v=obs`, fill = the observed-layer peer's use over the declared fill at .3) |
|---|---|---|
| *(none)* | all LODs · legend: `in view · declared` + use bar | all LODs · `in view · observed` + use bar + "n % of the cells observed" |
| **change** `;change` · key `c` | ✓ O·2·0·1 — **proportional symbols** over faded `.h` (2026-12-08): size = res-12 cells changed in the res-7 cell, five classes 1–2 · 3–9 · 10–29 · 30–99 · 100+ (`chgB` = `neGlyphChgBucket`; dot diameters `CHGD`/`neGlyphChgDia`), solid dot `.c` = confirmed, hollow ring `.ca` = candidate (`chgRing`/`neGlyphRing`, radii `CANR`); hex faces above `HEX0` carry the same five classes as fill opacity (`CHGB`/`CANB`); **no halo** (`.ch` is emitted by nobody) and no key on the map — the strip's `● confirmed · ○ candidate` line is the legend; ageing (`--age`) applies to dots, rings and faces alike; tiles `ov-chg` over the base at **.4** | ✓ O·2·0·1 — dots `.c` over `.o`; tiles `ov-chg` over `ov-obs` at **.4** (base stays .3) |
| ↳ change **under a filter** | with a veil on (`v-flt` / res-9 sheet) `chgZ()` (`ne_glyph_filt.go`) lifts `ov-chg`+`ov-dif` above `ov-flt`, like the tree rings, under a drop-shadow halo; only when the expression asks about change itself (`fltUsesChg`, `chg=…`) is the tile asked with `f=<expr>` and paints only the matching cells (server: `ne_glyph_flt_match.go`, the fidx bin's own mask; a pending bin shows its cells and the tile is `no-store`) — a tree/slope filter leaves every mark. Marks are grown to ~5 screen px with a dark 1-px rim like a tree ring (`neChgGrow`, `neGlyphIdxChgHalo`, nearest-mark colour): always at LOD 2 (a res-12 cell is 2 tile px there), at LOD 0/1 only while downscaled (`hl=` = the veil's `fltHL`, tile px per screen px > 1). Tile key `chg/<k>[~win][~f<expr>][~h<hl>]` (`chgKey`). Hillshade `ov-relo` sits right over `ov-obs`, under every overlay. **No window = full tone** — ageing (`tlAge`, `neGlyphAge`) applies only inside a window / while the strip plays. | same |
| ↳ loading hint | `hiStatus` → `hiLeftBy()`: `loading · declared 12 · change 27 · relief 4 · photo 3 …` — every tile view in flight (`hi.tiles` with `!ok`) plus the ground sheets by name (`gdOwed`: relief or ground, and traces / slope / height — asked, being worked out, or not yet in the picture; each bounded, nothing counts for ever) and the photo. **Away from full resolution the same note** (`ldFar`) names what is owed there, and close in what rides beside the tiles: one list, `ldRaw` — **a new layer adds its line there**. Named only once owed for 250 ms; one timer (`ldTick`), started by the page's own `fetch`, gone when nothing is owed. `TestGlyphLoadNote` | same |
| **subsidy** `;subsidy` · `s` | ✓ O (res-7 dots/faces) · 2·0·1 Schläge as drawn (`sub`, fill dimmed .8), the same tile rules as the profile at every LOD (auto-on, under-LOD cull, eviction, fail-soft; never `off`). **With change: variant `subc`** (new / redrawn / gone vs 2024) | ✓ same rules; `ov-obs` dims like the base does (.8) |
| **trees** `;trees` · `t` | ✓ every zoom — crown rings topmost at 0·1; all of LOD 2 the **cell sheet** (`v=tree&x=` tiles, one hexagon per cell with a tree top, §Trees at full resolution); full resolution off the **stand sheet** (§Trees far out) · *was: forced the observed view* | ✓ same |
| **relief** `;relief` · `r` | ✓ every zoom (below full resolution in the ground's own home, §The ground far out; weight eases to ½ past 300×) — hillshade blended over every fill, under the trees | ✓ same |
| **diff** `;diff` · `;diff=raw` · key `d` | ✓ 0·1 only (`off` below 110×) — magenta marks where the register and the LiDAR disagree about the same cell (ne-change.md §6d, the three corroborated kinds; `=raw` lifts the corroboration): solid *structures declared · none in the LiDAR*, chequer *structures in the LiDAR · none declared*, ring *declared forest · currently no trees*; `ov-dif` over the base at **.4** (like change); legend head = lidar epoch as an age | ✓ same over `ov-obs` at .4 |
| **time** `;t=` · keys `< >` space | ✓ with change at every LOD — the strip under the view bar (one calendar timeline of bars, pass chips filter it, play button left of the track — ne-change.md §6e), chg tiles/paths windowed and **aged** (fresh hue → ash, floor .18, scale = min(history, 1 y)); play = day-by-day at level 2, paths only, tiles/card/legend catch up on pause (ne-change.md §6e) | ✓ same over `ov-obs` |
| **land-use weight** `;dec=<0–1>` · `;obs=<0–1>` · `Shift V` | ✓ every zoom — a slider on the words *declared* / *observed* (§Opacity panels; `ne_glyph_lu.go`). *auto* = the map's own rule (`--bop` × `--otf` × `--rtv`, a covering ground, the tree heights' ground), the slider shows it live; dragged = exactly that weight, one per profile, whatever else is on (`svg.lu-m`, `--lud`/`--luo`). By hand over a covering ground mode the ground sheet goes below the land use (`relLift`), and `.thg` goes. A filter over a bare page keeps at least .35 (`luMin`), so its answer stays apart from the veil. The tree finder keeps its own weight. No token = auto |
| **photo** `;ortho[=0.1–1]` · `o` | ✓ every zoom (far out: §The ground far out) — basemap.at orthophoto **under the base** (`ov-ortho`, first child of `.hi`), weight = auto (.5 alone, more with marks, §Opacity panels) or the reader's: ≤ ½ the photo just fades in beneath the cells, past ½ the profile fills step back (`--otf` on the svg → `filter:opacity()` on `.b`/`.ov-obs`, .35 at 1) so it reads through; `saturate(.8)` keeps the data colours in front. Panel: §Opacity panels | ✓ same under `ov-obs` |
| **roads** `;roads[=0.1–1]` · `w` | ✓ every zoom (far out a national drawing, §The ground far out) — OSM roads + rail (`v=rd`, `ne_glyph_roads.go`) over the fills, change, diff and subsidy, under relief and trees: one quiet warm-grey ink, wider = higher rank, **darker = more remote** (ink weight from the 250 m remoteness grid, `osm_remote_grid.go`: ×.5 in a city centre … ×1.5 in the back country, + ≤ .5 px; rail and casing untouched; no hue → colour-blind and greyscale safe), dashed = service ways, white ties = rail, a pale casing under every line so it reads on a dark fill or the photo; whole-layer weight = auto (.7, .85 over the photo) or the reader's; looks *roads · roads + names · names* (§Opacity panels) | ✓ same |
| **my position** (no token) · `l` | all LODs — the browser's Geolocation (`watchPosition`). **The marker is HTML over the map, never in the SVG** (`.glyph-lc` > `.lcm`: `.lch` accuracy disc, `.lcb` compass beam, `.lcp` pulse, `.lcd` dot; 2026-11-24, field trace of an Android WebView at 4000×: a dot gliding and a pulse animating inside the SVG repainted the whole full-resolution sheet — a 260 ms long task per fix, 300 ms frames, card and bar flickering). Rules that keep it free: `.lcm` moves by `transform` only (one small promoted layer), the disc is one 200 px circle *scaled* (never resized), the pulse is three rings then still (`lcPulse`: first fix, pin, recentre), `lcCal` reads the SVG's screen matrix once per fix/resize — never per frame — and `lcSync` maps `lc.d` through it (the live gesture's target view while the sheet is CSS-transformed); `lcState` writes the button only on a state change; a pinned position rewrites the link only after 3 m (`lc.hp` — a URL write per fix makes host apps redraw their chrome); the SVG point `g.pt` stays hidden while the position is pinned (`ptDraw`). Never put a moving or animated mark for the position back into the SVG. **Compass** (stage 2 = the second tap, `hd*`): a beam where the phone points — only from an absolute heading (`deviceorientationabsolute` with `absolute===true`, heading from the full rotation: top edge when flattish, back of the phone when upright, + screen angle; iOS `webkitCompassHeading`, permission asked inside the tap, accuracy > 50° = none, > 25° = wide beam), a walker's GPS course (> 1 m/s) as stand-in, 3 s without a reading → fades; smoothed on the circle, ≥ 1° per write, one `rotate` on its own layer; button gains the wedge `.hb` (`.gv-loc.hd`); the map never rotates (a rotated sheet is a repaint per reading); nothing stored, sent or in the link. `locate({heading})` feeds a reading (soak), `locate()` returns `compass`, `heading`. Button `.gv-loc` (lucide locate / locate-fixed, `.gv-l` after roads) shown only under `(any-pointer:coarse),(pointer:coarse),(max-width:1024px)` — phones and tablets; a mouse desktop keeps the bar lean, the key still works. **Built for walking from tree to tree and labelling them.** One draw position `lc.d` for dot, halo, ring and (pinned) the found point itself — `lcPlace` → `lcSync` is the only place that positions them, so no part moves without the others; `lcMove` glides `lc.d` from fix to fix (0.25–1.2 s linear; snap on a jump > 2 views / hidden / reduced motion), `lcFix` damps steps well inside the reported accuracy (standing still ≠ trembling). **Follow** (`lc.fol`, `lcFollow`): after each fix lands the map re-centres at the same zoom when the dot is > 45 % out from the (sheet-corrected) centre, tightens once when a vague first fix sharpens; a drag (> 10 px), pinch or wheel ends it, a *tap does not* (tapping crowns is the work) but an open tree card / focused field holds it (`lcBusy`); with follow off and the dot out of the middle the button re-centres instead of stepping the stage. Screen wake lock while on (`lcWake`). A hidden tab in stage 1 stops the watch and re-arms it for 30 min (`LC_POCKET`, quiet restart on return). `lc` state machine (`lcTap`): stage 1 watch + fly (`lcFly`) to the dot **at the deepest zoom the accuracy allows** (`lcW`: `W/HI_ZMAX`, wider only so the accuracy circle fits, never wider than `W/HI_LOD1`; ZMAX lifted like selectKG, `landFull` switches once landed), **nothing written** (no hash token, no `pushHist`, nothing sent); stage 2 `lcPin` → `goPoint({t:'loc'})` = the found point (`pt=` in the link like an address, `pushHist` skips `t:'loc'`) + `W/HI_ZMAX`, the marker stays the dot (`.glyph-lc.pin`), the compass starts (`hdOn`) — the point then **moves with the reader** (`lcPlace` rewrites `pt.x/y/lon/lat`, `setHash` once the dot has moved 3 m, `lcKG` re-derives the KG under it **locally** when the dot leaves the selected outline — `kgAt`: candidates by bbox from the local KG index, outlines by KG code, point-in-rings in the browser; goPoint uses the same for every point, so **no request ever carries a point's coordinate** (the old `glyph/cell?lon&lat` lookup is gone from goPoint — never bring it back); goPoint's staleness checks are by identity `pt!==me`, not coordinates); `locate()` also returns `follow` and `at`. **Compositor guards** (headless showed no frame for minutes without them): no `ping` animation while `.glyph-main.live` (the sheet moving as one promoted layer), `pingAt` sizes the ping to the view (≤ 6 % of its width, was a fixed 22 units = 60 screens at 4000×), `lcTo` places instead of animating a same-zoom move of > 1.5 views and does nothing when already there; stage 3 `lcOff` clears the watch and, if the point is ours, `ptClear` + selection + card. Fix outside the frame / error → off + a one-line hint that says what to do (`lcMsg`): code 1 with the site permission `granted` = device location off → “turn on GPS”; code 1 within `LC_FAST` (no prompt was answered: off or blocked, WebViews answer 1 for both) → “turn on GPS · allow location for this site”; a slow code 1 without a grant = the reader declined → “tap again to ask”; 2/3 → GPS nudge. **A slow start is not a failure** (2026-12: GPS just switched on, another app in front — the single 25 s high-accuracy watch gave up and had to be tapped again): only code 1 ends the watch at once. Without a fix, 2/3 restart the watch (`lcErr`, back-off, `lcWatch`) for up to `LC_WAIT` 2 min, button busy, one “looking for your position” hint at 8 s (`lcTick`, every 4 s while on); with a fix they are ignored — the dot keeps its place, `lcTick` restarts a watch silent for `LC_SILENT` (30 s after a 1 Hz stream, 2 min otherwise), and a tab coming back restarts one older than 10 s. **Coarse first** (`lcCoarse`): alongside the watch one low-accuracy `getCurrentPosition` (network / ≤ 2 min cached; again every 12 s until a fix) — the map flies there with a wide circle in about a second and the watch sharpens it (`lc.co`: the next fix is taken whole, a coarse fix never says “outside the map”, and `;sight` pins only on the first precise one). **Instant refusal → poll** (`lcPoll`): a code 1 inside `LC_FAST` showed no prompt, so asking again is silent — while armed the page asks every 3 s for a cheap position and starts the watch on the first answer that is not a refusal (no dependence on a blur event from the settings shade); a quiet retry refused at once stays armed for the rest of its window. All but the declined case arm a 3-min quiet retry (`lcBack`: back from the settings shade/app, or permission `onchange` → granted) so switching GPS on resumes without a tap; `locate({err,perm,dt})` returns the hint text; hidden tab → off unless pinned. `neGlyph.locate()` state (`{on,stage,fix,center}`), `locate(true|false)` steps, `locate({lon,lat,acc})` feeds a fix without the sensor (soak step `locate`). Datenschutz 2.6 / Impressum describe it — keep in step. |

Reserved tokens parse and are ignored today (`dbg: reserved token`), so a link minted later still opens.
Overlays combine freely; **z-order** bottom → top: profile fill → change → diff → subsidy → roads → relief → trees.
**Legend merge** (`hiLegendHTML0`): one `.lg12` = head `in view · <profile>` + profile bar, then one
block per overlay in z-order, every head prefixed `in view ·` so it never reads like the picked unit's own `change`/`declared` rows above: `change` (Δ bar, confirmed/candidate, sighting period) · `diff` (`difBlock`: kinds in view, `n of m cells compared`, the *corroborated only / all cells* toggle, mixed-epoch KGs) · `subsidy`
(claims; "vs the year before" when change is on) · `roads` line (`rdLine`: km in view by rank, source, weight) · `relief` note · `trees` (count, tallest, band bar).
**Card source order** (`srcs`): change first when on, then the profile's source, then the rest.
**Hash grammar**: `;tree=lon,lat` the picked tree (6 decimals; implies `;trees;full`, without `at=`/`z=` the view goes to it at 900×; `apWant` pins the apex within 3 m once its tile lands, with the jump-in pulse; a whole tile without one → hint *that tree is not on the map any more* and the token goes; never written for an unsent draft; `/ne/where?share=` reads it as the point) · `;v=obs` profile · `;change ;diff[=raw] ;subsidy ;trees ;relief ;ortho[=op] ;roads[=op]` overlays · `;t=2|2..3|2@d1..d2|@d1..d2` time window (implies change; `at=x,y,z` stays the viewport); legacy `;v=chg` reads
as declared + change, and `;trees` no longer implies `;v=obs`. **Keys**: `v` flips the profile, `c d s t r o w`
flip the overlays. **Busy**: the profile word trails dots while its tiles load; an overlay toggle pulses.
**Soak**: `m.matrix(kg)` walks all 2 × 2⁴ combinations (+ diff and photo each alone / with change / trees / relief) by share link at LOD 1 (and the change/subsidy
combos at LOD 2 and 0) through `layers()`, whose expectations are read off the hash (`expectOf`).

## JS map (`neGlyphScript`, search the function name)

- **State**: `vb` viewBox, `W H`, `cells[]`, `kgs`, `view` (`'' | obs | chg`, `VIEWS`), `hi`
  (full res: `on tiles order l[] g pin hov apx tree left`), `rl` (relief), `sb` (subsidy),
  `sel` (KG), `pinned` / `shown` (res-7 index), `picked` + `pk {t: cell|kg|h3|tree|pick}` (what
  the card shows), `auto` (auto full-res), `tour`.
- **Filter readout × selection** (`fltIv`/`fltSelS` in `ne_glyph_filt.go`): with a KG / area / combined selection
  (`ivTok()`) the readout and the legend's filter line count the cells of THAT unit — "m of n cells selected · ha / ha
  · trees" — from `/api/v1/ne/glyph/area?u=<unit>&f=<expr>` (the whole unit, = the export's row; figure `trees_n`;
  with `f=` the handler runs the light count `neStatsComputeOpt(…, light)` — cell-exact up to `neStatsReadoutBins`=400 bins from the bins at hand (`neFidxPeek`; missing bins = `pending`), run off the request by `neStatsReadout` (one job per unit+expr, two at a time): past 350 ms the answer is the sample's figures (`approx`, `pending`) and the page asks again every 1.2 s; `fltSelSync` (from `setHash`) refreshes the readout the moment the selection changes or goes, since a rare match is invisible to the sample; beyond that the 1-in-49 sample, ≈). The veil and the tile sums are untouched; without a
  selection, or without an answer, the tile sums stand. Debounced, cached per unit+expr, last answer stands.
  **Both counts, always** (`fltViewS`): behind the selection's figures the view's own (`.vw`, one step fainter;
  the tile sums the veil brings anyway, far out the overview's sums). Desktop: one line, the ellipsis eats the view
  part first (`.gf-n.two`). Phone: two lines — selection above, view below, each cut on its own; `.w0` words
  (*cells*, the unit area, the view total) are dropped there, ≤ 400 px also `.w1` (the unit total):
  `327 selected · 10.0 ha · 356 trees` / `view 917 · 28 ha · 1.0 k trees` fits 320 px.
- **Filter overview preview** (`ne_glyph_filt.go` `fv*`, state `fv {f lf d ld err h}`): `fvOn()` = filter active
  AND `fltFar()` (full res off or the view spans > 36 bins) · `fvSync()` (from `setVB`, `fltView`, `fltSet`)
  fetches `/ne/glyph/fnat?f=` once per expression, toggles svg class `v-fv`, debounces the readout on pan ·
  `fvPaint()` appends `<path class="fv">` per opacity bucket (`FV_B`=8 buckets × `FV_A`=.62 max) to the
  dots group, `fvHex()` the same per hex tile `<g data-b>` (called from `buildHex`), `fvTop()` re-appends
  them after `tlPaint` · `fvReadout()` = `fvSum()` over the hexagons whose centre is in `vb` ("Austria" when
  all are) · `fvDotLine(ix)` = the res-7 card row "filter n % of the cells" · the funnel button gets
  `.off` when nothing folds (readout says which terms wait for full resolution). Debug: `?dbgveil` paints
  the preview magenta too and exposes `window.__fv(lon,lat)` → `{i, share, bucket, on, far, active, row,
  veil, d:{exact,skipped,coarse,match,cells}}` for the nearest hexagon.
- **Filter** (`ne_glyph_filt.go`, state `flt {f open w cat bins tiles groups words ext ready px ed}`):
  `fltWorker()` starts `/api/v1/ne/glyph/filter.js` (theme from `--bg`/`--acc`) · `fltMsg` (`cat` →
  suggestions ready, `expr` → chips/words/ignored (`.bad` + hint, input keeps the ignored text), `bin`
  → counts, `tile` → `<image href=blob>` + class `in`, `at` → card row) · `fltView(now)` the ONE
  placer: `hiWant(hiLOD())` tiles → `{k, bins[] (0.025° bins a LOD-1 tile straddles), x,y,w,h}` +
  `px` (screen px per frame unit, 6–64) → Worker `want`; drops tiles/bins out of view, revokes blobs ·
  `fltSet/fltAdd/fltRemove/fltEdit` (chips are groups; click = edit in the input) · `fltSugg`
  (presets → words → fields → members) · `fltReadout` (`.gf-n`: `m of n cells · ha`, `zoom in to
  filter cells` at LOD 2) · `fltLegend` (`.nt.flt` block in `.lg12`, `· all passes` when a time window
  is set and `chg` is used) · `fltCardRow` (async, per pinned cell) · hash `;f=<canonical>` ·
  `svg.v-flt` toggles `.ov-flt` (opacity .55, .7 under ortho) · keys `f` row / `F` full screen · the
  find box offers an expression row for typed filters · hook `neGlyph.filter(f?)` → `{f, words,
  open, bins, pending, cells, match, ext, ignored, readout}`.
- **Overview**: `faceD(i)` hex path · `buildHex` · `cull` · `blend` (dots ↔ faces by zoom) ·
  `card(c)` res-7 card · `kgCard()` · `kgAgg()` · `cellsInBox` · `near` · `hexAt`.
- **Full res**: `hiLOD()` (z ≥ 300 → 1, ≥ 110 → 0, else 2 — but 0 already below 110× when `hiFine()`: one LOD-2 tile px would be stretched over ≥ `HI_PX` = 2 device px, i.e. the near end of LOD 2 on a wide 2× screen, where cells were blocks and the filter's edge a staircase; a phone stays on 2. What the TREES are drawn as does not follow the tile LOD: `hiSheet()` = z < 110 → cell sheet, else crowns; the card stays where it was put as a FRACTION of the figure — `movedFit()` — and `ivLift()` lifts the loading note only when the card stands in its corner; relief spikes carry a shine, `.sh` halo + `.sl` lit flank, so one reads on ground of its own colour) · `hiWant(lod)` tiles for the view
  · `hiTile(t,v)` fetch + `<image>` (meta from `X-NE-Tile` into `e.m`; 204 → `e.ok` with no
  image, except `down=1` (subsidy peer) = a failed tile; `HI_KEEP` eviction) · `hiCull` (also hides a sub tile of another LOD once covered) · `hiView(now)` (debounced: base + view + overlays) ·
  `hiSum(v)` legend sums · `hiLegendHTML0/hiLegendHTML/hiLegend` (`.lg12`; relief and subsidy
  blocks appended by slicing the closing `</div>`) · `hiOn/hiOff/hiLeave` · `hiAuto` ·
  `avail/hiBtn/availLazy/availHint` · `hiAt/hiFind/hiFetch` (cell doc cache `hi.docs`) ·
  `hiRow` (cell doc → row shape) · `hiCard(d)` res-12 card · `hiChgHTML` (cluster-first change
  row; helpers `perOf` month/quarter period, `dayOf`, `areaU`, `chgDir` from → to, `chgMoved`,
  `addV`; `docs/ne-change.md` §6a) · `hiPeekHTML` ·
  `hiShow/hiPick/hiUnpin/hiGoto(cell)`.
- **Diff**: `df`, `setDif(on,quiet,raw)`, `difBlock` (legend), `difCellLine` (card row + open block), `difSw` (swatches: solid · `ng-h4` dots · hollow hexagon), `difAge` (`flown 2022 · 4 y ago`), `DIF_L/DIF_T/DIF_K`; `hiSum('dif')` reads `dif cmp als mix`; `hiCull` hides a dif tile whose `raw` does not match `df.raw`; the legend's `a.raw` link toggles raw (delegated click on `inner`).
- **Trees**: `hiApex/apRender/apCard/apUnpin/setTree`.
  Picked tree = its own crown ring in another state, never a fill (`g.tp`, built by `apMarks`): the ring
  in paper white, 2.2 px growing to 4.4 px with the crown (`--w`), over a dark seam, plus a quiet outer
  ring 6 px out; `apDraw` skips its canvas ring; `.cur.cap` draws nothing. Motion: a tap = ONE wave
  outwards (`.nu`, `AP_TAP` 640 ms — the finger covered the crown); a jump (`apPin(h,true)`:
  `neGlyph.tree()`, *this one* on the card, a fresh draft) = four 1.6 s beats, each a wave of
  `AP_WAVE` 22 px (the wave animates the circle's `r` from `--r0` to `--r1`, never a CSS `transform` — Safari strokes a scaled circle at these coordinates with a stray white bar) while the outer ring breathes (`.pu`, `AP_PULSE`); negative `--d` delays survive
  redraws; none under reduced motion. Hit test `apAt`: pointer inside a crown (≥ 7 px) → the smallest
  such crown; else the nearest ring within the slop (14 px touch · 5 px mouse).
  Reader marks (`trDraw`): solid ring = named/measured/confirmed, dotted ring = in doubt,
  centre dot = yours, all at the crown's own radius (row *TREE REPORTS*). Hovered tree = `hovRing(d,true)`
  (`.hov.tr`). **Which tree a tap means** (`apAtAll` → `tapOrder`, `apTap` → `tapNext`; pure half `neGlyphTapJS`, `TestGlyphTapOrder`): crowns holding the point ranked by d²/r (equal crowns → nearer centre, an understorey tree keeps its disc inside a big crown), then rings within the finger's slop (16 px touch / 5 px mouse; hit radius ≥ 10 / 7 px); overlapping crowns are a stack — a tap on the same spot (≤ 22 px on the map) takes the next (`tree 2 of 3 here · tap again for the next`), after the last nothing; a finger that is down already shows the ring its release takes (`TR.lp.pv`, `hovRing`). The hold (new tree) is untouched. Deepest zoom `HI_ZMAX` = 4000 (was 2400 until 2026-11-24: tree rings too small to tap and label on a phone).
  **Tree sprites at LOD 0 and LOD 1 — `/trees/bbox?format=columns` contract** ({OBS_NAME}, CC BY,
  CORS, no key; `APEX_Q`, `apexKey`, `apObj` next to `hiApex`): ONE call per tile at both LODs,
  `bbox=<tile>&min_height=3&format=columns&fields=lon,lat,h_m,crown_m2,species,vitality,kg_code`
  — every apex ≥ 3 m tallest first as parallel arrays (lon/lat 1e-6°, h_m 0.25 m steps, crown_m2
  0.1 m²; ~6–8 B/apex gz; `limit` default = max = 100 000, so a dense alpine 0.025° tile — ~31 k
  apices — is one ~250–280 KB response, ~70 ms server / ~110 ms wall warm; a 0.01° LOD-1 tile
  ~5 k apices, ~30 KB, ~60 ms). `truncated:true` → `e.trunc` + `apex truncated <key>` in the `?dbg`
  log; bare `ready:false` (+ `retry_after_s`) → thrown as 503 → `hiRetry`; with apices → drawn, refreshed (below). The same endpoint, QA
  (`realistic=1`) and fields at both LODs, so zooming between them never changes a tree (LOD 1
  used to read the res-12 `/cells` tree layer — slower, larger, and a different set).
  **Caching is the browser's HTTP cache**: the server sends a strong ETag (per-KG NE file state +
  query) and `Cache-Control: public, max-age=86400` when ready; a
  re-fetch within max-age costs no request, after it the browser revalidates with `If-None-Match`
  (304 in ~2 ms). While a KG of the tile is still **pending** the peer answers `ready:false` +
  `pending_kgs` + `retry_after_s` **with the other KGs' apices** and `Cache-Control: public,
  no-cache` (since its `trees-c2`; the ETag hashes the pending list, so it flips the moment the KG
  lands): `hiApex` draws the partial tile (`e.part`), re-asks after ≤ `APEX_REFRESH` (60 s) — the
  browser revalidates, a 304 is the same body (still pending), a 200 the whole tile; `hiRetry`
  caps a long `Retry-After` the same way for a bare `ready:false`. A bbox inside the peer's
  envelope but touching no KG is `ready:true`, empty columns, cacheable for a day; `no-store` only
  on a transient index error (`error` + `retry_after_s`, retried like a failed tile). Keep the query string byte-identical per tile (it is part of the ETag) and never
  add a `cache:` option or a custom header to the fetch (a custom header forces a CORS preflight).
  **No height bands any more**: the filter window (`fltTreeRange`, 0.5 m units) is applied
  client-side by `apKeep` to the cached tile, so changing `ht`/`htmax` never refetches; the key is
  plain `apex/<k>`. **Columnar in memory**: `e.c = {n, lon, lat, h, cr, rm, x, y, r, sp, vt, kg}`
  (x/y glyph units, r crown radius in glyph units); `apDraw`, `apSum`, `apFilt`, `apAt`,
  `apFlags`, `apMarks` walk the arrays (89 k apices in view drawn in ~11 ms); a tree object exists
  only once touched — `apObj(e,i)` builds and memoises it in `e.ob` (flag state `fg`/`fl` sticks
  to it; `e.flI[i]` holds the matched open flag per index). `hi.apx = {e, i, a}`; identity is
  `(e, a.i)`. `apWhat` accepts the words the columns carry (`spruce`, `vital`) and the codes of the
  cell layer alike. Check: `#pt=10.0875,47.1375;v=obs;full;trees;z=260` and `;f=ht=20..25` →
  trees drawn, `left=0`, `neGlyph.apN()` non-zero, no `error` events; `z=900` for LOD 1; a tap on
  a ring opens the card with species · vitality · crown · KG. **Picked tree** = `g.tp` (above; never `.sel` — that class is the KG outline and is hidden at full res). **Relief**: `relView/relStatus/setRelief` (`mtWant(z,n)` = the Web-Mercator squares touching the view, shared).
  **Photo** (`ot`, `/* ── ortho`): `otZ` (one step finer than `relZ`) · `otView/otTile/otPump/otFetch/otSettle/otClear` (relief's shape; URL `ORTHO` = mapsneu.wien.gv.at WMTS `{z}/{y}/{x}.jpeg`, 404 = outside coverage, ≤ 6 in flight, `OT_KEEP` 240) · `setOrtho(on,quiet)` · `setOrthoOp(v,quiet)` + `otApply` (group opacity + `--otf`) · `ot.hd` = the reader's weight, null = auto · fetch class `ortho`, mark `the photo`, group `basemap.at`.
  **Roads** (`rd`, `/* ── roads`): `RD_OP` .7 · `setRoads(on,quiet)` · `setRoadsOp(v,quiet)` + `rdApply` (group opacity on `.ov-rd`) · `rdPick(look)` · `rdLine()` legend line from `hiSum('rd')` (`km rd rdc`; `rm` = Σ rm·Σrmb / Σ Σrmb is aggregated for scripts, not shown — the remoteness reading is the one-time hint on enable, never legend clutter); tiles ride the ordinary `hiTile(t,'rd')` path (key `rd/<lod>/<i>/<j>`, no `~` suffix — the weight is CSS, never a refetch).
  **Panels**: one builder, one gesture engine, one auto table — §Opacity panels (`ne_glyph_op.go`).
  **Subsidy**: `setSub/subSync/subVis/subLoad/subBuild/subHex/subSum/subSumOv/subLegendHTML/
  subCellLine/subDotLine/subKGLine/subSw`.
- **Time** (`tl`: `win bins span sw d ld map pt pg play`): `tlLoad/tlData` (passes JSON, scope = selection) · `tlBins` (calendar bins for the measured width `tlStripW`, pass filter = window `k1..k2`) · `tlLabs` (axis labels that fit) · `tlPassList/tlPass` (chips) · `tlRender` (head: window span + × + scope + chips; bars, head marker, readout) · `setTime(w,quiet)` · `tlParse/tlStr/tlLabel` · `tlMap` (cell → [conf, cand, day]) · `tlPaint(force)` (additive overview paths `.tl`, per tone × day in `tl.pg`) · `tlAge/tlScale/tlAgeSet/tlAgeSync` (ash) · `tlHead` · `tlStep/tlPlay/tlPause/tlResume/tlStop/tlTick` · `tlWait` (play holds while full-res tiles are in flight: dots on the date, `.tl-play.wait`, `state().timeWaiting`) · `tlCatchUp` (tiles/card/legend after a play) · `tlQ()` (`&t=` for cell docs) · `tlRepin` · `tlBusy`; head date → `.gt-dt` (left-bound on the tools row, `tlDateSet`); drag on `.tl-s` (`tlGrip` picks the mode): finger on the head hairline (within ~half a bin) = drag the window's END, head follows the finger continuously and settles on the bin edge on release; start inside the window = slide it (width kept, clamped to the strip); start outside or shift-drag = range from the anchor bin. While the finger is down (`.glyph-time.dg`) there are no transitions and `setTime` skips `tlCatchUp` (tiles/card/legend catch up on release); `hiEvict` does not protect change tiles of another window, so a scrub cannot grow the cache past `HI_KEEP`. Below 640 px / coarse pointer the card's inner div is `width:auto` (fills the figure).
- **Card plumbing**: `setHTML` (height-animated swap) · `reveal(c,html)` · `recard()` (re-render
  whatever is picked — use it, do not re-derive) · `place` · `hide/dismiss` · `srcs(dec,ob,ch)`
  (source order follows the view) · `obsHTML/obsFetch` (observed-peer cells) · `chgHTML/chgFetch` ·
  helpers `sw seg item legend(items,max,lead) obsBar dluBar pct fmt kfmt km2 ldots esc`.
- **Navigation**: `setVB` (every view change: `blend hiView availLazy hiAuto setHash`) · `zoomTo`
  · `zoomCenter` · `reset` · `fsToggle/fsFit/fsVV` (full screen follows `visualViewport` while a soft keyboard shortens it — iOS; the landing viewport meta carries `interactive-widget=resizes-content` so Chrome resizes the layout viewport itself) · find (`tIn/tList`; `search` KGs from `/ne/glyph/kgs`,
    `admSearch` Gemeinde/Bezirk/Land/Natura 2000 from `/ne/glyph/admin`, `remote` addresses + names,
    `assemble` merges, `pick` → `selectKG` / `selectAdm` / `goPoint`; `landFull` ends every landing in
    full res when deep enough — `docs/glyph-find-contract.md`) · `tour`.
- **Area selection** (one model for every outline, built to take a cell/area filter next): `sel` (KG) and
  `asel` (admin unit / Natura 2000 site) both carry `idx` (res-7 cells inside), `a` (`aggOf(idx)` —
  `aggNew/aggAdd` is the one accumulator, `kgAgg` uses it too), `row` (`areaRow(s)`: the glyph row shape
  over the cells, `.k` cache key, `.kg` for one KG or `.filt`/`.kgs`/`.kgn` for a KG set), `b`/`c2`/`r`
  (bbox, centre, radius). `areaCard()` → `kgCard()` | `admCard()`; `showSel` / `hide` / `recard` serve
  both. The cell set of an admin unit comes from the KG index's GKZ (`admKGs`: Gemeinde 5 · Bezirk 3 ·
  Land 1 digits, union of `kgAgg().idx`); Wien Gemeindebezirke and Natura 2000 sites fall back to
  `cellsInPath` (centre inside the outline, evenodd on `ringsOf(d)`) and `kgsOf(idx)` for the KG list.
  Observed for a set = `obsSet` → the observed-layer peer's `/api/v1/kgs/summary?<filt>` (400 → `codes=`, ≤ 500); `fromKG`
  takes shares from its hectares only: its counts repeat a border cell in every KG it touches, so `trees_n` is never
  shown from it and `structures_n` only for a single KG; change for
  a set = `/ne/stats?<filt>` or `kg=` list, cached under `row.k` (`chgKey`). Subsidy: `subSumOv(idx)`.
  The veil is on whenever an area was asked for by name (KG · Gemeinde · Bezirk · Land · site), in the
  overview too (`svg.glyph.veiled`: fill and stroke of the selection go, the un-veiled land is the selection).
  Browsing never veils: a pinned res-7 cell (zoom, arrow keys, click) and a KG inferred from a point
  (address · toponym · own position, `pt` set) show no veil — the only whitening left in those states is
  the observed view's own "not observed yet" picture.
  **Combined selection** (several outlines as one area): an `asel` with `.set` = members
  `{t:'kg'|'adm', c, n, s, d, eo, b, idx, kgs, ex}` (`selectSet`, built by `setMember`). Cells and KGs are the
  union (nothing counted twice), `veilSync` cuts the veil with one mask path per member (`.veilmg`; one evenodd
  path would punch overlaps back out), the card is `admCard` over the union with the sub-line
  `combined · <area> · 4 KGs + 1 Gemeinde · 43 KGs in all` (`cmbSub`). **The area is the server's**
  (`setAreaGet` → `/api/v1/ne/glyph/area?u=`, `handleNEGlyphArea`): the combined unit of `/ne/stats/unit`
  (`neStatsUnitSet`: union of cells, every cell once whatever the overlap; same memo as the export, so card and
  sheet cannot disagree). Until it arrives the outline estimate (`setArea`) stands with `≈`; a selection beyond
  48 bins shows the sample figure with `≈` and is re-asked until the background cell-exact pass is in
  (`neStatsExactAsk`). Hash `#kg=a,b;adm=c,d` = the `share=` of the export (one combined row).
  **Set operations** (∪ ∩ −): members carry `op` (`''` first, `u`/`i`/`d`); `selOps`/`selNorm`/`setRuns` hold
  the rule (∪-runs first, then left to right; removing the head of a run hands its op on, `selLess`); the hash
  is `#sel=a,b.c-d` (`setU`; `,` ∪ `.` ∩ `-` −, KG = `k<code>`), a pure union stays `#kg=;adm=`. Server:
  `api_ne_stats_sel.go` (`neSelParse` → `neSelCombine`; `neSelWeight` splits a cell into its KG shares and asks
  the expression per share — A∩B + A−B = A; `TestNESel*`). Veil: `veilPlan` — plain paths (`g.veil.vg`) when
  the first run and every ∩ run is one outline, else the mask painted in order (white ∪, black −, a nested
  mask `g.veild` for a ∩ with several members). Result idx / fit box in `selectSet`; nothing left → hint, the
  selection stays. UI: `.gt-op` between tags (menu `selOpMenu`), joiner `.gt-j` in add mode (`addJ`), the same
  button on member rows. Labels: a kind word is said once (`lblN`/`lblHas`, `paSub`).
  Bounds `SETMAX` 50 members / `SETKG` 300 KGs (= `neStatsMaxKGs`) → refused with a hint, selection kept.
  UI, all in the find box: a quiet **+** at the end of the settled box (`.gt-a`, shown while the selection is a
  shape — `.cmb`) opens add mode (`openAdd`, `.add`): shapes only, a ＋/− mark per row, the empty box lists the
  members with a − each; under a mouse the box stays open across picks (`boxHold`), on touch it settles. Tags:
  two members = two names, more = first + `+N` (tap → the member list); under a mouse a tag's glyph turns into
  × on hover (every tag kind); Backspace drops the last; Shift/Ctrl/⌘ on a pick adds from the plain box; a box
  holding a set opens in add mode, and its × there only closes the list. `selParts/selGo/selToggle/selDrop` are
  the whole API; `collapse()` is the reader's close (ends a hold), `settle()` the code's own.
  **Selection figures** (every selection: KG, area, combination): `setAreaGet` asks `/api/v1/ne/glyph/area?u=<kg=…;adm=…>`
  (`handleNEGlyphArea` = the `/ne/stats/unit` unit, same memo as the export) → `s.fig`, copied onto the row by
  `areaRow` (`row.cmb`, `row.fig`). The card's declared area (`decLine`), observed line (`figObsLine`) and the
  subsidy share read it; `undefined` = asked (the line says *measuring…*), `null` = none (a Bundesland: > 300
  KGs) → the page's own res-7 figures stand. The change row stays on the chunk-log counts (`chgHTML`).
  **In view × selection** (`ivGet`, `ivKey`): the in-view legend's profile block counts only the cells inside
  the selection — the unit clipped to the view (`&clip=w,s,e,n`, `neStatsClip`; no clip when all of it is in
  view), debounced, last answer kept while the next loads; header `N cells selected`. **With a filter on**
  the same request carries `&f=<canon>&full=1` (`ivFlt`, key `tok|clip|f`): the block shows the cells of the
  selection INSIDE the filter (`N of M cells selected`), exact — the server's background pass
  (`neStatsExactAsk`, also for filtered units now; `pending` → the page asks again every 1.5 s, ≤ 12 s, and
  shows the sample's figures meanwhile). The **trees block** comes from the same answer (`ivTrees`: count,
  mean, tallest, height bands — `in view · trees`); `treeBar` cuts the bar in 5 m bands when the trees sit in
  a narrow window (`treeFine`: `ht>=40` is not one full bar). On a failed request the block falls back to the
  whole-selection answer and says so. One request per state, a few hundred bytes — nothing more for a slow
  phone to parse; a take-along pack holds the whole-selection answer (`ofPlan`). The exports say the same:
  the table (`stats/unit?share=…;f=`) is that exact pass, the cell tiles and the project carry `u=<selection>`
  (`ne_mvt_mask.go`, `xU`) — the project on its tree layers too (tree tiles, tree points, `cells.geojson`:
  a tree belongs by its cell, `neMVTTreeMask`), and the archive link (`xArch`, `share=#<unit>`) is answered
  with the selection's cells only (`nePMTUnit`); docs/qgis-layer.md §A selection as the mask.
  **Result block** (`ivRes`, `ivWhole`, `.rsb`): with a selection AND a filter the legend opens with what the two
  leave — head = the find box's lens + the selection's name, the funnel + the filter's words, at the right
  `N of M cells`; rows `area` (`123 ha of 299 km² · 0.41 %`) and `trees` (count · mean · sparkline · range), in
  the unit card's row style, on the filter chip's tint. It is the WHOLE selection inside the filter
  (`ivU(tok,'',f)`, slot `ivF.w`; the view's own answer when all of it is in view → `all in view`, no second
  request); `in view · …` beneath is the part of it on screen (`18 of 4.0 k cells`). Nothing passes → the block
  says so and no in-view block follows. The filter's own legend line (`fltLegend`) steps aside for it. A folded
  sheet shows the result head alone.
  **One card, one set of figures** (`resOn`): while a selection and a filter stand, the unit card's own rows
  (unfiltered: declared, observed, change, trees, subsidy) step aside and the result block carries them for the
  selection inside the filter — head lens + funnel + the filter's words (the card's title names the selection),
  rows `area · declared · observed · change · trees · subsidy` from the same `area?u=&f=&full=1` answer; at every
  zoom, full res or not (`hiLegendHTML1`). The filter coming or going recards (`hiLegendNow`).
  **Overlay blocks of a selection** (`ivOvQ`, `ivOv`, server `api_ne_glyph_area_ov.go`): the same ask names the
  overlays that are on (`&ov=chg,dif,sub|subc&t=&raw=1`, part of the key) and the answer carries their sums over
  the SAME cells (selection ∩ view ∩ filter) in the tile header's grammar; `fzOv` hands them to `hiSum` /
  `subSum` before the view's or the tiles' sums. Counted off the request (a Gemeinde's diff reads a million
  rows): past 0.7 s the answer says `ov_pending` and the page asks again; a selection wider than 200 filter
  bins gets the change block only. A block that is not counted for the selection is the tiles' sum and is
  headed `whole view · …` (`ivF.ou`); roads are always the view's. Under a selection the subsidy block counts
  cells, not Schlag outlines.
  **Trees are one line** (`treeSpk`, `treeSpkLine`): count · mean · the height distribution as the unit row's
  sparkline · range — in the legend's trees block (crowns in view: 5 m bands from the apex tiles, `apSum.fb`;
  far tiles: the five bands of the cells' tallest trees) and in the result block. The separate height-band bar
  (`treeBar`) is no longer drawn. Under a height window the range starts at the window (`fltTreeRange`).
  **A selection acts on the crowns like a filter** (2026-12-04): the crown rings are a canvas (`.glyph-ap`)
  ABOVE the svg, so no svg veil can cover them. `veilSync` keeps the veil's paint steps (`veilOps`, twin of
  `veilPlan`), `selOut(x,y)` reads a ≤ 0.2 M px alpha raster of it (built once per view, `selR`), `apKeep`
  returns 0 outside → `apDraw` paints those crowns as the faint rings of a filter non-match. Every selection
  kind (KG, adm, set, upload). The `.qgs` twin: *Trees · … · in the selection* (`u=`) over the veil,
  *Trees · … · all (under the veil)* below it — also without a filter.
  **Card of a unit without a digest row** (an upload, a small site): the detail blocks come from the unit
  figures (`figMapS`, `figDecDt`, `figObsDt`, `figChg` over `/ne/glyph/area?u=`), the same cells the layers
  and exports count; the result block `.rsb` keeps its rows in an open card.
  **Annotation layers** (`ne_mvt_marks.go`, 2026-12-07): the page's `;spots` and `;names` sheets are export layers —
  `mvt/spots.geojson|spots/{z}/{x}/{y}.pbf?u=&f=` (reads the count's id list through `neHotFold`, never counts; levels
  res 5…10 with `from_scale`/`to_scale` = `neSpotUpper`; named by the nearest settlement of the mark's own Gemeinde (the page's `hotGm` rule), `neSpotNear`; ≤ 8 folded sets
  kept, none while the names still load) and `mvt/places.geojson|places/{z}/{x}/{y}.pbf` (toponyms as `/toponyms/view`
  ranks them + Gemeinde/KG names, `nePlacesDepth` = one step shallower than the page per zoom). The project
  (`neQGSMarks`): spikes from spots.geojson — QGIS cuts a vector-tile marker at the tile edge — with the view's `bbox=`
  only so a link token covers it; names = live tiles, labels only; an archive carries both as layers of every tile
  (`neMarksTileExtra`, job ids `pmt2`) and the project beside it thins by `rank`. Styles are QGIS's own XML:
  `scripts/ne_qgs_marks_styles.py` → `ne_mvt_qgs_marks.go` (regenerate, never hand-edit). An offscreen PyQGIS render
  needs `QgsMapSettings.setExpressionContext` with the map-settings scope, else every `@map_scale` rule draws nothing.
  Legend tip lines of the page name no sources (the footer does); they are the lines' `title`.
  **Veils stack** (tree-height ground `.thg` · filter `.ov-flt` · selection `.veil.on`, page colour each): full
  weights multiply to white, and photo, fields and roads go first. `ne_veil_weights.go` holds the weights once, as CSS
  for the page (`neVeilCSS`) and as layer opacities for the project (`neVeilWeight`): filter .72 alone, .55 over
  `.thg`, .50 over the photo; selection .50 alone, .60 over the tree heights' colours or the mosaic (strong inks), .44 over photo or fields, .36 over a filter, .30 over a filter with
  any of the three. Order: filter veil < subsidy fields (`.sub-up`, .60; at home under the tree sheet when the filter
  asks about subsidy data, `neVeilSubAsked`) < roads, relief < selection veil. Photo × filter thins the land-use fills
  (`neVeilPhotoOtf`). Over a filter or the photo the selection gets a line (`.veilln`, below), so its edge does not hang
  on the white alone. With a land-use weight set by hand `.thg` is off: the page colour then stands behind the svg
  (`.lu-m.rel-up.v-th`), or the hard-light relief has nothing to blend with and paints its own grey, near black on
  slopes. On the light page the relief over the trees' colours tops out at `RX_TH` (.72). The 25 m relief is hard light over a veil in both (overlay does nothing to white). In the project: opaque veil symbols, the weight is the layer's opacity (a
  translucent fill + outline drew a honeycomb); since 2026-12-04 the project's veils ARE the page's
  (`ne_mvt_veil.go`): *Filter veil* = `mvt/pic/flt` (`neGlyphFltImage` on the XYZ frame, z 10–16, supersampled below z 12;
  far sheets only beyond 1:400 000 = `neQGSVeilFar`), *Selection veil* = `mvt/veil.geojson?u=` (the outline the page
  draws, inverted-polygon renderer; hexagon tile veils only as fallback when the set expression cannot be composed),
  ground veil / tree sheet / filter weights follow the page's `.v-ortho` steps, veils always over the cell layer
  (the pictures paint the land use). `veil.geojson?bbox=&f=&u=` = selection × filter as one MultiPolygon (mask). Old
  projects keep working: every tile URL they hold still answers (`TestQGSOldProjectURLs`). The tile veil's
  veil outline is 0.4 mm (`neQGSVeilSeam`: two antialiased neighbours leave a seam pixel 5 % short under 1 px);
  a filter that limits the crowns gets every crown UNDER the veil at half weight (`neQGSTreeStylesF`). A height term ≥ 40 m gets tree tiles at z 12–13
  (`neLayerTreesMinZ`, peer asked with `min_height`): every matching tree a 0.8 mm dot out to 1:140 000, no speck layer.
  Measured 2026-12-03 against the page (mean luminance / chroma, Admont, `;trees=h;f=ht>=43`): 5 km 221/19 vs
  223/19 · 18 km 209/30 vs 212/30 · 60 km 217/23 vs 219/23; bare selection 154/73 vs 155/73.
  Check by rendering the project headless and comparing means with a page screenshot of the same view. The
  filter is not applied to it (its own block sits on top).
  **Cut lines open in place**: a card line ending in … (`.rw>.vl`, `.sub`, `.hd>b`) wraps on tap / click and
  folds back on the next (`wrEl`, classes `w-dec|w-ob|w-chg|w-sb|w-sub|w-hd` on the card, reset per subject).
  A future filter component = build `{idx, a, row, d, b}` the same way and call `drawSelD` + `showSel`.
  **How fast the zoom goes** (`whStep`, `WH_N`, 2027-01): a mouse notch is ×1.4 and glides there under the cursor (`WH_TAU`
  55 ms), a trackpad is followed directly (two fingers .5 % per px, its pinch 1 %), double tap ×2, pinch 1:1. Turning back drops
  what is left of the way out. It was ×2.05 per notch in one jump. **Tiles are ordered where a zoom rests** (`hiView` `vf`): a zoom
  under way, whatever drives it, orders no level it only passes through (still for 220 ms, 260 under fingers, 1.5 s at most; zooming out
  within one level 0.6 s at most). Moves that are no gesture (links, find) are ordered at once.
  Wheel zoom is coalesced per frame (`whl`/`wheelFlush`): deltas of one frame are summed, one
  `zoomAt` per rAF, events older than 250 ms dropped — slow office PCs otherwise replay a stale
  backlog after the hand stopped or reversed, which looked like inverted zoom.
  **The hump — leaving full resolution has a soft detent, entering has none** (`hp`, `hpW`, `hpRel`,
  `hpSettle`, block before `hiLOD`). Zooming *out* by wheel, pinch or the − key, the view rests at
  `HP_Z` = `HI_MIN`×1.06, the widest view that is still full resolution, so the reader sees the largest
  area at res 12 before it turns into res-7 hexagons. Model: coming up from under water. Surface tension =
  the view gives ≤ 4 % under the hand (`HP_R`, saturating) and settles back to `HP_Z` (220 ms, one-time hint)
  if the hand stops; pushing on — travel `T` in log-zoom (wheel .8 = three notches of a mouse, keys .3, pinch .25) and ≥ `HP_DWELL`
  200 ms — or zooming out a second time breaks the surface: the withheld travel is given back over
  ~3×`HP_TAU` (`hpRel`; a pinch decays an offset inside `hpW`, wheel/keys add the remainder per frame), so
  the view rises to where the hand is. One wheel notch never clears it (first contact capped at T/2).
  Armed only after a view ≥ `HP_Z`×1.15 at full resolution (`hpArm` in `setVB`/`hiOn`), one hold per
  approach; `zoomTo` (find, reset, links, ⤢) drops it — programmatic moves never meet it. Rubber stays
  ≥ `HI_MIN`, so `hiOff` cannot fire inside the band. Haptic tick (`navigator.vibrate(6)`) on pinch
  contact where the browser has it. `neGlyph.hump()` → `{z,arm,v,n}`.
- **The map comes first** (full screen on a phone / with a docked card; 2027-01). What lies over the map or takes its height rests as
  ONE line and opens on the reader's ask. *Conditions* (`fltFold`): chips that would wrap (`fltWraps`, estimated from the words) fold to the
  pill `.gf-s`, which reads them all; tap = chips, chevron `.gf-fd` or a press on the map (`fltRest`) = back; × on the folded line = filter off
  but held. An edit and a note about assumed terms keep the row open. The fit that follows keeps the picture's TOP (`fsTop`), so nothing moves under
  the eye. *Card*: never higher than half the map (`--fs-cap`, `fsFit`). `mnAf` says why it is folded: `''` = the reader's hand, the only
  fold a link writes (`;min`); `link` (a link to a place opens on its map), `load`, `rest` (a closed card leaves one line), `read` (the 9 s fold, or the
  reader moving the map on). A card the reader opened with the chevron is theirs and stays. Named things (cell, tree, `;open`) arrive unfolded.
  With the keyboard up for a condition the card and the view buttons step aside. Soak: `ux` 6b.
- **Two folds, every card the same** (`ne_glyph_hot.go`: `ivcDeco`, `ivcSet`, `mnDeco`; legend sheet, cell, KG, area, frame):
  (1) the **in-view part** — the first heading that is not a title (`.ivc-h`, "in view · …") opens with a disclosure chevron on its
  LEFT (down = open, right = folded; the whole heading is the target, 2 em on touch); class `ivc` on the card, so redraws keep it;
  the reader's choice sticks (`neg-ivc`), a link carries it as `;fold`. (2) the **window chevron** `.glyph-mn` (`;min`) folds the
  card to ONE line: name · what it is (the sub line without the name repeated; gives way first — under 5 em it leaves whole
  instead of standing as two letters) · funnel + `N of M` of the result block (`.mnx`, written by `mnDeco` after every redraw).
  **Nothing that stays moves**: ×, chevron and dock keep their place folded or not (one row, one make: svg, same box and stroke),
  and the floating in-view / frame card holds its TOP once folded by hand (`ivHold` → `iv.hy`; it grows and shrinks at the lower
  edge, back to the corner only when it no longer fits). It is dragged like every card (grip, header; `moved`, `;card=`;
  double-click on the grip = back to the corner) — `ivPlace` never takes a dragged card back. A frame's card has a title row like a named area's (`.sh.rs.fh` +
  `.sub.fhs`), so it folds to the same line; its name is the reader's (`;fn=`) or automatic (`hotAuto`: Gemeinde / Bezirk / Land
  holding 85 % of the frame, a toponym for a narrow one — never in the link).
- **Fold · dock · float, one behaviour for every card** (cell / KG / Gemeinde, frame, bare in-view; field trace 2026-12-08):
  the window fold is the reader's — `ivShow` keeps `min` on the card that is up (Safari blurs the map at a press on the chevron →
  `hide()` → `ivShow`, 120 ms later: the card folded and sprang open) and drops it only when the in-view card takes over from another
  subject. **Docked without a card** (the in-view / frame card docked, or nothing picked) the sheet is the resting sheet: never `.x`,
  so no ×; dock button + chevron always shown (`.dock:not(.x) .glyph-dk`; the hint line and the folded header clear them). **Float
  again** puts the card where it stood (`dkAt`: anchor / dragged spot of the same subject; the in-view card straight to its corner,
  transition off, no wait for the press to end — it stood at the map's top left for 120 ms and flew across). Floating from a folded
  sheet unfolds. Soak: `ux` press (g).
- **Card buttons** (`.glyph-tip`, right of the header): dock toggle `.glyph-dk` (desktop; `;below`), minimiser
  `.glyph-mn` (phones/touch, docked desktop cards and every full-screen card; `;min`; folds to the header line, header or chevron unfolds,
  undocking unfolds), × `.glyph-x` (`dismiss` — **always a close, in full screen too**; the way back is the ⓘ in-view note in the
  lower right corner. Folding and closing are two controls, never one button doing either). A docked sheet (phones, `;below`) **rests on the in-view legend**:
  `sheetRest()` = hint line + `hiLegendHTML()` at full res — `hide()` folds whatever is on it back to that (never
  to the bare hint, which had no way back), the chevron folds it to the legend's header line (`IN VIEW · OBSERVED ·
  n cells` = the phone's ⓘ note). The × is `visibility:hidden` while the card is not `.x` — faded out it still
  hit-tested and, sharing the corner with the chevron on phones, swallowed the tap (dismiss instead of fold).
  The × must always be visible feedback: floating → the card slides
  away; docked → `hide()` folds whatever is on the sheet to the one-line placeholder `PH` with the `setHTML`
  height animation, even when the caller (`hiUnpin`, `apUnpin`) nulled `picked` before `hide()`.
- **A cell inside an area** is written as both, `h3=…;adm=…` (or `kg=` / `sel=`): `applyHash` selects the area without flying, then pins the cell.
  The cell stands first because exports and `share=` take the first unit.
- **Share links**: `curHash()` writes `kg= cell= h3= q= tree= v= change diff[=raw] full trees relief dec=op obs=op ortho[=op] roads[=op] subsidy screen info
  at= open min below card= export`; read-only, for drivers and hand-written links: `ll=lon,lat span=<m>
  box=w,s,e,n` (the view in degrees and metres, §Agent toolkit); `applyHash()` parses the same (regex per token, unknown token → ignore
  all) and applies in order `autoSet → setView → setTree → setRelief → setOrthoOp/setOrtho → setRoadsOp/setRoads → setSub → fs → open → dock`.
  **Auto full res on a link** (`hiLand` in `applyHash`): a bare `#kg=`/`#adm=`/`#pt=` switches once the fly
  has landed (`W/vb.w ≥ HI_MIN`, `auto.by`), `;z=`/`;at=` beyond `ZMAX0` lift `ZMAX` and switch (`deep`, same
  rule as `hiAuto` crossing 24×), `;full` always. There is no opt-out (the full-res button is gone, a kept overview was a dead end):
  `auto.opt` stays false, `;nofull` in old links is parsed and ignored, the old `neg-nofull` localStorage
  key is removed on load. `mem.coarse` / `DEVMEM` size the tile budget (`HI_KEEP`), they never gate the switch.
- **Keys** (`main` keydown): arrows pan/step, `v` cycles views, `c` change, `d` diff, `s` subsidy, `t` trees, `r` relief (`Shift+R` its next mode), `o` photo, `w` roads, `+ - 0`, `Esc`
  unwinds (pin → full → selection → zoom → full screen).
- **The selection's line** (`ne_glyph_outline.go`): the server's outlines are unions of res-12 cells, a staircase of
  20 m sides. Below `OL_NEAR` = 32 css px per frame unit the page draws a generalised copy (cell steps averaged out, then
  thinned; surveyed long edges keep their ends; rings under 10 px get no line, under 2 px nothing), and a single
  selection's veil is cut to the same copy, so line and veil never part. Closer in both are the cells' edges. Counting,
  picking and exports read the exact outline only. Drawn as a mid tone (`neGlyphOutlineInk`) on a casing of the page
  colour (`.veilcs`); over the photo white on a soft dark casing.
- **Hover card** (`hiPeekHTML`): each fact once. Observed and declared alike = one line; where they differ the second line is
  in ink, not muted. Then trees (with crown cover; without a tree the height of the growth, unless a building or a slope
  p90 ≥ 35° makes that figure mean something else), then the ground: height a.s.l., slope, facing. All from the cell
  document already loaded, no request of its own.
- **Hook** `window.neGlyph`: `state() card() legend() peek() hover(lon,lat) pin(lon,lat) view(v)
  trees(b) relief(b) ortho(b[,op]) roads(b[,op]) subsidy(b) go(hash) settled(ms) lonlat xy client log() logReset()` — scripted
  browser checks (`log()` = JS errors + fetch counts + dbg trace, §soak).
- **Several things selected** (point · KG · cell · tree) read as one short line (`tagTrim`): the last is the focus and is
  never cut, the rest is quieter context; nothing is said twice (`46.3 m` beside the tree sign, no KG name or code again), a
  tag with nothing to add folds to its sign, on a phone all context does. The full words stay in the title.

## Conventions

- Every figure in a legend or card is named (`item()` with label + value); long bars collapse
  behind `…` (`legend(items,max)`, `lgMax()` = 9 open / 5 collapsed).
- Overlays never move the bar; a toggle that cannot show now fades (`off`) and stays in the hash.
- One hint per toggle, once (`setX.h`), phrased as what the colour means.
- **Diff ≠ change.** Change is the register over time (our sighting dates); diff is register vs LiDAR of one cell today (the LiDAR epoch is its date, always shown). A diff mark is not a finding against the register — kind 3 is worded *currently no trees*, never "cut": a cut stand is forest by design.
- New overlay = Go painting in its own file + a JS block in the same shape as `/* ── relief` and
  `/* ── subsidy` (state object, `setX`, status, sums, legend block, card lines, hash token,
  key, hook) + CSS appended to the overlay selector lists + llm.txt §2a/§7/§7a + this file.

- **Declared row = `bev` first.** Tiles (`v=`, `v=obs`, `v=tree`) and the cell card
  read a cell's declared row from the KG's `bev` section (the peer's bevdirect build, the cell set
  its obs rows were validated against) and from the index-epoch `lu` only where bev lacks the
  cell (`neReq.bevFirst`, `neCollect`, `neStore.declaredRow`). Before, both were `lu`-keyed and
  obs was joined onto lu ids, so a cell the March index never held (63235 parcel 27, 24 ha forest,
  `8c1e10ba01361ff`) was a hole in the declared AND the observed picture although the peer's NEC1+NEO1
  carried it — "undeclared gap replicating in observed" = our join, not the peer. The layered API
  (`/ne/cells`, `/ne/chunk`, `/ne/cell`) keeps `lu` pure; ask `layers=bev` there.
- **… and the chunk log before that (`ne_change_declared.go`).** Per KG the declared
  row is log view → `bev` → `lu`: the latest confirmed (else baseline) chunk version any peer
  reported — so KGs the observed-layer peer never posted NEC1 for (63225 Gschnaidt, the grey 31 % + white hole) are
  right as soon as a report with rows is in, and refresh with the map peer's monthly passes. Tile cache
  keys carry the state of every KG the tile reads (`neGlyphTileState`). `docs/ne-change.md` §4b.
  **White hexagons inside a KG** (04015 Klausenleopoldsdorf) = res-9 chunks the March
  index never held for the KG, which `chunkHits` (built from `.nex` sections) never asked the log
  for although the peer's build had them — fixed by `neStore.setLogChunks` (`Dir = -1` hits),
  ne-change.md §4b last paragraph.

## Offline / fail-soft

Every fetch of the page goes through one wrapper (`fetch` in `neGlyphScript`, top). A failure — rejected
promise or a ≥ 500 answer — is a **mark** per source (`net.what[w]`: `the picture` tiles · `this cell` cell
doc · `change figures` · `KG search` · `{OBS_NAME}` (the observed-layer peer) obs/apices · `relief` · `subsidies` · `a peer` ·
`umfeld-at`), the hint (`showHint`, the zoom-hint layout) says once per 20 s *offline · X did not answer —
retries on your next move*, `figure.glyph.offline` is set, and every card gets one muted row
`.rw.off` (`offRow()`, appended by `srcs()`) naming the sources; a source row itself just says `offline`
(`offTxt`). A pick whose cell doc never came shows `offCard()` (`pk.t='off'`, coordinates + the row).
Nothing failed is cached for good: `hiTile`/`hiApex` drop a failed tile (`hiDrop`, `hi.bad[key]` backoff
`NET_TTL` 2.5 s, ≤ 400 keys), `obsC`/`chgC` null entries are re-asked after `NET_TTL`, `kgOut` forgets
a 5xx, relief forgets a failed tile. **The interaction is the retry** — and for the stack's own tiles
also a timer: `hiRetry(key, err)` re-runs `hiView(true)` after `Retry-After` (429) or a 3 s + 1.5 s·n
back-off, ≤ `HI_RETRY` 6 times per key (`hi.badN`, cleared when the key lands or on `hiOff`). Before
that, 7 of 120 tiles that got 429 from the API bucket stayed blank behind `… +7 tiles` until the
reader panned (2026-11-04); the glyph now has its own bucket (`neGlyphRateBurst` 400). `netTouch()` (`hiView`, `pinAt`)
drops marks older than `NET_TTL` — whatever the move needs is asked again and re-marks itself if it
fails; a success clears its origin group (`netGroup`: own origin / observed peer / subsidies / other peer); a mark
nobody re-asked fades after 12 s (`netPrune`). `jsonOf(r)` turns a non-OK answer into a rejection so a
`text/plain` 503 never reaches `r.json()` unhandled. Hooks: `neGlyph.fault(mode)` injects faults
(`'offline'` every fetch rejects like a lost network, `'5xx'` every fetch answers 503, `'peer'` only
cross-origin peers 503, `null` off; the fake answer honours `AbortController`), `neGlyph.net()` returns
the marks. Soak step: `m.offline(hash?)` below; `run()` includes it (`{offline:false}` skips).

Side findings fixed with it: a share link without `;relief` left the relief queue counting
(`setRelief(false, quiet)` skipped `relClear`); relief responses landing after a clear re-queued dead
entries and drove `inflight` negative; sub tiles did not return after the subsidy overview recovered
(`subLoad` success now calls `hiView(true)`).

## Weak signal — deadlines, breaker, tree outbox (2026-11-24)

Field report: the page "froze" in a forest with a weak signal (photo + trees + position at the deepest zoom).
What the trace and a throttled-network probe showed, and what holds now:

| Rule | What | Where |
|---|---|---|
| **Deadline** | every request of the page ends: `NET_GET` 20 s / `NET_POST` 30 s for the whole answer (the body is read inside the wrapper), then it is aborted and fails like a lost network (`TypeError('timeout')`, counted `timeout` in `neGlyph.log().n`). A caller's own abort stays an `AbortError`. Before, a request on a dying link hung for minutes behind a busy button | `netGo` (`ne_glyph.go`, under `fetch`) |
| **Breaker** | no request while there is no network: `navigator.onLine === false`, or `NB_N` 4 transport failures in a row per origin group (`netGroup`) → that group is shut for 1 s, doubling to 15 s. A request made meanwhile fails ~50 ms later without touching the network stack (counted `off`). One success closes the group; the browser's `online` event closes all and re-reads the view. A WebView host app sees every request (and every failure) on its own threads — a full view asked again on each position fix was ~100 doomed requests a second | `netShut`, `netTrip` |
| **One repaint per burst, and it asks nothing** | a failure/success re-renders the open card once per 90 ms (`netRe`), not once per tile. That repaint is *soft* (`recard(true)` → `setHTML(html,true)`): the same HTML does nothing, a changed one lands without the 140 ms fade, and it is not "the reader's next move" — `obsFetch`/`chgFetch` do not re-ask what just failed while `net.re` is set. Before 2026-12-04 it did (and `netRecent('change')` used a key `netWhat` never writes): fail → repaint → ask → fail five times a second under a position pinned without network, each round a fade, so the folded finder card was blank most of the time (soak `pack`: *the card stands still*). `online` clears the marks and re-asks for the standing card once | `netFail`, `netOk`, `netRe`, `setHTML`, `swapIn` (`cardH`) |
| **Photo / relief books** | a failed square leaves `tiles` AND `order` (`mtForget`). Before, the key stayed in `order`; once the LRU was full the eviction loop threw `Cannot set properties of undefined (setting 'dead')` inside `otView`/`relView` and the view stopped updating — this is in the reporter's own trace. The layer re-asks by itself (`mtAgain`: 3 s doubling to 30 s) — no pan needed when the signal is back | `relTile`, `otTile` |
| **Tree outbox** | every tree report is written to `localStorage` (`neg-ob`) first and sent in the background, in order, one at a time, until the relay answers. No answer within `OB_SOFT` 3 s (or offline) = **parked**: the card stops waiting (`saved` row with the reader's words + `discard`), the map shows a centre dot (dotted ring for a waiting new tree, `obMarks`), one hint. Retry after `Retry-After` or 2 s·2ⁿ ≤ 60 s, at once on `online` / tab visible / page load. The answer is applied to the card whenever it comes (`trAnswer`, unchanged); after a reload there is no card: `obLate` keeps the marks, refreshes the tile, says `N saved tree reports sent`. Limits: 300 items, 7 days, 10 answered refusals (429/5xx) deliver the refusal | `ne_glyph_outbox.go` (`outbox(io)` pure, `TestGlyphOutbox`), `trPost` |
| **Exactly once** | each outbox item carries `X-Idem: <uuid>` on every attempt; the relay answers a repeat (same key + body) with the first final answer and finishes a keyed write even when the reader's connection is gone. An undo retried after a lost answer is one step, not two | `api_tree_report_idem.go`, `TestTreeReportIdem`, `debug/inflight` → `tree_report.idem` |

Not a PWA: no service worker, nothing stored — what is on screen stays, what is not loaded waits. For a walk without signal the reader takes an area along **for this tab** (§Take-along).
Hooks: `neGlyph.outbox()` (`{n, parked, cur, wait}`), `neGlyph.net()` (marks + `shut` groups).
Probe: `node scripts/glyph_net_probe.js [url] [base,offline,slow,flap]` — emulated phone, CPU ×4, a walking
position with follow on, tree taps + chips under each network; tree POSTs are intercepted (nothing reaches the
peer); prints the longest main-thread gap, requests, outbox drain and id reuse. Exit 0 = no gap > 1 s, no stuck
input, nothing left in the outbox, no JS error.

The Android "isn't responding" dialog of the report itself was NOT reproduced on the desktop (no main-thread
gap > 0.3 s before or after); if it returns: `?trace` + §Field diagnostics, look for `timeout`/`off` counts
and the `online`/`offline` rows.

## Long counts — a Bezirk × a filter (`ne_area_job.go`, `ne_glyph_job.go`, 2026-12-07)

A selection of many KGs (a Bezirk: ~100 KGs, ~10 M cells) used to cost ~20 s per ask just to read
its membership, answered the 1-in-49 sample for ever and left a `…` that never resolved.

**Server** — `/api/v1/ne/glyph/area` is a single flight per canonical query (`neAreaFlight`). An
ask waits 1.2 s; after that the answer is `{pending:true, job:{stage, done, total, elapsed_s,
eta_s, retry_ms, ahead}}` and the work goes on for whoever asks next. Stages: `unit` (reading the
selection, per KG — the built set is held 2 min, ≤ 320 MB, `neStatsKGSetHeld`), `sample`
(figures from the national sample, `approx:true`), `queued` / `cells` (the cell-exact pass, per
0.025° bin). ETAs come from an EWMA pace per stage (`neProgRate`).

Cell-exact: ≤ 640 bins as before. 640 < bins ≤ 2600 (`neStatsHugeBins`; bins = union of the KG
boxes, not the hull) only for a FILTERED ask whose sample matched < 2000 rows (a large match is
already well estimated) — `neStatsExactWant`. Such a pass is the expensive thing and is bounded
four ways: one runs at a time (`neHugeSem`), ≤ 3 wait behind it, one per identity
(`exact:"busy"`), and its START costs one unit of the identity's export budget through
`exportGate` (issued keys: ledger kind `area`; polls and joins cost nothing) — refused →
`exact:"limit"`, the sample stands (+ `X-Key-Hint` when a free key would lift it). The pass paces itself (a built bin is followed
by a pause of its own length: half a core at most — the landing page took 10 s without it). A failed
pass is not retried for 10 min. Finished passes: memo 24 h, also on disk `data/ne_stats/` (≤ 600
files) so a restart or a returning reader gets the figures at once (`age_s`, `pass_s`).
`debug/inflight` → `ne_area_jobs`. A cold pass builds filter bins (~0.7 s each, peer blocks);
`data/ne_fidx/` is capped at 8 GB so a second filter over the same Bezirk takes ~1 min.

**With a key** (2026-12-07; any key — free, issued, a link token; `u.keyed`) the two bounds above
lift, for FILTERED asks: a common match (≥ 2000 sample rows) gets its pass, and a unit beyond 2600
bins or 300 KGs — several Bezirke, a Land — is a *giant*: up to `neStatsGiantBins` (8000) bins and
`neStatsGiantKGs` (3200) KGs, in a lane of its own (`neGiantSem`: a Bezirk never waits an hour
behind a Land), same admission (one per identity, one budget unit, ledger kind `area`). Without a
key the answer carries `exact:"key"`: with figures (the sample's ≈) for a Bezirk-sized unit,
`giant:true` and no figures for a giant — nothing of a giant is read without a key, not even its
estimate. No filter → never a pass (the sample is as good; a pass would read every row of every
cell). A FINISHED count in the 24 h store is served to every asker, key or not (nothing is read
for it; the soak's Land check accepts it as *kept*). A keyed ask is its own flight and cache entry (`Vary: X-Export-Key`).
- *The corner count* (`troChip`): with a selection AND a filter it says the card's own figure (`ivWhole().trees_n`,
  "N trees in <selection>": ≈ while the pass runs, exact when done) — not the view's sample estimate.
- *Membership of a giant* (`ne_stats_kgwin.go`): not the held set (a Land would be GBs) but a
  window — a 0.025° grid names the KGs whose box covers a position, a declared view is read when a
  cell first asks for it, least recently asked views go beyond 192 MB. Same rows, same weights as
  `neStatsKGSet.share`. The walks are local (bins KG box by KG box, sample rows in H3 order). The
  estimate of a giant reads every view once (stage `unit`, N of M KGs; one at a time), is kept on
  disk and is not made again while its pass runs.
- *A large match* no longer ends a pass: the count is exact, the cell LIST for the peers is thinned
  (1 in 2, 4, … by a hash of the id, ≤ 500 000 ids; `coverage.peer_cells_scale`).
- *Only `/ne/glyph/area` makes giants* (`neStatsUnitsG`); exports, masks, tiles keep the 300-KG bound.
- *Polls* of a long count slow down: 6 s → 20 s as the rest grows past 2 → 10 min (`neProgRetry`).

**Kept counts / disk.** Every pass that took > 3 s (not only the huge ones) is written to
`data/ne_stats/` — after a restart, or when the 16 MB memo dropped it, the answer is read back
instead of counted again (≤ 640-bin units: served at once, recounted in the background after 2 h).
The directory is bounded by age (24 h), files (600), bytes (256 MB; one answer ≤ 8 MB) —
`neStatsDiskSweep` at start, every 32nd write and when a write crosses a bound; dead `*.tmp` go.
`data/ne_fidx/` (`neFidxDiskSweep`: at start, every 64th write, one at a time): a bin's directory is
named by its state, so a bin whose data changed is never read again — bins untouched for 14 days go
(reads touch the mtime), dead `*.tmp` go, then oldest-first down to 9/10 of the 8 GB cap or until
6 GB of the volume are free. Both lines on `debug/inflight` (`ne_area_jobs.disk_*`, `ne_fidx.disk_*`).
A Land's pass writes ~1.5 GB of bins (≈ 330 KB each).

**Page** — every area answer of the three asks (`setAreaGet`, `ivAsk`, `fltIv`) passes `jbSee`,
which returns the ms until the next ask: the asks follow the server's pace and never give up
while a job reports. `jbHTML` renders the estimate where `…` stood (hairline bar · stage · % ·
≈ time left; one 1 s ticker moves every bar in place). A count of a whole selection that takes
longer than 10 s joins the watch list (`localStorage neg-jobs`, ≤ 6, a day): it heads the recent
list (↺) as *counts* with its bar or its result, the ↺ button carries a dot (pulsing = running,
steady = finished unseen), and the list polls on while the reader looks elsewhere; a tab that
returns within 2 h resumes. Done → the figures replace the ≈ ones and flash once; elsewhere on
the page a one-line hint; a hidden tab gets a ✓ in its title. Tapping the row returns to the
selection + filter, served from the 24 h store.
- *A finished row that is counted again* (its day is over, the data moved) keeps its result and reads
  *updating* (`w.rf`); the new figure replaces it only when it is a count, not an estimate.
- *The filter in a row* is the server's wording (`words` in every area answer, pending ones too) — a
  row made before the page's own wording had loaded no longer shows the raw expression.
- *`exact:"key"`* (`jbKey`): a key in this browser → the tab starts sending it and asks again. None →
  the result block gets one quiet line (*≈ 1-in-49 sample · count exactly*,
  `F._ky`), a giant selection the note (*… · counted with a key*). Both open the export menu on its
  key line (`jbKeyGo`: `lim.ask=2` → *exact count*,
  the button pulses twice); `xFree` → `jbKeyed` closes the menu and asks everything again.

## Take-along — an area for a walk without signal, `;offline` (`ne_glyph_offline.go`, 2026-11-30)

The tree finder with children, where the bars end. **Not a PWA**: no service worker, no storage — a `Map`
of answers (Blobs) in the tab's memory that the page's one `fetch` wrapper reads before the network
(`ofTake`) and after a failure (`ofBack`). Closing or reloading the tab ends it (`beforeunload` asks;
`pgCheck` never reloads a tab that holds an area). Every layer keeps its own code path — a tile evicted
from the page's LRUs is asked again and answered from the pack — so pan, zoom, follow, tree in sight and
*tallest in range* work as online. Labelling trees offline is the outbox (§Weak signal).

| | |
|---|---|
| **start** | export ▾ menu → row *offline* → **⛶ area…** (lucide `scan` + the limits as a caption: `≤ 2.5 km · 56 MB / this tab only`; no permanent control). The row is offered **only where an area can be placed** (`ofFit`: full resolution, and the device's largest side is ≥ `OF_MINPX` = 44 px on screen); a held area keeps its row at every zoom (*stop* / *release*; *resize* is disabled far out). Link token `;offline` / `;offline=WxH`; hook `neGlyph.offline(true \| 'pick' \| 'keep' \| 'cancel' \| {w,h} \| false)` |
| **chooser** (`ofPick`) | **the view is the reader's — the page changes neither zoom nor layout** (until 2026-11-30 it went full screen, zoomed the box under the frame and zoomed back). A frame lies over the map as it is, a milky veil (one `box-shadow`, no blur) over what stays out; the reader moves the map under it. The frame is the free part of the map; where that would hold more than the device's largest area it is the small dashed square of that size in the middle. Too far out for a square one can place → dotted, the bar says *pinch in to place the area*, *keep* is disabled. The bar: `1.3 × 2 km · needs about 19 of 64 MB · every layer`, a meter along its bottom edge, *cancel* / *keep* (Esc / Enter). Taps select nothing. A held area's outline stays visible (resize = old box against new frame). Nothing is fetched before *keep* |
| **how much** (`ofAll`, `ofSwitch`, 2027-01-01) | **a small area takes every layer, a large one what is switched on.** Small = everything fits in `OF_ALL` = .72 of the device's cap; each device's default area does (1 / 1.6 / 2.4 km), a phone's limit is ~2.2 km, a desktop's ~3.5 km. The chooser, the hint and the menu row say which (*every layer* / *map, observed and trees*). In a large area a layer switched on later is fetched into it while there is a signal; without one the page says *photo · not in this offline area, comes with the signal* and fetches it when the signal is back; no room → said, nothing fetched. A layer switched off makes room when the cap is reached |
| **what** (`ofPlan`) | in a small area **every layer, on or off** (2026-12-04: an area kept with the trees off had no crowns; diff, subsidy and the photo were never in it): crowns (apex LOD 0·1 + flags), pictures of all LODs — declared, profile, observed, change (+ the time window when one is set), diff, roads, subsidy `sub`/`subc`; tree sheet LOD 2 in both colourings; photo z 12–18; the 1 m relief, slope and traces z 13/14–16 and the heights z 13 (`ofSheetL`; an address not asked for yet is asked by `ofSheets` and its squares join the running pack), the 25 m relief z 13 as their stand-in (to z 17 without the 1 m sheet); species dictionary; the subsidy frame + passes a layer's first tap asks. What is on comes first in the walk's order, the rest after it (`X`) |
| **reach** (`ofReach`, `ofUnder`, `ofUz`) | three rings, the dearer the level the tighter: **the box** (crowns, LOD 1, photo z 16–18, relief z 17) · **twice the box** (LOD 0, photo z 15, relief z 15–16) · **the widest view of the near levels, or `OF_OUT` = 3 box widths when that is wider** (as tall as the screen, centred on the box: LOD 2, photo z 12–14, relief z 13–14). Contract: **from the box's centre every zoom from street level out to `HI_LOD0` is whole** — where the level in use ends, the next coarser one the pack holds is laid beneath (pictures: the page's own under-LOD rule; photo: the sheet beneath, `ot.uz`). Crowns and relief end with their ring; farther out than `HI_LOD0` the map thins to the overview |
| **quiet** (`ofSkip`, `ofSkipU`) | while the signal is away, what the pack does not hold is **not asked** — tested by the picture's **own address** (`hiTile` `U0`; it used to test the base picture only, so a layer not held was asked and failed) (no shimmering placeholder, no retry timer, no failing request); `ofWake` runs the tile pass again when the signal is back |
| **size** (`ofSize`) | default 1 / 1.6 / 2.4 km, largest 1.5 / 2.5 / 4 km a side, cap 32 / 64 / 128 MB by `deviceMemory` / touch / data saver. `OF_COST` = cost per layer (a km², the rings, a km of edge, memory / air), the one table of `ofEst` / `ofMem` and the ledger (`neOfflineEstBytes`); measure with `neGlyph.offline().lay` at two sizes when a layer is added (`ofLay` names its addresses) |
| **while loading** | the map stays live: ≤ `OF_PAR` in flight, 1 while pictures *of the view* load (`hiLeftBy`, not the bare counter) or fingers are down. **Said where loading is said**: the map's status note reads `offline area · 33 % …` (`ofSay`; while the page's own pictures load their line carries it in front, `ofSayPre`), the card's rule + the line under the link icon fill, the dashed outline of the box is drawn stronger, the menu row says `resize · stop/release` and the figures. A standing pack says **why, and only when true** (`ofl.why`: *waiting for a signal* = no network / origin shut, *the server asked for a pause* = Retry-After; a gap between two requests says nothing — it used to say *waiting for a signal*) |
| **cost on the phone** | (1) the planned requests run in a **Worker** (`ofWk`, source = `ofBody` + `ofWMsg` of the page): fetch → Blob → one message with the handle; queue, politeness and breaker stay on the page. No Worker / it errors / goes silent → `netGo` on the page for good (`?kx=ofw` forces that). (2) `--ofp` is written on the two elements that draw it (`inner`, `.gt-kk`), **never on the figure**: a custom property is inherited, one write restyled the whole map per percent — with (1) that was ~50 % of a throttled main thread while a pack loaded, now 0 long tasks. Not on the card's box either (`lift()` watches its style) |
| **serve** | hard classes (tile, photo, apex, relief) from the pack at once; soft ones (flags, cell docs, dictionary) only when down or failed. Another pixel density **or mark size** stands in when down (`ofCanon` strips `ss ds late hl` and the subsidy `f=1`; `hl` was missing — held change / diff pictures did not answer); on a weak line the network gets `OF_SLOW` 2.5 s, then the held stand-in is shown (`ofStand`); photo zoom is capped at 18 when down |
| **status note** (`ofVia`, `ofMark`) | a settled view says `N cells · 0.4 s` when the network took part (`hi.tE`, measured **once** — it used to recompute from a stale `t0` and count up offline), **`· offline area`** when the pack answered all of it, **`· edge of offline area`** when something in view lies beyond what is held. Never longer than that |
| **sync** (`trSync`, `trDown`, `ofWake`) | the species/measure delta poll (`/trees/taxa?since=`) is **not asked while down** (browser offline or the peer's breaker shut; it used to fail every 45 s) — it looks every 4 s without a request. Back on the line, in this order: the outbox is kicked (the reader's saved reports, in order, exactly once), then the delta with `since` = the rev each tile was read at — a held tile brings everything said since the area was taken. Triggers: `online` event, `ofWake`, the poll's own tick. Checked by `scripts/glyph_net_probe.js … offline` (8 queued → 8 distinct ids, 0 left) |
| **follow** | the default box follows the walker while a signal lasts; a chosen box stays where it was put |
| **accounting** | once per chosen area `GET /api/v1/ne/glyph/offline?w=&h=[&l=layers]` (metres only, never where; `X-Export-Key` when the reader has one): export gate + ledger kind `offline`, bytes = the estimate. 429 → the area is released with a hint. `docs/accounts.md` |

Probe: `node scripts/glyph_offline_probe.js [url]` — emulated phone, CPU ×4, opens a `;offline=WxH` link and samples
every 2 s until the pack is ready: pack state, what the status note / hint / row say, main-thread gap, long tasks, frames;
then the chooser far out and close in. Exit 0 = ready, no gap > 400 ms while loading, the note named the pack, the row
never said *waiting for a signal* on a live line, the chooser moved nothing. `PROF=20` prints the loading phase's CPU
profile (native callees named with their caller) — run it before believing any guess about "the pack is slow".

Triage: `neGlyph.offline()` → `{on, st: load|ready|part, w, h, box, n, total, bad, held, by{class}, bytes, cap, hit, alt, miss, missed[], line, fit, why, say, worker{on,dead,n}}`;
`missed` = the last 12 URLs asked while down that the pack did not hold, `missHard` = how many of them were pictures / photo / relief / crowns (must stay 0: those are skipped, not asked), `gaps{pic,photo,relief}` = points of a 12 × 12 grid over the view that no shown picture covers (0 = whole).
Soak: `m.pack()` (chooser → keep → loads while panning → `fault('offline')` → every zoom and layer, a walk,
tree in sight, tallest in range → resize → release → live again); part of `m.run()`. Every offline view must be **whole** (`gaps` all 0, z 4000 → 112, photo and relief on) and **quiet** (`missHard` unchanged). The step refuses to
run in a tab that gets no animation frames (a throttled headless tab cannot zoom).

## Tile queue — a view larger than two cores (`hiGo`, `ne_glyph_queue.go`, 2026-12-14)

**The case (2026-12-13).** A phone held a full-resolution view of 7 400 km² (90 LOD-2 tiles × base + veil + tree
sheet = 270 pictures, most of them cold). The page asked all of them at once; two render slots served 2–5 a second;
every request still queued when the page's own deadline ran out (`NET_GET` 20 s) left the queue unrendered — 434 in
waves, each retry at the back again. 44 tree tiles used up their six tries and stayed blank until the reader
reloaded the page. 150 requests in flight is the public gate's cap, so everything else the reader did was refused,
the free key among them. No log said so (the gate sits outside the request log).

**Rule: ask at once, wait in the page, never in a queue the deadline can cut.**

| Part | What it does | Where |
|---|---|---|
| **Answer first what is held** | 304, RAM / disk tile cache and a veil re-poll with nothing new are answered before any queue — a warm view loads in one burst, as before | `handleNEGlyphTile`, `neTrsServe` |
| **A reader's share of the render queue** | one client address holds ≤ `neTileQueueCap()` = 8 × slots tiles (queued + rendering). A tile past that is answered at once: `429 · Retry-After: 1 · X-NE-Busy: <cap> · no-store`. Only for a request carrying `X-Tile-Queue: 1` (a header, so tile URLs and every browser's cache stay as they are; an old tab and the warm replay queue as before; a page on loopback — the soak — sends it and is one reader). **No address is kept**: the counter is keyed by a hash of it salted per process start, lives only while that reader has a tile queued and is never logged. Two readers wait behind `cap` tiles of each other, not behind a whole view | `neTileQueueEnter`; `debug/inflight` → `ne_tile_queue{per_client,clients,held,peak_per_client,admitted,bounced}` |
| **Busy is not a failure** | the page keeps a bounced tile in its own list (`hgB`; entry and shimmer stay, `hi.left` counts it, no retry is spent) and asks again as earlier tiles come back: at most `k` (from `X-NE-Busy`) presumed-cold asks out at once (`hgCold`: a re-ask, or anything out > `HG_COLD` 400 ms), **nearest the centre of the view as it is now first** (`hgPick`). After `HG_BOUNCE` (120) bounces the 429 goes to the caller (→ `hiRetry`) | `hiGo`, `hgStart`, `hgBusy`, `hgPump` |
| **What the view no longer wants is never asked** | before every start and on every change of the view box the lists are swept: a tile not in `hiWant(hiLOD())`, of another downscale, an old filter / change window / tree ink leaves unasked (`HgSkip`: entry dropped, no failure, free to be asked again). The server renders what is on screen | `hgCur`, `hgSweep`, `hgGone`, catch in `hiTile` |
| **Requests out ≤ `HG_MAX` (96)** | below the gate's 150 with room for everything else; re-polls (`fltRepoll`, `treeRepoll`) and resamples ride a slow lane of `HG_LO` (4) and are bounced / re-asked the same way | `hgLo` |
| **A refusal holds the queue** | a 429 that is not *busy* (rate limit) holds every start for its `Retry-After` (1–10 s); an open breaker (`netShut`, device online) holds until it closes — the queue is not emptied into failures that each cost a tile a try | `hgPump` |
| **No hole stays** | a tile out of tries (`HI_RETRY`) gets them back after `HI_REVIVE` 15 s, doubling per tile that gives up again (≤ 5 min), while the view stands, the tab is visible and the device online; the `online` event gives all of them back at once. Before, only a pan asked again | `hiGaveUp`, `hiRevive`, `hiReviveArm` |

Measured in the model (`TestGlyphTileQueueJS`, `testdata/ne_tile_queue_harness.js`: virtual clock, 2 slots × 0.5 s,
share 16): the 270-tile view — 90 held tiles in the first 1.5 s, all 270 in 45 s (= 180 renders at full throughput),
434 requests, peak 96 out, longest wait of any ask 4 s (was: 20 s and cut), none failed; a pan after 3 s: 188 tiles
never asked. Watch on a live page: `neGlyph.queue()` → `{out, cold, fresh, waiting, slow, k, cap, peak, sent, bounced,
skipped, hold}`; the telemetry counts a busy answer as `tile.busy`, not as a 429 (`telN`). `?kx=stq` starts every
ask at once (no pacing); the busy answer is still obeyed. Soak: *tile queue drained, never past its cap* in `ux` and
`check`.

The API bucket is no longer charged for glyph requests (`neReadGate`: ONE bucket per request — the card's
`/ne/stats` got the 429 of a tile burst). Refusals of the public gate are in the journal now:
`journalctl -u umfeld-at | grep '🚧 public gate'` (one line per 10 s while they happen: counts per reason, clients,
keyed, an example path; never an address).

## Tile cache — RAM, disk, ETag

`handleNEGlyphTile` answers in this order: (1) `If-None-Match` equals the key's ETag (`"t"+sha256(key)[:16]`) → 304,
no cache read, no render (only complete tiles are ever sent with the ETag; the handler's own ETag also keeps its
`max-age=600` — without it the cache middleware rewrites to 120 s); (2) `neGlyphTileLRU` (64 MB); (3) disk
(`ne_glyph_tile_disk.go`, `data/ne_tiles/`, ≤ 4 GB and ≤ 400 k files, least recently used first, `NE_TILE_DISK_MB=0`
= off, off under `go test`); (4) render behind the gate (`NumCPU` slots). The key carries every state the picture
reads, so a disk tile never needs invalidation — a moved state is a new key and the old file ages out. Survives
restarts; shared by all readers. Numbers: `debug/inflight` → `ne_glyph_tiles.disk{hits,misses,writes,bytes,files}`
and `etag_304`. Why (2026-11-10): reader tiles at LOD 2 had p50 1 s / p90 8–17 s — queue time behind two render
slots — while the same renders unqueued took ~150 ms.

## Paint budget — phones

Symptom: a phone browser (DuckDuckGo = Android WebView, which rasters on the app's UI thread) froze
with the ANR dialog after the page had been open a while and the user pinched into the full level,
status still "loading…". Three things made the paint heavy and unbounded; each has a knob and a line in
`neGlyph.state().mem`:

- **Under-LOD cull** (`hiUnder`, `hiCull`): the three LOD groups are stacked, and before, every tile of
  LOD 2 and LOD 0 under a LOD-1 view stayed painted — three 872×1292 bitmaps per screen area, times
  the overlay. Now, once every wanted tile of the LOD in use is `ok` (base **and** the view's overlay),
  tiles of the other LODs that touch the view get `display:none` (`e.hid`, `mem.under`). Subsidy tiles count like the profile's overlay here (`hiUnderMiss`). While the
  new LOD is still loading they stay as the backdrop. `dbg` logs `under-lod hidden|shown lod=`.
- **Device-sized cache** (`HI_KEEP` from `navigator.deviceMemory`: ≤ 2 GB → 32, ≤ 4 GB or touch → 56,
  else 160 tiles ≈ 1.1 MP each; `mem.keep`): `hiEvict` evicts **off-screen tiles only**, oldest first,
  so a tile on screen is never dropped and re-fetched; `mem.evicted` counts, `dbg` logs `evict n`.
  A tile evicted while its fetch is in flight still releases `hi.left` (was a leak → busy forever).
- **Load fold** (`lf`, `LF_N=12`, `lfSync` from `gvBusy`): from 12 pending pieces (tiles + relief + photo) the card
  folds to its header — not a fold the reader made, not while the reader is in the card — and once nothing is pending
  for 450 ms it unfolds in the reduced mode (`setOpen(false)` first); the chevron ends the automatic part; `;min`
  is not written to the hash while the fold is automatic. The res-9 veil sheet stays until **every** exact veil tile
  of the view is in (`fv9Hold`), one swap at the end instead of lifting tile by tile.
- **Downscaled tiles far out** (`ds=2|4|8`, `hiDS(lod)` from `fltDP`: a tile px covering ≤ ½ / ¼ / ⅛ device px;
  the server box-filters the finished tile with `neGlyphTileDownsample`, LRU key `/ds4`, tile key `~s4`): at the
  lowest full-res zoom a LOD-2 tile was drawn at a twentieth of its size, and a tall phone (412×915 @ 3×) needs
  ~100 of them per screen — the old flat cap of 48 nearest the centre left stepped holes in the corners (relief
  and veil included). Now the cap grows with the downscale (`hiCap` = 48 · min(ds, 4)), the budget counts a
  tile as 1/ds² (`hiCost`, `hiLoad`), a tile of another `ds` steps out once its twin at the current one is in
  (`hiCull`), and `hiEvict` drops stale-`ds` variants first. Relief / photo squares: `mtFit` steps the Web-Mercator
  zoom coarser until the squares that touch the view fit `RL_TILES` (48) / `OT_TILES` (64) instead of cutting
  nearest-first.
- **No live transform in an Android WebView** (`NOLIVE` = `WV`, or `?nolive`; `?live` / switch `ulive` lifts): at
  full resolution a gesture is a run of plain viewBox commits, no CSS transform and no promoted layer. This is
  the proven cure of the WebView freeze of 2026-11-12/13 (`?run=mit&r=21`: *cure ulive (alone it cures)*,
  §Field diagnostics). `WV` = Android, a Chromium UA, and `userAgentData` brands naming none of the stand-alone
  browsers (Google Chrome, Edge, Brave, Opera, Samsung Internet, Vivaldi, YaBrowser); `?nofs` forces it, `?fs`
  lifts it. Five guesses made on the way — "paint lite" rounds 1, 2, 4, 5 under `figure.pl` (tiles not added up
  and not supersampled; no blur/filter/promoted crown canvas; tile pictures unclipped and unfaded; no animation
  in the SVG) and CSS instead of native full screen in a WebView — were shown unnecessary by the same run and
  are **removed**; do not bring them back for this freeze.
- **iPad: full screen by CSS only** (2026-11-21, `IPAD` = `navigator.platform` iPad, or Mac with touch points): iPadOS ends
  native full screen by itself when a text field takes the keyboard — find box, filter, the species search ("full screen
  collapses"). `fsToggle` does not ask for native there (`?fs` lifts it). Net for any other touch browser doing the same:
  `fullscreenchange` with a text field of the figure focused ≤ 1.5 s ago keeps `fsOn` (CSS) and sets `fsNoNat` for the session.
- **Page translation** (2026-11-23, a phone with Chrome's auto-translate on froze at LOD 2 under `;f=ht>=30` + trees; no `?trace`
  was running — read off the request log: ~80 veil tiles re-polled every ~6 s for 2½ min while the bins built): a translator replaces
  every text node and translates every new one, so text rewritten with the same words is a job each time. `hx(el).h=` / `.t=`
  (status note `tN`, filter readout `fN`) and `hiLegendNow` skip a write equal to the last one (string kept on the element — the
  DOM cannot be compared, the translator changed it; every writer of `tN`/`fN` goes through `hx`); `fltRepoll` skips decode, swap and
  readout when a poll's `X-NE-Tile` counts are the standing ones. Measured with a stand-in translator (text node → `<font>`, 150 ms):
  legend rewrites 19 → 14 per 10 s on a cold view — what is left is real progress (*N bins left*). **Not confirmed on the device.**
  Same day: `translate="no"` on the three live readouts — status note `.gt-n`, filter readout `.gf-n`, in-view legend `.lg12`
  (they stay English under a translator; everything else is still translated). Keep it on any new readout that is rewritten while
  tiles load. If it recurs: `?trace` on that phone (the env row does not record translation yet — `html.translated-ltr/rtl`).
- **One script, one name per function** (`TestGlyphScriptNoDuplicateFunctions`): the legend's `trKey()` once replaced the species
  search's `trKey(s,ae)` — one chip (Fichte) whatever was typed, Enter took it. The legend's is `trKeyLine`.
- **One raster per batch** (`hiCommit`/`hiFlush`, `hi.cq` + `hi.cq2`): a landed, decoded tile waits and the whole
  batch joins the SVG on one timer (400 ms while `lf.on`, 120 ms else); readout/legend/`fltCardFix` once per batch;
  `.hi.ld` turns the per-image fade off while heavy. Relief squares go through the same batch (`cq2`, not counted in
  `hi.left`). Every insert re-rasters the blended stack, and on a phone that raster is slower than a frame.
  `hiCommit` must sit at **script scope** (it was once declared inside `hiTile` — tiles saw it, `relFetch` got
  `ReferenceError`, the hillshade never appeared; `?trace` column `rel` shows it).
- **Relief close in from the 1 m terrain model** (2026-12-30, `ne_glyph_relm.go`): 512 px AVIF, z 12–16,
  at the address in `tiles` of `<peer>/tiles/hillshade-1m.json` (it carries the version: a new one drops every square),  light from four sides, flat ground 180. Live only while
  `<peer>/tiles/hillshade-1m.json` says `status.ready` and `status.complete`; `rmProbe` asks while the relief is on and
  the view is deep enough, at most hourly (404 = not there, telemetry class `probe`), and both directions switch without a reload.
  Its own group `.ov-rm` in `rl.o`: **multiplied**, tone 0..180 → 0..255 so flat ground changes nothing (over a veil in the
  dark theme inverted + screen). One sheet at a time (`rmSettle`): the old one stays until the new one is complete, 4 s at most.
  Without AVIF (`rmAv`, or two pictures **in a row** that fail to decode; the best set is tried again after 1, 2, 4 … min) the WebP squares of `tiles_webp`. The 25 m sheet stays below z 12, and
  for a screen that needs more than `RM_N` = 40 squares.
  **Phones** (2027-01-01, "the finest squares do not load"): the zoom is picked by the screen's pixels (`relZd(2)`) — by CSS pixels a phone
  got z 13 where z 15 was due; no answer from the JSON is asked again by itself (`rmLater`: 5 s, 15 s, 60 s; 12 s to answer, the 25 m queue waits 4 s);
  a retry that fell due in the pocket is made on return (`mtWake`, also on `online`); a square that does not decode or show is asked again
  (`mtErr`), never left as a hole; every work canvas gives its pixels back (`cvFree` — Safari's canvas budget).
  Browser → peer only: no relay (a QGIS project has the peer's own source, `ne_mvt_relm.go`),
  no look-ahead — the peer's traffic is metered. Its `attribution` stands in the legend line.
- **Relief modes** (2026-12-30, `ne_glyph_relx.go`, server side `ne_mvt_dem.go`): the relief button's looks (§Opacity panels). `;relief[=mode][:strength]`, e.g. `;relief=slope:0.7`;
  no word = shade, no number = the mode's own strength (`neReliefModes`, one table for page, link and QGIS). Above one half the
  land use steps back (`neReliefFill`, page `rxFade`); veils, marks, roads and trees stay above every mode.
  - *shade*: as before. *ground*: the bare model in grey, contrast set by the view (`rxGain`), so flat land shows its forms.
  - *traces*: small forms as a **lit surface**, a sheet of its own under the shade (`.ov-col`), made on the page from the peer's numbers in a
    worker (`rxDo`; without one on the page, one square at a time). To z 13 from `height` (`rxFar`: each form against the ground within 3 px, divided by the roughness
    within 14 px, plus the same once more at 20 / 40 px so ridges and valleys stand behind it), from z 14 (`RX_TN`) from `traces-1m` (`rxNear`).
    Light from the north-west, cool hollows, warm light (`rxInk`). Heights carry a 64 px margin from the eight neighbours — without it every square has an
    edge; a square is painted again when a neighbour arrives. The zoom follows the **screen's** pixels, not CSS pixels (`rxSrc`), within `rxCap` squares (40; heights 28).
    Never make them from the finished shade far out: that gave grey worms without mountains. That older sum (`rxTraces` = `neTraces`, `TestTracesPage`)
    remains the stand-in without the peer's sets, and is what packs and the QGIS project draw.
    A sign, not a finding: it names nothing — a colour for "man-made" also lit up ledges in rock.
  - **A covering mode (`rxCov`, `svg.rel-c`) is ground**: right after `.ov-obs`, under marks, trees, roads, names (`relLift`), from weight .8 (`RX_FULL`, `rel-f`) the
    land use is hidden, not just covered: a square on its way is page, never a hole with cells in it (far out `rxFade` = 0; a filter's answer stays). Trees multiply over the grey modes only
    (`rel-n`); over slope / height two colour scales would mix into a third. The tree heights' ground veil is off there.
  - A new zoom's sheet appears as a whole (`rxSettle`, `RX_HOLD`): going in the old one stays, going out the new one fills in beneath it.
  - The looks' pictures in the panel: `scripts/ne_relief_looks.py` → `data/ne_relief_looks.webp`.
  - *slope*: six fixed classes (`neSlopeClasses`), *height*: colours stretched to the view, metres in the legend. Both from the
    peer's 25 m heights (`/api/v1/heightfield`; its first and last values stand **on** the box's edges), up to z 10 and when the
    peer is silent from the national grid `data/ground_at.bin.gz` (BEV ALS DTM, CC BY 4.0).
  - **The peer's finer sheets** `slope-1m`, `traces-1m` (z 12–16), `height` (z 7–13) take over by themselves once their TileJSON says
    `ready` and `complete` (`RX_TS` / `rxProbe`, server `neTerrainNow`); same contract as the 1 m hillshade; the finest zoom is the TileJSON's `maxzoom`.
    The page reads them from the peer like both hillshades. A QGIS project gets them through our relay `mvt/ground/{relief|slope|traces|height}/{z}/{x}/{y}.webp`
    (`ne_mvt_ground.go`): the caller's key or link token, one unit a tile, kind `layers`. `?v=` = the version: current → a year, else 5 min.
  - `alpha` "binary…" or "0 or 255…" = the tile's alpha is the border, nothing is clipped here (`neReliefCut`, `relVer`).
  - A coarse sheet lit from four sides (`encoding.light` "azimuths …") is 1.5–2.3 × softer than the north-west one: its weight is × `neReliefFour` (page `RX_W4`, QGIS `neReliefGain`), only while that sheet is served.
  - Offline packs hold all looks (§Take-along): without a signal `ofLv` picks the level the pack holds under the whole view, in `rmZ` and `rxFit`.
- **Relief tone curve, not a key** (2026-11-21): flat ground (tone 180) is re-centred on the overlay blend's neutral 128
  (0..180 → 0..128, 180..255 → 128..255; `relBake`, fallback filter `#relf`, relay `neLayerReliefBake`). The former alpha key
  punched a hole wherever a slope's shade passed through 180 — contour slivers, **triangles** at z ≥ 16 where a 25 m cell
  spans dozens of pixels. Do not bring an alpha key back.
- **Relief tileset version** (2026-11-21, the peer's rebuild `5.1795274706.1-0818165f`; format `<render>.<registration>.<patch generation>-<outline sha>`, the whole string is the key): the peer's tiles are `immutable` for a year, so
  the cache is keyed on `version` of `<peer>/tiles/hillshade.json` (TileJSON: minzoom 10, maxzoom 17, native_maxzoom 13). Page:
  `relVer` asks at most once an hour while the relief is on, every tile URL carries `?v=<version>` (ignored by the server), a change
  → `relClear` + `relView`; no tile before the first answer, floor `REL_V0` when there is none. Relay: `neReliefVersion`
  (same hour, lazy — no loop), LRU keys carry the version, a change drops `rel/` + `relraw/`, answers carry
  `X-Tileset-Version`, `ETag` = the version (`If-None-Match` → 304 before any peer request) and `max-age` one day;
  `relief_version` + `relief_alpha_binary` on the `ne_mvt.layers` inflight line. Relayed tiles live in RAM only (the 64 MB
  layer LRU), nothing on disk; the baked tile is 8-bit **grey** when fully opaque, else **paletted** (index = grey, 255 = transparent), best
  compression — ~⅔ of the peer's RGBA bytes inland, ~½ at the border.
- **Lake Constance** (2026-12-08): the outline we serve for `AT` follows the cells — the two open-water vertices of the
  OSM relation (a triangle of empty "Austria" beyond the last cell, a sliver of lake cells cut off) are dropped at load
  (`ne_glyph_admin_lake.go`, `TestGlyphATLake`); the border on the lake is the straight shore-to-shore line where the
  cadastre ends. The peer's relief alpha is cut on the outline it fetched: until its next rebuild a strip of hillshade
  (the Rhine dam's tip) may show beyond that line with no filter on.
- **Relief border = tile alpha** (2026-11-21, tileset 5.x): alpha is binary at the source, 255 = inside Austria AND terrain,
  cut on the outline we serve (`/glyph/admin/outline?c=AT`). The page does **not** clip; `relClip` (the `#relclip` path)
  is the fallback `relVer` switches on only when the TileJSON `alpha` no longer starts with `binary`. No blur, no despike:
  a seam is reported to the peer (z/x/y, pixel rows/cols, lon/lat, grey values across the line, straight in EPSG:3035 or
  Web Mercator; check `<peer>/tiles/hillshade/seams.json` first — authoritative only when `seam_check.complete` and
  `seam_check.tileset_version == version`). Attribution: TileJSON `attribution` verbatim (legend line, QGIS `rights`).
  What the rebuild settled, so **do not add back**: a despike / seam filter (seams are fixed at the source; the one we tried
  never shipped), the CSS blur past z 13 (the DTM is interpolated before shading — oversampled, smooth; do not sharpen
  either). Alpha is taken as given (strictly 0 or 255, 0 = no data, an empty square
  is 204; the tone curve never touches it). The clip to the state border `#relclip` **stays**: products are rectangles and
  some carry real terrain across the border (z12 2156/1436, Liechtenstein west of Feldkirch). Known left-overs are the peer's to reprocess — a straight step from a corrupt DTM tile
  (e.g. z15 17294/11534 col 190), ≤ 5 m horizontal offset inside ~580 older products: no workaround, report via the
  peer's `/api/v1/flags`.
- **Relief without an SVG filter** (`relBake`): the curve (then still the water key, alpha = |R−180|·127, formerly `filter=url(#relf)`
  per `<image>`) is baked into the pixels on a 256-px canvas at decode time (`createImageBitmap` → `toBlob`);
  the filter stays only as the fallback. A dozen filtered images re-ran the filter at every repaint of the
  stack — on an emulated 384×721 @ 2.8 phone that was ~1 s of blank hillshade per tile batch (the "flashing").
- **Filter row height settles early** (`fltSet` provisional chips from the canon groups, `.glyph-filt.act .gf-n`
  min-height 2 lines, `fltChips`/`fltRow` call `fsFit()` synchronously): the map is fitted when the row appears,
  not again when the Worker's words / the readout land, and never with a delay (the ResizeObserver callback
  waited behind the Worker reply → the svg overflowed its box by 26 px for ~0.7 s).
- **Status note over the sheet** (`.gt-n` bottom = `calc(100% + var(--tip-h))`): an observer IIFE after
  `main.classList.add('js')` sets `--tip-h` to the card's height while it is a bottom sheet over the map
  (`fs` + `--sheet:b`); verified on the phone emulation, folded and unfolded.
- **Off-thread decode queue** (`hiDecode`, `dec`): a tile's PNG is decoded via `HTMLImageElement.decode()`
  on the same blob URL (Blink shares the decoded frame by URL) before its `<image>` joins the SVG, at
  most 2 (touch) / 4 at a time — a burst of 30 tiles lands over frames, not in one paint. `mem.decQ/decN`.
- **No per-frame SVG animation on touch** (`@media(hover:none)`): the shimmer `.ph` keyframes and the
  image fade-in repaint the whole SVG every frame while anything loads; phones get a static placeholder.

Verify: `m.check(hash)` now asserts `under-lod hidden`, `decode drained`, `no leaked <image>`, `cache ≤ budget`;
`m.stress(kg)` walks a LOD-1 window past the budget (`run()` includes it; `{stress:false}` skips) and
returns `keep/peak/evicted/shownMax/maxLeft`. Emulate a phone first (`coarse` → keep 56) to test the
mobile path. Found with it the same day: a server data race — `neChangeKG.rows/deltasOf` filled their
lazy caches unlocked while a tile burst of one KG read them (`fatal error: concurrent map read and map
write`, process restart mid-session). Now `rowsMu`/`deltasMu`, and `neChangeAppend` is copy-on-write
(drops the loaded KG, next reader reloads) — `TestNEChangeProtocol` runs 8 readers under `-race`.

**Picture ring ≥ 1 device px** (2026-12-03, `rg=2`): the exact clip below only adds up across a seam while the image's own
rectangle edge lies OUTSIDE the seam pixel — a browser multiplies the clip's coverage with the rectangle's, so with a ring
narrower than a device pixel the two neighbours sum to less than one and the page shows through (headless Chromium, DPR 1,
`#sel=…;full;at=4564,1891,11`: LOD 2's 3 tile px = 0.3 px, 17 % missing, a pale grid; `plus-lighter` cannot cure it,
`shape-rendering` and an SVG `<clipPath>` change nothing). The ring is now per LOD, `BLEED_PIC=[12,12,32]` =
`neGlyphPicRing2`: one device px at the smallest scale each LOD is shown at, down to a ~280-device-px map. Asked with `rg=2`
(`hiRG`: base, obs, tree sheet; own cache key; a page from before keeps its 3 px without it), LOD 2's cell list is padded
to match (`neGlyphGeomPadOf`, the ring must hold real cells: the downscale filter reads it). **Never shrink a ring below
one device px**; a new LOD or a lower `HI_MIN` needs the sum redone. Check: magenta backdrop on `.glyph-main` + `svg.glyph`,
screenshot, no column/row brighter in R+B than its neighbours — at 400 px @1 z 8, 412 px @2.625 z 317, desktop z 11 and 111.

**Picture tile seams**: base and `v=obs` tiles carry a 3-px ring but are translucent (alpha = dominance), so the ring two
neighbours share composited twice — a band of other tone along every seam, 14 px at 2400×. Each picture is clipped to exactly its
tile (`clip-path: inset(ring − var(--pe,0px))`; `--pe` is only the `?deep` panel's knob). Safari 26, checked with the panel: any
overlap, even one screen px, is a visible hairline; exact is not. Blink (Android, 2026-11-12) anti-aliases that clip: two
neighbours covering a seam pixel c and 1−c composite source-over to 1−c(1−c), so up to a quarter of the page shows through — a pale
hairline at fractional scales (DPR 2.625). There the pictures of one LOD group **add up** (`mix-blend-mode: plus-lighter`, the
`[data-lod]` group under `.b` / `.ov-obs` isolated): c + (1−c) = 1. Behind `@supports … and (not (font:-apple-system-body))`, i.e.
not WebKit, where exact was checked; `?deep` switches `add` / `noadd` force either. Repro without a phone: emulate 412×800 @ 2.625,
`#full;at=4882,2441,317`, look for a 1-px paler column in the forest.

**Flag marks are canvas** (`trDraw`/`trInk`): reported apexes used to be SVG `<use href="#ng-tr">` clones (dashed
non-scaling strokes, scaled). Safari 26 left a strip of the map unpainted (page colour, map top down to the tapped tree, ~6 px
wide) whenever `apMarks` rewrote them on a tap — found with the `?deep` switch *flag marks off*. `apMarks` now writes the picked
ring `g.tp` only.

**Hover ring carries no CSS filter**: `.hov` had `filter: drop-shadow` on top of a non-scaling stroke and an opacity
transition. Safari 26 (desktop, DPR 2, trees at z 2400) left short white horizontal bars, one crown wide, where the ring had been
as the pointer went from tree to tree; they outlived the ring (still there with the `?deep` switch *hover ring off* set
afterwards). The glow twin `.hov.g` gives the contrast; do not put a filter back on a path that moves.

## Field diagnostics — a device we cannot hold (`ne_glyph_diag.go`)

**Read this first when someone reports a freeze, a flash or a dead tap on a phone.** The order that works:

1. `scripts/glyph_trace.sh` — the digest of what the device already sent (below). Read the *dead sessions*
   block at the end before any row: what all deaths share and the sessions that lived do not.
2. Send a **run link** (`/?run=touch&r=<new>`): the page drives the test itself, the reporter only
   supplies fingers; the digest prints the verdict. No guessing rounds.
3. Reproduce on the desktop with **real touch input**: `node scripts/glyph_touch_probe.js` — what dies there
   is Blink and can be debugged here; what dies only on the device is its GPU, its WebView or the host app.
4. Only then change code — and only what a run step or the probe has shown to matter.

| Piece | What | Where |
|---|---|---|
| **KX** switch registry | one switch = one moving part off. CSS switches are `figure.kx-<name>`, behaviour switches are read in place (`KX.on('cap')`). Set by `?kx=a,b`, by the `?deep` panel, by a run. New moving part → new switch: one row in `K` (+ a CSS rule or a `KX.on` at the site) | `ne_glyph_kx.js` |
| `?trace` recorder | env row (flags, switches, brands, GPU name, viewport, root overflow), state snapshot with every heartbeat (`fs`, zoom, tiles left, pointers, last input and its age, run step), every input event (`pointerdown/up/cancel`, `move1`, `touchstart/end/cancel`, capture, `click`; `synth` = dispatched by script), `scroll xN`, `history xN` (URL writes — host apps react to them), stalls, frame gaps; three ways out (timed parts, watchdog Worker, carry-over) | `ne_glyph_trace.js` |
| `?run=<scenario>` driver | implies `?trace`; steps through `KXRUN[scenario]`, see below | `ne_glyph_trace.js`, `ne_glyph_kx.js` |
| `?deep` panel | the switches by hand + DOM/animation dumps for a paint artefact | `ne_glyph_deep.js` |
| digest | sessions, deaths, runs, common factors | `scripts/glyph_trace.sh`, `scripts/glyph_trace.py` |
| touch probe | CDP `Input.dispatchTouchEvent` on an emulated phone: hold · pan · pinch · tap, or `run` mode = drives a run end to end | `scripts/glyph_touch_probe.js` |

Switches (`K`): paint — `wv tpa tp hov cur flt nss mk ap apop tr an wc ts pk pt dock red clip pe0 peq pe4 add noadd`;
undo (the mitigation back off, for `?run=mit`) — `ulive`;
host — `hash` (URL never rewritten), `push` (no history entry on full screen), `lock` (page pinned with a
fixed body instead of `overflow:hidden` on the root — host apps read that as "this page manages its own
viewport"); input — `cap` (no pointer capture), `ta` (touch-action `pan-y` in full screen, as inline), `pd`
(touch listeners never `preventDefault`), `hit` (map content takes no hit test). The older URL flags
(`?nofs ?fs ?nolive ?live`) are not switches; the env row reports them.

### `?run=touch` — the page bisects itself

`KXRUN.touch` = a preamble of fixed steps (`inline-far`, `inline-near`, `fs-far`, `fs-near` = the reported
case with no switch, `fs-near-all` = every switch of `bis` on) and the list `bis` to bisect (host and input
switches first). Per step the page: leaves full screen, sets the switches (`KX.run`), applies the view,
enters CSS full screen if the step wants it, waits for the tiles (`run settled`), plays a **synthetic** drag +
pinch (`sub=auto`: the page's gesture code and its paint, no input pipeline), restores the view and asks for
**real fingers** in a banner (`sub=touch`; enough = 3 touches, one with two fingers, 2.5 s of contact, then
1.5 s alive). The step ends `ok` and the next starts by itself — or the browser dies, the reporter reopens
the same link, and the page books the open step as `died@auto|touch` (unless it had been sent to the
background: then the outcome is unknown and the step repeats) and goes on. After the preamble
`kxRunStep` (pure, `TestGlyphRunMachine`) bisects: a step with the first *n* switches on; `ok` → the culprit
is among them, `died` → it is not; then a `confirm-<switch>` step with that switch alone. Verdicts:
`culprit X (alone it cures)` · `culprit X (not alone …)` · `no repro: fs-near survived` · `not a switch:
fs-near-all died with every switch on` (then the preamble tells whether full screen or the zoom matters, and
`died@auto` vs `died@touch` whether it is paint or input). At most ~6 deaths for 17 switches. A scenario with `inv` (`mit`) bisects the other way round — see the state section below. Every step end
posts a `trace run` record (`context.run`: `log` = `[step, switches, outcome]…`, `verdict`), so the digest
follows a run while it is going. A new `r=` value starts a new run; state lives in localStorage `neg-run`.
A new class of bug = a new scenario in `KXRUN` (views, preamble, `bis` order) — the driver is generic.

What to tell the reporter: *open the link, follow the bar at the top (hands off / drag and pinch); when the
browser freezes, close it and open the same link again; stop when the bar says finished.*

### Digest

```
scripts/glyph_trace.sh --hours 3            # all sessions of the last 3 h
scripts/glyph_trace.sh --ua Android -v      # one device class, every row of the dead sessions
```

Per session: verdict (`DIED` = a carry-over arrived, `HANG` = the watchdog fired, `ok`), env, the state at
death, the last input rows; `alive_s` well past `last_raf_s` = the main thread ran on without frames
(compositor/GPU), both stopping together = renderer or host app. `#### runs` lists step logs and verdicts,
`#### dead sessions` the facts all deaths share with the count of living sessions sharing them (`← only the
dead` marks a discriminator). Sessions are keyed by `context.sid`; a `prev` record carries the dead
session's `sid` and the reopening one's as `next_sid`.

Recorder writes go to `/api/v1/feedback?trace=1`: a budget of their own (150/h per client against 20/h
for feedback — a run must not be starved by, nor starve, real feedback), stored as agent `glyph-trace`,
purged after 24 h. `?hangtest` blocks the main thread for 6 s, 8 s into the session: a `trace hang` record
must arrive, otherwise the watchdog does not work on that device (`wd ready` in the rows = the Worker
started).

### Host apps (what an embedding browser does with our page)

A browser built on a WebView (DuckDuckGo, in-app browsers; `wv=1` in the env row) is an app with its own
touch handling, toolbar logic and content scripts — read its source before blaming the page
(`duckduckgo/Android`, `duckduckgo/content-scope-scripts`). Known couplings: its WebView subclass
drives the toolbar from every touch move (nested scrolling) whatever the page does with the event; a content
script watches the root's `class`/`style` and size and reports "no visible scrollbar + `overflow:hidden|clip`
on html/body" to the app, which then locks toolbar and pull-to-refresh (`lock` switch); every URL change
(`replaceState` included) is a navigation event for the app (`hash`, `push` switches). The whole app
hanging — not just the page — with no `trace hang` record points there or at the in-process GPU thread.

### Freeze on Android WebView, 2026-11-12/13 — state

Ten dead sessions on one phone (DuckDuckGo, 384×721 @2.8, Mali-G52), the last at 07:00 UTC on the 13th:
every one in full screen at street level, dead within a second of a touch on the map, main thread and frames
stopping together, never a `hang` record, the whole app needing a kill; the same view untouched lives; the
touch probe cannot reproduce it.

`?run=touch&r=20` on that phone: **no repro** — all five preamble steps `ok`, no death, then two more minutes
of use in full screen down to z≈10 (183 touches). What that rules out and what it does not:

- the build as shipped (lite 1–5, CSS full screen, `nolive`) does not freeze: inline or full screen, far or
  near, synthetic or real fingers. The host/input switches (`hash push lock cap ta pd hit`) and the paint
  switches of `bis` were never needed — `fs-near` lived without any of them, so none of them is the cure.
- it names **no** mitigation: all were on in every step. The last death (CSS full screen, lite ≤ 4) came
  before `nolive` and lite round 5 were served, so "native full screen alone" and "lite 1–4 alone" are ruled
  out as cures by the dead sessions themselves; `nolive`, round 5 or a combination remain. Nothing is removed
  on this evidence.

Hence **`?run=mit`** (`KXRUN.mit`, `inv`): the mitigations are switches now — `ulive` (live transform back),
`ufs` (Fullscreen API in a WebView; the step asks for a tap on the bar, the API needs one), `u1 u2 u4 u5`
(lite rounds undone; `figure.pl:not(.kx-uN)` + `KX.on` in `hiSS`/`apDraw`). A step's list = the mitigations
**kept**; the page runs with the undo switch of every other one (`kxRunSet`). Preamble: `fs-near-kept` (as
shipped), `fs-near-raw` (all undone = the build that froze). Verdicts: `no repro: fs-near-raw survived — no
mitigation is needed` → remove them all (the freeze went with something else, e.g. a WebView update);
`cure X (alone it cures)` → keep X, remove the rest; `cure X (not alone …)` → run again with X pinned
(`?kx=` cannot pin a kept mitigation — reorder `bis`); `not cured: fs-near-kept died` → back to `?run=touch`.
At most 1 + 3 + 1 deaths.

`?run=mit&r=21` on the phone (08:17 UTC, 13th): `fs-near-kept` ok, **`fs-near-raw` died@touch** — the freeze is
back the moment the mitigations are undone, so it is ours and at least one of the six is a cure; the reporter
stopped there (a freeze read as "the test broke"), the bisect is open at `bisect-3`. Three run bugs it showed,
fixed: (1) after the synthetic pass a kept native full screen was dropped — the step's hash has no `;screen`,
`applyHash` toggled it off — so the fingers of that step met the **inline** map, fresh out of native full screen
(`fullscreenchange el=0` 3 s before the death; the step's death therefore does not say whether the page must
still be *in* native full screen); `view()` now appends `;screen` when it keeps it. (2) the carry-over key was
shared by every `?trace` tab: a second tab restored by the app claimed the first one's rows as a death (`DIED
… reopened 0s later`, `vis=hidden`) — the key is per run now (`neg-trace:<scenario><r>`). (3) the bar now says
that a freeze is an expected result and what to do; after a booked death it opens with *back after a freeze ✓*.

**Verdict of r=21 (08:44 UTC): `cure ulive (alone it cures)`** — `bisect-3`, `bisect-2`, `bisect-1` and
`confirm-ulive` (only `NOLIVE` kept, native full screen, every lite round undone) all `ok`. The live CSS
transform of the magnified SVG during a gesture is what kills that WebView. Kept: `NOLIVE`. Removed from the
build: the WebView CSS-full-screen rule and lite rounds 1, 2, 4, 5 (`LITE`, `figure.pl`, `?lite`, `?add` as a URL
flag — the `add` switch stays). `KXRUN.mit` keeps `ulive` alone as the regression run; a full-screen step of any
run now uses the Fullscreen API where it exists (the bar asks for a tap), i.e. what a visitor gets. The bright
lines along tile seams seen in `bisect-3` were that step's mix only (lite 4 kept = pictures unclipped, lite 1
undone = pictures added up → the shared ring counted twice); no shipped build had it. One sample: the run has a
single death; if the freeze returns, `?run=mit` first. Not tested: stand-alone Android browsers (not `WV`) still
use the live transform — no freeze was ever reported there.

## Phone load triage — `?trace` field recorder + emulated screencast


A load that "flashes" on a phone we cannot hold: add `?trace` (hard reload with a fresh `?r=N` after every
deploy — the page is cached) to the URL and use the page (up to six minutes are recorded). Every 120 ms the page samples
`t | svg top:bottom:w | card rect | card classes | tools rect | filter-row rect | chips/<row children with px>
| visible imgs | relief imgs | all imgs | vb w/h | hi.left | relief pending | fs | innerWxH | vv height | dpr
| visibility | card head`, keeps the rows that changed and POSTs them with `dbg` and the error list to
`/api/v1/feedback` (agent `glyph-trace`). The first record goes out after 45 s; after that a part (`trace +N`, `context.part`)
follows every 30 s with the rows since the last one, for six minutes / 12 parts (64 KB a record; the recorder's write budget is its own, §Field diagnostics) and when the tab is hidden — a freeze minutes into a session is on the server up to its last
30 s; read ALL parts of a session, not only the newest record. `frame Nms z= imgs= [pinch] left=` rows = no
animation frame for N ms while the tab was in front (script, raster or GPU). Trace records are triage material, not feedback: `feedbackPurgeLoop` (api_feedback.go) deletes
them 24 h after arrival (at start, then hourly; Datenschutz 2.3). They are served on the private tier only
(the public list and its counts skip them). Read the newest record (`$P` = private prefix, `$T` = a private token):

```
curl -s -H "Authorization: Bearer $T" "localhost:8000$P/api/v1/feedback?agent=glyph-trace" | python3 -c "import sys,json;fb=sorted(json.load(sys.stdin)['feedback'],key=lambda f:f['created_at']);c=fb[-1]['context'];print(fb[-1]['created_at'],c['ua']);print('\n'.join(c['rows']));print('\n'.join(c['dbg']));print(c['err'])"
```

**A freeze before the first 45 s** (or one that never ends) cannot send through the timer, so the recorder has
two more ways out: a **watchdog Worker** that gets every row as it is written plus a heartbeat — main thread
silent ≥ 3 s with the tab in front → the Worker posts the record itself (title `trace hang`, `context.part=hang`,
`silent_ms`, last row `HANG: …`; a later `main thread back after Nms` row if it recovered; ≤ 3 per session) — and
a **carry-over**: once a second the rows go to localStorage `neg-trace` (`neg-trace:<scenario><r>` in a run — tabs must not claim each other's), a hidden tab clears it, and whatever is
left at the next `?trace` load is the session that died, sent as `trace prev` (`part=prev`, `died_s_ago`). A hang
record = script on the main thread; only a `prev` record = the whole renderer/GPU went. Rows also log
`fullscreenchange`, `resize WxH vv=`, `popstate` and `fsFit xN/s` (more than 3 refits a second = a resize loop).

The carry-over is written once a second **always** (it is the heartbeat: `alive_s` = the main thread's last tick,
`last_raf_s` = the last animation frame, both on the `prev` record — alive running on while raf stands still =
compositor/GPU hung; both stopping together = the whole renderer or the host app) and **at once** after every
tap and every `trMark(s)` row (`trees on`, `trees draw start n= canvas=`, `trees canvas done`, `trees scale done`,
`trees marks done`, `trees frame after draw` — the last row present names the step that never returned).

The trace also carries `stall Nms` rows (the 120 ms sampler fired late = main thread busy), `longtask Nms`
(PerformanceObserver), and every `pointerdown`/`click` with the element hit (`button.glyph-mn`, `svg` = the icon
inside a button, `button.glyph-x`…), coordinates and the card's classes; `dbg` has `chevron: fold|unfold` when the
chevron handler ran. A tap that lands on an unexpected element is the first thing to look for.

Reading it: svg bottom stepping = the frame refit (filter row / card changed height); `card classes` `on min`
= the load fold; `hi.left` falling and `visible imgs` rising = tiles landing (monotone is good); `rel` = 0 while
`relief pending` is 0 = the hillshade never made it (see `hiCommit` above). `err` must be `[]`.

Emulate: `browser emulate_custom 384×721 @2.8 mobile touch`, `screencast_start` (max 384×721), navigate to
`http://localhost:8000/?trace&r=N#<hash>`, wait ~40 s, `screencast_stop`. Blank frames between relief frames
show up without looking at pictures: crop the map area and read `signalstats` YAVG per frame — an out-and-back
pair of jumps (e.g. 227→225→227) is a blank; a contact sheet (`select='not(mod(n\,10))'`, `tile=16x10`) confirms.

```
ffmpeg -i /tmp/shelley-screencasts/<id>.mp4 -vf "crop=iw:ih*0.6:0:ih*0.05,signalstats,metadata=print:key=lavfi.signalstats.YAVG:file=/tmp/y.txt" -f null -
```

Before every deploy: `node --check` the first `<script>` of `curl localhost:8000/` (a syntax error silently
kills the glyph — `window.neGlyph` undefined); and a brace-depth check that `function hiCommit`/`hiFlush` are at
depth 1 of the IIFE (`/tmp/depth.js` style crude lexer, or just `typeof hiCommit` from `relFetch`).
The same trap bit `hiHref`: a `function` placed right after `hiTile`'s `.catch(...)` line lands inside `hiTile`.

**WebKit and the batch commit (Safari desktop + every iPhone browser).** WebKit drops the `load` event of an
SVG `<image>` whose `href` was set while detached and does not resend it on insertion; with `hiCommit`
deferring the insert, the whole screen sat decoded in the DOM at opacity 0 — no hillshade, half the tiles
(trace #38: 132 imgs, `hi.left` 0, `err []`, nothing visible). `hiHref(im,url)` therefore sets the href
**inside** the commit callback, after `insertBefore`/`appendChild`, for profile/overlay tiles and relief
squares (ortho inserts immediately and is unaffected); a 700 ms fallback adds `.in` anyway and logs
`image load event missed <key>` to `dbg` — zero of those in a trace is the healthy state. Verify with a real
WebKit, not Chrome (Chrome fires the event either way): `npm i playwright@1.47` (node 18) +
`npx playwright install webkit`, load the share link, count `svg.glyph .hi image:not(.in)` at 8/15/25 s → 0.

## Warm — shared links stay fast across a restart (`ne_glyph_warm.go`)

Every cache behind the glyph (tile LRU, tile geometry, filter bins, pass tables) is in memory and empty after a restart,
so the first reader of a copied link waited for every tile to render again. Now:

- **Share = the trigger.** A link enters the store only when somebody clicks the link icon of the glyph ("link copied",
  `copyLink` → `opnShare`): `{hash, dev: 'd'|'m' (coarse pointer), shared: true, urls}` → `POST /api/v1/ne/glyph/opened`,
  `urls` = the same-origin `/api/v1/ne/glyph/*` GETs of the last two minutes (`opn.all`, ≤ 600 kept, ≤ 500 sent — the
  tiles of the view being shared). Nothing is sent under `?warm`.
- **Never the reader's position.** `opnMine(hash)` silences both beacons (share and open) while the locate watch is on
  (any stage — `at=` and the tile list centre on the reader) and for any hash with `pt=` + `pn=position` (what `lcPin`
  writes; so the recipient who opens or re-shares such a link sends nothing either). Second lock on the server:
  `neWarmCanonHash` returns "" for such a hash → not stored, counted `rejected`. Price: a position link is never
  pre-rendered. Soak step `locate` asserts it; keep `n:'position'` in `lcPin` or change both locks with it.
- **Open = the refinement.** On a DIRECT open (a usable hash at load; `applyHash()` returned something; not `?trace`,
  `?dbg`, `?warm` — the operator's own loads, always add `?trace` when you open the page yourself) the page notes the glyph
  GETs of its first 25 s (≤ 500) and sends ONE beacon at 25 s or on hide, without `shared` (204, 0.2/s per IP, body ≤ 96 KB).
  The server folds it into an existing shared entry (device-class URL list, open count); an open of a hash nobody shared
  is dropped unstored. No IP, UA, screen size or time finer than the day is kept; `q=`, `pn=`, `dbg`, `trace`, `export`
  tokens are stripped from the hash (`neWarmCanonHash`), foreign and non-glyph URLs dropped (`neWarmURLOK`).
- **Store.** `data/ne_glyph_opened.json` (never committed): ≤ 150 hashes, per hash `s` (copies), `n` (opens), `last` (day,
  UTC), `d[]`, `m[]`; entries untouched for 30 days fall out at load; the newest-then-most-opened survive when full. Entries
  from before the share trigger (`s` absent) stay until they age out but are never replayed. Size line: `ne_warm` on
  `<private>/api/v1/debug/inflight` (entries, shared_entries, urls, beacons, shared_beacons, rejected, state, replayed,
  failed, synth, delay).
- **Replay.** `neWarmLoop`: 30 min after start (`NE_WARM_DELAY`, Go duration; `NE_WARM=0` = off, beacons still stored),
  then **every 2 h** (`NE_WARM_EVERY`). The store itself hardly moves (night of 2026-12-08: 61 chunk posts and one
  observed upload, 61 of 7 850 KGs), so a later replay is a `stat` per URL and renders only under those KGs; what left
  a shared link cold for a minute that morning was the replay warming keys of an older page (`rg=2`, below) and veils
  it never finished. Every shared entry's URLs (≤ `neWarmPlanMax`) go through the in-process mux as `ua=umfeld-warm`:
  - **probe first** — the request carries a context value (`neWarmProbeKey`); the tile routes answer `204` +
    `X-Warm: hit|miss` from `neGlyphTileHeld` (LRU `has`, else a `stat`; no picture read, the RAM LRU is not stirred,
    a held file's mtime is refreshed so the disk sweep keeps what a link will ask). A warm store costs a stat per URL;
  - **render the misses only** — `neRenderYield()` first, 40 ms apart, ≤ `neWarmBudget` renders per replay (the rest is
    `last_over_budget`, newest links first);
  - **today's shape** — `neWarmToday` rewrites a recorded URL to what the page asks now (`rg=2` on base / observed /
    tree tiles, 2026-12-03): lists from an older page warmed keys nobody asks;
  - **veils to the end** — a `v=flt` tile answered over bins still building (`pend` / `late` in `X-NE-Tile`) is not kept
    by the server; the replay asks it again with `ow=<pend>.<late>` (below) every 15 s, ≤ 20 rounds, until it is.
  One link = one entry: `neWarmCanonHash` unescapes tokens (`sl%3E=26.6` = `sl>=26.6`) and drops `info` / `min` / `fold`; the
  store folds older duplicates on load (`merged`). The log line appears when something was rendered; `debug/inflight` →
  `ne_warm` has `runs`, `last_held`, `last_rendered`, `last_over_budget`, `last_veils_building`. A device class never
  seen for a link is synthesised from the other
  (`neWarmCounterpart`): the same URLs when the link is not `;screen` (the frame has one aspect ratio everywhere); for
  `;screen` the tile window of each LOD/variant group is re-shaped around the same centre by AR 0.62 (desktop) ↔ 2.0
  (phone), centre-first, capped like the client's `hiCap`.
- **Veil re-poll is cheap** (`ow=`, 2026-12-08). The page re-asks a veil tile whose bins were building (`fltRepoll`); the
  ask now carries `ds=` (it used to fetch the full-size picture) and `ow=<pend>.<late>` = what its picture was drawn on.
  While the same bins are owed the server answers `204` before the render gate (`neGlyphFltOwed`: the render's bin walk
  without the paint, ~30 ms instead of 0.3–1.2 s of a core and a picture nobody needs — a cold wide view re-rendered its
  49 veil tiles 8 times over).
- **The load time is the whole load** (`hiEp`, `hiTook`). One load = first ask → nothing owed (tiles, retries, filter
  index, height lists); waves ≤ 1.5 s apart (base → tree sheet → retries) are one load, a direct open counts from the
  navigation. The settled note read `4.3 s` after a minute (the last wave's time, `t0` reset per wave, index wait not in it).
- **Seed by hand** (a link that is out there but was copied before the trigger existed): the share beacon with an empty
  list, `curl -X POST localhost:8000/api/v1/ne/glyph/opened -d '{"hash":"#kg=63330;v=obs","dev":"d","shared":true,"urls":[]}'`,
  then open the link once on a desktop and once on a phone (or emulate one; no `?trace`) so both tile lists fill —
  or send the lists in the seed. The file follows 10 s later.
- **Check.** A systemd drop-in `Environment=NE_WARM_DELAY=20s` + restart → `🔥 warm: replaying … / done` in the journal
  (remove the drop-in afterwards).

## Tree card — merged tops, objections, notes (`ne_glyph_treemerged.go`, 2026-11-20)

Contract of record: the observed-layer peer's `llm.txt`, anchors `#same-tree`, `#tree-note` and
*Caching* under `/trees/bbox`. Production check: `scripts/tree_same_prod_test.py` (through our
relay, two throw-away reporters, leaves nothing standing).

- **Rows.** A tile's `merged` block (tops readers folded into a neighbour) is appended to the
  tile's columns as row kind `kd 5` (`trMgIngest`; `e.u[i].m = {n, ag, parent…}`; block
  coordinates are EPSG:3035 → `trLL35`). Kinds: 0 apex · 1 added · 2 reported · 3 draft ·
  4 hidden by a `linear` flag · **5 merged top** · 9 gone. A `kd 5` row is drawn (dotted ring +
  hairline to its tree, `trDraw`) and tappable, and **never counted**: `apDraw`/`apSum` skip it,
  the parent row already carries the summed crown.
- **Card of a merged top** (`trMgCard`): `part of` (the tree, tap = go there), `readers`
  (n same tree · against), `today`: `same tree` / `its own tree`. `its own tree` retracts when
  the flag is the reader's own; the peer's `403 not_yours` (or 404) turns into a `looks_right`
  objection (`trMgOwn`) — a top is merged only while same-tree voices outnumber objections.
  The parent's card lists its tops in a `tops` row (`trTops`).
- **Flagging** (`trSame` → `trMgAfter`): 201 `crown{of,dist_m,rebound?}` flips the row locally at
  once (`trMgFlip`) and re-reads the tile; `warnings[]` (the flagged top is the taller one) →
  footer offers `swap`; `400 bad_of` / `404 no_apex` are shown as they are and not retried.
  Undo = retract; undo of a retract re-flags against the same tree.
- **Refresh without a cache-buster** (`trFresh`/`trReload`): the tile URL is fetched again with
  `cache:'no-cache'` — a forced revalidation, 304 when nothing changed — and the rows are swapped
  in place under the pinned card. Only crown-relevant answers re-read (crown hint, `looks_right`,
  a `spurious` retract); the rest just renews the browser's copy. Never add a query parameter:
  the peer's tiles are `max-age=300` + ETag and a buster would defeat both.
- **Notes** (`trNote`): a textarea that grows, live counter against the peer's
  `limits.note_chars` (4 500; our relay refuses more), line breaks kept, Shift+Enter = newline.
  Edit = a new note, remove = `note:null` (`403` → *not your note*). Long notes fold to
  `more`/`less`; the peek shows the first line.
- **Note editor look**: one hairline box, the footer inside it. With a keyboard the footer is the
  count plus two glyphs, `↵` (save; asleep until there is something to save) and `×` (Esc);
  `remove` lives on the saved note. A phone (≤ 640 px or coarse pointer) puts the label above,
  gives the box the card's width, 16 px text and spelled-out 36 px `remove · cancel · save`.
  The box grows to 8 whole lines (5 on the card over the map) and keeps its footer in sight.
- **`no_apex`**: the fresh rows no longer hold the card's apex — the ring goes, the card stays
  as `trGoneCard` to say why (a card that vanishes reads as a crash).
- Verified by hand 2026-11-20 (desktop + 390 px): swap offer, `bad_of`, `no_apex`, merged-top
  card, note editor. To provoke the refusals, make the page's rows stale before the tap
  (`e.c.h[i]` lower than the peer's → warning + swap; a far `e.c.lon[i]` → `bad_of`; shift the
  pinned `a.lon/a.lat` off every apex → `no_apex`).
- A tree card carries no in-view legend (`hiLegendNow` drops `.lg12` while `pk.t==='tree'`): it
  used to arrive with it and lose it at the first tap.

## Position frames (tree layer)

Contract: observed-layer peer `llm.txt#position-frames`; server side in `tree_frames.go`, mail in
`docs/tree-mail.md` §Position frames. In the page (`ne_glyph_treemerged.go`, block *position frames*):
`apCols` keeps the tile's `frames` (`e.fr`, KG → token) and read time (`e.at`); `trPost` stamps
every report with `frame` = the token of the tree's KG, `p0` when the tile named none (`trFrameOf`;
not on added trees / `missing`). `trFrameAns` reads `tree.frame` / `frame`: `moved_m` → the apex
tiles holding that KG are re-read with forced revalidation and the pinned card follows its tree
(`trReload` → `trFrNear`: ≤ 2.5 m from the filed position, same LiDAR height). `trFrameRev`: a new
`frames_rev` on `/trees/taxa` → every tile re-read, delta from 0 once (`localStorage neg-frv`).
**Nothing of this is shown to the reader** — `?dbg` logs it. `apFlags` skips `source: auto-shift`
rows (the peer's KG-level record of a correction).

## Soak test (`ne_glyph_soak.js` → `/api/v1/ne/glyph/soak.js`)

Roads step (`run`, `{roads:false}` skips): `;roads` at LOD 1 (default weight written bare, `.ov-rd` opacity .7), `;roads=0.4` with observed + change at LOD 0 (weight kept in hash and group, tile meta carries `rd km rdc`), `;roads` at LOD 2 (token kept, group hidden, icon `off`); `layers()` asserts `rd` tiles = base at LOD 0/1 and none at LOD 2, `ov-rd` shown ⇔ on & near, z-order over `ov-subc` and under `ov-rel`/`ov-tree`, `v-rd`, bar, legend *roads* line, hash token; matrix adds roads alone / with change / subsidy / trees / relief / photo; the share-link round trip compares `roads`/`roadsOp`; `offline()` switches the roads on under each fault.

Photo step (`run`, `{ortho:false}` skips): `;ortho` at LOD 1 (default weight written as the bare token), `;ortho=0.8` with observed + change at LOD 0 (weight kept in the hash, `.b` computes `opacity` .48 (= `--bop` × `--otf`; plain opacity, never `filter:` — WebKit ignores CSS filter functions on SVG groups)), `;ortho` at LOD 2 (token kept, group hidden, icon `off`); `layers()` asserts `ov-ortho` shown ⇔ on & near, first child of `.hi`, `v-ortho`, bar, legend *photo* line, hash token; the share-link round trip compares `ortho`/`orthoOp`; `offline()` switches the photo on under each fault and counts the `ortho` class; a 404 from basemap.at (outside coverage) is not a bad fetch.

One in-page module that drives the glyph through its states by **share link** and checks, after
every step, that exactly the right layers are loaded and complete — no tile left `ok=false` on
screen, overlay tiles = base tiles, apex tiles under `;trees`, sub tiles = base under `;subsidy` at every LOD (no `~f`, none of another LOD painted, button not `off`/`busy`; `run` walks z 400/200/20 and a LOD walk with the layer on), dif tiles = base under `;diff` at LOD 0/1 and none at LOD 2, the `.ov-*` groups displayed iff the state says so, `svg.glyph` classes, legend
present, hash tokens — plus server-side consistency: `/ne/glyph` JSON ↔ inlined dots, KG index,
KG outline ↔ index bbox, `/ne/glyph/cell` ↔ the pinned cell, res-7 change/observed ↔ lod-2 tile
meta, tile views agree, bad input → 400/404, and a share-link round trip (mint → leave → reopen →
same view/full/trees/relief/subsidy/zoom/pin). Rapid toggles must converge. Output is **one string**:
a summary line (`PASS|FAIL n checks, k failed · seconds · seed · latencies p50/max`) + one line per
failure (+ `warn:`), so a driver can read it without the page.

Run it from a browser driver on `http://localhost:8000/` (the page must be loaded — it uses
`window.neGlyph`); the module is `no-store`, add a cache buster anyway:

```
import('/api/v1/ne/glyph/soak.js?'+Date.now()).then(m=>m.run({spots:2, seed:7}))
```

Options: `rounds` (1), `spots` KGs per round (2), `kgs:[…]` explicit codes, `seed`, `verbose`
(list every ok), `settle` ms (20000), `trees|relief|subsidy|ortho:false` to skip an overlay, `offline:false`
to skip the fail-soft step (~30 s per round, three fault modes). `jump:false` skips the zoom-out jump step (§No frames), `matrix|stress|locate|filter|pack:false` the sections of those names. Full result
object in `window.neGlyphSoak.last`. ~30 s per KG warm, ~60 s cold (lod-2 tiles render in 3–12 s).

**Press step (`ux`, `{press:false}` skips; 2026-12-08).** A control of the card answers the first press and the card holds still.
Page side (`ne_glyph.go`, beside `ivShow`): `tipHeld` — while a pointer is down on a card control the in-view sheet and the legend wait
and run after the click; the net `prs` — a short still press (≤ 10 px, ≤ 0.9 s) that brought no click is carried out on the control, or
on its redrawn twin (same place, tag, class, `data-*`), and a late native click on the twin is swallowed (`?trace` mark `press rescued`);
`ivLift` — the status note stands over the floating in-view card instead of lifting it; a `ResizeObserver` re-places the card before paint.
The step presses *show on map* with synthetic pointer events: replaced mid-press → toggled once; press + click → once; dragged off,
cancelled, held 1 s → nothing; then (floating cards only — run at desktop width too) the in-view card's bottom edge is sampled per frame
through a load: one value, note never under the card. A phone-sized run warns that the corner check was skipped.
Second field trace (same day): the click still missed. Safari does not focus a pressed button — the map blurred, `main`'s blur ran
`hide()`, which took the card's `x` class (= its `pointer-events` and its fold): the sheet unfolded, slid, and the pointer-up fell
through to the map. `hide()` now leaves an in-view card that is up alone (`ivUp`); the net counts only a click *on the control* as the
press's click; the tree-height scale subtracts the note's lift (`tN._lift`) from its baseline. The step blurs the map under the card
(×, size, place, hit-test unchanged) and samples the scale's distance from the map's bottom edge (≤ 40 px). Repro without Safari:
blur the active element in a capture `mousedown` listener and press with real mouse events (CDP `Input.dispatchMouseEvent`).

**Three soak traps (2026-11-30).** (1) Chromium reports the `<` `>` of a filter in the link as `%3C` `%3E`, `curHash()`
writes them bare: compare through `hNow()`, never `location.hash` raw — with a filter (or a parked `f=off:`) in the link the
page took its own link for a foreign one, rewrote it on every `setHash` and re-applied it, which switched the finder's photo
off (`;ortho=0`) and left the take-along pack without photo (`pack offline photo on: gaps photo 144`; the pack line now lists
answers per class and the step asserts `photo > 50`). (2) `settled()` waits for tiles parked for a retry (`hiRwN`) — a 429
from the tree peer mid-soak read as `apex tiles = base {ap:4, base:6}`. (3) The filter step waits while the selection's own
count is still `…`. (4) `state().reliefLeft` counts a relief square until it is IN the picture (`relLeft`): the tone is baked
and the image joins the next tile batch up to 400 ms after its answer — q + inflight alone read 0 after 15 ms and the pack
step saw `relief:144` on a busy tab (2026-12-03; measured 230–330 ms between the two on an idle one).

### No frames — when a soak fails by the dozen (`scripts/glyph_soak_probe.js`)

**Shortest path:** (1) `git log <last passing soak>..` — is the failing
path in the page diff at all? If not, it is an old flake at a new rate, not a regression. (2) Take the `repro` pair
from the soak's `frames keep coming` line (it also lists every running animation and the classes of the moment),
loop it 5× in a scenario file. (3) `scripts/glyph_stall_rate.sh 4 sc.js` for the base rate, then the same with
`KX=tr`, `KX=wc` and `CSS='<selector>{transition:none!important}'` per element in the `running` list — one
background job, read the rates.
**State 2026-12-08 (CLOSED — the depth rule).** The stall was never one element. Chromium runs every transition or
animation of `opacity` / `transform` on the compositor: the element becomes a layer in **user units** rastered at the
scale of the moment, and *everything painted above it* a second layer (reason `Overlap`) with the extent of the whole
map. Measured with `LAYERS=1` (below), on every visit, stall or not: the selection veil fading in at z 4000 =
two layers of 7 988 417 × 4 116 187 px; one tile fading in = an Overlap layer of 2 643 672 × 1 354 523 px; overlays
toggled at z 250 = 499 276 × 257 262 px. Now and then the compositor spins on one of them (1 run in 3 … 1 in 12,
more on a busy machine) — the "open" stall of the morning, the marker-toggle stall of the afternoon, and both
stalls of 2026-11-30 are this one fault, each time cured for one element.
**THE DEPTH RULE** (CSS beside `svg.glyph.jmp` in `ne_glyph.go`): (1) at full resolution (`svg.hi`, `svg.z-nr`)
only `fill-opacity`, `stroke-opacity` and `--ga` may transition — every `transition:opacity` of a group, overlay or
outline snaps there; without full resolution the zoom ends at ZMAX and the fades stay. (2) What has to move at
depth — tile fade-in, tree rings (`trin`/`trwv`/`trbr`), ping, placeholder pulse — animates the **registered
number** `--ga` (`--gs` for scale) and reads it as `opacity:var(--ga)`: style → paint on the main thread, no layer.
**A new fade inside the map writes `--ga`, never `opacity`.** After the fix the largest layer inside the map is the
view itself (≈ 660 × 340 px) in all four scenarios. Guard: `m.jump` check *deep: nothing in the map animates
opacity/transform at full resolution* — every frame through marker toggles at z 4000 and overlay toggles at z 250,
`getAnimations()` must hold no running opacity/transform effect. It is deterministic; the frame counts beside it are not.
**`LAYERS=1`** (probe): watches the CDP layer tree through the whole scenario and prints the largest extent each
layer ever had, in px on screen, with its compositing reason. **Use this before any rate**: a layer of 100 000s of
px IS the fault whether or not this run stalled, one run answers, and a fix is proven by the layer being gone —
no base rate, no contended machine needed. Rates (`glyph_stall_rate.sh`) only for what leaves no layer behind.
**The probe used to poison its own measurements:** it killed the browser process alone; the renderer of a
*stalled* page survived and burned a core, so every run after a stall was measured on a contended machine (the
"forgotten tab" of the morning, 5 in 6 → 0 in 3). It now kills the process group. `pgrep -x headless-shell` (not
`-f`: that matches the shell that runs it) must be empty before measuring.
**Rates lie when the machine state changes under them:** before measuring, `ps aux --sort=-%cpu | head -4` (kill the
browser tool's leftover renderer), interleave a control run in EVERY round, and do not run a soak in the first
~10 min after a deploy. `LOAD=n` adds n busy loops beside the probe.
**Before any soak:** `scripts/soak_lint.sh` (undefined names in the soak module: seconds instead of a run that
throws at minute 8). A soak check that measures a position reads the *placed* target (style transform), not a
rect mid-ease.

**Read this first when a soak prints a block of `not stuck` / `decode drained` / `tiles complete` FAILs in
one section.** Twenty tile failures in a row are almost never twenty tile bugs: the page stopped getting
animation frames, and image decodes and the tile queue stand still behind them (timers keep running, so the
soak walks on). The soak now says so itself — `go()` checks for a frame after every step and prints **one**
line `FAIL frames · the page got no animation frame at <hash>: back after N ms`, waits until frames are back,
and settles again. The order that works, each step seconds, never a second full soak:

1. **Probe** — `node scripts/glyph_soak_probe.js` runs the same soak in a fresh headless Chromium on an
   emulated phone (390×780 @2, touch) with a frame meter, and stops at the first 3 s without a frame with the
   hash, the page state, the `dbg` tail, the running animations and the busiest threads (`top -H`; thread
   `Compositor` at 100 % = the compositor is drawing, not the page scripting). Exit 0 ok · 2 stall · 1 FAIL.
2. **Shrink** — pass run() options as JSON to cut the walk (`'{"kgs":["40137","44117"],"matrix":false,"pack":false,"offline":false}'`;
   a section that can be switched off without losing the stall is not part of it), then replace the soak by a
   scenario of two or three `go()`s: `-e "await go('#kg=40137;full;z=4000'); await G.go('#kg=40137;open'); return 1"`
   or `-f file.js` (body of an async function; `G` = `neGlyph`, `m` = the soak module, `sl(ms)`, `go(hash)` =
   go + settled). `G.go` without `go` = a step that is **not** settled — fades still running are often the point.
3. **Bisect with the page's own switches** — `KX=tr` (no transitions in the map), `KX=an`, `KX=wc`, `KX=ap`,
   `KX=flt`… (`ne_glyph_kx.js`, §Field diagnostics) put `?kx=` on the URL: the switch that cures the stall names
   the moving part, no code touched. `PARAMS=trace` / `PARAMS=dbg` add any other page flag; `FLAGS="--disable-gpu"`
   swaps the raster path (a stall that goes with it is the harness's, one that stays is the page's);
   `DESKTOP=1`, `VIEW=384x721@2.8`, `CPU=4` vary the device.
4. **Trace** — `TRACE=/tmp/t.json` records cc/viz from the scenario's start (keep the scenario short; tracing
   shortens a stall), `node scripts/glyph_soak_probe.js --trace /tmp/t.json` reads it: slices > 0.2 s, the slices
   **still open** at the end (the stall itself), and the layers with the largest on-screen extent. A layer of
   millions of px, or one whose tilings sit far from its ideal scale, is the culprit.
5. **Guard** — the scenario that stalled becomes a case of `m.jump` (or a new soak step) before the fix goes in.

Probe env in one line: `URL VIEW DESKTOP FLAGS KX PARAMS STALL ONSTALL=exit|wait TRACE LAYERS MAXS CPU CHROME PORT QUIET`.
Timeline output = one digit per second (9 = ≥ 54 fps, 0 = none) + the hash, so a half-dead page shows too.

**The stall of 2026-11-30 (scale jump with a fade running) — a page bug, fixed.** Full soak on a phone
viewport from a sight link at z 4000: 23 FAILs in `kg44117 states`, no frame for ~2.5 min from `#kg=44117;open`.
Chromium composites an SVG group with a running opacity transition as a layer in **user units**, rastered at the
scale of the moment — the hex sheet `.hx` (6632×3398 units) at ×210 = 1.39 M × 0.71 M px, compositing reason
*active accelerated opacity transition*. Leaving full resolution starts exactly those fades (`.hx` .5 s, `.hi`
.4 s) and `setVB` then writes the far viewBox in one step; the tiling of the deep scale has to cover 16–167× the
length and the compositor thread spins in `ProxyImpl::ScheduledActionDraw → MainFrame.Draw` for minutes. Proof:
the trace (open Draw slice, the two layers), `Compositor` at 100 % in `top -H`, gone with `KX=tr`. Fix: `setVB`
calls `vbJump()` when one write changes the viewBox width by more than 1.5× **in either direction** — class `jmp` on the svg switches every
transition and animation in the map off for the two frames that commit the jump (`svg.glyph.jmp *`). A pinch or
wheel step stays under 1.5× and keeps its fades. Same family as the WebView freeze (§Field diagnostics,
`NOLIVE`): a composited layer of the magnified SVG. **Rule: nothing inside `svg.glyph` may be mid-fade, or hold
`will-change`, across a viewBox write that changes the scale a lot** — a new transition on a map group is covered
by `jmp`, a new way of writing the viewBox must go through `setVB`. Guard: `m.jump(kg)` (six jumps, two of them zoom-in, plus the marker case below; each also checks the rule itself — `jmp` set at the write, nothing in the map mid-fade — four jumps out: street
level → KG card, z 400 with overlays still fading in → KG card, street level → Austria, settled z 400 → card;
≥ 5 frames in the 1.5 s after each, `jmp` gone after landing; ~20 s; in `run`, `{jump:false}` skips).
The first cut covered zooming out only; the final soak then stalled once on the way IN (the sight link at z 4000, the end of the offline step) and the rule was widened to both directions on six clean reruns. **That was half the cure** — measured afterwards with the fix switchable (`KX=ujmp` = `vbJump` off): the scenario stalls 4 in 9 without it and still 7 in 24 with it; with the second cause below fixed it is 0 in 30 with `vbJump` and 4 in 6 without — both are needed. A `#` alone is no view: test jumps to Austria with `#z=1`.

**The stall of 2026-11-30, second cause (a group fading at street level, no jump involved) — a page bug, fixed.** Scenario
*link to z 4000 with a point → position pin fed → fix*: no frame from the moment of the fix, `Compositor` at 99 %, 7 in 10.
`KX=tr` → 0 in 10; transitions off on `g.ov` only → 4 in 10; **off on `g.pt` only → 0 in 10**. The point marker was a
group with `transition:opacity` (and a drop-shadow child): hiding it when the pin takes over fades a composited layer in
user units at ×210. Fix: the marker fades by **paint** — `fill-opacity` / `stroke-opacity` of its two circles, no group
opacity, so no layer — the same 0.25 s fade to the eye; 0 in 20, then 0 in the reruns below. **Rule: a small element inside
`svg.glyph` that appears and disappears fades by paint properties, never by the opacity of a group.** Guard: the last case
of `m.jump` (marker toggled three times at z 4000, frames counted, `g.pt` must not transition `opacity`). How it was found —
and how to do it again: a scenario file that stalls often (`-f`, 10 runs = one rate), then CSS injected by the scenario
itself to switch ONE selector's transition off per run set; a rate of 0 in 10 against 7 in 10 names the element. One run
proves nothing here: the same scenario gave 2 in 8 and 0 in 10 an hour apart.

**Card rest rule (2026-12-07).** A *floating* card (desktop, full screen) never folds by itself: neither the load
fold (`lfSync`) nor the full-screen timer (`mnBump`) touch it — both remain for the docked card and the phone sheet,
where the card covers the map. A floating card also keeps its spot for as long as it shows the same subject
(`anchorK === revK` in `place()`): answers swapping in, a line unfolding, more/less grow or shrink it in place; only a
NEW subject under the card picks a new side. The `…` (more) button is hidden (`.nm`, `moreSync`) unless the card holds
something only the open state shows (`.dt`, `.dti`, a tree block).

**Faster runs.** The server's tile rendering is the wall clock, not the checks: drive one page per
KG in the same browser (`run({kgs:[kg], spots:1, seed})` in each) — two WebKit pages finish in
~6 min against ~11 min for one page doing both. `stress` lowers the tile budget to 24 cost units
with `neGlyph.keep(n)` for its walk (a `ds=2` tile costs ¼, `state().mem.load` is the figure the
budget is held against) and restores it after: eviction is exercised in eight stops instead of thirty.
`settled()` also waits for the load fold (`state().mem.fold`, the card unfolds 450 ms after the last
piece), the decode queue and a pending `pin` lands when its cell doc answers — poll `state().pin`
/ the hash for `h3=` rather than sleeping. The legend's *trees* block follows `state().avail.trees`
(far out and at LOD 2 it is the stand sheet's block, `troBlock`).

### Agent toolkit — verify a glyph change without a screenshot

**Start here: go somewhere and look, in one call.** The share link takes the view in *degrees and
metres* — a driver never needs the viewBox units of `at=` (`applyHash` converts; the page writes
`at=` back, `neGlyph.geo().link` gives the geographic form again):

| token | meaning |
|---|---|
| `ll=lon,lat` | the view's centre (`lat,lon` is swapped like `pt=`); alone = 1 km wide |
| `span=1500` · `span=2km` | the view's width on the ground; with `ll=`, or around the link's subject (`#kg=…;span=800`) |
| `box=w,s,e,n` | the lon/lat box the view must hold (wins over `ll=`/`span=`) |
| `screen;min` | map over the whole viewport, card folded to one line — the state to screenshot |

```js
// browser tool, action navigate — url + expression in ONE call (add ?a=<n> to force a fresh load)
url:        http://localhost:8000/#adm=PA103315;full;ll=15.545,47.232;span=1500;screen;min
expression: (async()=>{await neGlyph.settled(15000);return JSON.stringify(neGlyph.geo())})()
// → {"ll":[15.545,47.232],"span":1500,"box":[w,s,e,n],"z":384.55,"mpp":1.384,"full":true,"link":"#adm=…;ll=…;span=…"}
// same page, next place (no reload): await neGlyph.go('#kg=63330;full;span=600'); await neGlyph.settled()
```

`mpp` = metres per CSS px (a res-12 cell is ~17 m across: `mpp` ≤ 2 shows single cells). Subjects:
`kg=63330` · `adm=<Gemeinde 5 | Bezirk 3 | Land 1 digits | AT… Natura 2000 | PA…/PG… protected area>`
(codes: `curl 'localhost:8000/api/v1/ne/glyph/admin' | jq '.pa[]|select(.n|test("Raab"))|.c'`) ·
`pt=lon,lat` · `h3=<res-12 id>`. Layers: `v=obs change diff trees relief ortho roads subsidy f=<expr>`.
What is under a point, as text: `curl 'localhost:8000/api/v1/ne/where?pt=lon,lat&format=txt'`.
Then screenshot — or better, one of the tools below, which answer in a line.

All from one `const m = await import('/api/v1/ne/glyph/soak.js?'+Date.now())` on `http://localhost:8000/`
(headless browser eval). Each returns **one string**; nothing needs the page to be looked at.

| Tool | One call | Gives |
|---|---|---|
| `m.check(hash)` | `await m.check('#kg=63330;v=chg;full;relief;z=200')` | goes there, settles, runs every `layers` check (view/full/lod/tiles complete/overlay=base/apex/sub/`.ov-*` display/svg classes/legend/hash tokens; on a docked sheet — phone emulation or `;below` — also the sheet round trip: rests on the in-view legend with the chevron, pin → card, same cell again → legend back, chevron folds to the header (`;min`) and unfolds; `{expect:{sheetTap:false}}` skips) with expectations read off the hash itself, plus **no JS errors** and **no non-200 fetch** (204 relief / 204 sub-when-peer-down tolerated) → `check … PASS 20 checks` or one `FAIL` line per miss. ~1–3 s warm. `{expect:{…}, verbose, settle}` override. |
| `m.tile(spec)` | `await m.tile('1/1511/4712/chg')` · `m.tile({lon,lat,lod,v})` | `{s, m (X-NE-Tile minus ms), bytes, png, w, h, sha}` of one tile — JSON, no bytes. |
| `m.snap(name[, specs])` | `await m.snap('before')` | stores the tiles on screen (cached, in view, of the current LOD, every view) — or the given specs — in the Cache API under `name`; survives reload **and** server restart; one line per tile `key status WxH sha n=`. |
| `m.diff(name[, specs])` | `await m.diff('before')` | re-fetches and compares each with the stored one: status, every meta key (`n 3309→3308 · lu …`), bytes, and **changed pixels** (`px 493992/1126624 (43.85%) bbox x0,y0,x1,y1`) → `same` or `CHANGED …` per tile. |
| `m.stress(kg?)` | `await m.stress('63330')` | long-session path: lod-1 spiral walk (views alternate) past the tile budget (lowered to 24 cost units for the walk, `{keep:n}` / `{steps:n}` override) → budget held (`mem.load`), `left=0`, under-LOD hidden, decode drained, eviction ran, no JS error; one line `keep/peak/evicted/shownMax/maxLeft`. ~20 s. |
| `m.jump(kg?)` | `await m.jump('40137')` | scale jumps (out and in) with fades running: the page keeps its animation frames (§No frames); one line with the frames counted after each jump. ~20 s. |
| soak probe | `node scripts/glyph_soak_probe.js [json \| -e code \| -f file \| --trace file]` | the soak or a scenario in a fresh emulated phone with a frame meter; stops at a stall with hash, state, threads; `KX=` bisects, `TRACE=` records (§No frames). |
| `m.offline(hash?)` | `await m.offline('#kg=63330;full;v=obs;trees;z=300')` | fail-soft under faults (§offline): for `offline`, `5xx`, `peer` — inject, then pin / view / trees / subsidy / relief / pan, settle → **no uncaught error, no `.busy` button, `left=0`, no tile `ok=false`, offline noted, card `.rw.off`, faults reached tiles/peer**; lift → pan + re-ask subsidies + pin → tiles complete, apex back, no offline row, a real card, no busy, no errors. ~30 s. Checks that no fetch happened under a mode (all cached) become `warn:`. |
| `neGlyph.log()` | `JSON.stringify(window.neGlyph.log())` | `{errors:[{t,m,at}], fetch:{tile:{200:n,204:n,404:n,abort:n,err:n}, relief:{…}, peer:{…}, api:{…}}, dbg:[…]}` — the page's own counters since load / `logReset()`; `dbg` is the 40-line gesture/nav trace (`?dbg` only puts it on screen). |
| trees | `neGlyph.apices()` → `[{x,y,h,lon,lat,k,i}]` apices on screen (client px, filter applied) · `neGlyph.tree(n)` / `tree(lon,lat)` pins the n-th / nearest one through `apPin` (the tap path) · `tree()` = the pinned apex with `dist` card ↔ tree and `covered` · `tree(null)` unpins · `neGlyph.tap(x,y[,touch])` a real pointerdown/up at client px · `neGlyph.cardBox()` = card rect, classes, `anchor`, `moved`, `min`, `fs`, the ⓘ note text, head line, and `tree{dist,covered,onScreen}` | tree card behaviour without a screenshot: a tree tap must give `dist` ≈ 20 px, `covered:false`; × → `on:false` and `note` set; chevron → `min:true`. |
| filter | `?dbgveil` in the URL, then `window.__fv(lon,lat)` (overview preview, above) · `svg.glyph` classes `v-fv` (preview) / `v-flt` (cell-exact veil) · `.gf-n` innerText = the readout · `neGlyph.log().dbg` lines `filter overview share rows=… exact=… skipped=…` | the filter's state at any zoom without a screenshot; magenta = veiled in both modes. |
| server side | `journalctl -u umfeld-at --since -10m \| grep glyph/tile \| grep -oE '→ [0-9]{3}' \| sort \| uniq -c` | tile status counts without a browser. |

Recipe for a tile/paint change: `m.check(hash)` → `m.snap('a')` → edit, build, restart → reload page →
`m.check(hash)` → `m.diff('a')`. Only `CHANGED` lines land in context; `bbox` tells where to look if a
screenshot is wanted after all. Spec grammar: `lod/i/j[/v]`, `v/lod/i/j` (= `state().tiles[].k`),
`{lod,i,j,v}`, `{lon,lat,lod,v}`; `v` ∈ `'' obs tree chg dif rd sub subc`.

Hook additions for drivers: `state()` carries `animating`, `refits`, `applying`, `fly`, `tour`,
`animMs`, `viewPending` (the 110 ms `hiView` debounce is armed — tiles of the new window are not
requested yet); `settled()` waits for `applying`, tiles, a running fly (≤ 2.5 s), pending KG-outline
refits, relief tiles and `viewPending`. Without the last one a driver polling at `left=0` could land
in the debounce gap and read the under-LOD backdrop as "not hidden" (the soak `stress` flake).

Bugs it found on day one (all fixed): a pending KG-outline refit zoomed back after a same-KG
`;full;z=` link; `#kg=` links kept a stale pinned res-12 cell; `hi.left` / `rl.inflight` went
negative after an abort; `zoomTo` ran its first frame inline and re-entered via `place()`; the
end of a fly let `place()` start a perpetual 320 ms pan loop; the res-7 change count ignored the
`kg_share ≥ 128` / `absent` dedupe rule the tiles and the summary use.

### Tree sheet opacity (2026-11-11) — superseded 2026-11-26 by §Trees at full resolution (weight on the `.ov-trs` LOD group, 3-px ring clipped like the pictures)

The `v=tree` bitmap is **opaque**; its tiles sit in one `g.sh` per LOD group under `.ov-tree` and that group carries the
sheet's opacity (`.843` = `neGlyphTreeSheetAlpha`). With the alpha in the pixels the 1-px bleed ring two neighbours share
composited twice — a pale stripe along every tile seam, 3+ screen px at LOD 2. Clipping the ring instead leaves an
anti-aliased dark hairline. Crown marks (`.ap`) are siblings of `g.sh`. Tile key `/o`, URL `&o=1` (cache bust).

## Tree in sight — the tree finder, `;sight` (`ne_glyph_sight.go`, 2026-11-30)

Field report: readers standing among the rings could not tell which ring was the tree in front of them (all rings
alike, map north-up, a fix wider than the crown spacing). What the page does now, **only** while the position is
pinned (locate stage 2), the crowns are in height colours and the view is ≥ `SG_Z` 1000 ×:

| What | How | Where |
|---|---|---|
| **One tap less to think about** | the second locate tap (`lcPin`) also switches the trees on in height colours; `lcOff` puts back what the reader had (`lc.tr`) | `lcPin`, `lcOff` |
| **Ring** | one accent ring (page-colour hairlines) around the crown the phone points at; dashed second ring on a rival the fix cannot tell apart; filled within 3 m. HTML in `.glyph-lc` (`.sgr`), placed by `sgSync` from `lcSync`'s screen matrix — pans, pinches, follow move it with the map; never in the SVG | `sgShow`, `sgSync`, `sgOne` |
| **Label** | `◔ beech 19.8 m tall · 8 m away · 1 o'clock ›` (no species: `tree 19.8 m tall`; a rival: `tree 16 m tall · the right one · 19 m away`, the hour left to the dial) — **every figure says what it is**: two bare metre figures were read the wrong way round (2026-11-30). Folded, the line drops its `in sight` caption and fits a 360 px phone. the leading height dot is a **dial**: notch at 12 = where the phone points, the hand on the tree (10° steps), the hour in words after the distance (`sgClock`, held until 4° past a boundary; ahead = 12) (rival: `· the taller` / `the left one` instead of the species; `here` within 3 m; `away` without a heading). In the card's own trees line (`treeBlock` → `.tsh`: *in view · trees* reads *in sight*), and that line is what a **folded** card keeps (`.glyph-tip.min.sgv`); with the card closed it is the chip `.glyph-sg` top-left of the map. A tap pins that tree = its card (`apPin`); while a tree card is open the sight rests | `sgLabel`, `sgTap`, `sgRowHTML` |
| **Movement analysis** | `sgMotion`: course over ground from the fixes of the last 5 s when the receiver sends none, a step must beat the accuracy; `walk` = 0.5–3.5 m/s. `sgHeading`: compass, pulled 35 % to the course while walking and the two agree within 40°; course alone without a compass (also feeds the beam: `hdSet(…,'gps')`). `sgChoose`: cone 20° + compass tolerance + `atan(acc/d)·0.6` (near trees may sit off-axis, far ones not), cost = m along + 2.2 × m across, ≤ 15 % bonus for height, hysteresis × 0.72 and 350 ms hold, never beyond 30 m, nothing in the cone → nothing | `neGlyphSightCoreJS`, `TestGlyphSight` |
| **A walker's dot is not damped** | `lcFix` took steps < 0.35 × accuracy as a third of themselves (standing still ≠ trembling) — under trees every walking step is such a step and the dot stayed ~3 m behind. Not while `sg.walk` | `lcFix` |
| **Follow no longer starves** | a receiver at a steady 1 Hz interrupted every glide just before it landed, and follow / link / KG hang on the landing (`lcAfter`); an interrupted glide now runs it | `lcMove` (`cut`) |
| **Look-ahead** | while walking the dot sits 20 % of the view behind the middle on the course (`lcLead` in `lcTo` / `lcOffC`); off when standing, under reduced motion | `lcLead` |
| **Weak signal** | no request: everything reads the apex tiles in memory. Walking, the apex tile 120 m ahead is fetched early (`sgAhead`, not while the peer's group is shut). Tile under the reader never arrived + network shut → the label says `no signal · the trees here are not loaded yet` instead of showing nothing | `sgAhead`, `sgShow` |
| **Link** | `;sight` is written while the finder runs. Read on a phone: the locate button pulses (`.ask`), one hint, and **one tap** goes the whole way (`sg.auto` → `lcPin` on the first fix; the iOS compass permission is asked inside that tap). Never without the tap (Datenschutz 2.6). A failed start keeps the wish for the retry; switching the finder off drops it. Desktop (no coarse pointer): nothing asked, one hint, the token stays in the address to pass on | `sgLink`, `sgLinked`, `applyHash` |

### The guide and the tallest in range (`sg.G`, 2026-11-30)

The finder answers "which ring is this tree"; the guide answers the reverse, "where is that ring". No new chrome:
the same line, the same dial, the same clock words.

| What | How | Where |
|---|---|---|
| **Choose** | a tap on any ring while the finder runs. **Every tap opens the tree's card** as in the plain tree mode (2026-12-14: a tap that only moved the guide left the folded card as it was and read as a dead tap); any ring but the one in sight / already guided to also becomes the guide's tree — ring and way stay under its card (`sgWantG`), the line moves to the map chip (a tree card has no `.tsh`; `sgLabel` follows every card swap). The card's `×` closes that card (`dismiss` → `apShut`): the selection stays, the card under it comes back **folded** — and closing the card of the guided tree (its `×`, a second tap on its ring, its chip in the find box) **ends the guide** (`sgShut1`; field report 2026-12-14: the way stayed and nothing on the card said how to end it); folding keeps it (`mnWant` / `ivMn` / docked `setMin`). Species guesses on a tree without a species are offers, faint + dashed (`button.c.gs`). Ends by `×` at the line's end, by `lcOff`, or by itself once the reader arrived and walked on 20 m | `sgTapTree` (map click, before `apTap`), `sgGuideTo`, `sgStop` |
| **Line** | what guides leads, bold: `◔ 110 m away · 2 o'clock · beech 30 m tall ×` (12 = `110 m ahead`; no heading: `110 m SE`, the map is north-up; arrived: `here · …`). The identity trails and is what the ellipsis takes at 360 px. A tap on the line = the tree's card; ≥ 100 m in 5 m steps | `sgShow` (branch `g`), `sgWay`, `sgD` |
| **Map** | the ring gets a second hairline (`.sgr.go`), a dotted way (`.sgw`, accent dots in a page-colour rim) runs dot → ring: one HTML element in `.glyph-lc`, one transform per frame, width written only when the length changes. The guide also runs zoomed out and with the dot off screen (`sgWantG`) | `sgSync` |
| **Self-contained** | `G` holds its own place / height / name — the apex tile may be culled on the way; `sgFind` re-resolves the apex (≤ 2 m) for the card and for a guide read from a link | `sgFind` |
| **Tallest near** | nothing in sight for 1.5 s → the line offers `● tallest near · 30 m tall · 130 m SE ›`, a tap guides there. The **trees icon of the height scale** (accent while the finder runs) does it on demand: tallest within `SG_FAR` 250 m, again = 2nd, 3rd (≥ 20 m apart: no twin, no clump-mate), then off. The scale's height window / the filter apply; a tree arrived at is not offered again. The apex tiles the range reaches into are asked for (≤ 4, every 5 s) | `sgNear`, `sgTallGo`, `sgFar`, `sgAround`, `sgTallest` |
| **Link** | `;to=lon,lat` after `;sight` (only then). Read: the guide waits for the reader's pin like the rest of the finder | `sgLinkTo`, `applyHash` |

**Uncertain heights in the finder (2026-12-29).** The ring switch at the end of the height scale (`unc.on`) counts here
too, and the line says the same thing the ring's colour says (`sgHt`, `sgCol`, flag `ur`): off = grey, `tree, height
uncertain`, never offered as tallest; on = height colour and `52 m, uncertain` in all three lines (in sight, guide,
tallest near). `G.h` keeps the figure either way, so a flip re-words a running guide without choosing another tree;
`sgNear`'s memo key holds the switch and `sgTallGo` starts again at the tallest after a flip. Soak: *finder: the
uncertain-heights switch…*.

Not in the find box (considered, 2026-11-30): the find box answers names typed; "tallest near" has no name to type
and depends on a pinned position — a row there would be a mode in a list of places.
Hooks: `neGlyph.guide(lon,lat)` · `guide('tallest')` · `guide(null)`; `sight().guide` `{lon,lat,h,src,at,arrived,d,line}`,
`sight().near`; soak step *guide*; `TestGlyphSight` (`sgGuide`, `sgWay`, `sgTallest`).

### The finder's stage (`sgStage` / `sgUnstage`, 2026-11-30)

Pinning sets three more things, none asked, all put back by `lcOff` (only what the finder itself changed, `lc.tr`):

| What | How |
|---|---|
| **Photo** | on at `sgOp()` 0.9 (a photo already on keeps the reader's weight). `svg.sgf`: the heights veil drops to .1 and the land-use fills to `--otf` .16 — the photo is the ground the reader compares with, the rings carry the data. A running finder's link names the photo only where it differs from that (`;ortho=0.6`, `;ortho=0` = taken off → `sg.noPh`, the reader's tap leaves it off), so finder links stay as short as before. **Reading `;sight` fetches no photo**: like the position, it comes with the reader's tap (basemap.at is a third party, Datenschutz 4) — a desktop reader sees the rings without it |
| **Card folded** | `lc.mn` → `reveal()` folds every non-tree card of the finder (`sgFold`), the load fold does not unfold it; the chevron / a tap on the card is the reader's from then on (`lc.mn` follows). A tree card (sight line tapped) opens unfolded. Not written as `;min` |
| **Whole window on a phone** | `fsToggle(true)` = CSS only (no system banner, no gesture needed — the link's one tap pins on the first fix, outside the tap); × / back leave. Embedded the map is a strip one finger scrolls past. Not written as `;screen`; desktop untouched |
| **× under a sliding system bar** | macOS in full screen: the menu bar slides in when the pointer touches the top edge, pushes the page down and lets it spring back when the pointer comes down to the × — the × is never under the pointer. `fxSee` arms `.glyph-fsx.arm` (mouse at the top edge, or left/entered the figure there): the button's hit area then reaches the edges and 7 rem below; disarmed once the pointer is well away. Look and position unchanged. |
| **Photo on a weak signal** | `otView` asks a **coarse sheet first** (`OT_UNDER` 2 levels up, ≤ 6 squares of ~200 m) and keeps it beneath (`ot.uz`, z groups ordered coarse → fine): ground at once, the next ~100 m covered before the sharp squares come, and what stays when the signal goes. `sgAhead` asks the coarse square 120 m ahead with the apex tile. Requests go through `netGo` (deadline, breaker, `mtAgain` back-off) like before; rings and label never wait for the photo |

Cost: `sgKick` (fix, heading write, crowns redrawn) → `sgRun` at most every 100 ms and only when position (0.3 m),
heading (2°), accuracy or data changed; one pass over the apex tiles within 30 m (box reject per apex), two
transform writes, one text write. No vibration, no sound, no animation at rest. Hooks: `neGlyph.sight()` →
`{want, tree, rival, text, where: 'card'|'map', walk, course, heading, cover}`; soak step *tree in sight*.

## Tree heights in colour — `;trees=h` (`ne_glyph_th.go`, 2026-11-26)

A second reading of the trees layer, for **stand structure** (even-aged plantation · layered plenter · old-growth
emergents). Entry: the *heights* chip of the trees panel, holding the trees icon on, shift-click, key `h`
(§Opacity panels). Off → on in colour directly. Sticky for the page (plain tap off/on keeps it). Share
token `;trees=h` (`;trees` unchanged); `neGlyph.trees(on, heights)`, `neGlyph.treeHeights(bool)`,
`state().treeHeights`.

| Where | Drawn | Data |
|---|---|---|
| LOD 0·1 | the same crown rings (`apDraw`), stroke = the tree's own height in `TH_N` 16 ramp steps (was 5 greens) | unchanged |
| stand sheet, tiles off | the **res-7 faces themselves** — in both modes since 2026-11-26, one hexagon grid on screen (`troBox` returns null → national table, no fetch): colour = `p90_m`, 4 density weights | `/api/v1/ne/glyph/trees` (`p90_m`, `p25_m`) |
| LOD 2 (tiles on) | the **cell sheet**: tiles `v=tree&x=l` (light page) / `x=d` (dark), colour = the cell's tallest tree in 16 steps; ground = `.thg` in the page colour (over the photo too, thinner) — §Trees at full resolution. The res 8/9/10 box (`NTH3`, `…/trees?res=&bbox=&hb=1`) is no longer asked by the page | peer tree blocks |
| core | once a hexagon is ≥ `TH_CZ` 8.5 px across: inner hexagon (½ R) = p25, group `.co`, class `cz` on `g.tro` | same |

- **Quantiles** come from the peer's 12 height bands per hexagon (`neStandsQ`, linear inside a band, capped by the
  tallest). p90 = "top height", p25 = "lower storey".
- **Ramp** (`neGlyphThRamp` dark page / `neGlyphThRampL` light page, CSS vars `--thg`, `--th0…4`; `thLut`, `thDk`,
  `thSkin`): "stands out more = taller" in both modes — bright yellow on dark, deep violet on light. Over the photo
  the dark ramp is used whatever the page (`figure.th-dk`). `prefers-color-scheme` changes repaint live.
- **Ground veil** `path.thg` = the res-7 faces in the page colour at .8 (nothing outside Austria): inside `g.tro` in
  the overview; with tiles on, ONE path in `hi.g` right before `.ov-rd` (`thPlace`) whose shape is the **state outline**
  as the filter's border draws it (`thBd` → `fltBdFit`, one fitted path for both; the faces only until it has loaded —
  their hexagon edge left teeth of unveiled cells along the border, 2026-12-08), and the sheet joins it there
  (`troPlace`) — so **roads stay on top** and the **photo** shows through (under `v-ortho` the veil is a thin dark .22 and the sheet turns into
  **dots**: each hexagon shrinks to .35–.5 R by density (a quarter of the ground at most) at full ink, no cores, no group opacity — `PH` in `troPaint`). No CSS filter anywhere (phone repaint cost).
- **Legend keeps its shape**: swatches `g-th0…4` instead of `g-tr0…4`, the height scale's gradient, the icon's
  underline. What the core means is said once per page (≤ 4 × per device, `neg-thk`) in the hint, with two glyphs
  (`thKey`). The looks are named in the panel, so no tap hint is needed;
  a hint hides the trees chip while it speaks (`:has`).
- **Exports**: `.qgs` from a `;trees=h` link → `neQGSTreeClasses(true)` for rings / tree points, far hexagons by
  `ht_p90`, a dim-ground rule; MVT attributes `ht_p90`, `ht_p25` (`ne_tree_bands.go`).

The third look is the height mosaic (key `m`, alt-click): [ne-height-mosaic.md](ne-height-mosaic.md).

### Crowded crowns and the slow-phone walk

`apDraw` over closed forest at LOD 0 (z 110–300) has 50–70 k rings in a phone's view. Stroking them froze a
×6-throttled phone profile for 7–10 s in one task (1 s unthrottled), in plain trees too. Above 4 000 rings the
draw therefore (1) **thins** to one ring per 3 px square of screen — the tallest, the one the band order puts
on top anyway — and (2) **stamps** them: one small ring picture per colour and half-pixel radius (`apStamp`,
cache `apSp`, reset when line width / dpr / ramp change), blitted at whole device pixels; rings over 10 px
radius are still stroked. Counts and the legend are of all trees, never of the thinned list. After: worst
task 0.1–0.6 s at ×6.

Measure, don't guess: `CPU=6 node scripts/glyph_touch_probe.js http://localhost:8000/ th` walks seven
views (Austria → crowns, with photo and roads) in plain and heights mode with real touches and prints the worst
frame gap, long tasks and fps side by side, then holds the icon with a real finger (tap → tease → hold → flip).
`STEP=<regex>` picks steps, `PROF=1` adds the top functions by self time. A heights row much worse than its
plain row = the heights code; both bad = the shared path.

## Trees at full resolution — the cell sheet (`ne_glyph_trs.go`, 2026-11-26)

Between the overview and the crowns (all of LOD 2, 8×–110×) the trees used to be hexagons of the stand index, res 8–10 —
49 to 2401 cells to a mark, beside a declared / observed picture and a filter veil that are cell-exact. Now they are a
**tile like every other layer**: `GET /api/v1/ne/glyph/tile?lod=&i=&j=&v=tree&x=p|l|d[&ds=]`, one res-12 hexagon per
cell that holds a tree top, colour = the cell's tallest tree.

| | |
|---|---|
| inks | `x=p` the crown ramp's 5 bands (`neGlyphTreeRGB`); `x=l` / `x=d` heights on a light / dark page (`neGlyphThRampL` / `neGlyphThRamp`, 16 steps = `TH_N`). The page's **theme alone** picks l / d (`thDk`), over the photo too |
| no tree | transparent. Plain: the land use shows. Heights: the ground veil `.thg` = the **page colour** (`var(--bg)`, .8; .55 over the photo) — the filter veil's rule, light on a light page |
| source | the observed-layer peer's 0.1° blocks, field set `tree_n,tree_h_max` (`…/cells?bbox=&format=bin&block=1&fields=`, ~0.6 MB) — **no filter-index bin is built for a tree tile**. Kept as wooded cells only (6 B a cell: u16 frame offsets, tallest, count) in a byte LRU, 96 MB ≈ 120 blocks, line `ne_tree_sheet` on `debug/inflight`. Freshness = the block gen of the manifest (`neFidxBlockGenRaw`), which also keys the tile cache + ETag |
| block not at hand | painted from the national res-9 table as a dither of the same tone and cover (`neTrsPaintNat`), `pend=N` in `X-NE-Tile`, `no-store`; the page asks again (`treeRepoll`, `&late=1`) and swaps the bitmap under the same `<image>` |
| on the page | `hiTile(t,'tree')` → layer `.ov-trs`; key `tree/<tile>~x<p|l|d>[~s<ds>]` — a flip of mode or theme loads beside the standing sheet and swaps when in (`hiCull`). Ring `BLEED_PIC` 3 px, clipped to the tile and summed (`plus-lighter`) in an isolated LOD group like the pictures; the weight sits on that group (.6 plain, 1 heights, .86 heights over the photo). `ds=2|4|8` like every tile; a downscaled sheet is posterised (`neTrsPosterise`: 4 bits a channel, 8 cover steps — a third of the bytes) |
| stack | `treePlace()`: heights → right over `.thg`, under roads; a filter on → under the veil (a cell that fails shows no tree — the sheet is filtered by the veil itself, cell for cell); else over the overlays |
| figures | `X-NE-Tile`: `n` cells with a tree, `trees` tree tops, `tmax`, `th` per band → `treeSum()`; the status note counts **tree tops** (`trees`), with a filter `▽ passing of all` from the filter's own sum |
| QGIS | the same painter on XYZ tiles: `mvt/pic/trees|treesh/{z}/{x}/{y}.png` (z 11–16; 11 = 12 folded, `neLayerPicFold`) — `ne_mvt_layers.go`, project layer *Trees · every cell with a tree*, docs/qgis-layer.md |

Cold cost: a block is ~0.25 s of parse + the wire (2 cores), a LOD-2 tile reads 5 (its own + 4 edge neighbours for the
ring; diagonal neighbours are not fetched). Warm: 60–100 ms a tile; rendered tiles live in the tile cache (RAM + disk).
Slow-phone walk (`CPU=6 … glyph_touch_probe.js … th`, 2026-11-26): plain and heights now cost the same at every step —
the sheet is 0 SVG nodes in both (z 40: fps 43 / 32, z 95: 29 / 30, crowns z 300: 23 / 25, z 300 photo: 21 / 24).
Later the same day: the top cost of a drag in BOTH modes was a layout read per frame (`blend` → `getBoundingClientRect`, plus the height scale's placement in `tsSync`); `blend` now reads the gesture's cached box (`navRect`), `tsSync` leaves the scale alone mid-gesture. `PROF=1` names the caller of a native leaf (`getBoundingClientRect<blend`).

**Cold start** (measured, 28-tile view, two cores): a first ask waits `neTrsFirstWait` = 250 ms for its blocks, then
paints what is missing from the national table (`pend`) and the page repolls (`treeRepoll`, 0.5 s steps, `&late=1`
waits 2.5 s) — trees on screen in ~2 s on a region never seen, cell-exact in ~10 s (peer + 0.25 s parse per block).
A parsed block is kept in the tile store's directory (`neTrsDiskPut/Get`, key `trsblk/1/<bi>/<bj>/<gen>`, ~1 MB,
same bounds and sweep as the tiles, `disk_hits` on `ne_tree_sheet`): after a restart the same view is 1.6 s from
blocks on disk, 0.4 s when its tiles are on disk too (was ~20 s).

**A tab that outlived a deploy** (`pgCheck`): a link opened into an old tab only changes the hash, so the OLD script
drew the new link (field report: the retired stand sheet under a filter). The script carries its fingerprint
(`{PAGE_BUILD}` = `neGlyphPageBuild()`), the page answers `HEAD` with `X-NE-Page`; on a hash change from outside or
when the tab comes back (≤ 1/min) a moved build reloads the page — once per build, never with a field focused; the
state is in the hash, the outbox in localStorage.


## Trees far out — the stand sheet (`ne_glyph_tro.go`, `ne_tree_stands.go`, 2026-11-23)

Contract of record: the observed-layer peer's `llm.txt` section *Trees* (`/trees/summary`, `/trees/hexes`: one row per
H3 res-10 hexagon holding ≥ 1 LiDAR apex ≥ 3 m, rolled up exactly to coarser H3). The trees toggle is never `off`
(`avail().trees`); what it shows follows the zoom:

| where | what | from |
|---|---|---|
| LOD 0·1 | every crown as a ring | peer `/trees/bbox` (unchanged) |
| LOD 2 (full resolution on) | **cell sheet**, tiles `v=tree&x=p|l|d` — §Trees at full resolution | peer tree blocks (`ne_glyph_trs.go`) |
| full resolution off — `troVis()` | **stand sheet** `g.tro`: one hexagon per H3 cell in the crowns' own ramp | `/api/v1/ne/glyph/trees` |

- **One source, no seam** (2026-11-23): the `v=tree` tiles that used to take 35×–110× are no longer asked by the page
  (`HI_TREE` = 1e9; the tile view itself still exists for the QGIS style). They were painted from our observed rows,
  which hold trees only where an observer has posted them — whole tiles came back empty beside a full index, so sheet
  and count broke at 35×. The index and the crowns are the same apices at the peer, so the sheet now runs to the
  hand-over at `HI_LOD0`.
- **Ink** (`troTone`, `troCol`, `troBucket`): colour = `AP_COL` (the crown rings' and the scale's ramp) at the
  hexagon's mean height + `TRO_H` 3.5 m, in `TRO_C` 8 steps; weight = `TRO_A` .843 × the share of its res-12 cells
  that hold a tree, 1 − e^(−tops per ha / `TRO_D` 65), 8 steps. Both constants were measured against fully observed
  `v=tree` tiles (share of wooded cells, mean band of a cell's tallest tree). Same colours in both schemes.
- **Resolution by box** (`troBox`): with the full-resolution tiles OFF the sheet is always the national res-7 table (the faces under it; 2026-11-26). With tiles on (LOD 2): the view's lon/lat box snapped to 0.05° → res 10 if ≤ `TRO_A10` 0.035 deg², else
  0.1° → res 9 if ≤ `TRO_A9` 0.2 deg², else 0.25° → res 8 if ≤ `TRO_A8` 1.4 deg², else the national res-7 table
  (aligned with `cells[]`, painted with `faceD`). The server enforces the same areas (`neStandsMaxDeg2r8/9/10`, keeps a
  box under the peer's 20 000 hexagons). Res 9 shares the res-7 orientation (edge / 7), res 8 and 10 are turned 19.1°
  (edge / √7, / 7√7). Box blob = `NTH2`: centres quantised inside the frame its header names (sub-metre; `NTH1` used
  the national frame, 10 m steps — the page still reads a cached one). A box still loading leaves the
  previous sheet standing (the viewBox scales it); the res-7 table is the fallback and is always fetched.
- **Corner slot**: the status note `.gt-n` and the count chip `.glyph-trn` are one slot. While the note speaks
  (`n` without `iv`) the chip is away; a `MutationObserver` on the note's class calls `troChip`. The chip leaves in
  .2 s and arrives .22 s after the note has gone (never two texts through each other), at the note's measured
  bottom edge and height. With a chip waiting the settled note (`n cells · 1.1 s`) stays 2.2 s instead of 4.5 s.
- **Server** (`ne_tree_stands.go`): one national snapshot (res-7 arrays + `total{trees, hexes, tallest_m,
  mean_height_m, ge_30m, ge_40m, edges_m, bands}`), fetched in `startBackground`, refreshed when older than 1 h with the
  peer's ETag (304 = free), never on the request path beyond `neStandsWait` 4 s; boxes (binary `NTH2`) and unit
  answers sit in the tile LRU keyed by the peer's `gen`. Line `ne_tree_stands` on `debug/inflight`.
- **Count** (`troSum`): the hexagons whose centre is in view; the whole frame in view = the index's own total. Shown in
  the **in-view note** (`troNote`, spliced into `ivNote`: *in view · declared · 52 k cells · 3.1 M trees* — at every
  zoom while the trees are on, from `troSum` far out, `treeSum`/`apSum` closer), where there is no note (full
  resolution off) in the chip `.glyph-trn` that wears the note's clothes in the note's corner (*trees · 547 891 818 in
  Austria · tallest 60 m*; ≤ 640 px without the `.w0` words), in the legend block `troBlock` (via `treeBlock`; the legend exists in the overview while
  the trees are on, `troFar()`, like the subsidy legend), and per res-7 cell as the card row `troDotLine`.
- **Filter on** (2026-11-23): every in-view tree figure reads like the cells beside it — funnel, what passes, of all in
  view (`troFlt` = the filter row's own tree figure, `fltTreeS0`/`fvTreeS0`): chip *🌲 ⧩ ≈ 2.7 M of 548 M* (the icon is
  the word), note *· ⧩ 21 k of 2.3 M trees*, legend block *⧩ 21 k of 2 270 773 trees*. One copy: while the chip or the
  note carries it the filter row hides its `.dt` span (`troDup` → `.glyph-filt.tvd`) and the legend's filter line drops
  its trees. No filter figure yet → the plain count stands.
- **Row figures while a view loads** (2026-12-10): the view line never shows a sum of the tiles so far. Veil tiles
  landing → the 1-in-49 sample's figures for this view (`fltEst`, ≈ … `…`), a held `… in view` until that sample is in;
  tree-sheet tiles landing → the total's place is held (`22k of …`, `treeSum().part`), filled by `fltRowTr` from
  `hiStatus` / `hiLegendNow`, so the status note's "done" and the total arrive together. The frame's tree total holds
  its place the same way while `/ne/glyph/trees?u=` is out. Soak: *async row* checks.
- **The unit's tree total is the count's own** (2026-12-10): a filtered count carries `unit_trees_n` — the apices of every
  cell it walked (`neTreeCounter.all`), exact when the count is, ×49 on the sample. The row's selection / frame line reads
  `20 k of 19 M trees` from it (no `≈` once exact, full figures in the tooltip); the tree index's whole-hexagon sum
  (`/ne/glyph/trees?u=`, `≈`) is only the fallback for an answer without it (cached before this date).
- **Under the veil**: with full-resolution tiles the sheet is placed inside `.hi` right before `.ov-flt` (`troPlace`),
  so the veil (and the res-9 sample sheet) covers it like every fill. In the overview the veil lives inside the dots /
  faces the sheet covers, so its share per res-7 hexagon is folded into the sheet's weight (`troVl`, `TRO_V` .8 at
  'nothing matches'; box hexagons take their res-7 parent's share via `near`); `troVeil` (from `fvSync`) repaints when
  the expression or its answer changes (`tro.vk`).
- **Selection row** (`troUnitRow`, KG and area cards): `trees 142 634 · mean 19.4 m ▂▅▇▅▂ 3–53 m` (the in-view line's own order: count · mean · bars + range; while a card carries this row the in-view trees block steps away — `troUnitHas`, one trees line per card) — the height
  distribution of the unit as a sparkline (`troSpark`: tree tops per metre of height per band, title names the
  fullest band), independent of the toggle. `GET /api/v1/ne/glyph/trees?u=<unit token>` (`neStandsUnit`): KG-based
  units = one batch call summed over their KGs, a Land = the peer's `state=`, a Natura 2000 site = its outline
  (`neStandsPolygons`: even-odd rings → polygons with holes); h3 / box / combinations holding a site → 404, no row.
- **In-view sparkline** (`troBlock` → `troSparkS` / `troBands`): the legend's trees line carries the same sparkline
  as the landing sentence and the selection row — `[28 295 675 trees ·] mean 18.9 m ▂▅▇▅▂ 3–60 m`, one line on every screen
  (`.nt.trl`: nowrap + ellipsis, a phone drops `· Austria`). The count is said once: while the corner count or the
  note's tree figure is up (`troSaid`) the line leaves it out; `troDup` re-renders the legend when that flips. All of Austria = the
  national `total.bands`; a part = each res-7 cell's band shares (`?bands=1&g=<gen>`, binary `NTB1`, 12 nibbles a cell = 98 kB raw, immutable per generation, fetched
  once when the legend first asks, part of the snapshot) weighted with its count — the very cells `troSum` counts.
  Async but steady: until the shares land the slot stands at full width with a baseline, so the line never moves.
  The legend's opening block has one rule, not two (`.lg12>.sh.ovh:first-child`).
  **One home per figure** (filter on): the filter ROW says every filtered figure, on a row of its own under the chips
  (`.gf-n.two`, `fltReadout0`) — one line per scope, the same shape: `21 k of 345 k cells selected · 626 ha of 103 km² ·
  40 k of ≈ 334 k trees` (or `… in frame`), then `715 k of 9.0 M cells in view · 219 km² of 2 767 km² · 1.4 M of 10 M
  trees` (`fltViewS`; filter only = the view line alone). The view's tree pair comes from `troViewS` (the tree layer's
  own sums), the unit's tree total from `/ne/glyph/trees?u=` (`fltTreeTot`, lands by itself). The corner then repeats
  nothing: near `ⓘ in view`, far out `ⓘ in view` (`troChip` → `rw`), neither while a unit's card is open (the note is
  the way back to a closed card). The card's in-view trees block stays away when the result is all in view (= the
  result block's trees row). Phone: `fltTight` (`21k/345k selected · 626ha/103km² · …`); a line the width still cuts
  unfolds on a tap (`.cut` → `.xp`).
  Corner count: `🌲 ≈ 162 M trees in view` (icon = bullet, figure in ink, no dot); with a unit's card up it reads
  `in the whole view` (`troUnitOn`) so the card's unit count and the screen's count are never taken for one figure.
  A legend that has nothing to say is removed, not swapped (`hiLegendNow`); `sheetRest` brings it back far out too.
- **Landing page sentence** (`publicTreesSentence`, `treesSpark`): the national count + the same sparkline, rendered
  server-side from the snapshot; without one (first seconds after a restart, peer down) the sentence stands without
  figures. The link `#trees` switches the layer on.
- **Frame on demand**: the res-7 sheet is painted on `cells[]`, which the page loads lazily; `troSync` calls `get()` itself
  (`tro.cg`) — a bare toggle on a phone (no hover, no share link) otherwise waits at *loading trees* until the map is touched.
- Check: `/#trees` → sheet + chip (also: plain `/`, tap the trees icon without touching the map → sheet < 1 s) *547 … trees · Austria*; `#kg=63330;full;trees;z=12` → res-8 sheet over the coarse
  tiles, legend *whole view · trees*; `z=40` → res 9/10 sheet, no `tree/` tile; `z=115` → crowns, no `.tro path`; card row on a KG, a Gemeinde,
  `adm=6`, a Natura 2000 site.

## Pan budget

A drag on a slow phone (probe: `node scripts/glyph_pan_probe.js`, CPU ×4, real touches, WebView
path = one `setVB` commit per frame) must show no frame gap above 120 ms. Rules that keep it so:

- **Gesture gate** (`gst`/`gLater`/`gRun`, next to `var live=`; off with `?kx=gate`): anything
  that is not the picture itself — legend, status line, scale bar, toolbar fit, hash, filter
  readout, sample-veil loads — is put off until the fingers are up. New per-commit work goes
  behind `gLater`.
- **Class `mv`** on the svg while the picture moves: CSS drops paint that costs frames and is not
  missed in motion. The filter's national border stroke (0.5 MB outline) was the whole stall.
- No layout reads per commit (`svgRect()` cache), `style.display` written only on change, tile
  recency is a stamp (`lru`), tile ordering (`vf`) at most every 400 ms under a finger.
- The res-9 sample veil (`fv9`) is built in 0.25° blocks, one per task, never under a finger.

Triage: `PROFD=n` (CPU profile of drag n alone), `CSS='<rule>'` (paint bisect by hiding a layer).
### Release burst (the second after the fingers lift)

Measured on the national full-resolution filter view (337 pictures), CPU ×4: worst gap 917 ms →
~300–450 ms, longest script task 871 ms → ~110 ms; the other probe views show no gap above 120 ms.
What keeps it so (all but the last two undone by `?kx=stq`):

- **`hiStatus` is coalesced** (`hiStatusNow` at most every 160 ms): it walks all tiles, and ran
  once per tile asked for — O(n²), the 0.9 s task. Never call an O(tiles) readout per tile.
- **Tile requests are queued** (`hiGo`/`hgPump`: a few `fetch` per task, 6 ms budget) — 60 fetches
  in one task were 200 ms.
- **Pictures are read once**: `netGo` hands an `image/*` body on as the Blob it read (was
  body → ArrayBuffer → Response → blob(), two copies per tile on the main thread).
- **Legend at most every 260 ms while tiles land** (520 ms on a slow device), 60 ms when still.
- **`hi.slow`**: the two frames after a batch of pictures are timed; > 90 ms twice → pictures land
  without the fade and in 300 ms batches (class `ld`), forgotten after fast frames.
- **Filter border fitted to the view** (`fltBdFit`/`fltBdSimp`, `?kx=bdf`): the 34 000-point state
  outline is drawn with the points the view can show (⅓ px inside one view around it, coarse
  beyond), redone when the view leaves that box — never under a finger. The stroke stays on in
  motion now.
- **Ring canvas moved, not redrawn, under a finger** (`apNav`, `apV`/`apB`, `?kx=apm`): the last
  drawing rides along as one CSS transform; redrawn after 20 % of travel / 25 % of scale, spaced
  by 8× what the last redraw cost the next frame (`apC`), and once on release. A redraw per commit
  was 20 × 0.2 s in one drag at 1500× (the drag took 5 s instead of 1).

Left: on a device without GPU raster each batch of landing pictures is one 0.3–0.4 s frame on the
national full-resolution view (paint, not script) — fewer batches is the only lever there.

## Opacity panels (`ne_glyph_op.go`, 2026-12-31)

Every layer has the same panel: *declared · observed* (one each), change, diff, subsidy, trees, relief, photo, roads + names.
Row of looks (trees, relief, roads), slider in steps of 5 %, value, **auto**.

- **auto is the normal state** and follows the company a layer is in. One table, `neOpAuto` (first match wins), sent to the page
  as `OP_RULES` and read by the QGIS project (`neOpAutoOf`); `TestGlyphOpRuleJS` compares both over every combination. A new
  rule = a row there, nowhere else. Moving the slider = by hand, for that layer only; *auto* or a double click gives it back.
- **The order is the intent** (`op.seq`, `opSeq`): `x>` in a rule = x was switched on *after* this layer. What came last stands out,
  the older ones make room: photo → change = marks over a quiet photo (.65), change → photo = the photo forward (.8). Off = forgotten,
  on again = the newest. A tap on *declared / observed* over an overlay brings the profile forward (`lu`, class `lu-l`). Roads, names
  and the shade are reading aids: nothing steps back for them. The link carries the order in the **order of its layer tokens**
  (`opOrdTok` / `opOrder`; `;v=lu` = declared brought forward); `.qgs` reads it too (`neOpSeq`). No extra token.
- **Far out every layer has its own weight** (`blend`): `--gl` the profile's ink, `--gm` the marks above it (claims, change), `--gf` the
  filter's veil, on `g.dt` / `g.hx`. Never put one opacity on the whole group again: `;obs=0.1` took the claims along, a photo at .7
  left change and claims at .08. Claims lie over both profiles, under the change marks (`subPut`).
- **Link**: a weight is written only when it was set by hand: `;ortho=` `;roads=` `;relief=` `;dec=` `;obs=` and `;change.op=`
  `;diff.op=` `;subsidy.op=` `;trees.op=` (0.1–1). A bare token = auto. In a `.qgs` all follow except `change.op`: the change marks
  there are part of the vector cell layer.
- **Gestures, the same on every button**: tap = on / off (touch: the panel shows for a moment) · hold 450 ms = panel · keep holding =
  next look every .85 s, once round, with a run-in line in the coming look's swatch and a short vibration · slide while holding: up
  to a look and let go = take it, sideways = opacity (crossing the slider on the way up changes nothing) · right click = panel ·
  shift-click = next look · alt-click on trees = mosaic.
- **Mouse**: the panel comes when the pointer *rests* 600 ms on a layer that is on (180 ms from another open panel), never when
  passing by; the wheel turns the value only while that panel is open, so scrolling the page over the bar changes nothing.
- **Keys**: Shift + V O C D S open the panel at the slider, Shift + T W R take the next look; arrows, Escape.
- One panel at a time; it is opaque, keeps 6 px from the screen's edge and hides the tooltip. Below 375 px the word *opacity* goes.
- A new layer: an entry in `OPL` + `neGlyphOpHTML`, a rule in `neOpAuto`, its token in `neOpFlag`.

## Draft page — the first minute after a restart (`ne_glyph_draft.go`, 2026-12-31)

The declared ink, the change marks and the daily chart need the walk over every report file (~1 GB, 40–60 s cold).
Everything else is in memory once the store is loaded, so the page does not wait (it did: 59 s for the first reader).

- Keeper (`neCoverageKeepFresh`): `neDraftPrime` (frame, observed layer, KG of a cell from `neStore.refs`, coverage
  figures; no report file) → the walk → `neDraftDone` drops the draft. `neLandingReady()` = the coverage memo exists.
- Page: `data-draft` on the figure, a short note in the map's empty corner (`.glyph-draft`, one line on a phone), outline dots in ink. Cards say *still being
  counted*, never *not digested yet* (`drTxt`). Full-resolution tiles, search, trees, photo work as always.
- `GET /ne/glyph?part=late&need=walk,trees,coverage` → each part as soon as it is there, `late[]` = still outstanding,
  `retry_ms`. `trees` = the national tree count + sparkline (peer's stand index, seconds after a start), `coverage` = the
  coverage line (peer check), `walk` = `dt, label, picks, cs, contrib`. The page asks for what it lacks (`drNeed` = every
  `[data-late]` element + the walk; back-off on errors; not while hidden). `drFill` eases a line in, only when it says
  something new and never under a text selection; a source that is down leaves the plain wording and a look every 30 s.
- Placeholders have the size of what they stand for (`.late-n`, `.late-box` in the chart's proportion, `.late-w` = hidden words that
  wrap like the caption will): nothing below them jumps. Text that never changes is there from the start (`neContribIntro`). Reduced
  motion: no pulse.
- A new figure from a peer or a warmer → `data-late="<part>"` on its element, a `case` in `handleNEGlyphLate`.
- Change view meanwhile: tiles `v=chg` answer 429 + `X-NE-Busy` (the queue waits, no try used), `/ne/glyph/passes` its
  `stats_refreshing` stub at once — no request ever sits in the walk. The keeper primes both right after it.
- `drTake` swaps dots, cells, card and chart in
  one step: no reload, view · selection · pinned card stay. Cells keep the frame's order, so indexes stay valid.
- `/ne/glyph?draft=1` = the page's own request for draft rows (`"draft":true`, `no-store`); without it other clients still
  get `503 glyph_not_built`, never a row whose chunks = 0 means "not counted yet".
- A new part of the page that needs the walk → into the late answer and `drTake`, never into a wait.

## The ground far out (`ne_glyph_far.go`, 2026-12-30)

Relief, photo and roads work at every zoom. Below full resolution they live in two groups of their own (`gfHost`): `.fgp`
(photo) under the dots, `.fgr` (relief, network, border) over the topmost sheet. Relief and photo are the same squares as
close in, at lower zooms, asked from their own servers. The network is ONE drawing for the country, `GET
/api/v1/ne/glyph/lines` (motorway to secondary, rail, big rivers and lakes as SVG paths in frame units, ≈ 190 kB
gzipped, drawn once per process from the OSM tables; an import shows after a restart). Finer classes appear with the scale
(`GF_NEAR`). The dots, faces and sheets step back with the photo's weight (`gfFade`).

## The fine sheet (`ne_glyph_fine.go`, 2026-12-30)

Below full resolution the trees' sheet and the filter's veil are painted on res-7 faces (5 km²): instant, but a quilt for
who stays. When the map has rested 700 ms the page asks for the same sheet as pictures: `GET
/api/v1/ne/glyph/fine?s=mosaic|heights|trees|veil&l=0|1&i=&j=[&f=][&th=d]`, l 0 = 1° boxes of res 8, l 1 = 0.5° boxes of
res 9 (from .8 css px a frame unit; under .12, a phone's Austria, none). Everything comes from memory: the height
mosaic's tables and the sample's fold of the filter. 35–130 ms a tile, kept in the tile cache.

- One answer, two scales: the veil weighs as `TRO_V` / `FV_A` do on the faces, in the same eight steps.
  The mosaic's opacity is the faces' too, .2 + .8 × weight (`TestGlyphFineMosaicScale`): until 2026-12-30 the picture
  lacked the .2, and under a filter the map lost half its colour a second after it came to rest. Heights and trees weigh
  by √share, which comes closest to the faces' density steps.
- **A changed filter keeps the last veil** (`fvHeld`) on faces and pictures until its own answer is in; figures wait for
  their own filter. Before, the unfiltered sheet flashed up and the veil fell on it a second later.
- The faces' colour is cut away only when the pictures' computed opacity is there, never on a clock: on a busy page
  the clock was first and the map stood blank.
- The page's address carries `r=`: raise it with the key (`fineN/`) when the inks change, browsers keep a picture for an hour.
- The view is swapped **as a whole**, never tile by tile; the faces' colour is cut away (`clipPath` `fn-ct`, `fn-cv`)
  only where a fine tile stands, so a pan shows the coarse sheet at the new edge until its tiles are in.
- The faces stay underneath: they are what is hovered, tapped and counted. Their white gaps step back.
- A set answers one sheet + filter + theme; anything else drops it at once (`fineSync`). At most `FN_KEEP` pictures.
- Never with the browser's data saver, on a hidden page or under a finger.

**The switch to cells** (`fnWarm`): resting at 8× or closer with the overview on, the page fetches every full-resolution
tile of the view in the slow lane (4 at a time, the addresses of `hiURL`, so the pictures are cache hits) until none has
`pend=` or `late=`, then turns full resolution on; the fine sheet stays until the last tile stands. A cold view of 100
tiles takes ≈ 45 s, a warm one ≈ 20 s. Not after the reader chose the overview (`auto.opt`), not with a card pinned; a
move cancels it.

## Tile seams (`tileBox`, 2026-12-30)

Tiles overlap by a ring of a few pixels. In a see-through tile (the veil, a base cell's alpha) the ring was composited
twice: a paler line along every seam, in every engine, most visible in Firefox. Each such picture is now shown through a
nested `<svg>` viewport of exactly its box, and the tiles of a level are added (`plus-lighter`) in an isolated group, so two
half-covered seam pixels make one whole. Error on the seam against one uncut picture, mean grey levels: before 12–32;
now Firefox 115–162 0–6, Chromium 0–1, WebKit 0 (which needs no blend and gets none). A CSS `clip-path` on the image is worse:
Firefox rounds it to whole pixels. New see-through tile layers use `tileBox`.

## Where the matches are (`;spots`, `;names`)

A rare match (say `ht>=50` over a Land: 3.4 k of 53 M cells) cannot be seen far out — the overview veil is a
1-in-49 sample share per hexagon. `;spots` draws the finished count instead, as a spike map.

- **Data** `GET /api/v1/ne/glyph/spots?u=<unit>&f=<expr>` (`handleNEGlyphSpots`) folds the matching cell id
  list the area count keeps for the peers (`ids/<key>` in the stats memo: cell-exact, else plain, else the
  sample × 49) into levels (`neHotFold`). It reads, it never counts: no list → `{pending:true}` and the
  page's own count ask makes one; a giant with nothing held and no key → `{exact:"key"}`.
- **All of Austria** (`u=at`, `;spots=at`, 2026-12-30, `ne_glyph_hot_at.go`): with no selection and a view too wide to
  count, the switch answers at once from the national 1-in-49 sample: `{national:true, exact:false}`, never pending. A
  place is a run of touching sampled res-9 hexagons with a match; the levels group places, a mark stands on the largest
  one. Counts are sample × 49 and say ≈. No frame, no whitening, no polling. A bare `;spots` at such a view means the same;
  on a deep link it waits for the view and takes the frame. Close in, ↻ counts what is on screen exactly. Names: published
  notes first, then the nearest settlement, then the Gemeinde. The switch is in the in-view card while that is open, else
  in the filter's readout line, whatever sheet is drawn (`hotInCard`). Own cache (12 MB), two computations at a time, else
  503 + Retry-After.
- **The country's result block** (2026-12-30, `ne_glyph_area_at.go`): `GET /api/v1/ne/glyph/area?u=at[&f=]` gives every
  figure a frame gets (area, declared, observed, change, trees, subsidy), folded from the same sample: `{national:true,
  approx:true, sample:49}`, no `clip=`. It counts the hexagons the overview draws, so its cell counts are the readout's
  (areas too: `FLT_HA` = Austria's mean cell, 303.5 m²; the total of trees is the full count, not the sample's). A count that
  rests on one to four sampled cells reads *< 500*.
  On the page `hotUnit()` = `at` while the national spikes stand, and far out for any filter in a view too wide to count:
  card (`ivRes`) titled *Austria*, opened by the corner's ⓘ *in view* also with no sheet on, `;info` in the link.
- **The trees button and the spikes** (`treeTap`): spikes of a filter on trees (`hotTreeF`) belong to the button. It reads
  pressed while the sheet or such spikes are on the map; a tap (or `t`) takes both off and keeps what stood (`hot.mem`:
  unit, frame name, labels, place in the walk), the next tap brings it back. The × in the spikes' line takes the spikes
  alone and nothing is kept. Without the sheet a spike wears the accent, never the sheet's height colours.
- **Spike size** (`hotFine`): slim and airy over a country, growing to the usual size by 48×; `hotThin` keeps air between feet.
- **Without a selection** (2026-12-08): a filter alone has the switch too — a line under the in-view legend's filter
  line (`hotVRow`, same controls: strip, walk *largest › / tallest ›*, labels, ×). The unit is the view as it stood when
  the switch was tapped, snapped outward to the filter bins (`hotFrame`, 0.025°): `u=bbox=w,s,e,n`, in the link as
  `;spots=w,s,e,n`. It stays put while the walk zooms in; the count is the area ask's (`hotWhole` → `ivAsk` in its own
  slot), so one frame = one kept count however often the link is opened. A selection, when made, takes over (`hotSel`).
  **The frame is shown like a named area**: outside it the map is whitened (`hotFr`: `.hotfr`, a rounded window, same
  weight as the selection's `.veil` in the same state, `neVeilCSS`, dark in the dark theme), and the find box holds a tag *frame · W × H km* (`tagList`, `TAG_I.fr`) whose × — or the box's × —
  leaves it (`hotLeave`). The line starts with the frame sign (lucide *frame*; tap = show all of it, `hotFit`,
  either window shape, never past full resolution) and, while frame and view differ (`hotFSt`), the sign *move the
  frame here* (lucide *refresh-cw*, `hotMvB`, `data-hot="a"`): accent when uncounted ground is on screen, dim when
  the view is more than a count takes (`hotWide`: > `HOT_BINS` = 2600 bins — the tap says "zoom in"). The SAME
  button sits in the frame's tag of the find box (tag fields `b`, `q`, `go`), which is there at every zoom — far out,
  where the legend line is not, the tag is how the frame is seen whole (tap), moved (↻) or removed (×); a hint says
  so once per frame when the view first leaves it. The legend's
  filter line wears the tool bar's funnel (`svg.fi`).
- **The frame is a unit like a named area** (2026-12-08): with a filter and a counted frame (`resFr()`), the in-view
  legend opens with the SAME result block a selection × filter gets (`ivRes`: matching of all cells, area + share,
  job progress / sample ≈ / *count exactly* with a key, observed · declared · change · trees, the line *where* with
  the frame's signs — `hotFrB`). At every zoom: far out the block heads the far legend (`hiLegendHTML1`, `sheetRest`).
  **Far-out in-view card** (`ivFar`): where there is no in-view note (not full resolution), the corner count is the
  way in — a tap opens the in-view card in that corner (`troChip`: `.glyph-trn.tap` → `ivToggle`), `;info` holds it,
  the count steps away under the card. Without a frame the card carries the switch (*show on map* makes the view the
  frame, unless `hotWide`).
  **Name** (`hot.fn`, `;fn=<name>` beside `;spots=w,s,e,n`): tap the block's title or its pencil (`hotFnHTML`,
  `hotEdit` — the upload title's manners: Enter / leaving saves, Esc cancels, empty = the size again). Nothing is
  stored — the link carries it; the find box's frame tag says it; it goes when the frame moves or is left. While
  the field is open the legend is not repainted (`hotEdOn` in `hiLegendNow` / `ivShow`).
- **Stands, not hexagons** (`neHotStands`): matching cells that touch (res-11 parents, one ring) are one
  stand. Levels res 5…9 group WHOLE stands by the hexagon of their key and put the mark at the centroid;
  a cell-exact list (≤ `neHotStandMax` ids) ends in the stands themselves (`stand:true`). A sample keeps a
  plain res-10 grouping.
- **One painter, one look** (2026-12-31, `hotMarks`; the change spikes use it too): a needle open at the foot, its fill
  thinning towards the ground, with a breath of the page around it. The relief adds the lit north-west flank and the
  shade to the south-east, nothing else changes with it. **Ink = the dot it stands on**, in few steps: over the height
  mosaic rust · blue · teal (`hmSpk`), over the heights three steps of the ramp by the hexagon's p90 (`hotCol`), else
  the accent. The change spikes always wear the change dot's hue, one depth darker. Data that lands after the first
  paint repaints them (`hot.wi`, called from `troPaint`).
- **Look**: spires only — no hexagon under them (it read as a size). Height = cells^0.7 against the
  fullest place of the LEVEL (a pan never rescales), accent colour. The floor is the map: for a tree
  filter `;spots` switches the tree sheet on (and off again if it brought it); the marks bring **no
  wash of their own** at any zoom (2026-12-30; before: 30 % over Austria, 62 % over a frame or selection, none at
  full resolution): the filter's veil steps back what fails, each spike has its halo.
- **Level by zoom** (`hotPlan`), repainted every 90 ms while the view moves; a level change cross-fades.
- **Hand-over**: a result about trees (`hotTreeF`: the fields of `fltTrees`, so `hrel`, `grow`, `mix`, `mos`, `sth` too) keeps its spikes at every zoom. Where crowns are drawn
  one by one, `apDraw` hands the trees that pass to `hotTrees` and each gets its own spike (height = the
  tree's, `hotTH`; ≤ `HOT_TN` = 400 in view, else the stands' spikes stay; one SVG path per colour, no
  extra request). Any other filter: once the cell-exact veil shows the cells the spikes fade out
  (`hotOut`, `hotFade`, .3 s).
- **Over the crowns, exact at every zoom** (2026-12-07): spikes and their words live in a sheet of their own
  above the crown canvas (`svg.glyph-hov`, `hotPlace`; same viewBox, mirrored by `setVB`; no pointer events —
  a tap is `hotTap`'s), nothing of them stays in the map's SVG. A tree's spike stands out of its own
  crown: height = `hotTH` + the crown's radius on screen (≤ `HOT_CR` px; `hotTrees` gets x, y, height,
  radius). Coordinates are written with `hotDp(ppu)` decimals (a twentieth of a pixel) — two decimals were
  4 px at the closest zoom: spikes collapsed and the figure sat on its tree.
- **Roads over the veil** (`rdZ`): a filter veil washes what does not match, never the way there — while
  one is up `.ov-rd` sits right under the crowns; its home in the stack is the empty anchor `g.rda`, which
  the tree sheets place themselves by.
- **Words**: the fullest place in view carries its figure, up to five more a name (`g.hotl`): the nearest
  settlement of the view's official names (`hotName`; the list `;names` uses, one cached fetch per snapped
  box — any other named thing counts at twice its distance), else the KG. They come with the spikes and
  have their own switch, *labels*, in the card's line *where* (`▲ N stands × · largest › · labels ×`, then
  `‹ stand 2 of N › ×`): what is on wears an ×, what is off is a dotted link; the line wraps on a narrow
  card. A tap on a spike zooms in ×3 (a tree's spike leaves the tap to the crown).
- **The walk says its order** (2026-12-07): `largest ›` then `‹ stand 1 / 57 › by size` — number 1 is the
  stand with the most matching cells, not the tallest tree. A filter with a height term (`ht`, `htmax`)
  carries heights: the count keeps, per matching cell, its tallest apex inside the term (0.5 m units;
  `neTreeCounter.top` → `neStatsAcc.idh` → `neStatsCells.ht`, behind the id body of the memo blob, flag
  `neStatsHtFlag`; the peers' NEI1 body is untouched) and every level of `/glyph/spots` answers `h[]` (m).
  Then there is a second way in, `tallest ›`, the order word is a switch (`by size` ⇄ `by height`, the
  stand stays, `hotBy`), and the line's mountain icon gives way to **the strip** (`hotSpark`, the page's
  tree sparkline): bars = stands by their tallest tree in the finest of .5/1/2/5 m steps that keeps ≤ 24
  bars (`hotBins`, square-root heights), the current stand's bar lit with its figure beside it, a tap on
  a bar goes to the first stand of that bar. It opens once per result (`.hsp.in`), never on a re-render.
  **One chart of heights in the block**: while the strip is up, the result's trees row drops a sparkline
  of one or two bars (keeps the range) and the legend's *in view · trees* block stays away unless the
  finder or tree signs have something to say. Counts kept before the deploy have no heights → plain
  walk by size until recounted (`data/ne_stats` may be deleted).
- **No tree above 60 m** (2026-12-08): the peer's trees layer — what the map draws, what its `tree_n` /
  `tree_h_max` count — leaves out the saturated bin of the surface model (> 60 m, ceiling 63.75 m: masts,
  cranes, cliff edges), but its per-cell apex lists (`tree_h`) still carried it as 128. A cell [55 m, 64 m]
  matched on its 55 m tree and was then ranked, counted and banded with a 64 m tree: *tallest ›* led to a
  stand whose "64 m" tree is not on the map, `trees.tallest_m` said 64. Every list now comes in through
  `neTreeHFromCounts` → `real()` (`neTreeHMax` = 120; `TestNETreeHReal`), stored bins rebuild under `;th3`,
  debug/inflight `tree_h.dropped_over_60m` counts what the peer still sends. Walk, strip, result block,
  in-view legend, exports and the crowns on the map show the same tallest tree.
- **Place names** (`;names`): roads → roads + names → off on the roads button, whose icon is lucide
  *route* for roads and lucide *signpost* for roads with names (`tnIcon`); the title says what is on and what the
  next tap does (`rdTitle`), and `hiBtn` re-syncs icon and names when the button comes into reach. Names follow the roads' zooms:
  far out a handful of names at most, like the roads at every zoom; where the button is off no name is drawn (`tnCan`). Sources: Gemeinde/KG names off the frame and
  toponyms (`GET /api/v1/toponyms/view?bbox=`, `api_toponyms_view.go`: towns, summits with height, ranges,
  waters, Riede — depth by width, grid-thinned, ≤ 160). With a selection only names inside it are drawn;
  a name a spike label already says is skipped.
- **Toponym or administrative name** (2026-12-07): italic = a toponym (every class: village, summit, Ried,
  range, water), upright = Gemeinde (bold) / KG — on the names sheet and on the spike labels alike. Toponyms
  lead: two (phone) or three administrative names say whose ground it is, the official names take the
  sheet, the other Gemeinden/KGs fill what room is left; a KG called like its village gives way to the
  village. Closer than `TN_MIN` = 0.03° the names box stays that wide, so a view of a few crowns still has
  the nearest Ried or summit at hand; under `HOT_NEAR` frame units of width a spike is named by the nearest
  toponym of ANY class within ≥ `HOT_RR` (~1 km) (far out a settlement wins at up to twice the distance).
  A toponym names a mark only when it lies in the mark's own Gemeinde (`hotGm`; else the next one, else the KG) —
  *Bärnbach · Kainach* was a town of the next Gemeinde 90 px away. Every name on the map, spike word or
  names sheet, is set in ONE size (11 px).
  The ONE headline label (the figure) says both: *Gstatterstein* · Weng — `hotAdmOf`: KG close in (plus the
  Gemeinde on a wide map), Gemeinde far out, never the toponym's own word twice.
- **Pan** (`clamp`, `PAN_M`): the view may leave the frame by 45 % of itself on every side, so any Land
  can be dragged to the middle at every zoom; veil rects and masks span 3 × the frame.

## Large pieces of change (`;spikes`)

Opt-in switch in the head of the change strip (after the scope; `large` · `labels`), state in the share link:
`;spikes` (with names) / `;spikes=plain` (no labels); it implies `;change`. A spike stands over every connected
piece of confirmed change ≥ 50 res-12 cells (≈ 1.5 ha) whose cells went to a man-made use: structure, built, road or other (pits, landfills)
(their gain ≥ 10 % of the cell and the cell's largest; structure counts as built; forest, grassland, alpine,
water and arable never spike). The label's area is the m² that changed use, not cells × cell size — big land conversion projects, visible from the national
view. Height = cells of the piece inside the strip's window, so spikes grow while the strip plays. Labels reuse
the spots' naming (`hotName`/`hotAdm`/toponyms): place, then area `→ group`. Look, size and air are the stands' spikes' (`hotMarks`, `hotFine`, `hotThin` × `CS_AIR`): where feet would touch,
the larger piece stands and the others come with the zoom; the strip's count is of all of them. Labels of both layers share one
rule (`lblPut`): always AT their spike — over the tip, or flush beside the needle — clear of every spike and word of both
layers and of the corner chip; a name without such a place is left out and the next one tried. The headline drops its
Gemeinde first; where nothing is free it takes the cheapest place and the small spikes under it are not drawn until the
zoom parts them (`lbUnder`; counts unchanged). The spike is screen-constant at every
zoom: close in it stands on the piece it names (a tap zooms only while the piece is narrower than `CS_OUT` px).
Over the photo and closer than LOD 1 (`.z-nr`) the change sheet steps back (.77 at the default photo opacity,
.55 at 1) so the ground under a piece shows. A KG and Gemeinde that differ only in spelling are named once (`hotAdmOf`). Data: ~1.7 KB in the page (`data-cs` on
the figure, built in `neGlyphBuild`) — no request, no disk. Code: `ne_glyph_chgspike.go`, `TestGlyphChgSpike`.
