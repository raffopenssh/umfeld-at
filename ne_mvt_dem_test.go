package main

import (
	"encoding/json"
	"math"
	"os/exec"
	"strings"
	"testing"
)

func TestReliefParse(t *testing.T) {
	for in, want := range map[string]struct {
		m  string
		op float64
	}{"": {"", .5}, "1": {"", 1}, "0.7": {"", .7}, "bare": {"bare", 1}, "slope": {"slope", .85}, "slope:0.4": {"slope", .4}, "height:9": {"height", .85}, "nonsense": {"", .5}} {
		if m, op := neReliefParse(in); m != want.m || math.Abs(op-want.op) > 1e-9 {
			t.Errorf("%q → %q %v, want %q %v", in, m, op, want.m, want.op)
		}
	}
}

// The national grid: known places, and nothing beyond the border.
func TestGround(t *testing.T) {
	g := neGround()
	if g == nil {
		t.Fatal("no grid")
	}
	for _, p := range []struct{ lon, lat, lo, hi float64 }{{16.72, 48.25, 140, 165}, {16.37, 48.21, 150, 200}, {12.694, 47.074, 3200, 3800}} {
		if h, _, ok := g.at(p.lon, p.lat); !ok || h < p.lo || h > p.hi {
			t.Errorf("%v,%v: %v %v", p.lon, p.lat, h, ok)
		}
	}
	if _, _, ok := g.at(11.58, 48.14); ok {
		t.Error("München has no height here")
	}
}

// Page and server draw the traces with one sum.
func TestTracesPage(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	cut := func(name string) string {
		i := strings.Index(neGlyphRelXJS, "function "+name+"(")
		if i < 0 {
			t.Fatal(name)
		}
		s := neGlyphRelXJS[i:]
		return s[:strings.Index(s, "\nfunction ")]
	}
	const w, h = 90, 70
	v := make([]float64, w*h)
	for i := range v {
		v[i] = math.Round(180 + 40*math.Sin(float64(i%w)/9) + 25*math.Cos(float64(i/w)/3) + float64(i*7919%23))
	}
	in, _ := json.Marshal(v)
	js := cut("rxBox") + "\n" + cut("rxTraces") + "\nvar v=Float32Array.from(" + string(in) + ");console.log(JSON.stringify([Array.from(rxTraces(v,90,70,1.6,false)),Array.from(rxTraces(v,90,70,26,true))]))"
	out, err := exec.Command(node, "-e", js).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var page [2][]int
	if err := json.Unmarshal(out, &page); err != nil {
		t.Fatal(err)
	}
	for k, srv := range [][]uint8{neTraces(v, w, h, 1.6, false), neTraces(v, w, h, 26, true)} {
		for i := range srv {
			if d := int(srv[i]) - page[k][i]; d > 1 || d < -1 {
				t.Fatalf("set %d, px %d: server %d, page %d", k, i, srv[i], page[k][i])
			}
		}
	}
}
