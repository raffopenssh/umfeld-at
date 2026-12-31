package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/uber/h3-go/v4"
)

// hmTestBody — a NEX1 body as the peer writes it (ids delta-coded).
func hmTestBody(res int, ids []uint64, cols map[string][]byte, types map[string]string, scale map[string]float64) []byte {
	type col struct {
		Name  string  `json:"name"`
		Dtype string  `json:"dtype"`
		Bytes int     `json:"bytes"`
		Scale float64 `json:"scale,omitempty"`
	}
	cs := []col{{"id", "u64", 8 * len(ids), 0}}
	var names []string
	for n := range cols {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		cs = append(cs, col{n, types[n], len(cols[n]), scale[n]})
	}
	hj, _ := json.Marshal(map[string]interface{}{"kind": "height_mosaic", "n": len(ids), "res": res, "gen": "t1", "ids": "delta_u64", "columns": cs})
	b := binary.LittleEndian.AppendUint32([]byte("NEX1"), uint32(len(hj)))
	b = append(b, hj...)
	last := uint64(0)
	for _, id := range ids {
		b = binary.LittleEndian.AppendUint64(b, id-last)
		last = id
	}
	for _, n := range names {
		b = append(b, cols[n]...)
	}
	return b
}

func hmTestIDs(lon, lat float64, res, k int) []uint64 {
	c, _ := h3.LatLngToCell(h3.NewLatLng(lat, lon), res)
	d, _ := c.GridDisk(k)
	var o []uint64
	for _, x := range d {
		o = append(o, uint64(x))
	}
	sort.Slice(o, func(i, j int) bool { return o[i] < o[j] })
	return o
}

// hmTestNat — res-10, 9 and 8 tables around a point; every hexagon has log2 = lg, 30 m stands, 900 m altitude.
func hmTestNat(t *testing.T, lon, lat, lg float64) *neHMNat {
	t.Helper()
	var tabs [3]*neHMTable
	for i, k := range []int{40, 15, 6} {
		ids := hmTestIDs(lon, lat, 10-i, k)
		n := len(ids)
		c := map[string][]byte{"mosaic_log2": make([]byte, n), "stand_h": make([]byte, n), "share": make([]byte, n), "als_year": make([]byte, n)}
		for q := 0; q < n; q++ {
			c["mosaic_log2"][q], c["stand_h"][q], c["share"][q] = byte(int8(math.Round(lg/0.05))), 120, 254
			c["als_year"][q] = byte(q % 2 * 21) // every other one: flight year unknown
		}
		tab, err := neHMParse(hmTestBody(10-i, ids, c, map[string]string{"mosaic_log2": "i8", "stand_h": "u8", "share": "u8", "als_year": "u8"},
			map[string]float64{"mosaic_log2": 0.05, "stand_h": 0.25, "share": 1. / 254}), neHMNatCols)
		if err != nil {
			t.Fatal(err)
		}
		tabs[i] = tab
	}
	el := make([]uint16, tabs[0].N)
	for q := range el {
		el[q] = 900
	}
	p := filepath.Join(t.TempDir(), "nat_mosaic.bin")
	if err := neHMNatWrite(p, &neHMNatHdr{Gen: "t1"}, tabs, el); err != nil {
		t.Fatal(err)
	}
	nat, err := neHMNatOpen(p)
	if err != nil {
		t.Fatal(err)
	}
	return nat
}

func hmTestUse(t *testing.T, nat *neHMNat) {
	if err := neGlyphLoadFrame(); err != nil {
		t.Fatal(err)
	}
	old := neHMState.cur.Swap(nat)
	t.Cleanup(func() { neHMState.cur.Store(old) })
}

// The usual value: the peer's control medians at the usual stand height, and no step between altitudes.
func TestHMUsual(t *testing.T) {
	for _, c := range []struct{ el, want float64 }{{500, .098}, {1100, .113}, {1500, .159}, {1900, .259}} {
		if got := math.Exp2(neHMUsual(c.el, neHMUsualH(c.el))); math.Abs(math.Log2(got/c.want)) > 0.35 {
			t.Errorf("usual at %g m = %.3f, control median %.3f", c.el, got, c.want)
		}
	}
	for st := 5.0; st <= 50; st += 2.5 {
		for el := 0.0; el < 3000; el += 10 {
			if d := math.Abs(neHMUsual(el+10, st) - neHMUsual(el, st)); d > 0.12 {
				t.Fatalf("step of %.2f between %g and %g m at stand %g m", d, el, el+10, st)
			}
		}
	}
}

func TestHMClass(t *testing.T) {
	for dev, want := range map[float64]int{-1.5: 0, -1: 0, -0.5: 1, 0: 2, 0.39: 2, 0.6: 3, 1: 4} {
		if got := neHMClass(dev); got != want {
			t.Errorf("class(%g) = %d, want %d", dev, got, want)
		}
	}
}

// 0.00 is a measured value and is drawn; a hexagon without a row draws nothing; an unknown year stays unknown.
func TestHMZeroNullYear(t *testing.T) {
	const lon, lat = 14.6512, 47.5512
	nat := hmTestNat(t, lon, lat, -4)
	hmTestUse(t, nat)
	ids := hmTestIDs(lon, lat, 11, 12)
	gap := ids[len(ids)/2]
	var keep []uint64
	var mos, st, yr []byte
	for k, id := range ids {
		if id == gap {
			continue
		}
		keep, mos, st = append(keep, id), append(mos, 0), append(st, 120)
		yr = append(yr, []byte{255, 21}[k%2])
	}
	b, err := neHMBuild(hmTestBody(11, keep, map[string][]byte{"mosaic": mos, "stand_h": st, "als_year": yr},
		map[string]string{"mosaic": "u8", "stand_h": "u8", "als_year": "u8"}, map[string]float64{"mosaic": 0.01, "stand_h": 0.25}), nat)
	if err != nil {
		t.Fatal(err)
	}
	k := neHMBlockOf(neCellCentre(gap))
	neHMMu.Lock()
	neHMPutLocked(k, b)
	neHMMu.Unlock()
	defer func() { neHMMu.Lock(); delete(neHMLRU, k); neHMMu.Unlock() }()

	r := b.row(0)
	if !r.ok || r.mos != 0 || math.IsInf(r.lg, 0) || r.lg != math.Log2(neHMFloor) {
		t.Fatalf("0.00 read as %+v", r)
	}
	if neHMInk(&r) == 0 {
		t.Fatal("0.00 draws nothing")
	}
	for q := range b.ids {
		if y := b.row(q).year; y != 0 && y != 2021 {
			t.Fatalf("year %d", y)
		}
	}
	if r, coarse := neHMCell(gap, 0); r.ok || coarse {
		t.Fatalf("a hexagon without a row has a value: %+v (coarse %v)", r, coarse)
	}
	// the picture: transparent in the gap, ink around it
	L := neGlyphLODs[0]
	gx, gy := neGlyphProj(neCellCentre(gap))
	g := &neGlyphTileGeom{lod: L, x0: gx - 2, y0: gy - 2, pw: int(4 * L.px), ph: int(4 * L.px)}
	var m neHMMeta
	glon, glat := neCellCentre(gap)
	img := neHMRender(nat, g, glon-0.002, glat-0.0015, glon+0.002, glat+0.0015, 0, 11, true, &m)
	mid := int(2 * L.px)
	if img.ColorIndexAt(mid, mid) != 0 {
		t.Error("no value, but ink")
	}
	var nb uint64
	for _, id := range keep {
		if d, err := h3.GridDistance(h3.Cell(id), h3.Cell(gap)); err == nil && d == 1 {
			nb = id
		}
	}
	nx, ny := neGlyphProj(neCellCentre(nb))
	if img.ColorIndexAt(int((nx-g.x0)*L.px), int((ny-g.y0)*L.px)) == 0 {
		t.Errorf("0.00 left no ink: at %.1f %.1f of %d %d, m %+v", (nx-g.x0)*L.px, (ny-g.y0)*L.px, g.pw, g.ph, m)
	}
}

// One colour logic at every zoom: the same measurement is the same ink from the res-8 table to the res-11 cell.
func TestHMSameInkEveryZoom(t *testing.T) {
	const lon, lat = 14.6512, 47.5512
	nat := hmTestNat(t, lon, lat, -2)
	hmTestUse(t, nat)
	var ink []uint8
	var mix []int
	for i, res := range []int{10, 9, 8} {
		id := hmTestIDs(lon, lat, res, 0)[0]
		r := nat.at(id)
		if !r.known() || r.elev != 900 {
			t.Fatalf("res %d: %+v", res, r)
		}
		ink, mix = append(ink, neHMInk(&r)), append(mix, r.mix())
		if ink[i] != ink[0] || mix[i] != mix[0] {
			t.Errorf("res %d: ink %d mix %d, res 10: %d %d", res, ink[i], mix[i], ink[0], mix[0])
		}
	}
	b := &neHMBlock{mos: []byte{25}, st: []byte{120}, yr: []byte{255}, el: []uint16{900}}
	r := b.row(0)
	if neHMInk(&r) != ink[0] || r.mix() != mix[0] {
		t.Errorf("res 11: ink %d mix %d, res 10: %d %d", neHMInk(&r), r.mix(), ink[0], mix[0])
	}
	for _, res := range []int{7, 6} { // folded
		f := nat.fold(hmTestIDs(lon, lat, res, 0)[0])
		if !f.ok || f.mix() != mix[0] {
			t.Errorf("res %d folds to %+v mix %d, want %d", res, f, f.mix(), mix[0])
		}
	}
	if f := nat.fold(hmTestIDs(10, 47, 7, 0)[0]); f.ok {
		t.Error("a fold without rows has a value")
	}
}

// A column that is not what it should be is refused, never read as something else.
func TestHMParseRefuses(t *testing.T) {
	ids := hmTestIDs(14.6, 47.5, 11, 1)
	c := map[string][]byte{"mosaic": make([]byte, len(ids)), "stand_h": make([]byte, len(ids)), "als_year": make([]byte, len(ids))}
	ty := map[string]string{"mosaic": "u8", "stand_h": "u8", "als_year": "u8"}
	if _, err := neHMParse(hmTestBody(11, ids, c, ty, map[string]float64{"mosaic": 0.02, "stand_h": 0.25}), neHMCellCols); err == nil {
		t.Error("another scale was accepted")
	}
	delete(c, "als_year")
	if _, err := neHMParse(hmTestBody(11, ids, c, ty, map[string]float64{"mosaic": 0.01, "stand_h": 0.25}), neHMCellCols); err == nil {
		t.Error("a missing column was accepted")
	}
}

func TestQGSMosaic(t *testing.T) {
	v := neQGSViewOf("#at=1,2;full;trees=m;z=12")
	if !v.trees || !v.treesM || v.hmQ() != "hm=1" {
		t.Fatalf("trees=m: %+v", v)
	}
	if h := neQGSViewOf("#kg=1;trees=h"); h.treesM || h.hmQ() != "" {
		t.Fatal("heights read as mosaic")
	}
}

// Reduced tiles fold values, not colours: orange beside blue-green is "usual", never an ink off the ramp; bare pixels
// stay bare; a hexagon's own ink survives the fold.
func TestHMFoldPx(t *testing.T) {
	ink := func(h, s, f int) uint8 { return uint8(1 + (h*neHMStr+s)*neHMFade + f) }
	p := image.NewPaletted(image.Rect(0, 0, 8, 2), neHMPals[0])
	set := func(x int, c ...uint8) {
		for k, v := range c {
			p.Pix[(k/2)*p.Stride+2*x+k%2] = v
		}
	}
	a, b := ink(0, 2, neHMFade-1), ink(neHMHues-1, 2, neHMFade-1)
	set(0, a, a, a, a)
	set(1, a, b, a, b)
	set(3, neHMInkNone, neHMInkNone, neHMInkNone, neHMInkNone)
	o := neHMFoldPx(p, 2)
	for x, want := range []uint8{a, ink((neHMHues-1)/2, 2, neHMFade-1), 0, neHMInkNone} {
		if got := o.Pix[x]; got != want {
			t.Errorf("pixel %d: ink %d, want %d", x, got, want)
		}
	}
}

// The two sides of the ramp stay apart, also for red-green colour blindness (Machado 2009, severity 1; distance in
// OKLab ×100), and the further from usual the further apart: both ends pale or both dark meet.
func TestHMInksApart(t *testing.T) {
	sims := map[string][3][3]float64{
		"normal": {{1, 0, 0}, {0, 1, 0}, {0, 0, 1}},
		"deutan": {{.367322, .860646, -.227968}, {.280085, .672501, .047413}, {-.011820, .042940, .968881}},
		"protan": {{.152286, 1.052583, -.204868}, {.114503, .786281, .099216}, {-.003882, -.048116, 1.051998}},
	}
	lab := func(c [3]uint8, m [3][3]float64) (o [3]float64) {
		var l, q [3]float64
		for k, v := range c {
			if l[k] = float64(v) / 255; l[k] <= .04045 {
				l[k] /= 12.92
			} else {
				l[k] = math.Pow((l[k]+.055)/1.055, 2.4)
			}
		}
		for k := range q {
			q[k] = math.Max(0, math.Min(1, m[k][0]*l[0]+m[k][1]*l[1]+m[k][2]*l[2]))
		}
		a := math.Cbrt(.4122214708*q[0] + .5363325363*q[1] + .0514459929*q[2])
		b := math.Cbrt(.2119034982*q[0] + .6806995451*q[1] + .1073969566*q[2])
		c3 := math.Cbrt(.0883024619*q[0] + .2817188376*q[1] + .6299787005*q[2])
		return [3]float64{100 * (.2104542553*a + .793617785*b - .0040720468*c3), 100 * (1.9779984951*a - 2.428592205*b + .4505937099*c3), 100 * (.0259040371*a + .7827717662*b - .808675766*c3)}
	}
	for dark := range neHMInks {
		for name, m := range sims {
			last := 0.0
			for k := 2; k >= 0; k-- {
				a, b := lab(neHMInks[dark][k], m), lab(neHMInks[dark][6-k], m)
				d := math.Sqrt((a[0]-b[0])*(a[0]-b[0]) + (a[1]-b[1])*(a[1]-b[1]) + (a[2]-b[2])*(a[2]-b[2]))
				if d < last-2 {
					t.Errorf("page %d, %s: stop %d and its mirror are %.0f apart, the pair inside them %.0f", dark, name, k, d, last)
				}
				last = d
			}
			if last < 13 {
				t.Errorf("page %d, %s: the ends are only %.0f apart", dark, name, last)
			}
		}
	}
}

// A block the peer owes: the figure stands on res-10 values and says so — its own cache key, hmLate on the bin.
func TestHMLateIsSaid(t *testing.T) {
	const lon, lat = 14.6512, 47.5512
	hmTestUse(t, hmTestNat(t, lon, lat, -4))
	k := neHMBlockOf(lon, lat)
	neHMMu.Lock()
	neHMPark[k] = time.Now().Add(time.Hour) // the peer does not answer
	neHMMu.Unlock()
	drop := func() { neHMMu.Lock(); delete(neHMPark, k); delete(neHMLRU, k); neHMMu.Unlock() }
	defer drop()
	o, _ := h3.LatLngToCell(h3.NewLatLng(lat, lon), 12)
	bin := func() *neFidxBin {
		b := &neFidxBin{N: 1, IJ: []int32{0, 0}, Cols: map[string][]byte{}}
		b.Hdr.Origin = neCellHex(uint64(o))
		return b
	}
	e, plain := neFiltParse("mix<=70"), neFiltParse("ht>=20")
	box := [4]float64{lon - 0.001, lat - 0.001, lon + 0.001, lat + 0.001}
	b := bin()
	b.eval(e)
	if !b.hmLate() || e.hmKeyIn(box, 0) == neHMKey() {
		t.Error("a missing block is not said")
	}
	if k := plain.hmKeyIn(box, 0); k != "" {
		t.Errorf("a filter without the mosaic is keyed %q", k)
	}
	drop()
	neHMMu.Lock()
	neHMPutLocked(k, &neHMBlock{gen: "t1", nat: neHMGet()})
	neHMMu.Unlock()
	b = bin()
	b.eval(e)
	if b.hmLate() || e.hmKeyIn(box, 0) != neHMKey() {
		t.Error("the block is here, but the answer still counts as late")
	}
}

// TestHMFarClasses — the far legend counts stands: a hexagon whose stands are half alike, half mixed is not "as usual",
// neither far out nor in a large selection's shares; the rows under a coarser hexagon are exactly its children.
func TestHMFarClasses(t *testing.T) {
	nat := hmTestNat(t, 14.6, 47.6, -2)
	hmTestUse(t, nat)
	l := &nat.lv[0]
	for _, res := range []int{7, 8, 9} {
		n := map[uint64]int{}
		for q := 0; q < l.n; q++ {
			n[neH3ParentFast(l.id(q), res)]++
		}
		for id, want := range n {
			a, b := l.under(id, res)
			if b-a != want || neH3ParentFast(l.id(a), res) != id || neH3ParentFast(l.id(b-1), res) != id {
				t.Fatalf("res %d %x: rows %d..%d, want %d", res, id, a, b, want)
			}
		}
	}
	lg := bytes.Clone(l.lg)
	for q := range lg {
		lg[q] = byte(int8([]float64{-6, 1}[q%2] / 0.05)) // far below and far above the usual value at 900 m, 30 m
	}
	mix := *nat
	mix.lv[0].lg = lg
	var c [5]float64
	for _, h := range neHMFarClasses(&mix) {
		for k, a := range h {
			c[k] += a
		}
	}
	if s := c[0] + c[1] + c[2] + c[3] + c[4]; s == 0 || c[2] != 0 || math.Abs(c[0]/s-0.5) > 0.02 || math.Abs(c[4]/s-0.5) > 0.02 {
		t.Errorf("classes %v", c)
	}
	var far struct{ C, W []int }
	if err := json.Unmarshal(neHMFarBody(nat), &far); err != nil || len(far.C) != 5*len(far.W) {
		t.Errorf("far body: %d class figures for %d hexagons, %v", len(far.C), len(far.W), err)
	}
}

// The peer adds a column: same generation, new ETag. The tables and the blocks kept on disk are asked for again,
// the pictures' key does not move; with the ETag unchanged the block comes from disk.
func TestHMBlockFollowsETag(t *testing.T) {
	const lon, lat = 14.6512, 47.5512
	hmTestUse(t, hmTestNat(t, lon, lat, -2))
	t.Chdir(t.TempDir()) // nat_mosaic.bin and the tile store are written here
	neGlyphTileDiskInit()
	on := neGlyphTileDiskOn
	neGlyphTileDiskOn = true
	etag, spread := `"hm-mosaic-1-t1-r10"`, false
	tables, blocks := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cols, ty := map[string][]byte{}, map[string]string{"mosaic_log2": "i8", "mosaic": "u8", "stand_h": "u8", "share": "u8", "als_year": "u8", "spread_m": "u8"}
		sc := map[string]float64{"mosaic_log2": 0.05, "mosaic": 0.01, "stand_h": 0.25, "share": 1. / 254, "spread_m": 0.1}
		res, ids, names := 11, hmTestIDs(lon, lat, 11, 12), []string{"mosaic", "stand_h", "als_year"}
		if q := r.URL.Query().Get("res"); q != "" {
			if etag != "" && r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(304)
				return
			}
			tables++
			res = map[string]int{"10": 10, "9": 9, "8": 8}[q]
			ids, names = hmTestIDs(lon, lat, res, map[int]int{10: 40, 9: 15, 8: 6}[res]), []string{"mosaic_log2", "stand_h", "share", "als_year"}
			if etag != "" {
				w.Header().Set("ETag", etag)
			}
		} else {
			blocks++
		}
		if spread {
			names = append(names, "spread_m")
		}
		for _, n := range names {
			cols[n] = bytes.Repeat([]byte{20}, len(ids))
		}
		_, _ = w.Write(hmTestBody(res, ids, cols, ty, sc))
	}))
	base := neHMBase
	neHMBase = func() string { return srv.URL }
	k := neHMBlockOf(lon, lat)
	drop := func() { neHMMu.Lock(); delete(neHMPark, k); delete(neHMLRU, k); neHMMu.Unlock() }
	t.Cleanup(func() { drop(); srv.Close(); neHMBase = base; neGlyphTileDiskOn = on })
	refresh := func(want int) {
		t.Helper()
		tables = 0
		if err := neHMRefresh(); err != nil {
			t.Fatal(err)
		}
		if tables != want {
			t.Fatalf("%d national tables fetched, want %d", tables, want)
		}
	}
	get := func(what string, want int) {
		t.Helper()
		drop()
		if b := neHMBlockGet(k[0], k[1], 5*time.Second); b == nil || len(b.ids) == 0 {
			t.Fatalf("%s: no block", what)
		}
		for len(neGlyphTileDiskQ) > 0 { // the writer does not run in tests
			it := <-neGlyphTileDiskQ
			neGlyphTileDiskWrite(it[0], it[1])
		}
		if blocks != want {
			t.Fatalf("%s: %d block requests so far, want %d", what, blocks, want)
		}
	}
	refresh(3)
	key := neHMKey()
	get("first", 1)
	refresh(0) // 304
	get("same ETag", 1)

	etag, spread = `"hm-mosaic-1-t1-f2-r10"`, true
	refresh(3)
	if neHMKey() != key {
		t.Errorf("the pictures' key moved with the ETag: %s, was %s", neHMKey(), key)
	}
	get("new ETag", 2)
	get("new ETag, from disk", 2)

	etag = ""
	refresh(3) // no ETag sent: nothing to compare, fetched in full
	if got := neHMDiskKey(k[0], k[1], neHMGet()); got != "hmblk/1/146/475/t1" {
		t.Errorf("key without an ETag: %s", got)
	}
	get("no ETag", 3)
	get("no ETag, from disk", 3)
}

// A block that came in another generation than the tables is not kept as good: after two minutes it is asked for again.
func TestHMBlockOfOtherGen(t *testing.T) {
	nat := &neHMNat{neHMNatHdr: neHMNatHdr{Gen: "new"}}
	old := time.Now().Add(-3 * time.Minute)
	for _, c := range []struct {
		what string
		b    *neHMBlock
		want bool
	}{
		{"same generation", &neHMBlock{gen: "new", nat: nat, at: old}, true},
		{"other generation, just in", &neHMBlock{gen: "old", nat: nat, at: time.Now()}, true},
		{"other generation, minutes ago", &neHMBlock{gen: "old", nat: nat, at: old}, false},
		{"read with earlier tables", &neHMBlock{gen: "new", nat: &neHMNat{}, at: old}, false},
	} {
		if got := c.b.fresh(nat); got != c.want {
			t.Errorf("%s: fresh = %v, want %v", c.what, got, c.want)
		}
	}
}

// While the peer changes over: values of an old block are shown, but no picture, filter column or figure made from
// them counts as finished, or they would be kept under the new generation's key.
func TestHMOldGenIsNotFinal(t *testing.T) {
	const lon, lat = 14.6512, 47.5512
	nat := hmTestNat(t, lon, lat, -2)
	hmTestUse(t, nat)
	k := neHMBlockOf(lon, lat)
	ids := hmTestIDs(lon, lat, 11, 12)
	n := len(ids)
	b, err := neHMBuild(hmTestBody(11, ids, map[string][]byte{"mosaic": bytes.Repeat([]byte{20}, n), "stand_h": bytes.Repeat([]byte{120}, n), "als_year": bytes.Repeat([]byte{21}, n)},
		map[string]string{"mosaic": "u8", "stand_h": "u8", "als_year": "u8"}, map[string]float64{"mosaic": 0.01, "stand_h": 0.25}), nat)
	if err != nil {
		t.Fatal(err)
	}
	wood := make([]bool, n)
	for q := range wood {
		wood[q] = true
	}
	b.wood.Store(&wood)
	neHMMu.Lock()
	neHMPutLocked(k, b)
	neHMMu.Unlock()
	defer func() { neHMMu.Lock(); delete(neHMLRU, k); neHMMu.Unlock() }()
	L := neGlyphLODs[0]
	i, j := int(math.Floor(lon/L.deg)), int(math.Floor(lat/L.deg))
	for _, gen := range []string{"t1", "earlier"} {
		b.gen = gen
		final := gen == nat.Gen
		if r, coarse := neHMCell(ids[n/2], 0); !r.ok || coarse == final {
			t.Errorf("gen %s: cell ok %v, unfinished %v", gen, r.ok, coarse)
		}
		if got := neHMWarm(lon-0.001, lat-0.001, lon+0.001, lat+0.001, 0); got != final {
			t.Errorf("gen %s: warm = %v", gen, got)
		}
		g, w, s, e, nn, ok := neGlyphTileGeomBleed(L, i, j, L.picRing())
		if !ok {
			t.Fatal("geometry")
		}
		var m neHMMeta
		neHMRender(nat, &g, w, s, e, nn, 0, 11, true, &m)
		if (m.pend == 0) != final {
			t.Errorf("gen %s: %d blocks pending in the picture", gen, m.pend)
		}
	}
}
