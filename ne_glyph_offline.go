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
//	        z 12–18, relief z 13–17, the species dictionary (labelling trees offline = the outbox,
//	        ne_glyph_outbox.go)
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
//	choose  ofPick: the map goes full screen and moves under a frame, a milky veil over the rest
//	        (one box-shadow — no blur, no mask); the bar says the size in km and what it needs of
//	        the tab's room, cancel / keep. Zoomed out past the device's largest area the frame
//	        shrinks and turns dashed. Nothing is fetched before "keep"; resize = the same again.
//	size    default 1 / 1.6 / 2.4 km, largest 1.5 / 2.5 / 4 km a side, byte cap 28 / 56 / 110 MB by
//	        navigator.deviceMemory (≤ 2 GB or data saver / ≤ 4 GB or touch / else). ofEst: ~3.6 MB a
//	        km² + 5 MB (the rings beyond the box) over the air (measured 17.4 MB for 1.3 × 2.1 km), × 1.3 in memory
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
//	ui      no button. The export ▾ menu has one row (choose area… / resize · stop|release);
//	        progress runs along the card's rule (the line under its head) and under the link icon,
//	        which stays underlined while an area is held; a dashed outline on the map marks the box.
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
	"net/http"
	"strconv"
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
	est := neOfflineEstBytes(wm, hm)
	exportAccount(id, est)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]interface{}{"ok": true, "w": wm, "h": hm, "est_bytes": est})
}

// neOfflineMaxM — the largest side the page ever asks for (ofSize: 2 × 2000 m), with slack.
const neOfflineMaxM = 4100

// neOfflineEstBytes — ofEst of the page: ~3.6 MB a km² (photo z 12–18, every picture layer, the crowns), 5 MB for the rings beyond the box, the rest grows with the edge.
func neOfflineEstBytes(wm, hm int) int {
	w, h := float64(wm), float64(hm)
	return int((w*h/1e6*3.6 + 5 + (w+h)/1600) * 1048576)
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
svg.glyph .ofb{fill:none;stroke:var(--acc);stroke-width:1.2;stroke-dasharray:2 5;stroke-linecap:round;vector-effect:non-scaling-stroke;opacity:.55;pointer-events:none}svg.glyph.v-ortho .ofb{stroke:#fff;opacity:.7}
/* the chooser: a frame over the map, everything outside it under a milky veil (one box-shadow: no blur, no mask — nothing a weak phone has to composite per frame) */
.glyph-ofp{position:absolute;inset:0;z-index:6;overflow:hidden;pointer-events:none;animation:ofp-in .22s ease-out}@keyframes ofp-in{from{opacity:0}}
.glyph-ofp .f{position:absolute;box-sizing:border-box;border:1.5px solid #fff;border-radius:10px;box-shadow:0 0 0 200vmax color-mix(in srgb,var(--bg) 62%,transparent),0 0 0 1px rgba(0,0,0,.28),inset 0 0 0 1px rgba(0,0,0,.2)}
.glyph-ofp.mx .f{border-style:dashed}
.glyph-ofp .b{position:absolute;left:8px;right:8px;bottom:calc(8px + var(--tip-h,0px) + var(--ts-h,0px));display:flex;align-items:center;gap:.5em;padding:.45em .5em .5em .7em;background:var(--bg);border:1px solid var(--rule);border-radius:8px;box-shadow:0 2px 12px rgba(0,0,0,.14);font-size:var(--fz2);line-height:1.35;pointer-events:auto;overflow:hidden}
.glyph-ofp .t{flex:1 1 auto;min-width:0;color:var(--mut);font-variant-numeric:tabular-nums}.glyph-ofp .t b{color:var(--fg);font-weight:600;white-space:nowrap}.glyph-ofp .t em{font-style:normal;color:var(--fg)}
/* the buttons are the export menu's (.gt-xm .fm button); keep = its pressed look */
.glyph-ofp button{flex:0 0 auto;display:inline-block;background:none;border:1px solid var(--rule);border-radius:4px;padding:.05em .55em;margin:0;font:inherit;font-size:.9em;color:var(--fg);cursor:pointer;line-height:1.5}.glyph-ofp button:hover{border-color:color-mix(in srgb,var(--fg) 45%,transparent);background:color-mix(in srgb,var(--fg) 4%,transparent)}.glyph-ofp button.ok,.glyph-ofp button.ok:hover{border-color:var(--acc);color:var(--acc)}
.glyph-ofp button:focus-visible{outline:2px solid var(--acc);outline-offset:1px}
@media(max-width:640px),(hover:none){.glyph-ofp button{padding:.35em .8em}}
/* how much of the tab's room the framed area takes: the bar's bottom edge */
.glyph-ofp .m{position:absolute;left:0;right:0;bottom:0;height:2px;background:var(--rule)}.glyph-ofp .m i{display:block;height:100%;width:0;background:var(--acc);transition:width .2s}
figure.glyph.of-pk .ofb,figure.glyph.of-pk .glyph-hint,figure.glyph.of-pk .glyph-trn,figure.glyph.of-pk .glyph-ts,figure.glyph.of-pk .glyph-fsx,figure.glyph.of-pk .gt-n{display:none!important}
@media(prefers-reduced-motion:reduce){.glyph-ofp{animation:none}.glyph-ofp .m i{transition:none}}
.gt-xm .fm.o button[aria-pressed=true]{border-color:var(--acc);color:var(--acc)}.gt-xm .fm.o .off{flex:1 1 100%;min-width:0;white-space:normal;line-height:1.4;font-style:normal;font-variant-numeric:tabular-nums;padding-left:3.6em}
`

// neGlyphOfflineCoreJS — no DOM, no page state (TestGlyphOffline).
const neGlyphOfflineCoreJS = `
/* half-side of the box in metres and the byte cap, by device */
function ofSize(mem,coarse,save){return save||mem<=2?{r:500,mb:28,max:750}:(mem<=4||coarse)?{r:800,mb:56,max:1250}:{r:1200,mb:110,max:2000}}
/* over-the-air estimate in MB for a box of w × h metres: ~3.6 MB a km² (photo z 12–18, every picture layer, the crowns), 5 MB for the rings beyond the box (ofReach), the rest grows with the edge — measured 17.4 MB for 1.3 × 2.1 km. ofMem: what it takes in the tab's memory (the JSON unpacked) */
function ofEst(w,h){if(h==null)h=w;return w*h/1e6*3.6+5+(w+h)/1600}function ofMem(w,h){return ofEst(w,h)*1.3}
function ofBox(lon,lat,rx,ry){if(ry==null)ry=rx;var dy=ry/111320,dx=rx/(111320*Math.cos(lat*Math.PI/180));return[lon-dx,lat-dy,lon+dx,lat+dy]}
/* width and height of a box in metres */
function ofDim(b){return[(b[2]-b[0])*111320*Math.cos((b[1]+b[3])/2*Math.PI/180),(b[3]-b[1])*111320]}
/* "1.6" or "1.6 × 2.1" (km) */
function ofKmT(w,h){var f=function(m){return m<995?(m/1000).toFixed(2).replace(/0$/,''):(m/1000).toFixed(1).replace(/\.0$/,'')};return Math.abs(w-h)<=Math.max(w,h)*.06?f((w+h)/2):f(w)+'\u202f\u00d7\u202f'+f(h)}
/* the chooser's frame: the free part of the map (aw × ah px) at mx / my metres a pixel, no side beyond 2·max metres → [w px, h px, capped] */
function ofFrame(aw,ah,mx,my,max){var w=Math.min(aw,2*max/mx),h=Math.min(ah,2*max/my);return[w,h,w<aw-.5||h<ah-.5]}
function ofIn(b,lon,lat,k){k=k==null?1:k;var cx=(b[0]+b[2])/2,cy=(b[1]+b[3])/2,hx=(b[2]-b[0])/2*k,hy=(b[3]-b[1])/2*k;return Math.abs(lon-cx)<=hx&&Math.abs(lat-cy)<=hy}
/* tiles of a d-degree grid touching the box, nearest the centre first → [[i,j],…] */
function ofGrid(b,d){var e=1e-9,i0=Math.floor(b[0]/d+e),i1=Math.floor(b[2]/d-e),j0=Math.floor(b[1]/d+e),j1=Math.floor(b[3]/d-e),ci=(b[0]+b[2])/2/d-.5,cj=(b[1]+b[3])/2/d-.5,o=[];for(var i=i0;i<=i1;i++)for(var j=j0;j<=j1;j++)o.push([i,j]);o.sort(function(p,q){return Math.hypot(p[0]-ci,p[1]-cj)-Math.hypot(q[0]-ci,q[1]-cj)});return o}
function ofMX(lon,z){return Math.floor((lon+180)/360*Math.pow(2,z))}function ofMY(lat,z){var r=lat*Math.PI/180;return Math.floor((1-Math.log(Math.tan(r)+1/Math.cos(r))/Math.PI)/2*Math.pow(2,z))}
/* Web-Mercator squares of zoom z touching the box, centre first → [[x,y],…] */
function ofMerc(b,z){var x0=ofMX(b[0],z),x1=ofMX(b[2],z),y0=ofMY(b[3],z),y1=ofMY(b[1],z),cx=(x0+x1)/2,cy=(y0+y1)/2,o=[];for(var x=x0;x<=x1;x++)for(var y=y0;y<=y1;y++)o.push([x,y]);o.sort(function(p,q){return Math.hypot(p[0]-cx,p[1]-cy)-Math.hypot(q[0]-cx,q[1]-cy)});return o}
/* one picture, whatever its pixel density or its late re-ask */
function ofCanon(u){return u.replace(/&(?:ss|ds|late)=\d+/g,'').replace(/(\/hillshade\/[^?]*)\?v=.*$/,'$1')/* a relief square is the same ground under another version stamp */}
function ofBB(i,j,d){return(i*d).toFixed(4)+','+(j*d).toFixed(4)+','+((i+1)*d).toFixed(4)+','+((j+1)*d).toFixed(4)}
/* which entries go when the pack is over its cap: what the page fetched by itself first (oldest first), then planned ones outside the box (farthest first); never a planned entry inside the box. L = [{k,n,p,t,g}] → keys */
function ofTrimPick(L,over,box){var cx=(box[0]+box[2])/2,cy=(box[1]+box[3])/2,A=L.filter(function(e){return !e.p}).sort(function(a,b){return a.t-b.t}),B=L.filter(function(e){return e.p&&e.g&&!ofIn(box,e.g[0],e.g[1],1.6)}).sort(function(a,b){return Math.hypot(b.g[0]-cx,b.g[1]-cy)-Math.hypot(a.g[0]-cx,a.g[1]-cy)}),out=[];A.concat(B).some(function(e){if(over<=0)return true;out.push(e.k);over-=e.n;return false});return out}
`

const neGlyphOfflineJS = neGlyphOfflineCoreJS + `
/* ── take-along (ne_glyph_offline.go): the area around the reader, kept in this tab's memory and answered by the page's own fetch ── */
var OF_T='/api/v1/ne/glyph/tile?',OF_PZ=18/* the photo's deepest level in the pack (0.4 m a pixel; z 19 is four times the squares) */,OF_PAR=coarse?4:6,OF_SAVE=!!(navigator.connection&&navigator.connection.saveData);
var ofl={on:false,st:'',lk:false,m:new Map(),alt:{},bytes:0,air:0,cap:0,rx:0,ry:0,cus:false,pk:null,box:null,q:[],fl:0,n:0,tot:0,bad:0,wait:0,T:0,hT:0,pt:0,hit:0,av:0,miss:0,mh:0,wk:0,mL:[],heal:0,el:null,out:false,gen:0};
function ofDown(u){return net.fault==='offline'||netShut(netGroup(netWhat(u)))}
function ofClass(u){if(u.charAt(0)==='/'){if(u.indexOf('/api/v1/ne/glyph/tile?')===0)return 'tile';if(u.indexOf('/api/v1/ne/glyph/cell?')===0||u.indexOf('/api/v1/ne/glyph/kg?')===0)return 'doc';return ''}
 if(u.indexOf(ORTHO)===0){var z=parseInt(u.slice(ORTHO.length),10);return z<=OF_PZ?'photo':''}if(u.indexOf(APEX+'?bbox=')===0)return 'apex';if(u.indexOf(SRTM+'/flags?bbox=')===0)return 'flags';if(u.indexOf(REL)===0&&u.indexOf('.png')>0)return 'relief';if(u.indexOf(SRTM+'/trees/taxa/dict')===0||u.indexOf(SRTM+'/trees/taxa/top')===0)return 'dict';return ''}
function ofHard(c){return c==='tile'||c==='photo'||c==='apex'||c==='relief'}
/* fetch asks here first. A hard entry answers at once; anything else held answers when the network is down; forced re-asks pass */
function ofTake(u,o){if(!ofl.m.size||(o&&(o.cache||o.method&&o.method!=='GET'))||u.indexOf('&late=1')>0)return null;var e=ofl.m.get(u),down=ofDown(u);if(e&&(e.hard||down)){ofl.hit++;return ofAns(e,o)}
 if(!e&&down){var a=ofl.alt[ofCanon(u)];if(a&&(e=ofl.m.get(a))){ofl.av++;return ofAns(e,o)}ofl.miss++;if(ofHard(ofClass(u)))ofl.mh++;if(ofl.mL.push(u)>12)ofl.mL.shift()}return null}
/* … and once more after a request failed (a soft entry, another density of the picture) */
function ofBack(u,o){if(!ofl.m.size||(o&&o.method&&o.method!=='GET'))return null;var k=u.replace('&late=1',''),e=ofl.m.get(k)||ofl.m.get(ofl.alt[ofCanon(k)]||'');if(!e)return null;ofl.av++;return ofAns(e,o)}
function ofAns(e,o){e.t=Date.now();var sg=o&&o.signal;if(sg&&sg.aborted)return Promise.reject(netAbortErr());return Promise.resolve(new Response(e.s===204?null:e.b,{status:e.s,headers:e.h}))}
function ofHdr(r){var h={},a=['content-type','x-ne-tile'];for(var i=0;i<a.length;i++){var v=r.headers.get(a[i]);if(v)h[a[i]]=v}return h}
function ofPend(r){var m=/(?:^|;)pend=(\d+)/.exec(r.headers.get('X-NE-Tile')||''),l=/(?:^|;)late=(\d+)/.exec(r.headers.get('X-NE-Tile')||'');return(m?+m[1]:0)+(l?+l[1]:0)}
function ofOkSt(c,s){return s===200||s===204||(c==='photo'&&s===404)}
/* keep one answer. r is consumed here (pass a clone). → Promise<'ok'|'part'|''> — part = held as a stand-in only (a tree sheet still waiting for a peer block, an apex tile with a KG pending) */
function ofStore(k,c,r,p,g,gen){var s=r.status,h=ofHdr(r),soft=c==='tile'&&ofPend(r)>0,body=c==='apex'?r.text().then(function(t){var bad=/"ready"\s*:\s*false/.test(t.slice(0,4000))||/"ready"\s*:\s*false/.test(t.slice(-4000));if(bad&&!/"lon"\s*:\s*\[\s*-?\d/.test(t.slice(0,4000)))return null;soft=bad;return new Blob([t],{type:'application/json'})}):s===204?Promise.resolve(new Blob([])):r.blob();
 return body.then(function(b){if(!b||gen!==ofl.gen)return '';var old=ofl.m.get(k);if(old){ofl.bytes-=old.n;p=p||old.p;g=g||old.g}var e={s:s,h:h,b:b,n:b.size+200,c:c,hard:ofHard(c)&&!soft,p:!!p,t:Date.now(),g:g||null};ofl.m.set(k,e);ofl.bytes+=e.n;if(!old)ofl.air+=(c==='apex'||c==='flags'||c==='dict'||c==='doc')?b.size/7:b.size;if(c==='tile'||c==='relief')ofl.alt[ofCanon(k)]=k;if(ofl.bytes>ofl.cap)ofTrim();return soft?'part':'ok'})}
/* what the page fetched by itself while the pack is on is kept as well (r is the caller's: clone) */
function ofNote(u,o,r){if(!ofl.on||(o&&o.method&&o.method!=='GET'))return;var c=ofClass(u);if(!c||!ofOkSt(c,r.status))return;var late=u.indexOf('&late=1')>0,k=late?u.replace('&late=1',''):u,forced=late||!!(o&&o.cache),e=ofl.m.get(k);if(e&&!forced&&e.hard)return;if(c==='tile'&&!e&&!forced&&ofl.alt[ofCanon(k)])return;if(!e&&ofl.bytes>ofl.cap*.92)return;try{ofStore(k,c,r.clone(),false,null,ofl.gen).catch(function(){})}catch(x){}}
function ofTrim(){if(!ofl.box)return;var L=[];ofl.m.forEach(function(e,k){L.push({k:k,n:e.n,p:e.p,t:e.t,g:e.g})});var ks=ofTrimPick(L,ofl.bytes-ofl.cap*.9,ofl.box);ks.forEach(function(k){var e=ofl.m.get(k);if(!e)return;ofl.bytes-=e.n;ofl.m.delete(k);if(e.c==='tile'||e.c==='relief'){var cn=ofCanon(k);if(ofl.alt[cn]===k)delete ofl.alt[cn]}});if(ks.length)dbgLog('offline: trimmed '+ks.length+' entries')}
/* the widest view of the near levels (z = HI_LOD0) centred on the box, as tall as this screen can be (full screen on a phone: twice its width), joined with b2 */
function ofReach(b,b2){var cx=px((b[0]+b[2])/2),cy=py((b[1]+b[3])/2),hw=W/HI_LOD0/2,hh=hw*Math.min(2,Math.max(AR,window.innerHeight/Math.max(1,window.innerWidth))),a=lonlat(cx-hw,cy+hh),c=lonlat(cx+hw,cy-hh);return[Math.min(b2[0],a[0]),Math.min(b2[1],a[1]),Math.max(b2[2],c[0]),Math.max(b2[3],c[1])]}
/* STAND-IN. No signal, and the view reaches past what is held at the level in use (zoomed out, or at the edge of the area): the next coarser level the pack does hold is laid beneath — the page's own under-LOD rule (hiCull) keeps it on screen for as long as a near picture is missing. Only held pictures are asked, so nothing fails and nothing counts as a miss. Called by the tile pass (hiView) after its own tiles */
function ofHeld(u){var a;return ofl.m.has(u)||!!((a=ofl.alt[ofCanon(u)])&&ofl.m.has(a))}
function ofHas(t,v){return ofHeld(OF_T+'lod='+t.lod+'&i='+t.i+'&j='+t.j+(v?'&v='+v:''))}
/* … and what is NOT held is not asked while the signal is away: a request that can only fail is a shimmering placeholder, a retry timer and a line in the log, three times over, for every picture beyond the area. The tile pass asks here first (hiTile: by the tile's base picture; hiApex, otTile, relTile: by their own address). When the signal is back the pass runs again (ofWake) */
function ofSkip(t){if(!ofl.on||!ofl.m.size||!ofDown(OF_T)||ofHas(t,''))return false;ofWake();return true}
function ofSkipU(u){if(!ofl.on||!ofl.m.size||!ofDown(u)||ofHeld(u))return false;ofWake();return true}
function ofWake(){if(ofl.wk)return;ofl.wk=setTimeout(function w(){ofl.wk=0;if(!ofl.on||!hi.on)return;if(ofDown(OF_T)){ofl.wk=setTimeout(w,3000);return}hiView(true)},3000)}
/* the photo's sheet beneath (otView's ot.uz) while the signal is away: the deepest coarser level the pack holds for the whole view — the sharp squares end with the area, the ground does not. -2 = not ours to say */
function ofUz(z){if(!ofl.on||!ofl.m.size||!ofDown(ORTHO))return -2;var held=function(u){var w=mtWant(u,24);return w.length>0&&w.every(function(t){return ofl.m.has(ORTHO+t.z+'/'+t.y+'/'+t.x+'.jpeg')})};if(held(z))return -2;for(var u=Math.min(z-1,OF_PZ-3);u>=12;u--)if(held(u))return u;return z>12?12:-1}
/* how whole the view is: of 12 × 12 points of the view, those no shown picture covers — the declared picture (any level), the photo and the relief when on. All 0 = no hole (soak step pack) */
function ofGaps(){if(!hi.on||!proj)return null;var N=12,P=[],i,j,k;for(i=0;i<N;i++)for(j=0;j<N;j++)P.push([vb.x+vb.w*(i+.5)/N,vb.y+vb.h*(j+.5)/N]);
 var cnt=function(R){var n=0;P.forEach(function(p){if(!R.some(function(r){return p[0]>=r[0]&&p[0]<=r[0]+r[2]&&p[1]>=r[1]&&p[1]<=r[1]+r[3]}))n++});return n},shown=function(im){return !!im&&!!im.parentNode&&im.style.display!=='none'&&im.parentNode.style.display!=='none'},A=[],B=[],C=[];
 for(k in hi.tiles){var e=hi.tiles[k];if(e.v===''&&e.ok&&(shown(e.img)||!e.img&&e.on))A.push([e.t.x,e.t.y,e.t.w,e.t.h])}
 if(ot.on)for(k in ot.tiles){var o=ot.tiles[k];if(o.ok&&(o.empty||shown(o.img)))B.push([o.t.X,o.t.Y,o.t.w,o.t.h])}
 if(rl.on)for(k in rl.tiles){var r=rl.tiles[k];if(r.ok&&(r.empty||shown(r.img)))C.push([r.t.X,r.t.Y,r.t.w,r.t.h])}
 return{pic:cnt(A),photo:ot.on?cnt(B):0,relief:rl.on&&relW()>=0.02?cnt(C):0}}
function ofUnder(lod,want){if(!ofl.on||!ofl.m.size||lod===2||!ofDown(OF_T))return 0;var miss=function(w){return w.some(function(t){return !ofHas(t,'')})};if(!miss(want))return 0;
 var n=0,put=function(w){w.forEach(function(t){if(ofHas(t,'')){hiTile(t,'');n++}if(view&&ofHas(t,view))hiTile(t,view)})};if(lod===1){var w0=hiWant(0);put(w0);if(!miss(w0))return n}put(hiWant(2));return n}
/* the list for a box: what a walker needs first comes first — crowns and pictures of the walking level, the photo coarse → fine, then the levels one zooms out to */
function ofPlan(b){var Q=[],X=[],add=function(u,c,g){var e=ofl.m.get(u);if(e){e.p=true;if(e.hard||!ofHard(c))return}Q.push({u:u,c:c,g:g,n:0})},T='/api/v1/ne/glyph/tile?lod=',
  b2=ofBox((b[0]+b[2])/2,(b[1]+b[3])/2,ofl.rx*2,ofl.ry*2)/* zoomed out until the box fits a phone's width, a tall screen shows as much again above and below: the pictures and the coarse photo reach that far, the crowns do not */,bz=ofReach(b,b2)/* … and out to the last zoom of the near levels (HI_LOD0) the far sheet, the coarsest photo and relief lie under the whole screen: where a near picture ends there, ofUnder lays the far one beneath — no hole at any zoom a walker uses */,lod=function(l){var d=LOD[l][0];ofGrid(l===0?b2:l===2?bz:b,d).forEach(function(ij){var i=ij[0],j=ij[1],g=[(i+.5)*d,(j+.5)*d],q='&i='+i+'&j='+j,inb=l!==0||(i+1)*d>b[0]&&i*d<b[2]&&(j+1)*d>b[1]&&j*d<b[3];if(l!==2&&hi.tree&&inb){var bb=ofBB(i,j,d);add(APEX+'?bbox='+bb+APEX_Q,'apex',g);add(SRTM+'/flags?bbox='+bb+'&layer=trees&notes=0&limit=500','flags',g)}add(T+l+q,'tile',g);if(view)add(T+l+q+'&v='+view,'tile',g);if(rd.on&&l!==2)add(T+l+q+'&v=rd','tile',g);/* the layers that are off now come last (X): out there one more tap must not be a hole */if(view!=='obs')X.push([T+l+q+'&v=obs',g]);X.push([T+l+q+'&v=chg',g]);if(!rd.on&&l!==2)X.push([T+l+q+'&v=rd',g]);if(l===2&&hi.tree)add(T+l+q+'&v=tree&x='+treeX(),'tile',g)})},
  photo=function(z){ofMerc(z<=OF_PZ-4?bz:z<=OF_PZ-3?b2:b,z).forEach(function(xy){add(ORTHO+z+'/'+xy[1]+'/'+xy[0]+'.jpeg','photo',[mtLon(xy[0]+.5,z),mtLat(xy[1]+.5,z)])})},z;
 lod(1);if(ot.on||(typeof sgLinked==='function'&&sgLinked()&&!sg.noPh)){for(z=OF_PZ-2;z>=12;z--)photo(z);photo(OF_PZ-1);photo(OF_PZ)}
 if(hi.tree){add(SRTM+'/trees/taxa/dict','dict',null);add(SRTM+'/trees/taxa/top?limit=24','dict',null)}lod(0);lod(2);
 var rv=rl.ver||REL_V0,rel=function(){for(z=13;z<=17;z++)ofMerc(z<=14?bz:z<=16?b2:b,z).forEach(function(xy){add(REL+z+'/'+xy[0]+'/'+xy[1]+'.png?v='+rv,'relief',[mtLon(xy[0]+.5,z),mtLat(xy[1]+.5,z)])})};if(rl.on)rel();X.forEach(function(x){add(x[0],'tile',x[1])});if(!rl.on)rel();return Q}
function ofHere(){if(typeof lcMine==='function'&&lcMine()&&lc.d)return lonlat(lc.d[0],lc.d[1]);return lonlat(vb.x+vb.w/2,vb.y+vb.h/2)}
function ofKm(){return ofKmT(2*ofl.rx,2*ofl.ry)+'\u202fkm'}function ofWho(){return ofl.cus?'':typeof lcMine==='function'&&lcMine()?' around you':' around here'}
function ofMB(v){v/=1048576;return(v<10?v.toFixed(1):Math.round(v))+'\u202fMB'}
/* on: plan the box and start asking; again while on = top up (the walk moved on, a layer came on, the area was resized). o = {rx,ry,c:[lon,lat]} from the chooser or a link; without it the device's default around the reader */
function ofStart(src,o){if(!proj||(!o&&!hi.on)){showHint(coarse?'offline area \u00b7 pinch in to full resolution first':'offline area \u00b7 zoom in to full resolution first',2600);return false}
 var S=ofSize(DEVMEM,coarse,OF_SAVE),c=o&&o.c||ofHere(),first=!ofl.on,rx=o&&o.rx||S.r,ry=o&&o.ry||rx;rx=Math.max(50,Math.min(S.max,rx));ry=Math.max(50,Math.min(S.max,ry));
 var same=!first&&ofl.box&&Math.abs(rx-ofl.rx)<5&&Math.abs(ry-ofl.ry)<5&&ofIn(ofl.box,c[0],c[1],.02);ofl.rx=rx;ofl.ry=ry;ofl.cus=!!(o&&(o.c||o.cus));ofl.cap=S.mb*1048576;ofl.box=ofBox(c[0],c[1],rx,ry);ofl.on=true;ofl.lk=true;ofl.out=false;ofl.pt=Date.now();
 var Q=ofPlan(ofl.box);ofl.q=Q;ofl.n=0;ofl.bad=0;ofl.tot=Q.length+ofl.fl;ofl.st=Q.length||ofl.fl?'load':'ready';dbgLog('offline: plan '+Q.length+' requests, '+Math.round(2*rx)+'\u00d7'+Math.round(2*ry)+' m ('+src+')');ofOutline();ofUI();ofTrim();setHash();ofDone.q=0;
 if(!same){ofAcct(2*rx,2*ry);showHint((first?'keeping ':'offline area now ')+ofKm()+ofWho()+(first?' for offline':'')+' \u00b7 about '+Math.round(ofEst(2*rx,2*ry))+'\u202fMB \u00b7 carry on, the map stays live',5200)}ofPump();return true}
/* the take is announced once per area (ne_glyph_offline.go handleNEGlyphOffline): width and height only, never where. It counts on the reader's key like an export; a refusal (429) releases the area, a dead line does not */
function ofAcct(w,h){var hd={},k=typeof xKey==='function'?xKey():'',gen=ofl.gen;if(k&&/^[\x21-\x7e]{8,128}$/.test(k))hd['X-Export-Key']=k;netGo('/api/v1/ne/glyph/offline?w='+Math.round(w)+'&h='+Math.round(h),{headers:hd,cache:'no-store',credentials:'omit'}).then(function(r){if(r.status!==429||gen!==ofl.gen||!ofl.on)return;ofStop(true);showHint('offline areas are used up for today on this connection \u00b7 a key in the \u25be menu lifts that',6000)}).catch(function(){})}
function ofStop(quiet){if(!ofl.on&&!ofl.lk)return;ofl.gen++;ofl.on=false;ofl.lk=false;ofl.st='';ofl.q=[];ofl.fl=0;ofl.m.clear();ofl.alt={};ofl.bytes=0;ofl.air=0;ofl.box=null;ofl.cus=false;clearTimeout(ofl.T);clearTimeout(ofl.hT);clearTimeout(ofl.wk);ofl.wk=0;ofOutline();ofUI();setHash();dbgLog('offline: released');if(!quiet)showHint('offline area released',1800)}
/* polite: one request while the page's own tiles are loading or fingers are on the map, OF_PAR otherwise; an origin that is shut waits */
function ofBusy(){return hi.left>0||!!pinch||!!drag}
function ofPump(){clearTimeout(ofl.T);if(!ofl.on)return;var now=Date.now();if(now<ofl.wait){ofl.T=setTimeout(ofPump,ofl.wait-now+30);return}var max=ofBusy()?1:OF_PAR,held=[],gen=ofl.gen;
 while(ofl.fl<max&&ofl.q.length){var it=ofl.q.shift();if(it.at&&it.at>now){held.push(it);continue}if(ofDown(it.u)){held.push(it);continue}ofGo(it,gen)}
 if(held.length){ofl.q=held.concat(ofl.q);ofl.T=setTimeout(ofPump,1500)}else if(ofl.q.length&&max===1)ofl.T=setTimeout(ofPump,500);
 if(!ofl.q.length&&!ofl.fl)ofDone()}
function ofAgain(it,ms,max){it.n++;if(it.n>(max||3)){ofl.bad++;return}it.at=Date.now()+ms;ofl.q.push(it)}
function ofGo(it,gen){ofl.fl++;var u=it.late?it.u+'&late=1':it.u;netGo(u,{credentials:'omit'}).then(function(r){if(gen!==ofl.gen)return;
  if(r.status===429||r.status===503){var ra=Math.min(30,+r.headers.get('Retry-After')||2);ofl.wait=Math.max(ofl.wait,Date.now()+ra*1000);ofAgain(it,ra*1000,5);return}
  if(!ofOkSt(it.c,r.status)){if(r.status>=500)ofAgain(it,3000);else ofl.bad++;return}
  return ofStore(it.u,it.c,r,true,it.g,gen).then(function(k){if(gen!==ofl.gen)return;if(k==='ok'){ofl.n++;return}/* a stand-in is held; the finished one is asked for a few more times (the tree sheet's late=1 waits for the peer block) */if(it.n<6){it.late=it.c==='tile';it.n++;it.at=Date.now()+(it.c==='tile'?1200:5000);ofl.q.push(it)}else if(k)ofl.n++;else ofl.bad++})})
 .catch(function(x){if(gen===ofl.gen)ofAgain(it,2500*(it.n+1))}).then(function(){if(gen!==ofl.gen)return;ofl.fl=Math.max(0,ofl.fl-1);ofUI();ofPump()})}
function ofDone(){if(!ofl.on||ofl.st!=='load')return;ofl.st=ofl.bad?'part':'ready';dbgLog('offline: '+ofl.st+' '+ofl.n+'/'+ofl.tot+' '+ofMB(ofl.bytes));ofUI();fig.classList.add('of-fl');setTimeout(function(){fig.classList.remove('of-fl')},1600);
 if(ofl.bad){/* what did not come is asked again later (a re-plan skips what is held) */ofl.heal=Math.min(6,ofl.heal+1);clearTimeout(ofl.hT);ofl.hT=setTimeout(function(){if(ofl.on&&ofl.st==='part')ofTop()},Math.min(120000,10000*Math.pow(2,ofl.heal-1)))}else ofl.heal=0;
 if(!ofDone.q||ofl.bad){ofDone.q=1;showHint(ofl.bad?'offline area \u00b7 '+Math.round(100*ofl.n/Math.max(1,ofl.tot))+'\u202f% kept, the rest follows when the signal allows':'offline area ready \u00b7 '+ofKm()+ofWho()+' \u00b7 kept until this tab closes or reloads',5200)}}
/* top up in place: same box unless the walker left its middle */
function ofTop(){if(!ofl.on||!hi.on||!proj||ofl.pk)return;var c=ofHere(),move=!ofIn(ofl.box,c[0],c[1],.6);if(move){ofl.box=ofBox(c[0],c[1],ofl.rx,ofl.ry);ofl.cus=false}var Q=ofPlan(ofl.box);ofl.pt=Date.now();if(move)ofOutline();if(!Q.length){if(ofl.st==='part'&&!ofl.q.length&&!ofl.fl){ofl.st='ready';ofUI()}return}var have={};ofl.q.forEach(function(i){have[i.u]=1});Q=Q.filter(function(i){return !have[i.u]});ofl.q=ofl.q.concat(Q);ofl.bad=0;ofl.tot=ofl.n+ofl.q.length+ofl.fl;ofl.st='load';dbgLog('offline: top-up '+Q.length+(move?' (box moved)':''));ofTrim();ofUI();ofPump()}
/* every 4 s while on: the box follows a walker while there is a signal; leaving it without one is said once */
setInterval(function(){if(!ofl.on||!ofl.box||document.hidden||!proj)return;var c=ofHere(),mine=typeof lcMine==='function'&&lcMine(),down=navigator.onLine===false||net.fault==='offline';if(!ofIn(ofl.box,c[0],c[1],1)){if(down&&mine&&!ofl.out){ofl.out=true;showHint('you are leaving the offline area \u00b7 the dashed line is its edge',4200)}}else ofl.out=false;
 if(!down&&mine&&hi.on&&Date.now()-ofl.pt>20000&&!ofIn(ofl.box,c[0],c[1],.6))ofTop()},4000);
window.addEventListener('online',function(){if(ofl.on&&(ofl.q.length||ofl.st==='part'))setTimeout(function(){if(ofl.st==='part')ofTop();else ofPump()},600)});
window.addEventListener('beforeunload',function(e){if(ofl.on&&ofl.m.size>20&&!/[?&]nounload\b/.test(location.search)&&!navigator.webdriver){e.preventDefault();e.returnValue='';return ''}});
/* the dashed edge of the box, one static rect in the svg */
function ofOutline(){var b=ofl.box;if(!b||!ofl.on){if(ofl.el&&ofl.el.parentNode)ofl.el.parentNode.removeChild(ofl.el);ofl.el=null;return}if(!ofl.el){ofl.el=document.createElementNS('http://www.w3.org/2000/svg','rect');ofl.el.setAttribute('class','ofb');svg.appendChild(ofl.el)}var x0=px(b[0]),x1=px(b[2]),y0=py(b[3]),y1=py(b[1]),e=ofl.el;e.setAttribute('x',x0);e.setAttribute('y',y0);e.setAttribute('width',x1-x0);e.setAttribute('height',y1-y0);e.setAttribute('rx',(x1-x0)*.04)}
function ofPct(){return ofl.tot?Math.min(100,Math.round(100*(ofl.n+ofl.bad)/ofl.tot)):100}
function ofUI(){var ld=ofl.on&&ofl.st==='load',p=ofPct();if(p!==ofUI.p||ld!==ofUI.ld){ofUI.p=p;ofUI.ld=ld;fig.style.setProperty('--ofp',(ld?p:0)+'%')}fig.classList.toggle('of-ld',ld);fig.classList.toggle('of-on',ofl.on&&!ld);fig.classList.toggle('of-pt',ofl.on&&ofl.st==='part');var k=tools.querySelector('.gt-kx');if(k)k.title=ofl.on?'export \u00b7 offline area: '+ofLine():'export \u00b7 table, JSON, Sheets, QGIS \u00b7 keep this area for offline';
 if(typeof tXM!=='undefined'&&tXM&&!tXM.hidden){var row=tXM.querySelector('.fm.o');if(row){var now=Date.now();if(!ld||now-(ofUI.t||0)>400){ofUI.t=now;row.outerHTML=ofRow()}}}}
function ofLine(){return !ofl.on?'':ofKm()+ofWho()+' \u00b7 '+(ofl.st==='load'?ofPct()+'\u202f% \u00b7 '+ofMB(ofl.bytes)+(ofl.q.length&&!ofl.fl?' \u00b7 waiting for a signal':''):ofMB(ofl.bytes)+' of '+Math.round(ofl.cap/1048576)+'\u202fMB'+(ofl.st==='part'?' \u00b7 not complete yet':'')+' \u00b7 this tab only')}
/* the export menu's row (xMenu) */
function ofRow(){var S=ofSize(DEVMEM,coarse,OF_SAVE);
 return '<div class="fm o"><span class="lb">offline</span>'+(ofl.on?'<button type="button" data-a="ofp" title="move or resize the kept area">resize</button><button type="button" data-a="ofl" aria-pressed="true" title="'+(ofl.st==='load'?'stop and drop what was fetched':'drop the kept area from this tab')+'">'+(ofl.st==='load'?'stop':'release')+'</button><span class="off">'+ofLine()+'</span>':'<button type="button" data-a="ofp"'+(proj?'':' disabled')+' title="keep the map, photo and trees of an area in this tab for a walk without signal \u2014 nothing is installed or stored on the device">choose area\u2026</button><span class="off">map, photo and trees for a walk without signal \u00b7 up to '+ofKmT(2*S.max,2*S.max)+'\u202fkm, '+S.mb+'\u202fMB \u00b7 this tab only</span>')+'</div>'}
function ofToggle(){if(ofl.on)ofStop();else ofPick()}
/* ;offline in a link: with the finder it starts at the reader's pin (the one tap of ;sight), else once the view is in; never by itself under data saver */
function ofLink(wh){if(ofl.on||ofl.lk)return;var lo=wh&&wh.length?{rx:wh[0]/2,ry:wh[1]/2,cus:false}:null;ofl.lk=true;if(OF_SAVE){ofl.lk=false;setTimeout(function(){showHint('data saver is on \u00b7 keep this area for offline from the \u25be menu next to the link',5200)},1400);return}var n=0,t=setInterval(function(){n++;if(ofl.on||!ofl.lk||n>900){clearInterval(t);return}/* the finder's link on a phone: wait for the reader's pin */if(typeof sg==='object'&&sg&&(sg.auto||sg.lk)&&SG_MQ&&SG_MQ.matches&&!(typeof lcMine==='function'&&lcMine()&&lc.d))return;if(!proj||!hi.on||hi.left>0||hi.vP||animating||applying)return;clearInterval(t);ofStart('link',lo)},1000)}
function ofState(){var cls={};ofl.m.forEach(function(e){cls[e.c]=(cls[e.c]||0)+1});return{on:ofl.on,st:ofl.st,wish:ofl.lk,w:Math.round(2*ofl.rx),h:Math.round(2*ofl.ry),custom:ofl.cus,pick:ofl.pk?{box:ofl.pk.box,capped:ofl.pk.cap,text:ofl.pk.txt}:null,box:ofl.box,n:ofl.n,total:ofl.tot,bad:ofl.bad,left:ofl.q.length,inflight:ofl.fl,held:ofl.m.size,by:cls,bytes:ofl.bytes,air:Math.round(ofl.air),cap:ofl.cap,hit:ofl.hit,alt:ofl.av,miss:ofl.miss,missHard:ofl.mh,missed:ofl.mL.slice(),gaps:ofGaps(),pct:ofPct(),line:ofLine()}}
/* ── the chooser: the map moves under a frame, a milky veil lies over what stays out (the gesture every map app taught). The frame is the free part of the map; zoomed out past the device's largest area it shrinks instead. Nothing is fetched until "keep". ── */
function ofPick(){if(ofl.pk)return;if(!proj){showHint('offline area \u00b7 the map is still loading',2000);return}var S=ofSize(DEVMEM,coarse,OF_SAVE),el=document.createElement('div');el.className='glyph-ofp';
 el.innerHTML='<i class="f"></i><div class="b" role="group" aria-label="offline area"><span class="t" aria-live="polite"></span><button type="button" data-a="x" title="back, nothing changes (Esc)">cancel</button><button type="button" data-a="ok" class="ok">keep</button><i class="m"><i></i></i></div>';main.appendChild(el);
 var pk=ofl.pk={el:el,f:el.firstChild,b:el.querySelector('.b'),t:el.querySelector('.t'),m:el.querySelector('.m i'),S:S,v0:{x:vb.x,y:vb.y,w:vb.w},box:null,key:'',tk:'',cap:false,txt:'',raf:0,iv:0,mv:false,off:null,hi:hi.on,fs:false};
 el.addEventListener('pointerdown',function(e){if(pk.b.contains(e.target))e.stopPropagation()});var mv=function(){pk.mv=true};main.addEventListener('pointerdown',mv,true);main.addEventListener('wheel',mv,{capture:true,passive:true});pk.off=function(){main.removeEventListener('pointerdown',mv,true);main.removeEventListener('wheel',mv,true)};el.addEventListener('click',function(e){var b=e.target.closest&&e.target.closest('button');if(!b)return;e.stopPropagation();ofPickEnd(b.getAttribute('data-a')==='ok')});
 fig.classList.add('of-pk');hint.classList.remove('on');var c=ofHere(),b0=ofl.on&&ofl.box?ofl.box:ofBox(c[0],c[1],S.r,S.r);/* the whole screen for it: a frame needs room (css full screen: no gesture needed, nothing the keyboard or the browser can end) */if(!fsOn&&typeof fsToggle==='function'){pk.fs=true;try{fsToggle(true)}catch(e){pk.fs=false}}
 if(pk.fs){void main.offsetWidth;if(typeof fsFit==='function')fsFit()}ofPickFit(b0);if(pk.fs)setTimeout(function(){if(ofl.pk===pk&&!pk.mv)ofPickFit(b0)},160);/* once more when the full-screen layout has settled, unless the reader already moved the map */
 pk.raf=requestAnimationFrame(ofPickLoop);pk.iv=setInterval(ofPickTick,200);dbgLog('offline: choose');if(!coarse)try{el.querySelector('.ok').focus({preventScroll:true})}catch(e){}}
/* the free part of the map for the frame, in px of the map's box */
function ofPickFree(){var pk=ofl.pk,mr=main.getBoundingClientRect(),br=pk.b.getBoundingClientRect(),m=mr.width<420?12:20,bot=br.height?br.top-mr.top-m:mr.height-m;if(bot-m<48)bot=Math.min(mr.height,m+48);return{mw:mr.width,mh:mr.height,x:m,y:m,w:Math.max(48,mr.width-2*m),h:bot-m}}
/* bring a box under the frame: its area, in the frame's shape */
function ofPickFit(b){var F=ofPickFree(),bw=px(b[2])-px(b[0]),bh=py(b[1])-py(b[3]),d=ofDim(b),mu=d[0]/bw,M=2*ofl.pk.S.max*.985,u=Math.min(Math.sqrt(bw*bh/(F.w*F.h)),M/mu/Math.max(F.w,F.h)),w=u*F.mw,/* the same area under the frame's own shape, never past the device's largest */cx=(px(b[0])+px(b[2]))/2,cy=(py(b[1])+py(b[3]))/2;zoomTo(cx-(F.x+F.w/2)*u,cy-(F.y+F.h/2)*u,w,rm?0:420)}
/* per frame while the map moves; a slow timer stands in where frames are not delivered (a throttled tab) */
function ofPickLoop(){var pk=ofl.pk;if(!pk)return;pk.raf=requestAnimationFrame(ofPickLoop);ofPickTick()}
function ofPickTick(){var pk=ofl.pk;if(!pk)return;if(pk.fs&&!fsOn){/* full screen left under it (back button, Esc, a link): that is a cancel */pk.fs=false;ofPickEnd(false);return}if(!proj)return;var F=ofPickFree(),v=svg.style.transform&&live.t?live.t:vb,u=v.w/F.mw,cx=v.x+(F.x+F.w/2)*u,cy=v.y+(F.y+F.h/2)*u,a=lonlat(cx,cy),q=lonlat(cx+u,cy+u),mx=(q[0]-a[0])*111320*Math.cos(a[1]*Math.PI/180),my=(a[1]-q[1])*111320;if(!(mx>0&&my>0))return;
 var fr=ofFrame(F.w,F.h,mx,my,pk.S.max),fw=fr[0],fh=fr[1],fx=F.x+(F.w-fw)/2,fy=F.y+(F.h-fh)/2,key=[fx,fy,fw,fh].map(Math.round).join(',');if(key!==pk.key){pk.key=key;var st=pk.f.style;st.left=fx.toFixed(1)+'px';st.top=fy.toFixed(1)+'px';st.width=fw.toFixed(1)+'px';st.height=fh.toFixed(1)+'px'}
 var p0=lonlat(v.x+fx*u,v.y+(fy+fh)*u),p1=lonlat(v.x+(fx+fw)*u,v.y+fy*u);pk.box=[p0[0],p0[1],p1[0],p1[1]];pk.cap=fr[2];var wm=fw*mx,hm=fh*my,need=ofMem(wm,hm),room=pk.S.mb,tk=ofKmT(wm,hm)+'|'+Math.round(need)+'|'+fr[2];
 if(tk!==pk.tk){pk.tk=tk;pk.txt=ofKmT(wm,hm)+'\u202fkm \u00b7 needs about '+Math.max(1,Math.round(need))+' of '+room+'\u202fMB free in this tab'+(fr[2]?' \u00b7 the largest for this device':'');pk.t.innerHTML='<b>'+ofKmT(wm,hm)+'\u202fkm</b> \u00b7 needs about '+Math.max(1,Math.round(need))+' of '+room+'\u202fMB free in this tab'+(fr[2]?' <em>\u00b7 the largest for this device \u2014 zoom in for less</em>':'');pk.m.style.width=Math.min(100,100*need/room).toFixed(1)+'%';pk.el.classList.toggle('mx',fr[2])}}
/* keep = plan the framed box; either way the view goes back to where the reader was (the finder's follow takes over from there) */
function ofPickEnd(ok){var pk=ofl.pk;if(!pk)return;cancelAnimationFrame(pk.raf);clearInterval(pk.iv);if(pk.off)pk.off();if(ok)ofPickTick();if(ofl.pk!==pk)return;ofl.pk=null;if(pk.el.parentNode)pk.el.parentNode.removeChild(pk.el);fig.classList.remove('of-pk');var b=pk.box;if(pk.fs&&fsOn)try{fsLeave()}catch(e){}
 if(pk.hi&&!hi.on&&typeof hiOn==='function'){/* zoomed out of full resolution while choosing: back in at once, the walk goes on there */setVB(pk.v0.x,pk.v0.y,pk.v0.w);hiOn()}else zoomTo(pk.v0.x,pk.v0.y,pk.v0.w,rm?0:420);
 if(ok&&b){var d=ofDim(b);ofStart('choose',{rx:d[0]/2,ry:d[1]/2,c:[(b[0]+b[2])/2,(b[1]+b[3])/2]})}else dbgLog('offline: choose cancelled')}
document.addEventListener('keydown',function(e){if(!ofl.pk)return;if(e.key==='Escape'){e.preventDefault();e.stopPropagation();ofPickEnd(false)}else if(e.key==='Enter'&&!(e.target&&e.target.tagName==='BUTTON')){e.preventDefault();ofPickEnd(true)}},true);
`
