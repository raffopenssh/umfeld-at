// ne_glyph_far.go — the GROUND of the glyph away from full resolution: relief, photo and roads from Austria down
// (docs/ne-glyph.md §The ground far out).
//
// Until 2026-12-30 the three came with full resolution only: at the country view their buttons were grey, so the
// filter's spikes stood on a sheet without a mountain or a road to tell where. They are the same three layers with
// the same buttons, keys, link tokens and opacity as close in, and the relief and photo are the same machinery:
// the sheet simply moves house (gfHost) when full resolution comes or goes, squares and all, so nothing blinks there.
//
//	photo   basemap.at's own pyramid, fetched by the browser as close in, from z 7.
//	relief  the peer's hillshade squares, fetched by the browser as close in, from z 7 (since 2026-12-30 the source
//	        serves its own folded overviews below z 10, contrast put back; nothing of ours lies between).
//	roads   the v=rd tiles are drawn for 9 m a pixel and finer. Far out the network is a DRAWING, one fetch for the
//	        whole country: GET /api/v1/ne/glyph/lines (neFarLines), SVG paths in glyph units × 5, stroked by the page
//	        in the roads' ink with a pen that keeps its width on the screen. Secondary roads and rail join on the way in.
//	        Big rivers and lakes ride along: they are what a reader finds a valley by.
package main

import (
	"database/sql"
	"encoding/json"
	"log"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/paulmach/orb"
)

// ── the network ──

// line sets, in the order they are drawn
const (
	neFarLake  = "l" // filled rings
	neFarRiver = "w"
	neFarRail  = "r"
	neFarSec   = "s" // secondary
	neFarPrim  = "p"
	neFarMotor = "m" // motorway, trunk
)

const (
	neFarUnit    = 5     // path integers per glyph unit (1 unit ≈ 85 m, so ~17 m)
	neFarTol     = 0.7   // simplification, glyph units (~60 m: under a pixel up to the hand-over at 8×)
	neFarRiverKm = 110.0 // OSM length under one name from which a river is drawn
	neFarLakeM2  = 1.5e6 // a lake
	neFarRailKm  = 4.0   // a chain of rail shorter than this is a yard or a siding
	neFarSecKm   = 0.6
	neFarAreaMax = 600 // the largest water polygons looked at (they come by size)
)

// neFarClass — osm_lines (cat, fclass) → set; "" = not in the drawing (slip roads would only thicken the junctions).
func neFarClass(cat, fclass string) string {
	switch cat + "/" + fclass {
	case "road/motorway", "road/trunk":
		return neFarMotor
	case "road/primary":
		return neFarPrim
	case "road/secondary":
		return neFarSec
	case "rail/rail", "rail/narrow_gauge":
		return neFarRail
	case "water/river":
		return neFarRiver
	}
	return ""
}

// neFarChain — join ways that meet end to end (exactly two at the point), so a road is one stroke and simplifies as one.
func neFarChain(ls [][][2]float64) [][][2]float64 {
	at := map[[2]float64][]int{}
	for i, l := range ls {
		at[l[0]] = append(at[l[0]], i)
		at[l[len(l)-1]] = append(at[l[len(l)-1]], i)
	}
	used := make([]bool, len(ls))
	grow := func(c [][2]float64) [][2]float64 {
		for {
			end := c[len(c)-1]
			next := -1
			if len(at[end]) == 2 {
				for _, i := range at[end] {
					if !used[i] {
						next = i
					}
				}
			}
			if next < 0 {
				return c
			}
			used[next] = true
			l := ls[next]
			if l[0] == end {
				c = append(c, l[1:]...)
			} else {
				for k := len(l) - 2; k >= 0; k-- {
					c = append(c, l[k])
				}
			}
		}
	}
	out := [][][2]float64{}
	for i, l := range ls {
		if used[i] {
			continue
		}
		used[i] = true
		c := grow(append([][2]float64{}, l...))
		for a, b := 0, len(c)-1; a < b; a, b = a+1, b-1 {
			c[a], c[b] = c[b], c[a]
		}
		out = append(out, grow(c))
	}
	return out
}

// neFarSimplify — Douglas–Peucker, iterative.
func neFarSimplify(p [][2]float64, tol float64) [][2]float64 {
	if len(p) < 3 {
		return p
	}
	keep := make([]bool, len(p))
	keep[0], keep[len(p)-1] = true, true
	st := [][2]int{{0, len(p) - 1}}
	for len(st) > 0 {
		a, b := st[len(st)-1][0], st[len(st)-1][1]
		st = st[:len(st)-1]
		dx, dy := p[b][0]-p[a][0], p[b][1]-p[a][1]
		l2 := dx*dx + dy*dy
		far, fi := tol*tol, -1
		for i := a + 1; i < b; i++ {
			t := 0.0
			if l2 > 0 {
				t = math.Max(0, math.Min(1, ((p[i][0]-p[a][0])*dx+(p[i][1]-p[a][1])*dy)/l2))
			}
			ex, ey := p[a][0]+t*dx-p[i][0], p[a][1]+t*dy-p[i][1]
			if d := ex*ex + ey*ey; d > far {
				far, fi = d, i
			}
		}
		if fi > 0 {
			keep[fi] = true
			st = append(st, [2]int{a, fi}, [2]int{fi, b})
		}
	}
	out := p[:0:0]
	for i, k := range keep {
		if k {
			out = append(out, p[i])
		}
	}
	return out
}

// neFarPath — polylines → one SVG path, integers (× neFarUnit), relative after each start. A segment two lines share
// after rounding (the two carriageways of a motorway, side by side) is drawn once.
func neFarPath(ls [][][2]float64, closed bool) string {
	var b strings.Builder
	seen := map[[4]int]bool{}
	num := func(v int, first bool) {
		if !first && v >= 0 {
			b.WriteByte(' ')
		}
		b.WriteString(strconv.Itoa(v))
	}
	for _, l := range ls {
		px, py, pen := 0, 0, false
		for i, p := range l {
			x, y := int(math.Round(p[0]*neFarUnit)), int(math.Round(p[1]*neFarUnit))
			if i > 0 {
				if x == px && y == py {
					continue
				}
				k := [4]int{px, py, x, y}
				if x < px || (x == px && y < py) {
					k = [4]int{x, y, px, py}
				}
				if closed || !seen[k] {
					seen[k] = true
					if !pen {
						b.WriteByte('M')
						num(px, true)
						num(py, false)
						b.WriteByte('l')
					}
					num(x-px, !pen)
					num(y-py, false)
					pen = true
				} else {
					pen = false
				}
			}
			px, py = x, y
		}
		if closed && pen {
			b.WriteByte('z')
		}
	}
	return b.String()
}

func neFarLen(l [][2]float64) (km float64) {
	mLon, mLat := metresPerDeg(47.6)
	kx, ky := neGlyphProj(14, 47)
	ex, ey := neGlyphProj(15, 48)
	ux, uy := mLon/math.Abs(ex-kx)/1000, mLat/math.Abs(ey-ky)/1000
	for i := 1; i < len(l); i++ {
		km += math.Hypot((l[i][0]-l[i-1][0])*ux, (l[i][1]-l[i-1][1])*uy)
	}
	return km
}

// neFarDraw — ways per set (glyph units; rivers keyed by name) → the paths. Pure.
func neFarDraw(ways map[string][][][2]float64, rivers map[string][][][2]float64, lakes [][][2]float64) map[string]string {
	out := map[string]string{}
	set := func(k string, ls [][][2]float64, minKm float64) {
		keep := [][][2]float64{}
		for _, c := range neFarChain(ls) {
			if minKm > 0 && neFarLen(c) < minKm {
				continue
			}
			keep = append(keep, neFarSimplify(c, neFarTol))
		}
		if d := neFarPath(keep, false); d != "" {
			out[k] = d
		}
	}
	set(neFarMotor, ways[neFarMotor], 0)
	set(neFarPrim, ways[neFarPrim], 0)
	set(neFarSec, ways[neFarSec], neFarSecKm)
	set(neFarRail, ways[neFarRail], neFarRailKm)
	names := []string{}
	for n, ls := range rivers {
		km := 0.0
		for _, l := range ls {
			km += neFarLen(l)
		}
		if km >= neFarRiverKm {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	big := [][][2]float64{}
	for _, n := range names {
		big = append(big, rivers[n]...)
	}
	set(neFarRiver, big, 0)
	rings := [][][2]float64{}
	for _, l := range lakes {
		if s := neFarSimplify(l, neFarTol/2); len(s) > 3 {
			rings = append(rings, s)
		}
	}
	if d := neFarPath(rings, true); d != "" {
		out[neFarLake] = d
	}
	return out
}

func neFarLoad() (map[string]string, error) {
	db := osmDB
	neGlyphLoadFrame() // the projection's frame: without it every point lands on one spot
	if db == nil || !OSMProximityReady() {
		return nil, errBusy
	}
	rows, err := db.Query(`SELECT cat, fclass, name, coords FROM osm_lines
		WHERE (cat='road' AND major=1) OR cat='rail' OR (cat='water' AND fclass='river')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ways, rivers := map[string][][][2]float64{}, map[string][][][2]float64{}
	for rows.Next() {
		var cat string
		var fc, nm sql.NullString
		var coords []byte
		if err := rows.Scan(&cat, &fc, &nm, &coords); err != nil {
			return nil, err
		}
		k, name := neFarClass(cat, fc.String), nm.String
		pts := unpackCoords(coords)
		if k == "" || len(pts) < 2 || (k == neFarRiver && name == "") {
			continue
		}
		l := make([][2]float64, len(pts))
		for i, p := range pts {
			l[i][0], l[i][1] = neGlyphProj(p[0], p[1])
		}
		if k == neFarRiver {
			rivers[name] = append(rivers[name], l)
		} else {
			ways[k] = append(ways[k], l)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	lakes := [][][2]float64{}
	if OSMAreasReady() {
		as, _, err := OSMAreasInBBox(neMVTAustria[0], neMVTAustria[1], neMVTAustria[2], neMVTAustria[3], map[string]bool{"water": true}, false, neFarAreaMax)
		if err != nil {
			return nil, err
		}
		for _, a := range as {
			if a.AreaSqm < neFarLakeM2 || (a.Fclass != "water" && a.Fclass != "reservoir") {
				continue
			}
			for _, pg := range a.Geom {
				if len(pg) > 0 && len(pg[0]) > 3 {
					lakes = append(lakes, neFarRing(pg[0]))
				}
			}
		}
	}
	return neFarDraw(ways, rivers, lakes), nil
}

func neFarRing(r orb.Ring) [][2]float64 {
	l := make([][2]float64, len(r))
	for i, p := range r {
		l[i][0], l[i][1] = neGlyphProj(p[0], p[1])
	}
	return l
}

// One drawing per process: the OSM extract changes with an import, and an import comes with a restart.
var neFar struct {
	sync.Mutex
	gz    []byte
	etag  string
	ms    int64
	tried time.Time
}

const neFarRetry = time.Minute // a failed read is not repeated by every visitor

func neFarLines() ([]byte, string) {
	neFar.Lock()
	defer neFar.Unlock()
	if neFar.gz != nil || time.Since(neFar.tried) < neFarRetry {
		return neFar.gz, neFar.etag
	}
	t0 := time.Now()
	d, err := neFarLoad()
	if err != nil || len(d) == 0 {
		if err != errBusy {
			neFar.tried = time.Now()
			log.Printf("glyph/lines: no drawing: %v", err)
		}
		return nil, ""
	}
	b, _ := json.Marshal(map[string]interface{}{"unit": 1.0 / neFarUnit, "lines": d, "attribution": "© OpenStreetMap contributors (ODbL)"})
	neFar.gz = neMVTGzip(b)
	neFar.etag = `"far1-` + neGlyphTileHash(string(b))[:16] + `"`
	neFar.ms = time.Since(t0).Milliseconds()
	log.Printf("glyph/lines: %d kB (%d kB gzip) in %d ms", len(b)/1000, len(neFar.gz)/1000, neFar.ms)
	return neFar.gz, neFar.etag
}

// neFarStats — size line for the debug inflight page.
func neFarStats() map[string]interface{} {
	neFar.Lock()
	defer neFar.Unlock()
	return map[string]interface{}{"lines_gz_bytes": len(neFar.gz), "lines_ms": neFar.ms}
}

// handleNEGlyphLines — GET /api/v1/ne/glyph/lines: the network of the whole country as SVG paths.
func handleNEGlyphLines(w http.ResponseWriter, r *http.Request) {
	gz, et := neFarLines()
	if gz == nil {
		w.Header().Set("Retry-After", "20")
		w.Header().Set("Cache-Control", "no-store")
		apiError(w, "the drawing is not ready — retry in a few seconds", http.StatusServiceUnavailable)
		return
	}
	h := w.Header()
	h.Set("Cache-Control", "public, max-age=86400")
	h.Set("ETag", et)
	h.Add("Vary", "Accept-Encoding")
	if strings.Contains(r.Header.Get("If-None-Match"), et) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	body := gz
	h.Set("Content-Type", "application/json")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
	} else {
		var err error
		if body, err = neGunzip(gz); err != nil {
			apiError(w, "the drawing is unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.Write(body)
}

// neGlyphFarCSS — the ground's two homes outside full resolution (gfHost) and the drawing's pens.
const neGlyphFarCSS = `
svg.glyph .fgd{pointer-events:none}svg.glyph .fgd image{--ga:0;opacity:var(--ga);transition:--ga .45s ease;shape-rendering:crispEdges}svg.glyph .fgd image.in{--ga:1}svg.glyph .fgd .ov{pointer-events:none;transition:opacity .3s}svg.glyph .fgd .ov-rel{mix-blend-mode:hard-light}@media(prefers-reduced-motion:reduce){svg.glyph .fgd image,svg.glyph .fgd .ov{transition:none}}
/* over the photo the page-colour veil under a sheet steps back, as it does close in */svg.glyph.v-ortho .tro .thg{opacity:.3}svg.glyph.v-ortho .tro path{mix-blend-mode:normal}
/* the network: the roads' ink and casing (neRoadInkRGB, neRoadCaseRGB); widths are pixels at every zoom, --gw grows them a little on the way in */
figure.glyph{--gri:#37332e;--grc:#fbfaf6;--grw:#5b93b3}@media(prefers-color-scheme:dark){figure.glyph{--gri:#d8d2c6;--grc:#14161a;--grw:#4f8db3}}
svg.glyph .fgl path{fill:none;stroke:var(--gri);stroke-linecap:round;stroke-linejoin:round;vector-effect:non-scaling-stroke}svg.glyph .fgl .l{fill:var(--grw);fill-opacity:.5;stroke:var(--grw);stroke-width:.5px}svg.glyph .fgl .w{stroke:var(--grw);stroke-width:calc(1.1px*var(--gw,1));opacity:.8}svg.glyph .fgl .mc{stroke:var(--grc);stroke-width:calc(2.6px*var(--gw,1));opacity:.75}svg.glyph .fgl .m{stroke-width:calc(1.25px*var(--gw,1));opacity:.8}svg.glyph .fgl .p{stroke-width:calc(.65px*var(--gw,1));opacity:.5}svg.glyph .fgl .s{stroke-width:calc(.5px*var(--gw,1));opacity:.42}svg.glyph .fgl .r{stroke-width:calc(.9px*var(--gw,1));stroke-dasharray:4 2;opacity:.45}svg.glyph .fgl .s,svg.glyph .fgl .r{display:none}svg.glyph .fgl.nr .s,svg.glyph .fgl.nr .r{display:inline}
svg.glyph .fgb{fill:none;stroke:var(--gri);stroke-width:1px;stroke-linejoin:round;vector-effect:non-scaling-stroke;opacity:.6}svg.glyph.v-ortho .fgb{stroke:#fff;opacity:.8}
`

// neGlyphFarJS — runs inside the glyph IIFE.
const neGlyphFarJS = `
/* ── the ground far out: relief, photo and roads below full resolution (ne_glyph_far.go) ──
   The relief and photo sheets (rl, ot) are one machinery at every zoom; what changes is the house they stand in: .hi close in, .fgp (photo, beneath the dots and faces) and .fgr (relief and network, over every sheet, under spikes, names and outlines) from Austria down. relLayer / otLayer move the group with its squares, so crossing the hand-over fetches nothing twice and nothing blinks */
var GF_Z=7/* the coarsest squares the two sources serve */,GF_N=96/* squares a far view may take: 84 = all of Austria one level finer, for a large or a dense screen */,GF_NEAR=3/* px a km from which secondary roads and rail are drawn */,gf={p:null,r:null,l:null,b:null,d:null,ld:false,err:0,t:0,lt:0,out:''};
function gfEl(c){var g=document.createElementNS('http://www.w3.org/2000/svg','g');g.setAttribute('class',c);return g}
/* the houses, and their place in the stack: .fgp first under the dots; .fgr right over the topmost sheet there is */
function gfHost(){if(!gf.p){gf.p=gfEl('fgd fgp');gf.r=gfEl('fgd fgr')}if(gf.p.nextSibling!==dots)dots.parentNode.insertBefore(gf.p,dots);
 var c=[dots,hexG,hi.g,typeof fv9!=='undefined'&&fv9.g,typeof tro!=='undefined'&&tro.g,typeof fine==='object'&&fine.v.g,typeof fine==='object'&&fine.t.g],a=null,i;for(i=0;i<c.length;i++)if(c[i]&&c[i].parentNode===svg&&(!a||a.compareDocumentPosition(c[i])&4))a=c[i];if(a&&gf.r.previousSibling!==a)svg.insertBefore(gf.r,a.nextSibling)}
/* one pass of the far view: debounced like the tiles' own (hiView) */
function gfSync(now){clearTimeout(gf.t);if(!proj)return;gf.t=setTimeout(function(){if(!hi.on){gfHost();if(rl.on)relView();if(ot.on)otView()}gfLines()},now?0:110)}
/* how far the dots, the faces and the trees' sheet step back over the photo: the reader's opacity, as --otv does close in */
function gfFade(){return hi.on?1:typeof luHand==='function'&&typeof lu==='object'&&lu&&luHand()!==null?luHand():gfVeil()*gfBack()}
/* the filter's veil: with the ground, never with the profile's weight */
function gfVeil(){return hi.on?1:gfFade0()*(typeof rx==='object'&&rx?rxFade():1)}
/* the observed sheet covers the whole country: under claims or change marks it steps back, as close in */
function gfBack(){return typeof op==='object'&&op&&(view==='obs'||svg.classList.contains('lu-l'))?op.lu:1}
/* the marks above the profile (claims, change) let a photo or a covering relief through, and stay readable at any weight of it */
function gfMark(){return hi.on?1:(typeof ot==='object'&&ot&&ot.on?1-ot.op*.4:1)*(typeof rx==='object'&&rx&&rxCov()?1-rxOp()*.35:1)}
function gfFade0(){if(!(typeof ot==='object'&&ot&&ot.on&&!hi.on))return 1;var f=typeof flt==='object'&&flt&&flt.f;return Math.max(f?.08:0,1-ot.op*(f?1.1/* a filter's answer stays readable */:1.65))}
/* the photo itself: with nothing but a pale page under it half a photo is a washed one, so the same slider runs fuller here */
function gfPhOp(){return hi.on?ot.op:1-Math.pow(1-ot.op,1.5)}/* the first blend and setVB run while the page's script is still being read */
function gfOn(){return typeof gf==='object'&&gf&&(rl.on||ot.on||rd.on)}
function gfPx(){return svgRect().width/vb.w*11.7}/* px a km */
/* the network: one fetch for the whole country, drawn once; a zoom only changes a class and the pens */
function gfLines(){var on=rd.on&&!hi.on&&!!proj;gfBorder();if(!on){if(gf.l&&gf.l.style.display!=='none'){clearTimeout(gf.lt);/* full resolution: the drawing stands until the first road tiles have had time to land */gf.lt=setTimeout(function(){if(!(rd.on&&!hi.on))gf.l.style.display='none'},rd.on?900:0)}return}
 clearTimeout(gf.lt);if(!gf.d){if(!gf.ld&&Date.now()-gf.err>20000){gf.ld=true;gfBusy();fetch('/api/v1/ne/glyph/lines',{credentials:'omit'}).then(function(r){if(!r.ok)throw new Error('lines '+r.status);return r.json()}).then(function(d){gf.ld=false;gf.d=d;gfBusy();gfLines();hiLegend()}).catch(function(e){gf.ld=false;gf.err=Date.now();gfBusy();dbgLog('glyph lines: '+(e&&e.message||e));setTimeout(gfSync,21000)})}return}
 gfHost();if(!gf.l){gf.l=gfEl('fgl');var L=gf.d.lines||{},o='';[['l','l'],['w','w'],['r','r'],['s','s'],['p','p'],['m','mc'],['m','m']].forEach(function(k){if(L[k[0]])o+='<path class="'+k[1]+'" d="'+esc(L[k[0]])+'"/>'});gf.l.setAttribute('transform','scale('+(+gf.d.unit||1)+')');gf.l.innerHTML=o}
 if(gf.l.parentNode!==gf.r)gf.r.appendChild(gf.l);var k=gfPx(),gw=Math.max(.7,Math.min(1.7,.62+.28*Math.log(1+k))).toFixed(2);gf.l.classList.toggle('nr',k>=GF_NEAR);if(gf.gw!==gw){gf.gw=gw;gf.l.style.setProperty('--gw',gw)}gf.l.style.opacity=gfRdOp();gf.l.style.display=''}
function gfRdOp(){return Math.min(1,.25+rd.op).toFixed(2)}
function gfBusy(){var b=gv.querySelector('.gv-rd');if(b&&!hi.on)b.classList.toggle('busy',gf.ld&&rd.on)}
/* the state border closes the sheet: the relief ends there by itself, the photo is cut there (the source goes on), and one line says so */
function gfBorder(){var on=!hi.on&&!!proj&&(rl.on||ot.on||rd.on);if(!on){if(gf.b)gf.b.style.display='none';return}
 if(!gf.b){if(gf.bl)return;gf.bl=true;admOutline('AT').then(function(o){gf.bl=false;if(!o||!o.d)return;gfHost();gf.b=document.createElementNS('http://www.w3.org/2000/svg','path');gf.b.setAttribute('class','fgb');gf.b.setAttribute('d',o.d);gf.r.appendChild(gf.b);var c=document.createElementNS('http://www.w3.org/2000/svg','clipPath');c.setAttribute('id','gfclip');var p=document.createElementNS('http://www.w3.org/2000/svg','path');p.setAttribute('d',o.d);p.setAttribute('clip-rule','evenodd');c.appendChild(p);gf.p.insertBefore(c,gf.p.firstChild);gf.p.setAttribute('clip-path','url(#gfclip)');gfBorder()}).catch(function(){gf.bl=false});return}
 gf.b.style.display='';if(gf.b.parentNode!==gf.r||gf.b.nextSibling)gf.r.appendChild(gf.b)}
/* the legend's lines, as close in */
function gfLegend(){if(hi.on)return'';var s='';if(rd.on)s+='<div class="nt mut rd" title="\u00a9 OpenStreetMap contributors (ODbL)">roads <i>'+(gf.d?(gfPx()>=GF_NEAR?'motorway to secondary, rail':'motorways and main roads')+' \u00b7 big rivers and lakes':'loading'+ldots())+' \u00b7 '+Math.round(rd.op*100)+'\u202f%</i></div>';if(rl.on)s+=relLgd();if(ot.on)s+=gfPhL();return s}
function gfPhL(){return'<div class="nt mut ot" title="basemap.at (CC BY 4.0)">photo <i>orthophoto \u00b7 '+Math.round(ot.op*100)+'\u202f%</i></div>'}
`
