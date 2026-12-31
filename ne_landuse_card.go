package main

// The private page's part of the area card: announced land use change and what the
// declared layer shows at the same cells (api_ne_ahead.go). Written into the page only
// for the private tier while ne_landuse.go is on; the public page has the bare hook
// (areaCard: window.ngMore) and no word of it.

import (
	"net/http"
	"strings"
)

func neLUCard(r *http.Request) string {
	if !neAheadAllowed(r) {
		return ""
	}
	return strings.ReplaceAll(neLUCardScript, "{BASE}", tierPrefixFor(r)+neAheadPath)
}

const neLUCardScript = `
<style>
.lux{margin-top:.5em;font-size:inherit}.lux .m{padding:.45em 0;border-top:1px solid color-mix(in srgb,currentColor 14%,transparent)}
.lux .t{display:block;color:var(--fg);overflow-wrap:anywhere}.lux .w{color:var(--muted)}.lux .s{color:var(--fg);font-weight:600}
.lux svg{display:block;width:100%;max-height:150px;margin:.35em 0}.lux svg path{vector-effect:non-scaling-stroke}
.lux .an{fill:none;stroke:currentColor;stroke-width:1.2;stroke-dasharray:3 2;opacity:.75}.lux .cf{fill:#d9480f;fill-opacity:.55;stroke:#d9480f;stroke-width:.8}.lux .cd{fill:none;stroke:#d9480f;stroke-width:1.2}
.lux .k{display:inline-block;width:.8em;height:.8em;margin:0 .35em 0 .8em;vertical-align:-.05em;border:1.2px dashed currentColor}.lux .k:first-child{margin-left:0}.lux .k.b{border:0;background:#d9480f;opacity:.75}
.lux button{font:inherit;color:var(--fg);background:none;border:0;padding:.6em 0;text-decoration:underline;cursor:pointer}
</style>
<script>(function(){
var B='{BASE}',tok=new URLSearchParams(location.search).get('token')||'',C={},K=0;
function E(s){return String(s==null?'':s).replace(/[&<>"']/g,function(c){return'&#'+c.charCodeAt(0)+';'})}
function N(n){return Math.round(n).toLocaleString('en').replace(/,/g,'\u2009')}
function P(a,c){return a&&a.length?'<path class="'+c+'" d="'+a.map(function(p){var s='',i;for(i=0;i<p.length;i+=2)s+=(i?'L':'M')+p[i]+' '+p[i+1];return s+'Z'}).join('')+'"/>':''}
function D(m){return m>=1000?(m/1000).toFixed(1)+' km away':N(m)+' m away'}
function state(m){var a=m.arrived,l;if(m.state==='arrived'){l=a.lag_days;return'<span class="s">Fits a change in the register</span> <span class="w">'+(a.building_gain_m2?'+'+N(a.building_gain_m2):'\u2212'+N(a.building_loss_m2))+' m\u00b2 building, seen '+E(a.first_seen.slice(0,10))+', '+(l[0]===l[1]?N(l[1]):N(l[0])+' to '+N(l[1]))+' days after the first document</span>'}
 if(m.state==='next_date')return'<span class="s">'+(m.next.kind==='hearing'?'Hearing ':'Deadline ')+E(m.next.date)+'</span>';return'<span class="s">Not in the register yet</span>'}
function today(t){if(!t)return'';var o=[],n=t.cells_known;[['tall_trees_cells','tall trees'],['organic_cells','organic farmland'],['natura2000_cells','Natura 2000']].forEach(function(x){var v=t[x[0]];if(v)o.push(x[1]+' on '+(v===n?'all':N(v)+' of '+N(n))+' cells')});return'<div class="w">Today: '+(o.length?o.join(', '):'no tall trees, organic farmland or Natura 2000')+'</div>'}
function row(m){var k=m.sketch,p=[m.distance_m?D(m.distance_m):'inside',m.phase,m.fit==='weak'?'place fits weakly':'',m.part].filter(Boolean);
 return'<div class="m"><span class="t">'+(m.link?'<a href="'+E(m.link)+'" rel="noreferrer noopener" target="_blank">'+E(m.title||m.matter)+'</a>':E(m.title||m.matter))+'</span><div class="w">'+E(p.join(' \u00b7 ').replace(/_/g,' '))+'</div><div>'+state(m)+'</div>'
 +(k?'<svg viewBox="0 0 '+k.w+' '+k.h+'" role="img" aria-label="The announced cells and the changed cells">'+P(k.confirmed,'cf')+P(k.candidate,'cd')+P(k.announced,'an')+'</svg>':'')+today(m.today)+'</div>'}
function html(q){var j=C[q],h='<div class="sh"><span>Land use change</span></div>';
 if(!j)return h+'<div class="w">Looking for announced changes\u2026</div>';if(j.err)return h+'<div class="w">Announced changes did not load.</div><button type="button" data-lux="'+E(q)+'">Try again</button>';
 h+='<div class="w"><span class="k"></span>Announced<span class="k b"></span>Changed in the register</div>';
 if(!j.total)h+='<div class="w">Nothing announced with an exact place here. That does not mean nothing is planned.</div>';
 h+=j.matters.map(row).join('');if(j.total>j.count)h+='<div class="w">The nearest '+j.count+' of '+N(j.total)+'.</div>';
 if(j.place_not_exact_n)h+='<div class="m w">'+N(j.place_not_exact_n)+' more without an exact place.</div>';
 return h+(j.total?'<div class="w">Most are applications. A fit is no proof of a cause.</div>':'')}
function paint(q){document.querySelectorAll('.lux').forEach(function(e){if(e.getAttribute('data-q')===q)e.innerHTML=html(q)})}
function get(q,n){fetch(B+'?'+q+'&limit=5&sketch=1',{credentials:'same-origin',cache:'no-store',headers:tok?{Authorization:'Bearer '+tok}:{}}).then(function(r){if(!r.ok)throw r.status;return r.json()}).then(function(j){
  if(j.matters){C[q]=j;paint(q)}if(j.pending&&n<20)setTimeout(function(){get(q,n+1)},3000);else if(!j.matters)throw 0}).catch(function(){if(!C[q]||C[q].err){C[q]={err:1};paint(q)}})}
window.ngMore=function(q){if(!q)return'';if(!(q in C)){if(++K>50){C={};K=1}C[q]=null;get(q,0)}return'<div class="src lux" data-q="'+E(q)+'">'+html(q)+'</div>'};
document.addEventListener('click',function(e){var b=e.target.closest&&e.target.closest('[data-lux]');if(b){var q=b.getAttribute('data-lux');C[q]=null;paint(q);get(q,0)}});
})()</script>
`
