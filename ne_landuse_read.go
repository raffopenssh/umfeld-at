package main

// ── was a place read twice, for /ne/ahead ────────────────────────────────────
//
// A change shows only where the register was read on two different days. Which chunks
// were, and when, stands in the headers of the KG's chunk log (ne_change.go); kept per
// KG as days, nothing of an announced item in it. The log notes no sighting after the
// second of a version, so the latest read is taken from the reports walk where that is
// later (neKGReportStat.FullAt); a request never starts the walk.

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"sync"
	"time"
)

const neLUReadMax = 2000 // KGs held, about 10 KB each

type neLUDays struct {
	first, last uint32 // start of the day
	n           int    // sightings in the log
}

type neLUReadKG struct {
	size int64 // of the log: another size = read again
	used time.Time
	by   map[uint64]neLUDays // res-10 chunk
}

type neLUReadT struct {
	mu sync.Mutex
	kg map[string]*neLUReadKG
}

var neLURd = &neLUReadT{}

// of — the chunks of a KG with their days; nil = no log. by is never written again.
func (c *neLUReadT) of(kg string) map[uint64]neLUDays {
	size := neChangeLogSize(kg)
	if size <= 0 {
		return nil
	}
	c.mu.Lock()
	if e := c.kg[kg]; e != nil && e.size == size {
		e.used = time.Now()
		c.mu.Unlock()
		return e.by
	}
	c.mu.Unlock()
	by := neLUReadLog(kg)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.kg == nil {
		c.kg = map[string]*neLUReadKG{}
	}
	for len(c.kg) >= neLUReadMax {
		old := ""
		for k, e := range c.kg {
			if old == "" || e.used.Before(c.kg[old].used) {
				old = k
			}
		}
		delete(c.kg, old)
	}
	c.kg[kg] = &neLUReadKG{size, time.Now(), by}
	return by
}

func (c *neLUReadT) stats() map[string]interface{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, e := range c.kg {
		n += len(e.by)
	}
	return map[string]interface{}{"kgs": len(c.kg), "max_kgs": neLUReadMax, "chunks": n, "bytes": n * 48}
}

// neLUReadLog — the headers alone; the rows are skipped. What is odd ends the reading.
func neLUReadLog(kg string) map[uint64]neLUDays {
	f, err := os.Open(neChangeLogPath(kg))
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	by := map[uint64]neLUDays{}
	note := func(chunk, at string, version bool) {
		id, ok := neChunkKey(chunk)
		d := neAheadDay(at)
		if !ok || d == 0 {
			return
		}
		x := by[id]
		if x.n == 0 && !version {
			return // a sighting of something not held
		}
		if x.n++; x.first == 0 || d < x.first {
			x.first = d
		}
		x.last = max(x.last, d)
		by[id] = x
	}
	var pre [8]byte
	for off := int64(0); off+8 <= st.Size(); {
		if _, err := f.ReadAt(pre[:], off); err != nil || binary.LittleEndian.Uint32(pre[:]) != neChangeSkipMagic {
			break
		}
		n := int64(binary.LittleEndian.Uint32(pre[4:]))
		if off += 8; off+n > st.Size() {
			break
		}
		var h neChangeBatchHdr
		if json.NewDecoder(io.NewSectionReader(f, off, n)).Decode(&h) != nil {
			break
		}
		off += n
		if h.Kind == "seen" {
			for c := range h.Chunks {
				note(c, h.At, false)
			}
			continue
		}
		for _, it := range h.Items {
			if len(it) >= 5 {
				if c, _ := it[0].(string); h.Kind != "tiles" {
					note(c, h.At, true)
				}
				off += int64(asInt(it[4]))
			}
		}
	}
	return by
}

// neLUFullDays — KG → day of its latest full report, as far as the walk has come.
func neLUFullDays() func(kg string) uint32 {
	m := &neReportsScanMemo
	m.Lock()
	kgs := m.kgs
	if m.dir != neDir {
		kgs = nil
	}
	m.Unlock()
	return func(kg string) uint32 { return neAheadDay(kgs[kg].FullAt) }
}

// neLULook — the lookups of one answer.
type neLULook struct {
	full func(string) uint32
	kg   map[string]map[uint64]neLUDays
	at   map[neLUAt]neLUDays
}

type neLUAt struct {
	kg    string
	chunk uint64
}

func newNELULook() *neLULook {
	return &neLULook{full: neLUFullDays(), kg: map[string]map[uint64]neLUDays{}, at: map[neLUAt]neLUDays{}}
}

// days — first and latest read of a cell in its plot's KG. kg = "": not known, then
// every KG that holds the chunk must have been read twice. last == first: read once;
// zero: never.
func (l *neLULook) days(kg string, cell uint64) neLUDays {
	k := neLUAt{kg, h3Parent(cell, 10)}
	if d, ok := l.at[k]; ok {
		return d
	}
	kgs := []string{kg}
	if kg == "" {
		kgs = kgs[:0]
		for _, h := range neStore.chunkHits(h3Parent(k.chunk, 9)) {
			kgs = append(kgs, h.KG.KG)
		}
	}
	var out neLUDays
	for _, g := range kgs {
		by, ok := l.kg[g]
		if !ok {
			by = neLURd.of(g)
			l.kg[g] = by
		}
		d := by[k.chunk]
		if d.n == 0 {
			continue
		}
		if f := l.full(g); d.n > 1 && f > d.last {
			d.last = f
		}
		if out.n == 0 || d.last == d.first && out.last > out.first {
			out = d
		}
	}
	l.at[k] = out
	return out
}

// neLUKGOf — the KG part of a parcel key.
func neLUKGOf(key string) string {
	for i := 0; i < len(key); i++ {
		if key[i] == '/' {
			return NormalizeKGCode(key[:i])
		}
	}
	return ""
}

// compare — when the register was read at the matter's cells: those of the plots that
// expect something, else all. Half of them must have been read on two days.
func (m *neAheadMatter) compare(l *neLULook) {
	m.seenN, m.seenOf, m.seenFrom, m.seenTo = 0, 0, 0, 0
	some := len(m.kinds()) > 0
	for _, id := range m.cells {
		p := m.on[m.at[id]]
		if some && p.kind == "" {
			continue
		}
		m.seenOf++
		d := l.days(p.kg, id)
		if d.last <= d.first {
			continue
		}
		if m.seenN++; m.seenFrom == 0 || d.first < m.seenFrom {
			m.seenFrom = d.first
		}
		m.seenTo = max(m.seenTo, d.last)
	}
}

func (m *neAheadMatter) compared() bool { return m.seenN > 0 && 2*m.seenN >= m.seenOf }

type neChgKGSum struct {
	n, built int
	last     uint32
}

// perKG — the confirmed changed cells of every KG, each cell under one.
func (x *neChgIdx) perKG() map[string]neChgKGSum {
	l := make([]neChgKGSum, len(x.kgs))
	for _, i := range x.uniq {
		c := &x.cells[i]
		if c.flags&neChgConf == 0 || int(c.kg) >= len(l) {
			continue
		}
		s := &l[c.kg]
		s.n++
		if c.dlu[0] >= neAheadGain || c.dlu[0] <= -neAheadGain {
			s.built++
		}
		s.last = max(s.last, c.first)
	}
	out := make(map[string]neChgKGSum, len(l))
	for i, s := range l {
		out[x.kgs[i]] = s
	}
	return out
}

// neAheadAroundOf — how much the register moved in the KGs of the plots.
func neAheadAroundOf(m *neAheadMatter, per map[string]neChgKGSum) map[string]interface{} {
	seen, s := map[string]bool{}, neChgKGSum{}
	for _, p := range m.on {
		if p.kg == "" || seen[p.kg] {
			continue
		}
		seen[p.kg] = true
		k := per[p.kg]
		s.n, s.built, s.last = s.n+k.n, s.built+k.built, max(s.last, k.last)
	}
	if len(seen) == 0 {
		return nil
	}
	return map[string]interface{}{"cells_n": s.n, "building_cells_n": s.built, "last_first_seen": neAheadDate(s.last)}
}
