# umfeld-at — Agent Guide

One Go binary (`umfeld-at`; systemd unit `umfeld-at`; :8000). **This service holds no cadastre.**
No parcels, no building footprints, no Benützungsart polygons, no KG files, no parcel index.
Anyone who needs cadastre geometry (peers, us) assembles it client-side from BEV tiles with
**vtcseamless / bevdirect** (https://github.com/raffopenssh/vtcseamless, preset `bevdirect/`;
Python: https://github.com/raffopenssh/vtcseamless-py). Never try to serve, download or build
parcel data here.

The service does two things:

1. **NE cells** — H3-keyed declared/observed land-use product and **land-use change over
   time**, fed by peer reports. The core. `docs/ne-cells.md`.
2. **Public overlays** keyed by point / bbox / admin code: `/api/v1/context`, OSM
   lines/points/water areas, toponyms, Natura 2000 sites, WDPA, land prices per Gemeinde,
   RIS law refs per KG code, KG universe. Never keyed by parcel.

## Vocabulary

- **`/contrib/…`** = advertised prefix for **NE epoch reports**
  (`POST /contrib/api/v1/ne/{kg}/report`, `api_ne_reports.go`): digests of H3 chunks a peer
  assembled from BEV tiles with bevdirect. **"Contributions"** = those reports. Over time they
  are the **change** signal (per-chunk first-seen baseline + `since_last`, confirmed when a
  digest is sighted twice).
- **Peers** (all configured in the env file, `peers.go`): the **observed-layer peer**
  (`UMFELD_PEER_OBS_*`; LiDAR/satellite per cell; its observers report as `peer-vm-1`-style
  ids), the **subsidy peer** (`UMFELD_PEER_SUB_*`; INVEKOS claims per cell), the **map peer**
  (`UMFELD_PEER_MAP_NAME`; reports declared chunks in viewport-sized bursts). Peers hold a
  `CONTRIBUTOR_TOKEN`; the NE **writer** (`/{kg}/obs` NEC1+NEO1 upload) is whichever token is
  *named* `NE_WRITER` (`isNEWriter`), on `/contrib` or the private prefix.
- **Tiers:** public `/api/v1/*` (tokenless, allow-listed); private `$UMFELD_PRIVATE_PREFIX/…`
  (default `/k`; `UMFELD_TOKEN`; NE ops + debug + `osm/geometry?kg=`); `/contrib/…`
  (contributor token, NE report paths only).
- "Are contributions coming in / is change computed?" → `docs/ne-cells.md` §triage. One-liners,
  no code reading.

## Doc conventions

- AGENTS.md ≤ ~200 lines. New hard rule → one line under *Invariants* + pointer.
  Narrative/measurements → `docs/<topic>.md` + a routing-table row.
- Client-facing docs: `llm.txt` (`/api/v1/docs/llm.txt`, `api_docs_llm.go`) = the SHORT guide every agent
  reads (area × filter → output, upload, free key; ≤ 36 KB, `TestLLMGuide`) — a new capability gets ONE line
  there and its long form in `reference.txt` (`/api/v1/docs/reference.txt`, `api_docs_public.go` + the NE
  section in `api_docs_public_ne.go`); and the embedded
  NE docs (`/api/v1/docs/ne.md`, `ne-change.md`, `stats-envelope.md`, `qgis-layer.md`;
  `api_docs_public_ne.go`). They are served through `peerText` — write `{OBS_NAME}`,
  `{SUB_NAME}`, `{MAP_NAME}`, `{PUBLIC_URL}` and `<private>` instead of names, hosts, prefixes.
  Update them when API behaviour changes.
- No host names, peer names, token names or machine paths anywhere in the repo.
- Commit with descriptive messages before returning to the user.
- Searching `ne_glyph*.go` / `*.js`: the page script has lines of 5–20 KB. Never `grep -o` with a bounded-repeat
  context (`.\{0,300\}word.\{0,300\}`, `[^;]\{0,200\}…`) — GNU grep backtracks for minutes per file and the shell
  hangs. Use `grep -n word f | cut -c1-300` for the line number, then a slice:
  `python3 -c "import re,sys;s=open(sys.argv[1]).read();[print(m.start(),s[max(0,m.start()-200):m.end()+300]) for m in re.finditer(sys.argv[2],s)]" ne_glyph.go 'function place\('`
  (or `rg -o` — its engine has no backtracking).

## Build · test · deploy

```
CGO_ENABLED=1 go build -tags fts5 -o umfeld-at .    # -tags fts5 is mandatory
go test -tags fts5 ./...                              # ~1–2 min
scripts/deploy.sh                                     # build + restart, no refused connection, rollback
journalctl -u umfeld-at -f
```
Deploy = `scripts/deploy.sh` (build beside → swap → restart → verify → roll back to
`umfeld-at.prev`); `scripts/install.sh` for a fresh machine. A restart refuses no connection:
`umfeld-at.socket` holds :8000, the service drains on SIGTERM and reports `READY=1`
(`Type=notify`, watchdog) — `docs/restart.md`. Startup log must show
`Search index ready: 7850 KGs` and `✅ ready in N s` (budget ≤ 5 s; `⏱ startup:` lines name slow
stages). Env: `/etc/umfeld-at.env` (0600; template in
`scripts/install.sh`): `UMFELD_PUBLIC_ONLY`, `UMFELD_PUBLIC_URL`, `UMFELD_PRIVATE_PREFIX`,
`UMFELD_TOKEN` + `UMFELD_TOKEN_NAMES` (parallel lists), `CONTRIBUTOR_TOKEN` +
`CONTRIBUTOR_TOKEN_NAMES`, `NE_WRITER`, `NE_WRITE_BUDGET_MB`, `NE_WRITE_BUDGET_MB_OVERRIDES`
(`name:MB,…`), `UMFELD_PEER_OBS_NAME/_API/_WEB/_FRIEND_TOKEN`, `UMFELD_PEER_SUB_NAME/_API/_TOKEN`,
`UMFELD_PEER_MAP_NAME`, `TREE_MAIL_KEYS` (`key:name[:edits/day][:@mail.domain][:addr=N][:acct=id],…`), `EXPORT_KEYS` (`sha256:<hex>:name:rps:burst:daily[:noacct]`, edit with `scripts/acct`), `ACCT_SECRET` (never change), `ACCT_REVOKED` (`id.n,…`), `ACCT_LINK_EPOCH` (`id:n,…`, `scripts/acct void-links`), `FREE_KEYS`/`FREE_KEY_TIER`/`FREE_KEYS_NOT_BEFORE`/`FREE_KEYS_REVOKED` (free_key.go), `PUBLIC_GATE_KEY_X`; the unit sets `PORT=8000`, `GOMEMLIMIT`. Long passes (`-ne-train-dict`,
`-osm-import`, `-toponyms-import`, `-kg-universe-build`) run as a separate process.
**Never start a second instance** of the binary (another `PORT`, a `/tmp` build, tmux) to try a change: one instance
holds ~3 GB and rebuilds its indexes at start — two of them plus a build starve this VM (7 GB) and the live service
with it. After editing `ne_glyph_soak.js`: `scripts/soak_lint.sh` (undefined names; seconds). Check the page script with `go test -tags fts5 -run TestGlyphScript .` (`node --check` of the rendered page), then
`scripts/deploy.sh` and look at :8000 (it rolls back). One `go test` run at a time, never in a loop beside a build.
Go build cache: this is ONE main package, so every edit adds ~40 MB of cache objects (build +
test binary) that Go keeps 5 days → GBs under agent iteration. `go-cache-trim.timer` (daily,
`scripts/go_cache_trim.sh`) deletes entries unused > 6 h; don't `go clean -cache` by hand (it
throws away the 1-min cgo sqlite3 build too).

## Invariants

Tiers (`docs/api-tiers.md`)
1. A public route must be in `publicExactPaths`/`publicPrefixPaths` AND `publicAllowListGolden`,
   keyed by point/bbox/admin code — never by parcel, never echoing parcel ids/areas/geometry.
   Dual-tier handlers branch on `isPrivateTier(r)`. Attribution per source (`AttributionMetaFor`).
2. Private prefix without a valid token → 404 (never 401, no hints). `CONTRIBUTOR_TOKEN` opens only
   `contributorPathAllowed` paths (NE: root, manifest, reports, revisit, `{kg}`,
   `{kg}/report|chunks|obs|declared`, tiles), advertised as `/contrib/…` — never hand the private
   prefix to a contributor. Every peer write is bounded: body caps (report 8 MB, chunks 2 MB,
   obs 32 MB), 2 POST/s per token, `neWriteBudgetGate` (4 GiB/day per token, 429), string
   fields ≤ 64 chars; NE routes log via `apiMiddleware` (`peer=contrib:<name>`). `/{kg}/obs`
   additionally needs `isNEWriter`.
2a. The feedback list is public: writes with object identifiers / register words are refused (400 "resubmit"),
   the public GET skips stored rows that hit (`api_feedback_ban.go`, `TestFeedbackWordBan`).
3. No handler reads parcel data; the retired cadastre paths are plain 404. `osm/geometry` takes
   `bbox=` (and `kg=` on the private tier); there is no `parcel=`, water is `cat=water,water_area`
   — clip client-side with bevdirect if parcel lines are wanted.
4. KG-level data is a peer contract: `kg` table (→ `kg_bbox_index.go`), `data/kg_universe.json.gz`,
   `GET /api/v1/kgs` with `kg_count=7850` and a stable `universe_hash` peers agree on.
   Changing the set = new epoch + `-kg-universe-build` + tell peers. Per-KG `bbox` = VGD envelope
   ∪ previous bbox (`bbox_revision`, never shrinks; `data/bev_vgd_admin.json.gz`); a bbox change =
   `-kg-universe-build` → `data/kg_universe_bbox_diff.json.gz` → `GET /api/v1/kgs/bbox_changes`
   (slivers for peers), `docs/api-tiers.md` §bbox revision.

NE (`docs/ne-cells.md`, `docs/ne-change.md`, `docs/ne-public-api.md`)
5. `ne_cells/` (python) is the ONLY algorithm implementation — never port it to Go.
   `ne_cells/{algo,canon,ns_groups,pack,__init__}.py` are frozen and mirrored byte-identically
   in vtcseamless-py → run `scripts/ne_cells_sync_check.sh` after touching `ne_cells/`.
6. Declared layers come only from peers' bevdirect builds (`NEC1+NEO1` reports). We build nothing
   locally. The bevdirect source string `bevdirect@<tag>` is contractual.
7. Public NE path (`api_ne_public.go`, `ne_store.go`, `ne_h3.go`, `api_ne_vocab.go`,
   `api_docs_public_ne.go`, `ne_change.go`, `api_ne_change.go`): word ban (`TestNEPublicWordBan`),
   no private prefix in public docs/answers, zero SQL, inputs `.nec/.obs` → `.nex` only via
   `neStore.convert` (verify → write → delete), binary layouts frozen, public K rows bucketed.
7a. Declared = the view (log → bev → lu, `ne_change_declared.go`): glyph, `layers=declared`, bare-NEO1
   validation, manifest `declared{}` — `lu` is the frozen fallback, never a dependency (ne-change.md §4b).
7b. Unit stats (`api_ne_stats_unit.go`) and `/ne/filter` count the SAME cells: exact H3 centres and
   `CellAreaM2`, membership from the declared view (kg), ancestry (h3, scan box padded for child spill),
   centre-in-box (bbox); `kg=`/`h3=` must agree with the observed-layer peer cell for cell. Export
   links carry `src=glyph`; the gate (`export_gate.go`) counts every export and enforces its budgets
   (off with `EXPORT_GATE_ENFORCE=0`) — issued keys, tiers and budgets stay out of public docs.
7c. Demo limit → free key (`free_key.go`): anonymous stays generous and is never walled; a refusal a key
   would lift goes through `limitRefuse` (pointer to `POST /api/v1/key`); a free key is self-proving —
   NOTHING about it is stored or logged, the page sends it only after a limit was met. Keep Datenschutz in step.
7d. A key travels only in a request HEADER; no URL, file, `Location` or log we produce holds one (sole exception: the activation link, key in the FRAGMENT — `scripts/acct links`, the export menu's *link to this view*) — they carry a link token
   (`export_link.go`: `exportCredOf` is the ONE resolver, `linkArtefact` for anything written into an answer, `linkRouteKind` the route list);
   a new export route needs a row in `billingRoutes` (`TestBillingRoutes`, `TestNoKeyInArtefacts`). docs/accounts.md §Link tokens.
7e. Tree heights on steep terrain are uncertain (`ne_tree_risk.go`, ne-filter.md last section): a new reader of `ht`/`TH`
   takes them through `risk()`, a cache key over an expression uses `riskKey()`; the peer's totals are already without them.
   One tree's class = its own `h_risk` from the peer, never `sl90`; a cell's class is an estimate. National tree sums may exceed cell sums (border trees): never equate, never scale.
8. Change: `digest_ap` lives in `ne_cells/change.py` only (`pack.py` untouched); the chunk log
   stores rows with register bytes zero and never a K row; no delta reads `gk`/`n_parc`;
   `{kg}.chunks.zst` is append-only; public figures count `confirmed` only; lossy builds are
   not change (`neBestCoverage`, §coverage).
9. `data/ne_cells/` (`ne_index.db`, `.nex`, `.chunks.zst`, `.reports.jsonl`, `dict/`) is the only
   irreplaceable state of a deployment. Never rewrite `.nex` outside `neStore.convert`, never
   delete reports or chunks, never commit it (the shipped `dict/` is the exception).

Search text (`search_privacy.go`)
9a. What a reader types is not kept: a route that takes free text goes into `searchTextPath` — its log line and in-flight row
    are the path only (`searchLogURL`), its answers `no-store`, its parameters accepted as a POST body; never `log` a `q`
    (nor an `err` that wraps a URL). `TestSearchTextNotLogged` greps the run's log. Keep `/datenschutz` §2.1 in step.

Cross-cutting
10. Every process-wide cache needs a bound AND a size line on `$UMFELD_PRIVATE_PREFIX/api/v1/debug/inflight`
    (`docs/memory-contract.md`). Expensive stats use `StatsMemo` (stale-while-revalidate).
11. No per-row SQL in a loop — batch. No `LIKE '%x%'` on `kg` columns — `ResolveKGCodes` →
    `kg_code IN (…)`. KG lookups by bbox go through the in-memory KG bbox index.
12. `writeJSON`/`apiResponse`/`jsonEnc` (compact unless `?pretty=1`), `coord` (7 decimals), never
    set `Content-Encoding` in a handler (global gzip; the two bodies that exist compressed — `/kgs`, `/names/export` — excepted); live-value endpoints go in `cacheablePath`'s
    exclusion list (`docs/payload-caching-contract.md`).
13. KG codes are 5 digits, zero-padded, everywhere; a new KG-code param → `kgCodeParams`
    (`kg_code.go`). `plz`, `gemeinde`, `district` are NOT padded.
14. Licensing for BEV-derived data (NE, peers): the only legal source is
    `kataster.bev.gv.at/at.gv.bev.kataster/tiles/{kataster|symbole}/{z}/{x}/{y}.pbf` (CC BY 4.0
    VTC; parcels z15, footprints/landuse z16). The Katasterservice search/info JSON API is NOT
    CC BY — never ingest from it, tell peers the same. `BEVNotice()` carries the year.
15. Every request to the subsidy peer carries `User-Agent: umfeld-at/<component> (+<public URL>)` and
    `X-Peer-Token: $UMFELD_PEER_SUB_TOKEN`, and must come back with `X-RateLimit-Tier: peer`
    (`friendly` without a token; else we are throttled as anonymous). In Go
    this is automatic — `peer_http.go` wraps `http.DefaultTransport` (UA, 429 → Retry-After +
    backoff, tier check on `debug/inflight` → `peer_http`); never give a client its own
    `Transport` without wrapping it. Ad-hoc `curl`/python probes must pass the same UA by hand
    (`curl -A 'umfeld-at/probe (+$UMFELD_PUBLIC_URL)' -H "X-Peer-Token: $UMFELD_PEER_SUB_TOKEN"`) — library defaults (`Python-urllib`,
    `python-requests`) get rate-limited and show up in the peer's logs.
15a. Server-side calls to the observed-layer peer carry `X-Friend-Token: $UMFELD_PEER_OBS_FRIEND_TOKEN` (automatic in the same
    transport, https + the peer's host only; `debug/inflight` → `peer_http.obs_friend_sent`; must come back `X-Client-Tier: friend` → `obs_not_friend` stays 0 — the token is the only thing giving the tier, no address allow-list). Never to a browser, never in a URL or log.
16. Restarts (`docs/restart.md`): the listener comes from `startupListen` only; nothing slow and no
    network I/O before `startupServe` — request-critical loads go in `startupParallel`, warmers
    and loops in `startBackground`; no on-disk start-up caches.

## Routing table — read before touching

| Topic | Read | Code |
|---|---|---|
| NE cells: product, container, triage, observers, coverage rule | `docs/ne-cells.md` (§triage first) | `ne_cells/`, `api_ne.go`, `api_ne_manifest.go`, `tests_py/` |
| NE reports `/contrib/api/v1/ne/{kg}/report` (baseline, `since_last`, lossy) | `docs/ne-cells.md` §triage, §observers, §coverage | `api_ne_reports.go`, `peer_ne_ready.go`, `data/ne_cells/{kg}.reports.jsonl` |
| NE change (`{kg}.chunks.zst`, `digest_ap`, confirmed/candidate, `chg` layer, `/ne/stats`, landing chart) | `docs/ne-change.md` | `ne_change.go`, `ne_change_declared.go`, `ne_change_passes.go`, `api_ne_change.go`, `api_ne_revisit.go`, `ne_cells/change.py` |
| Changed cells of the country, runs in or near an area (`/ne/changes`, `/ne/stats?adm=|sel=`), counts of `chg=` filters | `docs/ne-change.md` §6f | `ne_change_idx.go`, `api_ne_changes.go` |
| Land use change in an area, private tier + named readers on `/contrib` (`UMFELD_LANDUSE_READERS`), off unless configured (`/ne/ahead`) | file headers | `ne_landuse.go`, `ne_landuse_live.go` (what the sender does not push, asked for per request: `UMFELD_LANDUSE_LOOKUP`), `ne_landuse_place.go` (how long a plot stays in RAM), `ne_landuse_read.go` (was a place read twice), `api_ne_ahead.go` |
| Glyph find box (`/`: KGs · Gemeinde/Bezirk/Land · protected areas (WDPA) · Natura 2000 outlines · BEV addresses · toponyms; adding an outline collection) | `docs/glyph-find-contract.md` | `ne_glyph_admin.go` (+ `ne_glyph_admin_find.go`: `glyph/admin?q=` name → code for clients without the box), `ne_glyph_pa.go` + `scripts/ne_glyph_pa_build.py` (protected areas, WDPA: parks merged across Länder, zones/Land parts as chips), `addresses.go`, `scripts/ne_glyph_admin_build.py`, find block in `ne_glyph.go` |
| Landing glyph (dots, hex faces, full-res tiles, views, trees, relief, subsidy, share links) · **soak test** · **phone load triage** (`?trace` recorder, emulated screencast, before-deploy `node --check`) | `docs/ne-glyph.md` (code map; §soak = one-line browser check of every state; §Paint budget + §Phone load triage) · `docs/ne-change.md` §6a–6c | `ne_glyph.go`, `ne_glyph_tile.go`, `ne_glyph_dif.go`, `ne_glyph_sub.go`, `ne_glyph_subpoly.go`, `ne_glyph_roads.go`, `ne_glyph_treerep.go` (+ `ne_glyph_treemerged.go`: merged tops `kd 5`, objections, notes, forced tile revalidation — §Tree card; relay `api_tree_report.go`: tree species/measure/add reports to the observed-layer peer, row *TREE REPORTS*), `ne_glyph_soak.js`, `ne_where.go` (+ `ne_glyph_where.go`: the `?dbg` panel = `/api/v1/ne/where` text) |
| **Soak fails by the dozen / page gets no frames** (compositor stall: probe with frame meter, `KX=` bisect, `TRACE=` + `--trace` reader, soak step `jump`; never rerun the whole soak to test a guess) | `docs/ne-glyph.md` §No frames | `scripts/glyph_soak_probe.js`, `ne_glyph_soak.js` (`jump`, `framesGuard`), `ne_glyph.go` (`vbJump`, `svg.jmp`) |
| **Tile queue** (a view larger than the render slots: reader's bounded share of the queue → `429 X-NE-Busy`, the page's `hiGo` lists, never-asked tiles, revive of tiles out of tries, `neGlyph.queue()`) | `docs/ne-glyph.md` §Tile queue | `ne_glyph_queue.go`, `ne_glyph.go` (`hiGo`, `hgPump`, `hgCur`, `hiGaveUp`), `ne_glyph_queue_test.go`, `testdata/ne_tile_queue_harness.js` |
| **Glyph on a weak signal** (request deadlines + breaker in the page's one `fetch`, tree outbox `neg-ob` → relay `X-Idem` exactly-once, probe) | `docs/ne-glyph.md` §Weak signal | `ne_glyph.go` (`netGo`), `ne_glyph_outbox.go`, `api_tree_report_idem.go`, `scripts/glyph_net_probe.js` |
| **Long counts** (a Bezirk-sized selection × filter: `/ne/glyph/area` answers `{pending, job{stage,done,total,eta_s,retry_ms}}`, the page shows the estimate in place, keeps a watch list at the head of the recent list ↺ and updates by itself; cell-exact pass for units ≤ 2600 bins = one at a time, one per identity, one unit of the export budget, ledger kind `area`; with a key: common matches + giants ≤ 8000 bins / 3200 KGs (a Land) in their own lane, membership through a window of views; slow results 24 h in `data/ne_stats/`, disk sweeps) | `docs/ne-glyph.md` §Long counts | `ne_area_job.go` (`neProg`, `neAreaFlight`, `neHugeAdmit`, `neStatsDiskSweep`), `ne_stats_kgwin.go` (giant membership), `api_ne_stats_unit.go` (`neStatsExactWant`, `neStatsKGSetHeld`, `handleNEGlyphArea`), `ne_glyph_job.go` (`jbSee`, `jbHTML`, watch list, `jbKey` → key line of the export menu), debug/inflight `ne_area_jobs` |
| **Take-along / offline area** (`;offline[=WxH]`: export ▾ → *⛶ area…* → frame + veil chooser → an in-memory pack the page's one `fetch` reads; this tab only, not a PWA; announced to the export gate, ledger kind `offline`) | `docs/ne-glyph.md` §Take-along | `ne_glyph_offline.go` (`ofPlan`, `ofTake`/`ofBack`, `ofPick`, `ofEst` pure → `TestGlyphOffline`; `handleNEGlyphOffline`), hooks in `ne_glyph.go` (`fetch`, `applyHash`, `curHash`), `ne_glyph_export.go` (`ofRow`), soak step `pack` |
| **Glyph field diagnostics** — a freeze / flash / dead tap on a device we cannot hold: digest `scripts/glyph_trace.sh`, self-driving run link `/?run=touch&r=N`, real-touch probe `scripts/glyph_touch_probe.js`, switch registry `?kx=` / `?deep`. Digest first, run second, code last | `docs/ne-glyph.md` §Field diagnostics | `ne_glyph_diag.go`, `ne_glyph_kx.js`, `ne_glyph_trace.js`, `ne_glyph_deep.js`, `ne_glyph_diag_test.go`, `api_feedback.go` (`?trace=1` budget) |
| **Selection outline** (the line round a selection and the veil cut to it: smoothed far out, exact cells close in) · hover card of a cell | `docs/ne-glyph.md` "The selection's line", "Hover card" | `ne_glyph_outline.go`, `ne_veil_weights.go`, `ne_glyph.go` (`veilSync`, `hiPeekHTML`) |
| **Glyph filter** (chips over cells at every zoom: LOD 0/1 cell-exact from `fidx` bins per 0.025°, farther out from the national 1-in-49 sample `data/ne_mvt/samp.bin` (mmap, §8: `fnat`, `/ne/filter?adm=`, stats units > 48 bins, `/filter/fields` histograms); `;f=` grammar = `/api/v1/ne/filter`, Worker veil, JS/Go parity test) | `docs/ne-filter.md` (status + design, §8 sample), `docs/ne-glyph.md` row *FILTER* | `ne_filter_expr.go`, `ne_glyph_fidx.go`, `ne_glyph_filt.go`, `ne_glyph_filter.js`, `api_ne_filter.go`, `ne_glyph_fnat.go`, `ne_mvt_samp.go`, `ne_dist_raster.go`, `ne_filter_test.go`, `ne_mvt_samp_test.go`, `testdata/ne_filter_harness.js` |
| **Ground columns** (`bench` `ditch` `hollow` `micro`: filter fields laid over bins and sample, on by themselves once the observed-layer peer lists them; why one is off: `debug/inflight` → `ne_ground`) | `docs/ne-filter.md` §10 | `ne_ground.go`, `ne_ground_test.go` |
| **Unit stats / export** (`/api/v1/ne/stats/unit?kg=|h3=|bbox=|adm=|pt=|share=&f=`, `stats-envelope/1`, observed + subsidy peers federated, flat/csv for sheets, the glyph's link ▾ menu) · **export gate** (enforced; `EXPORT_GATE_ENFORCE=0` = count only; `EXPORT_KEYS` tiers; never in public docs) | `docs/stats-envelope.md` (public, served at `/api/v1/docs/stats-envelope.md`), `docs/ne-glyph.md` row *EXPORT* | `api_ne_stats_unit.go`, `export_gate.go`, `ne_glyph_export.go`, `api_ne_stats_unit_test.go` |
| **Demo limit / free key** (429 note on the page, key line of the link ▾ menu, `POST /api/v1/key`, HTML 429 page, keyed public-gate bucket; nothing stored) | `docs/accounts.md` §Free keys | `free_key.go`, `free_key_test.go`, `ne_glyph_export.go` (`limHit`, `limNote`, `xFree`, `xKy`), `public_gate.go` (`publicGateIdentity`, `publicGateMint`) |
| **Link tokens** (`lt=`: what links, sheets, tile URLs and projects carry instead of a key; kinds q/p/d, scope, expiry, `POST /api/v1/token`, 303 for `?key=` in a browser, `void-links`, what counts, fan-out) | `docs/accounts.md` §Link tokens, §What counts | `export_link.go`, `export_link_test.go`, `export_gate.go`, `ne_glyph_export.go` (`xTok`, `xK`), `scripts/acct` (`void-links`) |
| **Accounts** (issued export / mail keys → one account id; member keys + activation link `/#key=`; pseudonym `X-Reporter-Account` on relayed tree reports; day ledger `data/accounts/usage.json`; billing run `$P/api/v1/accounts[/{id}]`; never in public docs; keep Datenschutz in step) | `docs/accounts.md` (**use `scripts/acct`**: new · links · statement · csv · rotate · revoke · close · doctor; keys at rest are hashes; `noacct` = shared demo key) | `scripts/acct`, `tests_py/test_acct_cli.py`, `accounts.go`, `accounts_test.go`, `export_gate.go`, `api_tree_report.go` (`treeReportDo`), `ne_glyph_outbox.go` (`obHdr`) |
| **QGIS cell layer** (MVT `/api/v1/ne/mvt/{z}/{x}/{y}.pbf` + `mvt.json` + `mvt/status`, PMTiles `/ne/pmtiles?bbox=`, also under `/contrib` and the private prefix; res 7→9 from the national table `ne_mvt_nat.go` (data/ne_mvt/nat.bin, 62 MB RAM, ~4 min build, ≥ 6 h apart), res 10→12 from fidx bins; tile LRU, bin build queue, archive job worker; gate `NE_MVT_ACCESS` per name bbox + tiles/km² per day, counted until `NE_MVT_GATE_ENFORCE=1`; gates never in public docs) | `docs/qgis-layer.md` (public, `/api/v1/docs/qgis-layer.md`) | `ne_mvt.go`, `ne_mvt_nat.go`, `ne_mvt_nat_trees.go` + `ne_tree_bands.go` (ONE tree figure set in every export — tiles at every zoom, cells.geojson, unit stats, the project's legend: `tn tn_ha ht ht_mean tn_<band>` / `trees.* trees_height_n.*`; z 9–11 from the observed-layer peer's stand index `/trees/hexes?res=9&format=bin` (exact), unit stats take the peer's own `/stats/unit` tree figures where it answers for the same cells (`neStatsPeerTrees`), the rest from the bins' apex lists), `ne_mvt_enc.go`, `ne_mvt_gate.go`, `ne_mvt_jobs.go`, `ne_pmtiles.go`, `ne_mvt_qgs.go` (.qgs/.qml/zip bundle), `ne_mvt_ogc.go` (trees by extent: OGC API Features `mvt/ogc`, the project's *Trees as points (current view)* — QGIS reads it by the canvas, so an export is what is in view), `ne_mvt_layers.go` (companions relayed + gated: `mvt/relief`, `mvt/trees`, `trees.geojson`, `mvt/pic/…` = the app's own renderers; a project never points at a peer), `ne_mvt_test.go` |
| **Names for other services** (a sister service's search box that sends us no text: `/api/v1/names/export` = every name as gzip NDJSON `names-export/1`, ETag = source identity → 304 without a build, ≤ 3 kinds sets held; `/addresses/street/{id}` numbers by street code; `/find` = the four search routes merged, GET or POST; outlines `&format=geojson` with `properties.license`) | header comments of the files; public long form in `reference.txt` §Names as one file | `names_export.go`, `addresses_street.go`, `api_find.go`, `search_privacy.go`, `ne_glyph_outline_geojson.go`, `names_export_test.go` |
| **Outlines for other services** (`admin/outline?c=&format=geojson[&detail=full]`: source geometry from a locally built file read per request, `tolerance_m`/`detail` on both variants, ETag from file identity → 304 without a read, Wien 900/90001 = Land 9, `gs[]` Gemeinden of a site in the names export; PA/PG and KG = H3 cell unions in both variants) | header comment of the file; public long form in `reference.txt` §Outlines for other services | `ne_glyph_outline_full.go`, `ne_glyph_outline_geojson.go`, `scripts/ne_glyph_outline_full_build.py` (needs the Statistik Austria download, ~3 min) |
| **Temporary uploads** (paper clip in the find box: own outline as an `adm` kind `upload`, owner / handle / read / share codes, sealed store `data/uploads/`, link icon = share link) · **positions in the find box** (`/api/v1/coord`: degrees, map links, Plus codes, UTM/MGRS, Austrian grids; no keyed services) | `docs/uploads.md` | `ne_glyph_upload.go`, `geo_upload.go`, `geo_upload_crs.go`, `geo_upload_poly.go`, `ne_glyph_upfind.go`, `coord_parse.go`, `ne_glyph_upload_test.go`, `geo_upload_test.go`, `coord_parse_test.go` |
| **Trees by email** (mailbox loop: `subscribe <key>` binds an address hash, KML/KMZ/CSV edits → tree reports through the relay, receipts in-thread; `TREE_MAIL_KEYS`, keys never in public docs; stores address hashes + day counters only) | `docs/tree-mail.md` (ops, keys, triage), `docs/qgis-layer.md` §Trees by email (public) | `tree_mail.go`, `tree_mail_parse.go`, `tree_mail_test.go`, `testdata/tree_mail/`, `api_tree_report.go` (`treeReportDo`, `treeReportWait`) |
| **Tree position frames** (peer shifts a KG's tree positions: `frame` on every report, exports and caches carry it, silent in the UI) | `docs/ne-glyph.md` §Position frames, `docs/tree-mail.md` §Position frames | `tree_frames.go`, `ne_glyph_treemerged.go`, `tree_mail.go` (`tmFrames`), `ne_mvt_ogc.go` (`neOGCPiece`) |
| **Tree in sight / tree finder** (`;sight`: pinned position + compass + height colours → the tree the phone points at is ringed and named in the card's trees line; movement analysis, look-ahead follow, apex prefetch, one-tap link; **guide** `;to=`: tap another ring / tallest in range → dotted way + the same line leads there) | `docs/ne-glyph.md` §Tree in sight | `ne_glyph_sight.go` (`sgMotion`/`sgHeading`/`sgChoose`/`sgGuide`/`sgTallest` pure, `TestGlyphSight`), hooks in `ne_glyph.go` (`lcFix`, `lcSync`, `lcPin`, `lcLead`, `treeBlock`) |
| **Tree heights in colour** (`;trees=h`: a look of the trees panel; crown rings and stand hexagons in a height ramp, core = lower storey, light/dark ramps, ground veil under roads; `.qgs` + `ht_p90`/`ht_p25`) | `docs/ne-glyph.md` §Tree heights in colour | `ne_glyph_th.go`, `ne_glyph_tro.go`, `ne_tree_stands.go` (`neStandsQ`, NTH3), `ne_mvt_qgs.go` (`neQGSTreeClasses`) |
| **Height mosaic** (`;trees=m`, filter `mix`/`mos`/`sth`: neighbours alike or mixed against the usual value; hold the trees icon longer / alt-click / `m`; never call it age or quality) | `docs/ne-height-mosaic.md` | `ne_tree_mosaic*.go`, `ne_glyph_hm.go` |
| **Where the matches are** (`;spots`: spike map of a finished selection × filter count — H3 places res 5…10 by zoom, spike height = cells, steps away where the cell-exact veil shows cells; switch in the result block's trees line; `/api/v1/ne/glyph/spots` reads the count's id list, never counts) · **place names** (`;names`: second tap on the roads button → signpost icon; Gemeinde/KG names + toponyms, inside the selection, only at the roads' zooms) · stands not hexagons, spike labels switch, pan margin `PAN_M` | `docs/ne-glyph.md` §Where the matches are | `ne_glyph_hot.go` (`neHotFold`; `hotPlan`/`hotH`/`tnPick` pure → `TestGlyphHot`), hooks in `ne_glyph.go` (`setVB`, `up`, `ivRes`, `applyHash`, `curHash`) |
| **The map below full resolution**: relief, photo, roads at every zoom · the fine sheet (res 8/9 after a rest) · the switch to cells once warm · `;spots=at` over all of Austria · tile seams (`tileBox`: every see-through tile layer uses it) | `docs/ne-glyph.md` §The ground far out, §The fine sheet, §Tile seams | `ne_glyph_far.go`, `ne_glyph_fine.go`, `ne_glyph_hot_at.go` |
| **Spikes + place names as export layers** (`mvt/spots.geojson`, `mvt/spots/{z}/{x}/{y}.pbf`, `mvt/places.geojson`, `mvt/places/…pbf`; layers `spots`/`places` in every archive; project layers + generated QGIS styles) | `docs/qgis-layer.md` §Spikes and place names (public), `docs/ne-glyph.md` *Annotation layers* | `ne_mvt_marks.go`, `ne_mvt_qgs.go` (`neQGSMarks`), `scripts/ne_qgs_marks_styles.py` → `ne_mvt_qgs_marks.go`, `ne_mvt_marks_test.go` |
| **Trees far out** (trees toggle at every zoom: stand sheet res 7/8/9 from the observed-layer peer's stand index, corner count, card sparkline per KG/area, landing-page sentence; `/api/v1/ne/glyph/trees[?res=&bbox=|?u=]`) | `docs/ne-glyph.md` §Trees far out | `ne_tree_stands.go`, `ne_glyph_tro.go`, `api_docs_public.go` (`publicTreesSentence`) |
| **Height change is measured only where re-flown** (`dh`/`dtm` gate: diff kinds, filter fields nodata, card) | `docs/ne-change.md` §6d *Re-flown gate* | `ne_als_gate.go`, `ne_glyph_dif.go` (`neDifKind`), `ne_glyph_fidx.go`, `ne_mvt_samp.go` |
| INVEKOS subsidy layer (subsidy-peer H3 + IVP1 outline contracts, `v=sub|subc` tiles, `/ne/glyph/sub`) | `docs/invekos-subsidy-layer.md` | `ne_glyph_sub.go`, `ne_glyph_subpoly.go` |
| NE public read API (H3-keyed, tokenless, `.nex`, word ban, K bucketing) | `docs/ne-public-api.md` | `ne_store.go`, `ne_h3.go`, `api_ne_public.go`, `api_ne_vocab.go`, `api_docs_public_ne.go` |
| **"How the data was made"** (method note per layer: one text, collapsed on `/` and §9 of `llm.txt`; change the sentence when a threshold, cadence or sample rate changes) | header comment of the file | `api_docs_method.go` |
| Tiers, tokens, peers, `/api/v1/context`, public docs (`llm.txt` guide, `reference.txt` long form) | `docs/api-tiers.md` | `api_tiers.go`, `peers.go`, `api_context.go`, `api_docs_llm.go`, `api_docs_public.go` |
| **Public fair-use gate** (per client address: requests, wire bytes, handler time, in-flight; global daily valve; `PUBLIC_GATE_*` env; 429 + Retry-After; `POST /api/v1/key` always passes; refusals = one journal line per 10 s, `🚧 public gate`) | `docs/api-tiers.md` §Public fair-use gate | `public_gate.go`, `egress_stats.go` |
| Impressum / Datenschutz / Lizenzen (`/impressum`, `/datenschutz`, `/lizenzen`) — keep in step with what the service really logs/stores | header comment of the file | `api_legal_pages.go`, `LICENSE` |
| KG universe `/api/v1/kgs` | `docs/api-tiers.md` (last section) | `kg_universe.go`, `kg_universe_bbox.go`, `kg_bbox_index.go` |
| Licensing, attribution, client caching | `docs/payload-caching-contract.md` | `api_license.go`, `api_cache_policy.go`, `clients/` |
| bevdirect / vtcseamless (external) | `clients/bevdirect/README.md`, `clients/vtcseamless-py/README.md` | — |
| Caches, LRUs, memos | `docs/memory-contract.md` | `stats_memo.go` |
| OSM lines/points/areas, geocoding | `docs/osm-proximity.md` | `osm_proximity.go`, `osm_remote_grid.go` (250 m remoteness grid for the roads ink), `osm_areas.go`, `api_osm_proximity.go`, `api_osm_geocode.go` |
| Toponyms (DLM-Namen; `/toponyms/view?bbox=` = the names a map prints, used by the glyph's `;names`) | `docs/toponyms.md` | `toponyms.go`, `api_toponyms.go`, `api_toponyms_view.go`, `mgi_transform.go` |
| **Notes on places** (`/api/v1/notes`: a text on a toponym or any coordinate, published only after `scripts/notes approve`; corrections = versions of one number, old texts operator-only; receipts, keys, privacy; **sources**: `[key page]` behind a sentence, the source line, the source list `scripts/notes sources`; dots, card and *add a note* in the glyph) | `docs/place-notes.md` | `place_notes.go`, `place_extras.go` (names, languages, quotes, topics, accuracy, dry run, merge), `place_sources.go`, `place_source_revs.go` (corrections of a source: rev, versions, review), `ne_glyph_place.go`, `scripts/notes`, `place_extras_test.go`, `place_sources_test.go`, `place_notes_test.go`, `ne_glyph_place_test.go` |
| **Among Giants** (ranks roadless mixed tall forests from public answers only; the script and the method are here, a RESULT never is: no list, no named forest) | `docs/among-giants.md` | `scripts/among_giants.py` |
| Natura 2000 sites | `docs/natura2000.md` | `natura2000.go` |
| Land prices (Gemeinde/Bezirk/Bundesland, predict from caller features) | `docs/land-prices.md` | `land_prices.go`, `land_prices_aggregate.go` |
| RIS law refs per KG code | `docs/legal-ris.md` | `api_legal_refs.go` |
| **Opacity panels** (every map layer: looks, slider, auto; one auto table for page, link and `.qgs`; one gesture engine) | `docs/ne-glyph.md` §Opacity panels | `ne_glyph_op.go`, `ne_glyph_op_test.go` |
| **Draft page** (first minute after a restart: `/` at once from memory, digest history + change swapped in place by `/ne/glyph?part=late`; nothing on the page may wait for the reports walk) | `docs/ne-glyph.md` §Draft page | `ne_glyph_draft.go`, `ne_glyph_draft_test.go` |
| **Restart / deploy** (socket unit, drain, readiness, watchdog, start-up budget, rollback) | `docs/restart.md` | `startup.go`, `main.go`, `umfeld-at.service`, `umfeld-at.socket`, `scripts/deploy.sh` |
| **Idle budget** (background loops, what each may cost when nothing changed, CPU-bump triage) | `docs/idle.md` | `ne_obs_complete.go`, `api_ne_reports.go` (`neScanReportFiles`), `api_docs_public_ne.go` (`neCoverageKeepFresh`), `ne_mvt_nat.go`, `kg_universe.go` |
| KG code padding | `docs/kg-codes.md` | `kg_code.go` |
| Latency / payload rules | `docs/latency-contract.md`, `docs/payload-caching-contract.md` | `api.go`, `api_compress.go`, `debug_pprof.go` |

## Quick reference

```
GET  /api/v1/context?lon=&lat=                                   public overlay bundle for a point
GET  /api/v1/ne/…                                                public NE (docs: /api/v1/docs/ne.md, ne-change.md)
GET  /api/v1/ne/stats/unit?kg=|h3=|adm=|share=#…&format=csv      one row per unit + peers (docs/stats-envelope.md)
GET  /api/v1/ne/where?share=<glyph hash>|pt=lon,lat&format=txt      the ?dbg WHERE panel as text: cell, obs row, fidx values, filter verdicts, peer URLs (ne_where.go)
GET  /api/v1/ne/mvt/{z}/{x}/{y}.pbf · /ne/pmtiles?bbox=           cells for QGIS, live tiles / offline archive (docs/qgis-layer.md)
POST /contrib/api/v1/ne/{kg}/report                              peer NE report (contributor or private token)
GET  /contrib/api/v1/ne/revisit?observer=&limit=                 revisit hints for peers: pending, stale, no_log, obs_on_index (ne-change.md §5b)
GET  /contrib/api/v1/ne/{kg}/declared                            the declared VIEW cell set (log → bev → lu) peers build bare NEO1 on (ne-change.md §4b)
GET  $P/api/v1/ne/manifest | $P/api/v1/ne/reports | $P/api/v1/ne/stats?kg=   private NE ops ($P = UMFELD_PRIVATE_PREFIX)
scripts/acct list | new <id> | links <id> N | statement <id> --month last | csv | doctor      accounts of issued keys (docs/accounts.md)
GET  $P/api/v1/debug/inflight                                    in-flight, pool, cache sizes
GET  /api/v1/osm/geometry?bbox=w,s,e,n&cat=road,rail,water,water_area      (private tier adds kg=)
GET  /api/v1/kgs · /api/v1/kgs/bbox_changes?min_delta= · /api/v1/lookup · /api/v1/search/municipalities?q= · /api/v1/search/protected_area
GET  /api/v1/names/export[?kinds=] · /api/v1/addresses/street/{id} · GET|POST /api/v1/find?q=      names as one file · numbers by street code · merged search
GET  /api/v1/toponyms/search?q= · /api/v1/toponyms/near · /api/v1/natura2000/point?lon=&lat=
GET|POST /api/v1/notes · POST /api/v1/notes/mine · GET /api/v1/notes/sources    notes on places; review: scripts/notes (list · approve · reject · edit · history · revert · merge · import · sources)
GET  /api/v1/land_prices/gemeinde/{code} · /api/v1/land_prices/point · /api/v1/legal/kg/{kg}
GET  /api/v1/license · /api/v1/cache/policy · /api/v1/feedback
POST /api/v1/key                                                 a free key (lifts the demo limits; nothing stored)
POST /api/v1/token   -H 'X-Export-Key: …' {"urls":[…]}           link tokens for URLs that are handed on (never the key in a URL)
curl 'localhost:8000/debug/pprof/goroutine?debug=2'              wedge triage
```

## Data facts

- KG universe: exactly 7 850 KGs (`kgUniverseContract`), the same set at every peer.
- IDs: KG `63349` (5 digits, padded). Parcel/footprint ids exist only inside peers' bevdirect
  output and NE reports, never in our DBs or responses.
- DBs (built locally, never committed): `data/search_index.db` (tables `kg plz_kg bundesland
  index_meta landuse_types kg_landuse fts_admin*` only; `schema/search_index.sql`),
  `data/osm_proximity.db` (lines/points/areas + rtrees), `data/toponyms.db`, `data/addresses.db`,
  `data/feedback.db`, `data/place_notes.db` (notes on places — keep, not rebuildable), `data/uploads/` (temporary user outlines, sealed per code, 30 days — never commit, never read by hand), `data/tree_mail/` (address hashes of mail subscribers, 0600 — keep), `data/accounts/` (day ledger of issued keys, billing state — keep), `data/ne_cells/` (the product), `data/ne_fidx/` (filter index cache,
  ≤ 8 GB and 14 days untouched, rebuildable — delete freely), `data/ne_stats/` (finished slow counts, 24 h, ≤ 600 files / 256 MB, delete freely), `data/ne_tiles/` (rendered glyph tiles behind the
  RAM LRU, ≤ 4 GB / 400 k files, `NE_TILE_DISK_MB`, delete freely; `ne_glyph_tile_disk.go`), `data/osm_remote_grid.bin` (3 MB, rebuilt in a second),
  `data/ne_glyph_outline_full.{bin,json.gz}` (full-resolution outlines + Gemeinden per site, 40 MB, rebuilt by `scripts/ne_glyph_outline_full_build.py`; absent → `detail=full` is 404 and the names export has no `gs`),
  `data/ne_mvt/nat.bin`, `data/ne_mvt/nat_trees.bin` (peer's trees per hexagon, refetched when missing).
- Shipped static data: `natura2000_at.geojson.gz`, `protected_areas_h3mask.geojson`, `gemeinden_v2.geojson.gz`,
  `statistik_austria*`, `edm_*.json`, `gadm41_AUT_3.json` (CC BY-SA 2.0 — the Austria exception on gadm.org/license.html; share-alike, not MIT; that page line is the only basis — if it goes, retire `/search/gadm` and purge the file), `kg_universe.json.gz`, `kg_universe_bbox_diff.json.gz`,
  `kg_to_gemeinde.json`, `kg_meta_dump.sql.gz`, `bev_vgd_admin.json.gz`, `legal_parcel_refs.csv`,
  `ne_glyph_admin.json.gz`, `ne_glyph_austria_r7.json`, `ne_cells/dict/lu-1.zd`.

## File map

| Concern | Files |
|---|---|
| Server / routing / tiers | `main.go`, `startup.go`, `api.go`, `api_compress.go`, `api_tiers.go`, `peers.go`, `kg_code.go`, `debug_pprof.go`, `egress_stats.go`, `rate_limiter.go`, `sqlite_driver.go`, `search_index.go` |
| NE | `ne_cells/`, `api_ne*.go`, `ne_store.go`, `ne_h3.go`, `ne_change*.go`, `ne_glyph*.go`, `ne_filter_expr.go`, `ne_mvt*.go`, `ne_pmtiles.go`, `peer_ne_ready.go`, `stats_memo.go`, `tests_py/`, `scripts/ne_cells_sync_check.sh`, `scripts/ne_diff_declared_vs_observed.py` |
| Public overlays | `api_context.go`, `osm_proximity.go`, `osm_areas.go`, `osm_remote_grid.go`, `api_osm_*.go`, `toponyms.go`, `api_toponyms.go`, `place_notes.go`, `addresses.go`, `coord_parse.go`, `geo_upload*.go`, `mgi_transform.go`, `natura2000.go`, `land_prices*.go`, `api_legal_refs.go`, `kg_universe*.go`, `kg_bbox_index.go`, `api_search_municipalities.go`, `api_spatial_kgs.go`, `api_edm_lookup.go` |
| Docs / meta | `api_docs_public*.go`, `api_license.go`, `api_cache_policy.go`, `api_feedback.go`, `api_legal_pages.go`, `export_gate.go` |
| Ops | `umfeld-at.service`, `umfeld-at.socket`, `scripts/deploy.sh`, `scripts/install.sh`, `scripts/parse_statistik_austria.py`, `scripts/ne_glyph_*.py` |

## Git policy

**Commit:** Go source, scripts, `docs/`, `data/*.json`, `data/*.geojson[.gz]`, `schema/`.
**Never commit:** `data/ne_cells/` (except `dict/`), `data/*.db*`, `data/bev_namen/`, binaries,
tokens or env files, anything > 100 MB.
