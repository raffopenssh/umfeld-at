package main

import (
	"encoding/json"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The page and the QGIS project read one table of automatic weights: the same company gives the same figure.
func TestGlyphOpAuto(t *testing.T) {
	for share, w := range map[string][5]float64{ // photo roads relief trees subsidy
		"#ortho":                         {0.5, 0.85, 0.35, 0.85, 0.55},
		"#ortho;change":                  {0.65, 0.85, 0.35, 0.6, 0.7},
		"#change;ortho":                  {0.8, 0.85, 0.35, 0.6, 0.55},
		"#subsidy;ortho":                 {0.8, 0.85, 0.35, 0.7, 0.55},
		"#ortho;subsidy":                 {0.65, 0.85, 0.35, 0.7, 1},
		"#ortho;subsidy;v=obs":           {0.35, 0.85, 0.35, 0.7, 0.35},
		"#ortho;v=obs":                   {0.35, 0.85, 0.35, 0.85, 0.55},
		"#ortho;trees;roads":             {0.6, 0.85, 0.35, 1, 0.55},
		"#trees;ortho;roads":             {0.7, 0.85, 0.35, 0.85, 0.55},
		"#subsidy;ortho=0":               {0.8, 0.7, 0.5, 0.7, 1},
		"#relief=slope;ortho=0.8":        {0.8, 0.55, 0.45, 0.85, 0.55},
		"#ortho=0.8;relief=slope":        {0.8, 0.55, 0.7, 0.85, 0.55},
		"#trees;relief=slope":            {0.5, 0.55, 0.85, 0.75, 0.55},
		"#relief=slope;trees;change":     {0.8, 0.55, 0.85, 0.6, 0.7},
		"#relief=slope:0.4;roads=0.9":    {0.5, 0.9, 0.4, 1, 1},
		"#trees;trees.op=0.35;subsidy":   {0.8, 0.7, 0.5, 0.35, 1},
		"#subsidy;subsidy.op=0.45;roads": {0.8, 0.7, 0.5, 0.7, 0.45},
	} {
		v := neQGSViewOf(share)
		only := map[int]bool{0: v.ortho, 1: v.roads, 2: v.relief, 3: v.trees, 4: v.sub} // the weight of a layer that is off is nobody's
		g := [5]float64{v.orthoOp, v.roadsOp, v.relOp, v.treeOp, v.subOp}
		for i := range g {
			if only[i] && math.Abs(g[i]-w[i]) > 1e-9 {
				t.Errorf("%s: %v, want %v", share, g, w)
				break
			}
		}
	}
	if v := neQGSViewOf(""); v.treeOp != 1 || v.subOp != 1 || v.difOp != 1 || v.orthoOp != 0.5 {
		t.Errorf("no share link: %+v", v)
	}
	for _, f := range []string{"trees.op=0", "trees.op=x", "trees.op=2", "photo.op=0.5", "trees=0.5", ".op=0.5"} {
		if _, _, ok := neOpFlag(f); ok {
			t.Errorf("%s was read", f)
		}
	}
	if sv := neWhereParseShare("#trees;trees.op=0.35;change;change.op=0.5"); len(sv.dropped) > 0 {
		t.Errorf("dropped %v", sv.dropped)
	}
}

// Every combination of flags in many orders: opRule of the page = neOpAutoOf.
func TestGlyphOpRuleJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	js := neGlyphOpPage()
	i, j := strings.Index(js, "var OP_RULES="), strings.Index(js, ",OP_HOLD")
	k := strings.Index(js, "function opRule(")
	e := k + strings.Index(js[k:], "\n")
	names := []string{"photo", "roads", "relief", "trees", "change", "diff", "subsidy", "lu", "cover", "plain", "near"}
	layers := []string{"photo", "roads", "relief", "trees", "change", "diff", "subsidy", "lu"}
	type c struct {
		F   map[string]bool
		Seq []string
	}
	var cs []c
	r := rand.New(rand.NewSource(1))
	for m := 0; m < 1<<len(names); m++ {
		x := c{F: map[string]bool{}, Seq: []string{}}
		for i, n := range names {
			x.F[n] = m>>i&1 == 1
			if i < 8 && x.F[n] {
				x.Seq = append(x.Seq, n)
			}
		}
		r.Shuffle(len(x.Seq), func(a, b int) { x.Seq[a], x.Seq[b] = x.Seq[b], x.Seq[a] })
		cs = append(cs, x)
	}
	in, _ := json.Marshal(cs)
	ls, _ := json.Marshal(layers)
	src := js[i:j] + ";\n" + js[k:e] + "\nvar o=[];" + string(in) + ".forEach(function(c){c.F.seq=c.Seq;" + string(ls) + ".forEach(function(k){o.push(opRule(k,c.F,.85))})});console.log(o.join(' '))"
	f := filepath.Join(t.TempDir(), "r.js")
	if err := os.WriteFile(f, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, f).CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	got := strings.Fields(string(out))
	n := 0
	for _, x := range cs {
		for _, l := range layers {
			if w := neOpStr(neOpAutoOf(l, x.F, x.Seq, 0.85)); n >= len(got) || got[n] != w {
				t.Fatalf("%s %v: want %s", l, x, w)
			}
			n++
		}
	}
}
