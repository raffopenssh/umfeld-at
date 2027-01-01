// main.go — Austrian Cadastre Processing & API Server
//
// Processes all ~8,000 Katastralgemeinden (cadastral municipalities) from
// BEV vector tiles and serves them via a comprehensive search/query API.
//
// Modes:
//
//	server (default)  — start HTTP API on :8000 (PORT); import flags below run once and exit.
package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"time"
)

func main() {
	// Parse flags
	addressesImport := flag.String("addresses-import", "", "Build data/addresses.db from an unzipped BEV Adressregister directory (ADRESSE.csv, STRASSE.csv, GEMEINDE.csv, ORTSCHAFT.csv, Aktualitaetsstand.txt), then exit")
	toponymsImport := flag.Bool("toponyms-import", false, "Build data/toponyms.db from the BEV DLM-Namen GPKG (downloads it when missing), then exit. Live API reloads the file automatically")
	toponymsGPKG := flag.String("toponyms-gpkg", "", "Local DLM_7000_NAMEN_<YYYYMMDD>.gpkg to import (default data/bev_namen/DLM_7000_NAMEN_20250325.gpkg)")
	toponymsURL := flag.String("toponyms-url", "", "Download URL for the DLM-Namen GPKG when the local file is missing (default: the 2025-03-25 Stichtag)")
	osmImport := flag.Bool("osm-import", false, "Import roads/rail/transit/water/places from data/osm_geofabrik_data/austria.gpkg into data/osm_proximity.db, then exit")
	osmImportAreas := flag.Bool("osm-import-areas", false, "Import water polygons (gis_osm_water_a_free) into osm_areas as whole (Multi)Polygons, then exit (keeps lines/points)")
	kgUniverseBuild := flag.Bool("kg-universe-build", false, "Build data/kg_universe.json.gz (all KGs, universe_hash) from the kg table ∪ VGD envelopes (data/bev_vgd_admin.json.gz), update kg table bboxes, write data/kg_universe_bbox_diff.json.gz, verify the code set against the KG-universe peer, then exit (kg_universe.go, kg_universe_bbox.go)")
	neTrainDict := flag.String("ne-train-dict", "", "Train the NE zstd dictionary for a layer (lu|obs) from the local inputs/store into data/ne_cells/dict/{layer}-{ne-dict-n}.zd, then exit (ne_store.go)")
	neDictN := flag.Int("ne-dict-n", 1, "Dictionary number for -ne-train-dict")
	flag.Parse()

	// One-off passes (separate process; the live API is unaffected).
	if *neTrainDict != "" {
		neStore.load()
		if err := NETrainDict(*neTrainDict, *neDictN, 60); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *kgUniverseBuild {
		if err := InitSearchIndex(); err != nil {
			log.Fatalf("Search index init failed: %v", err)
		}
		os.Exit(RunKGUniverseBuild())
	}

	// BEV DLM-Namen toponym import (separate process; live API reloads the
	// swapped DB within toponymsReloadInterval). Needs the KG register.
	if *addressesImport != "" {
		if err := RunAddressesImport(*addressesImport); err != nil {
			log.Fatalf("addresses-import failed: %v", err)
		}
		return
	}
	if *toponymsImport {
		if err := InitSearchIndex(); err != nil {
			log.Fatalf("Search index init failed: %v", err)
		}
		if err := RunToponymImport(ToponymImportOptions{GPKGPath: *toponymsGPKG, URL: *toponymsURL}); err != nil {
			log.Fatalf("toponyms-import failed: %v", err)
		}
		return
	}

	// OSM proximity import / backfill (separate process; live API unaffected)
	if *osmImport {
		if err := RunOSMImport(); err != nil {
			log.Fatalf("osm-import failed: %v", err)
		}
		return
	}
	if *osmImportAreas {
		if err := RunOSMImportAreas(); err != nil {
			log.Fatalf("osm-import-areas failed: %v", err)
		}
		return
	}
	// Server mode. Take the listening socket before any init work: from
	// here on connections queue in the kernel backlog instead of being
	// refused, and are answered once startupServe runs (startup.go).
	port := "8000"
	if p := os.Getenv("PORT"); p != "" {
		port = p
	}
	ln, inherited, err := startupListen(port)
	if err != nil {
		log.Fatalf("listen :%s: %v", port, err)
	}

	// Initialize the KG register
	startupStage("search index", func() {
		if err := InitSearchIndex(); err != nil {
			log.Printf("Warning: search index init failed: %v", err)
		}
	})

	// The heavy loads are independent of each other — run them side by side;
	// the registrations below then find them done (each is once-guarded or
	// idempotent, so order no longer matters).
	var neKGs int
	startupParallel(map[string]func(){
		"national sample + cell table": neNatStart,                        // ne_mvt_nat.go
		"natura2000":                   loadNatura2000,                    // natura2000.go
		"ne store":                     func() { neKGs = neStore.load() }, // ne_store.go (fans out per KG itself)
	})
	neRiskLoad()     // which tree heights are uncertain (ne_tree_risk.go): the copy on disk, 1 KB
	neTreeHRestore() // tree mode survives a restart (marker in data/ne_fidx)

	// ── Register API routes ─────────────────────────────────────────
	mux := http.NewServeMux()

	// API v1 endpoints (/api/v1/*)
	RegisterAPIv1(mux)

	// KG universe — GET /api/v1/kgs (kg_universe.go): committed file first,
	// kg table fallback, background agreement check with the KG-universe peer.
	InitKGUniverse()

	// Legal refs API (/api/v1/legal/*)
	RegisterLegalRefsAPI(mux)

	// Natura 2000 protected sites API (/api/v1/natura2000/*)
	RegisterNatura2000API(mux)

	// NE routes go through apiMiddleware like everything else so every peer
	// write (/contrib, /k) shows up in the 📨 request log with its peer= tag.
	NEStoreStart(neKGs)                                // .nex store + converter (ne_store.go)
	mux.Handle("/api/v1/ne", apiMiddleware(handleNE))  // NE cells: reads public (api_ne_public.go), writes srtm only (api_ne.go)
	mux.Handle("/api/v1/ne/", apiMiddleware(handleNE)) // draft prefix above wins for /ne/draft/*
	// OSM proximity metrics (roads / transit / rail / water / remoteness) for
	// a point or an H3 cell, plus the OSM geometry overlay.
	InitOSMProximity()
	RegisterOSMProximityAPI(mux)

	// BEV DLM-Namen toponyms: own DB, in-memory trigram index.
	EnsureToponyms()
	RegisterToponymAPI(mux)
	RegisterPlaceNotes(mux) // place_notes.go

	// Land prices API (/api/v1/land_prices/*) — Statistik Austria-calibrated
	if _, err := LoadLandPrices(); err != nil {
		log.Printf("Warning: land_prices init: %v", err)
	}
	RegisterLandPriceAPI(mux)
	// Point-keyed overlay bundle for clients with their own cadastre (api_context.go).
	RegisterContextAPI(mux)

	// Impressum / Datenschutz / Lizenzen (api_legal_pages.go).
	handleLegalPages(mux)
	// robots.txt, sitemap.xml, og.jpg (api_seo.go).
	handleSEO(mux)

	// Static files (if present); otherwise "/" is the public landing page.
	if _, err := os.Stat("static"); err == nil {
		mux.Handle("/", http.FileServer(http.Dir("static")))
	} else {
		mux.HandleFunc("/", handlePublicRoot)
	}

	// pprof + /api/v1/debug/inflight (private tier only)
	RegisterDebugAPI(mux)

	log.Printf("\U0001f1e6\U0001f1f9 umfeld-at serving on %s (socket inherited from systemd: %v)", ln.Addr(), inherited)

	// Wrap with request logger + in-flight tracking, then transparent gzip.
	//
	// gzip is the single biggest client-visible win: a Graz-sized viewport
	// response is ~8.2 MB pretty-printed / ~1.2 MB compact / ~190 KB gzipped.
	// Handlers finish in ~150 ms but the browser used to spend seconds just
	// receiving bytes.
	// Order: gzip (outermost, so a 304 skips compression entirely) → ETag /
	// Cache-Control → in-flight tracking → mux.
	// Outermost: API tiers (api_tiers.go) — public allow-list on /api/v1,
	// token-gated private prefix for the ops surface. Strips the prefix before
	// the cache/egress layers so they key on the handler's path. Inside it, the
	// fair-use gate for anonymous clients (public_gate.go): requests, wire bytes
	// and handler time per client address.
	handler := tierMiddleware(egressMiddleware(publicGateMiddleware(linkMiddleware(gzipMiddleware(cacheMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		done := TrackRequest(r.Method, searchLogURL(r.URL))
		defer done()
		mux.ServeHTTP(w, r)
	})))))))
	neWarmHandler = mux // the warm replay drives the routes directly: no gzip, no inflight row (ne_glyph_warm.go)
	log.Printf("🔐 API tiers: public_only=%v private_tier=%v", publicOnly(), privateTierOpen())

	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
		// WriteTimeout bounds a slow reader pinning a handler goroutine. Long
		// responses (PMTiles archives, CSV exports) stay well inside it; the
		// proxy in front has its own, shorter, limits.
		WriteTimeout: 5 * time.Minute,
		IdleTimeout:  120 * time.Second,
	}
	if err := startupServe(srv, ln, startBackground); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

// startBackground — warmers and periodic loops. None of them is needed to
// answer a request, so they start only once the server is ready: on a small
// machine they would otherwise compete with init for the cores and stretch
// every restart.
func startBackground() {
	go neAlsGateLoop()                                   // which cells were laser-scanned twice (dh / dtm gate): disk first, then the observed-layer peer, hourly (ne_als_gate.go)
	go neStandsGet()                                     // trees far out: the observed-layer peer's national stand index, one snapshot, refreshed hourly on demand (ne_tree_stands.go)
	go neRiskLoop()                                      // which tree heights are uncertain (steep terrain): the observed-layer peer's rule, conditional GET every 6 h (ne_tree_risk.go)
	go neNatTreesLoop()                                  // trees in the cell tiles z 9–11: the observed-layer peer's national table per res-9 hexagon, one fetch per peer generation, probe every 3 h (ne_mvt_nat_trees.go)
	go neGndLoop()                                       // ground columns bench / ditch / hollow / micro: on by themselves once the observed-layer peer lists them, hourly look (ne_ground.go)
	go neHMLoop()                                        // height mosaic: the observed-layer peer's three national tables, conditional GET every 3 h (ne_tree_mosaic.go)
	go neTreeHLoop()                                     // hourly probe: ask the observed-layer peer for apex height lists once it serves them prebuilt (ne_tree_h.go)
	go neObsCompleteLoop()                               // observed layer vs declared view per KG (ne_obs_complete.go; /ne/revisit kind obs_missing)
	go func() { neFidxPurgeEmpty(); neFidxWarmLoop() }() // filter index: prebuild the bins behind recent near tiles (ne_glyph_fidx.go)
	go neFidxBlocksLoop()                                // the observed-layer peer's block manifest: a rebuilt 0.1° block moves its 16 bins' state + refresh builds (ne_glyph_fidx_blocks.go)
	go neFidxPendLoop()                                  // blocks the peer serves in their previous generation while it rebuilds them: ask again after Retry-After (ne_glyph_fidx_blocks.go)
	go neChgLoop()                                       // the changed cells of the country and their runs, folded from the change logs, refreshed every 5 min (ne_change_idx.go)
	go neWarmLoop()                                      // opened share links replayed 30 min after start (ne_glyph_warm.go)
	acctLedgerEnable()                                   // accounts.go: day ledger of issued keys on disk (read lazily, written ≤ 1/min)
	go treeMailLoop()                                    // trees by email: one stat of the mailbox per 20 s, off unless TREE_MAIL_KEYS is set (tree_mail.go)
	go feedbackPurgeLoop()                               // glyph-trace records live 24 h (api_feedback.go)
	go func() {                                          // the two rebuildable disk caches of the counts are put in bounds once per start (age, size, a nearly full volume); afterwards their writes keep them there
		time.Sleep(90 * time.Second)
		neStatsDiskSweep()
		neFidxDiskSweep()
	}()
	go AddressesIndexWarm() // addresses_index.go: street index for the find box (BEV streets + OSM-only road names)
	go func() {
		time.Sleep(20 * time.Second)
		// change over time (the glyph's time strip, /ne/glyph/passes): the
		// first build reads the report scan + ~150 KG change logs cold (~15 s
		// when it races the tile burst of a fresh page) — warm it before a
		// visitor asks; later rebuilds are stale-while-revalidate (~2 s).
		StatsMemo("ne_passes", 5*time.Minute, false, nePassNational)
		time.Sleep(25 * time.Second)
		neDeclWarm() // declared-view states for the manifest (ne_change_declared.go)
		// Revisit-hint memo (api_ne_revisit.go): the first compute walks the
		// derived change files + reports cold (~10 s); warm it off the request path.
		StatsMemo(neRevisitMemoKey, neRevisitTTL, false, neRevisitCompute)
	}()
}
