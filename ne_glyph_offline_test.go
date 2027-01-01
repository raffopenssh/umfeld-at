package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestGlyphOffline — the take-along's pure helpers (neGlyphOfflineCoreJS) under node: box, grids,
// canonical tile key, what is trimmed first.
func TestGlyphOffline(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	p := filepath.Join(t.TempDir(), "offline.js")
	if err := os.WriteFile(p, []byte(neGlyphOfflineCoreJS+"\n"+glyphOfflineHarness), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, p).CombinedOutput(); err != nil {
		t.Fatalf("offline: %v\n%s", err, out)
	}
}

const glyphOfflineHarness = `
var assert=require('assert');
/* sizes: a 2 GB phone and data saver get the small box, a touch device the middle one */
assert.strictEqual(ofSize(2,true,false).r,500);assert.strictEqual(ofSize(8,false,true).r,500);assert.strictEqual(ofSize(4,true,false).r,800);assert.strictEqual(ofSize(8,true,false).r,800);assert.strictEqual(ofSize(8,false,false).r,1200);
assert.strictEqual(ofSize(2,true,false).max,750);assert.strictEqual(ofSize(8,false,false).max,2000);assert.ok(Math.abs(ofEst(1000)-14.5)<2&&Math.abs(ofEst(1600,1600)-ofEst(1600))<1e-9);
/* the largest area of each device fits with every layer on */assert.ok(ofMem(4000,4000)<128*.92&&ofMem(2500,2500)<64*.92&&ofMem(1500,1500)<32);
/* what is on costs less than everything, and the parts are the whole */assert.ok(ofEst(2500,2500,{map:1,trees:1})<ofEst(2500)/2);var sm=0;Object.keys(OF_COST).forEach(function(k){var o={};o[k]=1;sm+=ofEst(900,1700,o)});assert.ok(Math.abs(sm-ofEst(900,1700))<1e-9);
/* each device's default area takes every layer, its largest what is on */[[2,true],[4,true],[8,false]].forEach(function(d){var S=ofSize(d[0],d[1],false);assert.ok(ofAll(2*S.r,2*S.r,S.mb),'default '+d);assert.ok(!ofAll(2*S.max,2*S.max,S.mb),'max '+d)});
/* every address has a layer of the table */var G='/api/v1/ne/glyph/tile?lod=1&i=1&j=2',PT='https://p/tiles/';[[G,'tile','map'],[G+'&v=obs&ss=2','tile','observed'],[G+'&v=subc','tile','subsidy'],[G+'&v=tree&x=d','tile','trees'],['x','apex','trees'],['x','photo','photo'],[PT+'hillshade-1m/14/1/2.avif?v=1','relief','relief'],[PT+'hillshade/14/1/2.png?v=1','relief','relief'],[PT+'traces-1m/14/1/2.avif?v=1','relief','traces'],[PT+'slope-1m/14/1/2.webp','relief','slope'],[PT+'height/13/1/2.webp','relief','height']].forEach(function(x){assert.strictEqual(ofLay(x[0],x[1]),x[2]);assert.ok(OF_COST[x[2]])});
assert.strictEqual(ofCanon(PT+'slope-1m/14/1/2.webp?v=a'),ofCanon(PT+'slope-1m/14/1/2.webp?v=b'));
/* rectangles */var rb=ofBox(16.2,48,500,900),rd=ofDim(rb);assert.ok(Math.abs(rd[0]-1000)<1&&Math.abs(rd[1]-1800)<1);assert.strictEqual(ofKmT(1600,1600),'1.6');assert.strictEqual(ofKmT(1600,1650),'1.6');assert.strictEqual(ofKmT(1000,2100).replace(/\u202f/g,' '),'1 × 2.1');assert.strictEqual(ofKmT(450,450),'0.45');
/* the frame: the free part of the map, shrunk when it would hold more than the device's largest area */var fr=ofFrame(360,500,2,2,750);assert.deepStrictEqual(fr,[360,500,false]);fr=ofFrame(360,500,10,10,750);assert.deepStrictEqual(fr,[150,150,true]);fr=ofFrame(360,500,4,4,750);assert.deepStrictEqual(fr,[360,375,true]);
/* where an area can be placed: the device's largest side is at least OF_MINPX on screen (2.5 km at 156 m a pixel is a speck, at 20 m it is not) */assert.strictEqual(ofFits(1250,156),false);assert.strictEqual(ofFits(1250,20),true);assert.strictEqual(ofFits(1250,0),false);assert.strictEqual(ofFits(750,2*750/OF_MINPX),true);
/* a standing pack says why only when there is a why: a pause between two requests is not a lost signal */assert.strictEqual(ofWhyT(''),'');assert.strictEqual(ofWhyT('retry'),'');assert.ok(/signal/.test(ofWhyT('signal'))&&/pause/.test(ofWhyT('pause')));
/* the box is 2r metres a side */
var b=ofBox(16.24589,48.00721,800),w=(b[2]-b[0])*111320*Math.cos(48.00721*Math.PI/180),h=(b[3]-b[1])*111320;assert.ok(Math.abs(w-1600)<1&&Math.abs(h-1600)<1);
assert.ok(ofIn(b,16.24589,48.00721)&&!ofIn(b,16.27,48.00721)&&ofIn(b,b[2]-1e-6,48.00721)&&!ofIn(b,b[2]-1e-6,48.00721,.6));
/* grids: every tile touching the box, the centre tile first; an edge on a grid line adds no empty row */
var g=ofGrid(b,0.01);assert.deepStrictEqual(g[0],[1624,4800]);assert.ok(g.length>=6&&g.length<=12,'lod1 '+g.length);
g.forEach(function(t){assert.ok((t[0]+1)*0.01>b[0]&&t[0]*0.01<b[2]&&(t[1]+1)*0.01>b[1]&&t[1]*0.01<b[3])});
assert.strictEqual(ofGrid([16.2,48,16.3,48.1],0.1).length,1);assert.ok(ofGrid(b,0.1).length<=4);
var m=ofMerc(b,18);assert.ok(m.length>200&&m.length<360,'z18 '+m.length);assert.ok(ofMerc(b,12).length<=4);
assert.strictEqual(ofBB(1624,4800,0.01),'16.2400,48.0000,16.2500,48.0100');
/* one picture, whatever density or late re-ask; another view or ink is another picture */
var T='/api/v1/ne/glyph/tile?lod=1&i=1&j=2';assert.strictEqual(ofCanon(T+'&ss=2'),T);assert.strictEqual(ofCanon(T+'&v=chg&ds=2&hl=2'),T+'&v=chg');assert.strictEqual(ofCanon(T+'&v=sub&f=1'),T+'&v=sub');assert.notStrictEqual(ofCanon(T+'&v=dif&raw=1'),T+'&v=dif');assert.strictEqual(ofCanon(T+'&v=tree&x=d&ds=4&late=1'),T+'&v=tree&x=d');assert.notStrictEqual(ofCanon(T+'&v=obs&ss=2'),T);
/* trim: the page's own fetches first (oldest first), then planned ones well outside the box (farthest first); nothing planned inside */
var L=[{k:'a',n:10,p:false,t:5},{k:'b',n:10,p:false,t:1},{k:'in',n:10,p:true,t:0,g:[16.2459,48.0072]},{k:'far',n:10,p:true,t:0,g:[16.5,48.0072]},{k:'farther',n:10,p:true,t:0,g:[16.9,48.0072]}];
assert.deepStrictEqual(ofTrimPick(L,15,b),['b','a']);assert.deepStrictEqual(ofTrimPick(L,1000,b),['b','a','farther','far']);assert.deepStrictEqual(ofTrimPick(L,0,b),[]);
`

// The ledger's estimate reads the page's own cost table.
func TestGlyphOfflineCost(t *testing.T) {
	if len(neOfflineCostT) < 12 {
		t.Fatalf("cost table: %d layers", len(neOfflineCostT))
	}
	all, some := neOfflineEstBytes(2500, 2500, ""), neOfflineEstBytes(2500, 2500, "map,trees,nonsense")
	if some <= 0 || some >= all || all < 20<<20 || all > 60<<20 {
		t.Fatalf("all %d, map+trees %d", all, some)
	}
}
