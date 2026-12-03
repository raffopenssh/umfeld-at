// api_ne_glyph_area_ov.go — the overlay blocks of a SELECTION: `/api/v1/ne/glyph/area?u=…[&clip=][&f=]&ov=chg,dif,sub|subc[&t=][&raw=1]`.
//
// The in-view legend under a selection (a KG, an area, a combination — the find box's term) counted its
// profile bar and trees inside the selection, but the change / diff / subsidy blocks were still the tiles'
// sums of the whole view. With ov= the area answer carries those blocks' sums over the SAME cells as its
// figures — the selection, cut to the view by clip=, inside the filter when f= is set — in the tile
// header's grammar (api_ne_filter_ov.go), so the page feeds them to the parser it has.
//
// Cost: chg touches only changed cells of the KGs under the box; dif is one neCollect over the selection's
// cells and sub one walk of the subsidy bins — both only while the (clipped) selection spans at most
// neAreaOvMaxBins filter bins, beyond that the block is left out and the page says "whole view" for it.
// Answers are kept neAreaOvTTL (≤ neAreaOvMax); nothing is written.
package main

import (
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/uber/h3-go/v4"
)

const (
	neAreaOvMaxBins = 200
	neAreaOvMax     = 48
	neAreaOvTTL     = 5 * time.Minute
	neAreaOvJobs    = 3
)

type neAreaOvEnt struct {
	out map[string]string
	at  time.Time
}

var (
	neAreaOvMu   sync.Mutex
	neAreaOvMemo = map[string]neAreaOvEnt{}
	neAreaOvRun  = map[string]chan struct{}{}
)

// NEAreaOvStats — size line for /debug/inflight.
func NEAreaOvStats() map[string]interface{} {
	neAreaOvMu.Lock()
	defer neAreaOvMu.Unlock()
	return map[string]interface{}{"entries": len(neAreaOvMemo), "running": len(neAreaOvRun), "max": neAreaOvMax, "ttl_s": int(neAreaOvTTL.Seconds())}
}

// neAreaOvWait — neAreaOv off the request: a whole Gemeinde's diff reads a million rows (seconds). The
// handler waits d for it; past that it answers without the blocks (pending = true, the page asks again and
// shows the tiles' sums, headed "whole view", meanwhile). One pass per key, neAreaOvJobs at a time.
func neAreaOvWait(ov map[string]bool, u *neStatsUnit, expr *neFiltExpr, win neChangeWin, winS string, raw bool, d time.Duration) (map[string]string, bool) {
	key := neAreaOvKey(ov, u, expr, winS, raw)
	if key == "" {
		return nil, false
	}
	neAreaOvMu.Lock()
	if e, ok := neAreaOvMemo[key]; ok && time.Since(e.at) < neAreaOvTTL {
		neAreaOvMu.Unlock()
		return e.out, false
	}
	done := neAreaOvRun[key]
	if done == nil {
		if len(neAreaOvRun) >= neAreaOvJobs {
			neAreaOvMu.Unlock()
			return nil, true
		}
		done = make(chan struct{})
		neAreaOvRun[key] = done
		go func() {
			defer func() {
				_ = recover()
				neAreaOvMu.Lock()
				delete(neAreaOvRun, key)
				neAreaOvMu.Unlock()
				close(done)
			}()
			neAreaOv(ov, u, expr, win, winS, raw)
		}()
	}
	neAreaOvMu.Unlock()
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-done:
		neAreaOvMu.Lock()
		e, ok := neAreaOvMemo[key]
		neAreaOvMu.Unlock()
		if ok {
			return e.out, false
		}
		return nil, true // a bin is still building: ask again
	case <-t.C:
		return nil, true
	}
}

func neAreaOvKey(ov map[string]bool, u *neStatsUnit, expr *neFiltExpr, winS string, raw bool) string {
	names := make([]string, 0, len(ov))
	for k := range ov {
		if k != "rd" {
			names = append(names, k)
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	canon := ""
	if expr != nil {
		canon = expr.Canonical()
	}
	key := u.kind + "/" + u.key + "|" + canon + "|" + strings.Join(names, ",") + "|" + winS
	if raw {
		key += "|raw"
	}
	return key
}

// neAreaOv — the overlay sums of unit u (∧ expr). A block that cannot be counted for the selection is absent.
func neAreaOv(ov map[string]bool, u *neStatsUnit, expr *neFiltExpr, win neChangeWin, winS string, raw bool) map[string]string {
	names := make([]string, 0, len(ov))
	for k := range ov {
		if k != "rd" { // roads are lines of the box, never a selection's
			names = append(names, k)
		}
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	canon := ""
	if expr != nil {
		canon = expr.Canonical()
	}
	key := u.kind + "/" + u.key + "|" + canon + "|" + strings.Join(names, ",") + "|" + winS
	if raw {
		key += "|raw"
	}
	neAreaOvMu.Lock()
	if e, ok := neAreaOvMemo[key]; ok && time.Since(e.at) < neAreaOvTTL {
		neAreaOvMu.Unlock()
		return e.out
	}
	neAreaOvMu.Unlock()

	b := u.bbox
	stamp := time.Now().UnixNano()
	flt := neFltMatcherFor(expr, stamp)
	sel := func(id uint64) bool {
		lon, lat := neCellCentre(id)
		if u.member(id, lon, lat) <= 0 {
			return false
		}
		return flt == nil || flt.match(id, lon, lat) == 1
	}
	want := map[string]bool{}
	for _, k := range names {
		want[k] = true
	}
	// the selection's cells, from the filter bins under its box — for the diff (rows are read per cell)
	// and as the subsidy block's "land"; too wide a box: those two blocks are left to the tiles
	var ids []uint64
	partial := false
	if want["dif"] || want["sub"] || want["subc"] {
		i0, i1 := int(math.Floor(b[0]/neFidxBinDeg)), int(math.Floor((b[2]-1e-9)/neFidxBinDeg))
		j0, j1 := int(math.Floor(b[1]/neFidxBinDeg)), int(math.Floor((b[3]-1e-9)/neFidxBinDeg))
		if (i1-i0+1)*(j1-j0+1) > neAreaOvMaxBins {
			delete(want, "dif")
			delete(want, "sub")
			delete(want, "subc")
		} else {
			for i := i0; i <= i1 && !partial; i++ {
				for j := j0; j <= j1; j++ {
					raw, _, ok := neFidxPeek(i, j, stamp)
					if !ok {
						partial = true
						break
					}
					if raw == nil {
						continue
					}
					bin, err := neFidxDecode(raw)
					if err != nil {
						continue
					}
					oid, _, err := neParseCell(bin.Hdr.Origin)
					if err != nil {
						continue
					}
					var mask []uint8
					if expr != nil {
						mask = bin.eval(expr)
					}
					for k := 0; k < bin.N; k++ {
						if mask != nil && mask[k] == 0 {
							continue
						}
						id, ok := bin.cell(h3.Cell(oid), k)
						if !ok || !lon0(id, b[0], b[1], b[2], b[3]) {
							continue
						}
						if lon, lat := neCellCentre(id); u.member(id, lon, lat) > 0 {
							ids = append(ids, id)
						}
					}
				}
			}
			if partial { // a bin is still being built: no figure rather than a short one
				delete(want, "dif")
				delete(want, "sub")
				delete(want, "subc")
			}
		}
	}
	var out map[string]string
	if len(want) == 0 {
		if partial {
			return nil
		}
		out = map[string]string{} // too wide for a pass: said once, kept — the tiles' sums stand
	} else {
		out = neFilterOvIn(want, expr, ids, b[0], b[1], b[2], b[3], win, raw, sel, len(ids))
	}
	if flt != nil && flt.Pending > 0 {
		partial = true
	}
	if !partial {
		neAreaOvMu.Lock()
		if len(neAreaOvMemo) >= neAreaOvMax {
			old := ""
			for k, v := range neAreaOvMemo {
				if old == "" || v.at.Before(neAreaOvMemo[old].at) {
					old = k
				}
			}
			delete(neAreaOvMemo, old)
		}
		neAreaOvMemo[key] = neAreaOvEnt{out, time.Now()}
		neAreaOvMu.Unlock()
	}
	return out
}
