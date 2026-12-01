package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// neRevisitFixture — a temp NE dir with hand-written chunk logs (size only —
// the derived file's log_bytes matches, so nothing is decoded) and report files.
func neRevisitFixture(t *testing.T) (dir string, cleanup func()) {
	t.Helper()
	dir = t.TempDir()
	old := neDirOverride(dir)
	statsMemoMapMu.Lock()
	delete(statsMemoMap, neRevisitMemoKey)
	statsMemoMapMu.Unlock()
	neReportsScanMemo.Lock()
	neReportsScanMemo.data, neReportsScanMemo.kgs = nil, nil
	neReportsScanMemo.Unlock()
	row := func(chunk, cell, status, fromSrc, toAP, toAt, toObs string, dlu [9]int) string {
		b, _ := json.Marshal(map[string]interface{}{"cell": cell, "chunk": chunk, "status": status, "d_lu_m2": dlu,
			"from": map[string]string{"digest_ap": "aaaa", "at": "2026-10-01T00:00:00Z", "observer": "obs-base", "source": fromSrc},
			"to":   map[string]string{"digest_ap": toAP, "at": toAt, "observer": toObs, "source": "bevdirect@v0.3.4"}})
		return string(b)
	}
	// sightings per log: chunks_confirmed / chunks_single and per-observer newest entry
	type sight struct {
		confirmed, single      int
		since, lastAt, lastObs string
		by                     map[string]string
	}
	sights := map[string]sight{
		"01002": {0, 3, "2026-10-02T00:00:00Z", "2026-10-02T00:00:00Z", "peer-vm-1", map[string]string{"peer-vm-1": "2026-10-02T00:00:00Z"}},
		"01004": {1, 0, "2026-10-02T00:00:00Z", "2026-10-11T01:00:00Z", "peer-vm-3", nil},
		"40014": {1, 0, "2026-10-02T00:00:00Z", "2026-10-12T01:00:00Z", "peer-vm-2", nil},
		"42005": {1, 0, "2026-10-02T00:00:00Z", "2026-10-13T01:00:00Z", "peer-vm-4", nil},
		// 01007: layout_change report + unchanged re-posts in the reports file, but the log confirmed everything → not stale
		"01007": {5, 0, "2026-10-02T00:00:00Z", "2026-10-28T01:00:00Z", "map-peer", map[string]string{"map-peer": "2026-10-28T01:00:00Z"}},
		// 01008: baseline by peer-vm-1, re-posted by map-peer an hour ago (same-pass, not a sighting) → stale, hidden for observer=map-peer
		"01008": {0, 4, "2026-10-03T00:00:00Z", time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), "map-peer", map[string]string{"peer-vm-1": "2026-10-03T00:00:00Z", "map-peer": time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)}},
	}
	writeLog := func(kg string, rows ...string) {
		log := []byte(strings.Repeat("x", 100+len(kg)))
		os.WriteFile(filepath.Join(dir, kg+".chunks.zst"), log, 0o644)
		sg := sights[kg]
		sum, _ := json.Marshal(map[string]interface{}{"schema": neChangeSummarySchema, "kg": kg, "log_bytes": len(log), "versions": 1 + len(rows), "since": sg.since,
			"chunks":    sg.confirmed + sg.single,
			"sightings": map[string]interface{}{"chunks_confirmed": sg.confirmed, "chunks_single": sg.single, "last_at": sg.lastAt, "last_observer": sg.lastObs, "by_observer": sg.by}})
		os.WriteFile(filepath.Join(dir, kg+".changes.jsonl"), []byte(string(sum)+"\n"+strings.Join(rows, "\n")+"\n"), 0o644)
	}
	// 51119: two pending versions (one old, one new), different observers, 2 cells each side
	writeLog("51119",
		row("c1", "e1", "candidate", "bevdirect@v0.3.3", "ap1", "2026-10-10T01:00:00Z", "peer-vm-1", [9]int{100, 0, 0, -100, 0, 0, 0, 0, 0}),
		row("c1", "e2", "jitter", "bevdirect@v0.3.3", "ap1", "2026-10-10T01:00:00Z", "peer-vm-1", [9]int{3, 0, 0, -3, 0, 0, 0, 0, 0}),
		row("c2", "e3", "candidate", "bevdirect@v0.3.3", "ap2", "2026-10-21T01:00:00Z", "map-peer", [9]int{0, 50, 0, -50, 0, 0, 0, 0, 0}))
	// 73510: one pending version, single observer
	writeLog("73510",
		row("c9", "e9", "candidate", "bevdirect@v0.3.3", "ap9", "2026-10-15T01:00:00Z", "map-peer", [9]int{0, 0, 0, -7, 7, 0, 0, 0, 0}))
	// 40014: confirmed only
	writeLog("40014",
		row("c5", "e5", "confirmed", "bevdirect@v0.3.3", "ap5", "2026-10-12T01:00:00Z", "peer-vm-2", [9]int{10, 0, 0, -10, 0, 0, 0, 0, 0}))
	// 42005: superseded candidate (chunk has a newer version that is confirmed) → nothing pending
	writeLog("42005",
		row("c7", "e7", "candidate", "bevdirect@v0.3.3", "ap7a", "2026-10-11T01:00:00Z", "peer-vm-3", [9]int{10, 0, 0, -10, 0, 0, 0, 0, 0}),
		row("c7", "e7", "confirmed", "bevdirect@v0.3.4", "ap7b", "2026-10-13T01:00:00Z", "peer-vm-4", [9]int{5, 0, 0, -5, 0, 0, 0, 0, 0}))
	// 01002: baseline only (log, no rows); pipeline-only 01004
	writeLog("01002")
	writeLog("01007")
	writeLog("01008")
	writeLog("01004", row("c8", "e8", "pipeline", "bevdirect@v0.3.3", "ap8", "2026-10-11T01:00:00Z", "peer-vm-3", [9]int{10, 0, 0, -10, 0, 0, 0, 0, 0}))
	// reports: 01002 one chunk-bearing report (stale, old), 01005 one but young, 51119 two, 01006 header-only
	rep := func(kg, at, obs string, chunks int) string {
		c := map[string]string{}
		for i := 0; i < chunks; i++ {
			c[fmt.Sprintf("8a%013x", i)] = "d"
		}
		b, _ := json.Marshal(map[string]interface{}{"received_at": at, "token": "peer", "report": map[string]interface{}{"kg": kg, "algo": "ne-cells-2",
			"source": "bevdirect@v0.3.4", "observer": obs, "chunk_res": 10, "cells_n": 10 * chunks, "chunks": c, "bbox": []float64{10.42, 47.1, 10.5, 47.18}}, "result": map[string]interface{}{}})
		return string(b)
	}
	w := func(kg string, lines ...string) {
		os.WriteFile(filepath.Join(dir, kg+".reports.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	}
	w("01002", rep("01002", "2026-10-02T00:00:00Z", "peer-vm-1", 3))
	w("01005", rep("01005", time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), "map-peer", 3))
	w("51119", rep("51119", "2026-10-01T00:00:00Z", "peer-vm-1", 3), rep("51119", "2026-10-21T00:00:00Z", "map-peer", 3))
	w("01006", rep("01006", "2026-10-01T00:00:00Z", "peer-vm-1", 0))
	w("01007", rep("01007", "2026-10-02T00:00:00Z", "map-peer", 5))
	w("01008", rep("01008", "2026-10-03T00:00:00Z", "peer-vm-1", 4), rep("01008", time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), "map-peer", 4))
	// 01009: no log, one digest-only report by map-peer an hour ago (no_log, hidden for observer=map-peer)
	w("01009", rep("01009", time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), "map-peer", 0))
	return dir, func() {
		neDirOverride(old)
		statsMemoMapMu.Lock()
		delete(statsMemoMap, neRevisitMemoKey)
		statsMemoMapMu.Unlock()
		neReportsScanMemo.Lock()
		neReportsScanMemo.data, neReportsScanMemo.kgs = nil, nil
		neReportsScanMemo.Unlock()
	}
}

func TestNERevisitHandler(t *testing.T) {
	_, cleanup := neRevisitFixture(t)
	defer cleanup()
	const tok = "0123456789abcdef0123"
	setTierConfigForTest(true, tok)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/ne/", handleNE)
	h := tierMiddleware(mux)
	get := func(path string) (int, map[string]interface{}) {
		rr := httptest.NewRecorder()
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		h.ServeHTTP(rr, r)
		var js map[string]interface{}
		json.Unmarshal(rr.Body.Bytes(), &js)
		return rr.Code, js
	}
	code, js := get("/k/api/v1/ne/revisit")
	if code != 200 {
		t.Fatalf("code %d %v", code, js)
	}
	pend, _ := js["pending"].([]interface{})
	if len(pend) != 2 {
		t.Fatalf("pending: %v", js["pending"])
	}
	p0, p1 := pend[0].(map[string]interface{}), pend[1].(map[string]interface{})
	if p0["kg"] != "51119" || p0["pending_versions"].(float64) != 2 || p0["pending_cells"].(float64) != 2 || p0["candidate_m2"].(float64) != 150 ||
		p0["oldest_since"] != "2026-10-10T01:00:00Z" || p0["newest_since"] != "2026-10-21T01:00:00Z" || p0["last_observer"] != "map-peer" || p0["baseline_source"] != "bevdirect@v0.3.3" {
		t.Fatalf("51119: %v", p0)
	}
	if p0["bbox"] != "10.4200,47.1000,10.5000,47.1800" { // layout the held versions were built under
		t.Fatalf("pending bbox: %v", p0)
	}
	if p1["kg"] != "73510" || p1["pending_versions"].(float64) != 1 {
		t.Fatalf("73510: %v", p1)
	}
	for _, k := range []string{"generated_at", "note", "stale", "totals"} {
		if _, ok := js[k]; !ok {
			t.Fatalf("missing %s", k)
		}
	}
	stale, _ := js["stale"].([]interface{})
	// 01002 (baseline only) and 01008 (re-posted inside the pass window) are stale; 01007 (log confirmed) and 01005 (no log) are not
	// most chunks_single first: 01008 (4) before 01002 (3)
	if len(stale) != 2 || stale[1].(map[string]interface{})["kg"] != "01002" || stale[1].(map[string]interface{})["reports"].(float64) != 1 || stale[1].(map[string]interface{})["last_observer"] != "peer-vm-1" || stale[1].(map[string]interface{})["bbox"] != "10.4200,47.1000,10.5000,47.1800" ||
		stale[1].(map[string]interface{})["chunks"].(float64) != 3 || stale[1].(map[string]interface{})["chunks_confirmed"].(float64) != 0 || stale[1].(map[string]interface{})["chunks_single"].(float64) != 3 ||
		stale[0].(map[string]interface{})["kg"] != "01008" || stale[0].(map[string]interface{})["chunks_single"].(float64) != 4 {
		t.Fatalf("stale: %v", js["stale"])
	}
	tot := js["totals"].(map[string]interface{})
	if tot["pass_target"].(float64) != 2 || tot["chunks_single"].(float64) < 7 {
		t.Fatalf("totals: %v", tot)
	}
	np, _ := js["next_pass"].([]interface{})
	if len(np) == 0 {
		t.Fatalf("next_pass: %v", js["next_pass"])
	}
	for _, r := range np {
		m := r.(map[string]interface{})
		if m["pass"].(float64) < 2 || m["chunks_below"].(float64) < 1 || m["chunks"].(float64) < m["chunks_below"].(float64) {
			t.Fatalf("next_pass row: %v", m)
		}
	}
	// observer=map-peer: 01008 hides (map-peer was there an hour ago), 01009 leaves no_log for the same reason
	_, js = get("/k/api/v1/ne/revisit?observer=map-peer")
	if stale, _ = js["stale"].([]interface{}); len(stale) != 1 || stale[0].(map[string]interface{})["kg"] != "01002" {
		t.Fatalf("stale observer: %v", js["stale"])
	}
	for _, r := range js["next_pass"].([]interface{}) {
		if r.(map[string]interface{})["kg"] == "01008" {
			t.Fatalf("next_pass observer filter: %v", js["next_pass"])
		}
	}
	hasNoLog := func(js map[string]interface{}, kg string) bool {
		for _, r := range js["no_log"].([]interface{}) {
			if r.(map[string]interface{})["kg"] == kg {
				return true
			}
		}
		return false
	}
	if hasNoLog(js, "01009") {
		t.Fatalf("no_log observer: %v", js["no_log"])
	}
	_, js = get("/k/api/v1/ne/revisit?observer=peer-vm-1&all=1") // (the fixture store holds no KGs, so no_log stays empty here)
	if hasNoLog(js, "01009") || js["limit"].(float64) != neRevisitMax {
		t.Fatalf("no_log all: %v", js["no_log"])
	}
	// kind= returns only that list
	_, js = get("/k/api/v1/ne/revisit?kind=no_log")
	if _, ok := js["stale"]; ok || js["no_log"] == nil {
		t.Fatalf("kind: %v", js)
	}
	_, js = get("/k/api/v1/ne/revisit?min_age_days=0")
	if stale, _ = js["stale"].([]interface{}); len(stale) != 2 {
		t.Fatalf("stale young: %v", js["stale"])
	}
	_, js = get("/k/api/v1/ne/revisit?limit=1&min_age_days=0")
	if len(js["pending"].([]interface{})) != 1 || len(js["stale"].([]interface{})) != 1 || js["limit"].(float64) != 1 {
		t.Fatalf("limit: %v", js)
	}
	// observer filter: 73510's only pending version is map peer's own → dropped; 51119 (two observers) stays
	_, js = get("/k/api/v1/ne/revisit?observer=map-peer")
	pend, _ = js["pending"].([]interface{})
	if len(pend) != 1 || pend[0].(map[string]interface{})["kg"] != "51119" {
		t.Fatalf("observer filter: %v", js["pending"])
	}
	if s := NERevisitStats(); s["pending_rows"].(int) != 2 || s["stale_rows"].(int) != 2 {
		t.Fatalf("stats: %v", s)
	}
	if cacheablePath("/api/v1/ne/revisit") {
		t.Fatal("revisit must not be cacheable (live values)")
	}
	// ETag → 304
	rr := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/k/api/v1/ne/revisit?kind=no_log&all=1", nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	h.ServeHTTP(rr, r)
	etag := rr.Header().Get("ETag")
	if rr.Code != 200 || etag == "" {
		t.Fatalf("etag: %d %q", rr.Code, etag)
	}
	rr = httptest.NewRecorder()
	r = httptest.NewRequest("GET", "/k/api/v1/ne/revisit?kind=no_log&all=1", nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	r.Header.Set("If-None-Match", etag)
	h.ServeHTTP(rr, r)
	if rr.Code != 304 {
		t.Fatalf("304: %d", rr.Code)
	}
}

func TestNERevisitTiers(t *testing.T) {
	_, cleanup := neRevisitFixture(t)
	defer cleanup()
	const tok = "0123456789abcdef0123"
	const ctok = "contribcontribcontrib01"
	setTierConfigForTest(true, tok)
	setContributorConfigForTest([]string{ctok}, []string{"peer"})
	defer setContributorConfigForTest(nil, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/ne/", handleNE)
	h := tierMiddleware(mux)
	get := func(path, bearer string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "10.0.0.9:1234"
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		h.ServeHTTP(rr, r)
		return rr
	}
	for _, c := range []struct {
		path, tok string
		want      int
	}{
		{"/k/api/v1/ne/revisit", "", 404},
		{"/k/api/v1/ne/revisit", "wrongwrongwrongwrong", 404},
		{"/k/api/v1/ne/revisit", tok, 200},
		{"/contrib/api/v1/ne/revisit", ctok, 200},
		{"/contrib/api/v1/ne/revisit?observer=x&limit=5", tok, 200},
		{"/contrib/api/v1/ne/revisit", "", 404},
		{"/api/v1/ne/revisit", "", 404}, // public tier: never
		{"/api/v1/ne/revisit", ctok, 404},
	} {
		if rr := get(c.path, c.tok); rr.Code != c.want {
			t.Fatalf("%s tok=%q: want %d got %d (%s)", c.path, c.tok, c.want, rr.Code, rr.Body.String())
		} else if c.want == 200 && strings.Contains(rr.Body.String(), "/k/") {
			t.Fatalf("%s: answer must not advertise /k", c.path)
		}
	}
	if isPublicPath("/api/v1/ne/revisit") || !contributorPathAllowed("/api/v1/ne/revisit") {
		t.Fatal("revisit: private + contributor only")
	}
}

// TestNEPassDepthRule — docs/ne-change.md §5b "pass rule": an unchanged
// re-post on a later day is one observation day for every chunk of the report
// it equals; depth is per KG (a chunk two KGs share never goes negative) and
// over the KG's current chunk set only (a full build retires what it no
// longer holds, a viewport slice adds).
func TestNEPassDepthRule(t *testing.T) {
	rep := func(at, kg, digest string, unchangedSince string, chunks ...string) neStoredReport {
		s := neStoredReport{ReceivedAt: at, Report: neReport{KG: kg, Source: "bevdirect@v0.3.6", Digest: digest, BBox: []float64{10, 47, 10.1, 47.1}}, Result: map[string]interface{}{}}
		if len(chunks) > 0 {
			s.Report.Chunks = map[string]string{}
			for _, c := range chunks {
				s.Report.Chunks[c] = "d-" + c
			}
		}
		if unchangedSince != "" {
			s.Unchanged = true
			s.Result["unchanged"], s.Result["unchanged_since"] = true, unchangedSince
		}
		return s
	}
	depth := func(a *neDailyAgg, kg string) [neEverDepthMax + 1]int {
		a.closeAll()
		if d := a.kgDepth[kg]; d != nil {
			return *d
		}
		return [neEverDepthMax + 1]int{}
	}
	// 1. baseline + unchanged re-post on a later day ⇒ Depth[2] == chunks
	a := &neDailyAgg{}
	a.add("58031", rep("2026-11-05T02:31:04Z", "58031", "e3", "", "a1", "a2", "a3"))
	a.add("58031", rep("2026-11-13T21:13:00Z", "58031", "e3", "2026-11-05T02:31:04Z"))
	if d := depth(a, "58031"); d[2] != 3 || d[1] != 0 {
		t.Fatalf("unchanged re-post not credited: %v", d)
	}
	if _, twice := a.ever(); twice != 3 {
		t.Fatalf("national twice = %d, want 3", twice)
	}
	// chain: unchanged → unchanged (header-only refers to the stub), same-day stub is no pass,
	// a stub without unchanged_since resolves by digest
	a = &neDailyAgg{}
	a.add("58031", rep("2026-11-05T02:31:04Z", "58031", "e3", "", "a1", "a2"))
	a.add("58031", rep("2026-11-05T09:00:00Z", "58031", "e3", "2026-11-05T02:31:04Z"))
	a.add("58031", rep("2026-11-13T21:13:00Z", "58031", "e3", "2026-11-05T09:00:00Z"))
	a.add("58031", rep("2026-11-14T21:13:00Z", "58031", "e3", "")) // not unchanged, no chunks: nothing
	st := rep("2026-11-15T21:13:00Z", "58031", "e3", "x")
	st.Result["unchanged_since"] = "never-stored"
	a.add("58031", st)
	if d := depth(a, "58031"); d[3] != 2 || d[1]+d[2] != 0 {
		t.Fatalf("chain: %v", d)
	}
	// 2. current set: legacy chunks retire on a full build, a viewport slice adds, a lossy build never replaces
	a = &neDailyAgg{}
	a.add("63330", rep("2026-10-04T10:00:00Z", "63330", "l1", "", "old1", "old2", "c1", "c2", "c3", "c4"))
	a.add("63330", rep("2026-10-19T10:00:00Z", "63330", "n1", "", "c1", "c2", "c3", "c4")) // full build: old1/old2 retired
	a.add("63330", rep("2026-10-20T10:00:00Z", "63330", "v1", "", "c1"))                   // viewport slice: adds, replaces nothing
	lossy := rep("2026-10-21T10:00:00Z", "63330", "x1", "", "c1", "c2", "c3")
	lossy.Result["change_suspect"] = "coverage_lossy"
	a.add("63330", lossy)
	if d := depth(a, "63330"); d[2] != 1 || d[3] != 2 || d[4] != 1 || d[1] != 0 {
		t.Fatalf("current set: %v", d)
	}
	// 2b. a chunk entering a counted set inherits the set's minimum depth (new id after a
	// cadastre change), on a full build and on a slice; never above the minimum, never from a
	// truncated build, never without a kept chunk; same-day reports stay one pass
	lossy = rep("2026-12-02T10:00:00Z", "03104", "x", "", "c1", "c2", "c3", "n1", "z9")
	lossy.Result["change_suspect"] = "tiles_incomplete"
	seq := []neStoredReport{
		rep("2026-11-01T10:00:00Z", "03104", "a", "", "c1", "c2", "c3", "c4"),
		rep("2026-11-02T10:00:00Z", "03104", "a", "2026-11-01T10:00:00Z"),
		rep("2026-11-03T10:00:00Z", "03104", "v", "", "c1"),                         // c1 = 3, min stays 2
		rep("2026-12-01T00:42:00Z", "03104", "b", "", "c1", "c2", "c3", "n1", "n2"), // c4 split into n1, n2
		rep("2026-12-01T09:00:00Z", "03104", "s", "", "c1", "n3"),                   // same-day slice: n3 at the floor, nothing lifted
		lossy, // z9 not admitted; n2, n3 stay 3
		rep("2026-12-03T10:00:00Z", "03104", "q", "", "y1", "y2", "y3", "y4", "y5", "y6"), // no id kept: no inheritance
	}
	for i, want := range []map[int]int{3: {2: 3, 3: 1}, 4: {3: 4, 4: 1}, 5: {3: 5, 4: 1}, 6: {3: 2, 4: 3, 5: 1}, 7: {1: 6}} {
		if want == nil {
			continue
		}
		a = &neDailyAgg{}
		for _, r := range seq[:i] {
			a.add("03104", r)
		}
		d := depth(a, "03104")
		for n, v := range d {
			if v != want[n] {
				t.Fatalf("inherit, %d reports: %v, want %v", i, d, want)
			}
		}
	}
	// 3. a chunk two KGs share: counted in each, no negative bucket
	a = &neDailyAgg{}
	a.add("05109", rep("2026-10-06T10:00:00Z", "05109", "p", "", "s1", "p1"))
	a.add("12126", rep("2026-10-07T10:00:00Z", "12126", "q", "", "s1", "q1"))
	a.add("12126", rep("2026-10-08T10:00:00Z", "12126", "q", "2026-10-07T10:00:00Z"))
	if d := depth(a, "05109"); d[1] != 2 {
		t.Fatalf("05109: %v", d)
	}
	if d := depth(a, "12126"); d[2] != 2 || d[1] != 0 {
		t.Fatalf("12126: %v", d)
	}
	for kg, d := range a.kgDepth {
		for n, v := range d {
			if v < 0 {
				t.Fatalf("negative depth %s[%d] = %d", kg, n, v)
			}
		}
	}
}
