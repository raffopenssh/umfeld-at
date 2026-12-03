package main

// Selection mask for the cell tiles — `u=<selection>` on
// /api/v1/ne/mvt/{z}/{x}/{y}.pbf (and mvt.json, the cell layer of mvt.qgs).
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
