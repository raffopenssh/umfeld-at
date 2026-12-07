// ne_glyph_hot.go — "where are they": the places of a selection × filter result, at every zoom.
//
// Why (2026-12-07): Steiermark × `ht>=50` is 3.4 k cells of 53 M. The count is exact (the long pass), but far
// out the map could not show one of them — the overview veil is a share per res-7 hexagon (0.02 % rounds to
// nothing) and the stand sheet has no notion of a match. The reader knew HOW MANY and not WHERE.
//
//	data    GET /api/v1/ne/glyph/spots?u=<unit>&f=<expr> — nothing is counted for it: the answer is the matching
//	        cell list the area count already keeps for the peers (neStatsCells; memo, data/ne_stats), folded to
//	        H3 parents — the finest of res 10 / 9 / 8 / 7 that stays ≤ neHotMax hexagons — as frame x / y / n.
//	        exact=false while only the 1-in-49 sample's list is at hand (n × 49). No list yet → {pending:true}.
//	        A giant unit answers a key only, like its count.
//	page    the result block's head carries the switch (.hotb, share token ;spots). On: g.hot over everything —
//	        the folded hexagons clustered on a SCREEN grid (HOT_G px) at every settled view, one ring per
//	        cluster, area ∝ cells (hotPlan, pure → TestGlyphHot). So aggregation follows the zoom continuously,
//	        there are no levels to step between; ≤ HOT_N rings whatever the device. Where the cell-exact veil
//	        is on screen and a source hexagon is wider than HOT_OUT px the rings step away: the cells
//	        themselves are the marks from there (ne-filter.md (10): every match ≥ 1 px).
//	        Tap a ring → the view closes in on its cells. "densest ›" in the block walks the places by size.
//	cost    one fetch per selection × filter (≤ ~40 kB), one pass over ≤ 6 000 points per settled view,
//	        ≤ 160 <circle>; nothing per frame, no filter, no blur.
//
// Docs: docs/ne-glyph.md §Result places.
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io"
	"math"
	"net/http"
	"net/url"

	"github.com/uber/h3-go/v4"
)

const neHotMax = 6000

// neHotIDs — the ids of a kept cell list (gzip'd NEI1).
func neHotIDs(c *neStatsCells) []uint64 {
	if c == nil || len(c.body) == 0 {
		return nil
	}
	zr, err := gzip.NewReader(bytes.NewReader(c.body))
	if err != nil {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(zr, 8+8*600000))
	if err != nil || len(raw) < 8 || string(raw[:4]) != "NEI1" {
		return nil
	}
	n := int(binary.LittleEndian.Uint32(raw[4:]))
	if 8+8*n > len(raw) {
		n = (len(raw) - 8) / 8
	}
	ids := make([]uint64, n)
	for i := range ids {
		ids[i] = binary.LittleEndian.Uint64(raw[8+8*i:])
	}
	return ids
}

// neHotLevel — one H3 resolution of the fold: hexagon centres in frame units
// (0.1) and the cells each holds; edge = a hexagon's edge in frame units,
// rot = the direction of its first vertex (radians, frame axes).
type neHotLevel struct {
	Res  int       `json:"res"`
	Edge float64   `json:"edge"`
	Rot  float64   `json:"rot"`
	X    []float64 `json:"x"`
	Y    []float64 `json:"y"`
	N    []int     `json:"n"`
}

// neHotFold — res-12 ids → their parents at res 7 … 10, each level only while
// it stays ≤ max hexagons (res 7 always). Ordered by id: stable answers.
// neHotRes0 — the coarsest level: a res-5 hexagon is ~17 km across, 13 px wide with all of Austria on a phone.
const neHotRes0 = 5

func neHotFold(ids []uint64, scale, max int) []neHotLevel {
	out := []neHotLevel{}
	for res := neHotRes0; res <= 10; res++ {
		m := map[h3.Cell]int{}
		for _, id := range ids {
			if p, err := h3.Cell(id).Parent(res); err == nil {
				m[p]++
			}
		}
		if len(m) == 0 || (len(m) > max && res > 7) {
			break
		}
		keys := make([]uint64, 0, len(m))
		for c := range m {
			keys = append(keys, uint64(c))
		}
		sortU64(keys)
		lv := neHotLevel{Res: res, X: make([]float64, 0, len(keys)), Y: make([]float64, 0, len(keys)), N: make([]int, 0, len(keys))}
		var es, rs, rc float64
		en := 0
		for i, k := range keys {
			ll, err := h3.Cell(k).LatLng()
			if err != nil {
				continue
			}
			x, y := neGlyphProj(ll.Lng, ll.Lat)
			lv.X, lv.Y, lv.N = append(lv.X, math.Round(x*10)/10), append(lv.Y, math.Round(y*10)/10), append(lv.N, m[h3.Cell(k)]*scale)
			if i%(len(keys)/16+1) == 0 { // shape from a few of them: mean circumradius, mean vertex direction mod 60°
				if bd, err := h3.Cell(k).Boundary(); err == nil && len(bd) == 6 {
					for _, v := range bd {
						vx, vy := neGlyphProj(v.Lng, v.Lat)
						es += math.Hypot(vx-x, vy-y)
						a := 6 * math.Atan2(vy-y, vx-x)
						rs, rc = rs+math.Sin(a), rc+math.Cos(a)
						en++
					}
				}
			}
		}
		if en > 0 {
			lv.Edge = math.Round(es/float64(en)*1000) / 1000
			lv.Rot = math.Round(math.Atan2(rs, rc)/6*10000) / 10000
		}
		out = append(out, lv)
	}
	return out
}

// neHotCells — the list the area count keeps for this unit × filter: the
// cell-exact pass first, then the bins' own count, then the sample.
func neHotCells(u *neStatsUnit, expr *neFiltExpr) (*neStatsCells, bool) {
	key := neStatsOwnKey(u, expr)
	for try := 0; try < 2; try++ {
		if _, c, _, ok := neStatsMemoGet("x/"+key, true); ok && c != nil {
			return c, true
		}
		if try == 1 || !neStatsDiskLoad("x/"+key) {
			break
		}
	}
	if _, c, _, ok := neStatsMemoGet(key, true); ok && c != nil {
		return c, c.scale <= 1
	}
	if _, c, _, ok := neStatsMemoGet("s/"+key, true); ok && c != nil {
		return c, false
	}
	return nil, false
}

func handleNEGlyphSpots(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Add("Vary", "X-Export-Key")
	fs := q.Get("f")
	if len(q.Get("u")) > 4096 || len(fs) > 1024 {
		apiError(w, "too long", 400)
		return
	}
	expr := neFiltParse(fs)
	if expr == nil || expr.empty() {
		apiError(w, "f= a filter expression", 400)
		return
	}
	units, msg, code := neStatsUnitsG(url.Values{"share": {q.Get("u")}}, true)
	if msg != "" {
		apiError(w, msg, code)
		return
	}
	if len(units) != 1 {
		apiError(w, "one unit per call", 400)
		return
	}
	u := units[0]
	c, exact := neHotCells(u, expr)
	if c == nil {
		w.Header().Set("Cache-Control", "no-store")
		// nothing held. A giant is counted with a key only — say so; a held result is shown to
		// whoever the card shows it to (this route reads, it never counts).
		if cred := exportCredOf(r); u.win != nil && cred.anon() {
			writeJSON(w, 200, map[string]interface{}{"pending": false, "exact": "key"})
			return
		}
		writeJSON(w, 200, map[string]interface{}{"pending": true})
		return
	}
	ids := neHotIDs(c)
	scale := c.scale
	if scale < 1 {
		scale = 1
	}
	lv := neHotFold(ids, scale, neHotMax)
	if exact {
		w.Header().Set("Cache-Control", "public, max-age=600")
	} else {
		w.Header().Set("Cache-Control", "no-store")
	}
	writeJSON(w, 200, map[string]interface{}{"pending": false, "exact": exact, "scale": scale, "cells_n": len(ids) * scale, "levels": lv})
}

const neGlyphHotCSS = `
.glyph svg g.hot{pointer-events:none}g.tnm{pointer-events:none}g.tnm text{font-family:inherit;text-anchor:middle;fill:var(--fg);fill-opacity:.62;stroke:var(--bg);stroke-opacity:.8;stroke-linejoin:round;paint-order:stroke;letter-spacing:.04em}g.tnm text.g{font-weight:700;fill-opacity:.7}g.tnm.in{animation:hotv .3s ease-out both}@media(prefers-reduced-motion:reduce){g.tnm.in{animation:none}}
.gv-t.gv-rd{position:relative}.gv-rd.nm::after{content:'A';position:absolute;right:0;bottom:-1px;font:700 9px/1 var(--mono,ui-monospace,monospace);color:var(--acc);text-shadow:0 0 4px color-mix(in srgb,var(--acc) 55%,transparent),0 0 1px var(--bg)}.gv-t.gv-rd.off.nm{opacity:1}.gv-t.gv-rd.off.nm svg{opacity:.3}g.hot .hv{fill:var(--bg);opacity:.62}g.hot .hc{fill:var(--bg);stroke:var(--bg);stroke-width:3.5px;stroke-linejoin:round;vector-effect:non-scaling-stroke}g.hot .hf{fill-opacity:.16;stroke-opacity:.5;stroke-width:.8px;stroke-linejoin:round;vector-effect:non-scaling-stroke}g.hot .hf.a,g.hot .sp.a{fill:var(--acc)}g.hot .hf.a{stroke:var(--acc)}g.hot .sc{fill:none;stroke:var(--bg);stroke-opacity:.85;stroke-width:1.6px;stroke-linejoin:round;vector-effect:non-scaling-stroke}g.hot .sp{fill-opacity:.9;stroke-width:.5px;stroke-linejoin:round;vector-effect:non-scaling-stroke}g.hot .sp.a{stroke:var(--acc)}g.hotl{pointer-events:none}g.hotl text{font-family:inherit;text-anchor:middle;fill:var(--fg);stroke:var(--bg);stroke-linejoin:round;paint-order:stroke;font-variant-numeric:tabular-nums}g.hotl text.t{font-weight:700;fill:var(--acc)}g.hotl .ld{fill:none;stroke:var(--fg);stroke-width:.7px;vector-effect:non-scaling-stroke;opacity:.6}
g.hot.in{animation:hotv .3s ease-out both}@keyframes hotv{from{opacity:0}}@media(prefers-reduced-motion:reduce){g.hot.in{animation:none}}
.hotb,.hotn{appearance:none;-webkit-appearance:none;position:relative;display:inline-flex;align-items:baseline;gap:.4em;margin:0;padding:0;border:0;background:none;color:var(--mut);font:inherit;line-height:inherit;cursor:pointer;white-space:nowrap;-webkit-tap-highlight-color:transparent;touch-action:manipulation}
.hotb::after,.hotn::after{content:'';position:absolute;inset:-.5em -.4em}
.hotb svg{flex:none;align-self:center;width:1.15em;height:1.05em;fill:currentColor;fill-opacity:.28;stroke:currentColor;stroke-width:1.1;stroke-linejoin:round;transition:fill-opacity .2s,filter .2s}.hotb u{text-decoration:underline dotted;text-underline-offset:.2em}
.hotb[aria-pressed=true]{color:var(--fg)}.hotb[aria-pressed=true] svg{color:var(--acc);fill-opacity:.9;filter:drop-shadow(0 0 2.5px color-mix(in srgb,var(--acc) 55%,transparent))}
.hotb:hover{color:var(--fg)}.hotn{color:var(--acc);margin-left:.15em}.hotn:hover{text-decoration:underline}.hotb:focus-visible,.hotn:focus-visible{outline:2px solid var(--acc);outline-offset:2px;border-radius:2px}.hotw{color:var(--mut)}.hotw b{color:var(--fg)}.hots{color:var(--mut);margin:0 .45em}
@media(prefers-reduced-motion:reduce){.hotb svg{transition:none}}
`

// neGlyphHotCoreJS — pure (node: TestGlyphHot).
const neGlyphHotCoreJS = `
var HOT_MIN=5/* px: a hexagon narrower than this on screen is drawn this wide — never wider than it must be */,HOT_PX=9/* px: the finest level whose hexagons are at least this wide is the one drawn */,HOT_OUT=22/* px: with the cell-exact veil on screen and the finest hexagons this wide, the cells themselves are the marks */,HOT_N=500/* marks painted at most (a coarser level takes over) */,HOT_B=3.4/* px: half the foot of a spike */,HOT_H0=4,HOT_H1=84/* px: a spike over one cell · over the fullest place of its level */;
/* L = levels (res 7 … finest, each {edge,x,y,n}), ppu = screen px per frame unit → index of the level to draw */
function hotLevel(L,ppu){var b=0,i;for(i=0;i<L.length;i++)if(L[i].edge*2*ppu>=HOT_PX)b=i;return b}
function hotOut(L,ppu,exactVeil){return !!exactVeil&&L.length>0&&L[L.length-1].edge*2*ppu>=HOT_OUT}
/* the hexagons of a view: {lv, R (frame units, circumradius), ix[] (indices into the level, in the box grown by one mark)} — a level with more than HOT_N in view hands over to the coarser one */
function hotPlan(L,ppu,x0,y0,x1,y1){if(!L||!L.length)return null;var li=hotLevel(L,ppu),lv,R,ix,i,m;for(;;li--){lv=L[li];R=Math.max(lv.edge,HOT_MIN/2/ppu);m=R*1.2;ix=[];for(i=0;i<lv.x.length;i++)if(lv.x[i]>=x0-m&&lv.x[i]<=x1+m&&lv.y[i]>=y0-m&&lv.y[i]<=y1+m)ix.push(i);if(ix.length<=HOT_N||li===0)break}return{li:li,lv:lv,R:R,ix:ix,big:R>lv.edge*1.001}}
/* the spike: its height says how many cells the place holds — square root, against the fullest place of the LEVEL (not of the view: a pan never rescales them) */
function hotMax(lv){if(lv.mx)return lv.mx;var m=1,i;for(i=0;i<lv.n.length;i++)if(lv.n[i]>m)m=lv.n[i];return lv.mx=m}
function hotH(n,mx){return HOT_H0+(HOT_H1-HOT_H0)*Math.pow(Math.max(0,n-1)/Math.max(1,mx-1),.7)}
/* a needle: the foot grows a little with the height, so the small ones stay hairs */
function hotB(h){return HOT_B*(.4+.6*(h-HOT_H0)/(HOT_H1-HOT_H0))}
/* a spire, not a triangle: flanks drawn in (a quadratic each side) so neighbours stay apart at the foot */
function hotSpike(x,y,b,h){var f=function(v){return v.toFixed(1)};return'M'+f(x-b)+' '+f(y)+'Q'+f(x-b*.18)+' '+f(y-h*.3)+' '+f(x)+' '+f(y-h)+'Q'+f(x+b*.18)+' '+f(y-h*.3)+' '+f(x+b)+' '+f(y)+'Z'}
/* the walk through the places, largest first: indices of level 0 */
/* the places a result is counted and walked in: the res-7 level (the sheet's own hexagons) */
function hotL7(L){var i;for(i=0;i<L.length;i++)if(L[i].res===7)return L[i];return L[L.length-1]}
function hotRank(l0){var o=[],i;for(i=0;i<l0.n.length;i++)o.push(i);o.sort(function(a,b){return l0.n[b]-l0.n[a]||a-b});return o}
/* pure: centroids by name from [x,y,name] rows → [{n,x,y,w}] heaviest first */
function tnFold(rows){var m={},o=[],k,i,r;for(i=0;i<rows.length;i++){r=rows[i];if(!r[2])continue;k=m[r[2]]||(m[r[2]]={n:r[2],x:0,y:0,w:0});k.x+=r[0];k.y+=r[1];k.w++}for(k in m){m[k].x/=m[k].w;m[k].y/=m[k].w;o.push(m[k])}o.sort(function(a,b){return b.w-a.w||(a.n<b.n?-1:1)});return o}
/* pure: the names of a view — heaviest first, at most max, none over another or over a taken box; fs = font size in frame units */
function tnPick(list,x0,y0,x1,y1,fs,max,taken){var bx=(taken||[]).slice(),o=[],i,q,p,B,hit,tw;for(i=0;i<list.length&&o.length<max;i++){p=list[i];if(p.x<x0||p.x>x1||p.y<y0||p.y>y1)continue;tw=p.n.length*fs*.68+fs;B=[p.x-tw/2,p.y-fs*1.5,p.x+tw/2,p.y+fs*.9];if(B[0]<x0||B[2]>x1)continue;hit=false;for(q=0;q<bx.length;q++)if(B[0]<bx[q][2]&&B[2]>bx[q][0]&&B[1]<bx[q][3]&&B[3]>bx[q][1]){hit=true;break}if(hit)continue;bx.push(B);o.push(p)}return o}
`

// neGlyphHotJS — runs inside the glyph IIFE (after the trees-far block).
const neGlyphHotJS = neGlyphHotCoreJS + `
var hot={on:false,nm:false,gl:null,k:'',d:null,ld:'',g:null,pk:'',t:0,i:-1,rk:null,pl:null,tr:0,rt:0,key:false};
var HOTI='<svg viewBox="0 0 22 20" aria-hidden="true"><path d="M1 19Q4.4 14 5 9Q5.6 14 9 19ZM7 19Q10.4 10 11 1Q11.6 10 15 19ZM13 19Q16.4 15.500 17 12Q17.6 15.500 21 19Z"/></svg>';
function hotTok(){return typeof ivTok==='function'?ivTok():''}function hotF(){return typeof ivFlt==='function'?ivFlt():''}
function hotAct(){return hot.on}
function hotClear(){if(hot.g&&hot.pk){hot.g.innerHTML='';if(hot.gl)hot.gl.innerHTML='';hot.pk=''}hot.pl=null;hot.bx=null}
function hotPlace(){if(!hot.g){hot.g=document.createElementNS('http://www.w3.org/2000/svg','g');hot.g.setAttribute('class','hot')}var b=svg.querySelector('.ping');if(b){if(hot.g.nextSibling!==b)svg.insertBefore(hot.g,b)}else if(hot.g.parentNode!==svg)svg.appendChild(hot.g);if(!hot.gl){hot.gl=document.createElementNS('http://www.w3.org/2000/svg','g');hot.gl.setAttribute('class','hotl')}if(svg.lastChild!==hot.gl)svg.appendChild(hot.gl)}
/* the result block: the switch, what it shows, the walk */
/* the switch sits where its subject is: in the trees line when the filter is about trees, else a line of its own. '' = nothing to show */
function hotInl(Wh){if(!Wh||!Wh.cells_n||!proj)return'';if(hot.on&&hot.k!==hotTok()+'|'+hotF())setTimeout(function(){hotSync(true)},0);var d=hot.on&&hot.d&&hot.k===hotTok()+'|'+hotF()?hot.d:null,n=d&&d.levels&&d.levels.length?hotL7(d.levels).x.length:0,sp='<span class="hots">\u00b7</span>',s='<button type="button" class="hotb" data-hot="t" aria-pressed="'+(hot.on?'true':'false')+'" aria-label="'+(hot.on?'hide the places of these cells':'show where these cells are')+'" title="'+(hot.on?'hide the spikes':'where these cells are \u2014 a spike per place, at every zoom')+'">'+HOTI+(hot.on?'':'<u>where</u>')+'</button>';
 if(hotAct()){if(hot.key)s+=' <span class="hotw">with a key</span>';else if(!d)s+=' <span class="hotw">'+ldots()+'</span>';else if(n){s+=' <span class="hotw"><b>'+(d.exact?'':'\u2248\u202f')+fmt(n)+'</b> place'+(n===1?'':'s')+'</span>';if(n>1||hot.i<0)s+=sp+'<button type="button" class="hotn" data-hot="n" title="go to the '+(hot.i<0?'largest place':'next place, by size')+'">'+(hot.i<0?'largest':(hot.i+1)+'\u202f/\u202f'+n)+'\u202f\u203a</button>'}}
 return s}
function hotTreeF(){return /(^|[^a-z_])(ht|tn)/.test(hotF())}
function hotRow(Wh,inTrees){var s=hotInl(Wh);if(!s)return'';if(inTrees)return'<span class="hots">\u00b7</span>'+s;return'<div class="rw"><span class="lb">places</span><span class="vl">'+s+'</span></div>'}
function hotSet(on,quiet){on=!!on;if(on===hot.on)return;hot.on=on;hot.nm=on;hot.i=-1;hot.pk=hot.pk?'x':'';dbgLog('places '+(on?'on':'off'));hotSync(true);if(!quiet){setHash();hotRe()}}
function hotRe(){if(typeof hiLegend==='function')hiLegend();if(picked&&pk&&typeof recard==='function')recard(true)}
function hotSync(now){clearTimeout(hot.t);var k=hotAct()?hotTok()+'|'+hotF():'';if(!k||k==='|'||!hotTok()||!hotF()){hot.k='';hot.d=null;hot.key=false;clearTimeout(hot.rt);hotClear();return}if(hot.k!==k){hot.k=k;hot.d=null;hot.i=-1;hot.rk=null;hot.tr=0;hot.key=false;clearTimeout(hot.rt);hotClear();hotAsk()}hot.t=setTimeout(hotPaint,now?0:140)}
function hotAsk(){var k=hot.k;if(!k||hot.ld===k||document.hidden)return;hot.ld=k;var tok=hotTok(),f=hotF();
 fetch('/api/v1/ne/glyph/spots?l=5&u='+encodeURIComponent(tok)+'&f='+encodeURIComponent(f),{credentials:'omit'}).then(function(r){if(!r.ok)throw r.status;return r.json()}).then(function(d){if(hot.ld===k)hot.ld='';if(hot.k!==k)return;var again=0;
  if(d.exact==='key'){hot.key=true;hotRe();return}
  if(d.pending){/* no list yet: the count that makes it is the result block's own ask */if(typeof ivWhole==='function')ivWhole();again=hot.tr++<60?3000:0}
  else{var was=hot.d;hot.d=d;hot.rk=null;if(!d.exact)again=hot.tr++<60?(typeof ivWhole==='function'&&ivWhole()&&ivWhole()._pe?8000:30000):0;hot.pk='';hotPaint();if(!was||was.exact!==d.exact)hotRe()}
  if(again){clearTimeout(hot.rt);hot.rt=setTimeout(function(){if(hotAct()&&hot.k===k)hotAsk()},again)}}).catch(function(e){if(hot.ld===k)hot.ld='';dbgLog('places: '+e);if(hot.k===k&&hot.tr++<8){clearTimeout(hot.rt);hot.rt=setTimeout(function(){if(hotAct()&&hot.k===k)hotAsk()},5000)}})}
function hotCol(x,y){/* heights in colour: the mark is its hexagon of the sheet, lit — the tallest tree of the res-7 hexagon it lies in */if(!thOn()||typeof tro!=='object'||!tro.d||!tro.d.tallest_m||!cells.length)return -1;var j=near(x,y);return j>=0&&tro.d.tallest_m[j]>0?thIdx(tro.d.tallest_m[j]):TH_N-1}
/* the place's name: the KG the res-7 frame names there */function hotName(x,y){if(!cells.length||typeof kgs==='undefined'||!kgs)return'';var j=near(x,y),c=j>=0?cells[j]:null,nm=c&&typeof c[8]==='number'?String(kgs[c[8]]||''):'',k=nm.indexOf(' \u00b7 ');return k>0?nm.slice(0,k):nm}
function hotPaint(){if(!hotAct()||!hot.d||!hot.d.levels||!proj){hotClear();return}hotPlace();var L=hot.d.levels,cw=svgRect().width||W,ppu=cw/vb.w,veil=hi.on&&!fltFar();var out=hotOut(L,ppu,veil),spk=hot.on&&!out;if(!L.length||(out&&!hot.nm)){hotClear();hot.pk='out';return}
 var P=hotPlan(L,ppu,vb.x,vb.y,vb.x+vb.w,vb.y+vb.h),q=Math.max(1,vb.w/8),pk=[hot.k,hot.d.exact?1:0,P.li,P.R.toFixed(2),Math.floor(vb.x/q),Math.floor(vb.y/q),Math.round(vb.w),thOn()?1:0,th.dk?1:0,hi.on?1:0,P.ix.length,spk?1:0,hot.nm?1:0].join('|');if(pk===hot.pk)return;
 /* the box is grown so a pan between two paints finds its marks: plan over three views */P=hotPlan(L,ppu,vb.x-vb.w,vb.y-vb.h,vb.x+2*vb.w,vb.y+2*vb.h);if(P.ix.length>HOT_N*2)P=hotPlan(L,ppu,vb.x,vb.y,vb.x+vb.w,vb.y+vb.h);
 var lv=P.lv,C=[],S=[],v,i,by={},all=[],o='',first=!hot.pk||hot.pk==='out',ol='';for(v=0;v<6;v++){C[v]=Math.cos(lv.rot+v*1.0471975512);S[v]=Math.sin(lv.rot+v*1.0471975512)}
 var mx=hotMax(lv),sp={},spa=[],od=P.ix.slice().sort(function(a,b){return lv.y[a]-lv.y[b]});/* back to front */
 for(i=0;i<od.length;i++){var j=od[i],x=lv.x[j],y=lv.y[j],R=P.R,p='M';for(v=0;v<6;v++)p+=(x+R*C[v]).toFixed(1)+' '+(y+R*S[v]).toFixed(1)+(v<5?'L':'Z');all.push(p);var c=hotCol(x,y);(by[c]||(by[c]=[])).push(p);p=hotSpike(x,y,hotB(hotH(lv.n[j],mx))/ppu,hotH(lv.n[j],mx)/ppu);spa.push(p);(sp[c]||(sp[c]=[])).push(p)}
 if(!spk)all=[];if(!hi.on&&spk)o+='<rect class="hv" x="0" y="0" width="'+W+'" height="'+H+'"/>';if(all.length){var c2;if(!P.big){for(c2 in by)o+='<path class="hf'+(c2<0?' a':'')+'"'+(c2<0?'':' fill="'+TH_LUT[c2]+'" stroke="'+TH_LUT[c2]+'"')+' d="'+by[c2].join('')+'"/>'}o+='<path class="sc" d="'+spa.join('')+'"/>';for(c2 in sp)o+='<path class="sp'+(c2<0?' a':'')+'"'+(c2<0?'':' fill="'+TH_LUT[c2]+'" stroke="'+TH_LUT[c2]+'"')+' d="'+sp[c2].join('')+'"/>'}
 /* the Economist's spike map says two things in words: the figure of the tallest, the names of the few that matter — here the fullest place in view and up to four more, by size, where their words do not meet */
 var fs=11/ppu,x1=vb.x+vb.w,y1=vb.y+vb.h,inv=P.ix.filter(function(j){return lv.x[j]>=vb.x&&lv.x[j]<=x1&&lv.y[j]>=vb.y&&lv.y[j]<=y1}).sort(function(a,b){return lv.n[b]-lv.n[a]||a-b}),bx=[],lb=0,seen={},ap=hot.d.exact?'':'\u2248\u202f';
 for(i=0;i<inv.length&&i<16&&lb<(cw<520?4:6);i++){var j2=inv[i],hx=lv.x[j2],hh=spk?hotH(lv.n[j2],mx)/ppu:P.R,ty=lv.y[j2]-hh-5/ppu,nm=hot.nm?hotName(hx,lv.y[j2]):'',fg=!lb&&spk,tm=fg&&hotTreeF()&&typeof tro==='object'&&tro.d&&tro.d.tallest_m?+tro.d.tallest_m[near(hx,lv.y[j2])]||0:0,tx=!fg?nm:(tm>0?Math.round(tm)+'\u202fm \u00b7 ':'')+ap+fmt(lv.n[j2])+' cell'+(lv.n[j2]===1?'':'s');if(!tx||seen[nm])continue;var tw=Math.max(tx.length,fg?nm.length:0)*fs*.62,B=[hx-tw/2,ty-fs*(!fg||!nm?1.1:2.3),hx+tw/2,ty+fs*.3],hit=false,q2;if(B[1]<vb.y+fs*.4)continue;for(q2=0;q2<bx.length;q2++)if(B[0]<bx[q2][2]&&B[2]>bx[q2][0]&&B[1]<bx[q2][3]&&B[3]>bx[q2][1]){hit=true;break}if(hit)continue;bx.push(B);if(nm)seen[nm]=1;
  ol+='<text'+(fg?' class="t"':'')+' x="'+hx.toFixed(1)+'" y="'+ty.toFixed(1)+'" font-size="'+fs.toFixed(2)+'" stroke-width="'+(3/ppu).toFixed(2)+'">'+esc(tx)+'</text>';if(fg&&nm)ol+='<text x="'+hx.toFixed(1)+'" y="'+(ty-fs*1.2).toFixed(1)+'" font-size="'+fs.toFixed(2)+'" stroke-width="'+(3/ppu).toFixed(2)+'">'+esc(nm)+'</text>';lb++}
 P.mx=mx; hot.g.classList.toggle('in',first);hot.g.innerHTML=o;hot.gl.innerHTML=ol;hot.pk=pk;hot.pl=spk?P:null;hot.bx=bx;if(tn.on)tnSync(true)}
/* a tap on a mark closes in on it — the next level opens by itself; false = not ours */
function hotTap(p){var P=hot.on&&hot.pk&&hot.pk!=='out'?hot.pl:null;if(!P)return false;var cw=svgRect().width||W,ppu=cw/vb.w,lv=P.lv,rr=Math.max(P.R*1.5,14/ppu),best=-1,bd=rr*rr,i;for(i=0;i<P.ix.length;i++){var j=P.ix[i],dx=lv.x[j]-p[0],dy=lv.y[j]-p[1],d=dx*dx+dy*dy;if(dy>0&&dy<hotH(lv.n[j],P.mx)/ppu&&Math.abs(dx)<9/ppu)d=Math.min(d,dx*dx)/* on the spike */;if(d<bd){bd=d;best=j}}if(best<0)return false;zoomAt(lv.x[best],lv.y[best],3,360);return true}
function hotNext(){var d=hot.d;if(!hotAct()||!d||!d.levels||!d.levels.length)return;var l0=hotL7(d.levels),n=l0.x.length;if(!n)return;if(!hot.rk)hot.rk=hotRank(l0);hot.i=(hot.i+1)%n;var j=hot.rk[hot.i],w=Math.min(W,Math.max(W/ZMAX,l0.edge*2*9));zoomTo(l0.x[j]-w/2+w*sheetX(),l0.y[j]-w*vb.h/vb.w/2+w*vb.h/vb.w*sheetY(),w,600);showHint('place '+(hot.i+1)+' of '+n+' \u00b7 '+(d.exact?'':'\u2248\u202f')+kfmt(l0.n[j])+' cell'+(l0.n[j]===1?'':'s'),2200);hotRe()}
document.addEventListener('click',function(e){var b=e.target.closest&&e.target.closest('[data-hot]');if(!b)return;e.preventDefault();e.stopPropagation();var w=b.getAttribute('data-hot');if(w==='n')hotNext();else hotSet(!hot.on)},true);
document.addEventListener('visibilitychange',function(){if(!document.hidden&&hotAct()&&hot.k&&(!hot.d||!hot.d.exact))hotAsk()});
/* ── place names (second tap on the roads): the Gemeinden far out, the KGs closer in — both read off the frame the page already holds, so a name costs no request. Quiet ink UNDER every veil; the names of the highlights (hotPaint) are the ones above. */
var tn={on:false,g:null,G:null,K:null,pk:'',t:0};
function tnBuild(){if(tn.G||!cells.length||typeof kgs==='undefined'||!kgs)return;var g=[],k=[],i,c,nm,j;for(i=0;i<cells.length;i++){c=cells[i];if(typeof c[8]!=='number')continue;nm=String(kgs[c[8]]||'');if(!nm)continue;j=nm.indexOf(' \\u00b7 ');k.push([c[0],c[1],j>0?nm.slice(0,j):nm]);g.push([c[0],c[1],nm.slice(nm.lastIndexOf(' \u00b7 ')+(nm.indexOf(' \u00b7 ')>0?3:1)).replace(/^ /,'')])}tn.G=tnFold(g);tn.K=tnFold(k)}
function tnSet(on,quiet){on=!!on;if(on===tn.on)return;tn.on=on;var b=gv.querySelector('.gv-rd');if(b)b.classList.toggle('nm',on);dbgLog('names '+(on?'on':'off'));tnSync(true);if(!quiet){setHash();if(on&&!tnSet.h){tnSet.h=1;showHint('place names \\u00b7 Gemeinden far out, KGs closer in \\u00b7 tap again: roads and names off')}}}
function tnSync(now){clearTimeout(tn.t);if(!tn.on){if(tn.g&&tn.pk){tn.g.innerHTML='';tn.pk=''}return}tn.t=setTimeout(tnPaint,now?0:160)}
function tnPaint(){if(!tn.on||!proj)return;tnBuild();if(!tn.G)return;if(!tn.g){tn.g=document.createElementNS('http://www.w3.org/2000/svg','g');tn.g.setAttribute('class','tnm')}var ref=(hot.g&&hot.g.parentNode===svg?hot.g:null)||svg.querySelector('.ping');if(ref){if(tn.g.nextSibling!==ref)svg.insertBefore(tn.g,ref)}else if(tn.g.parentNode!==svg)svg.appendChild(tn.g);
 var cw=svgRect().width||W,ppu=cw/vb.w,fs=10/ppu,x1=vb.x+vb.w,y1=vb.y+vb.h,max=cw<520?7:12,inG=0,i;for(i=0;i<tn.G.length&&inG<5;i++)if(tn.G[i].x>=vb.x&&tn.G[i].x<=x1&&tn.G[i].y>=vb.y&&tn.G[i].y<=y1)inG++;
 var kg=inG<5,L=tnPick(kg?tn.K:tn.G,vb.x,vb.y+fs*1.6,x1,y1,fs,max,hot.bx),pk=[kg?1:0,L.map(function(p){return p.n}).join(','),fs.toFixed(2)].join('|');if(pk===tn.pk)return;var o='',first=!tn.pk;
 for(i=0;i<L.length;i++)o+='<text'+(kg?'':' class="g"')+' x="'+L[i].x.toFixed(1)+'" y="'+L[i].y.toFixed(1)+'" font-size="'+fs.toFixed(2)+'" stroke-width="'+(2.6/ppu).toFixed(2)+'">'+esc(L[i].n)+'</text>';
 tn.g.classList.toggle('in',first);tn.g.innerHTML=o;tn.pk=pk}
/* the roads button has two states, like locate: roads → roads + names → off; where the roads cannot show yet (far out) the tap is about the names alone */
function rdCycle(can){if(!can){tnSet(!tn.on);return}if(!rd.on&&!tn.on)setRoads(true);else if(!tn.on)tnSet(true);else{tnSet(false);if(rd.on)setRoads(false)}}
function hotState(){var P=hot.pl;return{on:hot.on,names:tn.on,nameN:tn.g?tn.g.childNodes.length:0,labels:hot.gl?hot.gl.childNodes.length:0,key:hot.k,loaded:!!hot.d,exact:!!(hot.d&&hot.d.exact),levels:hot.d&&hot.d.levels?hot.d.levels.map(function(l){return[l.res,l.x.length]}):[],res:P&&hot.pk!=='out'?P.lv.res:0,drawn:P&&hot.pk!=='out'?P.ix.length:0,out:hot.pk==='out',r_px:P?P.R*(svgRect().width||W)/vb.w:0,paths:hot.g?hot.g.childNodes.length:0}}
`
