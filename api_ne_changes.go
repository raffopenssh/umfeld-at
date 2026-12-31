// api_ne_changes.go — what changed inside or near an area (docs/ne-change.md §6f):
//
//	GET /ne/changes?adm=|sel=|kg=|gemeinde= [&near=0..15000][&since=][&status=][&min_m2=][&limit=][&cursor=]
//	    one row per run of touching changed cells, nearest first
//	GET /ne/stats?adm=|sel=   the change{} block of any outline (neChgAreaStats; called by handleNEChangeStats)
//
// Both read the table of ne_change_idx.go against the area's outline, in a flight off the
// request: pending + job after neAreaWait. Dates say when a change was SEEN here.
package main

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/uber/h3-go/v4"
)

const (
	neChgNearMax   = 15000
	neChgLimit     = 200
	neChgLimitMax  = 1000
	neChgRowCells  = 400 // compacted ids listed per row; a larger run gives its count and box
	neChgOrAll     = " — or adm=at for the whole country"
	neChgAccepted  = "adm=<code>[,…] (Gemeinde, Bezirk, Land, protected area, Natura 2000 site, an upload's code), sel=<expression>, kg=<code>[,…], gemeinde=<code or name>"
	neChgSeenNote  = "dates say when a change was first seen in the register by our passes, not when anything was built; confirmed = seen twice, candidate = seen once"
	neChgMetresLat = 111195.0
)

var neChgCodeRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)

// neChgAreaTok — the area parameters as one selection token. at = the whole country (adm=at).
func neChgAreaTok(q url.Values) (tok string, at bool, msg string, code int) {
	if s := strings.TrimSpace(q.Get("sel")); s != "" {
		if q.Get("adm") != "" || q.Get("kg") != "" || q.Get("gemeinde") != "" {
			return "", false, "sel= stands alone: write the other areas into the expression", 400
		}
		runs, m := neSelParse(s)
		if m != "" {
			return "", false, m, 400
		}
		for _, r := range runs {
			for _, t := range r.toks {
				if m, c := neChgUpOK(t); m != "" {
					return "", false, m, c
				}
			}
		}
		return "sel=" + s, false, "", 0
	}
	var kgs, adm []string
	for _, k := range splitCSV(q.Get("kg")) {
		k = padKGCode(strings.TrimSpace(k))
		if !neKGRe.MatchString(k) {
			return "", false, "kg= takes 5-digit KG codes", 400
		}
		kgs = append(kgs, k)
	}
	if g := strings.TrimSpace(q.Get("gemeinde")); g != "" {
		if len(g) == 5 && isNumericCode(g) {
			adm = append(adm, g)
		} else {
			codes, _ := ResolveKGCodes(KGCodeFilter{Gemeinde: g})
			if len(codes) == 0 {
				return "", false, "no Gemeinde matches gemeinde=", 404
			}
			kgs = append(kgs, codes...)
		}
	}
	for _, c := range splitCSV(q.Get("adm")) {
		if c = strings.TrimSpace(c); strings.EqualFold(c, "at") {
			at = true
			continue
		}
		if !neChgCodeRe.MatchString(c) {
			return "", false, "not an area code: this route takes " + neChgAccepted, 400
		}
		if m, st := neChgUpOK(strings.ToLower(c)); m != "" {
			return "", false, m, st
		}
		adm = append(adm, c)
	}
	switch {
	case at && len(kgs)+len(adm) > 0:
		return "", false, "adm=at is the whole country: it takes no other area", 400
	case at:
		return "", true, "", 0
	case len(kgs)+len(adm) == 0:
		return "", false, "an area is required: " + neChgAccepted + neChgOrAll, 400
	case len(kgs)+len(adm) > neSelMaxAreas:
		return "", false, fmt.Sprintf("up to %d areas per call", neSelMaxAreas), 413
	}
	var p []string
	if len(kgs) > 0 {
		p = append(p, "kg="+strings.Join(kgs, ","))
	}
	if len(adm) > 0 {
		p = append(p, "adm="+strings.Join(adm, ","))
	}
	return strings.Join(p, ";"), false, "", 0
}

// neChgUpOK — an upload is looked up on every request: a removed one answers at once,
// whatever a flight still holds.
func neChgUpOK(c string) (string, int) {
	if !neUpIsCode(c) {
		return "", 0
	}
	if rec, st, m := neUpLookup(c); rec == nil {
		return m, st
	}
	return "", 0
}

// ── the outline ──────────────────────────────────────────────────────────────

const neChgSegBlock = 32

// neChgOutline — inside test and distance in metres to the edge. Edges stand in ring
// order, so a block of consecutive ones has a small box: most are skipped unread.
type neChgOutline struct {
	in   []func(x, y float64) bool
	box  [4]float64 // degrees
	kx   float64
	seg  [][4]float64 // metres
	bbox [][4]float64 // per block of neChgSegBlock
}

func neChgOutlineOf(tok string) (*neChgOutline, string) {
	pieces, _, _, msg := neVeilSelection(tok)
	if pieces == nil {
		return nil, msg
	}
	if o := neChgOutlineFrom(pieces); o != nil {
		return o, ""
	}
	return nil, "this area has no outline"
}

func neChgOutlineFrom(pieces []*neVeilPiece) *neChgOutline {
	o := &neChgOutline{box: [4]float64{180, 90, -180, -90}}
	var rings []neVeilRing
	for _, p := range pieces {
		for _, poly := range p.mp {
			if len(poly) == 0 {
				continue
			}
			rings = append(rings, poly...)
			o.in = append(o.in, neRingsIn([][][2]float64(poly)))
		}
	}
	for _, r := range rings {
		for _, p := range r {
			o.box = [4]float64{math.Min(o.box[0], p[0]), math.Min(o.box[1], p[1]), math.Max(o.box[2], p[0]), math.Max(o.box[3], p[1])}
		}
	}
	if len(rings) == 0 || o.box[0] > o.box[2] {
		return nil
	}
	o.kx = neChgMetresLat * math.Cos((o.box[1]+o.box[3])/2*math.Pi/180)
	for _, r := range rings {
		for i, n := 0, len(r); i < n; i++ {
			a, b := r[i], r[(i+1)%n]
			o.seg = append(o.seg, [4]float64{a[0] * o.kx, a[1] * neChgMetresLat, b[0] * o.kx, b[1] * neChgMetresLat})
		}
	}
	for i := 0; i < len(o.seg); i += neChgSegBlock {
		b := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
		for _, s := range o.seg[i:min(i+neChgSegBlock, len(o.seg))] {
			b = [4]float64{min(b[0], s[0], s[2]), min(b[1], s[1], s[3]), max(b[2], s[0], s[2]), max(b[3], s[1], s[3])}
		}
		o.bbox = append(o.bbox, b)
	}
	return o
}

func (o *neChgOutline) inside(lon, lat float64) bool {
	if lon < o.box[0] || lon > o.box[2] || lat < o.box[1] || lat > o.box[3] {
		return false
	}
	for _, in := range o.in {
		if in(lon, lat) {
			return true
		}
	}
	return false
}

// dist — metres from an outside point to the edge; +Inf when not under lim.
func (o *neChgOutline) dist(lon, lat, lim float64) float64 {
	x, y, best := lon*o.kx, lat*neChgMetresLat, lim*lim
	hit := false
	for i, b := range o.bbox {
		dx, dy := max(b[0]-x, 0, x-b[2]), max(b[1]-y, 0, y-b[3])
		if dx*dx+dy*dy > best {
			continue
		}
		for _, s := range o.seg[i*neChgSegBlock : min((i+1)*neChgSegBlock, len(o.seg))] {
			ux, uy, vx, vy := s[2]-s[0], s[3]-s[1], x-s[0], y-s[1]
			t := 0.0
			if l := ux*ux + uy*uy; l > 0 {
				t = max(0, min(1, (vx*ux+vy*uy)/l))
			}
			ex, ey := vx-t*ux, vy-t*uy
			if d := ex*ex + ey*ey; d <= best {
				best, hit = d, true
			}
		}
	}
	if !hit {
		return math.Inf(1)
	}
	return math.Sqrt(best)
}

// ── the join ─────────────────────────────────────────────────────────────────

type neChgHit struct {
	run    int32
	dist   int32 // m, 0 = a cell inside
	inside int32 // cells inside
}

// neChgJoin — the runs with a cell inside the outline or within near metres of it, nearest first.
func neChgJoin(x *neChgIdx, o *neChgOutline, near float64) []neChgHit {
	hits := []neChgHit{}
	if o == nil { // the country
		for i := range x.runs {
			hits = append(hits, neChgHit{run: int32(i), inside: x.runs[i].n})
		}
		return hits
	}
	px, py := near/o.kx+1e-4, near/neChgMetresLat+1e-4
	for i := range x.runs {
		r := &x.runs[i]
		if float64(r.box[2])/1e6 < o.box[0]-px || float64(r.box[0])/1e6 > o.box[2]+px || float64(r.box[3])/1e6 < o.box[1]-py || float64(r.box[1])/1e6 > o.box[3]+py {
			continue
		}
		h := neChgHit{run: int32(i)}
		best := math.Inf(1)
		for _, k := range x.runCells[r.at : r.at+r.n] {
			lon, lat := x.cells[k].pos()
			if o.inside(lon, lat) {
				h.inside++
				best = 0
			} else if near > 0 && best > 0 {
				best = min(best, o.dist(lon, lat, min(best, near)))
			}
		}
		if math.IsInf(best, 1) {
			continue
		}
		if h.dist = int32(math.Round(best)); h.inside == 0 && h.dist == 0 {
			h.dist = 1 // 0 means inside
		}
		hits = append(hits, h)
	}
	sort.Slice(hits, func(a, b int) bool {
		if hits[a].dist != hits[b].dist {
			return hits[a].dist < hits[b].dist
		}
		return x.runs[hits[a].run].id < x.runs[hits[b].run].id
	})
	return hits
}

func neChgGroups(v *[9]int32) map[string]int32 {
	out := map[string]int32{}
	for j, m := range v {
		if m != 0 {
			out[neGroupNames[j]] = m
		}
	}
	return out
}

func (r *neChgRun) status() string {
	switch {
	case r.cand == 0:
		return "confirmed"
	case r.conf == 0:
		return "candidate"
	}
	return "mixed"
}

func (x *neChgIdx) row(h neChgHit) map[string]interface{} {
	r := &x.runs[h.run]
	out := map[string]interface{}{
		"id": neCellHex(r.id), "centre": map[string]float64{"lon": float64(r.lon) / 1e6, "lat": float64(r.lat) / 1e6},
		"bbox":    []float64{float64(r.box[0]) / 1e6, float64(r.box[1]) / 1e6, float64(r.box[2]) / 1e6, float64(r.box[3]) / 1e6},
		"cells_n": r.n, "cells_inside": h.inside, "distance_m": h.dist,
		"status": r.status(), "confirmed_n": r.conf, "candidate_n": r.cand,
		"first_seen": neChgStamp(r.first), "last_change": neChgStamp(r.last), "last_confirmed": neChgStamp(r.seen),
		"moved_m2": r.moved, "d_lu_m2": neChgGroups(&r.dlu), "candidate_d_lu_m2": neChgGroups(&r.dcand),
		"d_str_cover_m2": r.cover, "candidate_d_str_cover_m2": r.coverCand, "d_str_n": r.dn,
	}
	if r.unk > 0 {
		out["unknown_n"] = r.unk
	}
	ids := make([]h3.Cell, 0, r.n)
	for _, k := range x.runCells[r.at : r.at+r.n] {
		ids = append(ids, h3.Cell(x.cells[k].id))
	}
	if c, err := h3.CompactCells(ids); err == nil && len(c) <= neChgRowCells {
		hx := make([]string, len(c))
		for i := range c {
			hx[i] = neCellHex(uint64(c[i]))
		}
		sort.Strings(hx)
		out["cells"] = hx
	} else {
		out["cells"] = nil
	}
	return out
}

// neChgFlight — run off the request, wait neAreaWait, answer pending or hand the result over.
func neChgFlight(w http.ResponseWriter, r *http.Request, key string, run func(p *neProg) *neAreaAnswer) *neAreaAnswer {
	j := neAreaFlight(key, run)
	if j == nil {
		w.Header().Set("Retry-After", "10")
		apiError(w, "busy — ask again shortly", 503)
		return nil
	}
	t := time.NewTimer(neAreaWait)
	defer t.Stop()
	select {
	case <-j.done:
	case <-r.Context().Done():
		return nil
	case <-t.C:
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, map[string]interface{}{"pending": true, "job": j.prog.snapshot()})
		return nil
	}
	if j.ans.code != 200 {
		if j.ans.code == 503 {
			w.Header().Set("Retry-After", "30")
		}
		apiError(w, j.ans.msg, j.ans.code)
		return nil
	}
	return j.ans
}

// neChgSeal — public answers for five minutes, an upload's for nobody else.
func neChgSeal(w http.ResponseWriter, tok string) {
	w.Header().Set("X-NE-Notice", NENotice())
	if neUpInHash(tok) {
		neUpPrivate(w)
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=300")
}

func handleNEChanges(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	for k := range q {
		switch k {
		case "adm", "sel", "kg", "gemeinde", "near", "since", "status", "min_m2", "limit", "cursor", "format", "lt", "key":
		default:
			apiError(w, "unknown parameter "+strconv.Quote(neUpRedact(k))+": takes "+neChgAccepted+", near= since= status= min_m2= limit= cursor=", 400)
			return
		}
	}
	tok, at, msg, code := neChgAreaTok(q)
	neChgSeal(w, q.Encode())
	if msg != "" {
		w.Header().Set("Cache-Control", "no-store")
		apiError(w, msg, code)
		return
	}
	num := func(k string, def, lo, hi int) (int, bool) {
		s := q.Get(k)
		if s == "" {
			return def, true
		}
		v, err := strconv.Atoi(s)
		if err != nil || v < lo || v > hi {
			apiError(w, fmt.Sprintf("%s= takes a whole number %d..%d", k, lo, hi), 400)
			return 0, false
		}
		return v, true
	}
	near, ok1 := num("near", 0, 0, neChgNearMax)
	if !ok1 {
		return
	}
	minM2, ok2 := num("min_m2", 0, 0, 1<<30)
	if !ok2 {
		return
	}
	limit, ok3 := num("limit", neChgLimit, 1, neChgLimitMax)
	if !ok3 {
		return
	}
	var since uint32
	if s := q.Get("since"); s != "" {
		if since = neChgTime(s); since == 0 {
			apiError(w, "since= takes a date (2026-10-01) or an RFC 3339 time", 400)
			return
		}
	}
	status := q.Get("status")
	switch status {
	case "", "confirmed", "candidate", "mixed":
	default:
		apiError(w, "status= confirmed | candidate | mixed", 400)
		return
	}
	curD, curID := int32(-1), uint64(0)
	if s := q.Get("cursor"); s != "" {
		a, b, _ := strings.Cut(s, ".")
		d, err := strconv.Atoi(a)
		id, _, err2 := neParseCell(b)
		if err != nil || err2 != nil || d < 0 || d > neChgNearMax+1 {
			apiError(w, "cursor= is the next_cursor of an answer", 400)
			return
		}
		curD, curID = int32(d), id
	}
	key := fmt.Sprintf("changes/%v/%d/%s", at, near, tok)
	ans := neChgFlight(w, r, key, func(p *neProg) *neAreaAnswer {
		var o *neChgOutline
		if !at {
			var m string
			if o, m = neChgOutlineOf(tok); o == nil {
				return &neAreaAnswer{code: 404, msg: m}
			}
		}
		x := neChgGet(p)
		return &neAreaAnswer{code: 200, out: map[string]interface{}{"x": x, "hits": neChgJoin(x, o, float64(near))}}
	})
	if ans == nil {
		return
	}
	x, hits := ans.out["x"].(*neChgIdx), ans.out["hits"].([]neChgHit)
	rows := []map[string]interface{}{}
	total, inside, next := 0, 0, ""
	by := map[string]int{"confirmed": 0, "candidate": 0, "mixed": 0}
	for _, h := range hits {
		run := &x.runs[h.run]
		if run.last < since || int(run.moved) < minM2 {
			continue
		}
		st := run.status()
		if (status == "confirmed" && run.conf == 0) || (status == "candidate" && run.cand == 0) || (status == "mixed" && st != "mixed") {
			continue
		}
		total++
		by[st]++
		if h.dist == 0 {
			inside++
		}
		if h.dist < curD || (h.dist == curD && run.id <= curID) {
			continue
		}
		if len(rows) == limit {
			if next == "" {
				next = "more"
			}
			continue
		}
		rows = append(rows, x.row(h))
	}
	out := map[string]interface{}{"pending": false, "total": total, "inside": inside, "by_status": by, "near_m": near, "count": len(rows), "changes": rows,
		"as_of": neChgStamp(x.asOf), "groups": neGroupNames, "unit": "m²", "note": neChgSeenNote, "notice": NENotice()}
	if next != "" {
		last := rows[len(rows)-1]
		out["next_cursor"] = fmt.Sprintf("%d.%s", last["distance_m"], last["id"])
	}
	if x.partial {
		out["partial"] = true
	}
	writeJSON(w, 200, out)
}

// neChgAreaStats — /ne/stats for an outline: the counted cells whose centre lies inside, each once.
func neChgAreaStats(w http.ResponseWriter, r *http.Request, tok string) {
	neChgSeal(w, tok)
	ans := neChgFlight(w, r, "chgstats/"+tok, func(p *neProg) *neAreaAnswer {
		o, m := neChgOutlineOf(tok)
		if o == nil {
			return &neAreaAnswer{code: 404, msg: m}
		}
		x := neChgGet(p)
		tot := map[bool]*neChangeTotals{true: {}, false: {}}
		days := map[bool]map[string]*neChangeTotals{true: {}, false: {}}
		n := 0
		for _, i := range x.uniq {
			c := &x.cells[i]
			if lon, lat := c.pos(); !o.inside(lon, lat) {
				continue
			}
			n++
			add := func(conf bool, v *[9]int16, cover, dn int16, t uint32) {
				d := neCellDelta{Unknown: c.flags&neChgUnknown != 0, DCover: int(cover), DN: int(dn)}
				for j := range d.DLU {
					d.DLU[j] = int(v[j])
				}
				tot[conf].add(&d)
				day := time.Unix(int64(t), 0).UTC().Format("2006-01-02")
				if days[conf][day] == nil {
					days[conf][day] = &neChangeTotals{}
				}
				days[conf][day].add(&d)
			}
			if c.flags&neChgConf != 0 {
				add(true, &c.dlu, c.cover, c.dn, c.conf)
			}
			if c.flags&neChgCand != 0 {
				add(false, &c.cand, c.coverCand, 0, c.last)
			}
		}
		return &neAreaAnswer{code: 200, out: map[string]interface{}{"scope": "area", "area": neUpKeyOut(tok), "notice": NENotice(),
			"change": map[string]interface{}{"cells_changed": n, "confirmed": tot[true], "candidate": tot[false], "by_day": days[true], "candidate_by_day": days[false]},
			"unit":   "m²; confirmed = the new cell statistics were sighted twice, candidate = once",
			"note":   "changed cells whose centre lies inside the outline, each counted once; by_day = the day of a cell's latest sighting; qc counts are kept per KG (kg= / gemeinde=)"}}
	})
	if ans != nil {
		writeJSON(w, 200, ans.out)
	}
}
