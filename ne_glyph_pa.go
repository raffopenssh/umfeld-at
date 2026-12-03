// ne_glyph_pa.go — PROTECTED AREAS in the find box and on the card (collection `pa` of
// /ne/glyph/admin: WDPA Austria without its Natura 2000 rows; scripts/ne_glyph_pa_build.py).
//
// What a reader meets:
//
//	row     shield icon · name · sub "Naturschutzgebiet · 243 ha · Niederösterreich · in Naturpark X"
//	        · a short kind tag on the right (Nationalpark, Naturpark, NSG, LSG, Ramsar …; PA_T)
//	nest    a park is ONE row. Its zones and its Land parts are a strip of chips under the row
//	        (li.hn.zn, the house-number strip's look: one line, swipes sideways, nothing to learn):
//	        [Kernzone] [Außenzone] … ┊ [Kärnten] [Salzburg] [Tirol]. A chip that the typed text
//	        names ("hohe tauern kern") is marked. Rows of children fold into their park when the
//	        park is listed (paFold); typed on their own ("kernzone tirol") they are rows.
//	card    under the title: "↑ Nationalpark Hohe Tauern" (one tap up), the same chips one level
//	        down, "in Biosphärenpark Wienerwald" for an area that lies in a park (paNest).
//	twins   an area with the outline of a Natura 2000 site is listed once ("also Natura 2000");
//	        two designations over the same ground are one row ("also Landschaftsschutzgebiet").
//	words   the kind is searchable: "nationalpark", "nsg lobau", "ramsar", "naturpark tirol".
//
// Hooks in ne_glyph.go: admGet → paIndex · admSearch → kw match, paRank, paFold · rowHTML →
// paIco, admKindU · renderSearch → paStrip · tList click (.zn button) · admCard → paNest ·
// applyHash (adm= takes PA…/PG… codes). Small phones: the tag is the short form, the strip
// scrolls, the card's chips wrap to at most two lines and scroll beyond.
package main

const neGlyphPACSS = `
.gt-l li.zn{padding-left:calc(.75em + 1.3em)}.gt-l li.zn button{min-width:0;max-width:16em;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.gt-l li.zn button.hit{box-shadow:inset 0 0 0 1px var(--acc);color:var(--acc)}.gt-l li.zn .zs{flex:none;width:1px;height:1.1em;margin:0 .25em;background:var(--rule)}.gt-l li.zn .zl{flex:none;color:var(--mut);font-size:var(--fz3);letter-spacing:.06em;text-transform:uppercase;padding-right:.15em}
.gt-l li .n .ic.pa-p{stroke:var(--acc)}
.glyph-tip .pz{display:flex;flex-wrap:wrap;align-items:center;gap:.3em;margin:.3em 0 .1em;max-height:3.6em;overflow-y:auto;overscroll-behavior:contain;scrollbar-width:none;font-size:var(--fz2)}.glyph-tip .pz::-webkit-scrollbar{display:none}.glyph-tip .pz .zl{color:var(--mut);font-size:var(--fz3);letter-spacing:.06em;text-transform:uppercase}.glyph-tip .pz .zs{width:1px;height:1.1em;margin:0 .15em;background:var(--rule)}
.glyph-tip .pzb{position:relative;appearance:none;-webkit-appearance:none;font:inherit;color:var(--fg);background:var(--code);border:0;border-radius:4px;padding:.1em .5em;line-height:1.5;cursor:pointer;max-width:100%;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;touch-action:manipulation}.glyph-tip .pzb:hover{background:color-mix(in srgb,var(--fg) 12%,var(--bg))}.glyph-tip .pzb.up{background:none;padding-left:0;color:var(--mut);text-decoration:underline dotted color-mix(in srgb,var(--mut) 55%,transparent);text-underline-offset:.22em}.glyph-tip .pzb.up:hover{color:var(--fg)}
.glyph-tip .pup{display:flex;flex-wrap:wrap;gap:0 .6em;font-size:var(--fz2);color:var(--mut);margin-top:.05em}
@media(max-width:480px){.gt-l li .s .k.rd{display:none}}
@media(max-width:640px),(hover:none) and (pointer:coarse){.gt-l li.zn button{max-width:12.5em}.glyph-tip .pzb::before{content:"";position:absolute;inset:-5px -2px}}
`

const neGlyphPAJS = `
/* ── protected areas (ne_glyph_pa.go) ── k = the tag on the row and the chip (short), f = the designation in full when the tag abbreviates it, o = rank offset (a national park outranks a Gemeinde of the same name, a tree row does not), w = further words that find the kind */
var PA_T={np:{k:'Nationalpark',o:-.6,w:'national park'},bsp:{k:'Biosph\u00e4renpark',o:-.45,w:'biosphere unesco biosphaerenpark'},wild:{k:'Wildnisgebiet',o:-.4,w:'wilderness wildnis'},nup:{k:'Naturpark',o:-.3,w:'nature park'},nsg:{k:'NSG',f:'Naturschutzgebiet',o:.06,w:'nature reserve'},ssg:{k:'Sonderschutz',f:'Sonderschutzgebiet',o:.08},ram:{k:'Ramsar',f:'Ramsar-Gebiet',o:.08,w:'wetland feuchtgebiet'},ruh:{k:'Ruhegebiet',o:.08},lnsg:{k:'LSG \u00b7 NSG',f:'Landschafts- und Naturschutzgebiet',o:.1},lsg:{k:'LSG',f:'Landschaftsschutzgebiet',o:.1,w:'landscape protection'},pfl:{k:'Pflanzenschutz',f:'Pflanzenschutzgebiet',o:.12},glt:{k:'GLT',f:'Gesch\u00fctzter Landschaftsteil',o:.3},loc:{k:'Schutzgebiet',o:.3}};
var BL_S={1:'Bgld',2:'Ktn',3:'N\u00d6',4:'O\u00d6',5:'Sbg',6:'Stmk',7:'Tirol',8:'Vbg',9:'Wien'},BL_N={1:'Burgenland',2:'K\u00e4rnten',3:'Nieder\u00f6sterreich',4:'Ober\u00f6sterreich',5:'Salzburg',6:'Steiermark',7:'Tirol',8:'Vorarlberg',9:'Wien'};
var paKid={};
function paT(u){return PA_T[u.t]||PA_T.loc}
function paTag(u){return paT(u).k}
/* the row's tag repeats the name's first word ("Nationalpark Hohe Tauern" · Nationalpark): on a narrow screen the name gets the room */function paRed(u){var T=paT(u);return u.k==='pa'&&norm(u.n).indexOf(norm(T.f||T.k))===0}
function admKindU(u,kind){return u&&u.k==='pa'?paTag(u):admKind(u?u.k:kind)}
function paHa(ha){return ha>=1000?fmt(Math.round(ha/100))+'\u202fkm\u00b2':ha>=10?Math.round(ha)+'\u202fha':(Math.round(ha*10)/10)+'\u202fha'}
function paLand(u){var b=String(u.bl||''),i,o=[];if(!b)return'';if(b.length===1)return BL_N[b]||'';for(i=0;i<b.length;i++)o.push(BL_S[b[i]]);return o.join(' \u00b7 ')}
function paIndex(){paKid={};adm.forEach(function(u){if(u.k!=='pa')return;var T=paT(u);u.kw=norm((T.f||T.k)+' '+T.k+' '+(T.w||'')+' schutzgebiet protected '+paLand(u)+' '+(BL_N[String(u.bl||'')[0]]||''));u.dp=0;if(u.p)(paKid[u.p]=paKid[u.p]||[]).push(u);if(u.p2)(paKid[u.p2]=paKid[u.p2]||[]).push(u)});adm.forEach(function(u){if(u.k!=='pa')return;var p=u,d=0;while(p&&p.p&&d<4){p=admBy[p.p];d++}u.dp=d;u.root=p&&p!==u?p.c:''})}
function paRank(u){return paT(u).o+(u.dp||0)*.5-(u.ha>=10000?.05:0)}
/* the sub-line: what it is (when the tag abbreviates), how big, where, what it belongs to */
function paSub(u){var T=paT(u),s=[],p=u.p&&admBy[u.p];if(p)s.push(u.n.indexOf(p.n)>=0?(u.zk==='l'?'part':'zone'):(u.zk==='l'?'part of ':'zone of ')+p.n);/* the parent is named once: a zone whose own name carries it says only what it is */else if(T.f)s.push(T.f);if(u.ha)s.push(paHa(u.ha));var l=paLand(u),k=paKid[u.c],kl=k&&k.some(function(c){return c.zk==='l'});if(l&&!(p&&u.zk==='l')&&!kl)s.push(l);if(u['in']&&admBy[u['in']])s.push('in '+admBy[u['in']].n);if(u.x)s.push('also '+u.x);if(u.x2)s.push('also Natura\u00a02000');if(k&&!p){var z=k.filter(function(c){return c.zk!=='l'}).length,ln=k.length-z;s.push((z?z+(z===1?' zone':' zones'):'')+(z&&ln?' \u00b7 ':'')+(ln?ln+' L\u00e4nder':''))}return s.join(' \u00b7 ')}
function paIco(u){return'<svg class="ic'+(u.t==='np'||u.t==='bsp'||u.t==='nup'||u.t==='wild'?' pa-p':'')+'" viewBox="0 0 16 16" aria-hidden="true"><path d="M8 1.8l5 1.9v3.9c0 3.1-2 5.6-5 6.7-3-1.1-5-3.6-5-6.7V3.7z"/></svg>'}
/* children fold into a listed ancestor (they are its chips); a Natura 2000 site whose outline a listed area shares is that area's "also" */
function paFold(out){var have={},drop={},i,u,p,d;for(i=0;i<out.length;i++)have[out[i][1].c]=1;for(i=0;i<out.length;i++){u=out[i][1];if(u.k!=='pa')continue;if(u.x2&&have[u.x2])drop[u.x2]=1;p=u;d=0;while(p&&d<4){var a=p.p&&have[p.p],b=p.p2&&have[p.p2];if(a||b){drop[u.c]=1;var top=admBy[a?p.p:p.p2];(top.zh=top.zh||{})[u.c]=1;if(p!==u)top.zh[p.c]=1;break}p=p.p?admBy[p.p]:null;d++}}return out.filter(function(x){return!drop[x[1].c]})}
function paKids(u){var k=(paKid[u.c]||[]).slice(),z=[],l=[];k.forEach(function(c){(c.zk==='l'?l:z).push(c)});var by=function(a,b){return(b.ha||0)-(a.ha||0)};z.sort(by);l.sort(by);return{z:z,l:l}}
function paLab(c,u){return c.p2===u.c&&c.z2?c.z2:c.z||c.n}
function paChips(u,cls,hit){var k=paKids(u),h='',f=function(c){return'<button type="button" tabindex="-1" class="'+cls+(hit&&hit[c.c]?' hit':'')+'" data-c="'+c.c+'" title="'+esc(c.n)+' \u00b7 '+paHa(c.ha||0)+'">'+esc(paLab(c,u))+'</button>'};if(!k.z.length&&!k.l.length)return'';h+=k.z.map(f).join('');if(k.z.length&&k.l.length)h+='<i class="zs"></i>';h+=k.l.map(f).join('');return h}
/* the strip under a park's row */
function paStrip(it,q){if(it.t!=='adm'||it.u.k!=='pa')return'';var u=it.u,c=paChips(u,'',u.zh);u.zh=null;return c?'<li class="hn zn" role="group" aria-label="zones and parts of '+esc(u.n)+'">'+c+'</li>':''}
/* the card: one tap up, the chips one level down */
function paNest(u){if(!u||u.k!=='pa')return'';var h='',up=[],b=function(c,t){var p=admBy[c];return p?'<button type="button" class="pzb up" data-c="'+c+'" title="'+esc(p.n)+'">'+t+esc(p.n)+'</button>':''};if(u.p)up.push(b(u.p,'\u2191 '));if(u.p2)up.push(b(u.p2,'\u2191 '));if(u['in'])up.push(b(u['in'],'in '));if(u.x2&&admBy[u.x2])up.push(b(u.x2,'Natura\u00a02000: '));up=up.filter(Boolean);if(up.length)h+='<div class="pup">'+up.join('')+'</div>';var c=paChips(u,'pzb');if(c)h+='<div class="pz" role="group" aria-label="zones and parts">'+c+'</div>';return h}
tip.addEventListener('click',function(e){var b=e.target.closest('.pzb');if(!b||!b.dataset.c)return;e.stopPropagation();e.preventDefault();selectAdm(b.dataset.c)});
`
