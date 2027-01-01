package main

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/paulmach/orb"
	"github.com/paulmach/orb/encoding/mvt"
	"github.com/paulmach/orb/geojson"
	"github.com/uber/h3-go/v4"
)

// Everything here is invented: places, titles, plots, senders.

const luTestPath = "/api/v1/test/land-use"

type luTest struct {
	*nePublicEnv
	t     *testing.T
	tiles *atomic.Int64
	plot  *atomic.Int64 // half side of the plot round the test point, metres
	pair  *atomic.Bool  // a second one like it, 60 m to the east
}

const luLon, luLat = 14.5, 47.6

func luTestEnv(t *testing.T, on bool) *luTest {
	env := &luTest{nePublicEnv: chgTestEnv(t), t: t, tiles: &atomic.Int64{}, plot: &atomic.Int64{}, pair: &atomic.Bool{}}
	env.plot.Store(25)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		env.tiles.Add(1)
		var z, x, y int
		fmt.Sscanf(r.URL.Path, "/%d/%d/%d.pbf", &z, &x, &y)
		h := float64(env.plot.Load())
		dy := h / neChgMetresLat
		dx := dy / math.Cos(luLat*math.Pi/180)
		var fs []*geojson.Feature
		for i, off := range []float64{0, 60 / h * dx} {
			if i > 0 && !env.pair.Load() {
				break
			}
			var ring orb.Ring
			for _, c := range [][2]float64{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}, {-1, -1}} {
				fx, fy := neLUTileXY(luLon+off+c[0]*dx, luLat+c[1]*dy)
				// clipped to the tile, as the real ones are
				ring = append(ring, orb.Point{math.Round(max(0, min(1, fx-float64(x))) * 65536), math.Round(max(0, min(1, fy-float64(y))) * 65536)})
			}
			f := geojson.NewFeature(orb.Polygon{ring})
			f.Properties = geojson.Properties{"kg": "99001", "gnr": fmt.Sprintf("1/%d", i+1)}
			fs = append(fs, f)
		}
		b, _ := mvt.Marshal(mvt.Layers{{Name: "gst", Version: 2, Extent: 65536, Features: fs}})
		w.Write(b)
	}))
	neRateMu.Lock() // the uploads of the other tests are not ours
	clear(neRateBuckets)
	neRateMu.Unlock()
	url, dir := neLUTileURL, neLUDir
	neLUTileURL, neLUDir = srv.URL+"/%d/%d/%d.pbf", filepath.Join(t.TempDir(), "landuse")
	neLU, neLUPlace = &neLUStoreT{}, &neLUPlaceT{}
	luReads(t, "2026-10-01T08:00:00Z", "2026-12-20T08:00:00Z")
	neLUOnce.Do(func() {})
	neLULiveConfig("", "", "")
	if on {
		neLUConfig(luTestPath, "sender-a,sender-a:sender-token-0123456789", "reader-a,reader-t:reader-token-0123456789,short:abc")
	} else {
		neLUConfig("", "", "")
	}
	t.Cleanup(func() {
		srv.Close()
		neLUTileURL, neLUDir = url, dir
		neLU, neLUPlace = &neLUStoreT{}, &neLUPlaceT{}
		neLUConfig("", "", "")
		neLULiveConfig("", "", "")
	})
	return env
}

func luItem(id string, set map[string]interface{}) map[string]interface{} {
	m := map[string]interface{}{"id": id, "op": "put", "lon": luLon, "lat": luLat, "precision": "parcel", "title": "Plot 77/7, Invented Lane 5", "title_plain": "Invented <title> & co", "object_type": "wohngebaeude", "matter": "m1", "phase": "applied",
		"change": "new", "scale": "klein", "applicant_type": "invented-kind", "doc_date": "2026-06-10", "first_seen": "2026-06-12", "digest": "",
		"sites": []interface{}{map[string]interface{}{"kind": "plot", "lon": luLon, "lat": luLat, "area_m2": 2500, "exact": true}}}
	for k, v := range set {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	n := map[string]interface{}{}
	d.Decode(&n)
	n["digest"] = neLUDigest(n)
	return n
}

func (e *luTest) post(idem string, items ...map[string]interface{}) (int, neLUAnswer) {
	e.t.Helper()
	b, _ := json.Marshal(map[string]interface{}{"algo": "at-landuse-3", "source": "test", "sent_at": "2026-10-12T00:00:00Z", "items": items})
	rr := e.do("POST", "/contrib"+luTestPath, b, "X-Exedev-Source-Vm", "sender-a", "X-Idem", idem)
	var a neLUAnswer
	json.Unmarshal(rr.Body.Bytes(), &a)
	return rr.Code, a
}

func (e *luTest) ahead(q string) map[string]interface{} {
	e.t.Helper()
	for i := 0; i < 60; i++ {
		rr := e.do("GET", "/k/api/v1/ne/ahead?"+q, nil)
		if cc := rr.Header().Get("Cache-Control"); rr.Code != 200 || !strings.Contains(cc, "no-store") {
			e.t.Fatalf("ahead %s: %d %q %s", q, rr.Code, cc, rr.Body.String())
		}
		var j map[string]interface{}
		json.Unmarshal(rr.Body.Bytes(), &j)
		if j["matters"] != nil && j["places_pending"].(float64) == 0 && j["places_refreshing"].(float64) == 0 {
			return j
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.t.Fatal("still pending")
	return nil
}

func (e *luTest) area() string {
	e.t.Helper()
	const d = 0.002
	ring := fmt.Sprintf("[[[%f,%f],[%f,%f],[%f,%f],[%f,%f],[%f,%f]]]", luLon-d, luLat-d, luLon+d, luLat-d, luLon+d, luLat+d, luLon-d, luLat+d, luLon-d, luLat-d)
	rr, up := upReq(e.t, "POST", "/api/v1/ne/glyph/upload?name=a.geojson", []byte(`{"type":"Feature","properties":{},"geometry":{"type":"Polygon","coordinates":`+ring+`}}`))
	if rr.Code != 201 {
		e.t.Fatalf("upload %d", rr.Code)
	}
	return "adm=" + up["r"].(string)
}

// luReads — the chunk log of the test KG: the same rows round the test point, read on these days.
func luReads(t *testing.T, days ...string) {
	t.Helper()
	os.Remove(neChangeLogPath("99001"))
	neChangeLRU.drop("99001")
	neLURd = &neLUReadT{}
	c, _ := h3.LatLngToCell(h3.NewLatLng(luLat, luLon), 10)
	disk, _ := c.GridDisk(2)
	var its []neChangeItem
	aps := map[string]string{}
	for _, ch := range disk {
		kids, _ := ch.Children(12)
		ids := make([]uint64, 0, 49)
		for _, k := range kids {
			ids = append(ids, uint64(k))
		}
		sortU64(ids)
		var b []byte
		for _, id := range ids {
			r := make([]byte, neLURowBytes)
			binary.LittleEndian.PutUint64(r, id)
			r[8], r[15] = 255, 255
			b = append(b, r...)
		}
		ap := neAPDigest(b)
		its = append(its, neChangeItem{Chunk: neCellHex(uint64(ch)), Digest: ap, AP: ap, Rows: b})
		aps[neCellHex(uint64(ch))] = ap
	}
	for i, d := range days {
		v := neChunkVersion{Observer: "obs-a", Source: "bevdirect-0.4.0", At: d}
		var l []neChangeItem
		if l = its; i > 0 {
			l, v.Chunks = nil, aps
		}
		if err := neChangeAppend("99001", v, l); err != nil {
			t.Fatal(err)
		}
	}
}

// luGain — a confirmed gain of building area on one cell, first seen on a day.
func luGain(t *testing.T, id uint64, gain int, at ...string) {
	t.Helper()
	x := &neChgIdx{kgs: []string{"99001"}, built: time.Now()}
	lon, lat := neCellCentre(id)
	c := neChgCell{id: id, lon: int32(lon * 1e6), lat: int32(lat * 1e6), share: 255, flags: neChgConf, prev: neChgTime(at[0]), first: neChgTime(at[1]), last: neChgTime(at[1]), conf: neChgTime(at[1])}
	c.dlu[0], c.dlu[3] = int16(gain), int16(-gain)
	x.cells = []neChgCell{c}
	x.finish()
	neChgCur.Store(x)
}

// Off = nothing answers and nothing public has a word of it.
func TestLandUseOff(t *testing.T) {
	e := luTestEnv(t, false)
	want := e.do("GET", "/contrib/api/v1/no/such/path", nil).Body.String()
	for _, p := range []string{"/contrib" + luTestPath, "/api/v1/ne/ahead?adm=at", "/k/api/v1/ne/ahead?kg=99001", "/contrib/api/v1/ne/ahead?kg=99001"} {
		if rr := e.do("GET", p, nil, "X-Exedev-Source-Vm", "sender-a"); rr.Code != 404 || rr.Body.String() != want {
			t.Errorf("%s: %d %s", p, rr.Code, rr.Body.String())
		}
	}
	if code, _ := e.post("x", luItem("00001/a", nil)); code != 404 {
		t.Errorf("post while off: %d", code)
	}
	if neLUStats() != nil {
		t.Error("size line while off")
	}
	if _, err := os.Stat(neLUDir); err == nil {
		t.Error("a store while off")
	}
	if d := e.guide("/k/api/v1/docs/llm.txt"); strings.Contains(d.Body.String(), "too_early") {
		t.Error("the private guide has the part while off")
	}
	luPublicSilent(t)
}

// luPublicSilent — the public docs, the page script and the public page name none of it.
func luPublicSilent(t *testing.T) {
	t.Helper()
	pub := httptest.NewRequest("GET", "/", nil)
	docs, _ := os.ReadFile("docs/ne-change.md")
	for name, s := range map[string]string{"llm": publicLLMText(pub), "html": publicDocsHTMLText(), "script": neGlyphScript, "change doc": string(docs)} {
		s = strings.ReplaceAll(s, "land use changed", "") // the change chart's own public heading, there once a test before has loaded data
		for _, w := range []string{"ne/ahead", "Announced", "announced change", "announced land", "announced here", "land use change", "Land use change", "LANDUSE"} {
			if strings.Contains(s, w) {
				t.Errorf("%s says %q", name, w)
			}
		}
	}
}

func TestLandUseTiers(t *testing.T) {
	e := luTestEnv(t, true)
	setContributorConfigForTest([]string{"contrib-token-of-another-peer"}, []string{"other"})
	defer setContributorConfigForTest(nil, nil)
	for _, h := range [][]string{nil, {"X-Exedev-Source-Vm", "sender-b"}, {"Authorization", "Bearer contrib-token-of-another-peer"}} {
		if rr := e.do("GET", "/contrib"+luTestPath, nil, h...); rr.Code != 404 {
			t.Errorf("hello for %v: %d", h, rr.Code)
		}
	}
	if rr := e.do("GET", luTestPath, nil, "X-Exedev-Source-Vm", "sender-a"); rr.Code != 404 {
		t.Errorf("the public path answers: %d", rr.Code)
	}
	for _, p := range []string{"/api/v1/ne/ahead?kg=99001", "/contrib/api/v1/ne/ahead?kg=99001"} {
		if rr := e.do("GET", p, nil, "Authorization", "Bearer contrib-token-of-another-peer", tierHeader, "private"); rr.Code != 404 {
			t.Errorf("%s: %d", p, rr.Code)
		}
	}
	st := []string{"Authorization", "Bearer sender-token-0123456789"}
	if rr := e.do("GET", "/contrib"+luTestPath, nil, st...); rr.Code != 200 || !strings.Contains(rr.Body.String(), `"as":"sender-a"`) {
		t.Errorf("a sender's token: %d %s", rr.Code, rr.Body.String())
	}
	for _, p := range []string{"/contrib/api/v1/ne/ahead?kg=99001", "/contrib/api/v1/ne/manifest"} {
		if rr := e.do("GET", p, nil, st...); rr.Code != 404 || !strings.Contains(rr.Body.String(), "not_found") {
			t.Errorf("a sender's token opens %s: %d", p, rr.Code)
		}
	}
	var hello map[string]interface{}
	rr := e.do("GET", "/contrib"+luTestPath, nil, "X-Exedev-Source-Vm", "sender-a")
	json.Unmarshal(rr.Body.Bytes(), &hello)
	if rr.Code != 200 || hello["as"] != "sender-a" || hello["max_items"] != 100.0 || hello["max_bytes"] != 262144.0 || fmt.Sprint(hello["accepts"]) != "[at-landuse-2 at-landuse-3 at-landuse-4]" {
		t.Fatalf("hello %d %v", rr.Code, hello)
	}
	luPublicSilent(t)
}

// A reader gets the one path under /contrib, read only; nobody else gets it there.
func TestLandUseReaders(t *testing.T) {
	e := luTestEnv(t, true)
	setContributorConfigForTest([]string{"contrib-token-of-another-peer"}, []string{"other"})
	defer setContributorConfigForTest(nil, nil)
	centre, _ := h3.LatLngToCell(h3.NewLatLng(luLat, luLon), 12)
	luGain(t, uint64(centre), 120, "2026-10-01T00:00:00Z", "2026-12-09T00:00:00Z")
	p := "/contrib/api/v1/ne/ahead?" + e.area()
	vm, tok := []string{"X-Exedev-Source-Vm", "reader-a"}, []string{"Authorization", "Bearer reader-token-0123456789"}
	for _, h := range [][]string{vm, tok} {
		rr := e.do("GET", p, nil, h...)
		if rr.Code != 200 || !strings.Contains(rr.Header().Get("Cache-Control"), "no-store") {
			t.Errorf("%v: %d %s", h, rr.Code, rr.Body.String())
		}
		if rr := e.do("POST", p, []byte("{}"), h...); rr.Code != 404 {
			t.Errorf("%v writes: %d", h, rr.Code)
		}
		for _, o := range []string{"/contrib" + luTestPath, "/contrib/api/v1/ne/manifest", "/contrib/api/v1/ne/reports", "/api/v1/ne/ahead?kg=99001"} {
			if rr := e.do("GET", o, nil, h...); rr.Code != 404 {
				t.Errorf("%v opens %s: %d", h, o, rr.Code)
			}
		}
		req := httptest.NewRequest("GET", "/k/api/v1/ne/ahead?kg=99001", nil) // e.do would put its own token
		req.Header.Set(h[0], h[1])
		rr = httptest.NewRecorder()
		e.h.ServeHTTP(rr, req)
		if rr.Code != 404 || !strings.Contains(rr.Body.String(), "not_found") {
			t.Errorf("%v opens the private prefix: %d", h, rr.Code)
		}
	}
	for _, h := range [][]string{nil, {"X-Exedev-Source-Vm", "sender-a"}, {"X-Exedev-Source-Vm", "reader-t"}, {"X-Exedev-Source-Vm", "short"},
		{"Authorization", "Bearer abc"}, {"Authorization", "Bearer contrib-token-of-another-peer"}} {
		if rr := e.do("GET", p, nil, h...); rr.Code != 404 || !strings.Contains(rr.Body.String(), "not_found") {
			t.Errorf("%v reads: %d", h, rr.Code)
		}
	}
}

func TestLandUseProtocol(t *testing.T) {
	e := luTestEnv(t, true)
	a, bad := luItem("00001/a", nil), luItem("00001/b", nil)
	bad["title"] = "changed after the digest"
	far := luItem("00001/c", map[string]interface{}{"lon": 2.0})
	code, r := e.post("k1", a, bad, far, map[string]interface{}{"id": "../../x"})
	if code != 200 || len(r.Stored) != 1 || r.Rejected["00001/b"] != "digest" || r.Rejected["00001/c"] != "position" || r.Rejected["#3"] != "id" {
		t.Fatalf("%d %+v", code, r)
	}
	if _, again := e.post("k1", a, bad, far, map[string]interface{}{"id": "../../x"}); len(again.Stored) != 1 { // the first answer, not "unchanged"
		t.Fatalf("repeat: %+v", again)
	}
	if _, r = e.post("k2", a); len(r.Unchanged) != 1 {
		t.Fatalf("same digest: %+v", r)
	}
	disk, _ := os.ReadFile(filepath.Join(neLUDir, "00001.jsonl"))
	if !strings.Contains(string(disk), "00001/a") || strings.Contains(string(disk), "invented-kind") || strings.Contains(string(disk), "77/7") || strings.Contains(string(disk), "Lane") {
		t.Fatalf("on disk: %s", disk)
	}
	neLU = &neLUStoreT{} // a restart
	if l, err := neLU.all(); err != nil || len(l) != 1 || l[0].Title != "Invented <title> & co" {
		t.Fatalf("after a restart: %v %v", l, err)
	}
	many := make([]map[string]interface{}, 101)
	for i := range many {
		many[i] = map[string]interface{}{"id": fmt.Sprintf("00001/%d", i), "op": "retract", "reason": "withdrawn"}
	}
	if code, _ = e.post("k3", many...); code != 413 {
		t.Fatalf("101 items: %d", code)
	}
	if code, _ = e.post("k4", luItem("00001/big", map[string]interface{}{"title": strings.Repeat("x", 300<<10)})); code != 413 {
		t.Fatalf("300 KB: %d", code)
	}
}

func TestLandUseJoin(t *testing.T) {
	e := luTestEnv(t, true)
	area := e.area()
	centre, _ := h3.LatLngToCell(h3.NewLatLng(luLat, luLon), 12)
	e.post("j1", luItem("00001/a", nil), luItem("00001/b", map[string]interface{}{"doc_date": "2026-11-20", "deadline": "2999-01-31"}),
		luItem("00002/c", map[string]interface{}{"matter": "m2", "precision": "gemeinde", "sites": []interface{}{}}))
	luGain(t, uint64(centre), 120, "2026-10-01T00:00:00Z", "2026-12-09T00:00:00Z")
	j := e.ahead(area + "&sketch=1&cells=1")
	if j["total"] != 1.0 || j["place_not_exact_n"] != 1.0 {
		t.Fatalf("%v", j)
	}
	m := j["matters"].([]interface{})[0].(map[string]interface{})
	arr, _ := m["arrived"].(map[string]interface{})
	if m["state"] != "arrived" || m["fit"] != "strong" || m["documents_n"] != 2.0 || m["first_document"] != "2026-06-10" || m["place_from"] != "live cadastre" || arr["building_gain_m2"] != 120.0 {
		t.Fatalf("%v", m)
	}
	if l := arr["lag_days"].([]interface{}); l[0] != 113.0 || l[1] != 182.0 {
		t.Fatalf("lag %v", l)
	}
	// 50 × 50 m: the shares add up to the plot
	if a := m["sites_area_m2"].(float64); math.Abs(a-2500) > 75 {
		t.Fatalf("plot area by shares %v", a)
	}
	c := m["cells"].(map[string]interface{})
	if len(c["ids"].([]interface{})) != len(c["share"].([]interface{})) || len(c["ids"].([]interface{})) < 8 {
		t.Fatalf("cells %v", c)
	}
	if s := m["sketch"].(map[string]interface{}); len(s["announced"].([]interface{})) == 0 || len(s["confirmed"].([]interface{})) != 1 {
		t.Fatalf("sketch %v", s)
	}
	if b, _ := json.Marshal(j); strings.Contains(string(b), "99001/1/1") || strings.Contains(string(b), "77/7") || strings.Contains(string(b), "Lane") || strings.Contains(string(b), "applicant") {
		t.Fatal("the answer carries a plot's number or an applicant")
	}
	// seen before the first document, or too small, or only a candidate: not arrived
	for _, x := range []func(){
		func() { luGain(t, uint64(centre), 120, "2026-09-01T00:00:00Z", "2026-10-05T00:00:00Z") },
		func() { luGain(t, uint64(centre), 5, "2026-10-01T00:00:00Z", "2026-12-09T00:00:00Z") },
		func() { luGain(t, uint64(centre), -120, "2026-10-01T00:00:00Z", "2026-12-09T00:00:00Z") },
	} {
		if x(); e.ahead(area)["by_state"].(map[string]interface{})["next_date"] != 1.0 {
			t.Fatalf("%v", e.ahead(area)["by_state"])
		}
	}
	// a removal arrives as a loss
	e.post("j2", luItem("00001/a", map[string]interface{}{"change": "remove"}), map[string]interface{}{"id": "00001/b", "op": "retract", "reason": "withdrawn"})
	if e.ahead(area)["by_state"].(map[string]interface{})["arrived"] != 1.0 {
		t.Fatalf("removal: %v", e.ahead(area))
	}
	// the live plot shrank since: said, and weak or strong by what is there now
	e.plot.Store(12)
	neLUPlace = &neLUPlaceT{}
	if m = e.ahead(area)["matters"].([]interface{})[0].(map[string]interface{}); m["plot"] != "smaller now than announced" {
		t.Fatalf("shrunk: %v", m)
	}
	if rr := e.do("GET", "/k/api/v1/ne/ahead?adm=at", nil); rr.Code != 400 {
		t.Fatalf("the whole country: %d", rr.Code)
	}
}

// The sender's cells answer at once, in the columns of the NE rows; the live plot takes over.
func TestLandUseSentCells(t *testing.T) {
	e := luTestEnv(t, true)
	area := e.area()
	c, _ := h3.LatLngToCell(h3.NewLatLng(luLat, luLon), 12)
	site := map[string]interface{}{"lon": luLon, "lat": luLat, "area_m2": 200, "exact": true, "cells": []string{c.String()}, "share": []int{128}}
	e.post("s1", luItem("00001/a", map[string]interface{}{"sites": []interface{}{site}}))
	luGain(t, uint64(c), 120, "2026-10-01T00:00:00Z", "2026-12-09T00:00:00Z")
	neLUPlace.mu.Lock()
	neLUPlace.workers = 2 // the live side is held up
	neLUPlace.mu.Unlock()
	var j map[string]interface{}
	for i := 0; i < 40 && j["matters"] == nil; i++ {
		json.Unmarshal(e.do("GET", "/k/api/v1/ne/ahead?"+area, nil).Body.Bytes(), &j)
	}
	m := j["matters"].([]interface{})[0].(map[string]interface{})
	if j["pending"] != true || j["places_refreshing"] != 1.0 || m["state"] != "arrived" || !strings.HasPrefix(m["place_from"].(string), "sender") || m["cells_n"] != 1.0 {
		t.Fatalf("%v", j)
	}
	neLUPlace.mu.Lock()
	neLUPlace.workers = 0
	neLUPlace.mu.Unlock()
	if m = e.ahead(area)["matters"].([]interface{})[0].(map[string]interface{}); m["place_from"] != "live cadastre" || m["cells_n"].(float64) < 5 {
		t.Fatalf("%v", m)
	}
	b, err := json.Marshal(neLUSite{Cells: []h3.Cell{c}, Share: neLUU8s{128}})
	if want := `"cells":["` + c.String() + `"],"share":[128]`; err != nil || !strings.Contains(string(b), want) {
		t.Fatalf("stored form %s", b)
	}
}

// A deletion takes the item, the files, the extent, a read under way and the remembered answers.
func TestLandUseDeletion(t *testing.T) {
	e := luTestEnv(t, true)
	area := e.area()
	e.post("d1", luItem("00001/a", nil))
	if e.ahead(area)["total"] != 1.0 || neLUPlace.stats()["extents"] != 1 {
		t.Fatal("not there to begin with")
	}
	if _, r := e.post("d2", map[string]interface{}{"id": "00001/a", "op": "retract", "reason": "removed"}); len(r.Retracted) != 1 {
		t.Fatalf("%+v", r)
	}
	if j := e.ahead(area); j["total"] != 0.0 || j["place_not_exact_n"] != 0.0 {
		t.Fatalf("still answered: %v", j)
	}
	if st := neLUPlace.stats(); st["extents"] != 0 || st["cells"] != 0 || st["tiles"] != 0 || st["queued"] != 0 {
		t.Fatalf("places: %v", st)
	}
	if fs, _ := os.ReadDir(neLUDir); len(fs) != 0 {
		t.Fatalf("files left: %v", fs)
	}
	for _, x := range neLU.idem {
		if strings.Contains(string(x.out), "stored\":[\"00001/a") {
			t.Fatal("a remembered answer names it as stored")
		}
	}
	neAreaMu.Lock()
	for k, a := range neAreaKept {
		if s := fmt.Sprintf("%v", a.ans.out); strings.Contains(s, "Invented") {
			t.Errorf("kept flight %s holds it", k)
		}
	}
	neAreaMu.Unlock()
	// a neighbour in the same file stays
	e.post("d3", luItem("00001/a", nil), luItem("00001/b", map[string]interface{}{"matter": "m2", "title_plain": "The other one"}))
	e.post("d4", map[string]interface{}{"id": "00001/a", "op": "retract", "reason": "removed"})
	b, _ := os.ReadFile(filepath.Join(neLUDir, "00001.jsonl"))
	if strings.Contains(string(b), "00001/a") || !strings.Contains(string(b), "The other one") {
		t.Fatalf("file: %s", b)
	}
	// forgotten while its plot is being read: the result is dropped
	k := neLUPtOf(luLon+0.0001, luLat)
	neLUPlace.get([]neLUPt{k})
	neLUPlace.forget([]neLUPt{k})
	for i := 0; i < 100; i++ {
		neLUPlace.mu.Lock()
		w := neLUPlace.workers
		neLUPlace.mu.Unlock()
		if w == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if neLUPlace.ext[k] != nil {
		t.Fatal("a read under way brought it back")
	}
}

// The table reads the digest before the sighting from the derived file and from the log alike.
func TestNEChgPrev(t *testing.T) {
	chgTestEnv(t)
	at12, _ := h3.LatLngToCell(h3.NewLatLng(luLat, luLon), 12)
	chunk := h3Parent(uint64(at12), 10)
	kids, _ := h3.Cell(chunk).Children(12)
	ids := make([]uint64, 0, 49)
	for _, k := range kids {
		ids = append(ids, uint64(k))
	}
	sortU64(ids)
	for i, at := range []string{"2026-10-01T08:00:00Z", "2026-11-05T08:00:00Z"} {
		var b []byte
		for _, id := range ids {
			r := make([]byte, neLURowBytes)
			binary.LittleEndian.PutUint64(r, id)
			r[8], r[15] = 255, 255
			if i == 1 && id == uint64(at12) {
				r[12], r[15] = 60, 195
			}
			b = append(b, r...)
		}
		ap := neAPDigest(b)
		if err := neChangeAppend("99001", neChunkVersion{Observer: "obs-a", Source: "bevdirect-0.4.0", At: at}, []neChangeItem{{Chunk: neCellHex(chunk), Digest: ap, AP: ap, Rows: b}}); err != nil {
			t.Fatal(err)
		}
	}
	os.Remove(neFilePath("99001", neChangeDerived))
	a, _, _ := neChgOfKG("99001")
	neChangeSummaryOf("99001")
	b, _, _ := neChgOfKG("99001")
	if len(a) != 1 || len(b) != 1 || a[0] != b[0] || neChgStamp(a[0].prev) != "2026-10-01T08:00:00Z" || neChgStamp(a[0].first) != "2026-11-05T08:00:00Z" || a[0].cand[0] <= 0 {
		t.Fatalf("log %+v\nfile %+v", a, b)
	}
}

// Every version hello lists is taken by the post, 4 with its sites; another is not.
func TestLandUseVersions(t *testing.T) {
	e := luTestEnv(t, true)
	for i, algo := range append([]string{"at-landuse-1", "at-landuse-5", ""}, neLUAccepts...) {
		it := luItem(fmt.Sprintf("00001/v%d", i), map[string]interface{}{"truncated": true})
		b, _ := json.Marshal(map[string]interface{}{"algo": algo, "items": []interface{}{it}})
		rr := e.do("POST", "/contrib"+luTestPath, b, "X-Exedev-Source-Vm", "sender-a")
		want := 200
		if i < 3 {
			want = 400
		}
		if rr.Code != want || want == 200 && !strings.Contains(rr.Body.String(), `"stored":["00001/v`) {
			t.Errorf("%q: %d %s", algo, rr.Code, rr.Body.String())
		}
	}
	if l, _ := neLU.all(); len(l) != 3 || len(l[0].Sites) != 1 || !l[0].Truncated {
		t.Fatalf("stored %+v", l)
	}
}

func (e *luTest) guide(path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.Header.Set("Authorization", "Bearer "+e.tok)
	rr := httptest.NewRecorder()
	tierMiddleware(http.HandlerFunc(servePublicLLM)).ServeHTTP(rr, r)
	if rr.Code != 200 {
		e.t.Errorf("%s: %d", path, rr.Code)
	}
	return rr
}

func (e *luTest) one(q string) map[string]interface{} {
	e.t.Helper()
	j := e.ahead(q)
	if j["total"] != 1.0 {
		e.t.Fatalf("one matter wanted: %v", j)
	}
	return j["matters"].([]interface{})[0].(map[string]interface{})
}

func TestLandUseStates(t *testing.T) {
	type M = map[string]interface{}
	const seen = "2026-12-09T00:00:00Z"
	e := luTestEnv(t, true)
	area := e.area() // one upload for all: their number is limited
	rez := func(day string) M {
		return M{"change": "status", "object_type": "widmung", "doc_date": day, "zone_from_class": "gruenland", "zone_to_class": "bauland_wohnen"}
	}
	with := func(a, b M) M {
		o := M{}
		for k, v := range a {
			o[k] = v
		}
		for k, v := range b {
			o[k] = v
		}
		return o
	}
	for name, c := range map[string]struct {
		docs    []M
		gain    int
		state   string
		expects interface{}
	}{
		"farmland to building land, 400 days": {[]M{rez("2025-11-04")}, 120, "arrived", "building_gain"},
		"the same after 300 days":             {[]M{rez("2026-02-12")}, 120, "too_early", "building_gain"},
		"365 days to the day":                 {[]M{rez("2025-12-09")}, 120, "arrived", "building_gain"},
		"building land to farmland":           {[]M{with(rez("2025-01-10"), M{"zone_from_class": "bauland_wohnen", "zone_to_class": "gruenland"})}, 120, "other", nil},
		"building land to building land":      {[]M{with(rez("2025-01-10"), M{"zone_from_class": "bauland_misch"})}, 120, "other", nil},
		"one class missing":                   {[]M{with(rez("2025-01-10"), M{"zone_from_class": ""})}, 120, "other", nil},
		"class missing, an older one says":    {[]M{rez("2025-01-10"), with(rez("2025-03-10"), M{"zone_to_class": ""})}, 120, "arrived", "building_gain"},
		"alter, an older one says":            {[]M{{"doc_date": "2025-01-10"}, {"change": "alter", "doc_date": "2025-03-10"}}, 120, "arrived", "building_gain"},
		"only alter":                          {[]M{{"change": "alter", "doc_date": "2025-01-10"}}, 120, "other", nil},
		"solar field":                         {[]M{{"object_type": "photovoltaik", "doc_date": "2025-01-10"}}, 120, "other", nil},
		"building, 119 days":                  {[]M{{"doc_date": "2026-08-12"}}, 120, "too_early", "building_gain"},
		"building, 120 days":                  {[]M{{"doc_date": "2026-08-11"}}, 120, "arrived", "building_gain"},
		"paper after the change":              {[]M{{"doc_date": "2026-12-20"}}, 120, "too_early", "building_gain"},
		"removal":                             {[]M{{"change": "remove", "doc_date": "2026-10-01"}}, -120, "arrived", "building_loss"},
		"removal, but a gain":                 {[]M{{"change": "remove", "doc_date": "2026-10-01"}}, 120, "waiting", "building_loss"},
		"undated":                             {[]M{{"doc_date": "", "first_seen": "2020-01-01", "date": "2020-01-01"}}, 120, "other", "building_gain"},
		"dated in the future":                 {[]M{{"doc_date": "2999-01-01"}}, 120, "other", "building_gain"},
		"posted_from stands in":               {[]M{{"doc_date": "2999-01-01", "posted_from": "2025-01-10"}}, 120, "arrived", "building_gain"},
		"deadline before too early":           {[]M{with(rez("2026-02-12"), M{"deadline": "2999-01-31"})}, 120, "next_date", "building_gain"},
		"nothing changed":                     {[]M{rez("2025-01-10")}, 3, "waiting", "building_gain"},
	} {
		t.Run(name, func(t *testing.T) {
			e.t = t
			neLU = &neLUStoreT{}
			os.RemoveAll(neLUDir)
			var its []map[string]interface{}
			for i, d := range c.docs {
				its = append(its, luItem(fmt.Sprintf("00001/%d", i), d))
			}
			e.post("s", its...)
			id, _ := h3.LatLngToCell(h3.NewLatLng(luLat, luLon), 12)
			luGain(t, uint64(id), c.gain, "2026-12-01T00:00:00Z", seen)
			m := e.one(area)
			if m["state"] != c.state || m["expects"] != c.expects {
				t.Fatalf("%v, expects %v", m["state"], m["expects"])
			}
			j := e.ahead(area + "&state=" + c.state)
			by := j["by_state"].(map[string]interface{})
			if j["total"] != 1.0 || len(by) != 6 || by[c.state] != 1.0 {
				t.Fatalf("filter and counts: %v %v", j["total"], by)
			}
		})
	}
}

// One register change under two matters is one arrival; plots of another size fit weakly.
func TestLandUseShared(t *testing.T) {
	e := luTestEnv(t, true)
	area := e.area()
	id, _ := h3.LatLngToCell(h3.NewLatLng(luLat, luLon), 12)
	luGain(t, uint64(id), 120, "2026-12-01T00:00:00Z", "2026-12-09T00:00:00Z")
	site := func(dx, a float64) map[string]interface{} {
		return map[string]interface{}{"kind": "plot", "lon": luLon + dx, "lat": luLat, "area_m2": a, "exact": true}
	}
	e.post("a", luItem("00001/a", map[string]interface{}{"matter": "wide", "doc_date": "2025-01-01", "sites": []interface{}{site(0, 2500), site(0.0001, 2500)}}),
		luItem("00001/b", map[string]interface{}{"matter": "late", "doc_date": "2026-02-01"}),
		luItem("00001/c", map[string]interface{}{"matter": "early", "doc_date": "2026-01-01"}))
	j := e.ahead(area)
	if j["total"] != 3.0 || j["by_state"].(map[string]interface{})["arrived"] != 1.0 || j["same_change_n"] != 2.0 {
		t.Fatalf("%v", j)
	}
	for _, x := range j["matters"].([]interface{}) {
		m := x.(map[string]interface{})
		if want := map[string]interface{}{"wide": "early", "late": "early", "early": nil}[m["matter"].(string)]; m["same_change_as"] != want {
			t.Errorf("%v: %v", m["matter"], m["same_change_as"])
		}
	}
	if j = e.ahead(area + "&state=arrived"); j["total"] != 1.0 {
		t.Fatalf("state=arrived: %v", j["total"])
	}
	e.post("b", luItem("00001/a", map[string]interface{}{"op": "put", "matter": "early", "doc_date": "2026-01-01"}), map[string]interface{}{"id": "00001/b", "op": "retract", "reason": "withdrawn"})
	for half, c := range map[int64]struct {
		said float64
		fit  string
		plot interface{}
	}{50: {900, "weak", "another size than announced"}, 25: {2400, "strong", nil}, 24: {0, "weak", "size not checked"}, 12: {2500, "weak", "smaller now than announced"}, 5: {180, "strong", nil}} {
		e.plot.Store(half)
		neLUPlace = &neLUPlaceT{}
		e.post(fmt.Sprint("c", half), luItem("00001/a", map[string]interface{}{"sites": []interface{}{site(0, c.said)}}), map[string]interface{}{"id": "00001/c", "op": "retract", "reason": "removed"})
		if m := e.one(area); half == 50 && m["sites_area_m2"].(float64) < 9000 || m["fit"] != c.fit || m["plot"] != c.plot {
			t.Errorf("half side %d: fit %v plot %v area %v", half, m["fit"], m["plot"], m["sites_area_m2"])
		}
	}
	e.plot.Store(25)
	neLUPlace = &neLUPlaceT{}
	e.post("d", luItem("00001/a", map[string]interface{}{"truncated": true, "title_plain": ""}))
	if m := e.one(area); m["fit"] != "weak" || m["truncated"] != true || m["title"] != nil || m["object_type"] != "wohngebaeude" {
		t.Fatalf("cut: %v", m)
	}
}

// API only: the page is the same in the private tier, switched on, and has no word of it.
func TestLandUseNoPage(t *testing.T) {
	luTestEnv(t, true)
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set(tierHeader, "private")
	rr := httptest.NewRecorder()
	servePublicDocs(rr, r)
	for _, w := range []string{"ne/ahead", "Announced", "ngMore"} {
		if rr.Code != 200 || strings.Contains(rr.Body.String(), w) {
			t.Errorf("%d, the private page says %q", rr.Code, w)
		}
	}
}

// The private guide tells of the states; this route does not offer the whole country.
func TestLandUseGuide(t *testing.T) {
	e := luTestEnv(t, true)
	d := e.guide("/k/api/v1/docs/llm.txt")
	for _, w := range []string{"arrived", "next_date", "too_early", "other", "not_compared", "waiting", "365", "120", "60", "plot by plot", "release"} {
		if !strings.Contains(d.Body.String()[max(0, d.Body.Len()-7000):], w) {
			t.Errorf("the private guide lacks %q", w)
		}
	}
	if !strings.Contains(d.Header().Get("Cache-Control"), "no-store") {
		t.Errorf("cache: %q", d.Header().Get("Cache-Control"))
	}
	if p := e.guide("/api/v1/docs/llm.txt").Body.String(); strings.Contains(p, "too_early") || strings.Contains(p, "ne/ahead") {
		t.Error("the public guide has it")
	}
	for _, q := range []string{"", "?adm=at", "?adm=%21", "?x=1"} {
		if rr := e.do("GET", "/k/api/v1/ne/ahead"+q, nil); rr.Code != 400 || strings.Contains(rr.Body.String(), "adm=at") {
			t.Errorf("%q: %d %s", q, rr.Code, rr.Body.String())
		}
	}
}

// Two plots side by side: what the text says of each, what is expected, what arrives where.
func TestLandUsePlots(t *testing.T) {
	type M = map[string]interface{}
	e := luTestEnv(t, true)
	area := e.area()
	e.plot.Store(20)
	e.pair.Store(true) // the second plot begins 60 m to the east
	east := 60 / (neChgMetresLat * math.Cos(luLat*math.Pi/180))
	site := func(n int, set M) M {
		o := M{"kind": "parcel", "lon": luLon + float64(n)*east, "lat": luLat, "area_m2": 1600, "exact": true}
		for k, v := range set {
			if o[k] = v; v == nil {
				delete(o, k)
			}
		}
		return o
	}
	cls := func(from, to string) M { return M{"role": "changes", "zone_from_class": from, "zone_to_class": to} }
	doc := func(day, from, to string, sites ...interface{}) M {
		return M{"change": "status", "object_type": "widmung", "doc_date": day, "zone_from_class": from, "zone_to_class": to, "sites": sites}
	}
	up, back := cls("gruenland", "bauland"), cls("bauland_wohnen", "gruenland")
	cell := func(n int) uint64 {
		c, _ := h3.LatLngToCell(h3.NewLatLng(luLat, luLon+float64(n)*east), 12)
		return uint64(c)
	}
	for name, c := range map[string]struct {
		docs  []M
		on    int // the plot with the gain
		gain  int
		state string
		kinds string // of the two plots, * = not stated, - = nothing
		check func(m M) bool
	}{
		"opposite ways, gain where it is expected": {[]M{doc("2025-01-10", "bauland_wohnen", "gruenland", site(0, up), site(1, back))}, 0, 120, "arrived", "rezoning -", nil},
		"opposite ways, gain on the other":         {[]M{doc("2025-01-10", "gruenland", "bauland_wohnen", site(0, up), site(1, back))}, 1, 120, "waiting", "rezoning -", nil},
		"a role without classes":                   {[]M{doc("2025-01-10", "gruenland", "bauland_wohnen", site(0, M{"role": "changes"}))}, 0, 120, "other", "*", func(m M) bool { return m["not_checked"] == "not stated" && m["expects"] == nil }},
		"the other one has a role":                 {[]M{doc("2025-01-10", "gruenland", "bauland_wohnen", site(0, nil), site(1, up))}, 0, 120, "waiting", "* rezoning", nil},
		"one class only":                           {[]M{doc("2025-01-10", "gruenland", "bauland_wohnen", site(0, M{"zone_to_class": "bauland"}))}, 0, 120, "other", "*", nil},
		"no role anywhere, as before":              {[]M{doc("2025-01-10", "gruenland", "bauland", site(0, nil), site(1, nil))}, 1, 120, "arrived", "rezoning rezoning", func(m M) bool { return m["zone_to_class"] == "bauland" && m["min_lag_days"] == 365.0 }},
		"left open: the older pair is no answer":   {[]M{doc("2025-01-10", "gruenland", "bauland_misch", site(0, nil)), doc("2025-02-10", "", "", site(0, nil), site(1, up))}, 0, 120, "waiting", "* rezoning", nil},
		"left open: the older plot classes are":    {[]M{doc("2025-01-10", "", "", site(0, up)), doc("2025-02-10", "", "", site(0, M{"role": "changes"}))}, 0, 120, "arrived", "rezoning", nil},
		"a later paper of another plot":            {[]M{doc("2025-01-10", "gruenland", "bauland_misch", site(0, nil)), doc("2025-02-10", "bauland_misch", "gruenland", site(1, nil))}, 0, 120, "arrived", "rezoning -", nil},
		"a later paper without a place":            {[]M{doc("2025-01-10", "gruenland", "bauland_misch", site(0, nil)), {"change": "new", "object_type": "photovoltaik", "sites": []interface{}{}}}, 0, 120, "other", "-", func(m M) bool { return m["not_checked"] == "nothing expected" }},
		"contradiction on one plot":                {[]M{doc("2025-01-10", "gruenland", "bauland", site(0, up), site(0, back))}, 0, 120, "other", "*", nil},
		"release": {[]M{doc("2025-01-10", "vorbehalt", "bauland_wohnen", site(0, nil))}, 0, 120, "arrived", "release", func(m M) bool {
			return m["expects"] == "building_gain" && m["expected"].([]interface{})[0].(M)["label"] == "zur Bebauung freigegeben"
		}},
		"an address: size not checked": {[]M{doc("2025-01-10", "gruenland", "bauland", site(0, M{"kind": "address", "area_m2": nil}))}, 0, 120, "arrived", "rezoning", func(m M) bool { return m["fit"] == "weak" && m["plot"] == "size not checked" }},
		"a part, and no more than it": {[]M{doc("2025-01-10", "gruenland", "bauland", site(0, M{"role": "changes", "zone_from_class": "gruenland", "zone_to_class": "bauland", "part_m2": 300}))}, 0, 120, "arrived", "rezoning", func(m M) bool {
			return m["fit"] == "strong" && m["part"] == "part of a larger parcel" && m["expected"].([]interface{})[0].(M)["part_m2"] == 300.0
		}},
		"more than the part":            {[]M{doc("2025-01-10", "gruenland", "bauland", site(0, M{"role": "changes", "zone_from_class": "gruenland", "zone_to_class": "bauland", "part_m2": 100}))}, 0, 220, "arrived", "rezoning", func(m M) bool { return m["fit"] == "weak" && m["more_than_part"] == true }},
		"the item's area is not used":   {[]M{func() M { d := doc("2025-01-10", "gruenland", "bauland", site(0, nil)); d["area_m2"] = 90000; return d }()}, 0, 120, "arrived", "rezoning", func(m M) bool { return m["fit"] == "strong" && m["part"] == nil }},
		"building here, rezoning there": {[]M{doc("2025-01-10", "gruenland", "bauland", site(0, nil), site(1, nil)), {"doc_date": "2026-08-01", "sites": []interface{}{site(0, nil)}}}, 1, 120, "arrived", "building rezoning", func(m M) bool { return m["min_lag_days"] == nil }},
		"only a draft": {[]M{func() M {
			d := doc("2025-01-10", "gruenland", "bauland", site(0, nil))
			d["phase"] = "plan_draft"
			return d
		}()}, 0, 120, "arrived", "rezoning", func(m M) bool { return m["standing"] == "announced" }},
		"a hearing, nothing expected": {[]M{{"change": "alter", "hearing_at": "2999-01-31", "sites": []interface{}{site(0, nil)}}}, 0, 120, "next_date", "*", nil},
	} {
		t.Run(name, func(t *testing.T) {
			e.t = t
			neLU, neLUPlace = &neLUStoreT{}, &neLUPlaceT{}
			os.RemoveAll(neLUDir)
			var its []map[string]interface{}
			for i, d := range c.docs {
				its = append(its, luItem(fmt.Sprintf("00001/%d", i), d))
			}
			if _, r := e.post("s", its...); len(r.Rejected) > 0 {
				t.Fatalf("%v", r)
			}
			luGain(t, cell(c.on), c.gain, "2026-12-01T00:00:00Z", "2026-12-09T00:00:00Z")
			l, _ := neLU.all()
			now := neAheadDay("2026-12-31")
			on, _ := neAheadMatters(l, now)[0].read()
			var got []string
			for _, x := range on {
				switch {
				case !x.said:
					got = append(got, "*")
				case x.kind == "":
					got = append(got, "-")
				default:
					got = append(got, x.kind)
				}
			}
			sort.Strings(got)
			want := strings.Fields(c.kinds)
			sort.Strings(want)
			j := e.ahead(area)
			m := j["matters"].([]interface{})[0].(M)
			if m["state"] != c.state || fmt.Sprint(got) != fmt.Sprint(want) || c.check != nil && !c.check(m) {
				t.Fatalf("plots %v, %v", got, m)
			}
			if bk := j["by_kind"].(M); len(bk) != 3 || bk["loss"] != nil {
				t.Fatalf("by_kind %v", bk)
			}
			if name == "building here, rezoning there" && (j["by_kind"].(M)["rezoning"].(M)["arrived"] != 1.0 || j["by_kind"].(M)["building"].(M)["waiting"] != 1.0) {
				t.Fatalf("by_kind %v", j["by_kind"])
			}
			if name == "release" && (j["by_kind"].(M)["release"].(M)["arrived"] != 1.0 || j["by_kind"].(M)["rezoning"].(M)["arrived"] != 0.0) {
				t.Fatalf("by_kind %v", j["by_kind"])
			}
		})
	}
}

// Fields and values nobody here knows never refuse an item; back and gone again leaves nothing.
func TestLandUseNewFields(t *testing.T) {
	type M = map[string]interface{}
	e := luTestEnv(t, true)
	area := e.area()
	odd := luItem("00001/a", M{"invented_field": M{"b": []interface{}{1.50, "<&>"}, "a": nil}, "change": "invented-change", "phase": strings.Repeat("ü", 60), "zone_to_class": "invented",
		"sites": []interface{}{M{"kind": strings.Repeat("k", 90), "lon": luLon, "lat": luLat, "exact": true, "area_m2": 2500, "role": "invented-role", "part_m2": "many", "zone_from_class": 7, "zone_to_class": "bauland", "invented": M{"x": 1e3}}}})
	delete(odd, "title")
	delete(odd, "applicant_type")
	odd["digest"] = neLUDigest(odd)
	if _, r := e.post("n1", odd); len(r.Stored) != 1 {
		t.Fatalf("%+v", r)
	}
	if m := e.one(area); m["state"] != "other" || m["title"] != "Invented <title> & co" {
		t.Fatalf("%v", m)
	}
	changed := luItem("00001/a", M{"title_plain": "Second wording"})
	e.post("n2", changed)
	if b, _ := os.ReadFile(filepath.Join(neLUDir, "00001.jsonl")); strings.Contains(string(b), "Invented") || e.one(area)["title"] != "Second wording" {
		t.Fatalf("the old wording stays: %s", b)
	}
	// out, back, and out again under the very same X-Idem and body
	out := M{"id": "00001/a", "op": "retract", "reason": "withdrawn"}
	for i := 0; i < 2; i++ {
		if _, r := e.post("same-out", out); len(r.Retracted) != 1 || e.ahead(area)["total"] != 0.0 {
			t.Fatalf("round %d: %+v", i, r)
		}
		if fs, _ := os.ReadDir(neLUDir); len(fs) != 0 {
			t.Fatalf("round %d: files left", i)
		}
		if _, r := e.post("same-in", changed); len(r.Stored) != 1 || e.one(area)["documents_n"] != 1.0 {
			t.Fatalf("round %d back: %+v", i, r)
		}
	}
	e.post("same-out", M{"id": "00001/a", "op": "retract", "reason": "removed"})
	if j := e.ahead(area); j["total"] != 0.0 || j["place_not_exact_n"] != 0.0 || neLUPlace.stats()["extents"] != 0 {
		t.Fatalf("%v", j)
	}
}

// Read once is not "waiting": a change could not show. Two reads on one day are one.
func TestLandUseNotCompared(t *testing.T) {
	e := luTestEnv(t, true)
	area := e.area()
	e.post("r", luItem("00001/a", nil))
	id, _ := h3.LatLngToCell(h3.NewLatLng(luLat, luLon), 12)
	far, _ := h3.LatLngToCell(h3.NewLatLng(luLat+0.01, luLon), 12)
	for name, c := range map[string]struct {
		days  []string
		full  string
		state string
		to    interface{}
	}{
		"never":                     {nil, "", "not_compared", nil},
		"once":                      {[]string{"2026-10-01T08:00:00Z"}, "2026-12-30", "not_compared", nil},
		"twice on a day":            {[]string{"2026-10-01T08:00:00Z", "2026-10-01T19:00:00Z"}, "", "not_compared", nil},
		"twice":                     {[]string{"2026-10-01T08:00:00Z", "2026-11-05T08:00:00Z"}, "", "waiting", "2026-11-05"},
		"and a later, whole report": {[]string{"2026-10-01T08:00:00Z", "2026-11-05T08:00:00Z"}, "2026-12-30", "waiting", "2026-12-30"},
	} {
		luReads(t, c.days...)
		luGain(t, uint64(far), 120, "2026-10-01T00:00:00Z", "2026-12-09T00:00:00Z") // elsewhere in the KG
		neReportsScanMemo.Lock()
		was, dir := neReportsScanMemo.kgs, neReportsScanMemo.dir
		neReportsScanMemo.kgs, neReportsScanMemo.dir = map[string]neKGReportStat{"99001": {FullAt: c.full}}, neDir
		neReportsScanMemo.Unlock()
		j := e.ahead(area)
		neReportsScanMemo.Lock()
		neReportsScanMemo.kgs, neReportsScanMemo.dir = was, dir
		neReportsScanMemo.Unlock()
		m := j["matters"].([]interface{})[0].(map[string]interface{})
		rc, _ := m["register_compared"].(map[string]interface{})
		if m["state"] != c.state || rc["to"] != c.to || (rc != nil && rc["from"] != "2026-10-01") || j["by_state"].(map[string]interface{})[c.state] != 1.0 ||
			j["by_kind"].(map[string]interface{})["building"].(map[string]interface{})[c.state] != 1.0 {
			t.Errorf("%s: %v %v %v", name, m["state"], rc, j["by_state"])
		}
		if a := m["register_around"].(map[string]interface{}); a["cells_n"] != 1.0 || a["building_cells_n"] != 1.0 {
			t.Errorf("around: %v", a)
		}
	}
	luReads(t)
	luGain(t, uint64(id), 120, "2026-10-01T00:00:00Z", "2026-12-09T00:00:00Z")
	if m := e.one(area); m["state"] != "arrived" {
		t.Errorf("what is there counts: %v", m["state"])
	}
}

// The hearing is next, not the deadline the day before it; both are given.
func TestLandUseDates(t *testing.T) {
	type M = map[string]interface{}
	e := luTestEnv(t, true)
	area := e.area()
	for i, c := range []struct {
		docs             []M
		kind, date, h, d interface{}
	}{
		{[]M{{"hearing_at": "2099-01-18T09:30", "deadline": "2099-01-17"}}, "hearing", "2099-01-18", "2099-01-18T09:30", "2099-01-17"},
		{[]M{{"hearing_at": "2020-01-18T09:30", "deadline": "2099-01-17"}}, "deadline", "2099-01-17", "2020-01-18T09:30", "2099-01-17"},
		{[]M{{"hearing_at": "2099-01-18T09:30"}, {"doc_date": "2026-07-01", "hearing_at": "2099-02-20T10:00"}}, "hearing", "2099-02-20", "2099-02-20T10:00", nil}, // moved
		{[]M{{"hearing_at": "2099-01-18T09:30"}, {"doc_date": "2026-07-01", "hearing_at": "2020-02-20T10:00"}}, "hearing", "2099-01-18", "2099-01-18T09:30", nil},
		{[]M{{"deadline": "2020-01-17"}}, nil, nil, nil, "2020-01-17"},
	} {
		neLU = &neLUStoreT{}
		os.RemoveAll(neLUDir)
		var its []M
		for k, d := range c.docs {
			its = append(its, luItem(fmt.Sprintf("00001/%d", k), d))
		}
		e.post("d", its...)
		m := e.one(area)
		n, _ := m["next"].(M)
		if n["kind"] != c.kind || n["date"] != c.date || m["hearing_at"] != c.h || m["deadline"] != c.d || (m["state"] == "next_date") != (c.kind != nil) {
			t.Errorf("%d: %v %v %v %v", i, n, m["hearing_at"], m["deadline"], m["state"])
		}
	}
}

// What expects no building is placed by its point: no plot read, no count against the limit.
func TestLandUseNothingExpected(t *testing.T) {
	type M = map[string]interface{}
	e := luTestEnv(t, true)
	area := e.area() // ± 0.002 degree: the edge is 222 m north of the test point
	north := []interface{}{M{"kind": "plot", "lon": luLon, "lat": luLat + 0.003, "exact": true}}
	e.post("n", luItem("00001/a", M{"object_type": "photovoltaik", "lat": luLat + 0.003, "sites": north}),
		luItem("00001/b", M{"matter": "m2", "object_type": "wasserkraft", "change": "alter", "deadline": "2999-01-31"}),
		luItem("00001/c", M{"matter": "m3", "precision": "address", "object_type": "photovoltaik", "lat": luLat + 0.003, "sites": []interface{}{}}))
	j := e.ahead(area + "&near=300")
	if e.tiles.Load() != 0 || j["total"] != 2.0 || j["by_state"].(M)["other"] != 1.0 || j["by_state"].(M)["next_date"] != 1.0 {
		t.Fatalf("%d tiles, %v", e.tiles.Load(), j)
	}
	for _, k := range j["by_kind"].(M) {
		for s, n := range k.(M) {
			if n != 0.0 {
				t.Errorf("by_kind %s %v", s, n)
			}
		}
	}
	l := j["matters"].([]interface{})
	in, out := l[0].(M), l[1].(M)
	if d := out["distance_m"].(float64); in["distance_m"] != 0.0 || math.Abs(d-111) > 3 || out["state"] != "other" || out["expects"] != nil || out["not_checked"] != "nothing expected" ||
		out["place_from"] != "announced point" || out["cells_n"] != nil || out["plot"] != nil || in["not_checked"] != "nothing expected" {
		t.Fatalf("%v\n%v", in, out)
	}
	if r := j["place_not_exact"].([]interface{}); len(r) != 1 || math.Abs(r[0].(M)["distance_m"].(float64)-111) > 3 {
		t.Fatalf("not exact: %v", r)
	}
	if j = e.ahead(area + "&near=100"); j["total"] != 1.0 || j["place_not_exact_n"] != 0.0 {
		t.Fatalf("beyond near=: %v", j)
	}
	if m := e.one(area + "&near=0&cells=1&sketch=1"); e.tiles.Load() == 0 || m["cells"] == nil || m["sketch"] == nil || m["cells_n"].(float64) < 5 || m["distance_m"] != 0.0 || m["place_from"] != "announced point, cells from the live cadastre" {
		t.Fatalf("with cells: %v", m)
	}
	e.post("gone", M{"id": "00001/a", "op": "retract"}, M{"id": "00001/b", "op": "retract"}, M{"id": "00001/c", "op": "retract"})
	if j = e.ahead(area + "&near=300"); j["total"] != 0.0 || j["place_not_exact_n"] != 0.0 || neLUPlace.stats()["extents"] != 0 {
		t.Fatalf("after the retract: %v", j)
	}
	if fs, _ := os.ReadDir(neLUDir); len(fs) != 0 {
		t.Fatal("files left")
	}
}

// A fence or an enclosure is no building; it is marked. A stable is one.
func TestLandUseEnclosure(t *testing.T) {
	for _, c := range []struct {
		typ, cat, title string
		shows, named    bool
	}{
		{"tierhaltung", "land_forst", "Invented game enclosure", false, false},
		{"tierhaltung", "bauverfahren", "Wildgehege, Errichtung", false, true},
		{"tierhaltung", "bauverfahren", "Rinderstall mit Gatter", true, true},
		{"tierhaltung", "bauverfahren", "Zubau Rinderstall", true, false},
		{"nebengebaeude", "bauverfahren", "Einfriedung und Stützmauer", false, true},
		{"nebengebaeude", "bauverfahren", "Zaun, Musterort", false, true},
		{"nebengebaeude", "bauverfahren", "Umbau in der Zaunergasse", true, false},
		{"wohngebaeude", "bauverfahren", "Neubau mit Einfriedung", true, true},
	} {
		it := &neLUItem{ObjectType: c.typ, Category: c.cat, Title: c.title, Change: "new"}
		named, _ := neAheadFence(it)
		if s := neAheadRead([]*neLUItem{it}, nil); (s.kind == "building") != c.shows || !s.said || named != c.named {
			t.Errorf("%s: %+v, named %v", c.title, s, named)
		}
	}
}

// Extents: a new wording keeps them, an old one answers while it is read again, the
// longest unused goes first, and a tile that fails takes nothing away.
func TestLandUseExtents(t *testing.T) {
	e := luTestEnv(t, true)
	area := e.area()
	e.post("x1", luItem("00001/a", nil))
	e.one(area)
	n := e.tiles.Load()
	e.post("x2", luItem("00001/a", map[string]interface{}{"title_plain": "Another wording"}))
	if e.one(area); e.tiles.Load() != n {
		t.Fatalf("read again after a new wording: %d, %d", n, e.tiles.Load())
	}
	k, url := neLUPtOf(luLon, luLat), neLUTileURL
	p := neLUPlace
	old := func() {
		p.mu.Lock()
		x := *p.ext[k]
		x.at = time.Now().Add(-25 * time.Hour)
		p.ext[k] = &x
		clear(p.tiles)
		p.mu.Unlock()
	}
	old()
	neLUTileURL = "http://127.0.0.1:1/%d/%d/%d"
	out, missing, behind := p.get([]neLUPt{k})
	if out[k] == nil || missing != 0 || behind != 1 {
		t.Fatalf("a day old: %v %d %d", out, missing, behind)
	}
	idle := func() {
		for i := 0; i < 200; i++ {
			p.mu.Lock()
			w := p.workers
			p.mu.Unlock()
			if w == 0 {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("still at work")
	}
	idle()
	if e := p.ext[k]; e == nil || e.area == 0 || e.tried.IsZero() {
		t.Fatalf("a failed tile took it: %+v", e)
	}
	neLUTileURL = url
	old()
	p.ext[k].tried = time.Time{}
	p.get([]neLUPt{k})
	if idle(); !p.ext[k].fresh() {
		t.Fatal("not read again")
	}
	p.mu.Lock()
	p.ext[neLUPt{1, 1}] = &neLUExt{at: time.Now(), used: time.Now().Add(-time.Hour)}
	p.nCells += neLUExtCells
	p.room(1)
	_, first := p.ext[neLUPt{1, 1}]
	p.mu.Unlock()
	if first {
		t.Fatal("the longest unused stays")
	}
}
