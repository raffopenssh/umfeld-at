// api_ne_filter_view.go — the view's own figures for the glyph (`/api/v1/ne/filter?bbox=&f=&view=1[&near=lon,lat]`).
//
// The veil's tile headers count whole tiles; zoomed in a tile is many screens wide, so the page showed
// "2.0 k of 5.5 k cells" over a map on which nothing matched (2026-11-30). With view=1 the count answer —
// already cell-exact for the box — also carries what the page needs to say ONE set of numbers and to
// explain an empty view:
//
//	trees, trees_exact   apices of the matching cells in the box (inside a height term when the bins hold
//	                     apex lists; exact = every matching cell was counted from a list)
//	why[]                per AND group: {t, words, alone, without} — cells in the box matching the group
//	                     alone / the expression without it (≤ 8 groups; `without` only with ≥ 2 groups)
//	profile              cells per dominant group in the box, declared and observed (group order of
//	                     /api/v1/ne/filter/fields → d.members), + declared_unknown, observed_cells, observed_unknown
//	nearest              with near= and no match in the box: the matching cell closest to that point
//	                     {lon, lat, m, deg[, approx]} — cell-exact from the bins of the box and the eight around
//	                     the point (on hand only), else from the national 1-in-49 sample (approx)
//
// Cost: view=1 never builds a bin (neFidxPeek: the veil tiles of the same view queued them; a missing one is
// partial_bins, the page asks again), the per-condition counts run over the box's cells only, the answer
// leaves out what the page holds (attribution, notice, link: ~0.3 KB gzipped) and nothing is written.
//
// Public tier: keyed by bbox / point, answers H3 cell centres and counts only.
package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/uber/h3-go/v4"
)

const neFilterViewMaxWhy = 8

// neFilterViewBin — one evaluated bin of the box: in = ordinals whose exact centre lies in the box.
type neFilterViewBin struct {
	i, j int
	bin  *neFidxBin
	m    []uint8
	in   []int32
}

// neFilterNearParse — near=lon,lat inside Austria's frame.
func neFilterNearParse(s string) (lon, lat float64, ok bool) {
	p := strings.Split(s, ",")
	if len(p) != 2 {
		return 0, 0, false
	}
	lon, e1 := strconv.ParseFloat(strings.TrimSpace(p[0]), 64)
	lat, e2 := strconv.ParseFloat(strings.TrimSpace(p[1]), 64)
	if e1 != nil || e2 != nil || lon < 9.4 || lon > 17.3 || lat < 46.3 || lat > 49.1 {
		return 0, 0, false
	}
	return lon, lat, true
}

// neFilterMetres — distance and bearing (° clockwise from north) between two points a few km apart.
func neFilterMetres(lon0, lat0, lon1, lat1 float64) (m, deg float64) {
	dx := (lon1 - lon0) * math.Cos((lat0+lat1)/2*math.Pi/180) * 111320
	dy := (lat1 - lat0) * 110574
	deg = math.Atan2(dx, dy) * 180 / math.Pi
	if deg < 0 {
		deg += 360
	}
	return math.Hypot(dx, dy), deg
}

// neFilterViewAdd — trees, why[] and nearest onto the count answer.
func neFilterViewAdd(out map[string]interface{}, expr *neFiltExpr, bins []neFilterViewBin, near string) {
	trees, tx, match := 0, 0, 0
	for _, vb := range bins {
		tc := neNewTreeCounter(vb.bin.TH, vb.bin.col("tn"), neRiskOf(vb.bin, expr), expr)
		for _, k := range vb.in {
			if vb.m[k] == 0 {
				continue
			}
			match++
			v, exact := tc.at(int(k))
			trees += v
			if exact {
				tx++
			}
		}
	}
	// the view's land-use profile: cells per dominant group, declared and observed (the legend's bars)
	var dn, on [9]int
	dUnk, oObs, oUnk, all := 0, 0, 0, 0
	for _, vb := range bins {
		d, o, sl := vb.bin.col("d"), vb.bin.col("o"), vb.bin.col("sl")
		for _, k := range vb.in {
			all++
			if d != nil && d[k] < 9 {
				dn[d[k]]++
			} else {
				dUnk++
			}
			if o != nil && o[k] < 9 {
				on[o[k]]++
				oObs++
			} else if sl != nil && sl[k] != 255 {
				oObs++
				oUnk++
			}
		}
	}
	out["profile"] = map[string]interface{}{"cells": all, "declared": dn, "declared_unknown": dUnk, "observed": on, "observed_cells": oObs, "observed_unknown": oUnk}
	out["trees"] = trees
	out["trees_exact"] = match > 0 && tx == match
	if n := len(expr.Groups); n > 0 && n <= neFilterViewMaxWhy {
		why := make([]map[string]interface{}, 0, n)
		for g := range expr.Groups {
			alone := &neFiltExpr{Groups: [][]neFiltTerm{expr.Groups[g]}, HR: expr.HR}
			row := map[string]interface{}{"t": alone.Canonical(), "words": alone.Words(), "alone": neFilterViewCount(bins, alone)}
			if n > 1 {
				rest := &neFiltExpr{K: expr.K, HR: expr.HR}
				for h := range expr.Groups {
					if h != g {
						rest.Groups = append(rest.Groups, expr.Groups[h])
					}
				}
				row["without"] = neFilterViewCount(bins, rest)
				row["without_f"] = rest.Canonical()
			}
			why = append(why, row)
		}
		out["why"] = why
	}
	// the way out of an empty view only: with a match in the box nobody asks where the next one is
	if lon, lat, ok := neFilterNearParse(near); ok && !expr.empty() && match == 0 {
		if nr := neFilterNearest(expr, bins, lon, lat); nr != nil {
			out["nearest"] = nr
		}
	}
}

// neFilterViewCount — cells of the box matching e: the predicate runs over the box's cells only (a cluster
// term needs the whole bin's mask).
func neFilterViewCount(bins []neFilterViewBin, e *neFiltExpr) int {
	n := 0
	for _, vb := range bins {
		if len(vb.in) == 0 {
			continue
		}
		if e.K > 1 {
			m := vb.bin.eval(e)
			for _, k := range vb.in {
				n += int(m[k])
			}
			continue
		}
		f := neFiltMatcher(vb.bin, e)
		for _, k := range vb.in {
			if f(int(k)) {
				n++
			}
		}
	}
	return n
}

// neFilterNearest — the matching cell closest to (lon, lat): the box's bins and the 3×3 bins around the
// point, those only when they are on hand (RAM or the disk cache — nothing is built, queued or fetched for
// this); the national sample (in RAM, mask cached per expression) when none of them holds a match.
func neFilterNearest(expr *neFiltExpr, bins []neFilterViewBin, lon, lat float64) map[string]interface{} {
	fr := &neGlyphFrame
	type cand struct {
		b  *neFidxBin
		k  int
		d2 float64
	}
	best := cand{d2: math.Inf(1)}
	kx := math.Cos(lat * math.Pi / 180)
	scan := func(b *neFidxBin, m []uint8) {
		for k := 0; k < b.N; k++ {
			if m[k] == 0 {
				continue
			}
			x, y := b.pos(k)
			dx := (((x-neGlyphPad)/fr.scale+fr.minx)/fr.kx - lon) * kx
			dy := -((y-neGlyphPad)/fr.scale + fr.miny) - lat
			if d2 := dx*dx + dy*dy; d2 < best.d2 {
				best = cand{b, k, d2}
			}
		}
	}
	seen := map[[2]int]bool{}
	for _, vb := range bins {
		seen[[2]int{vb.i, vb.j}] = true
		scan(vb.bin, vb.m)
	}
	ci, cj := int(math.Floor(lon/neFidxBinDeg)), int(math.Floor(lat/neFidxBinDeg))
	for i := ci - 1; i <= ci+1; i++ {
		for j := cj - 1; j <= cj+1; j++ {
			if seen[[2]int{i, j}] {
				continue
			}
			if raw := neFidxOnHand(i, j); raw != nil {
				if b, err := neFidxDecode(raw); err == nil && b.N > 0 {
					scan(b, b.eval(expr))
				}
			}
		}
	}
	if best.b != nil {
		if oid, _, err := neParseCell(best.b.Hdr.Origin); err == nil {
			if id, ok := best.b.cell(h3.Cell(oid), best.k); ok {
				clon, clat := neCellCentre(id)
				m, deg := neFilterMetres(lon, lat, clon, clat)
				return map[string]interface{}{"lon": math.Round(clon*1e6) / 1e6, "lat": math.Round(clat*1e6) / 1e6, "m": math.Round(m), "deg": math.Round(deg)}
			}
		}
	}
	return neFilterNearestSample(expr, lon, lat)
}

// neFilterNearestSample — the closest res-9 parent holding a matching sample row (approx: 1 cell in 49 is looked at).
func neFilterNearestSample(expr *neFiltExpr, lon, lat float64) map[string]interface{} {
	sp := neSampGet()
	if sp == nil || len(expr.Groups) == 0 {
		return nil
	}
	mask := sp.mask(expr)
	kx := math.Cos(lat * math.Pi / 180)
	bi, bd := -1, math.Inf(1)
	for i := range sp.ids9 {
		dx := (neSampLon(sp.lon9[i]) - lon) * kx
		dy := neSampLat(sp.lat9[i]) - lat
		d2 := dx*dx + dy*dy
		if d2 >= bd {
			continue
		}
		for k := sp.start9[i]; k < sp.start9[i+1]; k++ {
			if mask[k] != 0 {
				bi, bd = i, d2
				break
			}
		}
	}
	if bi < 0 {
		return nil
	}
	clon, clat := neSampLon(sp.lon9[bi]), neSampLat(sp.lat9[bi])
	m, deg := neFilterMetres(lon, lat, clon, clat)
	return map[string]interface{}{"lon": math.Round(clon*1e6) / 1e6, "lat": math.Round(clat*1e6) / 1e6, "m": math.Round(m), "deg": math.Round(deg), "approx": true}
}

// neFidxOnHand — a bin from the LRU or the disk cache, or nil: no build, no queue, no peer request.
func neFidxOnHand(i, j int) []byte {
	if bw, bs, be, bn := neFidxBox(i, j); be < 9.4 || bw > 17.3 || bn < 46.3 || bs > 49.1 {
		return nil
	}
	st := neFidxState(i, j)
	key := fmt.Sprintf("%d/%d/%s", i, j, st)
	if b, ok := neFidxLRU.get(key); ok {
		return b
	}
	if b := neFidxDiskRead(st, i, j); b != nil {
		neFidxLRU.put(key, b)
		return b
	}
	if b, _ := neFidxGetTH(i, j, st); b != nil {
		return b
	}
	b, _ := neFidxGetNoTH(i, j, st)
	return b
}
