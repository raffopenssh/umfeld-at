// ne_glyph_hot.go — "where are they": the places of a selection × filter result, at every zoom.
//
// Why (2026-12-07): Steiermark × `ht>=50` is 3.4 k cells of 53 M. The count is exact (the long pass), but far
// out the map could not show one of them — the overview veil is a share per res-7 hexagon (0.02 % rounds to
// nothing) and the stand sheet has no notion of a match. The reader knew HOW MANY and not WHERE.
//
//	data    GET /api/v1/ne/glyph/spots?u=<unit>&f=<expr> — nothing is counted for it: the answer is the matching
//	        cell list the area count already keeps for the peers (neStatsCells; memo, data/ne_stats), folded to
//	        H3 parents — the finest of res 10 / 9 / 8 / 7 that stays ≤ neHotMax hexagons — as frame x / y / n.
//	        exact=false while only the 1-in-49 sample's list is at hand (n × 49). No list yet → {pending:true}.
//	        A giant unit answers a key only, like its count. u=at — all of Austria — needs no count: it is
//	        folded from the national sample at once (ne_glyph_hot_at.go).
//	stands  the marks are STANDS: matching cells that touch (neHotStands). A level groups whole stands by
//	        the res-k hexagon they lie in and puts the mark at the centroid of its cells; with a cell-exact
//	        list the finest level is the stands themselves. No lattice shows.
//	page    the result block's head carries the switch (.hotb, share token ;spots). On: g.hot over everything —
//	        a spike per mark, height ∝ cells (hotPlan, pure → TestGlyphHot), NO hexagon under it: the floor is
//	        the map — the tree sheet for a result about trees (switched on with the marks). Levels cross-fade;
//	        while the view moves the marks are repainted every 90 ms so they keep their size. The marks fade
//	        away where the map shows the thing itself: the crowns one by one (apVis), or the cell-exact veil
//	        with cells ≥ HOT_OUT px (ne-filter.md (10)).
//	        Tap a spike → the view closes in. "largest ›" / "‹ stand 2 / 674 › by size" walks the stands by size —
//	        and the line says so. A filter with a height term: the count keeps each cell's tallest apex inside
//	        the term (neStatsAcc.idh → neStatsCells.ht → level `h`), so the walk can go "tallest ›" / "by height"
//	        too, and the line's sign is the strip of its stands by tallest tree (hotSpark), the current one lit.
//	cost    one fetch per selection × filter (≤ ~40 kB), one pass over ≤ 6 000 points per settled view,
//	        ≤ 160 <circle>; nothing per frame, no filter, no blur.
//
// Docs: docs/ne-glyph.md §Result places.
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"

	"github.com/uber/h3-go/v4"
)

const neHotMax = 6000

// neHotIDs — the ids of a kept cell list (gzip'd NEI1).
func neHotIDs(c *neStatsCells) []uint64 {
	if c == nil || len(c.body) == 0 {
		return nil
	}
	zr, err := gzip.NewReader(bytes.NewReader(c.body))
	if err != nil {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(zr, 8+8*600000))
	if err != nil || len(raw) < 8 || string(raw[:4]) != "NEI1" {
		return nil
	}
	n := int(binary.LittleEndian.Uint32(raw[4:]))
	if 8+8*n > len(raw) {
		n = (len(raw) - 8) / 8
	}
	ids := make([]uint64, n)
	for i := range ids {
		ids[i] = binary.LittleEndian.Uint64(raw[8+8*i:])
	}
	return ids
}

// neHotLevel — one H3 resolution of the fold: hexagon centres in frame units
// (0.1) and the cells each holds; edge = a hexagon's edge in frame units,
// rot = the direction of its first vertex (radians, frame axes).
type neHotLevel struct {
	Res  int       `json:"res"`
	Edge float64   `json:"edge"`
	Rot  float64   `json:"rot"`
	X    []float64 `json:"x"`
	Y    []float64 `json:"y"`
	N    []int     `json:"n"`
	// H: the tallest tree of each mark inside the filter's height term, metres (0.5 m steps) — only when
	// the count kept the heights (a filter with a height term, counted since 2026-12-07).
	H []float64 `json:"h,omitempty"`
	// Stand: the marks are the stands themselves (touching cells), not groups of them.
	Stand bool `json:"stand,omitempty"`
	// Patch: the marks are places of the national sample (touching sampled hexagons, ne_glyph_hot_at.go).
	Patch bool `json:"patch,omitempty"`
	// Names: rows of the fullest marks — national answer only (neHotAtName).
	Names [][]interface{} `json:"names,omitempty"`
	// xf, yf: the same centroids unrounded — the export layers (ne_mvt_marks.go) place a mark to the metre
	xf, yf []float64
}

// neHotRes0 — the coarsest level: a res-5 hexagon is ~17 km across, 13 px wide with all of Austria on a phone.
const neHotRes0 = 5

// neHotStandMax — above this many cells the stands are not traced (the union costs a map entry per cell).
const neHotStandMax = 400000

// neHotStand — one stand: matching cells that touch (through their res-11 parents: a gap of a cell or
// two does not part a stand, ~50 m does). Position = the centroid of its cells, frame units.
type neHotStand struct {
	key  h3.Cell // the smallest res-11 parent of the stand: its identity, and what the coarser levels group by
	x, y float64 // sums while folding
	n    int
	h    byte // the tallest apex of its cells, 0.5 m units (0 = not known)
}

// neHotStands — res-12 ids → stands, ordered by key. ht (nil, or one per id) = the cells' tallest apex. trace=false: every res-11 parent stands alone
// (a sample's cells are 1 in 49: no neighbour means nothing).
func neHotStands(ids []uint64, ht []byte, trace bool) []*neHotStand {
	by := map[h3.Cell]*neHotStand{}
	for i, id := range ids {
		c := h3.Cell(id)
		p, err := c.Parent(11)
		if err != nil {
			continue
		}
		ll, err := c.LatLng()
		if err != nil {
			continue
		}
		x, y := neGlyphProj(ll.Lng, ll.Lat)
		s := by[p]
		if s == nil {
			s = &neHotStand{key: p}
			by[p] = s
		}
		s.x, s.y, s.n = s.x+x, s.y+y, s.n+1
		if ht != nil {
			s.h = max(s.h, ht[i])
		}
	}
	root := map[h3.Cell]h3.Cell{}
	var find func(c h3.Cell) h3.Cell
	find = func(c h3.Cell) h3.Cell {
		r, ok := root[c]
		if !ok || r == c {
			return c
		}
		r = find(r)
		root[c] = r
		return r
	}
	if trace {
		for p := range by {
			nb, err := p.GridDisk(1)
			if err != nil {
				continue
			}
			for _, q := range nb {
				if q == p || by[q] == nil {
					continue
				}
				a, b := find(p), find(q)
				if a == b {
					continue
				}
				if a > b { // the smaller id is the root: the same stands whatever the map order
					a, b = b, a
				}
				root[b] = a
			}
		}
	}
	out := []*neHotStand{}
	for p, s := range by {
		if r := find(p); r != p {
			t := by[r]
			t.x, t.y, t.n, t.h = t.x+s.x, t.y+s.y, t.n+s.n, max(t.h, s.h)
			continue
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key < out[j].key })
	return out
}

// neHotEdge — a hexagon's shape at one resolution, from a few cells: mean circumradius (frame units)
// and mean vertex direction mod 60°.
func neHotEdge(keys []h3.Cell) (edge, rot float64) {
	var es, rs, rc float64
	en := 0
	for i, k := range keys {
		if i%(len(keys)/16+1) != 0 {
			continue
		}
		ll, err := k.LatLng()
		bd, err2 := k.Boundary()
		if err != nil || err2 != nil || len(bd) != 6 {
			continue
		}
		x, y := neGlyphProj(ll.Lng, ll.Lat)
		for _, v := range bd {
			vx, vy := neGlyphProj(v.Lng, v.Lat)
			es += math.Hypot(vx-x, vy-y)
			a := 6 * math.Atan2(vy-y, vx-x)
			rs, rc = rs+math.Sin(a), rc+math.Cos(a)
			en++
		}
	}
	if en == 0 {
		return 0, 0
	}
	return math.Round(es/float64(en)*1000) / 1000, math.Round(math.Atan2(rs, rc)/6*10000) / 10000
}

// neHotFold — res-12 ids → marks at every zoom. The stands come first (neHotStands); a level groups WHOLE
// stands by the res-k hexagon their key lies in (res 5 … 10, each only while ≤ max marks, res 7 always) and
// puts the mark at the centroid of its cells — where the trees are, not on a lattice. With a cell-exact
// list (scale 1) the finest level is the stands themselves (stand:true, res 10 for its size on screen).
func neHotFold(ids []uint64, ht []byte, scale, max int) []neHotLevel {
	out := []neHotLevel{}
	exact := scale <= 1 && len(ids) <= neHotStandMax
	if len(ht) != len(ids) {
		ht = nil
	}
	st := neHotStands(ids, ht, exact)
	if len(st) == 0 {
		return out
	}
	type acc struct {
		x, y float64
		n    int
		h    byte
	}
	for res := neHotRes0; res <= 10; res++ {
		if res == 10 && exact {
			if len(st) > max {
				break
			}
			lv := neHotLevel{Res: 10, Stand: true, X: make([]float64, 0, len(st)), Y: make([]float64, 0, len(st)), N: make([]int, 0, len(st))}
			ks := make([]h3.Cell, 0, len(st))
			for _, s := range st {
				n := float64(s.n)
				lv.X, lv.Y, lv.N = append(lv.X, math.Round(s.x/n*100)/100), append(lv.Y, math.Round(s.y/n*100)/100), append(lv.N, s.n)
				lv.xf, lv.yf = append(lv.xf, s.x/n), append(lv.yf, s.y/n)
				if ht != nil {
					lv.H = append(lv.H, float64(s.h)/2)
				}
				if p, err := s.key.Parent(10); err == nil {
					ks = append(ks, p)
				}
			}
			lv.Edge, lv.Rot = neHotEdge(ks)
			out = append(out, lv)
			break
		}
		m := map[h3.Cell]*acc{}
		for _, s := range st {
			p, err := s.key.Parent(res)
			if err != nil {
				continue
			}
			a := m[p]
			if a == nil {
				a = &acc{}
				m[p] = a
			}
			a.x, a.y, a.n = a.x+s.x, a.y+s.y, a.n+s.n
			if s.h > a.h {
				a.h = s.h
			}
		}
		if len(m) == 0 || (len(m) > max && res > 7) {
			break
		}
		keys := make([]h3.Cell, 0, len(m))
		for c := range m {
			keys = append(keys, c)
		}
		sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
		lv := neHotLevel{Res: res, X: make([]float64, 0, len(keys)), Y: make([]float64, 0, len(keys)), N: make([]int, 0, len(keys))}
		for _, k := range keys {
			a := m[k]
			n := float64(a.n)
			lv.X, lv.Y, lv.N = append(lv.X, math.Round(a.x/n*10)/10), append(lv.Y, math.Round(a.y/n*10)/10), append(lv.N, a.n*scale)
			lv.xf, lv.yf = append(lv.xf, a.x/n), append(lv.yf, a.y/n)
			if ht != nil {
				lv.H = append(lv.H, float64(a.h)/2)
			}
		}
		lv.Edge, lv.Rot = neHotEdge(keys)
		out = append(out, lv)
	}
	return out
}

// neHotCells — the list the area count keeps for this unit × filter: the
// cell-exact pass first, then the bins' own count, then the sample.
func neHotCells(u *neStatsUnit, expr *neFiltExpr) (*neStatsCells, bool) {
	key := neStatsOwnKey(u, expr)
	for try := 0; try < 2; try++ {
		if _, c, _, ok := neStatsMemoGet("x/"+key, true); ok && c != nil {
			return c, true
		}
		if try == 1 || !neStatsDiskLoad("x/"+key) {
			break
		}
	}
	if _, c, _, ok := neStatsMemoGet(key, true); ok && c != nil {
		return c, c.scale <= 1
	}
	if _, c, _, ok := neStatsMemoGet("s/"+key, true); ok && c != nil {
		return c, false
	}
	return nil, false
}

func handleNEGlyphSpots(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Add("Vary", "X-Export-Key")
	fs := q.Get("f")
	if len(q.Get("u")) > 4096 || len(fs) > 1024 {
		apiError(w, "too long", 400)
		return
	}
	expr := neFiltParse(fs)
	if expr == nil || expr.empty() {
		apiError(w, "f= a filter expression", 400)
		return
	}
	if q.Get("u") == "at" {
		neHotAt(w, r, expr)
		return
	}
	units, msg, code := neStatsUnitsG(url.Values{"share": {q.Get("u")}}, true)
	if msg != "" {
		apiError(w, msg, code)
		return
	}
	if len(units) != 1 {
		apiError(w, "one unit per call", 400)
		return
	}
	u := units[0]
	var c *neStatsCells
	exact := false
	if match, only := neChgOnly(expr); only { // from the change table (ne_change_idx.go)
		c, _, exact, _ = neChgCountFlight(u, expr, match, neAreaWait)
		if c == nil {
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, 200, map[string]interface{}{"pending": true})
			return
		}
	} else {
		c, exact = neHotCells(u, expr)
	}
	if c == nil {
		w.Header().Set("Cache-Control", "no-store")
		// nothing held. A giant is counted with a key only — say so; a held result is shown to
		// whoever the card shows it to (this route reads, it never counts).
		if cred := exportCredOf(r); u.win != nil && cred.anon() {
			writeJSON(w, 200, map[string]interface{}{"pending": false, "exact": "key"})
			return
		}
		writeJSON(w, 200, map[string]interface{}{"pending": true})
		return
	}
	ids := neHotIDs(c)
	scale := c.scale
	if scale < 1 {
		scale = 1
	}
	lv := neHotFold(ids, c.ht, scale, neHotMax)
	if exact {
		w.Header().Set("Cache-Control", "public, max-age=600")
	} else {
		w.Header().Set("Cache-Control", "no-store")
	}
	writeJSON(w, 200, map[string]interface{}{"pending": false, "exact": exact, "scale": scale, "cells_n": len(ids) * scale, "levels": lv})
}

const neGlyphHotCSS = `
.glyph svg g.hot{pointer-events:none}g.tnm{pointer-events:none}g.tnm text{font-family:inherit;text-anchor:middle;fill:var(--fg);fill-opacity:.62;stroke:var(--bg);stroke-opacity:.8;stroke-linejoin:round;paint-order:stroke;letter-spacing:.04em}g.tnm text.g{font-weight:700;fill-opacity:.7}/* upright = an administrative name (Gemeinde bold, KG plain); italic = a toponym, every class of it */g.tnm text.s,g.tnm text.p{font-style:italic}/* the official names (BEV): summits with their height, waters in italic blue, ranges and valleys spaced italic, field names faint */g.tnm text.p tspan{fill-opacity:.6}g.tnm text.w{font-style:italic;fill:color-mix(in srgb,#2f7fb5 72%,var(--fg));fill-opacity:.85}g.tnm text.a{font-style:italic;letter-spacing:.14em}g.tnm text.r{font-style:italic;fill-opacity:.42}g.tnm.in{animation:hotv .3s ease-out both}@media(prefers-reduced-motion:reduce){g.tnm.in{animation:none}}
.gv-t.gv-rd{position:relative}/* names on: the button wears the signpost instead of the route (tnIcon) — one plain lucide sign per state, like locate *//* no wash under the marks at any zoom: the filter's veil already steps back what fails, and a mark brings its own halo (.sh) — a sheet over everything took the roads, the relief and the matches with it */g.hot .hc{fill:var(--bg);stroke:var(--bg);stroke-width:3.5px;stroke-linejoin:round;vector-effect:non-scaling-stroke}g.hot .sr{stroke-width:.8px;stroke-linejoin:round;stroke-linecap:butt;vector-effect:non-scaling-stroke}g.hot .sr.a{stroke:var(--acc)}g.hot .sh{fill:none;stroke:var(--bg);stroke-opacity:.34;stroke-width:2.6px;stroke-linejoin:round;vector-effect:non-scaling-stroke}g.hot .sh.f{stroke-opacity:.7}g.hot .sl{fill:none;stroke:var(--bg);stroke-opacity:.62;stroke-width:.9px;stroke-linecap:round;vector-effect:non-scaling-stroke}svg.glyph-hov{position:absolute;left:0;top:0;pointer-events:none;overflow:hidden}svg.glyph-hov.at{overflow:visible;clip-path:inset(-14px 0 0 0)}/* the north of Austria touches the map's edge: a spike there reaches into the margin above it */g.hotl{pointer-events:none}g.hotl text{font-family:inherit;text-anchor:middle;letter-spacing:.04em;fill:var(--fg);stroke:var(--bg);stroke-linejoin:round;paint-order:stroke;font-variant-numeric:tabular-nums}g.hotl text.t{font-weight:700;fill:var(--acc)}g.hotl text.i{font-style:italic}g.hotl text .ad{font-style:normal;fill-opacity:.72}g.hotl .ld{fill:none;stroke:var(--fg);stroke-width:.7px;vector-effect:non-scaling-stroke;opacity:.6}
g.hot.in{animation:hotv .3s ease-out both}/* a level hands over to the next: the old marks fade under the new; where the crowns take over the marks fade away */g.hot.old{animation:hotx .32s ease-in both}@keyframes hotx{to{opacity:0}}g.hot,g.hotl{transition:opacity .3s ease}g.hot.out,g.hotl.out{opacity:0}@keyframes hotv{from{opacity:0}}@media(prefers-reduced-motion:reduce){g.hot.in,g.hot.old{animation:none}g.hot,g.hotl{transition:none}}
.hotb,.hotn{appearance:none;-webkit-appearance:none;position:relative;display:inline-flex;align-items:baseline;gap:.4em;margin:0;padding:0;border:0;background:none;color:var(--mut);font:inherit;line-height:inherit;cursor:pointer;white-space:nowrap;-webkit-tap-highlight-color:transparent;touch-action:manipulation}
.hotb::after,.hotn::after{content:'';position:absolute;inset:-.5em -.4em}
.hotb svg{flex:none;align-self:center;width:1.15em;height:1.15em;fill:currentColor;fill-opacity:.14;stroke:currentColor;stroke-width:2;stroke-linecap:round;stroke-linejoin:round;transition:fill-opacity .2s,filter .2s}.hotb u{text-decoration:underline dotted;text-underline-offset:.2em}
.hotb[aria-pressed=true]{color:var(--fg)}.hotb[aria-pressed=true] svg{color:var(--acc);fill-opacity:.45;filter:drop-shadow(0 0 2.5px color-mix(in srgb,var(--acc) 55%,transparent))}/* the line of switches wraps on a narrow card: no switch is ever cut off */.glyph-tip .rw.hw,.rw.hw{white-space:normal}.glyph-tip .rw.hw .vl,.rw.hw .vl{overflow:visible;row-gap:.2em}.hotb .hx{font-style:normal;font-size:1.15em;line-height:1;color:var(--mut)}.hotb.l{gap:.25em}
.glyph-tip .lg12 .sh.rs .hfn{cursor:text;border-radius:3px;margin-right:0;flex-shrink:.2}/* a given name outlasts the filter's words, which the chips below say anyway */.lg12 .sh.rs .hfn:focus-visible{outline:1px solid var(--fg);outline-offset:2px}.lg12 .sh.rs .hfe{flex:none;margin:0 .35em 0 .1em;padding:0 .15em;background:none;border:0;color:inherit;cursor:pointer;opacity:.4;line-height:1;vertical-align:-.05em;-webkit-tap-highlight-color:transparent}.lg12 .sh.rs .hfe:hover,.lg12 .sh.rs .hfe:focus-visible,.lg12 .sh.rs .hfn:hover+.hfe{opacity:1}.lg12 .sh.rs .hfe svg{display:block;width:.95em;height:.95em;fill:none;stroke:currentColor;stroke-width:1.7;stroke-linecap:round;stroke-linejoin:round}.lg12 .sh.rs .hfi{font:inherit;letter-spacing:inherit;text-transform:none;color:var(--fg);background:transparent;border:0;border-bottom:1px solid var(--fg);border-radius:0;padding:0;margin:0 .4em -1px 0;outline:0;min-width:0;max-width:60%;-webkit-appearance:none;appearance:none}@media(hover:none) and (pointer:coarse){.lg12 .sh.rs .hfi{font-size:16px}.lg12 .sh.rs .hfe{opacity:.6}}
/* the frame's title line: the card head of a named area (.hd b + .sub), editable */.glyph-tip .lg12 .sh.rs.fh{font-size:inherit;letter-spacing:0;text-transform:none;color:var(--fg);font-weight:700}.glyph-tip .lg12 .sh.rs.fh .hfe{font-weight:400}
/* the in-view part of every card folds (legend card, cell, KG, area, frame — one handle): its first heading (.ivc-h) opens with a disclosure chevron (the minimiser's sign, down = open, right = folded — ivcDeco puts the button in), the fold is the card's class .ivc and sticks (neg-ivc). No transition on the body: the card is re-placed at its new height */.glyph-tip .lg12>.ivc-h{cursor:pointer;-webkit-tap-highlight-color:transparent;justify-content:flex-start;gap:0}.glyph-tip .lg12>.ivc-h>span:first-child{margin-right:auto}.glyph-tip .lg12>.ivc-h>em{margin-left:1em}.glyph-tip .ivc-b{order:-1;flex:none;align-self:center;display:inline-flex;align-items:center;justify-content:center;width:1.5em;height:1.5em;margin:-.3em .15em -.3em -.35em;padding:0;border:0;border-radius:50%;background:transparent;color:var(--mut);font:inherit;font-size:1.25em;letter-spacing:0;cursor:pointer;opacity:.8;transition:background .15s,color .15s;-webkit-tap-highlight-color:transparent}.glyph-tip .ivc-b svg{width:.9em;height:.9em;fill:none;stroke:currentColor;stroke-width:1.9;stroke-linecap:round;stroke-linejoin:round}.glyph-tip.ivc .ivc-b svg{transform:rotate(-90deg)}.glyph-tip .lg12>.ivc-h:hover .ivc-b,.glyph-tip .ivc-b:focus-visible{opacity:1;color:var(--fg);background:var(--code);outline:none}.glyph-tip .lg12>.ivc-h:hover>span:first-child{color:var(--fg)}.glyph-tip .ivc-b:active{background:var(--code);color:var(--fg)}.glyph-tip.ivc:not(.min) .lg12>.ivc-h~*{display:none!important}.glyph-tip.min .ivc-b{display:none}@media(hover:none) and (pointer:coarse){.glyph-tip .lg12>.ivc-h{min-height:2.4em;align-items:center}.glyph-tip .ivc-b{width:2em;height:2em;margin:-.6em .1em -.6em -.5em}}
/* THE FOLDED LINE, every card the same (mnDeco): name · what it is (gives way first) · the result's count behind the funnel. The age and everything else wait for the unfold */.glyph-tip:not(.min) .mnx{display:none!important}.glyph-tip.min .hd .mnx,.glyph-tip.min .lg12 .fh .mnx{display:flex;flex:1 1 0%;min-width:0;align-items:baseline;gap:.7em;font-size:var(--fz2);font-weight:400;letter-spacing:0;text-transform:none;color:var(--mut);white-space:nowrap}/* a small phone: the kind is shown when at least 5 em of it fit — otherwise it leaves the line whole (it wraps to a row above, out of sight) instead of standing there as two letters */.glyph-tip.min .hd .mnx,.glyph-tip.min .lg12 .fh .mnx{flex-wrap:wrap;height:1.5em;line-height:1.5em;overflow:hidden;align-content:flex-end;column-gap:.7em;row-gap:0}.glyph-tip.min .mnx .ms{flex:1 1 5em;min-width:5em;overflow:hidden;text-overflow:ellipsis}.glyph-tip.min .mnx .mc{flex:none;margin-left:auto;color:var(--fg)}.glyph-tip.min .mnx .mc svg.fi{color:var(--acc);margin-right:.2em}/* the name is whole before the kind gets a letter; only a very long one is cut, at 62 % */.glyph-tip.min .hd>b,.glyph-tip.min .lg12 .sh.rs.fh>span:first-child{flex:0 0 auto;max-width:62%;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.glyph-tip.min .hd:has(.mnx) .age,.glyph-tip.min .fh .hfe{display:none}.glyph-tip.min .hd,.glyph-tip.min .lg12 .sh.rs.fh{gap:.7em;justify-content:flex-start;cursor:pointer}.glyph-tip.min .fh .hfn{cursor:pointer}
/* the frame's card (.iv with a title) folds to its title like a named area's: the window's chevron in full screen too */figure.glyph.fs .glyph-tip.x.iv .glyph-mn{display:inline-flex}figure.glyph.fs .glyph-tip.x.iv .lg12>.sh:first-child,figure.glyph.fs .glyph-tip.x.iv .lg12>.rsb:first-child{padding-right:6.9em}.glyph-tip.min.x.iv>div>.lg12{display:block!important}.glyph-tip.min.x.iv>div>.lg12>*:not(:first-child),.glyph-tip.min.x.iv>div>.lg12>.rsb>*:not(.sh){display:none!important}
/* the card's controls are one row of one make: dock, fold, close — same box, same stroke, same weight, centred on the title line */.glyph-tip .glyph-x{display:inline-flex;align-items:center;justify-content:center}.glyph-tip .glyph-x svg,.glyph-tip .glyph-mn svg,.glyph-tip .glyph-dk svg{width:1.05em;height:1.05em;fill:none;stroke:currentColor;stroke-width:1.7;stroke-linecap:round;stroke-linejoin:round}.glyph-tip.x .glyph-x,.glyph-tip.x .glyph-mn,.glyph-tip.x .glyph-dk{opacity:.6}.glyph-tip.min .hd,.glyph-tip.min .lg12 .sh.rs.fh{flex-wrap:nowrap;align-items:center}.glyph-tip.min .hd .mnx,.glyph-tip.min .lg12 .fh .mnx{flex:1 1 0%!important}
/* the frame's title is set off from the block as a named area's is */.glyph-tip .lg12 .sub.fhs{margin-bottom:.6em;padding-bottom:.45em;border-bottom:1px solid var(--rule)}
.hotb.fr{margin-right:.45em}.hotb.fr svg{fill:none;color:var(--fg);opacity:.7;transition:opacity .15s}.hotb.fr:hover svg{opacity:1}
/* move the frame here: the arrows turn a quarter under the pointer (they will run), accent = uncounted ground on screen, dim = too wide */
.hmv{appearance:none;-webkit-appearance:none;position:relative;display:inline-flex;align-items:center;flex:none;margin:0 .5em 0 0;padding:0;border:0;background:none;color:var(--mut);font:inherit;cursor:pointer;-webkit-tap-highlight-color:transparent;touch-action:manipulation}
.hmv svg{width:1.05em;height:1.05em;fill:none;stroke:currentColor;stroke-width:2.2;stroke-linecap:round;stroke-linejoin:round;transition:transform .3s cubic-bezier(.3,.7,.3,1),color .15s}.hmv::after{content:'';position:absolute;inset:-.5em -.35em}
.hmv:hover{color:var(--fg)}.hmv.mv,.hmv.mv:hover{color:var(--acc)}.hmv.no{opacity:.4}@media(hover:hover){.hmv:not(.no):hover svg{transform:rotate(90deg)}}.hmv:not(.no):active svg{transform:rotate(180deg)}
.hmv:focus-visible{outline:2px solid var(--acc);outline-offset:2px;border-radius:2px}.gt-cp .hmv{margin:0 0 0 .15em;cursor:pointer}@media(prefers-reduced-motion:reduce){.hmv svg{transition:none}}
svg.glyph .hotfr{fill:#fff;opacity:0;pointer-events:none;transition:opacity .4s}/* .on: the selection's weight, neVeilCSS */
@media(prefers-color-scheme:dark){svg.glyph .hotfr{fill:#14161a;stroke:var(--fg);stroke-width:1px;vector-effect:non-scaling-stroke}}@media(prefers-reduced-motion:reduce){svg.glyph .hotfr{transition:none}}.hotb.x{margin-left:.35em}.hotb:hover .hx{color:var(--fg)}
.hotb:hover{color:var(--fg)}.hotn{color:var(--acc);margin-left:.15em}.hotn.s{margin:0 .1em;padding:0 .25em;font-weight:700}.hotn:hover{text-decoration:underline}.hotb:focus-visible,.hotn:focus-visible{outline:2px solid var(--acc);outline-offset:2px;border-radius:2px}.hotb.o{color:var(--fg)}svg.trspark.hsp{cursor:pointer;height:1em;margin:0 .15em 0 0;vertical-align:-.08em;-webkit-tap-highlight-color:transparent}svg.trspark.hsp rect{fill:var(--acc);opacity:.42}svg.trspark.hsp:hover rect{opacity:.6}svg.trspark.hsp rect.hit{fill:transparent;opacity:1;pointer-events:all}svg.trspark.hsp rect.c,svg.trspark.hsp:hover rect.c{opacity:1}svg.trspark.hsp rect.cb,svg.trspark.hsp:hover rect.cb{opacity:.2}.hsm{margin:0 .2em 0 .3em}/* the mountain becomes the strip: it opens from the icon's width, the bars rise from the ground — once per result, never on a re-render */svg.trspark.hsp.in{animation:hspw .42s cubic-bezier(.2,.8,.2,1) both;transform-origin:0 100%}@keyframes hspw{from{transform:scale(.3,.2);opacity:0}}@media(prefers-reduced-motion:reduce){svg.trspark.hsp.in{animation:none}}.hotw{color:var(--mut)}.hotw b{color:var(--fg)}.hots{color:var(--mut);margin:0 .45em}
@media(prefers-reduced-motion:reduce){.hotb svg{transition:none}}
`

// neGlyphHotCoreJS — pure (node: TestGlyphHot).
const neGlyphHotCoreJS = `
var HOT_MIN=5/* px: a hexagon narrower than this on screen is drawn this wide — never wider than it must be */,HOT_PX=9/* px: the finest level whose hexagons are at least this wide is the one drawn */,HOT_OUT=22/* px: with the cell-exact veil on screen and the finest hexagons this wide, the cells themselves are the marks */,HOT_N=500/* marks painted at most (a coarser level takes over) */,HOT_B=3.4/* px: half the foot of a spike */,HOT_H0=4,HOT_H1=84/* px: a spike over one cell · over the fullest place of its level */,HOT_CR=90/* px of crown radius a tree's spike is lifted by at most */,HOT_TN=400/* trees that get a spike each; more in view = the crowns alone say it */;
/* a spike per tree: its height is the tree's, from the filter's floor (lo, m) to 60 m or 10 m above the floor — 14 … 50 px, never the size of a place's */
function hotTH(h,lo){var top=Math.max(60,lo+10),t=(h-lo)/(top-lo);return 14+36*(t<0?0:t>1?1:t)}
/* L = levels (res 7 … finest, each {edge,x,y,n}), ppu = screen px per frame unit → index of the level to draw */
function hotLevel(L,ppu){var b=0,i;for(i=0;i<L.length;i++)if(L[i].edge*2*ppu>=HOT_PX)b=i;return b}
/* pure: which marks of a level stand at this zoom (all of Austria only): the fullest first, and none whose foot is closer than px to a fuller one — a small map keeps air between the spikes, closing in brings the others up. Over the whole level, so a pan never changes who stands. Zooms in steps of an eighth, kept on the level */
function hotThin(lv,ppu,px){var q=Math.round(Math.log(ppu)/Math.LN2*8),T=lv.th||(lv.th={}),on=T[q],G={},i,j,k,a,b,d=px/Math.pow(2,q/8),od;if(on)return on;on=T[q]=new Uint8Array(lv.x.length);od=lv.od||(lv.od=hotRank(lv));for(i=0;i<od.length;i++){j=od[i];var gx=Math.floor(lv.x[j]/d),gy=Math.floor(lv.y[j]/d),hit=false;for(a=-1;a<2&&!hit;a++)for(b=-1;b<2&&!hit;b++){k=G[(gx+a)+','+(gy+b)];if(k)for(var m=0;m<k.length;m++){var dx=lv.x[k[m]]-lv.x[j],dy=lv.y[k[m]]-lv.y[j];if(dx*dx+dy*dy<d*d){hit=true;break}}}if(hit)continue;on[j]=1;k=gx+','+gy;(G[k]||(G[k]=[])).push(j)}return on}
/* pure: the order the marks of a view are labelled in — the fullest first (it carries the figure), then the ones whose place has a published note, by size, then the rest by size */
function hotLbl(ix,n,noted){return ix.slice().sort(function(a,b){return n[b]-n[a]||a-b}).map(function(j,k){return{j:j,k:k,q:k&&!noted(j)?1:0}}).sort(function(a,b){return(a.k?1:0)-(b.k?1:0)||a.q-b.q||a.k-b.k}).map(function(o){return o.j})}
/* a result about trees: every field that speaks of them (the list of fltTrees), the height for the site and the mosaic too */
function hotTreeF(f){return /(^|[^a-z_])(ht|htmax|tn|canopy|hc|hrel|grow|mix|mos|sth)[<>=]/.test(f===undefined?hotF():f)}
/* the marks step away where the map itself shows what they stand for: the crowns one by one (trees at full resolution), or the cell-exact veil with cells wide enough */
function hotOut(L,ppu,exactVeil,crowns){return !!crowns||(!!exactVeil&&L.length>0&&L[L.length-1].edge*2*ppu>=HOT_OUT)}
/* the level the walk and the count speak of: the stands where they are traced, the places of the national sample, else the res-7 places */
function hotWalk(L){var l=L[L.length-1];return l&&(l.stand||l.patch)?l:hotL7(L)}
/* pure: how deep the official names go for a view w degrees of longitude wide (= toponymViewDepth) */
function tnDepth(w){var t=[2.5,1.2,.5,.2,.08,.04,.02,.008],i;for(i=0;i<t.length;i++)if(w>t[i])return i;return 8}
/* pure: the box asked for a view — snapped to a power-of-two grid so a pan asks nothing new */
function tnBox(w,s,e,n){var q=Math.pow(2,Math.ceil(Math.log(Math.max(e-w,1e-6)/2)/Math.LN2)),f=function(v){return(Math.round(v*1e6)/1e6).toString()};return[f(Math.floor(w/q)*q),f(Math.floor(s/q)*q),f(Math.ceil(e/q)*q),f(Math.ceil(n/q)*q)].join(',')}
/* the hexagons of a view: {lv, R (frame units, circumradius), ix[] (indices into the level, in the box grown by one mark)} — a level with more than HOT_N in view hands over to the coarser one */
function hotPlan(L,ppu,x0,y0,x1,y1){if(!L||!L.length)return null;var li=hotLevel(L,ppu),lv,R,ix,i,m;for(;;li--){lv=L[li];R=Math.max(lv.edge,HOT_MIN/2/ppu);m=R*1.2;ix=[];for(i=0;i<lv.x.length;i++)if(lv.x[i]>=x0-m&&lv.x[i]<=x1+m&&lv.y[i]>=y0-m&&lv.y[i]<=y1+m)ix.push(i);if(ix.length<=HOT_N||li===0)break}return{li:li,lv:lv,R:R,ix:ix,big:R>lv.edge*1.001}}
/* the spike: its height says how many cells the place holds — square root, against the fullest place of the LEVEL (not of the view: a pan never rescales them) */
function hotMax(lv){if(lv.mx)return lv.mx;var m=1,i;for(i=0;i<lv.n.length;i++)if(lv.n[i]>m)m=lv.n[i];return lv.mx=m}
function hotH(n,mx,top,lo,pw){lo=lo||HOT_H0;return lo+((top||HOT_H1)-lo)*Math.pow(Math.max(0,n-1)/Math.max(1,mx-1),pw||.7)}
/* pure: the whole country is a small-scale map — a finer pen, sized by the map's own width cw (px): the tallest spike, and the air between two feet. A filter that holds nearly everywhere then reads as a field of hairs over the sheet, not as a wall before it */
/* closing in (z = zoom, 1 = all of Austria) the pen grows back to the size a counted selection has, and the curve flattens: the scale stays the country's fullest place, so a pan never resizes a spike, but a stand of a few hundred cells is no stub beside a valley's own neighbours */
function hotFine(cw,z){var t=Math.max(0,Math.min(1,(cw-360)/1100)),c=Math.max(0,Math.min(1,Math.log(z||1)/Math.log(48))),top=24+38*t;return{lo:7+2*t+7*c,top:top+(HOT_H1-top)*c,air:15+14*t,pw:.7-.35*c}}
/* a needle: the foot grows a little with the height, so the small ones stay hairs */
function hotB(h){return HOT_B*(.4+.6*(h-HOT_H0)/(HOT_H1-HOT_H0))}
/* a spire, not a triangle: flanks drawn in (a quadratic each side) so neighbours stay apart at the foot */
/* decimals a frame coordinate needs so that it lands within a twentieth of a pixel: two were 4 px at the closest zoom — spikes collapsed, the figure sat on its tree */function hotDp(ppu){return Math.max(1,Math.min(6,Math.ceil(Math.log(20*ppu)/Math.LN10)))}
function hotSpike(x,y,b,h,dp){var f=function(v){return v.toFixed(dp||2)};return'M'+f(x-b)+' '+f(y)+'Q'+f(x-b*.18)+' '+f(y-h*.3)+' '+f(x)+' '+f(y-h)+'Q'+f(x+b*.18)+' '+f(y-h*.3)+' '+f(x+b)+' '+f(y)+'Z'}
/* pure: the marks of a sheet as markup, one painter for the stands' spikes and the change's (ne_glyph_chgspike.go). M = [[x, y, px high, colour key], …] back to front; key < 0 = the sheet's accent, else ink(key); id = the sheet's own gradient names; rel = the hillshade is the ground.
   One needle on every ground: a hairline in its colour, open at the foot, the fill thinning towards the ground so the map reads through — a cut-out with a page-coloured rim is a sticker laid on it. The relief adds what its light (north-west) does, nothing else: the lit flank, and the shade the needle casts, a wedge to the south-east thinning out along its length, darkest at the foot and exactly as wide as it there — nothing of the shade shows beside or behind the open foot. Plain fills and gradients, no filter and no blend — a paint costs what the spikes cost.
   The shine: on ground of its own colour (tall trees stand in the darkest cells) a spike was gone. A breath of the page around it, and the flank that faces the light catches it as a hairline — two paths for all spikes, open at the foot like the spike itself */
function hotMarks(M,ppu,dp,rel,ink,id){if(!M.length)return'';var f=function(v){return v.toFixed(dp)},sp={},all='',ss='',rp='',sl='',i,c,o;for(i=0;i<M.length;i++){var x=M[i][0],y=M[i][1],b=hotB(M[i][2])/ppu,h=M[i][2]/ppu,p=hotSpike(x,y,b,h,dp);c=M[i][3];all+=p.slice(0,-1);sp[c]=1;rp+='<path class="sr'+(c<0?' a':'')+'" fill="url(#'+id+'g'+(c<0?'a':c)+')"'+(c<0?'':' style="stroke:'+ink(c)+'"')+' d="'+p.slice(0,-1)+'"/>';if(!rel)continue;
  sl+='M'+f(x-b)+' '+f(y)+'Q'+f(x-b*.18)+' '+f(y-h*.3)+' '+f(x)+' '+f(y-h);var l=h*.38+b*2;ss+='<path d="M'+f(x-b)+' '+f(y)+'Q'+f(x+l*.3)+' '+f(y+l*.07)+' '+f(x+l*.88)+' '+f(y+l*.47)+'Q'+f(x+l*.3)+' '+f(y+l*.24)+' '+f(x+b)+' '+f(y)+'Z"/>'}
 o='<defs><linearGradient id="'+id+'w" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#0a1024" stop-opacity=".55"/><stop offset=".5" stop-color="#0a1024" stop-opacity=".26"/><stop offset="1" stop-color="#0a1024" stop-opacity="0"/></linearGradient>';for(c in sp){var g=c<0?'var(--acc)':ink(c);o+='<linearGradient id="'+id+'g'+(c<0?'a':c)+'" x1="0" y1="0" x2="0" y2="1"><stop offset="0" style="stop-color:'+g+'"/><stop offset=".5" style="stop-color:'+g+';stop-opacity:.92"/><stop offset="1" style="stop-color:'+g+';stop-opacity:.34"/></linearGradient>'}
 return o+'</defs>'+(rel?'<g class="ss" fill="url(#'+id+'w)">'+ss+'</g>':'')+'<path class="sh'+(rel?'':' f')+'" d="'+all+'"/>'+rp+(rel?'<path class="sl" d="'+sl+'"/>':'')}
/* the walk through the places, largest first: indices of level 0 */
/* the places a result is counted and walked in: the res-7 level (the sheet's own hexagons) */
function hotL7(L){var i;for(i=0;i<L.length;i++)if(L[i].res===7)return L[i];return L[L.length-1]}
function hotRank(l0,by){var o=[],i,h=by==='h'&&hotHs(l0)?l0.h:null;for(i=0;i<l0.n.length;i++)o.push(i);o.sort(function(a,b){return(h?h[b]-h[a]:0)||l0.n[b]-l0.n[a]||a-b});return o}
/* the marks carry their tallest tree (a filter with a height term, counted with heights) */
function hotHs(l){return !!(l&&l.h&&l.h.length===l.x.length&&l.h.length)}
/* pure: the marks by their tallest tree, as bars — {lo,st,c[]}: c[k] marks in [lo+k·st, lo+(k+1)·st) m; the step is the finest of .5/1/2/5 m that keeps ≤ 24 bars. null = no heights */
function hotBins(h){var lo=1e9,hi=0,i,n=0;for(i=0;i<h.length;i++)if(h[i]>0){n++;if(h[i]<lo)lo=h[i];if(h[i]>hi)hi=h[i]}if(!n)return null;var S=[.5,1,2,5,10],st,k,c=[];for(k=0;k<S.length;k++){st=S[k];if((Math.floor(hi/st)-Math.floor(lo/st)+1)<=24)break}lo=Math.floor(lo/st)*st;for(i=0;i<=Math.floor(hi/st)-lo/st;i++)c[i]=0;for(i=0;i<h.length;i++)if(h[i]>0)c[Math.floor(h[i]/st)-lo/st]++;return{lo:lo,st:st,c:c,hi:hi}}
function hotBinOf(B,h){return h>0?Math.floor(h/B.st)-B.lo/B.st:-1}
/* pure: the bar a tap at fraction t of the strip means — the nearest one that holds a mark */
function hotBinAt(B,t){var n=B.c.length,k=Math.max(0,Math.min(n-1,Math.floor(t*n))),d;for(d=0;d<n;d++){if(k-d>=0&&B.c[k-d])return k-d;if(k+d<n&&B.c[k+d])return k+d}return -1}
/* pure: the administrative words behind a toponym, from the frame's 'KG · Gemeinde' — close in the KG (and the Gemeinde where there is room and it differs), far out the Gemeinde; nothing the toponym says already */
function hotAdmOf(s,top,close,wide){s=String(s||'');var k=s.indexOf(' \u00b7 '),kg=k>0?s.slice(0,k):s,gm=k>0?s.slice(s.lastIndexOf(' \u00b7 ')+3):s,f=function(v){return String(v||'').toLowerCase().replace(/[^a-z\u00e4\u00f6\u00fc\u00df]/g,'').replace(/(.)\1+/g,'$1')}/* one place spelled two ways (the KG Eberstallzell, the Gemeinde Eberstalzell) is one word */,t=f(top),o=[];if(close&&kg&&f(kg)!==t)o.push(kg);if((!close||wide||!o.length)&&gm&&f(gm)!==t&&(!o.length||f(gm)!==f(o[0])))o.push(gm);return o.join(', ')}
/* pure: centroids by name from [x,y,name] rows → [{n,x,y,w}] heaviest first */
function tnFold(rows){var m={},o=[],k,i,r;for(i=0;i<rows.length;i++){r=rows[i];if(!r[2])continue;k=m[r[2]]||(m[r[2]]={n:r[2],x:0,y:0,w:0});k.x+=r[0];k.y+=r[1];k.w++}for(k in m){m[k].x/=m[k].w;m[k].y/=m[k].w;o.push(m[k])}o.sort(function(a,b){return b.w-a.w||(a.n<b.n?-1:1)});return o}
/* pure: the names of a view — heaviest first, at most max, none over another or over a taken box; fs = font size in frame units */
function tnPick(list,x0,y0,x1,y1,fs,max,taken,ok){var bx=(taken||[]).slice(),o=[],i,q,p,B,hit,tw;for(i=0;i<list.length&&o.length<max;i++){p=list[i];if(p.x<x0||p.x>x1||p.y<y0||p.y>y1)continue;tw=p.n.length*fs*.68+fs;B=[p.x-tw/2,p.y-fs*1.5,p.x+tw/2,p.y+fs*.9];if(B[0]<x0||B[2]>x1)continue;hit=false;for(q=0;q<bx.length;q++)if(B[0]<bx[q][2]&&B[2]>bx[q][0]&&B[1]<bx[q][3]&&B[3]>bx[q][1]){hit=true;break}if(hit||(ok&&!ok(p)))continue;bx.push(B);o.push(p)}return o}
/* pure: does box B meet one of L; what it costs to cover the spikes under it, in line heights squared: one tall spike weighs more than a few small ones */function lbHit(B,L){for(var i=0;i<L.length;i++)if(B[0]<L[i][2]&&B[2]>L[i][0]&&B[1]<L[i][3]&&B[3]>L[i][1])return true;return false}
function lbCov(B,L,fs){var a=0,i;for(i=0;i<L.length;i++)if(lbHit(B,[L[i]])){var h=(L[i][3]-L[i][1])/fs;a+=.3+h*h}return a}
/* the middle of words w wide, kept inside x0..x1 */function hotLx(x,w,x0,x1){return w>=x1-x0?(x0+x1)/2:Math.max(x0+w/2,Math.min(x1-w/2,x))}
/* pure: where the words of a spike stand — one rule for the stands' and the change's: ALWAYS at their own spike, never moved off to an empty corner. x, tip, foot of the spike, tw px wide, one line or two, gap to the mark, V = the view's box, words = boxes nothing may cover, marks = boxes of EVERY spike on the map. In this order: over the tip, a little aside over the tip, then flush beside the needle (right, left; at the tip, half way, at the foot), then further aside over the tip. The first free place wins; must = the headline: with no free place it takes the cheapest, and the spikes under it wait for the zoom. → {x, y, B, a, c} (y = the last line's baseline, a = text-anchor, c > 0: covers spikes) or null */
function lblPut(x,tip,foot,tw,fs,one,gap,V,words,marks,must){var up=fs*(one?1.1:2.3),dn=fs*.3,C=[],i,best=null,bc=1/0,top=function(k){C.push([hotLx(x+k*tw,tw+fs,V[0],V[2]),tip-gap,''])},side=function(y){C.push([x+gap*1.4+tw/2,y,'start'],[x-gap*1.4-tw/2,y,'end'])};
 [0,.1,-.1,.2,-.2].forEach(top);side(tip+up/2-dn/2);if(foot-tip>up){side(tip+up);side((tip+foot+up-dn)/2)}side(foot);[.3,-.3,.4,-.4].forEach(top);
 for(i=0;i<C.length;i++){var lx=C[i][0],y=C[i][1],B=[lx-tw/2,y-up,lx+tw/2,y+dn];if(B[0]<V[0]||B[2]>V[2]&&tw<V[2]-V[0]||B[1]<V[1]+fs*.4||B[3]>V[3]||lbHit(B,words))continue;var c=lbCov(B,marks,fs),r={x:C[i][2]==='start'?B[0]:C[i][2]==='end'?B[2]:lx,y:y,B:B,a:C[i][2],c:c};if(!c)return r;if(must&&c+i*.05<bc){bc=c+i*.05;best=r}}return best}
/* pure: codes = the Gemeinde code of every cell (5 digits: Land, Bezirk, Gemeinde by prefix), nameOf(prefix) → name or '' → [name, level 5|3|1|0] */
function hotAutoOf(codes,nameOf){var lv=[5,3,1],L,i;if(!codes.length)return['',0];for(L=0;L<3;L++){var m={},o=[],k;for(i=0;i<codes.length;i++){k=codes[i].slice(0,lv[L]);if(!m[k]){m[k]=0;o.push(k)}m[k]++}o.sort(function(a,b){return m[b]-m[a]||(a<b?-1:1)});var need=.85*codes.length,a=nameOf(o[0]),b=o.length>1?nameOf(o[1]):'';if(m[o[0]]>=need){if(a)return[a,lv[L]]}else if(o.length>1&&m[o[0]]+m[o[1]]>=need&&a&&b)return[a+' \u2013 '+b,lv[L]]}return['\u00d6sterreich',0]}
`

// neGlyphHotJS — runs inside the glyph IIFE (after the trees-far block).
const neGlyphHotJS = neGlyphHotCoreJS + `
var hot={ap:null,as:'',on:false,nm:false,gl:null,k:'',d:null,ld:'',g:null,pk:'',t:0,i:-1,by:'n',rk:null,pl:null,tr:0,rt:0,key:false,tf:0,ot:0,li:-1};
var HOTF='<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M22 6H2M22 18H2M6 2v20M18 2v20"/></svg>'/* lucide: frame */,HOTM='<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M8 16H3v5"/></svg>'/* lucide: refresh-cw — count again, here */;var HOTI='<svg viewBox="0 0 24 24" aria-hidden="true"><path d="m8 3 4 8 5-5 5 15H2L8 3z"/></svg>'/* lucide: mountain */;
/* a filter WITHOUT a selection has its places too: the unit is then the view as it stood when the spikes were switched on, snapped outward to the filter's bins (0.025°) — a frame that stays put while the walk zooms into it, rides the link as ;spots=w,s,e,n, and is one count however often the link is opened. A selection, when there is one, is the unit as before */
function hotSel(){return typeof ivTok==='function'?ivTok():''}
/* the whole country (;spots=at): a view wider than a count takes needs none — the national sample answers at once, no frame is drawn, and it holds while the view closes in until ↻ counts what is on screen */function hotAt(){return hot.vf==='at'}
/* the unit of the result block without a selection: the frame, or all of Austria ('at') \u2014 while its spikes stand, and far out for any filter in a view wider than a count takes. Not for a filter the sample cannot answer (k>= alone) */function hotUnit(){if(hotFrOn())return hot.vf;if(hotSel()||!proj||!hotF())return'';if(!(hot.on?hotAt():!hi.on&&hotWide()))return'';return typeof fv==='object'&&fv.d&&fv.f===flt.f&&!fv.d.share?'':'at'}
/* the spikes of a filter on trees go with the trees button (treeTap): what it takes off and brings back */function hotOwn(){return!!(typeof hot==='object'&&hot&&hot.on&&hotTreeF())}
function hotKeep(){return{f:hotF(),vf:hot.vf,fn:hot.fn,nm:hot.nm,i:hot.i,by:hot.by,tf:hot.tf}}
function hotBack(m){if(!hotSel()){hot.vf=m.vf;hot.fn=m.fn;hot.k=''}hotSet(true);hot.tf=m.tf;hot.nm=m.nm;if(m.f===hotF()){hot.i=m.i;hot.by=m.by}hot.pk=hot.pk?'x':'';hotSync(true);hotRe()}
function hotTok(){return hotSel()||(hot.vf&&typeof fltActive==='function'&&fltActive()?hot.vf:'')}
function hotFrame(any){if(!proj||(!hi.on&&!any))return'';var p=lonlat(vb.x,vb.y+vb.h),q=lonlat(vb.x+vb.w,vb.y),Q=0.025,r=function(v){return(Math.round(v*1000)/1000).toString()};return'bbox='+[r(Math.floor(p[0]/Q+1e-6)*Q),r(Math.floor(p[1]/Q+1e-6)*Q),r(Math.ceil(q[0]/Q-1e-6)*Q),r(Math.ceil(q[1]/Q-1e-6)*Q)].join(',')}
function hotFrameOK(s){var m=/^bbox=(-?\d+(?:\.\d+)?),(-?\d+(?:\.\d+)?),(-?\d+(?:\.\d+)?),(-?\d+(?:\.\d+)?)$/.exec(s||'');return!!m&&+m[1]<+m[3]&&+m[2]<+m[4]&&+m[1]>=9&&+m[3]<=17.5&&+m[2]>=46&&+m[4]<=49.5}
/* the count behind the places: the result block's own with a selection, the frame's otherwise (the same ask, the same cache, its own slot) */
function hotWhole(){if(hotSel())return typeof ivWhole==='function'?ivWhole():null;var f=hotF();var u=hotUnit();if(!u||!f||typeof ivAsk!=='function')return null;return ivAsk(u+'|||'+f,hot.S||(hot.S={t:0,a:null,ask:'',last:null}))||null}
/* the switch in the in-view legend's filter line (no selection): the same line of controls as the result block's */
/* the unit is a frame: its sign leads the line (a tap shows all of it), and once the view has left it the line offers to count this view instead; the × leaves it */function hotFrB(s){if(s&&hot.on&&hotAt()&&!hotSel())return(hotWide()?'':hotMvB('hotb'))+s;return s&&hot.on&&hot.vf&&!hotSel()?'<button type="button" class="hotb fr" data-hot="f" aria-label="show the whole frame" title="counted inside the frame (the lit window on the map) \u2014 tap to see all of it">'+HOTF+'</button>'+hotMvB('hotb')+s:s}
/* the frame's name: whoever made the frame may call it something (as an upload is renamed in its card's title) — tap the name or the pencil, Enter or leaving the field saves, Esc cancels, an empty field gives the size back. Nothing is stored: the name travels in the link (;fn=) beside ;spots=w,s,e,n and goes when the frame moves or is left */
function hotFnClean(v){return String(v||'').replace(/[;\u0000-\u001f<>]/g,' ').replace(/\s+/g,' ').trim().slice(0,64)}
/* a frame names itself until the reader does: close in by the place the spikes would name there (toponym or KG, then its Gemeinde), wider by what it covers — one or two Gemeinden, else Bezirke, else L\u00e4nder holding 85 % of its res-7 cells. Never in the link: it is worked out again from the frame */
var HOT_AN_W=170/* frame units (~12 km): a frame narrower than this is a place, not an area */;
function hotAuto(){if(!hot.vf)return'';var A=hot.an;if(!A||A.vf!==hot.vf)A=hot.an={vf:hot.vf,adm:null,top:'',n:''};var b=hotBox();if(!b||!cells.length)return A.n;
 if(!A.adm){if(typeof ix==='undefined'||!ix||typeof adm==='undefined'||!adm){if(!A.w){A.w=1;var re=function(){A.w=0;if(hot.an===A&&hotFrOn()){hotAuto();if(typeof tagSync==='function')tagSync();if(!hotEdOn())hotRe()}};Promise.all([ixGet(),admGet()]).then(function(){if(ix&&adm)re()})}}
  else{var cs=[],i,c,e;for(i=0;i<cells.length;i++){c=cells[i];if(c[0]<b[0]||c[0]>b[2]||c[1]<b[1]||c[1]>b[3])continue;e=ixBy[codeOf(c)];if(e&&e[8])cs.push(String(e[8]))}A.adm=hotAutoOf(cs,function(k){var u=admBy[k];return u?String(u.n).replace(/\s*\((Stadt|Land)\)$/,''):''})}}
 var small=Math.min(b[2]-b[0],b[3]-b[1])<=HOT_AN_W;if(small&&!A.top&&typeof tnTop==='function'){var t=hotName((b[0]+b[2])/2,(b[1]+b[3])/2,Math.max(HOT_RR,Math.min(b[2]-b[0],b[3]-b[1])/2));if(t)A.top=t}
 var g=A.adm?A.adm[0]:'',f=function(v){return String(v||'').toLowerCase().replace(/[^a-z\u00e4\u00f6\u00fc\u00df]/g,'')};A.n=small&&A.top?(A.adm&&A.adm[1]===5&&g.indexOf(' \u2013 ')<0&&f(g)!==f(A.top)?A.top+', '+g:A.top):g;return A.n}
function hotNm(){return hot.fn||hotAuto()||'frame'}
function hotFnHTML(nm){return'<span class="rn hfn" data-hfn="1" role="button" tabindex="0" title="'+(hot.fn?esc(hot.fn)+' \u00b7 '+hotFrKm()+' \u00b7 ':'')+'rename the frame">'+esc(nm)+'</span><button type="button" class="hfe" data-hfn="1" aria-label="rename the frame" title="rename the frame">'+UP_PEN+'</button>'}
function hotEdOn(){if(hot.ed&&!hot.ed.isConnected)hot.ed=null;return!!hot.ed}
function hotFnSet(v){v=hotFnClean(v);if(v===hotFrKm()||v===hotAuto())v='';if(v===(hot.fn||''))return false;hot.fn=v;dbgLog('frame name '+(v?'set':'cleared'));setHash();if(typeof tagSync==='function')tagSync();return true}
function hotEdit(el){if(hotEdOn()||!hotFrOn())return;var hd=el.closest('.sh'),b=hd&&hd.querySelector('.hfn');if(!b)return;var vf=hot.vf,i=document.createElement('input'),pen=hd.querySelector('.hfe'),done=false;
 i.className='hfi';i.type='text';i.value=hot.fn||'';i.placeholder=hotAuto()||hotFrKm();i.maxLength=64;i.size=Math.max(8,Math.min(28,i.value.length+2));i.enterKeyHint='done';i.autocomplete='off';i.spellcheck=false;i.setAttribute('autocapitalize','off');i.setAttribute('autocorrect','off');i.setAttribute('aria-label','name of the frame \u00b7 Enter saves, Esc cancels');
 var fin=function(save){if(done)return;done=true;hot.ed=null;var ok=save&&hot.vf===vf&&hotFnSet(i.value);hotRe();if(typeof iv!=='undefined'&&iv.on&&!picked)ivShow();if(ok)showHint(hot.fn?'frame named \u00b7 the link carries the name':'name removed',1800)};
 i.addEventListener('input',function(){i.size=Math.max(8,Math.min(28,i.value.length+2))});
 i.addEventListener('keydown',function(e){e.stopPropagation();if(e.key==='Enter'){e.preventDefault();fin(true)}else if(e.key==='Escape'){e.preventDefault();fin(false)}});
 ['keyup','keypress','click','dblclick','pointerdown','mousedown','touchstart','wheel'].forEach(function(t){i.addEventListener(t,function(e){e.stopPropagation()},{passive:true})});
 i.addEventListener('blur',function(){fin(true)});b.replaceWith(i);if(pen)pen.hidden=true;hot.ed=i;i.focus({preventScroll:true});i.select()}
document.addEventListener('click',function(e){var b=e.target.closest&&e.target.closest('[data-hfn]');if(!b||tip.classList.contains('min')/* a folded card's title unfolds it */)return;e.preventDefault();e.stopPropagation();hotEdit(b)},true);
document.addEventListener('keydown',function(e){var b=e.target.closest&&e.target.closest('.hfn');if(b&&(e.key==='Enter'||e.key===' '||e.key==='F2')){e.preventDefault();e.stopPropagation();hotEdit(b)}},true);
/* the in-view part of a card folds — every card the same: tap its first heading. The fold is a class on the card, so every redraw keeps it; the reader's own choice sticks (neg-ivc), a link carries it (;fold) */
var IVC='neg-ivc';try{if(localStorage.getItem(IVC))tip.classList.add('ivc')}catch(e){}
function ivcH(t){var h=t&&t.closest?t.closest('.ivc-h'):null;return h&&tip.contains(h)?h:null}
function ivcOn(){return tip.classList.contains('ivc')}
function ivcDeco(){var h=tip.querySelector('.lg12>.sh:not(.rs)');/* the first heading that is not a title: 'in view · …' on every card */if(!h||h.classList.contains('sg'))return;var o=tip.querySelector('.ivc-h');if(o&&o!==h){o.classList.remove('ivc-h');var ob=o.querySelector('.ivc-b');if(ob)ob.remove()}var on=!ivcOn(),v=on?'true':'false',b=h.querySelector('.ivc-b');if(b&&b.getAttribute('aria-expanded')===v)return;if(!b){h.classList.add('ivc-h');b=document.createElement('button');b.type='button';b.className='ivc-b';b.innerHTML='<svg viewBox="0 0 24 24" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg>';h.appendChild(b)}b.setAttribute('aria-expanded',v);b.setAttribute('aria-label',on?'fold what is in view':'unfold what is in view');b.title=on?'fold':'unfold'}
function ivcSet(open,save){if(open===!ivcOn())return;if(save&&typeof ivHold==='function')ivHold();tip.classList.toggle('ivc',!open);if(save)try{localStorage.setItem(IVC,open?'':'1')}catch(e){}ivcDeco();if(typeof hiLegend==='function')hiLegend();if(picked&&typeof floating==='function'&&floating())place(picked);var b=tip.querySelector('.ivc-b');if(b&&ivcSet.kb)b.focus({preventScroll:true});ivcSet.kb=0}
/* the folded line's summary, put into the card's head after every redraw: what the selection is (its sub line) and the result's count */
function mnDeco(){var hd=tip.querySelector('.hd')||tip.querySelector('.lg12>.fh');if(!hd)return;var sb=hd.nextElementSibling,nm=((hd.querySelector('b,.hfn')||{}).textContent||'').trim(),sub=sb&&sb.classList.contains('sub')?sb.textContent.split(' \u00b7 ').filter(function(p){return p.trim()!==nm/* 'Gemeinde · Dornbirn · 3 KGs' under the title Dornbirn: the name once */}).join(' \u00b7 '):'',em=tip.querySelector('.rsb>.sh.rs>em'),c=em?em.textContent.replace(/\s*cells$/,'').trim():'',k=sub+'|'+c,x=hd.querySelector('.mnx');if(x&&x.getAttribute('data-k')===k)return;if(!x){x=document.createElement('span');x.className='mnx';hd.appendChild(x)}x.setAttribute('data-k',k);x.innerHTML=(sub?'<span class="ms">'+esc(sub)+'</span>':'')+(c&&c!=='\u2026'?'<span class="mc" title="cells that pass the filter, of all the selection\u2019s">'+FLTI+esc(c)+'</span>':'')}
if(window.MutationObserver)new MutationObserver(function(){ivcDeco();mnDeco()}).observe(tip,{childList:true,subtree:true,characterData:true});
tip.addEventListener('click',function(e){var h=ivcH(e.target);if(!h||tip.classList.contains('min')||e.target.closest('button:not(.ivc-b),a,input,[role=button]'))return;e.stopPropagation();ivcSet.kb=e.detail===0;ivcSet(ivcOn(),true);dbgLog('in view: '+(ivcOn()?'fold':'unfold'));setHash()});
function hotVRow(){if(hotSel()/* far out too (the in-view card): the switch makes the view the frame, a view wider than a count takes is all of Austria (hotAt) */||!proj||typeof fltActive!=='function'||!fltActive())return'';var s=hotInl(hot.on&&!hotAt()?hotWhole()||{cells_n:1}:{cells_n:1});s=hotFrB(s);return s?'<div class="nt mut flt hw hwv" translate="no">'+s+'</div>':''}
/* a filter with no sheet of its own far out (slope, roads, use …) has no in-view card there: the readout line of the filter carries the same switch *//* the line stands in one place: in the open in-view card, else here \u2014 so the switch is on screen whatever sheet is drawn */function hotInCard(){var e=tip.classList.contains('on')?inner.querySelector('.lg12 .hw'):null;return!!(e&&e.getClientRects().length)}
if(window.MutationObserver)(function(){var q=0,o=new MutationObserver(function(){if(q||hi.on||typeof hot!=='object'||!hot||!flt.f)return;q=requestAnimationFrame(function(){q=0;if(!hi.on&&fltActive()&&hotInCard()!==hot.ic)fltReadout()})});o.observe(tip,{attributes:true,attributeFilter:['class']});o.observe(inner,{childList:true,subtree:true})})();
function hotRd(){hot.ic=hotInCard();return hi.on||hotSel()||hotFrOn()||hot.ic?'':hotVRow().replace(/^<div class="nt mut flt /,' <span class="').replace(/<\/div>$/,'</span>')}
function hotBox(){var m=hot.vf&&!hotAt()?hot.vf.slice(5).split(',').map(Number):null;return m&&proj?[px(m[0]),py(m[3]),px(m[2]),py(m[1])]:null}
function hotMoved(){var f=hotFrame(true);return!!f&&f!==hot.vf}
/* frame and view: 2 = one · 0 = the view lies inside the frame (the walk) · 1 = uncounted ground is on screen. hotWide: the view is more than a count takes (bins, the country's box) — the frame cannot come here */
function hotFSt(){if(hotAt())return 0;if(!hotMoved())return 2;var m=hot.vf.slice(5).split(',').map(Number),p=lonlat(vb.x,vb.y+vb.h),q=lonlat(vb.x+vb.w,vb.y),e=1e-4;return p[0]>=m[0]-e&&p[1]>=m[1]-e&&q[0]<=m[2]+e&&q[1]<=m[3]+e?0:1}
var HOT_BINS=2600/* = the cell-exact pass's bound (ne_area_job.go) */;function hotWide(){var f=hotFrame(true);if(!hotFrameOK(f))return true;var m=f.slice(5).split(',').map(Number);return(m[2]-m[0])/0.025*(m[3]-m[1])/0.025>HOT_BINS}
/* "move the frame here": one button, in the count's line and in the frame's tag of the find box (the tag is there at every zoom). Gone while frame and view are one; accent when uncounted ground is on screen; dim when the view is too wide to count — the tap then says so */
function hotMvB(c){var st=hotFSt();if(st===2)return'';var w=hotWide();if(hotAt()||(w&&!hi.on))return'<button type="button" class="'+c+' hmv" data-hot="a" aria-label="'+(w?'show all of Austria':'count what is on screen')+'" title="'+(w?'show all of Austria \u2014 the national 1-in-49 sample':'count what is on screen now, cell by cell')+'">'+HOTM+'</button>';return'<button type="button" class="'+c+' hmv'+(st===1&&!w?' mv':'')+(w?' no':'')+'" data-hot="a" aria-label="move the frame here" title="'+(w?'this view is too wide to count \u2014 zoom in, then move the frame here':'move the frame here \u2014 count what is on screen now')+'">'+HOTM+'</button>'}
function hotFQ(){return hotFSt()+(hotWide()?'w':'')}
/* the frame on the map: what lies outside is whitened like the surroundings of a named area (a rounded window), and the frame is a tag in the find box (tagList) — its × leaves it */
function hotFrOn(){return!!(hot.on&&!hotSel()&&hot.vf&&!hotAt()&&hotF())}
function hotFrKm(){var m=hot.vf.slice(5).split(',').map(Number),la=(m[1]+m[3])/2,w=(m[2]-m[0])*111.32*Math.cos(la*Math.PI/180),h=(m[3]-m[1])*110.57,f=function(v){return v<10?(Math.round(v*10)/10).toString():Math.round(v).toString()};return f(w)+'\u202f\u00d7\u202f'+f(h)+'\u202fkm'}
/* all of the frame, whatever the window's shape, with a little air — but never past full resolution, where the count's line lives */
function hotFit(){var fb=hotBox();if(!fb)return;var fw=Math.max(fb[2]-fb[0],(fb[3]-fb[1])*vb.w/vb.h)*1.04;if(hi.on)fw=Math.min(fw,W/HI_MIN*.995);zoomTo((fb[0]+fb[2]-fw)/2,(fb[1]+fb[3]-fw*vb.h/vb.w)/2,fw,600)}
function hotLeave(){hot.on=false;hot.vf='';hot.fn='';hot.k='';hotSync(true);hotRe();setHash()}
function hotFr(){var b=hotFrOn()?hotBox():null;if(!b){if(hot.fr&&hot.frk){hot.frk='';hot.fr.classList.remove('on');if(typeof tagSync==='function')tagSync()}return}if(!hot.fr){hot.fr=document.createElementNS('http://www.w3.org/2000/svg','path');hot.fr.setAttribute('class','hotfr');hot.fr.setAttribute('fill-rule','evenodd')}if(hot.fr.parentNode!==svg||svg.lastChild!==hot.fr)svg.appendChild(hot.fr);if(hot.frk!==hot.vf){hot.frk=hot.vf;var w=b[2]-b[0],h=b[3]-b[1],r=Math.min(w,h)*0.014,R=function(v){return Math.round(v*100)/100};hot.fr.setAttribute('d','M'+(-W)+' '+(-H)+'h'+3*W+'v'+3*H+'h'+(-3*W)+'zM'+R(b[0]+r)+' '+R(b[1])+'h'+R(w-2*r)+'a'+R(r)+' '+R(r)+' 0 0 1 '+R(r)+' '+R(r)+'v'+R(h-2*r)+'a'+R(r)+' '+R(r)+' 0 0 1 '+R(-r)+' '+R(r)+'h'+R(-(w-2*r))+'a'+R(r)+' '+R(r)+' 0 0 1 '+R(-r)+' '+R(-r)+'v'+R(-(h-2*r))+'a'+R(r)+' '+R(r)+' 0 0 1 '+R(r)+' '+R(-r)+'z');void hot.fr.getBoundingClientRect();hot.fr.classList.add('on');if(typeof tagSync==='function')tagSync()}}
function hotHashTok(){return hotAt()&&!hotSel()?'spots=at':hot.vf&&!hotSel()?'spots='+hot.vf.slice(5):'spots'}function hotF(){return typeof ivFlt==='function'?ivFlt():''}
function hotAct(){return hot.on}
/* the sheet over the crowns is sized by hand: a map of another size (window, full screen) sizes it again */(function(){var t=0,f=function(){clearTimeout(t);t=setTimeout(function(){if(hot.on&&hot.ov)hotSync(true)},140)};if(window.ResizeObserver)new ResizeObserver(f).observe(svg);else addEventListener('resize',f)})();
/* apDraw's list of the trees that pass (x,y,h …; null = no crowns on screen) */
function hotTrees(a){var s='',i,q=0;if(a){for(i=0;i<a.length;i+=4)q+=a[i]+a[i+1];s=a.length+':'+q.toFixed(1)}if(s===hot.as&&!a===!hot.ap)return;hot.ap=a;hot.as=s;if(hot.on)hotSync()}
function hotClear(){clearTimeout(hot.ot);if(hot.g&&hot.pk){hot.g.innerHTML='';if(hot.gl)hot.gl.innerHTML='';hot.pk=''}if(hot.g){hot.g.classList.remove('out');if(hot.gl)hot.gl.classList.remove('out')}hot.pl=null;hot.bx=null;hot.sn=null;hot.mk=null;hot.hb=null;hot.lm=null;hot.L=null;hot.li=-1}
/* the marks give way (crowns, cells): they fade, then go — and the names of the view may take their room */
function hotFade(){if(hot.pk==='out')return;if(!hot.g||!hot.pk){hotClear();hot.pk='out';return}hot.pk='out';hot.pl=null;hot.bx=null;hot.sn=null;hot.mk=null;hot.hb=null;hot.lm=null;hot.L=null;hot.g.classList.add('out');if(hot.gl)hot.gl.classList.add('out');clearTimeout(hot.ot);hot.ot=setTimeout(function(){if(hot.pk==='out'){hot.g.innerHTML='';if(hot.gl)hot.gl.innerHTML=''}},340);if(tn.on)tnSync(true)}
/* the marks and their words stand OVER the crowns: the crown canvas lies above the map's SVG, so they live in a sheet of their own above it (same viewBox — setVB keeps it; no pointer events, a tap is hotTap's) */function hotPlace(){var NS='http://www.w3.org/2000/svg',r=svgRect();if(!hot.ov){hot.ov=document.createElementNS(NS,'svg');hot.ov.setAttribute('class','glyph-hov');hot.ov.setAttribute('aria-hidden','true');hot.g=document.createElementNS(NS,'g');hot.g.setAttribute('class','hot');hot.gl=document.createElementNS(NS,'g');hot.gl.setAttribute('class','hotl');hot.ov.appendChild(hot.g);hot.ov.appendChild(hot.gl)}if(hot.ov.parentNode!==svg.parentNode){var cv=svg.parentNode.querySelector('canvas.glyph-ap');svg.parentNode.insertBefore(hot.ov,(cv||svg).nextSibling)}var st=hot.ov.style,gk=svg.offsetLeft+'|'+svg.offsetTop+'|'+r.width+'|'+r.height;if(hot.ogk!==gk){hot.ogk=gk;st.left=svg.offsetLeft+'px';st.top=svg.offsetTop+'px';st.width=r.width+'px';st.height=r.height+'px'}hot.ov.setAttribute('viewBox',vb.x+' '+vb.y+' '+vb.w+' '+vb.h);}
/* the result block: the switch, what it shows, the walk */
/* the switch sits where its subject is: in the trees line when the filter is about trees, else a line of its own. '' = nothing to show */
function hotInl(Wh){if(!Wh||!Wh.cells_n||!proj)return'';if(hot.on&&hot.k!==hotTok()+'|'+hotF())setTimeout(function(){hotSync(true)},0);var d=hot.on&&hot.d&&hot.k===hotTok()+'|'+hotF()?hot.d:null,wl=d&&d.levels&&d.levels.length?hotWalk(d.levels):null,n=wl?wl.x.length:0,un=wl&&wl.stand?'stand':'place',sp='<span class="hots">\u00b7</span>',X='<button type="button" class="hotb x" data-hot="t" aria-label="hide the spikes" title="take the spikes off the map"><i class="hx" aria-hidden="true">\u00d7</i></button>'/* off is an × right after what is on, like every chip of the page */,s='<button type="button" class="hotb" data-hot="t" aria-pressed="'+(hot.on?'true':'false')+'" aria-label="'+(hot.on?'hide the places of these cells':'show where these cells are')+'" title="'+(hot.on?'spikes on \u2014 the \u00d7 takes them off':'where these cells are \u2014 a spike per stand of them, at every zoom')+'">'+HOTI+(hot.on?'':'<u>show on map</u>')+'</button>';
 /* heights at hand: the sign of the line IS the picture of its stands — the mountain gives way to the strip (bars = stands by their tallest tree, lit = where the walk is, a tap on a bar goes there); off stays the × */var HS=hotAct()&&!hot.key&&n>1&&hotHs(wl),B=HS?hotBins(wl.h):null,cur=B&&hot.i>=0?hotRk(wl)[hot.i]:-1;if(B){s=hotSpark(B,cur>=0?hotBinOf(B,wl.h[cur]):-1,un,hot.sa!==hot.k)+(cur>=0&&wl.h[cur]>0?'<span class="hotw hsm" title="the tallest tree of this '+un+' \u2014 its bar is lit"><b>'+hotM(wl.h[cur])+'\u202fm</b></span>':'');hot.sa=hot.k}else if(!hot.on)hot.sa='';
 if(hotAct()){if(hot.key)s+=' <span class="hotw">with a key</span>'+X;else if(!d)s+=' <span class="hotw">'+ldots()+'</span>'+X;else if(!n)s+=X;else if(n){var ap=d.exact?'':'\u2248\u202f';
  /* the walk says what it walks: “stand 2 of 674”, a step either way; before the first step the count and the way in */
  var byH=HS&&hot.by==='h';
  if(hot.i<0||n<2)s+=' <span class="hotw" title="'+(wl.stand?'a stand = matching cells that touch':wl.patch?'a place = hexagons of ~10 ha that touch, each with a match in the national 1-in-49 sample \u2014 small ones are missed':'places = hexagons of ~5 km\u00b2 that hold a match')+'"><b>'+ap+fmt(n)+'</b> '+un+(n===1?'':'s')+'</span>'+X+(n>1?sp+'<button type="button" class="hotn" data-hot="n" title="go to the largest '+un+' \u2014 the one with the most matching cells \u2014 then step through them by size">largest\u202f\u203a</button>'+(HS?sp+'<button type="button" class="hotn" data-hot="h" title="go to the '+un+' with the tallest tree \u2014 then step through them by height">tallest\u202f\u203a</button>':''):'');
  else s+=' <button type="button" class="hotn s" data-hot="p" aria-label="previous '+un+'" title="the next '+(byH?'taller ':'larger ')+un+'">\u2039</button><span class="hotw" title="'+(byH?'by their tallest tree, tallest first':'by size \u2014 matching cells \u2014 largest first')+'">'+un+' <b>'+fmt(hot.i+1)+'</b>\u2009/\u2009'+ap+fmt(n)+'</span><button type="button" class="hotn s" data-hot="n" aria-label="next '+un+'" title="the next '+(byH?'lower ':'smaller ')+un+'">\u203a</button>'+(HS?'<button type="button" class="hotb o" data-hot="o" title="'+(byH?'walking the '+un+'s by their tallest tree \u2014 tap: largest first (most matching cells)':'walking the '+un+'s by size: number 1 holds the most matching cells, not the tallest tree \u2014 tap: tallest first')+'"><u>'+(byH?'by height':'by size')+'</u></button>':'<span class="hotw" title="number 1 holds the most matching cells">by size</span>')+X;
}
  /* the marks' own words (the figure of the tallest, the names of the few that matter) come with the marks; on = the word with its ×, off = the word as a link */if(d&&!hot.key)s+=sp+'<button type="button" class="hotb l" data-hot="l" aria-pressed="'+(hot.nm?'true':'false')+'" title="'+(hot.nm?'take the labels off the spikes':'label the spikes: the largest in view, by the name of the place')+'">'+(hot.nm?'labels<i class="hx" aria-hidden="true">\u00d7</i>':'<u>labels</u>')+'</button>';}
 return s}
function hotRow(Wh){var s=hotFrB(hotInl(Wh));if(!s)return'';return'<div class="rw hw"><span class="lb">where</span><span class="vl">'+s+'</span></div>'}
function hotSet(on,quiet){on=!!on;hot.mem=null;if(on===hot.on)return;hot.on=on;hot.nm=on;hot.lk=on&&quiet?Date.now():0;hot.i=-1;hot.pk=hot.pk?'x':'';dbgLog('places '+(on?'on':'off'));/* a result about trees stands on the tree sheet: the floor comes with the marks, and goes with them if they brought it */if(!quiet&&typeof setTree==='function'){if(on&&hotTreeF()&&!hi.tree){setTree(true);hot.tf=hi.tree?1:0}else if(!on&&hot.tf){hot.tf=0;if(hi.tree)setTree(false)}}hotSync(true);if(!quiet){setHash();hotRe()}}
function hotRe(){if(!hi.on&&typeof fltReadout==='function')fltReadout();if(typeof hiLegend==='function')hiLegend();if(picked&&pk&&typeof recard==='function')recard(true)}
/* a link that says ;spots and a place is read before the view gets there: all of Austria is taken only when the view has stayed that wide; the reader's own tap means what is on screen */function hotWait(){if(!hot.lk)return false;var w=hot.lk+900-Date.now();if(w<=0){hot.lk=0;return false}clearTimeout(hot.wt);hot.wt=setTimeout(function(){if(hot.on&&!hot.vf){hotSync(true);hotRe()}},w+20);return true}
function hotSync(now){clearTimeout(hot.t);treeBtn();if(!hot.on||hotSel())hot.vf='';else if(!hot.vf&&hotF()&&proj&&(hi.on||!hotWide()||!hotWait())){hot.vf=!hi.on&&hotWide()?'at':hotFrame(true);hot.fn='';if(hot.vf)setTimeout(setHash,0)}hotFr();if(hot.on&&hot.vf&&!hotSel()&&hotFQ()!==hot.fs){clearTimeout(hot.mt);hot.mt=setTimeout(function(){var q=hot.fs;hot.fs=hot.on&&hot.vf?hotFQ():'';if(typeof tagSync==='function')tagSync();if(hi.on||hotAt())hotRe();/* said once per frame, where no pointer hovers: what the two signs do */if(q!==undefined&&hot.fs.charAt(0)==='1'&&hot.hk!==hot.vf){hot.hk=hot.vf;showHint('\u21bb moves the frame here \u00b7 \u00d7 removes it',3200)}},250)}var k=hotAct()?hotTok()+'|'+hotF():'';if(!k||k==='|'||!hotTok()||!hotF()){hot.k='';hot.d=null;hot.key=false;clearTimeout(hot.rt);hotClear();return}if(hot.k!==k){hot.k=k;hot.d=null;hot.i=-1;hot.rk=null;hot.by='n';hot.tr=0;hot.key=false;clearTimeout(hot.rt);hotClear();hotAsk()}/* while the view moves the marks keep their size on screen: a paint every 90 ms, not one at the end */var dt=Date.now()-(hot.pt||0);hot.t=setTimeout(hotPaint,now?0:dt>90?16:90-dt)}
function hotAsk(){var k=hot.k;if(!k||hot.ld===k||document.hidden)return;hot.ld=k;var tok=hotTok(),f=hotF();
 fetch('/api/v1/ne/glyph/spots?l=5&u='+encodeURIComponent(tok)+'&f='+encodeURIComponent(f),{credentials:'omit'}).then(function(r){if(!r.ok)throw r.status;return r.json()}).then(function(d){if(hot.ld===k)hot.ld='';if(hot.k!==k)return;var again=0;
  if(d.exact==='key'){hot.key=true;hotRe();return}
  if(d.pending){/* no list yet: the count that makes it is the result block's own ask */hotWhole();again=hot.tr++<60?3000:0}
  else{var was=hot.d;hot.d=d;hot.rk=null;if(!d.exact&&!d.national/* the sample is the answer: nothing finer is on its way */)again=hot.tr++<60?(hotWhole()&&hotWhole()._pe?8000:30000):0;hot.pk='';hotPaint();if(!was||was.exact!==d.exact)hotRe()}
  if(again){clearTimeout(hot.rt);hot.rt=setTimeout(function(){if(hotAct()&&hot.k===k)hotAsk()},again)}}).catch(function(e){if(hot.ld===k)hot.ld='';dbgLog('places: '+e);if(hot.k===k&&hot.tr++<8){clearTimeout(hot.rt);hot.rt=setTimeout(function(){if(hotAct()&&hot.k===k)hotAsk()},5000)}})}
/* the ink of a mark: over the height mosaic it has no hue of its own (accent = orange = 'neighbours alike' there): the page's text colour in a rim of the page, as the crowns are; its height says how many, the ground says how mixed */function hotInk(c){return c>=TH_N?HM_SPK[thDk()?1:0][c-TH_N]:TH_LUT[c]}
function hotCol(x,y){if(!hi.tree)return -1;/* the height colours are the sheet's: without it a mark wears the accent */if(typeof hmOn==='function'&&hmOn())return hmSpk(x,y);/* heights in colour: the mark is its hexagon of the sheet — the height it is drawn in (p90, not its one tallest tree, which is the same dark step everywhere), in three steps of the ramp: many marks side by side stay one family, and none is as pale as the lowest */if(!thOn()||typeof tro!=='object'||!tro.d||!tro.d.p90_m||!cells.length)return -1;var j=near(x,y);return j>=0&&tro.d.p90_m[j]>0?Math.max(6,(thIdx(tro.d.p90_m[j])>>2)*4+2):10}
var HOT_NEAR=40/* frame units of view width under which a mark is named by the nearest toponym of any class */,HOT_RR=14/* and the least reach of that search, frame units (~1 km) */;
function hotAdm(x,y,top,wide){if(!cells.length||typeof kgs==='undefined'||!kgs)return'';var j=near(x,y),c=j>=0?cells[j]:null;return c&&typeof c[8]==='number'?hotAdmOf(kgs[c[8]],top,vb.w<HOT_NEAR*4,wide):''}
/* the Gemeinde the res-7 frame names at a position ('' = unknown) */function hotGm(x,y){if(!cells.length||typeof kgs==='undefined'||!kgs)return'';var j=near(x,y),c=j>=0?cells[j]:null,s=c&&typeof c[8]==='number'?String(kgs[c[8]]||''):'',k=s.lastIndexOf(' \u00b7 ');return k>0?s.slice(k+3):s/* a KG called like its Gemeinde is one word */}
/* the place's name: the KG the res-7 frame names there *//* the names the national answer brings for its fullest marks (null = this level brings none): the page's own list holds only the big towns of a view that wide */function hotLvNm(lv){if(lv.nm!==undefined)return lv.nm;var m=null,i,r;if(lv.names){m={};for(i=0;i<lv.names.length;i++){r=lv.names[i];m[r[0]]=tnRow(r.slice(1))}}return lv.nm=m}
function hotNmOf(p){hotName.t=!!(p&&p.row);hotName.p=hotName.t?p:null;return p?p.t:''}
function hotName(x,y,rr){/* what people know the place by: the nearest settlement of the view's official names (anything else named counts at twice its distance), within rr; else the KG */var T=tnTop(),b=null,bd=rr*rr,i,p,d,bz=vb.w<HOT_NEAR?1:4/* close in the nearest name of any kind is the place: the Ried, the summit */;hotName.t=false;hotName.p=null;var g0=hotGm(x,y);if(T)for(i=0;i<T.length;i++){p=T[i];if(p.c==='w')continue;d=((p.x-x)*(p.x-x)+(p.y-y)*(p.y-y))*(p.c==='s'?1:bz);if(d<bd){/* a name from the next Gemeinde is not this place's: B\u00e4rnbach is no part of Kainach */if(g0){if(p.g===undefined)p.g=hotGm(p.x,p.y);if(p.g&&p.g!==g0)continue}bd=d;b=p}}if(b){hotName.t=true/* a toponym: set in italic */;hotName.p=b/* … and a target of its own: hotNmT */;return b.t}if(!cells.length||typeof kgs==='undefined'||!kgs)return'';var j=near(x,y),c=j>=0?cells[j]:null,nm=c&&typeof c[8]==='number'?String(kgs[c[8]]||''):'',k=nm.indexOf(' \u00b7 ');return k>0?nm.slice(0,k):nm}
/* a label that is an official name is one on the names layer too: the accent dot of a note, and a target {i: which text of the sheet, p: the toponym} for nbLabels (ne_glyph_place.go) */function hotNd(p){return nbDot(p)?'<tspan class="nd"> \u2022</tspan>':''}
/* pure: the middle of a label w wide over a mark at x, moved in from the edge so that no word is cut (it still stands over its mark) */
function hotNmT(L,p,i){if(p&&p.row)L.push({i:i,p:p})}
/* the corner of the map its status chip takes, as a box of the frame: no words under it */function lblKeep(ppu,L){var e=svg.parentNode&&svg.parentNode.querySelector('.glyph-trn'),o=L.slice(),nl=nbLnBox(ppu);if(nl)o.push(nl);if(!e)return o;if(!hot.ro&&window.ResizeObserver){/* the chip grows when its figures land: the words step aside then */hot.ro=new ResizeObserver(function(){if(hot.on&&hot.nm)hotSync();if(cs.on&&cs.nm)csPaint()});hot.ro.observe(e)}var r=e.getBoundingClientRect(),s=svg.getBoundingClientRect();if(r.width&&r.height)o.push([vb.x+(r.left-s.left)/ppu,vb.y+(r.top-s.top)/ppu,vb.x+(r.right-s.left)/ppu,vb.y+(r.bottom-s.top)/ppu]);return o}
function lblChip(){var e=svg.parentNode&&svg.parentNode.querySelector('.glyph-trn');return(nbLn1()?nbKey(nb.at):'')+(e?e.offsetWidth+'x'+e.offsetHeight:'')}
/* a spike under a headline — its own layer's or the other's — is not drawn: words and needles never cross; the zoom brings it back */function lbUnder(x,y,h,ppu){var B=[[x-3/ppu,y-h,x+3/ppu,y]];return!!(hot.hb&&lbHit(hot.hb,B)||cs.hb&&cs.on&&cg.on&&lbHit(cs.hb,B))}
function hotPaint(){if(!hotAct()||!hot.d||!hot.d.levels||!proj){hotClear();return}hot.pt=Date.now();hotPlace();var L=hot.d.levels,cw=svgRect().width||W,ppu=cw/vb.w,veil=hi.on&&!fltFar();var crowns=typeof apVis==='function'&&apVis()&&hotTreeF(),T=crowns&&hot.ap&&hot.ap.length&&hot.ap.length<=HOT_TN*4?hot.ap:null/* crowns drawn one by one: a spike per tree that passes — the same sign from Austria down to the tree */,out=!T&&!hotTreeF()&&hotOut(L,ppu,veil,crowns)/* a result about trees keeps its spikes at every zoom: too many crowns for one each (or their tiles still on the way) = the stands' */,spk=hot.on&&!out;if(!L.length){hotClear();hot.pk='out';return}if(out){hotFade();return}var wi=hot.wi=!!(hi.tree&&thOp()&&(!cells.length||!(hmOn()?hm.d:tro.d)))/* the sheet's figures are still on the way: an ink for now */;
 var P,q=vb.w/8/* the labels are of the view: an eighth of it moved = a new paint, at every zoom */,tl=hot.nm?tnTop():null,hr=T&&typeof fltTreeRange==='function'?fltTreeRange():null,lo=Math.max(3,hr&&isFinite(hr[0])?hr[0]/2:3);if(T){var tv={x:[],y:[],n:[],r:[],res:13,edge:0,tree:true},ti,tix=[];for(ti=0;ti<T.length;ti+=4){tix.push(tv.x.length);tv.x.push(T[ti]);tv.y.push(T[ti+1]);tv.n.push(T[ti+2]);tv.r.push(T[ti+3]||0)}P={li:99,lv:tv,R:HOT_MIN/2/ppu,ix:tix}}else P=hotPlan(L,ppu,vb.x,vb.y,vb.x+vb.w,vb.y+vb.h);var pk=[hot.k,T?hot.as:'',tl?tl.length+tn.tk:'',hot.d.exact?1:0,P.li,Math.floor(vb.x/q),Math.floor(vb.y/q),vb.w.toFixed(2),Math.round(cw/8)/* full screen: the same view, another scale */,!hi.tree?0:hmOn()?'m'+(hm.d?1:0)+(hm.kn||0):thOn()?1:0,wi?1:0,th.dk?1:0,hi.on?1:0,typeof rl!=='undefined'&&rl.on?1:0,P.ix.length,spk?1:0,hot.nm?1:0,hot.nm?csMk()+lblChip():'',nb.tf].join('|');if(pk===hot.pk)return;
 /* the box is grown so a pan between two paints finds its marks: plan over three views */if(!T)P=hotPlan(L,ppu,vb.x-vb.w,vb.y-vb.h,vb.x+2*vb.w,vb.y+2*vb.h);if(!T&&P.ix.length>HOT_N*2)P=hotPlan(L,ppu,vb.x,vb.y,vb.x+vb.w,vb.y+vb.h);if(!T&&hot.d.national){var th0=hotThin(P.lv,ppu,hotFine(cw).air);P.ix=P.ix.filter(function(j){return th0[j]})}
 var lv=P.lv,dp=hotDp(ppu),i,o='',first=!hot.pk||hot.pk==='out',ol='';
 var mx=T?1:hotMax(lv),FN=hotFine(cw,W/vb.w),HH=T?function(j){return hotTH(lv.n[j],lo)+Math.min(HOT_CR,lv.r[j]*ppu)/* out of its own crown: the ring is the foot, what stands over it is the height */}:hot.d.national?function(j){return hotH(lv.n[j],mx,FN.top,FN.lo,FN.pw)}:function(j){return hotH(lv.n[j],mx)},M=[],rel=typeof rl!=='undefined'&&rl.on,od=P.ix.slice().sort(function(a,b){return lv.y[a]-lv.y[b]});/* back to front */
 /* no hexagons under the marks: a spike says how many by its height alone, the floor is the map (the tree sheet for a result about trees) */for(i=0;i<od.length;i++){var j=od[i],x=lv.x[j],y=lv.y[j];M.push([x,y,HH(j),T?(hmOn()?hmSpk(x,y):thOn()?thIdx(lv.n[j]):-1):hotCol(x,y)])}
 /* the Economist's spike map says two things in words: the figure of the tallest, the names of the few that matter — here the fullest place in view and up to four more, by size, where their words do not meet */
 var fs=11/ppu,dq=dp+1,x1=vb.x+vb.w,y1=vb.y+vb.h,inv=P.ix.filter(function(j){return lv.x[j]>=vb.x&&lv.x[j]<=x1&&lv.y[j]>=vb.y&&lv.y[j]<=y1}),NM=T?null:hotLvNm(lv),bx=[],lb=0,nL=[],nT=0,seen={},hb=null,lm=[],wd=lblKeep(ppu,csTop(ppu)),mk=T?[]/* single trees: the crowns are everywhere */:M.map(function(m){return[m[0]-3/ppu,m[1]-m[2]/ppu,m[0]+3/ppu,m[1]]}).concat(csBoxes(ppu)),ap=hot.d.exact?'':'\u2248\u202f';
 inv=hotLbl(inv,lv.n,function(j){return!!(NM&&NM[j]&&nbDot(NM[j]))});for(i=0;hot.nm&&i<inv.length&&i<(NM?40:16)&&lb<(NM?Math.max(4,Math.min(10,Math.round(cw/110))):cw<520?4:6);i++){var j2=inv[i],hx=lv.x[j2],hh=spk?HH(j2)/ppu:P.R,ty=lv.y[j2]-hh-5/ppu,nm=!hot.nm?'':NM&&(NM[j2]||vb.w>HOT_NEAR*4)?hotNmOf(NM[j2]):hotName(hx,lv.y[j2],Math.max(lv.edge*1.5,(T?140:90)/ppu,HOT_RR)),it=!!nm&&hotName.t,tp=it?hotName.p:null,fg=!lb&&spk,ad=fg&&it?hotAdm(hx,lv.y[j2],nm,cw>=520):''/* the one headline label says both: the toponym in italic, then where that is in upright grey */,tm=fg&&hotHs(lv)&&lv.h[j2]>0?lv.h[j2]:fg&&hotTreeF()&&typeof tro==='object'&&tro.d&&tro.d.tallest_m?+tro.d.tallest_m[near(hx,lv.y[j2])]||0:0,tx=!fg?nm:T?(Math.round(lv.n[j2]*10)/10)+'\u202fm':(tm>0?Math.round(tm)+'\u202fm \u00b7 ':'')+ap+fmt(lv.n[j2])+' cell'+(lv.n[j2]===1?'':'s');if(!tx||seen[nm]||hb&&lbHit(hb,[[hx-3/ppu,lv.y[j2]-hh,hx+3/ppu,lv.y[j2]]]))continue;var tw=Math.max(tx.length,fg?nm.length+(ad?ad.length+3:0):0)*fs*.65+(nbDot(tp)?fs*1.3:0),V=[vb.x,vb.y,x1,y1],put=function(must){return lblPut(hx,lv.y[j2]-hh,lv.y[j2],tw,fs,!fg||!nm,5/ppu,V,wd,mk,must)},at=put(false);if(!at&&ad){/* no free place for the long line: the name alone */ad='';tw=Math.max(tx.length,fg?nm.length+(ad?ad.length+3:0):0)*fs*.65+(nbDot(tp)?fs*1.3:0);at=put(false)}if(!at&&fg)at=put(true);if(!at)continue;var lx=at.x;ty=at.y;if(at.c)hb=at.B;var an=at.a?' style="text-anchor:'+at.a+'"':'';wd.push(at.B);if(!T){lm.push([hx-3/ppu,lv.y[j2]-hh,hx+3/ppu,lv.y[j2]]);wd.push(lm[lm.length-1])}bx.push(at.B);if(nm)seen[nm]=1;
  ol+='<text'+an+(fg?' class="t"':it?' class="i"':'')+' x="'+lx.toFixed(dp)+'" y="'+ty.toFixed(dp)+'" font-size="'+fs.toFixed(dq)+'" stroke-width="'+(3/ppu).toFixed(dq)+'">'+esc(tx)+(fg?'':hotNd(tp))+'</text>';if(!fg||nm)hotNmT(nL,tp,nT+(fg?1:0));nT+=fg&&nm?2:1;if(fg&&nm)ol+='<text'+an+(it?' class="i"':'')+' x="'+lx.toFixed(dp)+'" y="'+(ty-fs*1.2).toFixed(dp)+'" font-size="'+fs.toFixed(dq)+'" stroke-width="'+(3/ppu).toFixed(dq)+'">'+esc(nm)+hotNd(tp)+(ad?'<tspan class="ad">'+(nbDot(tp)?' '/* the note's dot parts the two already */:' \u00b7 ')+esc(ad)+'</tspan>':'')+'</text>';lb++}
 P.mx=mx;hot.ov.classList.toggle('at',!!hot.d.national&&vb.w>=W*.99);clearTimeout(hot.ot);hot.g.classList.remove('out');hot.gl.classList.remove('out');/* another level: the old marks fade under the new ones */if(!first&&hot.li>=0&&hot.li!==P.li&&hot.g.parentNode&&!(window.matchMedia&&matchMedia('(prefers-reduced-motion:reduce)').matches)){var og=hot.g.cloneNode(true);og.setAttribute('class','hot old');hot.g.parentNode.insertBefore(og,hot.g);setTimeout(function(){if(og.parentNode)og.parentNode.removeChild(og)},340);first=true}hot.li=P.li;hot.g.classList.remove('in');if(first){void hot.g.getBoundingClientRect();hot.g.classList.add('in')}hot.hb=hb;hot.lm=lm/* the spikes with a name: the change's words keep off them */;o=hotMarks(M.filter(function(m){return!lbUnder(m[0],m[1],m[2]/ppu,ppu)}),ppu,dp,rel,hotInk,'hs');hot.g.innerHTML=o;hot.gl.innerHTML=ol;hot.L=nL;hot.pk=pk;hot.pl=spk&&!T?P:null/* a tree's spike is the tree: the tap is the crown's */;hot.bx=bx;hot.sn=seen;hot.mk=spk?mk.slice(0,T?0:M.length):[];nbMark();if(cs.on)csPaint(true)/* its words keep clear of these */;if(tn.on){tn.pk=tn.pk?'x':'';tnSync(true)}}
/* a tap on a mark closes in on it — the next level opens by itself; false = not ours */
function hotTap(p){var P=hot.on&&hot.pk&&hot.pk!=='out'?hot.pl:null;if(!P)return false;var cw=svgRect().width||W,ppu=cw/vb.w,lv=P.lv,rr=Math.max(P.R*1.5,14/ppu),best=-1,bd=rr*rr,i;for(i=0;i<P.ix.length;i++){var j=P.ix[i],dx=lv.x[j]-p[0],dy=lv.y[j]-p[1],d=dx*dx+dy*dy;if(dy>0&&dy<hotH(lv.n[j],P.mx)/ppu&&Math.abs(dx)<9/ppu)d=Math.min(d,dx*dx)/* on the spike */;if(d<bd){bd=d;best=j}}if(best<0)return false;zoomAt(lv.x[best],lv.y[best],3,360);return true}
function hotM(h){return h%1?h.toFixed(1):String(h)}
function hotRk(l0){if(!hot.rk||hot.rb!==hot.by){hot.rk=hotRank(l0,hot.by);hot.rb=hot.by}return hot.rk}
/* is the strip of the walk up? (the result's trees line then leaves a bar chart of one or two bars away) */
function hotHsOn(){var d=hot.on&&hot.d&&hot.d.levels&&hot.d.levels.length&&hot.k===hotTok()+'|'+hotF()?hot.d:null,wl=d?hotWalk(d.levels):null;return !!wl&&wl.x.length>1&&hotHs(wl)}
/* the strip: the page's tree sparkline, in the steps of the walk — bars = stands by their tallest tree, accent = where the walk is */
function hotSpark(B,at,un,first){var n=B.c.length,mx=1,i,s;for(i=0;i<n;i++)if(B.c[i]>mx)mx=B.c[i];s='<svg class="trspark hsp'+(first?' in':'')+'" data-hot="s" style="width:'+Math.max(2.2,Math.min(6,n*.25)).toFixed(1)+'em" preserveAspectRatio="none" viewBox="0 0 '+(n*4-1)+' 12" role="img" aria-label="'+un+'s by their tallest tree"><title>'+un+'s by their tallest tree \u00b7 '+hotM(B.lo)+'\u2013'+hotM(B.hi)+'\u202fm in '+hotM(B.st)+'\u202fm steps \u00b7 tap a bar to go there</title><rect class="hit" x="0" y="-6" width="'+(n*4-1)+'" height="24"/>';for(i=0;i<n;i++){var bh=B.c[i]?Math.max(2.5,Math.sqrt(B.c[i]/mx)*12):.6/* square root: one stand still shows beside thirty */;if(i===at)s+='<rect class="cb" x="'+(i*4-.5)+'" y="-1" width="4" height="14"/>';s+='<rect'+(i===at?' class="c"':'')+' x="'+i*4+'" y="'+(12-bh).toFixed(1)+'" width="3" height="'+bh.toFixed(1)+'"/>'}return s+'</svg>'}
function hotGo(i){var d=hot.d;if(!hotAct()||!d||!d.levels||!d.levels.length)return;var l0=hotWalk(d.levels),n=l0.x.length,un=l0.stand?'stand':'place';if(!n)return;var rk=hotRk(l0);hot.i=((i%n)+n)%n;var j=rk[hot.i],w=Math.min(W,Math.max(W/ZMAX,l0.edge*2*(l0.stand?16:9))),HS=hotHs(l0);zoomTo(l0.x[j]-w/2+w*sheetX(),l0.y[j]-w*vb.h/vb.w/2+w*vb.h/vb.w*sheetY(),w,600);showHint(un+' '+(hot.i+1)+' of '+n+' \u00b7 '+(HS&&hot.by==='h'?'tallest':'largest')+' first \u00b7 '+(d.exact?'':'\u2248\u202f')+kfmt(l0.n[j])+' cell'+(l0.n[j]===1?'':'s')+(HS&&l0.h[j]>0?' \u00b7 tallest tree '+hotM(l0.h[j])+'\u202fm':''),2600);hotRe()}
function hotNext(dir){hotGo(hot.i<0?0:hot.i+(dir<0?-1:1))}
/* the order of the walk: 'n' largest first (cells), 'h' tallest first. The stand the walk is at stays the stand it is at */
function hotBy(by,go){var d=hot.d,l0=d&&d.levels&&d.levels.length?hotWalk(d.levels):null;if(!l0)return;if(by==='h'&&!hotHs(l0))by='n';var j=hot.i>=0?hotRk(l0)[hot.i]:-1;hot.by=by;dbgLog('walk by '+(by==='h'?'height':'size'));if(go||j<0){hotGo(0);return}hot.i=hotRk(l0).indexOf(j);hotRe()}
/* a tap on the strip: the first stand of that bar in the order of the walk */
function hotBar(e,el){var d=hot.d,l0=d&&d.levels&&d.levels.length?hotWalk(d.levels):null,B=l0&&hotHs(l0)?hotBins(l0.h):null;if(!B)return;var r=el.getBoundingClientRect(),k=hotBinAt(B,r.width>0?(e.clientX-r.left)/r.width:0),rk=hotRk(l0),i;if(k<0)return;for(i=0;i<rk.length;i++)if(hotBinOf(B,l0.h[rk[i]])===k){hotGo(i);return}}
document.addEventListener('click',function(e){var b=e.target.closest&&e.target.closest('[data-hot]');if(!b)return;e.preventDefault();e.stopPropagation();var w=b.getAttribute('data-hot');if(w==='n')hotNext(1);else if(w==='p')hotNext(-1);else if(w==='h')hotBy('h',true);else if(w==='o')hotBy(hot.by==='h'?'n':'h');else if(w==='s')hotBar(e,b);else if(w==='f')hotFit();else if(w==='a'){if(hotWide()&&!hi.on){hot.vf='at';hot.fn='';hot.k='';hotSync(true);setHash();hot.fs=hotFQ();hotRe();showHint('all of Austria \u00b7 1-in-49 sample');return}if(hotWide()){showHint('too wide to count \u2014 zoom in, then move the frame here',2800,true);return}var nf=hotFrame(true),wasAt=hotAt();if(nf&&nf!==hot.vf){hot.vf=nf;hot.fn='';/* another frame: the name was the old one's */hot.k='';hot.hk=nf;hotSync(true);setHash();hot.fs=hotFQ();if(typeof tagSync==='function')tagSync();hotRe();showHint(wasAt?'counting this view':'frame moved here \u00b7 counting this view')}}else if(w==='l'){hot.nm=!hot.nm;hot.pk=hot.pk?'x':'';dbgLog('spike labels '+(hot.nm?'on':'off'));hotSync(true);hotRe()}else hotSet(!hot.on)},true);
document.addEventListener('visibilitychange',function(){if(!document.hidden&&hotAct()&&hot.k&&(!hot.d||(!hot.d.exact&&!hot.d.national)))hotAsk()});
/* ── place names (a look of the roads button: rdPick): the Gemeinden far out, the KGs closer in — read off the frame the page already holds — and with them the official names of the view (BEV: towns, summits with their height, ranges, valleys, waters, at the closest the field names; /api/v1/toponyms/view, one small fetch per settled box). With a selection the names keep to it. Quiet ink UNDER every veil; the names of the highlights (hotPaint) are the ones above. */
var TN_MIN=.03;var tn={on:false,g:null,G:null,K:null,pk:'',t:0,tk:'',tl:'',td:null,tc:{},tcn:0,sk:null,ss:null,te:0};
function tnBuild(){if(tn.G||!cells.length||typeof kgs==='undefined'||!kgs)return;var g=[],k=[],i,c,nm,j;for(i=0;i<cells.length;i++){c=cells[i];if(typeof c[8]!=='number')continue;nm=String(kgs[c[8]]||'');if(!nm)continue;j=nm.indexOf(' \u00b7 ');k.push([c[0],c[1],j>0?nm.slice(0,j):nm]);g.push([c[0],c[1],nm.slice(nm.lastIndexOf(' \u00b7 ')+(nm.indexOf(' \u00b7 ')>0?3:1)).replace(/^ /,'')])}tn.G=tnFold(g);tn.K=tnFold(k)}
function tnSet(on,quiet){on=!!on;if(on===tn.on)return;tn.on=on;var b=gv.querySelector('.gv-rd');if(b)b.classList.toggle('nm',on);if(typeof rdTitle==='function')rdTitle();dbgLog('names '+(on?'on':'off'));tnSync(true);if(typeof nbSync==='function')nbSync()/* the dots of the bare spots come and go with the names */;if(!quiet){setHash();if(on&&!tnSet.h){tnSet.h=1;showHint('place names \u00b7 towns, summits, waters'+(tnSel()?' of the selection':''))}}}
function tnCan(){var b=gv.querySelector('.gv-rd');return !!b&&!b.classList.contains('off')}
/* route → roads; signpost → roads with their names. Far out (button off) it is the route again: no names there */
var RD_I1='<path d="M12 13v8"/><path d="M12 3v3"/><path d="M4 6a1 1 0 0 0-1 1v5a1 1 0 0 0 1 1h13a2 2 0 0 0 1.152-.365l3.424-2.317a1 1 0 0 0 0-1.635l-3.424-2.318A2 2 0 0 0 17 6z"/>';
function tnIcon(){var b=gv.querySelector('.gv-rd'),sv=b&&b.querySelector('svg');if(!sv)return;var w=tn.on&&tnCan();if(!!tn.ic===w)return;if(tn.i0==null)tn.i0=sv.innerHTML;tn.ic=w;sv.innerHTML=w?RD_I1:tn.i0;b.setAttribute('aria-label',w?'roads and place names':'roads')}
function tnSync(now){clearTimeout(tn.t);tnIcon();if(!tn.on||!tnCan()){if(tn.g&&tn.pk){tn.g.innerHTML='';tn.pk=''}return}tn.t=setTimeout(tnPaint,now?0:160)}
/* the selection as a set of res-7 cells (null = none): names keep to what was searched */
function tnSel(){var a=typeof asel==='object'&&asel&&asel.idx?asel:null;if(!a){tn.sk=null;tn.ss=null;return null}if(tn.sk!==a.c||tn.sn!==a.idx.length){var o={},i;for(i=0;i<a.idx.length;i++)o[a.idx[i]]=1;tn.sk=a.c;tn.sn=a.idx.length;tn.ss=o;tn.pk=tn.pk?'x':''}return tn.ss}
/* the official names of the view: the list at hand (the last one stays up while the next is on its way), asked once per snapped box */
/* a name row of the server as the page keeps it */function tnRow(r){var q=xyOf(r[0],r[1]),cl={s:'s',p:'p',a:'a',w:'w',g:'w',r:'r',o:'s'};return{row:r[5],nn:r[6]||0,nt:r[7]||0,c0:r[3],m:r[4],x:q[0],y:q[1],t:String(r[2]),k:String(r[2]).toLowerCase(),c:cl[r[3]]||'s',e:r[3]==='p'&&r[4]>0?r[4]:0,n:(r[3]==='p'?'\u25b4 ':'')+r[2]+(r[3]==='p'&&r[4]>0?' '+r[4]:'')}}
function tnTop(){var a=lonlat(vb.x,vb.y+vb.h),b=lonlat(vb.x+vb.w,vb.y),dw=b[0]-a[0],k;/* closer than a village is wide the view holds no name of its own: the box keeps TN_MIN degrees, so the nearest Ried, summit or hamlet is at hand (the depth stays the view's) */if(dw<TN_MIN){var px=(TN_MIN-dw)/2,py=Math.max(0,(TN_MIN*.7-(b[1]-a[1]))/2);a=[a[0]-px,a[1]-py];b=[b[0]+px,b[1]+py]}k=tnBox(a[0],a[1],b[0],b[1])+'&r='+tnDepth(dw);tn.tk=k;if(tn.tc[k]){tn.td=tn.tc[k];return tn.td}if(tn.tl!==k&&Date.now()-tn.te>8000&&!document.hidden){tn.tl=k;fetch('/api/v1/toponyms/view?bbox='+k,{credentials:'omit'}).then(function(r){if(!r.ok)throw r.status;return r.json()}).then(function(d){if(tn.tl===k)tn.tl='';var rows=d&&d.data&&d.data.names||[],o=[],i;for(i=0;i<rows.length;i++)o.push(tnRow(rows[i]));if(tn.tcn>=24){tn.tc={};tn.tcn=0}tn.tc[k]=o;tn.tcn++;if(tn.on&&tn.tk===k)tnSync(true);if(hot.on&&hot.nm&&tn.tk===k)hotSync();if(typeof cs==='object'&&cs.on&&cs.nm)csPaint()}).catch(function(e){if(tn.tl===k)tn.tl='';tn.te=Date.now();dbgLog('names: '+e)})}return tn.td}
function tnPaint(){if(!tn.on||!proj)return;if(!tnCan()){if(tn.g&&tn.pk){tn.g.innerHTML='';tn.pk=''}return}tnBuild();if(!tn.G)return;if(!tn.g){tn.g=document.createElementNS('http://www.w3.org/2000/svg','g');tn.g.setAttribute('class','tnm');tn.g.style.opacity=rdNm()}var ref=(hot.g&&hot.g.parentNode===svg?hot.g:null)||svg.querySelector('.ping');if(ref){if(tn.g.nextSibling!==ref)svg.insertBefore(tn.g,ref)}else if(tn.g.parentNode!==svg)svg.appendChild(tn.g);
 var cw=svgRect().width||W,ppu=cw/vb.w,dp=hotDp(ppu),fs=11/ppu/* ONE size for every name on the map: the spikes' words are set in the same */,x1=vb.x+vb.w,y1=vb.y+vb.h,max=cw<520?7:12,inG=0,i;for(i=0;i<tn.G.length&&inG<5;i++)if(tn.G[i].x>=vb.x&&tn.G[i].x<=x1&&tn.G[i].y>=vb.y&&tn.G[i].y<=y1)inG++;
 var kg=inG<5,S=tnSel(),HS=hot.bx&&hot.sn||cs.sn?Object.assign({},hot.bx&&hot.sn,cs.sn):null,nl=nbLn1(),tk=(hot.bx||[]).concat(cs.sn?cs.bx:[],nl?[nbLnBox(ppu)]:[]),ok=S||HS||nl?function(p){if(nl&&p.row===nl.row)return false;if(HS&&HS[p.t||p.n])return false/* the marks' own labels say it already */;if(!S)return true;var j=near(p.x,p.y);return j>=0&&S[j]===1}:null,T=tnTop(),D=kg?tn.K:tn.G,L;/* the toponyms lead: a few administrative names (two on a phone, three else) say whose ground it is, then the official names take the sheet, and the remaining Gemeinden/KGs fill what room is left. A KG that is called like its village gives way to the village, which stands where the houses are */if(T&&T.length){var sn={},A;for(i=0;i<T.length;i++)if(T[i].x>=vb.x&&T[i].x<=x1&&T[i].y>=vb.y&&T[i].y<=y1)sn[T[i].k]=1;D=D.filter(function(p){return !sn[p.n.toLowerCase()]});A=tnPick(D,vb.x,vb.y+fs*1.6,x1,y1,fs,cw<520?2:3,tk,ok);L=tnPick(A.concat(T,D),vb.x,vb.y+fs*1.6,x1,y1,fs,max+(cw<520?7:12),tk,ok)}else L=tnPick(D,vb.x,vb.y+fs*1.6,x1,y1,fs,max,tk,ok)
 var pk=[kg?1:0,L.map(function(p){return p.n+(nbDot(p)?'*':'')}).join(','),fs.toFixed(2)].join('|');if(pk===tn.pk)return;var o='',first=!tn.pk,p;
 for(i=0;i<L.length;i++){p=L[i];o+='<text'+(p.c?' class="'+p.c+'"':kg?'':' class="g"')+' x="'+p.x.toFixed(dp)+'" y="'+p.y.toFixed(dp)+'" font-size="'+fs.toFixed(dp+1)+'" stroke-width="'+(2.6/ppu).toFixed(dp+1)+'">'+(p.c==='p'?'\u25b4\u202f'+esc(p.t)+(p.e?' <tspan>'+p.e+'</tspan>':''):esc(p.c?p.t:p.n))+hotNd(p)+'</text>'}
 tn.g.classList.toggle('in',first);tn.g.innerHTML=o;tn.pk=pk;tn.L=L;nbMark()/* what is drawn, in order: the targets of a tap (ne_glyph_place.go) */}
function hotState(){var P=hot.pl;return{on:hot.on,by:hot.by,i:hot.i,heights:hotHsOn(),names:tn.on,nameT:tn.g?tn.g.querySelectorAll('text[class]:not(.g)').length:0,stand:!!(P&&P.lv.stand),faded:!!(hot.g&&hot.g.classList.contains('out')),nameN:tn.g?tn.g.childNodes.length:0,labels:hot.gl?hot.gl.childNodes.length:0,key:hot.k,loaded:!!hot.d,exact:!!(hot.d&&hot.d.exact),levels:hot.d&&hot.d.levels?hot.d.levels.map(function(l){return[l.res,l.x.length]}):[],res:P&&hot.pk!=='out'?P.lv.res:0,drawn:P&&hot.pk!=='out'?P.ix.length:0,out:hot.pk==='out',r_px:P?P.R*(svgRect().width||W)/vb.w:0,paths:hot.g?hot.g.childNodes.length:0}}
`
