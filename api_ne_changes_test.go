package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/uber/h3-go/v4"
)

// chgTestEnv — an empty store (no fixture needed: the logs of these tests are invented).
func chgTestEnv(t *testing.T) *nePublicEnv {
	t.Helper()
	dir := t.TempDir()
	old, saved, lru, up := neDirOverride(dir), neStore, neChangeLRU, neUp.dir
	neResetStoreForTest()
	neStore.load()
	neChangeLRU = &neChangeLRUT{kgs: map[string]*neChangeKG{}}
	neUp.dir = filepath.Join(dir, "uploads")
	const tok = "0123456789abcdef0123"
	setTierConfigForTest(true, tok)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/ne/", handleNE)
	chgTestReset()
	t.Cleanup(func() { neDirOverride(old); neStore, neChangeLRU, neUp.dir = saved, lru, up; chgTestReset() })
	return &nePublicEnv{dir: dir, h: tierMiddleware(mux), tok: tok}
}

func chgTestReset() { neChgCur.Store(nil); neAreaMu.Lock(); clear(neAreaKept); neAreaMu.Unlock() }

// chgTestIdx — a hand-made table: a line of cells n apart from a start cell.
func chgTestCell(lon, lat float64, first string, conf bool, gain int16) neChgCell {
	id, _ := h3.LatLngToCell(h3.NewLatLng(lat, lon), 12)
	x, y := neCellCentre(uint64(id))
	c := neChgCell{id: uint64(id), lon: int32(x * 1e6), lat: int32(y * 1e6), share: 255, first: neChgTime(first), last: neChgTime(first)}
	if conf {
		c.flags, c.conf = neChgConf, c.first
		c.dlu[1], c.dlu[3] = gain, -gain
	} else {
		c.flags = neChgCand
		c.cand[1], c.cand[3] = gain, -gain
	}
	return c
}

// TestNEChangeRuns — touching cells are one run, whatever their state; its id outlives growth;
// a cell in two KGs' logs counts once.
func TestNEChangeRuns(t *testing.T) {
	a := chgTestCell(14.5, 47.6, "2026-10-05T08:00:00Z", true, 100)
	nb := neGridDisk(a.id, 1)
	var bID uint64
	for _, n := range nb {
		if n != a.id {
			bID = n
		}
	}
	lon, lat := neCellCentre(bID)
	b := chgTestCell(lon, lat, "2026-11-20T08:00:00Z", false, 40)
	far := chgTestCell(14.51, 47.6, "2026-10-01T08:00:00Z", true, 200)
	twin := a
	twin.share, twin.kg = 20, 1
	mk := func(cs ...neChgCell) *neChgIdx {
		x := &neChgIdx{kgs: []string{"00001", "00002"}, cells: cs}
		x.finish()
		return x
	}
	one, two := mk(a, far), mk(twin, b, far, a)
	if len(one.runs) != 2 || len(two.runs) != 2 || len(two.uniq) != 3 {
		t.Fatalf("runs %d %d, cells %d", len(one.runs), len(two.runs), len(two.uniq))
	}
	find := func(x *neChgIdx) *neChgRun {
		for i := range x.runs {
			if x.runs[i].id == a.id {
				return &x.runs[i]
			}
		}
		t.Fatal("the run lost its id")
		return nil
	}
	find(one)
	r := find(two)
	if r.status() != "mixed" || r.n != 2 || r.conf != 1 || r.cand != 1 || r.dlu[1] != 100 || r.dcand[1] != 40 || r.moved != 140 ||
		neChgStamp(r.first) != "2026-10-05T08:00:00Z" || neChgStamp(r.last) != "2026-11-20T08:00:00Z" || r.seen != a.conf {
		t.Fatalf("run %+v", *r)
	}
	// distance: 0 inside, metres to the edge outside, nothing beyond near
	sq := []neVeilRing{{{14.499, 47.599}, {14.502, 47.599}, {14.502, 47.602}, {14.499, 47.602}}}
	o := &neChgOutline{in: []func(x, y float64) bool{neRingsIn(sq)}, box: [4]float64{14.499, 47.599, 14.502, 47.602}, kx: neChgMetresLat * math.Cos(47.6*math.Pi/180)}
	for i := range sq[0] {
		p, q := sq[0][i], sq[0][(i+1)%4]
		o.seg = append(o.seg, [4]float64{p[0] * o.kx, p[1] * neChgMetresLat, q[0] * o.kx, q[1] * neChgMetresLat})
	}
	o.bbox = [][4]float64{{14.499 * o.kx, 47.599 * neChgMetresLat, 14.502 * o.kx, 47.602 * neChgMetresLat}}
	if h := neChgJoin(two, o, 0); len(h) != 1 || h[0].dist != 0 || two.runs[h[0].run].id != a.id {
		t.Fatalf("inside: %+v", h)
	}
	if h := neChgJoin(two, o, 300); len(h) != 1 {
		t.Fatalf("near 300: %+v", h)
	}
	h := neChgJoin(two, o, 1000)
	if len(h) != 2 || h[1].inside != 0 {
		t.Fatalf("near 1000: %+v", h)
	}
	flon, _ := far.pos()
	if want := (flon - 14.502) * o.kx; math.Abs(float64(h[1].dist)-want) > 1 {
		t.Fatalf("distance %d, want %.0f", h[1].dist, want)
	}
}

func TestNEChgFilterKinds(t *testing.T) {
	for f, want := range map[string][2]bool{
		"chg=conf": {true, true}, "chg=cand": {true, true}, "chg=cand+conf": {true, true}, "chg=cand|chg=conf": {true, true},
		"chg=conf,ht>=20": {true, false}, "chg=conf|ht>=20": {false, false}, "chg=none": {false, false}, "ht>=20": {false, false}, "chg=conf,k>=3": {true, false},
	} {
		e := neFiltParse(f)
		if _, only := neChgOnly(e); neChgRare(e) != want[0] || only != want[1] {
			t.Errorf("%s: rare %v only %v, want %v", f, neChgRare(e), only, want)
		}
	}
	m, _ := neChgOnly(neFiltParse("chg=conf"))
	if m(1) || !m(2) {
		t.Error("chg=conf matches candidates")
	}
}

func TestNEChangesAPI(t *testing.T) {
	env := chgTestEnv(t)
	get := func(path string) (int, map[string]interface{}, string) {
		t.Helper()
		for i := 0; ; i++ {
			rr := env.do("GET", path, nil)
			js := map[string]interface{}{}
			json.Unmarshal(rr.Body.Bytes(), &js)
			if js["pending"] == true && i < 40 {
				time.Sleep(250 * time.Millisecond)
				continue
			}
			if bad := nePublicBannedWords(rr.Body.String()); len(bad) > 0 {
				t.Fatalf("banned words on %s: %v", path, bad)
			}
			return rr.Code, js, rr.Header().Get("Cache-Control")
		}
	}
	// one chunk of grassland; one of its cells turns 60/255 into building land, seen once
	const kg = "99001"
	at12, _ := h3.LatLngToCell(h3.NewLatLng(47.6, 14.5), 12)
	chunk := h3Parent(uint64(at12), 10)
	kids, _ := h3.Cell(chunk).Children(12)
	var ids []uint64
	for _, k := range kids {
		ids = append(ids, uint64(k))
	}
	sortU64(ids)
	cell := uint64(at12)
	pack := func(changed bool) []byte {
		var b []byte
		for _, id := range ids {
			r := make([]byte, neLURowBytes)
			binary.LittleEndian.PutUint64(r, id)
			r[8], r[15] = 255, 255
			if changed && id == cell {
				r[13], r[15] = 60, 195
			}
			b = append(b, r...)
		}
		return b
	}
	send := func(obs, at string, rows []byte, seen bool) {
		t.Helper()
		ap := neAPDigest(rows)
		m := neChunkVersion{Observer: obs, Source: "bevdirect-0.4.0", At: at}
		var it []neChangeItem
		if seen {
			m.Chunks = map[string]string{neCellHex(chunk): ap}
		} else {
			it = []neChangeItem{{Chunk: neCellHex(chunk), Digest: ap, AP: ap, Rows: rows}}
		}
		if err := neChangeAppend(kg, m, it); err != nil {
			t.Fatal(err)
		}
	}
	send("obs-a", "2026-10-01T08:00:00Z", pack(false), false)
	send("obs-a", "2026-11-05T08:00:00Z", pack(true), false)
	if neChgRefresh(nil); len(neChgCur.Load().uniq) != 1 {
		t.Fatalf("table: %+v", neChgCur.Load())
	}

	// A4: a candidate says its m², apart from the confirmed ones
	js0, _ := json.Marshal(neCellChange(cell, map[string]uint8{kg: 255}))
	var cb map[string]interface{}
	json.Unmarshal(js0, &cb)
	if cb == nil || cb["status"] != "candidate" || cb["d_lu_m2"] != nil || cb["candidate_d_lu_m2"] == nil || cb["candidate_d_lu_m2"].([]interface{})[1].(float64) <= 0 {
		t.Fatalf("candidate cell: %v", cb)
	}

	// a reader's own outline round the cell
	lon, lat := neCellCentre(cell)
	const d = 0.0004
	ring := fmt.Sprintf("[[[%f,%f],[%f,%f],[%f,%f],[%f,%f],[%f,%f]]]", lon-d, lat-d, lon+d, lat-d, lon+d, lat+d, lon-d, lat+d, lon-d, lat-d)
	rr, up := upReq(t, "POST", "/api/v1/ne/glyph/upload?name=a.geojson", []byte(`{"type":"Feature","properties":{},"geometry":{"type":"Polygon","coordinates":`+ring+`}}`))
	if rr.Code != 201 {
		t.Fatalf("upload %d %s", rr.Code, rr.Body.String())
	}
	code := up["r"].(string)

	// A3
	st, js, cc := get("/api/v1/ne/changes?adm=" + code)
	if st != 200 || js["total"] != 1.0 || !strings.Contains(cc, "no-store") || !strings.Contains(cc, "private") {
		t.Fatalf("changes: %d %q %v", st, cc, js)
	}
	row := js["changes"].([]interface{})[0].(map[string]interface{})
	if row["id"] != neCellHex(cell) || row["status"] != "candidate" || row["distance_m"] != 0.0 || row["cells_n"] != 1.0 ||
		!reflect.DeepEqual(row["cells"], []interface{}{neCellHex(cell)}) || row["candidate_d_lu_m2"].(map[string]interface{})["built"].(float64) <= 0 || len(row["d_lu_m2"].(map[string]interface{})) != 0 {
		t.Fatalf("row %v", row)
	}
	if strings.Contains(fmt.Sprint(js), code) {
		t.Fatal("the answer carries the upload's code")
	}
	for q, want := range map[string]float64{"&status=confirmed": 0, "&status=candidate": 1, "&since=2099-01-01": 0, "&min_m2=100000": 0, "&near=15000": 1} {
		if st, js, _ = get("/api/v1/ne/changes?adm=" + code + q); st != 200 || js["total"] != want {
			t.Errorf("%s: %d total %v, want %v", q, st, js["total"], want)
		}
	}
	if st, js, _ = get("/api/v1/ne/changes?adm=at"); st != 200 || js["total"] != 1.0 {
		t.Errorf("country: %d %v", st, js)
	}
	for q, want := range map[string]int{"": 400, "?near=5": 400, "?adm=nonsense": 404, "?adm=ur_aaaaaaaaaaaaaaaaaaaaaaaaaa": 404, "?kg=abc": 400, "?adm=" + code + "&near=15001": 400,
		"?adm=" + code + "&status=x": 400, "?adm=" + code + "&since=x": 400, "?adm=" + code + "&cursor=x": 400, "?adm=" + code + "&foo=1": 400, "?adm=at,63330": 400} {
		if st, _, _ := get("/api/v1/ne/changes" + q); st != want {
			t.Errorf("changes%s: %d, want %d", q, st, want)
		}
	}

	// A1: an outline has its own figures; what is not understood is an error, never the country
	st, js, cc = get("/api/v1/ne/stats?adm=" + code)
	ch, _ := js["change"].(map[string]interface{})
	if st != 200 || js["scope"] != "area" || ch["cells_changed"] != 1.0 || ch["candidate"].(map[string]interface{})["transitions_m2"].(map[string]interface{})["green>built"] == nil || !strings.Contains(cc, "private") {
		t.Fatalf("stats upload: %d %q %v", st, cc, js)
	}
	if st, js, _ = get("/api/v1/ne/stats?sel=" + code); st != 200 || js["scope"] != "area" {
		t.Errorf("stats sel: %d %v", st, js)
	}
	for _, q := range []string{"?adm=nonsense", "?adm=99999", "?adm=", "?kg=abc", "?kg=", "?gemeinde=zzzzzz", "?bbox=14,47,15,48", "?share=adm%3D61253", "?adm=ur_aaaaaaaaaaaaaaaaaaaaaaaaaa", "?h3=8c1f", "?kg=63330&adm=" + code} {
		if st, js, _ := get("/api/v1/ne/stats" + q); st < 400 || js["scope"] != nil {
			t.Errorf("stats%s: %d %v", q, st, js["scope"])
		}
	}
	if st, js, _ = get("/api/v1/ne/stats"); st != 200 || js["scope"] != "national" {
		t.Errorf("national: %d %v", st, js["scope"])
	}

	// A2: the counts of a filter of change states come from the table
	for f, want := range map[string]float64{"chg=cand": 1, "chg=conf": 0} {
		if st, js, _ = get("/api/v1/ne/filter?adm=" + code + "&f=" + url.QueryEscape(f)); st != 200 || js["match"] != want || js["approx"] != false {
			t.Errorf("filter %s: %d %v", f, st, js)
		}
		if neGlyphLoadFrame() != nil {
			continue
		}
		if st, js, _ = get("/api/v1/ne/mvt/spots.geojson?u=" + url.QueryEscape("adm="+code) + "&f=" + url.QueryEscape(f)); st != 200 || js["cells_n"] != want || js["exact"] != true || js["pending"] != false {
			t.Errorf("spots %s: %d %v", f, st, js)
		}
	}

	// seen a second time: the same run, confirmed; the table follows the log
	send("obs-c", "2026-12-01T08:00:00Z", pack(true), true)
	neChgCur.Load().built = time.Time{}
	neChgRefresh(nil)
	chgKept := func() { neAreaMu.Lock(); clear(neAreaKept); neAreaMu.Unlock() }
	chgKept()
	_, js, _ = get("/api/v1/ne/changes?adm=" + code)
	row = js["changes"].([]interface{})[0].(map[string]interface{})
	if row["id"] != neCellHex(cell) || row["status"] != "confirmed" || row["last_confirmed"] == nil || row["d_lu_m2"].(map[string]interface{})["built"].(float64) <= 0 {
		t.Fatalf("confirmed row %v", row)
	}
	// the derived file and the log itself fold to the same cells
	a, _, _ := neChgOfKG(kg)
	os.Remove(neFilePath(kg, neChangeDerived))
	b, _, ok := neChgOfKG(kg)
	if !ok || !reflect.DeepEqual(a, b) {
		t.Fatalf("derived %v, log %v", a, b)
	}
	// removed upload: gone at once
	upReq(t, "DELETE", "/api/v1/ne/glyph/upload?c="+up["c"].(string), nil)
	if st, _, _ := get("/api/v1/ne/changes?adm=" + code); st != 404 && st != 410 {
		t.Errorf("removed upload: %d", st)
	}
}

// TestNEChangesPaging — the cursor walks every run once, in order.
func TestNEChangesPaging(t *testing.T) {
	env := chgTestEnv(t)
	x := &neChgIdx{kgs: []string{"00001"}, built: time.Now()}
	for i := 0; i < 25; i++ {
		x.cells = append(x.cells, chgTestCell(14+float64(i)*0.01, 47.6, "2026-10-05T08:00:00Z", i%2 == 0, 100))
	}
	x.finish()
	neChgCur.Store(x)
	seen, cur := map[string]bool{}, ""
	for n := 0; n < 10; n++ {
		rr := env.do("GET", "/api/v1/ne/changes?adm=at&limit=10"+cur, nil)
		var js struct {
			Total   int
			Next    string `json:"next_cursor"`
			Changes []struct{ ID string }
		}
		if json.Unmarshal(rr.Body.Bytes(), &js); js.Total != 25 {
			t.Fatalf("page %d: %s", n, rr.Body.String()[:200])
		}
		for _, c := range js.Changes {
			if seen[c.ID] {
				t.Fatalf("%s twice", c.ID)
			}
			seen[c.ID] = true
		}
		if js.Next == "" {
			break
		}
		cur = "&cursor=" + js.Next
	}
	if len(seen) != 25 {
		t.Fatalf("%d of 25 runs", len(seen))
	}
}

// TestNESpotsFinishedOrPending — an estimate is never handed out as a finished count.
func TestNESpotsFinishedOrPending(t *testing.T) {
	env := chgTestEnv(t)
	if err := neGlyphLoadFrame(); err != nil {
		t.Skip(err)
	}
	rr, up := upReq(t, "POST", "/api/v1/ne/glyph/upload?name=a.geojson", []byte(`{"type":"Feature","properties":{},"geometry":{"type":"Polygon","coordinates":[[[14.2,47.4],[14.6,47.4],[14.6,47.8],[14.2,47.8],[14.2,47.4]]]}}`))
	if rr.Code != 201 {
		t.Fatalf("upload %d %s", rr.Code, rr.Body.String())
	}
	code := up["r"].(string)
	u, _ := neStatsUnitAdm(code)
	expr := neFiltParse("ht>=40")
	key := neStatsOwnKey(u, expr)
	neStatsMemoPut("s/"+key, &neStatsEnvelope{Unit: map[string]interface{}{"cells_n": 0.0}, Coverage: map[string]interface{}{}}, &neStatsCells{body: neStatsCellsBody(nil), scale: neSampK})
	neStatsExactMu.Lock()
	neStatsExactWait[key] = make(chan struct{})
	neStatsExactMu.Unlock()
	ask := func() map[string]interface{} {
		rr := env.do("GET", "/api/v1/ne/mvt/spots.geojson?u="+url.QueryEscape("adm="+code)+"&f="+url.QueryEscape("ht>=40"), nil)
		var js map[string]interface{}
		json.Unmarshal(rr.Body.Bytes(), &js)
		if rr.Code != 200 || js == nil {
			t.Fatalf("%d %s", rr.Code, rr.Body.String())
		}
		return js
	}
	js := ask()
	if js["pending"] != true || js["exact"] != false || js["cells_n"] != nil {
		t.Errorf("while the count runs: %v", js)
	}
	neStatsMemoPut("x/"+key, &neStatsEnvelope{Unit: map[string]interface{}{}, Coverage: map[string]interface{}{}}, &neStatsCells{body: neStatsCellsBody([]uint64{chgTestCell(14.4, 47.6, "2026-10-05", true, 1).id}), scale: 1, n: 1})
	neStatsExactMu.Lock()
	delete(neStatsExactWait, key)
	neStatsExactMu.Unlock()
	if js = ask(); js["pending"] != false || js["exact"] != true || js["cells_n"] != 1.0 {
		t.Errorf("when it is done: %v", js)
	}
}
