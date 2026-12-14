// harness for the page's tile queue (hiGo, ne_glyph.go) — TestGlyphTileQueueJS pastes the block at the marker below.
// Virtual clock: a view of cold tiles takes a minute of server time and no time here.
'use strict';
const realImmediate = setImmediate;
let NOW = 1e6, seq = 0, timers = [];
globalThis.setTimeout = (fn, ms) => { const id = ++seq; timers.push({ id, at: NOW + Math.max(0, ms || 0), fn }); return id; };
globalThis.clearTimeout = id => { timers = timers.filter(t => t.id !== id); };
Date.now = () => NOW;
Object.defineProperty(globalThis, 'performance', { value: { now: () => NOW }, configurable: true });
Object.defineProperty(globalThis, 'navigator', { value: { onLine: true }, configurable: true });
const flush = () => new Promise(r => realImmediate(r));
async function run(until, stop) { // advance timers until `until` ms have passed or stop() is true
  const end = NOW + until;
  for (;;) {
    await flush();
    if (stop && stop()) return true;
    timers.sort((a, b) => a.at - b.at || a.id - b.id);
    if (!timers.length || timers[0].at > end) { NOW = end; await flush(); return !!(stop && stop()); }
    const t = timers.shift(); NOW = Math.max(NOW, t.at); t.fn();
  }
}
function assert(c, m) { if (!c) { console.log('FAIL: ' + m); process.exit(1); } }

// what the block reads from the page
var KX = { on: () => false }, NET_POST = 30000, NB_N = 4, nb = {};
var sig = { aborted: false, ls: [], addEventListener(_, f) { this.ls.push(f); } };
var hi = { on: true, tiles: {}, a: { signal: sig } }, vb = { x: 0, y: 0, w: 10, h: 9 };
function hiLOD() { return 2; } function hiDS() { return 4; } function tlStr() { return ''; }
function fltKey(tk) { return 'flt/' + tk; } function treeKey(tk) { return 'tree/' + tk; }
function netAbortErr() { var x = new Error('aborted'); x.name = 'AbortError'; return x; }
function hiWant() { var o = []; for (var k in grid) { var t = grid[k]; if (t.x < vb.x + vb.w && t.x + 1 > vb.x && t.y < vb.y + vb.h && t.y + 1 > vb.y) o.push(t); } return o; }
var grid = {};
for (let i = 0; i < 10; i++) for (let j = 0; j < 9; j++) grid['2:' + i + '/' + j] = { k: '2:' + i + '/' + j, lod: 2, i, j, x: i, y: j, w: 1, h: 1 };

/*QUEUE*/

// the server: cached → at once; else a bounded share of a 2-slot render queue, the rest 429 busy
const K = 16, RENDER = 500, RTT = 30, DEADLINE = 20000;
let cached = {}, queue = [], busy = 0, asked = {}, stats;
function reset() { cached = {}; queue = []; busy = 0; asked = {}; stats = { req: 0, bounce: 0, render: 0, maxWait: 0, timeout: 0, out: 0, peakOut: 0, plain429: 0 }; }
function resp(status, h) { return { status, ok: status >= 200 && status < 300, headers: { get: n => (h || {})[n] || null } }; }
function pumpSrv() { while (busy < 2 && queue.length) { const q = queue.shift(); if (q.dead) continue; busy++; setTimeout(() => { busy--; cached[q.id] = 1; stats.render++; q.done(); pumpSrv(); }, RENDER); } }
function serverAsk(id, mode) {
  stats.req++; stats.out++; stats.peakOut = Math.max(stats.peakOut, stats.out); asked[id] = (asked[id] || 0) + 1;
  const t0 = NOW;
  return new Promise((res, rej) => {
    const fin = r => { stats.out--; stats.maxWait = Math.max(stats.maxWait, NOW - t0); res(r); };
    if (mode === 'limit') { stats.plain429++; setTimeout(() => fin(resp(429, { 'Retry-After': '3' })), RTT); return; }
    if (cached[id]) { setTimeout(() => fin(resp(200)), RTT); return; }
    if (queue.filter(q => !q.dead).length + busy >= K) { stats.bounce++; setTimeout(() => fin(resp(429, { 'X-NE-Busy': String(K), 'Retry-After': '1' })), RTT); return; }
    const q = { id, dead: false, done: () => { clearTimeout(T); fin(resp(200)); } };
    const T = setTimeout(() => { q.dead = true; stats.out--; stats.timeout++; rej(new TypeError('timeout')); }, DEADLINE);
    queue.push(q); pumpSrv();
  });
}
function view(layers) { // what hiTile does: an entry + an ask per tile and layer, centre first
  const out = { ok: 0, skip: 0, fail: 0, abort: 0, at: {}, n: 0 };
  const cx = vb.x + vb.w / 2, cy = vb.y + vb.h / 2;
  hiWant().sort((a, b) => Math.hypot(a.x + .5 - cx, a.y + .5 - cy) - Math.hypot(b.x + .5 - cx, b.y + .5 - cy)).forEach(t => layers.forEach(v => {
    const key = v + '/' + t.k; if (hi.tiles[key]) return;
    const e = hi.tiles[key] = { t, v, ds: 4, ok: false, on: true }; out.n++;
    hiGo(() => serverAsk(key), { e, key, sg: sig }).then(r => { if (r.ok) { e.ok = true; out.ok++; out.at[key] = NOW; } else { out.fail++; delete hi.tiles[key]; } },
      x => { delete hi.tiles[key]; if (x.name === 'HgSkip') out.skip++; else if (x.name === 'AbortError') out.abort++; else out.fail++; });
  }));
  return out;
}

(async () => {
  // pure parts
  let b = hgBusy('16', '1', 1, 1000, 0); assert(b.k === 16 && b.due === 2000, 'busy → wait here ' + JSON.stringify(b));
  b = hgBusy('999', '60', 1, 0, 0); assert(b.k === 64 && b.due === 5000, 'busy clamps ' + JSON.stringify(b));
  b = hgBusy(null, '3', 1, 0, 0); assert(b.hold === 3000 && !b.due, 'a rate limit holds the queue ' + JSON.stringify(b));
  b = hgBusy(null, '3600', 1, 0, 0); assert(b.hold === 10000, 'hold is bounded');
  b = hgBusy('16', '1', HG_BOUNCE + 1, 0, 0); assert(!b.due && !b.hold, 'a tile bounced for ever becomes the caller\'s failure');
  const L = [{ due: 0, o: { e: { t: { x: 9, y: 9, w: 1, h: 1 } } } }, { due: 50, o: { e: { t: { x: 5, y: 5, w: 1, h: 1 } } } }, { due: 0, o: { e: { t: { x: 4, y: 4, w: 1, h: 1 } } } }];
  assert(hgPick(L, 10, 5.5, 5.5) === 2 && hgPick(L, 60, 5.5, 5.5) === 1 && hgPick([L[1]], 10, 0, 0) === -1, 'pick: due and nearest the centre');
  assert(hiReviveMs(1) === 15000 && hiReviveMs(2) === 30000 && hiReviveMs(20) === 300000, 'revive back-off');

  // A · the view of 2026-12-13: 90 tiles × 3 layers, a third of them held by the server
  reset(); for (const k in grid) cached['/' + k] = 1;
  let t0 = NOW, v = view(['', 'flt', 'tree']);
  assert(v.n === 270, 'asked ' + v.n);
  await run(1500);
  let warm = 0; for (const k in grid) if (v.at['/' + k] && v.at['/' + k] - t0 <= 1500) warm++;
  assert(warm === 90, 'what the server holds arrives in the first burst: ' + warm + ' of 90');
  assert(await run(120000, () => v.ok + v.fail + v.skip === 270), 'view never finished: ' + JSON.stringify(v, ['ok', 'fail', 'skip']) + JSON.stringify(hgState()));
  const took = NOW - t0, q = hgState();
  assert(v.ok === 270 && !v.fail && !stats.timeout, 'every tile arrives, none fails: ' + JSON.stringify(v, ['ok', 'fail', 'skip']) + JSON.stringify(stats));
  assert(stats.peakOut <= HG_MAX && q.peak <= HG_MAX, 'requests out: ' + stats.peakOut);
  assert(stats.maxWait <= K / 2 * RENDER + 2000, 'no ask waits near the deadline: ' + stats.maxWait);
  assert(took <= 180 / 2 * RENDER * 1.25, 'the queue costs no throughput: ' + took + ' ms for 180 renders');
  assert(stats.req <= 270 * 3, 'bounded re-asking: ' + stats.req + ' requests for 270 tiles');
  assert(!q.out && !q.fresh && !q.waiting, 'queue not empty at the end ' + JSON.stringify(q));
  console.log('A: 270 tiles in ' + Math.round(took / 100) / 10 + ' s · ' + stats.req + ' requests · ' + stats.bounce + ' busy · peak out ' + stats.peakOut + ' · longest wait ' + stats.maxWait + ' ms');

  // order: the bounced tiles come back centre first
  const base = Object.keys(v.at).filter(k => k.startsWith('tree/')).sort((a, b) => v.at[a] - v.at[b]).map(k => grid[k.slice(5)]);
  const dist = t => Math.hypot(t.x + .5 - 5, t.y + .5 - 4.5), early = base.slice(0, 20).reduce((s, t) => s + dist(t), 0) / 20, late = base.slice(-20).reduce((s, t) => s + dist(t), 0) / 20;
  assert(early + 1 < late, 'centre first: ' + early.toFixed(2) + ' then ' + late.toFixed(2));

  // B · the reader pans away mid-load: what is not wanted any more is never asked
  reset(); hi.tiles = {}; v = view(['', 'flt', 'tree']);
  await run(3000);
  vb = { x: 8, y: 0, w: 10, h: 9 }; asked = {};
  await run(120000, () => v.ok + v.fail + v.skip === 270);
  let wrong = Object.keys(asked).filter(k => grid[k.slice(k.indexOf('/') + 1)].x < 7 && asked[k] > 0).length;
  assert(v.skip > 100 && !v.fail && v.ok + v.skip === 270, 'pan: ' + JSON.stringify(v, ['ok', 'fail', 'skip']));
  assert(wrong <= 4, 'tiles off the view asked after the pan: ' + wrong);
  console.log('B: pan after 3 s · ' + v.skip + ' never asked · ' + v.ok + ' arrived');
  vb = { x: 0, y: 0, w: 10, h: 9 };

  // C · a rate limit (429 without busy): the caller gets it, the queue holds
  reset(); hi.tiles = {}; let got = [];
  hiGo(() => serverAsk('x', 'limit')).then(r => got.push(r.status));
  await run(100);
  const t1 = NOW; let started = 0;
  hiGo(() => { started = NOW; return serverAsk('y'); }).then(r => got.push(r.status));
  await run(10000, () => got.length === 2);
  assert(got[0] === 429 && got[1] === 200 && started - t1 >= 2800, 'hold after a rate limit: ' + got + ' started after ' + (started - t1));

  // D · the view is switched off: the waiting asks end as aborts, nothing is sent
  reset(); hi.tiles = {}; v = view(['', 'flt', 'tree']);
  await run(2000); const sent = stats.req;
  sig.aborted = true; hi.on = false; sig.ls.forEach(f => f());
  await run(60000, () => v.ok + v.fail + v.skip + v.abort === 270);
  assert(v.abort > 100 && !v.fail && stats.req - sent <= 2, 'switch-off: ' + JSON.stringify(v, ['ok', 'fail', 'skip', 'abort']) + ' sent after ' + (stats.req - sent));
  const e = hgState(); assert(!e.fresh && !e.waiting && !e.slow, 'lists not empty after switch-off ' + JSON.stringify(e));
  console.log('D: switch-off · ' + v.abort + ' asks ended unasked');
  console.log('QUEUE OK');
  process.exit(0);
})();
