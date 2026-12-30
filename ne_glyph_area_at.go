// ne_glyph_area_at.go — the result block for the whole country: GET /api/v1/ne/glyph/area?u=at[&f=<expr>]
//
// The same figures a selection or a frame gets (neStatsFigures), folded from the national 1-in-49 sample
// (ne_mvt_samp.go) in memory: no bins are read, no count is waited for, no key is asked. It walks the sampled
// cells of the hexagons the overview draws (sp.fold7's), so its counts are the ones the filter row sums far out.
// Kept per sample state × expression in the cache of the national spikes and computed under their bound
// (neHotAtSem): one filter over all of Austria asks both.
//
// Docs: docs/ne-glyph.md §Where the matches are, "All of Austria".
package main

import (
	"encoding/json"
	"net/url"
	"time"

	"github.com/uber/h3-go/v4"
)

// each7 — every sampled cell under the hexagons of the glyph frame, with the hectares of one cell there (a res-7
// hexagon's area over its 7^5 cells: H3 cells of one hexagon differ by far less than the sample does).
func (s *neSamp) each7(do func(k int, ha float64)) {
	const per = 7 * 7 * 7 * 7 * 7
	last, in, ha := uint64(0), false, 0.0
	for i, id := range s.ids9 {
		if p7 := neH3ParentFast(id, 7); i == 0 || p7 != last {
			last = p7
			if _, in = neGlyphFrame.index[p7]; in {
				a, _ := h3.CellAreaM2(h3.Cell(p7))
				ha = a / per / 1e4
			}
		}
		if !in {
			continue
		}
		for k := s.start9[i]; k < s.start9[i+1]; k++ {
			do(int(k), ha)
		}
	}
}

func neGlyphAreaAt(q url.Values) *neAreaAnswer {
	if q.Get("clip") != "" {
		return &neAreaAnswer{code: 400, msg: "u=at takes no clip="}
	}
	var expr *neFiltExpr
	if fs := q.Get("f"); fs != "" && len(fs) <= 1024 {
		if x := neFiltParse(fs); x != nil && !x.empty() {
			expr = x
		}
	}
	sp := neSampGet()
	if err := neGlyphLoadFrame(); err != nil || sp == nil {
		return &neAreaAnswer{code: 503, msg: "national sample not built yet"}
	}
	ok := func(out map[string]interface{}) *neAreaAnswer {
		return &neAreaAnswer{code: 200, out: out, hdr: map[string]string{"Cache-Control": "public, max-age=600"}}
	}
	key := "area-at/" + sp.Hdr.State + "/"
	if expr != nil {
		key += expr.riskKey()
	}
	held := func() map[string]interface{} {
		var out map[string]interface{}
		if b, hit := neHotAtLRU.get(key); hit && json.Unmarshal(b, &out) == nil {
			return out
		}
		return nil
	}
	if out := held(); out != nil {
		return ok(out)
	}
	t := time.NewTimer(neHotAtWait)
	defer t.Stop()
	select {
	case neHotAtSem <- struct{}{}:
		defer func() { <-neHotAtSem }()
	case <-t.C:
		return &neAreaAnswer{code: 503, msg: "busy, try again"}
	}
	if out := held(); out != nil {
		return ok(out)
	}
	out := neGlyphAreaAtOf(sp, expr)
	if b, err := json.Marshal(out); err == nil {
		neHotAtLRU.put(key, b)
	}
	return ok(out)
}

// neGlyphAreaAtOf — the answer itself, over one sample.
func neGlyphAreaAtOf(sp *neSamp, expr *neFiltExpr) map[string]interface{} {
	u := &neStatsUnit{kind: "country", key: "at", name: "Austria"}
	acc, _ := neStatsSample(sp, u, expr)
	f := neStatsFigures(u, acc, expr != nil)
	if sn := neStandsGet(); sn != nil && expr != nil && sn.Total.Trees > 0 {
		f["unit_trees_n"] = sn.Total.Trees // every tree top is counted: the total the filter row says, not the sample's
	}
	return map[string]interface{}{"pending": false, "national": true, "kind": u.kind, "key": u.key, "name": u.name,
		"area_ha": f["area_ha"], "cells_n": acc.match, "approx": true, "sample": neSampK, "complete": true, "figures": f}
}
