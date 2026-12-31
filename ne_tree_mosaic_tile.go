// ne_tree_mosaic_tile.go — the height mosaic drawn (docs/ne-height-mosaic.md):
//
//	hue       against the usual mosaic at that altitude and stand height: orange (neighbours more
//	          alike) – pale – blue-green (more mixed)
//	strength  stand height against the usual one at that altitude: stronger = taller
//	weight    share of the hexagon's cells that hold a value
//	dot       stand height itself, where a hexagon is wide enough to hold one
//
// Always the peer's finest cells (res 11), as the declared and observed layers draw theirs; a scale that shows
// less folds pixels (neHMFoldPx). A block still on its way is painted from the res-10 table and counted as pend.
// Same colours at every zoom, on the page (v=tree&x=m|n), in the QGIS pictures (mvt/pic/mosaic) and far out.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uber/h3-go/v4"
)

const (
	neHMHues  = 15  // steps of dev, −neHMSpan … +neHMSpan
	neHMSpan  = 2.0 // log2: a quarter … four times the usual, the ends of the page's scale (HM_P)
	neHMStr   = 5   // strength steps (stand height against usual)
	neHMFade  = 3   // share steps (hues × strengths × fades + dots must fit 256 inks)
	neHMDots  = 16  // stand-height inks of the inner dot
	neHMDotPx = 26  // px per frame unit from which a res-11 hexagon carries its dot (~15 px across)
	neHMTallM = 8.0 // m over / under the usual stand height at full / least strength
)

// neHMInks — the hue ramp, light page and dark page: seven stops, the middle one = usual.
var neHMInks = [2][7][3]uint8{
	{{0xb3, 0x47, 0x04}, {0xd9, 0x6f, 0x1e}, {0xe3, 0xa2, 0x63}, {0xc9, 0xc3, 0xae}, {0x78, 0xb8, 0xb0}, {0x2b, 0x93, 0x95}, {0x04, 0x6a, 0x76}},
	{{0xff, 0x8a, 0x1f}, {0xf0, 0x9a, 0x4a}, {0xc4, 0x93, 0x66}, {0x86, 0x83, 0x79}, {0x5c, 0xa3, 0x9c}, {0x3f, 0xb3, 0xad}, {0x3a, 0xc8, 0xc2}},
}

// neHMGround — the page colour a weak hexagon steps back into.
var neHMGround = [2][3]uint8{{0xfa, 0xfa, 0xf7}, {0x16, 0x18, 0x1a}}

func neHMMixRGB(a, b [3]uint8, t float64) (o [3]uint8) {
	for k := range o {
		o[k] = uint8(math.Round(float64(a[k]) + (float64(b[k])-float64(a[k]))*t))
	}
	return
}

// neHMHue — dev → 0 … neHMHues−1; neHMHueRGB — a step's ink at full weight.
func neHMHue(dev float64) int {
	t := (math.Max(-neHMSpan, math.Min(neHMSpan, dev)) + neHMSpan) / (2 * neHMSpan)
	return int(math.Round(t * (neHMHues - 1)))
}

func neHMHueRGB(h, dark int) [3]uint8 {
	r := &neHMInks[dark]
	// a little steeper near the usual, so the everyday differences keep their strength although the ramp's ends
	// lie at a quarter and four times the usual (nearer in, whole ridges were one flat ink)
	u := 2*float64(h)/(neHMHues-1) - 1
	t := (1 + math.Copysign(math.Pow(math.Abs(u), 0.85), u)) / 2 * float64(len(r)-1)
	i := min(int(t), len(r)-2)
	return neHMMixRGB(r[i], r[i+1], t-float64(i))
}

// neHMRingRGB — the same step as a crown's thin ring: on the light page the pale middle of the ramp is darkened
// until a hairline of it can be seen.
func neHMRingRGB(h, dark int) [3]uint8 {
	c := neHMHueRGB(h, dark)
	for dark == 0 && 0.30*float64(c[0])+0.59*float64(c[1])+0.11*float64(c[2]) > 140 {
		c = neHMMixRGB(c, [3]uint8{}, 0.04)
	}
	return c
}

func neHMStep(v float64, n int) int { return max(0, min(n-1, int(v*float64(n)))) }

func neHMStrOf(tall float64) int   { return neHMStep((tall+neHMTallM)/(2*neHMTallM), neHMStr) }
func neHMFadeOf(share float64) int { return neHMStep(share, neHMFade) }

// neHMWeight — how far a hexagon stands out from the page: strength × fade.
func neHMWeight(str, fade int) float64 {
	return (0.34 + 0.66*float64(str)/(neHMStr-1)) * [neHMFade]float64{0.4, 0.75, 1}[fade]
}

const (
	neHMInkNone = 1 + neHMHues*neHMStr*neHMFade // a value without an altitude: no comparison, grey
	neHMInkDot  = neHMInkNone + 1
)

var neHMPals = func() (p [2]color.Palette) {
	for d := range p {
		p[d] = color.Palette{color.NRGBA{}}
		op := func(c [3]uint8) { p[d] = append(p[d], color.NRGBA{c[0], c[1], c[2], 255}) }
		for h := 0; h < neHMHues; h++ {
			for s := 0; s < neHMStr; s++ {
				for f := 0; f < neHMFade; f++ {
					op(neHMMixRGB(neHMGround[d], neHMHueRGB(h, d), neHMWeight(s, f)))
				}
			}
		}
		op(neHMMixRGB(neHMGround[d], [3]uint8{0x80, 0x80, 0x80}, 0.4))
		for k := 0; k < neHMDots; k++ {
			op(neGlyphThRampAt(&neGlyphThRamp, neGlyphThMinM+(neGlyphThMaxM-neGlyphThMinM)*float64(k)/(neHMDots-1)))
		}
	}
	return
}()

func neHMInk(r *neHMRow) uint8 {
	if !r.known() {
		return neHMInkNone
	}
	return uint8(1 + (neHMHue(r.dev())*neHMStr+neHMStrOf(r.tall()))*neHMFade + neHMFadeOf(r.share))
}

func neHMDotInk(stand float64) uint8 {
	return uint8(neHMInkDot + neHMStep((stand-neGlyphThMinM)/(neGlyphThMaxM-neGlyphThMinM), neHMDots))
}

// neHMMode — the page's x= for this sheet: m on a light page, n on a dark one.
// k = the key the crowns are coloured by: red = hue step + 1, 255 = no comparison, clear = no value.
func neHMMode(x string) bool { return x == "m" || x == "n" || x == "k" }

var neHMKeyPal = func() color.Palette {
	p := color.Palette{color.NRGBA{}}
	for q := 0; q < neHMHues*neHMStr*neHMFade; q++ {
		p = append(p, color.NRGBA{uint8(q/(neHMStr*neHMFade)) + 1, 0, 0, 255})
	}
	return append(p, color.NRGBA{255, 0, 0, 255})
}()

// neHMMeta — counts in res-11 cells with a value: the class shares of the legend.
type neHMMeta struct {
	n, pend int
	c       [5]float64
	unk     float64 // no comparison
	st      float64 // Σ stand height
}

func (m *neHMMeta) add(r *neHMRow, res int) {
	a := r.share * math.Pow(7, float64(11-res))
	m.n++
	m.st += r.stand * a
	if r.known() {
		m.c[neHMClass(r.dev())] += a
	} else {
		m.unk += a
	}
}

func (m *neHMMeta) String(ms int64) string {
	c := make([]string, 5)
	for k := range c {
		c[k] = strconv.Itoa(int(math.Round(m.c[k])))
	}
	return fmt.Sprintf("n=%d;ms=%d;hm=%s;unk=%d;st=%.0f;pend=%d", m.n, ms, strings.Join(c, ","), int(math.Round(m.unk)), m.st, m.pend)
}

// neHMRender — the sheet over one frame box at resolution res (dots: the stand height inside each hexagon).
func neHMRender(t *neHMNat, g *neGlyphTileGeom, w, s, e, n float64, dark, res int, dots bool, m *neHMMeta) *image.Paletted {
	img := image.NewPaletted(image.Rect(0, 0, g.pw, g.ph), neHMPals[dark])
	px := g.lod.px
	mg := []float64{10, 4, 1.6, 0.7}[res-8] // frame units: one hexagon beyond the picture
	x0, y0 := g.x0-mg, g.y0-mg
	x1, y1 := g.x0+float64(g.pw)/px+mg, g.y0+float64(g.ph)/px+mg
	cx0, cy0 := neGlyphProj(w, n)
	cx1, cy1 := neGlyphProj(e, s)
	var poly [6][2]float64
	paint := func(fx, fy float64, hex *[6][2]float64, r *neHMRow, res int) {
		if fx >= cx0 && fx < cx1 && fy >= cy0 && fy < cy1 {
			m.add(r, res)
		}
		cx, cy := (fx-g.x0)*px, (fy-g.y0)*px
		for v := range poly {
			dx, dy := hex[v][0]*px, hex[v][1]*px
			poly[v] = [2]float64{cx + dx + math.Copysign(0.05, dx), cy + dy + math.Copysign(0.05, dy)}
		}
		neFillPoly(img, poly[:], neHMInk(r))
		if dots {
			for v := range poly {
				poly[v] = [2]float64{cx + hex[v][0]*px*0.42, cy + hex[v][1]*px*0.42}
			}
			neFillPoly(img, poly[:], neHMDotInk(r.stand))
		}
	}
	nat := func(w, s, e, n float64, res int) {
		l := &t.lv[10-res]
		o := []float64{0.012, 0.005, 0.002}[res-8]
		cs, err := h3.PolygonToCells(h3.GeoPolygon{GeoLoop: h3.GeoLoop{h3.NewLatLng(s-o, w-o), h3.NewLatLng(s-o, e+o), h3.NewLatLng(n+o, e+o), h3.NewLatLng(n+o, w-o)}}, res)
		if err != nil {
			return
		}
		for _, c := range cs {
			q := l.find(uint64(c))
			if q < 0 {
				continue
			}
			lon, lat := neCellCentre(uint64(c))
			if res == 10 && (lon < w || lon >= e || lat < s || lat >= n) {
				continue // the caller's box is exact there (a missing block among blocks)
			}
			fx, fy := neGlyphProj(lon, lat)
			if fx < x0 || fx > x1 || fy < y0 || fy > y1 {
				continue
			}
			hex := neHMHex(uint64(c))
			r := l.row(q)
			paint(fx, fy, &hex, &r, res)
		}
	}
	if res < 11 {
		r := mg * 0.00117 // the ring, in degrees of longitude (one frame unit is ~86 m)
		nat(w-r-g.ringDeg(), s-r-g.ringDeg(), e+r+g.ringDeg(), n+r+g.ringDeg(), res)
		return img
	}
	for _, k := range neTrsBlocksOf(g.lod, w, s, e, n) {
		b := neHMBlockGet(k[0], k[1], 0)
		if b == nil {
			m.pend++
			nat(float64(k[0])*0.1, float64(k[1])*0.1, float64(k[0]+1)*0.1, float64(k[1]+1)*0.1, 10)
			continue
		}
		wood := b.wooded(k[0], k[1])
		if wood == nil && len(b.ids) > 0 || !b.current(t) {
			m.pend++
		}
		for q := range b.ids {
			if wood != nil && !wood[q] {
				continue
			}
			fx, fy := float64(b.x[q]), float64(b.y[q])
			if fx < x0 || fx > x1 || fy < y0 || fy > y1 {
				continue
			}
			r := b.row(q)
			paint(fx, fy, &b.hex, &r, 11)
		}
	}
	return img
}

// ringDeg — the tile's own picture ring in degrees of longitude.
func (g *neGlyphTileGeom) ringDeg() float64 { return g.lod.picRing() / g.lod.px * 0.00117 }

// neHMFetchFor — ask for the res-11 blocks of a box, before any render gate.
func neHMFetchFor(L neGlyphLOD, w, s, e, n float64, wait time.Duration) {
	var wg sync.WaitGroup
	for _, k := range neTrsBlocksOf(L, w, s, e, n) {
		wg.Add(1)
		go func(k [2]int) { defer wg.Done(); neHMBlockGet(k[0], k[1], wait) }(k)
		wg.Add(1)
		go func(k [2]int) { defer wg.Done(); neTrsGet(k[0], k[1], wait) }(k) // which hexagons hold a tree
	}
	wg.Wait()
}

const neHMFirstWait = 40 * time.Millisecond // enough for the disk, not for the peer

var neHMTiles, neHMTilePend atomic.Int64

// neHMServe — GET glyph/tile?…&v=tree&x=m|n. Kept under the peer's generation once every cell in it is its own.
func neHMServe(w http.ResponseWriter, r *http.Request, L neGlyphLOD, lod, i, j int, mode string, ds int) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("X-NE-Notice", NENotice())
	t := neHMGet()
	if t == nil {
		neHMPoke()
		h.Set("Cache-Control", "no-store")
		h.Set("Retry-After", "5")
		apiError(w, "the height mosaic is being loaded", 503)
		return
	}
	key := fmt.Sprintf("hm/5-%s%s/%d/%d/%d/ds%d/r%g", mode, neHMKey(), lod, i, j, ds, L.picRing())
	etag := `"m` + neGlyphTileHash(key) + `"`
	h.Set("Content-Type", "image/png")
	h.Set("Cache-Control", "public, max-age=3600")
	if inm := r.Header.Get("If-None-Match"); inm != "" && etagMatches(inm, etag) {
		atomic.AddInt64(&neGlyphTile304, 1)
		h.Set("ETag", etag)
		h.Del("Content-Type")
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if neGlyphTileWarmProbe(w, r, key) {
		return
	}
	send := func(meta string, pngb []byte) {
		h.Set("X-NE-Tile", meta)
		h.Set("Content-Length", strconv.Itoa(len(pngb)))
		_, _ = w.Write(pngb)
	}
	if b, ok := neGlyphTileGet(key); ok {
		h.Set("ETag", etag)
		send(neGlyphTileSplit(b))
		return
	}
	g, tw, ts, te, tn, ok := neGlyphTileGeomBleed(L, i, j, L.picRing())
	if !ok {
		apiError(w, "tile geometry", 500)
		return
	}
	leaveQ, okQ := neTileQueueEnter(w, r)
	if !okQ {
		return
	}
	defer leaveQ()
	t0 := time.Now()
	// Coarse first: what is in memory or on disk is painted at once, a block still at the peer from the res-10
	// table; the page asks again (late=1) and the fine cells swap in.
	wait := neHMFirstWait
	if r.URL.Query().Get("late") == "1" {
		wait = 2500 * time.Millisecond
	}
	neHMFetchFor(L, tw, ts, te, tn, wait)
	select {
	case neGlyphRenderGate <- struct{}{}:
	case <-r.Context().Done():
		return
	}
	defer func() { <-neGlyphRenderGate }()
	var m neHMMeta
	dark := 0
	if mode == "n" {
		dark = 1
	}
	img := neHMRender(t, &g, tw, ts, te, tn, dark, 11, lod == 0 && mode != "k", &m)
	if ds > 1 {
		img = neHMFoldPx(img, ds)
	}
	if mode == "k" {
		img.Palette = neHMKeyPal
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if enc.Encode(&buf, img) != nil {
		apiError(w, "tile render failed", 500)
		return
	}
	pngb := buf.Bytes()
	neHMTiles.Add(1)
	meta := m.String(time.Since(t0).Milliseconds())
	switch {
	case m.pend > 0:
		neHMTilePend.Add(1)
		h.Set("Cache-Control", "no-store")
	case neHMGet() == t:
		h.Set("ETag", etag)
		neGlyphTilePut(key, neGlyphTileJoin(meta, pngb))
	}
	send(meta, pngb)
}

// neHMFoldPx — ds×ds pixels to one, as the declared and observed tiles are reduced, but in VALUES: the mean step of
// hue, strength and share picks the ink. Averaging the colours made pinks between orange and blue-green that mean
// nothing; one pixel in ds² made noise of hexagons smaller than a pixel. The palette stays the 8-bit one.
func neHMFoldPx(p *image.Paletted, ds int) *image.Paletted {
	b := p.Bounds()
	o := image.NewPaletted(image.Rect(0, 0, b.Dx()/ds, b.Dy()/ds), p.Palette)
	for y := 0; y < o.Rect.Dy(); y++ {
		for x := 0; x < o.Rect.Dx(); x++ {
			var n, h, s, f, grey, nd, dot int
			for v := 0; v < ds; v++ {
				for _, c := range p.Pix[(y*ds+v)*p.Stride+x*ds:][:ds] {
					switch q := int(c) - 1; {
					case q < 0:
					case c >= neHMInkDot:
						nd++
						dot += int(c) - neHMInkDot
					case c == neHMInkNone:
						grey++
					default:
						n++
						h += q / (neHMStr * neHMFade)
						s += q / neHMFade % neHMStr
						f += q%neHMFade + 1
					}
				}
			}
			ink := 0
			switch all := n + grey + nd; {
			case 4*all < ds*ds: // hardly any forest under this pixel
			case 2*nd >= all:
				ink = neHMInkDot + (dot+nd/2)/nd
			case n < grey:
				ink = neHMInkNone
			case n > 0:
				fade := max(1, (2*f+ds*ds-nd)/(2*(ds*ds-nd))) // the forest's edge pales with the share it covers
				ink = 1 + ((2*h+n)/(2*n)*neHMStr+(2*s+n)/(2*n))*neHMFade + min(fade, neHMFade) - 1
			}
			o.Pix[y*o.Stride+x] = uint8(ink)
		}
	}
	return o
}

// ── far out: the res-7 hexagons of the overview ──────────────────────────────

var neHMFold struct {
	sync.Mutex
	key     string
	body    []byte
	w, mix  []int
	mos, st []float64
}

// neHMFarBody — index-aligned with the frame's cells: h hue step, w weight 0–4 (0 = no value), mix % of
// usual, mos the ratio, st stand height. Folded from the res-8 rows, weighted with their share.
// c — what the legend counts: five class shares per hexagon (tenths of a res-10 hexagon of forest), each STAND
// (res 10) classed by itself. The hexagon's own mean must not be classed: over 5 km² alike and mixed stands
// average to "as usual" (Austria read 21 · 62 · 16 instead of 31 · 39 · 30 %).
func neHMFarBody(t *neHMNat) []byte {
	neHMFold.Lock()
	defer neHMFold.Unlock()
	key := neHMKey()
	if neHMFold.key == key {
		return neHMFold.body
	}
	type acc struct{ a, d, t, st, lg, kn float64 }
	f := &neGlyphFrame
	ac := make([]acc, len(f.cells))
	l := &t.lv[2]
	for q := 0; q < l.n; q++ {
		k, ok := f.index[neH3ParentFast(l.id(q), 7)]
		if !ok {
			continue
		}
		r := l.row(q)
		c := &ac[k]
		c.a += r.share
		c.st += r.share * r.stand
		c.lg += r.share * r.lg
		if r.known() {
			c.kn += r.share
			c.d += r.share * r.dev()
			c.t += r.share * r.tall()
		}
	}
	var o struct {
		Gen string    `json:"gen"`
		C   []int     `json:"c"`
		H   []int     `json:"h"`
		W   []int     `json:"w"`
		Mix []int     `json:"mix"`
		Mos []float64 `json:"mos"`
		St  []float64 `json:"st"`
	}
	n := len(ac)
	o.Gen, o.H, o.W, o.Mix, o.Mos, o.St = strings.TrimPrefix(key, "~m"), make([]int, n), make([]int, n), make([]int, n), make([]float64, n), make([]float64, n)
	for k, c := range ac {
		if c.a <= 0 || c.kn <= 0 {
			continue
		}
		dev, tall := c.d/c.kn, c.t/c.kn
		o.H[k] = neHMHue(dev)
		o.W[k] = max(1, int(math.Ceil(neHMWeight(neHMStrOf(tall), neHMFadeOf(c.a/7))*4-1e-9)))
		o.Mix[k] = neHMPct(dev)
		o.Mos[k] = math.Round(math.Exp2(c.lg/c.a)*100) / 100
		o.St[k] = math.Round(c.st/c.a*10) / 10
	}
	o.C = make([]int, 5*n)
	for k, c := range neHMFarClasses(t) {
		for v, a := range c {
			o.C[5*k+v] = int(math.Round(a * 10))
		}
	}
	b, _ := json.Marshal(o)
	neHMFold.key, neHMFold.body, neHMFold.w, neHMFold.mix, neHMFold.mos, neHMFold.st = key, b, o.W, o.Mix, o.Mos, o.St
	return b
}

// neHMFarClasses — the res-10 stands of every hexagon of the frame by class (sums of their forest shares).
func neHMFarClasses(t *neHMNat) [][5]float64 {
	f := &neGlyphFrame
	o := make([][5]float64, len(f.cells))
	l := &t.lv[0]
	last, k, in := uint64(0), int32(0), false
	for q := 0; q < l.n; q++ {
		if p := neH3ParentFast(l.id(q), 7); p != last {
			last = p
			k, in = f.index[p]
		}
		if !in {
			continue
		}
		if r := l.row(q); r.known() {
			o[k][neHMClass(r.dev())] += r.share
		}
	}
	return o
}

// neHMTrees — glyph/trees?mosaic=1 (the overview's hexagons), &u=<selection> (its class shares).
func neHMTrees(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	t := neHMGet()
	if t == nil || neGlyphLoadFrame() != nil {
		neHMPoke()
		h.Set("Cache-Control", "no-store")
		h.Set("Retry-After", "5")
		apiError(w, "the height mosaic is being loaded", 503)
		return
	}
	h.Set("X-Data-Attribution", peers().ObsName+" (CC BY 4.0)")
	h.Set("Cache-Control", "public, max-age=3600")
	h.Set("Content-Type", "application/json; charset=utf-8")
	if u := r.URL.Query().Get("u"); u != "" {
		m, msg := neMVTMaskOf(u)
		if msg != "" {
			h.Set("Cache-Control", "no-store")
			apiError(w, msg, 400)
			return
		}
		key := "hmu/" + neHMKey() + "/" + m.key
		b, ok := neGlyphTileLRU.get(key)
		if !ok {
			b = neHMUnit(t, m)
			neGlyphTileLRU.put(key, b)
		}
		_, _ = w.Write(b)
		return
	}
	etag := `"far2` + neHMKey() + `"`
	h.Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(neHMFarBody(t))
}

// neHMUnit — a selection's mosaic: the hexagons of the national tables whose centre cell belongs to it.
// Membership is asked at res 10 up to a district, coarser beyond (≤ ~40 000 hexagons looked at); the figures are
// always those of the res-10 stands inside — a coarser hexagon's mean reads as "usual" more often than its stands do.
func neHMUnit(t *neHMNat, mk *neMVTMask) []byte {
	bb := mk.bbox
	res := 10
	if a := (bb[2] - bb[0]) * (bb[3] - bb[1]); a > 2.5 {
		res = 8
	} else if a > 0.07 {
		res = 9
	}
	var m neHMMeta
	var mix []float64
	l := &t.lv[10-res]
	if cs, err := h3.PolygonToCells(h3.GeoPolygon{GeoLoop: h3.GeoLoop{h3.NewLatLng(bb[1], bb[0]), h3.NewLatLng(bb[1], bb[2]), h3.NewLatLng(bb[3], bb[2]), h3.NewLatLng(bb[3], bb[0])}}, res); err == nil {
		for _, c := range cs {
			q := l.find(uint64(c))
			if q < 0 {
				continue
			}
			lon, lat := neCellCentre(uint64(c))
			id, err := neLatLngToCell(lon, lat, neCellRes)
			if err != nil || !mk.in(id) {
				continue
			}
			fine, a, b := &t.lv[0], q, q+1
			if res < 10 {
				a, b = fine.under(uint64(c), res)
			}
			for ; a < b; a++ {
				r := fine.row(a)
				m.add(&r, 10)
				if r.known() {
					mix = append(mix, r.dev())
				}
			}
		}
	}
	var sum float64
	for _, v := range m.c {
		sum += v
	}
	o := map[string]interface{}{"gen": t.Gen, "res": 10, "hexes": m.n}
	if sum > 0 {
		sh := make([]float64, 5)
		for k := range sh {
			sh[k] = math.Round(m.c[k]/sum*1000) / 1000
		}
		o["class_share"], o["class_labels"] = sh, neHMClassLabels
		o["pct_of_usual_median"] = neHMPct(neHMMedian(mix))
		o["stand_h_m"] = math.Round(m.st/(sum+m.unk)*10) / 10
	}
	b, _ := json.Marshal(o)
	return b
}

// neHMCard — one cell's figures for the card; nil = no value there (never a 0).
func neHMCard(id uint64, wait time.Duration) (map[string]interface{}, bool) {
	if neHMGet() == nil {
		return nil, true
	}
	r, coarse := neHMCell(id, wait)
	if !r.ok {
		return nil, coarse
	}
	r2 := func(v float64) float64 { return math.Round(v*100) / 100 }
	o := map[string]interface{}{"mosaic": r2(r.mos), "stand_h_m": math.Round(r.stand*10) / 10, "year": nil}
	if r.year > 0 {
		o["year"] = r.year
	}
	if coarse {
		o["res"] = 10
	} else {
		o["res"] = 11
	}
	if r.known() {
		o["usual"], o["pct_of_usual"] = r2(math.Exp2(neHMUsual(r.elev, r.stand))), r.mix()
		o["class"], o["label"] = neHMClass(r.dev()), neHMClassLabels[neHMClass(r.dev())]
		o["usual_stand_h_m"] = math.Round(neHMUsualH(r.elev)*10) / 10
		o["hue"] = neHMHue(r.dev())
	}
	return o, coarse
}

// neHMPic — the sheet on any frame box (QGIS pictures mvt/pic/mosaic): the light page's inks. QGIS shows the
// 512-px picture at half size (tilePixelRatio 2), so the inner dots start one zoom later than px says: at the
// page's threshold they arrived as 7-px specks over the whole mosaic at 1:45 000.
func neHMPic(t *neHMNat, g *neGlyphTileGeom, w, s, e, n float64) (*image.Paletted, bool) {
	var m neHMMeta
	img := neHMRender(t, g, w, s, e, n, 0, 11, g.lod.px >= 2*neHMDotPx, &m)
	return img, m.pend > 0
}

// neHMAttrs — mvt …?hm=1: the mosaic of a hexagon as attributes (mix, mos, sth, mos_year). Coarser than res 8 it
// is folded from the national rows with their share, as the overview is. No value: no attribute, never 0.
func neHMAttrs(f *mvtFeature, expr *neFiltExpr, id uint64, res int) {
	if expr == nil || !expr.HM {
		return
	}
	t := neHMGet()
	if t == nil {
		return
	}
	var r neHMRow
	switch {
	case res >= 11:
		r, _ = neHMCell(id, 0)
	case res >= 8:
		r = t.at(id)
	default:
		r = t.fold(id)
	}
	if !r.ok {
		return
	}
	if r.known() {
		f.i64("mix", int64(r.mix()))
	}
	f.num("mos", neRound(r.mos, 2))
	f.num("sth", neRound(r.stand, 1))
	if r.year > 0 {
		f.i64("mos_year", int64(r.year))
	}
}

// fold — a hexagon coarser than res 8 from its res-8 rows. H3 ids sort by their digits: the children of one
// parent are one run of the table.
func (t *neHMNat) fold(id uint64) (r neHMRow) {
	r.elev = math.NaN()
	res, l := neCellRes0(id), &t.lv[2]
	first := neH3ParentFast(id, 8) &^ ((uint64(1)<<uint(45-3*res) - 1) &^ (uint64(1)<<uint(45-3*8) - 1)) // the centre child: digits res+1 … 8 = 0
	lo := sort.Search(l.n, func(q int) bool { return l.id(q) >= first })
	var a, lg, st, kn, dev, el float64
	for q := lo; q < l.n && neH3ParentFast(l.id(q), res) == id; q++ {
		c := l.row(q)
		if !c.ok {
			continue
		}
		a, lg, st = a+c.share, lg+c.share*c.lg, st+c.share*c.stand
		r.year = max(r.year, c.year)
		if c.known() {
			kn, dev, el = kn+c.share, dev+c.share*c.dev(), el+c.share*c.elev
		}
	}
	if a <= 0 {
		return
	}
	r.ok, r.lg, r.stand, r.share, r.mos = true, lg/a, st/a, a, math.Exp2(lg/a)
	if kn > 0 {
		r.elev, r.folded, r.foldDev = el/kn, true, dev/kn
	}
	return
}
