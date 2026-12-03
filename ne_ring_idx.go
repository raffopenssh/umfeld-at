package main

// ne_ring_idx.go — point-in-outline for many points: the edges of an outline
// bucketed by latitude band, so a cell centre is tested against the few edges
// that cross its band instead of every vertex of the outline.
//
// Same edges, same crossing formula as neStatsInRings — the answer is
// identical point for point (TestNERingIdx); only the edges that cannot cross
// are skipped. A national park's outline has 10⁴–10⁵ vertices and a unit
// 10⁴–10⁶ cells: the plain test was the whole cost of a filtered count over a
// protected area (3 s of 4 s, 2026-12-03).
//
// Built lazily per unit and per request that really walks cells (an answer
// out of the stats memo builds nothing); nothing process-wide is kept.

import (
	"math"
	"sync"
)

type neRingIdx struct {
	y0, inv float64
	n       int
	start   []int32      // band b → edges[start[b]:start[b+1]]
	edges   [][4]float64 // xi, yi, xj, yj
}

const neRingIdxMaxBands = 4096

func neRingIdxBuild(rings [][][2]float64) *neRingIdx {
	y0, y1 := math.Inf(1), math.Inf(-1)
	ne := 0
	for _, r := range rings {
		n := len(r)
		for i, j := 0, n-1; i < n; j, i = i, i+1 {
			if r[i][1] == r[j][1] {
				continue // a level edge never crosses
			}
			ne++
			y0 = math.Min(y0, math.Min(r[i][1], r[j][1]))
			y1 = math.Max(y1, math.Max(r[i][1], r[j][1]))
		}
	}
	ix := &neRingIdx{n: 1}
	if ne == 0 || !(y1 > y0) {
		ix.start = []int32{0, 0}
		return ix
	}
	ix.n = ne / 4
	if ix.n < 1 {
		ix.n = 1
	}
	if ix.n > neRingIdxMaxBands {
		ix.n = neRingIdxMaxBands
	}
	ix.y0, ix.inv = y0, float64(ix.n)/(y1-y0)
	cnt := make([]int32, ix.n+1)
	each := func(f func(b int, e [4]float64)) {
		for _, r := range rings {
			n := len(r)
			for i, j := 0, n-1; i < n; j, i = i, i+1 {
				if r[i][1] == r[j][1] {
					continue
				}
				lo, hi := ix.band(math.Min(r[i][1], r[j][1])), ix.band(math.Max(r[i][1], r[j][1]))
				e := [4]float64{r[i][0], r[i][1], r[j][0], r[j][1]}
				for b := lo; b <= hi; b++ {
					f(b, e)
				}
			}
		}
	}
	each(func(b int, _ [4]float64) { cnt[b+1]++ })
	for b := 0; b < ix.n; b++ {
		cnt[b+1] += cnt[b]
	}
	ix.start = cnt
	ix.edges = make([][4]float64, cnt[ix.n])
	at := make([]int32, ix.n)
	each(func(b int, e [4]float64) {
		ix.edges[cnt[b]+at[b]] = e
		at[b]++
	})
	return ix
}

func (ix *neRingIdx) band(y float64) int {
	b := int((y - ix.y0) * ix.inv)
	if b < 0 {
		return 0
	}
	if b >= ix.n {
		return ix.n - 1
	}
	return b
}

func (ix *neRingIdx) in(x, y float64) bool {
	b := ix.band(y)
	in := false
	for _, e := range ix.edges[ix.start[b]:ix.start[b+1]] {
		if (e[1] > y) != (e[3] > y) && x < (e[2]-e[0])*(y-e[1])/(e[3]-e[1])+e[0] {
			in = !in
		}
	}
	return in
}

// neRingsIn — the membership test of an outline, indexed on first use.
func neRingsIn(rings [][][2]float64) func(x, y float64) bool {
	var once sync.Once
	var ix *neRingIdx
	return func(x, y float64) bool {
		once.Do(func() { ix = neRingIdxBuild(rings) })
		return ix.in(x, y)
	}
}

// inRings — the unit's outline test (indexed when the unit carries one).
func (u *neStatsUnit) inRings(x, y float64) bool {
	if u.ringsIn != nil {
		return u.ringsIn(x, y)
	}
	return neStatsInRings(u.rings, x, y)
}
