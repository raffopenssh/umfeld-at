#!/usr/bin/env node
// glyph_offline_probe.js — the take-along pack while it LOADS (docs/ne-glyph.md §Take-along, "Probe").
//
// An emulated phone (384×721 @2.8, CPU ×4) opens a link that carries ;offline=WxH and is watched until the
// pack is ready (or SECS pass): every 2 s the pack's state, what the map's status note, the hint and the
// export row say, the longest main-thread gap, long tasks, frames, JS heap; at the end the answers per host
// and status. Exit 0 = pack ready, no main-thread gap > GAP ms (400), frames delivered, the status note
// named the pack while it loaded, the chooser moved nothing, the row never said "waiting for a signal" on a live line, no JS error.
//
//   node scripts/glyph_offline_probe.js [url]      env CHROME, PORT (9335), CPU (4), SECS (240), GAP (400), PAN=1, NET=ms,kB/s,
//                                                  PROF=n (CPU profile of the loading phase, top n self times)
const {spawn}=require('child_process'),net=require('net'),crypto=require('crypto'),os=require('os'),fs=require('fs'),path=require('path');
const PORT=+(process.env.PORT||9335),CHROME=process.env.CHROME||'/headless-shell/headless-shell';
const sleep=ms=>new Promise(r=>setTimeout(r,ms));

// minimal RFC 6455 client: text frames, masking, fragmentation of incoming messages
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

const url=process.argv[2]||'http://localhost:8000/?nounload#v=obs;full;trees;offline=2500x2500;relief;at=741,2406,9.3;min';
const CPU=+(process.env.CPU||4),SECS=+(process.env.SECS||240),GAP=+(process.env.GAP||(process.env.PAN?1000:400)); /* PAN: the wide view's own pan costs ~0.5 s at CPU x4 with or without a pack (measured both) - the limit there only catches a pack that adds to it */
(async()=>{
 const prof=fs.mkdtempSync(path.join(os.tmpdir(),'glyph-ofl-'));
 const ch=spawn(CHROME,['--remote-debugging-port='+PORT,'--no-sandbox','--user-data-dir='+prof,'--touch-events=enabled','about:blank'],{stdio:'ignore'});
 let code=1;const bye=()=>{try{ch.kill()}catch(e){}try{fs.rmSync(prof,{recursive:true,force:true})}catch(e){}process.exit(code)};
 try{
  let t;for(let i=0;i<60&&!t;i++){try{t=(await(await fetch('http://127.0.0.1:'+PORT+'/json')).json()).find(x=>x.type==='page')}catch(e){}if(!t)await sleep(250)}
  const ws=await wsConnect(t.webSocketDebuggerUrl);let id=0;const pend={},by={},rq={};let bytes=0;
  ws.onmessage=m=>{const d=JSON.parse(m);if(d.id&&pend[d.id]){pend[d.id](d);delete pend[d.id]}
   else if(d.method==='Network.responseReceived'){const r=d.params.response;let h='';try{h=new URL(r.url).host}catch(e){}const k=h+' '+r.status;by[k]=(by[k]||0)+1}
   else if(d.method==='Network.loadingFinished')bytes+=d.params.encodedDataLength||0
   else if(d.method==='Network.loadingFailed'){const k='failed '+d.params.errorText;by[k]=(by[k]||0)+1}};
  const send=(method,params={},to=20000)=>new Promise(res=>{const i=++id;pend[i]=res;ws.send(JSON.stringify({id:i,method,params}));setTimeout(()=>{if(pend[i]){delete pend[i];res({timeout:method})}},to)});
  const ev=async(e,to)=>{const r=await send('Runtime.evaluate',{expression:e,returnByValue:true,awaitPromise:true},to||20000);return r.timeout?'TIMEOUT':(r.result&&r.result.result?r.result.result.value:JSON.stringify(r).slice(0,300))};
  await send('Emulation.setDeviceMetricsOverride',{width:384,height:721,deviceScaleFactor:2.8125,mobile:true});
  await send('Emulation.setTouchEmulationEnabled',{enabled:true,maxTouchPoints:5});
  await send('Emulation.setUserAgentOverride',{userAgent:'Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Mobile Safari/537.36'});
  await send('Page.enable');await send('Network.enable');if(process.env.NET){const n=process.env.NET.split(',');/* NET=latency ms,kB/s down */await send('Network.emulateNetworkConditions',{offline:false,latency:+n[0]||0,downloadThroughput:(+n[1]||0)*1000||-1,uploadThroughput:-1})}await send('Emulation.setCPUThrottlingRate',{rate:CPU});await send('Page.navigate',{url});
  for(let i=0;i<60;i++){await sleep(500);if(await ev("!!(window.neGlyph&&document.querySelector('svg.glyph'))")===true)break}
  await ev(`(function(){var M=window.__m={gap:0,last:performance.now(),lt:0,ltn:0,ltmax:0,raf:0};setInterval(function(){var n=performance.now(),g=n-M.last;if(g>M.gap)M.gap=g;M.last=n},50);(function f(){M.raf++;requestAnimationFrame(f)})();try{new PerformanceObserver(function(l){l.getEntries().forEach(function(e){M.lt+=e.duration;M.ltn++;if(e.duration>M.ltmax)M.ltmax=e.duration})}).observe({entryTypes:['longtask']})}catch(e){}})()`);
  const T=(type,pts)=>send('Input.dispatchTouchEvent',{type,touchPoints:pts.map((p,i)=>({x:p[0],y:p[1],id:i,radiusX:22,radiusY:22,force:1}))},6000);
  const pan=async(dx,dy)=>{const x=190,y=300;await T('touchStart',[[x,y]]);for(let i=1;i<=12;i++){await T('touchMove',[[x+dx*i/12,y+dy*i/12]]);await sleep(16)}await T('touchEnd',[])};
  let prof=0;const profTop=async()=>{const r=await send('Profiler.stop',{},60000),P=r.result&&r.result.profile;if(!P)return;const dt={},tot=P.timeDeltas.reduce((a,b)=>a+b,0),self={};P.samples.forEach((n,i)=>{dt[n]=(dt[n]||0)+P.timeDeltas[i]});const par={},nm=n=>n.callFrame.functionName||'(anon:'+n.callFrame.lineNumber+':'+n.callFrame.columnNumber+')';P.nodes.forEach(n=>(n.children||[]).forEach(c=>{par[c]=n}));P.nodes.forEach(n=>{let k=nm(n);/* a native callee is named with its caller */if(n.callFrame.scriptId==='0'&&par[n.id]&&k[0]!=='(')k+='←'+nm(par[n.id])+(par[par[n.id].id]?'←'+nm(par[par[n.id].id]):'');self[k]=(self[k]||0)+(dt[n.id]||0)});console.log('profile (self ms of '+Math.round(tot/1000)+'):',Object.entries(self).sort((a,b)=>b[1]-a[1]).slice(0,+process.env.PROF||25).map(e=>e[0]+' '+Math.round(e[1]/1000)).join(' · '))};
  const t0=Date.now();let maxGap=0,named=0,loadTicks=0,sig=0,st='',rafs=0,last='',errs=[],ltSum=0;
  for(let k=0;(Date.now()-t0)/1000<SECS;k++){await sleep(2000);if(process.env.PAN&&k%4===3)await pan(k%8===3?60:-60,30);
   const s=await ev(`(function(){var M=window.__m,g=window.neGlyph,o=g.offline(),L=g.log?g.log():{},q=function(s){var e=document.querySelector(s);return e?e.textContent.replace(/\\s+/g,' ').trim():''},n=document.querySelector('.gt-n'),h=document.querySelector('.glyph-hint');var S=g.state?g.state():{};var r={hl:S.left,st:o.st,on:o.on,wish:o.wish,n:o.n,tot:o.total,bad:o.bad,left:o.left,fl:o.inflight,mb:+(o.bytes/1048576).toFixed(1),line:o.line,note:n&&n.classList.contains('n')?q('.gt-n'):'',hint:h&&h.classList.contains('on')?q('.glyph-hint'):'',gap:Math.round(M.gap),lt:Math.round(M.lt),ltmax:Math.round(M.ltmax),raf:M.raf,heap:performance.memory?Math.round(performance.memory.usedJSHeapSize/1048576):0,err:(L.err||[]).slice(-3)};M.gap=0;M.lt=0;M.ltmax=0;M.raf=0;return JSON.stringify(r)})()`,15000);
   let J;try{J=JSON.parse(s)}catch(e){console.log('  eval',String(s).slice(0,200));maxGap=Math.max(maxGap,15000);continue}
   const el=((Date.now()-t0)/1000).toFixed(0).padStart(4);st=J.st;if(J.st==='load'&&loadTicks)maxGap=Math.max(maxGap,J.gap);/* the page's own first load is not the pack's */rafs+=J.raf;ltSum+=J.lt;if(J.err.length)errs=J.err;
   if(process.env.PROF&&J.st==='load'&&!prof){prof=1;await send('Profiler.enable');await send('Profiler.start')}if(prof===1&&J.st!=='load'){prof=2;await profTop()}
   if(J.st==='load'){loadTicks++;if(/offline|area|keeping/i.test(J.note+' '+J.hint))named++;if(/waiting for a signal/.test(J.line))sig++}
   const txt=`${J.st||'-'} hl ${J.hl} ${J.n}/${J.tot} bad ${J.bad} q ${J.left} fl ${J.fl} ${J.mb}MB | gap ${J.gap} lt ${J.lt}/${J.ltmax} raf ${J.raf} heap ${J.heap} | note "${J.note}" | hint "${J.hint}" | row "${J.line}"`;
   if(txt!==last)console.log(el+'s',txt);last=txt;if(J.on&&J.st!=='load'&&k>3)break}
  /* the chooser never moves the view: far out it asks for a zoom (keep waits, no row in the menu for a tab without an area), close in the frame is the map as it is */
  const pickAt=async(z)=>{await ev(`(function(){var g=window.neGlyph,s=g.state().vb;return g.go(location.hash.replace(/;at=[^;]*/,'')+';at='+(s[0]+s[2]/2).toFixed(0)+','+(s[1]+s[3]/2).toFixed(0)+',${z}')})()`);await sleep(3500);
   return JSON.parse(await ev(`(async function(){var g=window.neGlyph,fig=document.querySelector('figure.glyph'),z0=g.state().z,fs0=fig.classList.contains('fs'),fit=g.offline().fit;g.offline('pick');await new Promise(r=>setTimeout(r,900));var o=g.offline(),p=o.pick||{},f=document.querySelector('.glyph-ofp .f'),fr=f?f.getBoundingClientRect():{width:0},z1=g.state().z,fs1=fig.classList.contains('fs');g.offline('keep');await new Promise(r=>setTimeout(r,200));var kept=!g.offline().pick;g.offline('cancel');await new Promise(r=>setTimeout(r,300));return JSON.stringify({fit:fit,no:!!p.no,text:p.text||'',fw:Math.round(fr.width),moved:Math.abs(z1-z0)>z0*.001||fs0!==fs1||Math.abs(g.state().z-z0)>z0*.001,kept:kept})})()`,15000))};
  const far=await pickAt(9.3),near=await pickAt(1500);console.log('chooser far ',JSON.stringify(far));console.log('chooser near',JSON.stringify(near));
  const cf=[];if(far.fit||!far.no||far.kept)cf.push('chooser far out: must ask for a zoom and not keep');if(!near.fit||near.no||!near.kept||near.fw<100)cf.push('chooser close in: must frame the map and keep');if(far.moved||near.moved)cf.push('chooser moved the view');
  console.log('answers',JSON.stringify(by),'wire',(bytes/1048576).toFixed(1)+' MB');
  const fails=cf.slice();if(st!=='ready')fails.push('pack '+(st||'not started'));if(maxGap>GAP)fails.push('main-thread gap '+maxGap+' ms');if(!rafs)fails.push('no frames');if(loadTicks&&named<loadTicks*.9)fails.push('status named the pack in '+named+' of '+loadTicks+' samples');if(sig)fails.push('"waiting for a signal" on a live line ×'+sig);if(errs.length)fails.push('js '+JSON.stringify(errs));
  console.log(fails.length?'FAIL '+fails.join(' · '):'OK','· wall',((Date.now()-t0)/1000).toFixed(0)+'s','long tasks',Math.round(ltSum)+' ms','max gap',maxGap);code=fails.length?1:0;
 }catch(e){console.error(e)}bye()})();
