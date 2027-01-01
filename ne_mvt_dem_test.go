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

// The far traces carry no seam: two squares side by side agree where they overlap, and only ground is painted.
func TestTracesFarSeam(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	a, b := strings.Index(neGlyphRelXJS, "function rxBox("), strings.Index(neGlyphRelXJS, "function rxTraces(")
	c, d := strings.Index(neGlyphRelXJS, "function rxLit("), strings.Index(neGlyphRelXJS, "function rxDo(")
	if a < 0 || b < a || c < 0 || d < c {
		t.Fatal("functions moved")
	}
	fn := neGlyphRelXJS[a:b]
	js := fn[:strings.LastIndex(fn, "}")+1] + "\n" + neGlyphRelXJS[c:d] + `
var N=128,P=64,M=N+2*P;function H(x,y,hole){return hole&&x>=300?0:5000+Math.round(900*Math.sin(x/31)+600*Math.cos(y/23)+40*Math.sin(x/2.3+y/3.1))}
function sq(x0,hole){var h=new Uint16Array(M*M);for(var y=0;y<M;y++)for(var x=0;x<M;x++)h[y*M+x]=H(x0+x-P,y,hole);return rxFar(h,N,P,10)}
var A=sq(128),B=sq(128+64),m=0,y,x;for(y=0;y<N;y++)for(x=0;x<64;x++)m=Math.max(m,Math.abs(A[4*(y*N+64+x)]-B[4*(y*N+x)]));
var C=sq(192,true),al=0;for(y=0;y<N;y++)for(x=0;x<N;x++){if((C[4*(y*N+x)+3]===255)!==(192+x<300))al++}
console.log(JSON.stringify([m,al]))`
	out, err := exec.Command(node, "-e", js).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var g [2]int
	if err := json.Unmarshal(out, &g); err != nil || g[0] > 2 || g[1] != 0 {
		t.Fatalf("difference between neighbours, wrong alpha: %s %v", out, err)
	}
}
