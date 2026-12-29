package main

// ne_glyph_place.go — notes on places in the page (place_notes.go is the API, docs/place-notes.md the why).
//
// What is there already does the work: the names layer, the cell card, the tree card's note editor, the
// outbox. This adds
//
//   - a small accent dot behind every drawn name that has a note, and — only while the names layer is on —
//     a dot of the same kind where a note sits on a bare coordinate (full resolution);
//
//   - a name on the map — of the names layer or a spike's label — is a target: tap / click pins the cell the name stands on and the card says what the
//     place is, the note clamped to a few lines, its sources quiet underneath. Hover peeks (desktop);
//
//   - the pinned cell shows any note that lies in it, so a shared link and a tap beside the name show it too;
//
//   - `add a note` for the name — or for the very spot that was tapped. One box, one line for the source,
//     sent through an outbox of its own (localStorage neg-nq), the receipt kept on the device (neg-nb):
//     `yours · in review · take back`. An issued key rides along in the header (obHdr);
//
//   - `suggest a change` on a published note: the same box with its words in it and a line for the why. The
//     note stays as it is until the correction is published as its next version; a changed note says so.
//
//   - sources (place_sources.go): small numbers behind the sentences that name one, underneath who and which page,
//     one tap further the whole citations. In the box: `[` or *cite this sentence* puts a source right there, the
//     line below is for the whole note; both suggest what is listed — cited nearby first, filtered on the device —
//     and take any words as they are.
//
//   - what a note may carry beside its words (place_extras.go), each only where it is there: other names it stands on,
//     its languages (the reader's first), a quote under a tapped source number, topics that filter the dots,
//     and for a bare spot how exact and how large it is (a faint ring while it is selected).
//
// nbUrl / nbCut / nbLang / nbQuo / nbClamp / nbHitIn / nbTok / nbSug / nbCiteAt / nbNames / nbPg are pure (TestGlyphPlace).
const neGlyphPlaceCSS = `
/* ── notes on places (ne_glyph_place.go) ── */
g.tnm text tspan.nd,g.hotl text tspan.nd{fill:var(--acc,#c2410c);fill-opacity:.95;font-style:normal;letter-spacing:0}
g.tnm text.nbs{fill-opacity:1;stroke-opacity:1;font-weight:600}g.tnm text.nbs tspan{fill-opacity:1}g.hotl text.nbs{font-weight:600}g.hotl text.nbs .ad{font-weight:400}
/* one sign for a note, behind a name or alone: the same small dot. It grows under the pointer, wears a ring while its card is open, and says its title where the sheet has room */g.nbg,g.nbt{pointer-events:none}g.nbg.in,g.nbt.in{animation:hotv .3s ease-out both}g.nbg circle{fill:var(--acc,#c2410c);stroke:var(--bg);stroke-opacity:.9}g.nbg circle.d{transform-box:fill-box;transform-origin:center;transition:transform .16s cubic-bezier(.2,.8,.2,1)}g.nbg circle.d.hv{transform:scale(1.6)}g.nbg circle.nsel{fill:var(--acc,#c2410c);fill-opacity:.14;stroke:var(--acc,#c2410c);stroke-opacity:.85}
g.nbt text{font-family:inherit;fill:var(--fg);fill-opacity:.86;stroke:var(--bg);stroke-opacity:.92;stroke-linejoin:round;paint-order:stroke;letter-spacing:.01em;transition:fill-opacity .16s}g.nbt text.lf{text-anchor:end}g.nbt text.hv,g.nbt text.nsel,g.tnm text.hv{fill-opacity:1}g.nbt text.nsel{font-weight:600}g.nbg circle.my{fill:var(--bg);fill-opacity:.7;stroke:var(--acc,#c2410c);stroke-opacity:1}
g.nbg circle.at{fill:none;stroke:var(--fg);stroke-opacity:.8}
.glyph-main.js.nbo,.glyph-main.js.zoomed.nbo{cursor:pointer}
.glyph-tip .pn{--mut:color-mix(in srgb,var(--fg) 64%,transparent);margin:.55em 0 .7em;padding:.05em 0 .05em .8em;border-left:2px solid color-mix(in srgb,var(--acc,#c2410c) 70%,transparent)}
.glyph-tip .pn.q{border-left-color:var(--rule)}
.glyph-tip .pn .ph{display:flex;align-items:baseline;gap:.5em;flex-wrap:wrap}.glyph-tip .pn .ph b{font-weight:600}
.glyph-tip .pn .pt{margin:.3em 0 0;line-height:1.55;text-wrap:pretty;overflow-wrap:anywhere;pointer-events:auto;-webkit-user-select:text;user-select:text;hyphens:auto}
.glyph-tip .pn .pt.cl{display:-webkit-box;-webkit-line-clamp:4;-webkit-box-orient:vertical;overflow:hidden;cursor:pointer}
.glyph-tip .pn .ps{font-size:var(--fz2);color:var(--mut);margin-top:.15em;overflow-wrap:anywhere}
.glyph-tip .pn button.pr{font-size:.72em;line-height:1;vertical-align:.42em;padding:.35em .2em;margin:-.35em -.1em -.35em 0;color:var(--mut);text-decoration:none;font-variant-numeric:tabular-nums}.glyph-tip .pn button.pr:hover,.glyph-tip .pn button.pr.on{color:var(--acc,#c2410c)}
.glyph-tip .pn button.ps{display:block;width:100%;text-align:left;text-decoration:none;line-height:1.4}.glyph-tip .pn .ps i,.glyph-tip .pn .psl i{font-style:normal;font-size:.82em;vertical-align:.25em;margin-right:.25em}
.glyph-tip .pn .psl{list-style:none;margin:.35em 0 .1em;padding:0;display:grid;gap:.55em;font-size:var(--fz2);line-height:1.45;color:var(--fg);pointer-events:auto;-webkit-user-select:text;user-select:text;overflow-wrap:anywhere}
.glyph-tip .pn .psl li{display:grid;grid-template-columns:1.5em minmax(0,1fr);margin:0;transition:opacity .15s}.glyph-tip .pn .psl.o li{grid-template-columns:minmax(0,1fr)}.glyph-tip .pn .psl.f li:not(.on){opacity:.62}.glyph-tip .pn .psl.f li:not(.on):hover,.glyph-tip .pn .psl li:focus-within{opacity:1}
.glyph-tip .pn .psl .sn{color:var(--mut);font-variant-numeric:tabular-nums}.glyph-tip .pn .psl li.on .sn{color:var(--acc,#c2410c);font-weight:600}.glyph-tip .pn .psl .s2{color:var(--mut)}.glyph-tip .pn .psl .s2 span{white-space:nowrap}
.glyph-tip .pn .cv{display:inline-block;width:1.5em;font-style:normal;font-size:1em;vertical-align:baseline;margin:0}.glyph-tip .pn .cv:before{content:'\203a';display:inline-block;transition:transform .15s}.glyph-tip .pn [aria-expanded=true]>.cv:before{transform:rotate(90deg)}
.glyph-tip .pn .lgs{margin-left:auto;display:flex;gap:.55em}.glyph-tip .pn .lgs button{text-decoration:none;letter-spacing:.04em}.glyph-tip .pn .lgs button[aria-pressed=true]{color:var(--fg);font-weight:600;cursor:default}
.glyph-tip .pn .ps a,.glyph-tip .pn .psl a{color:inherit;pointer-events:auto;text-decoration:underline;text-decoration-color:color-mix(in srgb,currentColor 35%,transparent);text-underline-offset:.2em}
.glyph-tip .pn .pc{display:flex;align-items:center;border-top:1px solid var(--rule)}.glyph-tip .pn .pc input{flex:1;border-top:0}.glyph-tip .pn .pc button{flex:none;white-space:nowrap;text-decoration:none;padding:.3em .6em}
.glyph-tip .pn .px{border-top:1px solid var(--rule);padding:.2em 0}.glyph-tip .pn .px[hidden],.glyph-tip .pn .pw[hidden]{display:none}.glyph-tip .pn .px button{display:block;width:100%;text-align:left;text-decoration:none;padding:.28em .6em;border-radius:0;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}.glyph-tip .pn .px button b{font-weight:600;color:var(--fg)}.glyph-tip .pn .px button:hover,.glyph-tip .pn .px button.on{background:color-mix(in srgb,var(--fg) 8%,transparent)}
.glyph-tip .pn .pw{font-size:var(--fz2);line-height:1.4;color:var(--mut);padding:.25em .6em .3em}.glyph-tip .pn .pw b{font-weight:600}
.glyph-tip .pn .pa{display:flex;flex-wrap:wrap;align-items:center;gap:.1em .9em;font-size:var(--fz2);min-height:1.5em;margin-top:.35em;color:var(--mut)}
.glyph-tip .pn button,.glyph-tip .pn0 button{appearance:none;-webkit-appearance:none;background:none;border:0;border-radius:3px;margin:0;padding:.1em 0;font:inherit;font-size:var(--fz2);color:var(--mut);cursor:pointer;pointer-events:auto;text-decoration:underline;text-decoration-color:color-mix(in srgb,currentColor 35%,transparent);text-underline-offset:.2em}
.glyph-tip .pn button:hover,.glyph-tip .pn0 button:hover{color:var(--fg)}.glyph-tip .pn button:focus-visible,.glyph-tip .pn0 button:focus-visible{outline:1.5px solid var(--fg);outline-offset:2px}
.glyph-tip .pn+.pn{margin-top:-.1em}.glyph-tip .pn0{margin:.1em 0 .25em;line-height:1.3}
.glyph-tip .pn form{display:flex;flex-direction:column;margin:.35em 0 .15em;border:1px solid var(--rule);border-radius:5px;transition:border-color .15s;pointer-events:auto}.glyph-tip .pn form:focus-within{border-color:var(--fg)}
.glyph-tip .pn textarea,.glyph-tip .pn input{appearance:none;-webkit-appearance:none;display:block;width:100%;min-width:0;box-sizing:border-box;margin:0;border:0;border-radius:5px;background:transparent;color:var(--fg);font:inherit;line-height:1.45;outline:none;padding:.4em .6em;pointer-events:auto;resize:none}
.glyph-tip .pn input{border-top:1px solid var(--rule);border-radius:0;font-size:var(--fz2)}.glyph-tip .pn input.ti{border-top:0;border-bottom:1px solid var(--rule)}
.glyph-tip .pn ::placeholder{color:var(--mut);opacity:.85}
.glyph-tip .pn .pf{display:flex;align-items:center;gap:.6em;padding:.25em .6em .3em;border-top:1px solid var(--rule);font-size:var(--fz2);color:var(--mut)}.glyph-tip .pn .pf span{flex:1;font-variant-numeric:tabular-nums}
.glyph-tip .pn .pf button{text-decoration:none;padding:.15em .5em}.glyph-tip .pn .pf button.go{color:var(--fg);font-weight:600}.glyph-tip .pn .pf button:disabled{opacity:.45;cursor:default;font-weight:400}
.glyph-tip .pn .pe{color:var(--fg);font-size:var(--fz2);margin:.2em 0}
.glyph-tip .pn .psl q{display:block;margin:.3em 0 .1em;padding:0 0 0 .7em;border-left:1px solid color-mix(in srgb,var(--fg) 30%,transparent);font-style:italic;color:var(--fg);quotes:none}.glyph-tip .pn .psl q:before,.glyph-tip .pn .psl q:after{content:none}
.glyph-tip .pn .pa .tgs{display:flex;gap:.7em;margin-left:auto}.glyph-tip .pn .pa button.tg{text-decoration:none}.glyph-tip .pn .pa button.tg[aria-pressed=true]{color:var(--acc,#c2410c);font-weight:600}
g.nbg circle.ar{fill:var(--acc,#c2410c);fill-opacity:.06;stroke:var(--acc,#c2410c);stroke-opacity:.45}g.nbg circle.ac{fill:none;stroke:var(--fg);stroke-opacity:.4}
.glyph-nbf{position:absolute;left:50%;top:8px;transform:translateX(-50%);z-index:5;font:inherit;font-size:var(--fz2);line-height:1.4;color:var(--fg);background:var(--bg);border:1px solid var(--rule);border-radius:999px;padding:.25em .8em;cursor:pointer;white-space:nowrap}.glyph-nbf[hidden]{display:none}.glyph-nbf i{font-style:normal;color:var(--acc,#c2410c)}.glyph-nbf:focus-visible{outline:1.5px solid var(--fg);outline-offset:2px}
.glyph-peek .pk{max-width:22em;white-space:normal;line-height:1.35}
@media(prefers-reduced-motion:reduce){g.nbg.in,g.nbt.in{animation:none}g.nbg circle.d,g.nbt text{transition:none}.glyph-tip .pn .cv:before,.glyph-tip .pn .psl li{transition:none}}
@media(hover:none) and (pointer:coarse){.glyph-tip .pn .pa .tgs{margin-left:0;gap:0 1.1em}.glyph-tip .pn .lgs{margin-block:-.6em}.glyph-tip .pn .lgs button{min-height:40px;min-width:36px}.glyph-tip .pn .psl{gap:.8em}.glyph-nbf{min-height:40px;padding:.4em 1.1em}.glyph-tip .pn textarea,.glyph-tip .pn input{font-size:16px;padding:.55em .7em}.glyph-tip .pn .pa button,.glyph-tip .pn0 button{min-height:34px;min-width:44px;text-align:left}.glyph-tip .pn .pa{gap:0 1.1em}.glyph-tip .pn button.ps{min-height:34px}.glyph-tip .pn button.pr{padding:.7em .55em;margin:-.7em -.3em -.7em -.2em}.glyph-tip .pn .px button,.glyph-tip .pn .pc button{min-height:40px}.glyph-tip .pn .pf button{min-height:38px;min-width:4.4em;border-radius:999px;text-align:center}.glyph-tip .pn .pf button.go{background:var(--fg);color:var(--bg)}.glyph-tip .pn .pf button.go:disabled{background:transparent;color:var(--mut)}}
`

const neGlyphPlaceCoreJS = `
/* pure: the words of a title that fit on a map: up to its first colon or comma; '' = too long to stand there */
function nbHead(t){var h=String(t||'').split(/[:,;(]|\s[\u2013\u2014-]\s/)[0].trim();return h.length>34?'':h}
/* pure: which dots D [{x,y,t,w}] get their title: right of the dot, else left of it, over no taken box B [x0,y0,x1,y1] and no other dot; V = the view, fs = font size, r = a dot with its air, all in frame units */
function nbPut(D,B,V,fs,r,max){var o=[],T=B.slice(),i,s,q,p,b,hit;for(i=0;i<D.length&&o.length<max;i++){p=D[i];if(!p.t)continue;for(s=0;s<2;s++){b=s?[p.x-r*1.6-p.w,p.y-fs*.75,p.x-r*1.6,p.y+fs*.55]:[p.x+r*1.6,p.y-fs*.75,p.x+r*1.6+p.w,p.y+fs*.55];if(b[0]<V[0]+fs*.4||b[2]>V[2]-fs*.4||b[1]<V[1]+fs*.4||b[3]>V[3]-fs*.4)continue;hit=false;for(q=0;q<T.length&&!hit;q++)hit=b[0]<T[q][2]&&b[2]>T[q][0]&&b[1]<T[q][3]&&b[3]>T[q][1];for(q=0;q<D.length&&!hit;q++)hit=q!==i&&b[0]<D[q].x+r&&b[2]>D[q].x-r&&b[1]<D[q].y+r&&b[3]>D[q].y-r;if(hit)continue;T.push(b);o.push({i:i,e:s,b:b});break}}return o}
/* pure: how many px the map goes up so that a name (its middle at y) is read above a sheet whose top edge is at s, on a map from t; 0 = it is */
function nbLift(y,t,s){return s-t<110||y<s-24?0:Math.round(y-(t+(s-t)*.45))}
/* pure: does a text need the clamp (about four lines of the card)? */
function nbClamp(s){return String(s||'').length>210}
/* pure: the box [x,y,w,h] a point falls on, pad px units around it; of several the one whose middle is nearest. want(i) filters */
function nbHitIn(B,x,y,pad,want){var best=-1,bd=1/0,i,b,d;for(i=0;i<B.length;i++){b=B[i];if(!b||x<b[0]-pad||x>b[0]+b[2]+pad||y<b[1]-pad||y>b[1]+b[3]+pad||(want&&!want(i)))continue;d=Math.pow((x-b[0]-b[2]/2)/(b[2]||1),2)+Math.pow((y-b[1]-b[3]/2)/(b[3]||1),2);if(d<bd){bd=d;best=i}}return best}
/* pure: the piece of a source line the caret is in, [from,to], or null. text = the note itself: only inside an open bracket */
function nbTok(v,c,text){var a=c,b=c;while(a>0&&!/[,;\[\]]/.test(v[a-1]))a--;if(text){var o=v.lastIndexOf('[',c-1);if(c<1||o<0||v.lastIndexOf(']',c-1)>o||c-o>400)return null}while(a<c&&v[a]===' ')a++;while(b<v.length&&!/[,;\]\[]/.test(v[b]))b++;if(text&&v[b]!==']')b=c;return[a,b]}
/* pure: which of the list L [{key,short,cite,notes}] fit what is typed, best first; near = {key:times cited around here}. Nothing typed: what is cited around here */
function nbSug(L,q,near,max){q=nbFold(q).trim();var o=[];L.forEach(function(s){var k=nbFold(s.key),h=nbFold(s.short),c=nbFold(s.cite),r=!q?(near[s.key]?0:9):k.indexOf(q)===0?0:h.indexOf(q)===0||c.indexOf(q)===0?1:q.length>1&&q.split(/\s+/).every(function(w){return(' '+k+' '+h+' '+c).search(new RegExp('[^a-z0-9]'+w.replace(/[^a-z0-9]/g,'.')))>=0})?2:9;if(r<9)o.push({s:s,r:r,n:near[s.key]||0})});return o.sort(function(a,b){return a.r-b.r||b.n-a.n||(b.s.notes||0)-(a.s.notes||0)||(a.s.key<b.s.key?-1:1)}).slice(0,max||4).map(function(x){return x.s})}
function nbFold(s){return String(s||'').toLowerCase().replace(/ß/g,'ss').normalize('NFD').replace(/[\u0300-\u036f]/g,'')}
/* pure: a source for the sentence the caret is in (or has just ended): the text with an empty bracket before its full stop, and the caret in it. A bracket that stands there already is gone into */
function nbCiteAt(v,c){var o=v.lastIndexOf('[',c-1),e=v.indexOf(']',o),i,p;if(c>0&&o>=0&&e>=c)return{v:v,c:c};p=v.slice(0,c).replace(/[\s\u00a0]+$/,'').length;var end=function(i){if(!/[.!?]/.test(v[i])||i+1<v.length&&!/\s/.test(v[i+1]))return false;var w=(v.slice(0,i).match(/[^\s(]+$/)||[''])[0],n=v.slice(i+1).replace(/^\s+/,'');return !(v[i]==='.'&&v[i-1]!==']'&&/^(.|st|dr|nr|bd|hl|jh|ed|pp|kg|ca|vgl|bzw|approx|\d{1,3})$/i.test(w))&&(!n||!/^[a-z\u00e4\u00f6\u00fc]/.test(n))};
 if(p>0&&end(p-1))i=p-1;else{for(i=p;i<v.length&&!end(i);i++);if(i>=v.length)i=v.replace(/\s+$/,'').length}
 if(v[i-1]===']'){v=v.slice(0,i-1)+'; '+v.slice(i-1);return{v:v,c:i+1}}var g=i>0&&!/\s/.test(v[i-1])?' ':'';return{v:v.slice(0,i)+g+'[]'+v.slice(i),c:i+g.length+1}}
/* pure: what the short names in a line or in the brackets of a text stand for; M = {key:source}. odd = looks like one and is not listed */
function nbNames(t,line,M){var o=[],odd=[],seen={},one=function(s){s.split(/[,;]/).forEach(function(p){p=p.trim();var w=p.split(/\s/)[0];if(!w||seen[w])return;var H=function(k){return Object.prototype.hasOwnProperty.call(M,k)?M[k]:null},s=H(w)||(/ \d/.test(p)?H(w.toLowerCase()):null);if(s&&!/^\S+ (1[4-9]|20)\d\d/.test(p)){seen[w]=1;if(o.indexOf(s)<0)o.push(s)}else if(/^[A-Za-z\u00c0-\u024f][A-Za-z\u00c0-\u024f\d]{1,15} \d{1,3}([-\u2013]\d{1,3})?$/.test(p)){seen[w]=1;odd.push(w)}})};(t.match(/\[[^\[\]]*\]/g)||[]).forEach(function(b){one(b.slice(1,-1))});one(line||'');return{k:o,odd:odd}}
/* pure: the words without their source brackets: what counts against the limit */
function nbBare(t){return t.replace(/\s*\[[^\[\]]*\]/g,function(m){var s=m.replace(/^\s*\[\s*/,'');return /^https?:/.test(s)||/^[A-Z\u00c0-\u00de]/.test(s)&&/\d/.test(s)?'':m})}
/* pure: pages as they are read: "45, 55" -> "pp. 45, 55" */
function nbPg(a){return !a?'':/^\d/.test(a)?(/[^\da-z]/.test(a)?'pp.':'p.')+'\u00a0'+a.replace(/-/g,'\u2013'):a}
/* pure: where a source opens: https only; a PDF at the (first) page that is cited */
function nbUrl(c,at){var u=/^https:\/\//.test(c.url||'')?c.url:'',m=/\d+/.exec(at||'');return u&&c.pdf&&m&&/\.pdf(\?[^#]*)?$/i.test(u)?u+'#page='+(+m[0]):u}
/* pure: a citation in three: who and when, the title (the link), where. The three together are the citation */
function nbCut(cite,short){var m=/^.{2,120}? (?:\d{4}(?:\/\d\d)?|n\.d)(?: \([^)]*\))?\. /.exec(cite),h=m?m[0]:short&&cite.indexOf(short)===0&&cite.length>short.length?short:'',t=cite.slice(h.length),e=/[^\s.]{4,}[.?!](?=\s)/.exec(t),i=t.search(/\s*https?:\/\//),n=e?e.index+e[0].length-1:t.length;if(i>0&&i<n)n=i;if(i===0)n=0;return[h,t.slice(0,n),t.slice(n)]}
/* pure: which language of a note to show: the one asked for, else the first of the reader's that is there, else the note's own */
function nbLang(n,want,mine){var T=n.texts,i,l;if(!T)return n.lang||'';if(want&&T[want])return want;for(i=0;i<(mine||[]).length;i++){l=String(mine[i]).toLowerCase().split('-')[0];if(T[l])return l}return n.lang}
/* pure: does a quote belong to the number that was tapped (a source, and the pages at that sentence)? */
function nbQuo(e,i,at){var d=function(x){return String(x||'').replace(/[\s]/g,'').replace(/-/g,'\u2013')};return e.i===i&&(!at&&!e.at||d(at).split(',').indexOf(d(e.at))>=0)}
var NBT=['history','nature','research','trees','names'];
/* pure: topics as bits, as in the names layer */
function nbTm(a){return(a||[]).reduce(function(m,t){var i=NBT.indexOf(t);return i<0?m:m|1<<i},0)}
/* pure: about how far, in words */
function nbM(m){return m>=1000?String(Math.round(m/100)/10)+'\u202fkm':m+'\u202fm'}
`

const neGlyphPlaceJS = neGlyphPlaceCoreJS + `
/* ── notes on places (ne_glyph_place.go) ── */
var NBU='/api/v1/notes',NB_MAX=1500,nb={at:null,tp:null,ed:null,dr:{},open:{},c:{},cn:0,l:null,tk:'',te:0,t:0,t0:0,g:null,gk:'',bx:null,bl:[],bk:null,my:[],row:{},chk:{},so:{},src:null,sm:{},sx:null,lg:'',tf:0};
try{nb.my=(JSON.parse(localStorage.getItem('neg-nb')||'[]')||[]).filter(function(m){return m&&m.id&&m.t})}catch(e){nb.my=[]}
function nbSave(){try{if(nb.my.length)localStorage.setItem('neg-nb',JSON.stringify(nb.my.slice(-100)));else localStorage.removeItem('neg-nb')}catch(e){}}
var NBK={s:'settlement',p:'summit',a:'landscape name',w:'water',g:'glacier',r:'field name',o:'named place'},NBF={7101:'town',7102:'market town',7103:'village',7104:'district',7111:'farmsteads',7302:'summit',7303:'part of a mountain',7304:'pass',7305:'valley',7301:'range',7511:'lake',7512:'lake',7513:'lake',7501:'river',7502:'river',7503:'stream',7504:'seasonal stream',7401:'glacier',7402:'glacier',7403:'glacier',7611:'named object',7701:'field name'};
/* a place: a = {row,id,t,x,y,lon,lat,c,e} (a name) or {x,y,lon,lat} (a spot). Its key holds between renders */
function nbKey(a){return a.row?'r'+a.row:a.lon.toFixed(5)+','+a.lat.toFixed(5)}
function nbLL(x,y){var q=lonlat(x,y);return{x:x,y:y,lon:+q[0].toFixed(5),lat:+q[1].toFixed(5)}}

/* ── what is known: published notes of the view (full resolution; text and all, so a tap asks nobody), or of one name ── */
function nbView(){if(!hi.on||!proj||(ofl&&ofl.pk))return;var a=lonlat(vb.x,vb.y+vb.h),b=lonlat(vb.x+vb.w,vb.y);if(b[0]-a[0]>.5)return;var k=tnBox(a[0],a[1],b[0],b[1]);if(nb.c[k]){if(nb.l!==nb.c[k]){nb.l=nb.c[k];nbPaint()}return}if(nb.tk===k||Date.now()-nb.te<8000||document.hidden)return;nb.tk=k;
 fetch(NBU+'?bbox='+k,{credentials:'omit'}).then(function(r){if(!r.ok)throw r.status;return r.json()}).then(function(d){var o=(d&&d.data&&d.data.notes||[]).map(function(n){var q=xyOf(n.lon,n.lat);n.x=q[0];n.y=q[1];n.pl=(n.places||[{row:n.row,name:n.name,lon:n.lon,lat:n.lat}]).map(function(p){var q=xyOf(p.lon,p.lat);return{row:p.row,t:p.name,x:q[0],y:q[1],lon:p.lon,lat:p.lat,nn:1}});return n});if(nb.cn>=24){nb.c={};nb.cn=0}nb.c[k]=o;nb.cn++;if(nb.tk===k){nb.tk='';nb.l=o;nbPaint();if(o.length&&pk&&pk.t==='h3')nbRe(true)}}).catch(function(e){if(nb.tk===k)nb.tk='';nb.te=Date.now();dbgLog('notes: '+e);clearTimeout(nb.t);nb.t=setTimeout(nbView,8200)})}
function nbSync(){nbPaint();clearTimeout(nb.t);nb.t=setTimeout(nbView,220)}
/* one name whole: what kind of place, its notes, the id a suggestion needs */
function nbRow(row){var e=nb.row[row];if(e)return e;e=nb.row[row]={d:null,p:null};e.p=fetch('/api/v1/toponyms/'+row,{credentials:'omit'}).then(function(r){if(!r.ok)throw r.status;return r.json()}).then(function(d){e.d=d&&d.data||null;return e.d}).catch(function(){delete nb.row[row];return null});return e}
function nbNotes(a){if(a.row){var e=nb.row[a.row];if(e&&e.d)return e.d.notes||[];return(nb.l||[]).filter(function(n){return n.row===a.row||(n.places||[]).some(function(p){return p.row===a.row})})}var k=nbKey(a);return(nb.l||[]).filter(function(n){return !n.id&&n.lon.toFixed(5)+','+n.lat.toFixed(5)===k})}
/* the words shown: {l,t,p} — language, text, parts */
function nbTx(n){var l=nbLang(n,nb.lg,navigator.languages||[navigator.language]);return!n.texts||l===n.lang?{l:n.lang,t:n.text,p:n.parts}:{l:l,t:n.texts[l],p:(n.parts_by_lang||{})[l]}}
function nbLn(l,en){try{return new Intl.DisplayNames([en?'en':l],{type:'language'}).of(l)||l}catch(e){return l}}
function nbSays(n,t){return n.text===t||!!n.texts&&Object.keys(n.texts).some(function(l){return n.texts[l]===t})}
/* one topic at a time: the map keeps the dots of its notes, a pill says so and lets go */
function nbDot(p){return !!(p&&p.nn&&(!nb.tf||p.nt&nb.tf))}
function nbTopic(b){nb.tf=nb.tf===b?0:b;if(!nb.fp){nb.fp=document.createElement('button');nb.fp.type='button';nb.fp.className='glyph-nbf';['pointerdown','pointerup','pointermove','mousedown','touchstart','dblclick'].forEach(function(k){nb.fp.addEventListener(k,function(e){e.stopPropagation()},{passive:true})});/* the map under it does not take the press */nb.fp.addEventListener('click',function(e){e.stopPropagation();nbTopic(nb.tf);main.focus({preventScroll:true})});var h=fig.querySelector('.glyph-hint');h.parentNode.insertBefore(nb.fp,h)}nb.fp.hidden=!nb.tf;if(nb.tf){var t=NBT[Math.round(Math.log(nb.tf)/Math.LN2)];nb.fp.innerHTML='#'+t+' <span aria-hidden="true">\u00d7</span>';nb.fp.setAttribute('aria-label','only '+t+' \u2014 show all')}nbPaint();if(tn.on)tnSync(true);if(hot.on)hotSync(true);if(typeof cs==='object'&&cs.on)csPaint();if(picked)nbRe(true)}
function nbMine(a){var k=nbKey(a);return nb.my.filter(function(m){return m.k===k})}

/* ── the map: dots for the notes on bare spots (the names carry their own), a ring for what this device sent and waits, a fine ring at the spot a card or an editor speaks of ── */
/* a note on a bare spot has no name to stand behind: its dot belongs to the names layer (signpost on). A name that is drawn, whoever drew it, always carries its own dot (hotNd) */
function nbBareOn(){return hi.on&&tn.on&&tnCan()}
function nbPaint(){if(!proj)return;var o='',cw=svgRect().width||W,ppu=cw/vb.w,dp=hotDp(ppu),R=function(p,r,c,w){return'<circle'+(c?' class="'+c+'"':'')+' cx="'+p.x.toFixed(dp)+'" cy="'+p.y.toFixed(dp)+'" r="'+(r/ppu).toFixed(dp+1)+'" stroke-width="'+(w/ppu).toFixed(dp+1)+'"/>'},ins=function(p){return p.x>=vb.x&&p.x<=vb.x+vb.w&&p.y>=vb.y&&p.y<=vb.y+vb.h},n=0;
 if(hi.on){if(nbBareOn()){(nb.l||[]).forEach(function(p){if(!p.id&&ins(p)&&(!nb.tf||nbTm(p.topics)&nb.tf)&&n++<200)o+=R(p,2.4,'d',1.5).replace('<circle','<circle data-n="'+p.n+'"')});nb.my.forEach(function(m){if(!m.row&&!m.pub&&proj){var q=xyOf(m.lon,m.lat);q={x:q[0],y:q[1]};if(ins(q))o+=R(q,2.6,'my',1.4)}})}var a=nb.ed&&nb.ed.a;if(a&&!a.row)o+=R(a,7,'at',1.3);var sp=a||nb.at;if(sp&&!sp.row&&(a||nbOn())){if(!a)o+=R(sp,6.5,'nsel',1.2)+R(sp,2.4,'',1.5)/* the spot a card speaks of: its dot (names on or not) in a ring */;var my=Math.abs(xyOf(sp.lon,sp.lat+.01)[1]-xyOf(sp.lon,sp.lat)[1])/1113.2;/* frame units per metre */nbNotes(sp).slice(0,1).forEach(function(q){[['ar',q.radius_m],['ac',q.acc_m]].forEach(function(z){var u=(z[1]||0)*my*ppu;if(u>7&&u<6*cw)o+=R(sp,u,z[0],1.2)})})}}
 nbTitles();if(o===nb.gk&&(!o||nb.g&&nb.g.parentNode===svg))return;if(!nb.g){if(!o)return;nb.g=document.createElementNS('http://www.w3.org/2000/svg','g');nb.g.setAttribute('class','nbg')}if(nb.g.parentNode!==svg)svg.appendChild(nb.g);nb.g.classList.toggle('in',!nb.gk);nb.g.innerHTML=o;nb.gk=o;nbHvOn()}
/* the titles of bare spots, once the view has settled: names and spike labels stand first, a title takes what room is left. Far out the dots stay quiet; the closer, the more of them speak */
function nbTitles(){clearTimeout(nb.lt);if(!nbBareOn()){nbTitlePut('',[]);return}nb.lt=setTimeout(nbTitlePaint,200)}
function nbTitlePut(o,B){nb.tb=B;if(o===(nb.tw||''))return;if(!nb.tg){nb.tg=document.createElementNS('http://www.w3.org/2000/svg','g');nb.tg.setAttribute('class','nbt')}if(nb.tg.parentNode!==svg)svg.appendChild(nb.tg);nb.tg.classList.toggle('in',!nb.tw);nb.tg.innerHTML=o;nb.tw=o;nbHvOn()}
function nbTitlePaint(){if(!proj||!nbBareOn()||drag||pinch)return;var cw=svgRect().width||W,ppu=cw/vb.w,dp=hotDp(ppu),fs=10/ppu,V=[vb.x,vb.y,vb.x+vb.w,vb.y+vb.h],dw=lonlat(vb.x+vb.w,vb.y)[0]-lonlat(vb.x,vb.y)[0],max=(dw>.3?0:dw>.16?5:dw>.08?9:16)>>(cw<520?1:0),B=[],at=nb.at&&!nb.at.row&&nbOn()?nbKey(nb.at):'';
 [tn.g,hot.on?hot.gl:null,typeof cs==='object'&&cs.on&&cg.on?cs.gl:null].forEach(function(g){if(g)[].forEach.call(g.childNodes,function(el){var b;try{b=el.getBBox()}catch(e){return}if(b.width)B.push([b.x-fs*.4,b.y,b.x+b.width+fs*.4,b.y+b.height])})});
 var D=(nb.l||[]).filter(function(p){return !p.id&&p.x>=V[0]&&p.x<=V[2]&&p.y>=V[1]&&p.y<=V[3]&&(!nb.tf||nbTm(p.topics)&nb.tf)}).map(function(p){var t=nbHead(p.title);return{x:p.x,y:p.y,t:t,w:t.length*fs*.62,p:p,at:at!==''&&nbKey(p)===at}}).sort(function(a,b){return b.at-a.at||a.p.n-b.p.n});if(at&&!max)max=1;
 var L=nbPut(D,B,V,fs,5/ppu,max),o='';L.forEach(function(q){var d=D[q.i];o+='<text data-n="'+d.p.n+'" class="'+(q.e?'lf':'')+(d.at?' nsel':'')+'" x="'+(d.x+(q.e?-8:8)/ppu).toFixed(dp)+'" y="'+(d.y+fs*.33).toFixed(dp)+'" font-size="'+fs.toFixed(dp+1)+'" stroke-width="'+(2.6/ppu).toFixed(dp+1)+'">'+esc(d.t)+'</text>'});nbTitlePut(o,L.map(function(q){return{b:[q.b[0],q.b[1],q.b[2]-q.b[0],q.b[3]-q.b[1]],p:D[q.i].p}}))}
/* what the pointer is on answers: the dot grows, its words (or the name) are drawn full */
function nbHv(a){var k=a?(a.row?'r'+a.row:a.n?'n'+a.n:''):'';if(k===(nb.hv||''))return;nb.hv=k;nbHvOn()}
function nbHvOn(){var k=nb.hv||'';[nb.g,nb.tg].forEach(function(g){if(g)[].forEach.call(g.childNodes,function(el){var n=el.getAttribute('data-n');if(n)el.classList.toggle('hv',k==='n'+n)})});if(tn.g&&(k[0]==='r'||nb.hr)){nb.hr=k[0]==='r';nbLabels().forEach(function(q){q.el.classList.toggle('hv',k==='r'+q.p.row)})}}

/* ── hit test: the names as they are drawn, on any sheet (their boxes, read once per painting), then the dots ── */
/* every official name on the map, whoever drew it: the names layer, the spikes' labels (hot.L), the change spikes' (cs.L) → [{el,p}] */
function nbLabels(){var o=[],add=function(g,L){(L||[]).forEach(function(q){var el=g&&g.childNodes[q.i];if(el)o.push({el:el,p:q.p,sp:1})})};if(tn.on&&tn.g&&tn.pk&&tn.pk!=='x'&&tn.L)tn.L.forEach(function(p,i){var el=p.c&&p.row?tn.g.childNodes[i]:null;if(el)o.push({el:el,p:p})});if(hot.on)add(hot.gl,hot.L);if(typeof cs==='object'&&cs.on&&cg.on)add(cs.gl,cs.L);return o}
function nbBoxes(){var k=[tn.on&&tn.pk&&tn.pk!=='x'?tn.L:0,hot.on?hot.L:0,typeof cs==='object'&&cs.on&&cg.on?cs.L:0];if(!nb.bk||k.some(function(v,i){return v!==nb.bk[i]})){nb.bk=k;nb.bl=nbLabels();nb.bx=nb.bl.map(function(q){var b;try{b=q.el.getBBox()}catch(e){return null}return b.width?[b.x,b.y,b.width,b.height]:null})}return nb.bx}
/* on the very words of a name (no finger's pad): then the tap is not the spike's under them */
function nbOver(p){return nbHitIn(nbBoxes(),p[0],p[1],0)>=0}
/* the bare spot nearest to a point, within d frame units */
function nbSpot(p,d){var best=null,bd=d*d;if(nbBareOn())(nb.l||[]).forEach(function(n){if(n.id||nb.tf&&!(nbTm(n.topics)&nb.tf))return;var q=Math.pow(n.x-p[0],2)+Math.pow(n.y-p[1],2);if(q<bd){bd=q;best=n}});return best}
function nbSpotA(n){return n&&{x:n.x,y:n.y,lon:n.lon,lat:n.lat,nn:1,n:n.n}}
function nbAt(p,touch,only){var ppu=(svgRect().width||W)/vb.w,hit=nbSpot(p,(touch?9:5)/ppu)/* right on a dot: it lies above any words */;if(hit)return nbSpotA(hit);var B=nbBoxes(),L=nb.bl,i=nbHitIn(B,p[0],p[1],(touch?9:3)/ppu,function(j){return !only||L[j].p.nn});if(i<0&&only)/* a spike's label is drawn over the crowns: on its very words the tap is the name's, note or not */i=nbHitIn(B,p[0],p[1],0,function(j){return L[j].sp});if(i>=0){var q=L[i].p,l=lonlat(q.x,q.y);return{row:q.row,t:q.t,x:q.x,y:q.y,lon:l[0],lat:l[1],c:q.c0,e:q.m,nn:q.nn}}
 if(!nbBareOn())return null;var TB=nb.tb||[],ti=nbHitIn(TB.map(function(q){return q.b}),p[0],p[1],(touch?4:1)/ppu);return nbSpotA(nbSpot(p,(touch?16:9)/ppu)||(ti>=0?TB[ti].p:null))}
/* a tap: first = before the trees are asked — only a place that has something to say goes ahead of a tree standing under its name */
function nbTap(e,p,first){if((ofl&&ofl.pk)||TR.pick)return false;var a=nbAt(p,e.pointerType!=='mouse',first);if(!a)return false;tapT=0;tapP=null;nb.ty=e.clientY;nbPin(a);if(e.pointerType==='mouse')main.focus({preventScroll:true});return true}
/* the name a card speaks of stands out on the map, from the tap on (before the card has its data) until the card goes */
function nbOn(){return pinned>=0||!!hi.pin||!!picked||Date.now()-nb.t0<1500}
function nbMark(){var a=nb.at,on=a&&a.row&&nbOn()?a.row:0;nbPaint();nbLabels().forEach(function(q){q.el.classList.toggle('nbs',!!on&&q.p.row===on)})}
/* a phone's sheet opens over the lower half of the map: the name that was tapped does not go under its own card */
function nbClear(a){setTimeout(function(){if(nb.at!==a||drag||pinch||typeof sheet!=='function'||sheet()!=='b'||tip.classList.contains('min'))return;var r=svg.getBoundingClientRect(),k=r.width/vb.w,y=nb.ty||r.top+(a.y-vb.y)*k,d=nbLift(y,r.top,tip.getBoundingClientRect().top);if(d>0)zoomTo(vb.x,vb.y+d/k,vb.w,320)},260)}
function nbPin(a){netTouch();var same=nb.at&&nbKey(nb.at)===nbKey(a)&&picked;if(same&&!nbEd()){nb.at=null;if(hi.on)hiUnpin();else{pinned=-1;hide();setHash()}return}nb.at=a;nb.tp=null;unpeek();nb.t0=Date.now();nbMark();if(a.row){var had=nb.row[a.row]&&nb.row[a.row].d;nbRow(a.row).p.then(function(d){if(!had&&d&&nb.at===a)nbRe(true)})}
 var hold=function(){if(nb.at===a&&nbNotes(a).length)mnAuto(false);nbClear(a);/* a story is being read: the sheet does not fold under it */};
 if(hi.on){var n=hi.pkN=(hi.pkN||0)+1;hi.want=null;hiAt([a.x,a.y],function(d){if(!hi.on||n!==hi.pkN||nb.at!==a)return;if(!d||d.off){offCard([a.x,a.y]);hold();return}var s=hi.pin&&hi.pin.cell===d.cell;hiShow(d,true);if(s)nbRe();hold()},true);return}
 var go=function(){if(!data)return;var i=near(a.x,a.y);if(i<0)return;var s=pinned===i;selectCell(i,false);if(s)nbRe();hold()};data?go():get().then(go)}
/* an ordinary tap: the spot is remembered (a note may be pinned to it), the name of before is let go */
function nbFree(p){nb.at=null;nb.tp=proj?nbLL(p[0],p[1]):null;nbMark()}
function nbHover(e,p){if((ofl&&ofl.pk)||e.pointerType==="touch")return false;var a=nbAt(p,false,false);main.classList.toggle('nbo',!!a);nbHv(a);if(!a)return false;if(a.row&&a.nn&&!(nb.row[a.row]&&nb.row[a.row].d))nbRow(a.row).p.then(function(d){if(d&&peekK==='nb'+nbKey(a)){peekK='';onHover()}});var N=nbNotes(a),t=N[0]?nbWords(N[0]):'';peekAt(e,'nb'+nbKey(a),nbPeek(a,t),null);return true}
function nbPeek(a,t){var h=a.t||(nbNotes(a)[0]||{}).title||'';return'<div class="pk">'+(h?'<b>'+esc(h)+'</b>':'<b>note</b>')+(a.t?'<span class="mut"> \u00b7 '+nbKind(a)+'</span>':'')+(t?'<div class="pl">'+esc(t.length>130?t.slice(0,130).replace(/\s+\S*$/,'')+' \u2026':t)+'</div>':'')+'</div>'}
function nbKind(a){var d=a.row&&nb.row[a.row]&&nb.row[a.row].d,k=d&&NBF[d.f_code]||NBK[a.c]||'place',m=d&&d.elevation_m||a.e;return k+(m>0?' \u00b7 '+fmt(m)+'\u202fm':'')}

/* ── sources: numbers behind the sentences, who and which page underneath, the whole citations one tap further ── */
function nbWords(n){var x=nbTx(n);return x.p?x.p.map(function(p){return p.text}).join(''):x.t}
function nbHref(s){var o='',i=0,re=/https?:\/\/[^\s<>"]+/g,m;while(m=re.exec(s)){var u=m[0].replace(/[.,;:)]+$/,'');o+=esc(s.slice(i,m.index))+'<a href="'+esc(u)+'" target="_blank" rel="noopener nofollow">'+esc(u.replace(/^https?:\/\/(www\.)?/,'').replace(/^(.{44}).+$/,'$1\u2026').replace(/\/$/,''))+'</a>';i=m.index+u.length;re.lastIndex=i}return o+esc(s.slice(i))}
/* a citation in two lines: the title, which opens the source, and who, when, where */
function nbCit(c,at){var k=c.key?nbCut(c.cite,c.short):['',c.cite,''],u=c.key?nbUrl(c,at):'',w=[k[0].replace(/[.\s]+$/,''),k[2].replace(/^[.\s]+|[.\s]+$/g,'')].filter(Boolean).map(nbHref).join(' \u00b7 ');if(!k[1])return[nbHref(c.cite),''];return[u?'<a href="'+esc(u)+'" target="_blank" rel="noopener nofollow"'+(u.indexOf('#page=')>0?' title="PDF, page '+u.split('#page=')[1]+'"':'')+'>'+esc(k[1])+'</a>\u202f\u2197':nbHref(k[1]),w]}
function nbWho(c,at){var p=nbPg(at===undefined?c.at:at);return(c.key?c.short:c.cite)+(p?', '+p:'')}
function nbText(n){var x=nbTx(n);if(!x.p)return esc(x.t);var S=n.sources||[],h=nb.so[n.n];return x.p.map(function(p){return esc(p.text)+(p.refs||[]).map(function(r){var c=S[r.i];return c?'<button type="button" class="pr'+(h&&h.i===r.i&&(h.at||'')===(r.at||'')?' on':'')+'" data-nb="ref" data-n="'+n.n+'" data-i="'+r.i+'" data-at="'+esc(r.at||'')+'" title="'+esc(nbWho(c,r.at||''))+'" aria-label="source '+(r.i+1)+': '+esc(nbWho(c,r.at||''))+'">'+(r.i+1)+'</button>':''}).join('')}).join('')}
function nbSrc(n){var S=n.sources||[],num=!!nbTx(n).p,o=nb.so[n.n],any=S.some(function(c){return c.key});if(!S.length)return n.source?'<div class="ps">'+nbHref(n.source)+'</div>':'';var I=function(i){return num?'<i>'+(i+1)+'</i>':''};
 if(!any)return'<div class="ps">'+S.map(function(c,i){return I(i)+nbHref(c.cite)}).join(' \u00b7 ')+'</div>';
 var b='<button type="button" class="ps" data-nb="src" data-n="'+n.n+'" aria-expanded="'+!!o+'"><i class="cv" aria-hidden="true"></i>';if(!o)return b+S.map(function(c,i){return I(i)+esc(nbWho(c))}).join(' \u00b7 ')+'</button>';
 return b+(S.length>1?'sources':'source')+'</button><ol class="psl'+(num?'':' o')+(o.i>=0?' f':'')+'">'+S.map(function(c,i){var on=o.i===i,p=nbPg(c.at),k=nbCit(c,on&&o.at||c.at),L=[k[1]];if(p)L.push('<span'+(c.pdf?' title="page of the file, not the printed one"':'')+'>'+(c.pdf?'PDF ':'')+esc(p)+'</span>');if(c.type)L.push('<span>'+esc(c.type)+'</span>');L=L.filter(Boolean);
  return'<li'+(on?' class="on"':'')+'>'+(num?'<span class="sn">'+(i+1)+'</span>':'')+'<div><div>'+k[0]+'</div>'+(L.length?'<div class="s2">'+L.join(' \u00b7 ')+'</div>':'')+(on?(n.evidence||[]).filter(function(e){return nbQuo(e,i,o.at)}).map(function(e){return'<q>\u201c'+esc(e.quote)+'\u201d'+(e.at&&/,/.test(o.at)?' '+esc(nbPg(e.at)):'')+'</q>'}).join(''):'')+'</div></li>'}).join('')+'</ol>'}
/* the list, once per visit and only for who writes; filtered here, so nothing that is typed is sent anywhere */
function nbSrcs(f){if(nb.src)return f&&f();if(nb.sw)return;nb.sw=1;fetch(NBU+'/sources',{credentials:'omit'}).then(function(r){if(!r.ok)throw r.status;return r.json()}).then(function(d){nb.src=d.sources||[];nb.sm={};nb.src.forEach(function(s){var l=s.key.toLowerCase();if(!nb.sm[l])nb.sm[l]=s});nb.src.forEach(function(s){nb.sm[s.key]=s});f&&f()}).catch(function(e){dbgLog('sources: '+e)}).then(function(){nb.sw=0})}
function nbNear(){var o={};(nb.l||[]).forEach(function(n){(n.sources||[]).forEach(function(c){if(c.key)o[c.key]=(o[c.key]||0)+1})});return o}
/* under the two fields: suggestions for the piece the caret is in, else what the short names stand for */
function nbHint(f,off){var x=f.querySelector('.px'),w=f.querySelector('.px+.pw'),el=document.activeElement,isT=el===f.t,L=[],k=null;nb.sx=null;if(!nb.src)return;
 if(!off&&(isT||el===f.s)&&el.selectionStart===el.selectionEnd){k=nbTok(el.value,el.selectionStart,isT);if(k){var q=el.value.slice(k[0],el.selectionStart),h=q.split(' ')[0];if(!(nb.sm[h]&&q.length>h.length))L=nbSug(nb.src,q,nbNear(),coarse?3:4)}}
 if(L.length)nb.sx={el:el,k:k,L:L,i:-1};x.innerHTML=L.map(function(s,i){return'<button type="button" tabindex="-1" role="option" id="nbx'+i+'" data-nb="pick" data-i="'+i+'" title="'+esc(s.cite)+'"><b>'+esc(s.short)+'</b> '+esc(nbTitle(s))+'</button>'}).join('');x.hidden=!L.length;[f.t,f.s].forEach(function(e){e.removeAttribute('aria-activedescendant')});f.s.setAttribute('aria-expanded',!!L.length);
 var N=nbNames(f.t.value,f.s.value,nb.sm),o=N.k.map(function(s){return'<b>'+esc(s.key)+'</b> '+esc(s.short)});N.odd.forEach(function(s){o.push('<b>'+esc(s)+'</b> not listed \u2014 author, year, title?')});w.innerHTML=o.join(' \u00b7 ');w.hidden=!o.length||!!L.length;nbSee(f)}
/* the title: what the short name does not say */
function nbTitle(s){var c=s.cite,m=/^.{2,120}? (?:\d{4}(?:\/\d\d)?|n\.d)(?: \([^)]*\))?\. /.exec(c);return m?c.slice(m[0].length):c.indexOf(s.short)===0?c.slice(s.short.length):c}
function nbSee(f){var x=f.querySelector('.px');if(!x.hidden&&coarse&&x.scrollIntoView)x.scrollIntoView({block:'nearest'});else if(floating()&&picked)place(picked,true)}
function nbMove(f,d){var s=nb.sx,n;if(!s)return;n=s.L.length+1;s.i=(s.i+1+d+n)%n-1;[].forEach.call(f.querySelectorAll('.px button'),function(b,i){b.classList.toggle('on',i===s.i)});if(s.i<0)s.el.removeAttribute('aria-activedescendant');else s.el.setAttribute('aria-activedescendant','nbx'+s.i)}
function nbPick(f,i){var s=nb.sx;if(!s||!s.L[i])return;var v=s.el.value,t=s.L[i].key+' ',r=v.slice(s.k[1]).replace(/^\s+/,'');s.el.value=v.slice(0,s.k[0])+t+r;var c=s.k[0]+t.length;s.el.focus({preventScroll:true});s.el.setSelectionRange(c,c);nbInput(f,s.el);var w=f.querySelector('.px+.pw');w.innerHTML='<b>'+esc(s.L[i].short)+'</b> '+esc(nbTitle(s.L[i]))+' \u2014 page?';w.hidden=false}
function nbCite(f){var t=f.t,r=nbCiteAt(t.value,nb.ct===undefined?t.value.length:nb.ct);t.value=r.v;t.focus({preventScroll:!coarse});t.setSelectionRange(r.c,r.c);nbInput(f,t)}

/* ── the card ── */
function nbEd(){return !!(nb.ed&&inner.querySelector('.pn form'))}
function nbRe(soft){if(nbEd())return;recard(soft)}
/* what the card of a cell adds under its header; ins(x,y) = does a point lie in what the card is about. can = precise enough to pin a note to a bare spot */
function nbCard(ins,can){var P=[],seen={},add=function(a,t){var k=nbKey(a),w=t?a.t+'|'+t:'';if(!seen[k]&&!(w&&seen[w])){seen[k]=1;if(w)seen[w]=1;P.push(a)}}/* one place in the register twice (summit and landscape name, a few metres apart): its words once */,a=nb.at;if(a&&ins(a.x,a.y))add(a,(nbNotes(a)[0]||{}).text);else a=null;
 if(can){(nb.l||[]).forEach(function(n){if(P.some(function(q){return nbNotes(q).some(function(m){return m.n===n.n})}))return;/* on several names: at the first of them in here */var q=n.pl.filter(function(q){return ins(q.x,q.y)})[0];if(q&&P.length<4)add(nbPl(n,q),n.id?n.text:'')});nb.my.forEach(function(m){var q=xyOf(m.lon,m.lat);if(ins(q[0],q[1])&&P.length<5)add({row:m.row,t:m.n,x:q[0],y:q[1],lon:m.lon,lat:m.lat})})}
 var ed=nb.ed&&nb.ed.a;if(ed&&!seen[nbKey(ed)]&&ins(ed.x,ed.y))add(ed);
 var sh={};if(P.length)return P.map(function(q){return nbBlock(q,sh)}).join('')+(can&&!a&&nb.tp&&ins(nb.tp.x,nb.tp.y)&&!ed&&P.every(function(q){return !!q.row})?nbAsk():'');
 return can&&nb.tp&&ins(nb.tp.x,nb.tp.y)?nbAsk():''}
function nbPl(n,q){return n.id?q:{x:n.x,y:n.y,lon:n.lon,lat:n.lat,nn:1}}
function nbAsk(){return'<div class="pn0"><button type="button" data-nb="new" title="add a note to this spot \u2014 reviewed first">add note here</button></div>'}
function nbBlock(a,sh){var k=nbKey(a),N=nbNotes(a).filter(function(n){if(sh[n.n])return false;return sh[n.n]=1}),M=nbMine(a),ed=nb.ed&&nbKey(nb.ed.a)===k,s='<div class="pn'+(N.length?'':' q')+'" data-k="'+k+'">',ti=a.t||(N[0]&&N[0].title)||(M[0]&&M[0].ti)||'',i,fx=0;
 var lz=ed&&nb.ed.n?'':nbLs(N);if(a.t||ti||lz)s+='<div class="ph">'+(ti?'<b>'+esc(ti)+'</b>':'')+(a.t?'<span class="mut">'+nbKind(a)+'</span>':'')+lz+'</div>';
 for(i=0;i<N.length;i++){var n=N[i],x=nbTx(n),lg=nbClamp(nbWords(n)),cl=lg&&!nb.open[n.n],last=i===N.length-1;if(ed&&nb.ed.n&&nb.ed.n.n===n.n){s+=nbForm(a);fx=1;continue}s+='<p class="pt'+(cl?' cl':'')+'"'+(x.l?' lang="'+esc(x.l)+'"':'')+(cl?' data-nb="more" data-n="'+n.n+'"':'')+'>'+nbText(n)+'</p>';if(!cl)s+=nbMeta(n,a,x)+nbSrc(n);if(n.rev>1&&!cl)s+='<div class="ps">v'+n.rev+(n.changed?' \u00b7 '+nbDay(n.changed):'')+(n.why?' \u00b7 '+esc(n.why):'')+'</div>';
  var ac=(lg?'<button type="button" data-nb="more" data-n="'+n.n+'" aria-expanded="'+(!cl)+'">'+(cl?'more':'less')+'</button>':'')+(ed?'':(last?nbAdd(a,true):'')+(cl?'':'<button type="button" data-nb="fix" data-n="'+n.n+'" title="suggest a change \u2014 reviewed first" aria-label="suggest a change">edit</button>'))+(cl||!(n.topics||[]).length?'':'<span class="tgs">'+n.topics.map(function(t){var b=nbTm([t]);return b?'<button type="button" class="tg" data-nb="topic" data-t="'+b+'" aria-pressed="'+(nb.tf===b)+'" title="'+(nb.tf===b?'show all':'only #'+t+' on the map')+'">'+'#'+t+'</button>':''}).join('')+'</span>');if(ac)s+='<div class="pa">'+ac+'</div>'}
 M.forEach(function(m){nbCheck(m);if(m.pub===2);else if(!N.some(function(n){return nbSays(n,m.t)}))s+=m.r?(m.w?'<p class="pt mut">'+esc(m.w)+'</p>':'')/* the note above has the words, this line what is meant to change */:'<p class="pt mut">'+esc(m.t)+'</p>';else if(!m.pub)m.pub=1;s+='<div class="pa"><span>'+(m.r?'your change':'yours')+' \u00b7 '+(m.q?(navigator.onLine===false?'saved, sends when online':'sending'+ldots()):m.pub===2?'replaced':m.pub?'published':'in review')+'</span><button type="button" data-nb="back" data-id="'+m.id+'">take back</button></div>'});
 if(nb.er&&nb.er.k===k)s+='<div class="pe" role="alert">'+esc(nb.er.t)+'</div>';
 if(ed&&!fx)s+=nbForm(a);else if(!ed&&!N.length&&!M.length)s+='<div class="pa">'+nbAdd(a,false)+'</div>';return s+'</div>'}
/* what else there is to say about a note, one quiet line each, only where it applies */
function nbMeta(n,a,x){var o=[],nm=[];(n.places||[]).forEach(function(p){if(p.row!==a.row&&p.name!==a.t&&nm.indexOf(p.name)<0)nm.push(p.name)});if(nm.length)o.push('also '+nm.map(esc).join(' \u00b7 '));if(n.radius_m)o.push(nbM(n.radius_m)+' around');if(n.acc_m)o.push('\u00b1\u202f'+nbM(n.acc_m));if((n.behind||[]).indexOf(x.l)>=0){var f=Object.keys(n.texts).filter(function(l){return n.behind.indexOf(l)<0})[0];o.push(f?esc(f.toUpperCase())+' is newer':'older wording')}return o.length?'<div class="ps">'+o.join(' \u00b7 ')+'</div>':''}
function nbLs(N){var L={},on;N.forEach(function(n){if(n.texts){on=on||nbTx(n).l;Object.keys(n.texts).forEach(function(l){L[l]=1})}});L=Object.keys(L).sort();return L.length<2?'':'<span class="lgs" role="group" aria-label="language of the note">'+L.map(function(l){return'<button type="button" data-nb="lang" data-l="'+esc(l)+'" lang="'+esc(l)+'" aria-pressed="'+(l===on)+'" title="'+esc(nbLn(l))+'" aria-label="'+esc(nbLn(l))+'">'+esc(l.toUpperCase())+'</button>'}).join('')+'</span>'}
function nbDay(d){var t=new Date(d+'T12:00:00Z');return isNaN(t)?d:t.toLocaleDateString('en-GB',{day:'numeric',month:'short',year:'numeric',timeZone:'UTC'})}
/* a draft per place, and one per note that is being corrected */
function nbDk(a,n){var l=n?nbTx(n).l:'';return nbKey(a)+(n?'#'+n.n+(n.texts&&l!==n.lang?'~'+l:''):'')}
/* ready to go: some words, and for a correction words that differ */
function nbOk(t,s,n){t=t.replace(/\s*\[\s*\]/g,'').replace(/\s+/g,' ').trim();var b=nbBare(t).length;return b>=8&&b<=NB_MAX&&(!n||t!==nbTx(n).t||s.replace(/\s+/g,' ').trim()!==(n.source||''))}
function nbAdd(a,more){return'<button type="button" data-nb="add" title="add a note \u2014 reviewed first" aria-label="add a note">'+(more?'add':'add note')+'</button>'}
function nbForm(a){var n=nb.ed.n,d=nb.dr[nbDk(a,n)]||(n?{t:nbTx(n).t,s:n.source||''}:{});return'<form novalidate>'+(n&&n.texts?'<div class="pw" style="border-bottom:1px solid var(--rule)">editing <b>'+esc(nbTx(n).l.toUpperCase())+'</b></div>':'')+(n||a.row||a.nn?'':'<input class="ti" name="ti" maxlength="80" autocomplete="off" placeholder="name, if any" aria-label="name of the spot, optional" value="'+esc(d.ti||'')+'">')+'<textarea name="t" rows="3" maxlength="'+2*NB_MAX+'" autocomplete="off" placeholder="'+(a.t?'about '+esc(a.t):'about this spot')+'" aria-label="the note, shown publicly after review">'+esc(d.t||'')+'</textarea><div class="pc"><input name="s" maxlength="400" autocomplete="off" autocapitalize="off" spellcheck="false" role="combobox" aria-autocomplete="list" aria-expanded="false" aria-controls="nbx" placeholder="source: book, link" aria-label="source of the whole note, optional" value="'+esc(d.s||'')+'"><button type="button" data-nb="cite" title="source for this sentence \u2014 or type [">cite</button></div><div class="px" id="nbx" role="listbox" aria-label="listed sources" hidden></div><div class="pw" aria-live="polite" hidden></div>'+(n?'<input name="w" maxlength="200" autocomplete="off" placeholder="why" aria-label="what changed, and why; shown with the note" value="'+esc(d.w||'')+'">':'')+'<div class="pf"><span title="Reviewed, then public under CC BY 4.0. Nothing about you is kept; this device keeps a receipt to take it back.">public after review</span><button type="button" data-nb="no" title="Esc">cancel</button><button type="submit" class="go"'+(nbOk(d.t||'',d.s||'',n)?'':' disabled')+' title="'+(coarse?'':'\u2318/Ctrl + Enter')+'">send</button></div></form>'}
function nbFit(t){t.style.height='auto';t.style.height=Math.min(t.scrollHeight+2,coarse?190:240)+'px'}
function nbOpen(a,n){nb.er=null;nb.ed={a:a,n:n||null};mnAuto(false);if(tip.classList.contains('min'))setMin(false,true);if(a.row)nbRow(a.row);recard();nbPaint();nb.ct=undefined;nbSrcs(function(){var f=inner.querySelector('.pn form');if(f)nbHint(f)});var f=0,go=function(){var t=inner.querySelector('.pn form textarea');if(!t){if(f++<12)setTimeout(go,50);return}nbFit(t);t.focus({preventScroll:!coarse});t.setSelectionRange(t.value.length,t.value.length);nbHint(t.form);if(floating()&&picked)place(picked,true)};go()}
function nbClose(){nb.ed=null;var f=inner.querySelector('.pn form');if(f)f.remove();nbPaint();recard()}
function nbFind(k){var a=nb.at;if(a&&nbKey(a)===k)return a;var o=null;(nb.l||[]).forEach(function(n){n.pl.forEach(function(q){q=nbPl(n,q);if(!o&&nbKey(q)===k)o=q})});nb.my.forEach(function(m){if(!o&&m.k===k){var q=xyOf(m.lon,m.lat);o={row:m.row,t:m.n,x:q[0],y:q[1],lon:m.lon,lat:m.lat}}});return o||(nb.ed&&nb.ed.a)}

/* ── sending: on the device first, then in the background until it has arrived ── */
function nbPost(it){return fetch(NBU,{method:'POST',credentials:'omit',headers:obHdr(it),body:JSON.stringify(it.b)}).then(function(r){return r.json().catch(function(){return{}}).then(function(j){return{s:r.status,j:j||{},ra:+r.headers.get('Retry-After')||0}})})}
function nbLate(it,x){var m=nb.my.filter(function(q){return q.id===it.id})[0],o=x.j&&x.j.notes&&x.j.notes[0]||{};if(!m)return;m.q=0;if(x.s===202&&o.state!=='refused'){if(o.state==='known')nb.my.splice(nb.my.indexOf(m),1);nb.er=null;showHint(o.state==='known'?'already here \u2014 thank you':'thank you \u00b7 in review',3200)}else{/* refused: the words go back into the box */nb.my.splice(nb.my.indexOf(m),1);if(m.l)nb.lg=m.l;nb.dr[m.k+(m.r?'#'+m.r:'')+(m.l?'~'+m.l:'')]={t:m.t,s:m.s||'',ti:m.ti||'',w:m.w||''};nb.er={k:m.k,t:'not sent: '+String(o.error||x.j.error||'please try again').slice(0,220)};var a=nbFind(m.k);if(a&&picked&&inner.querySelector('.pn,.pn0')){nb.at=a;nbSave();nbPaint();var er=nb.er,go=function(n){nbOpen(a,n);nb.er=er;recardErr()};if(m.r)nbFresh(a,m.r).then(go);else go();return}showHint(nb.er.t,4200,true)}nbSave();nbPaint();nbRe(true)}
/* a correction was refused, most likely because the note has changed since: its words of today, so that the next try is written against them */
function nbFresh(a,k){var old=nbNotes(a).filter(function(n){return n.n===k})[0]||null;return fetch(NBU+'?n='+k,{credentials:'omit'}).then(function(r){return r.ok?r.json():null}).then(function(d){var n=d&&d.data&&d.data.notes&&d.data.notes[0];if(old&&n)['text','source','sources','parts','rev','changed','why','lang','texts','parts_by_lang','behind','evidence','places','topics','acc_m','radius_m'].forEach(function(f){old[f]=n[f]});return old}).catch(function(){return old})}
function recardErr(){var f=inner.querySelector('.pn form');if(f&&nb.er&&!inner.querySelector('.pn .pe')){var d=document.createElement('div');d.className='pe';d.setAttribute('role','alert');d.textContent=nb.er.t;f.parentNode.insertBefore(d,f)}else if(!f)setTimeout(recardErr,160)}
var NBX=outbox({load:function(){return JSON.parse(localStorage.getItem('neg-nq')||'[]')},save:function(q){try{if(q.length)localStorage.setItem('neg-nq',JSON.stringify(q));else localStorage.removeItem('neg-nq')}catch(e){}},uuid:trUUID,now:function(){return Date.now()},later:function(f,ms){return setTimeout(f,ms)},cancel:function(t){clearTimeout(t)},online:function(){return navigator.onLine!==false},send:nbPost,park:function(){nbRe(true)},late:nbLate,drop:function(it){nb.my=nb.my.filter(function(m){return m.id!==it.id});nbSave();nbPaint()},err:function(e){dbgLog('notes: '+e)}});
window.addEventListener('online',function(){NBX.kick()});document.addEventListener('visibilitychange',function(){if(!document.hidden)NBX.kick()});setTimeout(function(){NBX.pump()},3200);
function nbSend(){var a=nb.ed&&nb.ed.a,f=inner.querySelector('.pn form');if(!a||!f)return;var t=f.t.value.replace(/\s*\[\s*\]/g,'').replace(/\s+\]/g,']').replace(/\s+/g,' ').trim(),s=f.s.value.replace(/\s+/g,' ').trim(),ti=f.ti?f.ti.value.replace(/\s+/g,' ').trim():'';var o=nb.ed.n,ol=o&&o.texts&&nbTx(o).l!==o.lang?nbTx(o).l:'',y=f.w?f.w.value.replace(/\s+/g,' ').trim():'';if(!nbOk(t,s,o))return;
 var go=function(d){if(a.row&&!d){nb.er={k:nbKey(a),t:'no connection \u2014 your words are kept'};recardErr();var b=f.querySelector('.go');if(b)b.disabled=false;return}var id=trUUID(),b={text:t};if(s)b.source=s;if(a.row){b.id=d.id;b.name=d.name}else{b.lon=a.lon;b.lat=a.lat;if(ti)b.title=ti}if(o){b.replaces=o.n;b.rev=o.rev;if(y)b.why=y;b.source=s;if(ol)b.lang=ol}
  nb.my.push({id:id,k:nbKey(a),row:a.row||0,n:a.t||'',lon:a.lon,lat:a.lat,t:t,s:s,ti:ti,r:o?o.n:0,l:ol||undefined,w:y,q:1,d:Date.now()});nbSave();delete nb.dr[nbDk(a,o)];nb.er=null;nb.at=a;nb.ed=null;f.remove();recard();nbPaint();NBX.put({id:id,b:b,k:id},null)};
 f.querySelector('.go').disabled=true;if(a.row)nbRow(a.row).p.then(go);else go(null)}
/* where is it now? asked when the card with an own note opens, at most every few minutes */
function nbCheck(m){var now=Date.now();if(m.q||now-(nb.chk[m.id]||0)<18e4||now-m.d<6e4||navigator.onLine===false)return;nb.chk[m.id]=now;fetch(NBU+'/mine',{method:'POST',credentials:'omit',headers:{'Content-Type':'application/json'},body:JSON.stringify({receipt:m.id})}).then(function(r){return r.ok?r.json():null}).then(function(j){if(!j||!j.notes)return;var o=j.notes[0];if(!o){nb.my.splice(nb.my.indexOf(m),1);nbSave();nbPaint();showHint('your note was declined and deleted',3600);nbRe(true)}else if(o.state==='published'&&!m.pub||o.state==='replaced'&&m.pub!==2){m.pub=o.state==='replaced'?2:1;nbSave();delete nb.row[m.row];nb.c={};nb.l=null;nbSync();nbRe(true)}}).catch(function(){delete nb.chk[m.id]})}
function nbBack(id){var m=nb.my.filter(function(q){return q.id===id})[0];if(!m)return;var gone=function(){var i=nb.my.indexOf(m);if(i>=0)nb.my.splice(i,1);nbSave();if(m.row)delete nb.row[m.row];nb.c={};nbSync();nbRe();showHint('taken back',1800)};if(m.q&&NBX.discard(id)){gone();return}
 fetch(NBU+'/mine',{method:'POST',credentials:'omit',headers:{'Content-Type':'application/json'},body:JSON.stringify({receipt:id,withdraw:true})}).then(function(r){if(!r.ok)throw r.status;gone()}).catch(function(){showHint('no connection \u2014 try again',3200,true)})}

/* ── hands ── */
inner.addEventListener('click',function(e){var b=e.target.closest&&e.target.closest('[data-nb]');if(!b)return;e.preventDefault();e.stopPropagation();var w=b.getAttribute('data-nb'),bl=b.closest('.pn');mnAuto(false);
 if(w==='more'){var n=b.getAttribute('data-n');if(b.tagName==='P'||!nb.open[n])nb.open[n]=1;else delete nb.open[n];recard(true);if(floating()&&picked)place(picked,true)}
 else if(w==='src'||w==='ref'){var sn=b.getAttribute('data-n'),si=w==='ref'?+b.getAttribute('data-i'):-1,sa=b.getAttribute('data-at')||'',so=nb.so[sn];if(so&&(w==='src'||so.i===si&&(so.at||'')===sa))delete nb.so[sn];else{nb.so[sn]={i:si,at:sa};nb.open[sn]=1}recard(true);if(floating()&&picked)place(picked,true);if(w==='ref'&&nb.so[sn]){var sl=inner.querySelector('.psl li.on');if(sl&&sl.scrollIntoView)sl.scrollIntoView({block:'nearest'})}}
 else if(w==='lang'){nb.lg=b.getAttribute('data-l');recard(true);if(floating()&&picked)place(picked,true)}else if(w==='topic')nbTopic(+b.getAttribute('data-t'))
 else if(w==='cite')nbCite(b.closest('form'));else if(w==='pick')nbPick(b.closest('form'),+b.getAttribute('data-i'))
 else if(w==='new'&&nb.tp)nbOpen(nb.tp);else if(w==='add'&&bl){var a=nbFind(bl.getAttribute('data-k'));if(a)nbOpen(a)}else if(w==='fix'&&bl){var q=nbFind(bl.getAttribute('data-k')),k=+b.getAttribute('data-n'),o=q&&nbNotes(q).filter(function(n){return n.n===k})[0];if(o)nbOpen(q,o)}else if(w==='no')nbClose();else if(w==='back')nbBack(b.getAttribute('data-id'))});
inner.addEventListener('submit',function(e){if(!e.target.closest('.pn'))return;e.preventDefault();nbSend()});
function nbInput(f,el){nb.dr[nbDk(nb.ed.a,nb.ed.n)]={t:f.t.value,s:f.s.value,ti:f.ti?f.ti.value:'',w:f.w?f.w.value:''};f.querySelector('.go').disabled=!nbOk(f.t.value,f.s.value,nb.ed.n);if(el===f.t){nbFit(f.t);var n=nbBare(f.t.value).length,c=f.querySelector('.pf span');c.textContent=n>NB_MAX-300?fmt(n)+' / '+fmt(NB_MAX):'public after review'}if(el===f.t||el===f.s)nbHint(f)}
inner.addEventListener('input',function(e){var f=e.target.closest&&e.target.closest('.pn form');if(f&&nb.ed)nbInput(f,e.target)});
/* the caret of the text is remembered (a tap on a button takes the focus on some devices); a press on a suggestion leaves the focus, and a phone's keyboard, where it is */
document.addEventListener('selectionchange',function(){var t=document.activeElement;if(t&&t.name==='t'&&nb.ed&&inner.contains(t))nb.ct=t.selectionStart});
inner.addEventListener('mousedown',function(e){if(e.target.closest&&e.target.closest('.pn form [data-nb=pick],.pn form [data-nb=cite]'))e.preventDefault()});
inner.addEventListener('focusin',function(e){var f=e.target.closest&&e.target.closest('.pn form');if(f&&(e.target===f.s||e.target===f.t))nbHint(f)});
inner.addEventListener('focusout',function(e){var f=e.target.closest&&e.target.closest('.pn form');if(f&&(!e.relatedTarget||!f.contains(e.relatedTarget)))setTimeout(function(){if(f.isConnected&&!f.contains(document.activeElement))nbHint(f,true)},120)});
inner.addEventListener('keydown',function(e){if(!e.target.closest||!e.target.closest('.pn form'))return;e.stopPropagation();var f=e.target.form||e.target.closest('form'),sx=nb.sx&&nb.sx.el===e.target?nb.sx:null;if(e.isComposing)return;if(sx&&(e.key==='ArrowDown'||e.key==='ArrowUp')){e.preventDefault();nbMove(f,e.key==='ArrowDown'?1:-1)}else if(sx&&(e.key==='Enter'||e.key==='Tab')&&!e.metaKey&&!e.ctrlKey&&sx.i>=0){e.preventDefault();nbPick(f,sx.i)}else if(sx&&e.key==='Enter'&&e.target===f.s&&!e.metaKey&&!e.ctrlKey){/* a half-typed source is not sent by accident */e.preventDefault();nbHint(f,true)}else if(sx&&e.key==='Escape'){e.preventDefault();nbHint(f,true)}else if(e.key==='Escape'){e.preventDefault();nbClose();main.focus({preventScroll:true})}else if(e.key==='Enter'&&(e.metaKey||e.ctrlKey)){e.preventDefault();nbSend()}},true);
function nbState(){return{at:nb.at?nbKey(nb.at):'',view:(nb.l||[]).length,dots:nb.g?nb.g.childNodes.length:0,mine:nb.my.length,queue:NBX.list().length,ed:nbEd()}}
`
