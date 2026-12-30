// ne_tree_risk.go — which tree heights are uncertain. A height is the surface
// minus the terrain under the crown top; on a cliff that terrain is the foot
// of the rock, so a real 20 m tree reads 50 m. The observed-layer peer says
// which cells that concerns, by one rule document of a few KB:
//
//	GET /api/v1/trees/slope-risk
//	class of every tree in a cell, by its slope_p90 (our column sl90):
//	  ≥ high_from: high · ≥ medium_from: medium · else low · 255: not rated
//	then exceptions.rows [cell, tree_h, h_risk] — one entry of the cell's list,
//	then cells_released — high becomes low
//
// exceptions.min_height_m (0 = not sent) says the peer reads its steep trees
// on the 1 m terrain model, one by one: from that height on every tree that
// differs from its cell is an exception row, below it the cell's class is an
// ESTIMATE for the cell and is labelled so. What a single tree's class is
// (card, map, export) comes from its own h_risk at /trees/bbox, never from here.
//
// A `high` tree is a tree: it stays in every count, density, species figure
// and in the mean, and it stays on the map. Its HEIGHT is not used: not for
// the tallest, not in a height band, not for a height condition (ht, htmax,
// hc), not in a ranking. `hr=all` in a filter expression puts them back
// (the peer's include_high_risk=1).
//
// Applied where heights are READ, never baked in: bins, blocks, the national
// sample and the reports hold the peer's heights as delivered, so a new rule
// repaints (its hash is in the tile and count keys) and downloads nothing.
// The thresholds live only in the document; without one (a fresh machine
// before the first fetch) every height counts, as before.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uber/h3-go/v4"
)

const (
	neRiskEvery = 6 * time.Hour // conditional GET; the peer asks for "daily"
	neRiskMax   = 64 << 20      // a longer document is refused, never read in part
)

// neRiskExc — one entry of a cell's height list whose class differs from its cell's.
type neRiskExc struct {
	cell uint64
	h    byte // raw 0.5 m
	high bool
}

type neRiskRules struct {
	Rule                      string
	Unknown, Medium, HighFrom int
	MinH                      float64 // exceptions.min_height_m: the trees read one by one start here; 0 = none are
	exc                       map[uint64][]neRiskExc
	rel                       map[uint64]bool
	byBin                     map[[2]int][]uint64 // 0.025° box of the centre → cells named in exc or rel
	hash                      string
}

var (
	neRiskCur  atomic.Pointer[neRiskRules]
	neRiskMu   sync.Mutex // below
	neRiskTag  string
	neRiskLast string
	neRiskHTTP = &http.Client{Timeout: 30 * time.Second}
)

func neRiskPath() string { return filepath.Join(nePMTDir, "slope_risk.json") }

// neRiskHash — the rule's part of a key ("" without one).
func neRiskHash() string {
	if ru := neRiskCur.Load(); ru != nil {
		return ru.hash
	}
	return ""
}

func neRiskCell(v interface{}) (uint64, bool) {
	switch c := v.(type) {
	case string:
		id, err := strconv.ParseUint(c, 16, 64)
		return id, err == nil && h3.Cell(id).IsValid()
	case []interface{}:
		if len(c) > 0 {
			return neRiskCell(c[0])
		}
	}
	return 0, false
}

func neRiskIsHigh(v interface{}) (high, ok bool) {
	switch c := v.(type) {
	case string:
		return c == "high", c == "high" || c == "medium" || c == "low"
	case float64:
		return c == 2, c >= 0 && c <= 2
	}
	return false, false
}

// neRiskParse — the document. A field we do not know how to read is an error:
// the rule at hand stands rather than a half-understood one.
func neRiskParse(b []byte) (*neRiskRules, error) {
	var d struct {
		Rule    string `json:"rule"`
		Field   string `json:"field"`
		Unknown *int   `json:"unknown"`
		Medium  int    `json:"medium_from"`
		High    int    `json:"high_from"`
		Exc     struct {
			Fields []string        `json:"fields"`
			Rows   [][]interface{} `json:"rows"`
			MinH   *float64        `json:"min_height_m"`
		} `json:"exceptions"`
		Rel []interface{} `json:"cells_released"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	if d.Rule == "" || d.Field != "slope_p90" || d.High <= 0 || d.High > 90 || d.Medium <= 0 || d.Medium > d.High {
		return nil, fmt.Errorf("unexpected document: rule %q, field %q, medium_from %d, high_from %d", d.Rule, d.Field, d.Medium, d.High)
	}
	ru := &neRiskRules{Rule: d.Rule, Unknown: 255, Medium: d.Medium, HighFrom: d.High, exc: map[uint64][]neRiskExc{}, rel: map[uint64]bool{}, byBin: map[[2]int][]uint64{}}
	if d.Unknown != nil {
		ru.Unknown = *d.Unknown
	}
	if h := d.Exc.MinH; h != nil {
		if *h < 0 || *h > 127 {
			return nil, fmt.Errorf("exceptions.min_height_m %v", *h)
		}
		ru.MinH = *h
	}
	ic, ih, ir := 0, 1, 2
	for i, f := range d.Exc.Fields {
		switch f {
		case "cell":
			ic = i
		case "tree_h":
			ih = i
		case "h_risk":
			ir = i
		}
	}
	named := map[uint64]bool{}
	for _, r := range d.Exc.Rows {
		if len(r) <= max(ic, ih, ir) {
			return nil, fmt.Errorf("short exception row %v", r)
		}
		id, ok := neRiskCell(r[ic])
		h, okh := r[ih].(float64)
		hi, okr := neRiskIsHigh(r[ir])
		if !ok || !okh || !okr || h < 0 || h > 255 || h != math.Trunc(h) {
			return nil, fmt.Errorf("exception row %v", r)
		}
		ru.exc[id] = append(ru.exc[id], neRiskExc{cell: id, h: byte(h), high: hi})
		named[id] = true
	}
	for _, v := range d.Rel {
		id, ok := neRiskCell(v)
		if !ok {
			return nil, fmt.Errorf("released cell %v", v)
		}
		ru.rel[id] = true
		named[id] = true
	}
	ids := make([]uint64, 0, len(named))
	for id := range named {
		ids = append(ids, id)
	}
	sortU64(ids)
	hs := sha256.New()
	fmt.Fprintln(hs, ru.Rule, ru.Unknown, ru.Medium, ru.HighFrom)
	if ru.MinH > 0 {
		fmt.Fprintln(hs, "min", ru.MinH)
	}
	for _, id := range ids {
		lon, lat := neCellCentre(id)
		k := [2]int{int(math.Floor(lon / neFidxBinDeg)), int(math.Floor(lat / neFidxBinDeg))}
		ru.byBin[k] = append(ru.byBin[k], id)
		ex := ru.exc[id]
		sort.Slice(ex, func(a, b int) bool { return ex[a].h < ex[b].h || ex[a].h == ex[b].h && !ex[a].high && ex[b].high })
		fmt.Fprintln(hs, id, ex, ru.rel[id])
	}
	ru.hash = hex.EncodeToString(hs.Sum(nil))[:8]
	return ru, nil
}

// neRisk — the rule laid over one store of cells (a bin, the sample). nil =
// every height counts; every method takes a nil receiver.
type neRisk struct {
	ru        *neRiskRules // the rule it was laid from (the memo's validity)
	from, unk int
	sl, ht    []byte
	th        *neTreeH
	exc       map[int][]neRiskExc
	rel       map[int]bool
}

func neRiskOver(ru *neRiskRules, sl, ht []byte, th *neTreeH) *neRisk {
	return &neRisk{ru: ru, from: ru.HighFrom, unk: ru.Unknown, sl: sl, ht: ht, th: th}
}

// name — row k is a cell the document names.
func (r *neRisk) name(ru *neRiskRules, id uint64, k int) {
	if ru.rel[id] { // released after the exceptions: nothing in the cell stays high
		if r.rel == nil {
			r.rel = map[int]bool{}
		}
		r.rel[k] = true
		return
	}
	if ex := ru.exc[id]; len(ex) > 0 {
		if r.exc == nil {
			r.exc = map[int][]neRiskExc{}
		}
		r.exc[k] = ex
	}
}

// high — the cell's class: every tree in it stands on ground too steep for its height.
func (r *neRisk) high(k int) bool {
	if r == nil || k >= len(r.sl) {
		return false
	}
	v := int(r.sl[k])
	return v >= r.from && v != r.unk && !r.rel[k]
}

// list — the heights of cell k that count, ascending (a slice of the store's own list where nothing is left out).
func (r *neRisk) list(th *neTreeH, k int) []byte {
	l := th.H[th.Off[k]:th.Off[k+1]]
	if r == nil {
		return l
	}
	hi := r.high(k)
	ex := r.exc[k]
	if len(ex) == 0 {
		if hi {
			return nil
		}
		return l
	}
	out := make([]byte, 0, len(l))
	used := make([]bool, len(ex))
	for _, h := range l {
		cls := hi
		for q, e := range ex {
			if e.h == h && !used[q] {
				used[q], cls = true, e.high
				break
			}
		}
		if !cls {
			out = append(out, h)
		}
	}
	return out
}

// top — the tallest tree of cell k whose height counts, raw 0.5 m; 255 = none (or not known).
func (r *neRisk) top(k int) byte {
	if r == nil || k >= len(r.ht) {
		return 255
	}
	ex := r.exc[k]
	raw := r.ht[k]
	if len(ex) == 0 {
		if r.high(k) {
			return 255
		}
		return raw
	}
	if r.th != nil && r.th.n(k) > 0 {
		if l := r.list(r.th, k); len(l) > 0 {
			return l[len(l)-1]
		}
		return 255
	}
	if r.high(k) { // no list held: only the trees named as fine are known
		best := byte(255)
		for _, e := range ex {
			if !e.high && e.h <= neTreeHMax {
				best = e.h
			}
		}
		return best
	}
	for _, e := range ex {
		if e.high && e.h == raw {
			return 255
		}
	}
	return raw
}

// count — trees of cell k with lo ≤ h ≤ hi whose height counts.
func (r *neRisk) count(th *neTreeH, k, lo, hi int) int {
	if r == nil || len(r.exc[k]) == 0 {
		if r.high(k) {
			return 0
		}
		return th.count(k, lo, hi)
	}
	n := 0
	for _, h := range r.list(th, k) {
		if int(h) >= lo && int(h) <= hi {
			n++
		}
	}
	return n
}

// neRiskTermFn — a tree-height condition over the heights that count: `hc` skips
// cells of the class high; `htmax` and an open `ht` read the tallest that
// counts; an `ht` window reads the list that counts (= neFiltTermFn otherwise).
func neRiskTermFn(cols neFiltCols, fd *neFiltField, c []byte, r *neRisk, lo, hi int) func(int) bool {
	in := func(v int) bool { return v != fd.Nodata && v >= lo && v <= hi }
	if fd.colID() != "ht" {
		return func(k int) bool { return !r.high(k) && in(neFiltRaw(fd, c, k)) }
	}
	if fd.Lists && hi != math.MaxInt32 {
		if l, ok := cols.(neFiltTreeLists); ok {
			if th := l.treeH(); th != nil && len(th.Off) == cols.n()+1 {
				llo, lhi := max(lo, 1), min(hi, 254)
				return func(k int) bool { return in(int(r.top(k))) || r.count(th, k, llo, lhi) > 0 }
			}
		}
	}
	return func(k int) bool { return in(int(r.top(k))) }
}

// neFiltRisky — a store that can say which of its heights are uncertain.
type neFiltRisky interface{ risk() *neRisk }

func (b *neFidxBin) risk() *neRisk {
	if b.samp != nil {
		return b.samp.risk()
	}
	ru := neRiskCur.Load()
	if ru == nil {
		return nil
	}
	if r := b.rk.Load(); r != nil && r.ru == ru && r.th == b.TH {
		return r
	}
	r := b.riskLay(ru)
	b.rk.Store(r)
	return r
}

func (b *neFidxBin) riskLay(ru *neRiskRules) *neRisk {
	r := neRiskOver(ru, b.Cols["sl90"], b.Cols["ht"], b.TH)
	if len(ru.byBin) == 0 || b.Hdr.Origin == "" {
		return r
	}
	o, err := strconv.ParseUint(b.Hdr.Origin, 16, 64)
	if err != nil {
		return r
	}
	oij, err := h3.CellToLocalIJ(h3.Cell(o), h3.Cell(o))
	if err != nil {
		return r
	}
	i0, j0 := int(math.Round(b.Hdr.BBox[0]/neFidxBinDeg)), int(math.Round(b.Hdr.BBox[1]/neFidxBinDeg))
	for i := i0 - 1; i <= i0+1; i++ {
		for j := j0 - 1; j <= j0+1; j++ { // a cell on the edge may be filed next door: the lattice decides
			for _, id := range ru.byBin[[2]int{i, j}] {
				c, err := h3.CellToLocalIJ(h3.Cell(o), h3.Cell(id))
				if err != nil {
					continue
				}
				if k, ok := b.lattice()[ijKey(int32(c.I-oij.I), int32(c.J-oij.J))]; ok {
					r.name(ru, id, int(k))
				}
			}
		}
	}
	return r
}

func (s *neSamp) risk() *neRisk {
	ru := neRiskCur.Load()
	if ru == nil {
		return nil
	}
	if r := s.rk.Load(); r != nil && r.ru == ru && r.th == s.th {
		return r
	}
	r := neRiskOver(ru, s.cols["sl90"], s.cols["ht"], s.th)
	for _, ids := range ru.byBin {
		for _, id := range ids {
			if !neSampIsCentre(id) {
				continue
			}
			p := neH3ParentFast(id, 9)
			q := sort.Search(len(s.ids9), func(i int) bool { return s.ids9[i] >= p })
			if q == len(s.ids9) || s.ids9[q] != p {
				continue
			}
			for k := int(s.start9[q]); k < int(s.start9[q+1]); k++ {
				if neSampRowID(p, s.d10[k]) == id {
					r.name(ru, id, k)
				}
			}
		}
	}
	s.rk.Store(r)
	return r
}

// riskKey — the expression as a cache key: the canonical form and the height rule it was counted under.
// nil = no expression.
func (e *neFiltExpr) riskKey() string {
	canon := ""
	if e != nil {
		canon = e.Canonical()
	}
	return canon + "~r" + neRiskHash() + e.hmKey()
}

// neRiskOf — the store's rule for an expression: nil when it asks for every height (hr=all).
func neRiskOf(s neFiltRisky, e *neFiltExpr) *neRisk {
	if e != nil && e.HR {
		return nil
	}
	return s.risk()
}

// neRiskCatalogue — the rule for the page's Worker (/ne/filter/fields → height_risk):
// the same thresholds, the named cells by their centre.
func neRiskCatalogue() map[string]interface{} {
	ru := neRiskCur.Load()
	if ru == nil {
		return nil
	}
	if neGlyphLoadFrame() != nil {
		return nil
	}
	rows := [][]interface{}{} // [x, y (frame units), released, [[tree_h, high], …]]
	bins := make([][2]int, 0, len(ru.byBin))
	for k := range ru.byBin {
		bins = append(bins, k)
	}
	sort.Slice(bins, func(a, b int) bool { // one document, one answer
		return bins[a][0] < bins[b][0] || bins[a][0] == bins[b][0] && bins[a][1] < bins[b][1]
	})
	for _, k := range bins {
		for _, id := range ru.byBin[k] {
			x, y := neGlyphProj(neCellCentre(id))
			ex := [][2]int{}
			for _, e := range ru.exc[id] {
				ex = append(ex, [2]int{int(e.h), neRiskBit(e.high)})
			}
			rows = append(rows, []interface{}{neRound(x, 3), neRound(y, 3), neRiskBit(ru.rel[id]), ex})
		}
	}
	out := map[string]interface{}{"rule": ru.Rule, "field": "sl90", "unknown": ru.Unknown, "medium_from": ru.Medium, "high_from": ru.HighFrom, "cells": rows, "hash": ru.hash,
		"note": "a tree in a cell with sl90 ≥ high_from keeps its place in every count; its height is uncertain (steep terrain) and is left out of ht, htmax, hc, bands and tallest unless the expression carries hr=all"}
	if ru.MinH > 0 {
		out["min_height_m"] = ru.MinH
		out["estimate"] = fmt.Sprintf("trees from %g m up are rated one by one on the 1 m terrain model where the ground is steep (cells names them); below that the class is that of the cell's slope — an estimate for the cell, not a statement about one tree", ru.MinH)
	}
	return out
}

// estimate — the words that go with a cell's class once single trees are rated ("" before).
func (ru *neRiskRules) estimate() string {
	if ru.MinH <= 0 {
		return ""
	}
	return fmt.Sprintf(" (an estimate for the cell; trees from %g m up are rated one by one)", ru.MinH)
}

// neRiskFigAttr — tells the page that the peer rates steep trees one by one: the tree card then asks for each (trRk).
func neRiskFigAttr() string {
	if ru := neRiskCur.Load(); ru != nil && ru.MinH > 0 {
		return ` data-rk="` + strconv.FormatFloat(ru.MinH, 'g', -1, 64) + `"`
	}
	return ""
}

func neRiskNote(s string) {
	neRiskMu.Lock()
	neRiskLast = time.Now().UTC().Format(time.RFC3339) + " " + s
	neRiskMu.Unlock()
}

// neRiskLoad — the copy on disk, before the first request is answered.
func neRiskLoad() {
	b, err := os.ReadFile(neRiskPath())
	if err != nil {
		return
	}
	ru, err := neRiskParse(b)
	if err != nil {
		log.Printf("tree height risk: %s: %v", neRiskPath(), err)
		return
	}
	neRiskCur.Store(ru)
}

func neRiskFetch() {
	api := peers().ObsAPI
	if api == "" {
		return
	}
	req, err := http.NewRequest("GET", api+"/api/v1/trees/slope-risk", nil)
	if err != nil {
		return
	}
	req.Header.Set("User-Agent", "umfeld-at/tree-risk (+"+publicURL()+")")
	neRiskMu.Lock()
	tag := neRiskTag
	neRiskMu.Unlock()
	if tag != "" && neRiskCur.Load() != nil {
		req.Header.Set("If-None-Match", tag)
	}
	resp, err := neRiskHTTP.Do(req)
	if err != nil {
		neRiskNote(err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		neRiskNote(strconv.Itoa(resp.StatusCode))
		return
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, neRiskMax+1))
	if err == nil && len(b) > neRiskMax {
		err = fmt.Errorf("document over %d MB", neRiskMax>>20)
	}
	if err != nil {
		neRiskNote("kept the rule at hand: " + err.Error())
		log.Printf("tree height risk: kept the rule at hand: %v", err)
		return
	}
	ru, err := neRiskParse(b)
	if err != nil {
		neRiskNote("kept the rule at hand: " + err.Error())
		log.Printf("tree height risk: kept the rule at hand: %v", err)
		return
	}
	os.MkdirAll(nePMTDir, 0o755)
	if err := os.WriteFile(neRiskPath()+".tmp", b, 0o644); err == nil {
		os.Rename(neRiskPath()+".tmp", neRiskPath())
	}
	neRiskMu.Lock()
	neRiskTag = resp.Header.Get("ETag")
	neRiskMu.Unlock()
	neRiskNote("200 " + ru.Rule)
	if old := neRiskHash(); old != ru.hash {
		neRiskCur.Store(ru)
		log.Printf("tree height risk: rule %s, high from %d°, medium from %d°, %d cells with exceptions, %d released, hash %s (was %q)", ru.Rule, ru.HighFrom, ru.Medium, len(ru.exc), len(ru.rel), ru.hash, old)
	}
}

func neRiskLoop() {
	for {
		neRiskFetch()
		if neRiskCur.Load() == nil {
			time.Sleep(5 * time.Minute)
			continue
		}
		time.Sleep(neRiskEvery)
	}
}

// NERiskStats — size line for /api/v1/debug/inflight (invariant 10).
func NERiskStats() map[string]interface{} {
	m := map[string]interface{}{"bound": "one snapshot of a peer document ≤ 64 MB"}
	if ru := neRiskCur.Load(); ru != nil {
		m["rule"], m["high_from"], m["medium_from"], m["exception_cells"], m["released_cells"], m["hash"] = ru.Rule, ru.HighFrom, ru.Medium, len(ru.exc), len(ru.rel), ru.hash
		m["measured_from_m"] = ru.MinH // 0 = the peer rates by the cell's slope alone
	}
	neRiskMu.Lock()
	m["last"] = neRiskLast
	neRiskMu.Unlock()
	return m
}

func neRiskBit(b bool) int {
	if b {
		return 1
	}
	return 0
}

// neTreeHR — does a tree request ask for every height: include_high_risk=1, or hr=all in its filter.
func neTreeHR(q url.Values) bool {
	if q.Get("include_high_risk") == "1" {
		return true
	}
	f := q.Get("f")
	return strings.Contains(f, "hr") && len(f) <= 2048 && neFiltParse(f).HR
}

// neTreeFiltHR — the request's filter with include_high_risk=1 written into it.
func neTreeFiltHR(q url.Values) string {
	f := q.Get("f")
	if q.Get("include_high_risk") == "1" {
		f += ",hr=all"
	}
	return f
}

// neTreeUncertain — what an export says of a tree instead of its height.
func neTreeUncertain(h float64) string {
	return "height uncertain (steep terrain), measured " + strconv.FormatFloat(h, 'f', -1, 64)
}

// neTreeHeightAttr — a tree's height in a tile: `h`, or only h_note where it is uncertain.
func neTreeHeightAttr(f *mvtFeature, h float64, risky bool) {
	h = math.Round(h*10) / 10
	if risky {
		f.str("h_note", neTreeUncertain(h))
		return
	}
	f.num("h", h)
}

// neRiskCellCard — what a cell's card says of its tallest tree. raw: the height that counts (0.5 m), 255 = none does.
// est: no tree here was rated by itself, the class is the cell's slope alone (only once the peer rates single trees at all).
type neRiskCellCard struct {
	raw byte
	est bool
}

// neRiskAtCell — read from the cell's filter bin when it is at hand; a bin that is not built yet is
// queued and the heights stand as they are meanwhile (ok = false).
func neRiskAtCell(id uint64) (c neRiskCellCard, ok bool) {
	lon, lat := neCellCentre(id)
	i, j := neWhereTileKey(0, lon, lat)
	if _, _, ok := neFidxReady(i, j); !ok {
		neFidxEnqueue(i, j)
		return c, false
	}
	b, k, _, why := neWhereBinRow(id)
	if b == nil || k < 0 || why != "" {
		return c, false
	}
	return b.risk().card(k)
}

func (r *neRisk) card(k int) (c neRiskCellCard, ok bool) {
	if r == nil || k >= len(r.ht) {
		return c, false
	}
	named := len(r.exc[k]) > 0
	c.raw = r.top(k)
	c.est = r.ru.MinH > 0 && !named && r.high(k)
	// nothing left out: the card's own reading of the row stands
	return c, named || r.high(k)
}
