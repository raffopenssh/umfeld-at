// ne_tree_mosaic_filt.go — the height mosaic as filter columns (docs/ne-height-mosaic.md):
//
//	mix  mosaic in % of what is usual at that altitude and stand height (u16)
//	mos  the measured ratio ×0.01 (u8)
//	sth  height of the stand's tall trees ×0.25 m (u8)
//
// No index bin stores them: they are laid over a decoded bin by each cell's res-11 parent
// when an expression names one (hmCols), so a new generation at the peer rebuilds nothing.
// The page's Worker gets them as a plane of their own (glyph/fidx?p=hm) — the usual value
// is computed here once, there is no second model in the browser.
package main

import (
	"encoding/binary"
	"hash/fnv"
	"math"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/uber/h3-go/v4"
)

const neHMSrc = "height mosaic of the observed layer (structure of the stand, not its age; docs/ne-height-mosaic.md)"

var neHMFields = []neFiltField{
	{ID: "mix", Label: "height mosaic", Kind: nfNum, Unit: "% of usual", Plane: "hm", Dtype: "u16", Scale: 1, Nodata: neHMUnk, Min: 0, Max: 1000, Source: neHMSrc + ", in % of the median at that altitude and stand height: 100 = usual, below = neighbours more alike, above = more mixed", Group: "trees"},
	{ID: "mos", Label: "mosaic ratio", Kind: nfNum, Plane: "hm", Dtype: "u8", Scale: 0.01, Nodata: 255, Min: 0, Max: 2.54, Source: neHMSrc + ": height difference between trees < 8 m apart over the height variance of the stand; near 0 neighbours alike, near 1 as different as any two trees of the stand", Group: "trees"},
	{ID: "sth", Label: "stand height", Kind: nfNum, Unit: "m", Plane: "hm", Dtype: "u8", Scale: 0.25, Nodata: 255, Min: 0, Max: 60, Source: neHMSrc + ": height of the stand's tall trees (~8 ha around the cell)", Group: "trees"},
}

func neHMFieldIdx(id string) int {
	switch id {
	case "mix":
		return 0
	case "mos":
		return 1
	case "sth":
		return 2
	}
	return -1
}

// neFiltNeedsHM — does the expression read the height mosaic?
func neFiltNeedsHM(e *neFiltExpr) bool {
	if e == nil {
		return false
	}
	for _, g := range e.Groups {
		for _, t := range g {
			if neHMFieldIdx(t.F) >= 0 {
				return true
			}
		}
	}
	return false
}

// layKey — the generations of what is laid over the bins for this expression.
func (e *neFiltExpr) layKey() string {
	k := ""
	if neFiltNeedsHM(e) {
		k = neHMKey()
	}
	if neFiltNeedsGnd(e) {
		k += neGndKey()
	}
	return k
}

// hmKey — the part of a cache key an expression owes to the columns laid over the bins: the mosaic and the ground
// columns ("" when it reads neither), and to the distance-class rule (bucketKey).
func (e *neFiltExpr) hmKey() string { return e.layKey() + e.bucketKey() }

// hmKeyIn — hmKey for an answer over a lon/lat box that is kept: asks for the box's blocks first and waits up to
// `wait`. One still missing = the answer is not the final one (the mosaic stands on res-10 values, the ground
// columns read as unknown), so it is filed apart from it.
func (e *neFiltExpr) hmKeyIn(box [4]float64, wait time.Duration) string {
	if !neFiltNeedsLay(e) {
		return e.bucketKey()
	}
	const pad = 0.002 // a cell at the edge may have its hexagon next door
	if neLayWarm(e, box[0]-pad, box[1]-pad, box[2]+pad, box[3]+pad, wait) {
		return e.hmKey()
	}
	return "~c" + e.hmKey()
}

// hmLate — the mask just read from this bin did without a block of the peer (a figure must say so).
func (b *neFidxBin) hmLate() bool {
	return b != nil && (b.hm != nil && b.hm.late || b.gnd != nil && b.gnd.late)
}

// neHMCols — the three columns over n cells, one allocation: mix n×u16, mos n×u8, sth n×u8.
type neHMCols struct {
	data []byte
	n    int
	late bool // a block was not at hand: res-10 values stand in
}

func neHMColsNew(n int) *neHMCols { return &neHMCols{data: make([]byte, 4*n), n: n} }

func (c *neHMCols) set(k int, r neHMRow) {
	mix, mos, st := neHMUnk, 255, 255
	if r.ok {
		mix, mos, st = r.mix(), min(int(math.Round(r.mos*100)), 254), min(int(math.Round(r.stand*4)), 254)
	}
	binary.LittleEndian.PutUint16(c.data[2*k:], uint16(mix))
	c.data[2*c.n+k], c.data[3*c.n+k] = uint8(mos), uint8(st)
}

func (c *neHMCols) col(i int) []byte {
	switch {
	case c == nil:
		return nil
	case i == 0:
		return c.data[: 2*c.n : 2*c.n]
	default:
		return c.data[(i+1)*c.n : (i+2)*c.n : (i+2)*c.n]
	}
}

// hmLay — the columns over this bin. wait: how long a missing block is waited for (0 = take what is at hand).
func (b *neFidxBin) hmLay(wait time.Duration) *neHMCols {
	if b.hm != nil && (!b.hm.late || wait <= 0) {
		return b.hm
	}
	t := neHMGet()
	if t == nil || b.Hdr.Origin == "" || b.N == 0 {
		return nil
	}
	h := fnv.New64a()
	var tmp [4]byte
	for _, v := range b.IJ {
		binary.LittleEndian.PutUint32(tmp[:], uint32(v))
		_, _ = h.Write(tmp[:])
	}
	key := b.Hdr.Origin + "/" + strconv.FormatUint(h.Sum64(), 36) + neHMKey()
	if d, ok := neHMBinLRU.get(key); ok && len(d) == 4*b.N {
		b.hm = &neHMCols{data: d, n: b.N}
		return b.hm
	}
	o, err := strconv.ParseUint(b.Hdr.Origin, 16, 64)
	if err != nil {
		return nil
	}
	oij, err := h3.CellToLocalIJ(h3.Cell(o), h3.Cell(o))
	if err != nil {
		return nil
	}
	c := neHMColsNew(b.N)
	seen := make(map[uint64]neHMRow, b.N/6)
	// a hexagon whose seven cells are all here and hold no tree top is a clearing: no value, as it is not drawn
	ht, kids := b.Cols["ht"], make(map[uint64][2]int, b.N/6)
	par := make([]uint64, b.N)
	end := time.Now().Add(wait)
	for k := 0; k < b.N; k++ {
		r := neHMRow{}
		if cell, err := h3.LocalIJToCell(h3.Cell(o), h3.CoordIJ{I: int(b.IJ[2*k]) + oij.I, J: int(b.IJ[2*k+1]) + oij.J}); err == nil {
			p := neH3ParentFast(uint64(cell), 11)
			par[k] = p
			if len(ht) == b.N {
				z := kids[p]
				if z[0]++; ht[k] == 0 || ht[k] == 255 {
					z[1]++
				}
				kids[p] = z
			}
			q, ok := seen[p]
			if !ok {
				var coarse bool
				q, coarse = neHMCell(uint64(cell), max(0, time.Until(end)))
				c.late = c.late || coarse
				seen[p] = q
			}
			r = q
		}
		c.set(k, r)
	}
	for k, p := range par {
		if kids[p] == [2]int{7, 7} {
			c.set(k, neHMRow{})
		}
	}
	if !c.late {
		neHMBinLRU.put(key, c.data)
	}
	b.hm = c
	return c
}

// neHMWarm — ask for the blocks under a lon/lat box and wait up to `wait` for them; false = one is missing
// or of another generation than the tables.
func neHMWarm(w, s, e, n float64, wait time.Duration) bool {
	a, z := neHMBlockOf(w, s), neHMBlockOf(e, n)
	var wg sync.WaitGroup
	var miss atomic.Bool
	for bi := a[0]; bi <= z[0]; bi++ {
		for bj := a[1]; bj <= z[1]; bj++ {
			wg.Add(1)
			go func(bi, bj int) {
				defer wg.Done()
				if b := neHMBlockGet(bi, bj, wait); b == nil || !b.current(neHMGet()) {
					miss.Store(true)
				}
			}(bi, bj)
		}
	}
	wg.Wait()
	return !miss.Load()
}

// hmPlane — glyph/fidx?p=hm: the lattice and the three columns.
func (b *neFidxBin) hmPlane(c *neHMCols) []byte {
	cols := map[string][]byte{}
	for i, f := range neHMFields {
		cols[f.ID] = c.col(i)
	}
	o := &neFidxBin{Hdr: b.Hdr, N: b.N, IJ: b.IJ, Cols: cols}
	return o.encodeOf("hm", neHMFields)
}

// ── over the national sample ─────────────────────────────────────────────────
// One row per res-10 cell: the res-10 table by parent, a merge of two ascending lists (~0.2 s, once per
// generation, only when a reader asks a mosaic condition far out). Mapped outside the heap, ~22 MB.

type neHMSamp struct {
	*neHMCols
	samp *neSamp
	nat  *neHMNat
}

var (
	neHMSampMu  sync.Mutex
	neHMSampCur atomic.Pointer[neHMSamp]
)

func (s *neSamp) hmLay() *neHMCols {
	t := neHMGet()
	if t == nil {
		return nil
	}
	if c := neHMSampCur.Load(); c != nil && c.samp == s && c.nat == t {
		return c.neHMCols
	}
	neHMSampMu.Lock()
	defer neHMSampMu.Unlock()
	old := neHMSampCur.Load()
	if old != nil && old.samp == s && old.nat == t {
		return old.neHMCols
	}
	n := s.Hdr.N
	d, err := neSampAnon(4 * n)
	if err != nil {
		return nil
	}
	c := &neHMSamp{neHMCols: &neHMCols{data: d, n: n}, samp: s, nat: t}
	l, q := &t.lv[0], 0
	for i, p9 := range s.ids9 {
		for k := int(s.start9[i]); k < int(s.start9[i+1]); k++ {
			id := neH3ParentFast(neSampRowID(p9, s.d10[k]), 10)
			for q > 0 && l.id(q-1) >= id { // the order within a parent is the store's own
				q--
			}
			for q < l.n && l.id(q) < id {
				q++
			}
			if q < l.n && l.id(q) == id {
				c.set(k, l.row(q))
			} else {
				c.set(k, neHMRow{})
			}
		}
	}
	neHMSampCur.Store(c)
	if old != nil {
		go func(b []byte) { time.Sleep(2 * time.Minute); syscall.Munmap(b) }(old.data)
	}
	return c.neHMCols
}

// neHMServePlane — the answer to p=hm. Cells still on their way: 503 + Retry-After, the Worker asks again;
// a peer that does not answer: the res-10 values, not kept by anybody.
func neHMServePlane(w http.ResponseWriter, r *http.Request, full []byte, st string) {
	etag := `"` + st + "-hm" + neHMKey() + `"`
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Expose-Headers", "ETag, X-NE-Fidx-State")
	h.Set("X-NE-Fidx-State", st)
	h.Set("X-NE-Notice", NENotice())
	h.Set("X-Data-Attribution", asciiFold(neFidxAttribution))
	h.Set("Cache-Control", "public, max-age=3600")
	h.Set("ETag", etag)
	if m := r.Header.Get("If-None-Match"); m != "" && etagMatches(m, etag) {
		w.WriteHeader(304)
		return
	}
	b, err := neFidxDecode(full)
	if err != nil {
		apiError(w, "index corrupt", 500)
		return
	}
	var c *neHMCols
	if neHMGet() != nil {
		neHMWarm(b.Hdr.BBox[0], b.Hdr.BBox[1], b.Hdr.BBox[2], b.Hdr.BBox[3], 6*time.Second)
		c = b.hmLay(0)
	}
	if c == nil && b.N > 0 { // no table yet (the first minute of a new instance)
		h.Del("ETag")
		h.Set("Cache-Control", "no-store")
		h.Set("Retry-After", "5")
		apiError(w, "the height mosaic is being loaded", 503)
		return
	}
	if c == nil {
		c = neHMColsNew(0)
	}
	if c.late {
		h.Del("ETag")
		h.Set("Cache-Control", "no-store")
	}
	out := b.hmPlane(c)
	h.Set("Content-Type", "application/vnd.ne-fidx")
	h.Set("Content-Length", strconv.Itoa(len(out)))
	_, _ = w.Write(out)
}
