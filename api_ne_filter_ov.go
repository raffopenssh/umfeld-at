// api_ne_filter_ov.go — the overlay blocks of the view's figures: `/api/v1/ne/filter?…&view=1&ov=chg,dif,rd,sub|subc`.
//
// The legend's change / diff / roads / subsidy blocks summed the X-NE-Tile headers of whole tiles, like the
// filter row did before view=1 (docs/ne-filter.md §13). With ov= the same answer carries, per overlay asked,
// the sums of the BOX in the tile header's own grammar (`chg=conf,cand;dlu=…;at=…`, `dif=…;cmp=…;als=…`,
// `rd=…;rdc=…;km=…`, `sub=…;cov=…;…;pn=…`) — the page feeds it to the parser it has for the tiles.
//
// Cost (one ask per settled view, the one the filter figures make anyway — no request of its own):
//
//	nothing is painted, nothing is written, no peer is asked for anything the view's tiles did not ask
//	chg   the KGs' change logs from the LRU the change tiles filled; only changed cells are touched
//	dif   one neCollect over the box's cells (the bins' own cell list — no H3 fill)
//	rd    one R-tree query, lengths clipped to the box
//	sub   the bins of the box from the block cache the subsidy tiles filled
//
// Membership is the exact H3 centre in the half-open box, every cell once (invariant 7b). &t= is the change
// window, &raw=1 the uncorroborated diff kinds, f= veils the change cells exactly as the change tile does.
package main

import (
	"math"
	"strings"
	"time"
)

const neFilterOvMax = 4

// neFilterOvParse — ov=chg,dif,rd,sub|subc → the set asked (unknown names are dropped).
func neFilterOvParse(s string) map[string]bool {
	if s == "" {
		return nil
	}
	out := map[string]bool{}
	for _, v := range strings.Split(s, ",") {
		switch v {
		case "chg", "dif", "rd", "sub", "subc":
			if len(out) < neFilterOvMax {
				out[v] = true
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// neFiltUsesChg — the expression has a change term: only then does the change layer follow the veil
// (the page's fltUsesChg, the change tile's &f=).
func neFiltUsesChg(e *neFiltExpr) bool {
	for _, g := range e.Groups {
		for _, t := range g {
			if t.F == "chg" {
				return true
			}
		}
	}
	return false
}

// neFilterViewOv — the overlay sums of the box. ids = the box's cells (exact centre inside), from the bins.
func neFilterViewOv(ov map[string]bool, expr *neFiltExpr, ids []uint64, w, s, e, n float64, win neChangeWin, raw bool) map[string]string {
	return neFilterOvIn(ov, expr, ids, w, s, e, n, win, raw, nil, 0)
}

// neFilterOvIn — neFilterViewOv with a membership test on top of the box (sel: a selection, already
// inside its filter — api_ne_glyph_area_ov.go; nil = the box alone). Under sel the Schlag outlines are
// not counted (they are cut by the box, not by a selection): the subsidy block reads per cell.
func neFilterOvIn(ov map[string]bool, expr *neFiltExpr, ids []uint64, w, s, e, n float64, win neChangeWin, raw bool, sel func(id uint64) bool, selN int) map[string]string {
	out := map[string]string{}
	in := func(id uint64) bool { return lon0(id, w, s, e, n) && (sel == nil || sel(id)) }
	var kgs []string
	if ov["chg"] || ov["dif"] {
		kgs = KGCodesInBBoxMem(w, s, e, n)
	}
	if ov["chg"] {
		var m neGlyphTileMeta
		m.win = win
		if sel == nil && expr != nil && neFiltUsesChg(expr) {
			m.flt = neFltMatcherFor(expr, time.Now().UnixNano())
		}
		seen := map[uint64]bool{}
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
				if seen[id] || cu.Share < 128 || (!cu.Confirmed && !cu.Candidate) || !in(id) {
					continue
				}
				seen[id] = true
				if m.flt != nil {
					if lon, lat := neCellCentre(id); m.flt.match(id, lon, lat) == 0 {
						continue
					}
				}
				neGlyphChgCount(&m, id, cu)
			}
		}
		out["chg"] = strings.TrimPrefix(m.chgString(), ";")
	}
	if ov["dif"] {
		var m neGlyphTileMeta
		m.dif.raw = raw
		m.dif.epoch(kgs)
		if len(ids) > 0 {
			res := neCollect(nil, ids, []string{"lu", "obs"}, &neReq{public: false, format: "bin", bevFirst: true})
			if lay := neObsLayout(res.obsFlds, res.obsRec); lay != nil {
				als := neAlsGateGet()
				for k, id := range res.ids {
					row, lu := res.obs[k], res.lu[k]
					if row == nil || len(row) != lay.rowBytes || len(lu) < 30 || neDifStatus(lu, row, lay) != "" {
						continue
					}
					m.dif.cmp++
					if kind := neDifKind(lu, row, lay, raw, als.is(id)); kind != neDifKindNone {
						m.dif.kinds[kind]++
					}
				}
			}
		}
		out["dif"] = strings.TrimPrefix(m.dif.String(), ";")
	}
	if ov["rd"] {
		var m neGlyphRoadsMeta
		// a frame only for the query margin (6 px of 4096: next to nothing) and the LOD's class cut (near: every class)
		g := neGlyphTileGeom{lod: neGlyphLODs[0], pw: 4096, ph: 4096}
		neRoadLoad(&g, w, s, e, n, &m)
		out["rd"] = strings.TrimPrefix(m.String(), ";")
	}
	if ov["sub"] || ov["subc"] {
		var m neGlyphSubMeta
		if neFilterOvSub(&m, w, s, e, n, sel, selN) {
			out["sub"] = strings.TrimPrefix(m.String(), ";")
		} else {
			out["sub"] = "sub=0;down=1"
		}
	}
	return out
}

// neFilterOvSub — the subsidy sums of the box from the bins that touch it (block cache; the view's subsidy
// tiles fetched the same blocks). false = the peer does not answer.
func neFilterOvSub(m *neGlyphSubMeta, w, s, e, n float64, sel func(id uint64) bool, selN int) bool {
	i0, i1 := int(math.Floor(w/neSubBinDeg)), int(math.Floor((e-1e-9)/neSubBinDeg))
	j0, j1 := int(math.Floor(s/neSubBinDeg)), int(math.Floor((n-1e-9)/neSubBinDeg))
	m.cells = neBoxCellCount(w, s, e, n)
	if sel != nil {
		m.cells = selN // the selection's own cells are the land the share is of
	}
	var pbins []neSubPolyBin
	polys := sel == nil
	for i := i0; i <= i1; i++ {
		for j := j0; j <= j1; j++ {
			bin, err := neSubBinAt(i, j, false)
			if err != nil {
				return false
			}
			m.year, m.prev, m.rel = bin.Year, bin.Prev, bin.Release
			for k, id := range bin.Cells {
				if (bin.Cov[k] == 0 && bin.Chg[k] != 5) || !lon0(id, w, s, e, n) || (sel != nil && !sel(id)) {
					continue
				}
				neSubSum(m, bin, k)
			}
			if polys {
				if p, err := neSubPolyAt(i, j, false); err == nil {
					pbins = append(pbins, neSubPolyBin{i, j, p})
				} else {
					polys = false
				}
			}
		}
	}
	if polys {
		neSubPolyCount(pbins, w, s, e, n, m)
	}
	return true
}
