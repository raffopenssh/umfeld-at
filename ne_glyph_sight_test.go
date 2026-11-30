package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestGlyphSight — the tree-in-sight analysis (neGlyphSightCoreJS) under node: course from fixes,
// compass/course fusion, the cone that widens with the fix accuracy, hysteresis, the rival.
func TestGlyphSight(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	p := filepath.Join(t.TempDir(), "sight.js")
	if err := os.WriteFile(p, []byte(neGlyphSightCoreJS+"\n"+glyphSightHarness), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, p).CombinedOutput(); err != nil {
		t.Fatalf("sight: %v\n%s", err, out)
	}
}

const glyphSightHarness = `
var assert=require('assert');
function T(id,dx,dy,h){return{id:id,dx:dx,dy:dy,h:h}}
function pick(C,o){return sgChoose(C.map(function(c){return T(c.id,c.dx,c.dy,c.h)}),o)}
/* motion: standing inside the receiver's error is not a course; a steady walk north-east is */
var still=[{x:0,y:0,t:0,acc:8},{x:1,y:-1,t:1000,acc:8},{x:-1,y:1,t:2000,acc:8},{x:.5,y:.5,t:3000,acc:8}],m=sgMotion(still,{});
assert.strictEqual(m.walk,false);assert.strictEqual(m.crs,null);
var walk=[0,1,2,3,4].map(function(i){return{x:i*1,y:i*1,t:i*1000,acc:5}});m=sgMotion(walk,{speed:null,heading:null});
assert.strictEqual(m.walk,true);assert.ok(Math.abs(m.crs-45)<1,'course 45, got '+m.crs);assert.strictEqual(m.own,true);assert.ok(Math.abs(m.spd-1.414)<.01);
/* the receiver's own course wins when it has one; a car is not a walker; a teleport is no course */
m=sgMotion(walk,{speed:1.3,heading:50});assert.strictEqual(m.crs,50);assert.strictEqual(m.own,false);assert.strictEqual(m.walk,true);
m=sgMotion(walk,{speed:12,heading:50});assert.strictEqual(m.walk,false);
m=sgMotion([{x:0,y:0,t:0,acc:5},{x:900,y:0,t:1500,acc:5}],{});assert.strictEqual(m.crs,null);assert.strictEqual(m.walk,false);
/* only the last 5 s count */
m=sgMotion([{x:-50,y:0,t:0,acc:5},{x:0,y:0,t:20000,acc:5},{x:0,y:4,t:23000,acc:5}],{});assert.ok(Math.abs(sgDiff(m.crs,0))<1);
/* heading: compass alone standing; blended while walking and agreeing; compass alone when looking sideways; course without a compass; nothing without either */
assert.strictEqual(sgHeading(100,-1,'compass',false,90).h,100);
var h=sgHeading(100,-1,'compass',true,80).h;assert.ok(h<100&&h>90,'blend '+h);
assert.strictEqual(sgHeading(100,-1,'compass',true,200).h,100);
assert.ok(Math.abs(sgHeading(358,-1,'compass',true,6).h-0.8)<.01,'blend over north');
assert.strictEqual(sgHeading(null,-1,'',true,77).h,77);assert.strictEqual(sgHeading(null,-1,'',false,null),null);
assert.strictEqual(sgHeading(100,40,'compass',false,null).tol,12);
/* choose: the tree on the line of sight, not the nearer one beside it */
var C=[T('ahead',0,12,15),T('side',6,5,15),T('behind',0,-4,30)];
var o=pick(C,{h:0,tol:0,acc:3,cur:null});assert.strictEqual(o.t.id,'ahead');assert.strictEqual(o.at,false);
o=pick(C,{h:50,tol:0,acc:3,cur:null});assert.strictEqual(o.t.id,'side');
o=pick(C,{h:180,tol:0,acc:3,cur:null});assert.strictEqual(o.t.id,'behind');
/* nothing in the cone → nothing (never a guess) */
o=pick(C,{h:270,tol:0,acc:3,cur:null});assert.strictEqual(o.t,null);
/* a vague fix widens the cone for NEAR trees only */
var N=[T('near',3,4,10)],F=[T('far',15,20,10)];
assert.strictEqual(pick(N,{h:0,tol:0,acc:2,cur:null}).t,null);assert.strictEqual(pick(N,{h:0,tol:0,acc:12,cur:null}).t.id,'near');assert.strictEqual(pick(F,{h:0,tol:0,acc:12,cur:null}).t,null);
/* at the tree: any direction, and it beats what is ahead */
o=pick([T('here',-1,-2,8),T('ahead',0,10,20)],{h:0,tol:0,acc:4,cur:'ahead'});assert.strictEqual(o.t.id,'here');assert.strictEqual(o.at,true);
/* hysteresis: a slightly better tree does not take over, a clearly better one does; hold freezes it */
var A=T('a',1,10,12),B=T('b',-.5,10,12);
assert.strictEqual(pick([A,B],{h:0,tol:0,acc:3,cur:'a'}).t.id,'a');assert.strictEqual(pick([A,B],{h:0,tol:0,acc:3,cur:null}).t.id,'b');
assert.strictEqual(pick([T('a',5,10,12),T('b',0,10,12)],{h:0,tol:0,acc:3,cur:'a'}).t.id,'b');
assert.strictEqual(pick([T('a',5,10,12),T('b',0,10,12)],{h:0,tol:0,acc:3,cur:'a',hold:true}).t.id,'a');
/* the rival: two trees the fix cannot tell apart — named by height, else by side; none when the fix is sharp or they stand apart */
o=pick([T('tall',-1,10,22),T('small',1.5,10.5,7)],{h:0,tol:0,acc:8,cur:null});assert.strictEqual(o.t.id,'tall');assert.strictEqual(o.r.id,'small');assert.strictEqual(o.word,'the taller');
o=pick([T('l',-1.5,10,12),T('r',1.6,10,12)],{h:0,tol:0,acc:8,cur:null});assert.strictEqual(o.t.id,'l');assert.strictEqual(o.word,'the left one');
o=pick([T('l',-1.5,10,12),T('r',1.6,10,12)],{h:180,tol:0,acc:8,cur:null});assert.strictEqual(o.t,null);
o=pick([T('l',-1.5,-10,12),T('r',1.6,-10,12)],{h:180,tol:0,acc:8,cur:null});assert.strictEqual(o.t.id,'l');assert.strictEqual(o.word,'the right one');
o=pick([T('l',-1.5,10,12),T('r',1.6,10,12)],{h:0,tol:0,acc:0.5,cur:null});assert.strictEqual(o.r,null);assert.strictEqual(o.word,'');
/* no heading at all: the nearest within reach of the fix, else nothing */
o=pick([T('n',2,4,9),T('f',0,20,30)],{h:null,tol:0,acc:5,cur:null});assert.strictEqual(o.t.id,'n');
o=pick([T('f',0,20,30)],{h:null,tol:0,acc:5,cur:null});assert.strictEqual(o.t,null);
/* the clock: 12 ahead, hours to the right, 11 to the left; the hour shown holds until the bearing is clearly past the boundary */
assert.strictEqual(sgClock(0,0),12);assert.strictEqual(sgClock(14,0),12);assert.strictEqual(sgClock(16,0),1);assert.strictEqual(sgClock(-20,0),11);assert.strictEqual(sgClock(-65,0),10);assert.strictEqual(sgClock(180,0),6);
assert.strictEqual(sgClock(17,12),12);assert.strictEqual(sgClock(20,12),1);assert.strictEqual(sgClock(12,1),1);assert.strictEqual(sgClock(-3,1),12);
o=pick([T('r',5,10,12)],{h:0,tol:0,acc:3,cur:null});assert.ok(Math.abs(o.t.brg-26.57)<.1,'brg '+o.t.brg);assert.strictEqual(sgClock(o.t.brg,0),1);
o=pick([T('l',-5,-10,12)],{h:180,tol:0,acc:3,cur:null});assert.strictEqual(sgClock(o.t.brg,0),1);
/* the guide: distance and bearing to one chosen tree, relative to the heading; arrival grows with a vague fix and is sticky (1.6 ×) */
var g=sgGuide(30,30,{h:0,acc:5});assert.ok(Math.abs(g.d-42.43)<.01);assert.ok(Math.abs(g.b-45)<.01);assert.ok(Math.abs(g.brg-45)<.01);assert.strictEqual(g.at,false);
g=sgGuide(-10,0,{h:350,acc:5});assert.ok(Math.abs(g.brg+80)<.01,'brg '+g.brg);assert.strictEqual(sgWay(g,sgClock(g.brg,0)),'9\u202fo\u2019clock');
g=sgGuide(0,50,{h:5,acc:5});assert.strictEqual(sgWay(g,sgClock(g.brg,0)),'ahead');
g=sgGuide(0,-50,{h:null,acc:5});assert.strictEqual(g.brg,null);assert.strictEqual(sgWay(g,0),'S');assert.strictEqual(sgCompass(315),'NW');assert.strictEqual(sgCompass(359),'N');
assert.strictEqual(sgGuide(0,2.9,{h:0,acc:3}).at,true);assert.strictEqual(sgGuide(0,4,{h:0,acc:3}).at,false);assert.strictEqual(sgGuide(0,4,{h:0,acc:10}).at,true);assert.strictEqual(sgGuide(0,4.5,{h:0,acc:3,was:true}).at,true);assert.strictEqual(sgGuide(0,9,{h:0,acc:30,was:true}).at,false);
assert.strictEqual(sgWay(sgGuide(0,1,{h:0,acc:3}),0),'here');
/* the tallest in range: by height, twins and clump-mates dropped, the visited skipped, never beyond SG_FAR */
var TT=[T('a',10,10,30),T('a2',10.2,10,30),T('b',14,12,29),T('c',-100,50,28),T('d',0,200,27),T('far',0,260,45)];
var L=sgTallest(TT,3,20);assert.deepStrictEqual(L.map(function(c){return c.id}),['a','c','d']);
L=sgTallest(TT,1,20,{a:1,a2:1});assert.strictEqual(L[0].id,'b');assert.strictEqual(sgTallest([T('far',0,260,45)],3,20).length,0);
/* beyond 30 m never */
assert.strictEqual(pick([T('x',0,35,30)],{h:0,tol:0,acc:5,cur:null}).t,null);
`
