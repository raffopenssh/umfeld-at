package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// What the loading note names: every sheet under its own name until it is in the picture, nothing for ever, nothing for a flash.
func TestGlyphLoadNote(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	a, b := strings.Index(neGlyphScript, "function gdOwed(){"), strings.Index(neGlyphScript, "function hiTook(")
	if a < 0 || b < a {
		t.Fatal("gdOwed … hiTook not found")
	}
	c := strings.Index(neGlyphScript, "function relStatus(){")
	if c < 0 {
		t.Fatal("relStatus not found")
	}
	js := `const assert=require('assert');var NOW=1e6;Date.now=()=>NOW;var tm=[],ti=0;function setTimeout(f,ms){tm.push([NOW+ms,f,++ti]);return ti}function clearTimeout(i){tm=tm.filter(q=>q[2]!==i)}
function go(ms){var end=NOW+ms,n=0;for(;;){tm.sort((p,q)=>p[0]-q[0]);if(!tm.length||tm[0][0]>end)break;assert(++n<500);var q=tm.shift();NOW=q[0];q[1]()}NOW=end}
var hi={on:false,tree:false,tiles:{}},rl={on:true,q:[],inflight:0,tiles:{}},rx={on:true,m:'traces',rt:0,want:[],tiles:{},jobs:[],job:null,hi:0},RX_N={'':'shade',bare:'ground',traces:'traces',slope:'slope',height:'height'},ot={on:false,q:[],inflight:0},
 rd={on:false},gf={},sb={},fv={},tro={},hm={},fine={t:{},v:{},w:null},cg={},tl={},hot={on:false},tn={},view='',load=null,data=1,ofl={on:false},tip={},fp='',ask=false,toned='';
function cl(){var s=new Set();return{add:(...a)=>a.forEach(x=>s.add(x)),remove:(...a)=>a.forEach(x=>s.delete(x)),contains:x=>s.has(x)}}
var tN={classList:cl()};function hx(e){return e}function esc(s){return s}function ldots(){return'...'}function ivLift(){}function ofSay(){}function ofSayPre(){return''}function fltProg(){return fp}
function rxToned(){return toned}function rxSrc(){return rx.on}function rxAsk(){return ask}function fvOn(){return false}function troVis(){return !hi.on&&hi.tree}function hmOn(){return false}function hotAct(){return hot.on}
var rb={classList:cl()},gv={querySelector:()=>rb};rb.classList.toggle=(x,on)=>on?rb.classList.add(x):rb.classList.remove(x);
function hiStatus(){if(!hi.on)ldFar()}
` + neGlyphScript[c:c+strings.Index(neGlyphScript[c:], "\n")] + `
` + neGlyphScript[a:b] + `
var note=()=>tN.classList.contains('n')?tN.h.replace(/\u00a0/g,' '):'';
/* a flash from the cache says nothing */rl.inflight=2;ldKick();go(150);rl.inflight=0;go(1000);assert.equal(note(),'');assert(!tm.length,'no idle timer');
rl.inflight=2;rx.want=[{k:'a'},{k:'b'},{k:'c'}];rx.tiles={a:{},b:{},c:{ok:true,nil:true}};ldKick();go(700);assert.equal(note(),'loading \u00b7 relief 2 \u00b7 traces 2...');
rl.inflight=0;rx.tiles.a={ok:true,ld:true};rx.tiles.b={ok:true};rx.jobs=[{e:rx.tiles.b}];go(5000);assert.equal(note(),'loading \u00b7 traces 1...','still being worked out');
rx.jobs=[];go(2000);assert.equal(gdOwed().n,1,'answered, not shown yet');go(3000);assert.equal(gdOwed().n,0,'never for ever');assert.equal(note(),'');assert(!tm.length);
/* the address is still being read */rx.on=false;ask=true;ldKick();go(600);assert.equal(note(),'loading \u00b7 traces...');ask=false;go(600);assert.equal(note(),'');
/* heights without a span are not waited for */rx.on=true;rx.m='height';rx.want=[{k:'d'}];rx.tiles={d:{ok:true}};assert.equal(gdOwed().n,0);rx.hi=5;assert.equal(gdOwed().x,1);rx.tiles.d.ld=true;
hi.tree=true;tro.bl='k';ot.on=true;ot.inflight=3;tn.on=true;tn.tl='x';ldKick();go(600);assert.equal(note(),'loading \u00b7 photo 3 \u00b7 trees \u00b7 names...');tro.bl='';ot.inflight=0;tn.tl='';go(600);assert.equal(note(),'');
/* full resolution: beside the tiles */hi.on=true;hi.tiles={p:{v:'',ok:false}};rl.q=[1];rx.m='slope';rx.tiles.d={};assert.equal(hiLeftBy(),'declared 1 \u00b7 relief 1 \u00b7 slope 1');toned='bare';rx.on=false;rx.m='bare';assert.equal(hiLeftBy(),'declared 1 \u00b7 ground 1');
/* the button: a square that never reaches the picture lets go of it by itself — also when no request started the timer (an offline area answers from the tab, netGo is never asked) */
go(9000);rl.q=[];hi.tiles={};go(1000);var bz=()=>rb.classList.contains('busy');assert(!bz());assert(!tm.length,'no idle timer, full resolution');rl.tiles={z:{bk:NOW}};relStatus();assert(bz());go(2500);assert(bz(),'still owed');go(1000);assert.equal(gdOwed().n,0);assert(!bz(),'not busy for ever');assert(!tm.length);
rl.tiles={z:{bk:NOW-2990}};relStatus();assert(bz());go(400);assert(!bz(),'gone before the first look of the timer');assert(!tm.length);
`
	f := filepath.Join(t.TempDir(), "load.js")
	if err := os.WriteFile(f, []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, f).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
