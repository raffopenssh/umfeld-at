package main

// Selection expressions — areas combined with set operations, as ONE unit.
//
//	sel=<run>((.|-)<run>)*        run = <area>(,<area>)*      area = k<KG code> | <adm code>
//
//	,  union         (also + space ∪ |)
//	.  intersection  (also * ∩)
//	-  difference    (also − ∖ \)
//
// No brackets, one rule — the filter's (`a,b|c` = a and (b or c)): union binds
// tighter, the runs are then applied left to right. `sel=PG7Z1.61201` is a
// zone inside a Gemeinde, `sel=PG7-us_…` a park without an uploaded outline,
// `sel=61201,61207.AT2210000-k67401` two Gemeinden inside a site, less one KG.
// A single run is the plain combined unit (`kg=a,b;adm=c`), so every older
// link and memo key stays what it was.
//
// Nothing is built geometrically: a cell's weight is the runs' weights put
// through min (∩) and min(w, 1−v) (−) — KG cells keep their share, outline
// cells count by their centre — so the page, the export and the filter count
// the SAME cells (AGENTS.md inv. 7b).

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

type neSelRun struct {
	op   byte // 0 (first) · '.' · '-'
	toks []string
}

const neSelMaxAreas = 50

func neSelOp(r rune) byte {
	switch r {
	case ',', '+', ' ', '∪', '|':
		return ','
	case '.', '*', '∩':
		return '.'
	case '-', '−', '∖', '\\', '–':
		return '-'
	}
	return 0
}

// neSelParse — the expression as runs; atoms are canonical (`k` + 5 digits,
// adm codes upper case, upload codes lower case).
func neSelParse(s string) ([]neSelRun, string) {
	s = strings.TrimSpace(s)
	if len(s) > 4096 {
		return nil, "sel= too long"
	}
	var runs []neSelRun
	cur := neSelRun{}
	n := 0
	atom := func(a string) string {
		if a == "" {
			return "sel=: an area is missing between two operators"
		}
		l := strings.ToLower(a)
		switch {
		case len(l) >= 2 && len(l) <= 6 && l[0] == 'k' && isNumericCode(l[1:]):
			a = "k" + strings.Repeat("0", 6-len(l)) + l[1:]
		case neUpIsCode(l):
			a = l
		default:
			a = strings.ToUpper(a)
		}
		for _, t := range cur.toks {
			if t == a {
				return ""
			}
		}
		cur.toks = append(cur.toks, a)
		if n++; n > neSelMaxAreas {
			return fmt.Sprintf("sel= takes up to %d areas", neSelMaxAreas)
		}
		return ""
	}
	st := 0
	for i, r := range s {
		op := neSelOp(r)
		if op == 0 {
			if !(r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
				return nil, "sel=: areas are k<KG code> or an adm code, joined by , (union) . (intersection) - (difference)"
			}
			continue
		}
		if msg := atom(s[st:i]); msg != "" {
			return nil, msg
		}
		st = i + len(string(r))
		if op != ',' {
			runs = append(runs, cur)
			cur = neSelRun{op: op}
		}
	}
	if msg := atom(s[st:]); msg != "" {
		return nil, msg
	}
	runs = append(runs, cur)
	for i := range runs {
		sort.Strings(runs[i].toks)
	}
	return runs, ""
}

// neSelKey — the canonical expression (memo key, the unit's token).
func neSelKey(runs []neSelRun) string {
	var b strings.Builder
	for _, r := range runs {
		if r.op != 0 {
			b.WriteByte(r.op)
		}
		b.WriteString(strings.Join(r.toks, ","))
	}
	return b.String()
}

func neSelBoxCut(a, b [4]float64) ([4]float64, bool) {
	o := [4]float64{math.Max(a[0], b[0]), math.Max(a[1], b[1]), math.Min(a[2], b[2]), math.Min(a[3], b[3])}
	return o, o[0] < o[2] && o[1] < o[3]
}

// neSelPiece — a part of one cell: the share (in 255ths) a KG holds of it and
// the runs that KG belongs to (bit r = run r).
type neSelPiece struct {
	runs  uint64
	share int
}

// neSelIn — the expression over one piece: bit r of m = the piece is in run r.
func neSelIn(ops []byte, m uint64) bool {
	if m&1 == 0 {
		return false
	}
	for r := 1; r < len(ops); r++ {
		if in := m>>uint(r)&1 == 1; in != (ops[r] == '.') {
			return false
		}
	}
	return true
}

// neSelWeight — the weight of one cell, exact for fractional cells. The cell
// is taken apart the way the declared views hold it: one piece per KG with a
// share in it, and the rest. A KG piece is in a run when its KG is (or when
// the cell's centre lies in one of the run's outlines — outlines own whole
// cells); the rest only by outlines. The expression is asked per piece and
// the shares of the pieces that pass are summed — so A∩B + A−B = A to the
// last cell, a KG taken off its Gemeinde leaves exactly the Gemeinde's other
// KGs' shares of a border cell, and two different KGs never intersect.
func neSelWeight(ops []byte, pieces []neSelPiece, site uint64) float64 {
	w, used := 0, 0
	for _, p := range pieces {
		sh := p.share
		if used+sh > 255 {
			sh = 255 - used
		}
		used += sh
		if neSelIn(ops, p.runs|site) {
			w += sh
		}
	}
	if used < 255 && site&1 == 1 && neSelIn(ops, site) {
		w += 255 - used
	}
	return float64(w) / 255
}

// neStatsUnitSel — the unit of a selection expression.
func neStatsUnitSel(s string) (*neStatsUnit, string, int) {
	runs, msg := neSelParse(s)
	if msg != "" {
		return nil, msg, 400
	}
	parts := make([][]*neStatsUnit, len(runs))
	for i, r := range runs {
		for _, t := range r.toks {
			var u *neStatsUnit
			var msg string
			if t[0] == 'k' && len(t) == 6 && isNumericCode(t[1:]) {
				u, msg = neStatsUnitKG(t[1:])
			} else {
				u, msg = neStatsUnitAdm(t)
			}
			if u == nil {
				return nil, msg, 404
			}
			if u.kgs == nil && u.rings == nil {
				return nil, "sel= takes KGs and outlines (a " + u.kind + " does not combine)", 400
			}
			parts[i] = append(parts[i], u)
		}
	}
	return neSelCombine(runs, parts, nil)
}

// neSelCombine — the runs (each the union of its members) put through ∩ and −.
// kgSet builds the share rows of a KG list (nil = the declared views).
func neSelCombine(runs []neSelRun, parts [][]*neStatsUnit, kgSet func([]string) *neStatsKGSet) (*neStatsUnit, string, int) {
	gs := make([]*neStatsUnit, len(runs))
	names := make([]string, len(runs))
	for i, ms := range parts {
		var nm []string
		for _, u := range ms {
			if u.name != "" {
				nm = append(nm, u.name)
			} else {
				nm = append(nm, u.key)
			}
		}
		g := ms[0]
		if len(ms) > 1 {
			var msg string
			if g, msg = neStatsUnitSet(ms); g == nil {
				return nil, msg, 400
			}
		}
		if len(nm) > 3 {
			nm = append(nm[:2:2], fmt.Sprintf("%d more", len(nm)-2))
		}
		gs[i], names[i] = g, strings.Join(nm, " ∪ ")
	}
	if len(gs) == 1 {
		return gs[0], "", 0
	}
	u := &neStatsUnit{kind: "combined", key: "sel=" + neSelKey(runs), bbox: gs[0].bbox,
		note: "areas combined by set operations (∪ first, then ∩ and − left to right) — every cell once and in parts: a KG's share of a cell goes with that KG, outlines take whole cells by their centre"}
	name := names[0]
	for i := 1; i < len(gs); i++ {
		if runs[i].op == '.' {
			name += " ∩ " + names[i]
			b, ok := neSelBoxCut(u.bbox, gs[i].bbox)
			if !ok {
				return nil, "nothing left: " + names[i] + " does not meet the rest", 404
			}
			u.bbox = b
		} else {
			name += " − " + names[i]
		}
	}
	u.name = name
	boxes := gs[0].boxes
	if len(boxes) == 0 {
		boxes = [][4]float64{gs[0].bbox}
	}
	for _, b := range boxes {
		if o, ok := neSelBoxCut(b, u.bbox); ok {
			u.boxes = append(u.boxes, o)
		}
	}
	if len(u.boxes) == 0 {
		return nil, "nothing left: the areas do not meet", 404
	}
	// membership tables: every KG behind any run once, with the runs it is in; the outlines per run
	ops := make([]byte, len(runs))
	var kgs []string
	kgAt := map[string]int{}
	var kgRuns []uint64
	sites := make([][]*neStatsUnit, len(runs))
	for r, ms := range parts {
		ops[r] = runs[r].op
		for _, m := range ms {
			if m.rings != nil {
				sites[r] = append(sites[r], m)
				continue
			}
			for _, kg := range m.kgs {
				i, ok := kgAt[kg]
				if !ok {
					i = len(kgs)
					kgAt[kg] = i
					kgs = append(kgs, kg)
					kgRuns = append(kgRuns, 0)
				}
				kgRuns[i] |= 1 << uint(r)
			}
		}
	}
	if kgSet == nil {
		kgSet = neStatsKGSetOf
	}
	ks := kgSet(kgs)
	siteIn := func(r int, lon, lat float64) bool {
		for _, m := range sites[r] {
			if b := m.bbox; lon < b[0] || lon > b[2] || lat < b[1] || lat > b[3] {
				continue
			}
			if neStatsInRings(m.rings, lon, lat) {
				return true
			}
		}
		return false
	}
	u.member = func(id uint64, lon, lat float64) float64 {
		var buf [8]neSelPiece
		pieces := buf[:0]
		var site, any uint64
		if siteIn(0, lon, lat) {
			site = 1
		}
		any = site
		for i, rows := range ks.rows {
			if b := ks.boxes[i]; lon < b[0]-neStatsKGPad || lon > b[2]+neStatsKGPad || lat < b[1]-neStatsKGPad || lat > b[3]+neStatsKGPad {
				continue
			}
			lo, hi := 0, len(rows)/neLURowBytes
			for lo < hi {
				m := (lo + hi) / 2
				if neRowID(rows, m, neLURowBytes) < id {
					lo = m + 1
				} else {
					hi = m
				}
			}
			if lo < len(rows)/neLURowBytes && neRowID(rows, lo, neLURowBytes) == id {
				if sh := int(rows[lo*neLURowBytes+8]); sh > 0 {
					p := neSelPiece{kgRuns[ks.src[i]], sh}
					any |= p.runs
					pieces = append(pieces, p)
				}
			}
		}
		if any&1 == 0 { // not in the first run: nothing can bring it in
			return 0
		}
		for r := 1; r < len(sites); r++ {
			if len(sites[r]) > 0 && siteIn(r, lon, lat) {
				site |= 1 << uint(r)
			}
		}
		return neSelWeight(ops, pieces, site)
	}
	return u, "", 0
}
