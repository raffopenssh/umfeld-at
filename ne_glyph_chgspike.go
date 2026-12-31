package main

// Change spikes — large contiguous change, to be spotted from far.
//
// The overview's dots say how MUCH changed inside a res-7 cell; a hundred scattered slivers and one
// gravel pit of the same count are the same dot. A spike (the sign the tree stands use, ne_glyph_hot.go)
// marks a CLUSTER: res-12 cells with confirmed change that touch each other, each of them having moved
// ≥ 10 % of its area to a man-made use — structure, built, road, other (forest, grassland, alpine, water are the
// land moving by itself or a re-survey: not what a reader scans for). One hairline needle per cluster of ≥ neGlyphBigMin cells,
// at its centroid, height ∝ cells; quiet by design: nothing else on the map changes.
//
// Server: neGlyphBigOf (pure → TestGlyphChgSpike), called by neGlyphBuild, rides the page as
// data-cs (neGlyphBigJSON, ~30 bytes a cluster, no request, no disk) — the per (pass, day) split is what lets the time strip and its
// play count the cluster inside the window exactly like the dots (tlHas), so a spike rises as the
// window reaches the days its cells were confirmed.
// Client: csPaint (hooked in blend() and tlPaint()): screen-constant size at every zoom — close in the
// spike stands on the piece it names.

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/uber/h3-go/v4"
)

const (
	neGlyphBigMin   = 50 // res-12 cells (≈ 1.5 ha) a cluster needs for a spike
	neGlyphBigRoad  = 6  // index of "road" in neGroupNames
	neGlyphBigOther = 8  // "other": pits, quarries, landfills, yards
)

// neGlyphBigCell — one confirmed changed cell as the cluster pass sees it.
type neGlyphBigCell struct {
	Pass int
	Day  string // day of the latest confirmed delta
	G    int    // dominant gain (index into neGroupNames)
	M2   int    // m² that went to man-made use inside the cell — real area, as the cards give it
}

type neGlyphBigPart struct {
	Pass int
	Day  string
	N    int
	M2   int
}

type neGlyphBig struct {
	Lon, Lat float64
	N        int
	G        int              // what most of its cells went to
	Parts    []neGlyphBigPart // by (pass, day), ascending
}

// neGlyphBigQualifies — the cell went to a man-made use: its gains in structure, built, road and other (pits, quarries, landfills) together
// are ≥ 10 % of the cell and no other group gained more. g = the largest of them (structure counts
// as built: a hall and its yard are one piece), m2 = the man-made gain. Everything else — forest, grassland,
// alpine, water, arable — is the land moving by itself or being re-surveyed, not what a spike is for.
func neGlyphBigQualifies(dlu [9]int, areaM2 float64) (g, m2 int, ok bool) {
	g, top := 1, 0
	for i, d := range dlu {
		if d <= 0 {
			continue
		}
		switch i {
		case 0, 1, neGlyphBigRoad, neGlyphBigOther:
			m2 += d
		default:
			if d > top {
				top = d
			}
		}
	}
	for _, i := range []int{neGlyphBigRoad, neGlyphBigOther} {
		if b := dlu[0] + dlu[1]; dlu[i] > b && (g == 1 || dlu[i] > dlu[g]) {
			g = i
		}
	}
	return g, m2, m2 > 0 && m2 >= top && float64(m2) >= 0.1*areaM2
}

// neGlyphBigOf — connected components (H3 neighbours) of the qualifying cells, those of ≥ min cells.
func neGlyphBigOf(cells map[h3.Cell]neGlyphBigCell, min int) []neGlyphBig {
	seen := make(map[h3.Cell]bool, len(cells))
	ids := make([]h3.Cell, 0, len(cells))
	for c := range cells {
		ids = append(ids, c)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	var out []neGlyphBig
	var stack, comp []h3.Cell
	for _, c0 := range ids {
		if seen[c0] {
			continue
		}
		seen[c0] = true
		stack, comp = append(stack[:0], c0), comp[:0]
		for len(stack) > 0 {
			c := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			comp = append(comp, c)
			ring, err := c.GridDisk(1)
			if err != nil {
				continue
			}
			for _, n := range ring {
				if _, ok := cells[n]; ok && !seen[n] {
					seen[n] = true
					stack = append(stack, n)
				}
			}
		}
		if len(comp) < min {
			continue
		}
		b := neGlyphBig{N: len(comp)}
		parts, m2 := map[neGlyphBigPart]int{}, map[neGlyphBigPart]int{}
		var gs [9]int
		for _, c := range comp {
			ll, _ := c.LatLng()
			b.Lon += ll.Lng
			b.Lat += ll.Lat
			v := cells[c]
			parts[neGlyphBigPart{Pass: v.Pass, Day: v.Day}]++
			m2[neGlyphBigPart{Pass: v.Pass, Day: v.Day}] += v.M2
			if v.G >= 0 && v.G < 9 {
				gs[v.G]++
			}
		}
		for i := range gs {
			if gs[i] > gs[b.G] {
				b.G = i
			}
		}
		b.Lon /= float64(len(comp))
		b.Lat /= float64(len(comp))
		for k, n := range parts {
			b.Parts = append(b.Parts, neGlyphBigPart{k.Pass, k.Day, n, m2[k]})
		}
		sort.Slice(b.Parts, func(i, j int) bool {
			if b.Parts[i].Day != b.Parts[j].Day {
				return b.Parts[i].Day < b.Parts[j].Day
			}
			return b.Parts[i].Pass < b.Parts[j].Pass
		})
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].N != out[j].N {
			return out[i].N > out[j].N
		}
		return out[i].Lon < out[j].Lon
	})
	return out
}

// neGlyphBigJSON — {"d":[day,…],"c":[[x,y,group,pass,dayIndex,n,ares(,pass,dayIndex,n,ares)…] (ares = 100 m² of changed use),…]} in frame units:
// ~30 bytes a cluster in the page, nothing on disk, no request of its own.
func neGlyphBigJSON(big []neGlyphBig) string {
	days, dayIx := []string{}, map[string]int{}
	for _, c := range big {
		for _, p := range c.Parts {
			if _, ok := dayIx[p.Day]; !ok {
				dayIx[p.Day] = 0
				days = append(days, p.Day)
			}
		}
	}
	sort.Strings(days)
	for i, d := range days {
		dayIx[d] = i
	}
	var b strings.Builder
	b.WriteString(`{"d":[`)
	for i, d := range days {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%q", d)
	}
	b.WriteString(`],"c":[`)
	for i, c := range big {
		if i > 0 {
			b.WriteByte(',')
		}
		x, y := neGlyphProj(c.Lon, c.Lat)
		fmt.Fprintf(&b, "[%s,%s,%d", strconv.FormatFloat(math.Round(x*10)/10, 'f', -1, 64), strconv.FormatFloat(math.Round(y*10)/10, 'f', -1, 64), c.G)
		for _, p := range c.Parts {
			fmt.Fprintf(&b, ",%d,%d,%d,%d", p.Pass, dayIx[p.Day], p.N, (p.M2+50)/100)
		}
		b.WriteByte(']')
	}
	b.WriteString("]}")
	return b.String()
}

const neGlyphCsCSS = `
svg.glyph .cs,svg.glyph .csl{display:none;pointer-events:none}svg.glyph.v-chg.v-cs .cs,svg.glyph.v-chg.v-cs .csl{display:inline}
/* the stands' own marks (class hot: hotMarks), in the change's ink */svg.glyph .cs{--acc:color-mix(in srgb,var(--gchg) 66%,var(--fg))}/* the change dot's own hue on every ground, one depth darker so it stands on the dots and on an orange sheet */
svg.glyph .csl text.t{fill:color-mix(in srgb,var(--gchg) 80%,var(--fg))}
.tl-cs{font-weight:400}.tl-cs .hots{margin:0 .4em 0 .05em}.tl-cs .hotb.l{margin-left:.1em}.tl-cs .hotb svg{width:1.05em;height:1.05em}.tl-cs .hotb[aria-pressed=true] svg{color:var(--gchg);filter:none}
`

// neGlyphCsJS — see the header. cs.d rows (unpacked): [x, y, [[pass, day, n, ares], …], group].
var neGlyphCsGroupsJS = func() string { b, _ := json.Marshal(neGroupNames); return string(b) }()

var neGlyphCsJS = `
/* ── change spikes (;spikes, ne_glyph_chgspike.go): a spike over every large contiguous change to a man-made use (building land, structures, roads, other = pits and the like) — the dots say how much per cell, the spike says "one piece". Opt-in from the strip's line (the spots' own switch and labels switch), screen-constant at every zoom (close in it stands on the piece it names), counted inside the strip's window (so it rises with the play); CS_OUT px = the width of a piece from which a tap on its spike no longer zooms */
var cs={on:false,nm:true,d:[],g:null,gl:null,h:[],f:[],t:[],raf:0,w:'',lv:null,k:'',bx:[],sn:null,sk:''}/* h px a spike stands at, f where it rises from, t since when */,CS_MIN=50,CS_TOP=600/* cells of a full-height spike */,CS_AIR=.4/* of the national spikes' air between two feet: pieces crowd along one motorway, and a scan is for pieces */,CS_MS=340,CS_OUT=120;
var CS_G=` + neGlyphCsGroupsJS + `;function csLoad(s){var o=JSON.parse(s||'{"c":[]}'),i,j,c,p;cs.d=[];cs.h=[];cs.f=[];cs.t=[];cs.lv=null;cs.k='';for(i=0;i<o.c.length;i++){c=o.c[i];p=[];for(j=3;j+3<c.length;j+=4)p.push([c[j],o.d[c[j+1]],c[j+2],c[j+3]]);cs.d.push([c[0],c[1],p,CS_G[c[2]]||'other'])}}
try{csLoad(fig.dataset.cs)}catch(e){}
function csN(c){var p=c[2],n=0,i;for(i=0;i<p.length;i++)if(tlHas(tl.win,p[i][0],p[i][1]))n+=p[i][2];return n}
/* the area that changed use inside the window, m² — the cards' figure, not cells × cell size */function csA(c){var p=c[2],a=0,i;for(i=0;i<p.length;i++)if(tlHas(tl.win,p[i][0],p[i][1]))a+=p[i][3];return a*100}
/* px high: the national spikes' pen (hotFine), the scale fixed at CS_TOP cells so neither a pan nor the strip rescales it */function csH(n,F){return n<CS_MIN?0:hotH(Math.min(n,CS_TOP)-CS_MIN+1,CS_TOP-CS_MIN+1,F.top,F.lo,.6)}
/* px spike i stands at now: on its way from f to h */function csV(i,now){var h=cs.h[i]||0,q=1-Math.min(1,(now-(cs.t[i]||0))/CS_MS);return q>0&&!rm?h+((cs.f[i]||0)-h)*q*q*q:h}
/* the marks, by the stands' painter; runs on by itself while a spike rises or sinks */
function csDraw(){cancelAnimationFrame(cs.raf);cs.raf=0;if(!cs.on||!cg.on||!cs.g)return;var now=performance.now(),ppu=(svgRect().width||W)/vb.w,M=[],i,go=false;for(i=0;i<cs.d.length;i++){var v=csV(i,now);if(v>.5&&!lbUnder(cs.d[i][0],cs.d[i][1],(cs.h[i]||0)/ppu,ppu))M.push([cs.d[i][0],cs.d[i][1],v,-1]);if(!rm&&now-(cs.t[i]||0)<CS_MS)go=true}M.sort(function(a,b){return a[1]-b[1]});/* back to front */cs.g.innerHTML=hotMarks(M,ppu,hotDp(ppu),rl.on,null,'cs');if(go)cs.raf=requestAnimationFrame(csDraw)}
/* px across of a piece of n res-12 cells (a res-7 hexagon of circumradius hex[3] holds 7^5 of them) */
function csW(n,ppu){return 2*(hex?hex[3]:16)*Math.sqrt(n/16807*2.598/Math.PI)*ppu}
function csCount(){cs.cn=tl.win?tlStr():'';var n=0,i;for(i=0;i<cs.d.length;i++)if(csN(cs.d[i])>=CS_MIN)n++;return n}
/* what the stands' words have to keep clear of (hotPaint): the boxes of the change spikes, and a key that turns when they do — not while the strip plays, or the other layer's words would dance along */
function csBoxes(ppu){var o=[],i;if(cs.on&&cg.on)for(i=0;i<cs.d.length;i++)if(cs.h[i])o.push([cs.d[i][0]-3/ppu,cs.d[i][1]-cs.h[i]/ppu,cs.d[i][0]+3/ppu,cs.d[i][1]]);return o}
/* the largest piece in view: the one its headline names, never covered */function csTop(ppu){var b=-1,i;if(cs.on&&cg.on)for(i=0;i<cs.d.length;i++)if(cs.h[i]&&cs.d[i][0]>=vb.x&&cs.d[i][0]<=vb.x+vb.w&&cs.d[i][1]>=vb.y&&cs.d[i][1]<=vb.y+vb.h&&(b<0||cs.lv.n[i]>cs.lv.n[b]))b=i;return b<0?[]:[[cs.d[b][0]-3/ppu,cs.d[b][1]-cs.h[b]/ppu,cs.d[b][0]+3/ppu,cs.d[b][1]]]}
function csMk(){return cs.on&&cg.on?cs.sk:''}
function csPaint(force){if(!cs.on||!cg.on||!cs.d.length){if(cs.sn){cs.sn=null;cs.bx=[];cs.hb=null;cs.sk='';cs.k='';if(hot.on)hotSync();if(tn.on)tnSync()}return}if(cs.cn!==(tl.win?tlStr():''))csHead();var w=tl.win,cw=svgRect().width||W,ppu=cw/vb.w,q=vb.w/8,T=cs.nm&&proj?tnTop():null,k=[ppu.toFixed(5),rl.on?1:0,w?[w.k1,w.k2,w.d1,w.d2].join(','):'',cs.nm?lblChip()+','+Math.floor(vb.x/q)+','+Math.floor(vb.y/q)+','+(T?T.length+tn.tk:'')+','+(cells.length?1:0):''].join('|'),i,NS='http://www.w3.org/2000/svg';if(k===cs.k&&!force)return;cs.k=k;
 if(!cs.g){cs.g=document.createElementNS(NS,'g');cs.g.setAttribute('class','hot cs');cs.gl=document.createElementNS(NS,'g');cs.gl.setAttribute('class','hotl csl');var ref=svg.querySelector('.ping');svg.insertBefore(cs.g,ref);svg.insertBefore(cs.gl,ref);}
 /* who stands: the largest first, a foot too close to a larger one waits for the zoom (hotThin, as over the country); the strip's line counts them all */
 var dp=hotDp(ppu),F=hotFine(cw,W/vb.w),ns=[],now=performance.now(),wk=w?[w.k1,w.k2,w.d1,w.d2].join(','):'',nw=wk!==cs.w,th;if(nw||!cs.lv){cs.w=wk;cs.lv={x:[],y:[],n:[]};for(i=0;i<cs.d.length;i++){cs.lv.x.push(cs.d[i][0]);cs.lv.y.push(cs.d[i][1]);cs.lv.n.push(csN(cs.d[i]))}/* under the least size: no mark, and no room taken */cs.lv.od=hotRank(cs.lv).filter(function(j){return cs.lv.n[j]>=CS_MIN})}th=hotThin(cs.lv,ppu,F.air*CS_AIR);
 for(i=0;i<cs.d.length;i++){var h=th[i]?csH(cs.lv.n[i],F):0,h0=cs.h[i]||0;ns[i]=h?cs.lv.n[i]:0;/* a zoom resizes in step with the map; only what comes, goes or grows with the strip takes its time */if(h!==h0&&(nw||!h||!h0)){cs.f[i]=csV(i,now);cs.t[i]=now}cs.h[i]=h}csDraw();
 /* the words, as on the spots: the largest piece in view by name, size and what it became; up to a few more by name, where the words do not meet */
 var ol='',bx=[],nL=[],nT=0,own={};if(cs.nm&&proj){var fs=11/ppu,dq=dp+1,x1=vb.x+vb.w,y1=vb.y+vb.h,inv=[],lb=0,seen=Object.assign({},hot.bx&&hot.sn),V=[vb.x,vb.y,x1,y1],hb=null,wd=lblKeep(ppu,(hot.bx||[]).concat(hot.lm||[])),sw=(3/ppu).toFixed(dq);for(i=0;i<cs.d.length;i++)if(ns[i]>=CS_MIN&&cs.d[i][0]>=vb.x&&cs.d[i][0]<=x1&&cs.d[i][1]>=vb.y&&cs.d[i][1]<=y1)inv.push(i);inv.sort(function(a,b){return ns[b]-ns[a]||a-b});var sb=csBoxes(ppu).concat(hot.mk||[]);
  for(i=0;i<inv.length&&i<16&&lb<(cw<520?3:5);i++){var j=inv[i],c2=cs.d[j],x=c2[0],ty=c2[1]-cs.h[j]/ppu-5/ppu,nm=hotName(x,c2[1],Math.max(90/ppu,HOT_RR)),it=!!nm&&hotName.t,tp=it?hotName.p:null,fg=!lb,ad=fg&&it?hotAdm(x,c2[1],nm,cw>=520):'',tx=fg?areaU(csA(c2))+' \u2192 '+c2[3]:nm;if(!tx||(nm&&seen[nm]))continue;var me=[x-3/ppu,c2[1]-cs.h[j]/ppu,x+3/ppu,c2[1]];if(hb&&lbHit(hb,[me])||hot.hb&&lbHit(hot.hb,[me]))continue;var tw=Math.max(tx.length,fg?nm.length+(ad?ad.length+3:0):0)*fs*.65+(nbDot(tp)?fs*1.3:0),put=function(must){return lblPut(x,c2[1]-cs.h[j]/ppu,c2[1],tw,fs,!fg||!nm,5/ppu,V,wd,sb,must)},at=put(false);if(!at&&ad){ad='';tw=Math.max(tx.length,fg?nm.length+(ad?ad.length+3:0):0)*fs*.65+(nbDot(tp)?fs*1.3:0);at=put(false)}if(!at&&fg)at=put(true);if(!at)continue;var lx=at.x;ty=at.y;if(at.c)hb=at.B;var an=at.a?' style="text-anchor:'+at.a+'"':'';wd.push(at.B,me);bx.push(at.B);if(nm)seen[nm]=own[nm]=1;
   ol+='<text'+an+(fg?' class="t"':it?' class="i"':'')+' x="'+lx.toFixed(dp)+'" y="'+ty.toFixed(dp)+'" font-size="'+fs.toFixed(dq)+'" stroke-width="'+sw+'">'+esc(tx)+(fg?'':hotNd(tp))+'</text>';if(!fg||nm)hotNmT(nL,tp,nT+(fg?1:0));nT+=fg&&nm?2:1;if(fg&&nm)ol+='<text'+an+(it?' class="i"':'')+' x="'+lx.toFixed(dp)+'" y="'+(ty-fs*1.2).toFixed(dp)+'" font-size="'+fs.toFixed(dq)+'" stroke-width="'+sw+'">'+esc(nm)+hotNd(tp)+(ad?'<tspan class="ad">'+(nbDot(tp)?' '/* the note's dot parts the two already */:' \u00b7 ')+esc(ad)+'</tspan>':'')+'</text>';lb++}}
 cs.bx=bx;cs.sn=own;var hk=hb?hb.join():'';if(hk!==(cs.hb?cs.hb.join():'')){cs.hb=hb;csDraw()}if(cs.gl.dataset.h!==ol){cs.gl.dataset.h=ol;cs.gl.innerHTML=ol}cs.L=nL;nbMark();var sk=ppu.toFixed(4)+ns.map(function(n,i){return n?i+':'+Math.round(cs.h[i]):''}).join('')+hk;if(sk!==cs.sk&&!(tl.play&&!tl.play.paused)){cs.sk=sk;if(hot.on&&hot.nm)hotSync()}if(tn.on)tnSync()}
/* the switch: lives in the strip's line; change comes on with it, off leaves change as it was */
function csSet(on,nm,quiet){on=!!on;nm=nm!==false;if(on===cs.on&&nm===cs.nm)return;cs.on=on;cs.nm=nm;cs.k='';svg.classList.toggle('v-cs',on);dbgLog('spikes '+(on?(nm?'on':'on, no labels'):'off'));if(on&&!cg.on&&!quiet)setChg(true);csPaint(true);csHead();if(!quiet)setHash()}
/* the switch sits in the strip's head, after the scope — quiet until asked for, like the spots' in the result block */
function csHead(){var e=typeof tlEl!=='undefined'&&tlEl?tlEl.querySelector('.tl-cs'):null;if(!e)return;var h=csInl();if(e.dataset.h!==h){e.dataset.h=h;e.innerHTML=h}}
function csInl(){if(!cs.d.length)return'';var n=cs.on?csCount():0,sp='<span class="hots">\u00b7</span>';return'<span class="nw">'+sp+'<button type="button" class="hotb" data-csb="t" aria-pressed="'+(cs.on?'true':'false')+'" title="'+(cs.on?'spikes on \u2014 the \u00d7 takes them off':'a spike over every large piece of change in one place (\u2265 1.5 ha) that went to building land, roads or other use (pits, landfills) \u2014 to spot from far')+'">'+HOTI+(cs.on?'<span class="hotw"><b>'+fmt(n)+'</b> large</span>':'<u>large</u>')+'</button>'+(cs.on?'<button type="button" class="hotb x" data-csb="t" aria-label="hide the spikes" title="take the spikes off the map"><i class="hx" aria-hidden="true">\u00d7</i></button>'+sp+'<button type="button" class="hotb l" data-csb="l" aria-pressed="'+(cs.nm?'true':'false')+'" title="'+(cs.nm?'take the labels off the spikes':'label the spikes: the largest in view, by the name of the place')+'">'+(cs.nm?'labels<i class="hx" aria-hidden="true">\u00d7</i>':'<u>labels</u>')+'</button>':'')+'</span>'}
document.addEventListener('click',function(e){var b=e.target.closest&&e.target.closest('[data-csb]');if(!b)return;e.preventDefault();e.stopPropagation();if(b.getAttribute('data-csb')==='l')csSet(true,!cs.nm);else csSet(!cs.on,true)},true);
/* a tap on a spike closes in on its piece; false = not ours */
function csTap(p){if(!cs.on||!cg.on)return false;var ppu=(svgRect().width||W)/vb.w,best=-1,bd=1e18,i;for(i=0;i<cs.d.length;i++){var h=cs.h[i];if(!h)continue;var dx=cs.d[i][0]-p[0],dy=cs.d[i][1]-p[1];if(dy>-4/ppu&&dy<(h+4)/ppu&&Math.abs(dx)<8/ppu&&dx*dx<bd){bd=dx*dx;best=i}}if(best<0)return false;var n=csN(cs.d[best]);if(csW(n,ppu)>CS_OUT)return false/* the piece fills the view already: the tap is for the cell under it */;var z=Math.max(2,Math.min(40,160/Math.max(1,csW(n,ppu))));zoomAt(cs.d[best][0],cs.d[best][1],z,420);return true}
function csHashTok(){return cs.on?(cs.nm?'spikes':'spikes=plain'):''}
function csState(){return{on:cs.on,labels:cs.nm,n:cs.d.length,up:cs.h.filter(function(h){return h>0}).length,labelN:cs.gl?cs.gl.querySelectorAll('text').length:0,h:cs.h.slice()}}
`
