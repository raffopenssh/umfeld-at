// ne_glyph_hot_at.go — ";spots" for the whole country: GET /api/v1/ne/glyph/spots?u=at&f=<expr>
//
// Why: the spikes stood on a FINISHED COUNT of a selection or a frame, and a view wider than a count takes
// (hotWide) has neither. So exactly where a rare match cannot be seen — all of Austria on the screen — there was
// no switch, and a link with ;spots drew nothing. The national 1-in-49 sample (ne_mvt_samp.go) answers every term
// of the filter in memory, so the country needs no count: this route folds the sample and answers at once.
//
//	places  a place = sampled res-9 hexagons (~10 ha) with a match that touch. A single res-12 sample has no
//	        neighbours to trace (neHotStands), the hexagon around it has: a forest of tall trees is one mark, not
//	        ninety. It is an ESTIMATE of a place — `patch:true`, never `stand:true`, and the figures are samples × 49.
//	levels  res 5 … 8 group places by hexagon, then the places themselves (res 9). A place that reaches over more than
//	        neHotFit hexagons of a level is cut along them: `d=forest` is one patch from end to end of the Alps, and
//	        one spike for it would say nothing. Rare or common, every level adds up to the same cells.
//	seat    a mark stands on the hexagon nearest the middle of its LARGEST place, never at the mean of a group —
//	        far out that mean lies on the ridge between two valleys, where nothing matches.
//	names   the largest neHotAtNames marks of a level carry a name row (as /toponyms/view): first a place with a
//	        published note close to the seat (it has a story, and its dot opens it), then the settlement rule of the
//	        export layers (neSpotNear), then the Gemeinde. Close to the mark at every zoom: the page's own list holds
//	        only the big towns for a view this wide.
//	cost    one union over the matching hexagons (skipped above neHotAtTrace), at most two at a time, kept in a
//	        small cache of its own under sample state + expression; the names are looked up per request, so a note approved now is there now.
//
// Docs: docs/ne-glyph.md §Where the matches are, "All of Austria".
package main

import (
	"encoding/json"
	"math"
	"net/http"
	"sort"
	"time"

	"github.com/uber/h3-go/v4"
)

const (
	neHotAtMax   = 20000  // marks of the finest levels (one fetch, ~100 kB gzipped at most)
	neHotAtTrace = 150000 // matching hexagons above which touching ones are not traced: the hexagons of res ≤ 8 say it
	neHotFit     = 3      // hexagons of a level a place may touch and still be one mark (a place on a corner touches three)
	neHotAtNames = 160    // named marks per level
	neHotAtNote  = 0.02   // degrees of latitude (~2 km): how far from the seat a noted place still names it
)

// The answers have a cache of their own (up to ~0.6 MB each: in the tiles' they would push the map out), and at
// most two are computed at a time — worst case, a filter that matches everywhere, ~2 s of one core.
var (
	neHotAtLRU = newNELRU(12 << 20)
	neHotAtSem = make(chan struct{}, 2)
)

const neHotAtWait = 10 * time.Second

// neHotAtAnswer — what is kept per sample state × expression.
type neHotAtAnswer struct {
	Cells  int          `json:"cells"`
	Levels []neHotLevel `json:"levels"`
}

// neHotAtFold — matching samples per res-9 hexagon (keys sorted ascending, m[i] = matches in keys[i], 0 = none)
// → marks at every zoom, cells = samples × scale. Pure over H3 and the glyph frame.
func neHotAtFold(keys []uint64, m []uint8, scale, max, trace int) neHotAtAnswer {
	type hex struct {
		c    h3.Cell
		x, y float64
		n    int
	}
	hs := []hex{}
	for i, k := range keys {
		if i < len(m) && m[i] > 0 {
			c := h3.Cell(k)
			ll, err := c.LatLng()
			if err != nil {
				continue
			}
			x, y := neGlyphProj(ll.Lng, ll.Lat)
			hs = append(hs, hex{c, x, y, int(m[i])})
		}
	}
	out := neHotAtAnswer{Levels: []neHotLevel{}}
	if len(hs) == 0 {
		return out
	}
	for _, h := range hs {
		out.Cells += h.n * scale
	}
	// touching hexagons → places; the smallest index is the root, so the result never depends on map order
	root := make([]int32, len(hs))
	for i := range root {
		root[i] = int32(i)
	}
	find := func(i int32) int32 {
		for root[i] != i {
			root[i] = root[root[i]]
			i = root[i]
		}
		return i
	}
	traced := len(hs) <= trace
	if traced {
		at := make(map[h3.Cell]int32, len(hs))
		for i, h := range hs {
			at[h.c] = int32(i)
		}
		for i, h := range hs {
			nb, err := h.c.GridDisk(1)
			if err != nil {
				continue
			}
			for _, q := range nb {
				if j, ok := at[q]; ok {
					if a, b := find(int32(i)), find(j); a < b {
						root[b] = a
					} else if b < a {
						root[a] = b
					}
				}
			}
		}
	}
	members := map[int32][]int32{}
	roots := []int32{}
	for i := range hs {
		r := find(int32(i))
		if members[r] == nil {
			roots = append(roots, r)
		}
		members[r] = append(members[r], int32(i))
	}
	// cut — the places by the hexagons of one resolution: whole where they fit, in pieces where they do not (asked
	// for res ≤ 7 only: a finer hexagon would break up places the finest level shows whole)
	type piece struct {
		key h3.Cell
		ix  []int32
		n   int
	}
	cut := func(res int) []piece {
		ps := make([]piece, 0, len(roots))
		for _, r := range roots {
			by := map[h3.Cell]*piece{}
			ks := []h3.Cell{}
			for _, i := range members[r] {
				p, err := hs[i].c.Parent(res)
				if err != nil {
					p = hs[i].c // cannot happen for a res-9 index; the match is kept all the same
				}
				a := by[p]
				if a == nil {
					a = &piece{key: p}
					by[p] = a
					ks = append(ks, p)
				}
				a.ix, a.n = append(a.ix, i), a.n+hs[i].n
			}
			if len(ks) > neHotFit {
				for _, k := range ks {
					ps = append(ps, *by[k])
				}
				continue
			}
			w := piece{ix: members[r]}
			top := -1
			for _, k := range ks { // the hexagon that holds most of the place is the one it counts for
				w.n += by[k].n
				if by[k].n > top {
					top, w.key = by[k].n, k
				}
			}
			ps = append(ps, w)
		}
		return ps
	}
	seat := func(p piece) int32 {
		var x, y, n float64
		for _, i := range p.ix {
			f := float64(hs[i].n)
			x, y, n = x+hs[i].x*f, y+hs[i].y*f, n+f
		}
		x, y = x/n, y/n
		best, bd := p.ix[0], math.Inf(1)
		for _, i := range p.ix {
			if d := (hs[i].x-x)*(hs[i].x-x) + (hs[i].y-y)*(hs[i].y-y); d < bd {
				best, bd = i, d
			}
		}
		return best
	}
	add := func(lv *neHotLevel, p piece, n int) {
		h := hs[seat(p)]
		lv.X, lv.Y, lv.N = append(lv.X, math.Round(h.x*10)/10), append(lv.Y, math.Round(h.y*10)/10), append(lv.N, n*scale)
	}
	for res := neHotRes0; res <= 8; res++ {
		type grp struct {
			n   int
			top piece
		}
		g := map[h3.Cell]*grp{}
		ks := []h3.Cell{}
		for _, p := range cut(min(res, 7)) {
			if res > 7 {
				p.key, _ = hs[seat(p)].c.Parent(res)
			}
			a := g[p.key]
			if a == nil {
				a = &grp{}
				g[p.key] = a
				ks = append(ks, p.key)
			}
			a.n += p.n
			if p.n > a.top.n {
				a.top = p
			}
		}
		if len(ks) > max && res > 7 {
			return out
		}
		sort.Slice(ks, func(i, j int) bool { return ks[i] < ks[j] })
		lv := neHotLevel{Res: res}
		for _, k := range ks {
			add(&lv, g[k].top, g[k].n)
		}
		lv.Edge, lv.Rot = neHotEdge(ks)
		out.Levels = append(out.Levels, lv)
	}
	if !traced {
		return out
	}
	// the places themselves — all of them or none: a list cut short would say "N places" and mean another N
	ps := cut(7)
	if len(ps) > max {
		return out
	}
	lv := neHotLevel{Res: 9, Patch: true}
	ks := make([]h3.Cell, 0, len(ps))
	for _, p := range ps {
		add(&lv, p, p.n)
		ks = append(ks, hs[p.ix[0]].c)
	}
	lv.Edge, lv.Rot = neHotEdge(ks)
	out.Levels = append(out.Levels, lv)
	return out
}

// neHotAtTop — the marks of a level that get a name, fullest first.
func neHotAtTop(n []int, max int) []int {
	o := make([]int, len(n))
	for i := range o {
		o[i] = i
	}
	sort.SliceStable(o, func(a, b int) bool { return n[o[a]] > n[o[b]] })
	if len(o) > max {
		o = o[:max]
	}
	return o
}

// neHotAtNoted — the noted place nearest to lon/lat within neHotAtNote, among the published ones.
func neHotAtNoted(es []*toponymEntry, lon, lat float64) *toponymEntry {
	kx := math.Cos(lat * math.Pi / 180)
	var best *toponymEntry
	bd := neHotAtNote * neHotAtNote
	for _, e := range es {
		dx, dy := (float64(e.lon)-lon)*kx, float64(e.lat)-lat
		if d := dx*dx + dy*dy; d < bd {
			best, bd = e, d
		}
	}
	return best
}

// neHotAtName — name rows of the fullest marks: [mark, lon, lat, name, class, elevation_m, row, notes, topics],
// from the second on as /toponyms/view (row 0 = a Gemeinde, no toponym).
func neHotAtName(lvs []neHotLevel) {
	idx, db, _, ready := toponymsSnapshot()
	noted, topics := placeNoted(), placeNotedTopics()
	es := []*toponymEntry{}
	byRow := map[uint32]*toponymEntry{}
	if ready && idx != nil {
		for i := range idx.entries {
			e := &idx.entries[i]
			byRow[e.rowid] = e
			if noted[e.rowid] > 0 {
				es = append(es, e)
			}
		}
	}
	gemAt := neSpotGemAt()
	type hit struct {
		li, i int
		row   uint32
		gem   string
	}
	hits, want := []hit{}, []uint32{}
	for li := range lvs {
		lv := &lvs[li]
		mr, reach := 7, 0.035 // the export layers' rule: far out the village, close in whatever settlement is near
		if lv.Res <= 8 {
			mr, reach = 4, 0.08
		}
		for _, i := range neHotAtTop(lv.N, neHotAtNames) {
			lon, lat := neGlyphUnproj(lv.X[i], lv.Y[i])
			h := hit{li: li, i: i}
			if e := neHotAtNoted(es, lon, lat); e != nil {
				h.row = e.rowid
			} else {
				h.gem = gemAt(lon, lat)
				if ready && idx != nil {
					var own func(lon, lat float64) bool
					if gm := h.gem; gm != "" {
						own = func(lon, lat float64) bool { o := gemAt(lon, lat); return o == "" || o == gm }
					}
					if id, ok := neSpotNear(idx, lon, lat, mr, reach, own); ok {
						h.row = id
					}
				}
			}
			if h.row != 0 {
				want = append(want, h.row)
			}
			hits = append(hits, h)
		}
	}
	names := map[uint32]string{}
	if len(want) > 0 && db != nil {
		names, _ = toponymViewNames(db, want)
	}
	for _, h := range hits {
		lv := &lvs[h.li]
		if e := byRow[h.row]; h.row != 0 && e != nil && names[h.row] != "" {
			_, cls := toponymViewRank(e.fcode)
			if cls == "" {
				cls = "o"
			}
			lv.Names = append(lv.Names, []interface{}{h.i, round5(float64(e.lon)), round5(float64(e.lat)), names[h.row], cls, e.elev, h.row, noted[h.row], topics[h.row]})
		} else if h.gem != "" {
			lon, lat := neGlyphUnproj(lv.X[h.i], lv.Y[h.i])
			lv.Names = append(lv.Names, []interface{}{h.i, round5(lon), round5(lat), h.gem, "", 0, 0, 0, 0})
		}
	}
}

// neHotAt — u=at: the filter over all of Austria, from the national sample.
func neHotAt(w http.ResponseWriter, r *http.Request, expr *neFiltExpr) {
	sp := neSampGet()
	if err := neGlyphLoadFrame(); err != nil || sp == nil {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Retry-After", "120")
		apiError(w, "national sample not built yet", 503)
		return
	}
	var a neHotAtAnswer
	key := "spots-at/" + sp.Hdr.State + "/" + expr.riskKey()
	b, ok := neHotAtLRU.get(key)
	if !ok {
		// a public route that computes: few at a time, a short wait for a place, and whoever gave up costs nothing
		t := time.NewTimer(neHotAtWait)
		defer t.Stop()
		select {
		case neHotAtSem <- struct{}{}:
			defer func() { <-neHotAtSem }()
		case <-r.Context().Done():
			return
		case <-t.C:
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Retry-After", "5")
			apiError(w, "busy, try again", 503)
			return
		}
		b, ok = neHotAtLRU.get(key) // the same question may have been answered while this one waited
	}
	if !ok || json.Unmarshal(b, &a) != nil {
		a = neHotAtFold(sp.ids9, sp.fold9(expr), neSampK, neHotAtMax, neHotAtTrace)
		if b, err := json.Marshal(a); err == nil {
			neHotAtLRU.put(key, b)
		}
	}
	neHotAtName(a.Levels)
	w.Header().Set("Cache-Control", "public, max-age=600")
	writeJSON(w, 200, map[string]interface{}{"pending": false, "exact": false, "national": true, "scale": neSampK, "cells_n": a.Cells, "levels": a.Levels})
}
