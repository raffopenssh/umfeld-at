package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The 1 m relief's switch: both words of the live check, the zoom range, and one sheet at a time.
func TestGlyphRelM(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	js := `const assert=require('assert');var window={AbortController:AbortController},SRTM='http://p/api/v1',REL='http://p/tiles/hillshade/',REL_VMS=3600000,W=1000,HI_LOD1=100,
hi={on:true},vb={w:5},ot={on:false},rl={on:true,cur:-1,z:{},q:[],attr:''},Z=16,N=8,ans=null,asked=0,views=0,svg={classList:{contains:()=>false}};
function thDk(){return false}function esc(s){return s}function dbgLog(){}function hiLegend(){}function relPump(){}function relSettle(){}function relView(){views++}function relZ(){return Z}function mtCount(z){return N}
function mtFit(z,m,n){while(z>m&&mtCount(z)>n)z--;return z}function mtForget(){}var cleared=0;function relClear(){cleared++}
function fetch(u){assert(u==='http://p/tiles/hillshade-1m.json');asked++;return Promise.resolve(ans===404?{ok:false,status:404}:ans===503?{ok:false,status:503}:{ok:true,json:()=>ans})}
` + strings.Split(neGlyphRelMJS, "function relName(")[0] + `
rmAv=function(){return Promise.resolve(rm.av=true)};
async function ask(a){ans=a;rm.vt=0;rmProbe();await rm.vp}
(async()=>{
await ask(404);assert(!rm.live&&rmZ()===0&&views===0,'not there: 25 m');var n=asked;rmProbe();assert(asked===n&&!rm.vp,'once an hour');
for(const s of [undefined,{},{ready:true},{ready:true,complete:false},{ready:'true',complete:true},{complete:true}]){await ask({status:s});assert(!rm.live,JSON.stringify(s))}
const T=v=>['http://p/m/{z}/{x}/{y}.avif?v='+v],J=v=>({status:{ready:true,complete:true},attribution:'A',tiles:T(v),tiles_webp:['http://p/m/{z}/{x}/{y}.webp?v='+v]});
await ask({status:{ready:true,complete:true}});assert(!rm.live,'no address in the JSON');await ask({status:{ready:true,complete:true},tiles:['javascript:{z}{x}{y}']});assert(!rm.live);
await ask(J(1));assert(rm.live&&rm.attr==='A'&&views===1);assert(rmUrl({z:14,x:3,y:4})==='http://p/m/14/3/4.avif?v=1');
rm.av=false;assert(rmZ()>0&&rmUrl({z:14,x:3,y:4})==='http://p/m/14/3/4.webp?v=1','no AVIF: WebP');rm.av=true;
rmBad();rmBad();assert(rmUrl({z:1,x:1,y:1}).endsWith('.webp?v=1'),'AVIF does not decode: WebP');rmBad();rmBad();assert(rmZ()===0,'nor WebP: 25 m');
cleared=0;await ask(J(2));assert(cleared===1&&rm.live&&rmUrl({z:14,x:3,y:4})==='http://p/m/14/3/4.avif?v=2','rebuilt: new address, squares anew');await ask(J(2));assert(cleared===1);views=1;
assert(rmZ()===15);Z=17;assert(rmZ()===16);Z=13;assert(rmZ()===12);Z=12;assert(rmZ()===0,'below z 12: 25 m');Z=17;N=99;assert(rmZ()===0,'too many squares');N=8;
hi.on=false;assert(rmZ()===0);hi.on=true;rm.bad=4;assert(rmZ()===0,'pictures do not decode');rm.bad=0;
await ask(503);assert(rm.live,'no answer is no news');await ask(404);assert(!rm.live&&views===2,'withdrawn');
var g=()=>({firstChild:1,style:{}});rl.z={14:g(),m15:g()};rl.cur='m15';rmSettle(false);assert(rl.z.m15.style.visibility==='hidden'&&rl.z[14].style.display==='','the old sheet covers the wait');
rmSettle(true);assert(rm.src==='m'&&rl.z.m15.style.visibility===''&&rl.z[14].style.display==='none','then it steps out');
process.exit(0)})().catch(e=>{console.error(e);process.exit(1)})`
	f := filepath.Join(t.TempDir(), "relm.js")
	if err := os.WriteFile(f, []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, f).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
