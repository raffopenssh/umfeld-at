// ne_glyph_fine.go — the FINE SHEET of the glyph below full resolution (docs/ne-glyph.md §The fine sheet).
//
// From Austria down to 8× the trees' sheet and the filter's veil are painted on the 16 000 res-7 faces: they are there
// at once and any pan or zoom is free. But a face is 5 km², and a reader who stays at such a view looks at a quilt.
// When the map has rested the page asks for the same sheet as pictures of res-8 (0.7 km²) or res-9 (0.1 km²) hexagons
// and lays them in place of the faces' colour. The faces stay underneath: they are what is hovered, tapped and counted.
//
//	GET /api/v1/ne/glyph/fine?s=<sheet>&l=0|1&i=&j=[&f=<expr>][&th=d]
//	    s = mosaic | heights | trees   the trees' sheet as the page shows it far out, the filter's veil folded into the
//	                                   weight exactly as the page folds it (TRO_V)
//	        veil                       the filter's veil alone, for a view without an opaque sheet
//	    l = 0: 1° boxes of res 8 · 1: 0.5° boxes of res 9; i, j = floor(lon/deg), floor(lat/deg)
//
// Every number comes from memory: the height mosaic's national tables (share of forest, stand height, against the
// usual) and the 1-in-49 sample's fold of the filter (one per expression, shared with fnat and spots). A tile is
// one pass over its hexagons, 10–60 ms, kept in the tile cache; there are at most 32 + 128 boxes over Austria.
// The peer is never asked.
package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/uber/h3-go/v4"
)

// neFineLOD — box and scale per level: a hexagon is 8–11 tile pixels wide, so the browser only ever shrinks it on a
// 1× screen and stretches it at most a little on a 2× one. The page's FN_LOD mirrors it.
var neFineLOD = [2]neGlyphLOD{{deg: 1, px: 1}, {deg: 0.5, px: 2}}

const (
	neFineBleed = 3 // tile pixels around the box: under the window's cut (tileBox), never seen
	neFineSteps = 16
)

// the four sheets
const (
	neFineMosaic = iota
	neFineHeights
	neFineTrees
	neFineVeil
)

var neFineSheets = map[string]int{"mosaic": neFineMosaic, "heights": neFineHeights, "trees": neFineTrees, "veil": neFineVeil}

const (
	neFineVeilW   = 0.8  // TRO_V: the veil's weight on a sheet
	neFineVeilA   = 0.62 // FV_A: the veil alone, where nothing matches
	neFineVeilN   = 8    // FV_B: its steps
	neFineTreeA   = 0.843
	neFineTones   = 9  // TRO_C + 1
	neFineHeightN = 48 // steps of the height ramp
)

// neFinePals — [sheet][dark]. Every weight is an alpha, as it is on the faces: over the page-colour ground it reads as a
// mix with the page, over the photo the photo stays.
var neFinePals = func() (p [4][2]color.Palette) {
	ink := func(c [3]uint8, a float64) color.Color {
		return color.NRGBA{c[0], c[1], c[2], uint8(math.Round(255 * a))}
	}
	for d := 0; d < 2; d++ {
		m := color.Palette{color.NRGBA{}, ink([3]uint8{0x80, 0x80, 0x80}, 0.4)}
		for h := 0; h < neHMHues; h++ {
			for k := 1; k <= neFineSteps; k++ {
				m = append(m, ink(neHMHueRGB(h, d), 0.2+0.8*float64(k)/neFineSteps)) // the faces' own scale (troPaintM): without its base the swap paled all that a filter leaves out
			}
		}
		p[neFineMosaic][d] = m
		ramp := &neGlyphThRampL
		if d == 1 {
			ramp = &neGlyphThRamp
		}
		m = color.Palette{color.NRGBA{}}
		for t := 0; t < neFineHeightN; t++ {
			for k := 1; k <= 4; k++ {
				m = append(m, ink(neGlyphThRampAt(ramp, neGlyphThMinM+(neGlyphThMaxM-neGlyphThMinM)*float64(t)/(neFineHeightN-1)), 0.34+0.66*float64(k)/4))
			}
		}
		p[neFineHeights][d] = m
		m = color.Palette{color.NRGBA{}}
		for t := 0; t < neFineTones; t++ {
			c := neFineTreeRGB(float64(t) / (neFineTones - 1) * 4)
			for k := 1; k <= 8; k++ {
				m = append(m, color.NRGBA{c[0], c[1], c[2], uint8(math.Round(255 * neFineTreeA * float64(k) / 8))})
			}
		}
		p[neFineTrees][d] = m
		page := [2][3]uint8{{0xfb, 0xfb, 0xf8}, {0x11, 0x13, 0x12}}[d]
		m = color.Palette{color.NRGBA{}}
		for k := 1; k <= neFineVeilN; k++ {
			m = append(m, color.NRGBA{page[0], page[1], page[2], uint8(math.Round(255 * neFineVeilA * float64(k) / neFineVeilN))})
		}
		p[neFineVeil][d] = m
	}
	return
}()

// neFineTreeRGB — the crowns' five greens (neGlyphTreeRGB), t = 0 … 4.
func neFineTreeRGB(t float64) [3]uint8 {
	i := int(math.Max(0, math.Min(3, math.Floor(t))))
	return neHMMixRGB(neGlyphTreeRGB[i], neGlyphTreeRGB[i+1], t-float64(i))
}

// neFineInk — the palette index of one hexagon. veil 0 … neFineVeilN: how much of it does NOT match.
func neFineInk(sheet int, r *neHMRow, veil int) uint8 {
	keep := 1 - neFineVeilW*float64(veil)/neFineVeilN
	switch sheet {
	case neFineVeil:
		return uint8(veil)
	case neFineMosaic:
		if !r.ok {
			return 0
		}
		if !r.known() {
			return 1
		}
		k := int(math.Round(neHMWeight(neHMStrOf(r.tall()), neHMFadeOf(r.share)) * keep * neFineSteps))
		if k < 1 {
			return 0
		}
		return uint8(2 + neHMHue(r.dev())*neFineSteps + k - 1)
	}
	if !r.ok {
		return 0
	}
	// the faces weigh by the density of tree tops, which saturates (troBucket); the root of the share comes closest to it:
	// mean opacity of the heights over Austria .79, faces .79 (share itself: .71, and .35 for .49 under a filter)
	k := int(math.Round(math.Max(1, math.Round(math.Sqrt(r.share)*8)) * keep))
	if k < 1 {
		return 0
	}
	if sheet == neFineHeights {
		t := int(math.Round((r.stand - neGlyphThMinM) / (neGlyphThMaxM - neGlyphThMinM) * (neFineHeightN - 1)))
		return uint8(1 + max(0, min(neFineHeightN-1, t))*4 + (k+1)/2 - 1)
	}
	// the tree sheet's tone (troTone) reads the mean of the tops + 3.5 m; the stand's height lies 10.4 m over that mean
	// (median of the res-7 cells, 2026-12)
	m := r.stand - 6.9
	t := m / 10
	if m < 10 {
		t = (m - 2.5) / 7.5
	}
	return uint8(1 + max(0, min(neFineTones-1, int(math.Round(t/4*(neFineTones-1)))))*8 + k - 1)
}

// neFineVeilOf — the veil step per hexagon from the sample's fold; nil fold = no filter. A res-8 hexagon asks its seven
// children. ok = the sample knows the place.
func neFineVeilOf(sp *neSamp, f9 []uint8, id uint64, res int) (veil int, ok bool) {
	if f9 == nil {
		return 0, true
	}
	hit, n := 0, 0
	add := func(id uint64) {
		q := sort.Search(len(sp.ids9), func(i int) bool { return sp.ids9[i] >= id })
		if q < len(sp.ids9) && sp.ids9[q] == id {
			hit += int(f9[q])
			n += sp.n9(q)
		}
	}
	if res == 9 {
		add(id)
	} else {
		for d := uint64(0); d < 7; d++ {
			add(id&^(0xF<<52)&^(7<<18) | 9<<52 | d<<18)
		}
	}
	if n == 0 {
		return neFineVeilN, false
	}
	return int(math.Ceil((1 - float64(hit)/float64(n)) * neFineVeilN)), true
}

// neFineRender — one box. t may be nil for the veil alone; veilOf = neFineVeilOf over the filter's fold.
func neFineRender(t *neHMNat, veilOf func(id uint64, res int) (int, bool), sheet, level int, g *neGlyphTileGeom, w, s, ee, n float64, dark int) *image.Paletted {
	img := image.NewPaletted(image.Rect(0, 0, g.pw, g.ph), neFinePals[sheet][dark])
	res, px := 8+level, g.lod.px
	mg := []float64{10, 4}[level] // frame units: one hexagon beyond the picture
	deg := (mg + neFineBleed/px) * 0.00117
	cs, err := h3.PolygonToCells(h3.GeoPolygon{GeoLoop: h3.GeoLoop{h3.NewLatLng(s-deg, w-deg), h3.NewLatLng(s-deg, ee+deg), h3.NewLatLng(n+deg, ee+deg), h3.NewLatLng(n+deg, w-deg)}}, res)
	if err != nil {
		return img
	}
	x0, y0 := g.x0-mg, g.y0-mg
	x1, y1 := g.x0+float64(g.pw)/px+mg, g.y0+float64(g.ph)/px+mg
	var poly [6][2]float64
	for _, c := range cs {
		id := uint64(c)
		var r neHMRow
		if sheet != neFineVeil {
			l := &t.lv[10-res]
			q := l.find(id)
			if q < 0 {
				continue
			}
			r = l.row(q)
		}
		veil, ok := veilOf(id, res)
		if sheet == neFineVeil && !ok {
			continue
		}
		ink := neFineInk(sheet, &r, veil)
		if ink == 0 {
			continue
		}
		fx, fy := neGlyphProj(neCellCentre(id))
		if fx < x0 || fx > x1 || fy < y0 || fy > y1 {
			continue
		}
		cx, cy := (fx-g.x0)*px, (fy-g.y0)*px
		for v, h := range neHMHex(id) {
			dx, dy := h[0]*px, h[1]*px
			poly[v] = [2]float64{cx + dx + math.Copysign(0.05, dx), cy + dy + math.Copysign(0.05, dy)}
		}
		neFillPoly(img, poly[:], ink)
	}
	return img
}

func handleNEGlyphFine(w http.ResponseWriter, r *http.Request) {
	h, q := w.Header(), r.URL.Query()
	h.Set("Access-Control-Allow-Origin", "*")
	sheet, ok := neFineSheets[q.Get("s")]
	level, e1 := strconv.Atoi(q.Get("l"))
	i, e2 := strconv.Atoi(q.Get("i"))
	j, e3 := strconv.Atoi(q.Get("j"))
	f := strings.TrimSpace(q.Get("f"))
	if !ok || e1 != nil || e2 != nil || e3 != nil || level < 0 || level >= len(neFineLOD) || (sheet == neFineVeil && f == "") {
		apiError(w, "s=mosaic|heights|trees|veil, l=0|1, i= and j= (floor of lon, lat by 1° or 0.5°) are required; the veil needs f=", 400)
		return
	}
	if len(f) > 2048 {
		apiError(w, "f too long", 413)
		return
	}
	L := neFineLOD[level]
	if we, so := float64(i)*L.deg, float64(j)*L.deg; we >= neMVTAustria[2] || we+L.deg <= neMVTAustria[0] || so >= neMVTAustria[3] || so+L.deg <= neMVTAustria[1] {
		h.Set("Cache-Control", "public, max-age=86400")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := neGlyphLoadFrame(); err != nil {
		apiError(w, "glyph frame unavailable", 503)
		return
	}
	wait := func(msg, sec string) {
		h.Set("Cache-Control", "no-store")
		h.Set("Retry-After", sec)
		apiError(w, msg, 503)
	}
	var e *neFiltExpr
	var sp *neSamp
	key := "fine4/" + q.Get("s")
	if f != "" {
		if sp = neSampGet(); sp == nil {
			wait("national sample not built yet", "120")
			return
		}
		if p := neFiltParse(f); len(p.Groups) > 0 {
			e = p
			key += "/" + sp.Hdr.State + "/" + p.riskKey()
		} else if sheet == neFineVeil {
			w.WriteHeader(http.StatusNoContent) // nothing in it the sample can answer: no veil
			return
		}
	}
	var t *neHMNat
	if sheet != neFineVeil {
		if t = neHMGet(); t == nil {
			neHMPoke()
			wait("the height mosaic is being loaded", "30")
			return
		}
		key += "/" + neHMKey()
	}
	dark := 0
	if q.Get("th") == "d" {
		dark = 1
	}
	key += fmt.Sprintf("/%d/%d/%d/%d", dark, level, i, j)
	etag := `"n` + neGlyphTileHash(key) + `"`
	h.Set("X-NE-Notice", NENotice())
	h.Set("Cache-Control", "public, max-age=3600")
	h.Set("ETag", etag)
	if inm := r.Header.Get("If-None-Match"); inm != "" && etagMatches(inm, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	send := func(b []byte) {
		h.Set("Content-Type", "image/png")
		h.Set("Content-Length", strconv.Itoa(len(b)))
		_, _ = w.Write(b)
	}
	if b, ok := neGlyphTileLRU.get(key); ok {
		send(b)
		return
	}
	g, we, so, ee, no, ok := neGlyphTileGeomBleed(L, i, j, neFineBleed)
	if !ok {
		apiError(w, "tile geometry", 500)
		return
	}
	leave, ok := neTileQueueEnter(w, r) // the visitor's own turn among the picture tiles
	if !ok {
		return
	}
	defer leave()
	select {
	case neGlyphRenderGate <- struct{}{}:
		defer func() { <-neGlyphRenderGate }()
	case <-r.Context().Done():
		return
	}
	if b, ok := neGlyphTileLRU.get(key); ok { // painted while this one waited
		send(b)
		return
	}
	var f9 []uint8
	if e != nil {
		f9 = sp.fold9(e)
	}
	veilOf := func(id uint64, res int) (int, bool) { return neFineVeilOf(sp, f9, id, res) }
	var buf bytes.Buffer
	if png.Encode(&buf, neFineRender(t, veilOf, sheet, level, &g, we, so, ee, no, dark)) != nil {
		h.Del("ETag")
		apiError(w, "tile render failed", 500)
		return
	}
	neGlyphTileLRU.put(key, buf.Bytes())
	send(buf.Bytes())
}

// neGlyphFineCSS — the pictures' own seams are cut as every see-through tile is (docs/ne-glyph.md §Tile seams).
const neGlyphFineCSS = `
/* the fine sheet (ne_glyph_fine.go): lies over the faces' colour; that is cut away (clipPath) where fine tiles stand */svg.glyph .fns{pointer-events:none}svg.glyph .fns image{image-rendering:auto}svg.glyph .fns>g>.tb{transition:opacity .35s ease-out}svg.glyph .fns>g>.tb.n{opacity:0}svg.glyph .fns.out{opacity:0;transition:opacity .3s}svg.glyph.fn-t .tro .tc{clip-path:url(#fn-ct)}svg.glyph.fn-v .fv{clip-path:url(#fn-cv)}/* the faces' white gaps step back with their colour: one grid on screen */svg.glyph .tro .thg{transition:opacity .35s}svg.glyph.fn-t:not(.v-ortho) .tro .thg{opacity:.95}svg.glyph.fn-t .hx,svg.glyph.fn-v .hx{stroke-opacity:.3}
@supports (mix-blend-mode:plus-lighter) and (not (font:-apple-system-body)){svg.glyph .fns>g{isolation:isolate}svg.glyph .fns>g>.tb{mix-blend-mode:plus-lighter}}
@media(prefers-reduced-motion:reduce){svg.glyph .fns>g>.tb,svg.glyph .fns.out{transition:none}}
`

// neGlyphFineJS — runs inside the glyph IIFE. Two slots, t = the trees' sheet and v = the veil; each holds the set on
// screen (S) and, while the level changes, the next one (X). A set is one answer (sheet, filter, theme) at one level.
// Nothing is asked before the map has rested, nothing is shown before the whole view is there.
const neGlyphFineJS = `
var FN_LOD=[[1,1],[.5,2]]/* neFineLOD: box in degrees, tile px a frame unit */,FN_B=3,FN_KEEP=40,FN_REST=700,fine={t:{S:null,X:null},v:{S:null,X:null},T:0,has:[],w:null};
function fnLevel(s){return s<.12?-1/* the faces themselves are under 3 px: a phone's Austria */:s<.8?0:1}
function fnSheet(){return hmOn()?'mosaic':thOn()?'heights':'trees'}
/* what the slot should show; null = nothing (or the coarse sheet itself is still waiting for its answer) */
function fnWant(k){if(hi.on||!proj||!cells.length)return null;var fa=fltActive(),f='';if(fa){if(!fvHeld())return null;if(fv.d.share)f=fv.f}
 if(k==='t'){if(!troVis()||!tro.pk)return null;return{s:fnSheet(),f:f}}
 return f&&fvOn()&&!subVis()&&!troVis()/* the trees' sheet carries the veil in its own ink */?{s:'veil',f:f}:null}
function fnBase(w){return w.s+'|'+w.f+'|'+(thDk()?1:0)}
function fnDrop(S){if(!S)return;S.x=true;for(var k in S.m)if(S.m[k].url)URL.revokeObjectURL(S.m[k].url);if(S.g.parentNode)S.g.parentNode.removeChild(S.g)}
/* the boxes of a level that hold a face of the frame: nothing is asked for abroad */
function fnHas(l){if(fine.has[l])return fine.has[l];var h={},L=FN_LOD[l][0],r=22,i,q;for(i=0;i<cells.length;i++)for(q=0;q<4;q++){var a=lonlat(cells[i][0]+(q&1?r:-r),cells[i][1]+(q&2?r:-r));h[Math.floor(a[0]/L)+'/'+Math.floor(a[1]/L)]=1}return fine.has[l]=h}
function fnBox(l,i,j){var L=FN_LOD[l][0],x=px(i*L),y=py((j+1)*L);return{k:i+'/'+j,i:i,j:j,x:x,y:y,w:px((i+1)*L)-x,h:py(j*L)-y}}
function fnView(l){var L=FN_LOD[l][0],a=lonlat(vb.x,vb.y+vb.h),b=lonlat(vb.x+vb.w,vb.y),h=fnHas(l),o=[],cx=vb.x+vb.w/2,cy=vb.y+vb.h/2;for(var i=Math.floor(a[0]/L);i<=Math.floor(b[0]/L);i++)for(var j=Math.floor(a[1]/L);j<=Math.floor(b[1]/L);j++)if(h[i+'/'+j]){var t=fnBox(l,i,j);t.d=Math.hypot(t.x+t.w/2-cx,t.y+t.h/2-cy);o.push(t)}return o.sort(function(p,q){return p.d-q.d})}
/* called at every change of view, filter, sheet or theme: cheap. A set that answers another question goes at once, the coarse colour below is already the new one */
function fineSync(){if(typeof fine!=='object'||!fine||!proj)return;var any=false;['t','v'].forEach(function(k){var sl=fine[k],w=fnWant(k),b=w?fnBase(w):'';if(sl.X&&sl.X.b!==b){fnDrop(sl.X);sl.X=null}if(sl.S&&sl.S.b!==b){if(hi.on&&fine.hold)return;fnDrop(sl.S);sl.S=null;fnClip(k)}if(w)any=true});clearTimeout(fine.T);if(!any&&!fine.t.S&&!fine.v.S&&(hi.on||W/vb.w<HI_MIN))return;fine.T=setTimeout(fineGo,fine.t.S||fine.v.S?300:FN_REST)}
function fineGo(){if(hi.on)return;if(document.hidden||gst()||applying||hi.fly){fine.T=setTimeout(fineGo,400);return}if(navigator.connection&&navigator.connection.saveData)return;var l=fnLevel(svgRect().width/vb.w);
 ['t','v'].forEach(function(k){var sl=fine[k],w=fnWant(k);if(!w||l<0){if(sl.X)fnDrop(sl.X);if(sl.S)fnDrop(sl.S);sl.X=sl.S=null;fnClip(k);return}var b=fnBase(w),S=sl.S&&sl.S.l===l?sl.S:sl.X&&sl.X.l===l?sl.X:null;if(!S||S===sl.S){if(sl.X){fnDrop(sl.X);sl.X=null}}if(!S){S={b:b,l:l,k:k,s:w.s,f:w.f,d:thDk()?1:0,m:{},g:document.createElementNS('http://www.w3.org/2000/svg','g'),x:false};if(sl.S)sl.X=S;else sl.S=S}fnHost(k).appendChild(S.g);fnView(l).forEach(function(t){fnLoad(S,t)});fnDone(S)});fnWarm()}
function fnLoad(S,t){var e=S.m[t.k];if(e&&(e.st!==3||e.n>3||Date.now()<e.at))return;e=S.m[t.k]={st:0,t:t,n:e?e.n:0};hiGo(function(){return S.x?Promise.reject(new Error('gone')):fetch('/api/v1/ne/glyph/fine?r=4&s='+S.s+'&l='+S.l+'&i='+t.i+'&j='+t.j+(S.f?'&f='+encodeURIComponent(S.f):'')+(S.d?'&th=d':''),{credentials:'omit',headers:HG_H})},{lo:1}).then(function(r){if(!r.ok)throw hiErr(r);return r.status===204?null:r.blob()}).then(function(b){if(S.x)return;if(!b){e.st=2;fnDone(S);return}var u=URL.createObjectURL(b);hiDecode(u,function(){if(S.x){URL.revokeObjectURL(u);return}e.url=u;e.st=1;fnDone(S)})}).catch(function(x){if(S.x)return;e.st=3;e.n++;e.at=Date.now()+Math.max(3,Math.min(120,x&&x.ra||0))*1000;if(e.n===1)dbgLog('fine sheet: '+(x&&x.message||x));fnDone(S);if(e.n<=3)setTimeout(function(){if(!S.x)fineSync()},e.at-Date.now()+50)})}
/* the picture of one box: placed on the server's whole-pixel grid, seen through a window of exactly the box */
function fnPic(S,e){var t=e.t,P=FN_LOD[S.l][1],im=document.createElementNS('http://www.w3.org/2000/svg','image'),X0=Math.round(t.x*P-FN_B),Y0=Math.round(t.y*P-FN_B),X1=Math.round((t.x+t.w)*P+FN_B),Y1=Math.round((t.y+t.h)*P+FN_B);im.setAttribute('x',X0/P);im.setAttribute('y',Y0/P);im.setAttribute('width',(X1-X0)/P);im.setAttribute('height',(Y1-Y0)/P);im.setAttribute('preserveAspectRatio','none');im.setAttribute('href',e.url);im.setAttributeNS('http://www.w3.org/1999/xlink','href',e.url);e.bx=tileBox(t,im);e.bx.classList.add('n');S.g.appendChild(e.bx)}
function fnDone(S){var sl=fine[S.k],v=fnView(S.l),nw=[],bad=0,i;if(S.x||(sl.S!==S&&sl.X!==S))return;for(i=0;i<v.length;i++){var e=S.m[v[i].k];if(!e||e.st===0)return;if(e.st===3)bad++;else if(!e.up)nw.push(e)}if(bad&&S===sl.X)return;/* the next level replaces only as a whole */nw.forEach(function(e){e.up=1;if(e.st===1)fnPic(S,e)});if(!nw.length&&(S===sl.S||S.fade))return;S.fade=(S.fade||0)+1;
 var pc=nw.filter(function(e){return e.bx}),n=0,go=function(){S.fade--;if(S.x)return;if(sl.X===S){fnDrop(sl.S);sl.S=S;sl.X=null}nw.forEach(function(e){e.in=1});fnCull(S);fnClip(S.k)},wt=function(){/* the faces' colour goes only when the pictures ARE there: a clock of 420 ms ran out before a busy page had drawn the first frame of the fade, and the map stood blank */if(S.x||n++>60||pc.every(function(e){return !e.bx.isConnected||+getComputedStyle(e.bx).opacity>.98}))go();else setTimeout(wt,50)};
 requestAnimationFrame(function(){requestAnimationFrame(function(){pc.forEach(function(e){e.bx.classList.remove('n')});setTimeout(wt,rm?0:50)})})}
/* far away boxes go when there are many: a level-1 picture is 4.5 MB decoded */
function fnCull(S){var ks=Object.keys(S.m).filter(function(k){return S.m[k].bx}),cx=vb.x+vb.w/2,cy=vb.y+vb.h/2;if(ks.length<=FN_KEEP)return;var on={};fnView(S.l).forEach(function(t){on[t.k]=1});ks.filter(function(k){return !on[k]}).sort(function(a,b){var p=S.m[a].t,q=S.m[b].t;return Math.hypot(q.x-cx,q.y-cy)-Math.hypot(p.x-cx,p.y-cy)}).slice(0,ks.length-FN_KEEP).forEach(function(k){var e=S.m[k];URL.revokeObjectURL(e.url);S.g.removeChild(e.bx);delete S.m[k]})}
/* the coarse colour stays only where no fine tile stands: one path of boxes */
function fnClip(k){var sl=fine[k],S=sl.S,id='fn-c'+k,c=document.getElementById(id),h,o='';if(!S){svg.classList.remove('fn-'+k);return}h=fnHas(S.l);if(!Object.keys(S.m).some(function(q){return S.m[q].in}))return;for(var q in h){if(S.m[q]&&S.m[q].in)continue;var p=q.split('/'),t=fnBox(S.l,+p[0],+p[1]);o+='M'+t.x+' '+t.y+'h'+t.w+'v'+t.h+'h'+(-t.w)+'z'}if(!c){c=document.createElementNS('http://www.w3.org/2000/svg','clipPath');c.setAttribute('id',id);c.appendChild(document.createElementNS('http://www.w3.org/2000/svg','path'));svg.insertBefore(c,svg.firstChild)}c.firstChild.setAttribute('d',o||'M0 0');svg.classList.add('fn-'+k)}
/* homes: the veil right over the faces, the trees' sheet right over its coarse self */
function fnHost(k){var sl=fine[k],a=k==='v'?(hexG||dots):tro.g;if(!sl.g){sl.g=document.createElementNS('http://www.w3.org/2000/svg','g');sl.g.setAttribute('class','fns')}sl.g.classList.remove('out');if(a&&a.parentNode===svg&&sl.g.previousSibling!==a)svg.insertBefore(sl.g,a.nextSibling);fnFade();if(gfOn())gfHost();return sl.g}
function fnFade(){if(typeof fine!=='object'||!fine)return;var gk=gfVeil();if(fine.v.g)fine.v.g.setAttribute('opacity',gk.toFixed(2));if(fine.t.g&&tro.g)fine.t.g.setAttribute('opacity',tro.g.getAttribute('opacity')||1)}

/* From 8x on the cells themselves can be drawn. A reader who rests there gets them without asking: every picture of the view is fetched in the slow lane first, until none is unfinished (pend=, late=), and only then the map switches; what was on screen stays until the last of them stands. Never after the reader chose the overview (auto.opt), nor with something pinned */
function fnWarmOK(){return !!proj&&!hi.on&&!auto.opt&&!picked&&!tour.run&&!hi.fly&&!applying&&!document.hidden&&W/vb.w>=HI_MIN}
function fnWarmKey(){return[vb.x.toFixed(1),vb.y.toFixed(1),vb.w.toFixed(1),flt.f,view,hi.tree?treeX():'',rd.on,cg.on,df.on,subVis()].join('|')}
function fnWarmURLs(){var lod=hiLOD(),o=[],vs=[''];if(view)vs.push(view);if(cg.on)vs.push('chg');if(df.on)vs.push('dif');if(rd.on)vs.push('rd');if(fltActive())vs.push('flt');if(subVis()&&!sb.err)vs.push(subView());if(hi.tree&&(hiSheet()||hmOn()))vs.push('tree');hiWant(lod).forEach(function(t){vs.forEach(function(v){o.push(hiURL(t,v,false))})});return o}
function fnWarm(){if(!fnWarmOK())return;var k=fnWarmKey();if(fine.w&&fine.w.k===k)return;var w=fine.w={k:k,n:0};clearTimeout(fine.wT);fine.wT=setTimeout(function(){fnWarmGo(w,fnWarmURLs(),0)},1300)}
function fnWarmGo(w,us,n){if(fine.w!==w||!fnWarmOK()||fnWarmKey()!==w.k){if(fine.w===w)fine.w=null;return}w.o=us.length;ldKick();var left=us.length,again=[],fin=function(){w.o=--left;if(left)return;if(fine.w!==w)return;if(!again.length){fnSwitch(w);return}if(n>=12)return;/* the overview with its fine sheet stays */fine.wT=setTimeout(function(){fnWarmGo(w,again,n+1)},4000)};
 us.forEach(function(u){hiGo(function(){return fine.w!==w||fnWarmKey()!==w.k?Promise.reject(new Error('gone')):fetch(u,{credentials:'omit',headers:HG_H})},{lo:1}).then(function(r){var m=r.headers.get('X-NE-Tile')||'';if(!r.ok||/(^|;)(pend|late)=[1-9]/.test(m))again.push(u);return r.blob()}).then(fin,function(){again.push(u);fin()})})}
function fnSwitch(w){if(!fnWarmOK()||fnWarmKey()!==w.k||gst()){fine.w=null;fineSync();return}fine.hold=true;hiOn();if(!hi.on){fine.hold=false;return}auto.by=true;var t0=Date.now(),end=function(){if(hi.on&&hi.left>0&&Date.now()-t0<5000){setTimeout(end,120);return}fine.hold=false;['t','v'].forEach(function(k){if(fine[k].g)fine[k].g.classList.add('out')});setTimeout(fineSync,rm?0:320)};setTimeout(end,250);if(!hiOn.w){hiOn.w=1;showHint(coarse?'full resolution \u00b7 every hexagon is one cell \u00b7 \u2922 goes back':'full resolution \u00b7 every hexagon is one cell \u00b7 esc goes back',2600)}}
`
