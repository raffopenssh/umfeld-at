// ne_glyph_relx.go — the relief's modes: one ground, five ways to look at it.
//
//	shade    the hillshade laid over the land use (as before)
//	ground   the terrain alone, grey, light and shadow; its contrast follows the view (a plain gets up to ×6)
//	traces   the small forms as a lit surface: roads, banks, ditches, old field edges — whatever breaks the run of the ground
//	slope    steepness in six fixed classes under the shade
//	height   low to high in what the view shows, under the shade — how the Moon and Mars are mapped
//
// Chips and opacity: the panel every layer has (ne_glyph_op.go). Hash ;relief[=<mode>][:<strength>] (neReliefParse reads the same).
//
// Shade and ground are one set of squares, toned here (rxTone): a change of
// mode asks for nothing. Slope, height and traces are a second sheet laid UNDER
// the shade. The traces are made on the page from numbers: the peer's heights
// to z 13 (rxFar: the ground against its mean nearby, and against its wider
// surroundings), its 1 m traces from z 14 (rxNear). Both are read as a surface,
// lit from the north-west, warm in the light and cool in the hollows (rxInk);
// the shade over them gives the big slopes. Without either set the old grey
// comparison of the shade with itself (rxTraces) stands in.
//
// The four modes that cover the land use (rxCov, svg.rel-c) are GROUND: every
// mark, the roads and the trees lie over them, the tree sheets multiplied so
// the ground shows through their colour, and no cell of the land use below.
package main

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
)

const neGlyphRelXCSS = `
svg.glyph.rel-g .ov-rel,svg.glyph.rel-g .hi .ov-rel.ov-rm,svg.glyph.rel-g.rel-up .hi .ov-rel.ov-rm{mix-blend-mode:normal!important;filter:none!important}
/* covered is hidden: else every square still on its way is a hole with green cells in it */svg.glyph.rel-f:not(.lu-m) .hi>.b,svg.glyph.rel-f:not(.lu-m) .hi>.ov-obs{visibility:hidden}
/* over a covering sheet the coarse shade blends close in as it does far out: overlay burned the light stone to yellow */svg.glyph.rel-c .hi .ov-rel:not(.ov-rm){mix-blend-mode:hard-light}
/* the trees' colour lies ON a grey ground and lets its forms through (over slope or height two scales would mix into a third); what whitens the land use under them has no work here */
svg.glyph.rel-n .tro,svg.glyph.rel-n .fns,svg.glyph.rel-n .hi .ov-trs{mix-blend-mode:multiply}svg.glyph.rel-c .tro .thg,svg.glyph.rel-c .hi .thg{opacity:0!important}svg.glyph.rel-c:not(.sgf):not(.v-flt) .hx{stroke-opacity:0}
/* the looks are small pictures of one and the same piece of ground */
.gv-op.gv-op-rl .ms{gap:.3em}.gv-op.gv-op-rl .ms button{padding:.3em .3em .35em}.gv-op.gv-op-rl .ms i{width:4.4em;max-width:100%;height:auto;aspect-ratio:2;margin:0 auto .4em;border-radius:3px;opacity:.85}.gv-op.gv-op-rl .ms button[aria-checked=true]{background:none}.gv-op.gv-op-rl .ms button[aria-checked=true] i{box-shadow:0 0 0 1.5px var(--bg,#fafaf7),0 0 0 3px var(--fg)}.gv-op.gv-op-rl .ms i::after{bottom:-5px}@media(max-width:374px){.gv-op.gv-op-rl .ms{gap:0}.gv-op.gv-op-rl .ms i{width:3.6em}}
svg.glyph .ov-col{pointer-events:none;transition:opacity .3s}svg.glyph:not(.v-rel) .ov-col{display:none}
.rl .rk{display:inline-flex;vertical-align:middle;height:.62em;border-radius:1px;overflow:hidden;margin:0 .35em}.rl .rk i{display:block;width:1.5em;height:100%}.rl .rk.hb{width:8em}
`

// neReliefLooksWebP — one strip of five pictures of the same piece of ground, one per look (scripts/ne_relief_looks.py).
//
//go:embed data/ne_relief_looks.webp
var neReliefLooksWebP []byte

func neGlyphRelXPics() string {
	return ".gv-op-rl{--rls:url(data:image/webp;base64," + base64.StdEncoding.EncodeToString(neReliefLooksWebP) + ")}\n"
}

// neGlyphRelXLooks — the chips of the relief's panel (ne_glyph_op.go).
func neGlyphRelXLooks() []neOpLook {
	sw := func(i int) string { return fmt.Sprintf("var(--rls) %d%% 0/500%% 100%%", 25*i) }
	return []neOpLook{
		{"", "shade", sw(0), "light and shadow over the land use"},
		{"bare", "ground", sw(1), "the bare ground alone, without trees, houses or land use"},
		{"traces", "traces", sw(2), "small forms as a lit surface: roads, banks, ditches, old field edges"},
		{"slope", "slope", sw(3), "steepness in six classes"},
		{"height", "height", sw(4), "low to high in this view"},
	}
}

// neGlyphRelXConst — classes, ramp and default strengths, one source with the server and QGIS.
func neGlyphRelXConst() string {
	var sl, ht [][4]int
	for _, c := range neSlopeClasses {
		sl = append(sl, [4]int{c.From, int(c.RGB[0]), int(c.RGB[1]), int(c.RGB[2])})
	}
	for _, c := range neHeightRamp {
		ht = append(ht, [4]int{0, int(c.R), int(c.G), int(c.B)})
	}
	a, _ := json.Marshal(sl)
	h, _ := json.Marshal(ht)
	d, _ := json.Marshal(neReliefModes)
	return fmt.Sprintf("var RX_SL=%s,RX_HT=%s,RX_D=%s,RX_WM=%g,RX_WC=%g,RX_W4=%g;", a, h, d, neReliefColM, neReliefCol25, neReliefFour)
}

// neGlyphRelXJS — runs inside the glyph IIFE, after the relief.
const neGlyphRelXJS = `
/* ── the relief's modes (ne_glyph_relx.go) ── */
{RELX_CONST}
var RX_M=['','bare','traces','slope','height'],RX_N={'':'shade',bare:'ground',traces:'traces',slope:'slope',height:'height'},RX_G=[1,1.5,2,3,4,6],RX_Z1=13,RX_NT=40,RX_MAX=6,RX_KEEP=coarse?80:120,RX_NH=28/* squares of heights: each is worked out on the page */,RX_TN=14/* from here the 1 m traces, farther out the heights: at z 12 and 13 the 1 m set is an average of itself and pale */,RX_TH=.72,RX_TM=.62,RX_TC=.6,RX_HOLD=2500,RX_FULL=.8/* from this weight the sheet is the picture: the land use is off, not just covered */,
 rx={m:'',ops:{},gain:1,lo:0,hi:0,g:null,z:{},tiles:{},order:[],q:[],inflight:0,wait:0,cur:-1,want:[],a:null,T:0,on:false,gn:0,rt:0,tn:'',ss:null,jobs:[],job:null,wk:null,wid:0};
function rxOp(m){m=m===undefined?rx.m:m;return rx.ops[m]===undefined?typeof opRule==='function'&&OP_RULES?opRule('relief',opFlags(m),RX_D[m]):RX_D[m]:rx.ops[m]}
/* a picture of the ground itself, over the land use and under the veils */
function rxCov(){return rl.on&&rx.m!==''}
function rxCol(){return rl.on&&(rx.m==='slope'||rx.m==='height'||rxOwn())}
/* the traces made from the peer's numbers (rxNear, rxFar), a sheet under the shade like slope and height. While the first answer is out nothing else is painted in their place */
function rxOwn(){return rl.on&&rx.m==='traces'&&(!!rxSrc()||rxAsk())}
/* the shade's weight: its own (relW0, rmW0) under the reader's strength; alone it is the picture; over the two colour sheets it may weigh more than over a map */
function rxW(w,m){var f=!m&&rl.four?RX_W4:1/* the coarse set lit from four sides is the softer picture */;if(rx.m===''){var x=rxOp(),b=w*f,t=Math.min(1,2*b);if(x>.5&&typeof th==='object'&&th&&(th.on||th.mo)&&hi.on&&hi.tree&&!thDk()){/* light page: over the trees' colours the upper half of the slider rises to RX_TH, not to black slopes: there the colour is the figure */t=Math.max(b,Math.min(t,RX_TH));return Math.min(1,b+(t-b)*(x-.5)/.5)}return Math.min(1,b*x/.5)}if(rx.m==='bare')return rxOp();if(rx.m==='traces'){if(!rxOwn())return rxOp();return rxOp()*(m?RX_TM:Math.min(1,RX_TC*f))}return m?RX_WM:Math.min(1,RX_WC*f)}
/* the shade's own squares carry the picture: toned (rxTone), not blended */
function rxToned(){return rx.m==='bare'||rx.m==='traces'&&!rxOwn()?rx.m:''}
function rxTonedSync(){var t=rxToned();if(t===rx.tn)return;rx.tn=t;rxAgain()}
/* past the half the fills step back */
function rxFill(){return rl.on&&rx.m===''?1-.85*Math.max(0,rxOp()-.5)/.5:1}
/* far out the dots and faces lie over a covering sheet: at its full weight none is left, a filter's answer stays readable */
function rxFade(){if(!rxCov())return rxFill();var op=rxOp();var f=typeof flt==='object'&&flt&&flt.f;return f?Math.max(.08,1-op*.35):op>=RX_FULL?0:1-op*1.05}
function rxApply(){svg.classList.toggle('rel-g',rl.on&&!!rxToned());svg.classList.toggle('rel-c',rxCov());svg.classList.toggle('rel-f',rxCov()&&rxOp()>=RX_FULL);svg.classList.toggle('rel-n',rl.on&&(rx.m==='bare'||rx.m==='traces'));svg.style.setProperty('--rtv',rxFill().toFixed(2));if(rl.on&&rl.g)rl.g.style.opacity=relW().toFixed(2);if(rmS.g)rmS.g.style.opacity=rmW().toFixed(2);if(rx.g)rx.g.style.opacity=rxCol()?rxOp().toFixed(2):'0'}
/* ── the tone of a shade square: ground = as it is, stretched round the level tone; traces = against its surroundings ── */
function rxBox(a,w,h,r){var t=new Float32Array(w*h),o=new Float32Array(w*h),k=2*r+1,x,y,s,i,W1=w-1,H1=h-1;for(y=0;y<h;y++){i=y*w;s=0;for(x=-r;x<=r;x++)s+=a[i+Math.min(Math.max(x,0),W1)];for(x=0;x<w;x++){t[i+x]=s/k;s+=a[i+Math.min(x+r+1,W1)]-a[i+Math.max(x-r,0)]}}
 for(x=0;x<w;x++){s=0;for(y=-r;y<=r;y++)s+=t[Math.min(Math.max(y,0),H1)*w+x];for(y=0;y<h;y++){o[y*w+x]=s/k;s+=t[Math.min(y+r+1,H1)*w+x]-t[Math.max(y-r,0)*w+x]}}return o}
/* the same sum as neTraces (ne_mvt_dem.go), where the why stands */
function rxTraces(v,w,h,mpp,co){var k=co?5.5:1,r=Math.max(2,Math.round(9*k/mpp)),R=Math.max(6,Math.round(36*k/mpp)),lo=rxBox(v,w,h,r),n=v.length,d=new Float32Array(n),q=new Float32Array(n),o=new Uint8ClampedArray(n),i;for(i=0;i<n;i++){var e=v[i]-lo[i];d[i]=e>1.5?e-1.5:e<-1.5?e+1.5:0;q[i]=d[i]*d[i]}q=rxBox(q,w,h,R);for(i=0;i<n;i++)o[i]=150+40*d[i]/(Math.sqrt(Math.max(0,q[i]))+2.2);return o}
function rxTone(d,w,h,t){var p=d.data,n=w*h,i,j,v,o;if(rx.tn==='traces'){v=new Float32Array(n);for(i=0,j=0;i<n;i++,j+=4)v[i]=p[j+3]>127?p[j]:180;o=rxTraces(v,w,h,40075016.7*Math.cos((mtLat(t.y,t.z)+mtLat(t.y+1,t.z))/2*Math.PI/180)/Math.pow(2,t.z)/w,!t.m);for(i=0,j=0;i<n;i++,j+=4)p[j]=p[j+1]=p[j+2]=o[i];return 0}
 var s=0,c=0,g=rx.gain;for(j=0;j<p.length;j+=4){v=p[j];if(!(j&124)&&p[j+3]>127){s+=Math.abs(v-180);c++}v-=180;if(g>1.5)v=v>1.5?v-1.5:v<-1.5?v+1.5:0;v=180+v*g;p[j]=p[j+1]=p[j+2]=v<0?0:v>255?255:v}return c?s/c:-1}
/* what the view holds decides the contrast: the mean step from the level tone is brought to about 20 greys. One gain for the whole view, and a change only when it is worth one */
function rxGain(){if(rx.m!=='bare')return;var l=[];rl.want.forEach(function(t){var e=rl.tiles[t.k];if(e&&e.sd>=0)l.push(e.sd)});if(!l.length)return;l.sort(function(a,b){return a-b});var x=20/Math.max(.5,l[Math.floor(l.length*.6)]),g=1;RX_G.forEach(function(v){if(v<=x*1.15)g=v});if(g!==rx.gain&&(x>rx.gain*1.4||x<rx.gain*.85)){rx.gain=g;rxAgain();hiLegend()}}
/* tone every square anew from the picture it came as: no request */
function rxAgain(){var n=++rx.gn;Object.keys(rl.tiles).forEach(function(k){var e=rl.tiles[k];if(!e.src||!e.img)return;rx.rt++;ldKick();relBake(e.src,e.t.m,e.t).then(function(r){rx.rt--;if(n!==rx.gn||e.dead||rl.tiles[k]!==e||!r.baked)return;rxSwap(e,r.b);if(r.sd!==undefined)e.sd=r.sd})})}
function rxSwap(e,b){var o=e.url;e.url=URL.createObjectURL(b);hiHref(e.img,e.url);if(o)setTimeout(function(){URL.revokeObjectURL(o)},4000)}
/* ── the colour sheet: slope as our server paints it, height as metres, coloured here ── */
/* the peer's finer sheets, one TileJSON each (512 px, the contract of the 1 m hillshade): asked when the mode is first wanted and once an hour, used from the moment both status words are true; until then, and farther out, ours */
var RX_TS={slope:{n:'slope-1m',z0:12,z1:16},traces:{n:'traces-1m',z0:12,z1:16},height:{n:'height',z0:7,z1:13}};
function rxSets(){return rx.m==='traces'?[RX_TS.traces,RX_TS.height]:RX_TS[rx.m]?[RX_TS[rx.m]]:[]}
function rxAsk(){return!rmDown()&&rxSets().some(function(s){return!s.vd})}
function rxProbe(){rxSets().forEach(rxProbe1)}
function rxProbe1(s){var now=Date.now();if(s.p||s.vt&&now-s.vt<REL_VMS||rmDown())return;s.vt=now;var ac=window.AbortController?new AbortController():null,T=ac&&setTimeout(function(){ac.abort()},RM_LATE);if(!s.vd)setTimeout(function(){if(s.p&&!s.vd){s.vd=1;if(rl.on)relView()}},RM_HOLD)/* no answer yet: what there is stands in, the sheet comes when it is known */;
 s.p=rmAv().then(function(){return fetch(RELM.replace('hillshade-1m',s.n)+'.json',{credentials:'omit',signal:ac?ac.signal:undefined})}).then(function(r){return r.ok?r.json():r.status>=500?undefined:null}).catch(function(){return undefined}).then(function(j){clearTimeout(T);s.p=null;var vd=s.vd;s.vd=1;if(j===undefined){rmLater(s,function(){if(rl.on&&rxSets().indexOf(s)>=0)rxProbe1(s)});if(!vd&&rl.on)relView();return}s.vn=0;
  var q=j&&j.status,a=rmTpl(j&&j.tiles),w=rmTpl(j&&j.tiles_webp),u=q&&q.ready===true&&q.complete===true?(/\.avif(\?|$)/.test(a)&&!rmS.av?w:a||w):'';var mz=j&&j.maxzoom|0,zm=mz>=s.z0&&mz<=17?mz:s.z1;if(u===(s.u||'')&&zm===(s.zm||s.z1)){if(!vd&&rl.on)relView();return}var was=s.u;s.u=u;s.zm=zm;s.at=typeof j.attribution==='string'&&j.attribution.length<=300?j.attribution:'';dbgLog('terrain '+s.n+(u?' on':' off'));if(rl.on&&rxSets().indexOf(s)>=0){if(was||rx.m!=='traces')rxClear();relView();hiLegend()}})}
/* the peer's sheet for this view, or null = our own */
function rxSrc(){var T=RX_TS.traces,H=RX_TS.height,z=Math.max(relZ(),relZd(2))-1,m;if(rx.m!=='traces')return rxFit(RX_TS[rx.m],z,0,'p');/* line work is only as good as its pixels: one of the sheet to one of the SCREEN's (a phone has two or three to a CSS pixel), where the view's squares stay within the cap (rxCap) */m=relMpp();z=Math.max(z,Math.round(Math.log(156543.03*m.c/m.mpp*Math.min(2.5,Math.max(1,window.devicePixelRatio||1)))/Math.LN2+.2)-1);return rxFit(T,z,RX_TN,'p')||rxFit(H,Math.max(H.z0,z),0,'h')||rxFit(T,z,0,'p')}
function rxFit(s,z,z0,g){if(!s||!s.u)return null;z0=z0||s.z0;if(z<z0)return null;var n=rxCap(s);if(rmDown()){/* the take-along's squares */z=ofLv(s.u,z,z0,s.zm||s.z1,n,rx.m!=='traces');return z?{u:s.u,z:z,s:s,g:g}:null}z=mtFit(Math.min(s.zm||s.z1,z),z0,n);return mtCount(z)>n?null:{u:s.u,z:z,s:s,g:g}}
function rxCap(s){return s===RX_TS.height?RX_NH:RM_N}
function rxUrl(t){return t.u?t.u.replace('{z}',t.z).replace('{x}',t.x).replace('{y}',t.y):'/api/v1/ne/mvt/'+rx.m+'/'+t.z+'/'+t.x+'/'+t.y+'.png'}
function rxClear(){if(rx.a)rx.a.abort();rx.a=null;rx.q=[];rx.jobs=[];rx.ht=0;rx.inflight=0;rx.want=[];for(var k in rx.tiles){var e=rx.tiles[k];e.dead=true;if(e.url)URL.revokeObjectURL(e.url)}rx.tiles={};rx.order=[];rx.z={};if(rx.g)rx.g.innerHTML='';rx.cur=-1;rx.on=false;rx.sm=''}
function rxView(){rxApply();if(rl.on)rxProbe();if(!rxCol()||!rl.o||rx.m==='traces'&&!rxSrc()){if(rx.on)rxClear();return}if(rx.sm!==rx.m){rxClear();rx.sm=rx.m;rx.lo=rx.hi=0}rx.on=true;if(!rx.g){rx.g=gfEl('ov-col');rx.g.style.opacity=rxOp().toFixed(2)}if(rx.g.nextSibling!==rl.g)rl.o.insertBefore(rx.g,rl.g);
 var S=rxSrc(),z=S?S.z:mtFit(Math.max(GF_Z,Math.min(RX_Z1,relZ())),GF_Z,RX_NT);if(rx.cur!==(S?S.g:'')+z)rx.ht=0;rx.cur=(S?S.g:'')+z;rx.ss=S?S.s:null;var sg=rx.src;rx.src=S?S.g:'';if(sg!==rx.src)hiLegend();rx.want=mtWant(z,S?rxCap(S.s):RX_NT);if(S)rx.want.forEach(function(t){t.u=S.u;t.k=S.g+t.k;t.g=S.g});rx.want.forEach(rxTile);rxPump();for(var k in rx.tiles){var e=rx.tiles[k],t=e.t;if(e.img)e.img.style.display=t.X<vb.x+vb.w&&t.X+t.w>vb.x&&t.Y<vb.y+vb.h&&t.Y+t.h>vb.y?'':'none'}rxSettle()}
function rxTile(t){var e=rx.tiles[t.k];if(e){rx.order.splice(rx.order.indexOf(t.k),1);rx.order.push(t.k);return}if(typeof ofSkipU==='function'&&ofSkipU(rxUrl(t)))return;e=rx.tiles[t.k]={t:t,img:null,ok:false,tries:0};rx.order.push(t.k);rx.q.push(e);while(rx.order.length>RX_KEEP){var k=rx.order.shift(),o=rx.tiles[k];if(!o)continue;delete rx.tiles[k];o.dead=true;if(o.img&&o.img.parentNode)o.img.parentNode.removeChild(o.img);if(o.url)URL.revokeObjectURL(o.url)}}
function rxPump(){if(!rx.on)return;var now=Date.now();if(now<rx.wait){clearTimeout(rx.T);rx.T=setTimeout(rxPump,rx.wait-now+20);return}var w={};rx.want.forEach(function(t){w[t.k]=1});rx.q=rx.q.filter(function(e){if(w[e.t.k]&&!e.dead)return true;mtForget(rx,e);return false});while(rx.inflight<RX_MAX&&rx.q.length)rxFetch(rx.q.shift())}
function rxFetch(e){var t=e.t,m=rx.m;rx.inflight++;e.tries++;if(!rx.a)rx.a=window.AbortController?new AbortController():{signal:undefined,abort:function(){}};var mine=rx.a,done=function(){if(rx.a!==mine)return;rx.inflight=Math.max(0,rx.inflight-1);rxPump();rxSettle()};
 fetch(rxUrl(t),{credentials:'omit',signal:mine.signal}).then(function(r){if(e.dead)return null;if(r.status===204||r.status===404){e.ok=e.nil=true;return null}if(r.status===429||r.status===503){rx.wait=Date.now()+Math.min(30,(+r.headers.get('Retry-After')||2))*1000*(1+Math.random()/2);mtForget(rx,e);mtAgain(rx,rxView);return null}if(!r.ok)throw new Error('terrain '+r.status);return r.blob()})
 .then(function(b){if(!b||e.dead)return;if(m==='traces'&&t.g!=='h')return rxNearJob(e,b);if(m!=='height'&&t.g!=='h')return rxPut(e,b);return createImageBitmap(b,{premultiplyAlpha:'none',colorSpaceConversion:'none'}).then(function(bm){var c=document.createElement('canvas');c.width=bm.width;c.height=bm.height;var x=c.getContext('2d',{willReadFrequently:true});x.drawImage(bm,0,0);if(bm.close)bm.close();var p=x.getImageData(0,0,c.width,c.height).data,n=c.width*c.height,h=e.h=new Uint16Array(n);e.w=c.width;cvFree(c);for(var i=0,j=0;i<n;i++,j+=4)h[i]=p[j+3]>127?Math.max(1,p[j]*65536+p[j+1]*256+p[j+2]-100000):0;e.ok=true})})
 .then(done,function(x){if(x&&x.name==='AbortError')return;dbgLog('terrain tile '+t.k+' failed: '+x);mtForget(rx,e);mtAgain(rx,rxView);done()})}
function rxPut(e,b){if(e.dead)return;if(e.img){rxSwap(e,b);return}var t=e.t,im=document.createElementNS('http://www.w3.org/2000/svg','image'),bl=1/relScale(),zk=(t.g||'')+t.z,g=rx.z[zk];im.setAttribute('x',t.X-bl);im.setAttribute('y',t.Y-bl);im.setAttribute('width',t.w+2*bl);im.setAttribute('height',t.h+2*bl);im.setAttribute('preserveAspectRatio','none');im.addEventListener('load',function(){im.classList.add('in');e.ld=true;rxSettle()});e.img=im;mtErr(rx,e,rxView);if(!g){/* coarser beneath finer, whatever came first */g=rx.z[zk]=gfEl('');var nx=null,k,zn=function(k){return+String(k).replace(/\D/,'')};for(k in rx.z)if(k!==zk&&zn(k)>t.z&&(!nx||zn(k)<zn(nx)))nx=k;rx.g.insertBefore(g,nx?rx.z[nx]:null)}e.ok=true;e.url=URL.createObjectURL(b);g.appendChild(im);hiHref(im,e.url);rx.rN=0}
/* the span of the view: 2nd to 98th percentile of the ground in it, never under 6 m; a pan that changes it by less than a twelfth keeps the colours */
function rxSpan(){var l=[],W1=vb.x+vb.w,H1=vb.y+vb.h,st=8;/* deep in, a view is a few pixels of a square of heights: every one counts then */for(;st&&l.length<12;st>>=2){l=[];rx.want.forEach(function(t){var e=rx.tiles[t.k];if(!e||!e.h)return;for(var j=st>>1;j<e.w;j+=st)for(var i=st>>1;i<e.w;i+=st){var x=t.X+t.w*i/e.w,y=t.Y+t.h*j/e.w,h=e.h[j*e.w+i];if(h&&x>vb.x&&x<W1&&y>vb.y&&y<H1)l.push(h)}})}if(!l.length)return false;l.sort(function(a,b){return a-b});var a=l[Math.floor(l.length*.02)],b=l[Math.floor(l.length*.98)],d;if(b-a<60){d=(a+b)/2;a=d-30;b=d+30}d=(rx.hi-rx.lo)/12;if(rx.hi&&Math.abs(a-rx.lo)<d&&Math.abs(b-rx.hi)<d)return false;rx.lo=a;rx.hi=b;return true}
var rxLut=null;
function rxRamp(){if(rxLut)return rxLut;rxLut=new Uint8Array(768);for(var i=0;i<256;i++){var f=i/255*(RX_HT.length-1),k=Math.min(RX_HT.length-2,Math.floor(f));f-=k;for(var c=0;c<3;c++)rxLut[3*i+c]=RX_HT[k][c+1]*(1-f)+RX_HT[k+1][c+1]*f+.5}return rxLut}
function rxPaint(e){var sp=rx.lo+'/'+rx.hi;if(!e.h||e.sp===sp)return;e.sp=sp;var w=e.w,c=document.createElement('canvas');c.width=w;c.height=e.h.length/w;var x=c.getContext('2d'),d=x.createImageData(c.width,c.height),p=d.data,L=rxRamp(),k=255/(rx.hi-rx.lo);for(var i=0,j=0;i<e.h.length;i++,j+=4){if(!e.h[i])continue;var v=(e.h[i]-rx.lo)*k;v=3*(v<0?0:v>255?255:v|0);p[j]=L[v];p[j+1]=L[v+1];p[j+2]=L[v+2];p[j+3]=255}x.putImageData(d,0,0);c.toBlob(function(b){cvFree(c);if(b&&e.sp===sp)rxPut(e,b)},'image/png')}
/* ── the traces as a surface: pure sums, run in a worker where there is one (rxDo) ── */
/* a step's light from the north-west: lit side up, lee side down */
function rxLit(t,w,h){var o=new Float32Array(w*h),x,y,i;for(y=0;y<h;y++)for(x=0;x<w;x++){i=y*w+x;o[i]=(x?x<w-1?(t[i+1]-t[i-1])/2:t[i]-t[i-1]:t[i+1]-t[i])+(y?y<h-1?(t[i+w]-t[i-w])/2:t[i]-t[i-w]:t[i+w]-t[i])}return o}
/* -1 … 1 → cool hollow, warm stone, light; what hardly differs from its surroundings is pressed flat (k) */
function rxInk(p,j,u,k){var v=Math.tanh(u*Math.abs(u)/(Math.abs(u)+k));if(v<0){p[j]=208+156*v;p[j+1]=205+147*v;p[j+2]=196+122*v}else{p[j]=208+47*v;p[j+1]=205+48*v;p[j+2]=196+47*v}}
/* close in: the peer's 1 m traces, 150 = level, 40 = one usual step of the ground nearby */
function rxNear(p,w,h){var n=w*h,t=new Float32Array(n),i,j,l;for(i=j=0;i<n;i++,j+=4)t[i]=p[j+3]>127?(p[j]-150)/40:0;l=rxLit(t,w,h);for(i=j=0;i<n;i++,j+=4)rxInk(p,j,.5*t[i]+.9*l[i],.28);return p}
/* farther out: from heights (dm, 0 = none) with a margin of P round the square. Each form against the ground beside it, measured by how rough that ground is; the same once more, wide, so that ridges and valleys stand behind the small forms */
function rxFar(H,N,P,mpp){function rough(h,o,w,r,R){var n=w*w,i,hole=false,a=new Float32Array(n),b,c,d=new Float32Array(n),q=new Float32Array(n);for(i=0;i<n;i++)if(o[i]<1){hole=true;break}
  function mean(v,r){if(!hole)return rxBox(v,w,w,r);var x=new Float32Array(n),i;for(i=0;i<n;i++)x[i]=v[i]*o[i];x=rxBox(x,w,w,r);var y=rxBox(o,w,w,r);for(i=0;i<n;i++)x[i]/=Math.max(y[i],1e-6);return x}
  b=mean(h,r);for(i=0;i<n;i++){d[i]=o[i]?h[i]-b[i]:0;q[i]=d[i]*d[i]}c=mean(q,R);for(i=0;i<n;i++)c[i]=Math.sqrt(Math.max(0,c[i]));return[d,c]}
 var M=N+2*P,q=18,w=N+2*q,g=M>>2,h=new Float32Array(w*w),o=new Float32Array(w*w),H4=new Float32Array(g*g),o4=new Float32Array(g*g),x,y,i,j,s,c,v,L,B,l;
 for(y=0;y<w;y++)for(x=0;x<w;x++){v=H[(y+P-q)*M+x+P-q];i=y*w+x;h[i]=v/10;o[i]=v?1:0}
 for(y=0;y<g;y++)for(x=0;x<g;x++){s=c=0;for(j=0;j<4;j++)for(i=0;i<4;i++){v=H[(4*y+j)*M+4*x+i];if(v){s+=v;c++}}if(c){H4[y*g+x]=s/c/10;o4[y*g+x]=1}}
 L=rough(h,o,w,3,14);B=rough(H4,o4,g,5,10);for(i=0;i<w*w;i++)L[0][i]/=.8*L[1][i]+.05*mpp;for(i=0;i<g*g;i++)B[0][i]/=B[1][i]+.3*mpp;l=rxLit(L[0],w,w);
 var p=new Uint8ClampedArray(N*N*4),b=B[0],fx,fy,x0,y0,k;for(y=0;y<N;y++){fy=(y+P+.5)/4-.5;y0=Math.floor(fy);fy-=y0;for(x=0;x<N;x++){i=(y+q)*w+x+q;if(!o[i])continue;fx=(x+P+.5)/4-.5;x0=Math.floor(fx);fx-=x0;k=y0*g+x0;s=(b[k]*(1-fx)+b[k+1]*fx)*(1-fy)+(b[k+g]*(1-fx)+b[k+g+1]*fx)*fy;j=4*(y*N+x);rxInk(p,j,.34*L[0][i]+.3*l[i]+.22*s,.12);p[j+3]=255}}return p}
function rxDo(f,a){return f==='near'?rxNear.apply(null,a):rxFar.apply(null,a)}
function rxWorker(){if(rx.wk!==null)return rx.wk;rx.wk=false;if(window.Worker&&window.URL&&URL.createObjectURL)try{var u=URL.createObjectURL(new Blob([[rxBox,rxLit,rxInk,rxNear,rxFar,rxDo].map(String).join('\n')+';self.onmessage=function(e){var d=e.data,r=rxDo(d.f,d.a);self.postMessage({id:d.id,p:r},[r.buffer])}'],{type:'text/javascript'})),w=new Worker(u);w.onmessage=function(e){var j=rx.job;if(j&&j.id===e.data.id)rxDone(j,e.data.p)};w.onerror=function(){dbgLog('traces: no worker, painted on the page');rx.wk=false;var j=rx.job;rx.job=null;if(j)rx.jobs.unshift(j);rxNext()};rx.wk=w;setTimeout(function(){URL.revokeObjectURL(u)},10000)}catch(x){rx.wk=false}return rx.wk}
/* one square at a time, nearest the centre first; a square that left the page is not painted */
function rxNext(){if(rx.job)return;var j;while((j=rx.jobs.shift())&&j.e.dead);if(!j)return;rx.job=j;j.id=++rx.wid;var w=rxWorker();if(w){w.postMessage({id:j.id,f:j.f,a:j.a()});return}setTimeout(function(){rxDone(j,rxDo(j.f,j.a()))},0)}
function rxDone(j,p){rx.job=null;var e=j.e;if(!e.dead){var c=document.createElement('canvas'),x=c.getContext('2d');c.width=j.w;c.height=j.h;x.putImageData(new ImageData(p,j.w,j.h),0,0);c.toBlob(function(b){cvFree(c);if(e.dead)return;if(b)rxPut(e,b);else e.nil=true;rxSettle()},'image/png')}rxNext()}
function rxNearJob(e,b){return createImageBitmap(b,{premultiplyAlpha:'none',colorSpaceConversion:'none'}).then(function(bm){var c=document.createElement('canvas'),w=c.width=bm.width,h=c.height=bm.height,x=c.getContext('2d',{willReadFrequently:true});x.drawImage(bm,0,0);if(bm.close)bm.close();var d=x.getImageData(0,0,w,h).data;cvFree(c);e.ok=true;rx.jobs.push({e:e,f:'near',w:w,h:h,a:function(){return[d,w,h]}});rxNext()})}
/* a square of heights is painted once its neighbours have answered, and again when one more of them is there (a pan): the margin is what makes the seams disappear */
var RX_P=64;
function rxFarJob(t){var e=rx.tiles[t.k];if(!e||!e.h)return;var nb=[],mk=0,wait=false,dx,dy,q;for(dy=-1;dy<2;dy++)for(dx=-1;dx<2;dx++){q=rx.tiles[t.g+t.z+'/'+(t.x+dx)+'/'+(t.y+dy)];if(q&&!q.ok)wait=true;if(q&&q.h&&q.w===e.w)mk|=1<<nb.length;nb.push(q)}if(wait||e.mk===mk)return;e.mk=mk;
 var N=e.w,P=RX_P;rx.jobs=rx.jobs.filter(function(j){return j.e!==e});rx.jobs.push({e:e,f:'far',w:N,h:N,a:function(){var M=N+2*P,H=new Uint16Array(M*M);nb.forEach(function(q,i){if(!q||!q.h||q.w!==N)return;var cx=i%3,cy=i/3|0,x0=cx?0:N-P,x1=cx===2?P:N,y0=cy?0:N-P,y1=cy===2?P:N,X=cx?cx===1?P:P+N:0,Y=cy?cy===1?P:P+N:0;for(var y=y0;y<y1;y++)H.set(q.h.subarray(y*N+x0,y*N+x1),(Y+y-y0)*M+X)});return[H,N,P,40075016.7*Math.cos((mtLat(t.y,t.z)+mtLat(t.y+1,t.z))/2*Math.PI/180)/Math.pow(2,t.z)/N]}});rxNext()}
/* a sheet appears as a whole: going in, the one on screen stays until the next has all its squares (RX_HOLD at most); going out, the next one fills in round it from beneath */
function rxSettle(){if(!rx.on)return;var all=true,pt=true,k=String(rx.cur),n=+k.replace(/\D/,'');rx.want.forEach(function(t){var e=rx.tiles[t.k];if(!e||!e.ok)all=false;if(!e||!(e.nil||e.img&&e.ld))pt=false});if(rx.src==='h'&&rx.m==='traces')rx.want.forEach(rxFarJob);if(rx.m==='height'){if((all||!rx.hi)&&rxSpan())hiLegend();if(rx.hi)rx.want.forEach(function(t){var e=rx.tiles[t.k];if(e)rxPaint(e)})}var hold=false,z,zn;if(!pt){if(!rx.ht){rx.ht=Date.now();setTimeout(rxSettle,RX_HOLD+20)}for(z in rx.z){zn=+z.replace(/\D/,'');if(z!==k&&zn<n&&rx.z[z].style.display!=='none'&&rx.z[z].style.visibility!=='hidden'&&rx.z[z].firstChild)hold=Date.now()-rx.ht<RX_HOLD}}else rx.ht=0;for(z in rx.z){var st=rx.z[z].style;if(z===k){st.display='';st.visibility=hold?'hidden':''}else if(pt||st.visibility==='hidden')st.display='none'}relStatus()}
/* ── the reader's hand ── */
function setReliefMode(m,quiet){if(RX_D[m]===undefined)m='';if(m!==rx.m){if(rx.m==='bare')rx.tn='-';rx.m=m;rx.gain=1;dbgLog('relief mode '+RX_N[m]);if(rl.on){relView();blend()}rxApply();opSync();opMark(OPL.relief);opDraw()}if(!quiet){hiLegend();setHash()}}
function setReliefOp(v,quiet){if(v===null)delete rx.ops[rx.m];else rx.ops[rx.m]=opRound(v);rxApply();blend();opMark(OPL.relief);opDraw();if(!quiet)opDone('relief')}
function rxHash(){var o=rx.ops[rx.m],d=o!==undefined;return'relief'+(rx.m||d?'='+rx.m+(d?(rx.m?':':'')+o:''):'')}
/* 'slope', 'slope:0.6', '0.7' */
function rxRead(s){var p=String(s||'').toLowerCase().split(':'),m=RX_D[p[0]]!==undefined?p[0]:'',o=parseFloat(m||p[0]===''?p[1]:p[0]);if(o>=.1&&o<=1)rx.ops[m]=Math.round(o*20)/20;else delete rx.ops[m];return m}
/* the legend's line: what the picture says, and its figures */
function rxM10(h){return Math.round(h/10).toLocaleString('en').replace(/,/g,'\u202f')}
function rxLgd(src,attr){var m=rx.m,s='',st='',o=rxOp();if(rx.ops[m]!==undefined)st=' \u00b7 '+Math.round(o*100)+'\u202f%';
 if(m==='')return'relief <i>hillshade, '+src+st;if(m==='bare')return'ground <i>'+src+', no trees, houses or land use'+(rx.gain>1?' \u00b7 contrast \u00d7'+rx.gain:'')+st;
 if(m==='traces')return'traces <i>'+(rx.src==='p'||!rx.src&&rmS.src==='m'&&hi.on?'light = edge or ridge, dark = ditch or lee side: roads, banks, old field edges stand out':'ridges light, hollows dark, against the ground beside them \u00b7 roads and banks show closer in')+st;
 if(m==='slope'){RX_SL.forEach(function(c,i){s+='<i style="background:rgb('+c[1]+','+c[2]+','+c[3]+')" title="'+(i+1<RX_SL.length?c[0]+'\u2013'+RX_SL[i+1][0]:'over '+c[0])+'\u00b0"></i>'});return'slope <i><span class="rk">'+s+'</span>'+RX_SL.map(function(c){return c[0]}).join(' \u00b7 ')+'\u00b0 and more'+(rx.src==='p'?'':', 25\u202fm model')+st}
 return'height <i>'+(rx.hi?rxM10(rx.lo)+'\u202fm<span class="rk hb" style="background:linear-gradient(90deg,'+RX_HT.map(function(c){return'rgb('+c[1]+','+c[2]+','+c[3]+')'}).join(',')+')"></span>'+rxM10(rx.hi)+'\u202fm in this view':'loading'+ldots())+st}
`
