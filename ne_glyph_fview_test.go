package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uber/h3-go/v4"
)

// TestGlyphFilterView — the notice's pure helpers under node, and the page wiring that keeps one set of numbers.
func TestGlyphFilterView(t *testing.T) {
	for _, w := range []string{"fzFig()", "fzSync()", "fzPaint()"} {
		if !strings.Contains(neGlyphFiltJS, w) {
			t.Errorf("ne_glyph_filt.go no longer calls %s — the row would count whole tiles again", w)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	p := filepath.Join(t.TempDir(), "fview.js")
	h := `
var assert=require('assert'),S=function(s){return s.replace(/\u202f/g,' ')};
assert.strictEqual(S(fzDist(7)),'7 m');assert.strictEqual(S(fzDist(0)),'1 m');assert.strictEqual(S(fzDist(128)),'130 m');assert.strictEqual(S(fzDist(527)),'530 m');assert.strictEqual(S(fzDist(994)),'990 m');assert.strictEqual(S(fzDist(996)),'1.0 km');assert.strictEqual(S(fzDist(3240)),'3.2 km');assert.strictEqual(S(fzDist(12400)),'12 km');
assert.strictEqual(fzWind(0),'N');assert.strictEqual(fzWind(342),'N');assert.strictEqual(fzWind(129),'SE');assert.strictEqual(fzWind(238),'SW');assert.strictEqual(fzWind(359.9),'N');assert.strictEqual(fzWind(-45),'NW');assert.strictEqual(fzWind(292),'W');
assert.strictEqual(fzBoxKey(15.118761,47.136449,15.12068,47.13842),'15.11876,47.13645,15.12068,47.13842');assert.strictEqual(fzBoxKey(2,1,1,2),'');
assert.ok(!fzWide(15.1,47.1,15.14,47.14)&&fzWide(15.1,47.1,15.15,47.14));
// the way out widens about the centre until the match is inside; far ones are travelled to
var c={x:100,y:200,w:40,h:80},o=fzOut(c,160,240);assert.ok(!o.go&&Math.abs(o.x+o.w/2-120)<1e-9&&Math.abs(o.y+o.w*2/2-240)<1e-9&&160<o.x+o.w&&o.w===40*2.5,JSON.stringify(o));
o=fzOut(c,121,241);assert.ok(!o.go&&Math.abs(o.w-46)<1e-9);o=fzOut(c,120,900);assert.ok(o.go&&o.w===40&&o.x===100&&o.y===860,JSON.stringify(o));
`
	if err := os.WriteFile(p, []byte(neGlyphFViewCoreJS+h), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, p).CombinedOutput(); err != nil {
		t.Fatalf("fview: %v\n%s", err, out)
	}
}

// TestNEFilterView — view=1 on the count answer: per-condition counts add up, nearest is a matching cell,
// and without view=1 the answer is the one it always was.
func TestNEFilterView(t *testing.T) {
	if err := neGlyphLoadFrame(); err != nil {
		t.Skip("frame unavailable:", err)
	}
	i, j := 652, 1928
	st := neFidxState(i, j)
	b := newNEFiltTestBin(5)
	b.Hdr.State = st
	b.Hdr.BBox = [4]float64{float64(i) * neFidxBinDeg, float64(j) * neFidxBinDeg, float64(i+1) * neFidxBinDeg, float64(j+1) * neFidxBinDeg}
	dl := neFidxBinDeg / 26
	x0, y0 := neGlyphProj(b.Hdr.BBox[0]+dl, b.Hdr.BBox[1]+dl)
	xi, yi := neGlyphProj(b.Hdr.BBox[0]+2*dl, b.Hdr.BBox[1]+dl)
	xj, yj := neGlyphProj(b.Hdr.BBox[0]+dl, b.Hdr.BBox[1]+2*dl)
	b.Hdr.A = []float64{x0, xi - x0, xj - x0, y0, yi - y0, yj - y0}
	oc, _ := h3.LatLngToCell(h3.LatLng{Lat: b.Hdr.BBox[1] + 8*dl, Lng: b.Hdr.BBox[0] + 8*dl}, 12)
	b.Hdr.Origin = neCellHex(uint64(oc))
	neFidxLRU.put(fmt.Sprintf("%d/%d/%s", i, j, st), b.encode("all"))
	defer neFidxLRU.dropPrefix(fmt.Sprintf("%d/%d/", i, j))
	get := func(u string) map[string]interface{} {
		rr := httptest.NewRecorder()
		handleNEFilter(rr, httptest.NewRequest(http.MethodGet, u, nil))
		if rr.Code != 200 {
			t.Fatalf("%s: %d %s", u, rr.Code, rr.Body.String())
		}
		var m map[string]interface{}
		if err := json.Unmarshal(rr.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	box := "bbox=16.300,48.200,16.325,48.225"
	plain := get("/api/v1/ne/filter?" + box + "&f=d=geb,sl>=3")
	for _, k := range []string{"why", "nearest", "trees"} {
		if _, ok := plain[k]; ok {
			t.Errorf("%s without view=1", k)
		}
	}
	v := get("/api/v1/ne/filter?" + box + "&f=d=geb,sl>=3&view=1&near=16.3125,48.2125")
	if v["cells"] != plain["cells"] || v["match"] != plain["match"] {
		t.Errorf("view=1 changed the count: %v/%v vs %v/%v", v["match"], v["cells"], plain["match"], plain["cells"])
	}
	why, _ := v["why"].([]interface{})
	if len(why) != 2 {
		t.Fatalf("why: %v", v["why"])
	}
	for _, w := range why {
		r := w.(map[string]interface{})
		alone := get("/api/v1/ne/filter?" + box + "&f=" + r["t"].(string))
		wo := get("/api/v1/ne/filter?" + box + "&f=" + r["without_f"].(string))
		if r["alone"] != alone["match"] || r["without"] != wo["match"] || r["words"] == "" {
			t.Errorf("why row %v: alone %v, without %v", r, alone["match"], wo["match"])
		}
		if r["alone"].(float64) < v["match"].(float64) {
			t.Errorf("a condition alone matches fewer cells than the whole expression: %v", r)
		}
	}
	if _, ok := v["nearest"]; ok && v["match"].(float64) > 0 {
		t.Errorf("nearest computed for a view that holds matches")
	}
	if _, ok := v["attribution"]; ok {
		t.Errorf("view=1 repeats the attribution in the body")
	}
	if p, _ := v["profile"].(map[string]interface{}); p == nil || p["cells"] != v["cells"] {
		t.Errorf("profile: %v", v["profile"])
	}
	// ov=: the overlay blocks' sums of the box ride in the same answer, in the tile header's grammar — only when asked
	if _, ok := v["ov"]; ok {
		t.Errorf("ov without ov=")
	}
	o, _ := get("/api/v1/ne/filter?" + box + "&f=d=geb,sl>=3&view=1&ov=chg,dif,rd,bogus&t=1")["ov"].(map[string]interface{})
	if len(o) != 3 || !strings.HasPrefix(fmt.Sprint(o["chg"]), "chg=0,0;dlu=") || !strings.HasPrefix(fmt.Sprint(o["dif"]), "dif=0,0,0;cmp=0") || !strings.HasPrefix(fmt.Sprint(o["rd"]), "rd=") {
		t.Errorf("ov: %v", o)
	}
	if got := neFilterOvParse("subc,sub,x"); len(got) != 2 || neFilterOvParse("x") != nil || !neFiltUsesChg(neFiltParse("sl>=3,chg=conf")) || neFiltUsesChg(neFiltParse("sl>=3")) {
		t.Errorf("ov parse / chg term")
	}
	for _, w := range []string{"fzOv(v)", "fzOv('sub')"} {
		if !strings.Contains(neGlyphScript, w) {
			t.Errorf("ne_glyph.go no longer reads %s — the overlay blocks would sum whole tiles again", w)
		}
	}
	expr := neFiltParse("d=geb,sl>=3")
	nr := neFilterNearest(expr, []neFilterViewBin{{i: i, j: j, bin: b, m: b.eval(expr)}}, 16.3125, 48.2125)
	if nr == nil || nr["approx"] != nil {
		t.Fatalf("nearest: %v", nr)
	}
	if m, deg := neFilterMetres(16.3125, 48.2125, nr["lon"].(float64), nr["lat"].(float64)); math.Abs(m-nr["m"].(float64)) > 1 || math.Abs(deg-nr["deg"].(float64)) > 1 || m > 3000 {
		t.Errorf("nearest %v: %f m %f°", nr, m, deg)
	}
	c, _ := h3.LatLngToCell(h3.LatLng{Lat: nr["lat"].(float64), Lng: nr["lon"].(float64)}, 12)
	all := get("/api/v1/ne/filter?" + box + "&f=d=geb,sl>=3&format=cells")
	found := false
	for _, x := range all["cells_h3"].([]interface{}) {
		found = found || x == neCellHex(uint64(c))
	}
	if !found {
		t.Errorf("nearest names a cell that does not match: %v", nr)
	}
	if m, deg := neFilterMetres(16, 48, 16, 48.01); math.Abs(m-1105.74) > 1 || deg != 0 {
		t.Errorf("metres north: %f %f", m, deg)
	}
	if _, deg := neFilterMetres(16, 48, 15.99, 48); deg != 270 {
		t.Errorf("bearing west: %f", deg)
	}
}
