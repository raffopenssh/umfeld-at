package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/paulmach/orb/encoding/mvt"
	"github.com/uber/h3-go/v4"
)

func mvtDecodeGz(t *testing.T, gz []byte) *mvt.Layer {
	t.Helper()
	if len(gz) == 0 {
		return &mvt.Layer{}
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(zr)
	layers, err := mvt.Unmarshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(layers) == 0 {
		return &mvt.Layer{}
	}
	return layers[0]
}

// TestNEMVTFilter — `f=` on a tile: at res 12 exactly the matching cells
// remain; below, a hexagon keeps n = matching children, n_all = every child,
// and hexagons without a match are dropped. Same mask as /ne/filter (bin.eval).
func TestNEMVTFilter(t *testing.T) {
	if err := neGlyphLoadFrame(); err != nil {
		t.Skip("frame:", err)
	}
	b := newNEFiltTestBin(5)
	origin, _ := neParseCellHex(b.Hdr.Origin)
	ids := neMVTBinIDs(b, "t")
	// the synthetic bin's polynomial is a stand-in: refit it to the true cell positions so the res-12 path (fitted centres) is exact too
	cells := make([]neFidxCell, b.N)
	ord := make([]int, b.N)
	for k := range cells {
		lon, lat := neCellCentre(ids[k])
		cells[k] = neFidxCell{i: b.IJ[2*k], j: b.IJ[2*k+1], lon: lon, lat: lat}
		ord[k] = k
	}
	if err := neFidxFit(b, cells, ord, h3.Cell(origin)); err != nil {
		t.Fatal(err)
	}
	w, s, e, n := 999.0, 999.0, -999.0, -999.0
	for k := range ids {
		lon, lat := neCellCentre(ids[k])
		w, s, e, n = min(w, lon), min(s, lat), max(e, lon), max(n, lat)
	}
	b.Hdr.BBox = [4]float64{w, s, e, n}
	blob := b.encode("all")
	ll, _ := h3.Cell(neH3ParentFast(ids[b.N/2], 10)).LatLng()
	expr := neFiltParse("d=wald,sl>=10")
	mask := b.eval(expr)
	for _, z := range []int{12, 13} {
		res := neMVTZoomRes(z)
		x0, y0, _, _ := mvtTilesInBox(z, ll.Lng, ll.Lat, ll.Lng, ll.Lat)
		bins := [][2]int{{0, 0}}
		full, _ := neMVTRenderFromBlobs(z, x0, y0, bins, [][]byte{blob}, []string{"t"}, nil, nil, nil)
		filt, _ := neMVTRenderFromBlobs(z, x0, y0, bins, [][]byte{blob}, []string{"t"}, nil, expr, nil)
		lf, lt := mvtDecodeGz(t, full), mvtDecodeGz(t, filt)
		if len(lf.Features) == 0 {
			t.Fatalf("z%d: no features in the unfiltered tile", z)
		}
		nFull := map[string]int{}
		for _, f := range lf.Features {
			nFull[fmt.Sprint(f.Properties["h3"])] = int(f.Properties["n"].(float64))
			if _, ok := f.Properties["n_all"]; ok {
				t.Errorf("z%d: n_all without a filter", z)
			}
		}
		want := map[uint64]int{}
		for k := range ids {
			if ids[k] != 0 && mask[k] == 1 {
				want[neH3ParentFast(ids[k], res)]++
			}
		}
		seen := 0
		for _, f := range lt.Features {
			h := fmt.Sprint(f.Properties["h3"])
			n, nAll := int(f.Properties["n"].(float64)), int(f.Properties["n_all"].(float64))
			if nAll != nFull[h] {
				t.Errorf("z%d %s: n_all %d ≠ unfiltered n %d", z, h, nAll, nFull[h])
			}
			id, _ := neParseCellHex(h)
			if n != want[id] || n == 0 {
				t.Errorf("z%d %s: n %d ≠ matching children %d", z, h, n, want[id])
			}
			if mp := f.Properties["match_pct"].(float64); mp <= 0 || mp > 100 {
				t.Errorf("z%d %s: match_pct %v", z, h, mp)
			}
			seen++
		}
		for id, n := range want {
			if _, ok := nFull[neCellHex(id)]; ok && n > 0 {
				seen--
			}
		}
		if seen != 0 {
			t.Errorf("z%d: filtered feature set ≠ hexagons with a match (%d off)", z, seen)
		}
	}
	// res 12: the cell set is the mask
	z := 14
	x0, y0, x1, y1 := mvtTilesInBox(z, b.Hdr.BBox[0], b.Hdr.BBox[1], b.Hdr.BBox[2], b.Hdr.BBox[3])
	var gotFull, gotFilt int
	for x := x0; x <= x1; x++ {
		for y := y0; y <= y1; y++ {
			full, _ := neMVTRenderFromBlobs(z, x, y, [][2]int{{0, 0}}, [][]byte{blob}, []string{"t"}, nil, nil, nil)
			filt, _ := neMVTRenderFromBlobs(z, x, y, [][2]int{{0, 0}}, [][]byte{blob}, []string{"t"}, nil, expr, nil)
			lf, lt := mvtDecodeGz(t, full), mvtDecodeGz(t, filt)
			gotFull += len(lf.Features)
			for _, f := range lt.Features {
				id, _ := neParseCellHex(fmt.Sprint(f.Properties["h3"]))
				k := -1
				for q := range ids {
					if ids[q] == id {
						k = q
					}
				}
				if k < 0 || mask[k] != 1 {
					t.Errorf("z14: cell %x in the filtered tile does not match", id)
				}
				gotFilt++
			}
		}
	}
	wantMatch := 0
	for k := range mask {
		wantMatch += int(mask[k])
	}
	if gotFull == 0 || gotFilt == 0 || gotFilt >= gotFull || gotFilt > wantMatch {
		t.Errorf("z14: full %d filtered %d matching %d", gotFull, gotFilt, wantMatch)
	}
	// a selection mask (u=): half the cells by longitude. layer(sel) ∪ veil(sel) = every cell, disjoint;
	// with the filter the layer is selection ∧ filter and the veil its complement
	mid := (b.Hdr.BBox[0] + b.Hdr.BBox[2]) / 2
	um := &neMVTMask{key: "t", bbox: [4]float64{b.Hdr.BBox[0], b.Hdr.BBox[1], mid, b.Hdr.BBox[3]},
		member: func(id uint64, lon, lat float64) float64 {
			if lon <= mid {
				return 1
			}
			return 0
		}}
	count := func(e *neFiltExpr) (n, bad int) {
		for x := x0; x <= x1; x++ {
			for y := y0; y <= y1; y++ {
				gz, _ := neMVTRenderFromBlobs(z, x, y, [][2]int{{0, 0}}, [][]byte{blob}, []string{"t"}, nil, e, um)
				for _, f := range mvtDecodeGz(t, gz).Features {
					id, _ := neParseCellHex(fmt.Sprint(f.Properties["h3"]))
					lon, _ := neCellCentre(id)
					k := -1
					for q := range ids {
						if ids[q] == id {
							k = q
						}
					}
					in := lon <= mid && (e == nil || e.empty() || k >= 0 && mask[k] == 1)
					if in == (e != nil && e.Veil) {
						bad++
					}
					n++
				}
			}
		}
		return
	}
	veilOnly, veilExpr := &neFiltExpr{Veil: true}, neFiltParse("d=wald,sl>=10")
	veilExpr.Veil = true
	nSel, b1 := count(nil)
	nOut, b2 := count(veilOnly)
	nSelF, b3 := count(expr)
	nOutF, b4 := count(veilExpr)
	if b1+b2+b3+b4 != 0 || nSel == 0 || nOut == 0 || nSel+nOut != gotFull || nSelF == 0 || nSelF >= gotFilt || nSelF+nOutF != gotFull {
		t.Errorf("mask: selection %d + veil %d (full %d), selection∧filter %d (filter %d) + veil %d; misplaced %d %d %d %d", nSel, nOut, gotFull, nSelF, gotFilt, nOutF, b1, b2, b3, b4)
	}
	// TileJSON carries the filter in the tile URL and the extra fields
	rr := httptest.NewRecorder()
	handleNEMVT(rr, httptest.NewRequest("GET", "/api/v1/ne/mvt.json?f=d%3Dwald%2Csl%3E%3D10", nil), "mvt.json")
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "{z}/{x}/{y}.pbf?f=") || !strings.Contains(rr.Body.String(), `"n_all"`) || !strings.Contains(rr.Body.String(), `"match_pct"`) {
		t.Errorf("mvt.json?f=: %d %s", rr.Code, rr.Body.String())
	}
	// NEI1 cell list body for the peers
	body := neStatsCellsBody([]uint64{3, 1, 2})
	zr, _ := gzip.NewReader(bytes.NewReader(body))
	raw, _ := io.ReadAll(zr)
	if string(raw[:4]) != "NEI1" || len(raw) != 8+24 || raw[4] != 3 || raw[8] != 1 || raw[16] != 2 || raw[24] != 3 {
		t.Errorf("NEI1 body: %x", raw)
	}
}

// TestNEMVTMaskCompanions — u=<selection> on everything a share export hands out beside the cell tiles: the
// tree tiles, trees.geojson and the OGC items hold the trees whose CELL is a member (the cell tiles' own
// membership, so crowns end where the cells do), cells.geojson and an archive tile (clip) the member cells;
// the project carries u= on its tree layers — live and beside an archive — and every cache keeps a
// selection apart from the plain answer.
func TestNEMVTMaskCompanions(t *testing.T) {
	const mid = 16.1790
	// west of mid is the selection; 16.1780 / 16.1800 lie ~75 m either side, cells are ~10 m
	trees := [][3]float64{{16.1780, 48.2507, 26}, {16.17805, 48.2509, 12}, {16.1800, 48.2507, 31}, {16.18005, 48.2509, 9}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := neMVTParseBox(r.URL.Query().Get("bbox"))
		var lon, lat, h []float64
		for _, x := range trees {
			if x[0] >= b[0] && x[0] <= b[2] && x[1] >= b[1] && x[1] <= b[3] {
				lon, lat, h = append(lon, x[0]), append(lat, x[1]), append(h, x[2])
			}
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"ready": true, "columns": map[string]interface{}{"lon": lon, "lat": lat, "h_m": h}})
	}))
	defer srv.Close()
	pc0 := peers()
	setPeersForTest(peerConf{PublicURL: "https://umfeld.example", ObsName: "obs-peer", ObsAPI: srv.URL})
	defer setPeersForTest(pc0)
	drop := func() {
		neLayerLRU.dropPrefix("treep/")
		neLayerLRU.dropPrefix("tree/")
		neLayerLRU.dropPrefix("treej/")
	}
	drop()
	defer drop()
	const tok = "sel=masktest" // resolved from the mask table: a unit needs no data here
	um := &neMVTMask{key: tok, name: "west half", bbox: [4]float64{16.17, 48.24, mid, 48.26}, at: time.Now(),
		member: func(id uint64, lon, lat float64) float64 {
			if lon <= mid {
				return 1
			}
			return 0
		}}
	neMVTMaskMu.Lock()
	neMVTMasks[tok] = um
	neMVTMaskMu.Unlock()
	defer func() { neMVTMaskMu.Lock(); delete(neMVTMasks, tok); neMVTMaskMu.Unlock() }()
	uq := "u=" + url.QueryEscape(tok)

	// tree tiles: the selection's trees, cached apart from the plain tile; a tile beyond the selection is empty
	x0, y0, _, _ := mvtTilesInBox(neLayerTreesZ, 16.1780, 48.2507, 16.1780, 48.2507)
	x1, _, _, _ := mvtTilesInBox(neLayerTreesZ, 16.1800, 48.2507, 16.1800, 48.2507)
	tileN := func(m *neMVTMask) (n int) {
		for x := x0; x <= x1; x++ {
			gz, whole, err := neLayerTrees(neLayerTreesZ, x, y0, "", "", m, false)
			if err != nil || !whole {
				t.Fatalf("tree tile: whole=%v err=%v", whole, err)
			}
			for _, f := range mvtDecodeGz(t, gz).Features {
				if h, _ := f.Properties["h"].(float64); m != nil && h != 26 && h != 12 {
					t.Errorf("tree tile under the selection holds the %v m tree outside it", h)
				}
				n++
			}
		}
		return
	}
	if all, sel, again := tileN(nil), tileN(um), tileN(nil); all < 4 || sel < 2 || sel >= all || again != all {
		t.Errorf("tree tiles: %d plain, %d in the selection, %d plain again", all, sel, again)
	}
	if gz, whole, err := neLayerTrees(neLayerTreesZ, x0+40, y0, "", "", um, false); len(gz) != 0 || !whole || err != nil {
		t.Errorf("tree tile beyond the selection: %d bytes", len(gz))
	}
	hs := func(body string) (n int, out bool) {
		var m struct {
			Features []struct {
				Properties struct {
					H float64 `json:"h"`
				} `json:"properties"`
			} `json:"features"`
		}
		json.Unmarshal([]byte(body), &m)
		for _, f := range m.Features {
			out = out || f.Properties.H == 31 || f.Properties.H == 9
		}
		return len(m.Features), out
	}
	get := func(h func(w http.ResponseWriter, r *http.Request), p string) (int, string) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", p, nil)
		r.Host = "umfeld.example"
		h(w, r)
		return w.Code, w.Body.String()
	}
	const box = "bbox=16.177,48.250,16.181,48.252"
	// trees.geojson
	for q, want := range map[string]int{box: 4, box + "&" + uq: 2, uq + "&" + box + "&ht=20..": 1, "bbox=16.1795,48.250,16.181,48.252&" + uq: 0} {
		c, body := get(handleNELayerTreesGeoJSON, "/api/v1/ne/mvt/trees.geojson?"+q)
		if n, out := hs(body); c != 200 || n != want || out && strings.Contains(q, "u=") {
			t.Errorf("trees.geojson?%s → %d, %d trees (want %d), outside=%v", q, c, n, want, out)
		}
	}
	if c, _ := get(handleNELayerTreesGeoJSON, "/api/v1/ne/mvt/trees.geojson?"+box+"&u=h3%3D8c1e15a4d2a01ff"); c != 400 {
		t.Errorf("trees.geojson with a cell as selection → %d, want 400", c)
	}
	// OGC items: the same trees; the selection travels through the landing links and the next link
	ogc := func(w http.ResponseWriter, r *http.Request) {
		handleNEOGC(w, r, strings.TrimPrefix(r.URL.Path, "/api/v1/ne/"))
	}
	const B = "/api/v1/ne/mvt/ogc"
	for q, want := range map[string]int{box: 4, box + "&" + uq: 2, box + "&ht=20..&" + uq: 1, "bbox=16.1795,48.250,16.181,48.252&" + uq: 0, "bbox=16.0,48.1,16.4,48.4&" + uq: 2} {
		c, body := get(ogc, B+"/collections/trees/items?"+q)
		if n, out := hs(body); c != 200 || n != want || out && strings.Contains(q, "u=") {
			t.Errorf("ogc items?%s → %d, %d trees (want %d), outside=%v: %.200s", q, c, n, want, out, body)
		}
	}
	if _, body := get(ogc, B+"?"+uq); !strings.Contains(body, "/collections?"+uq) {
		t.Errorf("ogc landing drops the selection: %s", body)
	}
	if _, body := get(ogc, B+"/collections/trees/items?"+box+"&limit=1&"+uq); !strings.Contains(body, `"rel":"next"`) || !strings.Contains(body, uq) {
		t.Errorf("ogc next link drops the selection: %s", body)
	}
	if c, _ := get(ogc, B+"/collections/trees/items?"+box+"&u=nonsense"); c != 400 {
		t.Errorf("ogc items with a bad selection → %d", c)
	}

	// the project: u= on the tree tiles and the point layer — live, and beside an archive (whose cells are cut already)
	for _, sp := range []neQGSSpec{
		{base: "https://umfeld.example", box: [4]float64{16.17, 48.24, 16.19, 48.26}, name: "t", share: "sel=masktest;trees", unit: tok},
		{base: "https://umfeld.example", box: [4]float64{16.17, 48.24, 16.19, 48.26}, name: "t", share: "sel=masktest;trees", unit: tok, canon: neFiltParse("ht>=20").Canonical()},
		{base: "https://umfeld.example", box: [4]float64{16.17, 48.24, 16.19, 48.26}, name: "t", share: "sel=masktest;trees", unit: tok, archive: "t.pmtiles", maxZ: 14},
	} {
		xml, _ := neQGSProject(sp)
		dec := html.UnescapeString(xml)
		enc := url.QueryEscape(tok)
		tu := regexp.MustCompile(`mvt/trees/\{z\}/\{x\}/\{y\}\.pbf[^"' ]*`).FindString(dec)
		if un, _ := url.QueryUnescape(tu); !strings.Contains(un, "u="+enc) && !strings.Contains(un, "u="+tok) {
			t.Errorf("project (archive=%q f=%q): tree tiles without the selection: %s", sp.archive, sp.canon, tu)
		}
		if sp.archive == "" {
			ou := regexp.MustCompile(`mvt/ogc\?[^"' ]*`).FindString(dec)
			if un, _ := url.QueryUnescape(ou); !strings.Contains(un, "u="+enc) && !strings.Contains(un, "u="+tok) {
				t.Errorf("project (f=%q): tree points without the selection: %s", sp.canon, ou)
			}
			if !strings.Contains(dec, "veil=1") && !strings.Contains(dec, "veil%3D1") {
				t.Errorf("project (f=%q): no veil over what lies outside the selection", sp.canon)
			}
		}
		if !strings.Contains(xml, "in the selection") {
			t.Errorf("project (archive=%q): tree layers not named after the selection", sp.archive)
		}
		// the veils (rendered check 2026-12-03): no translucent veil symbol (honeycomb), the far veil is
		// scale-limited (its overzoomed tiles doubled the veil), selection × filter has both veils
		if strings.Contains(xml, `value="250,250,247,158"`) || strings.Contains(xml, `value="250,250,247,194"`) {
			t.Errorf("project (f=%q): a veil symbol carries the weight — it belongs on the layer", sp.canon)
		}
		if sp.archive == "" {
			// far out the selection is veiled too (u=…&veil=1 below zoom 12, from the sample)
			if strings.Count(xml, `<layername>Selection veil · far zooms</layername>`) != 1 {
				t.Errorf("project (f=%q): no far-zoom veil of the selection", sp.canon)
			}
			// a selection (with or without a filter on the crowns) keeps every crown in sight under the veil, as the page does
			if got := strings.Contains(xml, `all (under the veil)</layername>`); !got {
				t.Errorf("project (f=%q): every-tree layer under the veil = %v", sp.canon, got)
			}
		}
		if sp.archive == "" && sp.canon != "" {
			if strings.Count(xml, `<layername>Selection veil</layername>`) != 1 || strings.Count(xml, `<layername>Filter veil</layername>`) != 1 {
				t.Errorf("project (f=%q): selection × filter wants one Selection veil over one Filter veil", sp.canon)
			}
			if m := regexp.MustCompile(`<maplayer [^>]*>(?:<id>[^<]*</id><datasource>[^<]*</datasource>)<layername>Filter veil · far zooms</layername>`).FindString(xml); !strings.Contains(m, `maxScale="400000"`) {
				t.Errorf("far veil is not limited to scales beyond 1:400 000: %s", m)
			}
		}
	}
	// a height term that leaves the tall trees: tree tiles from zoom 12, every tree a dot, no speck per hexagon
	if neLayerTreesMinZ("43..", "") != neLayerTreesFarZ || neLayerTreesMinZ("", "ht>=43") != neLayerTreesFarZ || neLayerTreesMinZ("20..", "") != neLayerTreesZ || neLayerTreesMinZ("", "") != neLayerTreesZ {
		t.Error("neLayerTreesMinZ: far tree tiles are for height terms ≥ 40 m only")
	}
	if xml, _ := neQGSProject(neQGSSpec{base: "https://umfeld.example", box: [4]float64{16.17, 48.24, 16.19, 48.26}, name: "t", share: "sel=masktest;trees", unit: tok, canon: neFiltParse("ht>=43").Canonical()}); strings.Contains(xml, "mid zooms (speck per cell)") || !strings.Contains(xml, "· far&quot;") && !strings.Contains(xml, `· far"`) {
		t.Error("project with a tall-tree filter: wants the trees as dots at the mid zooms and no speck layer")
	}
	if xml, _ := neQGSProject(neQGSSpec{base: "https://umfeld.example", box: [4]float64{16.17, 48.24, 16.19, 48.26}, name: "t", share: "trees"}); strings.Contains(xml, "u%3D") || strings.Contains(xml, "u=") && strings.Contains(xml, "selection") {
		t.Error("a project without a selection names one")
	}

	// an archive of a selection: its own job, its metadata names the selection, its tiles (clip) hold the member cells
	bx := [4]float64{16.17, 48.24, 16.19, 48.26}
	if a, b := nePMTJobID(bx, 9, 14, "", ""), nePMTJobID(bx, 9, 14, "", tok); a == b {
		t.Error("archive job id ignores the selection")
	}
	if meta := string(neMVTVectorLayersMeta(bx, 9, 14, nil, um)); !strings.Contains(meta, `"selection":{`) || !strings.Contains(meta, tok) {
		t.Errorf("archive metadata lacks the selection: %.300s", meta)
	}
	if meta := string(neMVTVectorLayersMeta(bx, 9, 14, nil, nil)); !strings.Contains(meta, `"selection":null`) {
		t.Errorf("plain archive metadata: %.300s", meta)
	}
	if err := neGlyphLoadFrame(); err != nil {
		t.Skip("frame:", err)
	}
	b := newNEFiltTestBin(5)
	origin, _ := neParseCellHex(b.Hdr.Origin)
	ids := neMVTBinIDs(b, "t")
	cells := make([]neFidxCell, b.N)
	ord := make([]int, b.N)
	w, s, e, n := 999.0, 999.0, -999.0, -999.0
	for k := range cells {
		lon, lat := neCellCentre(ids[k])
		cells[k] = neFidxCell{i: b.IJ[2*k], j: b.IJ[2*k+1], lon: lon, lat: lat}
		ord[k] = k
		w, s, e, n = min(w, lon), min(s, lat), max(e, lon), max(n, lat)
	}
	if err := neFidxFit(b, cells, ord, h3.Cell(origin)); err != nil {
		t.Fatal(err)
	}
	b.Hdr.BBox = [4]float64{w, s, e, n}
	blob := b.encode("all")
	bm := (w + e) / 2
	cm := &neMVTMask{key: "t", bbox: [4]float64{w, s, bm, n}, member: func(id uint64, lon, lat float64) float64 {
		if lon <= bm {
			return 1
		}
		return 0
	}}
	clip := [4]float64{w - 0.001, s - 0.001, e + 0.001, n + 0.001}
	want := 0
	for k := range ids {
		if lon, _ := neCellCentre(ids[k]); ids[k] != 0 && lon <= bm {
			want++
		}
	}
	for _, z := range []int{14, 12} {
		tx0, ty0, tx1, ty1 := mvtTilesInBox(z, clip[0], clip[1], clip[2], clip[3])
		seen, cellsIn := map[string]bool{}, 0
		for x := tx0; x <= tx1; x++ {
			for y := ty0; y <= ty1; y++ {
				gz, _ := neMVTRenderFromBlobs(z, x, y, [][2]int{{0, 0}}, [][]byte{blob}, []string{"t"}, &clip, nil, cm)
				for _, f := range mvtDecodeGz(t, gz).Features {
					hx := fmt.Sprint(f.Properties["h3"])
					if seen[hx] {
						continue
					}
					seen[hx] = true
					if z == 14 {
						id, _ := neParseCellHex(hx)
						if lon, _ := neCellCentre(id); lon > bm {
							t.Fatalf("archive tile z14 holds cell %s outside the selection", hx)
						}
						cellsIn++
					} else {
						nn, _ := f.Properties["n"].(float64)
						cellsIn += int(nn)
					}
				}
			}
		}
		if cellsIn != want {
			t.Errorf("archive tiles z%d: %d cells of the selection, want %d", z, cellsIn, want)
		}
	}
	// cells.geojson: layer ∪ veil = the view, disjoint, by the same membership
	box4 := [4]float64{w - 0.001, s - 0.001, e + 0.001, n + 0.001}
	_, nIn := neCellsJSONRender(box4, 12, [][2]int{{0, 0}}, [][]byte{blob}, []string{"t"}, nil, false, cm)
	_, nOut := neCellsJSONRender(box4, 12, [][2]int{{0, 0}}, [][]byte{blob}, []string{"t"}, nil, true, cm)
	_, nAll := neCellsJSONRender(box4, 12, [][2]int{{0, 0}}, [][]byte{blob}, []string{"t"}, nil, false, nil)
	if nIn != want || nIn+nOut != nAll || nOut == 0 {
		t.Errorf("cells.geojson: %d in the selection (want %d) + %d outside, %d in all", nIn, want, nOut, nAll)
	}
}
