package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGlyphFarLines(t *testing.T) {
	// two ways that meet are one line, whichever way they were drawn; a third at the joint would end it
	c := neFarChain([][][2]float64{{{0, 0}, {1, 0}}, {{2, 0}, {1, 0}}})
	if len(c) != 1 || len(c[0]) != 3 {
		t.Fatalf("chain: %v", c)
	}
	if c := neFarChain([][][2]float64{{{0, 0}, {1, 0}}, {{2, 0}, {1, 0}}, {{1, 0}, {1, 5}}}); len(c) != 3 {
		t.Errorf("a junction ends a line: %v", c)
	}
	if s := neFarSimplify([][2]float64{{0, 0}, {1, .01}, {2, 0}, {2, 3}}, .1); len(s) != 3 {
		t.Errorf("simplify: %v", s)
	}
	// a stretch drawn twice (two carriageways on one pixel) is inked once
	if d := neFarPath([][][2]float64{{{0, 0}, {10, 0}}, {{10, 0}, {0, 0}}}, false); strings.Count(d, "M") != 1 {
		t.Errorf("path: %q", d)
	}
	if d := neFarPath([][][2]float64{{{0, 0}, {4, 0}, {4, 4}, {0, 0}}}, true); !strings.HasSuffix(d, "z") {
		t.Errorf("a lake is closed: %q", d)
	}
	neGlyphLoadFrame() // the frame the projection needs
	x, y := neGlyphProj(14, 47.6)
	x2, _ := neGlyphProj(15, 47.6)
	if km := neFarLen([][2]float64{{x, y}, {x2, y}}); km < 74 || km > 76.5 {
		t.Errorf("one degree at 47.6 N is 75 km, got %.1f", km)
	}
	for k, want := range map[string]string{"road/trunk": neFarMotor, "road/primary": neFarPrim, "road/residential": "", "water/stream": ""} {
		p := strings.Split(k, "/")
		if got := neFarClass(p[0], p[1]); got != want {
			t.Errorf("%s: %q", k, got)
		}
	}
	long, short := [][2]float64{{0, 0}, {3000, 0}}, [][2]float64{{0, 50}, {20, 50}}
	d := neFarDraw(map[string][][][2]float64{neFarMotor: {long}}, map[string][][][2]float64{"Big": {long}, "Brook": {short}}, nil)
	if d[neFarMotor] == "" || strings.Count(d[neFarRiver], "M") != 1 {
		t.Errorf("draw: %v", d)
	}
}

// TestGlyphFarPage: the page's side — how the sheets step back over the photo, and the wiring that must not get lost.
func TestGlyphFarPage(t *testing.T) {
	for _, s := range []string{"gfSync()", "gfHost()", "gfLegend()", "gfPhOp()", "hi.on?10:GF_Z"} {
		if !strings.Contains(neGlyphScript, s) {
			t.Errorf("page script lost %q", s)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	fn := func(name string) string {
		i := strings.Index(neGlyphFarJS, "function "+name+"(")
		if i < 0 {
			t.Fatalf("no %s", name)
		}
		return strings.SplitN(neGlyphFarJS[i:], "\n", 2)[0] + "\n"
	}
	js := "const assert=require('assert');var ot={on:true,op:.5},hi={on:false},flt={f:''},view='',op={lu:1},svg={classList:{contains:()=>false}},lu={},hand=null,luHand=()=>hand;" + fn("gfFade0") + fn("gfFade") + fn("gfVeil") + fn("gfBack") + fn("gfMark") + fn("gfPhOp") + `
var a=gfFade();assert(a<.3,'over the photo the declared sheet is a tint');flt.f='x';assert(gfFade()>a,'a filter keeps more');
ot.op=1;assert(gfFade()>=.08&&gfPhOp()===1);ot.op=.5;assert(gfPhOp()>.5);hi.on=true;assert(gfFade()===1&&gfPhOp()===.5,'close in: the reader number as is');
hi.on=false;ot.on=false;assert(gfFade()===1);
hand=.1;assert(gfFade()===.1&&gfMark()===1&&gfVeil()===1,'a faint profile leaves claims, change and veil alone');hand=null;
view='obs';op.lu=.3;assert(gfFade()<.5&&gfMark()===1,'observed steps back under the claims');
ot.on=true;ot.op=1;assert(gfMark()>=.5,'marks stay readable over a full photo');`
	f := filepath.Join(t.TempDir(), "far.js")
	if err := os.WriteFile(f, []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, f).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
