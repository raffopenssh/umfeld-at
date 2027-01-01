// ne_glyph_offline.go — TAKE-ALONG: the area around the reader kept for this tab, for a walk
// where the signal ends (the tree finder with children: find the tallest tree, no bars).
//
// Not a PWA: no service worker, no storage — a Map of answers (Blobs) in this tab's memory that the
// page's ONE fetch wrapper reads before the network. Closing or reloading the tab ends it; nothing is
// written to the device. Every layer keeps its own code path: a tile evicted from the page's LRUs is
// simply asked again and answered from the pack, so pan / zoom / follow / guide work as online.
//
//	what    the chosen box (default: ofSize() metres around the reader's pinned position or the view
//	        centre): crowns (apex tiles LOD 0·1 + their flags), the pictures of all three LODs —
//	        declared and the profile in view first, then observed, change and roads whether on or
//	        not (one more tap out there must not be a hole) —, the tree sheet at LOD 2, the photo
//	        z 12–18, relief z 13–17 and its finer sheets (ofSheets), the species dictionary (labelling trees offline = the outbox,
//	        ne_glyph_outbox.go)
//	        A small area takes every layer, a large one (ofAll) what is switched on; a layer
//	        switched on later joins it while there is a signal (ofSwitch)
//	reach   three rings, the dearer the level the tighter: the box itself (crowns, LOD 1, photo
//	        z 16–18, relief z 17) · twice the box (LOD 0, photo z 15, relief z 15–16) · ofReach = the
//	        widest view of the near levels (z = HI_LOD0, ~5 km, as tall as the screen) centred on
//	        the box (LOD 2, photo z 12–14, relief z 13–14). So from the box's centre every zoom from
//	        street level out to HI_LOD0 is WHOLE: where the level in use ends, the next coarser one
//	        the pack holds is laid beneath (ofUnder → hiCull's under-LOD rule; photo: ofUz → ot.uz)
//	quiet   what the pack does not hold is not asked while the signal is away (ofSkip / ofSkipU in
//	        hiTile, hiApex, otTile, relTile): no shimmer, no retry timers, no failing requests;
//	        ofWake runs the tile pass again when the signal is back. Crowns and relief end with
//	        their ring (the dashed outline says where) — the pictures and the photo do not
//	choose  ofPick: a frame over the map AS IT IS, a milky veil over the rest (one box-shadow — no
//	        blur, no mask). The page changes neither zoom nor layout; the reader moves the map. The
//	        frame is the free part of the map, or — where that is more than the device's largest
//	        area — the small dashed square of that size. Too far out to place one (ofFits): the
//	        bar asks for a zoom, keep waits, and the menu row is not offered at all (ofFit).
//	        Nothing is fetched before "keep"; resize = the same again.
//	size    default 1 / 1.6 / 2.4 km, largest 1.5 / 2.5 / 4 km a side, byte cap 32 / 64 / 128 MB by
//	        navigator.deviceMemory (≤ 2 GB or data saver / ≤ 4 GB or touch / else). ofEst / ofMem: a
//	        cost per layer (OF_COST), one table for the page and the ledger
//	account once per chosen area the page announces width × height (never where) to
//	        GET /api/v1/ne/glyph/offline — the export gate counts it, an issued key's ledger books
//	        kind "offline" with the estimated bytes; 429 releases the area (docs/accounts.md)
//	follow  the default box (not a chosen one) follows the walker while a signal lasts (re-planned
//	        when the dot comes within 40 % of the edge; what is held is not asked again); passive:
//	        every packable answer the page itself fetched while on is kept too (oldest go first)
//	serve   hard classes (tile, photo, apex, relief) are answered from the pack at once; soft ones
//	        (flags, cell docs, dictionary) only when the network is down or just failed. A tile of
//	        another pixel density (&ss= / &ds=) stands in when down (the <image> is placed, not sized
//	        by its bitmap). cache:'no-cache' and &late=1 always go out and refresh the entry
//	polite  ≤ OF_PAR requests in flight, 1 while the page's own tiles load or fingers are down;
//	        nothing is decoded; 429/503 honour Retry-After; a shut origin (netShut) pauses the queue
//	ui      no button. The export ▾ menu has one row (⛶ area… = lucide scan / resize · stop|release), only
//	        where an area can be placed or one is held. While it loads the map's STATUS NOTE says
//	        so ("offline area · 33 % …", ofSay / ofSayPre), progress runs along the card's rule and
//	        under the link icon, the dashed outline of the box is stronger. A standing pack says
//	        why only when there is a why (ofl.why).
//	thread  the planned requests are fetched by a Worker (ofWk: fetch → Blob → one message); the
//	        progress property lives on the two elements that draw it, never on the figure (an
//	        inherited custom property there restyled the whole map per percent). Fallback: netGo.
//	link    ;offline (default box) · ;offline=WxH (metres, a chosen size, centred on the reader) —
//	        with ;sight it starts with the reader's pin (the one tap), else when the view is in;
//	        never under data saver (hint instead). Written while on.
//	test    TestGlyphOffline (pure helpers), soak step pack (ne_glyph_soak.js)
//	guard   beforeunload asks before the tab drops the area; pgCheck never reloads a tab holding one
//
// Hooks: neGlyph.offline() → state, offline(true|false), offline({r:metres}); soak step `pack`.
// Docs: docs/ne-glyph.md §Take-along. Pure helpers (neGlyphOfflineCoreJS) under node: TestGlyphOffline.
package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

// handleNEGlyphOffline — GET /api/v1/ne/glyph/offline?w=&h= (metres): the page announces a
// take-along once per chosen area, before it fetches. Width and height only — never where.
// It passes the export gate like any export (one unit of the identity's budget; 429 → the page
// releases the area) and lands on an issued key's day ledger as kind "offline" with the
// ESTIMATED bytes over the air (ofEst in the page, the same formula): the pictures themselves
// are ordinary public requests and, for the photo and the crowns, other hosts' — an estimate is
// the only figure there is. accounts.go, docs/accounts.md.
func handleNEGlyphOffline(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	wm, e1 := strconv.Atoi(q.Get("w"))
	hm, e2 := strconv.Atoi(q.Get("h"))
	if e1 != nil || e2 != nil || wm < 50 || hm < 50 || wm > neOfflineMaxM || hm > neOfflineMaxM {
		apiError(w, "w= and h= in metres (50…"+strconv.Itoa(neOfflineMaxM)+") required", 400)
		return
	}
	id, ok := exportGate(w, r)
	if !ok {
		return
	}
	est := neOfflineEstBytes(wm, hm, q.Get("l"))
	exportAccount(id, est)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]interface{}{"ok": true, "w": wm, "h": hm, "est_bytes": est})
}

// neOfflineMaxM — the largest side the page ever asks for (ofSize: 2 × 2000 m), with slack.
const neOfflineMaxM = 4100

// neOfflineCostT — what each layer costs: the page's own table (OF_COST below), read for the ledger:
// [MB a km², MB for the rings beyond the box, MB a km of edge, memory / air]. Measured with
// neGlyph.offline().lay at two sizes; re-measure when a layer is added.
var neOfflineCostT = func() (t map[string][4]float64) {
	_, s, _ := strings.Cut(neGlyphOfflineCoreJS, "var OF_COST=")
	s, _, _ = strings.Cut(s, ";")
	if err := json.Unmarshal([]byte(s), &t); err != nil {
		panic(err)
	}
	return
}()

// neOfflineEstBytes — ofEst of the page. layers: comma-separated names of the table, "" = all.
func neOfflineEstBytes(wm, hm int, layers string) int {
	w, h, mb := float64(wm)/1000, float64(hm)/1000, 0.0
	in := "," + layers + ","
	for k, c := range neOfflineCostT {
		if layers == "" || strings.Contains(in, ","+k+",") {
			mb += w*h*c[0] + c[1] + (w+h)*c[2]
		}
	}
	return int(mb * 1048576)
}

const neGlyphOfflineCSS = `
/* progress: the card's own rule fills in the accent, left to right */
figure.glyph.of-ld .glyph-tip .tsh,figure.glyph.of-ld .glyph-tip .hd+.sh,figure.glyph.of-ld .glyph-tip .hd+.sub+.sh{border-image:linear-gradient(90deg,var(--acc) var(--ofp),var(--rule) var(--ofp)) 1}
figure.glyph.of-fl .glyph-tip .tsh{border-top-color:var(--acc);transition:border-color 1.2s}
/* … and the link icon (next to the menu holding the row) carries the same line, drawn like a pressed view icon's; it stays, thin, while an area is held */
.gt-kk .gt-k{position:relative}
.gt-kk .gt-k::after{content:"";position:absolute;left:.2em;right:.2em;bottom:-.05em;height:1px;border-radius:1px;opacity:0;pointer-events:none;transition:opacity .3s;background:linear-gradient(90deg,var(--acc) var(--ofp),color-mix(in srgb,var(--fg) 22%,transparent) var(--ofp))}
figure.glyph.of-ld .gt-kk .gt-k::after{opacity:1;height:2px}figure.glyph.of-on .gt-kk .gt-k::after{opacity:.6;background:var(--acc)}figure.glyph.of-on.of-pt .gt-kk .gt-k::after{background:repeating-linear-gradient(90deg,var(--acc) 0 3px,transparent 3px 6px)}
@media(max-width:640px),(hover:none){.gt-kk .gt-k::after{left:.45em;right:.45em;bottom:.15em}}
svg.glyph .ofb{fill:none;stroke:var(--acc);stroke-width:1.2;stroke-dasharray:2 5;stroke-linecap:round;vector-effect:non-scaling-stroke;opacity:.55;pointer-events:none}svg.glyph.v-ortho .ofb{stroke:#fff;opacity:.7}svg.glyph .ofb.ld{opacity:.95;stroke-width:1.6;stroke-dasharray:1 4}
/* the chooser: a frame over the map, everything outside it under a milky veil (one box-shadow: no blur, no mask — nothing a weak phone has to composite per frame) */
.glyph-ofp{position:absolute;inset:0;z-index:6;overflow:hidden;pointer-events:none;animation:ofp-in .22s ease-out}@keyframes ofp-in{from{opacity:0}}
.glyph-ofp .f{position:absolute;box-sizing:border-box;border:1.5px solid #fff;border-radius:10px;box-shadow:0 0 0 200vmax color-mix(in srgb,var(--bg) 62%,transparent),0 0 0 1px rgba(0,0,0,.28),inset 0 0 0 1px rgba(0,0,0,.2)}
.glyph-ofp.mx .f{border-style:dashed}.glyph-ofp.no .f{border-style:dotted;opacity:.75}.glyph-ofp button:disabled{opacity:.4;cursor:default;border-color:var(--rule);color:var(--mut)}.gt-xm .fm.o button:disabled{opacity:.4;cursor:default}
.glyph-ofp .b{position:absolute;left:8px;right:8px;bottom:calc(8px + var(--tip-h,0px))/* the height scale is hidden while choosing: its room is the frame's */;display:flex;align-items:center;gap:.5em;padding:.45em .5em .5em .7em;background:var(--bg);border:1px solid var(--rule);border-radius:8px;box-shadow:0 2px 12px rgba(0,0,0,.14);font-size:var(--fz2);line-height:1.35;pointer-events:auto;overflow:hidden}
.glyph-ofp .t{flex:1 1 auto;min-width:0;color:var(--mut);font-variant-numeric:tabular-nums}.glyph-ofp .t b{color:var(--fg);font-weight:600;white-space:nowrap}.glyph-ofp .t em{font-style:normal;color:var(--fg)}
/* the buttons are the export menu's (.gt-xm .fm button); keep = its pressed look */
.glyph-ofp button{flex:0 0 auto;display:inline-block;background:none;border:1px solid var(--rule);border-radius:4px;padding:.05em .55em;margin:0;font:inherit;font-size:.9em;color:var(--fg);cursor:pointer;line-height:1.5}.glyph-ofp button:hover{border-color:color-mix(in srgb,var(--fg) 45%,transparent);background:color-mix(in srgb,var(--fg) 4%,transparent)}.glyph-ofp button.ok,.glyph-ofp button.ok:hover{border-color:var(--acc);color:var(--acc)}
.glyph-ofp button:focus-visible{outline:2px solid var(--acc);outline-offset:1px}
@media(max-width:640px),(hover:none){.glyph-ofp button{padding:.35em .8em}}
/* how much of the tab's room the framed area takes: the bar's bottom edge */
.glyph-ofp .m{position:absolute;left:0;right:0;bottom:0;height:2px;background:var(--rule)}.glyph-ofp .m i{display:block;height:100%;width:0;background:var(--acc);transition:width .2s}
figure.glyph.of-pk .glyph-hint,figure.glyph.of-pk .glyph-trn,figure.glyph.of-pk .glyph-ts,figure.glyph.of-pk .glyph-fsx,figure.glyph.of-pk .gt-n{display:none!important}
@media(prefers-reduced-motion:reduce){.glyph-ofp{animation:none}.glyph-ofp .m i{transition:none}}
.gt-xm .fm.o button[aria-pressed=true]{border-color:var(--acc);color:var(--acc)}.gt-xm .fm.o .off{flex:1 1 100%;min-width:0;white-space:normal;line-height:1.4;font-style:normal;font-variant-numeric:tabular-nums;padding-left:calc(4.7em * .8 / .9 + .39em)}/* nothing held: the limits sit beside the button as a two-line caption, no sentence */.gt-xm .fm.o .off.cap{flex:1 1 7em;padding-left:.25em;font-size:.82em;line-height:1.3}.gt-xm .fm.o button svg{width:1.05em;height:1.05em;fill:none;stroke:currentColor;stroke-width:2;stroke-linecap:round;stroke-linejoin:round;flex:0 0 auto}
`

// neGlyphOfflineCoreJS — no DOM, no page state (TestGlyphOffline).
const neGlyphOfflineCoreJS = `
/* half-side of the box in metres and the byte cap, by device */
function ofSize(mem,coarse,save){return save||mem<=2?{r:500,mb:32,max:750}:(mem<=4||coarse)?{r:800,mb:64,max:1250}:{r:1200,mb:128,max:2000}}
/* what a box of w × h metres takes, by layer (L = {layer:1}, none = every layer): MB over the air, and in the tab's memory (the crowns' JSON unpacked). OF_COST: [MB a km², MB for the rings beyond the box (ofReach), MB a km of edge, memory / air] */
var OF_COST={"map":[0.05,0.4,0.15,1.4],"observed":[0.15,0.6,0.2,1],"change":[0.03,0.05,0.02,1],"diff":[0.05,0.05,0.03,1],"roads":[0.02,0.08,0.02,1],"subsidy":[0.1,0.15,0.05,1],"trees":[0.7,2.75,0.4,2.5],"photo":[1.7,1.3,0.3,1],"relief":[0.16,0.6,0.2,1],"traces":[0.22,0.05,0.05,1],"slope":[0.35,0.33,0.15,1],"height":[0,1.5,0.32,1]};
function ofCost(w,h,L,m){if(h==null)h=w;var s=0;for(var k in OF_COST)if(!L||L[k]){var c=OF_COST[k];s+=(w*h/1e6*c[0]+c[1]+(w+h)/1000*c[2])*(m?c[3]:1)}return s}
function ofEst(w,h,L){return ofCost(w,h,L)}function ofMem(w,h,L){return ofCost(w,h,L,true)}
/* a small area takes every layer: one more tap out there must not be a hole. A large one, where that would fill more than OF_ALL of the tab's room, takes what is switched on; a layer switched on later joins it while there is a signal (ofSwitch). Each device's default area is a small one */
var OF_ALL=.72;function ofAll(w,h,mb){return ofMem(w,h)<=mb*OF_ALL}
/* the layer an address belongs to */
function ofLay(u,c){if(c==='photo')return 'photo';if(c==='apex'||c==='flags')return 'trees';if(c==='relief'){var m=/\/tiles\/(traces|slope|height)(?:-1m)?\//.exec(u);return m?m[1]:'relief'}if(c==='tile'){var v=/&v=([a-z]+)/.exec(u);v=v?v[1]:'';return{obs:'observed',chg:'change',dif:'diff',rd:'roads',sub:'subsidy',subc:'subsidy',tree:'trees'}[v]||'map'}return 'map'}
function ofBox(lon,lat,rx,ry){if(ry==null)ry=rx;var dy=ry/111320,dx=rx/(111320*Math.cos(lat*Math.PI/180));return[lon-dx,lat-dy,lon+dx,lat+dy]}
/* width and height of a box in metres */
function ofDim(b){return[(b[2]-b[0])*111320*Math.cos((b[1]+b[3])/2*Math.PI/180),(b[3]-b[1])*111320]}
/* "1.6" or "1.6 × 2.1" (km) */
function ofKmT(w,h){var f=function(m){return m<995?(m/1000).toFixed(2).replace(/0$/,''):(m/1000).toFixed(1).replace(/\.0$/,'')};return Math.abs(w-h)<=Math.max(w,h)*.06?f((w+h)/2):f(w)+'\u202f\u00d7\u202f'+f(h)}
/* the chooser's frame: the free part of the map (aw × ah px) at mx / my metres a pixel, no side beyond 2·max metres → [w px, h px, capped] */
/* is this zoom one to choose an area at? px = the device's largest side on screen. Too far out it is a speck nobody can place (the row is not offered, the chooser asks for a zoom); the reader zooms, the page never does it for them */
var OF_MINPX=44;function ofFits(maxM,mpp){return mpp>0&&2*maxM/mpp>=OF_MINPX}
/* why a loading pack stands still, for the reader: down = no network / the origin does not answer, wait = the server asked for a pause, held = only retries are left, each with its own time */
function ofWhyT(w){return w==='signal'?' \u00b7 waiting for a signal':w==='pause'?' \u00b7 the server asked for a pause':''/* retry: the dots say it */}
function ofFrame(aw,ah,mx,my,max){var w=Math.min(aw,2*max/mx),h=Math.min(ah,2*max/my);return[w,h,w<aw-.5||h<ah-.5]}
function ofIn(b,lon,lat,k){k=k==null?1:k;var cx=(b[0]+b[2])/2,cy=(b[1]+b[3])/2,hx=(b[2]-b[0])/2*k,hy=(b[3]-b[1])/2*k;return Math.abs(lon-cx)<=hx&&Math.abs(lat-cy)<=hy}
/* tiles of a d-degree grid touching the box, nearest the centre first → [[i,j],…] */
function ofGrid(b,d){var e=1e-9,i0=Math.floor(b[0]/d+e),i1=Math.floor(b[2]/d-e),j0=Math.floor(b[1]/d+e),j1=Math.floor(b[3]/d-e),ci=(b[0]+b[2])/2/d-.5,cj=(b[1]+b[3])/2/d-.5,o=[];for(var i=i0;i<=i1;i++)for(var j=j0;j<=j1;j++)o.push([i,j]);o.sort(function(p,q){return Math.hypot(p[0]-ci,p[1]-cj)-Math.hypot(q[0]-ci,q[1]-cj)});return o}
function ofMX(lon,z){return Math.floor((lon+180)/360*Math.pow(2,z))}function ofMY(lat,z){var r=lat*Math.PI/180;return Math.floor((1-Math.log(Math.tan(r)+1/Math.cos(r))/Math.PI)/2*Math.pow(2,z))}
/* Web-Mercator squares of zoom z touching the box, centre first → [[x,y],…] */
function ofMerc(b,z){var x0=ofMX(b[0],z),x1=ofMX(b[2],z),y0=ofMY(b[3],z),y1=ofMY(b[1],z),cx=(x0+x1)/2,cy=(y0+y1)/2,o=[];for(var x=x0;x<=x1;x++)for(var y=y0;y<=y1;y++)o.push([x,y]);o.sort(function(p,q){return Math.hypot(p[0]-cx,p[1]-cy)-Math.hypot(q[0]-cx,q[1]-cy)});return o}
/* one picture, whatever its pixel density or its late re-ask */
function ofCanon(u){return u.replace(/&(?:ss|ds|late|hl)=\d+/g,'').replace(/(&v=subc?)&f=1/,'$1')/* … or the size its marks are grown to (change, diff: hl), or the fine subsidy wash */.replace(/(\/(?:hillshade|tiles)\/[^?]*)\?v=.*$/,'$1')/* a relief square is the same ground under another version stamp */}
function ofBB(i,j,d){return(i*d).toFixed(4)+','+(j*d).toFixed(4)+','+((i+1)*d).toFixed(4)+','+((j+1)*d).toFixed(4)}
/* which entries go when the pack is over its cap: what the page fetched by itself first (oldest first), then planned ones outside the box (farthest first); never a planned entry inside the box. L = [{k,n,p,t,g}] → keys */
function ofTrimPick(L,over,box){var cx=(box[0]+box[2])/2,cy=(box[1]+box[3])/2,A=L.filter(function(e){return !e.p}).sort(function(a,b){return a.t-b.t}),B=L.filter(function(e){return e.p&&e.g&&!ofIn(box,e.g[0],e.g[1],1.6)}).sort(function(a,b){return Math.hypot(b.g[0]-cx,b.g[1]-cy)-Math.hypot(a.g[0]-cx,a.g[1]-cy)}),out=[];A.concat(B).some(function(e){if(over<=0)return true;out.push(e.k);over-=e.n;return false});return out}
`

const neGlyphOfflineJS = neGlyphOfflineCoreJS + `
/* ── take-along (ne_glyph_offline.go): the area around the reader, kept in this tab's memory and answered by the page's own fetch ── */
var OF_T='/api/v1/ne/glyph/tile?',OF_SUB='/api/v1/ne/glyph/sub',OF_PAS='/api/v1/ne/glyph/passes',OF_PZ=18/* the photo's deepest level in the pack (0.4 m a pixel; z 19 is four times the squares) */,OF_PAR=coarse?4:6,OF_SAVE=!!(navigator.connection&&navigator.connection.saveData);
var OF_OUT=3/* the far ring in box widths (ofReach): whole until the box is a third of the screen's width */,OF_SLOW=2500/* ms the network gets before a held stand-in of the same picture is shown (fetch) */;var ofl={on:false,st:'',lk:false,sz:false,nw:0,n0:0,h0:0,slow:0,skT:0,m:new Map(),alt:{},bytes:0,air:0,cap:0,rx:0,ry:0,cus:false,pk:null,box:null,q:[],fl:0,n:0,tot:0,bad:0,wait:0,T:0,hT:0,pt:0,hit:0,av:0,miss:0,mh:0,wk:0,mL:[],heal:0,el:null,out:false,gen:0,why:'',say:false};
function ofDown(u){return net.fault==='offline'||netShut(netGroup(netWhat(u)))}
function ofClass(u){if(u.charAt(0)==='/'){if(u.indexOf('/api/v1/ne/glyph/tile?')===0)return 'tile';if(u.indexOf('/api/v1/ne/glyph/cell?')===0||u.indexOf('/api/v1/ne/glyph/kg?')===0||u===OF_SUB||u===OF_PAS)return 'doc';return ''}
 if(u.indexOf(ORTHO)===0){var z=parseInt(u.slice(ORTHO.length),10);return z<=OF_PZ?'photo':''}if(u.indexOf(APEX+'?bbox=')===0)return 'apex';if(u.indexOf(SRTM+'/flags?bbox=')===0)return 'flags';if(u.indexOf(REL)===0&&u.indexOf('.png')>0||ofRelZ(u))return 'relief';if(u.indexOf(SRTM+'/trees/taxa/dict')===0||u.indexOf(SRTM+'/trees/taxa/top')===0)return 'dict';return ''}
/* the relief's finer sheets (ne_glyph_relm.go, ne_glyph_relx.go): their addresses come from a TileJSON each, with the version in them */
var OF_TL=SRTM.replace(/\/api\/v1$/,'')+'/tiles/';function ofRelZ(u){if(u.indexOf(OF_TL)!==0)return 0;var m=/^(?:hillshade-1m|traces-1m|slope-1m|height)\/(\d+)\/\d+\/\d+\./.exec(u.slice(OF_TL.length));return m?+m[1]:0}
function ofTplU(u,z,x,y){return u.replace('{z}',z).replace('{x}',x).replace('{y}',y)}
/* [address, first level, last level] of each sheet that is known. Traces come as pictures from z 14; farther out the page makes them from the heights */
function ofSheetL(){var o=[],T=RX_TS;if(rmS.live&&rmU())o.push([rmU(),13,RM_Z1]);if(T.traces.u)o.push([T.traces.u,RX_TN,T.traces.zm||T.traces.z1]);if(T.slope.u)o.push([T.slope.u,13,T.slope.zm||T.slope.z1]);if(T.height.u)o.push([T.height.u,13,T.height.zm||T.height.z1]);return o}
/* a sheet the reader never opened has not been asked for its address yet: asked now, its squares join the running pack */
function ofSheets(){if(!ofl.on||ofDown(REL))return;if(!rl.ver)relVer();if(ofSheetL().length>3)return;ofl.sT=Date.now();var gen=ofl.gen,T=RX_TS;rmProbe();rxProbe1(T.traces);rxProbe1(T.slope);rxProbe1(T.height);Promise.all([rmS.vp,T.traces.p,T.slope.p,T.height.p]).then(function(){if(gen===ofl.gen&&ofl.on&&ofl.box)ofMore(ofPlan(ofl.box))})}
/* no signal: the level of a sheet to show for this view — the one due or the next coarser the pack holds under the whole view, else a finer one. part: none is whole, so the one that covers most (slope and height have nothing else to show). 0 = none */
function ofLv(u,z,z0,z1,n,part){if(!ofl.on||!ofl.m.size)return 0;var L=[],i,b=0,bz=0;for(i=Math.min(z,z1);i>=z0;i--)L.push(i);for(i=Math.max(z0,z+1);i<=z1;i++)L.push(i);for(i=0;i<L.length;i++){if(mtCount(L[i])>n)continue;var w=mtWant(L[i],n),h=w.filter(function(t){return ofHeld(ofTplU(u,t.z,t.x,t.y))}).length/Math.max(1,w.length);if(h===1)return L[i];if(h>b){b=h;bz=L[i]}}return part?bz:0}
function ofHard(c){return c==='tile'||c==='photo'||c==='apex'||c==='relief'}
/* fetch asks here first. A hard entry answers at once; anything else held answers when the network is down; forced re-asks pass */
function ofTake(u,o){if(!ofl.m.size||(o&&(o.cache||o.method&&o.method!=='GET'))||u.indexOf('&late=1')>0)return null;var e=ofl.m.get(u),down=ofDown(u);if(e&&(e.hard||down)){ofl.hit++;return ofAns(e,o)}
 if(!e&&down){var a=ofl.alt[ofCanon(u)];if(a&&(e=ofl.m.get(a))){ofl.av++;return ofAns(e,o)}ofl.miss++;if(ofHard(ofClass(u)))ofl.mh++;if(ofl.mL.push(u)>12)ofl.mL.shift()}return null}
/* … and once more after a request failed (a soft entry, another density of the picture) */
function ofBack(u,o){if(!ofl.m.size||(o&&o.method&&o.method!=='GET'))return null;var k=u.replace('&late=1',''),e=ofl.m.get(k)||ofl.m.get(ofl.alt[ofCanon(k)]||'');if(!e)return null;ofl.av++;return ofAns(e,o)}
function ofStand(u){var a=ofl.alt[ofCanon(u)];return a&&ofl.m.get(a)||null}
/* a view's pass starts (hiTile / hiApex, the first picture asked): what the pack and the network answer from here on is this view's */
function ofMark(){ofl.h0=ofl.hit+ofl.av;ofl.n0=ofl.nw}
/* … and what the status note says of a settled view in place of its seconds: '' = the network took part */
function ofVia(){if(!ofl.m.size)return '';if(ofDown(OF_T))return ofl.skT&&ofl.skT>=(hi.vfAt||0)-60?'edge of offline area':'offline area';return ofl.hit+ofl.av>ofl.h0&&ofl.nw===ofl.n0?'offline area':''}
/* the line is not gone but nothing came through lately (a transport failure in a row, not yet a shut breaker) */
function ofWeak(u){if(ofDown(u))return true;var b=nb[netGroup(netWhat(u))];return !!b&&b.n>0}
function ofAns(e,o){e.t=Date.now();var sg=o&&o.signal;if(sg&&sg.aborted)return Promise.reject(netAbortErr());return Promise.resolve(new Response(e.s===204?null:e.b,{status:e.s,headers:e.h}))}
function ofPendH(h){var x=h['x-ne-tile']||'',m=/(?:^|;)pend=(\d+)/.exec(x),l=/(?:^|;)late=(\d+)/.exec(x);return(m?+m[1]:0)+(l?+l[1]:0)}
function ofOkSt(c,s){return s===200||s===204||(c==='photo'&&s===404)}
/* an answer → {s,h,b,soft}: status, the headers a stored answer needs, the body as a Blob. For crowns the text is looked at once: soft = a KG still pending at the peer, b null = pending and empty (nothing to keep). SELF-CONTAINED — the pack's worker runs this very source (ofWk), no page state in here */
function ofBody(r,c){var s=r.status,h={},a=['content-type','x-ne-tile','retry-after'],i,v;for(i=0;i<a.length;i++){v=r.headers.get(a[i]);if(v)h[a[i]]=v}
 if(s!==200){try{if(r.body&&!r.bodyUsed)r.body.cancel()}catch(e){}return Promise.resolve({s:s,h:h,b:new Blob([])})}
 if(c==='apex')return r.text().then(function(t){var re=/"ready"\s*:\s*false/,bad=re.test(t.slice(0,4000))||re.test(t.slice(-4000)),none=bad&&!/"lon"\s*:\s*\[\s*-?\d/.test(t.slice(0,4000));return{s:s,h:h,b:none?null:new Blob([t],{type:'application/json'}),soft:bad}});
 return r.blob().then(function(b){return{s:s,h:h,b:b}})}
/* THE PACK'S OWN LINE. The planned requests do not run on the page's thread: a Worker fetches, reads the body into a Blob (which lives outside the page's heap) and posts the handle — per answer the page pays one message, not a body read, a copy and a second copy (measured on an emulated phone: a fifth of the main thread while a pack loaded). The queue, the politeness and the breaker stay here. No Worker, a Worker that dies or goes silent → the page's own netGo, for good */
function ofWMsg(e){var d=e.data,ac=typeof AbortController==='function'?new AbortController():null,late=false,T=setTimeout(function(){late=true;if(ac)ac.abort()},d.ms);fetch(d.u,ac?{credentials:'omit',signal:ac.signal}:{credentials:'omit'}).then(function(r){return ofBody(r,d.c)}).then(function(o){clearTimeout(T);o.id=d.id;self.postMessage(o)},function(x){clearTimeout(T);self.postMessage({id:d.id,err:late?'timeout':String(x&&x.message||x||'failed')})})}
var ofw={w:null,dead:false,id:0,p:{},n:0};
function ofWk(){if(ofw.w)return ofw.w;if(ofw.dead||!window.Worker||!window.URL||!URL.createObjectURL||(typeof KX!=='undefined'&&KX.on&&KX.on('ofw')))return null;try{var src=URL.createObjectURL(new Blob([ofBody.toString()+';self.onmessage='+ofWMsg.toString()],{type:'text/javascript'})),w=new Worker(src);w.onmessage=function(e){var d=e.data,q=d&&ofw.p[d.id];if(!q)return;delete ofw.p[d.id];clearTimeout(q.T);q.res(d)};w.onerror=function(e){dbgLog('offline: worker error, the page fetches instead');ofWEnd(true)};ofw.w=w;setTimeout(function(){try{URL.revokeObjectURL(src)}catch(e){}},10000)}catch(x){ofw.dead=true;return null}return ofw.w}
/* dead = never again in this tab (what was in flight is asked again by the page); else the pack ended or was released (what was in flight is dropped) */
function ofWEnd(dead){if(dead)ofw.dead=true;var w=ofw.w,P=ofw.p;ofw.w=null;ofw.p={};try{if(w)w.terminate()}catch(e){}for(var k in P){clearTimeout(P[k].T);P[k].res(dead?null:{err:'stopped'})}}
function ofFetchPg(u,c){return netGo(u,{credentials:'omit'}).then(function(r){return ofBody(r,c)})}
function ofFetch(u,c){var w=ofWk();if(!w)return ofFetchPg(u,c);var g=netGroup(netWhat(u)),abs=u;try{abs=new URL(u,location.href).href}catch(e){}
 return new Promise(function(res){var id=++ofw.id;ofw.n++;ofw.p[id]={res:res,T:setTimeout(function(){dbgLog('offline: worker silent, the page fetches instead');ofWEnd(true)},NET_GET+8000)};try{w.postMessage({id:id,u:abs,c:c,ms:NET_GET})}catch(x){ofWEnd(true)}})
  .then(function(d){if(!d)return ofFetchPg(u,c);if(d.err){if(d.err!=='stopped')netTrip(g);throw new TypeError(d.err)}delete nb[g];return d})}
/* keep one answer (d from ofBody). → 'ok' | 'part' | '' — part = held as a stand-in only (a tree sheet still waiting for a peer block, an apex tile with a KG pending), '' = nothing kept */
function ofKeep(k,c,d,p,g,gen){var b=d.b;if(!b||gen!==ofl.gen)return '';var soft=!!d.soft||(c==='tile'&&ofPendH(d.h)>0),h={};if(d.h['content-type'])h['content-type']=d.h['content-type'];if(d.h['x-ne-tile'])h['x-ne-tile']=d.h['x-ne-tile'];
 var old=ofl.m.get(k);if(old){ofl.bytes-=old.n;p=p||old.p;g=g||old.g}var e={s:d.s,h:h,b:b,n:b.size+200,c:c,hard:ofHard(c)&&!soft,p:!!p,t:Date.now(),g:g||null};ofl.m.set(k,e);ofl.bytes+=e.n;if(!old)ofl.air+=(c==='apex'||c==='flags'||c==='dict'||c==='doc')?b.size/7:b.size;if(c==='tile'||c==='relief')ofl.alt[ofCanon(k)]=k;if(ofl.bytes>ofl.cap)ofTrim();return soft?'part':'ok'}
/* … from a Response (r is consumed here: pass a clone) */
function ofStore(k,c,r,p,g,gen){return ofBody(r,c).then(function(d){return ofKeep(k,c,d,p,g,gen)})}
/* what the page fetched by itself while the pack is on is kept as well (r is the caller's: clone) */
function ofNote(u,o,r){if(!ofl.on||(o&&o.method&&o.method!=='GET'))return;var c=ofClass(u);if(!c||!ofOkSt(c,r.status))return;var late=u.indexOf('&late=1')>0,k=late?u.replace('&late=1',''):u,forced=late||!!(o&&o.cache),e=ofl.m.get(k);if(e&&!forced&&e.hard)return;if(c==='tile'&&!e&&!forced&&ofl.alt[ofCanon(k)])return;if(!e&&ofl.bytes>ofl.cap*.92)return;try{ofStore(k,c,r.clone(),false,null,ofl.gen).catch(function(){})}catch(x){}}
function ofTrim(){if(!ofl.box)return;var L=[];ofl.m.forEach(function(e,k){L.push({k:k,n:e.n,p:e.p,t:e.t,g:e.g})});var ks=ofTrimPick(L,ofl.bytes-ofl.cap*.9,ofl.box);ks.forEach(function(k){var e=ofl.m.get(k);if(!e)return;ofl.bytes-=e.n;ofl.m.delete(k);if(e.c==='tile'||e.c==='relief'){var cn=ofCanon(k);if(ofl.alt[cn]===k)delete ofl.alt[cn]}});if(ks.length)dbgLog('offline: trimmed '+ks.length+' entries')}
/* the widest view of the near levels (z = HI_LOD0) centred on the box, as tall as this screen can be (full screen on a phone: twice its width), joined with b2 */
function ofReach(b,b2){var cx=px((b[0]+b[2])/2),cy=py((b[1]+b[3])/2),asp=Math.min(2,Math.max(AR,window.innerHeight/Math.max(1,window.innerWidth))),hw=Math.max(W/HI_LOD0/2,OF_OUT*(px(b[2])-px(b[0]))/2)/* … or, for a large box, the view in which it is half the screen's width: one looks at one's area whole, with what lies around it (a 2.5 km box on a phone is wider than the HI_LOD0 view) */,hh=Math.max(hw*asp,OF_OUT*(py(b[1])-py(b[3]))/2),a=lonlat(cx-hw,cy+hh),c=lonlat(cx+hw,cy-hh);return[Math.min(b2[0],a[0]),Math.min(b2[1],a[1]),Math.max(b2[2],c[0]),Math.max(b2[3],c[1])]}
/* STAND-IN. No signal, and the view reaches past what is held at the level in use (zoomed out, or at the edge of the area): the next coarser level the pack does hold is laid beneath — the page's own under-LOD rule (hiCull) keeps it on screen for as long as a near picture is missing. Only held pictures are asked, so nothing fails and nothing counts as a miss. Called by the tile pass (hiView) after its own tiles */
function ofHeld(u){var a;return ofl.m.has(u)||!!((a=ofl.alt[ofCanon(u)])&&ofl.m.has(a))}
function ofHas(t,v){return ofHeld(OF_T+'lod='+t.lod+'&i='+t.i+'&j='+t.j+(v?'&v='+v:'')+hiRG(v||''))}
/* … and what is NOT held is not asked while the signal is away: a request that can only fail is a shimmering placeholder, a retry timer and a line in the log, three times over, for every picture beyond the area. The tile pass asks here first (hiTile: by the tile's base picture; hiApex, otTile, relTile: by their own address). When the signal is back the pass runs again (ofWake) */
function ofSkip(t){if(!ofl.on||!ofl.m.size||!ofDown(OF_T)||ofHas(t,''))return false;ofl.skT=performance.now();ofWake();return true}
function ofSkipU(u){if(!ofl.on||!ofl.m.size||!ofDown(u)||ofHeld(u))return false;ofl.skT=performance.now();ofWake();return true}
function ofWake(){if(ofl.wk)return;ofl.wk=setTimeout(function w(){ofl.wk=0;if(!ofl.on||!hi.on)return;if(ofDown(OF_T)){ofl.wk=setTimeout(w,3000);return}hiView(true);/* the line is back: the reader's saved reports go out, then what others said meanwhile comes in (trSync) */if(typeof OBX!=='undefined')OBX.kick();if(typeof trSyncSoon==='function')trSyncSoon(1500)},3000)}
/* the photo's sheet beneath (otView's ot.uz) while the signal is away: the deepest coarser level the pack holds for the whole view — the sharp squares end with the area, the ground does not. -2 = not ours to say */
function ofUz(z){if(!ofl.on||!ofl.m.size||!ofDown(ORTHO))return -2;var held=function(u){var w=mtWant(u,24);return w.length>0&&w.every(function(t){return ofl.m.has(ORTHO+t.z+'/'+t.y+'/'+t.x+'.jpeg')})};if(held(z))return -2;for(var u=Math.min(z-1,OF_PZ-3);u>=12;u--)if(held(u))return u;return z>12?12:-1}
/* how whole the view is: of 12 × 12 points of the view, those no shown picture covers — the declared picture (any level), the photo and the relief when on. All 0 = no hole (soak step pack) */
function ofGaps(){if(!hi.on||!proj)return null;var N=12,P=[],i,j,k;for(i=0;i<N;i++)for(j=0;j<N;j++)P.push([vb.x+vb.w*(i+.5)/N,vb.y+vb.h*(j+.5)/N]);
 var cnt=function(R){var n=0;P.forEach(function(p){if(!R.some(function(r){return p[0]>=r[0]&&p[0]<=r[0]+r[2]&&p[1]>=r[1]&&p[1]<=r[1]+r[3]}))n++});return n},shown=function(im){return !!im&&!!im.parentNode&&im.style.display!=='none'&&im.parentNode.style.display!=='none'},A=[],B=[],C=[];
 for(k in hi.tiles){var e=hi.tiles[k];if(e.v===''&&e.ok&&(shown(e.img)||!e.img&&e.on))A.push([e.t.x,e.t.y,e.t.w,e.t.h])}
 if(ot.on)for(k in ot.tiles){var o=ot.tiles[k];if(o.ok&&(o.empty||shown(o.img)))B.push([o.t.X,o.t.Y,o.t.w,o.t.h])}
 if(rl.on)for(k in rl.tiles){var r=rl.tiles[k];if(r.ok&&(r.empty||shown(r.img)))C.push([r.t.X,r.t.Y,r.t.w,r.t.h])}
 var D=[];if(rxCol())rx.want.forEach(function(t){var q=rx.tiles[t.k];if(q&&(q.nil||shown(q.img)))D.push([t.X,t.Y,t.w,t.h])});
 return{pic:cnt(A),photo:ot.on?cnt(B):0,relief:rl.on&&relW()>=0.02?cnt(C):0,ground:rxCol()?cnt(D):0}}
function ofUnder(lod,want){if(!ofl.on||!ofl.m.size||lod===2||!ofWeak(OF_T))return 0;var miss=function(w){return w.some(function(t){return !ofHas(t,'')})};if(!miss(want))return 0;
 var n=0,put=function(w){w.forEach(function(t){if(ofHas(t,'')){hiTile(t,'');n++}if(view&&ofHas(t,view))hiTile(t,view)})};if(lod===1){var w0=hiWant(0);put(w0);if(!miss(w0))return n}put(hiWant(2));return n}
/* the list for a box: what a walker needs first comes first — crowns and pictures of the walking level, the photo coarse → fine, then the levels one zooms out to */
function ofPlan(b){var Q=[],X=[],seen={},add=function(u,c,g){if(seen[u])return;seen[u]=1;Q.push({u:u,c:c,g:g,n:0})},T=OF_T+'lod=',
  b2=ofBox((b[0]+b[2])/2,(b[1]+b[3])/2,ofl.rx*2,ofl.ry*2)/* zoomed out until the box fits a phone's width, a tall screen shows as much again above and below: the pictures and the coarse photo reach that far, the crowns do not */,bz=ofReach(b,b2)/* … and out to where the box is half the screen's width the far sheet, the coarsest photo and relief lie under the whole screen: where a near picture ends there, ofUnder lays the far one beneath — no hole at any zoom a walker uses */,
  tx=hmOn()?(thDk()?'n':'m'):treeX(),tx2=tx==='p'?(thDk()?'d':'l'):'p',win=tlStr(),
  /* in a small area EVERY layer of the page is taken, whether it is on or not (ofl.all; a large one: what is on, the last line) — out there one more tap must not be a hole (2026-12-04: an area kept with the trees off had no crowns, and diff / subsidy / the photo were never in it). What is on now comes in its place in the walk's order (put → add), the rest after it (→ X) */
  lod=function(l){var d=LOD[l][0];ofGrid(l===0?b2:l===2?bz:b,d).forEach(function(ij){var i=ij[0],j=ij[1],g=[(i+.5)*d,(j+.5)*d],U=T+l+'&i='+i+'&j='+j,inb=l!==0||(i+1)*d>b[0]&&i*d<b[2]&&(j+1)*d>b[1]&&j*d<b[3],put=function(on,u,c){if(on)add(u,c||'tile',g);else X.push([u,c||'tile',g])};
   if(l!==2&&inb){var bb=ofBB(i,j,d);put(hi.tree,APEX+'?bbox='+bb+APEX_Q,'apex');put(hi.tree,SRTM+'/flags?bbox='+bb+'&layer=trees&notes=0&limit=500','flags')}
   add(U+hiRG(''),'tile',g);if(view&&view!=='obs')add(U+'&v='+view+hiRG(view),'tile',g);put(view==='obs',U+'&v=obs'+hiRG('obs'));
   if(cg.on&&win)add(U+'&v=chg&t='+win,'tile',g);put(cg.on&&!win,U+'&v=chg');if(df.on&&df.raw)add(U+'&v=dif&raw=1','tile',g);put(df.on&&!df.raw,U+'&v=dif');put(rd.on,U+'&v=rd');put(sb.on&&!cg.on,U+'&v=sub');put(sb.on&&cg.on,U+'&v=subc');
   if(l!==1/* the cell sheet is drawn from LOD 0 too, between hiFine and the crowns */){put(hi.tree,U+'&v=tree&x='+tx+hiRG('tree'));put(false,U+'&v=tree&x='+tx2+hiRG('tree'))}if(l!==2&&hmOn())put(hi.tree,U+'&v=tree&x=k'+hiRG('tree'));})},
  photo=function(z){ofMerc(z<=OF_PZ-4?bz:z<=OF_PZ-3?b2:b,z).forEach(function(xy){add(ORTHO+z+'/'+xy[1]+'/'+xy[0]+'.jpeg','photo',[mtLon(xy[0]+.5,z),mtLat(xy[1]+.5,z)])})},photos=function(){for(z=OF_PZ-2;z>=12;z--)photo(z);photo(OF_PZ-1);photo(OF_PZ)},pho=ot.on||(typeof sgLinked==='function'&&sgLinked()&&!sg.noPh),z;
 lod(1);if(pho)photos();
 /* a selection stands: its legend figures (land use and trees of the selection, inside the filter when one is on — ivGet) for the whole unit, one small answer; out there the legend reads it in place of the part in view */if(typeof ivWholeU==='function'&&ivWholeU())add(ivWholeU(),'dict',null);add(SRTM+'/trees/taxa/dict','dict',null);add(SRTM+'/trees/taxa/top?limit=24','dict',null);/* what a layer's first tap asks before it draws: the subsidy frame, the passes of the time line */add(OF_SUB,'doc',null);add(OF_PAS,'doc',null);lod(0);lod(2);
 var rv=rl.ver||REL_V0,rel=function(){/* with the 1 m sheet in the pack the 25 m one is only its stand-in far out; not known yet = ofSheets plans once more */var zm=rmS.live||rmS.vp||!rmS.vt?13:17;for(z=13;z<=zm;z++)ofMerc(z<=14?bz:z<=16?b2:b,z).forEach(function(xy){add(REL+z+'/'+xy[0]+'/'+xy[1]+'.png?v='+rv,'relief',[mtLon(xy[0]+.5,z),mtLat(xy[1]+.5,z)])})};var fine=function(){ofSheetL().forEach(function(s){for(z=s[1];z<=s[2];z++)ofMerc(z<=13?bz:z<=15?b2:b,z).forEach(function(xy){add(ofTplU(s[0],z,xy[0],xy[1]),'relief',[mtLon(xy[0]+.5,z),mtLat(xy[1]+.5,z)])})})};if(rl.on){fine();rel()}X.forEach(function(x){add(x[0],x[1],x[2])});if(!pho)photos();if(!rl.on){rel();fine()}var on=ofl.all?null:ofOn();return Q.filter(function(q){if(on&&!on[ofLay(q.u,q.c)])return false;var e=ofl.m.get(q.u);if(e){e.p=true;if(e.hard||!ofHard(q.c))return false}return true})}
/* the layers switched on, by the names of OF_COST; the traces far out are made from the heights */
function ofOn(){var o={map:1};if(view==='obs')o.observed=1;if(cg.on)o.change=1;if(df.on)o.diff=1;if(rd.on)o.roads=1;if(sb.on)o.subsidy=1;if(hi.tree)o.trees=1;if(ot.on||typeof sgLinked==='function'&&sgLinked()&&!sg.noPh)o.photo=1;if(rl.on){o.relief=1;if(rx.m==='traces')o.traces=o.height=1;else if(rx.m==='slope'||rx.m==='height')o[rx.m]=1}return o}
function ofNames(o){var l=Object.keys(o).filter(function(k){return k!=='map'&&!(k==='height'&&o.traces&&rx.m!=='height')&&!(k==='relief'&&(o.traces||o.slope||o.height))});return l.length>1?l.slice(0,-1).join(', ')+' and '+l[l.length-1]:l[0]||''}
/* a large area holds what was on when it was taken. A layer switched on since: fetched while there is a signal (one switched off makes room if room is needed), said in so many words when there is none */
function ofSwitch(){clearTimeout(ofl.wT);if(!ofl.on||!ofl.box)return;ofl.wT=setTimeout(function(){if(!ofl.on||ofl.all||ofl.pk||!ofl.box||applying)return;var o=ofOn(),k=Object.keys(o).sort().join(),nw={},n=0;if(k===ofl.lay)return;for(var i in o)if(!(','+ofl.lay+',').match(','+i+',')){nw[i]=1;n++}
  var down=navigator.onLine===false||ofDown(OF_T),w=2*ofl.rx,h=2*ofl.ry;if(!n){ofl.lay=k;return}if(ofl.no===k)return;
  if(down){if(!ofPlan(ofl.box).length){ofl.lay=k;return}ofl.no=k;showHint(ofNames(nw)+' \u00b7 not in this offline area, comes with the signal',3600);return}
  if(ofMem(w,h,o)>ofl.cap/1048576){ofl.no=k;showHint('no room for '+ofNames(nw)+' in this offline area \u00b7 switch a layer off or take a smaller area',4600);return}
  ofl.no='';ofl.lay=k;ofl.m.forEach(function(e){e.p=false});ofl.q=ofl.q.filter(function(q){return o[ofLay(q.u,q.c)]});var Q=ofPlan(ofl.box);if(Q.length){showHint('adding '+ofNames(nw)+' to the offline area',2600);ofMore(Q)}ofSheets()},1200)}
function ofHere(){if(typeof lcMine==='function'&&lcMine()&&lc.d)return lonlat(lc.d[0],lc.d[1]);return lonlat(vb.x+vb.w/2,vb.y+vb.h/2)}
function ofKm(){return ofKmT(2*ofl.rx,2*ofl.ry)+'\u202fkm'}function ofWho(){return ofl.cus?'':typeof lcMine==='function'&&lcMine()?' around you':' around here'}
function ofMB(v){v/=1048576;return(v<10?v.toFixed(1):Math.round(v))+'\u202fMB'}
/* on: plan the box and start asking; again while on = top up (the walk moved on, a layer came on, the area was resized). o = {rx,ry,c:[lon,lat]} from the chooser or a link; without it the device's default around the reader */
function ofStart(src,o){if(!proj||(!o&&!hi.on)){showHint(coarse?'offline area \u00b7 pinch in to full resolution first':'offline area \u00b7 zoom in to full resolution first',2600);return false}
 var S=ofSize(DEVMEM,coarse,OF_SAVE),c=o&&o.c||ofHere(),first=!ofl.on,rx=o&&o.rx||S.r,ry=o&&o.ry||rx;rx=Math.max(50,Math.min(S.max,rx));ry=Math.max(50,Math.min(S.max,ry));
 var same=!first&&ofl.box&&Math.abs(rx-ofl.rx)<5&&Math.abs(ry-ofl.ry)<5&&ofIn(ofl.box,c[0],c[1],.02);ofl.rx=rx;ofl.ry=ry;ofl.cus=!!(o&&(o.c||o.cus));ofl.sz=!!(o&&o.rx);ofl.cap=S.mb*1048576;ofl.box=ofBox(c[0],c[1],rx,ry);ofl.all=ofAll(2*rx,2*ry,S.mb);ofl.lay=Object.keys(ofOn()).sort().join();ofl.no='';ofl.on=true;ofl.lk=true;ofl.out=false;ofl.pt=Date.now();
 var Q=ofPlan(ofl.box);ofl.q=Q;ofl.n=0;ofl.bad=0;ofl.tot=Q.length+ofl.fl;ofl.st=Q.length||ofl.fl?'load':'ready';dbgLog('offline: plan '+Q.length+' requests, '+Math.round(2*rx)+'\u00d7'+Math.round(2*ry)+' m ('+src+')');ofOutline();ofUI();ofTrim();setHash();ofDone.q=0;
 if(!same){ofAcct(2*rx,2*ry);showHint((first?'keeping ':'offline area now ')+ofKm()+ofWho()+(first?' for offline':'')+' \u00b7 '+ofTakes(ofl.all)+', about '+Math.round(ofEst(2*rx,2*ry,ofl.all?null:ofOn()))+'\u202fMB \u00b7 carry on, the map stays live',5200)}ofPump();ofSheets();return true}
/* the take is announced once per area (ne_glyph_offline.go handleNEGlyphOffline): width and height only, never where. It counts on the reader's key like an export; a refusal (429) releases the area, a dead line does not */
function ofTakes(all){var n;return all?'every layer':(n=ofNames(ofOn()))?'map, '+n:'the map alone'}
function ofAcct(w,h){var hd={},k=typeof xKey==='function'?xKey():'',gen=ofl.gen;if(k&&/^[\x21-\x7e]{8,128}$/.test(k))hd['X-Export-Key']=k;netGo('/api/v1/ne/glyph/offline?w='+Math.round(w)+'&h='+Math.round(h)+(ofl.all?'':'&l='+ofl.lay),{headers:hd,cache:'no-store',credentials:'omit'}).then(function(r){if(r.status!==429||gen!==ofl.gen||!ofl.on)return;ofStop(true);showHint('offline areas are used up for today on this connection \u00b7 a key in the \u25be menu lifts that',6000)}).catch(function(){})}
function ofStop(quiet){if(!ofl.on&&!ofl.lk)return;ofl.gen++;ofl.on=false;ofl.lk=false;ofl.st='';ofl.q=[];ofl.fl=0;ofl.m.clear();ofl.alt={};ofl.bytes=0;ofl.air=0;ofl.box=null;ofl.cus=false;ofl.sz=false;ofl.why='';ofWEnd(false);clearTimeout(ofl.T);clearTimeout(ofl.hT);clearTimeout(ofl.wk);ofl.wk=0;ofOutline();ofUI();setHash();dbgLog('offline: released');if(!quiet)showHint('offline area released',1800)}
/* polite: one request while the page's own tiles are loading or fingers are on the map, OF_PAR otherwise; an origin that is shut waits */
function ofBusy(){return !!pinch||!!drag||(hi.left>0&&!!hiLeftBy())/* a count without a picture of the view behind it (a tile that left the view mid-flight) must not hold the pack at one request for minutes */}
function ofPump(){clearTimeout(ofl.T);if(!ofl.on)return;var now=Date.now();if(now<ofl.wait){ofl.why='pause';ofl.T=setTimeout(ofPump,ofl.wait-now+30);return}var max=ofBusy()?1:OF_PAR,held=[],gen=ofl.gen,dn=0;
 while(ofl.fl<max&&ofl.q.length){var it=ofl.q.shift();if(it.at&&it.at>now){held.push(it);continue}if(ofDown(it.u)){dn++;held.push(it);continue}ofGo(it,gen)}
 /* why it stands still, if it does: said by the row and the status note — and only when true (a pause between two requests is not a lost signal) */ofl.why=ofl.fl?'':dn||(ofl.q.length+held.length&&(navigator.onLine===false||net.fault==='offline'))?'signal':held.length?'retry':'';
 if(held.length){ofl.q=held.concat(ofl.q);ofl.T=setTimeout(ofPump,1500)}else if(ofl.q.length&&max===1)ofl.T=setTimeout(ofPump,500);
 if(!ofl.q.length&&!ofl.fl)ofDone()}
function ofAgain(it,ms,max){it.n++;if(it.n>(max||3)){ofl.bad++;return}it.at=Date.now()+ms;ofl.q.push(it)}
function ofGo(it,gen){ofl.fl++;var u=it.late?it.u+'&late=1':it.u;ofFetch(u,it.c).then(function(d){if(gen!==ofl.gen)return;var s=d.s;
  if(s===429||s===503){var ra=Math.min(30,+d.h['retry-after']||2);ofl.wait=Math.max(ofl.wait,Date.now()+ra*1000);ofAgain(it,ra*1000,5);return}
  if(!ofOkSt(it.c,s)){if(s>=500)ofAgain(it,3000);else ofl.bad++;return}
  var k=ofKeep(it.u,it.c,d,true,it.g,gen);if(k==='ok'){ofl.n++;return}/* a stand-in is held; the finished one is asked for a few more times (the tree sheet's late=1 waits for the peer block) */if(it.n<6){it.late=it.c==='tile';it.n++;it.at=Date.now()+(it.c==='tile'?1200:5000);ofl.q.push(it)}else if(k)ofl.n++;else ofl.bad++})
 .catch(function(x){if(gen===ofl.gen)ofAgain(it,2500*(it.n+1))}).then(function(){if(gen!==ofl.gen)return;ofl.fl=Math.max(0,ofl.fl-1);ofPump();ofUI()})}
function ofDone(){if(!ofl.on||ofl.st!=='load')return;ofl.st=ofl.bad?'part':'ready';ofl.why='';ofWEnd(false);dbgLog('offline: '+ofl.st+' '+ofl.n+'/'+ofl.tot+' '+ofMB(ofl.bytes));ofUI();fig.classList.add('of-fl');setTimeout(function(){fig.classList.remove('of-fl')},1600);
 if(ofl.bad){/* what did not come is asked again later (a re-plan skips what is held) */ofl.heal=Math.min(6,ofl.heal+1);clearTimeout(ofl.hT);ofl.hT=setTimeout(function(){if(ofl.on&&ofl.st==='part')ofTop()},Math.min(120000,10000*Math.pow(2,ofl.heal-1)))}else ofl.heal=0;
 if(!ofDone.q||ofl.bad){ofDone.q=1;showHint(ofl.bad?'offline area \u00b7 '+Math.round(100*ofl.n/Math.max(1,ofl.tot))+'\u202f% kept, the rest follows when the signal allows':'offline area ready \u00b7 '+ofKm()+ofWho()+' \u00b7 kept until this tab closes or reloads',5200)}}
/* top up in place: same box unless the walker left its middle */
function ofTop(){if(!ofl.on||!hi.on||!proj||ofl.pk)return;var c=ofHere(),move=!ofIn(ofl.box,c[0],c[1],.6);if(move){ofl.box=ofBox(c[0],c[1],ofl.rx,ofl.ry);ofl.cus=false}var Q=ofPlan(ofl.box);ofl.pt=Date.now();if(move)ofOutline();if(!Q.length){if(ofl.st==='part'&&!ofl.q.length&&!ofl.fl){ofl.st='ready';ofUI()}return}ofMore(Q,move)}
function ofMore(Q,move){var have={};ofl.q.forEach(function(i){have[i.u]=1});Q=Q.filter(function(i){return !have[i.u]});if(!Q.length&&!ofl.q.length)return;ofl.q=ofl.q.concat(Q);ofl.bad=0;ofl.tot=ofl.n+ofl.q.length+ofl.fl;ofl.st='load';dbgLog('offline: top-up '+Q.length+(move?' (box moved)':''));ofTrim();ofUI();ofPump()}
/* every 4 s while on: the box follows a walker while there is a signal; leaving it without one is said once */
setInterval(function(){if(!ofl.on||!ofl.box||document.hidden||!proj)return;var c=ofHere(),mine=typeof lcMine==='function'&&lcMine(),down=navigator.onLine===false||net.fault==='offline';if(!ofIn(ofl.box,c[0],c[1],1)){if(down&&mine&&!ofl.out){ofl.out=true;showHint('you are leaving the offline area \u00b7 the dashed line is its edge',4200)}}else ofl.out=false;
 if(!down&&mine&&hi.on&&Date.now()-ofl.pt>20000&&!ofIn(ofl.box,c[0],c[1],.6))ofTop();else if(!ofl.all&&ofl.st!=='load')ofSwitch();if(!down&&Date.now()-(ofl.sT||0)>20000)ofSheets()},4000);
window.addEventListener('online',function(){if(ofl.on&&(ofl.q.length||ofl.st==='part'))setTimeout(function(){if(ofl.st==='part')ofTop();else ofPump()},600)});
window.addEventListener('beforeunload',function(e){if(ofl.on&&ofl.m.size>20&&!/[?&]nounload\b/.test(location.search)&&!navigator.webdriver){e.preventDefault();e.returnValue='';return ''}});
/* the dashed edge of the box, one static rect in the svg */
function ofOutline(){var b=ofl.box;if(!b||!ofl.on){if(ofl.el&&ofl.el.parentNode)ofl.el.parentNode.removeChild(ofl.el);ofl.el=null;return}if(!ofl.el){ofl.el=document.createElementNS('http://www.w3.org/2000/svg','rect');ofl.el.setAttribute('class','ofb');svg.appendChild(ofl.el)}var x0=px(b[0]),x1=px(b[2]),y0=py(b[3]),y1=py(b[1]),e=ofl.el;e.setAttribute('x',x0);e.setAttribute('y',y0);e.setAttribute('width',x1-x0);e.setAttribute('height',y1-y0);e.setAttribute('rx',(x1-x0)*.04);e.setAttribute('class',ofl.st==='load'?'ofb ld':'ofb')}
function ofPct(){return ofl.tot?Math.min(100,Math.round(100*(ofl.n+ofl.bad)/ofl.tot)):100}
function ofUI(){var ld=ofl.on&&ofl.st==='load',p=ofPct(),ch=p!==ofUI.p||ld!==ofUI.ld||ofl.why!==ofUI.w;if(p!==ofUI.p||ld!==ofUI.ld){/* on the two elements that draw it, never on the figure: a custom property is inherited, and one written on the figure restyles the whole map (every hexagon, every crown) per percent — that was the phone slowing down while a pack loaded; not on the card's box either (its style is watched: lift()) */var pv=(ld?p:0)+'%',kk=ofUI.kk||(ofUI.kk=tools.querySelector('.gt-kk'));inner.style.setProperty('--ofp',pv);if(kk)kk.style.setProperty('--ofp',pv)}
 if(ld!==ofUI.ld&&ofl.el)ofl.el.setAttribute('class',ld?'ofb ld':'ofb');ofUI.p=p;ofUI.ld=ld;ofUI.w=ofl.why;fig.classList.toggle('of-ld',ld);fig.classList.toggle('of-on',ofl.on&&!ld);fig.classList.toggle('of-pt',ofl.on&&ofl.st==='part');if(ch){var k=tools.querySelector('.gt-kx');if(k)k.title=ofl.on?'export \u00b7 offline area: '+ofLine():'export \u00b7 table, JSON, Sheets, QGIS \u00b7 keep this area for offline';ofSay()}
 if(typeof tXM!=='undefined'&&tXM&&!tXM.hidden){var row=tXM.querySelector('.fm.o');if(row){var now=Date.now();if(!ld||now-(ofUI.t||0)>400){ofUI.t=now;var hh=ofRow();if(hh!==ofUI.rh){ofUI.rh=hh;if(hh)row.outerHTML=hh;else row.parentNode.removeChild(row)}}else if(ch){/* the buttons wait, the figure does not: the row never reads another percent than the note (it read 22 % beside 34 %) */var sp=row.querySelector('.off');if(sp)sp.textContent=ofLine();ofUI.rh=''}}else{ofUI.rh='';/* the menu was opened where no area could be chosen and one is held now (a link's ;offline): its row arrives */var h2=ofl.on?ofRow():'',ur=h2&&tXM.querySelector('.url');if(ur){ur.insertAdjacentHTML('beforebegin',h2);ofUI.rh=h2}}}}
/* THE MAP'S STATUS NOTE names the pack while it loads: 'offline area · 33 % …' in the corner where 'loading · declared 36 …' stands, with the same dots. One slot, one voice — while the page's own pictures load, theirs; the pack takes the slot the moment they are in (hiStatus ends here) and gives it back when it is done. → true = the note is the pack's */
function ofSay(){var ld=ofl.on&&ofl.st==='load'&&!ofl.pk;if(!ld||pgOwes()){if(ofl.say){ofl.say=false;/* the slot goes back: to the page's line if it has one, else straight to what follows a settled view (never the stale '… cells · 29 s') */if(pgOwes())hiStatus();else if(!ivNote())tN.classList.remove('n')}else if(ld&&!ofSay.in&&Date.now()-(ofSay.t||0)>1000){/* the page's line carries the pack's percent in front (ofSayPre): keep it moving, once a second */ofSay.t=Date.now();ofSay.in=1;try{hiStatus()}finally{ofSay.in=0}}return false}
 clearTimeout(hi.st);tN.classList.remove('iv');hx(tN).h='offline area \u00b7 '+ofPct()+'\u202f%'+ofWhyT(ofl.why)+ldots();tN.classList.add('n');ofl.say=true;return true}
function ofSayPre(){return ofl.on&&ofl.st==='load'&&!ofl.pk?'offline area '+ofPct()+'\u202f% \u00b7 ':''}
function ofLine(){return !ofl.on?'':ofKm()+ofWho()+' \u00b7 '+(ofl.st==='load'?ofPct()+'\u202f% \u00b7 '+ofMB(ofl.bytes)+ofWhyT(ofl.why):ofMB(ofl.bytes)+' of '+Math.round(ofl.cap/1048576)+'\u202fMB'+(ofl.st==='part'?' \u00b7 not complete yet':'')+(ofl.all?'':' \u00b7 '+ofTakes(false))+' \u00b7 this tab')}
/* metres a screen pixel at the middle of the view → [x, y] */
function ofMpp(){var r=main.getBoundingClientRect();if(!proj||!r.width)return[0,0];var u=vb.w/r.width,cx=vb.x+vb.w/2,cy=vb.y+vb.h/2,a=lonlat(cx,cy),q=lonlat(cx+u,cy+u);return[(q[0]-a[0])*111320*Math.cos(a[1]*Math.PI/180),(a[1]-q[1])*111320]}
/* an area can be chosen here: full resolution, and the device's largest area is more than a speck on this screen */
function ofFit(){if(!proj||!hi.on)return false;var m=ofMpp();return ofFits(ofSize(DEVMEM,coarse,OF_SAVE).max,Math.max(m[0],m[1]))}
/* the export menu's row (xMenu) */
function ofRow(){var S=ofSize(DEVMEM,coarse,OF_SAVE),fit=ofFit();/* offered only where an area can be placed; a held area keeps its row at every zoom (stop / release must stay in reach) */if(!ofl.on&&!fit)return '';
 return '<div class="fm o"><span class="lb">offline</span>'+(ofl.on?'<button type="button" data-a="ofp"'+(fit?' title="move or resize the kept area"':' disabled title="zoom in to move or resize the kept area"')+'>resize</button><button type="button" data-a="ofl" aria-pressed="true" title="'+(ofl.st==='load'?'stop and drop what was fetched':'drop the kept area from this tab')+'">'+(ofl.st==='load'?'stop':'release')+'</button><span class="off">'+ofLine()+'</span>':'<button type="button" data-a="ofp" title="keep the map, photo and trees of an area in this tab for a walk without signal \u2014 nothing is installed or stored on the device" aria-label="choose an area to keep for a walk without signal"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 7V5a2 2 0 0 1 2-2h2"/><path d="M17 3h2a2 2 0 0 1 2 2v2"/><path d="M21 17v2a2 2 0 0 1-2 2h-2"/><path d="M7 21H5a2 2 0 0 1-2-2v-2"/></svg>area\u2026</button><span class="off cap">\u2264\u202f'+ofKmT(2*S.max,2*S.max)+'\u202fkm \u00b7 '+S.mb+'\u202fMB<br>this tab only</span>')+'</div>'}
function ofToggle(){if(ofl.on)ofStop();else ofPick()}
/* ;offline in a link: with the finder it starts at the reader's pin (the one tap of ;sight), else once the view is in; never by itself under data saver */
function ofLink(wh){if(ofl.on||ofl.lk)return;var lo=wh&&wh.length?{rx:wh[0]/2,ry:wh[1]/2,cus:false}:null;ofl.lk=true;if(OF_SAVE){ofl.lk=false;setTimeout(function(){showHint('data saver is on \u00b7 keep this area for offline from the \u25be menu next to the link',5200)},1400);return}var n=0,t=setInterval(function(){n++;if(ofl.on||!ofl.lk||n>900){clearInterval(t);return}/* the finder's link on a phone: wait for the reader's pin */if(typeof sg==='object'&&sg&&(sg.auto||sg.lk)&&SG_MQ&&SG_MQ.matches&&!(typeof lcMine==='function'&&lcMine()&&lc.d))return;if(!proj||!hi.on||hi.left>0||hi.vP||animating||applying)return;clearInterval(t);ofStart('link',lo)},1000)}
function ofState(){var cls={},mb={};ofl.m.forEach(function(e){cls[e.c]=(cls[e.c]||0)+1;mb[e.c]=(mb[e.c]||0)+e.n});for(var k in mb)mb[k]=Math.round(mb[k]/104857.6)/10;var rz={};ofl.m.forEach(function(e,u){if(e.c==='relief'||e.c==='photo'){var f=ofRelZ(u),z=f?u.slice(OF_TL.length).split('/')[0]+' '+f:e.c.charAt(0)+parseInt(u.slice((e.c==='relief'?REL:ORTHO).length),10);rz[z]=(rz[z]||0)+1}});var ly={};ofl.m.forEach(function(e,u){var a=ly[ofLay(u,e.c)]||(ly[ofLay(u,e.c)]=[0,0]);a[0]+=e.n/1048576;a[1]+=(/^(apex|flags|dict|doc)$/.test(e.c)?e.n/7:e.n)/1048576});return{all:ofl.all,layers:ofl.on?ofl.all?'all':ofl.lay:'',lay:ly,z:rz,relZ:rl.cur,photoZ:ot.cur,mb:mb,slow:ofl.slow,via:ofVia(),on:ofl.on,st:ofl.st,wish:ofl.lk,w:Math.round(2*ofl.rx),h:Math.round(2*ofl.ry),custom:ofl.cus,pick:ofl.pk?{box:ofl.pk.box,capped:ofl.pk.cap,no:ofl.pk.no,text:ofl.pk.txt}:null,fit:ofFit(),why:ofl.why,say:ofl.say,worker:{on:!!ofw.w,dead:ofw.dead,n:ofw.n},box:ofl.box,n:ofl.n,total:ofl.tot,bad:ofl.bad,left:ofl.q.length,inflight:ofl.fl,held:ofl.m.size,by:cls,bytes:ofl.bytes,air:Math.round(ofl.air),cap:ofl.cap,hit:ofl.hit,alt:ofl.av,miss:ofl.miss,missHard:ofl.mh,missed:ofl.mL.slice(),gaps:ofGaps(),pct:ofPct(),line:ofLine()}}
/* ── the chooser: a frame over the map AS IT IS, a milky veil over what stays out. The page changes neither zoom nor layout for it (it used to go full screen, zoom the old box under the frame and zoom back — a view that moves by itself is a reader lost): the reader moves the map under the frame as in every map app. The frame is the free part of the map; where that would hold more than the device's largest area it is the small dashed square of that size in the middle. Too far out for a square one can place (ofFits) → the bar asks for a zoom and keep waits. Nothing is fetched until "keep". ── */
function ofPick(){if(ofl.pk)return;if(!proj){showHint('offline area \u00b7 the map is still loading',2000);return}var S=ofSize(DEVMEM,coarse,OF_SAVE),el=document.createElement('div');el.className='glyph-ofp';
 el.innerHTML='<i class="f"></i><div class="b" role="group" aria-label="offline area"><span class="t" aria-live="polite"></span><button type="button" data-a="x" title="back, nothing changes (Esc)">cancel</button><button type="button" data-a="ok" class="ok">keep</button><i class="m"><i></i></i></div>';main.appendChild(el);
 var pk=ofl.pk={el:el,f:el.firstChild,b:el.querySelector('.b'),t:el.querySelector('.t'),ok:el.querySelector('.ok'),m:el.querySelector('.m i'),S:S,box:null,key:'',tk:'',cap:false,no:false,txt:'',raf:0,iv:0,off:null};
 el.addEventListener('pointerdown',function(e){if(pk.b.contains(e.target))e.stopPropagation()});el.addEventListener('click',function(e){var b=e.target.closest&&e.target.closest('button');if(!b)return;e.stopPropagation();ofPickEnd(b.getAttribute('data-a')==='ok')});
 fig.classList.add('of-pk');hint.classList.remove('on');ofSay();ofPickTick();pk.raf=requestAnimationFrame(ofPickLoop);pk.iv=setInterval(ofPickTick,200);dbgLog('offline: choose');if(!coarse)try{pk.ok.focus({preventScroll:true})}catch(e){}}
function ofPickFree(){var pk=ofl.pk,mr=main.getBoundingClientRect(),br=pk.b.getBoundingClientRect(),m=mr.width<420?12:20,bot=br.height?br.top-mr.top-m:mr.height-m;if(bot-m<48)bot=Math.min(mr.height,m+48);return{mw:mr.width,mh:mr.height,x:m,y:m,w:Math.max(48,mr.width-2*m),h:bot-m}}
/* per frame while the map moves; a slow timer stands in where frames are not delivered (a throttled tab) */
function ofPickLoop(){var pk=ofl.pk;if(!pk)return;pk.raf=requestAnimationFrame(ofPickLoop);ofPickTick()}
function ofPickTick(){var pk=ofl.pk;if(!pk||!proj)return;var F=ofPickFree(),v=svg.style.transform&&live.t?live.t:vb,u=v.w/F.mw,cx=v.x+(F.x+F.w/2)*u,cy=v.y+(F.y+F.h/2)*u,a=lonlat(cx,cy),q=lonlat(cx+u,cy+u),mx=(q[0]-a[0])*111320*Math.cos(a[1]*Math.PI/180),my=(a[1]-q[1])*111320;if(!(mx>0&&my>0))return;
 var fr=ofFrame(F.w,F.h,mx,my,pk.S.max),fw=fr[0],fh=fr[1],fx=F.x+(F.w-fw)/2,fy=F.y+(F.h-fh)/2,no=!hi.on||!ofFits(pk.S.max,Math.max(mx,my)),key=[fx,fy,fw,fh].map(Math.round).join(',')+no;if(key!==pk.key){pk.key=key;var st=pk.f.style;st.left=fx.toFixed(1)+'px';st.top=fy.toFixed(1)+'px';st.width=fw.toFixed(1)+'px';st.height=fh.toFixed(1)+'px'}
 var p0=lonlat(v.x+fx*u,v.y+(fy+fh)*u),p1=lonlat(v.x+(fx+fw)*u,v.y+fy*u);pk.box=[p0[0],p0[1],p1[0],p1[1]];pk.cap=fr[2];pk.no=no;var wm=fw*mx,hm=fh*my,all=ofAll(wm,hm,pk.S.mb),what=ofTakes(all),need=ofMem(wm,hm,all?null:ofOn()),room=pk.S.mb,tk=no?'no':what+'|'+ofKmT(wm,hm)+'|'+Math.round(need)+'|'+fr[2];
 if(tk!==pk.tk){pk.tk=tk;pk.ok.disabled=no;pk.el.classList.toggle('no',no);pk.el.classList.toggle('mx',fr[2]&&!no);
  if(no){pk.txt='zoom in to place the area \u00b7 up to '+ofKmT(2*pk.S.max,2*pk.S.max)+'\u202fkm on this device';pk.t.innerHTML='<b>'+(coarse?'pinch in':'zoom in')+'</b> to place the area \u00b7 up to '+ofKmT(2*pk.S.max,2*pk.S.max)+'\u202fkm on this device';pk.m.style.width='0%'}
  else{pk.txt=ofKmT(wm,hm)+'\u202fkm \u00b7 needs about '+Math.max(1,Math.round(need))+' of '+room+'\u202fMB \u00b7 '+what+(fr[2]?' \u00b7 the largest for this device':'');pk.t.innerHTML='<b>'+ofKmT(wm,hm)+'\u202fkm</b> \u00b7 needs about '+Math.max(1,Math.round(need))+' of '+room+'\u202fMB \u00b7 '+(all?what:'<span title="an area this large takes what is switched on; a smaller one takes every layer">'+esc(what)+'</span>')+(fr[2]?' <em>\u00b7 the largest for this device</em>':'');pk.m.style.width=Math.min(100,100*need/room).toFixed(1)+'%'}}}
/* keep = plan the framed box. The view stays where the reader put it */
function ofPickEnd(ok){var pk=ofl.pk;if(!pk)return;if(ok){ofPickTick();if(pk.no){showHint('offline area \u00b7 '+(coarse?'pinch':'zoom')+' in to place it',2200);return}}cancelAnimationFrame(pk.raf);clearInterval(pk.iv);ofl.pk=null;if(pk.el.parentNode)pk.el.parentNode.removeChild(pk.el);fig.classList.remove('of-pk');var b=pk.box;
 if(ok&&b){var d=ofDim(b);ofStart('choose',{rx:d[0]/2,ry:d[1]/2,c:[(b[0]+b[2])/2,(b[1]+b[3])/2]})}else{dbgLog('offline: choose cancelled');ofSay()}}
document.addEventListener('keydown',function(e){if(!ofl.pk)return;if(e.key==='Escape'){e.preventDefault();e.stopPropagation();ofPickEnd(false)}else if(e.key==='Enter'&&!(e.target&&e.target.tagName==='BUTTON')){e.preventDefault();ofPickEnd(true)}},true);
`
