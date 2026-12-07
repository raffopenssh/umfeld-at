package main

// ne_stats_kgwin.go — the membership of a unit of MANY KGs (several Bezirke, a
// Land: up to neStatsGiantKGs) without holding its declared views at once.
//
// neStatsKGSet pins every view of the unit (a Bezirk: ~300 MB). A Land would
// be gigabytes, and minutes before the first cell is asked. The window holds
// only the views a walk is near: a 0.025° grid names the KGs whose (padded)
// box covers a position, a view is read when a cell first asks for it and the
// least recently asked ones go when the window is over neStatsWinMaxBytes.
// The walks that use it are local — bins KG box by KG box, sample rows in H3
// order — so a view is read about once per walk.
//
// share() is neStatsKGSet.share cell for cell: the same rows, the same box
// test, the same summed-and-capped weight (invariant 7b).

import (
	"math"
	"sync"
	"sync/atomic"
)

const neStatsWinMaxBytes = 192 << 20 // per window; at most two walk at a time (the estimate, the pass)

var neStatsWinBytes atomic.Int64 // all windows — debug/inflight ne_area_jobs.giant_view_bytes

type neStatsKGWin struct {
	mu     sync.Mutex
	kgs    []string
	boxes  [][4]float64 // padded; zero = no box
	grid   map[[2]int32][]int32
	rows   map[int32][]byte
	use    map[int32]uint64
	tick   uint64
	bytes  int
	last   [2]int32
	lastC  []int32
	onRead func() // a view was read (the estimate counts KGs with it)
	read   int
}

func newNEStatsKGWin(kgs []string) *neStatsKGWin {
	w := &neStatsKGWin{kgs: kgs, boxes: make([][4]float64, len(kgs)), grid: map[[2]int32][]int32{}, rows: map[int32][]byte{}, use: map[int32]uint64{}, last: [2]int32{math.MinInt32, 0}}
	for i, kg := range kgs {
		b, ok := neStatsKGBox(kg)
		if !ok {
			continue
		}
		b = [4]float64{b[0] - neStatsKGPad, b[1] - neStatsKGPad, b[2] + neStatsKGPad, b[3] + neStatsKGPad}
		w.boxes[i] = b
		for x := int32(math.Floor(b[0] / neFidxBinDeg)); x <= int32(math.Floor(b[2]/neFidxBinDeg)); x++ {
			for y := int32(math.Floor(b[1] / neFidxBinDeg)); y <= int32(math.Floor(b[3]/neFidxBinDeg)); y++ {
				w.grid[[2]int32{x, y}] = append(w.grid[[2]int32{x, y}], int32(i))
			}
		}
	}
	return w
}

// view — the rows of KG i (nil: none), read at first use. w.mu held.
func (w *neStatsKGWin) view(i int32) []byte {
	w.tick++
	w.use[i] = w.tick
	if r, ok := w.rows[i]; ok {
		return r
	}
	var r []byte
	if v := neDeclViewOf(w.kgs[i]); v != nil && v.CellsN() > 0 {
		r = v.Rows[:v.CellsN()*neLURowBytes]
	}
	w.read++
	if w.onRead != nil {
		w.onRead()
	}
	w.rows[i] = r
	w.bytes += len(r)
	neStatsWinBytes.Add(int64(len(r)))
	for w.bytes > neStatsWinMaxBytes && len(w.rows) > 1 {
		old, at := int32(-1), w.tick
		for k, t := range w.use {
			if _, held := w.rows[k]; held && t < at {
				old, at = k, t
			}
		}
		if old < 0 {
			break
		}
		w.drop(old)
	}
	return r
}

func (w *neStatsKGWin) drop(i int32) {
	n := len(w.rows[i])
	w.bytes -= n
	neStatsWinBytes.Add(-int64(n))
	delete(w.rows, i)
	delete(w.use, i)
}

// release — the walk is over: nothing stays pinned.
func (w *neStatsKGWin) release() {
	w.mu.Lock()
	for i := range w.rows {
		w.drop(i)
	}
	w.mu.Unlock()
}

func (w *neStatsKGWin) share(id uint64, lon, lat float64) float64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	bin := [2]int32{int32(math.Floor(lon / neFidxBinDeg)), int32(math.Floor(lat / neFidxBinDeg))}
	if bin != w.last {
		w.last, w.lastC = bin, w.grid[bin]
	}
	sum := 0
	for _, i := range w.lastC {
		if b := w.boxes[i]; lon < b[0] || lon > b[2] || lat < b[1] || lat > b[3] {
			continue
		}
		rows := w.view(i)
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
			sum += int(rows[lo*neLURowBytes+8])
		}
	}
	if sum >= 255 {
		return 1
	}
	return float64(sum) / 255
}
