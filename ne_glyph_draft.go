// ne_glyph_draft.go — the landing page in the first minute after a restart.
//
// Three things on the page need the walk over every report file (~1 GB, 40–60 s on a cold start):
// the declared ink (how often a place was digested), the change marks and the daily chart. All else
// — frame, observed layer, KG of a cell, find index, coverage figures, every full-resolution tile —
// is in memory once the store is loaded. Until 2026-12-31 the whole page waited for the walk (59 s).
//
//	start → neDraftPrime: draft glyph + coverage figures from memory (no report file is read)
//	"/"   → served at once; data-draft on the figure while the walk runs, missing parts say so
//	page  → polls GET /api/v1/ne/glyph?part=late, {ready:false} until the walk landed, then the late
//	        parts in one answer; swapped in place (drTake) — no reload, view and selection stay
//
// A draft row has chunks = 0 and is never handed out as if it were the figure: /ne/glyph answers 503
// without ?draft=1 (the page's own request), and its JSON says "draft":true. Nothing is kept on disk
// (AGENTS.md invariant 16).
package main

import (
	"log"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/uber/h3-go/v4"
)

var (
	neDraftOn    atomic.Bool // the coverage keeper runs (server mode): requests never compute coverage themselves
	neDraftGlyph atomic.Pointer[neGlyph]
	neDraftCov   atomic.Pointer[map[string]interface{}]
)

// neLandingReady — the walk landed: glyph and coverage memo are the real ones. The memo is stored
// after the glyph is built, so true means both. Outside server mode there is nothing to wait for.
func neLandingReady() bool {
	if !neDraftOn.Load() {
		return true
	}
	_, ok := StatsMemoAge("ne_coverage")
	return ok
}

// neDraftPrime — first step of the keeper, before the walk.
func neDraftPrime() {
	t0 := time.Now()
	cov, obsKGs := neCoverageHeld()
	neDraftCov.Store(&cov)
	if g := neGlyphMake(nil, neDraftKGs(), obsKGs, time.Now()); g != nil {
		neDraftGlyph.Store(g)
	}
	log.Printf("ne landing: draft ready in %s (served until the reports walk lands)", time.Since(t0).Round(time.Millisecond))
}

// neDraftDone — the real glyph is there: the draft's megabytes go.
func neDraftDone() {
	neDraftGlyph.Store(nil)
	neDraftCov.Store(nil)
}

// neDraftStats — what neCoverageStats answers while there is no memo. Never computes.
func neDraftStats() map[string]interface{} {
	out := map[string]interface{}{"stats_refreshing": true}
	if p := neDraftCov.Load(); p != nil {
		for k, v := range *p {
			out[k] = v
		}
	}
	return out
}

// neDraftKGs — res-7 cell → KG → res-9 chunks in the store: the KG a cell belongs to, without reports.
func neDraftKGs() map[uint64]map[string]int {
	neStore.mu.RLock()
	defer neStore.mu.RUnlock()
	out := make(map[uint64]map[string]int, 17000)
	var last, parent uint64
	for _, r := range neStore.refs { // sorted by C9: one parent lookup per chunk
		if r.C9 != last {
			last = r.C9
			p, err := h3.Cell(r.C9).Parent(neGlyphRes)
			if err != nil {
				parent = 0
				continue
			}
			parent = uint64(p)
		}
		if parent == 0 || int(r.KG) >= len(neStore.kgs) || neStore.kgs[r.KG] == nil {
			continue
		}
		m := out[parent]
		if m == nil {
			m = map[string]int{}
			out[parent] = m
		}
		m[neStore.kgs[r.KG].KG]++
	}
	return out
}

// neGlyphInk — the dot paths inside g.dt and the figure's label, cut from the rendered SVG.
func neGlyphInk(svg string) (dt, label string) {
	if _, s, ok := strings.Cut(svg, `aria-label="`); ok {
		label, _, _ = strings.Cut(s, `"`)
	}
	if _, s, ok := strings.Cut(svg, `<g class="dt`); ok {
		if _, s, ok = strings.Cut(s, ">"); ok {
			dt, _, _ = strings.Cut(s, `</g><circle class="ping"`)
		}
	}
	return
}

// handleNEGlyphLate — GET /api/v1/ne/glyph?part=late: the parts a draft page lacks.
func handleNEGlyphLate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	g := neGlyphCurrent()
	if !neLandingReady() || g == nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{"ready": false, "retry_ms": 2500})
		return
	}
	dt, label := neGlyphInk(g.SVG)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"ready": true, "dt": dt, "label": label, "picks": neGlyphPicksJSON(g), "cs": g.Big,
		"coverage": peerText(neCoverageText()), "contrib": peerText(neContribChartHTML()),
	})
}

const neGlyphDraftCSS = `
.glyph-draft{position:absolute;left:8px;top:8px;max-width:calc(100% - 16px);box-sizing:border-box;font-size:var(--fz2);line-height:1.4;color:var(--mut);background:var(--bg);border:1px solid var(--rule);border-radius:3px;padding:.15em .5em;pointer-events:none;transition:opacity .4s}.glyph-draft.off{opacity:0}
svg.glyph .dt.dr path.e{stroke:var(--gink);opacity:.22}`

const neGlyphDraftHTML = `<div class="glyph-draft" role="status">map ready · digest history and change are still being counted</div>`

// neGlyphDraftJS — see the header. The late dot paths take the places of the draft's (dr.old); what the
// script itself put into g.dt (subsidy, filter, time strip) stays where it is.
const neGlyphDraftJS = `
/* ── draft page (first minute after a restart, ne_glyph_draft.go): the late parts are polled and swapped in place ── */
var dr={on:fig.hasAttribute('data-draft'),old:[].slice.call(dots.children),n:0,t:0};
function drTxt(){return data&&data.draft?'still being counted':'not digested yet'}
function drPoll(ms){clearTimeout(dr.t);dr.t=setTimeout(function(){if(document.hidden)return;/* visibilitychange asks again */fetch('/api/v1/ne/glyph?part=late',{credentials:'omit',cache:'no-store'}).then(jsonOf).then(function(j){dr.n=0;if(!j.ready){drPoll(j.retry_ms||2500);return}return drTake(j)}).catch(function(e){dbgLog('late parts: '+(e&&e.message||e));if(dr.on)drPoll(Math.min(15000,2500*Math.pow(2,dr.n++)))})},ms)}
function drTake(j){/* the cells first, then everything in one go: no moment where dots and cards disagree */
 return(load||Promise.resolve()).catch(function(){}).then(function(){return data&&data.draft?fetch('/api/v1/ne/glyph',{credentials:'omit',cache:'no-cache'}).then(jsonOf):null}).then(function(d){if(!dr.on)return;dr.on=false;drInk(j);if(d)drData(d);drPage(j);fig.removeAttribute('data-draft');var n=fig.querySelector('.glyph-draft');if(n){n.classList.add('off');setTimeout(function(){n.remove()},450)}
  try{picks=JSON.parse(j.picks)}catch(e){}if(blank()&&!location.hash){tour.on=picks.length>1;tour.left=6;pause(800)}idleArm();if(tl.d)tlPaint(true);dbgLog('late parts in')})}
function drInk(j){var g=document.createElementNS('http://www.w3.org/2000/svg','g'),e0=null,at=null,i;g.innerHTML=j.dt;for(i=0;i<dr.old.length;i++){if(dr.old[i].classList.contains('e'))e0=dr.old[i];else if(!at)at=dr.old[i]}
 if(!at)at=dots.querySelector('path.tl,path.fv');var ne=g.querySelector('path.e');if(ne)dots.insertBefore(ne,e0||dots.firstChild);while(g.firstChild)dots.insertBefore(g.firstChild,at);dr.old.forEach(function(p){p.remove()});dr.old=[];dots.classList.remove('dr');svg.setAttribute('aria-label',j.label);try{csLoad(j.cs)}catch(e){}}
function drData(d){data=d;cells=d.cells;kgs=d.kgs;agg=null;/* same frame, same order: grid, pins and selections by index stay valid */
 if(hexBuilt){if(hexG)hexG.remove();hexG=null;hexTiles=[];hexBuilt=false;blendK='';buildHex()}
 if(sel){var a=kgAgg()[sel.code];if(a){sel.a=a;sel.idx=a.idx}sel.row=selRow()}if(asel){asel.a=aggOf(asel.idx);asel.row=areaRow(asel)}
 if(tl.d)tlMap();if(pk&&pk.t==='cell')picked=cells[pk.i];else if(pk&&(pk.t==='kg'||pk.t==='adm'))picked=sel?sel.row:asel?asel.row:picked;if(picked)recard()}
function drPage(j){var c=document.getElementById('ne-coverage'),b=document.getElementById('ne-contrib');if(c)c.innerHTML=j.coverage;if(!b)return;b.innerHTML=j.contrib;/* scripts set through innerHTML do not run: put them in again */[].forEach.call(b.querySelectorAll('script:not([type])'),function(s){var n=document.createElement('script');n.textContent=s.textContent;s.replaceWith(n)})}
if(dr.on){drPoll(1500);document.addEventListener('visibilitychange',function(){if(!document.hidden&&dr.on)drPoll(200)})}
`
