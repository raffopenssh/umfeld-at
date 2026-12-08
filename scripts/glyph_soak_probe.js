#!/usr/bin/env node
// glyph_soak_probe.js — run the glyph soak (or any scenario) in a FRESH headless Chromium on an emulated phone,
// with a frame meter, and stop with a diagnosis the moment the page stops getting animation frames
// (docs/ne-glyph.md §Soak → "No frames").
//
// Why: a soak that "FAILs not stuck / decode drained" on a page that gets no frames says nothing about tiles.
// This probe tells the two apart in one command, and makes a 7-minute repro a bisectable one.
//
//   node scripts/glyph_soak_probe.js                      full soak: run({spots:2,seed:7})
//   node scripts/glyph_soak_probe.js '{"kgs":["40137","44117"],"matrix":false,"pack":false,"offline":false}'
//                                                         soak options as JSON (every run() option; see ne_glyph_soak.js)
//   node scripts/glyph_soak_probe.js -f scenario.js       the file is the BODY of an async function with
//                                                         G (window.neGlyph), m (soak module), sl(ms), go(hash)
//                                                         (= G.go + settled, both raced against a deadline) in scope;
//                                                         what it returns is printed
//   node scripts/glyph_soak_probe.js -e "await go('#kg=44117;open'); return G.state().z"
//
//   env URL    page (default http://localhost:8000/?nounload#pt=16.24589,48.00721;pn=position;full;trees=h;sight;at=5861,1320,4000)
//       VIEW   WxH@DPR (390x780@2), DESKTOP=1 = 1280x800@1 no touch
//       FLAGS  extra Chromium switches, space separated (e.g. "--disable-gpu" — a stall that goes away with
//              another raster path is the harness's, one that stays is the page's)
//       STALL  seconds without frames that count as a stall (3) · ONSTALL exit (default) | wait (note it, go on)
//       TRACE=file.json  record a cc/viz trace from the scenario start to the stall/end (keep the scenario short) · MAXS  hard limit in seconds (900)
//       KX=a,b  page switches (?kx=, ne_glyph_kx.js: tr an wc ap flt …) — bisect a stall without touching code · PARAMS=trace&dbg  more page flags
//   node scripts/glyph_soak_probe.js --trace file.json    read a TRACE: long slices, slices still open, oversized layers
//       CPU    CDP CPU throttling rate · CHROME, PORT (9334) · QUIET=1 only stalls and the result
// Output: one timeline line per 10 s (frames per second as a digit string: 9 = ≥ 54 fps, 0 = none; hash),
// at a stall: hash, the page's state, last dbg lines, running animations, composited layers by size
// (CDP LayerTree — a giant layer is the usual culprit), busiest renderer threads (top -H); then the result.
// Exit 0 = result has no FAIL and no stall, 2 = stall, 1 = FAIL / error.
const {spawn,execSync}=require('child_process'),net=require('net'),crypto=require('crypto'),os=require('os'),fs=require('fs'),path=require('path');
const A=process.argv.slice(2),E=process.env;let scen=null,opts={spots:2,seed:7};
if(A[0]==='-f')scen=fs.readFileSync(A[1],'utf8');else if(A[0]==='-e')scen=A[1];else if(A[0]&&A[0]!=='--trace')opts=JSON.parse(A[0]);
if(A[0]==='--trace'){traceRead(A[1]);process.exit(0)}
// --trace file: what the threads were in. Slices > 0.2 s, slices still open at the end (the stall itself), and the layers that are far
// bigger on screen than the viewport or rastered at another scale than they are drawn at — the usual culprit of a compositor that spins
function traceRead(f){const ev=JSON.parse(fs.readFileSync(f,'utf8')).traceEvents,nm={},k=e=>e.pid+'/'+e.tid;
 for(const e of ev)if(e.name==='thread_name')nm[k(e)]=e.args.name;
 console.log('slices > 0.2 s:');ev.filter(e=>e.ph==='X'&&e.dur>2e5).sort((a,b)=>b.dur-a.dur).slice(0,20).forEach(e=>console.log('  '+(e.dur/1e6).toFixed(2)+' s  '+(nm[k(e)]||k(e))+'  '+e.name));
 const st={};ev.filter(e=>e.ph==='B'||e.ph==='E').sort((a,b)=>a.ts-b.ts).forEach(e=>{const q=st[k(e)]=st[k(e)]||[];if(e.ph==='B')q.push(e);else q.pop()});
 const end=ev.reduce((m,e)=>Math.max(m,e.ts||0),0);console.log('open at the end of the trace (thread · slice · open for):');
 for(const t in st)for(const e of st[t])if(end-e.ts>2e5)console.log('  '+(nm[t]||t)+'  '+e.name+'  '+((end-e.ts)/1e6).toFixed(2)+' s');
 const L={};const walk=o=>{if(!o||typeof o!=='object')return;if(Array.isArray(o)){o.forEach(walk);return}
  if(o.layer_quad&&o.draws_content&&o.bounds){const q=o.layer_quad,xs=[q[0],q[2],q[4],q[6]],ys=[q[1],q[3],q[5],q[7]],w=Math.max(...xs)-Math.min(...xs),h=Math.max(...ys)-Math.min(...ys);
   const ts=(o.tilings||[]).map(t=>+(+t.content_scale).toFixed(2));const r={px:w*h,s:Math.round(w)+'×'+Math.round(h)+' px on screen · bounds '+o.bounds.width+'×'+o.bounds.height+' · ideal scale '+(+o.ideal_contents_scale||0).toFixed(2)+' · tilings at '+(ts.join(',')||'-')+(o.debug_info&&o.debug_info.compositing_reasons?' · '+o.debug_info.compositing_reasons.join('; '):'')+(o.debug_info&&o.debug_info.layer_name?' · '+o.debug_info.layer_name:'')};
   if(!L[o.layer_id]||L[o.layer_id].px<r.px)L[o.layer_id]=r}
  for(const v in o)walk(o[v])};
 let n=0;for(const e of ev)if(e.name==='LayerTreeHostImpl:snapshot'){n++;walk(e.args)}
 console.log('layers, largest on-screen extent over '+n+' snapshots (millions of px on screen, or tilings far from the ideal scale = the layer the compositor chokes on):');
 Object.keys(L).sort((a,b)=>L[b].px-L[a].px).slice(0,8).forEach(i=>console.log('  layer '+i+'  '+L[i].s))}
const URL1=E.URL||'http://localhost:8000/?nounload#pt=16.24589,48.00721;pn=position;full;trees=h;sight;at=5861,1320,4000';
// KX=a,b → ?kx=a,b: the page's switch registry (ne_glyph_kx.js; tr = no transitions in the map, an = no animations, wc = no will-change,
// ap = tree canvas off, flt = no filters …). A stall that a switch cures is named by it. PARAMS=trace&dbg adds any other page flag.
const addQ=(u,q)=>{if(!q)return u;const i=u.indexOf('#'),a=i<0?u:u.slice(0,i),h=i<0?'':u.slice(i);return a+(a.indexOf('?')<0?'?':'&')+q+h};
const URL0=addQ(addQ(URL1,E.KX?'kx='+E.KX:''),E.PARAMS||'');
const V=/^(\d+)x(\d+)@([\d.]+)$/.exec(E.VIEW||(E.DESKTOP?'1280x800@1':'390x780@2'))||[0,390,780,2],PORT=+(E.PORT||9334),CHROME=E.CHROME||'/headless-shell/headless-shell';
const STALL=+(E.STALL||3),MAXS=+(E.MAXS||900),QUIET=!!E.QUIET;
const sleep=ms=>new Promise(r=>setTimeout(r,ms));
// the switches the agent browser tool starts Chromium with — a harness artefact must reproduce here
const BASE=['--headless','--no-sandbox','--disable-dev-shm-usage','--disable-background-timer-throttling','--disable-backgrounding-occluded-windows','--disable-renderer-backgrounding','--disable-hang-monitor','--disable-ipc-flooding-protection','--hide-scrollbars','--mute-audio','--force-color-profile=srgb','--no-first-run'];

// minimal RFC 6455 client (as in glyph_touch_probe.js)
function wsConnect(u){return new Promise((res,rej)=>{const m=/^ws:\/\/([^:/]+):(\d+)(\/.*)$/.exec(u),s=net.connect(+m[2],m[1]),key=crypto.randomBytes(16).toString('base64');
 let buf=Buffer.alloc(0),open=false,parts=[];const ws={onmessage:null,send(t){const p=Buffer.from(t),n=p.length,mask=crypto.randomBytes(4);let h;
   if(n<126)h=Buffer.from([0x81,0x80|n]);else if(n<65536){h=Buffer.alloc(4);h[0]=0x81;h[1]=0x80|126;h.writeUInt16BE(n,2)}else{h=Buffer.alloc(10);h[0]=0x81;h[1]=0x80|127;h.writeBigUInt64BE(BigInt(n),2)}
   const q=Buffer.alloc(n);for(let i=0;i<n;i++)q[i]=p[i]^mask[i&3];s.write(Buffer.concat([h,mask,q]))},close(){s.destroy()}};
 s.on('connect',()=>s.write('GET '+m[3]+' HTTP/1.1\r\nHost: '+m[1]+':'+m[2]+'\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: '+key+'\r\nSec-WebSocket-Version: 13\r\n\r\n'));
 s.on('error',rej);
 s.on('data',d=>{buf=Buffer.concat([buf,d]);
  if(!open){const i=buf.indexOf('\r\n\r\n');if(i<0)return;if(!/^HTTP\/1\.1 101/.test(buf.toString('latin1',0,i))){rej(new Error('no upgrade'));return}buf=buf.subarray(i+4);open=true;res(ws)}
  for(;;){if(buf.length<2)return;let n=buf[1]&127,o=2;if(n===126){if(buf.length<4)return;n=buf.readUInt16BE(2);o=4}else if(n===127){if(buf.length<10)return;n=Number(buf.readBigUInt64BE(2));o=10}
   if(buf.length<o+n)return;const fin=buf[0]&0x80,op=buf[0]&15,pl=buf.subarray(o,o+n);buf=buf.subarray(o+n);
   if(op===8){s.destroy();return}if(op===9||op===10)continue;parts.push(pl);if(fin){const t=Buffer.concat(parts).toString();parts=[];if(ws.onmessage)ws.onmessage(t)}}})})}

/* in the page: a frame meter (frames per second, with the hash) and the scenario's helpers */
const PRE=`(async()=>{const G=window.neGlyph,sl=ms=>new Promise(r=>setTimeout(r,ms));let f=0,last=0;const tick=()=>{f++;requestAnimationFrame(tick)};requestAnimationFrame(tick);
 const P=window.__probe={log:[],r:'run',out:null,t0:performance.now()};setInterval(()=>{P.log.push([f-last,location.hash]);last=f},1000);
 const go=async(h,ms)=>{await Promise.race([G.go(h),sl(ms||8000)]);return await Promise.race([G.settled(ms||15000),sl(ms||15000)])};
 const m=await import('/api/v1/ne/glyph/soak.js?'+Date.now());
 P.diag=()=>{const s=G.state(),o={};for(const k in s)if(k!=='tiles'&&k!=='avail'&&k!=='overlays')o[k]=s[k];const L=G.log();
  return JSON.stringify({state:o,pending:s.tiles.filter(t=>!t.ok).map(t=>t.v+'/'+t.k).slice(0,8),errors:L.errors.slice(-3),dbg:L.dbg.slice(-8),svg:document.querySelector('svg.glyph').getAttribute('class'),main:document.querySelector('.glyph-main').className,
   anims:document.getAnimations().map(a=>{const t=a.effect&&a.effect.target;return(a.animationName||a.transitionProperty||'?')+' '+a.playState+' '+(t?t.tagName.toLowerCase()+'.'+String(t.getAttribute('class')||'').replace(/ /g,'.'):'')}).slice(0,24)})};
 (async()=>{try{P.out=await (SCEN)}catch(e){P.out='ERROR '+(e&&e.stack||e)}P.r='done'})();return 'started'})()`;

(async()=>{
 const prof=fs.mkdtempSync(path.join(os.tmpdir(),'glyph-soak-'));
 /* detached = its own process group, killed as a group: SIGKILL on the browser process alone leaves a renderer whose compositor spins (a stalled run!) behind at 100 % of a core — and every later run on this machine is measured beside it */
 const ch=spawn(CHROME,BASE.concat((E.FLAGS||'').split(/\s+/).filter(Boolean),['--remote-debugging-port='+PORT,'--user-data-dir='+prof,'about:blank']),{stdio:'ignore',detached:true});
 let code=1;const bye=()=>{try{process.kill(-ch.pid,'SIGKILL')}catch(e){}try{ch.kill('SIGKILL')}catch(e){}try{fs.rmSync(prof,{recursive:true,force:true})}catch(e){}process.exit(code)};
 process.on('SIGINT',bye);process.on('SIGTERM',bye);
 try{
  let t;for(let i=0;i<60&&!t;i++){try{t=(await(await fetch('http://127.0.0.1:'+PORT+'/json')).json()).find(x=>x.type==='page')}catch(e){}if(!t)await sleep(250)}
  if(!t)throw new Error('no browser on port '+PORT);
  const ws=await wsConnect(t.webSocketDebuggerUrl);let id=0;const pend={},evs={};
  ws.onmessage=m=>{const d=JSON.parse(m);if(d.id&&pend[d.id]){pend[d.id](d);delete pend[d.id]}else if(d.method&&evs[d.method])evs[d.method](d.params)};
  const send=(method,params={},to=8000)=>new Promise(res=>{const i=++id;pend[i]=res;ws.send(JSON.stringify({id:i,method,params}));setTimeout(()=>{if(pend[i]){delete pend[i];res({timeout:method})}},to)});
  const ev=async(e,to)=>{const r=await send('Runtime.evaluate',{expression:e,returnByValue:true,awaitPromise:true},to||8000);return r.timeout?'TIMEOUT':(r.result&&r.result.result?r.result.result.value:undefined)};
  await send('Emulation.setDeviceMetricsOverride',{width:+V[1],height:+V[2],deviceScaleFactor:+V[3],mobile:!E.DESKTOP});
  if(!E.DESKTOP)await send('Emulation.setTouchEmulationEnabled',{enabled:true,maxTouchPoints:5});
  if(+E.CPU>1)await send('Emulation.setCPUThrottlingRate',{rate:+E.CPU});
  await send('Page.enable');await send('Page.navigate',{url:URL0+(URL0.indexOf('?')<0?'?':'')});
  let up=false;for(let i=0;i<60&&!up;i++){await sleep(500);up=await ev("!!(window.neGlyph&&document.querySelector('svg.glyph'))")===true}
  if(!up)throw new Error('no glyph on '+URL0+' (after a deploy the first GET / takes ~40 s)');
  await ev("window.neGlyph.settled(8000).then(()=>1)",12000);
  const SC=scen!=null?'(async()=>{'+scen+'\n})()':'m.run('+JSON.stringify(opts)+')';
  console.log('probe '+V[1]+'x'+V[2]+'@'+V[3]+(E.DESKTOP?' desktop':' phone')+(E.FLAGS?' flags '+E.FLAGS:'')+' · '+(scen!=null?'scenario':'run('+JSON.stringify(opts)+')'));
  /* TRACE: recorded from the scenario's first step to the stall (or the end) — the compositor thread cannot answer once it spins, so what it was entering is only in a trace that was already running; keep the scenario short */
  const chunks=[];let traceOn=false;const traceEnd=async()=>{if(!traceOn)return;traceOn=false;let done;const fin=new Promise(r=>done=r);evs['Tracing.tracingComplete']=()=>done();await sleep(1500);await send('Tracing.end');await Promise.race([fin,sleep(20000)]);fs.writeFileSync(E.TRACE,JSON.stringify({traceEvents:chunks}));console.log(' trace: '+E.TRACE+' ('+chunks.length+' events) — scripts/glyph_soak_probe.js --trace '+E.TRACE+' names what the compositor was in')};
  if(E.TRACE){evs['Tracing.dataCollected']=p=>{for(const e of p.value)chunks.push(e)};await send('Tracing.start',{categories:'cc,viz,gpu,benchmark,toplevel,blink,disabled-by-default-cc.debug,disabled-by-default-cc.debug.picture,disabled-by-default-cc.debug.display_items',transferMode:'ReportEvents'});traceOn=true}
  const st=await ev(PRE.replace('(SCEN)',()=>SC),20000);if(st!=='started')throw new Error('could not start: '+st);
  /* layers: CDP LayerTree — what the compositor really holds, biggest first */
  const layers=async()=>{let L=null;evs['LayerTree.layerTreeDidChange']=p=>{if(p.layers)L=p.layers};await send('LayerTree.enable',{},3000);for(let i=0;i<10&&!L;i++)await sleep(200);await send('LayerTree.disable',{},2000);delete evs['LayerTree.layerTreeDidChange'];
   if(!L)return'   (no layer tree — the compositor does not answer)';const out=[];let px=0;for(const l of L){px+=l.width*l.height}
   const top=L.slice().sort((a,b)=>b.width*b.height-a.width*a.height).slice(0,8);
   for(const l of top){let who='';if(l.backendNodeId){const d=await send('DOM.describeNode',{backendNodeId:l.backendNodeId},2000);const n=d.result&&d.result.node;if(n){const at=n.attributes||[],ci=at.indexOf('class');who=n.nodeName.toLowerCase()+(ci>=0?'.'+at[ci+1].replace(/ /g,'.'):'')}}
    out.push('   '+String(Math.round(l.width))+'×'+Math.round(l.height)+' css px  '+(who||'(no node)')+(l.transform?'  matrix a='+(+l.transform[0]).toFixed(2):'')+(l.drawsContent?'':'  (no content)'))}
   return'   '+L.length+' layers, '+(px*V[3]*V[3]*4/1048576).toFixed(0)+' MB if all were rastered at device scale\n'+out.join('\n')};
  const threads=()=>{try{const kids={};execSync('ps -eo pid=,ppid=').toString().split('\n').forEach(l=>{const m=l.trim().split(/\s+/);if(m[1])(kids[m[1]]=kids[m[1]]||[]).push(m[0])});const all=[],walk=p=>{all.push(p);(kids[p]||[]).forEach(walk)};walk(String(ch.pid));
    const o=execSync('top -H -b -n 2 -d 1 -p '+all.slice(0,20).join(',')+' | awk \'/^top/{n++} n==2 && $1 ~ /^[0-9]+$/ && $9+0>15 {print "   " $9 "% cpu  " $12 " " $13 "  (tid " $1 ")"}\'').toString().trimEnd();return o||'   (no thread above 15 % cpu)'}catch(e){return'   (top failed: '+e.message.split('\n')[0]+')'}};
  /* LAYERS=1: the layer tree watched through the whole scenario — the largest extent each node's layer ever had, in CSS px on screen. Deterministic where a stall is a rate: a layer of 100 000s of px IS the fault, whether or not this run stalled on it */
  const lmax={};if(E.LAYERS){evs['LayerTree.layerTreeDidChange']=p=>{for(const l of p.layers||[]){const a=l.transform?Math.abs(+l.transform[0])||1:1,w=l.width*a,h=l.height*(l.transform?Math.abs(+l.transform[5])||1:1),k=(l.backendNodeId||0)+'/'+l.layerId;if(!lmax[k]){lmax[k]={w,h,a,why:''};if(w*h>4e6)send('LayerTree.compositingReasons',{layerId:l.layerId},2000).then(r=>{if(r.result)lmax[k].why=(r.result.compositingReasonIds||r.result.compositingReasons||[]).join(',')})}else if(w*h>lmax[k].w*lmax[k].h){lmax[k].w=w;lmax[k].h=h;lmax[k].a=a}}};await send('LayerTree.enable',{},3000)}
  const layersSeen=async()=>{const ks=Object.keys(lmax).sort((x,y)=>lmax[y].w*lmax[y].h-lmax[x].w*lmax[x].h).slice(0,10),out=[];for(const k of ks){let who='(no node)';if(parseInt(k)){const d=await send('DOM.describeNode',{backendNodeId:parseInt(k)},2000);const n=d.result&&d.result.node;if(n){const at=n.attributes||[],ci=at.indexOf('class');who=n.nodeName.toLowerCase()+(ci>=0?'.'+at[ci+1].replace(/ /g,'.'):'')}else who='(node gone)'}out.push('   '+String(Math.round(lmax[k].w)).padStart(9)+' × '+String(Math.round(lmax[k].h)).padEnd(9)+' px  scale '+lmax[k].a.toFixed(1)+'  '+who+(lmax[k].why?'  ['+lmax[k].why+']':''))}return out.join('\n')};
  let seen=0,line='',lineHash='',zero=0,stalls=[],inStall=false,t0=Date.now(),sec=0;
  const flush=()=>{if(line&&!QUIET)console.log(String(sec-line.length).padStart(4)+'s '+line.padEnd(10)+' '+lineHash.slice(0,90));line=''};
  for(;;){
   await sleep(1000);const raw=await ev("JSON.stringify([window.__probe.r,window.__probe.log.slice("+seen+")])",5000);
   if(raw==='TIMEOUT'||raw==null){console.log('   (page does not answer an eval — main thread blocked?)');if((Date.now()-t0)/1000>MAXS)break;continue}
   const [r,rows]=JSON.parse(raw);seen+=rows.length;
   for(const [n,h] of rows){sec++;line+=String(Math.min(9,Math.floor(n/6)));lineHash=h;zero=n<2?zero+1:0;
    if(inStall&&n>=2){inStall=false;stalls[stalls.length-1].s=sec-stalls[stalls.length-1].at;flush();console.log('   frames back after '+stalls[stalls.length-1].s+' s')}
    if(line.length>=10)flush()}
   if(zero>=STALL&&!inStall){inStall=true;flush();stalls.push({at:sec-zero,hash:lineHash,s:null});
    console.log('\nSTALL — no animation frame for '+zero+' s, from '+(sec-zero)+' s, at '+lineHash);
    console.log(' page:\n   '+String(await ev('window.__probe.diag()',5000)).replace(/,"(pending|errors|dbg|svg|main|anims)":/g,'\n   "$1":'));
    console.log(' threads:\n'+threads());
    if(E.TRACE)await traceEnd();
    console.log(' layers:\n'+await layers());
    if((E.ONSTALL||'exit')==='exit'){code=2;break}}
   if(r==='done'){flush();break}
   if((Date.now()-t0)/1000>MAXS){flush();console.log('MAXS '+MAXS+' s reached');break}
  }
  await traceEnd();
  if(E.LAYERS&&code!==2)console.log(' layers seen (largest extent per node over the run):\n'+await layersSeen());
  const out=await ev("(function(){var o=window.__probe.out;return typeof o==='string'?o:JSON.stringify(o)})()",5000);
  if(code!==2||out)console.log('\n'+(out==null?'(no result yet)':out));
  if(stalls.length)console.log('\nstalls: '+stalls.map(s=>s.at+' s'+(s.s?' for '+s.s+' s':' (still on)')+' at '+s.hash.slice(0,60)).join(' · '));
  if(code!==2)code=(stalls.length?2:/(^|\n)(FAIL|ERROR)|\bFAIL \d|^glyph soak FAIL/.test(String(out))?1:0);
 }catch(e){console.log('ERROR '+(e&&e.message||e))}
 bye();
})();
