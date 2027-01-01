// debug_pprof.go — runtime observability for the API process.
//
// The API wedged twice (Aug 2026) with every DB-touching endpoint hanging
// while static endpoints stayed at 120µs. That signature (HTTP loop healthy,
// DB handlers blocked) needs a goroutine dump to diagnose, so pprof and a
// cheap in-flight request tracker are always available.
package main

import (
	"encoding/json"
	"net/http"
	"net/http/pprof"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

type inflightEntry struct {
	Method string    `json:"method"`
	URL    string    `json:"url"`
	Start  time.Time `json:"start"`
}

var (
	inflightMu  sync.Mutex
	inflight    = map[uint64]*inflightEntry{}
	inflightSeq uint64
)

// TrackRequest registers a request as in-flight; the returned func clears it.
func TrackRequest(method, url string) func() {
	id := atomic.AddUint64(&inflightSeq, 1)
	e := &inflightEntry{Method: method, URL: url, Start: time.Now()}
	inflightMu.Lock()
	inflight[id] = e
	inflightMu.Unlock()
	return func() {
		inflightMu.Lock()
		delete(inflight, id)
		inflightMu.Unlock()
	}
}

// RegisterDebugAPI mounts pprof + /api/v1/debug/inflight.
func RegisterDebugAPI(mux *http.ServeMux) {
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)

	mux.HandleFunc("/api/v1/debug/egress", egressStatsHandler)
	mux.HandleFunc("/api/v1/debug/inflight", func(w http.ResponseWriter, r *http.Request) {
		type row struct {
			Method  string  `json:"method"`
			URL     string  `json:"url"`
			AgeSecs float64 `json:"age_secs"`
		}
		inflightMu.Lock()
		rows := make([]row, 0, len(inflight))
		for _, e := range inflight {
			rows = append(rows, row{e.Method, e.URL, time.Since(e.Start).Seconds()})
		}
		inflightMu.Unlock()
		sort.Slice(rows, func(i, j int) bool { return rows[i].AgeSecs > rows[j].AgeSecs })

		out := map[string]interface{}{
			"inflight_count":        len(rows),
			"requests":              rows,
			"goroutines":            runtime.NumGoroutine(),
			"kg_universe":           KGUniverseStats(),     // kg_universe.go: /api/v1/kgs body + gzip bytes, peer agreement
			"kg_bbox_diff":          KGBBoxDiffStats(),     // kg_universe_bbox.go: /api/v1/kgs/bbox_changes rows (≤ 7 850)
			"ne_manifest":           neManifestStats(),     // api_ne_manifest.go: header cache, build queue
			"ne_store":              NEStoreStats(),        // ne_store.go: .nex index, K rows, chunk/whole LRUs
			"ne_change":             NEChangeStats(),       // ne_change.go: parsed chunk-version logs LRU + pending wants
			"ne_change_table":       NEChgIdxStats(),       // ne_change_idx.go: changed cells of the country + runs (≤ 1.5 M cells, ~72 B each)
			"ne_declared_view":      NEDeclStateStats(),    // ne_change_declared.go: per-KG state of the declared view on the chunk log
			"ne_reports":            neReportStats(),       // api_ne_reports.go: observer epoch reports
			"ne_revisit":            NERevisitStats(),      // api_ne_revisit.go: revisit-hint memo (≤ 1000 rows per list, 10 min)
			"ne_obs_complete":       NEObsCompleteStats(),  // ne_obs_complete.go: observed vs declared view per KG (one row per KG with obs, ~7.6 k × ~100 B)
			"ne_glyph":              NEGlyphStats(),        // ne_glyph.go: landing-page glyph SVG + tooltip JSON (1 slot)
			"ne_glyph_upload":       neUpStats(),           // ne_glyph_upload.go: decoded uploads (LRU 64) + the sealed store on disk (bounded, 30 days)
			"ne_glyph_outline_full": NEOutlineFullStats(),  // ne_glyph_outline_full.go: index only, geometry read per request
			"ne_glyph_admin":        neGlyphAdminStats(),   // ne_glyph_admin.go: admin rings (once) + outline memo (bounded)
			"names_export":          NamesExportStats(),    // names_export.go: the gzipped names file per kinds set (≤ 3 sets, ~10 MB each)
			"addresses_index":       AddressesIndexStats(), // addresses_index.go: street keys + postings for /addresses/search (fixed: one entry per street)
			"osm_remote_grid":       RemoteGridStats(),     // osm_remote_grid.go: 250 m remoteness bytes for the roads ink (fixed, ~3 MB)
			"ne_warm":               NEWarmStats(),         // ne_glyph_warm.go: opened share links (≤ 150 × 2 × 500 URLs on disk) + replay state
			"ne_glyph_far":          neFarStats(),          // ne_glyph_far.go: the network drawing of the country
			"ne_glyph_tiles":        NEGlyphTileStats(),    // ne_glyph_tile.go: rendered res-12 PNG tiles (LRU, 24 MB)
			"ne_glyph_geom":         NEGlyphGeomStats(),    // ne_glyph_geom.go: per-tile cell list + centres (LRU 96 MB)
			"ne_passes":             nePassMemoSize(),      // ne_change_passes.go: per-KG pass tables (≤ 512) + national memo age
			"ne_glyph_sub":          NEGlyphSubStats(),     // ne_glyph_sub.go: INVEKOS H3 bins (LRU 8 MB) + .poly outline bins (LRU 24 MB), 24 h TTL
			"ne_fidx":               NEFidxStats(),         // ne_glyph_fidx.go: filter index bins (LRU 48 MB + disk 2 GB)
			"ne_area_jobs":          NEAreaJobStats(),      // ne_area_job.go: flights, huge passes, the held KG set, data/ne_stats
			"ne_stats":              NEStatsUnitStats(),    // api_ne_stats_unit.go: envelope + peer memo (LRU 16 MB, 10 min)
			"ne_mvt_nat_trees":      NENatTreesStats(),     // ne_mvt_nat_trees.go: trees per res 7–9 hexagon, one mapped file (~50 MB, no heap)
			"ne_height_mosaic":      NEHMStats(),           // ne_tree_mosaic.go: national tables (one mapped file, ~40 MB, no heap) + res-11 cells per 0.1° block (≤ 48 MB)
			"ne_tree_sheet":         NETrsStats(),          // ne_glyph_trs.go: wooded cells per 0.1° peer block for the v=tree&x= tiles (≤ 96 MB)
			"ne_tree_stands":        NEStandsStats(),       // ne_tree_stands.go: national tree table per res-7 cell (1 snapshot, ~250 KB)
			"tree_frames":           TreeFrameStats(),      // tree_frames.go: position frames of the tree layer
			"tree_report":           TreeReportStats(),     // api_tree_report.go: relay to the observed-layer peer
			"place_notes":           PlaceNotesStats(),     // place_notes.go: published notes in RAM (≤ 50 000), number waiting
			"tree_mail":             TreeMailStats(),       // tree_mail.go: mailbox loop — bound address hashes (≤ 5 per key), day counters, queue (≤ 100 mails)
			"peer_http":             PeerHTTPStats(),       // peer_http.go: subsidy-peer UA / 429 retries / X-RateLimit-Tier check
			"ne_area_ov":            NEAreaOvStats(),       // api_ne_glyph_area_ov.go: overlay sums of a selection (≤ 48 answers, 5 min)
			"ne_mvt_mask":           NEMVTMaskStats(),      // ne_mvt_mask.go: selection masks of the cell tiles (u=)
			"ne_mvt":                NEMVTStats(),          // ne_mvt.go: cell tiles LRU, ids LRU, build queue, archive jobs
			"ne_mvt_gate":           NEMVTGateStats(),      // ne_mvt_gate.go: per-name tiles/km² budgets
			"ne_tile_queue":         NETileQueueStats(),    // ne_glyph_queue.go: per-reader share of the render queue, bounced asks
			"public_gate":           PublicGateStats(),     // public_gate.go: per-client requests/bytes/compute budgets, top talkers
			"accounts":              AccountsStats(),       // accounts.go: day ledger (≤ 800 days × configured keys), peer counts memo (≤ 256, 1 h)
			"link_tokens":           LinkTokenStats(),      // export_link.go: what links and files carry instead of a key; fan-out per token (bounded)
			"free_keys":             FreeKeyStats(),        // free_key.go: minted / refused counters (nothing is stored)
			"export_gate":           ExportGateStats(),     // export_gate.go: identities, budgets, top callers
			"ne_tree_risk":          NERiskStats(),         // ne_tree_risk.go: the peer's height-risk rule (one snapshot)
			"ne_ground":             NEGndStats(),          // ne_ground.go: bench / ditch / hollow / micro — sample, blocks ≤ 48 MB, bins ≤ 24 MB
			"ne_als_gate":           NEAlsGateStats(),      // ne_als_gate.go: re-flown res-10 cells from the lidar peer (one snapshot)
			"ne_glyph_dif":          NEGlyphDifStats(),     // ne_glyph_dif.go: lidar epoch per KG from the lidar peer (one table, 24 h)
		}
		if s := neLUStats(); s != nil { // only while switched on (ne_landuse.go)
			out["ne_landuse"] = s
		}
		if globalSearchIndex != nil {
			s := globalSearchIndex.DB().Stats()
			out["db"] = map[string]interface{}{
				"open_connections":  s.OpenConnections,
				"in_use":            s.InUse,
				"idle":              s.Idle,
				"max_open":          s.MaxOpenConnections,
				"wait_count":        s.WaitCount,
				"wait_duration_sec": s.WaitDuration.Seconds(),
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(out)
	})
}
