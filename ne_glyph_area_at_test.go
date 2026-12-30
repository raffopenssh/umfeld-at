package main

import (
	"encoding/binary"
	"math"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uber/h3-go/v4"
)

func areaAtSample(t *testing.T) *neSamp {
	t.Helper()
	if err := neGlyphLoadFrame(); err != nil {
		t.Skip("frame:", err)
	}
	dir, old := t.TempDir(), nePMTDir
	nePMTDir = dir
	defer func() { nePMTDir = old }()
	b := neSampBegin()
	b.out = filepath.Join(dir, "samp.bin")
	for i, ll := range []h3.LatLng{{Lat: 47.3, Lng: 13.1}, {Lat: 48.2, Lng: 16.4}, {Lat: 45.2, Lng: 11.0} /* outside the frame */} {
		c9, _ := h3.LatLngToCell(ll, 9)
		cells, _ := c9.Children(12)
		ids := make([]uint64, len(cells))
		for i, c := range cells {
			ids[i] = uint64(c)
		}
		sortU64(ids)
		rows := []byte{}
		for i, id := range ids {
			row := make([]byte, neLURowBytes)
			binary.LittleEndian.PutUint64(row, id)
			row[8] = 255
			row[12+2+2*(i%2)] = 240 // grass, forest
			rows = append(rows, row...)
		}
		b.kg([]string{"00001", "00002", "00003"}[i], rows, nil, nil, nil)
	}
	s, err := b.finish("areaat")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestGlyphAreaAt — the country's result block counts the very cells the filter row sums far out, and its counts
// and areas stand for 49 cells per sample.
func TestGlyphAreaAt(t *testing.T) {
	s := areaAtSample(t)
	for _, f := range []string{"d=forest", ""} {
		var e *neFiltExpr
		if f != "" {
			e = neFiltParse(f)
		}
		a := neGlyphAreaAtOf(s, e)
		g := a["figures"].(map[string]interface{})
		want := 14 * neSampK
		if e != nil {
			r := neFnatSample(e, s)
			want = r.Match
			if g["unit_cells_n"] != r.Cells {
				t.Errorf("unit %v, the row says %d", g["unit_cells_n"], r.Cells)
			}
		}
		if want == 0 || a["cells_n"] != want || g["cells_n"] != want {
			t.Errorf("%q: %v cells, want %d", f, a["cells_n"], want)
		}
		if ha := g["area_ha"].(float64); math.Abs(ha/float64(want)-0.03) > 0.005 {
			t.Errorf("%q: %v ha for %d cells", f, ha, want)
		}
		if g["change_n.none"] != want {
			t.Errorf("%q: change_n counts samples, not cells: %v of %d", f, g["change_n.none"], want)
		}
		if a["pending"] != false || a["approx"] != true || a["national"] != true {
			t.Errorf("flags: %v", a)
		}
	}
}

func TestGlyphAreaAtRoute(t *testing.T) {
	if a := neGlyphAreaAt(url.Values{"u": {"at"}, "clip": {"14,47,15,48"}}); a.code != 400 {
		t.Errorf("clip: %d", a.code)
	}
	w := httptest.NewRecorder()
	handleNEGlyphArea(w, httptest.NewRequest("GET", "/api/v1/ne/glyph/area?u=at&f=d%3Dforest&full=1", nil))
	if w.Code != 200 && (w.Code != 503 || w.Header().Get("Retry-After") == "") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

// TestGlyphTreeTap — the trees button takes sheet and spikes off together and brings both back as they were.
func TestGlyphTreeTap(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	fn := func(name string) string {
		i := strings.Index(neGlyphScript, "function "+name+"(")
		if i < 0 {
			t.Fatal("lost: ", name)
		}
		return neGlyphScript[i : i+strings.IndexByte(neGlyphScript[i:], '\n')]
	}
	h := `
var hi={tree:false},hot={on:true,vf:'at',fn:'',nm:false,i:3,by:'h',tf:0},F='ht>=50',S='';
function hotTreeF(){return /ht/.test(F)}function hotF(){return F}function hotSel(){return S}function hotSync(){}function hotRe(){}
function setTree(on){hi.tree=on}
function hotSet(on){hot.mem=null;if(on===hot.on)return;hot.on=on;hot.nm=on;hot.i=-1;hot.by='n';if(!on)hot.vf=''}
` + fn("hotOwn") + "\n" + fn("hotKeep") + "\n" + fn("hotBack") + "\n" + fn("treeOn") + "\n" + fn("treeTap") + `
var A=require('assert');
A.ok(treeOn(),'spikes alone read as on');
treeTap();A.ok(!treeOn()&&!hot.on&&!hi.tree);
treeTap();A.ok(hi.tree&&hot.on);A.deepStrictEqual([hot.vf,hot.nm,hot.i,hot.by],['at',false,3,'h']);
treeTap();F='ht>=30';treeTap();A.ok(hot.on&&hot.vf==='at'&&hot.i===-1,'another filter: the walk starts anew');
hotSet(false);treeTap();treeTap();A.ok(hi.tree&&!hot.on,'spikes taken off by hand stay off');
hotSet(true);hot.vf='at';F='sl>=30';treeTap();A.ok(hot.on&&!hi.tree,'spikes of another filter are not the trees');
`
	if out, err := exec.Command(node, "-e", h).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// TestNELayerPicRings — QGIS keeps the solid marks as far in as the page: its z 15 pictures are on screen at ~3.5 m/px.
func TestNELayerPicRings(t *testing.T) {
	const switchM = 0.0707 * 1000 / 40 * math.Sqrt2                                                           // page: frame unit ~70.7 m, LOD 0 = 40 px per unit, solid above ×√2
	ground := func(z int) float64 { return 156543.03 * math.Cos(48.3*math.Pi/180) / math.Pow(2, float64(z)) } // 256 px tile
	if ground(neLayerPicRingZ-1) <= switchM || ground(neLayerPicRingZ) > switchM {
		t.Errorf("rings from z %d: %.2f and %.2f m/px around the page's %.2f", neLayerPicRingZ, ground(neLayerPicRingZ-1), ground(neLayerPicRingZ), switchM)
	}
}
