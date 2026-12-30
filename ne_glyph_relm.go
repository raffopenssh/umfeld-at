// ne_glyph_relm.go — the relief close in: the observed-layer peer's hillshade
// from the 1 m terrain model.
//
//	GET {OBS_API}/tiles/hillshade-1m.json            TileJSON; status.ready && status.complete = usable
//	GET {OBS_API}/tiles/hillshade-1m/{z}/{x}/{y}.avif  512 px, z 12–16, 204 = no tile there, 7 days in the browser
//
// Light from four sides, flat ground 180, made to be MULTIPLIED: it is a second
// sheet beside the 25 m one (ne_glyph.go §relief), never both at once. The
// page asks for the JSON while the relief is on and the view is deep enough,
// at most once an hour, and changes over by itself — in both directions. The
// 25 m sheet stays for z < 12, for a browser without AVIF, for the offline
// pack and as long as the JSON does not say both words. The browser fetches
// the squares it shows from the peer, nothing else does: no relay, no copy in
// a pack, no look-ahead.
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
var RELM=SRTM.replace(/\/api\/v1$/,'')+'/tiles/hillshade-1m',RM_Z0=12,RM_Z1=16,RM_N=28/* squares of 512 px a view may take; a screen that needs more keeps the 25 m sheet */,RM_SWAP=4000,
 rm={live:false,av:null,bad:0,vt:0,vp:null,attr:'',g:null,src:'',sT:0};
/* can this browser read AVIF: one 8 px picture, decoded once */
var RM_AV='AAAAHGZ0eXBhdmlmAAAAAGF2aWZtaWYxbWlhZgAAAOltZXRhAAAAAAAAACFoZGxyAAAAAAAAAABwaWN0AAAAAAAAAAAAAAAAAAAAAA5waXRtAAAAAAABAAAAHmlsb2MAAAAARAAAAQABAAAAAQAAAQ0AAAAdAAAAKGlpbmYAAAAAAAEAAAAaaW5mZQIAAAAAAQAAYXYwMUNvbG9yAAAAAGhpcHJwAAAASWlwY28AAAAUaXNwZQAAAAAAAAAIAAAACAAAAA5waXhpAAAAAAEIAAAADGF2MUOBABwAAAAAE2NvbHJuY2x4AAEADQAGgAAAABdpcG1hAAAAAAAAAAEAAQQBAoMEAAAAJW1kYXQSAAoIGAi/aYCGg1AyDxeGIYSSZQAASFQ25qwpEA==';
function rmAv(){if(rm.avp)return rm.avp;return rm.avp=new Promise(function(res){if(!window.createImageBitmap)return res(false);var s=atob(RM_AV),u=new Uint8Array(s.length);for(var i=0;i<s.length;i++)u[i]=s.charCodeAt(i);createImageBitmap(new Blob([u],{type:'image/avif'})).then(function(b){res(b.width===8);if(b.close)b.close()},function(){res(false)})}).then(function(v){return rm.av=v})}
function rmDown(){return typeof ofl!=='undefined'&&!!ofl&&ofl.on&&typeof ofDown==='function'&&ofDown(REL)}
/* the live check: both words true, else the 25 m sheet. A server without the layer answers 404 and is asked again in an hour */
function rmProbe(){var now=Date.now();if(rm.vp||rm.av===false||rm.vt&&now-rm.vt<REL_VMS||rmDown())return;rm.vt=now;var ac=window.AbortController?new AbortController():null,T=ac&&setTimeout(function(){ac.abort()},4000);
 rm.vp=rmAv().then(function(ok){return ok?fetch(RELM+'.json',{credentials:'omit',signal:ac?ac.signal:undefined}).then(function(r){return r.ok?r.json():r.status>=500?undefined:null}):null}).catch(function(){return undefined}).then(function(j){clearTimeout(T);rm.vp=null;if(j===undefined){/* no answer is no news: what stood stands, asked again in a minute */rm.vt=now-REL_VMS+60000;relPump();return}
  var s=j&&j.status,on=!!(s&&s.ready===true&&s.complete===true),was=rm.live,ch=false;rm.live=on;if(on&&typeof j.attribution==='string'&&j.attribution.length<=300&&j.attribution!==rm.attr){rm.attr=j.attribution;ch=true}
  if(on!==was){dbgLog('relief 1 m '+(on?'on':'off'));if(rl.on)relView()}else relPump();if(ch&&rl.on)hiLegend()})}
/* the 512 px zoom for this view (one less than the 256 px zoom, relZ), 0 = the 25 m sheet */
function rmZ(){if(!hi.on||!rm.live||!rm.av||rm.bad>1||rmDown())return 0;var z=relZ()-1;if(z<RM_Z0)return 0;z=mtFit(Math.min(RM_Z1,z),RM_Z0,RM_N);return mtCount(z)>RM_N?0:z}
function rmWant(z){return mtWant(z,RM_N).map(function(t){t.m=1;t.k='m'+t.k;return t})}
function rmG(){if(!rm.g){rm.g=gfEl('ov ov-rel ov-rm');rl.g.after(rm.g)}return rm.g}
/* multiply darkens and never lightens, so it may weigh more than the overlay sheet: full near, two thirds at the deepest zoom */
function rmW(){var w=typeof hmOn==='function'&&hmOn()&&hi.tree?.3:.62;if(svg.classList.contains('rel-up')&&thDk())w=.27;else if(ot.on)w*=.7;var zz=W/vb.w;return zz<HI_LOD1?w:w*(1-.34*Math.min(1,(zz-HI_LOD1)/(900-HI_LOD1)))}
/* a square that is gone (404) means the layer may be: ask again, at most once a minute */
function rmGone(){if(Date.now()-rm.vt>60000)rm.vt=0;rmProbe()}
/* two pictures that do not decode: this browser reads AVIF badly, the 25 m sheet serves it */
function rmBad(){if(++rm.bad===2){dbgLog('relief 1 m: pictures do not decode, back to 25 m');if(rl.on)relView()}}
/* squares of the sheet that is no longer asked for leave the queue */
function rmTrim(m){rl.q=rl.q.filter(function(e){if(!!e.t.m===m)return true;mtForget(rl,e);e.dead=true;return false})}
/* one sheet at a time: the one on screen stays until the other has all its squares (or 4 s have passed) */
function rmSettle(all){var c=String(rl.cur),want=c.charAt(0)==='m'?'m':'',z,has=false;
 if(rm.src!==want){for(z in rl.z)if((z.charAt(0)==='m'?'m':'')===rm.src&&rl.z[z].firstChild)has=true;
  if(all||!has||rm.sT&&Date.now()-rm.sT>=RM_SWAP){rm.src=want;rm.sT=0;hiLegend()}else if(!rm.sT){rm.sT=Date.now();setTimeout(function(){if(rl.on)relSettle()},RM_SWAP+20)}}else rm.sT=0;
 for(z in rl.z){var mine=(z.charAt(0)==='m'?'m':'')===rm.src,st=rl.z[z].style;st.visibility=mine?'':'hidden';st.display=z===c||(!all&&mine)?'':'none'}}
function relName(m){return m?'1\u202fm terrain model':'25\u202fm terrain model'}
function relLgd(){var m=rm.src==='m'&&hi.on;return'<div class="nt mut rl" title="'+esc('{OBS_NAME} \u00b7 '+(m?rm.attr:rl.attr))+'">relief <i>hillshade, '+relName(m)+(m&&rm.attr?' \u00b7 <span class="at">'+esc(rm.attr)+'</span>':'')+'</i></div>'}
`
