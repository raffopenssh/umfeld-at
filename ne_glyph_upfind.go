// ne_glyph_upfind.go — the page side of two find-box additions:
//
//  1. TEMPORARY UPLOADS (server: ne_glyph_upload.go). A paper clip in the open find box (any state;
//     several files = several uploads, combined: upGo → upOne → upPlan)
//     (also: drop a file anywhere on the page, or paste one / paste GeoJSON, KML, WKT text).
//     Text formats are gzipped in the browser; progress is the box itself (one line of text,
//     a 2 px bar on its lower edge), then the outline is selected like any other area.
//     up.m = localStorage `neg-up` {handle: {c: owner code, r: read code, s: share code, n, t}}.
//     The address bar only ever shows the handle; upSub() swaps in the owner code inside the
//     page's one fetch (same-origin API paths only — never a peer URL), upX() the share or
//     read code in export links. Card: upNest (share link · stop sharing · remove).
//  2. POSITIONS (server: coord_parse.go, /api/v1/coord). Whatever is typed or pasted that
//     could be a position — degrees in any notation, a map link, a Plus code, UTM/MGRS, an
//     Austrian grid pair — becomes the first row(s) of the list (crdItems). Plain decimal
//     degrees are read on the spot (crdLocal), everything else is asked for once per text.
//
// Hooks in ne_glyph.go: fetch, opnMine, applyHash (upCase), admOutline (upOut), admCard
// (upNest), copyLink (upLink), assemble (crdItems), renderSearch (crdAsk, crdNote), rowHTML.
package main

const neGlyphUploadBtn = `<span class="gt-um" role="status" aria-live="polite"></span><button type="button" class="gt-b gt-u" aria-label="upload your own outline: GeoJSON, KML or KMZ, GPX, zipped Shapefile, WKT" title="your own outline · GeoJSON, KML, GPX, zipped Shapefile, WKT — or drop a file on the map · private until you share it" tabindex="-1"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="m16 6-8.414 8.586a2 2 0 0 0 2.829 2.829l8.414-8.586a4 4 0 1 0-5.657-5.657l-8.379 8.551a6 6 0 1 0 8.485 8.485l8.379-8.551"/></svg></button><input type="file" class="gt-uf" multiple hidden tabindex="-1" aria-hidden="true" accept=".geojson,.json,.kml,.kmz,.gpx,.zip,.shp,.wkt,.csv,.txt,.gz,application/geo+json,application/json,application/vnd.google-earth.kml+xml,application/vnd.google-earth.kmz,application/gpx+xml,application/zip,text/plain">`

const neGlyphUploadCSS = `
.gt-s .gt-u,.gt-um{display:none}
.glyph-tools.open .gt-s .gt-u{display:inline-flex;padding:.1em .15em;opacity:.5;transition:opacity .15s}.glyph-tools.open .gt-s .gt-u svg{width:.92em;height:.92em;stroke-width:1.9}
.glyph-tools.open .gt-s .gt-u:hover,.glyph-tools.open .gt-s .gt-u:focus-visible{opacity:1}
.glyph-tools.set .gt-s .gt-u,.glyph-tools.upl .gt-s .gt-u{display:none}.glyph-tools.open .gt-s .gt-u{flex:none}
.glyph-tools.open.upl .gt-um{display:block;width:17em;min-width:0;flex:1 1 auto;color:var(--mut);white-space:nowrap;overflow:hidden;text-overflow:ellipsis;cursor:default;font-variant-numeric:tabular-nums}
.glyph-tools.open.upl .gt-in,.glyph-tools.open.upl .gt-g{display:none!important}
.glyph-tools.open.upl .gt-s::after{content:"";position:absolute;left:0;bottom:-1px;height:2px;border-radius:1px;width:calc(var(--up,0)*100%);background:var(--fg);opacity:.5;transition:width .25s ease-out;pointer-events:none}
.glyph-tools.open.upl.upw .gt-s::after{animation:gtup 1.1s ease-in-out infinite alternate}@keyframes gtup{from{opacity:.15}to{opacity:.6}}
.glyph-tools.open.upl.upe .gt-um{color:var(--fg);white-space:normal;cursor:pointer;line-height:1.3;padding:.15em 0}.glyph-tools.open.upl.upe .gt-s::after{display:none}
.glyph-tools.drop .gt-s{border-color:var(--fg);border-style:dashed}
.glyph-tip .hd b.upt{cursor:text;border-radius:3px}.glyph-tip .hd b.upt:focus-visible{outline:1px solid var(--fg);outline-offset:2px}
.glyph-tip .hd .upe{flex:none;align-self:center;margin:0 auto 0 -.75em;padding:.15em .3em;background:none;border:0;color:inherit;cursor:pointer;opacity:.4;line-height:1;-webkit-tap-highlight-color:transparent}.glyph-tip .hd .upe:hover,.glyph-tip .hd .upe:focus-visible,.glyph-tip .hd b.upt:hover+.upe{opacity:1}
.glyph-tip .hd .upe svg{display:block;width:.9em;height:.9em;fill:none;stroke:currentColor;stroke-width:1.7;stroke-linecap:round;stroke-linejoin:round}
.glyph-tip .hd .upi{flex:1 1 auto;min-width:0;font:inherit;font-weight:600;color:inherit;background:transparent;border:0;border-bottom:1px solid var(--fg);border-radius:0;padding:0;margin:0 0 -1px;outline:0;-webkit-appearance:none;appearance:none}
@media(hover:none) and (pointer:coarse){.glyph-tip .hd .upi{font-size:16px}.glyph-tip .hd .upe{opacity:.6;padding:.35em .55em;margin-left:-.9em}}
.glyph-tip .hd .upts{display:flex;align-items:baseline;min-width:0;white-space:pre;font-weight:600}.glyph-tip .hd .upts>b{flex:0 1 auto;min-width:1.5em}.glyph-tip .hd .upts>b.upo{flex:none;min-width:0}.glyph-tip .hd .upts .upe{margin:0 0 0 -.1em}.glyph-tip .hd.ed .upts>b:not(.upo){flex-shrink:4}.glyph-tip .hd .upts .upi{flex:0 1 auto;width:auto}
.glyph-tip .upn{align-items:baseline;gap:.25em .6em}.glyph-tip .upn .pzb.go{opacity:.6}.glyph-tip .upn .upk{display:inline-flex;align-self:center;padding:.15em .3em}.glyph-tip .upn .upk svg{display:block;width:1em;height:1em;fill:none;stroke:currentColor;stroke-width:1.6;stroke-linecap:round;stroke-linejoin:round}.gt-k.go{opacity:.4}
@media(prefers-reduced-motion:reduce){.glyph-tools.open.upl.upw .gt-s::after{animation:none;opacity:.4}}
@media(max-width:640px),(hover:none) and (pointer:coarse){.glyph-tools.open .gt-s .gt-u{padding:.1em .45em;opacity:.6}.glyph-tools.open .gt-s .gt-u svg{width:1.05em;height:1.05em}.glyph-tools.open.upl .gt-um{width:100%}}
`

const neGlyphUploadJS = `
/* ── temporary uploads (ne_glyph_upfind.go) ── */
var up={m:null,busy:false,t:0},UP_H=/u_[a-z2-7]{16}(?![a-z2-7])/g,tU=tools.querySelector('.gt-u'),tUF=tools.querySelector('.gt-uf'),tUM=tools.querySelector('.gt-um');
function upAll(){if(up.m)return up.m;try{up.m=JSON.parse(localStorage.getItem('neg-up')||'{}')||{}}catch(e){up.m={}}var now=Date.now(),ch=false;for(var k in up.m)if(!up.m[k]||!up.m[k].c||now-(up.m[k].t||0)>40*864e5){delete up.m[k];ch=true}if(ch)upSave();return up.m}
function upSave(){try{localStorage.setItem('neg-up',JSON.stringify(up.m))}catch(e){}}
function upIs(c){return/^(u_[a-z2-7]{16}|us_[a-z2-7]{26})$/.test(c||'')}
function upCase(v){return upIs(v)?v:v.toUpperCase()}
function upHas(u){return u.indexOf('_')>0&&/u[krs]?_[a-z2-7]{16}/.test(u)}
/* the owner code goes into same-origin API calls only: never into a peer URL, never into the address bar */
function upSub(u){if(u.charAt(0)!=='/'||u.charAt(1)==='/')return u;var m=upAll();return u.replace(UP_H,function(h){return m[h]?m[h].c:h})}
/* export links are handed on (a CSV link in a sheet): the share code when there is one, else the read code */
function upX(h){if(!h||h.indexOf('u_')<0)return h;var m=upAll();return h.replace(UP_H,function(k){var e=m[k];return e?(e.s||e.r||k):k})}
function upHash(h){var m=upAll(),priv=false;h=h.replace(UP_H,function(k){var e=m[k];if(e&&e.s)return e.s;priv=true;return k});return{h:h,priv:priv}}
function upCopy(u,msg){var done=function(ok){showHint(ok?msg:u,ok?2200:9000)};if(navigator.clipboard&&navigator.clipboard.writeText)navigator.clipboard.writeText(u).then(function(){done(true)},function(){done(fallback(u))});else done(fallback(u))}
function upShareURL(){return linkSafe(pubOrigin()+location.pathname+upHash(curHash()).h)}
/* the link icon on an upload: its share link when there is one; a private upload says how to get one */
function upMint(c){var e=upAll()[c];return fetch('/api/v1/ne/glyph/upload/share?c='+c,{method:'POST',credentials:'omit'}).then(jsonOf).then(function(d){e.s=d.s;upSave();if(admOut[c])admOut[c].s=d.s})}
/* the link icon on an upload IS its share link: the first click makes it (own uploads only), every click copies it */
function upLink(){var h=curHash();if(!upHas(h))return false;var m=upAll(),need=(h.match(UP_H)||[]).filter(function(k){return m[k]&&!m[k].s}),go=function(first){var r=upHash(curHash());if(r.priv){showHint('private upload \u2014 only its owner can share it',4200);return}upRedraw();upCopy(linkSafe(pubOrigin()+location.pathname+r.h),first?'share link copied \u2014 anyone with it sees this outline \u00b7 stop sharing in its card':'share link copied')};
 if(!need.length){go(false);return true}tK.classList.add('go');Promise.all(need.map(upMint)).then(function(){tK.classList.remove('go');go(true)},function(){tK.classList.remove('go');showHint('that did not work \u2014 try again',3200)});return true}
/* admOutline for an upload: keep the local record in step; say why a link does not open */
function upOut(c){return function(r){var m=upAll(),e=m[c];if(!r.ok){if(r.status===404&&e){delete m[c];upSave()}showHint(r.status===403?'private upload \u2014 ask its owner for a share link':r.status===404?'this upload is gone \u2014 uploads are temporary':'the upload could not be loaded',5200);throw new Error('HTTP '+r.status)}return r.json().then(function(d){if(e){e.t=Date.now();e.n=d.n;if(d.s)e.s=d.s;else delete e.s;if(d.r)e.r=d.r;upSave()}d.c=c;return d})}}
function upDate(t){try{return new Date(t*1000).toLocaleDateString(undefined,{day:'numeric',month:'short'})}catch(e){return''}}
function upNest(s){if(!s||!upIs(s.c))return'';var e=upAll()[s.c],o=admOut[s.c]||{},b=function(a,t,ti){return'<button type="button" class="pzb" data-up="'+a+'"'+(ti?' title="'+ti+'"':'')+'>'+t+'</button>'},keep=o.expires?' title="kept until '+upDate(o.expires)+' \u00b7 30 days after its last use"':'';
 if(!e)return'<div class="pup upn"><span'+keep+'>shared upload \u00b7 temporary</span></div>';
 var ln=tK&&tK.querySelector('.ln'),ic='<button type="button" class="pzb upk" data-up="link" aria-label="'+(e.s?'copy the share link':'make a share link')+'" title="'+(e.s?'copy the share link':'make a link that opens this outline for others')+' \u2014 the link icon below the map does the same">'+(ln?ln.outerHTML:'link')+'</button>';
 return'<div class="pup upn"><span'+keep+'>'+(e.s?'shared by link':'private \u00b7 this browser only')+'</span>'+ic+(e.s?b('unshare','stop sharing','the share link stops working'):'')+b('del','remove','delete the upload'+(e.s?' and its share link':''))+'</div>'}
/* the owner names the upload IN PLACE: the card's title is the field (tap the name or the pencil). Enter / leaving the field saves, Esc gives it back; the new name stands at once (card, find box, link) and is taken back if the server refuses. 16 px on touch: no zoom-in on focus */
var UP_PEN='<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4Z"/></svg>';
/* own = this browser holds the owner code: by handle, or by the share / read code of one of its uploads (the owner opening the own share link) */
function upOwn(c){var m=upAll();if(m[c])return m[c];for(var k in m)if(m[k].s===c||m[k].r===c)return m[k];return null}
function upT1(c,n){return'<b class="upt" data-up="name" data-c="'+esc(c)+'" role="button" tabindex="0" title="rename">'+esc(n)+'</b><button type="button" class="upe" data-up="name" data-c="'+esc(c)+'" aria-label="rename this upload" title="rename">'+UP_PEN+'</button>'}
/* the card's title with every OWN upload in it as a field-to-be: one area → its name; a combination → the names joined by their operators, the uploads among them editable */
function upTitle(s){if(s.set){if(s.set.length>3||!s.set.some(function(m){return m.t==='adm'&&upIs(m.c)&&upOwn(m.c)}))return'';return'<span class="upts">'+s.set.map(function(m,i){var n=lblN(m.n,m.t==='adm'?m.s:'');return(i?'<b class="upo"> '+SOP[m.op||'u']+' </b>':'')+(m.t==='adm'&&upIs(m.c)&&upOwn(m.c)?upT1(m.c,n):'<b>'+esc(n)+'</b>')}).join('')+'</span>'}
 if(!upIs(s.c)||!upOwn(s.c))return'';return upT1(s.c,s.n)}
function upSetName(c,v){var e=upOwn(c);if(e){e.n=v;upSave()}if(admOut[c])admOut[c].n=v;if(!asel)return;if(asel.c===c){asel.n=asel.name=v;if(asel.row)asel.row[8]=v}else if(asel.set){var hit=false;asel.set.forEach(function(m){if(m.t==='adm'&&m.c===c){m.n=v;hit=true}});if(!hit)return;asel.n=asel.name=setName(asel.set)}else return;tagKey='';tagSync();upRe()}
function upName(c,v,old){var e=upOwn(c);upSetName(c,v);fetch('/api/v1/ne/glyph/upload/name?c='+(e?e.c:c)+'&name='+encodeURIComponent(v),{method:'POST',credentials:'omit'}).then(jsonOf).then(function(d){if(d&&d.n&&d.n!==v)upSetName(c,d.n);showHint('renamed',1500)}).catch(function(){upSetName(c,old);showHint('the name could not be saved \u2014 try again',3600)})}
function upEdit(el){var hd=inner.querySelector('.hd');if(!hd||up.ed)return;var c=el&&el.dataset&&el.dataset.c,b=null;[].forEach.call(hd.querySelectorAll('b.upt'),function(x){if(!b&&(!c||x.dataset.c===c))b=x});if(!b)return;c=b.dataset.c;if(!upOwn(c))return;var key=asel&&asel.c,old=b.textContent,i=document.createElement('input'),pen=b.nextElementSibling,done=false;
 i.className='upi';i.type='text';i.value=old;i.maxLength=64;i.size=Math.max(6,Math.min(40,old.length+2));i.enterKeyHint='done';i.autocomplete='off';i.spellcheck=false;i.setAttribute('autocapitalize','off');i.setAttribute('autocorrect','off');i.setAttribute('aria-label','name of this upload \u00b7 Enter saves, Esc cancels');
 var fin=function(save){if(done)return;done=true;up.ed=null;var v=i.value.replace(/\s+/g,' ').trim();if(!asel||asel.c!==key)return;if(!save||!v||v===old){upRe();return}upName(c,v,old)};
 i.addEventListener('input',function(){i.size=Math.max(6,Math.min(40,i.value.length+2))});
 i.addEventListener('keydown',function(e){e.stopPropagation();if(e.key==='Enter'){e.preventDefault();fin(true)}else if(e.key==='Escape'){e.preventDefault();fin(false)}});
 ['keyup','keypress','click','dblclick','pointerdown','mousedown','touchstart','wheel'].forEach(function(t){i.addEventListener(t,function(e){e.stopPropagation()},{passive:true})});
 i.addEventListener('blur',function(){fin(true)});b.replaceWith(i);if(pen&&pen.classList.contains('upe'))pen.hidden=true;hd.classList.add('ed');up.ed=i;i.focus({preventScroll:false});i.select()}
fig.addEventListener('keydown',function(e){var b=e.target.closest&&e.target.closest('b.upt');if(b&&(e.key==='Enter'||e.key===' '||e.key==='F2')){e.preventDefault();e.stopPropagation();upEdit(b)}});
function upRedraw(){if(asel&&upIs(asel.c)){picked=null;showSel()}}
function upRe(){if(asel){picked=null;showSel()}}
function upAct(a,btn){if(a==='name')return upEdit(btn);var c=asel&&asel.c,m=upAll(),e=m[c];if(!e)return;var q='/api/v1/ne/glyph/upload',fail=function(){showHint('that did not work \u2014 try again',3200);upRedraw()};
 if(a==='link')return copyLink();
 if(a==='del'&&btn.dataset.sure!=='1'){btn.dataset.sure='1';btn.textContent='remove \u2014 sure?';setTimeout(function(){if(btn.isConnected){btn.dataset.sure='';btn.textContent='remove'}},3500);return}
 btn.classList.add('go');btn.disabled=true;
 if(0);
 else if(a==='unshare')fetch(q+'/share?c='+c,{method:'DELETE',credentials:'omit'}).then(function(r){if(!r.ok)throw 0;delete e.s;upSave();if(admOut[c])delete admOut[c].s;upRedraw();showHint('sharing stopped \u2014 the link no longer opens',3200)}).catch(fail);
 else if(a==='del')fetch(q+'?c='+c,{method:'DELETE',credentials:'omit'}).then(function(r){if(!r.ok&&r.status!==404)throw 0;delete m[c];upSave();delete admOut[c];clearSel();setHash();showHint('upload removed',2600)}).catch(fail)}
fig.addEventListener('click',function(e){var b=e.target.closest&&e.target.closest('[data-up]');if(!b)return;e.stopPropagation();e.preventDefault();upAct(b.dataset.up,b)});
/* progress is the box: one line of text, a bar on its lower edge (p 0…1; w = waiting, no measure) */
function upMsg(s,p,w){if(!tools.classList.contains('open'))showHint(s,4000);tools.classList.add('upl');tools.classList.remove('upe');tools.classList.toggle('upw',!!w);tUM.textContent=s;tools.style.setProperty('--up',String(Math.max(0,Math.min(1,p||0))))}
function upClear(){clearTimeout(up.t);tools.classList.remove('upl','upe','upw');tUM.textContent='';tools.style.removeProperty('--up')}
function upErr(s){up.busy=false;if(!tools.classList.contains('open')){upClear();showHint(s,9000);return}tools.classList.add('upl','upe');tools.classList.remove('upw');tUM.textContent=s;clearTimeout(up.t);up.t=setTimeout(upClear,14000)}
function upHa(ha){return ha>=1000?fmt(Math.round(ha/100))+'\u202fkm\u00b2':ha>=10?Math.round(ha)+'\u202fha':(Math.round(ha*100)/100)+'\u202fha'}
/* one file → one sealed upload (its own codes); resolves with the server's answer. i of n only words the progress line */
function upOne(f,i,n){var name=String(f.name||'pasted').slice(0,120),short=name.length>28?name.slice(0,18)+'\u2026'+name.slice(-8):name,MAX=8*1048576,pre=n>1?(i+1)+'\u202f/\u202f'+n+' \u00b7 ':'',p0=i/n,pw=1/n;
 if(f.size>64*1048576)return Promise.reject(new Error(short+' is too large \u2014 8\u202fMB is the limit'));if(!f.size)return Promise.reject(new Error(short+' is empty'));
 upMsg(pre+'reading '+short+' \u2026',p0,true);
 var raw=/\.(zip|kmz|shp|gz|gpkg|sqlite|png|jpe?g|pdf|tiff?)$/i.test(name),zip=!raw&&typeof CompressionStream==='function'&&f.stream&&f.size>2048;
 return(zip?new Response(f.stream().pipeThrough(new CompressionStream('gzip'))).blob().catch(function(){zip=false;return f}):Promise.resolve(f)).then(function(b){
  if(b.size>MAX)throw new Error(short+' is too large \u2014 8\u202fMB is the limit'+(raw?'':' (after compression)'));
  return new Promise(function(res,rej){var x=new XMLHttpRequest();x.open('POST','/api/v1/ne/glyph/upload?name='+encodeURIComponent(name+(zip?'.gz':'')));x.timeout=90000;x.withCredentials=false;
   x.upload.onprogress=function(e){if(e.lengthComputable)upMsg(pre+'uploading '+short+' \u00b7 '+Math.round(e.loaded/e.total*100)+'\u202f%',p0+pw*e.loaded/e.total*.85)};
   x.upload.onload=function(){upMsg(pre+'reading the outline \u2026',p0+pw*.9,true)};
   x.onload=function(){var d=null;try{d=JSON.parse(x.responseText)}catch(e){}if(x.status===201&&d&&d.c&&d.h)res(d);else rej(new Error(d&&d.error?d.error:x.status===413?short+' is too large \u2014 8\u202fMB is the limit':x.status===429?'too many uploads in a row \u2014 try again in a minute':'the upload failed ('+x.status+')'))};
   x.onerror=function(){rej(new Error('no connection \u2014 nothing was uploaded'))};x.ontimeout=function(){rej(new Error('this took too long \u2014 nothing was uploaded'))};x.send(b)})})}
/* upPlan (pure): where the new outlines go. had = the selection's members when the box was the add box (else null), op = its joiner, ed = the member being edited, hs = the new handles.
   Every file is its own member (its own tag, its own codes); several files combine (∪); in the add box they join what is selected by the joiner; over an edited member the first takes its place */
function upPlan(had,op,ed,hs,max){var nw=hs.map(function(h){return{t:'adm',c:h,op:'u'}}),o=[];if(!had||!had.length)o=nw;else if(ed&&had.length>1){had.forEach(function(m){if(m.t===ed.t&&m.c===ed.c){nw.forEach(function(x,k){o.push({t:'adm',c:x.c,op:k?'u':m.op})})}else o.push(m)})}else{o=had.slice();nw.forEach(function(x,k){o.push({t:'adm',c:x.c,op:k?'u':(op||'u')})})}return o.slice(0,max)}
var UP_N=10;/* files per go: the server's burst per client address */
function upGo(fl){if(!fl||up.busy)return;var fs=(typeof Blob==='function'&&fl instanceof Blob?[fl]:[].slice.call(fl)).filter(Boolean),over=fs.length>UP_N;if(!fs.length)return;fs=fs.slice(0,UP_N);
 var had=addM&&selParts().length?selParts():null,op=addOp,ed=edM,got=[],errs=[];
 if(!tools.classList.contains('open'))openSearch(true);upClear();up.busy=true;
 var fin=function(){up.busy=false;if(!got.length)return upErr(errs[0]||'the upload failed');var m=upAll();got.forEach(function(d){m[d.h]={c:d.c,r:d.r,n:d.n,t:Date.now()};delete admOut[d.h]});upSave();
  upMsg(got.length===1?got[0].n+' \u00b7 '+upHa(got[0].ha):got.length+' outlines \u00b7 combined',1);
  up.t=setTimeout(function(){upClear();collapse();var l=upPlan(had,op,ed,got.map(function(d){return d.h}),SETMAX);if(l.length===1)selectAdm(l[0].c,true);else selGo(l,true);
   if(errs.length)showHint(errs.length+' of '+fs.length+' not added \u2014 '+errs[0],9000);else if(over)showHint('the first '+UP_N+' files were added \u2014 the rest in a minute',6000)},420)},
 next=function(i){if(i>=fs.length)return fin();upOne(fs[i],i,fs.length).then(function(d){got.push(d)},function(e){errs.push(String(e&&e.message||'the upload failed'))}).then(function(){next(i+1)})};next(0)}
if(tU){tU.addEventListener('mousedown',function(e){e.preventDefault()});tU.addEventListener('click',function(e){e.stopPropagation();e.preventDefault();if(up.busy)return;tUF.value='';tUF.click()});
 tUF.addEventListener('click',function(e){e.stopPropagation()});tUF.addEventListener('change',function(){if(tUF.files&&tUF.files.length)upGo(tUF.files)});
 tUM.addEventListener('click',function(e){e.stopPropagation();if(tools.classList.contains('upe')){upClear();tIn.focus()}});
 tIn.addEventListener('input',function(){if(tools.classList.contains('upe'))upClear()});
 /* a file — or the text of one — pasted into the box */
 tIn.addEventListener('paste',function(e){var cd=e.clipboardData;if(!cd)return;if(cd.files&&cd.files.length){e.preventDefault();return upGo(cd.files)}var s=cd.getData('text')||'';if(s.length>60&&/^\s*(\{[\s\S]*"(type|coordinates)"|<\?xml|<kml|<gpx|(SRID=\d+;\s*)?(MULTI)?(POLYGON|LINESTRING)\s*(Z|M|ZM)?\s*\()/i.test(s.slice(0,400))&&typeof File==='function'){e.preventDefault();upGo(new File([s],'pasted'))}});
 /* a file dropped anywhere on the page */
 var upDn=0,upFiles=function(e){var t=e.dataTransfer&&e.dataTransfer.types;if(!t)return false;for(var i=0;i<t.length;i++)if(t[i]==='Files')return true;return false},upDrop=function(on){tools.classList.toggle('drop',on);if(on)showHint('drop to add your outline(s) \u00b7 GeoJSON, KML, GPX, zipped Shapefile',60000);else if(hint.textContent.indexOf('drop to add')===0)hint.classList.remove('on')};
 window.addEventListener('dragenter',function(e){if(!upFiles(e))return;e.preventDefault();if(++upDn===1)upDrop(true)});
 window.addEventListener('dragover',function(e){if(!upFiles(e))return;e.preventDefault();e.dataTransfer.dropEffect='copy'});
 window.addEventListener('dragleave',function(e){if(!upFiles(e))return;if(--upDn<=0){upDn=0;upDrop(false)}});
 window.addEventListener('drop',function(e){if(!upFiles(e))return;e.preventDefault();upDn=0;upDrop(false);var f=e.dataTransfer.files;if(f&&f.length)upGo(f)})}
/* ── positions in the find box (coord_parse.go) ── */
var crd={q:'',it:[],note:'',t:0,ab:null,cache:{},n:0};
function crdIt(r){return{t:'crd',lon:r.lon,lat:r.lat,n:r.text,sub:r.system+(r.acc_m>=20?' \u00b7 \u00b1'+fmt(Math.round(r.acc_m/2))+'\u202fm':'')}}
/* plain decimal degrees, either order, point or comma decimals: read here, no request */
function crdLocal(q){var m=/^\s*\(?\s*(-?\d{1,2}\.\d+)\s*°?\s*[,;\s\/]\s*(-?\d{1,2}\.\d+)\s*°?\s*\)?\s*$/.exec(q)||/^\s*\(?\s*(-?\d{1,2},\d+)\s*°?\s*(?:[;\s\/]|,\s)\s*(-?\d{1,2},\d+)\s*°?\s*\)?\s*$/.exec(q);if(!m)return null;var a=+m[1].replace(',','.'),b=+m[2].replace(',','.'),ok=function(lo,la){return lo>=9.45&&lo<=17.2&&la>=46.3&&la<=49.05};if(ok(b,a))return{lon:b,lat:a};if(ok(a,b))return{lon:a,lat:b};return null}
/* could this text be a position? (letters only as far as coordinate notations use them) */
function crdMaybe(q){if(q.length<4||q.length>1500)return false;if(/:\/\/|^geo:|^\/\/\/|goo\.gl|[23456789CFGHJMPQRVWX]{2,8}\+[23456789CFGHJMPQRVWX]{2}/i.test(q))return true;if(/^\s*(?:qth|loc(?:ator)?)?[:\s]*[a-r]{2}\d{2}(?:[a-x]{2}(?:\d{2})?)?\s*$/i.test(q)&&/\d{2}[a-x]{2}/i.test(q))return true;var d=(q.match(/\d/g)||[]).length;if(d<3)return false;
 var rest=q.toLowerCase().replace(/latitude|longitude|breitengrad|l[\u00e4a]e?ngengrad|n[\u00f6o]rdliche|[\u00f6o]stliche|breite|l[\u00e4a]e?nge|north|nord|south|s[\u00fcu]d|east|ost|west|lat|long|lng|lon|grad|deg|min|sek|sec|utmref|utm|mgrs|epsg|esri|bmn|mgi|bev|gk|meridian|mitte|central|zentral|lambert|rechtswert|hochwert|easting|northing|rw|hw/g,'').replace(/[^a-z\u00df-\u00ff]/g,'');return rest.length<=4&&d>=(rest.length?4:3)}
function crdKey(q){return q.trim().replace(/\s+/g,' ')}
function crdItems(q){var k=crdKey(q),l=crdLocal(q);if(l)return[crdIt({lon:l.lon,lat:l.lat,text:coordS(l.lon,l.lat),system:'WGS 84 \u00b7 decimal degrees'})];var c=crd.cache[k];return c?c.it:[]}
function crdNote(q){var c=crd.cache[crdKey(q)];return c&&c.note&&!c.it.length?esc(c.note):''}
function crdAsk(q){var k=crdKey(q);clearTimeout(crd.t);if(crd.ab){crd.ab.abort();crd.ab=null}if(!k||crd.cache[k]||crdLocal(q)||!crdMaybe(k))return;
 crd.t=setTimeout(function(){var ab=crd.ab=new AbortController(),v=viewLL();fetch('/api/v1/coord?q='+encodeURIComponent(k)+'&near='+v.c[0].toFixed(3)+','+v.c[1].toFixed(3),{credentials:'omit',signal:ab.signal}).then(jsonOf).then(function(d){if(crd.n++>200){crd.cache={};crd.n=0}crd.cache[k]={it:(d.results||[]).filter(function(r){return!r.outside}).map(crdIt),note:d.note||''};if(crd.ab===ab)crd.ab=null;if(crdKey(tIn.value)===k&&tools.classList.contains('open'))renderSearch()}).catch(function(){})},/:\/\//.test(k)?60:180)}
`
