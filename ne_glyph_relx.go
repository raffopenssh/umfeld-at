// ne_glyph_relx.go — the relief's modes: one ground, five ways to look at it.
//
//	shade    the hillshade laid over the land use (as before)
//	ground   the terrain alone, grey, light and shadow; its contrast follows the view (a plain gets up to ×6)
//	traces   the shade against its own surroundings: roads, banks, ditches, old field edges — whatever breaks the run of the ground
//	slope    steepness in six fixed classes under the shade
//	height   low to high in what the view shows, under the shade — how the Moon and Mars are mapped
//
// Button: a click turns the relief on and off and shows the popover (chips and
// strength) for a moment, a hold keeps it open; Shift+R goes on to the next
// mode. Hash ;relief[=<mode>][:<strength>] (neReliefParse reads the same).
//
// Shade and ground and traces are one set of squares, toned here (rxTone): a
// change of mode asks for nothing. Slope and height are a second, coarser set
// from our own service (ne_mvt_dem.go), laid under the shade. The four modes
// that cover the land use (rxCov) lie UNDER the filter's and the selection's
// veil: what a filter keeps stands out as clear ground.
package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

const neGlyphRelXCSS = `
svg.glyph.rel-g .ov-rel,svg.glyph.rel-g .hi .ov-rel.ov-rm,svg.glyph.rel-g.rel-up .hi .ov-rel.ov-rm{mix-blend-mode:normal!important;filter:none!important}
svg.glyph .ov-col{pointer-events:none;transition:opacity .3s}svg.glyph:not(.v-rel) .ov-col{display:none}
.gv-op.gv-op-rl{flex-wrap:wrap;width:max-content;max-width:min(94vw,24em);padding-top:.35em}.gv-op-rl .ms{display:flex;flex:1 0 100%;gap:.15em}.gv-op-rl .ms button{flex:1 1 auto;font:inherit;line-height:1;color:var(--mut);background:none;border:0;border-radius:3px;padding:.4em .5em;cursor:pointer;touch-action:manipulation}.gv-op-rl .ms button::before{content:"";display:block;height:5px;margin:0 0 .35em;border-radius:1px;background:var(--sw);opacity:.75}.gv-op-rl .ms button:hover{color:var(--fg)}.gv-op-rl .ms button[aria-checked=true]{color:var(--fg);background:color-mix(in srgb,var(--fg) 8%,transparent)}.gv-op-rl .ms button[aria-checked=true]::before{opacity:1}.gv-op-rl .ms button:focus-visible{outline:2px solid var(--fg);outline-offset:-2px}.gv-op-rl input[type=range]{flex:1 1 8em}
@media(pointer:coarse){.gv-op-rl .ms button{padding:.65em .55em}}.glyph-view .gv-relief{touch-action:manipulation;-webkit-touch-callout:none}
.rl .rk{display:inline-flex;vertical-align:middle;height:.62em;border-radius:1px;overflow:hidden;margin:0 .35em}.rl .rk i{display:block;width:1.5em;height:100%}.rl .rk.hb{width:8em}
`

// neGlyphRelXHTML — the popover, beside the roads' and the photo's.
func neGlyphRelXHTML() string {
	sw := func(c ...string) string { return "linear-gradient(90deg," + strings.Join(c, ",") + ")" }
	var sl, ht []string
	for _, c := range neSlopeClasses {
		sl = append(sl, fmt.Sprintf("rgb(%d,%d,%d)", c.RGB[0], c.RGB[1], c.RGB[2]))
	}
	for _, c := range neHeightRamp {
		ht = append(ht, fmt.Sprintf("rgb(%d,%d,%d)", c.R, c.G, c.B))
	}
	var b strings.Builder
	b.WriteString(`<div class="gv-op gv-op-rl" role="group" aria-label="relief" hidden><span class="ms" role="radiogroup" aria-label="how the ground is shown">`)
	for _, m := range [][4]string{
		{"", "shade", sw("#7a9a5e", "#4d6340", "#9ab27c", "#c9b36a"), "light and shadow over the land use"},
		{"bare", "ground", sw("#555", "#b4b4b4", "#eee", "#8a8a8a"), "the bare ground alone, without trees, houses or land use"},
		{"traces", "traces", sw("#969696 46%", "#fff 46%", "#fff 54%", "#333 54%", "#333 60%", "#969696 60%"), "small forms against their surroundings: roads, banks, ditches, old field edges"},
		{"slope", "slope", sw(sl...), "steepness in six classes"},
		{"height", "height", sw(ht...), "low to high in this view"},
	} {
		fmt.Fprintf(&b, `<button type="button" role="radio" aria-checked="%v" data-m="%s" title="%s" style="--sw:%s">%s</button>`, m[0] == "", m[0], m[3], m[2], m[1])
	}
	b.WriteString(`</span><span class="l">strength</span><input type="range" min="10" max="100" step="5" value="50" aria-label="relief strength"><span class="v">50 %</span></div>`)
	return b.String()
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

// neGlyphRelXJS — runs inside the glyph IIFE, after the relief and mkPop.
const neGlyphRelXJS = `
/* ── the relief's modes (ne_glyph_relx.go) ── */
{RELX_CONST}
var RX_M=['','bare','traces','slope','height'],RX_N={'':'shade',bare:'ground',traces:'traces',slope:'slope',height:'height'},RX_G=[1,1.5,2,3,4,6],RX_Z1=13,RX_NT=40,RX_MAX=6,RX_KEEP=120,
 rx={m:'',ops:{},gain:1,lo:0,hi:0,g:null,z:{},tiles:{},order:[],q:[],inflight:0,wait:0,cur:-1,want:[],a:null,T:0,on:false,gn:0};
function rxOp(m){m=m===undefined?rx.m:m;return rx.ops[m]===undefined?RX_D[m]:rx.ops[m]}
/* a picture of the ground itself, over the land use and under the veils */
function rxCov(){return rl.on&&rx.m!==''}
function rxCol(){return rl.on&&(rx.m==='slope'||rx.m==='height'||rxOwn())}
/* the traces as the peer's own picture: then no shade is asked for */
function rxOwn(){return rl.on&&rx.m==='traces'&&!!rxSrc()}
/* the shade's weight: its own (relW0, rmW0) under the reader's strength; alone it is the picture; over the two colour sheets it may weigh more than over a map */
function rxW(w,m){var f=!m&&rl.four?RX_W4:1/* the coarse set lit from four sides is the softer picture */;if(rx.m==='')return Math.min(1,w*f*rxOp()/.5);if(rxOwn())return 0;if(rx.m==='bare'||rx.m==='traces')return rxOp();return m?RX_WM:Math.min(1,RX_WC*f)}
/* past the half the fills step back */
function rxFill(){return rl.on&&rx.m===''?1-.85*Math.max(0,rxOp()-.5)/.5:1}
/* far out the dots and faces lie over a covering sheet: they step back as they do over the photo, a filter's answer stays readable */
function rxFade(){if(!rxCov())return rxFill();var op=rxOp();return Math.max(.08,1-op*(typeof flt==='object'&&flt&&flt.f?.35:1.05))}
function rxApply(){svg.classList.toggle('rel-g',rl.on&&(rx.m==='bare'||rx.m==='traces'));svg.style.setProperty('--rtv',rxFill().toFixed(2));if(rl.on&&rl.g)rl.g.style.opacity=relW().toFixed(2);if(rm.g)rm.g.style.opacity=rmW().toFixed(2);if(rx.g)rx.g.style.opacity=rxCol()?rxOp().toFixed(2):'0'}
/* ── the tone of a shade square: ground = as it is, stretched round the level tone; traces = against its surroundings ── */
function rxBox(a,w,h,r){var t=new Float32Array(w*h),o=new Float32Array(w*h),k=2*r+1,x,y,s,i,W1=w-1,H1=h-1;for(y=0;y<h;y++){i=y*w;s=0;for(x=-r;x<=r;x++)s+=a[i+Math.min(Math.max(x,0),W1)];for(x=0;x<w;x++){t[i+x]=s/k;s+=a[i+Math.min(x+r+1,W1)]-a[i+Math.max(x-r,0)]}}
 for(x=0;x<w;x++){s=0;for(y=-r;y<=r;y++)s+=t[Math.min(Math.max(y,0),H1)*w+x];for(y=0;y<h;y++){o[y*w+x]=s/k;s+=t[Math.min(y+r+1,H1)*w+x]-t[Math.max(y-r,0)*w+x]}}return o}
/* the same sum as neTraces (ne_mvt_dem.go), where the why stands */
function rxTraces(v,w,h,mpp,co){var k=co?5.5:1,r=Math.max(2,Math.round(9*k/mpp)),R=Math.max(6,Math.round(36*k/mpp)),lo=rxBox(v,w,h,r),n=v.length,d=new Float32Array(n),q=new Float32Array(n),o=new Uint8ClampedArray(n),i;for(i=0;i<n;i++){var e=v[i]-lo[i];d[i]=e>1.5?e-1.5:e<-1.5?e+1.5:0;q[i]=d[i]*d[i]}q=rxBox(q,w,h,R);for(i=0;i<n;i++)o[i]=150+40*d[i]/(Math.sqrt(Math.max(0,q[i]))+2.2);return o}
function rxTone(d,w,h,t){var p=d.data,n=w*h,i,j,v,o;if(rx.m==='traces'){v=new Float32Array(n);for(i=0,j=0;i<n;i++,j+=4)v[i]=p[j+3]>127?p[j]:180;o=rxTraces(v,w,h,40075016.7*Math.cos((mtLat(t.y,t.z)+mtLat(t.y+1,t.z))/2*Math.PI/180)/Math.pow(2,t.z)/w,!t.m);for(i=0,j=0;i<n;i++,j+=4)p[j]=p[j+1]=p[j+2]=o[i];return 0}
 var s=0,c=0,g=rx.gain;for(j=0;j<p.length;j+=4){v=p[j];if(!(j&124)&&p[j+3]>127){s+=Math.abs(v-180);c++}v-=180;if(g>1.5)v=v>1.5?v-1.5:v<-1.5?v+1.5:0;v=180+v*g;p[j]=p[j+1]=p[j+2]=v<0?0:v>255?255:v}return c?s/c:-1}
/* what the view holds decides the contrast: the mean step from the level tone is brought to about 20 greys. One gain for the whole view, and a change only when it is worth one */
function rxGain(){if(rx.m!=='bare')return;var l=[];rl.want.forEach(function(t){var e=rl.tiles[t.k];if(e&&e.sd>=0)l.push(e.sd)});if(!l.length)return;l.sort(function(a,b){return a-b});var x=20/Math.max(.5,l[Math.floor(l.length*.6)]),g=1;RX_G.forEach(function(v){if(v<=x*1.15)g=v});if(g!==rx.gain&&(x>rx.gain*1.4||x<rx.gain*.85)){rx.gain=g;rxAgain();hiLegend()}}
/* tone every square anew from the picture it came as: no request */
function rxAgain(){var n=++rx.gn;Object.keys(rl.tiles).forEach(function(k){var e=rl.tiles[k];if(!e.src||!e.img)return;relBake(e.src,e.t.m,e.t).then(function(r){if(n!==rx.gn||e.dead||rl.tiles[k]!==e||!r.baked)return;rxSwap(e,r.b);if(r.sd!==undefined)e.sd=r.sd})})}
function rxSwap(e,b){var o=e.url;e.url=URL.createObjectURL(b);hiHref(e.img,e.url);if(o)setTimeout(function(){URL.revokeObjectURL(o)},4000)}
/* ── the colour sheet: slope as our server paints it, height as metres, coloured here ── */
/* the peer's finer sheets, one TileJSON each (512 px, the contract of the 1 m hillshade): asked when the mode is first wanted and once an hour, used from the moment both status words are true; until then, and farther out, ours */
var RX_TS={slope:{n:'slope-1m',z0:12,z1:16},traces:{n:'traces-1m',z0:12,z1:16},height:{n:'height',z0:7,z1:13}};
function rxProbe(){var s=RX_TS[rx.m],now=Date.now();if(!s||s.p||s.vt&&now-s.vt<REL_VMS||rmDown())return;s.vt=now;var ac=window.AbortController?new AbortController():null,T=ac&&setTimeout(function(){ac.abort()},4000);
 s.p=rmAv().then(function(){return fetch(RELM.replace('hillshade-1m',s.n)+'.json',{credentials:'omit',signal:ac?ac.signal:undefined})}).then(function(r){return r.ok?r.json():r.status>=500?undefined:null}).catch(function(){return undefined}).then(function(j){clearTimeout(T);s.p=null;if(j===undefined){s.vt=now-REL_VMS+60000;return}
  var q=j&&j.status,a=rmTpl(j&&j.tiles),w=rmTpl(j&&j.tiles_webp),u=q&&q.ready===true&&q.complete===true?(/\.avif(\?|$)/.test(a)&&!rm.av?w:a||w):'';var mz=j&&j.maxzoom|0,zm=mz>=s.z0&&mz<=17?mz:s.z1;if(u===(s.u||'')&&zm===(s.zm||s.z1))return;s.u=u;s.zm=zm;s.at=typeof j.attribution==='string'&&j.attribution.length<=300?j.attribution:'';dbgLog('terrain '+s.n+(u?' on':' off'));if(rl.on&&RX_TS[rx.m]===s){rxClear();relView();hiLegend()}})}
/* the peer's sheet for this view, or null = our own */
function rxSrc(){var s=RX_TS[rx.m];if(!s||!s.u||rmDown())return null;var z=relZ()-1;if(z<s.z0)return null;z=mtFit(Math.min(s.zm||s.z1,z),s.z0,RM_N);return mtCount(z)>RM_N?null:{u:s.u,z:z}}
function rxUrl(t){return t.u?t.u.replace('{z}',t.z).replace('{x}',t.x).replace('{y}',t.y):'/api/v1/ne/mvt/'+rx.m+'/'+t.z+'/'+t.x+'/'+t.y+'.png'}
function rxClear(){if(rx.a)rx.a.abort();rx.a=null;rx.q=[];rx.inflight=0;rx.want=[];for(var k in rx.tiles){var e=rx.tiles[k];e.dead=true;if(e.url)URL.revokeObjectURL(e.url)}rx.tiles={};rx.order=[];rx.z={};if(rx.g)rx.g.innerHTML='';rx.cur=-1;rx.on=false;rx.sm=''}
function rxView(){rxApply();if(rl.on)rxProbe();if(!rxCol()||!rl.o){if(rx.on)rxClear();return}if(rx.sm!==rx.m){rxClear();rx.sm=rx.m;rx.lo=rx.hi=0}rx.on=true;if(!rx.g){rx.g=gfEl('ov-col');rx.g.style.opacity=rxOp().toFixed(2)}if(rx.g.nextSibling!==rl.g)rl.o.insertBefore(rx.g,rl.g);
 var S=rxSrc(),z=S?S.z:mtFit(Math.max(GF_Z,Math.min(RX_Z1,relZ())),GF_Z,RX_NT);rx.cur=(S?'p':'')+z;rx.src=S?'p':'';rx.want=mtWant(z,S?RM_N:RX_NT);if(S)rx.want.forEach(function(t){t.u=S.u;t.k='p'+t.k;t.p=1});rx.want.forEach(rxTile);rxPump();for(var k in rx.tiles){var e=rx.tiles[k],t=e.t;if(e.img)e.img.style.display=t.X<vb.x+vb.w&&t.X+t.w>vb.x&&t.Y<vb.y+vb.h&&t.Y+t.h>vb.y?'':'none'}rxSettle()}
function rxTile(t){var e=rx.tiles[t.k];if(e){rx.order.splice(rx.order.indexOf(t.k),1);rx.order.push(t.k);return}e=rx.tiles[t.k]={t:t,img:null,ok:false,tries:0};rx.order.push(t.k);rx.q.push(e);while(rx.order.length>RX_KEEP){var k=rx.order.shift(),o=rx.tiles[k];if(!o)continue;delete rx.tiles[k];o.dead=true;if(o.img&&o.img.parentNode)o.img.parentNode.removeChild(o.img);if(o.url)URL.revokeObjectURL(o.url)}}
function rxPump(){if(!rx.on)return;var now=Date.now();if(now<rx.wait){clearTimeout(rx.T);rx.T=setTimeout(rxPump,rx.wait-now+20);return}var w={};rx.want.forEach(function(t){w[t.k]=1});rx.q=rx.q.filter(function(e){if(w[e.t.k]&&!e.dead)return true;mtForget(rx,e);return false});while(rx.inflight<RX_MAX&&rx.q.length)rxFetch(rx.q.shift())}
function rxFetch(e){var t=e.t,m=rx.m;rx.inflight++;e.tries++;if(!rx.a)rx.a=window.AbortController?new AbortController():{signal:undefined,abort:function(){}};var mine=rx.a,done=function(){if(rx.a!==mine)return;rx.inflight=Math.max(0,rx.inflight-1);rxPump();rxSettle()};
 fetch(rxUrl(t),{credentials:'omit',signal:mine.signal}).then(function(r){if(e.dead)return null;if(r.status===204||r.status===404){e.ok=true;return null}if(r.status===429||r.status===503){rx.wait=Date.now()+Math.min(30,(+r.headers.get('Retry-After')||2))*1000*(1+Math.random()/2);mtForget(rx,e);mtAgain(rx,rxView);return null}if(!r.ok)throw new Error('terrain '+r.status);return r.blob()})
 .then(function(b){if(!b||e.dead)return;if(m!=='height')return rxPut(e,b);return createImageBitmap(b,{premultiplyAlpha:'none',colorSpaceConversion:'none'}).then(function(bm){var c=document.createElement('canvas');c.width=bm.width;c.height=bm.height;var x=c.getContext('2d',{willReadFrequently:true});x.drawImage(bm,0,0);var p=x.getImageData(0,0,c.width,c.height).data,n=c.width*c.height,h=e.h=new Uint16Array(n);e.w=c.width;for(var i=0,j=0;i<n;i++,j+=4)h[i]=p[j+3]>127?Math.max(1,p[j]*65536+p[j+1]*256+p[j+2]-100000):0;e.ok=true})})
 .then(done,function(x){if(x&&x.name==='AbortError')return;dbgLog('terrain tile '+t.k+' failed: '+x);mtForget(rx,e);mtAgain(rx,rxView);done()})}
function rxPut(e,b){if(e.dead)return;if(e.img){rxSwap(e,b);return}var t=e.t,im=document.createElementNS('http://www.w3.org/2000/svg','image'),bl=1/relScale(),zk=(t.p?'p':'')+t.z,g=rx.z[zk];im.setAttribute('x',t.X-bl);im.setAttribute('y',t.Y-bl);im.setAttribute('width',t.w+2*bl);im.setAttribute('height',t.h+2*bl);im.setAttribute('preserveAspectRatio','none');im.addEventListener('load',function(){im.classList.add('in')});if(!g){g=rx.z[zk]=gfEl('');rx.g.appendChild(g)}e.img=im;e.ok=true;e.url=URL.createObjectURL(b);g.appendChild(im);hiHref(im,e.url);rx.rN=0}
/* the span of the view: 2nd to 98th percentile of the ground in it, never under 6 m; a pan that changes it by less than a twelfth keeps the colours */
function rxSpan(){var l=[],W1=vb.x+vb.w,H1=vb.y+vb.h;rx.want.forEach(function(t){var e=rx.tiles[t.k];if(!e||!e.h)return;for(var j=3;j<e.w;j+=8)for(var i=3;i<e.w;i+=8){var x=t.X+t.w*i/e.w,y=t.Y+t.h*j/e.w,h=e.h[j*e.w+i];if(h&&x>vb.x&&x<W1&&y>vb.y&&y<H1)l.push(h)}});if(l.length<12)return false;l.sort(function(a,b){return a-b});var a=l[Math.floor(l.length*.02)],b=l[Math.floor(l.length*.98)],d;if(b-a<60){d=(a+b)/2;a=d-30;b=d+30}d=(rx.hi-rx.lo)/12;if(rx.hi&&Math.abs(a-rx.lo)<d&&Math.abs(b-rx.hi)<d)return false;rx.lo=a;rx.hi=b;return true}
var rxLut=null;
function rxRamp(){if(rxLut)return rxLut;rxLut=new Uint8Array(768);for(var i=0;i<256;i++){var f=i/255*(RX_HT.length-1),k=Math.min(RX_HT.length-2,Math.floor(f));f-=k;for(var c=0;c<3;c++)rxLut[3*i+c]=RX_HT[k][c+1]*(1-f)+RX_HT[k+1][c+1]*f+.5}return rxLut}
function rxPaint(e){var sp=rx.lo+'/'+rx.hi;if(!e.h||e.sp===sp)return;e.sp=sp;var w=e.w,c=document.createElement('canvas');c.width=w;c.height=e.h.length/w;var x=c.getContext('2d'),d=x.createImageData(c.width,c.height),p=d.data,L=rxRamp(),k=255/(rx.hi-rx.lo);for(var i=0,j=0;i<e.h.length;i++,j+=4){if(!e.h[i])continue;var v=(e.h[i]-rx.lo)*k;v=3*(v<0?0:v>255?255:v|0);p[j]=L[v];p[j+1]=L[v+1];p[j+2]=L[v+2];p[j+3]=255}x.putImageData(d,0,0);c.toBlob(function(b){if(b&&e.sp===sp)rxPut(e,b)},'image/png')}
function rxSettle(){if(!rx.on)return;var all=true;rx.want.forEach(function(t){var e=rx.tiles[t.k];if(!e||!e.ok)all=false});if(rx.m==='height'){if((all||!rx.hi)&&rxSpan())hiLegend();if(rx.hi)rx.want.forEach(function(t){var e=rx.tiles[t.k];if(e)rxPaint(e)})}for(var z in rx.z)rx.z[z].style.display=z===String(rx.cur)||!all?'':'none';relStatus()}
/* ── the reader's hand ── */
function setReliefMode(m,quiet){if(RX_D[m]===undefined)m='';if(m!==rx.m){var a=rx.m;rx.m=m;rx.gain=1;dbgLog('relief mode '+RX_N[m]);if(rl.on){if((a==='bare'||a==='traces'||m==='bare'||m==='traces'))rxAgain();relView();blend()}rxApply();relPopSync()}if(!quiet){hiLegend();setHash()}}
function setReliefOp(v,quiet){v=Math.max(.1,Math.min(1,Math.round(v*20)/20));if(v===rxOp())return;rx.ops[rx.m]=v;rxApply();blend();relPopSync();if(!quiet){hiLegend();setHash()}}
function rxNext(){if(!rl.on){setRelief(true);return}setReliefMode(RX_M[(RX_M.indexOf(rx.m)+1)%RX_M.length]);relPop(true,coarse?3600:2600)}
function rxHash(){var o=rxOp(),d=o!==RX_D[rx.m];return'relief'+(rx.m||d?'='+rx.m+(d?(rx.m?':':'')+o:''):'')}
/* 'slope', 'slope:0.6', '0.7' */
function rxRead(s){var p=String(s||'').toLowerCase().split(':'),m=RX_D[p[0]]!==undefined?p[0]:'',o=parseFloat(m||p[0]===''?p[1]:p[0]);if(o>=.1&&o<=1)rx.ops[m]=Math.round(o*20)/20;else delete rx.ops[m];return m}
var relPop=mkPop({btn:'.gv-relief',panel:fig.querySelector('.gv-op-rl'),on:function(){return rl.on},turnOn:function(){setRelief(true)},get:function(){return rxOp()},set:setReliefOp,commit:function(){dbgLog('relief op '+rxOp());hiLegend();setHash()}});
function relPopSync(){relPop.sync();fig.querySelectorAll('.gv-op-rl .ms button').forEach(function(b){b.setAttribute('aria-checked',b.dataset.m===rx.m?'true':'false')})}
fig.querySelectorAll('.gv-op-rl .ms button').forEach(function(b){b.addEventListener('click',function(){setReliefMode(b.dataset.m);relPop(true,coarse?4200:3200)})});
/* the legend's line: what the picture says, and its figures */
function rxM10(h){return Math.round(h/10).toLocaleString('en').replace(/,/g,'\u202f')}
function rxLgd(src,attr){var m=rx.m,s='',st='',o=rxOp();if(o!==RX_D[m])st=' \u00b7 '+Math.round(o*100)+'\u202f%';
 if(m==='')return'relief <i>hillshade, '+src+st;if(m==='bare')return'ground <i>'+src+', no trees, houses or land use'+(rx.gain>1?' \u00b7 contrast \u00d7'+rx.gain:'')+st;
 if(m==='traces')return'traces <i>'+(rxOwn()||rm.src==='m'&&hi.on?'light or dark = breaks the run of the ground: roads, banks, ditches, old field edges':'small forms, '+src+' \u00b7 roads show with the 1\u202fm model, closer in')+st;
 if(m==='slope'){RX_SL.forEach(function(c,i){s+='<i style="background:rgb('+c[1]+','+c[2]+','+c[3]+')" title="'+(i+1<RX_SL.length?c[0]+'\u2013'+RX_SL[i+1][0]:'over '+c[0])+'\u00b0"></i>'});return'slope <i><span class="rk">'+s+'</span>'+RX_SL.map(function(c){return c[0]}).join(' \u00b7 ')+'\u00b0 and more'+(rx.src==='p'?'':', 25\u202fm model')+st}
 return'height <i>'+(rx.hi?rxM10(rx.lo)+'\u202fm<span class="rk hb" style="background:linear-gradient(90deg,'+RX_HT.map(function(c){return'rgb('+c[1]+','+c[2]+','+c[3]+')'}).join(',')+')"></span>'+rxM10(rx.hi)+'\u202fm in this view':'loading'+ldots())+st}
`
