// ne_change_idx.go — the changed cells of the whole country in one sorted table
// (docs/ne-change.md §6f): folded from the per-KG change logs by the rules of
// cumulate, QC-excluded rows left out, plus the runs of touching cells made from it.
// Readers: GET /ne/changes and /ne/stats?adm=|sel= (api_ne_changes.go), the counts of
// a filter that names nothing but chg (neChgCount).
//
// Built off the request (loop below, or the first asker's flight), refreshed when a
// log's size moves; readers hold an immutable snapshot. Bound: neChgMaxCells.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"log"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uber/h3-go/v4"
)

const (
	neChgMaxCells = 1_500_000 // ~72 B each; beyond it the table is cut and says so (partial)
	neChgEvery    = 5 * time.Minute
)

const (
	neChgConf    = 1 << iota // a confirmed delta counts here
	neChgCand                // a delta seen once waits here
	neChgUnknown             // declared_unknown on a side: no m² asserted
)

// neChgCell — one changed cell as one KG's log has it. Times are unix seconds.
type neChgCell struct {
	id                uint64
	lon, lat          int32 // centre, 1e-6 degree
	first, last, conf uint32
	prev              uint32 // the digest before the first sighting: the change lies between prev and first
	dlu, cand         [9]int16
	cover, coverCand  int16
	dn                int16
	kg                uint16 // index into neChgIdx.kgs
	share, flags      uint8
}

func (c *neChgCell) pos() (lon, lat float64) { return float64(c.lon) / 1e6, float64(c.lat) / 1e6 }

// state — the filter field chg: 2 confirmed, 1 candidate.
func (c *neChgCell) state() int {
	if c.flags&neChgConf != 0 {
		return 2
	}
	return 1
}

// neChgRun — touching changed cells, confirmed and candidate alike.
type neChgRun struct {
	id                uint64 // the cell seen changed first (then the smallest id): kept while the run grows
	at, n             int32  // cells = idx.runCells[at : at+n]
	conf, cand, unk   int32
	first, last, seen uint32 // earliest sighting · latest sighting · latest confirmation (0 = none)
	dlu, dcand        [9]int32
	cover, coverCand  int32
	dn                int32
	moved             int32 // m² of ground whose declared use moved: the gains, cell by cell
	lon, lat          int32 // centre of the member cell nearest to the mean
	box               [4]int32
}

type neChgIdx struct {
	kgs      []string
	logs     map[string]int64 // KG → log size the cells were folded from
	cells    []neChgCell      // sorted by id, then share (desc): the first of an id stands for it
	uniq     []int32          // the first entry of every id
	runs     []neChgRun
	runCells []int32
	asOf     uint32 // latest sighting of the table
	partial  bool
	built    time.Time
}

var (
	neChgCur   atomic.Pointer[neChgIdx]
	neChgMu    sync.Mutex // one build at a time
	neChgTook  atomic.Int64
	neChgFails atomic.Int64
)

func neChgI16(v int) int16 { return int16(max(-32767, min(32767, v))) }

func neChgTime(s string) uint32 {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		if t, err = time.Parse("2006-01-02", s[:min(10, len(s))]); err != nil {
			return 0
		}
	}
	return uint32(t.Unix())
}

func neChgStamp(t uint32) interface{} {
	if t == 0 {
		return nil
	}
	return time.Unix(int64(t), 0).UTC().Format(time.RFC3339)
}

// neChgFold — one counted delta into the KG's cells.
func neChgFold(m map[uint64]*neChgCell, id uint64, dlu *[9]int, cover, dn int, prev, at string, confirmed, unknown bool, share uint8) {
	c := m[id]
	if c == nil {
		c = &neChgCell{id: id}
		m[id] = c
	}
	t := neChgTime(at)
	if c.first == 0 || t < c.first {
		c.first, c.prev = t, neChgTime(prev)
	}
	c.last = max(c.last, t)
	to := &c.cand
	if confirmed {
		to = &c.dlu
		c.flags |= neChgConf
		c.conf = max(c.conf, t)
		c.cover = neChgI16(int(c.cover) + cover)
		c.dn = neChgI16(int(c.dn) + dn)
	} else {
		c.flags |= neChgCand
		c.coverCand = neChgI16(int(c.coverCand) + cover)
	}
	for j := range to {
		to[j] = neChgI16(int(to[j]) + dlu[j])
	}
	if unknown {
		c.flags |= neChgUnknown
	}
	c.share = share
}

// neChgOfKG — the counted cells of one KG: from the derived file while it matches the
// log (no decode), else from the log. size = the log's size the answer stands for.
func neChgOfKG(kg string) (out []neChgCell, size int64, ok bool) {
	size = neChangeLogSize(kg)
	m := map[uint64]*neChgCell{}
	if !neChgReadDerived(kg, size, m) {
		clear(m)
		c := neChangeGet(kg)
		if c == nil {
			return nil, size, false
		}
		d, err := c.deltasOf()
		if err != nil {
			return nil, size, false
		}
		size = c.logBytes
		for i := range d.rows {
			if x := &d.rows[i]; !x.excluded() && !x.Absent {
				neChgFold(m, x.Cell, &x.DLU, x.DCover, x.DN, c.entries[x.From].At, x.At, x.Confirmed, x.Unknown, x.Share)
			}
		}
	}
	out = make([]neChgCell, 0, len(m))
	for id, c := range m {
		lon, lat := neCellCentre(id)
		c.lon, c.lat = int32(lon*1e6), int32(lat*1e6)
		out = append(out, *c)
	}
	return out, size, true
}

func neChgReadDerived(kg string, size int64, m map[uint64]*neChgCell) bool {
	f, err := os.Open(neFilePath(kg, neChangeDerived))
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	if !sc.Scan() {
		return false
	}
	var h struct {
		Schema   int   `json:"schema"`
		LogBytes int64 `json:"log_bytes"`
	}
	if json.Unmarshal(sc.Bytes(), &h) != nil || h.Schema != neChangeSummarySchema || h.LogBytes != size {
		return false
	}
	conf, cand := []byte(`"status":"confirmed"`), []byte(`"status":"candidate"`)
	for sc.Scan() {
		b := sc.Bytes()
		if !bytes.Contains(b, conf) && !bytes.Contains(b, cand) { // the QC rows, most of a noisy log: not parsed
			continue
		}
		var x struct {
			Cell string `json:"cell"`
			From struct {
				At string `json:"at"`
			} `json:"from"`
			To struct {
				At string `json:"at"`
			} `json:"to"`
			DLU     [9]int `json:"d_lu_m2"`
			Cover   int    `json:"d_str_cover_m2"`
			DN      int    `json:"d_str_n"`
			Status  string `json:"status"`
			Unknown bool   `json:"unknown"`
			Absent  bool   `json:"absent"`
			Share   uint8  `json:"kg_share"`
		}
		if json.Unmarshal(b, &x) != nil {
			return false
		}
		id, _, err := neParseCell(x.Cell)
		if err != nil {
			return false
		}
		if !x.Absent {
			neChgFold(m, id, &x.DLU, x.Cover, x.DN, x.From.At, x.To.At, x.Status == "confirmed", x.Unknown, x.Share)
		}
	}
	return sc.Err() == nil
}

// neChgRefresh — bring the table up to the logs; the KGs whose log did not move are
// taken over as they are. Returns the current table.
func neChgRefresh(p *neProg) *neChgIdx {
	neChgMu.Lock()
	defer neChgMu.Unlock()
	old := neChgCur.Load()
	if old != nil && time.Since(old.built) < neChgEvery/2 {
		return old
	}
	t0 := time.Now()
	kgs := neChangeKGs()
	sort.Strings(kgs)
	nx := &neChgIdx{kgs: kgs, logs: make(map[string]int64, len(kgs))}
	ord := make(map[string]uint16, len(kgs))
	var todo []string
	for i, kg := range kgs {
		ord[kg] = uint16(i)
		sz := neChangeLogSize(kg)
		if old != nil {
			if was, ok := old.logs[kg]; ok && was == sz {
				nx.logs[kg] = sz
				continue
			}
		}
		todo = append(todo, kg)
	}
	if old != nil && len(todo) == 0 && len(kgs) == len(old.kgs) {
		cp := *old
		cp.built = time.Now()
		neChgCur.Store(&cp)
		return &cp
	}
	if old != nil {
		nx.cells = make([]neChgCell, 0, len(old.cells)+len(old.cells)/16)
		for i := range old.cells {
			c := old.cells[i]
			kg := old.kgs[c.kg]
			if _, keep := nx.logs[kg]; keep {
				c.kg = ord[kg]
				nx.cells = append(nx.cells, c)
			}
		}
	}
	p.set("changes", len(todo))
	for _, kg := range todo {
		cs, size, ok := neChgOfKG(kg)
		p.tick(1)
		if !ok { // not entered in logs: asked again on the next refresh
			neChgFails.Add(1)
			continue
		}
		nx.logs[kg] = size
		if len(nx.cells)+len(cs) > neChgMaxCells {
			nx.partial = true
			continue
		}
		for i := range cs {
			cs[i].kg = ord[kg]
		}
		nx.cells = append(nx.cells, cs...)
	}
	nx.finish()
	nx.built = time.Now()
	neChgCur.Store(nx)
	neChgTook.Store(int64(time.Since(t0)))
	if old == nil || nx.partial {
		log.Printf("ne changes: %d cells, %d runs from %d logs in %.1f s (partial=%v)", len(nx.uniq), len(nx.runs), len(kgs), time.Since(t0).Seconds(), nx.partial)
	}
	return nx
}

// finish — sort, one entry per cell, the runs.
func (x *neChgIdx) finish() {
	sort.Slice(x.cells, func(a, b int) bool {
		p, q := &x.cells[a], &x.cells[b]
		if p.id != q.id {
			return p.id < q.id
		}
		if p.share != q.share {
			return p.share > q.share
		}
		return p.kg < q.kg
	})
	pos := make(map[uint64]int32, len(x.cells))
	for i := range x.cells {
		if i == 0 || x.cells[i].id != x.cells[i-1].id {
			pos[x.cells[i].id] = int32(i)
			x.uniq = append(x.uniq, int32(i))
		}
		x.asOf = max(x.asOf, x.cells[i].last)
	}
	x.runCells = make([]int32, 0, len(x.uniq))
	done := make(map[uint64]bool, len(x.uniq))
	for _, i := range x.uniq {
		if done[x.cells[i].id] {
			continue
		}
		done[x.cells[i].id] = true
		at := len(x.runCells)
		x.runCells = append(x.runCells, i)
		for q := at; q < len(x.runCells); q++ {
			for _, nb := range neGridDisk(x.cells[x.runCells[q]].id, 1) {
				if j, ok := pos[nb]; ok && !done[nb] {
					done[nb] = true
					x.runCells = append(x.runCells, j)
				}
			}
		}
		x.runs = append(x.runs, x.run(int32(at), int32(len(x.runCells)-at)))
	}
	sort.Slice(x.runs, func(a, b int) bool { return x.runs[a].id < x.runs[b].id })
}

func (x *neChgIdx) run(at, n int32) neChgRun {
	r := neChgRun{at: at, n: n, box: [4]int32{1 << 30, 1 << 30, -1 << 30, -1 << 30}}
	var sx, sy int64
	var head *neChgCell
	for _, i := range x.runCells[at : at+n] {
		c := &x.cells[i]
		if head == nil || c.first < head.first || (c.first == head.first && c.id < head.id) {
			head = c
		}
		r.last, r.seen = max(r.last, c.last), max(r.seen, c.conf)
		if c.flags&neChgConf != 0 {
			r.conf++
		} else {
			r.cand++
		}
		sx, sy = sx+int64(c.lon), sy+int64(c.lat)
		r.box = [4]int32{min(r.box[0], c.lon), min(r.box[1], c.lat), max(r.box[2], c.lon), max(r.box[3], c.lat)}
		r.dn += int32(c.dn)
		if c.flags&neChgUnknown != 0 {
			r.unk++
			continue
		}
		r.cover, r.coverCand = r.cover+int32(c.cover), r.coverCand+int32(c.coverCand)
		for j := range r.dlu {
			r.dlu[j] += int32(c.dlu[j])
			r.dcand[j] += int32(c.cand[j])
			if v := int32(c.dlu[j]) + int32(c.cand[j]); v > 0 {
				r.moved += v
			}
		}
	}
	r.id, r.first = head.id, head.first
	mx, my, best := sx/int64(n), sy/int64(n), int64(1)<<62
	for _, i := range x.runCells[at : at+n] {
		c := &x.cells[i]
		dx, dy := (int64(c.lon)-mx)*2/3, int64(c.lat)-my
		if d := dx*dx + dy*dy; d < best {
			best, r.lon, r.lat = d, c.lon, c.lat
		}
	}
	return r
}

// neChgLoop — the table is ready before anyone asks, and follows the logs.
func neChgLoop() {
	time.Sleep(60 * time.Second) // after the warmers of the page
	for {
		neChgRefresh(nil)
		time.Sleep(neChgEvery)
	}
}

// neChgGet — the table; built here when there is none yet (call it off the request).
func neChgGet(p *neProg) *neChgIdx {
	if x := neChgCur.Load(); x != nil {
		return x
	}
	return neChgRefresh(p)
}

// NEChgIdxStats — the size line on /debug/inflight.
func NEChgIdxStats() map[string]interface{} {
	x := neChgCur.Load()
	if x == nil {
		return map[string]interface{}{"built": false}
	}
	return map[string]interface{}{"built": x.built.UTC().Format(time.RFC3339), "cells": len(x.uniq), "entries": len(x.cells), "max": neChgMaxCells,
		"runs": len(x.runs), "partial": x.partial, "kgs": len(x.kgs), "failed": neChgFails.Load(), "last_build_s": time.Duration(neChgTook.Load()).Seconds(),
		"bytes": cap(x.cells)*72 + (cap(x.uniq)+cap(x.runCells))*4 + cap(x.runs)*176 + len(x.logs)*48}
}

// ── filters that name chg ────────────────────────────────────────────────────

// neChgRare — does the filter hold only where something changed? Changed cells are a
// few in a hundred thousand: the 1-in-49 sample cannot count them.
func neChgRare(e *neFiltExpr) bool {
	if e == nil {
		return false
	}
	for _, g := range e.Groups {
		all := len(g) > 0
		for _, t := range g {
			all = all && neChgTerm(t)
		}
		if all {
			return true
		}
	}
	return false
}

// neChgTerm — chg=cand / chg=conf (or both), without none and unknown.
func neChgTerm(t neFiltTerm) bool {
	if t.F != "chg" || t.Unk || t.Flag || len(t.Set) == 0 {
		return false
	}
	for _, m := range t.Set {
		if m != "cand" && m != "conf" {
			return false
		}
	}
	return true
}

// neChgOnly — the filter asks for the change state and nothing else: the table answers
// it cell by cell. match takes neChgCell.state.
func neChgOnly(e *neFiltExpr) (match func(state int) bool, ok bool) {
	if e == nil || e.K != 0 || len(e.Groups) == 0 {
		return nil, false
	}
	on := [3]bool{true, true, true}
	for _, g := range e.Groups {
		var or [3]bool
		for _, t := range g {
			if !neChgTerm(t) {
				return nil, false
			}
			for _, m := range t.Set {
				or[map[string]int{"cand": 1, "conf": 2}[m]] = true
			}
		}
		for i := range on {
			on[i] = on[i] && or[i]
		}
	}
	return func(s int) bool { return on[s] }, true
}

// neChgCount — the cells of a unit in the asked change state, by the counting rule of the
// filter index: the KG that holds at least half of the cell speaks for it. Reads the unit's
// membership (declared views): off the request.
func neChgCount(u *neStatsUnit, match func(int) bool, p *neProg) (ids []uint64, ha float64) {
	x := neChgGet(p)
	bb := u.bbox
	var in map[uint16]bool
	if u.win != nil { // a Land: by the logs of its KGs instead of a thousand views
		in = make(map[uint16]bool, len(u.kgs))
		for _, kg := range u.kgs {
			if i := sort.SearchStrings(x.kgs, kg); i < len(x.kgs) && x.kgs[i] == kg {
				in[uint16(i)] = true
			}
		}
	} else {
		u.ready()
	}
	const pad = 2e-3
	for i := 0; i < len(x.cells); {
		j, state, mine := i, 0, false
		for ; j < len(x.cells) && x.cells[j].id == x.cells[i].id; j++ {
			if c := &x.cells[j]; c.share >= 128 {
				state = max(state, c.state())
			}
			mine = mine || in[x.cells[j].kg]
		}
		c := &x.cells[i]
		i = j
		if state == 0 || !match(state) {
			continue
		}
		lon, lat := c.pos()
		if lon < bb[0]-pad || lon > bb[2]+pad || lat < bb[1]-pad || lat > bb[3]+pad {
			continue
		}
		w := 1.0
		if in == nil {
			lon, lat = neCellCentre(c.id)
			if w = u.member(c.id, lon, lat); w <= 0 {
				continue
			}
		} else if !mine {
			continue
		}
		area, _ := h3.CellAreaM2(h3.Cell(c.id))
		ids, ha = append(ids, c.id), ha+w*area/1e4
	}
	return ids, ha
}

// neChgCountFlight — neChgCount with the unit's own flight; ok = false: still at it.
func neChgCountFlight(u *neStatsUnit, expr *neFiltExpr, match func(int) bool, wait time.Duration) (cells *neStatsCells, ha float64, ok bool, prog *neProg) {
	j := neAreaFlight("chg/"+neStatsOwnKey(u, expr), func(p *neProg) *neAreaAnswer {
		ids, ha := neChgCount(u, match, p)
		return &neAreaAnswer{code: 200, out: map[string]interface{}{"c": &neStatsCells{body: neStatsCellsBody(ids), scale: 1, n: len(ids)}, "ha": ha}}
	})
	if j == nil {
		return nil, 0, false, nil
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-j.done:
	case <-t.C:
		return nil, 0, false, j.prog
	}
	if j.ans.code != 200 {
		return nil, 0, false, nil
	}
	return j.ans.out["c"].(*neStatsCells), j.ans.out["ha"].(float64), true, nil
}
