// ne_glyph_op.go — one opacity panel, one set of gestures and one table of automatic weights for every layer.
//
// Tap = on / off. Rest the mouse on a layer that is on, hold, or right-click = the panel: the looks (trees, relief,
// roads) as chips, the slider, `auto`. Holding on walks through the looks; sliding the finger while holding picks a
// look or sets the weight.
//
// auto (the default) = neOpAuto: the weight follows what else is on. A weight by hand stays as set and is all the
// share link carries (;ortho=0.8 ;roads= ;relief= ;dec= ;obs= ;change.op= ;diff.op= ;subsidy.op= ;trees.op=).
// The page and the QGIS project (neQGSViewOf) read the same table.
package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// neOpRule — When: flags joined by + (all of them), alternatives by |; "" always. The first rule that fits counts.
type neOpRule struct {
	When string  `json:"w"`
	Op   float64 `json:"o"`
}

// neOpAuto — flags: photo roads relief cover (a relief mode that hides the land use) trees plain (trees without height
// colours) change diff subsidy near (close in). "photo>" = the photo was switched on AFTER this layer: the order is the
// reader's intent, what came last is what they want to see, the older ones make room. lu = the profile, brought to the
// front by a tap on its word. Roads, names and the shade are reading aids: nothing steps back for them, so there is no
// "roads>". A relief mode's own weight (0 here) is neReliefModes.
var neOpAuto = map[string][]neOpRule{
	"photo":   {{"lu>", 0.35}, {"change>|diff>|subsidy>", 0.65}, {"plain+trees>", 0.6}, {"change|diff|subsidy", 0.8}, {"plain", 0.7}, {"", 0.5}},
	"roads":   {{"cover", 0.55}, {"photo", 0.85}, {"", 0.7}},
	"relief":  {{"cover+photo>", 0.45}, {"cover+photo", 0.7}, {"cover+change>|cover+diff>|cover+subsidy>|cover+trees>|cover+lu>", 0.6}, {"cover", 0}, {"photo", 0.35}, {"", 0.5}},
	"trees":   {{"change>|diff>", 0.6}, {"subsidy>", 0.7}, {"photo>", 0.85}, {"", 1}},
	"change":  {{"near+photo>", 0.6}, {"near+photo", 0.85}, {"trees>|subsidy>|lu>", 0.8}, {"", 1}},
	"diff":    {{"photo>|trees>|change>|subsidy>|lu>", 0.75}, {"", 1}},
	"subsidy": {{"diff>", 0.5}, {"lu>", 0.35}, {"photo>", 0.55}, {"change>|trees>", 0.7}, {"diff", 0.8}, {"", 1}},
	"lu":      {{"subsidy>", 0.3}, {"change>|diff>", 0.4}, {"subsidy|change|diff", 0.85}, {"", 1}}, // far out; close in: --bop
}

// neOpAutoOf — the automatic weight of a layer; seq = the layers in the order they were switched on; base stands in for
// a relief mode's own weight.
func neOpAutoOf(layer string, on map[string]bool, seq []string, base float64) float64 {
	has := func(f string) bool {
		if x, later := strings.CutSuffix(f, ">"); later {
			return slices.Index(seq, x) > slices.Index(seq, layer)
		}
		return f == "" || on[f]
	}
	for _, r := range neOpAuto[layer] {
		for _, alt := range strings.Split(r.When, "|") {
			ok := true
			for _, f := range strings.Split(alt, "+") {
				ok = ok && has(f)
			}
			if ok {
				if r.Op == 0 {
					return base
				}
				return r.Op
			}
		}
	}
	return 1
}

// neOpSeq — the layers of a share link in the order they were switched on: the order of its tokens.
func neOpSeq(share string) (seq []string) {
	if i := strings.IndexByte(share, '#'); i >= 0 {
		share = share[i+1:]
	}
	if s, err := url.PathUnescape(share); err == nil {
		share = s
	}
	for _, t := range strings.Split(strings.ToLower(share), ";") {
		k, val, _ := strings.Cut(strings.TrimSpace(t), "=")
		switch k {
		case "v", "obs", "observed", "declared", "lu":
			if val != "" && k != "v" {
				continue // obs=0.4 is a weight
			}
			k = "lu"
		case "ortho":
			k = "photo"
		case "change", "diff", "subsidy", "trees", "relief", "roads":
		default:
			continue
		}
		if i := slices.Index(seq, k); i >= 0 {
			seq = slices.Delete(seq, i, i+1)
		}
		seq = append(seq, k)
	}
	return seq
}

// neOpFlag — "trees.op=0.4" of a share link.
func neOpFlag(f string) (layer string, op float64, ok bool) {
	k, v, _ := strings.Cut(strings.ToLower(f), "=")
	layer, has := strings.CutSuffix(k, ".op")
	if !has || layer != "change" && layer != "diff" && layer != "subsidy" && layer != "trees" {
		return "", 0, false
	}
	op, err := strconv.ParseFloat(v, 64)
	if err != nil || !(op >= 0.1 && op <= 1) {
		return "", 0, false
	}
	return layer, math.Round(op*20) / 20, true
}

// neOpStr — a weight as QGIS writes it.
func neOpStr(v float64) string { return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64) }

const neGlyphOpCSS = `
/* a profile brought forward over claims or marks (tapped after them) */svg.glyph.glyph.glyph.glyph.glyph.lu-l:not(.v-obs) .hi .b,svg.glyph.glyph.glyph.glyph.glyph.lu-l.v-obs .hi .ov-obs{--bop:.8}
.glyph-view .gv-t,.glyph-view .gv-b{touch-action:manipulation;-webkit-touch-callout:none;-webkit-user-select:none;user-select:none}.glyph-view .gv-b.pop{background:color-mix(in srgb,var(--fg) 7%,transparent)}
/* a weight by hand: the mark under the button is dotted */.glyph-view .gv-b.mn>span{text-decoration:underline dotted 1px;text-underline-offset:.28em}.glyph-view .gv-t.mn[aria-pressed=true]::after{border-bottom-style:dotted;border-radius:0;opacity:1}
.gv-op{display:block;box-sizing:border-box;width:max-content;max-width:min(calc(100vw - 12px),26em);padding:.3em .5em .25em .6em;box-shadow:0 1px 6px rgba(0,0,0,.08)}.gv-op.on{opacity:1/* what lies under it is bar and map: nothing shines through the words */}.gv-op .ln{display:flex;align-items:center;gap:.5em}.gv-op .ln input[type=range]{flex:1 1 8em;min-width:4em}
.gv-op .ms{display:flex;gap:.15em;margin:0 -.2em .1em -.3em}.gv-op .ms button{position:relative;flex:1 1 auto;min-width:0;font:inherit;line-height:1;color:var(--mut);background:none;border:0;border-radius:3px;padding:.4em .5em;cursor:pointer;touch-action:none;white-space:nowrap}
.gv-op .ms i{position:relative;display:block;height:5px;margin:0 0 .4em;border-radius:1px;background:var(--sw);opacity:.7}.gv-op .ms button:hover,.gv-op .ms button.ov{color:var(--fg)}.gv-op .ms button.ov{background:color-mix(in srgb,var(--fg) 5%,transparent)}.gv-op .ms button[aria-checked=true]{color:var(--fg);background:color-mix(in srgb,var(--fg) 8%,transparent)}.gv-op .ms button[aria-checked=true] i,.gv-op .ms button.ov i,.gv-op .ms button.nx i{opacity:1}
/* the finger is still down: a line runs in under the look that comes next */.gv-op .ms i::after{content:"";position:absolute;left:0;right:0;bottom:-3px;height:1.5px;border-radius:1px;background:var(--fg);transform:scaleX(0);transform-origin:0 50%}.gv-op .ms button.nx i::after{animation:opRun var(--ot,.85s) linear both}@keyframes opRun{to{transform:scaleX(1)}}
.gv-op .ms button:focus-visible,.gv-op .au:focus-visible{outline:2px solid var(--fg);outline-offset:-2px}
.gv-op .au{font:inherit;line-height:1;color:var(--mut);background:none;border:1px solid var(--rule);border-radius:3px;padding:.25em .5em;margin:.1em -.15em .1em 0;cursor:pointer;touch-action:manipulation}.gv-op .au:hover{color:var(--fg)}.gv-op .au[aria-pressed=true]{color:var(--fg);border-color:transparent;background:color-mix(in srgb,var(--fg) 9%,transparent)}
.gv-op.at input[type=range]{opacity:.55}.gv-op.at input[type=range]:hover,.gv-op.at input[type=range]:focus-visible,.gv-op.dr input[type=range]{opacity:1}
@media(pointer:coarse){.gv-op{padding:.45em .7em}.gv-op .ms button{padding:.75em .6em}.gv-op .ms i{height:6px}.gv-op .au{padding:.7em .85em}.gv-op .ln input[type=range]{flex-basis:9em}}@media(max-width:374px){.gv-op .l{display:none}.gv-op .ms{gap:0}.gv-op .ms button{padding-left:.35em;padding-right:.35em}}
@media(prefers-reduced-motion:reduce){.gv-op .ms button.nx i::after{animation-timing-function:steps(1,end)}}
/* the weights themselves; a class only while one is not 1, so nothing is spent on the usual case */
svg.glyph.op-c .hi .ov-chg{opacity:var(--opc)}svg.glyph .dt .c,svg.glyph .dt .ca,svg.glyph .hx .c,svg.glyph .hx .ca{opacity:calc(var(--opc,1)*var(--gm,1))}svg.glyph.v-chg .dt .ch{opacity:calc(.1*var(--opc,1)*var(--gm,1))}
svg.glyph.op-d .hi .ov-dif{opacity:var(--opd)}
svg.glyph.op-s .hi .ov-sub,svg.glyph.op-s .hi .ov-subc{opacity:var(--ops)}svg.glyph .hx .s{opacity:calc(var(--ops,1)*var(--gm,1))}svg.glyph .dt .s{stroke-opacity:calc(var(--ops,1)*var(--gm,1))}
/* far out every layer has its own weight: --gl the profile, --gm the marks above it, --gf the filter's veil (blend) */
svg.glyph .dt .h,svg.glyph .dt .n,svg.glyph .dt .o,svg.glyph .dt .e{stroke-opacity:var(--gl,1)}svg.glyph .hx .h,svg.glyph .hx .n,svg.glyph .hx .o{opacity:var(--gl,1)}svg.glyph .hx .e{opacity:calc(.4*var(--gl,1))}svg.glyph .dt .fv{stroke-opacity:var(--gf,1)}svg.glyph .hx .fv{opacity:var(--gf,1)}
svg.glyph.op-t .hi .ov-trs>[data-lod]{opacity:calc(.6*var(--opt))}svg.glyph.op-t.v-th .hi .ov-trs>[data-lod]{opacity:var(--opt)}svg.glyph.op-t.v-th.v-ortho .hi .ov-trs>[data-lod]{opacity:calc(.86*var(--opt))}svg.glyph.op-t .hi .ov-tree>[data-lod]>.sh{opacity:calc(.843*var(--opt))}.glyph-main svg.glyph.op-t~canvas.glyph-ap.on{opacity:var(--opt)}
svg.glyph.lu-d .hi .ov,svg.glyph.lu-d .hi .b,svg.glyph.lu-d .ov-rel,svg.glyph.lu-d .ov-col,svg.glyph.lu-d .ov-ortho,svg.glyph.lu-d~canvas.glyph-ap{transition:none!important}
`

// neOpLook — one chip: value, word, swatch (a CSS background), what it shows.
type neOpLook struct{ M, Word, Sw, Title string }

// neGlyphOpPanel — the panel of one layer: looks (if it has any), slider, figure, auto.
func neGlyphOpPanel(key, class, name string, min int, looks []neOpLook) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<div class="gv-op gv-op-%s" data-op="%s" role="group" aria-label="%s" hidden>`, class, key, name)
	if len(looks) > 0 {
		fmt.Fprintf(&b, `<span class="ms" role="radiogroup" aria-label="%s, look">`, name)
		for i, l := range looks {
			fmt.Fprintf(&b, `<button type="button" role="radio" aria-checked="%v" data-m="%s" title="%s" style="--sw:%s"><i aria-hidden="true"></i>%s</button>`, i == 0, l.M, l.Title, l.Sw, l.Word)
		}
		b.WriteString(`</span>`)
	}
	fmt.Fprintf(&b, `<span class="ln"><span class="l">opacity</span><input type="range" min="%d" max="100" step="5" value="100" aria-label="%s, opacity"><span class="v">100 %%</span><button type="button" class="au" aria-pressed="true" title="auto: the map sets the opacity to suit what else is on; what you switched on last stands out">auto</button></span></div>`, min, name)
	return b.String()
}

func neGlyphOpHTML() string {
	const line = "linear-gradient(var(--fg),var(--fg)) 0 0/100% 1.5px no-repeat"
	const word = "repeating-linear-gradient(90deg,var(--fg) 0 .35em,transparent .35em .5em,var(--fg) .5em 1.15em,transparent 1.15em 1.3em) 0 100%/100% 2px no-repeat"
	return neGlyphOpPanel("lu", "lu", "land use", 0, nil) +
		neGlyphOpPanel("change", "chg", "change", 10, nil) +
		neGlyphOpPanel("diff", "dif", "diff", 10, nil) +
		neGlyphOpPanel("subsidy", "sub", "subsidy claims", 10, nil) +
		neGlyphOpPanel("trees", "tr", "trees", 10, []neOpLook{
			{"0", "crowns", "linear-gradient(90deg,#b5d6a4,#5f9e58,#2c6b3f)", "greener = taller, each crown at its real size ( h, m back to it )"},
			{"1", "heights", "linear-gradient(90deg,var(--thg))", "the height of every tree in colour ( h )"},
			{"2", "mosaic", "linear-gradient(90deg,var(--hmg))", "how even or mixed the heights of neighbours are ( m )"},
		}) +
		neGlyphOpPanel("relief", "rl", "relief", 10, neGlyphRelXLooks()) +
		neGlyphOpPanel("photo", "ot", "photo", 10, nil) +
		neGlyphOpPanel("roads", "rd", "roads and names", 10, []neOpLook{
			{"r", "roads", line, "roads and rail, darker the more remote"},
			{"b", "roads + names", line + "," + word, "roads with the names of places, summits and waters"},
			{"n", "names", word, "the names alone"},
		})
}

func neGlyphOpPage() string {
	r, _ := json.Marshal(neOpAuto)
	return strings.Replace(neGlyphOpJS, "{OP_RULES}", string(r), 1)
}

// neGlyphOpJS — runs inside the glyph IIFE, after the land use's weight and the relief's modes.
const neGlyphOpJS = `
/* ── opacity, looks and gestures of every layer (ne_glyph_op.go) ── */
var OP_RULES={OP_RULES},OP_HOLD=450,OP_REST=600,OP_NEXT=180/* the pointer comes from another panel */,OP_STEP=[1150,850],
 op={h:{},seq:[],vw:view,lu:1,v:{change:1,diff:1,subsidy:1,trees:1},k:'',cur:null,b:null,why:'',T:0,hd:0,p:null,up:0,rT:0,rb:null,rx:0,ry:0,off:0,pt:'mouse'};
/* what else is on; m = a relief mode other than the one shown */
function opFlags(m){return{photo:ot.on,roads:rd.on,relief:rl.on,cover:(m===undefined?rl.on&&rx.m!=='':m!==''),trees:hi.tree,plain:hi.tree&&!thOp(),change:cg.on,diff:df.on,subsidy:sb.on,near:svg.classList.contains('z-nr'),seq:opSeq()}}
/* the same reading as neOpAutoOf; x> = x was switched on after this layer */
function opRule(k,F,base){var R=OP_RULES[k]||[],S=F.seq,i;function has(f){return f===''||(f.slice(-1)==='>'?S.indexOf(f.slice(0,-1))>S.indexOf(k):F[f])}for(i=0;i<R.length;i++)if(R[i].w.split('|').some(function(a){return a.split('+').every(has)}))return R[i].o||base;return 1}
/* the order the reader switched things on in, oldest first. Off = forgotten, on again = the newest; a tap on a profile's word brings the land use forward */
var OP_TOK={v:'lu',change:'change',diff:'diff',trees:'trees',relief:'relief',ortho:'photo',roads:'roads',subsidy:'subsidy'};
function opSeq(){var F={change:cg.on,diff:df.on,trees:hi.tree,relief:rl.on,photo:ot.on,roads:rd.on,subsidy:sb.on},k;op.seq=op.seq.filter(function(x){return x==='lu'||F[x]});if(op.vw!==view){op.vw=view;op.seq=op.seq.filter(function(x){return x!=='lu'}).concat('lu')}for(k in F)if(F[k]&&op.seq.indexOf(k)<0)op.seq.push(k);return op.seq}
function opTokK(x){var k=x.replace(/=.*$/,'').toLowerCase();if(k==='observed'||k==='declared'||k==='lu'||x.toLowerCase()==='obs')return'lu';return x==='ortho=0'?undefined:OP_TOK[k]}
/* a link carries the order in the order of its tokens: read … */
function opOrder(t){var o=[];t.forEach(function(x){var k=opTokK(x);if(!k)return;o=o.filter(function(y){return y!==k});o.push(k)});opSeq();op.vw=view;op.seq=op.seq.filter(function(k){return k!=='lu'&&o.indexOf(k)<0}).concat(o);op.k='';opSync()}
/* … and written: the layer tokens change places among themselves, everything else stays where it was. The declared profile needs a word only when it was brought forward */
function opOrdTok(p){if(!op.ok)return p;var S=opSeq(),at=[],t=[];if(!view&&S.indexOf('lu')>0)p.push('v=lu');p.forEach(function(x,i){if(opTokK(x)){at.push(i);t.push(x)}});t.map(function(x,i){return[S.indexOf(opTokK(x)),i,x]}).sort(function(a,b){return a[0]-b[0]||a[1]-b[1]}).forEach(function(e,i){p[at[i]]=e[2]});return p}
function opRound(v,lo){return Math.max(lo===undefined?.1:lo,Math.min(1,Math.round(v*20)/20))}
/* every layer, one shape: b its button, on / turn, hand (null = auto), now (what is on screen), set(v|null,quiet), look / looks / pick where it has any, key */
var OPL={
 lu:{b:'.gv-b[aria-checked=true]',n:function(){return(view==='obs'?'observed':'declared')+' land use'},on:function(b){return!b||b.dataset.v===view},turn:function(b){if(b)setView(b.dataset.v)},hand:luHand,now:luNow,set:luSet,min:luMin,key:'v'},
 change:{b:'.gv-chg',on:function(){return cg.on},turn:function(){setChg(true)},c:'op-c',v:'--opc',key:'c'},
 diff:{b:'.gv-dif',on:function(){return df.on},turn:function(){setDif(true)},c:'op-d',v:'--opd',key:'d',av:'diff'},
 subsidy:{b:'.gv-sub',on:function(){return sb.on},turn:function(){setSub(true)},c:'op-s',v:'--ops',key:'s'},
 trees:{b:'.gv-tree',on:function(){return hi.tree},turn:function(){setTree(true)},c:'op-t',v:'--opt',key:'t',av:'trees',looks:['0','1','2'],look:function(){return hmOn()?'2':thOn()?'1':'0'},pick:function(m,q){setTreeC(+m,q)}},
 relief:{b:'.gv-relief',on:function(){return rl.on},turn:function(){setRelief(true)},hand:function(){return rx.ops[rx.m]===undefined?null:rx.ops[rx.m]},now:function(){return rxOp()},set:function(v,q){setReliefOp(v,q)},key:'r',av:'relief',looks:RX_M,look:function(){return rx.m},pick:function(m,q){setReliefMode(m,q)}},
 photo:{b:'.gv-ortho',on:function(){return ot.on},turn:function(){setOrtho(true)},hand:function(){return ot.hd},now:function(){return ot.op},set:function(v,q){setOrthoOp(v,q)},key:'o',av:'ortho'},
 roads:{b:'.gv-rd',on:function(){return rd.on||tn.on},turn:function(){rdTap()},hand:function(){return rd.hd},now:function(){return rd.op},set:function(v,q){setRoadsOp(v,q)},key:'w',av:'roads',looks:['r','b','n'],look:rdLook,pick:rdPick}};
Object.keys(OPL).forEach(function(k){var L=OPL[k];L.k=k;L.P=fig.querySelector('.gv-op[data-op="'+k+'"]');L.R=L.P.querySelector('input');L.A=L.P.querySelector('.au');L.V=L.P.querySelector('.v');L.M=[].slice.call(L.P.querySelectorAll('.ms button'));if(L.hand)return;
 L.hand=function(){return op.h[k]===undefined?null:op.h[k]};L.now=function(){return op.v[k]};L.set=function(v,q){if(v===null)delete op.h[k];else op.h[k]=opRound(v);opPut(k,v===null?opRule(k,opFlags()):op.h[k]);opMark(L);if(!q)opDone(k)}});
function opPut(k,v){if(op.v[k]===v)return;op.v[k]=v;var L=OPL[k];main.style.setProperty(L.v,v);svg.classList.toggle(L.c,v!==1);if(k==='trees')blend()}
/* something was switched on or off beside a layer: whatever is on auto follows. Cheap to ask: the same company again does nothing */
function opSync(){if(!op.ok)return;var F=opFlags(),K='',k;for(k in F)K+=F[k]?1:0;K+=rx.m+view+F.seq;if(K===op.k)return;op.k=K;var M=['change','diff','subsidy'].filter(function(x){return F[x]});op.lu=opRule('lu',F);svg.classList.toggle('lu-l',M.length>0&&F.seq.indexOf('lu')>=0&&M.every(function(x){return F.seq.indexOf(x)<F.seq.indexOf('lu')}));if(ot.hd===null&&(k=opRule('photo',F))!==ot.op){ot.op=k;otApply()}if(rd.hd===null&&(k=opRule('roads',F))!==rd.op){rd.op=k;rdApply()}if(rl.on)rxApply();for(k in op.v)if(op.h[k]===undefined)opPut(k,opRule(k,F));blend();if(op.cur){if(!OPL[op.cur].on())opClose();else opDraw()}}
/* a finger on the slider: no easing behind it */
function opLive(){svg.classList.add('lu-d');clearTimeout(op.hd);op.hd=setTimeout(function(){svg.classList.remove('lu-d')},500)}
function opSet(k,v,q){if(q)opLive();OPL[k].set(v,q);opMark(OPL[k]);opDraw()}
function opDone(k){var L=OPL[k],h=L.hand();dbgLog('opacity '+k+' '+(h===null?'auto':h));hiLegend();setHash()}
/* the button shows a weight by hand, seen and said */
function opMark(L){if(L.k==='lu')return;var b=gv.querySelector(L.b),h=L.hand();if(!b)return;b.classList.toggle('mn',h!==null);if(h===null)b.removeAttribute('aria-description');else b.setAttribute('aria-description','opacity set to '+Math.round(h*100)+' %')}
/* links: only what was set by hand */
function opTok(p,k){if(op.h[k]!==undefined)p.push(k+'.op='+op.h[k])}
function opRead(h){for(var k in op.v)OPL[k].set(h[k]===undefined?null:h[k],true)}
/* ── the panel ── */
function opDraw(){var L=OPL[op.cur];if(!L)return;var v=L.now(),a=L.hand()===null,lo=L.min?L.min():.1,m=L.look&&L.look(),n=L.n?L.n():L.P.getAttribute('aria-label'),s=Math.round(v*100);L.R.min=String(Math.round(lo*100));L.R.step=a?'1':'5';L.R.value=String(s);L.R.style.setProperty('--p',(Math.max(0,v-lo)/(1-lo)*100).toFixed(1)+'%');L.R.setAttribute('aria-label',n+', opacity');L.R.setAttribute('aria-valuetext',s+' %'+(a?', auto':''));L.V.textContent=s+'\u202f%';L.P.classList.toggle('at',a);L.A.setAttribute('aria-pressed',a?'true':'false');L.M.forEach(function(b){var c=b.dataset.m===m;b.setAttribute('aria-checked',c?'true':'false');b.tabIndex=c?0:-1})}
function opPlace(){var P=OPL[op.cur].P,b=op.b,sr=P.parentNode.getBoundingClientRect(),br=b.getBoundingClientRect(),pw=P.offsetWidth||140,vw=document.documentElement.clientWidth||window.innerWidth,cx=br.left+br.width/2-sr.left,lo=6-sr.left,hx=Math.max(lo,vw-6-pw-sr.left),l=Math.max(lo,Math.min(hx,cx-pw/2));P.style.left=l+'px';P.style.bottom=(sr.bottom-br.top+4)+'px';/* above the button's own row: the bar wraps on phones */P.style.setProperty('--ax',Math.max(8,Math.min(pw-8,cx-l))+'px')}
/* why: tap (leaves by itself after ms) · rest (leaves with the pointer) · hold, menu, key (stay until the reader goes on) */
function opOpen(k,why,ms){var L=OPL[k],b=gv.querySelector(L.b);clearTimeout(op.T);clearTimeout(op.rT);if(!b||!L.on())return;if(op.cur&&op.cur!==k)opClose();if(op.b&&op.b!==b)op.b.classList.remove('pop');op.cur=k;op.b=b;op.why=why;clearTimeout(L.T);opDraw();L.P.hidden=false;opPlace();b.classList.add('pop');if(tt.classList.contains('up'))ttHide();requestAnimationFrame(function(){if(op.cur===k)L.P.classList.add('on')});if(ms)opLater(ms)}
function opClose(){clearTimeout(op.T);var L=OPL[op.cur];if(!L)return;if(L.P.contains(document.activeElement))main.focus({preventScroll:true});op.cur=null;op.off=Date.now();if(op.b)op.b.classList.remove('pop');op.b=null;L.P.classList.remove('on','dr');clearTimeout(L.T);L.T=setTimeout(function(){if(op.cur!==L.k)L.P.hidden=true},200)}
function opHeld(){var L=OPL[op.cur];return!!(op.p||L&&(L.drag||!coarse&&(L.P.matches(':hover')||op.why==='key'&&L.P.contains(document.activeElement))||op.why==='rest'&&op.b&&op.b.matches(':hover')))}
function opLater(ms){clearTimeout(op.T);op.T=setTimeout(function(){if(!op.cur)return;if(opHeld()){opLater(ms);return}opClose()},ms)}
function opStay(){return coarse?4200:1300}
/* the next look, from the key, shift-click or a held finger */
function opNext(k){var L=OPL[k],l=L.looks;if(!l)return;var m=l[(l.indexOf(L.look())+1)%l.length];L.pick(m);opDraw();return m}
function opKey(k){var L=OPL[k],b=gv.querySelector(L.b);if(!b)return;if(!L.on()){if(L.av&&b.classList.contains('off')){availHint(L.av);return}L.turn(b)}else if(L.looks)opNext(k);opOpen(k,'key');L.R.focus({preventScroll:true})}
function luKey(){opKey('lu')}
/* a tap turned a layer on: a finger sees the panel for a moment, a mouse by resting where it is */
function opTapped(k){if(!OPL[k].on()){if(op.cur===k)opClose();return}if(op.pt!=='mouse')opOpen(k,'tap',3600);else setTimeout(function(){/* the chart pushed the bar away from under the pointer: the panel comes to the button by itself */var b=gv.querySelector(OPL[k].b);if(b&&!op.cur&&OPL[k].on()&&!b.matches(':hover'))opOpen(k,'tap',2600)},400)}
function opOf(b){if(!b)return null;if(b.classList.contains('gv-b'))return'lu';for(var k in OPL)if(k!=='lu'&&b.matches(OPL[k].b))return k;return null}
function opBuzz(v){try{if(navigator.vibrate)navigator.vibrate(v)}catch(e){}}
/* ── the button: hold, hold on, slide ── */
(function(){
 function run(p){var L=OPL[p.k],l=L.looks;clearTimeout(p.t);L.M.forEach(function(b){b.classList.remove('nx')});if(!l||p.n>=l.length||p.mode)return;var m=l[(l.indexOf(L.look())+1)%l.length],ms=OP_STEP[p.n?1:0];L.M.forEach(function(b){if(b.dataset.m===m){b.style.setProperty('--ot',ms+'ms');b.classList.add('nx')}});p.t=setTimeout(function(){p.n++;opNext(p.k);opBuzz(p.n>1?[10,45,16]:12);run(p)},ms)}
 function open(p){var L=OPL[p.k];p.held=true;clearTimeout(op.rT);try{p.b.setPointerCapture(p.id)}catch(e){}if(p.k==='trees')th.dn=true/* the finger may be on its way to another look: tiles are ordered when it lifts */;if(!L.on(p.b))L.turn(p.b);opBuzz(10);opOpen(p.k,'hold');if(!L.on())return;p.v0=L.now();p.x0=p.x;p.y0=p.y;run(p)}
 function chip(L,x,y){var e=document.elementFromPoint(x,y);e=e&&e.closest?e.closest('.ms button'):null;return e&&L.P.contains(e)?e:null}
 function end(go){var p=op.p;if(!p)return;op.p=null;clearTimeout(p.t);if(!p.held)return;op.up=Date.now();var L=OPL[p.k];L.M.forEach(function(b){b.classList.remove('nx','ov')});L.P.classList.remove('dr');if(go&&p.c&&p.mode==='c'&&L.look()!==p.c.dataset.m){L.pick(p.c.dataset.m);opBuzz(8);opDraw()}if(p.mode==='v'){opDone(p.k);opDraw()}if(p.k==='trees'){th.dn=false;if(th.dq){th.dq=false;if(hi.on)hiView(true)}}if(p.pt==='mouse')opLater(2600)}
 gv.addEventListener('pointerdown',function(e){op.pt=e.pointerType||'mouse';end();var b=e.target.closest('.gv-t,.gv-b'),k=opOf(b);if(!k||e.button||e.isPrimary===false||e.shiftKey||e.altKey||e.ctrlKey||b.classList.contains('off'))return;clearTimeout(op.rT);var p=op.p={id:e.pointerId,b:b,k:k,x:e.clientX,y:e.clientY,n:0,pt:op.pt};p.t=setTimeout(function(){open(p)},OP_HOLD)});
 gv.addEventListener('pointermove',function(e){var p=op.p;if(!p||e.pointerId!==p.id)return;var x=e.clientX,y=e.clientY;if(!p.held){if(Math.hypot(x-p.x,y-p.y)>10)end();return}var L=OPL[p.k];if(!L.on())return;var dx=x-p.x0,dy=y-p.y0;
  var c=chip(L,x,y);if(p.mode==='v'&&c){/* the slider was only on the way up to the looks: its figure goes back */p.mode='c';p.sx=null;L.set(p.h0,true);opMark(L);opDraw();L.P.classList.remove('dr')}if(p.mode!=='v'){if(c!==p.c){if(p.c)p.c.classList.remove('ov');p.c=c;if(c){p.mode='c';run(p);c.classList.add('ov');opBuzz(5)}}if(c)return;
   var r=L.R.getBoundingClientRect(),on=y>r.top-6&&y<r.bottom+6&&x>r.left-4&&x<r.right+4;if(!on)p.sx=null;else if(p.sx==null){p.sx=x;p.sy=y}/* on the slider: a sideways move takes it, a crossing does not */if(on&&(Math.abs(x-p.sx)<12||Math.abs(x-p.sx)<1.5*Math.abs(y-p.sy))){if(!p.mode){p.mode='m';run(p)}return}if(!on&&(p.mode==='c'||Math.abs(dx)<14||Math.abs(dx)<1.5*Math.abs(dy))){if(!p.mode&&Math.hypot(dx,dy)>14){p.mode='m';run(p)}return}
   p.mode='v';p.h0=L.hand();p.abs=on;p.w=r.width;p.x0=on?r.left:x;p.v0=L.now();L.P.classList.add('dr');run(p)}
  var lo=L.min?L.min():.1,v=p.abs?lo+(x-p.x0)/p.w*(1-lo):p.v0+(x-p.x0)/p.w*(1-lo);v=opRound(v,lo);if(v!==L.now()||L.hand()===null)opSet(p.k,v,true)});
 gv.addEventListener('pointerup',function(e){if(op.p&&op.p.id===e.pointerId)end(true)});gv.addEventListener('pointercancel',function(e){if(op.p&&op.p.id===e.pointerId)end()});gv.addEventListener('lostpointercapture',function(e){if(op.p&&op.p.held&&op.p.id===e.pointerId)end()});
 /* the page must not scroll away under a held finger */gv.addEventListener('touchmove',function(e){if(op.p&&op.p.held&&e.cancelable)e.preventDefault()},{passive:false});
 gv.addEventListener('contextmenu',function(e){var b=e.target.closest('.gv-t,.gv-b'),k=opOf(b);if(!b)return;e.preventDefault();if(!k||op.p&&op.p.pt!=='mouse'||Date.now()-op.up<700||op.pt!=='mouse'||b.classList.contains('off'))return;end();if(!OPL[k].on(b))OPL[k].turn(b);opOpen(k,'menu',2600)});
 /* before the bar's own click: the click that ends a hold is none; shift = the next look, alt on the trees = the mosaic */gv.addEventListener('click',function(e){if(op.up&&Date.now()-op.up<700){op.up=0;e.stopImmediatePropagation();e.preventDefault();return}var b=e.target.closest('.gv-t,.gv-b'),k=opOf(b);if(!k||b.classList.contains('off')||!e.shiftKey&&!e.altKey)return;e.stopImmediatePropagation();e.preventDefault();if(e.altKey&&k==='trees')hmFlip();else if(!OPL[k].on(b))OPL[k].turn(b);else opNext(k);opOpen(k,'menu',2600)},true);
 /* ── a mouse at rest on a layer that is on. Moving on starts the wait anew; from panel to panel it is short ── */
 function rest(b,k){clearTimeout(op.rT);op.rT=setTimeout(function(){if(!op.p&&b.matches(':hover')&&OPL[k].on(b)&&!b.classList.contains('off')&&!(op.cur===k&&op.b===b))opOpen(k,'rest')},op.cur||Date.now()-op.off<300?OP_NEXT:OP_REST)}
 gv.addEventListener('pointermove',function(e){if(e.pointerType!=='mouse'||e.buttons||op.p)return;var b=e.target.closest('.gv-t,.gv-b'),k=opOf(b);if(!k){clearTimeout(op.rT);op.rb=null;return}if(op.cur===k&&op.b===b){clearTimeout(op.rT);return}if(b===op.rb&&Math.hypot(e.clientX-op.rx,e.clientY-op.ry)<4)return;op.rb=b;op.rx=e.clientX;op.ry=e.clientY;if(OPL[k].on(b))rest(b,k);else clearTimeout(op.rT)});
 gv.addEventListener('click',function(e){var b=e.target.closest('.gv-t,.gv-b'),k=opOf(b);if(k&&e.detail&&op.pt==='mouse')setTimeout(function(){if(!op.cur&&OPL[k].on(b)&&b.matches(':hover'))rest(b,k)},0)});
 gv.addEventListener('pointerout',function(e){if(e.pointerType!=='mouse'||op.p)return;var b=e.target.closest('.gv-t,.gv-b');if(!b||e.relatedTarget&&b.contains(e.relatedTarget))return;clearTimeout(op.rT);op.rb=null;if(op.cur&&op.b===b)opLater(op.why==='rest'?320:900)});
 /* the wheel sets the weight of the panel that is open; else it scrolls the page */
 function wheel(e){var L=OPL[op.cur];if(!L||e.ctrlKey||!L.P.contains(e.target)&&!(op.b&&op.b.contains(e.target)))return;e.preventDefault();if(!e.deltaY)return;opSet(op.cur,opRound(L.now()+(e.deltaY<0?.05:-.05),L.min?L.min():.1),true);clearTimeout(L.wT);L.wT=setTimeout(function(){opDone(L.k)},400)}
 gv.addEventListener('wheel',wheel,{passive:false});
 /* ── the panel's own controls ── */
 Object.keys(OPL).forEach(function(k){var L=OPL[k],P=L.P,R=L.R;['pointerdown','pointerup','pointermove','dblclick','touchstart','click'].forEach(function(t){P.addEventListener(t,function(e){e.stopPropagation()},{passive:t==='touchstart'})});P.addEventListener('wheel',function(e){e.stopPropagation();wheel(e)},{passive:false});
  P.addEventListener('pointerenter',function(){clearTimeout(op.T);clearTimeout(op.rT)});P.addEventListener('pointerleave',function(e){if(e.pointerType==='mouse'&&op.cur===k&&!L.drag)opLater(op.why==='rest'?450:opStay())});
  R.addEventListener('pointerdown',function(){L.drag=true;clearTimeout(op.T);P.classList.add('dr')});['pointerup','pointercancel'].forEach(function(t){R.addEventListener(t,function(){L.drag=false;P.classList.remove('dr')})});
  /* under auto the slider has the map's own figure, to the per cent; the hand's go by fives */R.addEventListener('input',function(){clearTimeout(op.T);opSet(k,opRound(+R.value/100,L.min?L.min():.1),true)});R.addEventListener('change',function(){L.drag=false;opDone(k);opLater(opStay())});R.addEventListener('dblclick',function(){opSet(k,null)});
  L.A.addEventListener('click',function(){opSet(k,L.hand()===null?opRound(L.now(),L.min?L.min():.1):null);opLater(opStay())});
  L.M.forEach(function(b,i){b.addEventListener('click',function(){L.pick(b.dataset.m);opDraw();opLater(opStay())});b.addEventListener('keydown',function(e){var d={ArrowRight:1,ArrowDown:1,ArrowLeft:-1,ArrowUp:-1}[e.key];if(!d)return;e.preventDefault();var n=L.M[(i+d+L.M.length)%L.M.length];L.pick(n.dataset.m);opDraw();n.focus()})});
  P.addEventListener('keydown',function(e){op.why='key';clearTimeout(op.T);var st={ArrowRight:.05,ArrowUp:.05,ArrowLeft:-.05,ArrowDown:-.05}[e.key];if(e.target===R&&st){/* by fives, from auto too */e.preventDefault();opSet(k,opRound(L.now()+st,L.min?L.min():.1),true);clearTimeout(L.wT);L.wT=setTimeout(function(){opDone(k)},400)}else if(e.key==='Escape'){e.preventDefault();opClose()}else if(e.shiftKey&&e.key.toLowerCase()===L.key&&L.looks){e.preventDefault();opNext(k)}e.stopPropagation()});
  P.addEventListener('focusout',function(){if(op.cur===k&&op.why==='key')opLater(900)})});
 document.addEventListener('pointerdown',function(e){var L=OPL[op.cur];if(L&&!L.P.contains(e.target)&&!(op.b&&op.b.contains(e.target)))opClose()},true);
 document.addEventListener('keydown',function(e){if(e.key==='Escape'&&op.cur){e.stopPropagation();e.preventDefault();opClose()}},true);
 window.addEventListener('resize',function(){if(op.cur)opClose()});
 new MutationObserver(function(){opSync();if(op.cur==='lu')opDraw()}).observe(svg,{attributes:true,attributeFilter:['class']})})();
op.ok=true;if(op.want){opOrder(op.want);op.want=null}else opSync();
`
