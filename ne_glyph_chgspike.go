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
svg.glyph .cs path{fill:color-mix(in srgb,var(--gchg) 68%,var(--fg));stroke:var(--bg);stroke-width:1.2px;stroke-linejoin:round;paint-order:stroke;vector-effect:non-scaling-stroke;transform-box:fill-box;transform-origin:50% 100%;transition:opacity .3s ease}svg.glyph .cs path.x{opacity:0}
svg.glyph .csl text.t{fill:color-mix(in srgb,var(--gchg) 80%,var(--fg))}
.tl-cs{font-weight:400}.tl-cs .hots{margin:0 .4em 0 .05em}.tl-cs .hotb.l{margin-left:.1em}.tl-cs .hotb svg{width:1.05em;height:1.05em}.tl-cs .hotb[aria-pressed=true] svg{color:var(--gchg);filter:none}
`

// neGlyphCsJS — see the header. cs.d rows (unpacked): [x, y, [[pass, day, n, ares], …], group].
var neGlyphCsGroupsJS = func() string { b, _ := json.Marshal(neGroupNames); return string(b) }()

var neGlyphCsJS = `
/* ── change spikes (;spikes, ne_glyph_chgspike.go): a spike over every large contiguous change to a man-made use (building land, structures, roads, other = pits and the like) — the dots say how much per cell, the spike says "one piece". Opt-in from the strip's line (the spots' own switch and labels switch), screen-constant at every zoom (close in it stands on the piece it names), counted inside the strip's window (so it rises with the play); CS_OUT px = the width of a piece from which a tap on its spike no longer zooms */
var cs={on:false,nm:true,d:[],g:null,gl:null,el:[],h:[],k:'',bx:[]},CS_MIN=50,CS_TOP=600/* cells of a full-height spike */,CS_H0=12,CS_H1=46/* px */,CS_B=2.6/* px, half the foot of the tallest */,CS_OUT=120;
var CS_G=` + neGlyphCsGroupsJS + `;function csLoad(s){var o=JSON.parse(s||'{"c":[]}'),i,j,c,p;cs.d=[];for(i=0;i<o.c.length;i++){c=o.c[i];p=[];for(j=3;j+3<c.length;j+=4)p.push([c[j],o.d[c[j+1]],c[j+2],c[j+3]]);cs.d.push([c[0],c[1],p,CS_G[c[2]]||'other'])}}
try{csLoad(fig.dataset.cs)}catch(e){}
function csN(c){var p=c[2],n=0,i;for(i=0;i<p.length;i++)if(tlHas(tl.win,p[i][0],p[i][1]))n+=p[i][2];return n}
/* the area that changed use inside the window, m² — the cards' figure, not cells × cell size */function csA(c){var p=c[2],a=0,i;for(i=0;i<p.length;i++)if(tlHas(tl.win,p[i][0],p[i][1]))a+=p[i][3];return a*100}
function csH(n){return n<CS_MIN?0:CS_H0+(CS_H1-CS_H0)*Math.pow(Math.min(1,(n-CS_MIN)/(CS_TOP-CS_MIN)),.6)}
/* px across of a piece of n res-12 cells (a res-7 hexagon of circumradius hex[3] holds 7^5 of them) */
function csW(n,ppu){return 2*(hex?hex[3]:16)*Math.sqrt(n/16807*2.598/Math.PI)*ppu}
function csCount(){cs.cn=tl.win?tlStr():'';var n=0,i;for(i=0;i<cs.d.length;i++)if(csN(cs.d[i])>=CS_MIN)n++;return n}
function csPaint(force){if(!cs.on||!cg.on||!cs.d.length)return;if(cs.cn!==(tl.win?tlStr():''))csHead();var w=tl.win,cw=svgRect().width||W,ppu=cw/vb.w,q=vb.w/8,T=cs.nm&&proj?tnTop():null,k=[ppu.toFixed(5),w?[w.k1,w.k2,w.d1,w.d2].join(','):'',cs.nm?Math.floor(vb.x/q)+','+Math.floor(vb.y/q)+','+(T?T.length+tn.tk:'')+','+(cells.length?1:0):''].join('|'),i,NS='http://www.w3.org/2000/svg';if(k===cs.k&&!force)return;cs.k=k;
 if(!cs.g){cs.g=document.createElementNS(NS,'g');cs.g.setAttribute('class','cs');cs.gl=document.createElementNS(NS,'g');cs.gl.setAttribute('class','hotl csl');var ref=svg.querySelector('.ping');svg.insertBefore(cs.g,ref);svg.insertBefore(cs.gl,ref);var od=cs.d.map(function(c,j){return j}).sort(function(a,b){return cs.d[a][1]-cs.d[b][1]});/* back to front */for(i=0;i<od.length;i++){var p=document.createElementNS(NS,'path');p.setAttribute('class','x');cs.g.appendChild(p);cs.el[od[i]]=p;cs.h[od[i]]=0}}
 var dp=hotDp(ppu),ns=[];for(i=0;i<cs.d.length;i++){var c=cs.d[i],n=csN(c),h=csH(n),el=cs.el[i],h0=cs.h[i];ns[i]=n;if(h){el.setAttribute('d',hotSpike(c[0],c[1],CS_B*(.45+.55*h/CS_H1)/ppu,h/ppu,dp));el.classList.remove('x');if(!rm&&el.animate&&Math.abs(h-h0)>.5)el.animate([{transform:'scaleY('+(h0/h).toFixed(3)+')'},{transform:'scaleY(1)'}],{duration:340,easing:'cubic-bezier(.2,.7,.3,1)'})}else el.classList.add('x');cs.h[i]=h}
 /* the words, as on the spots: the largest piece in view by name, size and what it became; up to a few more by name, where the words do not meet */
 var ol='',bx=[],nL=[],nT=0;if(cs.nm&&proj){var fs=11/ppu,dq=dp+1,x1=vb.x+vb.w,y1=vb.y+vb.h,inv=[],lb=0,seen={},sw=(3/ppu).toFixed(dq);for(i=0;i<cs.d.length;i++)if(ns[i]>=CS_MIN&&cs.d[i][0]>=vb.x&&cs.d[i][0]<=x1&&cs.d[i][1]>=vb.y&&cs.d[i][1]<=y1)inv.push(i);inv.sort(function(a,b){return ns[b]-ns[a]||a-b});
  for(i=0;i<inv.length&&i<16&&lb<(cw<520?3:5);i++){var j=inv[i],c2=cs.d[j],x=c2[0],ty=c2[1]-cs.h[j]/ppu-5/ppu,nm=hotName(x,c2[1],Math.max(90/ppu,HOT_RR)),it=!!nm&&hotName.t,tp=it?hotName.p:null,fg=!lb,ad=fg&&it?hotAdm(x,c2[1],nm,cw>=520):'',tx=fg?areaU(csA(c2))+' \u2192 '+c2[3]:nm;if(!tx||(nm&&seen[nm]))continue;var tw=Math.max(tx.length,fg?nm.length+(ad?ad.length+3:0):0)*fs*.62+(nbDot(tp)?fs*1.3:0),lx=hotLx(x,tw+fs,vb.x,x1),B=[lx-tw/2,ty-fs*(!fg||!nm?1.1:2.3),lx+tw/2,ty+fs*.3],hit=false,q2;if(B[1]<vb.y+fs*.4)continue;for(q2=0;q2<bx.length;q2++)if(B[0]<bx[q2][2]&&B[2]>bx[q2][0]&&B[1]<bx[q2][3]&&B[3]>bx[q2][1]){hit=true;break}if(hit)continue;bx.push(B);if(cs.h[j])bx.push([x-5/ppu,c2[1]-cs.h[j]/ppu,x+5/ppu,c2[1]])/* its spike stays clear of the next words */;if(nm)seen[nm]=1;
   ol+='<text'+(fg?' class="t"':it?' class="i"':'')+' x="'+lx.toFixed(dp)+'" y="'+ty.toFixed(dp)+'" font-size="'+fs.toFixed(dq)+'" stroke-width="'+sw+'">'+esc(tx)+(fg?'':hotNd(tp))+'</text>';if(!fg||nm)hotNmT(nL,tp,nT+(fg?1:0));nT+=fg&&nm?2:1;if(fg&&nm)ol+='<text'+(it?' class="i"':'')+' x="'+lx.toFixed(dp)+'" y="'+(ty-fs*1.2).toFixed(dp)+'" font-size="'+fs.toFixed(dq)+'" stroke-width="'+sw+'">'+esc(nm)+hotNd(tp)+(ad?'<tspan class="ad">'+(nbDot(tp)?' '/* the note's dot parts the two already */:' \u00b7 ')+esc(ad)+'</tspan>':'')+'</text>';lb++}}
 cs.bx=bx;if(cs.gl.dataset.h!==ol){cs.gl.dataset.h=ol;cs.gl.innerHTML=ol}cs.L=nL;nbMark()}
/* the switch: lives in the strip's line; change comes on with it, off leaves change as it was */
function csSet(on,nm,quiet){on=!!on;nm=nm!==false;if(on===cs.on&&nm===cs.nm)return;cs.on=on;cs.nm=nm;cs.k='';svg.classList.toggle('v-cs',on);dbgLog('spikes '+(on?(nm?'on':'on, no labels'):'off'));if(on&&!cg.on&&!quiet)setChg(true);if(on)csPaint(true);csHead();if(!quiet)setHash()}
/* the switch sits in the strip's head, after the scope — quiet until asked for, like the spots' in the result block */
function csHead(){var e=typeof tlEl!=='undefined'&&tlEl?tlEl.querySelector('.tl-cs'):null;if(!e)return;var h=csInl();if(e.dataset.h!==h){e.dataset.h=h;e.innerHTML=h}}
function csInl(){if(!cs.d.length)return'';var n=cs.on?csCount():0,sp='<span class="hots">\u00b7</span>';return'<span class="nw">'+sp+'<button type="button" class="hotb" data-csb="t" aria-pressed="'+(cs.on?'true':'false')+'" title="'+(cs.on?'spikes on \u2014 the \u00d7 takes them off':'a spike over every large piece of change in one place (\u2265 1.5 ha) that went to building land, roads or other use (pits, landfills) \u2014 to spot from far')+'">'+HOTI+(cs.on?'<span class="hotw"><b>'+fmt(n)+'</b> large</span>':'<u>large</u>')+'</button>'+(cs.on?'<button type="button" class="hotb x" data-csb="t" aria-label="hide the spikes" title="take the spikes off the map"><i class="hx" aria-hidden="true">\u00d7</i></button>'+sp+'<button type="button" class="hotb l" data-csb="l" aria-pressed="'+(cs.nm?'true':'false')+'" title="'+(cs.nm?'take the labels off the spikes':'label the spikes: the largest in view, by the name of the place')+'">'+(cs.nm?'labels<i class="hx" aria-hidden="true">\u00d7</i>':'<u>labels</u>')+'</button>':'')+'</span>'}
document.addEventListener('click',function(e){var b=e.target.closest&&e.target.closest('[data-csb]');if(!b)return;e.preventDefault();e.stopPropagation();if(b.getAttribute('data-csb')==='l')csSet(true,!cs.nm);else csSet(!cs.on,true)},true);
/* a tap on a spike closes in on its piece; false = not ours */
function csTap(p){if(!cs.on||!cg.on)return false;var ppu=(svgRect().width||W)/vb.w,best=-1,bd=1e18,i;for(i=0;i<cs.d.length;i++){var h=cs.h[i];if(!h)continue;var dx=cs.d[i][0]-p[0],dy=cs.d[i][1]-p[1];if(dy>-4/ppu&&dy<(h+4)/ppu&&Math.abs(dx)<8/ppu&&dx*dx<bd){bd=dx*dx;best=i}}if(best<0)return false;var n=csN(cs.d[best]);if(csW(n,ppu)>CS_OUT)return false/* the piece fills the view already: the tap is for the cell under it */;var z=Math.max(2,Math.min(40,160/Math.max(1,csW(n,ppu))));zoomAt(cs.d[best][0],cs.d[best][1],z,420);return true}
function csHashTok(){return cs.on?(cs.nm?'spikes':'spikes=plain'):''}
function csState(){return{on:cs.on,labels:cs.nm,n:cs.d.length,up:cs.h.filter(function(h){return h>0}).length,labelN:cs.gl?cs.gl.querySelectorAll('text').length:0,h:cs.h.slice()}}
`
