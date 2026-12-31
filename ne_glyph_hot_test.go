package main

import (
	"bytes"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/uber/h3-go/v4"
)

// TestGlyphHot — the places of a result: the fold keeps every cell at every level, the page's planner
// picks the level by the zoom, never draws a mark narrower than HOT_MIN, steps away where the veil shows cells.
// TestGlyphHotNoWash — the marks lay nothing over the map: roads, relief and matches keep their ink at every zoom.
func TestGlyphHotNoWash(t *testing.T) {
	for _, w := range []string{"g.hot .hv", "hot.gv", "hot.hw"} {
		if strings.Contains(neGlyphHotCSS+neGlyphHotJS, w) {
			t.Errorf("%s is back", w)
		}
	}
}

func TestGlyphHot(t *testing.T) {
	for _, w := range []string{"hotRow(Wh)", "hotTap(p)", "hotSet(spots,true)", "tnSet(names,true)", "rdPick(", "p.push('names')", "p.push(hotHashTok())", "function hotVRow()", "hotVRow():''", "function hotFrame(any)", "function hotFSt()", "function hotMvB(c)", "function hotFit()", "function hotFr()", "function hotLeave()", "&ow=", "function hiEp(on)", "hotTrees(HA)", "function rdZ()", "rdTitle()", "function hotTH(h,lo)"} {
		if !strings.Contains(neGlyphScript, w) {
			t.Errorf("page wiring lost: %s", w)
		}
	}
	if err := neGlyphLoadFrame(); err == nil {
		var ids []uint64
		for _, ll := range [][2]float64{{47.3, 14.9}, {47.3004, 14.9004}, {47.31, 14.93}, {46.9, 15.6}} {
			c, _ := h3.LatLngToCell(h3.NewLatLng(ll[0], ll[1]), 12)
			ids = append(ids, uint64(c))
		}
		back := neHotIDs(&neStatsCells{body: neStatsCellsBody(ids), scale: 1, n: len(ids)})
		if len(back) != len(ids) {
			t.Fatalf("ids round trip: %d of %d", len(back), len(ids))
		}
		lv := neHotFold(back, nil, 49, 6000)
		if len(lv) != 6 || lv[0].Res != 5 || lv[2].Res != 7 || lv[5].Res != 10 {
			t.Fatalf("levels: %+v", lv)
		}
		for _, l := range lv {
			s := 0
			for _, n := range l.N {
				s += n
			}
			if s != 4*49 || len(l.X) != len(l.N) || l.Edge <= 0 {
				t.Errorf("res %d: sum %d, edge %v", l.Res, s, l.Edge)
			}
		}
		if r := lv[2].Edge / lv[4].Edge; r < 6.5 || r > 7.5 {
			t.Errorf("res 7 / res 9 edge = %v, want ~7", r)
		}
		// cell-exact: the finest level is the stands — the two cells 50 m apart are one, the others their own
		ex := neHotFold(back, []byte{104, 113, 100, 0}, 1, 6000)
		if l := ex[len(ex)-1]; len(ex) != 6 || !l.Stand || len(l.N) != 3 || l.N[0]+l.N[1]+l.N[2] != 4 {
			t.Errorf("stands: %+v", ex[len(ex)-1])
		}
		// heights ride along: every level says the tallest tree of its marks; the stand of two cells takes the taller
		for _, l := range ex {
			mx := 0.0
			for _, h := range l.H {
				mx = math.Max(mx, h)
			}
			if len(l.H) != len(l.N) || mx != 56.5 {
				t.Errorf("res %d heights: %v", l.Res, l.H)
			}
		}
		if lv[0].H != nil {
			t.Errorf("no heights kept, none said: %v", lv[0].H)
		}
		// the memo blob carries them behind the body, and an old blob still reads
		acc := &neStatsAcc{ids: []uint64{back[2], back[0], back[1], back[0]}, idh: []byte{100, 104, 113, 106}}
		c := neStatsCellsOf(acc)
		_, blob := neStatsMemoBlobs(&neStatsEnvelope{}, c)
		c2 := neStatsCellsBlob(blob)
		if got := neHotIDs(c2); len(got) != 3 || !bytes.Equal(c2.ht, []byte{106, 113, 100}) || !bytes.Equal(c2.body, c.body) {
			t.Errorf("heights round trip: ids %d ht %v", len(got), c2.ht)
		}
		_, blob = neStatsMemoBlobs(&neStatsEnvelope{}, &neStatsCells{body: neStatsCellsBody(ids), scale: 1, n: len(ids)})
		if c3 := neStatsCellsBlob(blob); c3.ht != nil || len(neHotIDs(c3)) != 4 {
			t.Errorf("a list without heights: %+v", c3.ht)
		}
		for _, l := range lv {
			if l.Stand {
				t.Errorf("a sample has no stands: res %d", l.Res)
			}
		}
		if got := neHotFold(back, nil, 1, 1); len(got) != 3 || got[2].Res != 7 {
			t.Errorf("a level beyond the bound is left out, res 7 stays: %+v", got)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	p := filepath.Join(t.TempDir(), "hot.js")
	h := `
var assert=require('assert'),L=[{edge:17,x:[100,500],y:[100,100],n:[30,1]},{edge:6.4,x:[98,104,500],y:[99,103,100],n:[10,20,1]},{edge:2.4,x:[98,99,104,500],y:[99,98,103,100],n:[4,6,20,1]}];
assert.strictEqual(hotLevel(L,.2),0);assert.strictEqual(hotLevel(L,.5),0);assert.strictEqual(hotLevel(L,1.1),1);assert.strictEqual(hotLevel(L,3),2);assert.strictEqual(hotLevel(L,50),2);
var P=hotPlan(L,.1,0,0,1000,1000);assert.strictEqual(P.li,0);assert.ok(P.big&&Math.abs(P.R*.1*2-HOT_MIN)<1e-9,'a far hexagon is HOT_MIN px wide');assert.deepStrictEqual(P.ix,[0,1]);
P=hotPlan(L,3,90,90,110,110);assert.strictEqual(P.li,2);assert.ok(!P.big&&P.R===2.4);assert.deepStrictEqual(P.ix,[0,1,2]);
assert.ok(!hotOut(L,3,true)&&hotOut(L,5,true)&&!hotOut(L,5,false)&&hotOut(L,.1,false,true),'crowns on screen: the marks step away');
['ht>=40','htmax>=30','tn>=2','hrel>=100','grow>=80','mix>=140,hrel>=100','sl>=20,mos<=.5','sth>=30'].forEach(function(f){assert.ok(hotTreeF(f),f+': about trees, spikes at every zoom')});['','sl>=20','d=forest','road<=100'].forEach(function(f){assert.ok(!hotTreeF(f),f)});
assert.strictEqual(hotWalk([{res:7,k:1},{res:9}]).k,1);assert.strictEqual(hotWalk([{res:7},{res:10,stand:true,k:2}]).k,2);
assert.strictEqual(tnDepth(7),0);assert.strictEqual(tnDepth(.6),2);assert.strictEqual(tnDepth(.3),3);assert.strictEqual(tnDepth(.001),8);
assert.strictEqual(tnBox(14.31,47.02,14.69,47.21),'14.25,47,14.75,47.25');assert.strictEqual(tnBox(14.33,47.03,14.71,47.2),'14.25,47,14.75,47.25','a pan asks nothing new');
assert.strictEqual(hotAdmOf('Weng \u00b7 Admont','Gstatterstein',true,false),'Weng');assert.strictEqual(hotAdmOf('Eberstallzell \u00b7 Eberstalzell','Sch\u00f6rberg',true,true),'Eberstallzell');assert.strictEqual(hotAdmOf('Eberstallzell \u00b7 Eberstalzell','Eberstalzell',true,true),'');assert.strictEqual(hotAdmOf('Weng \u00b7 Admont','Gstatterstein',true,true),'Weng, Admont');assert.strictEqual(hotAdmOf('Weng \u00b7 Admont','Gstatterstein',false,true),'Admont');assert.strictEqual(hotAdmOf('Weng \u00b7 Admont','Weng',true,false),'Admont','never the toponym twice');assert.strictEqual(hotAdmOf('Admont \u00b7 Admont','Admont',true,true),'');assert.strictEqual(hotAdmOf('Admont','Kalbling',true,true),'Admont');
assert.strictEqual(hotMax(L[0]),30);assert.strictEqual(hotH(1,30),HOT_H0);assert.strictEqual(hotH(30,30),HOT_H1);assert.ok(hotH(8,30)>hotH(2,30));assert.ok(hotB(HOT_H0)<hotB(HOT_H1)&&hotB(HOT_H1)===HOT_B);assert.strictEqual(hotH(1,1),HOT_H0);
assert.deepStrictEqual(hotRank(L[2]),[2,1,0,3]);var LH={x:[1,2,3,4],n:[4,6,20,1],h:[56.5,52,50,56.5]};assert.deepStrictEqual(hotRank(LH),[2,1,0,3],'by size unless asked');assert.deepStrictEqual(hotRank(LH,'h'),[0,3,1,2],'tallest first, the larger of two equals first');assert.deepStrictEqual(hotRank(L[2],'h'),[2,1,0,3],'no heights: by size');var HB=hotBins(LH.h);assert.deepStrictEqual([HB.lo,HB.st,HB.hi,HB.c.length,HB.c[0],HB.c[4],HB.c[13]],[50,.5,56.5,14,1,1,2]);assert.strictEqual(hotBinOf(HB,52),4);assert.strictEqual(hotBinAt(HB,.5),4,'the nearest bar that holds a stand');assert.strictEqual(hotBinAt(HB,.99),13);assert.strictEqual(hotBins([0,0]),null);assert.strictEqual(hotBins([3,60]).st,5);assert.strictEqual(hotL7([{res:5},{res:6},{res:7,k:1},{res:8}]).k,1);
assert.ok(/^M96\.80 100\.00Q/.test(hotSpike(100,100,3.2,40))&&/100\.00 60\.00Q/.test(hotSpike(100,100,3.2,40)),hotSpike(100,100,3.2,40));
var T=tnFold([[0,0,'A'],[2,0,'A'],[100,100,'B'],[1,1,'C'],[1,1,'C'],[1,1,'C']]);assert.deepStrictEqual(T.map(function(p){return p.n+p.w}),['C3','A2','B1']);assert.strictEqual(T[1].x,1);
assert.deepStrictEqual(tnPick(T,-50,-50,200,200,1,9).map(function(p){return p.n}),['C','B'],'A lies under C');assert.deepStrictEqual(tnPick(T,-50,-50,200,200,1,9,[[90,90,110,110]]).map(function(p){return p.n}),['C']);assert.strictEqual(tnPick(T,-50,-50,200,200,1,0).length,0);
assert.deepStrictEqual(tnPick(T,-50,-50,200,200,1,9,null,function(p){return p.n!=='C'}).map(function(p){return p.n}),['A','B'],'outside the selection: no name, and no room taken');
var V=[0,0,1000,1000],pt=function(w,m,must,x,tip){return lblPut(x||500,tip||400,tip?tip+50:450,100,10,true,5,V,w,m,must)};
var a0=pt([],[]);assert.ok(a0.x===500&&a0.y===395,'over its tip');var a1=pt([],[[455,380,460,392]]);assert.ok(a1&&a1.x!==500&&!lbHit(a1.B,[[455,380,460,392]]),'aside of another spike');
a1=pt([],[[300,300,700,396]]);assert.ok(a1.a==='start'&&a1.x>500&&a1.x<510&&!a1.c,'flush beside its needle');
a1=pt([],[[300,300,700,396],[520,380,530,450]]);assert.ok(a1.a==='end'&&a1.x<500&&a1.x>490,'the other side');assert.strictEqual(pt([],[[0,0,1000,1000]]),null);
a1=pt([],[[0,0,498,1000],[502,0,1000,1000],[499,396,501,450]],true);assert.ok(a1&&a1.c>0,'the headline stands, what is under it waits');assert.ok(Math.abs((a1.B[0]+a1.B[2])/2-500)<=60&&a1.B[3]>=390,'at its spike');assert.strictEqual(pt([[0,0,1000,1000]],[],true),null,'words never on words');
assert.ok(lbCov([0,0,10,10],[[1,0,2,40]],10)>lbCov([0,0,10,10],[[1,0,2,10],[3,0,4,10],[5,0,6,10]],10),'three small ones rather than a tall one');
var big={edge:17,x:[],y:[],n:[]},fine={edge:6.4,x:[],y:[],n:[]};for(var i=0;i<HOT_N+5;i++){fine.x.push(i%50);fine.y.push(i/50|0);fine.n.push(1)}big.x=[1];big.y=[1];big.n=[HOT_N+5];
assert.strictEqual(hotPlan([big,fine],3,0,0,100,100).li,0,'too many marks: the coarser level');
var NM={'80301':'Dornbirn','80207':'Bregenz','803':'Dornbirn','802':'Bregenz','8':'Vorarlberg','7':'Tirol'},nf=function(k){return NM[k]||''},rep=function(c,n){var o=[];while(n--)o.push(c);return o};
assert.deepStrictEqual(hotAutoOf(rep('80301',9).concat(rep('80207',1)),nf),['Dornbirn',5]);assert.deepStrictEqual(hotAutoOf(rep('80301',6).concat(rep('80207',4)),nf),['Dornbirn \u2013 Bregenz',5]);
assert.deepStrictEqual(hotAutoOf(rep('80301',3).concat(rep('80302',3),rep('80303',3),rep('80207',1)),nf),['Dornbirn',3],'three Gemeinden: their Bezirk');
assert.deepStrictEqual(hotAutoOf(rep('80301',3).concat(rep('80401',3),rep('80101',2),rep('70801',2)),nf),['Vorarlberg \u2013 Tirol',1]);assert.deepStrictEqual(hotAutoOf([],nf),['',0]);assert.deepStrictEqual(hotAutoOf(rep('10101',3).concat(rep('30101',3),rep('60101',3)),nf),['\u00d6sterreich',0]);
`
	if err := os.WriteFile(p, []byte(neGlyphHotCoreJS+h), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, p).CombinedOutput(); err != nil {
		t.Fatalf("hot: %v\n%s", err, out)
	}
}
