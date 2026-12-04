package main

// Selection mask for the cell tiles — `u=<selection>` on
// /api/v1/ne/mvt/{z}/{x}/{y}.pbf (and mvt.json, the cell layer of mvt.qgs),
// on the companions that carry trees or cells (mvt/trees tiles, trees.geojson,
// mvt/ogc items, cells.geojson — neMVTTreeMask below) and in a PMTiles archive
// asked for by a unit (ne_mvt_jobs.go).
//
// The selection is the unit of /ne/stats/unit and of the page's legend
// (`kg=a,b;adm=c` · `adm=` · `sel=` — the unit tokens of a share hash): a
// tile then holds only the cells INSIDE it, by the same membership the table
// counts (AGENTS.md inv. 7b) — z 14–15 the cells themselves, z 12–13
// hexagons aggregated over the member cells, z 9–11 folded from the national
// 1-in-49 sample (approx). Combined with f= it is the selection inside the
// filter: what the map shows un-veiled, what the legend's bars count.
//
// Nothing is stored: a mask is the unit's membership function, resolved once
// and kept for a few minutes (≤ neMVTMaskMax units; a unit pins its KGs'
// declared views while it is here). Tiles are cached under the unit's key.

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type neMVTMask struct {
	key, name string
	bbox      [4]float64
	member    func(id uint64, lon, lat float64) float64
	at        time.Time
}

const (
	neMVTMaskMax = 12
	neMVTMaskTTL = 10 * time.Minute
)

var (
	neMVTMaskMu sync.Mutex
	neMVTMasks  = map[string]*neMVTMask{}
)

// neMVTMaskDrop — forget the masks that name one of these upload codes (renamed).
func neMVTMaskDrop(codes []string) {
	neMVTMaskMu.Lock()
	defer neMVTMaskMu.Unlock()
	for k := range neMVTMasks {
		for _, c := range codes {
			if strings.Contains(k, c) {
				delete(neMVTMasks, k)
				break
			}
		}
	}
}

// in — the cell belongs to the selection (nil mask: every cell does).
func (m *neMVTMask) in(id uint64) bool {
	if m == nil {
		return true
	}
	lon, lat := neCellCentre(id)
	if lon < m.bbox[0]-0.001 || lon > m.bbox[2]+0.001 || lat < m.bbox[1]-0.001 || lat > m.bbox[3]+0.001 {
		return false
	}
	return m.member(id, lon, lat) > 0
}

// neMVTMaskOf — u= → the mask (nil, "" when absent). The token is the unit
// part of a share hash; a filter or view state in it is ignored.
func neMVTMaskOf(u string) (*neMVTMask, string) {
	u = strings.TrimPrefix(strings.TrimSpace(u), "#")
	if u == "" {
		return nil, ""
	}
	if len(u) > 4096 {
		return nil, "u= too long"
	}
	neMVTMaskMu.Lock()
	if m := neMVTMasks[u]; m != nil && time.Since(m.at) < neMVTMaskTTL {
		neMVTMaskMu.Unlock()
		// a selection that names an upload lives only as long as its code: a revoked share link
		// or a deleted upload ends here at once, not when the cached mask expires
		for _, c := range neUpCodeAny.FindAllString(u, -1) {
			if neUpGet(c) == nil {
				neMVTMaskMu.Lock()
				delete(neMVTMasks, u)
				neMVTMaskMu.Unlock()
				return nil, "u=: this upload is gone"
			}
		}
		return m, ""
	}
	neMVTMaskMu.Unlock()
	units, msg, _ := neStatsUnits(url.Values{"share": {u}})
	if msg != "" {
		return nil, "u=: " + msg
	}
	tok := ""
	if len(units) == 1 {
		tok = neStatsUnitToken(units[0])
	}
	if tok == "" || units[0].kind == "h3" {
		return nil, "u= takes one selection: kg=…, adm=…, kg=…;adm=… or sel=…"
	}
	m := &neMVTMask{key: tok, name: units[0].name, bbox: units[0].bbox, member: units[0].member, at: time.Now()}
	neMVTMaskMu.Lock()
	if len(neMVTMasks) >= neMVTMaskMax {
		var old string
		for k, v := range neMVTMasks {
			if old == "" || v.at.Before(neMVTMasks[old].at) {
				old = k
			}
		}
		delete(neMVTMasks, old)
	}
	neMVTMasks[u] = m
	neMVTMaskMu.Unlock()
	return m, ""
}

// NEMVTMaskStats — size line for /debug/inflight.
func NEMVTMaskStats() map[string]interface{} {
	neMVTMaskMu.Lock()
	defer neMVTMaskMu.Unlock()
	return map[string]interface{}{"units": len(neMVTMasks), "max": neMVTMaskMax, "ttl_s": int(neMVTMaskTTL.Seconds())}
}

// apart — the box holds nothing of the selection (nil mask: never).
func (m *neMVTMask) apart(w, s, e, n float64) bool {
	return m != nil && (e < m.bbox[0]-0.001 || w > m.bbox[2]+0.001 || n < m.bbox[1]-0.001 || s > m.bbox[3]+0.001)
}

// neMVTTreeMask — the selection for TREES (mvt/trees tiles, trees.geojson,
// mvt/ogc items): a tree belongs when the res-12 cell its top stands in is a
// member — the cells the cell tiles hold and the unit stats count, so the
// crowns end where the cells do. One per request (the verdict per cell is
// remembered); nil = no selection, every tree belongs.
type neMVTTreeMask struct {
	m    *neMVTMask
	memo map[uint64]bool
}

func (m *neMVTMask) trees() *neMVTTreeMask {
	if m == nil {
		return nil
	}
	return &neMVTTreeMask{m: m, memo: map[uint64]bool{}}
}

func (t *neMVTTreeMask) in(lon, lat float64) bool {
	if t == nil {
		return true
	}
	id, err := neLatLngToCell(lon, lat, 12)
	if err != nil {
		return false
	}
	v, ok := t.memo[id]
	if !ok {
		v = t.m.in(id)
		t.memo[id] = v
	}
	return v
}

// neMVTMaskQ — the u= of a tree / cell companion request: mask, or the 400 written (ok=false).
// Read with neQuery: a selection holds ";" (kg=…;adm=…), which a hand-written URL may leave bare.
func neMVTMaskQ(w http.ResponseWriter, r *http.Request) (*neMVTMask, bool) {
	m, msg := neMVTMaskOf(neQuery(r).Get("u"))
	if msg != "" {
		apiError(w, msg, 400)
		return nil, false
	}
	return m, true
}
