package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/uber/h3-go/v4"
)

// The unit strings the peer uses, and what a stored byte then means.
func TestGroundCoding(t *testing.T) {
	nd := func(v float64) *float64 { return &v }
	for _, c := range []struct {
		pct    bool
		dt, u  string
		nd     *float64
		raw    int
		want   float64
		broken bool
	}{
		{true, "u8", "%", nil, 37, 37, false},
		{true, "u8", "% of the cell", nil, 37, 37, false},
		{true, "u8", "/255", nil, 255 / 5, 20, false},
		{true, "u8", "fraction (columns: u8 /254)", nil, 127, 50, false},
		{true, "u8", "×0.5 %", nil, 31, 15.5, false},
		{false, "u8", "cm", nil, 12, 12, false},
		{false, "u8", "cm (columns: u8 ×0.5 cm, 255 = null)", nil, 12, 6, false},
		{false, "u8", "cm (columns: u8 /10, 255 = null)", nil, 12, 1.2, false},
		{false, "u16", "cm ×10", nil, 123, 12.3, false},
		{false, "u8", "cm", nd(0), 0, math.NaN(), false},
		{false, "u8", "m", nil, 1, 0, true},
		{true, "u8", "fraction", nil, 1, 0, true},
		{true, "f4", "%", nil, 1, 0, true},
	} {
		code, err := neGndCodeOf(c.pct, c.dt, c.u, c.nd)
		if (err != nil) != c.broken {
			t.Errorf("%q: err %v", c.u, err)
		}
		if err != nil {
			continue
		}
		src := []byte{byte(c.raw)}
		if c.dt == "u16" {
			src = []byte{byte(c.raw), 0}
		}
		out, err := code.recode(src, 1)
		if err != nil {
			t.Fatal(err)
		}
		v := int(binary.LittleEndian.Uint16(out))
		if math.IsNaN(c.want) != (v == neGndUnk) || (!math.IsNaN(c.want) && math.Abs(float64(v)/10-c.want) > 0.051) {
			t.Errorf("%q: %d reads %d, want %g", c.u, c.raw, v, c.want)
		}
	}
}

// From "the peer does not list them" to filters that agree in the index, the national sample and the browser.
func TestGroundGoesLive(t *testing.T) {
	samp := areaAtSample(t)
	old := nePMTDir
	nePMTDir = t.TempDir()
	on := neGlyphTileDiskOn
	neGlyphTileDiskOn = false
	// the value of a cell: a function of its id, so every path can be checked against it
	val := func(id uint64, i int) int {
		h := (id >> 9) * 2654435761 >> (7 + uint(i))
		if h%29 == 0 {
			return 255
		}
		return int(h % 101)
	}
	peer := []string{"bench_pct", "ditch_pct", "hollow_pct", "micro_cm"}
	body := func(ids []uint64, flds []string) []byte {
		cols, ty := map[string][]byte{}, map[string]string{}
		for _, f := range flds {
			for i, p := range peer {
				if p == f {
					c := make([]byte, len(ids))
					for k, id := range ids {
						c[k] = byte(val(id, i))
					}
					cols[f], ty[f] = c, "u8"
				}
			}
		}
		return hmTestBody(12, ids, cols, ty, nil)
	}
	listed, building, stale := 0, false, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flds := strings.Split(r.URL.Query().Get("fields"), ",")
		switch r.URL.Path {
		case "/api/v1/cells/dict":
			f := map[string]interface{}{"slope_mean": map[string]interface{}{"dtype": "u8", "unit": "deg"}}
			for _, p := range peer[:listed] {
				u := "%"
				if p == "micro_cm" {
					u = "cm"
				}
				f[p] = map[string]interface{}{"dtype": "u8", "unit": u, "nodata": 255}
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"fields": []string{"x"}, "bins": map[string]interface{}{"fields": f}})
		case "/api/v1/cells/sample":
			var ids []uint64
			for k := 0; k < samp.Hdr.N; k++ {
				ids = append(ids, samp.id(k))
			}
			sortU64(ids)
			w.Header().Set("ETag", fmt.Sprintf(`"s-%d"`, listed))
			_, _ = w.Write(body(ids, flds))
		case "/api/v1/cells":
			if building {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(503)
				return
			}
			if stale {
				w.Header().Set("X-Cells-Stale", "1")
			}
			var bb [4]float64
			fmt.Sscanf(r.URL.Query().Get("bbox"), "%f,%f,%f,%f", &bb[0], &bb[1], &bb[2], &bb[3])
			bi, bj := int(math.Round(bb[0]*40)), int(math.Round(bb[1]*40))
			var bins []map[string]int
			var all []byte
			for i := bi; i < bi+4; i++ {
				for j := bj; j < bj+4; j++ {
					x, y := float64(i)*neFidxBinDeg, float64(j)*neFidxBinDeg
					f := body(neBBoxCells(x, y, x+neFidxBinDeg, y+neFidxBinDeg), flds)
					bins = append(bins, map[string]int{"i": i, "j": j, "off": len(all), "len": len(f)})
					all = append(all, f...)
				}
			}
			hj, _ := json.Marshal(map[string]interface{}{"bins": bins})
			b := binary.LittleEndian.AppendUint32([]byte("NEXB"), uint32(len(hj)))
			_, _ = w.Write(append(append(b, hj...), all...))
		default:
			w.WriteHeader(404)
		}
	}))
	pc := peers()
	was := pc
	pc.ObsAPI = srv.URL
	setPeersForTest(pc)
	dropBlocks := func() {
		neGndBMu.Lock()
		neGndLRU, neGndOrder, neGndBytes, neGndPark = map[[2]int]*neGndBlock{}, nil, 0, map[[2]int]time.Time{}
		neGndBMu.Unlock()
	}
	t.Cleanup(func() {
		srv.Close()
		setPeersForTest(was)
		neGndCur.Store(nil)
		neGndSampCur.Store(nil)
		dropBlocks()
		nePMTDir, neGlyphTileDiskOn = old, on
	})

	// 1. not listed: unknown to everybody
	neGndRefresh()
	e := neFiltParse("bench>=20")
	if len(e.Groups) != 0 || len(e.Ignored) != 1 || len(e.Incomplete) != 0 || neFiltNeedsGnd(e) {
		t.Fatalf("a field nobody serves was read: %+v", e)
	}
	for _, f := range neFiltCatalogue() {
		if f.Plane == "gnd" {
			t.Errorf("%s is in the catalogue before the peer has it", f.ID)
		}
	}
	full := newNEFiltTestBin(5)
	w := httptest.NewRecorder()
	neGndServePlane(w, httptest.NewRequest("GET", "/x", nil), full.encode("all"), "st")
	if w.Code != 404 {
		t.Errorf("plane before the columns exist: %d", w.Code)
	}

	// 2. three of four
	listed = 3
	neGndRefresh()
	if neGndLive("bench") && len(neFiltPresetsNow()) != len(neFiltPresets) {
		t.Errorf("presets with the ground columns here: %v", neFiltPresetsNow())
	}
	if !neGndLive("bench") || !neGndLive("hollow") || neGndLive("micro") {
		t.Fatalf("after three are listed: %+v note %q", neGndCur.Load(), neGndNote)
	}
	k3 := neGndKey()
	// 3. all
	listed = 4
	neGndRefresh()
	if !neGndLive("micro") || neGndKey() == k3 {
		t.Fatalf("after all are listed: %+v note %q", neGndCur.Load(), neGndNote)
	}
	if neGndRefresh(); neGndNote != "" {
		t.Errorf("unchanged: %q", neGndNote)
	}
	// a restart without the peer
	k4 := neGndKey()
	neGndCur.Store(nil)
	if err := neGndFromDisk(); err != nil || neGndKey() != k4 {
		t.Fatalf("from disk: %v %s %s", err, neGndKey(), k4)
	}

	// the sample
	for i, f := range neGndFields {
		c := samp.col(f.ID)
		for k := 0; k < samp.Hdr.N; k++ {
			want := val(samp.id(k), i) * 10
			if want == 2550 {
				want = neGndUnk
			}
			if got := int(binary.LittleEndian.Uint16(c[2*k:])); got != want {
				t.Fatalf("sample %s row %d: %d, want %d", f.ID, k, got, want)
			}
		}
	}

	// a bin: late while the peer builds, right afterwards
	e = neFiltParse("bench>=20,micro<=60 cm|hollow=unk")
	if e.Canonical() != "bench>=20,hollow=unk|micro<=60" {
		t.Fatalf("canonical %q ignored %v", e.Canonical(), e.Ignored)
	}
	building = true
	full.hmNow = true
	full.eval(e)
	bb := full.Hdr.BBox
	if !full.hmLate() {
		t.Error("a missing block is not said")
	}
	if k := e.hmKeyIn(bb, 2*time.Second); k == e.hmKey() {
		t.Error("an answer without the cells is filed as final")
	}
	w = httptest.NewRecorder()
	neGndServePlane(w, httptest.NewRequest("GET", "/x", nil), full.encode("all"), "st")
	if w.Code != 503 || w.Header().Get("Retry-After") == "" {
		t.Errorf("plane while building: %d", w.Code)
	}
	building, stale = false, true
	dropBlocks()
	if k := e.hmKeyIn(bb, 5*time.Second); !strings.HasPrefix(k, "~c") {
		t.Errorf("the previous generation is filed as final: %q", k)
	}
	stale = false
	dropBlocks()
	if k := e.hmKeyIn(bb, 5*time.Second); k != e.hmKey() || k == "" {
		t.Errorf("key %q, want %q", k, e.hmKey())
	}
	full = newNEFiltTestBin(5)
	mask := full.eval(e)
	if full.hmLate() {
		t.Fatal("late although the blocks are here")
	}
	o, _ := neParseCellHex(full.Hdr.Origin)
	oij, _ := h3.CellToLocalIJ(h3.Cell(o), h3.Cell(o))
	hit := 0
	for k := 0; k < full.N; k++ {
		c, err := h3.LocalIJToCell(h3.Cell(o), h3.CoordIJ{I: int(full.IJ[2*k]) + oij.I, J: int(full.IJ[2*k+1]) + oij.J})
		if err != nil {
			t.Fatal(err)
		}
		b, h, m := val(uint64(c), 0), val(uint64(c), 2), val(uint64(c), 3)
		want := b != 255 && b >= 20 && (h == 255 || m != 255 && m <= 60)
		if want {
			hit++
		}
		if (mask[k] != 0) != want {
			t.Fatalf("cell %d: %v, want %v (bench %d hollow %d micro %d)", k, mask[k], want, b, h, m)
		}
	}
	if hit == 0 || hit == full.N {
		t.Fatalf("%d of %d match: nothing tested", hit, full.N)
	}
	w = httptest.NewRecorder()
	neGndServePlane(w, httptest.NewRequest("GET", "/x", nil), full.encode("all"), "st")
	if w.Code != 200 || w.Header().Get("ETag") == "" {
		t.Fatalf("plane: %d %s", w.Code, w.Body.String())
	}

	// the browser: same canonical form, words and cells
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	exprs := []string{"bench>=20,micro<=60 cm|hollow=unk", "ditch=5..30", "micro between 3 and 20 cm", "hollow>=12.5", "bench"}
	job, _ := json.Marshal(map[string]interface{}{"fields": map[string]interface{}{"fields": neFiltCatalogue(), "words": neFiltWords, "site": neTreeSite}, "exprs": exprs,
		"bin": base64.StdEncoding.EncodeToString(full.encode("all")), "gnd": base64.StdEncoding.EncodeToString(w.Body.Bytes())})
	cmd := exec.Command(node, "testdata/ne_filter_harness.js", "ne_glyph_filter.js")
	cmd.Stdin = bytes.NewReader(job)
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Exprs []struct{ Canon, Words string }
		Masks []string
	}
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatal(err)
	}
	for i, x := range exprs {
		g := neFiltParse(x)
		if res.Exprs[i].Canon != g.Canonical() || strings.ReplaceAll(res.Exprs[i].Words, "\u202f", " ") != g.Words() {
			t.Errorf("%s: page %q %q, server %q %q", x, res.Exprs[i].Canon, res.Exprs[i].Words, g.Canonical(), g.Words())
		}
		if m := base64.StdEncoding.EncodeToString(full.eval(g)); len(g.Groups) > 0 && m != res.Masks[i] {
			t.Errorf("%s: the page marks other cells", x)
		}
	}

	// the Worker fetches the plane by itself, and asks again after a 503
	js := `const fs=require('fs'),vm=require('vm');const J=JSON.parse(fs.readFileSync(0,'utf8'));const B=s=>{const b=Buffer.from(s,'base64');return b.buffer.slice(b.byteOffset,b.byteOffset+b.byteLength)};
let asked=[],n503=0;const c={self:{},console,URL,Map,Set,Math,JSON,Promise,TextDecoder,Int8Array,Uint8Array,Int32Array,Uint16Array,Uint32Array,Float64Array,DataView,ArrayBuffer,Number,String,Array,Object,isNaN,parseFloat,Error,setTimeout:f=>setImmediate(f)};
c.self.postMessage=()=>{};c.fetch=u=>{const p=/p=(\w+)/.exec(u)[1];asked.push(p);if(p==='gnd'&&n503++<2)return Promise.resolve({status:503,ok:false});return Promise.resolve({status:200,ok:true,headers:{get:()=>'s'},arrayBuffer:()=>Promise.resolve(B(p==='gnd'?J.gnd:J.bin))})};
vm.createContext(c);vm.runInContext(fs.readFileSync('ne_glyph_filter.js','utf8')+';this.go=function(j){j.fields.forEach(function(f){FIELDS[f.id]=f});EXPR=parse("bench>=20");EXT=needsExt(EXPR);TH=needsTH(EXPR);HM=needsHM(EXPR);GND=needsGnd(EXPR);ESEQ=1;ensure("652/1928")};this.end=function(){var b=BINS["652/1928"];return b.match}',c);c.go(J.fields);setTimeout(()=>console.log(asked.join(' ')+' '+c.end()),300)`
	cmd = exec.Command(node, "-e", js)
	cmd.Stdin = bytes.NewReader(job)
	var eb bytes.Buffer
	cmd.Stderr = &eb
	out, err = cmd.Output()
	n := 0
	for _, v := range full.eval(neFiltParse("bench>=20")) {
		n += int(v)
	}
	if want := fmt.Sprintf("core gnd gnd gnd %d", n); err != nil || strings.TrimSpace(string(out)) != want {
		t.Errorf("Worker: %q %v %s, want %q", out, err, eb.String(), want)
	}
}
