// ne_glyph_lu.go — the weight of the land use itself: a slider on the words `declared` and `observed`.
//
// Its panel is the one every layer has (ne_glyph_op.go). Two states per profile:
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
svg.glyph.lu-m:not(.sgf) .hi .b{opacity:var(--lud,1)}svg.glyph.lu-m:not(.sgf) .hi .ov-obs{opacity:var(--luo,1)}svg.glyph.lu-m:not(.sgf) .hi .thg{opacity:0}/* the relief blends inside the svg: with that ground gone it met nothing behind the thin land use and painted its own grey, near black on the slopes. The page's colour stands behind it then */svg.glyph.lu-m.rel-up.v-th{background:var(--bg,#fafaf7)}
`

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
function luAuto(){var c=rxCov()?1-rxOp():1;if(!hi.on||!hi.g)return gfVeil()*gfBack()*(view!=='obs'&&(sb.on||cg.on)&&!svg.classList.contains('lu-l')?.14:1);var e=hi.g.querySelector(view==='obs'?'.ov-obs':'.b'),t=hi.tree&&!luHand()&&svg.classList.contains('v-th')&&hi.g.querySelector('.thg');return(e?luVar(e,'--bop')*luVar(e,'--otf')*luVar(e,'--rtv'):1)*c*(t&&luHand()===null?1-(+getComputedStyle(t).opacity||0):1)}
function luNow(){var h=luHand();return h===null?luAuto():h}
function luApply(){var h=luHand(),k=h===null?'':view+h+(rxCov()?'u':'');if(k!==lu.k){lu.k=k;svg.classList.toggle('lu-m',h!==null);if(h!==null){svg.style.setProperty('--luo',h.toFixed(2));svg.style.setProperty('--lud',(view==='obs'?h*LU_UN:h).toFixed(3))}if(hi.g)chgZ();blend()}
 [].forEach.call(gv.querySelectorAll('.gv-b'),function(b){var o=lu.ops[b.dataset.v];b.classList.toggle('mn',o!==undefined);if(o===undefined)b.removeAttribute('aria-description');else b.setAttribute('aria-description','opacity set to '+Math.round(o*100)+' %')})}
function luSet(v,quiet){if(v===null)delete lu.ops[view];else{v=Math.max(luMin(),Math.min(1,Math.round(v*20)/20));if(lu.ops[view]===v)return;lu.ops[view]=v}luApply();opDraw();if(!quiet)opDone('lu')}
function luHash(p){[['','dec'],['obs','obs']].forEach(function(x){var o=lu.ops[x[0]];if(o!==undefined)p.push(x[1]+'='+o)})}
/* a link says it all: what it does not name is auto */
function luRead(h){lu.ops={};for(var k in h)lu.ops[k]=Math.max(0,Math.min(1,Math.round(h[k]*20)/20))}
function luLgd(){var h=luHand();return h===null?'':' \u00b7 '+Math.round(h*100)+'\u202f%'}
/* whatever goes on or off beside it: the figure follows, the floor of a filter comes and goes */
new MutationObserver(function(){if(lu.k)luApply()}).observe(svg,{attributes:true,attributeFilter:['class','style']});
`

func neGlyphLUPage() string {
	f := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	return strings.NewReplacer("{LU_MIN}", f(neLUFloor), "{LU_UN}", f(neLUUnder)).Replace(neGlyphLUJS)
}
