package main

// ne_glyph_hm.go — the height mosaic on the page (docs/ne-height-mosaic.md): the trees layer's third colour scale beside
// the plain crowns and the heights (ne_glyph_th.go). Reached by holding the trees icon on past the heights, alt-click, the
// key m, a link (;trees=m) or a filter on mix · mos · sth. Orange = neighbours more alike than usual, blue-green = more
// mixed, stronger = taller than usual for the altitude. The sheet is the server's (tile v=tree&x=m|n); this file holds the
// state, the legend, the card rows, the far-out sheet's data and the scale's own units.

import (
	"fmt"
	"strings"
)

func neHMLutJS(dark int) string {
	var s []string
	for h := 0; h < neHMHues; h++ {
		s = append(s, "'"+neGlyphThHex(neHMHueRGB(h, dark))+"'")
	}
	return "[" + strings.Join(s, ",") + "]"
}

func neHMRingJS(dark int) string {
	var s []string
	for h := 0; h < neHMHues; h++ {
		s = append(s, "'"+neGlyphThHex(neHMRingRGB(h, dark))+"'")
	}
	return "[" + strings.Join(s, ",") + "]"
}

func neHMStops(dark int) string {
	var s []string
	for h := 0; h < neHMHues; h++ {
		s = append(s, neGlyphThHex(neHMHueRGB(h, dark)))
	}
	return strings.Join(s, ",")
}

var neGlyphHMCSS = `
figure.glyph{--hmg:` + neHMStops(0) + `}figure.glyph.th-dk{--hmg:` + neHMStops(1) + `}
/* mosaic on: the underline is its scale */.glyph-view .gv-tree.hm[aria-pressed=true]::after{border-bottom:0;height:3px;border-radius:2px;opacity:1;background:linear-gradient(90deg,var(--hmg))}
.hmx{display:inline-block;width:1.05em;height:1.05em;vertical-align:-.18em;margin-right:.35em}
.hmsw{display:inline-block;width:2.2em;height:.6em;border-radius:2px;margin-right:.4em;vertical-align:.02em;flex:none}
.hmc{cursor:pointer;-webkit-tap-highlight-color:transparent}.hmc:hover{color:var(--fg)}.hmc[aria-pressed=true]{color:var(--fg);text-decoration:underline;text-underline-offset:.2em}.hmc:focus-visible{outline:2px solid var(--acc);outline-offset:1px;border-radius:2px}
.hmq{appearance:none;-webkit-appearance:none;border:0;background:none;padding:0;margin:0;color:inherit;font:inherit;text-decoration:underline dotted;text-underline-offset:.2em;cursor:pointer;-webkit-tap-highlight-color:transparent}.hmq:hover{color:var(--fg)}
.glyph-ts.hm .u{display:none}
/* the headline of the marks: accent is one of the map's colours here */figure.glyph:has(svg.v-hm) g.hotl text.t{fill:var(--fg)}
`

var neGlyphHMJS = `
/* ── height mosaic (ne_glyph_hm.go) ── */
var HM_LUTS=[` + neHMLutJS(0) + `,` + neHMLutJS(1) + `],HM_RINGS=[` + neHMRingJS(0) + `,` + neHMRingJS(1) + `],HM_L=['much more alike','more alike','as usual','more mixed','much more mixed'],HM_AT=[31,39,30]/* the country's forest in the same three classes, res-10 table 2026-12, by share: the yardstick for the view's */,HM_T=['mix<=50','mix=50..76','mix=76..132','mix=132..200','mix>=200'],
 HM_P=[25,30,35,42,50,60,70,85,100,120,140,170,200,240,280,340,400]/* the scale's steps, a quarter octave each */,HM_RX=/(^|[,|])(mix|mos|sth)[<>=]/,hm={d:null,ld:false,err:0,u:{},un:0,inf:false,auto:0};
function hmOn(){return !!(th&&th.mo)}
/* either colour scale: opaque ink under the roads, over the ground veil */function thOp(){return thOn()||hmOn()}
function hmLut(){return HM_LUTS[thDk()?1:0]}
/* close up the mosaic is on the crowns themselves, as the heights are: each ring takes the step of the hexagon it stands in, the hexagons are gone and the land use shows between them. The steps come as a key picture (x=k: red = step + 1, 255 no comparison); [0] = no value or not here yet */function hmInk(){return[thDk()?'#55534e':'#c6c4bc'].concat(HM_RINGS[thDk()?1:0])}
function hmRead(e,b){var t=e.t,P=LOD[t.lod][1],B=BLEED_PIC[t.lod],op=function(im){var w=im.width,h=im.height,cv=document.createElement('canvas'),g=cv.getContext('2d',{willReadFrequently:true}),o=new Uint8Array(w*h),d,i;cv.width=w;cv.height=h;g.drawImage(im,0,0);d=g.getImageData(0,0,w,h).data;for(i=0;i<o.length;i++)o[i]=d[4*i+3]?d[4*i]:0;var x0=Math.round(t.x*P-B),y0=Math.round(t.y*P-B),x1=Math.round((t.x+t.w)*P+B),y1=Math.round((t.y+t.h)*P+B);e.hq={d:o,w:w,h:h,x:x0/P,y:y0/P,sx:w*P/(x1-x0),sy:h*P/(y1-y0)};if(im.close)im.close();hm.kn=(hm.kn||0)+1;if(hot.on)hotSync(true)/* the spikes on these crowns take their ink */};
 if(window.createImageBitmap)return createImageBitmap(b).then(op);return new Promise(function(ok,no){var u=URL.createObjectURL(b),im=new Image();im.onload=function(){op(im);URL.revokeObjectURL(u);ok()};im.onerror=function(){URL.revokeObjectURL(u);no(new Error('mosaic key'))};im.src=u})}
/* the crowns take over from the hexagons by their size on the screen, not by the zoom: HM_PX = css px across the whole frame (665 px at 300×, 1200 px at ~165×, 1728 px at ~115×); never later than LOD 1, never before the crowns are there at all (HI_LOD0) */var HM_PX=200000;function hmNear(){var z=W/vb.w;return z>=HI_LOD1||z>=HI_LOD0&&fltDP(0)*LOD[0][1]*W/(window.devicePixelRatio||1)>=HM_PX}
/* the key under an apex tile */function hmKeyOf(t){var e=hi.tiles[treeKey(t.k)];return e&&e.hq||null}
function hmStepAt(q,x,y){if(!q)return 0;var i=Math.floor((x-q.x)*q.sx),j=Math.floor((y-q.y)*q.sy),v=i<0||j<0||i>=q.w||j>=q.h?0:q.d[j*q.w+i];return v===255?0:v}
function hmSay(){return'height mosaic \u00b7 orange = neighbours alike \u00b7 blue-green = neighbours mixed'}
/* class of a value in % of the usual (neHMClass) */function hmCls(p){return p<=50?0:p<75.8?1:p<=132?2:p<200?3:4}
/* the spikes' inks over the mosaic: the sheet's own two hues and the blue between them, at one depth so that none shouts — [as usual, alike, mixed], light · dark page. Three, not fifteen: which side of the usual the ground is on */var HM_SPK=[['#34557a','#8c4a1c','#0d6470'],['#a8c4e2','#e8a878','#74cbd0']];
/* pure: what the filter says about the marks — [lowest, highest] side its matches can be on, 0 alike · 1 as usual · 2 mixed. A spike counts matches, its hexagon is the mean of everything there: over 'mixed' cells in an even forest it was rust. A group counts only when all its terms are about mix (canonical terms: mix>=a, mix<=b, mix=a..b) */
function hmSides(f){var r=[0,2];(f||'').split(',').forEach(function(g){var a=2,b=0,ok=g.split('|').every(function(t){var m=/^mix(?:>=([\d.]+)|<=([\d.]+)|=([\d.]+?)(?:\.\.([\d.]+))?)$/.exec(t);if(!m)return false;var lo=m[1]||m[3],hi=m[2]||m[4]||m[3];lo=lo===undefined?0:+lo;hi=hi===undefined?1e9:+hi;a=Math.min(a,lo>=132?2:lo>=100?1:0);b=Math.max(b,hi<76?0:hi<=100?1:2);return true});if(ok&&a<=b){r[0]=Math.max(r[0],a);r[1]=Math.min(r[1],b)}});return r[0]<=r[1]?r:[0,2]}
function hmSpk(x,y){var c=hmSpk0(x,y)-TH_N,r=hmSides(hotF()),s=c===1?0:c===2?2:1;return TH_N+[1,0,2][Math.max(r[0],Math.min(r[1],s))]}
/* which of them a mark at x,y wears (an ink of hotInk): the crown's own step where the crowns carry the mosaic, else the res-7 hexagon of the sheet; no value = as usual */function hmSpk0(x,y){var s=0,i,t,j,c;if(hi.on&&hmNear()){var L=hiWant(hiLOD());for(i=0;i<L.length&&!s;i++){t=L[i];if(x>=t.x&&x<t.x+t.w&&y>=t.y&&y<t.y+t.h)s=hmStepAt(hmKeyOf(t),x,y)}if(s)return TH_N+(s<8?1:s>8?2:0)}if(!hm.d){hmLoad();return TH_N}j=cells.length?near(x,y):-1;if(j<0||!hm.d.w[j])return TH_N;c=hm.d.h[j]/* the hue it is drawn in, 0..14, 7 = the usual */;return TH_N+(c<7?1:c>7?2:0)}
function hmCol(c){return hmLut()[[2,5,7,9,12][c]]}
function hmHex(h,m){return'<svg class="hmx" viewBox="0 0 20 20" aria-hidden="true"><path d="M10 1l7.8 4.5v9L10 19l-7.8-4.5v-9z" fill="'+(h==null?'#9a978f':hmLut()[h])+'"/>'+(m!=null?'<circle cx="10" cy="10" r="3.6" fill="'+TH_VIR[thIdx(m)]+'"/>':'')+'</svg>'}
/* the dot's own ramp is the dark page's on both pages: violet → yellow reads on orange and on blue-green */
var TH_VIR=(function(){var S=[` + neGlyphThStops("'") + `],o=[],i,k;for(i=0;i<TH_N;i++){var t=i/(TH_N-1)*(S.length-1),j=Math.min(S.length-2,Math.floor(t)),f=t-j,c='#';for(k=1;k<7;k+=2){var u=parseInt(S[j].substr(k,2),16),v=parseInt(S[j+1].substr(k,2),16);c+=('0'+Math.round(u+(v-u)*f).toString(16)).slice(-2)}o.push(c)}return o})();
/* on ⇄ off by hand (alt-click, m, the long hold): off = the plain crowns */
function hmFlip(){if(!hi.tree){setTreeC(2,true);setTree(true);showHint(hmSay(),4200)}else setTreeC(hmOn()?0:2)}
/* a condition on the mosaic shows the mosaic — once per filter; the reader's own choice after that stands. The condition goes: back to the colours of before */
function hmAuto(){if(!HM_RX.test(flt.f||'')){if(hm.auto&&hm.prev!=null&&hmOn())setTreeC(hm.prev,true);hm.auto=0;hm.prev=null;return}if(hm.auto||hi.treeOff)return;hm.auto=1;if(hmOn()&&hi.tree)return;if(hi.tree){hm.prev=thOn()?1:0;setTreeC(2)}else{setTreeC(2,true);setTree(true);showHint(hmSay(),4200)}}
/* far out, full resolution off: one figure per res-7 hexagon, asked for once and only in this mode */
function hmLoad(){if(hm.d||hm.ld||Date.now()-hm.err<20000)return;hm.ld=true;fetch('/api/v1/ne/glyph/trees?mosaic=1&v=2',{credentials:'omit'}).then(function(r){if(!r.ok)throw new Error('mosaic '+r.status);return r.json()}).then(function(d){hm.ld=false;hm.d=d;if(typeof troPaint==='function')troPaint();if(hot.on)hotSync(true);if(picked&&pk&&pk.t==='cell')recard();hiLegend()}).catch(function(e){hm.ld=false;hm.err=Date.now();dbgLog('mosaic far: '+(e&&e.message||e));setTimeout(function(){if(hmOn()&&hi.tree&&!hi.on)hmLoad()},21000);hiLegend()})}
/* the classes in view: counts from the sheet's tiles, far out from the res-7 figures */
function hmSum(){var c=[0,0,0,0,0],unk=0,st=0,n=0,wait=false,i,k;if(!hi.on){var d=hm.d,all=true;if(!d||!cells.length)return null;var x1=vb.x+vb.w,y1=vb.y+vb.h;for(i=0;i<cells.length&&i<d.w.length;i++){var q=cells[i],w=d.w[i];if(!w)continue;if(q[0]<vb.x||q[0]>x1||q[1]<vb.y||q[1]>y1){all=false;continue}/* the stands of the hexagon by class; its mean would read "as usual" over a mix of both */if(d.c){w=0;for(k=0;k<5;k++){c[k]+=d.c[5*i+k];w+=d.c[5*i+k]}}else c[hmCls(d.mix[i])]+=w;st+=w*d.st[i];n+=w}return{c:c,n:n,unk:0,st:n?st/n:0,wait:false,all:all}}
 var W0=hiWant(hiLOD());for(i=0;i<W0.length;i++){var t=W0[i];if(!(t.x<vb.x+vb.w&&t.x+t.w>vb.x&&t.y<vb.y+vb.h&&t.y+t.h>vb.y))continue;var e=hi.tiles[treeKey(t.k)];if(!e||!e.ok||!e.m||!e.m.hm){wait=true;continue}var a=String(e.m.hm).split(',');/* a tile counts for the part of it in view */var fr=Math.max(0,Math.min(t.x+t.w,vb.x+vb.w)-Math.max(t.x,vb.x))*Math.max(0,Math.min(t.y+t.h,vb.y+vb.h)-Math.max(t.y,vb.y))/(t.w*t.h);for(k=0;k<5;k++){c[k]+=fr*(+a[k]||0);n+=fr*(+a[k]||0)}unk+=fr*(+e.m.unk||0);st+=fr*(+e.m.st||0)}n+=unk;return{c:c,n:n,unk:unk,st:n?st/n:0,wait:wait}}
function hmBar(c,n){var s='<div class="pb" role="img" aria-label="forest by height mosaic: neighbours alike to mixed">',i;for(i=0;i<5;i++)if(c[i]>0)s+='<svg style="width:'+(100*c[i]/n).toFixed(1)+'%"><rect width="100%" height="100%" fill="'+hmCol(i)+'"/></svg>';return s+'</div>'}
/* the one single mix condition of the filter, or '' */function hmTerm(){var r='';if(typeof fltActive==='function'&&fltActive())fltGroupsCanon().forEach(function(g){if(/^mix[<>=]/.test(g)&&g.indexOf('|')<0)r=g});return r}
function hmLeg(c,n,tap){var l=[],cur=tap?hmTerm():'',i;for(i=0;i<5;i++)if(c[i]>0)l.push('<span class="it'+(tap?' hmc" role="button" tabindex="0" aria-pressed="'+(cur===HM_T[i])+'" title="'+(cur===HM_T[i]?'tap: every stand again':'tap: only these')+'" data-hm="'+HM_T[i]:'')+'"><svg class="sw" viewBox="0 0 10 10" aria-hidden="true"><rect width="10" height="10" fill="'+hmCol(i)+'"/></svg>'+HM_L[i]+' <span class="mut">'+pct(c[i],n)+'</span></span>');return legend(l,5)}
function hmBlock(){var s=hmSum(),kn=s?s.c[0]+s.c[1]+s.c[2]+s.c[3]+s.c[4]:0,dot=hi.on&&hiLOD()===0;if(s&&!s.n&&!s.wait)return lgNone('tr','no forest with a height mosaic');
 var h='<div class="sh ovh" data-b="tr"><span>in view \u00b7 height mosaic <i>neighbouring trees, against the usual there \u00b7 {OBS_NAME}</i></span></div>';
 if(!s||!s.n)return h+'<div class="nt mut">'+(!hi.on&&hm.err&&!hm.ld?'not reachable just now':'loading height mosaic'+ldots())+'</div>';
 var cur=hmTerm(),G=[['neighbours alike',s.c[0]+s.c[1],'mix<=76',1],['as usual',s.c[2],'mix=76..132',2],['mixed',s.c[3]+s.c[4],'mix>=132',3]],l='';
 G.forEach(function(g){l+='<span class="it hmc" role="button" tabindex="0" aria-pressed="'+(cur===g[2])+'" data-hm="'+g[2]+'" title="'+(cur===g[2]?'tap: every stand again':'tap: only these')+'"><svg class="sw" viewBox="0 0 10 10" aria-hidden="true"><rect width="10" height="10" fill="'+hmCol(g[3])+'"/></svg>'+g[0]+' <span class="mut">'+pct(g[1],kn)+'</span></span>'});
 if(kn)h+=hmBar(s.c,kn)+'<div class="lg">'+l+'</div><div class="nt mut">'+(s.all?'mean stand height':'all of Austria '+HM_AT.join(' \u00b7 ')+'\u202f% \u00b7 stands here')+' <b>'+Math.round(s.st)+'\u202fm</b></div>';
 return h+'<div class="nt mut">stronger = taller than usual at that altitude'+(dot?' \u00b7 dot = stand height':'')+' \u00b7 <button type="button" class="hmq" aria-expanded="'+hm.inf+'">'+(hm.inf?'less':'what it says')+'</button></div>'+(hm.inf?'<div class="nt mut">` + neHMWhat + ` ` + neHMLow + `</div><div class="nt mut">` + neHMSurvey + `</div>':'')}
/* tap a class = the filter on it; again = off. Capture: cards and legend are rebuilt under the finger */
(function(){var go=function(e){var q=e.target.closest&&e.target.closest('.hmq,[data-hm]');if(!q)return;if(e.type==='keydown'&&(q.classList.contains('hmq')||e.key!=='Enter'&&e.key!==' '))return;e.preventDefault();e.stopPropagation();if(q.classList.contains('hmq')){hm.inf=!hm.inf;hiLegend();return}hmSet(q.dataset.hm)};fig.addEventListener('click',go,true);fig.addEventListener('keydown',go,true)})();
function hmSet(t){var gs=typeof fltActive==='function'&&fltActive()?fltGroupsCanon():[],cur=hmTerm(),at=gs.indexOf(cur);if(cur===t)gs.splice(at,1);else if(at>=0)gs[at]=t;else gs.push(t);hm.auto=1;var f=gs.join(',');fltSet(f);if(!f)setHash()}
/* one cell's card: in words first, the figures behind them on demand */
function hmYear(y){return'flown '+(y||'unknown')}
function hmCellLine(d){var m=d&&d.mosaic;if(!hi.tree||!m)return'';var kn=m.class!=null,v=hmHex(kn?m.hue:null,m.stand_h_m)+(kn?(m.class===2?'neighbours as usual':'neighbours <b>'+HM_L[m.class]+'</b>'):'ratio '+m.mosaic.toFixed(2))+' \u00b7 stand <b>'+Math.round(m.stand_h_m)+'\u202fm</b>';
 return'<div class="rw"><span class="lb">mosaic</span><span class="vl">'+v+'</span></div><div class="dt"><div class="sh"><span>height mosaic <i>do tall and short trees stand side by side? \u00b7 {OBS_NAME}</i></span></div><div class="nt">'+v+'</div><div class="nt mut">ratio '+m.mosaic.toFixed(2)+(kn?' \u00b7 usual here '+m.usual.toFixed(2)+' ('+m.pct_of_usual+'\u202f%) \u00b7 usual stand height '+Math.round(m.usual_stand_h_m)+'\u202fm':' \u00b7 no usual value here')+' \u00b7 '+hmYear(m.year)+(m.res===10?' \u00b7 mean of ~1.5\u202fha':'')+'</div></div>'}
/* a res-7 hexagon, far out */
function hmDotLine(i){var d=hm.d;if(!hmOn()||!hi.tree||!d||!d.w[i])return'';var c=hmCls(d.mix[i]);return'<div class="rw"><span class="lb">mosaic</span><span class="vl">'+hmHex(d.h[i],d.st[i])+(c===2?'neighbours as usual':'neighbours <b>'+HM_L[c]+'</b>')+' \u00b7 stands <b>'+Math.round(d.st[i])+'\u202fm</b></span></div>'}
/* a selection: its forest by class */
function hmUnitRow(s){if(!hmOn()||!hi.tree)return'';var tok=selTok(s),d=hm.u[tok];if(d===undefined){if(++hm.un>60){hm.u={};hm.un=1}hm.u[tok]=0;fetch('/api/v1/ne/glyph/trees?mosaic=1&u='+encodeURIComponent(tok),{credentials:'omit'}).then(function(r){return r.ok?r.json():null}).then(function(j){hm.u[tok]=j&&j.hexes>0?j:null;if(hm.u[tok]&&picked&&pk&&(sel||asel)&&selTok(sel||asel)===tok)recard()}).catch(function(){hm.u[tok]=null;setTimeout(function(){if(hm.u[tok]===null)delete hm.u[tok]},30000)});return''}
 if(!d)return'';var n=0,i,p=d.pct_of_usual_median,c=hmCls(p);for(i=0;i<5;i++)n+=d.class_share[i];if(!n)return'';var v=(c===2?'neighbours as usual':'neighbours <b>'+HM_L[c]+'</b>')+' \u00b7 stands <b>'+Math.round(d.stand_h_m)+'\u202fm</b>';return'<div class="rw"><span class="lb">mosaic</span><span class="vl">'+v+'</span></div><div class="dt"><div class="sh"><span>height mosaic <i>half the forest reads above '+p+'\u202f% of the usual \u00b7 {OBS_NAME}</i></span></div><div class="dx">'+hmBar(d.class_share,n)+hmLeg(d.class_share,n,false)+'</div></div>'}
/* the scale (glyph-ts) in the mosaic's units: −8…8 quarter octaves = a quarter … four times the usual */
function hmStep(p){var b=0,i;for(i=1;i<HM_P.length;i++)if(Math.abs(Math.log(p/HM_P[i]))<Math.abs(Math.log(p/HM_P[b])))b=i;return b-8}
function hmPct(s){return HM_P[Math.max(0,Math.min(16,s+8))]}
function hmRange(){var t=hmTerm(),m;if(!t)return[-8,8];if(m=/^mix>=([\d.]+)$/.exec(t))return[hmStep(+m[1]),8];if(m=/^mix<=([\d.]+)$/.exec(t))return[-8,hmStep(+m[1])];if(m=/^mix=([\d.]+)\.\.([\d.]+)$/.exec(t)){var a=hmStep(+m[1]),b=hmStep(+m[2]);return[Math.min(a,7),Math.max(b,Math.min(a,7)+1)]}return[-8,8]}
/* a chip about the mosaic wears its stretch of the scale */
function hmChip(c){var m=/^mix(>=|<=|=)([\d.]+)(?:\.\.([\d.]+))?$/.exec(c);if(!m)return'';var a=m[1]==='<='?25:+m[2],b=m[1]==='>='?400:m[1]==='<='?+m[2]:+(m[3]||m[2]),L=hmLut(),ix=function(p){return Math.max(0,Math.min(L.length-1,Math.round((Math.log(Math.max(p,1)/100)/Math.LN2/4+.5)*(L.length-1))))},i0=ix(a),i1=ix(b),s=L.slice(i0,i1+1);if(s.length<2)s=[s[0],s[0]];return'<i class="hmsw" style="background:linear-gradient(90deg,'+s.join(',')+')"></i>'}
`

func init() {
	if strings.ContainsAny(neHMWhat+neHMLow+neHMSurvey, "'\\") {
		panic(fmt.Sprint("ne_glyph_hm: the info texts go into a quoted script string"))
	}
}
