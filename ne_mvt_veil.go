// ne_mvt_veil.go — the page's veils for QGIS, as the page draws them.
//
//	GET /api/v1/ne/mvt/pic/flt/{z}/{x}/{y}.png?f=<expr>
//	    the FILTER veil: the page's own veil picture (neGlyphFltImage — every
//	    cell that fails the expression in white, the passing cells cut out,
//	    grown to a screen pixel, hairline, feather) on the XYZ grid. A project
//	    lays it over the map at the page's weight; nothing is re-drawn by a
//	    style, so the two cannot differ.
//
//	GET /api/v1/ne/mvt/veil.geojson?u=<selection>[&inverse=1]
//	    the SELECTION as polygons — the outline the page's veil is cut by:
//	    a Gemeinde / Bezirk / Land / site by its outline, a KG as the union of
//	    its cells, an upload as uploaded; set expressions (∩, −) resolved.
//	    One feature per member. A project draws it with QGIS's inverted-polygon
//	    renderer: the veil is everything outside. `inverse=1` is that outside
//	    as a polygon itself (a frame around Austria minus the selection).
//
//	GET /api/v1/ne/mvt/veil.geojson?bbox=w,s,e,n&f=<expr>[&u=][&inverse=1]
//	    the FILTER RESULT of a view as one dissolved MultiPolygon (the cells
//	    that pass, inside the selection when u= is given) — a mask for
//	    clipping, zonal statistics, a print layout. `inverse=1`: the veiled
//	    part of the box instead.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	polyclip "github.com/ctessum/polyclip-go"
	"github.com/uber/h3-go/v4"
)

const (
	neVeilPicMinZ  = 10      // zoom 10 ≈ the page's last cell-exact view (≈ 75 km across a screen); farther out the hexagon sheets take over
	neVeilMaxCells = 400_000 // matching cells one dissolve takes
	neVeilMaxVerts = 400_000 // outline vertices a set operation takes
	neVeilPicWait  = 20 * time.Second
)

var (
	neVeilServed [3]int64 // pic, selection, filter result
	neVeilMu     sync.Mutex
)

// NEVeilStats — the inflight line `ne_mvt.veil`.
func NEVeilStats() map[string]interface{} {
	neVeilMu.Lock()
	defer neVeilMu.Unlock()
	return map[string]interface{}{"pic": neVeilServed[0], "selection": neVeilServed[1], "filter_result": neVeilServed[2]}
}

func neVeilCount(i int) {
	neVeilMu.Lock()
	neVeilServed[i]++
	neVeilMu.Unlock()
}

// ── the filter veil as a picture ─────────────────────────────────────────────

// neLayerPicFlt — one XYZ tile of the page's filter veil. keep=false: bins were
// still building (the tile shows the national sample there) — not to be cached.
func neLayerPicFlt(z, x, y int, expr *neFiltExpr) (body []byte, keep bool, err error) {
	if err := neGlyphLoadFrame(); err != nil {
		return nil, false, err
	}
	w, s, e, n := mvtTileBox(z, x, y)
	// what the picture reads must be on hand: wait for the bins (a project queues its view when it is written)
	bins := neMVTBins(w-0.004, s-0.003, e+0.004, n+0.003)
	for t0 := time.Now(); ; {
		_, _, missing, _ := neMVTBinsStatus(bins, true)
		if len(missing) == 0 || time.Since(t0) > neVeilPicWait {
			break
		}
		time.Sleep(400 * time.Millisecond)
	}
	key := fmt.Sprintf("pic/flt/%d/%d/%d/%s/%s", z, x, y, expr.Canonical()+expr.hmKey(), neFidxBoxState(w, s, e, n))
	if b, ok := neLayerLRU.get(key); ok {
		return b, true, nil
	}
	// zoom 12 is the page's far LOD pixel for pixel (≈ 13 m); zoom 11 is painted at zoom 12's scale and halved,
	// the holes grown twice as far — what the browser does to the page's tile when the view is twice as wide
	k := 1
	if z < 12 {
		k = 1 << uint(12-z)
	}
	x0, y0 := neGlyphProj(w, n)
	x1, y1 := neGlyphProj(e, s)
	pw := neLayerPicPx * k
	px := float64(pw) / (x1 - x0)
	ph := int(math.Round((y1 - y0) * px))
	if ph < 8 || ph > 4*pw {
		return nil, true, nil
	}
	mg := 12 * k // a rim so holes and feather of the neighbour tile's cells reach in: no seam
	g := neGlyphTileGeom{lod: neGlyphLOD{deg: 0.1, px: px}, x0: x0 - float64(mg)/px, y0: y0 - float64(mg)/px, pw: pw + 2*mg, ph: ph + 2*mg}
	if neFiltNeedsLay(expr) {
		neLayWarm(expr, w, s, e, n, 8*time.Second)
	}
	select {
	case neLayerSem <- struct{}{}:
		defer func() { <-neLayerSem }()
	case <-time.After(neMVTSemWait):
		return nil, false, errBusy
	}
	var m neGlyphFltMeta
	pimg := neGlyphFltImage(&g, w, s, e, n, expr, false, 2*k, &m) // 2: the layer is a 512-px tile QGIS shows at 256 (tilePixelRatio)
	src := image.NewNRGBA(image.Rect(0, 0, pw, ph))
	draw.Draw(src, src.Rect, pimg, image.Pt(mg, mg), draw.Src)
	if k > 1 {
		src = neGlyphDownsampleNRGBA(src, k)
	}
	dst := neVeilQuant(neLayerRows(src, neLayerPicPx))
	var out bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&out, dst); err != nil {
		return nil, false, err
	}
	keep = m.pending == 0 && m.late == 0
	if keep {
		neLayerLRU.put(key, out.Bytes())
	}
	return out.Bytes(), keep, nil
}

// neVeilPal — what a resampled veil pixel can be: the veil's white running into the hairline's green (8 steps)
// at 16 weights. An 8-bit picture is a quarter of the true-colour one on the wire and reads the same.
var neVeilPal = func() color.Palette {
	p := make(color.Palette, 0, 128)
	for a := 0; a < 16; a++ {
		for t := 0; t < 8; t++ {
			f := float64(t) / 7
			p = append(p, color.NRGBA{uint8(255 - f*215), uint8(255 - f*145), uint8(255 - f*185), uint8(a * 17)})
		}
	}
	return p
}()

func neVeilQuant(src *image.NRGBA) *image.Paletted {
	dst := image.NewPaletted(src.Rect, neVeilPal)
	for i, o := 0, 0; i+3 < len(src.Pix); i, o = i+4, o+1 {
		a := (int(src.Pix[i+3]) + 8) / 17
		t := 0
		if a > 0 {
			t = ((255-int(src.Pix[i]))*7 + 107) / 215
			if t > 7 {
				t = 7
			}
		}
		dst.Pix[o] = uint8(a*8 + t)
	}
	return dst
}

// ── polygons ─────────────────────────────────────────────────────────────────

type neVeilRing = [][2]float64
type neVeilPoly = []neVeilRing // exterior, holes

type neVeilPiece struct {
	code, name, kind string
	mp               []neVeilPoly
}

func neVeilRingArea(r neVeilRing) float64 {
	a := 0.0
	for i, n := 0, len(r); i < n; i++ {
		j := (i + 1) % n
		a += r[i][0]*r[j][1] - r[j][0]*r[i][1]
	}
	return a / 2
}

func neVeilRingBox(r neVeilRing) [4]float64 {
	b := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, p := range r {
		b[0], b[1], b[2], b[3] = math.Min(b[0], p[0]), math.Min(b[1], p[1]), math.Max(b[2], p[0]), math.Max(b[3], p[1])
	}
	return b
}

func neVeilInRing(r neVeilRing, x, y float64) bool {
	in := false
	for i, j := 0, len(r)-1; i < len(r); j, i = i, i+1 {
		if (r[i][1] > y) != (r[j][1] > y) && x < (r[j][0]-r[i][0])*(y-r[i][1])/(r[j][1]-r[i][1])+r[i][0] {
			in = !in
		}
	}
	return in
}

// neVeilProbe — a point strictly inside the ring's own area (never a vertex:
// rings of neighbours share those).
func neVeilProbe(r neVeilRing) (float64, float64) {
	n := len(r)
	best, bx, by := -1.0, r[0][0], r[0][1]
	for i := 0; i < n && i < 64; i++ {
		a, b, c := r[i], r[(i+1)%n], r[(i+2)%n]
		x, y := (a[0]+b[0]+c[0])/3, (a[1]+b[1]+c[1])/3
		ar := math.Abs((b[0]-a[0])*(c[1]-a[1]) - (c[0]-a[0])*(b[1]-a[1]))
		if ar > best && neVeilInRing(r, x, y) {
			best, bx, by = ar, x, y
		}
	}
	return bx, by
}

// neVeilNest — even-odd rings (as an SVG path with fill-rule evenodd reads
// them) sorted into polygons with holes: a ring inside an even number of
// others is an exterior, inside an odd number a hole of the smallest ring
// around it.
func neVeilNest(rings []neVeilRing) []neVeilPoly {
	type rg struct {
		r     neVeilRing
		box   [4]float64
		area  float64
		depth int
		up    int
		x, y  float64
	}
	var rs []rg
	for _, r := range rings {
		if n := len(r); n > 1 && r[0] == r[n-1] {
			r = r[:n-1]
		}
		if len(r) < 3 {
			continue
		}
		a := math.Abs(neVeilRingArea(r))
		if a == 0 {
			continue
		}
		x, y := neVeilProbe(r)
		rs = append(rs, rg{r: r, box: neVeilRingBox(r), area: a, up: -1, x: x, y: y})
	}
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].area > rs[j].area })
	for i := range rs { // only a larger ring can hold a smaller one
		for j := i - 1; j >= 0; j-- {
			b := rs[j].box
			if rs[i].x < b[0] || rs[i].x > b[2] || rs[i].y < b[1] || rs[i].y > b[3] || !neVeilInRing(rs[j].r, rs[i].x, rs[i].y) {
				continue
			}
			rs[i].depth++
			if rs[i].up < 0 {
				rs[i].up = j // the smallest around it: the list is by area
			}
		}
	}
	at := make([]int, len(rs))
	var out []neVeilPoly
	for i := range rs {
		if rs[i].depth%2 == 0 {
			at[i] = len(out)
			out = append(out, neVeilPoly{neVeilWind(rs[i].r, true)})
		}
	}
	for i := range rs {
		if rs[i].depth%2 == 1 && rs[i].up >= 0 && rs[rs[i].up].depth%2 == 0 {
			k := at[rs[i].up]
			out[k] = append(out[k], neVeilWind(rs[i].r, false))
		}
	}
	return out
}

// neVeilWind — exterior counter-clockwise, holes clockwise (RFC 7946).
func neVeilWind(r neVeilRing, ccw bool) neVeilRing {
	if (neVeilRingArea(r) > 0) == ccw {
		return r
	}
	o := make(neVeilRing, len(r))
	for i := range r {
		o[i] = r[len(r)-1-i]
	}
	return o
}

func neVeilRings(mp []neVeilPoly) []neVeilRing {
	var o []neVeilRing
	for _, p := range mp {
		o = append(o, p...)
	}
	return o
}

func neVeilFromH3(polys []h3.GeoPolygon) []neVeilPoly {
	loop := func(l h3.GeoLoop, ccw bool) neVeilRing {
		r := make(neVeilRing, len(l))
		for i, p := range l {
			r[i] = [2]float64{p.Lng, p.Lat}
		}
		return neVeilWind(r, ccw)
	}
	out := make([]neVeilPoly, 0, len(polys))
	for _, p := range polys {
		if len(p.GeoLoop) < 3 {
			continue
		}
		q := neVeilPoly{loop(p.GeoLoop, true)}
		for _, h := range p.Holes {
			if len(h) >= 3 {
				q = append(q, loop(h, false))
			}
		}
		out = append(out, q)
	}
	return out
}

func neVeilArea(mp []neVeilPoly) float64 {
	a := 0.0
	for _, p := range mp {
		for i, r := range p {
			if i == 0 {
				a += math.Abs(neVeilRingArea(r))
			} else {
				a -= math.Abs(neVeilRingArea(r))
			}
		}
	}
	return a
}

func neVeilVerts(mp []neVeilPoly) int {
	n := 0
	for _, p := range mp {
		for _, r := range p {
			n += len(r)
		}
	}
	return n
}

func neVeilToClip(mp []neVeilPoly) polyclip.Polygon {
	var out polyclip.Polygon
	for _, p := range mp {
		for _, r := range p {
			c := make(polyclip.Contour, len(r))
			for i, q := range r {
				c[i] = polyclip.Point{X: q[0], Y: q[1]}
			}
			out = append(out, c)
		}
	}
	return out
}

func neVeilFromClip(p polyclip.Polygon) []neVeilPoly {
	rings := make([]neVeilRing, 0, len(p))
	for _, c := range p {
		r := make(neVeilRing, len(c))
		for i, q := range c {
			r[i] = [2]float64{q.X, q.Y}
		}
		rings = append(rings, r)
	}
	return neVeilNest(rings)
}

var neVeilClipSem = make(chan struct{}, 1)

// neVeilClip — a ∩ b, a − b or a ∪ b, checked: the clipper runs aside with a
// deadline and its answer must have a plausible area — else ok=false and the
// caller keeps what it had (a project then falls back to the hexagon veils).
func neVeilClip(a, b []neVeilPoly, op polyclip.Op) (out []neVeilPoly, ok bool) {
	if len(a) == 0 {
		if op == polyclip.UNION {
			return b, true
		}
		return nil, true
	}
	if len(b) == 0 {
		if op == polyclip.INTERSECTION {
			return nil, true
		}
		return a, true
	}
	if neVeilVerts(a)+neVeilVerts(b) > neVeilMaxVerts {
		return nil, false
	}
	select {
	case neVeilClipSem <- struct{}{}:
	case <-time.After(10 * time.Second):
		return nil, false
	}
	ch := make(chan []neVeilPoly, 1)
	go func() {
		defer func() { <-neVeilClipSem }()
		defer func() {
			if recover() != nil {
				ch <- nil
			}
		}()
		r := neVeilFromClip(neVeilToClip(a).Construct(op, neVeilToClip(b)))
		if r == nil {
			r = []neVeilPoly{}
		}
		ch <- r
	}()
	select {
	case out = <-ch:
	case <-time.After(15 * time.Second):
		return nil, false
	}
	if out == nil {
		return nil, false
	}
	aa, ab, ao := neVeilArea(a), neVeilArea(b), neVeilArea(out)
	tol := 1e-6 * (aa + ab)
	switch op {
	case polyclip.INTERSECTION:
		ok = ao <= math.Min(aa, ab)+tol
	case polyclip.DIFFERENCE:
		ok = ao <= aa+tol && ao >= aa-ab-tol
	default:
		ok = ao >= math.Max(aa, ab)-tol && ao <= aa+ab+tol
	}
	return out, ok
}

// ── the selection ────────────────────────────────────────────────────────────

// neVeilRuns — a unit token (`kg=…`, `adm=…`, `kg=…;adm=…`, `sel=…`) as runs of atoms.
func neVeilRuns(tok string) ([]neSelRun, string) {
	tok = strings.TrimPrefix(strings.TrimSpace(tok), "#")
	var one neSelRun
	for _, part := range strings.Split(tok, ";") {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		switch k {
		case "sel":
			return neSelParse(v)
		case "kg":
			for _, c := range splitCSV(v) {
				if len(c) <= 5 && isNumericCode(c) {
					one.toks = append(one.toks, "k"+strings.Repeat("0", 5-len(c))+c)
				}
			}
		case "adm":
			for _, c := range splitCSV(v) {
				if neUpIsCode(strings.ToLower(c)) {
					one.toks = append(one.toks, strings.ToLower(c))
				} else {
					one.toks = append(one.toks, strings.ToUpper(c))
				}
			}
		}
	}
	if len(one.toks) == 0 {
		return nil, "u= takes one selection: kg=…, adm=…, kg=…;adm=… or sel=…"
	}
	return []neSelRun{one}, ""
}

// neVeilAtom — one area as the page outlines it; state = what its geometry depends on.
func neVeilAtom(a string) (p *neVeilPiece, state, msg string) {
	switch {
	case len(a) == 6 && a[0] == 'k' && isNumericCode(a[1:]):
		k := neStore.get(a[1:])
		if k == nil || k.Hdr.Layers["lu"] == nil {
			return nil, "", "KG " + a[1:] + " not held"
		}
		polys, _, err := neGlyphKGPolys(k)
		if err != nil {
			return nil, "", "KG " + a[1:] + ": outline failed"
		}
		p = &neVeilPiece{code: a[1:], kind: "kg", mp: neVeilFromH3(polys)}
		if r := neStatsKGRow(a[1:]); r != nil {
			p.name = r.KGName
		}
		return p, k.Hdr.Layers["lu"].Digest, ""
	case neUpIsCode(a):
		rec, _, m := neUpLookup(a)
		if rec == nil {
			return nil, "", m
		}
		return &neVeilPiece{code: neUpHandle(a), name: rec.Name, kind: neUpKind, mp: neVeilNest(rec.Rings)}, strconv.FormatInt(rec.Created, 36), ""
	}
	if err := neGlyphAdminLoad(); err != nil {
		return nil, "", "admin outlines unavailable"
	}
	au := neGlyphAdmin.by[a]
	if au == nil || au.kind == nil {
		return nil, "", "unknown area " + a
	}
	return &neVeilPiece{code: a, name: au.N, kind: au.kind.Kind, mp: neVeilNest(au.R)}, "", ""
}

// neVeilSelection — the pieces of a selection (their union is the selection);
// exact=false when a set operation could not be resolved.
func neVeilSelection(tok string) (pieces []*neVeilPiece, state string, exact bool, msg string) {
	runs, msg := neVeilRuns(tok)
	if msg != "" {
		return nil, "", false, msg
	}
	var st []string
	for ri, run := range runs {
		var as []*neVeilPiece
		for _, a := range run.toks {
			p, s, m := neVeilAtom(a)
			if p == nil {
				return nil, "", false, m
			}
			as = append(as, p)
			st = append(st, s)
		}
		switch {
		case ri == 0:
			pieces = as
		case run.op == '.': // (p1 ∪ p2) ∩ (a1 ∪ a2) = every pair's cut
			var nx []*neVeilPiece
			for _, p := range pieces {
				for _, a := range as {
					mp, ok := neVeilClip(p.mp, a.mp, polyclip.INTERSECTION)
					if !ok {
						return nil, "", false, "the outline of this set expression could not be resolved"
					}
					if len(mp) > 0 {
						nx = append(nx, &neVeilPiece{code: p.code + "." + a.code, name: p.name + " ∩ " + a.name, kind: "combined", mp: mp})
					}
				}
			}
			pieces = nx
		default:
			var nx []*neVeilPiece
			for _, p := range pieces {
				q := &neVeilPiece{code: p.code, name: p.name, kind: "combined", mp: p.mp}
				for _, a := range as {
					mp, ok := neVeilClip(q.mp, a.mp, polyclip.DIFFERENCE)
					if !ok {
						return nil, "", false, "the outline of this set expression could not be resolved"
					}
					q.mp, q.code, q.name = mp, q.code+"-"+a.code, q.name+" − "+a.name
				}
				if len(q.mp) > 0 {
					nx = append(nx, q)
				}
			}
			pieces = nx
		}
	}
	if len(pieces) == 0 {
		return nil, "", false, "nothing left: the areas do not meet"
	}
	return pieces, strings.Join(st, ","), true, ""
}

// neVeilSelOK — can a project draw this selection's veil from its outline? (memoised with the answer)
func neVeilSelOK(tok string) bool {
	_, _, code := neVeilSelJSON(tok, false)
	return code == 0
}

// neVeilFrame — the frame of the inverse: around Austria, wide enough that no
// print layout sees its edge.
var neVeilFrame = neVeilRing{{7.4, 44.3}, {19.3, 44.3}, {19.3, 51.1}, {7.4, 51.1}}

// neVeilSelJSON — the selection's FeatureCollection, gzip'd (memo: neLayerLRU, 10 min).
func neVeilSelJSON(tok string, inverse bool) (gz []byte, msg string, code int) {
	key := fmt.Sprintf("veil/sel/%v/%s/%d", inverse, tok, time.Now().Unix()/600)
	if b, ok := neLayerLRU.get(key); ok {
		if len(b) > 0 && b[0] == '!' {
			return nil, string(b[1:]), 422
		}
		return b, "", 0
	}
	fail := func(m string, c int) ([]byte, string, int) {
		if c == 422 {
			neLayerLRU.put(key, []byte("!"+m))
		}
		return nil, m, c
	}
	pieces, _, exact, msg := neVeilSelection(tok)
	if pieces == nil {
		if !exact && strings.Contains(msg, "resolved") {
			return fail(msg, 422)
		}
		return fail(msg, 404)
	}
	var buf bytes.Buffer
	buf.WriteString(`{"type":"FeatureCollection","name":"selection","features":[`)
	if inverse {
		// the outside as geometry: the frame and every ring of the (unioned) selection, read even-odd
		all := pieces[0].mp
		for _, p := range pieces[1:] {
			var ok bool
			if all, ok = neVeilClip(all, p.mp, polyclip.UNION); !ok {
				return fail("the outside of this selection could not be resolved as one polygon — use the selection layer with the inverted-polygons style, or Processing ▸ Difference", 422)
			}
		}
		names := make([]string, 0, len(pieces))
		for _, p := range pieces {
			names = append(names, p.name)
		}
		if len(pieces) > 1 {
			all = neVeilNoSlivers(all)
		}
		mp := neVeilNest(append([]neVeilRing{neVeilFrame}, neVeilRings(all)...))
		neVeilFeature(&buf, mp, map[string]interface{}{"part": "outside the selection", "selection": strings.Join(names, " ∪ "), "u": tok})
	} else {
		for i, p := range pieces {
			if i > 0 {
				buf.WriteByte(',')
			}
			neVeilFeature(&buf, p.mp, map[string]interface{}{"part": "selection", "code": p.code, "name": p.name, "kind": p.kind, "area_ha": neRound(neVeilHa(p.mp), 1)})
		}
	}
	buf.WriteString("]}")
	gz = pmtGzip(buf.Bytes())
	neLayerLRU.put(key, gz)
	return gz, "", 0
}

// neVeilNoSlivers — the union of neighbours without the gaps their outlines leave between them (two
// generalised Gemeinde lines never meet point for point): a hole that is tiny, or small and thin, is closed.
// A real enclave is neither.
func neVeilNoSlivers(mp []neVeilPoly) []neVeilPoly {
	out := make([]neVeilPoly, 0, len(mp))
	for _, p := range mp {
		q := neVeilPoly{p[0]}
		for _, h := range p[1:] {
			ha := neVeilHa([]neVeilPoly{{h}})
			per := 0.0
			for i := range h {
				a, b := h[i], h[(i+1)%len(h)]
				per += math.Hypot((b[0]-a[0])*75000, (b[1]-a[1])*111195) // metres at 47.5° N
			}
			if ha < 0.05 || (ha < 25 && 4*math.Pi*ha*1e4 < 0.1*per*per) {
				continue
			}
			q = append(q, h)
		}
		out = append(out, q)
	}
	return out
}

// neVeilHa — area in hectares (spherical, per ring by its mean latitude: good to a per mille at these sizes).
func neVeilHa(mp []neVeilPoly) float64 {
	const mLat = 111194.9 // metres per degree of latitude
	t := 0.0
	for _, p := range mp {
		for i, r := range p {
			lat := 0.0
			for _, q := range r {
				lat += q[1]
			}
			a := math.Abs(neVeilRingArea(r)) * mLat * mLat * math.Cos(lat/float64(len(r))*math.Pi/180)
			if i > 0 {
				a = -a
			}
			t += a
		}
	}
	return t / 1e4
}

func neVeilFeature(buf *bytes.Buffer, mp []neVeilPoly, props map[string]interface{}) {
	buf.WriteString(`{"type":"Feature","geometry":{"type":"MultiPolygon","coordinates":[`)
	for i, p := range mp {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.WriteByte('[')
		for j, r := range p {
			if j > 0 {
				buf.WriteByte(',')
			}
			buf.WriteByte('[')
			for k := 0; k <= len(r); k++ {
				q := r[k%len(r)]
				if k > 0 {
					buf.WriteByte(',')
				}
				buf.WriteByte('[')
				buf.WriteString(strconv.FormatFloat(q[0], 'f', 7, 64))
				buf.WriteByte(',')
				buf.WriteString(strconv.FormatFloat(q[1], 'f', 7, 64))
				buf.WriteByte(']')
			}
			buf.WriteByte(']')
		}
		buf.WriteByte(']')
	}
	buf.WriteString(`]},"properties":`)
	b, _ := json.Marshal(props)
	buf.Write(b)
	buf.WriteByte('}')
}

// ── the filter result of a view ──────────────────────────────────────────────

// neVeilCells — the res-12 cells of the box that pass the expression (and lie in the selection).
func neVeilCells(box [4]float64, bins [][2]int, blobs [][]byte, expr *neFiltExpr, um *neMVTMask) (ids []h3.Cell, over bool) {
	seen := map[uint64]bool{}
	for q := range bins {
		if blobs[q] == nil {
			continue
		}
		b, err := neFidxDecode(blobs[q])
		if err != nil || b.N == 0 {
			continue
		}
		origin, err := neParseCellHex(b.Hdr.Origin)
		if err != nil {
			continue
		}
		mask := b.eval(expr)
		for k := 0; k < b.N; k++ {
			if mask[k] == 0 {
				continue
			}
			lon, lat := neMVTBinLonLat(b, k)
			if lon < box[0] || lon >= box[2] || lat < box[1] || lat >= box[3] {
				continue
			}
			id, ok := b.cell(h3.Cell(origin), k)
			if !ok || id == 0 || seen[id] || !um.in(id) {
				continue
			}
			seen[id] = true
			ids = append(ids, h3.Cell(id))
			if len(ids) > neVeilMaxCells {
				return nil, true
			}
		}
	}
	return ids, false
}

// handleNELayerVeilGeoJSON — GET /api/v1/ne/mvt/veil.geojson (see the file header).
func handleNELayerVeilGeoJSON(w http.ResponseWriter, r *http.Request) {
	q := neQuery(r)
	w.Header().Set("Access-Control-Allow-Origin", "*")
	inverse := q.Get("inverse") == "1"
	var expr *neFiltExpr
	if f := q.Get("f"); f != "" {
		if e := neFiltParse(f); !(len(e.Groups) == 0 && e.K <= 1) {
			expr = e
		}
	}
	var gz []byte
	var etag string
	if expr == nil {
		// the selection's outline
		um, ok := neMVTMaskQ(w, r)
		if !ok {
			return
		}
		if um == nil {
			apiError(w, "veil.geojson?u=<selection> (its outline) or ?bbox=w,s,e,n&f=<expr> (the cells that pass, dissolved); inverse=1 for the outside", 400)
			return
		}
		if _, ok := neMVTGate(w, r, 1, um.bbox[0], um.bbox[1], um.bbox[2], um.bbox[3]); !ok {
			return
		}
		var msg string
		var code int
		if gz, msg, code = neVeilSelJSON(um.key, inverse); code != 0 {
			apiError(w, msg, code)
			return
		}
		neVeilCount(1)
	} else {
		box, msg := neMVTParseBox(q.Get("bbox"))
		if msg != "" {
			apiError(w, "the filter result needs bbox=w,s,e,n — "+msg, 400)
			return
		}
		um, ok := neMVTMaskQ(w, r)
		if !ok {
			return
		}
		km2 := neMVTBoxKm2(box[0], box[1], box[2], box[3])
		if km2 > neCellsJSONKm2[2] {
			apiError(w, fmt.Sprintf("box too large (%.0f km², ≤ %.0f): the filter veil as a picture is mvt/pic/flt/{z}/{x}/{y}.png?f=", km2, neCellsJSONKm2[2]), 413)
			return
		}
		x0, y0, x1, y1 := mvtTilesInBox(14, box[0], box[1], box[2], box[3])
		if _, ok := neMVTGate(w, r, (x1-x0+1)*(y1-y0+1), box[0], box[1], box[2], box[3]); !ok {
			return
		}
		bins := neCellsJSONBins(box, 12)
		blobs, states, missing, prog := neMVTBinsStatus(bins, true)
		for t0 := time.Now(); len(missing) > 0 && time.Since(t0) < neCellsJSONWait; {
			time.Sleep(500 * time.Millisecond)
			blobs, states, missing, prog = neMVTBinsStatus(bins, true)
		}
		if len(missing) > 0 {
			neMVTPending.Add(1)
			w.Header().Set("Retry-After", strconv.Itoa(max(5, min(prog.EtaS, 120))))
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusServiceUnavailable, map[string]interface{}{"status": "building", "progress": prog,
				"hint": "the area is being prepared — reload the layer in a moment; /api/v1/ne/mvt/status?bbox= shows progress for a box"})
			return
		}
		canon := expr.Canonical()
		key := "veilj/" + neMVTTileKey(12, 0, 0, append(append([]string{}, states...), fmt.Sprintf("%.5f,%.5f,%.5f,%.5f", box[0], box[1], box[2], box[3]), "f="+canon+"~r"+neRiskHash()+expr.hmKeyIn(box, neHMCellWait), fmt.Sprint(inverse)))
		if um != nil {
			key += "/u=" + um.key
		}
		var hit bool
		if gz, hit = neLayerLRU.get(key); !hit {
			select {
			case neMVTSem <- struct{}{}:
			case <-time.After(neMVTSemWait):
				w.Header().Set("Retry-After", "3")
				w.Header().Set("Cache-Control", "no-store")
				apiError(w, "busy — retry in a few seconds", http.StatusServiceUnavailable)
				return
			}
			var mp []neVeilPoly
			var n int
			over := false
			err := neGlyphLoadFrame()
			if err == nil {
				var ids []h3.Cell
				if ids, over = neVeilCells(box, bins, blobs, expr, um); !over && len(ids) > 0 {
					var polys []h3.GeoPolygon
					if polys, err = h3.CellsToMultiPolygon(ids); err == nil {
						mp, n = neVeilFromH3(polys), len(ids)
					}
				}
			}
			<-neMVTSem
			if over {
				apiError(w, fmt.Sprintf("more than %d cells pass here — too many for one outline: take a smaller box, or the cells themselves (mvt/cells.geojson)", neVeilMaxCells), 413)
				return
			}
			if err != nil {
				apiError(w, "veil unavailable", 503)
				return
			}
			props := map[string]interface{}{"part": "in the filter", "f": canon, "filter": expr.Words(), "cells": n, "area_ha": neRound(neVeilHa(mp), 2), "res": 12}
			if um != nil {
				props["u"], props["selection"] = um.key, um.name
			}
			if inverse {
				const pad = 0.002 // past the cells that straddle the box edge
				fr := neVeilRing{{box[0] - pad, box[1] - pad}, {box[2] + pad, box[1] - pad}, {box[2] + pad, box[3] + pad}, {box[0] - pad, box[3] + pad}}
				frHa := neVeilHa([]neVeilPoly{{fr}})
				props["part"], props["area_ha"] = "veiled by the filter", neRound(frHa-neVeilHa(mp), 2)
				mp = neVeilNest(append([]neVeilRing{fr}, neVeilRings(mp)...))
			}
			var buf bytes.Buffer
			buf.WriteString(`{"type":"FeatureCollection","name":"filter","features":[`)
			if len(mp) > 0 {
				neVeilFeature(&buf, mp, props)
			}
			buf.WriteString("]}")
			gz = pmtGzip(buf.Bytes())
			if len(gz) <= 6<<20 {
				neLayerLRU.put(key, gz)
			}
		}
		etag = `"` + strings.TrimPrefix(key, "veilj/") + `"`
		neVeilCount(2)
	}
	if etag != "" {
		w.Header().Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			w.Header().Set("Cache-Control", "public, max-age=300")
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Add("Vary", "Accept-Encoding")
	w.Header().Set("Content-Type", "application/geo+json")
	body := gz
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
	} else {
		var err error
		if body, err = neGunzip(gz); err != nil {
			apiError(w, "veil unavailable", 503)
			return
		}
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Write(body)
	exportAccountFor(r, len(body))
}
