// ne_glyph_tile.go — the landing glyph's "full resolution" layer: the
// declared land-use product drawn at its native H3 res 12, one hexagon per
// cell coloured by its dominant land-use group (second group as an inner
// hexagon when it holds ≥ 25 % of the land). Public, tokenless, no SQL.
//
//	GET /api/v1/ne/glyph/tile?lod=0|1|2&i=&j=[&v=obs|tree|chg|sub|subc|dif|rd|flt]  PNG tile (every view at every LOD) (lon/lat grid, see neGlyphLODs; f= is accepted and ignored since 2026-10-30)
//	GET /api/v1/ne/glyph/cell?lon=&lat=                  the res-12 cell under a point: public
//	                                                     cell doc + its hexagon in viewBox units
//
// Rule: the tile is a picture of the same rows /ne/cells serves — the
// colours are a function of lu[9] only (ns_groups order), nothing else is
// read; the declared row is the KG's `bev` row (the peer's current bevdirect
// build, the cell set its obs rows carry) and the index-epoch `lu` row only
// where bev lacks the cell (neReq.bevFirst — a cell the March index never
// held, e.g. 63235 parcel 27, is otherwise a hole in BOTH pictures, since
// obs is joined onto the declared ids); cells whose declared use is unknown get one neutral colour so no
// held cell is ever blank. The two view overlays paint the same hexagons:
// v=obs — the OBSERVED land use {OBS_NAME} posted for the cell
// (obs_lu[9] of the NEO1 row, same palette and dominance/second-group rule
// as the declared picture, so declared and observed read side by side;
// cells without an observed row stay transparent and the dimmed declared
// base shows through; the tile meta adds the trees: count, tallest, and a
// histogram of the tallest tree per cell, QA-filtered like srtm's own tree
// index — neObsTrees); v=tree — the canopy layer over the observed picture:
// each wooded cell in the observed teal, deeper with the band of its
// tallest tree (neGlyphTreeAlpha, the legend's ramp); cells without a
// QA-passing tree stay transparent so their observed use shows; same meta
// as v=obs; v=chg — the cell's cumulative change state
// (confirmed / candidate) from the chunk log.
//
//	GET /api/v1/ne/glyph/kg?kg=                          the KG's outline at native res 12 (the union of its
//	                                                     majority cells) as an SVG path in viewBox units — the
//	                                                     full-resolution veil mask, exact instead of res-7 hexagons.
//
// Rendered tiles and outlines sit in one bounded LRU (size line ne_glyph_tiles).
package main

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/uber/h3-go/v4"
)

// neGlyphLOD — a tile grid in degrees + pixel density (px per viewBox unit;
// 1 unit ≈ 87 m). LOD 0 for the overview of a few km, LOD 1 once single
// cells should read (a res-12 hexagon ≈ 16 m across → 19 px).
type neGlyphLOD struct {
	deg  float64
	px   float64
	ring float64 // picture ring in tile px (handleNEGlyphTile, rg=2: neGlyphPicRing2); 0 = the 3 px of the first generation
}

// picRing — the ring of this LOD's picture tiles (base, v=obs, the tree cell sheet).
func (l neGlyphLOD) picRing() float64 {
	if l.ring > 0 {
		return l.ring
	}
	return neGlyphTilePicBleed
}

// neGlyphPicRing2 — rg=2, the ring per LOD (client BLEED_PIC, hiRG): at least ONE DEVICE PIXEL at the smallest scale the LOD
// is shown at, in a window from ~280 device px wide. The client clips each picture to exactly its tile; a browser
// multiplies the clip's coverage of a seam pixel with the coverage of the image's own rectangle, so while the ring is
// narrower than a pixel the rectangle's edge falls inside the seam pixel and the two neighbours no longer add up to one —
// the page shows through, a pale hairline on every seam (headless Chromium at DPR 1, LOD 2 at z 11: 3 tile px = 0.3 px,
// 17 % missing; measured in a test page: gone from a ring of one pixel on). LOD 2 is shown from 0.37 device px per unit
// (10 tile px per unit), LOD 0 / 1 from ~4.7 / 12.8.
var neGlyphPicRing2 = [3]float64{12, 12, 32}

var neGlyphLODs = []neGlyphLOD{{deg: 0.025, px: 40}, {deg: 0.01, px: 100}, {deg: 0.1, px: 10}}

// neGlyphGroups — ns_groups GROUP_ORDER, the index of lu[9] / obs_lu[9].
var neGlyphGroups = [9]string{"geb", "bau", "acker", "gruen", "wald", "wasser", "verkehr", "alpen", "sonst"}

// group colours — the landing page's g-* palette (ns_groups GROUP_ORDER).
var neGlyphGroupRGB = [9][3]uint8{
	{0x3d, 0x3d, 0x3d}, // geb
	{0xc4, 0xa4, 0x84}, // bau
	{0xe8, 0xc8, 0x4a}, // acker
	{0x9f, 0xd3, 0x7a}, // gruen
	{0x27, 0x6b, 0x38}, // wald
	{0x4f, 0x93, 0xd6}, // wasser
	{0x8c, 0x8c, 0x8c}, // verkehr
	{0xe8, 0xdc, 0xcf}, // alpen
	{0xc0, 0xc4, 0xc8}, // sonst
}

const neGlyphTileShades = 4 // alpha steps per group (dominance)

// neGlyphTileAlphaMin — the faintest dominance shade; high enough that the
// light groups (alpine, other) never read as blank cells.
const neGlyphTileAlphaMin = 0.62

// neGlyphUnknownRGB — cells held but with no declared use (cov = 0,
// declared_unknown): one neutral colour, listed in the legend as such.
var neGlyphUnknownRGB = [3]uint8{0xd6, 0xd2, 0xca}

// overlay colours = the page's --chg / --obs (light scheme).
var neGlyphChgRGB = [3]uint8{0xc2, 0x41, 0x0c}
var neGlyphAshRGB = [3]uint8{0x8a, 0x86, 0x82} // the muted ink old change ashes toward
var neGlyphObsRGB = [3]uint8{0x17, 0x8a, 0x7a}

// v=tree — the whole cell in the observed teal at the legend's ramp
// (g-tr0…4: opacity .4 · .58 · .74 · .88 · 1 over the page), pre-blended
// over white so the map matches the swatches exactly and every wooded cell
// reads as teal while the observed picture under the rest stays untouched; bands
// < 5 · 5–15 · 15–25 · 25–35 · 35+ m.
var neGlyphTreeAlpha = [5]float64{0.4, 0.58, 0.74, 0.88, 1}

// neGlyphTreeRGB — the page's AP_COL ramp (< 5 · 5–15 · 15–25 · 25–35 · 35 m +).
var neGlyphTreeRGB = [5][3]uint8{{0xf4, 0xfc, 0xea}, {0xdc, 0xf2, 0xc4}, {0xbf, 0xe7, 0xa3}, {0x9f, 0xda, 0x86}, {0x7c, 0xcb, 0x6e}}

// palette indexes of the overlays (after transparent 0)
const (
	neGlyphIdxUnknown  = 1 + 9*neGlyphTileShades
	neGlyphIdxFaded    = neGlyphIdxUnknown + 1 // + group: superseded cells (index/bev row only), faded — never blank
	neGlyphFadedAlpha  = 0.28
	neGlyphIdxChgCand  = 1 // v=chg: candidate (one sighting)
	neGlyphIdxChgConf  = 2 // v=chg: confirmed, small move
	neGlyphIdxChgConf2 = 3 // v=chg: confirmed, ≥ 10 % of the cell moved
	neGlyphAgeSteps    = 8 // v=chg: age steps per tone (fresh → ashed)
	neGlyphAgeFull     = 45.0
	neGlyphAgeGone     = 365.0
	neGlyphIdxObs      = 1                     // v=obs
	neGlyphIdxChgHalo  = 1 + 3*neGlyphAgeSteps // v=chg: the dark rim around a grown mark (neChgGrow)
	neGlyphChgHaloA    = 90
)

var neGlyphTileLRU = newNELRU(64 << 20) // ~64 MB ≈ 400–800 tiles: a wide lod-2 view with change + filter + subsidy on asks ~700 tiles, 24 MB thrashed (every revisit re-rendered at ~1 s a tile)

// neGlyphTilePalette — transparent + 9 groups × 4 shades + unknown.
func neGlyphTilePalette() color.Palette {
	p := color.Palette{color.NRGBA{0, 0, 0, 0}}
	for g := 0; g < 9; g++ {
		for s := 0; s < neGlyphTileShades; s++ {
			a := neGlyphTileAlphaMin + (1-neGlyphTileAlphaMin)*float64(s)/float64(neGlyphTileShades-1)
			c := neGlyphGroupRGB[g]
			p = append(p, color.NRGBA{c[0], c[1], c[2], uint8(math.Round(255 * a))})
		}
	}
	u := neGlyphUnknownRGB
	p = append(p, color.NRGBA{u[0], u[1], u[2], 255})
	for g := 0; g < 9; g++ { // faded: a superseded cell keeps its colour at low alpha
		c := neGlyphGroupRGB[g]
		p = append(p, color.NRGBA{c[0], c[1], c[2], uint8(math.Round(255 * neGlyphFadedAlpha))})
	}
	return p
}

// neGlyphTreeSheetAlpha — the canopy sheet's opacity, applied by the page on the tile group
// (CSS `.ov-tree>[data-lod]`, spliced into neGlyphCSS); the v=tree bitmap itself is opaque.
const neGlyphTreeSheetAlpha = 215.0 / 255

// neGlyphOverlayPalette — transparent + the view's shades.
func neGlyphOverlayPalette(view string) color.Palette {
	p := color.Palette{color.NRGBA{0, 0, 0, 0}}
	if view == "obs" {
		c := neGlyphObsRGB
		return append(p, color.NRGBA{c[0], c[1], c[2], 190})
	}
	if view == "tree" {
		// the five height bands in the page's crown ramp (AP_COL: lit greens, greener = taller) — the LOD-2
		// canopy sheet, one tinted cell per wooded cell, over the profile fill
		// OPAQUE in the bitmap: the page puts the sheet's opacity (neGlyphTreeSheetAlpha) on the <g> that holds
		// the tiles, so the 1-px rings of two neighbours composite once. With the alpha in the pixels the
		// overlap doubled it — a pale stripe along every tile seam, widest at LOD 2 (a tile px ≥ 1.6 screen px).
		for _, c := range neGlyphTreeRGB {
			p = append(p, color.NRGBA{c[0], c[1], c[2], 255})
		}
		return p
	}
	// v=chg: three tones (candidate · confirmed · confirmed, ≥ 10 % moved) ×
	// neGlyphAgeSteps age steps — fresh change in the signal red, ashing out
	// toward the muted ink as it ages (neGlyphAge), never below the floor.
	c := neGlyphChgRGB
	for _, a := range [3]uint8{120, 205, 255} {
		for st := 0; st < neGlyphAgeSteps; st++ {
			age := 1 - float64(st)/float64(neGlyphAgeSteps-1)
			// the floor keeps an old mark legible on the ground (hillshade, veil): never more than
			// half-way to ash, never under half the tone's alpha — the age reads in the shade, not in
			// whether the mark is there at all (a young record ashes everything within weeks: neGlyphAgeScale)
			k := 0.5 + 0.5*age
			mix := func(v, m uint8) uint8 { return uint8(math.Round(float64(v)*k + float64(m)*(1-k))) }
			p = append(p, color.NRGBA{mix(c[0], neGlyphAshRGB[0]), mix(c[1], neGlyphAshRGB[1]), mix(c[2], neGlyphAshRGB[2]), uint8(math.Round(float64(a) * (0.5 + 0.5*age)))})
		}
	}
	// the halo of a grown mark (neChgGrow): the tree rings' dark rim, so a mark reads on relief, photo and veil
	p = append(p, color.NRGBA{0, 0, 0, neGlyphChgHaloA})
	return p
}

// neGlyphAgeScale — the age scale adapts to how much history there is
// (same rule as the glyph's tlScale): with a year of change behind the head
// a change stays bright for six weeks and ashes out over the year; while the
// record is young the span itself is the scale (full = 12 % of it, ≥ 1 day;
// gone = the span, ≥ 10 days), so the early weeks already read as history.
// span = head − first day with change in the daily tracker.
func neGlyphAgeScale(head string) (full, gone float64) {
	full, gone = neGlyphAgeFull, neGlyphAgeGone
	first := neChangeEpochDay()
	if len(first) < 10 || len(head) < 10 {
		return
	}
	f, e1 := time.Parse("2006-01-02", first[:10])
	h, e2 := time.Parse("2006-01-02", head[:10])
	if e1 != nil || e2 != nil {
		return
	}
	span := h.Sub(f).Hours() / 24
	if span < neGlyphAgeGone {
		gone = math.Max(10, span)
		full = math.Max(1, math.Min(neGlyphAgeFull, 0.12*span))
	}
	return
}

// neChangeEpochDay — the first day the daily tracker saw a changed chunk
// (memoised with the report scan).
func neChangeEpochDay() string {
	if !neLandingReady() {
		return "" // the first walk is running: nobody waits for it, callers do not cache (ne_glyph_draft.go)
	}
	// StatsMemo (stale-while-revalidate): tile renders never wait on the
	// report scan's lock; the epoch moves only when the first logs appear
	m := StatsMemo("ne_change_epoch", 30*time.Minute, false, func() map[string]interface{} {
		daily, _ := neScanReportFiles()["daily"].([]neDayStat)
		for _, d := range daily {
			if d.Changed > 0 {
				return map[string]interface{}{"day": d.Day}
			}
		}
		if len(daily) > 0 {
			return map[string]interface{}{"day": daily[0].Day}
		}
		return map[string]interface{}{"day": ""}
	})
	d, _ := m["day"].(string)
	return d
}

// neGlyphAge — how fresh a change is at the head of the window: 1 up to
// `full` days, easing (smoothstep) to 0 at `gone` (same curve as the glyph's tlAge).
func neGlyphAge(day, head string, full, gone float64) float64 {
	if len(day) < 10 || len(head) < 10 {
		return 1
	}
	d, e1 := time.Parse("2006-01-02", day[:10])
	h, e2 := time.Parse("2006-01-02", head[:10])
	if e1 != nil || e2 != nil {
		return 1
	}
	a := h.Sub(d).Hours() / 24
	if a <= full {
		return 1
	}
	if a >= gone {
		return 0
	}
	x := (a - full) / (gone - full)
	return 1 - x*x*(3-2*x)
}

// neGlyphChgIdx — palette index of a change tone at an age.
func neGlyphChgIdx(tone int, age float64) uint8 {
	st := int(math.Round((1 - age) * float64(neGlyphAgeSteps-1)))
	return uint8(1 + (tone-1)*neGlyphAgeSteps + st)
}

// neGlyphHead — the head of a change window: its last day, else today.
func neGlyphHead(win neChangeWin) string {
	if win.D2 != "" {
		return win.D2
	}
	return time.Now().UTC().Format("2006-01-02")
}

func neGlyphTileIdx(g, shade int) uint8 { return uint8(1 + g*neGlyphTileShades + shade) }

// neGlyphProj — lon/lat → viewBox units (the frame's forward projection).
func neGlyphProj(lon, lat float64) (float64, float64) {
	fr := &neGlyphFrame
	return (lon*fr.kx-fr.minx)*fr.scale + neGlyphPad, (-lat-fr.miny)*fr.scale + neGlyphPad
}

// neGlyphTileBox — the tile's lon/lat box.
func neGlyphTileBox(lod neGlyphLOD, i, j int) (w, s, e, n float64) {
	return float64(i) * lod.deg, float64(j) * lod.deg, float64(i+1) * lod.deg, float64(j+1) * lod.deg
}

// neGlyphTileBleed — the overlays (chg, dif, tree, sub, rd) carry one extra pixel ring so
// resampled edges never show a seam; the client widens the image rect by 1/px (BLEED). Wider would double
// the translucent ones' alpha over a visible band where two tiles overlap (sparse marks: unnoticed at 1 px;
// the tree sheet covers whole cells, so it is opaque and takes its opacity from the group instead).
const neGlyphTileBleed = 1

// neGlyphTilePicBleed — the opaque pictures (declared base, v=obs) carry a 3-px ring (client BLEED_PIC):
// WebKit anti-aliases every <image> edge over ~1 device px on each side, and at the far end of LOD 0 a
// tile px is ~0.6 css px, so with a 1-px ring both tiles' faded edges met over the page background — a
// hairline of it along every tile margin on Safari (Chrome's edge is sharper and hid it). The pictures
// are identical in the overlap but NOT opaque (alpha = dominance), so the client clips each one to its tile
// exactly (clip-path inset = the ring): nothing composites twice, and the edge is the clip's, not the image's soft one.
const neGlyphTilePicBleed = 3

// neGlyphTileBleedFor — the ring of a view's tile; mirrored by the client's hiTile (BLEED / BLEED_PIC).
func neGlyphTileBleedFor(lod neGlyphLOD, view string) float64 {
	if view == "" || view == "obs" {
		return lod.picRing()
	}
	return neGlyphTileBleed
}

// neGlyphTileMeta — what rides in X-NE-Tile beside the picture: cell count,
// per-group land-use sums (1/255 cell-area units), unknown cells, pending
// KGs; for the overlays the counts they painted (obs; chg confirmed /
// candidate) and, for v=chg, the signed Δ land use per group (m²).
type neGlyphTileMeta struct {
	n        int
	lus      [9]int64
	unknown  int
	sup      int   // declared base: superseded cells painted faded (index/bev row, no logged build holds the cell)
	ssMs     int64 // supersample downfilter ms (ss=)
	pending  []string
	obs      int
	trees    int64  // v=obs: Σ tree_n over the observed cells
	treeMax  int    // v=obs: tallest tree in the tile, 0.5 m units
	treeHist [5]int // v=obs: cells by tallest tree: <5 · 5–15 · 15–25 · 25–35 · 35+ m
	conf     int
	cand     int
	flt      *neFltMatcher // v=chg&f=: the filter as a cell test (ne_glyph_flt_match.go)
	hl       int           // v=chg|dif &hl=: marks grown to the screen's pixel (neMarkGrow)
	dlu      [9]int64
	first    string // v=chg: earliest / latest digest timestamp among the painted cells (day)
	last     string
	win      neChangeWin      // v=chg: the window the tile was painted for (echoed as win=)
	sub      neGlyphSubMeta   // v=sub|subc
	dif      neGlyphDifMeta   // v=dif
	rd       neGlyphRoadsMeta // v=rd
}

func (m *neGlyphTileMeta) String(ms int64, view string) string {
	lu := make([]string, 9)
	for g := range m.lus {
		lu[g] = strconv.FormatInt(m.lus[g], 10)
	}
	s := fmt.Sprintf("n=%d;ms=%d;lu=%s;unk=%d;pending=%s", m.n, ms, strings.Join(lu, ","), m.unknown, strings.Join(m.pending, ","))
	if m.sup > 0 {
		s += fmt.Sprintf(";sup=%d", m.sup)
	}
	if m.ssMs > 0 {
		s += fmt.Sprintf(";ssms=%d", m.ssMs)
	}
	switch view {
	case "obs", "tree":
		th := make([]string, 5)
		for b := range m.treeHist {
			th[b] = strconv.Itoa(m.treeHist[b])
		}
		s += fmt.Sprintf(";obs=%d;trees=%d;tmax=%d;th=%s", m.obs, m.trees, m.treeMax, strings.Join(th, ","))
	case "chg":
		s += m.chgString()
		if m.flt != nil {
			s += fmt.Sprintf(";fout=%d;fpend=%d", m.flt.Out, m.flt.Pending)
		}
	case "sub", "subc":
		s += m.sub.String()
	case "dif":
		s += fmt.Sprintf(";obs=%d", m.obs) + m.dif.String()
	case "rd":
		s += m.rd.String()
	}
	return s
}

// neGlyphTileGeom — the tile's pixel frame + a cell → polygon mapper.
type neGlyphTileGeom struct {
	lod    neGlyphLOD
	x0, y0 float64
	pw, ph int
	noLine bool              // the filter veil without its accent line (ol=0: over the height mosaic)
	cells  *neGlyphTileCells // the tile's cell geometry when a cell-painting view set it (ne_glyph_geom.go)
}

func neGlyphTileGeomOf(lod neGlyphLOD, i, j int) (g neGlyphTileGeom, w, s, e, n float64, ok bool) {
	return neGlyphTileGeomBleed(lod, i, j, neGlyphTileBleed)
}

// neGlyphTileGeomBleed — the same with a wider ring (the filter veil uses 3 px:
// one flat colour, so two tiles' anti-aliased edges must never share a screen pixel).
func neGlyphTileGeomBleed(lod neGlyphLOD, i, j int, bleed float64) (g neGlyphTileGeom, w, s, e, n float64, ok bool) {
	w, s, e, n = neGlyphTileBox(lod, i, j)
	x0, y0 := neGlyphProj(w, n) // top-left in viewBox units (y grows south)
	x1, y1 := neGlyphProj(e, s)
	// the picture's pixels lie on ONE global grid (frame unit × px): its origin and extent are whole grid pixels, so
	// a shape straddling two tiles rasterises identically in both (same sub-pixel phase, no 1-px shift of a hairline
	// or feather in the overlap) and the client stretches nothing — it places the image at the same rounded origin
	// (hiTile: X0 = round(t.x·px − bleed)) at exactly pw/px units. Before, the origin was the tile's own fraction
	// and ceil() added up to a pixel the client stretched away: the veil's overlapping rings differed by a pixel,
	// a zig-zag seam along every margin.
	X0, Y0 := math.Floor(x0*lod.px-bleed+0.5), math.Floor(y0*lod.px-bleed+0.5)
	X1, Y1 := math.Floor(x1*lod.px+bleed+0.5), math.Floor(y1*lod.px+bleed+0.5)
	pw, ph := int(X1-X0), int(Y1-Y0)
	if pw < 1 || ph < 1 || pw*ph > 4<<20 {
		return g, w, s, e, n, false
	}
	return neGlyphTileGeom{lod: lod, x0: X0 / lod.px, y0: Y0 / lod.px, pw: pw, ph: ph}, w, s, e, n, true
}

// neGlyphFltBleed — the veil tile's ring in tile pixels. The browser resamples every
// image edge into a half-transparent screen pixel, so two neighbours must overlap by
// ≥ 2 screen pixels at the LOD's lowest zoom (LOD 2 is drawn down to ~0.12 screen px per
// tile px, LOD 0/1 to ~0.4) — 18 px for LOD 2, 6 px otherwise. The ring is painted with
// the neighbours' cells (neGlyphFltRender). The client mirrors this table (FLT_BLEED).
func neGlyphFltBleed(lod neGlyphLOD) float64 {
	if lod.px <= 10 {
		return 18
	}
	return 6
}

// poly — the cell's hexagon in tile pixels (+ centroid); false when H3 fails.
func (g *neGlyphTileGeom) poly(id uint64, poly *[8][2]float64) (np int, cx, cy float64, ok bool) {
	if g.cells != nil {
		if k := g.cells.find(id); k >= 0 {
			return g.cells.poly(g, k, poly)
		}
	}
	bd, err := h3.Cell(id).Boundary()
	if err != nil || len(bd) < 3 {
		return 0, 0, 0, false
	}
	np = len(bd)
	if np > 8 {
		np = 8
	}
	for v := 0; v < np; v++ {
		px, py := neGlyphProj(bd[v].Lng, bd[v].Lat)
		poly[v] = [2]float64{(px - g.x0) * g.lod.px, (py - g.y0) * g.lod.px}
		cx += poly[v][0]
		cy += poly[v][1]
	}
	return np, cx / float64(np), cy / float64(np), true
}

// neGlyphTileRender — the PNG and its meta for one tile of a view.
func neGlyphTileRender(lod neGlyphLOD, i, j int, view string) ([]byte, neGlyphTileMeta) {
	return neGlyphTileRenderOpt(lod, i, j, view, false)
}

// neGlyphTileRenderOpt — raw: v=dif without the corroboration filters (§6d).
func neGlyphTileRenderOpt(lod neGlyphLOD, i, j int, view string, raw bool) ([]byte, neGlyphTileMeta) {
	return neGlyphTileRenderWin(lod, i, j, view, raw, neChangeWin{})
}

// neGlyphTileRenderWin — win: v=chg restricted to a pass / detection-day window (ne_change_passes.go).
func neGlyphTileRenderWin(lod neGlyphLOD, i, j int, view string, raw bool, win neChangeWin) ([]byte, neGlyphTileMeta) {
	return neGlyphTileRenderSS(lod, i, j, view, raw, win, 1)
}

// neGlyphTileRenderSS — ss = 2: the base / obs picture is painted at twice the tile's pixels and
// box-filtered down into an RGBA PNG of the usual size (neGlyphDownsample2) — the cell edges and the
// inner hexagon get coverage anti-aliasing, which a paletted tile cannot carry. Asked by the client
// with ss=2 when a tile px covers ≥ 2 device px (LOD 0/1 near full zoom, docs/ne-filter.md §12).
func neGlyphTileRenderSS(lod neGlyphLOD, i, j int, view string, raw bool, win neChangeWin, ss int) ([]byte, neGlyphTileMeta) {
	return neGlyphTileRenderF(lod, i, j, view, raw, win, ss, nil)
}

// neGlyphTileRenderF — flt: on a change tile, paint only the cells the filter matches (pending bins show;
// ne_glyph_flt_match.go). The page puts the layer above the veil then, like the tree rings.
func neGlyphTileRenderF(lod neGlyphLOD, i, j int, view string, raw bool, win neChangeWin, ss int, flt *neFiltExpr) ([]byte, neGlyphTileMeta) {
	return neGlyphTileRenderFH(lod, i, j, view, raw, win, ss, flt, 1)
}

// neGlyphTileRenderFH — hl: on a change tile, the client's downscale factor — the marks are grown to it (neChgGrow).
func neGlyphTileRenderFH(lod neGlyphLOD, i, j int, view string, raw bool, win neChangeWin, ss int, flt *neFiltExpr, hl int) ([]byte, neGlyphTileMeta) {
	var m neGlyphTileMeta
	m.win = win
	if (view == "chg" || view == "dif") && (hl > 1 || lod.px <= 10) {
		// LOD 2 paints a res-12 cell two tile px wide: grown at every zoom (hl ≥ 1); the near LODs only once downscaled
		if hl < 1 {
			hl = 1
		}
		m.hl = hl
	}
	if view == "chg" && flt != nil {
		m.flt = neFltMatcherFor(flt, time.Now().UnixNano())
	}
	g, w, s, e, n, ok := neGlyphTileGeomBleed(lod, i, j, neGlyphTileBleedFor(lod, view))
	if !ok {
		return nil, m
	}
	if ss < 2 || ss > 4 || (view != "" && view != "obs") || lod.px <= 10 {
		ss = 1
	}
	if ss > 1 {
		g.lod.px *= float64(ss) // the geometry scales with the pixel density, the frame stays
		g.pw *= ss
		g.ph *= ss
	}
	kgs := KGCodesInBBoxMem(w, s, e, n)
	m.pending = nePendingKGs(kgs)
	// The cell list is only enumerated for the views that paint every cell
	// (base, obs, tree, dif); it comes with the cell geometry from the
	// per-tile cache (ne_glyph_geom.go) so that base, obs and dif of one tile
	// share the H3 work. The overlays (chg, sub, subc, rd) paint from their
	// own sources and report n=0 (the page reads n from the base tile only).
	var ids []uint64
	switch view {
	case "", "obs", "tree", "dif":
		if g.cells = neGlyphTileCellsGet(lod, i, j); g.cells != nil {
			ids = g.cells.ids
			neGlyphGeomPrewarmAround(lod, i, j)
		} else {
			pad := neGlyphGeomPadOf(lod)
			ids = neBBoxCells(w-pad, s-pad, e+pad, n+pad)
		}
	}
	var img image.Image
	var poly [8][2]float64
	// the meta counts only the cells whose centre lies in the tile's own box — the cell list is padded so the
	// picture is whole to its edge, and counting the pad made every tile ~2 % too large (and two neighbours count
	// their shared rim twice): "in view · 4364 k cells" beside the filter's "of 4278 k". Cells of the pad are
	// painted with a scratch meta. Same rule as the veil tile (ne_glyph_flt_tile.go) and the unit stats.
	var scratch neGlyphTileMeta
	bx0, by0 := neGlyphProj(w, n)
	bx1, by1 := neGlyphProj(e, s)
	bx0, by0, bx1, by1 = (bx0-g.x0)*g.lod.px, (by0-g.y0)*g.lod.px, (bx1-g.x0)*g.lod.px, (by1-g.y0)*g.lod.px
	inBox := func(cx, cy float64) bool { return cx >= bx0 && cx < bx1 && cy >= by0 && cy < by1 }
	switch view {
	case "rd":
		// OSM roads + rail in the app's hand (ne_glyph_roads.go); no cells are read
		img = neGlyphRoadsRender(&g, w, s, e, n, &m.rd)
		if m.rd.down {
			return nil, m
		}
	case "sub", "subc":
		// the subsidy layer (ne_glyph_sub.go): the Schläge as drawn, or their
		// lineage under the change view; nil = the peer is down
		var ok bool
		img, ok = neGlyphSubRender(&g, lodIndex(lod), w, s, e, n, view == "subc", &m.sub)
		if !ok {
			m.sub.down = true
			return nil, m
		}
	case "dif":
		// declared vs observed of the same cell, the three corroborated kinds (ne_glyph_dif.go)
		img = neGlyphDifRender(&g, ids, kgs, raw, &m)
	case "obs", "tree":
		// the observed land use per cell (obs_lu[9] of srtm's NEO1 row), drawn
		// exactly like the declared base: dominant group, alpha = dominance,
		// second group as an inner hexagon when ≥ 25 %. The rows are read
		// with the private request; the shares and the tree fields are all
		// that is looked at. v=tree paints the tree band instead of the use.
		res := neCollect(nil, ids, []string{"lu", "obs"}, &neReq{public: false, format: "bin", bevFirst: true})
		tree := view == "tree"
		var pimg *image.Paletted
		if tree {
			pimg = image.NewPaletted(image.Rect(0, 0, g.pw, g.ph), neGlyphOverlayPalette(view))
		} else {
			pimg = image.NewPaletted(image.Rect(0, 0, g.pw, g.ph), neGlyphTilePalette())
		}
		img = pimg
		lay := neObsLayout(res.obsFlds, res.obsRec)
		mIn := &m
		for k, id := range res.ids {
			np, cx, cy, ok := g.poly(id, &poly)
			if !ok {
				continue
			}
			m := &scratch
			if inBox(cx, cy) {
				m = mIn
				m.n++
			}
			row := res.obs[k]
			if row == nil || lay == nil || len(row) != lay.rowBytes {
				continue
			}
			m.obs++
			if tree {
				neGlyphLUSum(row[lay.luOff:lay.luOff+9], m) // the use sums still ride in the meta, the picture is the trees
			} else {
				neGlyphPaintLU(pimg, row[lay.luOff:lay.luOff+9], poly[:np], np, cx, cy, m)
			}
			if h, n, ok := neObsTrees(row, lay); ok {
				m.trees += int64(n)
				if h > m.treeMax {
					m.treeMax = h
				}
				b := neGlyphTreeBand(h)
				m.treeHist[b]++
				if tree {
					neFillPoly(pimg, poly[:np], uint8(1+b))
				}
			}
		}
	case "chg":
		pimg := image.NewPaletted(image.Rect(0, 0, g.pw, g.ph), neGlyphOverlayPalette(view))
		img = pimg
		seen := map[uint64]bool{}
		head := neGlyphHead(win)
		full, gone := neGlyphAgeScale(head)
		if win.zero() {
			full, gone = math.Inf(1), math.Inf(1) // no window: every change at full tone (the page ages only inside a window, tlAge)
		}
		for _, kg := range kgs {
			c := neChangeGet(kg)
			if c == nil {
				continue
			}
			d, err := c.deltasOf()
			if err != nil {
				continue
			}
			for id, cu := range c.cumWin(d, win) {
				if seen[id] || cu.Share < 128 || (!cu.Confirmed && !cu.Candidate) {
					continue
				}
				lon, lat := neCellCentre(id)
				if lon < w-neGlyphGeomPad || lon > e+neGlyphGeomPad || lat < s-neGlyphGeomPad || lat > n+neGlyphGeomPad {
					continue
				}
				np, _, _, ok := g.poly(id, &poly)
				if !ok {
					continue
				}
				seen[id] = true
				if m.flt != nil && m.flt.match(id, lon, lat) == 0 {
					continue
				}
				ci, at := neGlyphChgCount(&m, id, cu)
				neFillPoly(pimg, poly[:np], neGlyphChgIdx(ci, neGlyphAge(at, head, full, gone)))
			}
		}
		if m.hl >= 1 && m.conf+m.cand > 0 {
			neChgGrow(pimg, m.hl)
		}
	default:
		res := neCollect(nil, ids, []string{"lu"}, &neReq{public: true, format: "bin", bevFirst: true})
		mIn := &m
		pimg := image.NewPaletted(image.Rect(0, 0, g.pw, g.ph), neGlyphTilePalette())
		img = pimg
		for k, id := range res.ids {
			np, cx, cy, ok := g.poly(id, &poly)
			if !ok {
				continue
			}
			m := &scratch
			if inBox(cx, cy) {
				m = mIn
				m.n++
			}
			if res.lu[k][11]&neFlagSuperseded != 0 {
				m.sup++
				neGlyphPaintLUFaded(pimg, res.lu[k][12:21], poly[:np], m)
				continue
			}
			neGlyphPaintLU(pimg, res.lu[k][12:21], poly[:np], np, cx, cy, m)
		}
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if ss > 1 {
		if p, ok := img.(*image.Paletted); ok {
			t1 := time.Now()
			img = neGlyphDownsampleN(p, ss)
			m.ssMs = time.Since(t1).Milliseconds()
		}
	}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, m
	}
	return buf.Bytes(), m
}

// neGlyphDownsampleN — n×n box filter of a paletted image into NRGBA (premultiplied average, then
// un-premultiplied): every edge pixel carries the coverage of the colours that meet in it.
func neGlyphDownsampleN(p *image.Paletted, n int) *image.NRGBA {
	pal := make([][4]uint32, len(p.Palette))
	nrgba := make([]color.NRGBA, len(p.Palette))
	for k, c := range p.Palette {
		r, g, b, a := c.RGBA() // premultiplied 16-bit
		pal[k] = [4]uint32{r >> 8, g >> 8, b >> 8, a >> 8}
		nrgba[k] = color.NRGBAModel.Convert(c).(color.NRGBA)
	}
	w, h := p.Rect.Dx()/n, p.Rect.Dy()/n
	nn := uint32(n * n)
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		o := out.Pix[y*out.Stride:]
		for x := 0; x < w; x++ {
			first := p.Pix[(n*y)*p.Stride+n*x]
			flat := true
			var r, g, b, a uint32
			for dy := 0; dy < n && flat; dy++ {
				row := p.Pix[(n*y+dy)*p.Stride+n*x:]
				for dx := 0; dx < n; dx++ {
					if row[dx] != first {
						flat = false
						break
					}
				}
			}
			if flat {
				c := nrgba[first]
				o[4*x], o[4*x+1], o[4*x+2], o[4*x+3] = c.R, c.G, c.B, c.A
				continue
			}
			for dy := 0; dy < n; dy++ {
				row := p.Pix[(n*y+dy)*p.Stride+n*x:]
				for dx := 0; dx < n; dx++ {
					c := pal[row[dx]]
					r, g, b, a = r+c[0], g+c[1], b+c[2], a+c[3]
				}
			}
			if a == 0 {
				o[4*x], o[4*x+1], o[4*x+2], o[4*x+3] = 0, 0, 0, 0
				continue
			}
			// Σ premultiplied / Σ alpha = the straight colour of the covered part; alpha = mean coverage
			o[4*x] = uint8(r * 255 / a)
			o[4*x+1] = uint8(g * 255 / a)
			o[4*x+2] = uint8(b * 255 / a)
			o[4*x+3] = uint8((a + nn/2) / nn)
		}
	}
	return out
}

// neGlyphTileDownsample — the finished tile box-filtered to 1/n of its pixels (ds=): a paletted tile
// through neGlyphDownsampleN, an RGBA one (ss, roads) through the plain mean. Any failure returns the
// tile as it was — the picture is never lost to the shortcut.
func neGlyphTileDownsample(pngb []byte, n int) []byte {
	img, err := png.Decode(bytes.NewReader(pngb))
	if err != nil {
		return pngb
	}
	var out image.Image
	switch p := img.(type) {
	case *image.Paletted:
		out = neGlyphDownsampleN(p, n)
	case *image.NRGBA:
		out = neGlyphDownsampleNRGBA(p, n)
	default:
		b := img.Bounds()
		q := image.NewNRGBA(b)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				q.Set(x, y, img.At(x, y))
			}
		}
		out = neGlyphDownsampleNRGBA(q, n)
	}
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.DefaultCompression}).Encode(&buf, out); err != nil {
		return pngb
	}
	return buf.Bytes()
}

// neGlyphDownsampleNRGBA — n×n box filter of a straight-alpha image: premultiplied mean, un-premultiplied.
func neGlyphDownsampleNRGBA(p *image.NRGBA, n int) *image.NRGBA {
	w, h := p.Rect.Dx()/n, p.Rect.Dy()/n
	nn := uint32(n * n)
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		o := out.Pix[y*out.Stride:]
		for x := 0; x < w; x++ {
			var r, g, b, a uint32
			for dy := 0; dy < n; dy++ {
				row := p.Pix[(n*y+dy)*p.Stride+4*n*x:]
				for dx := 0; dx < n; dx++ {
					al := uint32(row[4*dx+3])
					r += uint32(row[4*dx]) * al
					g += uint32(row[4*dx+1]) * al
					b += uint32(row[4*dx+2]) * al
					a += al
				}
			}
			if a == 0 {
				continue
			}
			o[4*x] = uint8(r / a)
			o[4*x+1] = uint8(g / a)
			o[4*x+2] = uint8(b / a)
			o[4*x+3] = uint8((a + nn/2) / nn)
		}
	}
	return out
}

// neObsTrees — the cell's trees after the same QA srtm applies to its own
// tree index (its /trees/bbox: masts, implausible heights and low-confidence
// apices are dropped): a LiDAR flight must cover the cell (flight_years ≠ 0),
// at least one apex, tallest ≤ 60 m, and from 20 m up some canopy
// (crown_frac ≥ 10 %) so a spike with no crown — mast, crane, pylon — never
// counts as a tree. 255 is nodata everywhere.
func neObsTrees(row []byte, lay *neObsLayoutT) (h, n int, ok bool) {
	if lay.treeH < 0 || lay.treeN < 0 {
		return 0, 0, false
	}
	h, n = int(row[lay.treeH]), int(row[lay.treeN])
	if h == 0 || h == 255 || n == 0 || n == 255 || h > 120 {
		return 0, 0, false
	}
	if lay.flight >= 0 {
		if fy := row[lay.flight]; fy == 0 || fy == 255 {
			return 0, 0, false
		}
	}
	if lay.crown >= 0 && h >= 40 {
		if cf := row[lay.crown]; cf == 255 || cf < 25 {
			return 0, 0, false
		}
	}
	return h, n, true
}

// neGlyphTreeBand — histogram band of a tallest-tree height (0.5 m units).
func neGlyphTreeBand(h int) int {
	switch {
	case h < 10:
		return 0
	case h < 30:
		return 1
	case h < 50:
		return 2
	case h < 70:
		return 3
	}
	return 4
}

// neGlyphLUSum — the cell's shares into the meta; dominant and second group.
func neGlyphLUSum(lu []byte, m *neGlyphTileMeta) (best, second, sum int) {
	best, second = -1, -1
	for q := 0; q < 9; q++ {
		v := int(lu[q])
		sum += v
		m.lus[q] += int64(v)
		if best < 0 || v > int(lu[best]) {
			second, best = best, q
		} else if second < 0 || v > int(lu[second]) {
			second = q
		}
	}
	if sum == 0 || best < 0 {
		m.unknown++
	}
	return
}

// neGlyphPaintLU — one cell from nine group shares (1/255 of the cell):
// dominant group, alpha = dominance, second group as an inner hexagon when
// it holds ≥ 25 %; Σ = 0 → the neutral "unknown" colour. Sums into m.
func neGlyphPaintLU(img *image.Paletted, lu []byte, poly [][2]float64, np int, cx, cy float64, m *neGlyphTileMeta) {
	best, second, sum := neGlyphLUSum(lu, m)
	if sum == 0 || best < 0 {
		neFillPoly(img, poly, neGlyphIdxUnknown)
		return
	}
	dom := float64(lu[best]) / float64(sum)
	shade := int(math.Floor((dom - 1.0/3) / (2.0 / 3) * neGlyphTileShades))
	if shade < 0 {
		shade = 0
	} else if shade >= neGlyphTileShades {
		shade = neGlyphTileShades - 1
	}
	neFillPoly(img, poly, neGlyphTileIdx(best, shade))
	if second >= 0 && int(lu[second])*4 >= sum {
		var in [8][2]float64
		for v := 0; v < np; v++ {
			in[v] = [2]float64{cx + (poly[v][0]-cx)*0.52, cy + (poly[v][1]-cy)*0.52}
		}
		neFillPoly(img, in[:np], neGlyphTileIdx(second, neGlyphTileShades-1))
	}
}

// neGlyphPaintLUFaded — a superseded cell: its dominant group at low alpha,
// no inner hexagon; unknown use stays the neutral colour. Never blank.
func neGlyphPaintLUFaded(img *image.Paletted, lu []byte, poly [][2]float64, m *neGlyphTileMeta) {
	best, _, sum := neGlyphLUSum(lu, m)
	if sum == 0 || best < 0 {
		neFillPoly(img, poly, neGlyphIdxUnknown)
		return
	}
	neFillPoly(img, poly, uint8(neGlyphIdxFaded+best))
}

// neObsLayoutT — where the fields the tile reads sit in a peer's NEO1 row,
// taken from the header's fields[] + struct format (never hard-coded).
type neObsLayoutT struct {
	rowBytes      int
	luOff         int // obs_lu[9]
	treeN, treeH  int // tree_n, tree_h_max (u8 each) or -1
	crown, flight int // crown_frac, flight_years (u8 each) or -1
	// the diff overlay (ne_glyph_dif.go): obs_bld_cover, h_mean, dh_mean (i8 ¼ m), verdict, hansen_loss_year — or -1
	bld, hMean, dh, verdict, hansen int
	bldN                            int // obs_bld_n (u8, 255 = unknown) or -1 — kind 2 of the diff, canopy guard
}

// neObsLayout — walks the python struct format ("<Q9sBBB…") beside fields[]
// and returns the offsets; nil when obs_lu[9] is not there.
func neObsLayout(fields []string, record string) *neObsLayoutT {
	if len(fields) == 0 || record == "" {
		return nil
	}
	lay := &neObsLayoutT{luOff: -1, treeN: -1, treeH: -1, crown: -1, flight: -1, bld: -1, bldN: -1, hMean: -1, dh: -1, verdict: -1, hansen: -1}
	off, fi, i := 0, 0, 0
	if strings.ContainsRune("<>=!@", rune(record[0])) {
		i++
	}
	for i < len(record) {
		n := 0
		for i < len(record) && record[i] >= '0' && record[i] <= '9' {
			n = n*10 + int(record[i]-'0')
			i++
		}
		if i >= len(record) {
			break
		}
		c := record[i]
		i++
		if n == 0 {
			n = 1
		}
		var sz int
		switch c {
		case 'Q', 'q', 'd':
			sz = 8
		case 'I', 'i', 'f', 'L', 'l':
			sz = 4
		case 'H', 'h':
			sz = 2
		case 'B', 'b', 'c', '?':
			sz = 1
		case 's':
			if fi < len(fields) && fields[fi] == "obs_lu[9]" && n == 9 {
				lay.luOff = off
			}
			off += n
			fi++
			continue
		default:
			return nil
		}
		for r := 0; r < n; r++ {
			if fi < len(fields) && sz == 1 {
				switch fields[fi] {
				case "tree_n":
					lay.treeN = off
				case "tree_h_max":
					lay.treeH = off
				case "crown_frac":
					lay.crown = off
				case "flight_years":
					lay.flight = off
				case "obs_bld_cover":
					lay.bld = off
				case "obs_bld_n":
					lay.bldN = off
				case "h_mean":
					lay.hMean = off
				case "dh_mean":
					lay.dh = off
				case "verdict":
					lay.verdict = off
				case "hansen_loss_year":
					lay.hansen = off
				}
			}
			off += sz
			fi++
		}
	}
	if lay.luOff < 0 || lay.luOff+9 > off {
		return nil
	}
	lay.rowBytes = off
	return lay
}

// neFillPoly — even-odd scanline fill of a convex polygon, pixel centres.
func neFillPoly(img *image.Paletted, p [][2]float64, ci uint8) {
	miny, maxy := math.Inf(1), math.Inf(-1)
	for _, v := range p {
		miny, maxy = math.Min(miny, v[1]), math.Max(maxy, v[1])
	}
	b := img.Bounds()
	y0, y1 := int(math.Ceil(miny-0.5)), int(math.Floor(maxy-0.5))
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if y1 >= b.Max.Y {
		y1 = b.Max.Y - 1
	}
	var xs [8]float64
	for y := y0; y <= y1; y++ {
		sy := float64(y) + 0.5
		n := 0
		for i := range p {
			a, c := p[i], p[(i+1)%len(p)]
			if (a[1] <= sy) == (c[1] <= sy) {
				continue
			}
			xs[n] = a[0] + (sy-a[1])*(c[0]-a[0])/(c[1]-a[1])
			n++
			if n == 8 {
				break
			}
		}
		if n < 2 {
			continue
		}
		sort.Float64s(xs[:n])
		for k := 0; k+1 < n; k += 2 {
			xa, xb := int(math.Ceil(xs[k]-0.5)), int(math.Floor(xs[k+1]-0.5))
			if xa < b.Min.X {
				xa = b.Min.X
			}
			if xb >= b.Max.X {
				xb = b.Max.X - 1
			}
			row := img.Pix[(y-b.Min.Y)*img.Stride:]
			for x := xa; x <= xb; x++ {
				row[x-b.Min.X] = ci
			}
		}
	}
}

// handleNEGlyphTile — GET /api/v1/ne/glyph/tile?lod=&i=&j=
// neGlyphRenderGate — see handleNEGlyphTile; size = NumCPU (ne_glyph_geom.go
// prewarm and the fidx pool run beside it, so the cores are shared, not doubled).
var neGlyphRenderGate = make(chan struct{}, runtime.NumCPU())

// neRenderYield — background builders (geometry prewarm, fidx pool) call this
// before each unit of work: while every render slot is busy they wait, so a
// reader's tiles get the cores first (two cores: a prewarm beside two
// renders would stretch each by a third). Bounded wait — a long render queue
// must not starve the builders.
func neRenderYield() {
	for k := 0; k < 40 && len(neGlyphRenderGate) == cap(neGlyphRenderGate); k++ {
		time.Sleep(25 * time.Millisecond)
	}
}

func handleNEGlyphTile(w http.ResponseWriter, r *http.Request) {
	if err := neGlyphLoadFrame(); err != nil {
		apiError(w, "glyph frame unavailable", 503)
		return
	}
	q := r.URL.Query()
	lod, e1 := strconv.Atoi(q.Get("lod"))
	i, e2 := strconv.Atoi(q.Get("i"))
	j, e3 := strconv.Atoi(q.Get("j"))
	if e1 != nil || e2 != nil || e3 != nil || lod < 0 || lod >= len(neGlyphLODs) {
		apiError(w, "lod=0|1|2&i=&j= required", 400)
		return
	}
	view := q.Get("v")
	// ds=2|4|8: the tile box-filtered DOWN to 1/ds of its pixels (neGlyphTileDownsample) — asked by the client
	// when a tile px covers ≤ 1/ds device px (LOD 2 far out, a tall phone at the lowest full-res zoom needs
	// ~100 tiles per screen: at 1/16 of the bitmap each they fit the memory, so every tile of the view is drawn)
	ds := 1
	if v, err := strconv.Atoi(q.Get("ds")); err == nil && (v == 2 || v == 4 || v == 8) {
		ds = v
	}
	ss := 1 // ss=2|3: supersampled base / obs tile (neGlyphTileRenderSS), LOD 0/1
	if v, err := strconv.Atoi(q.Get("ss")); err == nil && v >= 2 && v <= 3 && lod != 2 && (view == "" || view == "obs") {
		ss = v
	}
	if view != "" && view != "obs" && view != "tree" && view != "chg" && view != "sub" && view != "subc" && view != "dif" && view != "rd" && view != "flt" {
		apiError(w, "v=obs|tree|chg|sub|subc|dif|rd|flt", 400)
		return
	}
	if view == "chg" && !neLandingReady() { // its age colours need the first walk: a render slot must not sit in it
		neDraftBusy(w, r)
		return
	}
	// v=flt: the filter veil (ne_glyph_flt_tile.go) — f= the expression, th=d the dark theme, hl= the client's
	// downscale factor (1..16: screen px per tile px) — a matching cell is grown to one screen pixel at least
	var fltExpr *neFiltExpr
	fltHL := 1
	fltSP := 0.0            // vec=1&sp=<device px per tile px>: the vector veil (ne_glyph_flt_vec.go), LOD 0/1 only
	var chgExpr *neFiltExpr // v=chg&f=: only the matching cells' change (ne_glyph_flt_match.go)
	chgHL := 1              // v=chg&hl=: the client's downscale factor (1..16), the marks grown to the screen's pixel
	if view == "chg" {
		if q.Get("f") != "" {
			if fe := neFiltParse(q.Get("f")); len(fe.Groups) > 0 || fe.K > 1 {
				chgExpr = fe
			}
		}
		if v, err := strconv.Atoi(q.Get("hl")); err == nil && v >= 1 && v <= 16 {
			chgHL = v
		}
	}
	if view == "flt" {
		if v, err := strconv.Atoi(q.Get("hl")); err == nil && v >= 1 && v <= 16 {
			fltHL = v
		}
		if q.Get("vec") == "1" && lod != 2 {
			fltSP = 1
			if v, err := strconv.ParseFloat(q.Get("sp"), 64); err == nil && v >= 1 && v <= 8 {
				fltSP = math.Round(v*4) / 4
			}
		}
		fe := neFiltParse(q.Get("f"))
		if len(fe.Groups) == 0 && fe.K <= 1 {
			apiError(w, "v=flt needs f=<expr> (grammar: /api/v1/ne/filter/fields)", 400)
			return
		}
		fltExpr = fe
	}
	// v=dif at every LOD since 2026-11-05: at LOD 2 the marks are grown like the change marks (neMarkGrow)
	if view == "dif" {
		if v, err := strconv.Atoi(q.Get("hl")); err == nil && v >= 1 && v <= 16 {
			chgHL = v
		}
	}
	// raw=1 on a diff tile: the kinds without their corroboration (the noise filters of ne-change.md §6d off)
	raw := view == "dif" && q.Get("raw") == "1"
	sub := view == "sub" || view == "subc"
	// f=1 (the LOD-2 "fine cut" of 2026-10-20) is accepted and ignored: since 2026-10-30
	// every subsidy tile is painted from the bins, at every LOD, like the other views
	// t= on a change tile: only the deltas of a pass / detection-day window (ne_change_passes.go)
	win, okw := neParseWin(q.Get("t"))
	if !okw || (!win.zero() && view != "chg") {
		apiError(w, "t= is `k`, `k1..k2`, `k@YYYY-MM-DD..YYYY-MM-DD` or `@YYYY-MM-DD..YYYY-MM-DD`, on v=chg only", 400)
		return
	}

	L := neGlyphLODs[lod]
	rg2 := q.Get("rg") == "2" && (view == "" || view == "obs" || view == "tree")
	if rg2 {
		L.ring = neGlyphPicRing2[lod] // the wide picture ring; a page from before asks without and keeps its 3 px
	}
	if tw, ts, te, tn := neGlyphTileBox(L, i, j); te < 9.4 || tw > 17.3 || tn < 46.3 || ts > 49.1 {
		apiError(w, "tile outside Austria", 404)
		return
	}
	if x := q.Get("x"); view == "tree" && neHMMode(x) {
		neHMServe(w, r, L, lod, i, j, x, ds) // the height mosaic (ne_tree_mosaic_tile.go)
		return
	} else if view == "tree" && neTrsMode(x) {
		neTrsServe(w, r, L, lod, i, j, x, ds) // the trees as a cell sheet, from the peer's tree blocks (ne_glyph_trs.go)
		return
	}
	neFidxWarmNoteTile(lod, i, j) // the filter index warms behind the near tiles (ne_glyph_fidx.go) — after the box check: a noted bin outside Austria jammed the warmer (one failing pick every 20 s, 2026-11-09)
	key := fmt.Sprintf("%s/%d/%d/%d", view, lod, i, j)
	noStore := false
	if rg2 {
		key += "/rg2"
	}
	if raw {
		key += "/raw"
	}
	if !win.zero() {
		key += "/t=" + win.String()
	}
	if chgExpr != nil {
		tw, ts, te, tn := neGlyphTileBox(L, i, j)
		key += "/f=" + chgExpr.Canonical() + chgExpr.hmKey() + "/" + neFidxBoxState(tw, ts, te, tn)
	}
	if chgHL > 1 {
		key += "/hl" + strconv.Itoa(chgHL)
	}
	if ss > 1 {
		key += "/ss" + strconv.Itoa(ss)
	}
	if ds > 1 {
		key += "/ds" + strconv.Itoa(ds)
	}
	if view == "" || view == "obs" || view == "tree" {
		key += "/c1" // meta counts centre-in-box cells only (2026-11-22): never serve the padded sums from before
	}
	if view == "tree" {
		key += "/o" // opaque bitmap (neGlyphTreeSheetAlpha): never serve a translucent one from before
	}
	if view == "dif" {
		st := neDifEpochStamp()
		key += "/e" + strconv.FormatInt(st, 36) + "/a" + neAlsHash() + "/k2c" // k2c: kind 2 canopy guard (2026-11-24), never a tile drawn under the rule before; a: the re-flown table the height change is read against
		noStore = st == 0                                                     // no lidar year yet (table loading): never let a browser keep this one
	}
	if view == "flt" {
		tw, ts, te, tn := neGlyphTileBox(L, i, j)
		key += "/l1/" + fltExpr.Canonical() + fltExpr.hmKey() + "/" + q.Get("th") + strconv.Itoa(fltHL) + "/" + neFidxBoxState(tw, ts, te, tn) // l1: tiles painted over list-less bins are no longer kept (late=, 2026-11-22)
		if fltSP > 0 {
			key += "/v" + strconv.FormatFloat(fltSP, 'f', 2, 64)
		}
		if q.Get("ol") == "0" {
			key += "/ol0"
		}
	} else if view == "rd" {
		// static OSM extract: no cell state in the key
		w.Header().Set("X-Data-Attribution", "(c) OpenStreetMap contributors (ODbL) - roads + rail")
	} else if !sub {
		// the key carries the state of every KG the tile reads (declared view on
		// the chunk log, bev, lu, obs digests), so a report or an upload that
		// changes the picture misses the cache instead of serving a stale tile
		tw, ts, te, tn := neGlyphTileBox(L, i, j)
		key += "/" + neGlyphTileState(KGCodesInBBoxMem(tw, ts, te, tn), view != "chg") // a change tile reads the chunk log only: an obs upload must not evict it
	}
	if sub || (view == "chg" && win.D2 == "") {
		key += "/" + time.Now().UTC().Format("2006-01-02") // the peer's release may move / change ages; a day of staleness at most
		w.Header().Set("X-Data-Attribution", asciiFold(neSubAttribution))
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=600")
	if view == "chg" {
		w.Header().Set("Cache-Control", "public, max-age=300") // moves with the chunk log
	}
	if noStore {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.Header().Set("X-NE-Notice", NENotice())
	// ETag = the key (it carries every state the picture reads); only complete tiles are sent with it,
	// so a browser revalidating after max-age gets its 304 here — before the cache, before the render gate
	etag := `"t` + neGlyphTileHash(key) + `"`
	if inm := r.Header.Get("If-None-Match"); inm != "" && !noStore && etagMatches(inm, etag) {
		atomic.AddInt64(&neGlyphTile304, 1)
		w.Header().Set("ETag", etag)
		w.Header().Del("Content-Type")
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if neGlyphTileWarmProbe(w, r, key) {
		return // the replay asks whether, not what (ne_glyph_warm.go)
	}
	if b, ok := neGlyphTileGet(key); ok {
		// cached: n + ms + pending ride in a tiny trailer header
		meta, pngb := neGlyphTileSplit(b)
		w.Header().Set("ETag", etag)
		if strings.Contains(meta, ";svg=1") {
			w.Header().Set("Content-Type", "image/svg+xml")
		}
		w.Header().Set("X-NE-Tile", meta)
		w.Header().Set("Content-Length", strconv.Itoa(len(pngb)))
		_, _ = w.Write(pngb)
		return
	}
	if ow := q.Get("ow"); view == "flt" && ow != "" {
		// a re-poll of a veil whose bins were building ("ow=<pend>.<late>" = what the
		// reader's picture was drawn on): while the same bins are owed there is nothing
		// new to draw — 204 without a render or a byte of picture (a cold wide view
		// re-rendered its 49 veil tiles 8 times over, each 0.3–1.2 s of a core)
		if g, tw, ts, te, tn, ok := neGlyphTileGeomBleed(L, i, j, neGlyphFltBleed(L)); ok {
			if pend, late := neGlyphFltOwed(&g, tw, ts, te, tn, fltExpr); pend+late > 0 && ow == strconv.Itoa(pend)+"."+strconv.Itoa(late) {
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("X-NE-Tile", "same=1;pend="+strconv.Itoa(pend)+";late="+strconv.Itoa(late))
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
	}
	if view == "flt" && neFiltNeedsLay(fltExpr) { // the mosaic cells of the box, asked for before the gate — never under it
		tw, ts, te, tn := neGlyphTileBox(L, i, j)
		neLayWarm(fltExpr, tw, ts, te, tn, neTrsFirstWait)
	}
	// render gate: at most NumCPU tiles render at once, the rest wait in request
	// order (channel waiters are FIFO). The page asks centre-first, so the
	// reader sees the middle tiles after one render time instead of every tile
	// after all of them (9 tiles on 2 cores: first picture 0.4 s, not 4 s). A
	// request the browser abandoned (pan) leaves the queue without rendering;
	// a tile that was rendered meanwhile is served from the LRU after the wait.
	// a reader's share of the queue is bounded: past it the answer is an immediate "ask again"
	// instead of a wait the page's deadline would cut (ne_glyph_queue.go)
	leaveQ, okQ := neTileQueueEnter(w, r)
	if !okQ {
		return
	}
	defer leaveQ()
	if sub {
		// the subsidy peer's bodies are fetched before the gate: the wait is the
		// wire (≤ 8 to the peer at once), not a core — a screen of 45 LOD-2 tiles
		// used to hold the two render slots for its network round trips
		tw, ts, te, tn := neGlyphTileBox(L, i, j)
		defer neSubPrefetch(tw, ts, te, tn)()
	}
	select {
	case neGlyphRenderGate <- struct{}{}:
	case <-r.Context().Done():
		return
	}
	defer func() { <-neGlyphRenderGate }()
	if b, ok := neGlyphTileGet(key); ok {
		meta, pngb := neGlyphTileSplit(b)
		w.Header().Set("ETag", etag)
		if strings.Contains(meta, ";svg=1") {
			w.Header().Set("Content-Type", "image/svg+xml")
		}
		w.Header().Set("X-NE-Tile", meta)
		w.Header().Set("Content-Length", strconv.Itoa(len(pngb)))
		_, _ = w.Write(pngb)
		return
	}
	t0 := time.Now()
	if view == "flt" {
		g, tw, ts, te, tn, ok := neGlyphTileGeomBleed(L, i, j, neGlyphFltBleed(L))
		if !ok {
			apiError(w, "tile geometry", 500)
			return
		}
		g.noLine = q.Get("ol") == "0"
		var fm neGlyphFltMeta
		var pngb []byte
		svg := false
		if fltSP > 0 {
			pngb = neGlyphFltRenderVec(&g, tw, ts, te, tn, fltExpr, q.Get("th") == "d", fltSP, &fm)
			svg = pngb != nil
			if !svg {
				fm = neGlyphFltMeta{} // too dense for a vector outline: the raster render, counted afresh
			}
		}
		if pngb == nil {
			pngb = neGlyphFltRender(&g, tw, ts, te, tn, fltExpr, q.Get("th") == "d", fltHL, &fm)
		}
		if pngb == nil {
			apiError(w, "tile render failed", 500)
			return
		}
		if ds > 1 && !svg {
			pngb = neGlyphTileDownsample(pngb, ds)
		}
		meta := "n=" + strconv.Itoa(fm.n) + ";ms=" + strconv.FormatInt(time.Since(t0).Milliseconds(), 10) + ";" + fm.String()
		if svg {
			meta += ";svg=1"
			w.Header().Set("Content-Type", "image/svg+xml")
		}
		if fm.pending == 0 && fm.late == 0 {
			w.Header().Set("ETag", etag)
			neGlyphTilePut(key, neGlyphTileJoin(meta, pngb))
		} else {
			w.Header().Set("Cache-Control", "no-store")
		}
		w.Header().Set("X-NE-Tile", meta)
		w.Header().Set("Content-Length", strconv.Itoa(len(pngb)))
		_, _ = w.Write(pngb)
		return
	}
	pngb, m := neGlyphTileRenderFH(L, i, j, view, raw, win, ss, chgExpr, chgHL)
	if pngb == nil && m.sub.down {
		// the subsidy peer is down: no picture, the legend says so
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-NE-Tile", "n=0;sub=0;down=1")
		w.WriteHeader(204)
		return
	}
	if pngb == nil && m.rd.down {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-NE-Tile", "n=0;rd=0;down=1")
		w.WriteHeader(204)
		return
	}
	if pngb == nil {
		apiError(w, "tile render failed", 500)
		return
	}
	if ds > 1 {
		pngb = neGlyphTileDownsample(pngb, ds)
	}
	meta := m.String(time.Since(t0).Milliseconds(), view)
	if m.flt != nil && m.flt.Pending > 0 {
		w.Header().Set("Cache-Control", "no-store") // bins still building: the client asks again on the next move
	} else if len(m.pending) == 0 {
		w.Header().Set("ETag", etag)
		neGlyphTilePut(key, neGlyphTileJoin(meta, pngb))
	} else {
		w.Header().Set("Cache-Control", "public, max-age=60")
	}
	w.Header().Set("X-NE-Tile", meta)
	w.Header().Set("Content-Length", strconv.Itoa(len(pngb)))
	_, _ = w.Write(pngb)
}

// neGlyphTileState — sha256[:12] over the declared/obs state of the KGs a tile
// reads; cheap (in-memory headers + one stat per KG for the chunk-log view).
func neGlyphTileState(kgs []string, withObs bool) string {
	h := sha256.New()
	for _, kg := range kgs {
		k := neStore.get(kg)
		if k == nil {
			continue
		}
		h.Write([]byte(kg + ":" + neDeclaredDigest(k, true)))
		if l := k.Hdr.Layers["obs"]; l != nil && withObs {
			h.Write([]byte(":" + l.Digest))
		}
		h.Write([]byte(";"))
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func lodIndex(l neGlyphLOD) int {
	for i, x := range neGlyphLODs {
		if x.deg == l.deg {
			return i
		}
	}
	return 0
}

func neGlyphTileJoin(meta string, pngb []byte) []byte {
	out := make([]byte, 0, len(meta)+1+len(pngb))
	out = append(out, meta...)
	out = append(out, '\n')
	return append(out, pngb...)
}

func neGlyphTileSplit(b []byte) (string, []byte) {
	k := bytes.IndexByte(b, '\n')
	if k < 0 {
		return "", b
	}
	return string(b[:k]), b[k+1:]
}

// NEGlyphTileStats — size line for /api/v1/debug/inflight.
func NEGlyphTileStats() map[string]interface{} {
	m := neGlyphTileLRU.stats()
	m["disk"] = neGlyphTileDiskStats()
	m["etag_304"] = atomic.LoadInt64(&neGlyphTile304)
	return m
}

var neGlyphTile304 int64 // tiles answered 304 from the key alone (no cache read, no render)

// handleNEGlyphCell — GET /api/v1/ne/glyph/cell?lon=&lat=: the public
// res-12 cell doc under a point plus its hexagon in viewBox units, so the
// page can draw the cursor and the card without an H3 library.
func handleNEGlyphCell(w http.ResponseWriter, r *http.Request) {
	if err := neGlyphLoadFrame(); err != nil {
		apiError(w, "glyph frame unavailable", 503)
		return
	}
	q := r.URL.Query()
	var id uint64
	if s := q.Get("cell"); s != "" {
		v, res, err := neParseCell(s)
		if err != nil || res != neCellRes {
			apiError(w, "cell must be a res-12 H3 id", 400)
			return
		}
		id = v
	} else {
		lon, e1 := strconv.ParseFloat(q.Get("lon"), 64)
		lat, e2 := strconv.ParseFloat(q.Get("lat"), 64)
		if e1 != nil || e2 != nil {
			apiError(w, "lon=&lat= or cell= required", 400)
			return
		}
		v, err := neLatLngToCell(lon, lat, neCellRes)
		if err != nil {
			apiError(w, "bad point", 400)
			return
		}
		id = v
	}
	lon, lat := neCellCentre(id)
	w.Header().Set("Access-Control-Allow-Origin", "*")
	bd, _ := h3.Cell(id).Boundary()
	poly := make([][2]float64, 0, len(bd))
	for _, v := range bd {
		x, y := neGlyphProj(v.Lng, v.Lat)
		poly = append(poly, [2]float64{math.Round(x*1000) / 1000, math.Round(y*1000) / 1000})
	}
	clon, clat := neCellCentre(id)
	cx, cy := neGlyphProj(clon, clat)
	out := map[string]interface{}{"cell": neCellHex(id), "poly": poly, "x": math.Round(cx*1000) / 1000, "y": math.Round(cy*1000) / 1000, "lon": clon, "lat": clat, "notice": NENotice()}
	if q.Get("ring") == "1" || q.Get("geom") == "1" {
		// ring=1: the hexagons of the three rings around the cell (36, geometry only, no doc) — the page draws
		// the hover ring from them the moment the pointer crosses into a neighbour, before its doc has come
		type stub struct {
			Cell string       `json:"cell"`
			Poly [][2]float64 `json:"poly"`
		}
		ring := make([]stub, 0, 36)
		for _, n := range neGridDisk(id, 3) {
			if n == id {
				continue
			}
			nb, err := h3.Cell(n).Boundary()
			if err != nil {
				continue
			}
			np := make([][2]float64, 0, len(nb))
			for _, v := range nb {
				x, y := neGlyphProj(v.Lng, v.Lat)
				np = append(np, [2]float64{math.Round(x*1000) / 1000, math.Round(y*1000) / 1000})
			}
			ring = append(ring, stub{neCellHex(n), np})
		}
		out["ring"] = ring
	}
	if q.Get("dbg") == "1" {
		out["dbg"] = neGlyphCellDbg(id) // operator triage (ne_glyph_dbg.go): H3 ancestry, frame index, tile keys, raw observed rows
	}
	if q.Get("geom") == "1" {
		// geom=1: geometry only (the cell and its ring stubs), sub-millisecond — the hover ring of the page;
		// the doc (which may take tens of ms cold) is asked for by cell= afterwards
		w.Header().Set("Cache-Control", "public, max-age=3600")
		writeJSON(w, 200, out)
		return
	}
	doc, ok := neCellDoc(id, &neReq{public: true, bevFirst: true})
	if ok {
		for k, v := range doc {
			out[k] = v
		}
		out["pic_obs"] = neGlyphPicObs(id)
		kgs, _ := doc["kgs"].(map[string]uint8)
		if pd := neGlyphPicDif(id, kgs); pd != nil {
			out["pic_dif"] = pd
		}
		if doc["chg"] != nil {
			kgs, _ := doc["kgs"].(map[string]uint8)
			if win, ok := neParseWin(q.Get("t")); ok && !win.zero() {
				// the card under a timeline window: the cell's change and its cluster inside the window only
				out["chg"] = neCellChangeWin(id, kgs, win)
				out["chg_all"] = doc["chg"]
				out["win"] = win.String()
				if out["chg"] != nil {
					out["cluster"] = neCellClusterWin(id, kgs, win)
				}
			} else {
				out["cluster"] = neCellCluster(id, kgs)
			}
		}
		w.Header().Set("Cache-Control", "public, max-age=300")
	}
	hm, owed := neHMCard(id, 1500*time.Millisecond)
	if hm != nil {
		out["mosaic"] = hm
	}
	if q.Get("sub") == "1" {
		// the subsidy reading of this cell from the bin LRU (never the raw columns)
		if sv, up := neSubCellAt(id); up {
			out["sub"] = sv
		} else {
			out["sub"] = nil
			out["sub_unavailable"] = true
		}
		out["sub_attribution"] = neSubAttribution
		w.Header().Set("X-Data-Attribution", w.Header().Get("X-Data-Attribution")+" | "+asciiFold(neSubAttribution))
	}
	if !ok {
		out["held"] = false
		if p := nePendingKGs(KGCodesNearPointMem(lon, lat, 0.005)); len(p) > 0 {
			out["pending_kgs"] = p
		}
		w.Header().Set("Cache-Control", "no-store")
	}
	if out["dbg"] != nil || owed {
		w.Header().Set("Cache-Control", "no-store")
	}
	writeJSON(w, 200, out)
}

// neGlyphPicObs — what the v=obs picture shows for one cell, in words: the
// dominant observed group and its share (5 % steps — the tile's four shades
// are coarser), the second group when the inner hexagon is drawn (≥ 25 %).
// nil when no observed row is held. This is
// the pixel under the cursor, not the row: the row stays behind obs_public.
func neGlyphPicObs(id uint64) map[string]interface{} {
	oh, _ := neStore.cellRows(id, "obs")
	if len(oh) == 0 {
		return nil
	}
	k := neStore.get(oh[0].KG)
	if k == nil {
		return nil
	}
	rec := ""
	if h := k.layerHeader("obs"); h != nil {
		rec, _ = h["record"].(string)
	}
	lay := neObsLayout(neObsFields(k), rec)
	row := oh[0].Row
	if lay == nil || len(row) != lay.rowBytes {
		return nil
	}
	lu := row[lay.luOff : lay.luOff+9]
	best, second, sum := -1, -1, 0
	for q := 0; q < 9; q++ {
		v := int(lu[q])
		sum += v
		if best < 0 || v > int(lu[best]) {
			second, best = best, q
		} else if second < 0 || v > int(lu[second]) {
			second = q
		}
	}
	var o map[string]interface{}
	if sum == 0 {
		o = map[string]interface{}{"unknown": true}
	} else {
		o = map[string]interface{}{"dom": neGlyphGroups[best], "dom_pct": int(math.Round(float64(lu[best])/float64(sum)*20)) * 5}
		if second >= 0 && int(lu[second])*4 >= sum {
			o["second"] = neGlyphGroups[second]
		}
	}
	// the v=tree pixel: the band of the tallest tree (QA as the tile) + its height and the apex count
	if h, n, ok := neObsTrees(row, lay); ok {
		rk, risky := neRiskAtCell(id) // ne_tree_risk.go
		if risky && rk.raw != 255 {
			h = int(rk.raw) // the tallest whose height counts
		}
		if risky && rk.raw == 255 { // the trees stand, the height is the rock's
			t := map[string]interface{}{"n": n, "uncertain": true}
			if rk.est {
				t["estimate"] = true
			}
			o["tree"] = t
		} else {
			o["tree"] = map[string]interface{}{"band": neGlyphTreeBand(h), "h_m": float64(h) / 2, "n": n}
		}
	}
	return o
}

// ── KG outline at native resolution ──────────────────────────────────────────

// neGlyphKGOutline — the KG as the union of its res-12 cells (kg_share ≥ ½,
// plus split border cells that lean in: ≥ 3 of 6 neighbours are majority
// cells), traced by H3 into rings and projected to viewBox units. Returns
// the SVG path (2 decimals, evenodd — holes are rings too), the cell count
// and the bbox.
func neGlyphKGOutline(k *neKG) (d string, cells int, bbox [4]float64, err error) {
	polys, cells, err := neGlyphKGPolys(k)
	if err != nil {
		return "", 0, bbox, err
	}
	var sb strings.Builder
	bbox = [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	ring := func(loop h3.GeoLoop) {
		for v, ll := range loop {
			x, y := neGlyphProj(ll.Lng, ll.Lat)
			if v == 0 {
				sb.WriteByte('M')
			} else {
				sb.WriteByte('L')
			}
			sb.WriteString(strconv.FormatFloat(x, 'f', 2, 64))
			sb.WriteByte(' ')
			sb.WriteString(strconv.FormatFloat(y, 'f', 2, 64))
			bbox[0], bbox[1] = math.Min(bbox[0], x), math.Min(bbox[1], y)
			bbox[2], bbox[3] = math.Max(bbox[2], x), math.Max(bbox[3], y)
		}
		sb.WriteByte('Z')
	}
	for _, p := range polys {
		ring(p.GeoLoop)
		for _, h := range p.Holes {
			ring(h)
		}
	}
	return sb.String(), cells, bbox, nil
}

// neGlyphKGPolys — the same union as polygons in degrees (the veil outline QGIS reads, ne_mvt_veil.go).
func neGlyphKGPolys(k *neKG) ([]h3.GeoPolygon, int, error) {
	rows, _, err := neStore.layerRows(k, "lu")
	if err != nil {
		return nil, 0, err
	}
	l := k.Hdr.Layers["lu"]
	rb := l.RowBytes
	set := make(map[uint64]bool, l.Rows)
	var border []uint64
	for i := 0; i < l.Rows; i++ {
		row := rows[i*rb : (i+1)*rb]
		id := neRowID(rows, i, rb)
		switch sh := row[8]; {
		case sh >= 128:
			set[id] = true
		case sh > 0:
			border = append(border, id)
		}
	}
	for _, id := range border {
		nb, err := h3.Cell(id).GridDisk(1)
		if err != nil {
			continue
		}
		in := 0
		for _, c := range nb {
			if uint64(c) != id && set[uint64(c)] {
				in++
			}
		}
		if in >= 3 {
			set[id] = true
		}
	}
	cs := make([]h3.Cell, 0, len(set))
	for id := range set {
		cs = append(cs, h3.Cell(id))
	}
	polys, err := h3.CellsToMultiPolygon(cs)
	return polys, len(cs), err
}

// handleNEGlyphKG — GET /api/v1/ne/glyph/kg?kg=63330: the KG outline at
// res 12 as an SVG path in viewBox units; the full-resolution veil mask.
func handleNEGlyphKG(w http.ResponseWriter, r *http.Request) {
	if err := neGlyphLoadFrame(); err != nil {
		apiError(w, "glyph frame unavailable", 503)
		return
	}
	kg := r.URL.Query().Get("kg")
	if !neKGRe.MatchString(kg) {
		apiError(w, "kg= (5 digits) required", 400)
		return
	}
	k := neStore.get(kg)
	if k == nil || k.Hdr.Layers["lu"] == nil {
		w.Header().Set("Cache-Control", "no-store")
		apiError(w, "KG not held", 404)
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("X-NE-Notice", NENotice())
	key := "kg/" + kg + "/" + k.Hdr.Layers["lu"].Digest
	if outlineWantsGeoJSON(r) { // degrees + licence block (ne_glyph_outline_geojson.go); a day + ETag of the layer digest
		sum := sha256.Sum256([]byte(neOutlineETagVer + "\n" + key + "\n" + NENotice()))
		if neOutlineCacheHeaders(w, r, `"`+neOutlineETagVer+"k-"+hex.EncodeToString(sum[:12])+`"`, time.Time{}) {
			return
		}
		neGlyphKGGeoJSON(w, kg, k, key)
		return
	}
	if b, ok := neGlyphTileLRU.get(key); ok {
		_, _ = w.Write(b)
		return
	}
	t0 := time.Now()
	d, n, bb, err := neGlyphKGOutline(k)
	if err != nil {
		apiError(w, "outline failed", 500)
		return
	}
	b, _ := json.Marshal(map[string]interface{}{
		"kg": kg, "d": d, "cells": n, "res": neCellRes,
		"bbox":   []float64{math.Round(bb[0]*100) / 100, math.Round(bb[1]*100) / 100, math.Round(bb[2]*100) / 100, math.Round(bb[3]*100) / 100},
		"ms":     time.Since(t0).Milliseconds(),
		"notice": NENotice(),
	})
	neGlyphTileLRU.put(key, b)
	_, _ = w.Write(b)
}

// neGlyphSoakJS — the in-page soak test of the landing glyph (ne_glyph_soak.js,
// docs/ne-glyph.md §soak). Public and static: it only drives window.neGlyph
// and the public glyph endpoints. Served as an ES module so a browser driver
// can `import('/api/v1/ne/glyph/soak.js')` without pasting the script.
//
//go:embed ne_glyph_soak.js
var neGlyphSoakJS []byte

func handleNEGlyphSoakJS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store") // a test driver must always get the current build
	w.Header().Set("Access-Control-Allow-Origin", "*")
	_, _ = w.Write(neGlyphSoakJS)
}

// chgString — the change sums as they ride in X-NE-Tile (and in the view's ov.chg, api_ne_filter_ov.go).
func (m *neGlyphTileMeta) chgString() string {
	d := make([]string, 9)
	for g := range m.dlu {
		d[g] = strconv.FormatInt(m.dlu[g], 10)
	}
	s := fmt.Sprintf(";chg=%d,%d;dlu=%s", m.conf, m.cand, strings.Join(d, ","))
	if m.first != "" {
		s += ";at=" + m.first + "," + m.last
	}
	if !m.win.zero() {
		s += ";win=" + m.win.String()
	}
	return s
}

// neGlyphChgCount — one changed cell into the sums; the palette tone and the timestamp its age is taken
// from. ONE rule for the change tile and the view's figures.
func neGlyphChgCount(m *neGlyphTileMeta, id uint64, cu *neCellCum) (ci int, at string) {
	if f := cu.FirstAt; len(f) >= 10 {
		if f = f[:10]; m.first == "" || f < m.first {
			m.first = f
		}
	}
	if l := cu.AnyAt; len(l) >= 10 && l[:10] > m.last {
		m.last = l[:10]
	}
	ci, at = neGlyphIdxChgCand, cu.AnyAt
	if cu.Confirmed {
		m.conf++
		ci, at = neGlyphIdxChgConf, cu.LastAt
		moved := 0
		for q := 0; q < 9; q++ {
			m.dlu[q] += int64(cu.DLU[q])
			if cu.DLU[q] > 0 {
				moved += cu.DLU[q]
			}
		}
		if float64(moved) >= 0.1*neCellAreaM2(id) || cu.DN != 0 {
			ci = neGlyphIdxChgConf2
		}
	} else {
		m.cand++
	}
	return ci, at
}
