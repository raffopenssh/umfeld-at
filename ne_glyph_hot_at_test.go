package main

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/uber/h3-go/v4"
)

func hotAtDisk(t *testing.T, lat, lon float64, k int, m map[uint64]uint8, n uint8) {
	t.Helper()
	c, err := h3.LatLngToCell(h3.NewLatLng(lat, lon), 9)
	if err != nil {
		t.Fatal(err)
	}
	d, err := c.GridDisk(k)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range d {
		m[uint64(q)] = n
	}
}

func hotAtCols(m map[uint64]uint8) (keys []uint64, n []uint8) {
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	for _, k := range keys {
		n = append(n, m[k])
	}
	return
}

// TestGlyphHotAt — the spikes of all of Austria: every level holds the sample's cells, a place is one mark on
// its own ground, a match everywhere is cut along the hexagons instead of becoming one spike.
func TestGlyphHotAt(t *testing.T) {
	if err := neGlyphLoadFrame(); err != nil {
		t.Skip("no frame: ", err)
	}
	m := map[uint64]uint8{}
	hotAtDisk(t, 47.55, 14.60, 2, m, 3) // 19 hexagons
	hotAtDisk(t, 47.55, 14.68, 0, m, 1) // one 6 km further
	hotAtDisk(t, 47.10, 12.70, 1, m, 7) // 7 hexagons
	hotAtDisk(t, 48.00, 16.00, 1, m, 0) // sampled, no match
	keys, n := hotAtCols(m)
	want := (19*3 + 1 + 49) * 49
	a := neHotAtFold(keys, n, 49, 20000, 1000)
	if a.Cells != want || len(a.Levels) != 5 {
		t.Fatalf("cells %d want %d, levels %d", a.Cells, want, len(a.Levels))
	}
	for i, l := range a.Levels {
		s := 0
		for _, v := range l.N {
			s += v
		}
		if s != want || len(l.X) != len(l.N) || len(l.Y) != len(l.N) || l.Edge <= 0 || l.Stand {
			t.Errorf("res %d: sum %d of %d, edge %v, stand %v", l.Res, s, want, l.Edge, l.Stand)
		}
		if i > 0 && (l.Res <= a.Levels[i-1].Res || len(l.N) < len(a.Levels[i-1].N)) {
			t.Errorf("levels must refine: %d", l.Res)
		}
	}
	fin := a.Levels[4]
	if !fin.Patch || fin.Res != 9 || len(fin.N) != 3 {
		t.Fatalf("places: %+v", fin)
	}
	// each mark of each level stands on a matching hexagon — of the largest place it speaks for
	on := func(x, y float64) uint8 {
		lon, lat := neGlyphUnproj(x, y)
		c, _ := h3.LatLngToCell(h3.NewLatLng(lat, lon), 9)
		return m[uint64(c)]
	}
	for _, l := range a.Levels {
		for i := range l.N {
			if on(l.X[i], l.Y[i]) == 0 {
				t.Errorf("res %d mark %d stands where nothing matches", l.Res, i)
			}
		}
		if on(l.X[neHotAtTop(l.N, 1)[0]], l.Y[neHotAtTop(l.N, 1)[0]]) != 3 && l.Res != 5 {
			t.Errorf("res %d: the fullest mark is not on the largest place", l.Res)
		}
	}
	// a match everywhere: one patch 25 km wide is cut, untraced it is the hexagons alone, and the bound drops fine levels
	m = map[uint64]uint8{}
	hotAtDisk(t, 47.5, 14.5, 40, m, 7)
	keys, n = hotAtCols(m)
	a = neHotAtFold(keys, n, 49, 20000, 100000)
	if l := a.Levels[0]; len(l.N) < 2 {
		t.Errorf("a patch wider than the hexagons is one spike: %+v", l.N)
	}
	b := neHotAtFold(keys, n, 49, 20000, 10)
	if len(b.Levels) != 4 || b.Cells != a.Cells || b.Levels[3].Patch {
		t.Errorf("untraced: %d levels, %d of %d cells", len(b.Levels), b.Cells, a.Cells)
	}
	if c := neHotAtFold(keys, n, 49, 20, 100000); len(c.Levels) != 3 || c.Levels[2].Res != 7 {
		t.Errorf("above the bound the res-7 level is the last: %d levels", len(c.Levels))
	}
	if e := neHotAtFold(keys, make([]uint8, len(keys)), 49, 20, 10); e.Cells != 0 || e.Levels == nil || len(e.Levels) != 0 {
		t.Errorf("no match: %+v", e)
	}
	// a noted place names the mark it is close to, and none far away
	es := []*toponymEntry{{rowid: 1, lon: 14.61, lat: 47.55}, {rowid: 2, lon: 14.601, lat: 47.551}, {rowid: 3, lon: 15, lat: 47}}
	if e := neHotAtNoted(es, 14.60, 47.55); e == nil || e.rowid != 2 {
		t.Errorf("noted: %+v", e)
	}
	if e := neHotAtNoted(es, 13, 47); e != nil {
		t.Errorf("a note 100 km away names nothing: %+v", e)
	}
}

// TestGlyphHotAtRoute — u=at never waits for a count: an answer, or 503 with a retry while there is no sample.
func TestGlyphHotAtRoute(t *testing.T) {
	w := httptest.NewRecorder()
	handleNEGlyphSpots(w, httptest.NewRequest("GET", "/api/v1/ne/glyph/spots?u=at&f=ht%3E%3D50", nil))
	if w.Code != 200 && (w.Code != 503 || w.Header().Get("Retry-After") == "") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), `"pending":true`) {
		t.Fatal("the national answer is never pending")
	}
	if v := neWhereParseShare("#trees=m;f=ht>=50;spots=at"); !v.has("spots") || len(v.dropped) > 0 || v.F != "ht>=50" {
		t.Errorf("share: %+v", v)
	}
}

func TestGlyphHotAtPage(t *testing.T) {
	for _, w := range []string{"x==='spots=at'", "function hotAt()", "?'at':hotFrame(true)", "function hotWait()", "!d.national", "hotRd():''", "function hotLvNm(lv)"} {
		if !strings.Contains(neGlyphScript, w) {
			t.Errorf("page wiring lost: %s", w)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	p := filepath.Join(t.TempDir(), "at.js")
	h := `
var assert=require('assert'),n=[5,90,40,40,7],no=function(){return false};
assert.deepStrictEqual(hotLbl([0,1,2,3,4],n,no),[1,2,3,4,0],'by size');
assert.deepStrictEqual(hotLbl([0,1,2,3,4],n,function(j){return j===0||j===3}),[1,3,0,2,4],'the fullest keeps the figure, noted places next');
assert.deepStrictEqual(hotLbl([],n,no),[]);
var L={x:[0,5,30,5],y:[0,0,0,1],n:[3,9,1,8]};
assert.deepStrictEqual(Array.from(hotThin(L,1,10)),[0,1,1,0],'the fuller of two close marks stands, a lone small one too');
var A=hotFine(660,1),B=hotFine(1484,1),C=hotFine(1484,70);assert(A.top<B.top&&B.top<HOT_H1&&C.top===HOT_H1,'finer on a small map, full size close in');assert(hotH(441,35819,C.top,C.lo,C.pw)>2*hotH(441,35819,B.top,B.lo,B.pw),'a stand close in is no stub');
assert.deepStrictEqual(Array.from(hotThin(L,64,10)),[1,1,1,1],'closing in brings the others up');assert.strictEqual(hotThin(L,1,10),hotThin(L,1.01,10),'one list per zoom step');
assert.strictEqual(hotWalk([{res:7,k:1},{res:9,patch:true,k:2}]).k,2,'the walk goes through the places of the sample');
`
	if err := os.WriteFile(p, []byte(neGlyphHotCoreJS+h), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, p).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
