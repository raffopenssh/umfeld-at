// ne_glyph_draft.go — the landing page in the first minute after a restart.
//
// Three things on the page need the walk over every report file (~1 GB, 40–60 s on a cold start):
// the declared ink (how often a place was digested), the change marks and the daily chart. All else
// — frame, observed layer, KG of a cell, find index, coverage figures, every full-resolution tile —
// is in memory once the store is loaded. Until 2026-12-31 the whole page waited for the walk (59 s).
//
//	start → neDraftPrime: draft glyph + coverage figures from memory (no report file is read)
//	"/"   → served at once; data-draft on the figure while the walk runs, missing parts say so
//	page  → polls GET /api/v1/ne/glyph?part=late&need=…: each part as soon as it is there. Lines marked
//	        data-late (tree count, coverage) fill one by one (drFill), the walk's parts in one step
//	        (drTake) — no reload, view and selection stay, a placeholder has the size of what it stands for
//
// A draft row has chunks = 0 and is never handed out as if it were the figure: /ne/glyph answers 503
// without ?draft=1 (the page's own request), and its JSON says "draft":true. Nothing is kept on disk
// (AGENTS.md invariant 16).
package main

import (
	"log"
	"net/http"
	"strconv"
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

// neDraftBusy — "ask again": the page's tile queue waits (429 + X-NE-Busy, no try used up), others get a 503.
func neDraftBusy(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Retry-After", "3")
	code := http.StatusServiceUnavailable
	if r.Header.Get(neTileQueueHeader) == "1" {
		h.Set("X-NE-Busy", strconv.Itoa(neTileQueueCap()))
		code = http.StatusTooManyRequests
	}
	writeJSON(w, code, map[string]interface{}{"error": "the digest history is still being counted after a restart", "status": code, "retry_after_s": 3})
}

// handleNEGlyphLate — GET /api/v1/ne/glyph?part=late&need=walk,trees,coverage: what the page was sent
// without. Each part comes as soon as it is there; late[] = still outstanding, ask again in retry_ms.
//
//	walk      ready + dt, label, picks, cs, contrib (one step on the page: drTake)
//	trees     the sentence with the national tree count (observed-layer peer's stand index, seconds)
//	coverage  the coverage line (peer check in, walk landed)
func handleNEGlyphLate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	g := neGlyphCurrent()
	ready := neLandingReady() && g != nil
	need := r.URL.Query().Get("need")
	if need == "" {
		need = "walk"
	}
	late, retry := []string{}, 0
	wait := func(part string, ms int) {
		late = append(late, part)
		if retry == 0 || ms < retry {
			retry = ms
		}
	}
	out := map[string]interface{}{"ready": ready}
	for _, p := range strings.Split(need, ",") {
		switch p {
		case "walk":
			if !ready {
				wait(p, 2500)
				continue
			}
			dt, label := neGlyphInk(g.SVG)
			out["dt"], out["label"], out["picks"], out["cs"] = dt, label, neGlyphPicksJSON(g), g.Big
			out["contrib"] = peerText(neContribChartHTML())
		case "trees":
			s, final := publicTreesText()
			if !neStandsPending() {
				out[p] = peerText(s)
			}
			if !final {
				ms := 1500
				if !neStandsPending() {
					ms = 30000 // the peer did not answer: the plain line stands, now and then a look
				}
				wait(p, ms)
			}
		case "coverage":
			out[p] = peerText(neCoverageText())
			switch st := PeerNEState(); {
			case peerNEPending() || !ready:
				wait(p, 2500)
			case st != nil && !st.Reachable:
				wait(p, 30000)
			}
		}
	}
	out["late"], out["retry_ms"] = late, retry
	writeJSON(w, http.StatusOK, out)
}

const neGlyphDraftCSS = `
.glyph-draft{position:absolute;left:8px;top:8px;max-width:calc(100% - 16px);box-sizing:border-box;font-size:var(--fz2);line-height:1.4;color:var(--mut);background:var(--bg);border:1px solid var(--rule);border-radius:3px;padding:.15em .5em;pointer-events:none;transition:opacity .4s}.glyph-draft.off{opacity:0}.glyph-draft i{display:inline-block;width:.38em;height:.38em;border-radius:50%;background:currentColor;margin-left:.6em;vertical-align:.12em;animation:latep 1.6s ease-in-out infinite}
svg.glyph .dt.dr path.e{stroke:var(--gink);opacity:.22}
.late-n{display:inline-block;width:10.5ch;height:.8em;border-radius:2px;background:var(--rule);vertical-align:-.05em;animation:latep 1.6s ease-in-out infinite}.late-n.sp{width:calc(3.2em + 6.5ch);max-width:40vw}
.late-w{visibility:hidden}.late-box{aspect-ratio:4.774;border-bottom:1px solid var(--rule);box-sizing:border-box;background:repeating-linear-gradient(90deg,var(--rule) 0 1.9%,transparent 1.9% 3.333%) bottom/93% 48% no-repeat;opacity:.6;animation:latep 1.6s ease-in-out infinite}
.late-in{animation:latei .5s ease-out}svg.glyph .dt.in{animation:latei .7s ease-out}@keyframes latep{50%{opacity:.35}}@keyframes latei{from{opacity:.25}}
@media(prefers-reduced-motion:reduce){.late-n,.late-box,.late-in,.glyph-draft i,svg.glyph .dt.in{animation:none}.glyph-draft{transition:none}}`

const neGlyphDraftHTML = `<div class="glyph-draft" role="status">counting changes<i aria-hidden="true"></i></div>`

// neGlyphDraftJS — see the header. The late dot paths take the places of the draft's (dr.old); what the
// script itself put into g.dt (subsidy, filter, time strip) stays where it is.
const neGlyphDraftJS = `
/* ── draft page (first minute after a restart, ne_glyph_draft.go): the late parts are polled and swapped in place ── */
var dr={on:fig.hasAttribute('data-draft'),old:[].slice.call(dots.children),n:0,k:0,t:0,h:{}};
function drTxt(){return data&&data.draft?'still being counted':'not digested yet'}
/* what this page still lacks: the walk's parts, and every element the server marked data-late (tree count, coverage line) */
function drNeed(){var a=[].map.call(document.querySelectorAll('[data-late]'),function(e){return e.dataset.late});if(dr.on)a.unshift('walk');return a}
function drPoll(ms){clearTimeout(dr.t);dr.t=setTimeout(function(){var q=drNeed();if(!q.length||document.hidden)return;/* visibilitychange asks again */fetch('/api/v1/ne/glyph?part=late&need='+q.join(','),{credentials:'omit',cache:'no-store'}).then(jsonOf).then(function(j){dr.n=0;drFill(j);var again=function(){if(drNeed().length&&(dr.on||++dr.k<60))drPoll(j.retry_ms||2500)};if(j.ready&&dr.on)return drTake(j).then(again);again()}).catch(function(e){dbgLog('late parts: '+(e&&e.message||e));if(drNeed().length)drPoll(Math.min(15000,2500*Math.pow(2,dr.n++)))})},ms)}
/* a line whose figure arrived: replaced only when it says something new, eased in, never while the reader has text selected in it */
function drFill(j){[].forEach.call(document.querySelectorAll('[data-late]'),function(e){var k=e.dataset.late,h=j[k];if(h==null)return;var s=window.getSelection&&getSelection();if(s&&!s.isCollapsed&&s.containsNode&&s.containsNode(e,true))return;if((j.late||[]).indexOf(k)<0)e.removeAttribute('data-late');if(dr.h[k]===h)return;dr.h[k]=h;var t=document.createElement('span');t.innerHTML=h;if(t.innerHTML===e.innerHTML)return;e.innerHTML=h;e.classList.remove('late-in');void e.offsetWidth;e.classList.add('late-in')})}
function drTake(j){/* the cells first, then everything in one go: no moment where dots and cards disagree */
 return(load||Promise.resolve()).catch(function(){}).then(function(){return data&&data.draft?fetch('/api/v1/ne/glyph',{credentials:'omit',cache:'no-cache'}).then(jsonOf):null}).then(function(d){if(!dr.on)return;dr.on=false;drInk(j);if(d)drData(d);drPage(j);fig.removeAttribute('data-draft');var n=fig.querySelector('.glyph-draft');if(n){n.classList.add('off');setTimeout(function(){n.remove()},450)}
  try{picks=JSON.parse(j.picks)}catch(e){}if(blank()&&!location.hash){tour.on=picks.length>1;tour.left=6;pause(800)}idleArm();if(tl.d)tlPaint(true);dbgLog('late parts in')})}
function drInk(j){var g=document.createElementNS('http://www.w3.org/2000/svg','g'),e0=null,at=null,i;g.innerHTML=j.dt;for(i=0;i<dr.old.length;i++){if(dr.old[i].classList.contains('e'))e0=dr.old[i];else if(!at)at=dr.old[i]}
 if(!at)at=dots.querySelector('path.tl,path.fv');var ne=g.querySelector('path.e');if(ne)dots.insertBefore(ne,e0||dots.firstChild);while(g.firstChild)dots.insertBefore(g.firstChild,at);dr.old.forEach(function(p){p.remove()});dr.old=[];dots.classList.remove('dr');dots.classList.add('in');setTimeout(function(){dots.classList.remove('in')},800);svg.setAttribute('aria-label',j.label);try{csLoad(j.cs)}catch(e){}}
function drData(d){data=d;cells=d.cells;kgs=d.kgs;agg=null;/* same frame, same order: grid, pins and selections by index stay valid */
 if(hexBuilt){if(hexG)hexG.remove();hexG=null;hexTiles=[];hexBuilt=false;blendK='';buildHex()}
 if(sel){var a=kgAgg()[sel.code];if(a){sel.a=a;sel.idx=a.idx}sel.row=selRow()}if(asel){asel.a=aggOf(asel.idx);asel.row=areaRow(asel)}
 tl.kg={};if(cg.on&&sel)tlKGLoad(sel.code);if(tl.d)tlMap();if(pk&&pk.t==='cell')picked=cells[pk.i];else if(pk&&(pk.t==='kg'||pk.t==='adm'))picked=sel?sel.row:asel?asel.row:picked;if(picked)recard()}
function drPage(j){var b=document.getElementById('ne-contrib');if(!b)return;b.innerHTML=j.contrib;b.classList.add('late-in');/* scripts set through innerHTML do not run: put them in again */[].forEach.call(b.querySelectorAll('script:not([type])'),function(s){var n=document.createElement('script');n.textContent=s.textContent;s.replaceWith(n)})}
function drGo(){if(!drNeed().length)return;drPoll(700);document.addEventListener('visibilitychange',function(){if(!document.hidden)drPoll(200)})}
if(document.readyState==='loading')document.addEventListener('DOMContentLoaded',drGo);else drGo();/* the marked lines stand below this script */
`
