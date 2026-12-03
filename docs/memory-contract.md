# Memory Contract — no unbounded per-KG state (read before caching anything)

**The rule this came from.** An earlier version kept an unbounded `sync.Map` of
decoded per-KG documents (~35 MB each); a client walking KGs pinned one per
request until the heap passed `GOMEMLIMIT` into swap and a flat-traffic box
spent a day at 96 % disk busy serving 10 ms requests in 300–886 s. `GOMEMLIMIT`
is a *soft* limit and cannot free live data — only a bound on the cache can.
The fix was a 4-entry LRU with the same API; the lesson is general.

**Safety net** (`umfeld-at.service`): `MemoryMax=5G`, `MemorySwapMax=256M`,
`OOMPolicy=kill`, `Restart=always`, `GOMEMLIMIT=3GiB`. A leak costs a ~15 s
restart, not a day of swap thrash.

Rules:
1. **Every process-wide cache keyed by KG, cell, bin or tile needs a bound**
   (entries or bytes) and a size line on
   `$UMFELD_PRIVATE_PREFIX/api/v1/debug/inflight` (`debug_pprof.go`). There are
   7 850 KGs and millions of cells; "one entry per KG" is a leak with a delay.
   Current lines: `kg_universe`, `kg_bbox_diff`, `ne_manifest`, `ne_store`,
   `ne_change`, `ne_declared_view`, `ne_store.ne_view_lru` (128 MB: declared views per KG, apart from the 64 MB chunk LRU), `ne_reports`, `ne_revisit`, `ne_glyph`,
   `ne_glyph_admin`, `ne_glyph_tiles` (64 MB RAM + `disk`: 4 GB / 400 k files), `ne_glyph_sub`, `ne_glyph_dif`, `ne_als_gate` (re-flown res-10 cells, one snapshot ≈ 14 MB),
   `ne_passes`, `ne_fidx` (48 MB RAM + 2 GB disk; `eff`: one ~150 B entry per peer bin, ≤ 60 000), `ne_stats` (16 MB; unit
   envelopes + peer answers, 10 min; large units' cell-exact envelopes 2 h, computed by ONE background worker, queue ≤ 8 — `exact_waiting/_done/_refused`), `ne_mvt`, `ne_mvt_nat_trees` (trees per res 7–9 hexagon: one file mapped read-only, ≈ 60 MB of page cache, no heap; the previous mapping is released 2 min after a swap), `ne_mvt_gate`, `export_gate`, `public_gate` (≤ 20 000 client identities × ~100 B, swept every 5 min)
   (≤ 2 000 identities, idle swept), `osm_remote_grid`.
2. **Don't trust the CPU graph; read the memory numbers.** `sys ≫ user` with
   high iowait is memory pressure, not compute. Swap-used trend is the earliest
   signal; `RssAnon` in `/proc/<pid>/status` is the process-side number.
3. **Diff heap profiles, don't guess.** `curl localhost:8000/debug/pprof/heap
   -o h.pb.gz; go tool pprof -top -inuse_space ./umfeld-at h.pb.gz`, then
   `-peek='main.<Func>$'` to see who retains it. Reproduce with a replay before
   and after.
