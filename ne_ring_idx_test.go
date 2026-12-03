package main

import (
	"math"
	"math/rand"
	"testing"
)

// TestNERingIdx — the banded test answers exactly what the plain one does,
// for points inside, outside, on vertices' latitudes and beyond the box.
func TestNERingIdx(t *testing.T) {
	rnd := rand.New(rand.NewSource(7))
	for c := 0; c < 40; c++ {
		var rings [][][2]float64
		for k := 0; k < 1+rnd.Intn(3); k++ {
			n := 3 + rnd.Intn(900)
			cx, cy, r0 := 14+rnd.Float64(), 47+rnd.Float64(), 0.05+rnd.Float64()*0.2
			ring := make([][2]float64, n)
			for i := range ring {
				a := 2 * math.Pi * float64(i) / float64(n)
				r := r0 * (0.4 + rnd.Float64())
				ring[i] = [2]float64{cx + r*math.Cos(a), cy + r*math.Sin(a)}
				if i > 0 && rnd.Intn(9) == 0 {
					ring[i][1] = ring[i-1][1] // level edges
				}
			}
			rings = append(rings, ring)
		}
		in := neRingsIn(rings)
		for p := 0; p < 4000; p++ {
			x, y := 13.6+rnd.Float64()*1.8, 46.6+rnd.Float64()*1.8
			if p%7 == 0 { // exactly on a vertex' latitude
				v := rings[0][rnd.Intn(len(rings[0]))]
				y = v[1]
			}
			if a, b := neStatsInRings(rings, x, y), in(x, y); a != b {
				t.Fatalf("case %d point %v,%v: plain %v, indexed %v", c, x, y, a, b)
			}
		}
	}
	if neRingsIn(nil)(1, 1) || neRingsIn([][][2]float64{{{0, 0}, {1, 0}}})(0.5, 0) {
		t.Fatal("empty outline holds a point")
	}
}
