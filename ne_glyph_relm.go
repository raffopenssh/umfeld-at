// ne_glyph_relm.go — the relief close in: the observed-layer peer's hillshade
// from the 1 m terrain model.
//
//	GET {OBS_API}/tiles/hillshade-1m.json            TileJSON; status.ready && status.complete = usable
//	  tiles[0]       512 px AVIF, z 12–16, ?v=<status.version>, 204 = no tile there, 7 days in the browser
//	  tiles_webp[0]  the same squares as WebP, for a browser without AVIF
//	  qgis_uri       the same squares as a QGIS XYZ source (ne_mvt_relm.go)
//
// Light from four sides, flat ground 180, made to be MULTIPLIED: it is a second
// sheet beside the 25 m one (ne_glyph.go §relief), never both at once. The
// page asks for the JSON while the relief is on and the view is deep enough,
// at most once an hour, and changes over by itself — in both directions. The
// 25 m sheet stays for z < 12 and as long as the JSON does not say both words.
// The browser fetches the squares it shows from the peer: no relay, no
// look-ahead. An offline area takes them along (ne_glyph_offline.go, ofSheets).
package main

const neGlyphRelMCSS = `
svg.glyph .hi .ov-rel.ov-rm,svg.glyph.rel-up .hi .ov-rel.ov-rm,svg.glyph .fgd .ov-rel.ov-rm{mix-blend-mode:multiply}
/* a black page cannot be shaded darker: over a veil in the dark theme the sheet is turned round, steep ground lights up */
@media(prefers-color-scheme:dark){svg.glyph.rel-up .hi .ov-rel.ov-rm{filter:invert(1);mix-blend-mode:screen}}
.glyph-main .rl .at,.glyph-side .rl .at{overflow-wrap:anywhere}
`

// neGlyphRelMJS — runs inside the glyph IIFE; the squares go through the relief's own queue (rl), keys and zoom groups with an m in front.
const neGlyphRelMJS = `
/* ── relief, 1 m (ne_glyph_relm.go) ── */
var RELM=SRTM.replace(/\/api\/v1$/,'')+'/tiles/hillshade-1m',RM_Z0=12,RM_Z1=16,RM_N=40/* squares of 512 px a view may take (a tall phone at two picture pixels to a CSS pixel needs up to 35); a screen that needs more takes the next coarser level */,RM_SWAP=4000,RM_HOLD=4000/* the 25 m squares wait this long for the answer */,RM_LATE=12000/* and the answer may take this long: on a phone's signal it does */,RM_RE=[5000,15000,60000],
 rmS={vn:0,live:false,av:null,u:'',uw:'',bad:0,vt:0,vp:null,attr:'',g:null,src:'',sT:0};
/* can this browser read AVIF: one 8 px picture, decoded once */
var RM_AV='AAAAHGZ0eXBhdmlmAAAAAGF2aWZtaWYxbWlhZgAAAOltZXRhAAAAAAAAACFoZGxyAAAAAAAAAABwaWN0AAAAAAAAAAAAAAAAAAAAAA5waXRtAAAAAAABAAAAHmlsb2MAAAAARAAAAQABAAAAAQAAAQ0AAAAdAAAAKGlpbmYAAAAAAAEAAAAaaW5mZQIAAAAAAQAAYXYwMUNvbG9yAAAAAGhpcHJwAAAASWlwY28AAAAUaXNwZQAAAAAAAAAIAAAACAAAAA5waXhpAAAAAAEIAAAADGF2MUOBABwAAAAAE2NvbHJuY2x4AAEADQAGgAAAABdpcG1hAAAAAAAAAAEAAQQBAoMEAAAAJW1kYXQSAAoIGAi/aYCGg1AyDxeGIYSSZQAASFQ25qwpEA==';
function rmAv(){if(rmS.avp)return rmS.avp;return rmS.avp=new Promise(function(res){if(!window.createImageBitmap)return res(false);var s=atob(RM_AV),u=new Uint8Array(s.length);for(var i=0;i<s.length;i++)u[i]=s.charCodeAt(i);createImageBitmap(new Blob([u],{type:'image/avif'})).then(function(b){res(b.width===8);if(b.close)b.close()},function(){res(false)})}).then(function(v){return rmS.av=v})}
function rmDown(){return typeof ofl!=='undefined'&&!!ofl&&ofl.on&&typeof ofDown==='function'&&ofDown(REL)}
/* the live check: both words true, else the 25 m sheet. A server without the layer answers 404 and is asked again in an hour */
function rmProbe(){var now=Date.now();if(rmS.vp||rmS.vt&&now-rmS.vt<REL_VMS||rmDown())return;rmS.vt=now;var ac=window.AbortController?new AbortController():null,T=ac&&setTimeout(function(){ac.abort()},RM_LATE);setTimeout(relPump,RM_HOLD+20);
 rmS.vp=rmAv().then(function(){return fetch(RELM+'.json',{credentials:'omit',signal:ac?ac.signal:undefined}).then(function(r){return r.ok?r.json():r.status>=500?undefined:null})}).catch(function(){return undefined}).then(function(j){clearTimeout(T);rmS.vp=null;if(j===undefined){/* no answer is no news: what stood stands, and it is asked again by itself, after 5 s, 15 s, then every minute */rmLater(rmS,function(){if(rl.on&&hi.on)rmProbe()});relPump();return}rmS.vn=0;
  var s=j&&j.status,ua=rmTpl(j&&j.tiles),uw=rmTpl(j&&j.tiles_webp),on=!!(s&&s.ready===true&&s.complete===true&&(ua||uw)),was=rmS.live,ch=false,nu;rmS.live=on;if(on){nu=rmS.u!==ua||rmS.uw!==uw;rmS.u=ua;rmS.uw=uw;if(nu&&was){/* rebuilt: the address carries the version, so every square is asked anew */dbgLog('relief 1 m: new version');rmS.bad=0;relClear();if(rl.on)relView()}}if(on&&typeof j.attribution==='string'&&j.attribution.length<=300&&j.attribution!==rmS.attr){rmS.attr=j.attribution;ch=true}
  if(on!==was){dbgLog('relief 1 m '+(on?'on':'off'));if(rl.on)relView()}else relPump();if(ch&&rl.on)hiLegend()})}
function rmLater(s,f){var d=RM_RE[Math.min(s.vn||0,RM_RE.length-1)];s.vn=(s.vn||0)+1;s.vt=Date.now()-REL_VMS+d;clearTimeout(s.vT);s.vT=setTimeout(function(){if(!document.hidden)f()/* else mtWake */},d+30)}
/* an address template from the JSON, taken as it stands */
function rmTpl(a){var u=a&&a[0];return typeof u==='string'&&u.length<500&&/^https?:\/\//.test(u)&&/\{z\}/.test(u)&&/\{x\}/.test(u)&&/\{y\}/.test(u)?u:''}
/* AVIF where the browser reads it, else WebP, else '' = the 25 m sheet. rmS.bad: two pictures that did not decode take the step down */
function rmU(){var l=[];if(rmS.av&&rmS.u)l.push(rmS.u);if(rmS.uw)l.push(rmS.uw);return l[rmS.bad>>1]||''}
function rmUrl(t){return rmU().replace('{z}',t.z).replace('{x}',t.x).replace('{y}',t.y)}
/* the 512 px zoom for this view (one less than the 256 px zoom, relZ), 0 = the 25 m sheet */
function rmZ(){if(!hi.on||!rmS.live||!rmU())return 0;var z=Math.max(relZ(),relZd(2))-1;if(z<RM_Z0)return 0;if(rmDown())return ofLv(rmU(),z,RM_Z0,RM_Z1,RM_N);z=mtFit(Math.min(RM_Z1,z),RM_Z0,RM_N);return mtCount(z)>RM_N?0:z}
function rmWant(z){return mtWant(z,RM_N).map(function(t){t.m=1;t.k='m'+t.k;return t})}
function rmG(){if(!rmS.g){rmS.g=gfEl('ov ov-rel ov-rm');rmS.g.style.opacity=rmW().toFixed(2);rl.g.after(rmS.g)}return rmS.g}
/* multiply darkens and never lightens, so it may weigh more than the overlay sheet: full near, two thirds at the deepest zoom */
function rmW(){return typeof rx==='object'&&rx?rxW(rmW0(),1):rmW0()}
function rmW0(){var w=typeof hmOn==='function'&&hmOn()&&hi.tree?.28:.48/* at .62 a steep north slope lost its class colours */;if(svg.classList.contains('rel-up')&&thDk())w=.27;else if(ot.on)w*=.7;var zz=W/vb.w;return zz<HI_LOD1?w:w*(1-.34*Math.min(1,(zz-HI_LOD1)/(900-HI_LOD1)))}
/* a square that is gone (404) means the layer may be: ask again, at most once a minute */
function rmGone(){if(Date.now()-rmS.vt>60000)rmS.vt=0;rmProbe()}
/* two pictures in a row that do not decode: this browser reads AVIF badly — WebP then, and the 25 m sheet if that fails too. A phone short of memory says the same and means it for a moment: one that decodes takes the count back, and after a minute (then two, four …) the best set gets another try */
function rmGood(){if(rmS.bad%2)rmS.bad--}
function rmBad(){if(++rmS.bad%2===0){rmS.bn=Math.min(5,(rmS.bn||0)+1);clearTimeout(rmS.bT);rmS.bT=setTimeout(function(){rmS.bad=0;if(rl.on)relView()},60000*Math.pow(2,rmS.bn-1));dbgLog('relief 1 m: pictures do not decode, next: '+(rmU()?'webp':'25 m'));relClear();if(rl.on)relView()}}
/* squares of the sheet that is no longer asked for leave the queue */
function rmTrim(m){rl.q=rl.q.filter(function(e){if(!!e.t.m===m)return true;mtForget(rl,e);e.dead=true;return false})}
/* one sheet at a time: the one on screen stays until the other has all its squares (or 4 s have passed) */
function rmSettle(all){var c=String(rl.cur),want=c.charAt(0)==='m'?'m':'',z,has=false;
 if(rmS.src!==want){for(z in rl.z)if((z.charAt(0)==='m'?'m':'')===rmS.src&&rl.z[z].firstChild)has=true;
  if(all||!has||rmS.sT&&Date.now()-rmS.sT>=RM_SWAP){rmS.src=want;rmS.sT=0;hiLegend()}else if(!rmS.sT){rmS.sT=Date.now();setTimeout(function(){if(rl.on)relSettle()},RM_SWAP+20)}}else rmS.sT=0;
 for(z in rl.z){var mine=(z.charAt(0)==='m'?'m':'')===rmS.src,st=rl.z[z].style;st.visibility=mine?'':'hidden';st.display=z===c||(!all&&mine)?'':'none'}}
function relName(m){return m?'1\u202fm terrain model':'25\u202fm terrain model'}
function relLgd(){var m=rmS.src==='m'&&hi.on,ts=rx.src&&rxCol()&&rx.ss;if(ts&&ts.at)return'<div class="nt mut rl" title="'+esc('{OBS_NAME} \u00b7 '+ts.at)+'">'+rxLgd(relName(1))+' \u00b7 <span class="at">'+esc(ts.at)+'</span></i></div>';return'<div class="nt mut rl" title="'+esc('{OBS_NAME} \u00b7 '+(m?rmS.attr:rl.attr))+'">'+rxLgd(relName(m))+(m&&rmS.attr?' \u00b7 <span class="at">'+esc(rmS.attr)+'</span>':'')+'</i></div>'}
`
