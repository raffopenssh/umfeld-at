// ne_glyph_lu.go — the weight of the land use itself: a slider on the words `declared` and `observed`.
//
// Hold (or tap the word that is on, right click, wheel, Shift V) opens it. Two states per profile:
//
//	auto   the map's own rule, as before: the fills step back for the photo (--otf), the relief (--rtv), a covering
//	       ground mode, the marks (--bop) and the tree heights' ground (.thg). The slider shows the product, live.
//	hand   exactly the weight the reader set, whatever else is on. Over a covering ground mode the land use then
//	       lies ON the ground sheet (relLift); the tree heights' ground, a second weight on the same fills, goes.
//	       Observed keeps the declared fills under it at .3 of its weight, as in auto.
//
// With a filter over a bare page the slider ends at luMin: at 0 % a cell that passes looks like a veiled one.
// Hash: ;dec=<0–1> and ;obs=<0–1>, only when set by hand. QGIS: neQGSView.lu.
package main

import (
	"math"
	"strconv"
	"strings"
)

const (
	neLUFloor = 0.35 // the least weight under a filter with neither photo nor relief below
	neLUUnder = 0.3  // the declared fills under the observed ones
)

// neLUFlag — "dec=0.4" / "obs=0.6" of a share link.
func neLUFlag(f string) (obs bool, w float64, ok bool) {
	k, v, has := strings.Cut(f, "=")
	if !has || k != "dec" && k != "obs" {
		return
	}
	w, err := strconv.ParseFloat(v, 64)
	if err != nil || !(w >= 0 && w <= 1) {
		return false, 0, false
	}
	return k == "obs", math.Round(w*20) / 20, true
}

const neGlyphLUCSS = `
svg.glyph.lu-m:not(.sgf) .hi .b{opacity:var(--lud,1)}svg.glyph.lu-m:not(.sgf) .hi .ov-obs{opacity:var(--luo,1)}svg.glyph.lu-m:not(.sgf) .hi .thg{opacity:0}svg.glyph.lu-d .hi .b,svg.glyph.lu-d .hi .ov-obs{transition:none!important}
.glyph-view .gv-b{touch-action:manipulation;-webkit-touch-callout:none;-webkit-user-select:none;user-select:none}.glyph-view .gv-b.pop{background:color-mix(in srgb,var(--fg) 7%,transparent)}.glyph-view .gv-b.mn>span{text-decoration:underline dotted 1px;text-underline-offset:.28em}
.gv-op-lu .au{font:inherit;line-height:1;color:var(--mut);background:none;border:1px solid var(--rule);border-radius:3px;padding:.25em .5em;margin:.15em -.1em .15em 0;cursor:pointer;touch-action:manipulation}.gv-op-lu .au:hover{color:var(--fg)}.gv-op-lu .au[aria-pressed=true]{color:var(--fg);border-color:transparent;background:color-mix(in srgb,var(--fg) 10%,transparent)}.gv-op-lu .au:focus-visible{outline:2px solid var(--fg);outline-offset:1px}.gv-op-lu.at input[type=range]{opacity:.6}.gv-op-lu.at input[type=range]:hover,.gv-op-lu.at input[type=range]:focus-visible{opacity:1}
@media(pointer:coarse){.gv-op-lu .au{padding:.6em .8em}}
`

const neGlyphLUHTML = `<div class="gv-op gv-op-lu" role="group" aria-label="land use opacity" hidden><span class="l">opacity</span><input type="range" min="0" max="100" step="5" value="100" aria-label="land use opacity"><span class="v">100 %</span><button type="button" class="au" aria-pressed="true" title="auto: the map sets the weight and steps back for photo, relief and marks">auto</button></div>`

// neGlyphLUJS — runs inside the glyph IIFE, after the relief's modes.
const neGlyphLUJS = `
/* ── the land use's own weight (ne_glyph_lu.go) ── */
var LU_MIN={LU_MIN},LU_UN={LU_UN},lu={ops:{},on:false,k:'',T:0};
function luMin(){return fltActive()&&!ot.on&&!rl.on?LU_MIN:0}
/* the weight by hand of the profile on screen, null = auto */
function luHand(){var o=typeof lu==='object'&&lu?lu.ops[view]:undefined;return o===undefined?null:Math.max(o,luMin())}
function luUp(){return luHand()!==null&&rxCov()}
function luVar(e,p){var m=getComputedStyle(e).getPropertyValue(p).match(/\d*\.?\d+/g);return m?m.reduce(function(a,b){return a*b},1):1}
/* what the map's own rule gives now. Read from the custom properties, not from the opacity: that one is still on its way for .4 s */
function luAuto(){var c=rxCov()?1-rxOp():1;if(!hi.on||!hi.g)return gfFade0()*rxFade();var e=hi.g.querySelector(view==='obs'?'.ov-obs':'.b'),t=hi.tree&&!luHand()&&svg.classList.contains('v-th')&&hi.g.querySelector('.thg');return(e?luVar(e,'--bop')*luVar(e,'--otf')*luVar(e,'--rtv'):1)*c*(t&&luHand()===null?1-(+getComputedStyle(t).opacity||0):1)}
function luNow(){var h=luHand();return h===null?luAuto():h}
function luApply(){var h=luHand(),k=h===null?'':view+h+(rxCov()?'u':'');if(k!==lu.k){lu.k=k;svg.classList.toggle('lu-m',h!==null);if(h!==null){svg.style.setProperty('--luo',h.toFixed(2));svg.style.setProperty('--lud',(view==='obs'?h*LU_UN:h).toFixed(3))}if(hi.g)chgZ();blend()}
 [].forEach.call(gv.querySelectorAll('.gv-b'),function(b){var o=lu.ops[b.dataset.v];b.classList.toggle('mn',o!==undefined);if(o===undefined)b.removeAttribute('aria-description');else b.setAttribute('aria-description','opacity set to '+Math.round(o*100)+' %')});if(luPop.shown())luPop.sync()}
function luSet(v,quiet){if(v===null)delete lu.ops[view];else{v=Math.max(luMin(),Math.min(1,Math.round(v*20)/20));if(quiet){svg.classList.add('lu-d');clearTimeout(lu.T);lu.T=setTimeout(function(){svg.classList.remove('lu-d')},500)}if(lu.ops[view]===v)return;lu.ops[view]=v}luApply();luPop.sync();if(!quiet)luDone()}
function luDone(){dbgLog('land use '+(view||'declared')+' '+(luHand()===null?'auto':luHand()));hiLegend();setHash()}
function luHash(p){[['','dec'],['obs','obs']].forEach(function(x){var o=lu.ops[x[0]];if(o!==undefined)p.push(x[1]+'='+o)})}
/* a link says it all: what it does not name is auto */
function luRead(h){lu.ops={};for(var k in h)lu.ops[k]=Math.max(0,Math.min(1,Math.round(h[k]*20)/20))}
function luLgd(){var h=luHand();return h===null?'':' \u00b7 '+Math.round(h*100)+'\u202f%'}
var luP=fig.querySelector('.gv-op-lu'),luA=luP.querySelector('.au');
var luPop=mkPop({btn:'.gv-b[aria-checked=true]',bs:'.gv-b',hov:450,panel:luP,on:function(b){return!b||b.dataset.v===view},turnOn:function(b){setView(b.dataset.v);luPop(true,0)},get:luNow,set:luSet,min:luMin,
 after:function(R){var a=luHand()===null;R.step=a?'1':'5';luP.classList.toggle('at',a);luA.setAttribute('aria-pressed',a?'true':'false');R.setAttribute('aria-label',(view==='obs'?'observed':'declared')+' land use, opacity');R.setAttribute('aria-valuetext',Math.round(luNow()*100)+' %'+(a?', auto':''))},commit:luDone});
/* auto off = hold the weight the map gives now */
luA.addEventListener('click',function(){luSet(luHand()===null?luAuto():null);luPop(true,coarse?4200:3000)});
luP.querySelector('input').addEventListener('dblclick',function(){luSet(null)});
/* whatever goes on or off beside it: the figure follows, the floor of a filter comes and goes */
new MutationObserver(function(){if(lu.k||luPop.shown())luApply()}).observe(svg,{attributes:true,attributeFilter:['class','style']});
function luKey(){luPop(true,0);luP.querySelector('input').focus({preventScroll:true})}
`

func neGlyphLUPage() string {
	f := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	return strings.NewReplacer("{LU_MIN}", f(neLUFloor), "{LU_UN}", f(neLUUnder)).Replace(neGlyphLUJS)
}
