// ne_glyph_fview.go — ONE set of filter figures for the view, and the notice on an empty one.
//
// Why (2026-11-30, a phone at z=4000 with ;f=ht=40..55,sl>=26.6,as=s): the veil tiles' headers count whole
// tiles. Zoomed in, a LOD-1 tile is many screens wide — the row read "2.0 k of 5.5 k cells" over a map on
// which not one cell matched, and "0 of 5.5 k" where the view held 103. The reader saw an empty map and
// numbers about somewhere else.
//
//	figures  fzFig(): GET /api/v1/ne/filter?bbox=<the view>&f=&view=1&near=<centre> (api_ne_filter_view.go) —
//	         cells whose exact centre lies in the view, matching, trees, per-condition counts, the nearest
//	         match. fltSum() takes n / m / trees from it, so the row, the in-view note, the legend line,
//	         the legend head and neGlyph.filter() say the same numbers, and they are the view's. Views wider
//	         than FZ_SPAN (0.04°, ~3 km) keep the tile sums. The legend's head and land-use bar take the
//	         same answer's profile. Only with a filter on — without one the legend is the tiles' sums.
//	overlays the same ask names the overlays that are on (&ov=chg,dif,rd,sub|subc with the change window &t= and
//	         &raw=1; fzOvQ, part of the key) and the answer carries their sums of the view in the tile header's
//	         grammar (api_ne_filter_ov.go). fzOv(v) hands them to hiSum / subSum in place of the tiles' headers,
//	         so the legend's change / diff / roads / subsidy blocks count the view too. No request of its own.
//	cost     one ask per settled view (260 ms after the tile pass), aborted by the next, none while the
//	         tab is hidden, 24 answers kept in the page, max-age 300 in the browser; ~0.3 KB gzipped. The
//	         server builds nothing for it (the veil tiles of the same view queued the bins; a missing one
//	         answers partial and the page asks again, ≤ 20 × 1.5 s), counts the conditions over the view's
//	         cells only, looks for the nearest match only when the view has none, writes nothing. While an
//	         ask is out the last answer stands with the row's "…"; when it fails the tile sums stand.
//	notice   .glyph-fz on the map when the settled view holds no match: says so in the view's own count,
//	         lists each condition with the cells here that meet it alone (the one that meets none is
//	         marked), offers the way out — "nearest match · 530 m NW" pans there at the same zoom (an arrow
//	         points the way; ≈ when it comes from the 1-in-49 sample), "without <condition> · N" drops the
//	         condition that would leave matches here, "zoom out" when nothing is near. × puts it away for
//	         this expression. role=status, aria-live=polite; no animation under reduced motion; it never
//	         takes a pan (pointer events on the card only).
//
// Hooks: neGlyph.filterView() → {key, d, wait, shown, text}; soak step in the filter block. Pure
// helpers (fzDist, fzWind) under node: TestGlyphFilterView. Docs: docs/ne-filter.md §13.
package main

const neGlyphFViewCSS = `
/* the notice wears the card's clothes: the same glass, hairline and radius as .glyph-tip, its .sh heading (small caps, the figure at the right), its quiet rows, and the filter row's chips for the ways out — nothing here has a look of its own */
.glyph-fz{position:absolute;left:50%;top:max(52px,16%);z-index:4;box-sizing:border-box;width:max-content;min-width:min(17em,calc(100% - 24px));max-width:min(24em,calc(100% - 24px));margin:0;padding:.5em .75em .6em;font-size:var(--fz1);line-height:1.4;color:var(--fg);background:var(--bg);background:color-mix(in srgb,var(--bg) 62%,transparent);-webkit-backdrop-filter:blur(14px) saturate(1.3);backdrop-filter:blur(14px) saturate(1.3);border:1px solid color-mix(in srgb,var(--fg) 13%,transparent);border-radius:9px;box-shadow:inset 0 0 0 1px rgba(255,255,255,.35),0 1px 2px rgba(0,0,0,.04),0 12px 32px -10px rgba(0,0,0,.22);transform:translate(-50%,6px);opacity:0;visibility:hidden;pointer-events:none;transition:opacity .22s,transform .32s cubic-bezier(.2,.7,.3,1),visibility 0s .22s;font-variant-numeric:tabular-nums;cursor:default;-webkit-user-select:none;user-select:none;-webkit-tap-highlight-color:transparent;touch-action:manipulation}
.glyph-fz.on{opacity:1;visibility:visible;pointer-events:auto;transform:translate(-50%,0);transition:opacity .22s,transform .32s cubic-bezier(.2,.7,.3,1)}
@media(prefers-reduced-motion:reduce){.glyph-fz,.glyph-fz.on{transition:none;transform:translate(-50%,0)}}
@media(prefers-color-scheme:dark){.glyph-fz{box-shadow:inset 0 0 0 1px rgba(255,255,255,.06),0 1px 2px rgba(0,0,0,.3),0 12px 32px -10px rgba(0,0,0,.6)}}
.glyph-fz.cmp .fz-w{display:none}.glyph-fz.on.hid{opacity:0;visibility:hidden;pointer-events:none}
.glyph-fz .fz-h{display:flex;align-items:center;gap:.5em;font-size:var(--fz3);letter-spacing:.08em;text-transform:uppercase;color:var(--mut);white-space:nowrap}.glyph-fz .fz-h>svg{flex:none;width:1.2em;height:1.2em;fill:none;stroke:currentColor;stroke-width:1.9;stroke-linecap:round;stroke-linejoin:round}
.glyph-fz .fz-t{flex:1 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis;color:var(--fg)}.glyph-fz .fz-s{flex:none;letter-spacing:.04em;text-transform:none}
.glyph-fz .fz-x{appearance:none;-webkit-appearance:none;flex:none;width:1.9em;height:1.9em;margin:-.35em -.45em -.35em -.1em;padding:0;border:0;border-radius:50%;background:none;color:var(--mut);font:inherit;cursor:pointer;display:inline-flex;align-items:center;justify-content:center}.glyph-fz .fz-x svg{width:.85em;height:.85em;fill:none;stroke:currentColor;stroke-width:1.8;stroke-linecap:round}.glyph-fz .fz-x:hover{color:var(--fg);background:var(--code)}
.glyph-fz .fz-w{list-style:none;margin:.45em 0 0;padding:.4em 0 0;border-top:1px solid var(--rule);display:grid;grid-template-columns:minmax(0,1fr) auto;column-gap:1.2em;row-gap:.1em}
.glyph-fz .fz-w li{display:contents}.glyph-fz .fz-w .w{min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;color:var(--mut)}.glyph-fz .fz-w .c{text-align:right;color:var(--mut)}
.glyph-fz .fz-w li.z .w,.glyph-fz .fz-w li.z .c{color:var(--fg)}
.glyph-fz .fz-a{display:flex;flex-wrap:wrap;gap:.3em;margin:.5em 0 0;padding-top:.5em;border-top:1px solid var(--rule)}.glyph-fz.cmp .fz-a{border-top:0;padding-top:0}
.glyph-fz .fz-b{appearance:none;-webkit-appearance:none;display:inline-flex;align-items:center;gap:.4em;max-width:100%;min-width:0;box-sizing:border-box;margin:0;padding:.08em .6em;border:1px solid var(--rule);border-radius:999px;background:none;color:var(--fg);font:inherit;line-height:1.45;cursor:pointer;text-align:left;transition:border-color .15s,background .15s}
.glyph-fz .fz-b span{min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.glyph-fz .fz-b i{font-style:normal;color:var(--mut)}.glyph-fz .fz-b>i{flex:none;white-space:nowrap}
.glyph-fz .fz-b:hover{border-color:color-mix(in srgb,var(--fg) 35%,transparent)}.glyph-fz .fz-b:focus-visible,.glyph-fz .fz-x:focus-visible{outline:2px solid var(--acc);outline-offset:1px}
.glyph-fz .fz-b.p{border-color:color-mix(in srgb,var(--acc) 45%,transparent);background:color-mix(in srgb,var(--acc) 9%,transparent)}.glyph-fz .fz-b.p:hover{border-color:var(--acc)}
.glyph-fz .fz-b .kd{flex:none;display:inline-block;width:1.15em;height:1.15em;margin:-.2em 0;overflow:visible;fill:none;stroke:var(--acc);stroke-width:1.6;stroke-linecap:round}
@media(hover:none){.glyph-fz .fz-b{padding:.3em .7em}.glyph-fz .fz-x{width:2.3em;height:2.3em}}
`

// neGlyphFViewCoreJS — pure helpers (node: TestGlyphFilterView).
const neGlyphFViewCoreJS = `
/* metres → words: 7 m, 130 m (tens), 1.3 km, 12 km */
function fzDist(m){m=+m||0;if(m<95)return Math.max(1,Math.round(m))+'\u202fm';if(m<995)return Math.round(m/10)*10+'\u202fm';var k=m/1000;return(k<9.95?k.toFixed(1):String(Math.round(k)))+'\u202fkm'}
/* bearing (° clockwise from north) → one of eight winds */
function fzWind(d){return['N','NE','E','SE','S','SW','W','NW'][Math.round((((+d||0)%360)+360)%360/45)%8]}
/* the view box as the ask's key part: 5 decimals (≈ 1 m), '' when wider than the cell-exact endpoint takes */
function fzBoxKey(w,s,e,n){if(!(e>w&&n>s))return'';return[w,s,e,n].map(function(v){return(+v).toFixed(5)}).join(',')}
/* figures come from the endpoint up to FZ_SPAN degrees a side (a 0.1° box costs it 0.6 s; 0.04° ≈ 3 km, 0.1 s) */var FZ_SPAN=0.04;var FZ_OUT=12;function fzOut(c,x,y){var cx=c.x+c.w/2,cy=c.y+c.h/2,k=Math.max(Math.abs(x-cx)/(c.w/2),Math.abs(y-cy)/(c.h/2))*1.25;if(!(k<=FZ_OUT))return{x:x-c.w/2,y:y-c.h/2,w:c.w,go:true};k=Math.max(k,1.15);return{x:cx-c.w*k/2,y:cy-c.h*k/2,w:c.w*k,go:false}}
function fzWide(w,s,e,n){return e-w>FZ_SPAN+1e-9||n-s>FZ_SPAN+1e-9}
`

const neGlyphFViewJS = neGlyphFViewCoreJS + `
var fz={k:'',d:null,ld:'',c:{},o:[],t:0,a:null,bad:{},x:'',el:null,shown:false,st:0};
function fzBox(){var a=lonlat(vb.x,vb.y+vb.h),b=lonlat(vb.x+vb.w,vb.y);return[a[0],a[1],b[0],b[1]]}
/* with a filter on only: its veil tiles have the view's bins built anyway — the ask costs no build; without a filter the legend keeps the tiles' sums */function fzOn(){return hi.on&&!!proj&&typeof fltActive==='function'&&fltActive()&&!fltFar()}function fzF(){return typeof fltActive==='function'&&fltActive()?flt.f:''}
/* the view's cell count / profile for the legend, the note and the loading line — with or without a filter */
function fzN(n){var V=fzFig();return V&&V.d?V.d.cells||0:n}
function fzProf(s,obs){var V=fzFig(),p=V&&V.d&&V.d.profile;if(!p||!s)return s;var o={},k;for(k in s)o[k]=s[k];var a=obs?p.observed:p.declared,m={};for(var g=0;g<9;g++)if(a[g])m[GO[g]]=a[g]*255;o.m=m;o.n=p.cells;o.unk=obs?p.observed_unknown:p.declared_unknown;if(obs)o.obs=p.observed_cells;return o}
/* the key of the standing view: box | centre | expression */
function fzKey(){if(!fzOn())return'';var b=fzBox(),k=fzBoxKey(b[0],b[1],b[2],b[3]);if(!k)return'';return k+'|'+((b[0]+b[2])/2).toFixed(5)+','+((b[1]+b[3])/2).toFixed(5)+'|'+fzOvQ()+'|'+fzF()}
/* the overlay blocks ride in the same ask: the layers that are on (change with its window, diff raw or not, roads, subsidy at the near levels) — the legend's change / diff / roads / subsidy blocks then count the view, not whole tiles */
function fzOvQ(){var o=[];if(cg.on)o.push('chg');if(df.on)o.push('dif');if(rd.on)o.push('rd');if(subVis()&&hiLOD()!==2)o.push(subView());if(!o.length)return'';var w=cg.on?tlStr():'';return'&ov='+o.join(',')+(w?'&t='+encodeURIComponent(w):'')+(df.on&&df.raw?'&raw=1':'')}
/* the view's sums of one overlay in the tile header's grammar, parsed like a tile's X-NE-Tile; null = the tile sums stand. Memo per answer */
function fzOv(v){if(v==='subc')v='sub';if(v!=='chg'&&v!=='dif'&&v!=='rd'&&v!=='sub')return null;/* a selection stands: its own sums first (ivOv) */if(v!=='rd'&&typeof ivOv==='function'){var u=ivOv(v);if(u)return u}var V=fzFig(),d=V&&V.d,s=d&&d.ov&&d._q===fzOvQ()&&d.ov[v];if(!s)return null;var c=d._ov||(d._ov={});if(c[v])return c[v];var m=c[v]={};s.split(';').forEach(function(kv){var p=kv.indexOf('=');if(p>0)m[kv.slice(0,p)]=kv.slice(p+1)});return m}
/* the view's figures for fltSum: null = the tile sums stand (off, a wide view, a failed ask); else {d: the answer or the last one, wait: still out} */
function fzFig(){var k=fzKey();if(!k)return null;var b=fzBox();if(fzWide(b[0],b[1],b[2],b[3]))return null;if(fz.bad[k])return null;if(fz.k===k&&fz.d)return{d:fz.d,wait:false};var c=fz.c[k];if(c){fz.k=k;fz.d=c;return{d:c,wait:false}}return{d:fz.d&&fz.df===fzF()&&!fz.dw?fz.d:null,wait:true}}
function fzPut(k,d){if(!(k in fz.c))fz.o.push(k);fz.c[k]=d;while(fz.o.length>24)delete fz.c[fz.o.shift()]}
/* called on every view / filter change (fltView): ask once the view rests */
function fzSync(){clearTimeout(fz.t);var k=fzKey();fz.sk=k;if(!k){if(fz.a){fz.a.abort();fz.a=null}fz.ld='';fz.k='';fz.d=null;fzPaint();return}if(fz.c[k]){fz.k=k;fz.d=fz.c[k];fz.df=fzF();fz.dw=false;fzPaint();return}fzPaint();fz.t=setTimeout(function(){fzAsk(k)},260)}
function fzAsk(k){if(k!==fzKey()||fz.ld===k)return;if(document.hidden){/* nobody looks: the ask waits for the tab */fz.hid=1;return}var b=fzBox(),wide=fzWide(b[0],b[1],b[2],b[3]);/* a wide view: the tile sums stand; only an empty one asks (the sample's nearest match) */if(wide){if(!fltActive())return;var s=fltSum();if(s.pend||!s.bins||s.m){return}}
 if(fz.a)fz.a.abort();var a=fz.a=window.AbortController?new AbortController():null,p=k.split('|');fz.ld=k;
 fetch('/api/v1/ne/filter?bbox='+p[0]+'&near='+p[1]+'&view=1'+(wide?'':p[2])+'&f='+encodeURIComponent(fzF()),{credentials:'omit',signal:a?a.signal:undefined}).then(function(r){if(!r.ok)throw r.status;return r.json()}).then(function(d){if(fz.ld===k)fz.ld='';d._w=wide;d._q=p[2];if(d.partial_bins){/* a bin of the view is still building (the veil says 'indexing'): the tile sums stand, ask again */fz.bad[k]=1;fz.try=(fz.tk===k?fz.try:0)+1;fz.tk=k;setTimeout(function(){delete fz.bad[k];if(k===fzKey()&&fz.try<20&&!document.hidden)fzAsk(k)},1500);if(k===fzKey()){fltReadout();fzPaint()}return}fzPut(k,d);if(k!==fzKey())return;fz.k=k;fz.d=d;fz.df=fzF();fz.dw=wide;fzPaint();fltReadout();if(hi.on){hiLegend();if(typeof hiStatus==='function'&&!hi.left)hiStatus()}}).catch(function(e){if(fz.ld===k)fz.ld='';if(e&&e.name==='AbortError')return;dbgLog('filter view: '+e);fz.bad[k]=1;setTimeout(function(){delete fz.bad[k]},15000);if(k===fzKey()){fltReadout();fzPaint()}})}
var FZ_I='<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12.5 20.5 10 19v-5a2 2 0 0 0-.52-1.34L2.26 4.67A1 1 0 0 1 3 3h18a1 1 0 0 1 .74 1.67l-7.22 7.99A2 2 0 0 0 14 14v1"/><path d="m16.5 17.5 5 5"/><path d="m21.5 17.5-5 5"/></svg>',FZ_X='<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3.5 3.5l9 9M12.5 3.5l-9 9"/></svg>';
/* the bearing as the sight line's dial (ne_glyph_sight.go .kd): a clock face, the notch at 12 = north (the map is north-up), the hand on the nearest match */
function fzArrow(deg){return'<svg class="kd" viewBox="0 0 16 16" aria-hidden="true"><circle cx="8" cy="8" r="5.6"/><path class="n" d="M8 .3v1.4"/><path class="h" d="M8 8V2.6" transform="rotate('+Math.round(deg/10)*10+' 8 8)"/><circle class="c" cx="8" cy="8" r="1.1"/></svg>'}
function fzEl(){if(fz.el)return fz.el;var e=fz.el=document.createElement('div');e.className='glyph-fz';e.setAttribute('role','status');e.setAttribute('aria-live','polite');e.setAttribute('translate','no');main.appendChild(e);
 ['pointerdown','pointerup','touchstart','mousedown','dblclick','click'].forEach(function(t){e.addEventListener(t,function(ev){ev.stopPropagation()})});
 e.addEventListener('click',function(ev){var b=ev.target.closest?ev.target.closest('button'):null;if(!b)return;var act=b.getAttribute('data-a');if(act==='x'){fz.x=flt.f;fzPaint();return}if(act==='near'){var n=fz.d&&fz.d.nearest;if(!n)return;fzGo(n);return}if(act==='out'){var c=live.t||vb;zoomTo(c.x-c.w*1.5,c.y-c.h*1.5,c.w*4,rm?0:420);return}if(act==='drop'){var f=b.getAttribute('data-f');if(f)fltSet(f)}});return e}
/* pan to the nearest match at the same zoom (a far one from the sample: the ride is capped, the map jumps) */
/* the way out keeps the place: the view widens about its own centre until the nearest match is inside (a fifth of margin) — where you were stays in the middle, the match appears at the side the arrow named. Only a match more than FZ_OUT views away is travelled to instead (widening that far would shrink it to a speck). */
function fzGo(n){var c=live.t||vb,t=fzOut(c,px(n.lon),py(n.lat));dbgLog('filter view: nearest '+n.m+' m, '+(t.go?'go':'out x'+(t.w/c.w).toFixed(1)));zoomTo(t.x,t.y,t.w,rm||t.go?0:Math.min(900,380+160*Math.log(t.w/c.w)))}
/* the notice's HTML for an answer with no match in view */
function fzHTML(d){var n=d.cells||0,Y=d.why||[],wide=!!d.approx,h='<div class="fz-h">'+FZ_I+'<span class="fz-t">no match in view</span><span class="fz-s">'+(n?(wide?'\u2248\u202f':'')+bigN(n)+(n===1?' cell':' cells'):'no cells here')+'</span><button type="button" class="fz-x" data-a="x" aria-label="dismiss" title="dismiss">'+FZ_X+'</button></div>';
 if(n&&Y.length>1&&!wide){h+='<ul class="fz-w" aria-label="cells in view meeting each condition alone">';Y.forEach(function(w){h+='<li'+(w.alone?'':' class="z"')+'><span class="w" title="'+esc(w.t)+'">'+esc(w.words)+'</span><span class="c">'+(w.alone?bigN(w.alone):'none here')+'</span></li>'});h+='</ul>'}
 var a='',nr=d.nearest;if(nr){var c=live.t||vb,go=fzOut(c,px(nr.lon),py(nr.lat)).go;a+='<button type="button" class="fz-b p" data-a="near" title="'+(go?'move the map to the nearest matching cell':'widen the view until the nearest matching cell is in it')+'">'+fzArrow(nr.deg)+'<span>'+(go?'go to':'zoom out')+' <i>\u00b7 nearest '+(nr.approx?'\u2248\u202f':'')+fzDist(nr.m)+' '+fzWind(nr.deg)+'</i></span></button>'}
 if(!wide){var best=null;Y.forEach(function(w){if(w.without>0&&w.without_f&&(!best||w.without>best.without))best=w});if(best)a+='<button type="button" class="fz-b" data-a="drop" data-f="'+esc(best.without_f)+'" title="remove this condition from the filter"><span>without '+esc(best.words)+'</span><i>\u00b7 '+bigN(best.without)+' here</i></button>'}
 if(!nr)a+='<button type="button" class="fz-b'+(a?'':' p')+'" data-a="out"><span>zoom out</span></button>';
 return h+(a?'<div class="fz-a">'+a+'</div>':'')}
/* show / hide: only for the answer of the standing view, tiles settled, not put away for this expression */
function fzPaint(){var k=fzKey(),d=k&&fz.k===k?fz.d:null,on=!!(d&&fltActive()&&!fltFar()&&!d.match&&!d.partial_bins&&fz.x!==flt.f&&!(typeof ofl!=='undefined'&&ofl.pk));if(fz.x&&fz.x!==flt.f)fz.x='';
 if(!on){if(fz.el&&fz.shown){/* a pan in flight keeps the card until the next answer says otherwise; anything else puts it away */var keep=k&&fltActive()&&fz.x!==flt.f&&fz.df===flt.f&&fz.d&&!fz.d.match&&fz.k!==k&&!fz.st;if(!keep){fz.el.classList.remove('on');fz.shown=false}}return}
 var e=fzEl();hx(e).h=fzHTML(d);fzFit();if(!fz.shown){fz.shown=true;e.getBoundingClientRect();e.classList.add('on')}}
/* room: the card (a bottom sheet on a phone) may rise over the map — the notice first drops its condition rows, then steps aside; it never lies under or over the card */
function fzFit(){var e=fz.el;if(!e)return;e.classList.remove('cmp','hid');var m=main.getBoundingClientRect(),t=tip.getBoundingClientRect(),lim=m.bottom;if(t.height&&t.top<m.bottom&&t.bottom>m.top&&t.left<m.right&&t.right>m.left&&getComputedStyle(tip).visibility!=='hidden')lim=t.top;lim-=10;var r=e.getBoundingClientRect();if(r.bottom<=lim)return;e.classList.add('cmp');r=e.getBoundingClientRect();if(r.bottom>lim)e.classList.add('hid')}
document.addEventListener('visibilitychange',function(){if(!document.hidden&&fz.hid){fz.hid=0;fzSync()}});if(window.ResizeObserver)new ResizeObserver(function(){if(fz.shown)fzFit()}).observe(tip);addEventListener('resize',function(){if(fz.shown)fzFit()});
`
