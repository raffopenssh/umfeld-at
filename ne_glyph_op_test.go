package main

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The page and the QGIS project read one table of automatic weights: the same company gives the same figure.
func TestGlyphOpAuto(t *testing.T) {
	for share, w := range map[string][5]float64{ // photo roads relief trees subsidy
		"#ortho":                         {0.5, 0.85, 0.35, 1, 1},
		"#ortho;change":                  {0.7, 0.85, 0.35, 0.6, 1},
		"#ortho;trees;roads":             {0.65, 0.85, 0.35, 1, 1},
		"#ortho;trees=h":                 {0.5, 0.85, 0.35, 1, 1},
		"#relief=slope;roads":            {0.5, 0.55, 0.85, 1, 1},
		"#relief=slope;ortho=0.8":        {0.8, 0.55, 0.6, 1, 1},
		"#relief=slope:0.4;roads=0.9":    {0.5, 0.9, 0.4, 1, 1},
		"#relief=slope:0.85;ortho":       {0.5, 0.55, 0.85, 1, 1},
		"#trees;subsidy;diff":            {0.7, 0.7, 0.5, 0.6, 0.6},
		"#trees;trees.op=0.35;subsidy":   {0.7, 0.7, 0.5, 0.35, 1},
		"#subsidy;subsidy.op=0.45;roads": {0.7, 0.7, 0.5, 0.7, 0.45},
	} {
		v := neQGSViewOf(share)
		g := [5]float64{v.orthoOp, v.roadsOp, v.relOp, v.treeOp, v.subOp}
		for i := range g {
			if math.Abs(g[i]-w[i]) > 1e-9 {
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

// Every combination of flags: opRule of the page = neOpAutoOf.
func TestGlyphOpRuleJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	js := neGlyphOpPage()
	i, j := strings.Index(js, "var OP_RULES="), strings.Index(js, ",OP_HOLD")
	k := strings.Index(js, "function opRule(")
	e := k + strings.Index(js[k:], "\n")
	names := []string{"photo", "roads", "relief", "cover", "trees", "plain", "change", "diff", "subsidy", "near"}
	src := js[i:j] + ";\n" + js[k:e] + "\nvar N='" + strings.Join(names, " ") + "'.split(' '),o=[];for(var m=0;m<1024;m++){var F={};N.forEach(function(n,i){F[n]=!!(m>>i&1)});['photo','roads','relief','trees','change','diff','subsidy'].forEach(function(k){o.push(opRule(k,F,.85))})}console.log(o.join(' '))"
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
	for m := 0; m < 1024; m++ {
		on := map[string]bool{}
		for i, x := range names {
			on[x] = m>>i&1 == 1
		}
		for _, l := range []string{"photo", "roads", "relief", "trees", "change", "diff", "subsidy"} {
			if w := neOpStr(neOpAutoOf(l, on, 0.85)); n >= len(got) || got[n] != w {
				t.Fatalf("%s %v: want %s", l, on, w)
			}
			n++
		}
	}
}
