// ne_glyph_sight.go — TREE IN SIGHT: which ring on the map is the tree in front of me?
//
// Only while the position is pinned (locate stage 2), the crowns are drawn in height colours
// (;trees=h) and the view is close (≥ SG_Z ×). The second tap on the locate button sets all of
// that up by itself (lcPin: deepest zoom, compass, trees in height colours; lcOff puts the trees
// back as they were). Then:
//
//	ring    one thin accent ring around the crown the phone points at (HTML in the position
//	        overlay .glyph-lc — never in the SVG, a transform per update, nothing repaints)
//	label   "beech 19 m tall · 8 m away · 1 o'clock ›" (every figure says what it is) behind a small dial (the height dot as a clock face,
//	        its hand on the tree; 12 = where the phone points) — height, species (where known) and distance are
//	        what a reader can check against the real tree; a tap opens that tree's card. It lives in the card's own trees line
//	        ("in view · trees" reads "in sight" meanwhile) and that line stays when the card is
//	        folded; only with the card closed it is a glass chip top-left of the map
//	rival   when the fix is too vague to tell two trees apart the runner-up gets a dashed ring
//	        and the label says which one is meant ("the taller", "the left one")
//	here    within 3 m the ring fills — no sound, no vibration
//	guide   a tap on any OTHER ring chooses that tree (sg.G): it keeps a double ring, a dotted way runs
//	        from the dot to it, and the same line leads there with the same dial and clock words,
//	        distance first ("110 m away · 2 o'clock · beech 30 m tall ×"); "here" on arrival, off by ×
//	        or by walking on 20 m. The tree in sight / the guided tree still open their card on a tap.
//	        Share token ;to=lon,lat (only with ;sight)
//	tallest nothing in sight for 1.5 s → the line offers "tallest near · 30 m tall · 130 m SE ›"
//	        (the tallest crown within SG_FAR 250 m in the apex tiles in memory; a tap = guide);
//	        the trees icon of the height scale does the same on demand, again = 2nd, 3rd, off
//
// Movement analysis (sgMotion, sgHeading — pure, TestGlyphSight):
//   - course over ground from the last 5 s of fixes when the receiver sends none (most browsers
//     send null); a step must beat the reported accuracy to count — standing still is not a course
//   - the pointing direction is the compass; while WALKING and the course agrees within 40° the
//     two are blended (the course has no magnetic bias, the compass no lag); when they disagree
//     the reader is looking sideways and the compass alone counts. No compass → the course
//   - the cone widens with what the fix cannot know: a tree d metres away can sit atan(acc/d)
//     off the true bearing, so near trees are accepted off-axis and far ones are not
//   - cost = metres along + 2.2 × metres across the line of sight, a small bonus for height (the
//     tall tree is the one a reader means); the target only changes for a clearly better one
//     (× 0.72) and not within 350 ms — a label that flickers is worse than none
//   - walking: the view leads (the dot sits 20 % behind the middle on the course, lcLead), and
//     the apex tile 120 m ahead is fetched before the reader gets there (sgAhead)
//
// Weak signal: everything here reads the apices already in memory — no request, works offline on
// what is loaded. Where the tile under the reader never arrived and the network is shut the label
// says so instead of pretending there is no tree. Tree reports from the card go through the outbox.
//
// Cost: one scan of the apex tiles within 30 m per ≥ 100 ms and only when the position (0.3 m),
// the heading (2°) or the data changed; two transform writes and one text write per change.
// docs/ne-glyph.md §Tree in sight.
package main

// neGlyphSightCSS — the rings (in .glyph-lc) and the label (in .glyph-main).
const neGlyphSightCSS = `
.glyph-lc .sgr{position:absolute;left:0;top:0;width:0;height:0;opacity:0;transition:opacity .18s;will-change:transform}.glyph-lc .sgr.on{opacity:1}
.glyph-lc .sgr b{position:absolute;display:block;box-sizing:border-box;border-radius:50%;border:1.5px solid var(--acc);box-shadow:0 0 0 1px var(--bg,#fff),inset 0 0 0 1px var(--bg,#fff)}
.glyph-lc .sgr b::after{content:'';position:absolute;left:0;top:0;right:0;bottom:0;border-radius:50%;background:var(--acc);opacity:0;transition:opacity .25s}
.glyph-lc .sgr.in b{animation:sgin .22s cubic-bezier(.2,.8,.2,1)}@keyframes sgin{from{transform:scale(1.35);opacity:0}}
.glyph-lc .sgr.at b{border-width:2.5px}.glyph-lc .sgr.at b::after{opacity:.16}
.glyph-lc .sgr.s2 b{border-style:dashed;border-width:1px;opacity:.7;box-shadow:none}
.glyph-sg{position:absolute;left:8px;top:8px;z-index:3;box-sizing:border-box;display:flex;align-items:center;gap:.5em;max-width:calc(100% - 16px);min-height:28px;margin:0;padding:.15em .7em .15em .55em;font:inherit;font-size:var(--fz3);line-height:1.4;color:var(--mut);border:1px solid rgba(255,255,255,.65);border-radius:3px;background:rgba(255,255,255,.58);box-shadow:0 1px 6px rgba(0,0,0,.06);-webkit-backdrop-filter:blur(8px) saturate(1.2);backdrop-filter:blur(8px) saturate(1.2);opacity:0;visibility:hidden;pointer-events:none;transform:translateY(-3px);transition:opacity .2s,transform .2s,visibility 0s .2s;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;cursor:pointer;font-variant-numeric:tabular-nums;-webkit-tap-highlight-color:transparent;touch-action:manipulation}
@media(prefers-color-scheme:dark){.glyph-sg{border-color:rgba(255,255,255,.12);background:rgba(40,40,40,.55);box-shadow:0 1px 6px rgba(0,0,0,.3)}}
@supports(left:env(safe-area-inset-left)){.glyph-sg{left:calc(8px + env(safe-area-inset-left,0px));top:calc(8px + env(safe-area-inset-top,0px))}}
.glyph-sg.on{opacity:1;visibility:visible;pointer-events:auto;transform:none;transition:opacity .2s,transform .2s}
.glyph-sg .k{flex:none;width:.72em;height:.72em;border-radius:50%;border:2px solid currentColor;box-sizing:border-box}.glyph-sg b{color:var(--fg);font-weight:600}
.glyph-sg.w{cursor:default}
/* the dial: the height-coloured dot grown into a clock face — a notch at 12 (= where the phone points), the hand on the tree */
.glyph-sg .kd,.glyph-tip .tsh .sgo .kd{flex:none;display:inline-block;width:1.15em;height:1.15em;margin:-.2em .4em -.2em 0;vertical-align:-.22em;overflow:visible;fill:none;stroke:currentColor;stroke-width:1.6;stroke-linecap:round}.glyph-sg .kd{margin-right:0}.kd .n{stroke:var(--mut);stroke-width:1.2}.kd .h{stroke:var(--fg);stroke-width:1.8}.kd .c{fill:var(--fg);stroke:none}
.glyph-view .gv-loc.ask{color:var(--acc);animation:gvpulse 1.4s ease-in-out infinite}@media(prefers-reduced-motion:reduce){.glyph-view .gv-loc.ask{animation:none}}
.glyph-tip .tsh .l1,.glyph-tip .tsh .sgo,.glyph-tip .tsh.sg .l0,.glyph-tip .tsh.sg .t0{display:none}.glyph-tip .tsh.sg .l1{display:inline}.glyph-tip .tsh.sg{cursor:pointer}.glyph-tip .tsh.sg .l1{flex:none}.glyph-tip .tsh.sg .sgo{display:block;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-variant-numeric:tabular-nums}.glyph-tip .tsh.sg.w{cursor:default}
.glyph-tip .tsh .sgo .go,.glyph-sg .go{margin-left:.55em;color:var(--mut);opacity:.8}
.glyph-tip .tsh .sgo .k{display:inline-block;width:.72em;height:.72em;margin-right:.45em;vertical-align:-.04em;border-radius:50%;border:2px solid currentColor;box-sizing:border-box}.glyph-tip .tsh .sgo b{color:var(--fg);font-weight:600}
/* the finder (svg.sgf, sgStage): the photo is the ground the reader compares with — the heights veil and the land-use fills step almost out of it; the rings carry the data */
svg.glyph.sgf.v-ortho .hi .thg{opacity:.1}svg.glyph.sgf.v-ortho .hi .b,svg.glyph.sgf.v-ortho .hi .ov-obs{--otf:.16}
/* a folded card keeps the sight line: the one thing read while walking */
figure.glyph .glyph-tip.min.sgv>div>.lg12{display:block!important;margin-top:.35em;padding-top:0;border-top:0}figure.glyph .glyph-tip.min.sgv>div>.lg12>*:not(.tsh){display:none!important}figure.glyph .glyph-tip.min.sgv>div>.lg12>.tsh{display:flex!important;margin-top:0;padding-right:0}figure.glyph .glyph-tip.min.sgv .tsh.sg .l1{display:none}/* folded, the line has the row to itself: height, distance and hour fit a 360 px phone */.glyph-sg:active{transform:scale(.98)}
/* the guide (sg.G): the chosen tree keeps its ring (a second hairline ring = chosen, not merely in sight), a hairline runs from the dot to it, the line keeps the sight mode's dial and clock words, distance and hour first; × ends it */
.glyph-lc .sgr.go b::before{content:'';position:absolute;left:-5.5px;top:-5.5px;right:-5.5px;bottom:-5.5px;border-radius:50%;border:1px solid var(--acc);opacity:.7}
/* the way: a dotted rule (the walking line of every map app) — accent dots in a page-colour rim, so it reads on photo, fills and dark alike; one element, its width written only when the length changes */
.glyph-lc .sgw{position:absolute;left:0;top:-3px;width:0;height:6px;background:radial-gradient(circle at 3px 3px,var(--acc) 0 1.5px,var(--bg,#fff) 1.7px 2.4px,transparent 2.6px) 0 0/10px 6px repeat-x;opacity:0;transform-origin:0 3px;transition:opacity .25s;will-change:transform;pointer-events:none}.glyph-lc .sgw.on{opacity:.92}
.glyph-sg .kd.go,.glyph-tip .tsh .sgo .kd.go{stroke-width:2;stroke-linejoin:round}.glyph-sg .kd.go.ok,.glyph-tip .tsh .sgo .kd.go.ok{fill:currentColor}.kd.go polygon{transform-box:view-box;transform-origin:12px 12px}
.glyph-tip .tsh.sg.gd .l1{display:none}.glyph-tip .tsh.sg.gd .sgo{display:flex;align-items:center;flex:1 1 auto}.glyph-tip .tsh .sgo .gt,.glyph-sg .gt{flex:1 1 auto;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.glyph-tip .tsh .sgo .kd,.glyph-tip .tsh .sgo .k,.glyph-sg .kd,.glyph-sg .k{flex:none}
.glyph-tip .tsh .sgo .gx,.glyph-sg .gx{flex:none;margin:-.6em -.45em -.6em .1em;padding:.6em .7em;color:var(--mut);cursor:pointer;-webkit-tap-highlight-color:transparent}.glyph-tip .tsh .sgo .gx:hover,.glyph-sg .gx:hover{color:var(--fg)}
.glyph-ts.fd .i{color:var(--acc);opacity:1;cursor:pointer}
@media(prefers-reduced-motion:reduce){.glyph-lc .sgr,.glyph-sg,.glyph-lc .sgw{transition:none}.glyph-lc .sgr.in b{animation:none}}
`

// neGlyphSightCoreJS — the analysis, free of the page (runs under node in TestGlyphSight).
// Angles in degrees clockwise from north, lengths in metres, x east / y north.
const neGlyphSightCoreJS = `
var SG_AT=3,SG_R=30,SG_CONE=20,SG_KEEP=0.72,SG_FAR=250;
/* ── the guide: the way to ONE chosen tree dx east / dy north of the reader. o.h heading or null, o.acc fix accuracy m, o.was = the reader was at it a moment ago (leaving needs 1.6 × the radius). → {d, b bearing from north, brg relative to where the reader looks (null without a heading), at} */
function sgGuide(dx,dy,o){var d=Math.sqrt(dx*dx+dy*dy),b=(Math.atan2(dx,dy)*57.29578+360)%360;return{d:d,b:b,brg:o.h==null?null:sgDiff(b,o.h),at:d<=Math.max(SG_AT,Math.min(o.acc||0,10)*0.5)*(o.was?1.6:1)}}
function sgCompass(b){return['N','NE','E','SE','S','SW','W','NW'][Math.round((((b%360)+360)%360)/45)%8]}
/* the way in words: with a heading the clock (12 = ahead — the sight line's own words and dial), without one the compass point — the map is north-up, so that can be walked too */
function sgWay(g,ck){return g.at?'here':g.brg==null||!ck?sgCompass(g.b):ck===12?'ahead':ck+'\u202fo\u2019clock'}
/* the n tallest of C [{dx,dy,h,id}] within SG_FAR, tallest first (a tie: the nearer), each at least sep metres from the ones before it (one crown listed twice, or the second top of the same clump, is not the next tallest); skip = ids not to offer again */
function sgTallest(C,n,sep,skip){var L=[],out=[],i,j;for(i=0;i<C.length;i++){var c=C[i];c.d=Math.sqrt(c.dx*c.dx+c.dy*c.dy);if(c.d<=SG_FAR&&!(skip&&skip[c.id]))L.push(c)}L.sort(function(a,b){return b.h-a.h||a.d-b.d});
 for(i=0;i<L.length&&out.length<n;i++){var ok=true;for(j=0;j<out.length&&ok;j++){var ex=L[i].dx-out[j].dx,ey=L[i].dy-out[j].dy;if(ex*ex+ey*ey<sep*sep)ok=false}if(ok)out.push(L[i])}return out}
function sgDiff(a,b){return((a-b+540)%360)-180}
/* the clock hour (1…12, 12 = straight ahead) of a bearing relative to where the reader looks (degrees, right = +); prev = the hour shown now, kept until the bearing is 4° past the boundary — a number that flips is worse than one that is 4° late */
function sgClock(brg,prev){if(prev&&Math.abs(sgDiff(brg,prev*30))<19)return prev;return(Math.round(((brg%360)+360)%360/30)%12)||12}
/* movement from the fixes of the last 5 s (buf: [{x,y,t ms,acc}], newest last) and what the receiver itself says (gps.speed m/s, gps.heading — null in most browsers) → {walk, crs, spd, own}; own = the course is ours, not the receiver's */
function sgMotion(buf,gps){var n=buf.length,o={walk:false,crs:null,spd:null,own:false};if(!n)return o;var b=buf[n-1],a=b;for(var i=n-2;i>=0&&b.t-buf[i].t<=5000;i--)a=buf[i];var dt=(b.t-a.t)/1000,dx=b.x-a.x,dy=b.y-a.y,d=Math.sqrt(dx*dx+dy*dy),acc=Math.min(b.acc||0,20),gs=gps&&typeof gps.speed==='number'&&gps.speed>=0,gh=gps&&typeof gps.heading==='number'&&gps.heading>=0&&gps.heading<=360;
 o.spd=gs?gps.speed:dt>=1.2?d/dt:null;if(gh&&gs&&gps.speed>0.7)o.crs=gps.heading%360;else if(dt>=1.2&&d>Math.max(2.5,0.5*acc)&&d/dt<20){o.crs=(Math.atan2(dx,dy)*57.29578+360)%360;o.own=true}
 o.walk=o.spd!=null&&o.spd>0.5&&o.spd<3.5&&(gs||d>Math.max(2,0.5*acc));return o}
/* where the reader looks: the compass, pulled towards the course while walking and the two agree; else the course; else nothing. tol = degrees the reading may be off */
function sgHeading(compass,cacc,src,walk,crs){if(compass==null)return crs==null?null:{h:crs,tol:10};if(src!=='compass')return{h:compass,tol:10};var h=compass,tol=cacc>25?12:0;if(walk&&crs!=null){var d=sgDiff(crs,h);if(Math.abs(d)<40)h=(h+d*0.35+360)%360}return{h:h,tol:tol}}
/* the tree meant, of the candidates C [{dx,dy,h,id,…}] around the reader: o.h heading or null, o.tol, o.acc fix accuracy m, o.cur id of the tree shown now, o.hold = it may not change yet. → {t, r, word, at} (t = target or null, r = the rival that cannot be told apart, word = which of the two) */
function sgChoose(C,o){var hv=o.h!=null,hr=hv?o.h/57.29578:0,sx=Math.sin(hr),sy=Math.cos(hr),acc=Math.min(o.acc||0,15),best=null,cur=null,i,c;
 for(i=0;i<C.length;i++){c=C[i];var d=Math.sqrt(c.dx*c.dx+c.dy*c.dy);c.d=d;c.at=d<=SG_AT;c.cost=-1;if(d>SG_R)continue;var al=c.dx*sx+c.dy*sy,la=c.dy*sx-c.dx*sy;/* along / across the line of sight (la > 0 = left) */c.la=la;c.brg=hv?Math.atan2(-la,al)*57.29578:null;
  if(c.at)c.cost=d*0.5;else if(hv){var off=Math.abs(Math.atan2(la,al))*57.29578,cone=Math.min(70,SG_CONE+o.tol+Math.atan(acc/d)*57.29578*0.6);if(off>cone)continue;c.cost=al+2.2*Math.abs(la)}else{if(d>Math.max(6,acc))continue;c.cost=d}
  c.cost*=1-Math.min(0.15,c.h/200);if(c.id===o.cur)cur=c;if(!best||c.cost<best.cost)best=c}
 if(!best)return{t:null,r:null,word:'',at:false};var t=best;if(cur&&cur!==best&&!(best.at&&!cur.at)&&(o.hold||best.cost>cur.cost*SG_KEEP))t=cur;
 var r=null;for(i=0;i<C.length;i++){c=C[i];if(c===t||c.cost<0)continue;if(!r||c.cost<r.cost)r=c}
 var word='';if(r&&!t.at){var sep=Math.sqrt((t.dx-r.dx)*(t.dx-r.dx)+(t.dy-r.dy)*(t.dy-r.dy));if(r.cost<t.cost*1.35+1&&sep<acc*1.5+2){var dh=t.h-r.h;if(!t.hu&&!r.hu&&Math.abs(dh)>=Math.max(2,0.2*Math.max(t.h,r.h)))word=dh>0?'the taller':'the smaller';else if(hv&&Math.abs(t.la-r.la)>1.5)word=t.la>r.la?'the left one':'the right one';else word=t.d<=r.d?'the nearer':'the farther'}else r=null}else r=null;
 return{t:t,r:r,word:word,at:t.at}}
`

// neGlyphSightJS — inside the glyph IIFE (reads lc, hd, hi, th, vb, proj; called from lcSync,
// lcFix, lcAfter, hdPaint, apDraw).
const neGlyphSightJS = neGlyphSightCoreJS + `
function sgOp(){return 0.9}/* the photo's weight under the finder (a function: applyHash may run before this line) */
var SG_Z=1000,SG_LEAD=0.2,sg={T:null,R:null,G:null,N:null,seen:{},buf:[],walk:false,wt:0,crs:null,ct:0,t:0,last:0,tc:0,key:'',txt:'',dd:0,dk:'',pf:0,r1:null,r2:null,chip:null,vis:false,cover:true};
function sgWant(){return lcMine()&&!!lc.d&&!lc.out&&apVis()&&thOn()&&W/vb.w>=SG_Z&&!hi.apx}
/* every fix: the course and whether the reader walks (lcFix) */
function sgFix(c,p,acc){if(!proj)return;var u=proj.scale/111320,now=performance.now(),b=sg.buf;if(b.length&&now-b[b.length-1].t>8000)b.length=0;b.push({x:p[0]/u,y:-p[1]/u,t:now,acc:acc});if(b.length>8)b.shift();var m=sgMotion(b,c);
 if(m.walk){sg.walk=true;sg.wt=now}else if(now-sg.wt>2500)sg.walk=false;
 if(m.crs!=null){sg.crs=sg.crs==null||now-sg.ct>4000?m.crs:(sg.crs+sgDiff(m.crs,sg.crs)*0.5+360)%360;sg.ct=now;if(m.own&&hd.on&&(!hd.live||hd.src==='gps'))hdSet(sg.crs,30,'gps')}else if(now-sg.ct>4000)sg.crs=null}
/* the view leads a walker: the dot sits SG_LEAD of the view behind the middle, on the course (lcTo, lcOffC) */
function lcLead(){if(!sg.walk||sg.crs==null||!lcMine()||rm)return null;var r=sg.crs/57.29578;return[Math.sin(r)*SG_LEAD,-Math.cos(r)*SG_LEAD]}
function sgHead(){var live=hd.live&&hd.sm!=null;return sgHeading(live?hd.sm:null,hd.acc,hd.src,sg.walk,sg.crs)}
/* the guide keeps showing under the card of ITS tree (a tap opens both); another tree's card rests it */
function sgWantG(){var G=sg.G;return !!G&&lcMine()&&!!lc.d&&(!hi.apx||hi.apx.a.x+','+hi.apx.a.y===G.id)}
function sgKick(dirty){if(dirty)sg.key='';if(sg.t)return;if(!sg.vis&&!sg.G&&!sgWant())return;sg.t=setTimeout(sgRun,Math.max(0,100-(performance.now()-sg.last)))}
function sgRun(){sg.t=0;var now=performance.now(),G=sg.G;sg.last=now;if(G?!sgWantG():!sgWant()){sgShow(null,true);return}
 sgLabel();var hh=sgHead(),X=lc.d[0],Y=lc.d[1],u=proj.scale/111320,key=Math.round(X/u/0.3)+'|'+Math.round(Y/u/0.3)+'|'+(hh?Math.round(hh.h/2):'-')+'|'+Math.round(lc.da||lc.acc||0)+(G?'|'+G.id+(G.h?'':hi.order.length):'');if(key===sg.key)return;sg.key=key;if(G){sgGuideRun(G,hh,X,Y,u);return}
 var R=SG_R*u,fa=typeof fltActive==='function'&&fltActive()&&!fltFar(),hr=fa?fltTreeRange():null,C=[],cover=false;
 for(var k in hi.tiles){var e=hi.tiles[k];if(e.v!=='apex'||!e.ok||!e.on||e.hid||!e.c)continue;var t=e.t;if(X>=t.x&&X<=t.x+t.w&&Y>=t.y&&Y<=t.y+t.h)cover=true;if(t.x>X+R||t.x+t.w<X-R||t.y>Y+R||t.y+t.h<Y-R)continue;var c=e.c,cx=c.x,cy=c.y,kd=c.kd;
  for(var i=0;i<c.n;i++){var dx=cx[i]-X;if(dx>R||dx<-R)continue;var dy=cy[i]-Y;if(dy>R||dy<-R)continue;if(kd&&(kd[i]===5||kd[i]===9))continue;if(!apKeep(e,i,c.h[i],fa,hr))continue;C.push({dx:dx/u,dy:-dy/u,h:c.h[i],hu:apHr(e,i)&&!unc.on,ur:apHr(e,i),id:cx[i]+','+cy[i],e:e,i:i,x:cx[i],y:cy[i],r:c.r[i]})}}
 var o=sgChoose(C,{h:hh?hh.h:null,tol:hh?hh.tol:0,acc:lc.da||lc.acc||0,cur:sg.T?sg.T.id:null,hold:now-sg.tc<350});o.hv=!!hh;/* nothing in sight for a while: the line offers the tallest tree within walking range instead of falling silent */if(o.t)sg.nt=now;else if(now-(sg.nt||0)>1500)o.n=sgNear(X,Y,u);else{clearTimeout(sg.it);sg.it=setTimeout(function(){sgKick(true)},1600)}sgShow(o,cover);sgAhead()}
function sgEls(){if(sg.r1||!lc.g)return!!sg.r1;var mk=function(c){var r=document.createElement('i');r.className='sgr'+c;r.appendChild(document.createElement('b'));lc.g.insertBefore(r,lc.g.firstChild);r.r0=0;return r};sg.r2=mk(' s2');sg.r1=mk('');
 var b=document.createElement('button');b.type='button';b.className='glyph-sg';b.setAttribute('aria-label','the tree in sight');main.appendChild(b);sg.chip=b;
 ['pointerdown','pointerup','touchstart','mousedown','dblclick'].forEach(function(t){b.addEventListener(t,function(e){e.stopPropagation()},{passive:true})});
 b.addEventListener('click',function(e){e.stopPropagation();if(e.target.closest&&e.target.closest('.gx')){sgStop();return}sgTap()});var w=document.createElement('i');w.className='sgw';lc.g.insertBefore(w,lc.g.firstChild);sg.ln=w;return true}
function sgSp(a){var sp=typeof a.species==='string'?a.species:SP[a.species]||'';return sp&&sp!=='unknown'?sp:''}
/* a height in the finder's words. ur = measured over steep terrain (apHr): with the switch off it is no figure and the dot is grey, like its ring; with the switch on the ring has its colour, and the line gives the figure and says what it is worth — in all three lines (in sight, guide, tallest near) the same */
function sgHt(T){return!T.ur?' '+apH(T.h)+' tall':unc.on?' '+apH(T.h)+', uncertain':', height uncertain'}
function sgCol(T){return T.ur&&!unc.on?AP_UNC:TH_LUT[thIdx(T.h)]}
function sgM(v){return Math.round(v)+'\u202fm'}
function sgShow(o,cover){var T=o&&o.t||null,R=o&&o.r||null,was=sg.T;sg.cover=cover;if(!T&&!sg.r1&&cover&&!(o&&o.n))return;if(!sgEls())return;
 if(T&&(!was||was.id!==T.id)){sg.tc=performance.now();sg.r1.classList.remove('in');if(!rm){void sg.r1.offsetWidth;sg.r1.classList.add('in')}}
 var g=T&&o.g||null,N=!T&&o&&o.n||null,full='';sg.T=T;sg.R=R;sg.N=N;sg.gd=!!(g||N);sg.vis=!!(T||N);sg.r1.classList.toggle('go',!!g);sg.ln.classList.toggle('on',!!g&&!o.at);if(ts.el)ts.el.classList.toggle('fd',!!o);sg.r1.classList.toggle('on',!!T);sg.r1.classList.toggle('at',!!(T&&o.at));sg.r2.classList.toggle('on',!!R);
 var h='',w=false,col='';
 if(g){if(sg.dk!==T.id||Math.abs(T.d-sg.dd)>=(T.d>100?3:0.8)){sg.dk=T.id;sg.dd=Math.round(T.d)}var gk=o.hv&&!o.at?sg.ck=sgClock(g.brg,sg.ckid===T.id?sg.ck:0):0;sg.ckid=gk?T.id:'';sg.cl=gk;sg.ca=Math.round((o.hv?g.brg:g.b)/10)*10;col=T.h?sgCol(T):'var(--acc)';var way=sgWay(g,gk),hrs=/clock/.test(way);
  /* what guides leads, in bold: how far and which way — both change with every step; what the tree is trails (and is what the ellipsis takes on a narrow phone) */
  full=(o.at?'<span class="k" style="color:'+col+'"></span>':(gk?'<svg class="kd" viewBox="0 0 16 16" aria-hidden="true" style="color:'+col+'"><circle cx="8" cy="8" r="5.6"/><path class="n" d="M8 .3v1.4"/><path class="h" d="M8 8V2.6" transform="rotate('+sg.ca+' 8 8)"/><circle class="c" cx="8" cy="8" r="1.1"/></svg>':'<span class="k" style="color:'+col+'"></span>'))+'<span class="gt"><b>'+(o.at?'here':sgD(sg.dd)+(hrs?' away \u00b7 ':' ')+way)+'</b> \u00b7 '+(sg.G.sp?esc(sg.G.sp):'tree')+(T.h?sgHt(T):'')+'</span><span class="gx" role="button" aria-label="stop guiding" title="stop guiding">\u00d7</span>'}
 else if(N){col=sgCol(N);full='<span class="k" style="color:'+col+'"></span><span class="gt">tallest near \u00b7 <b>'+sgHt(N).trim()+'</b> \u00b7 '+sgD(N.d)+' '+sgCompass(N.b)+'</span><span class="go" aria-hidden="true">\u203a</span>'}
 else if(T){if(sg.dk!==T.id||Math.abs(T.d-sg.dd)>=0.8){sg.dk=T.id;sg.dd=Math.round(T.d)}var ck=o.hv&&!o.at&&T.brg!=null?sg.ck=sgClock(T.brg,sg.ckid===T.id?sg.ck:0):0;sg.ckid=ck?T.id:'';sg.cl=ck;sg.ca=ck?Math.round(T.brg/10)*10:0;col=sgCol(T);var a=apObj(T.e,T.i),sp=o.word||(a.u&&a.u.taxon&&typeof trName==='function'?trName(a.u.taxon):sgSp(a));/* what the card will say, in the card's words: tree + height, the species where one is known — or, between two trees the fix cannot tell apart, which of them *//* every figure says what it is: '… tall' is the tree, '… away' the walk to it (two bare metre figures side by side were read the wrong way round) */h='<b>'+(o.word?'tree':sp?esc(sp):'tree')+sgHt(T)+'</b>'+(o.word?' \u00b7 '+esc(o.word):'')+' \u00b7 '+(o.at?'here':sgM(Math.max(1,sg.dd))+(ck&&!o.word?' away \u00b7 <span aria-label="at '+ck+' o\u2019clock">'+ck+'\u202fo\u2019clock</span>':o.hv&&!ck?' ahead':' away'))+'<span class="go" aria-hidden="true">\u203a</span>';if(!sgShow.h){sgShow.h=1;showHint('point at a tree, its ring lights up \u00b7 tap any other ring to be led to it',5200)}}
 else if(!cover&&sgWant()&&netShut(netGroup(netWhat(APEX)))){w=true;h='no signal \u00b7 the trees here are not loaded yet'}
 sg.html=full?full:h?(w?'':T&&sg.cl?'<svg class="kd" viewBox="0 0 16 16" aria-hidden="true" style="color:'+col+'"><circle cx="8" cy="8" r="5.6"/><path class="n" d="M8 .3v1.4"/><path class="h" d="M8 8V2.6" transform="rotate('+sg.ca+' 8 8)"/><circle class="c" cx="8" cy="8" r="1.1"/></svg>':'<span class="k" style="color:'+col+'"></span>')+h:'';sg.w=w;sgLabel();sgPlace()}
/* the label lives in the card's own trees line (treeBlock's .tsh: 'in view · trees' becomes 'in sight', and that line is what a folded card keeps showing); only with the card closed it is the chip on the map */
function sgRowHTML(){return sg.html||''}
function sgLabel(){var r=sg.row;if(!r||!r.isConnected)r=sg.row=tip.querySelector('.tsh');var card=!!r&&tip.classList.contains('on'),h=sg.html||'',key=(card?'c':'m')+(sg.w?'w':'')+(sg.gd?'g':'')+h;if(key===sg.txt&&sg.rowK===r&&(!card||r.classList.contains('sg')===!!h)&&tip.classList.contains('sgv')===(card&&!!h))return;sg.txt=key;sg.rowK=r;
 if(r){r.classList.toggle('sg',!!h);r.classList.toggle('w',!!sg.w);r.classList.toggle('gd',!!sg.gd&&!!h);if(r.lastChild.innerHTML!==h)r.lastChild.innerHTML=h}tip.classList.toggle('sgv',card&&!!h);
 var c=sg.chip;if(!c)return;var on=!card&&!!h;if(on)c.innerHTML=h;c.classList.toggle('w',!!sg.w);c.classList.toggle('on',on);c.disabled=!!sg.w}
function sgTap(){var T=sg.T;if(T&&hi.apx&&hi.apx.a.x+','+hi.apx.a.y===T.id)return;/* its card is up already — apPin would toggle it away */if(!T&&sg.N){sgGuideTo(sg.N,'tall');return}if(T&&sg.G){var f=sgFind(sg.G);if(!f){showHint('its card opens once the trees there are loaded',2400);return}T={h:T.h,e:f.e,i:f.i}}if(!T||hi.tiles[T.e.key]!==T.e)return;dbgLog('sight: tap, tree '+T.h+' m');apPin({e:T.e,i:T.i,el:null,a:apObj(T.e,T.i)},true)}
tip.addEventListener('click',function(e){var t=e.target&&e.target.closest&&e.target.closest('.tsh.sg');if(!t||!(sg.T||sg.N))return;e.stopPropagation();e.preventDefault();if(e.target.closest('.gx')){sgStop();return}sgTap()},true);
tip.addEventListener('keydown',function(e){if((e.key==='Enter'||e.key===' ')&&e.target&&e.target.classList&&e.target.classList.contains('sgo')&&(sg.T||sg.N)){e.preventDefault();e.stopPropagation();sgTap()}},true);
function sgPlace(){var c=lc.cal;if(!c||!sg.T)return;var v=svg.style.transform&&live.t?live.t:vb;sgSync(c,v,c.k/v.w)}
function sgOne(el,T,c,v,s,pad){var r=Math.max(T.r*s,7)+pad,lv=!!(svg.style.transform&&live.t);if(!el.r0||(!lv&&Math.abs(r-el.r0)>0.5)){el.r0=r;var b=el.firstChild.style;b.width=b.height=(2*r).toFixed(1)+'px';b.left=b.top=(-r).toFixed(1)+'px'}var k=r/el.r0;el.style.transform='translate3d('+(c.ox+(T.x-v.x)*s).toFixed(1)+'px,'+(c.oy+(T.y-v.y)*s).toFixed(1)+'px,0)'+(Math.abs(k-1)>0.01?' scale('+k.toFixed(3)+')':'')}
/* lcSync's twin: the rings ride the same screen matrix as the dot — pans, pinches and the follow move them with the map */
function sgSync(c,v,s){if(!sg.T||!sg.r1)return;sgOne(sg.r1,sg.T,c,v,s,5);if(sg.R)sgOne(sg.r2,sg.R,c,v,s,4);
 /* the guide's hairline: from the rim of the dot to the rim of the ring — one element, one transform, off the screen edge when the tree is */
 if(sg.G&&sg.ln&&lc.d){var T=sg.T,x0=c.ox+(lc.d[0]-v.x)*s,y0=c.oy+(lc.d[1]-v.y)*s,ex=(T.x-lc.d[0])*s,ey=(T.y-lc.d[1])*s,L=Math.sqrt(ex*ex+ey*ey)-13-Math.max(T.r*s,7)-7;L=L>6?Math.min(4000,Math.round(L/10)*10-4):0;if(L!==sg.lw){sg.lw=L;sg.ln.style.width=L+'px'}if(L)sg.ln.style.transform='translate3d('+x0.toFixed(1)+'px,'+y0.toFixed(1)+'px,0) rotate('+(Math.atan2(ey,ex)*57.29578).toFixed(1)+'deg) translateX(13px)'}}
/* ── the guide (sg.G): a tap on any ring but the one in sight chooses that tree; the line then leads there (distance, way, an arrow that turns with the reader) until × / arriving and walking on. G holds its own place and height — the apex tile it came from may be culled on the way ── */
function sgD(d){return(d>=100?Math.round(d/5)*5:Math.max(1,Math.round(d)))+'\u202fm'}
function sgName(e,i){var a=apObj(e,i);return a.u&&a.u.taxon&&typeof trName==='function'?trName(a.u.taxon):sgSp(a)}
/* the apex G stands for, in the tiles in memory now (within 2 m) → {e,i} or null; a guide read from a link learns its height and name here */
function sgFind(G){if(G.e&&hi.tiles[G.e.key]===G.e)return G;var u=proj.scale/111320,R=2*u,b=null,bd=R*R;for(var k in hi.tiles){var e=hi.tiles[k];if(e.v!=='apex'||!e.ok||!e.c)continue;var t=e.t;if(G.x<t.x-R||G.x>t.x+t.w+R||G.y<t.y-R||G.y>t.y+t.h+R)continue;var c=e.c;for(var i=0;i<c.n;i++){var dx=c.x[i]-G.x,dy=c.y[i]-G.y,d=dx*dx+dy*dy;if(d<bd){bd=d;b={e:e,i:i}}}}
 if(!b){G.e=null;return null}G.e=b.e;G.i=b.i;var c2=b.e.c;if(!G.h){G.x=c2.x[b.i];G.y=c2.y[b.i];G.h=c2.h[b.i];G.ur=apHr(b.e,b.i);G.r=c2.r[b.i];G.id=G.x+','+G.y}G.sp=sgName(b.e,b.i)||G.sp||'';return G}
function sgGuideTo(c,src){var ll=lonlat(c.x,c.y),G={x:c.x,y:c.y,h:c.h||0,ur:!!c.ur,r:c.r||0,id:c.id||c.x+','+c.y,src:src,lon:+ll[0].toFixed(6),lat:+ll[1].toFixed(6),e:c.e||null,i:c.i,sp:'',at:false,near:false};if(G.e)G.sp=sgName(G.e,G.i)||'';sg.G=G;dbgLog('sight: guide to '+G.lon+','+G.lat+' '+G.h+' m ('+src+')');if(G.h&&(!G.ur||unc.on))tsMark(G.h,'pk');setHash();sgKick(true);
 if(src==='tap'&&!sgGuideTo.h){sgGuideTo.h=1;showHint('the dotted line leads you to this tree \u00b7 \u00d7 ends it',3600)}return G}
function sgShut1(a){var G=sg.G;if(!G)return;var u=proj.scale/111320;if(G.id===a.x+','+a.y||Math.hypot(G.x-a.x,G.y-a.y)<=2*u)sgStop()}
function sgStop(){if(!sg.G)return;dbgLog('sight: guide off');sg.G=null;sg.ti=0;sg.key='';sg.nt=performance.now();tsMark(null,'pk');setHash();if(sg.t){clearTimeout(sg.t);sg.t=0}sgRun()}
function sgGuideRun(G,hh,X,Y,u){sgFind(G);var dx=(G.x-X)/u,dy=-(G.y-Y)/u,g=sgGuide(dx,dy,{h:hh?hh.h:null,acc:lc.da||lc.acc||0,was:G.near});
 /* arrived: the ring fills, the line says here; walking on (20 m) ends the guide by itself — and that tree is not offered as 'tallest near' again */
 if(g.at&&!G.at){G.at=true;sg.seen[G.id]=1;sg.nc=null;dbgLog('sight: arrived')}else if(G.at&&g.d>20){sgStop();return}G.near=g.at;
 sgShow({t:{dx:dx,dy:dy,h:G.h,ur:G.ur,id:G.id,x:G.x,y:G.y,r:G.r,d:g.d,brg:g.brg,e:G.e,i:G.i},r:null,word:'',at:g.at,hv:!!hh,g:g},true);sgAhead()}
/* a tap on a crown while the finder runs (the map's click handler, with the tree card): EVERY tap opens the tree's card as in the plain tree mode (2026-12-14: a tap that only moved the guide left the folded card as it was — read as a dead tap); any tree but the one in sight / the one guided to also becomes the guide's */
function sgTapTree(ah){if(!ah||!ah.a||ah.a.kd===5)return false;var G=sg.G;if(!(lcMine()&&!!lc.d&&lc.st>=2&&(G||(!lc.out&&apVis()&&thOn()&&W/vb.w>=SG_Z))))return false;var id=ah.a.x+','+ah.a.y;if(G?G.id===id:!!(sg.T&&sg.T.id===id))return false;sgGuideTo({x:ah.a.x,y:ah.a.y,h:ah.a.height_m,ur:ah.a.hr,r:ah.a.r,id:id,e:ah.e,i:ah.i},'tap');return true}
/* ── the tallest within walking range (SG_FAR): every apex tile in memory around the reader, the height window of the scale / filter respected. Tiles of two levels list a crown twice — sgTallest's spacing drops the twin ── */
function sgFar(X,Y,u){var R=SG_FAR*u,HR=fltHR(),fa=typeof fltActive==='function'&&fltActive()&&!fltFar(),hr=fa?fltTreeRange():null,C=[];for(var k in hi.tiles){var e=hi.tiles[k];if(e.v!=='apex'||!e.ok||!e.c)continue;var t=e.t;if(t.x>X+R||t.x+t.w<X-R||t.y>Y+R||t.y+t.h<Y-R)continue;var c=e.c,cx=c.x,cy=c.y,kd=c.kd;
  for(var i=0;i<c.n;i++){var dx=cx[i]-X;if(dx>R||dx<-R)continue;var dy=cy[i]-Y;if(dy>R||dy<-R)continue;if(kd&&(kd[i]===5||kd[i]===9))continue;if(apHr(e,i)&&!HR/* no 'tallest' on a height that is the cliff's */)continue;if(!apKeep(e,i,c.h[i],fa,hr))continue;C.push({dx:dx/u,dy:-dy/u,h:c.h[i],ur:apHr(e,i),id:cx[i]+','+cy[i],e:e,i:i,x:cx[i],y:cy[i],r:c.r[i]})}}return C}
/* the apex tiles the range reaches into are asked for (≤ 4, at most every 5 s, not while the peer's group is shut) */
function sgAround(X,Y,u){var now=performance.now();if(now-(sg.af||0)<5000||!hi.on||!hi.tree||!hi.l||!hi.l.tree||sgShut())return;sg.af=now;var lod=hiLOD();if(lod===2||hiSheet())return;var L=LOD[lod][0],R=SG_FAR*u,P=[[X-R,Y-R],[X+R,Y-R],[X-R,Y+R],[X+R,Y+R]];for(var q=0;q<4;q++){var ll=lonlat(P[q][0],P[q][1]),i=Math.floor(ll[0]/L),j=Math.floor(ll[1]/L),k=lod+'/'+i+'/'+j;if(hi.tiles['apex/'+k])continue;var x0=px(i*L),x1=px((i+1)*L),y0=py((j+1)*L),y1=py(j*L);dbgLog('sight: apex tile in range '+k);hiApex({k:k,lod:lod,i:i,j:j,x:x0,y:y0,w:x1-x0,h:y1-y0,d:0})}}
function sgNear(X,Y,u){sgAround(X,Y,u);var n=0;for(var k in hi.tiles)if(hi.tiles[k].v==='apex'&&hi.tiles[k].ok)n++;var key=Math.round(X/u/10)+'|'+Math.round(Y/u/10)+'|'+n+'|'+(typeof flt!=='undefined'&&flt.f||'')+(unc.on?'|u':'');if(!sg.nc||sg.nc.key!==key)sg.nc={key:key,c:sgTallest(sgFar(X,Y,u),1,20,sg.seen)[0]||null};var c=sg.nc.c;if(!c)return null;
 var g=sgGuide((c.x-X)/u,-(c.y-Y)/u,{h:null});c.d=g.d;c.b=g.b;return c}
/* the trees icon of the height scale, while the finder runs: the tallest tree within SG_FAR becomes the guide's; again = the next tallest (three), then off */
function sgTallGo(){if(!lcMine()||!lc.d||!proj)return null;var u=proj.scale/111320,X=lc.d[0],Y=lc.d[1];sgAround(X,Y,u);var L=sgTallest(sgFar(X,Y,u),3,20),G=sg.G,i=G&&G.src==='tall'&&sg.tu===unc.on?(sg.ti||0)+1:0;sg.tu=unc.on;/* the switch makes another list: start at its tallest */if(!L.length){showHint('no trees loaded within '+SG_FAR+'\u202fm yet',2200);return null}
 if(i>=L.length){sgStop();showHint('guide off',1200);return null}sg.ti=i;var c=L[i];sgGuideTo(c,'tall');showHint((i?i===1?'2nd tallest':'3rd tallest':'tallest')+' within '+SG_FAR+'\u202fm \u00b7 tap again: '+(i+1<L.length?'the next':'off'),2600);return sg.G}
/* ;to=lon,lat in a finder link: the guide's tree (applyHash). It waits for the reader's pin like the rest of ;sight; height and name come with the apex tile */
function sgLinkTo(lon,lat){var x=px(lon),y=py(lat),G=sg.G;if(G&&Math.abs(G.lon-lon)<2e-6&&Math.abs(G.lat-lat)<2e-6)return;sg.G={x:x,y:y,h:0,r:0,id:'to:'+lon+','+lat,src:'link',lon:lon,lat:lat,e:null,i:-1,sp:'',at:false,near:false};sgKick(true)}
/* a walker's next apex tile, 120 m ahead on the course, is asked for before the view gets there (and before the signal goes): hiApex keeps it like any tile, the browser cache holds the answer */
function sgAhead(){if(!sg.walk||sg.crs==null||!hi.on||!hi.tree||!hi.l||!hi.l.tree)return;var now=performance.now();if(now-sg.pf<2000)return;sg.pf=now;var lod=hiLOD();if(lod===2||hiSheet())return;var u=proj.scale/111320,r=sg.crs/57.29578,ll=lonlat(lc.d[0]+Math.sin(r)*120*u,lc.d[1]-Math.cos(r)*120*u);/* the photo's coarse square there too (otView's under-sheet) */if(ot.on&&ot.uz>0&&!netShut(netGroup(netWhat(ORTHO)))){var ou=mtAt(ll[0],ll[1],ot.uz);if(!ot.tiles[ou.k]){dbgLog('sight: photo ahead '+ou.k);otTile(ou)}}var L=LOD[lod][0],i=Math.floor(ll[0]/L),j=Math.floor(ll[1]/L),k=lod+'/'+i+'/'+j;if(hi.tiles['apex/'+k]||sgShut())return;var x0=px(i*L),x1=px((i+1)*L),y0=py((j+1)*L),y1=py(j*L);dbgLog('sight: apex tile ahead '+k);hiApex({k:k,lod:lod,i:i,j:j,x:x0,y:y0,w:x1-x0,h:y1-y0,d:0})}
/* ── ;sight in a share link = the tree finder. Written while it runs (pinned position + trees in height colours); read on a phone it makes the locate button ONE tap to the whole mode (position, deepest zoom, compass, heights) — never without that tap: the position is asked for only by the reader's own hand (Datenschutz 2.6). On a desktop (no touch, no compass, a position from the network that is off by streets) nothing is asked: the link shows the sender's spot with the trees in height colours, says once what it does on a phone, and stays in the address so it can be passed on. ── */
var SG_MQ=window.matchMedia?window.matchMedia('(any-pointer:coarse),(pointer:coarse),(max-width:1024px)'):null;
/* no asking ahead on a dead line — unless an area is kept (the pack answers) */function sgShut(){return netShut(netGroup(netWhat(APEX)))&&!(ofl&&ofl.m.size)}
function sgLinked(){return !!sg.lk||(lcMine()&&hi.tree&&thOn())}
function sgAsk(on){var b=gv.querySelector('.gv-loc');if(b)b.classList.toggle('ask',!!on)}
function sgLink(){if(lc.on&&lc.st>=2)return;sg.lk=true;svg.classList.add('sgf');if(!navigator.geolocation)return;if(!(SG_MQ&&SG_MQ.matches)){if(!sgLink.h){sgLink.h=1;setTimeout(function(){showHint('tree finder \u00b7 on a phone this link walks you to the trees \u00b7 here: every ring is a tree, coloured by height',6500)},900)}return}
 sg.auto=true;if(lc.on){if(lc.p)lcPin();return}sgAsk(true);setTimeout(function(){if(sg.auto&&!lc.on)showHint('tree finder \u00b7 tap the position button \u2014 point the phone at a tree and its ring lights up',7000)},900)}
/* ── the stage of the finder (lcPin → sgStage, lcOff → sgUnstage). Three things are set for the reader, none asked: the aerial photo under the rings at sgOp() (a photo already on keeps its weight), the card folded to its sight line (the chevron is the reader's from then on: lc.mn), and on a phone the map takes the whole window — embedded it is a strip a finger scrolls past. CSS only (fsToggle(true)): no system banner, no permission, back or × leave it. Switching the finder off puts back exactly what it changed, and nothing the reader changed meanwhile. ── */
function sgStage(){var t=lc.tr;if(!t)return;if(!ot.on&&!sg.noPh){t.ph=true;setOrthoOp(sgOp(),true);setOrtho(true,true);hiLegend()}
 svg.classList.add('sgf');lc.mn=true;if(tip.classList.contains('on')&&!hi.apx)setMin(true,true);
 if(!fsOn&&SG_MQ&&SG_MQ.matches&&coarse){t.fs=true;fsToggle(true);if(!sgStage.h){sgStage.h=1;setTimeout(function(){if(fsOn&&lcMine()&&!sg.T)showHint('tree finder \u00b7 the map has the whole screen \u00b7 \u00d7 or back returns to the page',4200)},1600)}}}
function sgUnstage(t){var mn=lc.mn;lc.mn=false;sg.noPh=false;svg.classList.remove('sgf');if(t.ph&&ot.on&&ot.op===sgOp()){setOrtho(false,true);setOrthoOp(t.op,true)/* null = auto */;hiLegend()}if(t.fs&&fsOn)fsLeave();if(mn)setMin(false,false)}
function sgFold(){return !!lc.mn&&lc.on&&lc.st>=2&&!hi.apx}
function sgOff(){clearTimeout(sg.t);sg.t=0;clearTimeout(sg.it);sg.nc=null;sg.N=null;sg.buf.length=0;sg.walk=false;sg.crs=null;sg.key='';if(sg.r1)sgShow(null,true);sg.T=sg.R=null;sg.vis=false;sg.html='';sgLabel()}
function sgState(){var f=function(c){if(!c)return null;var ll=lonlat(c.x,c.y);return{lon:+ll[0].toFixed(6),lat:+ll[1].toFixed(6),h:c.h,unsure:!!c.ur,d:+c.d.toFixed(1)}};var hh=sgHead();var G=sg.G;return{want:sgWant(),guide:G?{lon:G.lon,lat:G.lat,h:G.h,unsure:!!G.ur,src:G.src,at:G.near,arrived:G.at,d:sg.T&&sg.T.id===G.id?+sg.T.d.toFixed(1):null,line:!!(sg.ln&&sg.ln.classList.contains('on'))}:null,near:sg.N?{h:sg.N.h,unsure:!!sg.N.ur,d:+sg.N.d.toFixed(1)}:null,clock:sg.T&&sg.cl||null,tree:f(sg.T),rival:f(sg.R),text:(sg.html||'').replace(/<[^>]+>/g,''),where:!sg.html?'':tip.classList.contains('sgv')?'card':'map',walk:sg.walk,course:sg.crs==null?null:Math.round(sg.crs),heading:hh?Math.round(hh.h):null,cover:sg.cover}}
`
