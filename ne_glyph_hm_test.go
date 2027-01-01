package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestGlyphMosaicSides — a spike under a condition on the mosaic never wears the other side's ink (hmSides).
func TestGlyphMosaicSides(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	i := strings.Index(neGlyphHMJS, "function hmSides(")
	j := strings.Index(neGlyphHMJS, "/* which of them a mark at x,y wears")
	if i < 0 || j < i {
		t.Fatal("hmSides not found")
	}
	js := neGlyphHMJS[i:j] + `
var assert=require('assert'),F='',G=0,TH_N=40;function hotF(){return F}function hmSpk0(){return TH_N+G}
[['',0,2],['hrel>=100',0,2],['hrel>=100,mix>=140',2,2],['mix>=140,hrel>=100,loss=unk,rd>=100,bench<=20',2,2],['mix>=110',1,2],['mix<=70',0,0],['mix<=100',0,1],['mix=50..200',0,2],['mix=140..200',2,2],['mix=100',1,1],['mix=unk',0,2],['mix>=140|sth>=30',0,2],['mix<=70|mix>=140',0,2],['mix<=50|mix<=70',0,0],['mix<=70,mix>=140',0,2],['rd>=100',0,2]].forEach(function(c){assert.deepStrictEqual(hmSides(c[0]),[c[1],c[2]],c[0])});
F='mix>=140';for(G=0;G<3;G++)assert.strictEqual(hmSpk(0,0),TH_N+2,'mixed cells: teal on any ground');F='mix<=70';for(G=0;G<3;G++)assert.strictEqual(hmSpk(0,0),TH_N+1);F='';for(G=0;G<3;G++)assert.strictEqual(hmSpk(0,0),TH_N+G,'no such filter: the ground');
`
	p := filepath.Join(t.TempDir(), "hm.js")
	if err := os.WriteFile(p, []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, p).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
