#!/usr/bin/env node
// glyph_pan_probe.js — is a PAN fluid on a slow phone? (docs/ne-glyph.md §Pan budget)
//
// An emulated phone (384×721 @2.8, CPU ×CPU) opens each view, waits until it is settled, then drags the map with
// REAL touches (CDP Input.dispatchTouchEvent) N times, alternating direction, and watches the main thread from
// the first touch until WAIT ms after the finger lifts. Per pan: the worst gap between two animation frames
// while the finger is down (`drag`) and after it lifted (`after`), the long tasks (count / sum / worst), frames.
// Exit 0 = no frame gap above GAP ms in any pan of any view, no JS error.
//
//   node scripts/glyph_pan_probe.js [url ...]     default: the wide national view, plain and with a filter
//   env CHROME, PORT (9336), CPU (4; 6 = a slow phone), N (6 pans), WAIT (2500 ms watched after a pan),
//       GAP (120 ms), NET=ms,kB/s, PROF=n (CPU profile of the pans: top n by self time and by total time,
//       ms as throttled), SETTLE (ms, cap of the wait for a settled view, 60000)
const {spawn}=require('child_process'),net=require('net'),crypto=require('crypto'),os=require('os'),fs=require('fs'),path=require('path');
const PORT=+(process.env.PORT||9336),CHROME=process.env.CHROME||'/headless-shell/headless-shell';
const sleep=ms=>new Promise(r=>setTimeout(r,ms));
const CPU=+(process.env.CPU||4),N=+(process.env.N||6),WAIT=+(process.env.WAIT||2500),GAP=+(process.env.GAP||120),SETTLE=+(process.env.SETTLE||60000);
const B=process.env.BASE||'http://localhost:8000';
const urls=process.argv.slice(2).length?process.argv.slice(2):[
 B+'/?nounload#v=obs;full;trees;relief;at=741,2406,9.3;min',
 B+'/?nounload#v=obs;full;trees;relief;f=ht=40..55,sl%3E=26.6,as=s;screen;at=741,2406,9.3;min'];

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

(async()=>{
 const dir=fs.mkdtempSync(path.join(os.tmpdir(),'glyph-pan-'));
 const ch=spawn(CHROME,['--remote-debugging-port='+PORT,'--no-sandbox','--user-data-dir='+dir,'--touch-events=enabled','about:blank'],{stdio:'ignore'});
 let code=1;const bye=()=>{try{ch.kill()}catch(e){}try{fs.rmSync(dir,{recursive:true,force:true})}catch(e){}process.exit(code)};
 try{
  let t;for(let i=0;i<60&&!t;i++){try{t=(await(await fetch('http://127.0.0.1:'+PORT+'/json')).json()).find(x=>x.type==='page')}catch(e){}if(!t)await sleep(250)}
  if(!t)throw new Error('no browser on port '+PORT);
  const ws=await wsConnect(t.webSocketDebuggerUrl);let id=0;const pend={};
  ws.onmessage=m=>{const d=JSON.parse(m);if(d.id&&pend[d.id]){pend[d.id](d);delete pend[d.id]}};
  const send=(method,params={},to=20000)=>new Promise(res=>{const i=++id;pend[i]=res;ws.send(JSON.stringify({id:i,method,params}));setTimeout(()=>{if(pend[i]){delete pend[i];res({timeout:method})}},to)});
  const ev=async(e,to)=>{const r=await send('Runtime.evaluate',{expression:e,returnByValue:true,awaitPromise:true},to||20000);return r.timeout?'TIMEOUT':(r.result&&r.result.result?r.result.result.value:undefined)};
  await send('Emulation.setDeviceMetricsOverride',{width:384,height:721,deviceScaleFactor:2.8125,mobile:true});
  await send('Emulation.setTouchEmulationEnabled',{enabled:true,maxTouchPoints:5});
  await send('Emulation.setUserAgentOverride',{userAgent:'Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0.0.0 Mobile Safari/537.36'});
  await send('Page.enable');await send('Network.enable');
  if(process.env.NET){const n=process.env.NET.split(',');await send('Network.emulateNetworkConditions',{offline:false,latency:+n[0]||0,downloadThroughput:(+n[1]||0)*1000||-1,uploadThroughput:-1})}
  await send('Emulation.setCPUThrottlingRate',{rate:CPU});
  const T=(type,pts)=>send('Input.dispatchTouchEvent',{type,touchPoints:pts.map((p,i)=>({x:p[0],y:p[1],id:i,radiusX:22,radiusY:22,force:1}))},8000);
  const meter="(function(){if(window.__pm)return;var m=window.__pm={max:0,at:0,n:0,fr:0,last:0,lt:[],t0:performance.now()};try{new PerformanceObserver(function(l){l.getEntries().forEach(function(e){m.lt.push([Math.round(e.startTime-m.t0),Math.round(e.duration)])})}).observe({entryTypes:['longtask']})}catch(e){}(function f(t){if(m.last){var d=t-m.last;if(d>m.max){m.max=d;m.at=m.last-m.t0}if(d>"+GAP+")m.n++}m.last=t;m.fr++;requestAnimationFrame(f)})(performance.now())})()";
  const reset="(function(){var m=window.__pm;m.max=0;m.at=0;m.n=0;m.fr=0;m.lt=[];m.t0=performance.now();m.last=m.t0})()";
  const read="(function(){var m=window.__pm,g=window.neGlyph,s=g.state?g.state():{},n=document.querySelector('.gt-n');return JSON.stringify({gap:Math.round(m.max),at:Math.round(m.at),n:m.n,fr:m.fr,ms:Math.round(performance.now()-m.t0),lt:m.lt,left:s.left,lod:s.lod,z:s.z,note:n?n.textContent.replace(/\\s+/g,' ').trim().slice(0,50):'',imgs:document.querySelectorAll('svg.glyph image').length,nodes:document.querySelectorAll('svg.glyph *').length})})()";
  const profTop=async n=>{const r=await send('Profiler.stop',{},90000),P=r.result&&r.result.profile;if(!P)return;const by={},up={},self={},tot={};P.nodes.forEach(x=>{by[x.id]=x;(x.children||[]).forEach(c=>up[c]=x.id)});
   const nm=x=>(x.callFrame.functionName||'(anon)')+':'+x.callFrame.lineNumber;
   P.samples.forEach((sid,i)=>{const d=(P.timeDeltas[i]||0)/1000,x=by[sid],k=nm(x);if(/^\((idle|program)\)/.test(k))return;const pa=by[up[sid]];self[k+(x.callFrame.lineNumber<0&&pa?'<'+nm(pa):'')]=(self[k+(x.callFrame.lineNumber<0&&pa?'<'+nm(pa):'')]||0)+d;
    const seen={};for(let c=sid;c;c=up[c]){const kk=nm(by[c]);if(!seen[kk]&&by[c].callFrame.lineNumber>=0){seen[kk]=1;tot[kk]=(tot[kk]||0)+d}}});
   const top=o=>Object.entries(o).sort((a,b)=>b[1]-a[1]).slice(0,n).map(e=>e[0]+' '+Math.round(e[1])).join(' · ');
   console.log('   self ms : '+top(self));console.log('   total ms: '+top(tot))};
  let bad=0,worst=0;
  for(const url of urls){
   await send('Page.navigate',{url:'about:blank'});await sleep(300);await send('Page.navigate',{url});
   for(let i=0;i<60;i++){await sleep(500);if(await ev("!!(window.neGlyph&&document.querySelector('svg.glyph'))")===true)break}
   await ev(meter);const t0=Date.now();
   /* settled = nothing pending for 1.5 s in a row */
   for(let q=0;Date.now()-t0<SETTLE;){await sleep(500);const s=JSON.parse(await ev(read)||'{}');q=(s.left===0&&!/loading|left|…|\.\.\./.test(s.note||''))?q+1:0;if(q>=3)break}
   if(process.env.CSS)await ev("(function(){var s=document.createElement('style');s.textContent="+JSON.stringify(process.env.CSS)+";document.head.appendChild(s)})()");/* CSS=…: a rule injected after the load, to bisect what a frame costs to paint */
   if(process.env.JS)console.log('  js → '+await ev(process.env.JS));
   const s0=JSON.parse(await ev(read));console.log('\n'+url.replace(/^[^#]*/,'')+'\n  cpu ×'+CPU+' · settled in '+((Date.now()-t0)/1000).toFixed(1)+' s · z '+s0.z+' lod '+s0.lod+' · '+s0.imgs+' images, '+s0.nodes+' svg nodes');
   if(process.env.PROF){await send('Profiler.enable');await send('Profiler.setSamplingInterval',{interval:500});await send('Profiler.start')}
   for(let k=0;k<N;k++){const dx=(k%2?-1:1)*(k%3===2?120:70),dy=(k%2?-40:40),x=190,y=320;
    if(process.env.JSB)await ev(process.env.JSB);
    const pd=process.env.PROFD&&+process.env.PROFD===k+1;/* PROFD=n: profile the drag of pan n alone (PROF mixes drag and aftermath) */if(pd){await send('Profiler.enable');await send('Profiler.setSamplingInterval',{interval:300});await send('Profiler.start')}
    await ev(reset);await T('touchStart',[[x,y]]);for(let i=1;i<=18;i++){await T('touchMove',[[x+dx*i/18,y+dy*i/18]]);await sleep(16)}
    if(process.env.JSD)console.log('  jsd → '+await ev(process.env.JSD));
    const d=JSON.parse(await ev(read));if(pd)await profTop(34);await T('touchEnd',[]);await ev(reset);await sleep(WAIT);const a=JSON.parse(await ev(read,30000)||'{}');
    const lt=l=>l.length?l.length+'/'+l.reduce((s,e)=>s+e[1],0)+'/'+Math.max.apply(null,l.map(e=>e[1])):'0';
    const g=Math.max(d.gap,a.gap||9999);worst=Math.max(worst,g);if(g>GAP)bad++;
    console.log('  pan '+(k+1)+(g>GAP?' ✗':' ✓')+' drag gap '+String(d.gap).padStart(4)+' ms ('+d.fr+' fr in '+d.ms+' ms, lt '+lt(d.lt)+') · after gap '+String(a.gap).padStart(4)+' ms at +'+a.at+' (gaps>'+GAP+': '+a.n+', '+Math.round(a.fr*1000/a.ms)+' fps, lt '+lt(a.lt)+(a.lt.length?' @'+a.lt.filter(e=>e[1]>=GAP/2).map(e=>e[0]+':'+e[1]).join(','):'')+') left '+a.left+' "'+a.note+'"')}
   if(process.env.PROF)await profTop(+process.env.PROF||12);
   const er=await ev("JSON.stringify(window.neGlyph.log().errors)");if(er!=='[]'){bad++;console.log('  errors',er)}}
  console.log('\n'+(bad?'FAIL':'OK')+' · worst frame gap '+worst+' ms (limit '+GAP+')');code=bad?1:0;
 }catch(e){console.error(String(e&&e.stack||e))}
 bye()})();
