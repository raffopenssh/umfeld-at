/* ne_glyph_soak.js — in-page soak test of the landing glyph (served at /api/v1/ne/glyph/soak.js).
   Runs INSIDE the landing page (needs window.neGlyph). Drives states through share links (the hash
   grammar of llm.txt §7), checks after every step that exactly the right layers are loaded and
   complete (no stuck tile, no stale overlay shown), that server JSON / tiles / cell docs agree with
   each other and with the page, and that a share link restores the state it was minted from.
   Output is ONE short string: a summary line + one line per failure (+ `verbose` lists every ok).

   Invoke from a browser driver on http://localhost:8000/ :
     (await import('/api/v1/ne/glyph/soak.js')).run({rounds:1,spots:2})
   Options: rounds (default 1), spots (KGs per round, default 2), seed (deterministic pick),
            verbose (list ok checks), settle (ms per settle, 20000), relief/subsidy/trees/ortho/roads/locate (bool, default true),
            kgs (explicit KG codes), filter:false skips the filter step. Returns a string; also window.neGlyphSoak.last = full result object.
   Cheaper single calls (same module, docs/ne-glyph.md §soak):
     check('#change;t=2') / check('#kg=63330;change;t=@2026-10-09..2026-10-20;full')  the time window (ne-change.md §6e): strip on, window applied, chg tiles keyed by it
     check('#kg=63330;change;full;relief;z=200')  one state: go → settle → every layer check + JS errors + non-200 fetches, one string
     matrix(kg?, o?)                              every profile × overlay combination (2 × 2⁴ at lod 1, the change/subsidy combos at lod 2
                                                  and 0) by share link through the same layer checks; one line per failing combo
     tile('2/123/478/chg')                        one tile: status, meta, size, sha256 (also {lon,lat,lod,v})
     snap('a') / snap('a', specs)                 store the tiles on screen (or specs) under a name (Cache API, survives reload + restart)
     diff('a') / diff('a', specs)                 re-fetch and compare with the stored ones: status, meta keys, bytes, changed pixels
     stress(kg?, o?)                              long-session path: lod-1 walk past the tile budget (lowered to 24 cost units via neGlyph.keep for the walk), eviction, under-lod hiding,
                                                  decode queue, left=0, no JS error. run() includes it unless {stress:false}.
     jump(kg?, o?)                                zoom-out jumps from deep in with fades running: the page must keep its animation frames (svg.jmp). run() includes it unless {jump:false}.
     ux(o?)                                       the reader-facing features of 2026-12: one result for selection × filter (page = area = unit stats), the where line + ;spots spike map
                                                  (floor, levels, walk, order, labels, hand-over), ;names on the roads button, long counts (Bezirk bar / giant key note),
                                                  export menu links (no key), full screen (×, height scale), links to a note (;note=N; {note:false} skips them). run() includes it unless {ux:false}; {long:false} skips the Bezirk/Land part.
     offline(hash?, o?)                           fail-soft: injects faults via neGlyph.fault ('offline' = every fetch rejects, '5xx' = every
                                                  fetch answers 503, 'peer' = only cross-origin peers 503), interacts (pin, view, pan, trees,
                                                  subsidy), and checks: no uncaught error, no busy button left, the card shows the muted
                                                  offline row, left=0, then lifts the fault and checks the next interaction recovers
                                                  (tiles complete, no offline row). run() includes it unless {offline:false}. */
export async function run(o) {
  o = o || {};
  const G = window.neGlyph;
  if (!G) return 'FAIL no window.neGlyph — run on the landing page /';
  const R = { t0: Date.now(), ok: 0, fail: 0, lines: [], ms: {}, warn: [], states: [], sections: [] };
  let secT = performance.now(); const section = (name) => { const now = performance.now(); R.sections.push([name, Math.round(now - secT)]); secT = now; };
  const seed = o.seed == null ? (Date.now() % 100000) : o.seed;
  const rnd = mulberry(seed);
  const SET = o.settle || 20000;
  let D = null, subUp = false;
  const want = (k, cond, detail) => { if (cond) { R.ok++; if (o.verbose) R.lines.push('ok ' + k); } else { R.fail++; R.lines.push('FAIL ' + k + (detail != null ? ': ' + str(detail) : '')); } return !!cond; };
  const lat = (k, ms) => { (R.ms[k] = R.ms[k] || []).push(ms); };
  const fetchJ = async (u, k) => { const t = performance.now(); const r = await fetch(u, { credentials: 'omit', cache: 'no-cache' }); lat(k || 'json', performance.now() - t); let j = null; try { j = await r.json(); } catch (e) { } return { s: r.status, j, h: r.headers }; };
  const fetchTile = async (lod, i, j, v) => {
    const t = performance.now(); const r = await fetch(`/api/v1/ne/glyph/tile?lod=${lod}&i=${i}&j=${j}${v ? '&v=' + v : ''}`, { credentials: 'omit' }); lat('tile', performance.now() - t);
    const m = parseMeta(r.headers.get('X-NE-Tile') || ''); let png = false, w = 0, h = 0;
    if (r.status === 200) { const b = new Uint8Array(await r.arrayBuffer()); png = b.length > 24 && b[0] === 0x89 && b[1] === 0x50 && b[2] === 0x4e && b[3] === 0x47; if (png) { w = (b[16] << 24 | b[17] << 16 | b[18] << 8 | b[19]) >>> 0; h = (b[20] << 24 | b[21] << 16 | b[22] << 8 | b[23]) >>> 0; } }
    return { s: r.status, m, png, w, h, ct: r.headers.get('Content-Type') };
  };
  const settle = async (extra) => {
    const t = performance.now(); await sleep(200); let s = await G.settled(SET);
    // settled() only waits for tiles; relief and subsidy have their own queues
    const until = Date.now() + SET; while ((s.reliefLeft > 0 || s.orthoLeft > 0 || (s.subsidy && !s.subsidyLoaded && subUp)) && Date.now() < until) { await sleep(150); s = G.state(); }
    if (extra) await sleep(extra);
    lat('settle', performance.now() - t); return G.state();
  };
  const go = async (h) => { const t = performance.now(); await G.go(h); const alive = await framesGuard(want, h); const t1 = performance.now(); let s = await settle(); if (!alive) s = await settle(); lat('go', performance.now() - t); R.states.push([h, Math.round(t1 - t), Math.round(performance.now() - t1)]); return s; };

  /* ── 1. server side: overview JSON, KG index, DOM dots ─────────────────────────── */
  const gj = await fetchJ('/api/v1/ne/glyph', 'glyph');
  if (!want('glyph.200', gj.s === 200 && gj.j && gj.j.cells, gj.s)) return finish();
  D = gj.j; const C = D.cells;
  want('glyph.fields', JSON.stringify(D.fields) === '["x","y","chunks","passes_sum","reports","age_h","observed","change_cells","kg","bands","candidate_cells"]', D.fields);
  /* rows: [x,y] alone = an unheld cell; 10 fields when held; an 11th (candidate_cells) only when > 0 */
  const held = C.filter(c => c[2] > 0).length, unheld = C.filter(c => !(c[2] > 0)).length, obsN = C.filter(c => c[6]).length, chgCells = C.filter(c => c[7] > 0).length, candCells = C.filter(c => c[10] > 0).length, candOnly = C.filter(c => c[10] > 0 && !(c[7] > 0)).length, freshN = C.filter(c => c[2] > 0 && c[5] >= 0 && c[5] < D.fresh_hours).length;
  want('glyph.row shapes', C.every(c => c.length === 2 || c.length === 10 || (c.length === 11 && c[10] > 0)));
  want('glyph.held=cells(chunks>0)', held === D.held, [held, D.held]);
  want('glyph.observed=cells(obs)', obsN === D.observed, [obsN, D.observed]);
  want('glyph.change=cells(change_cells>0)', chgCells === D.change, [chgCells, D.change]);
  want('glyph.candidate=cells(cand>0)', candCells === D.candidate, [candCells, D.candidate]);
  want('glyph.cells in frame', C.every(c => c[0] >= 0 && c[0] <= D.w && c[1] >= 0 && c[1] <= D.h));
  want('glyph.kg idx in range', C.every(c => c.length === 2 || c[8] === -1 || (c[8] >= 0 && c[8] < D.kg_codes.length)));
  want('glyph.kg_codes 5 digits', D.kg_codes.every(k => /^\d{5}$/.test(k)));
  const dots = sel => Array.from(document.querySelectorAll('svg.glyph .dt ' + sel)).reduce((a, p) => a + ((p.getAttribute('d') || '').match(/M/g) || []).length, 0);
  /* the SVG dots were inlined when the page loaded; the JSON is live — compare only when both come from the same build */
  const pageAsOf = (document.body.innerText.match(/as of (\d{4}-\d\d-\d\d \d\d:\d\d UTC)/) || [])[1];
  const sameBuild = !pageAsOf || pageAsOf === D.as_of; if (!sameBuild) R.warn.push(`page as_of ${pageAsOf} ≠ json ${D.as_of} — dom/json dot checks skipped (reload to compare)`);
  const wantDom = (k, c, d) => sameBuild ? want(k, c, d) : null;
  /* dot classes: .e empty · .h held (ink) · .n fresh (a second dot on a held cell) · .o observed · .c change · .ca candidate-only · .ch halo under both */
  const dHeld = dots('.h'), dFresh = dots('.n'), dEmpty = dots('.e'), dObs = dots('.o'), dChg = dots('.c'), dCand = dots('.ca'), dHalo = dots('.ch');
  wantDom('dom.dots held=json', dHeld === held, [dHeld, held]);
  const agedOut = C.filter(c => c[2] > 0 && c[5] >= D.fresh_hours && c[5] < D.fresh_hours + 0.5).length; /* the page's SVG was built up to a memo lifetime before the JSON: cells that crossed the fresh window in between are still fresh dots on the page (a peer burst 6 h ago ages out in one go) */
  wantDom('dom.dots fresh≈json', dFresh >= freshN - Math.max(3, freshN * 0.05) && dFresh <= freshN + Math.max(3, freshN * 0.05) + agedOut, [dFresh, freshN, agedOut]); /* age_h is rounded in the JSON */
  wantDom('dom.dots no halo', dHalo === 0, dHalo); /* 06f50b6: size carries the amount, the halo under confirmed cells is gone — and stays gone */
  wantDom('dom.dots empty=json', dEmpty === unheld, [dEmpty, unheld]);
  wantDom('dom.dots observed=json', dObs === obsN, [dObs, obsN]);
  wantDom('dom.dots change cells=json', dChg === chgCells, [dChg, chgCells]);
  wantDom('dom.dots candidate-only cells=json', dCand === candOnly, [dCand, candOnly]);
  const kj = await fetchJ('/api/v1/ne/glyph/kgs', 'kgs');
  const K = kj.j && kj.j.kgs || [];
  want('kgs.7850', kj.s === 200 && K.length === 7850, [kj.s, K.length]);
  want('kgs.rows', K.every(r => /^\d{5}$/.test(r[0]) && r[4] <= r[6] && r[5] <= r[7] && r[4] >= 0 && r[7] <= D.h + 1 && r[6] <= D.w + 1));
  const kgIdx = new Map(K.map(r => [r[0], r]));
  want('kgs⊇glyph.kg_codes', K.length === 0 || D.kg_codes.every(k => kgIdx.has(k)));
  /* bad input must be rejected, never 500 */
  for (const [u, exp] of [['/api/v1/ne/glyph/tile?lod=9&i=1&j=1', 400], ['/api/v1/ne/glyph/tile?lod=1&i=1&j=1', 404], ['/api/v1/ne/glyph/cell?cell=zz', 400], ['/api/v1/ne/glyph/kg?kg=1', 400], ['/api/v1/ne/glyph/cell?lon=9&lat=9', 200]]) { const r = await fetchJ(u, 'bad'); want('input ' + u.slice(16), r.s === exp, r.s); }
  const sub = await fetchJ('/api/v1/ne/glyph/sub', 'sub'); subUp = sub.s === 200 && sub.j && !!sub.j.bio;
  want('sub.200|peer-down', sub.s === 200 || sub.s === 502 || sub.s === 503 || sub.s === 504, sub.s); if (!subUp) R.warn.push('subsidy peer down (' + sub.s + ') — sub tile checks relaxed');

  section('server');
  /* ── 2. pick spots: KGs that hold cells, plus one change and one observed res-7 cell ── */
  const heldCodes = Array.from(new Set(C.filter(c => c[2] > 0 && c[8] >= 0).map(c => D.kg_codes[c[8]])));
  const pick = (arr) => arr.length ? arr[Math.floor(rnd() * arr.length)] : null;
  const rounds = o.rounds || 1, nSpots = o.spots || 2;
  const chgCell = pick(C.filter(c => c[7] > 0)), obsCell = pick(C.filter(c => c[6] && c[2] > 0));

  /* ── 3. cross-layer: res-7 figures vs full-res tile meta (3×3 lod-2 block covers the res-7 cell) ── */
  const block = async (c, v, key) => { const [lon, lt] = G.lonlat(c[0], c[1]); const i0 = Math.floor(lon / 0.1), j0 = Math.floor(lt / 0.1); let sum = 0, n = 0, bad = 0; for (let di = -1; di <= 1; di++) for (let dj = -1; dj <= 1; dj++) { const t = await fetchTile(2, i0 + di, j0 + dj, v); if (t.s === 200) { n += +t.m.n || 0; sum += key(t.m); if (!t.png) bad++; } else if (t.s !== 404) bad++; } return [sum, n, bad]; };
  if (chgCell) { const [conf, n, bad] = await block(chgCell, 'chg', m => +((m.chg || '0,0').split(',')[0])); want('xlayer.chg res7→lod2 conf>0', conf > 0 && !bad, { cell: chgCell.slice(0, 2), conf, n, bad }); } /* a change tile reports n=0 by design (overlay counts ride in chg=conf,cand) */
  if (obsCell) { const [ob, n, bad] = await block(obsCell, 'obs', m => +m.obs || 0); want('xlayer.obs res7→lod2 obs>0', ob > 0 && n > 0 && !bad, { cell: obsCell.slice(0, 2), ob, n, bad }); }
  /* every view of one tile agrees on the cell count and paints a PNG */
  if (obsCell) { const [lon, lt] = G.lonlat(obsCell[0], obsCell[1]); for (const lod of [0, 1, 2]) { const L = [0.025, 0.01, 0.1][lod], i = Math.floor(lon / L), j = Math.floor(lt / L); const ts = {}; for (const v of ['', 'obs', 'tree', 'chg', 'sub', 'subc']) ts[v] = await fetchTile(lod, i, j, v); const n0 = +ts[''].m.n; const core = v => { const b = (v === '' || v === 'obs') ? 3 : 1; return (ts[v].w - 2 * b) + 'x' + (ts[v].h - 2 * b) }; /* pictures carry a 3-px ring, overlays 1 (neGlyphTileBleedFor): same footprint under the ring */ want(`tile lod${lod} views agree`, ['', 'obs', 'tree', 'chg'].every(v => ts[v].s === 200 && ts[v].png && core(v) === core('')) && ['obs', 'tree'].every(v => +ts[v].m.n === n0) && ['chg', 'sub', 'subc'].every(v => !+ts[v].m.n || +ts[v].m.n >= n0) /* base/obs/tree: held rows; chg/sub/subc: n=0 by design (the page reads n off the base tile; their own counts are chg= and sub=) — parseMeta yields strings, so coerce before the falsy test */ && ts.chg.m.chg !== undefined && ['sub', 'subc'].every(v => ts[v].s !== 200 || ts[v].m.sub !== undefined) && ['sub', 'subc'].every(v => (ts[v].s === 200 && ts[v].png) || (ts[v].s === 204 && ts[v].m.down === '1')), Object.fromEntries(Object.entries(ts).map(([v, t]) => [v || 'base', [t.s, t.m.n, t.w + 'x' + t.h, t.png]]))); } }

  section('xlayer');
  /* ── 4. states per spot, through share links ───────────────────────────────────── */
  const h0 = location.hash;
  for (let r = 0; r < rounds; r++) {
    const codes = o.kgs || Array.from({ length: nSpots }, () => pick(heldCodes));
    for (const kg of codes) {
      const P = 'kg' + kg + ' ';
      const row = kgIdx.get(kg);
      /* overview + card */
      let s = await go(`#kg=${kg};open`);
      want(P + 'sel', s.sel === kg, s.sel); /* full may already be on: a small KG fits deeper than the overview's cap and hiAuto takes over */
      const card = G.card(); want(P + 'card', card.length > 20 && (!row || card.indexOf(row[1]) >= 0), card.slice(0, 60));
      want(P + 'hash kg,open', /(^|#)kg=\d{5}(;|$)/.test(s.hash) && /;open/.test(s.hash), s.hash);
      /* KG outline agrees with the index bbox */
      const kgo = await fetchJ(`/api/v1/ne/glyph/kg?kg=${kg}`, 'kgoutline');
      want(P + 'outline', kgo.s === 200 && kgo.j.d && kgo.j.cells > 0 && (!row || (kgo.j.bbox[0] >= row[4] - 40 && kgo.j.bbox[2] <= row[6] + 40 && kgo.j.bbox[1] >= row[5] - 40 && kgo.j.bbox[3] <= row[7] + 40)), kgo.s === 200 ? { bbox: kgo.j.bbox, idx: row && row.slice(4) } : kgo.s);
      /* declared, full resolution, single cells */
      s = await go(`#kg=${kg};full;z=400`);
      await layers(P + 'declared/400', s, { view: '', lod: 1 });
      /* observed */
      s = await go(`#kg=${kg};v=obs;full;z=400`); await layers(P + 'obs/400', s, { view: 'obs', lod: 1 });
      /* trees on either profile */
      if (o.trees !== false) { s = await go(`#kg=${kg};v=obs;full;trees;z=400`); await layers(P + 'obs+trees/400', s, { view: 'obs', lod: 1, trees: true }); s = await go(`#kg=${kg};full;trees;z=400`); await layers(P + 'declared+trees/400', s, { view: '', lod: 1, trees: true }); }
      /* photo (basemap.at orthophoto under the base, every LOD): default weight, a given weight (hash round trip of ;ortho=), on at lod 2 too */
      if (o.ortho !== false) {
        s = await go(`#kg=${kg};full;ortho;z=400`); await layers(P + 'ortho/400', s, { view: '', lod: 1, ortho: true }); want(P + 'ortho default weight', s.orthoOp === 0.5 && /;ortho(;|$)/.test(s.hash), { op: s.orthoOp, hash: s.hash });
        s = await go(`#kg=${kg};v=obs;change;full;ortho=0.8;z=200`); await layers(P + 'obs+chg+ortho=0.8/200', s, { view: 'obs', change: true, lod: 0, ortho: true }); want(P + 'ortho weight kept', s.orthoOp === 0.8 && /;ortho=0\.8(;|$)/.test(s.hash), { op: s.orthoOp, hash: s.hash });
        const otf = getComputedStyle(document.querySelector('svg.glyph .hi .b')).opacity; want(P + 'ortho fills step back with the slider (obs base .3 × .48 = .144)', Math.abs(+otf - 0.144) < 0.01, otf);
        s = await go(`#kg=${kg};full;ortho;z=20`); await layers(P + 'ortho/20 (coarse level, photo under the wide tiles)', s, { view: '', lod: 2, ortho: true });
        want(P + 'ortho button live at lod 2', !document.querySelector('.gv-ortho').classList.contains('off'), document.querySelector('.gv-ortho').className);
      }
      /* opacity: auto follows the company, a weight by hand stays and travels in the link, a link without one is auto again */
      if (o.ortho !== false && o.trees !== false) {
        s = await go(`#kg=${kg};full;ortho;change;trees;z=400`); want(P + 'auto weights (photo .65, trees 1: the marks came after the photo, the trees last)', s.op.photo === 0.65 && s.op.trees === 1 && !/\.op=/.test(s.hash), { op: s.op, hash: s.hash });
        s = await go(`#kg=${kg};full;ortho;change;trees;trees.op=0.35;z=400`); want(P + 'trees weight by hand kept', s.op.trees === 0.35 && s.opHand.includes('trees') && s.op.photo === 0.65 && /;trees\.op=0\.35(;|$)/.test(s.hash), { op: s.op, hash: s.hash });
        s = await go(`#kg=${kg};full;trees;z=400`); want(P + 'no token = auto again', s.op.trees === 1 && !s.opHand.includes('trees'), { op: s.op, hand: s.opHand });
      }
      /* roads (OSM roads + rail, v=rd tiles, every LOD): default weight, a given weight (hash round trip of ;roads=), at lod 2 without the service ways, under observed + change + photo */
      if (o.roads !== false) {
        s = await go(`#kg=${kg};full;roads;z=400`); await layers(P + 'roads/400', s, { view: '', lod: 1, roads: true }); want(P + 'roads default weight', s.roadsOp === 0.7 && /;roads(;|$)/.test(s.hash), { op: s.roadsOp, hash: s.hash });
        const rg = document.querySelector('svg.glyph .hi .ov-rd'); want(P + 'roads group weighed', !!rg && +rg.style.opacity === 0.7, rg && rg.style.opacity);
        s = await go(`#kg=${kg};v=obs;change;full;roads=0.4;z=200`); await layers(P + 'obs+chg+roads=0.4/200', s, { view: 'obs', change: true, lod: 0, roads: true }); want(P + 'roads weight kept', s.roadsOp === 0.4 && /;roads=0\.4(;|$)/.test(s.hash) && +rg.style.opacity === 0.4, { op: s.roadsOp, hash: s.hash, g: rg.style.opacity });
        const rt = s.tiles.find(t => t.v === 'rd' && t.ok); want(P + 'roads tile meta', !!rt && 'rd' in rt.m && 'km' in rt.m && 'rdc' in rt.m, rt && rt.m); const rtk = s.tiles.find(t => t.v === 'rd' && t.ok && +t.m.km > 0.3 && (+t.m.rdc.split(',')[0] + +t.m.rdc.split(',')[1] + +t.m.rdc.split(',')[2]) > 0); if (rtk) want(P + 'roads remoteness meta (rm 0–100, rmb 4 bands)', 'rm' in rtk.m && +rtk.m.rm >= 0 && +rtk.m.rm <= 100 && (rtk.m.rmb || '').split(',').length === 4, rtk.m);
        s = await go(`#kg=${kg};full;roads;z=20`); await layers(P + 'roads/20 (coarse level: major roads, roads, rail)', s, { view: '', lod: 2, roads: true });
        want(P + 'roads button live at lod 2', !document.querySelector('.gv-rd').classList.contains('off'), document.querySelector('.gv-rd').className);
        s = await go(`#kg=${kg};full;diff;trees;z=20`); await layers(P + 'diff+trees/20 (coarse level: grown marks, trees as the cell sheet)', s, { view: '', lod: 2, diff: true, trees: true });
        want(P + 'trees button live at z 20 (the cell sheet: trees at every zoom)', !document.querySelector('.gv-tree').classList.contains('off') && !!document.querySelector('svg.glyph .hi .ov-trs image'), document.querySelector('.gv-tree').className);
        s = await go(`#kg=${kg};full;trees;z=40`); await layers(P + 'trees/40 (coarse level from HI_TREE: the tree tiles)', s, { view: '', lod: 2, trees: true });
      }
      /* locate (the reader's position, phones/tablets; docs/ne-glyph.md row 'my position'): a fed fix draws the pulsing dot and writes nothing; the second stage pins it as the found point (pt= in the hash, full resolution); off removes the point, the selection and the card; nothing lands in localStorage */
      if (o.locate !== false) {
        s = await go(`#kg=${kg};z=20`); const ll = G.locate().center;
        s = await G.locate({ lon: ll[0], lat: ll[1], acc: 40 }); await sleep(400); const lg = document.querySelector('.glyph-main .glyph-lc'), lb = document.querySelector('.gv-loc');
        want(P + 'locate stage 1 dot, nothing in the hash', !!lg && lg.classList.contains('on') && !lg.classList.contains('pin') && lb.getAttribute('aria-pressed') === 'true' && !/pt=|loc/.test(location.hash) && G.locate().stage === 1, { hash: location.hash, st: G.locate() });
        s = await G.locate(true); { const until = Date.now() + 8000; while (!/pt=/.test(location.hash) && Date.now() < until) await sleep(150); await G.settled(); }
        want(P + 'locate stage 2 pinned as pt= at full resolution', lg.classList.contains('pin') && lb.classList.contains('fix') && /pt=/.test(location.hash) && /;full/.test(location.hash) && /,4000(;|$)/.test(location.hash) && G.locate().stage === 2, { hash: location.hash, st: G.locate() });
        { /* the pinned position moves with the reader: the found point, the pulse ring and the link all go to the next fix together (docs/ne-glyph.md row 'my position') */
          const h0 = location.hash, tr = e => { const m = e && e.querySelector('.lcm'); return (m && m.style.transform) || ''; } /* .lcm, not the first child: the sight rings are inserted before it */, m0 = tr(lg);
          await G.locate({ lon: ll[0] + 0.0004, lat: ll[1] + 0.0002, acc: 8 }); { /* the link follows once the dot has landed: glide (≤ 1.2 s) + the follow pan (0.65 s) + the hash debounce */ const until = Date.now() + 6000; while (location.hash === h0 && Date.now() < until) await sleep(150); await sleep(300); }
          const pg = document.querySelector('svg.glyph g.pt.on'), at = G.locate().at; /* the marker is HTML over the map (a dot moving inside the SVG repaints the sheet): the SVG point stays hidden while the position is pinned, nothing of the marker lives in the SVG */
          want(P + 'locate pinned point moves with the fix (dot, ring, pt=)', !pg && !document.querySelector('svg.glyph g.lc') && /translate3d/.test(tr(lg)) && !lg.classList.contains('out') && location.hash !== h0 && /pt=/.test(location.hash) && at && Math.abs(at[0] - ll[0] - 0.0004) < 2e-5 && G.locate().follow === true, { h0, hash: location.hash, m0, lc: tr(lg), st: G.locate() });
          /* compass (stage 2): a fed heading turns the beam and marks the button; nothing of it reaches the link */
          await G.locate({ heading: 90 }); await sleep(500);
          const bm = lg.querySelector('.lcb');
          { /* tree in sight (ne_glyph_sight.go): pinning switched the trees to height colours, the link says ;sight, and where a tree stands in the beam it is ringed and named in the card's trees line (or the map chip with the card closed) */
            await sleep(700); const sg = G.sight(), row = document.querySelector('.glyph-tip .tsh.sg'), chip = document.querySelector('.glyph-sg.on'), ring = lg.querySelector('.sgr.on');
            want(P + 'tree in sight: heights on, ;sight in the link, label and ring agree', sg.want === true && /;trees=h/.test(location.hash) && /;sight(;|$)/.test(location.hash) && (sg.tree ? !!ring && (sg.tree.unsure ? /height uncertain|m, uncertain/ : /\d\s?m tall/).test(sg.text) && !!(row || chip) && !lg.closest('svg') : sg.near ? !ring && /tallest near/.test(sg.text) && !!(row || chip) /* nothing in the beam, but a tall tree in range: the line points there */ : !ring && !row && !chip), { sg, hash: location.hash });
          }
          { /* the guide (sgGuideTo): the tallest tree in range becomes the target — double ring, dotted way, the line leads with the distance, ;to= in the link; off puts all of it back */
            const g = G.guide('tallest'); await sleep(500); const sg = G.sight();
            if (g) { want(P + 'guide: tallest in range, line + ring + way + ;to= in the link', !!sg.guide && sg.guide.src === 'tall' && sg.guide.h > 0 && (sg.guide.at ? /^here/.test(sg.text) : /^\d+\s?m /.test(sg.text) && sg.guide.line) && /tall/.test(sg.text) && !!lg.querySelector('.sgr.go.on') && /;sight;to=-?[\d.]+,-?[\d.]+/.test(location.hash), { sg, hash: location.hash });
              G.guide(null); await sleep(300); want(P + 'guide off: no ring, no way, no ;to=', !G.sight().guide && !lg.querySelector('.sgr.go') && !lg.querySelector('.sgw.on') && !/;to=/.test(location.hash), { sg: G.sight(), hash: location.hash }); }
          }
          { /* the switch for uncertain heights (.glyph-ts .u) with the finder running: 'tallest' never leads to one while it is off, and off → on → off comes back to the same tree */
            const ub = document.querySelector('.glyph-ts button.u'), pick = async () => { G.guide(null); const g = G.guide('tallest'); await sleep(500); return g ? { g: G.sight().guide, text: G.sight().text } : null; };
            if (ub) { const was = ub.getAttribute('aria-pressed') === 'true'; if (was) { ub.click(); await sleep(700); } const a = await pick(); ub.click(); await sleep(900); const b = await pick(); ub.click(); await sleep(900); const c = await pick(); G.guide(null); if (was) ub.click(); await sleep(400);
              if (a && b && c) want(P + 'finder: the uncertain-heights switch changes what tallest means, and back', !a.g.unsure && /m tall/.test(a.text) && b.g.h >= a.g.h && (b.g.unsure ? /m, uncertain/ : /m tall/).test(b.text) && c.g.h === a.g.h && !c.g.unsure, { a, b, c }); }
          }
          { /* a tap on a tree in the finder: its card opens as in the plain tree mode AND it becomes the guide's tree (ring + way stay, the line moves to the map chip); the × closes that card (the card under it comes back folded, the selection stays) and ends the guide to that tree; folding keeps it (2026-12-14) */
            const tipE = document.querySelector('.glyph-tip'), cur = G.sight().tree, a = G.apices().filter(a => a.x > 30 && a.x < innerWidth - 30 && a.y > 80 && a.y < innerHeight * 0.5 && document.elementFromPoint(a.x, a.y) && document.elementFromPoint(a.x, a.y).closest('.glyph-main')).find(a => !cur || Math.abs(a.h - cur.h) > 0.05);
            if (a) { const h0 = location.hash; G.tap(a.x, a.y, true); await sleep(900); const sg = G.sight();
              want(P + 'finder tap: the tree card is up unfolded, the tree is the guide\'s', !!tipE.querySelector('.tr') && !tipE.classList.contains('min') && !!sg.guide && sg.guide.src === 'tap' && !!lg.querySelector('.sgr.go'), { cls: tipE.className, sg });
              want(P + 'no species yet: a dash, then faint guesses (button.gs) — or a species is set', !tipE.querySelector('.tr button.c[data-a="sp"]:not(.gs)') && !!tipE.querySelector('.tr button.gs') === !!tipE.querySelector('.tr button.nil'), { n: tipE.querySelectorAll('.tr button.gs').length, dash: !!tipE.querySelector('.tr button.nil') });
              document.querySelector('.glyph-x').click(); await sleep(900);
              want(P + 'finder: × on the guided tree\'s card leaves a folded card and the selection, the guide is off', !tipE.querySelector('.tr') && (tipE.classList.contains('min') || !tipE.classList.contains('on')) && !G.sight().guide && !lg.querySelector('.sgr.go') && !/;to=/.test(location.hash) && (/kg=/.test(h0) === /kg=/.test(location.hash)), { cls: tipE.className, sg: G.sight(), hash: location.hash, h0 });
              G.guide(null); await sleep(300); } }
          { /* the finder's stage (sgStage): photo at 0.9 over a coarse sheet asked first, the finder's look, the card folded — and none of it in the link (;sight implies it) */
            const st = G.state(), og = [...document.querySelectorAll('svg.glyph .hi .ov-ortho g[data-z]')].map(g => +g.dataset.z), tipc = document.querySelector('.glyph-tip').classList;
            want(P + 'finder stage: photo 0.9, coarse sheet beneath, folded card, short link', st.ortho === true && st.orthoOp === 0.9 && document.querySelector('svg.glyph').classList.contains('sgf') && og.length >= 2 && og[0] < og[og.length - 1] && og.every((z, i) => !i || z > og[i - 1]) && (!tipc.contains('on') || tipc.contains('min') || !!document.querySelector('.glyph-tip .tr')) && !/;ortho|;screen|;min/.test(location.hash), { ortho: st.ortho, op: st.orthoOp, og, tip: tipc.value, hash: location.hash });
          }
          want(P + 'locate compass beam on a heading (stage 2 only)', G.locate().compass === true && G.locate().heading === 90 && lg.classList.contains('hd') && /rotate\((89\.[5-9]|90)/.test(bm.style.transform) && lb.classList.contains('hd') && !/head|compass/.test(location.hash), { st: G.locate(), tf: bm.style.transform, cl: lg.className });
        }
        want(P + 'locate sent no coordinate (the KG under the point is worked out in the browser)', !performance.getEntriesByType('resource').some(e => /glyph\/cell\?lon=|[?&](lon|lat|pt)=/.test(e.name) && e.name.includes(ll[0].toFixed(3))), null);
        want(P + 'locate frames alive at the deepest zoom', await new Promise(r => { let ok = false; requestAnimationFrame(() => { ok = true; r(true); }); setTimeout(() => ok || r(false), 2500); }), null);
        want(P + 'locate: the pinned position is never beaconed to the share-link store', G.opnMine(location.hash) === true && G.opnShare(location.hash.slice(1)) === false && /pn=position/.test(location.hash) && G.opnMine('#pt=16.4,48.2;pn=Hauptplatz;full') === true, { hash: location.hash });
        want(P + 'locate never in the recent list', !JSON.stringify(localStorage).includes(ll[1].toFixed(4)), null);
        s = await G.locate(false); await sleep(400);
        want(P + 'locate failure hints nudge to GPS', /turn on GPS/.test(G.locate({ err: 1, perm: 'granted', dt: 5000 })) && /turn on GPS/.test(G.locate({ err: 1, dt: 20 })) && /tap again to ask/.test(G.locate({ err: 1, perm: 'prompt', dt: 5000 })) && /GPS/.test(G.locate({ err: 2 })) && /GPS/.test(G.locate({ err: 3 })), null);
        want(P + 'a position link is not beaconed by whoever opens it; an address point is', G.opnMine('#pt=16.4,48.2;pn=position;full') === true && G.opnMine('#pt=16.4,48.2;pn=Hauptplatz%201;full') === false && G.opnMine('#kg=63330;full') === false, G.locate());
        want(P + 'locate off puts back what the finder set (photo, look, fold)', G.state().ortho === false && G.state().orthoOp === 0.5 && !document.querySelector('svg.glyph').classList.contains('sgf') && !document.querySelector('.glyph-tip').classList.contains('min'), { st: G.state().ortho, op: G.state().orthoOp });
        want(P + 'locate off removes everything', !lg.classList.contains('on') && lb.getAttribute('aria-pressed') === 'false' && !/pt=|kg=|cell=/.test(location.hash) && !document.querySelector('svg.glyph g.pt.on'), { hash: location.hash });
      }
      /* filter (docs/ne-filter.md): ;f= round trip, worker bins + tiles complete, veil group shown, counts sane, chips, legend row, label input canonicalised, LOD-2 readout, clear */
      if (o.filter !== false) {
        const fw = async () => { const until = Date.now() + 60000; /* a cold filter index builds its 4 bins × 16 blocks in ~20–40 s after a restart (fidx srtm block … in the log) */ let f = G.filter(); while ((f.pending > 0 || (f.bins === 0 && f.f) || f.readout === '\u2026' /* the selection's own count is still on its way (a server ask) */) && Date.now() < until) { await sleep(150); f = G.filter(); } return f; };
        s = await go(`#kg=${kg};full;z=200;f=d=geb+bau,sl>=3`); let F = await fw(); await layers(P + 'filter/200', s, { view: '', lod: 0 });
        want(P + 'filter applied', F.f === 'd=bau+geb,sl>=3' && F.open && !F.ignored.length && /;f=d=bau\+geb,sl>=3(;|$)/.test(decodeURIComponent(location.hash)), { f: F.f, hash: location.hash });
        want(P + 'filter bins complete', F.bins > 0 && F.pending === 0 && F.cells > 0 && F.match >= 0 && F.match <= F.cells, { bins: F.bins, pending: F.pending, cells: F.cells, match: F.match });
        const fg = document.querySelector('svg.glyph .hi .ov-flt'), fi = fg ? fg.querySelectorAll('image.in[href]').length : 0, onBase = s.tiles.filter(t => t.on && t.v === '' && t.k.split('/')[1] === String(s.lod)).length;
        want(P + 'filter veil shown', !!fg && getComputedStyle(fg).display !== 'none' && fi > 0 && fi <= onBase, { fi, onBase, disp: fg && getComputedStyle(fg).display });
        want(P + 'filter chips + readout', document.querySelectorAll('.glyph-filt .gf-c').length === 2 && /(of |\/).* cells/.test(F.readout) && !!document.querySelector('.lg12 .nt.flt, .lg12 .rsb') /* under a selection the result block stands in for the filter's line */, { chips: document.querySelectorAll('.glyph-filt .gf-c').length, readout: F.readout });
        const fb = F.bbox, c0 = (fb[2] - fb[0] <= 0.1 && fb[3] - fb[1] <= 0.1) ? await (await fetch(`/api/v1/ne/filter?bbox=${fb.join(',')}&f=d=geb%2Bbau,sl>=3`)).json().catch(() => null) : null;
        if (c0 && c0.cells) want(P + 'filter agent endpoint agrees', Math.abs(c0.match / c0.cells - F.match / F.cells) < 0.15, { api: [c0.match, c0.cells], page: [F.match, F.cells] });
        s = await go(`#kg=${kg};full;z=200;f=chg=confirmed|bogus`); F = await fw();
        want(P + 'filter labels + ignored', F.f === 'chg=conf' && F.ignored.length === 1 && document.querySelector('.gf-in').value.indexOf('bogus') >= 0, { f: F.f, ignored: F.ignored, input: document.querySelector('.gf-in').value });
        /* LOD 2 (z=20): the veil is a server tile like any layer — cell-exact at every LOD since the §8 harmonisation */
        s = await go(`#kg=${kg};full;z=20;f=steep`); F = await fw(); await layers(P + 'filter/20 (coarse: veil tile)', s, { view: '', lod: 2 });
        want(P + 'filter coarse readout', F.f === 'sl>=20' && /(of |\/).* cells/.test(F.readout) && F.bins > 0 && !/zoom in/.test(F.readout), { f: F.f, readout: F.readout, bins: F.bins });
        /* §8 national sample: at z=1 every term folds (sample:49), the funnel stays lit, the readout says sample; k>= alone dims it */
        s = await go(`#z=1;f=d=forest,hb>=10`); await settle(); { const until = Date.now() + 8000; while (Date.now() < until && !(window.__fv && __fv(13.5, 47.5).d && __fv(13.5, 47.5).d.sample)) await sleep(150); }
        if (window.__fv) { const v = __fv(13.5, 47.5); want(P + 'filter national sample at z=1', !!(v.d && v.d.sample === 49 && v.far && v.veil && !/zoom in/.test(G.filter().readout) && /1-in-49/.test(G.filter().readout) && !document.querySelector('.gt-flt.off')), { d: v.d, readout: G.filter().readout, veil: v.veil });
          s = await go(`#z=1;f=k>=5`); await settle(); await sleep(600); want(P + 'filter k>= alone dims at z=1', /zoom in/.test(G.filter().readout), { readout: G.filter().readout });
          s = await go(`#z=12;pt=13.5,47.5;f=d=forest,hb>=10`); await settle(); { const until = Date.now() + 8000; while (Date.now() < until && !(__fv(13.5, 47.5).r9 && __fv(13.5, 47.5).r9.painted)) await sleep(150); }
          const r9 = __fv(13.5, 47.5).r9; want(P + 'filter res-9 veil in the mid band', !!(r9 && r9.cells > 0 && r9.painted > 0) && /res-9 cells in view/.test(G.filter().readout), { r9, readout: G.filter().readout }); }
        else want(P + 'filter national sample at z=1 (needs ?dbgveil)', true, null);
        G.filter(''); await settle(); await sleep(400); F = G.filter(); want(P + 'filter cleared', !F.f && F.bins === 0 && !/[#;]f=(?!off:)/.test(location.hash) && !document.querySelector('svg.glyph').classList.contains('v-flt'), { f: F.f, hash: location.hash }); /* f=off:… is the remembered expression, switched off — it may follow another token (;offline) */
        /* the funnel is a switch: off keeps the expression (f=off:<expr> in the link, no veil, row hidden), on brings it back; a link with f=off: lands held */
        s = await go(`#kg=${kg};full;z=20;f=steep`); await fw(); const fb0 = document.querySelector('.gt-flt'); fb0.click(); { const until = Date.now() + 6000; while (!/;f=off:/.test(location.hash) && Date.now() < until) await sleep(150); } /* setHash defers while tiles are still landing */ F = G.filter();
        want(P + 'filter funnel off = held', !F.f && F.held === 'sl>=20' && !F.open && fb0.classList.contains('held') && /;f=off:sl>=20(;|$)/.test(decodeURIComponent(location.hash)) && !document.querySelector('svg.glyph').classList.contains('v-flt'), { f: F.f, held: F.held, hash: location.hash });
        fb0.click(); for (let i = 0; i < 20 && !/;f=sl>=20(;|$)/.test(decodeURIComponent(location.hash)); i++) await sleep(100); await fw(); F = G.filter(); want(P + 'filter funnel on = back', F.f === 'sl>=20' && !F.held && F.open && /;f=sl>=20(;|$)/.test(decodeURIComponent(location.hash)), { f: F.f, hash: location.hash });
        s = await go(`#kg=${kg};full;z=20;f=off:sl>=20`); await sleep(600); F = G.filter(); want(P + 'filter link f=off: lands held', !F.f && F.held === 'sl>=20' && !F.open, { f: F.f, held: F.held });
        G.filter(''); await settle();
      }
      /* change (+ relief) at lod 0 on either profile; legacy v=chg reads as declared + change */
      s = await go(`#kg=${kg};v=chg;full${o.relief !== false ? ';relief' : ''};z=200`); await layers(P + 'chg(legacy)+relief/200', s, { view: '', change: true, lod: 0, relief: o.relief !== false });
      s = await go(`#kg=${kg};v=obs;change;full;z=200`); await layers(P + 'obs+chg/200', s, { view: 'obs', change: true, lod: 0 });
      /* subsidy on either profile; the subc variant whenever change is on — at every LOD the same rules as the profile
         (one cut per LOD since 2026-10-30: sub tiles = base tiles, no `~f` key, no 204 unless the peer is down, under-LOD
         cull waits for them, a sub tile of another LOD is hidden once its cover is in) */
      if (o.subsidy !== false) {
        for (const [z, lod] of [[400, 1], [200, 0], [20, 2]]) {
          s = await go(`#kg=${kg};full;subsidy;z=${z}`); await layers(P + 'sub/' + z, s, { view: '', lod, sub: true });
          s = await go(`#kg=${kg};change;full;subsidy;z=${z}`); await layers(P + 'subc/' + z, s, { view: '', change: true, lod, sub: true });
          if (lod === 1) { s = await go(`#kg=${kg};v=obs;full;subsidy;z=${z}`); await layers(P + 'obs+sub/' + z, s, { view: 'obs', lod, sub: true }); }
          s = await go(`#kg=${kg};v=obs;change;full;subsidy;z=${z}`); await layers(P + 'obs+subc/' + z, s, { view: 'obs', change: true, lod, sub: true });
        }
        /* the LOD walk with the layer on: 2 → 0 → 1 → 0 → 2 by zoom, no tile of the LOD left behind painted once the new one is complete */
        s = await go(`#kg=${kg};full;subsidy;z=20`); for (const z of [200, 400, 200, 20]) { s = await go(`#kg=${kg};full;subsidy;z=${z}`); await layers(P + 'sub walk/' + z, s, { view: '', lod: z >= 300 ? 1 : z >= 110 ? 0 : 2, sub: true }); }
      }
      /* the whole matrix at lod 1 */
      section(P + 'states'); if (o.matrix !== false) { const r = await matrix(kg, { settle: SET, _want: want, P, lods: [1], trees: o.trees, relief: o.relief, subsidy: o.subsidy, ortho: o.ortho, roads: o.roads, _states: R.states }); if (typeof r === 'string') R.lines.push(r); section(P + 'matrix'); }
      /* coarse full res (lod 2) at z=20 */
      s = await go(`#kg=${kg};full;z=20`); await layers(P + 'declared/20', s, { view: '', lod: 2 });
      /* pin a cell: client ↔ server agree on the cell under a lon/lat; card names it */
      s = await go(`#kg=${kg};full;z=400`);
      /* the pin goes to the CENTRE of the cell under the view's centre (geom=1 names it): the client picks by point-in-polygon on the projected hexagons, the server by H3 on the sphere — within ~20 cm of an edge the two may name neighbours (not a bug: the ring the user sees is the polygon); a cell centre is never ambiguous */
      let cen = G.lonlat(s.vb[0] + s.vb[2] / 2, s.vb[1] + s.vb[3] / 2); { const cg = await fetchJ(`/api/v1/ne/glyph/cell?geom=1&lon=${cen[0]}&lat=${cen[1]}`, 'cell'); if (cg.s === 200 && cg.j.lon) cen = [cg.j.lon, cg.j.lat]; }
      G.pin(cen[0], cen[1]); s = await settle(250); { const until = Date.now() + 8000; while (!s.pin && Date.now() < until) { await sleep(150); s = G.state(); } } /* the pick lands when the cell doc answers (hiAt) — settle() does not wait for it */
      const cd = await fetchJ(`/api/v1/ne/glyph/cell?lon=${cen[0]}&lat=${cen[1]}&sub=1`, 'cell');
      want(P + 'pin=server cell', cd.s === 200 && s.pin && cd.j.cell === s.pin, [s.pin, cd.j && cd.j.cell]);
      want(P + 'cell doc shape', cd.s === 200 && cd.j.poly && cd.j.poly.length >= 5 && cd.j.x >= 0 && cd.j.x <= D.w && (!cd.j.kgs || Object.keys(cd.j.kgs).every(k => /^\d{5}$/.test(k))) && (cd.j.held === false || ('lu' in cd.j && 'pic_obs' in cd.j && 'chg' in cd.j)), cd.j && Object.keys(cd.j));
      if (s.pin) { const until = Date.now() + 5000; while (!new RegExp('(^|#)h3=' + s.pin).test(G.state().hash) && Date.now() < until) await sleep(150); s = G.state(); } /* setHash defers while tiles land */
      want(P + 'hash h3 after pin', s.pin ? new RegExp('(^|#)h3=' + s.pin).test(s.hash) : true, s.hash);
      want(P + 'card after pin', G.card().length > 20, G.card().slice(0, 80));
      /* peek: hover a held spot that is not under the card and not the pinned cell (both suppress the peek by design) */
      const tipR = document.querySelector('.glyph-tip').getBoundingClientRect(); let pk = null, pkDoc = null;
      for (const [fx, fy] of [[0.15, 0.5], [0.85, 0.5], [0.5, 0.15], [0.5, 0.85], [0.15, 0.15]]) { const ll = G.lonlat(s.vb[0] + s.vb[2] * fx, s.vb[1] + s.vb[3] * fy), cp = G.client(ll[0], ll[1]); if (cp[0] > tipR.left && cp[0] < tipR.right && cp[1] > tipR.top && cp[1] < tipR.bottom) continue; const dj = await fetchJ(`/api/v1/ne/glyph/cell?lon=${ll[0]}&lat=${ll[1]}`, 'cell'); if (dj.s === 200 && dj.j.held !== false && dj.j.cell !== s.pin) { pk = ll; pkDoc = dj.j; break; } }
      if (pk) { G.hover(pk[0], pk[1]); await sleep(700); const pt = G.peek(); want(P + 'peek', pt.length > 0 && (!pkDoc.pic_obs || true), pt.slice(0, 60)); }
      /* share link round trip: mint → leave → reopen → same state */
      const minted = G.state().hash;
      await go('#kg=' + kg); await go('#'); const s2 = await go(minted);
      const same = s2.view === s.view && !!s2.change === !!s.change && s2.full === s.full && s2.trees === s.trees && s2.relief === s.relief && s2.ortho === s.ortho && s2.orthoOp === s.orthoOp && s2.roads === s.roads && s2.roadsOp === s.roadsOp && s2.subsidy === s.subsidy && Math.abs(s2.z / s.z - 1) < 0.03 && s2.pin === s.pin;
      want(P + 'share link round trip', same, { minted, from: pickState(s), to: pickState(s2) });
      /* rapid toggles must converge, never leave a half-loaded overlay */
      G.view('obs'); G.change(true); G.view(''); G.view('obs'); G.change(false); G.change(true); G.trees(true); G.trees(false); G.trees(true); s = await settle(); await layers(P + 'rapid toggles', s, { view: 'obs', change: true, lod: s.lod, trees: true });
      G.trees(false); G.change(false); if (o.subsidy !== false) { G.subsidy(true); G.change(true); G.view(''); G.change(false); G.change(true); G.change(false); s = await settle(); await layers(P + 'rapid sub', s, { view: '', lod: s.lod, sub: true }); G.subsidy(false); }
      /* budget stress: a walk at lod 1 across > HI_KEEP tiles of three views — eviction must hold the budget, left must come back to 0,
         nothing may paint under the lod in use, no JS error (this is the "phone freezes after a while" path, docs/ne-glyph.md §paint budget) */
      section(P + 'interact'); if (o.stress !== false) { const r = await stress(kg, { settle: SET, _want: want, P }); if (typeof r === 'string') R.lines.push(r); section(P + 'stress'); }
      if (o.jump !== false) { const r = await jump(kg, { settle: SET, _want: want, P }); if (typeof r === 'string') R.lines.push(r); section(P + 'jump'); }
    }
  }
  if (o.offline !== false) { const r = await offline(null, { settle: SET, _want: want, _warn: R.warn }); if (typeof r === 'string') R.lines.push(r); section('offline'); }
  if (o.pack !== false) { const r = await pack(null, { settle: SET, _want: want, _warn: R.warn }); if (typeof r === 'string') R.lines.push(r); section('pack'); }
  if (o.ux !== false) { const r = await ux({ settle: SET, _want: want, _warn: R.warn, long: o.long }); if (typeof r === 'string') R.lines.push(r); section('ux'); }
  await G.go(h0 || '#');
  return finish();

  function layers(P, s, e) { return layersOf({ want, G, subUp, warn: R.warn }, P, s, e); }
  function finish() {
    const q = (a, p) => { if (!a || !a.length) return 0; const b = a.slice().sort((x, y) => x - y); return Math.round(b[Math.min(b.length - 1, Math.floor(b.length * p))]); };
    const lt = Object.keys(R.ms).map(k => `${k} p50/max ${q(R.ms[k], .5)}/${q(R.ms[k], 1)}ms n${R.ms[k].length}`).join(' · ');
    const head = `glyph soak ${R.fail ? 'FAIL' : 'PASS'} ${R.ok + R.fail} checks, ${R.fail} failed · ${((Date.now() - R.t0) / 1000).toFixed(0)}s · seed ${seed} · as_of ${D ? D.as_of : '?'} · ${lt}` + (R.warn.length ? ' · warn: ' + R.warn.join('; ') : '');
    /* per-state latency table (go = applyHash + settled(), settle = the soak's extra wait): slowest first, then the section spans */
    const tab = R.states.slice().sort((a, b) => (b[1] + b[2]) - (a[1] + a[2])).slice(0, o.table || 12).map(st => `  ${String(st[1] + st[2]).padStart(6)}ms  go ${st[1]} + settle ${st[2]}  ${st[0]}`);
    if (tab.length) tab.unshift(`latency · ${R.states.length} states, sum ${Math.round(R.states.reduce((a, st) => a + st[1] + st[2], 0) / 1000)}s · slowest:`);
    if (R.sections.length) tab.push('sections: ' + R.sections.map(x => `${x[0]} ${(x[1] / 1000).toFixed(1)}s`).join(' · '));
    const out = [head].concat(R.lines, tab).join('\n');
    window.neGlyphSoak = window.neGlyphSoak || {}; window.neGlyphSoak.last = R; window.neGlyphSoak.text = out;
    return out;
  }
}
/* expectations for one state: tiles wanted ⇔ present, complete, and the right overlay groups shown.
   e: view ('' | 'obs' — the profile), change, full (default true; null = do not insist, tile checks only if on), lod (null = any), trees, relief, sub, ortho, roads */
async function layersOf(X, P, s, e) {
  const { want, G, subUp } = X, disp = (sel) => { const el = document.querySelector('svg.glyph .hi ' + sel); return el ? getComputedStyle(el).display : 'none'; }; /* no full-res layer yet (fresh page at the overview) counts as not displayed */
  {
    want(P + ' profile', s.view === e.view, s.view);
    want(P + ' change', !!s.change === !!e.change, s.change);
    if (e.time !== undefined) want(P + ' time', (s.time || '') === (e.time || ''), s.time); /* ;t= window (docs/ne-change.md §6e): applied, loaded, on the chg tiles */
    if (e.time) { want(P + ' time loaded', !!s.timeLoaded, s.timeLoaded); const strip = document.querySelector('.glyph-time'); want(P + ' time strip', !!strip && !strip.hidden && strip.classList.contains('on') && !!strip.querySelector('.tl-b.in'), strip && strip.className); if (s.change && s.lod != null) { const ct = s.tiles.filter(t => t.on && t.v === 'chg'); want(P + ' time tiles', ct.every(t => t.k.indexOf('~' + e.time) > 0), ct.map(t => t.k)); } }
    const fullExp = e.full === undefined ? true : e.full;
    want(P + ' full', fullExp == null || s.full === fullExp, s.full);
    want(P + ' lod', e.lod == null || s.lod === e.lod || (e.lod === 2 && s.lod === 0 && s.sheet) /* a screen that would show the wide tile's pixels draws LOD 0 below 110× too (hiFine); the trees stay the cell sheet there */, s.lod);
    want(P + ' not stuck', !s.loading && !s.applying && s.left === 0 && s.reliefLeft === 0 && !(s.orthoLeft > 0) && !s.refits, { loading: s.loading, applying: s.applying, left: s.left, reliefLeft: s.reliefLeft, orthoLeft: s.orthoLeft, refits: s.refits, animating: s.animating });
    if (s.animating) X.warn.push(P + ' fly animation still running after settle ' + str({ fly: s.fly, tour: s.tour, z: Math.round(s.z), hash: s.hash }));
    const on = s.full ? s.tiles.filter(t => t.on && t.k.split('/')[1] === String(s.lod)) : [];
    const base = on.filter(t => t.v === ''), ov = on.filter(t => t.v === s.view && s.view), ap = on.filter(t => t.v === 'apex'), ch = on.filter(t => t.v === 'chg');
    const sv = s.change ? 'subc' : 'sub', sb = on.filter(t => t.v === sv), df = on.filter(t => t.v === 'dif'), rd = on.filter(t => t.v === 'rd'), other = on.filter(t => ['', 'obs', 'chg', 'dif', 'rd', 'sub', 'subc', 'apex', 'tree'].indexOf(t.v) < 0 || (t.v === 'obs' && !s.view) || (t.v === 'chg' && !s.change) || (t.v === 'dif' && !s.diff) || (t.v === 'rd' && !s.roads) || (t.v === 'tree' && !s.trees));
    if (s.full) want(P + ' nothing loading for a layer that is off', other.every(t => t.ok), other.filter(t => !t.ok).map(t => t.v + '/' + t.k).slice(0, 5)); /* cached tiles of an off layer stay in view (hidden by the group), they must just not be fetched */
    if (s.full) want(P + ' base tiles', base.length > 0 && base.every(t => t.ok), { n: base.length, notOk: base.filter(t => !t.ok).map(t => t.k) });
    want(P + ' no incomplete tile on screen', on.every(t => t.ok), on.filter(t => !t.ok).map(t => t.v + '/' + t.k));
    if (s.view && s.full) want(P + ' profile tiles = base', ov.length === base.length && ov.every(t => t.ok), { ov: ov.length, base: base.length });
    if (s.change && s.full) want(P + ' change tiles = base', ch.length === base.length && ch.every(t => t.ok), { chg: ch.length, base: base.length });
    want(P + ' diff', !!s.diff === !!e.diff, s.diff);
    if (e.diff && s.full) want(P + ' diff tiles = base', df.length === base.length && df.every(t => t.ok), { dif: df.length, base: base.length });
    want(P + ' roads', !!s.roads === !!e.roads, s.roads);
    if (e.roads && s.full) want(P + ' roads tiles = base', rd.length === base.length && rd.every(t => t.ok), { rd: rd.length, base: base.length });
    want(P + ' trees', !!s.trees === !!e.trees, s.trees);
    if (e.trees && s.full && !s.sheet) want(P + ' apex tiles = base', ap.length === base.length && ap.every(t => t.ok), { ap: ap.length, base: base.length });
    if (e.trees && s.full && s.sheet) { const tt = on.filter(t => t.v === 'tree'), far = !!document.querySelector('svg.glyph .tro path') /* all of LOD 2 is the cell sheet (v=tree tiles, ne_glyph_trs.go, 2026-11-26); the stand sheet is the overview's */; want(P + ' cell sheet at lod 2 (tree tiles), no stand sheet', !far && tt.length > 0 && !!document.querySelector('svg.glyph .hi .ov-trs image'), { tree: tt.length, sheet: far }); }
    want(P + ' relief', !!s.relief === !!e.relief, s.relief);
    want(P + ' ortho', !!s.ortho === !!e.ortho, s.ortho);
    if (e.ortho && s.full) want(P + ' ortho tiles on screen', document.querySelectorAll('svg.glyph .hi .ov-ortho image').length > 0, s.orthoZ);
    want(P + ' subsidy', !!s.subsidy === !!e.sub, s.subsidy);
    const subVis = !!e.sub;
    if (subVis && subUp && s.full) want(P + ' sub tiles = base', s.subsidyLoaded && sb.length === base.length && sb.every(t => t.ok), { sb: sb.length, base: base.length, loaded: s.subsidyLoaded });
    if (subVis && s.full) { const fk = s.tiles.filter(t => (t.v === 'sub' || t.v === 'subc') && /~f/.test(t.k)); want(P + ' sub one cut per lod (no ~f)', fk.length === 0, fk.map(t => t.k).slice(0, 3)); }
    if (subVis && subUp && s.full && s.mem && s.mem.under) { const sh = s.tiles.filter(t => (t.v === 'sub' || t.v === 'subc') && t.on && !t.hid && t.k.split('/')[1] !== String(s.lod)); want(P + ' no sub tile of another lod painted', sh.length === 0, sh.map(t => t.k).slice(0, 3)); }
    if (subVis && subUp && s.full) want(P + ' subsidy button not off/busy', !document.querySelector('.gv-sub').classList.contains('off') && !document.querySelector('.gv-sub').classList.contains('busy'), document.querySelector('.gv-sub').className);
    /* DOM: exactly the overlay groups of the state are displayed */
    const cls = document.querySelector('svg.glyph').classList;
    want(P + ' svg classes', cls.contains('v-obs') === (s.view === 'obs') && cls.contains('v-chg') === !!s.change && cls.contains('v-dif') === !!s.diff && cls.contains('v-tree') === !!s.trees && cls.contains('v-rel') === !!s.relief && cls.contains('v-ortho') === !!s.ortho && cls.contains('v-rd') === !!s.roads && cls.contains('v-sub') === !!subVis && cls.contains('hi') === !!s.full, Array.from(cls).join(' '));
    if (document.querySelector('svg.glyph .hi .ov-chg')) { /* the overlay groups exist once full resolution was on at least once */
    want(P + ' ov-obs shown⇔obs', (disp('.ov-obs') !== 'none') === (s.view === 'obs'), disp('.ov-obs'));
    want(P + ' ov-chg shown⇔change', (disp('.ov-chg') !== 'none') === !!s.change, disp('.ov-chg'));
    want(P + ' ov-dif shown⇔diff', (disp('.ov-dif') !== 'none') === !!s.diff, disp('.ov-dif'));
    want(P + ' ov-rd shown⇔roads', (disp('.ov-rd') !== 'none') === !!s.roads, disp('.ov-rd'));
    { const kids = Array.from(document.querySelector('svg.glyph .hi').children).map(c => c.getAttribute('class')), ri = kids.indexOf('ov ov-rd'), si = kids.indexOf('ov ov-subc'), li = kids.indexOf('ov ov-rel'), ti = kids.indexOf('ov ov-tree'); want(P + ' ov-rd z-order (over subsidy, under relief + trees)', ri > si && (li < 0 || ri < li) && ri < ti, kids.join(' ')); }
    want(P + ' ov-sub shown⇔sub&!change', (disp('.ov-sub') !== 'none') === (!!subVis && !s.change), disp('.ov-sub'));
    want(P + ' ov-subc shown⇔sub&change', (disp('.ov-subc') !== 'none') === (!!subVis && !!s.change), disp('.ov-subc'));
    }
    if (s.full && document.querySelector('svg.glyph .hi .ov-tree')) want(P + ' ov-tree shown⇔trees', (disp('.ov-tree') !== 'none') === !!s.trees, disp('.ov-tree'));
    /* the bar mirrors the state */
    const pr = (sel) => { const b = document.querySelector('.glyph-view ' + sel); return b ? b.getAttribute('aria-pressed') === 'true' : null; }, ck = (sel) => { const b = document.querySelector('.glyph-view ' + sel); return b ? b.getAttribute('aria-checked') === 'true' : null; };
    want(P + ' bar = state', ck('.gv-b[data-v=""]') === !s.view && ck('.gv-b[data-v="obs"]') === (s.view === 'obs') && pr('.gv-chg') === !!s.change && pr('.gv-dif') === !!s.diff && pr('.gv-sub') === !!s.subsidy && pr('.gv-tree') === !!s.trees && pr('.gv-relief') === !!s.relief && pr('.gv-ortho') === !!s.ortho && pr('.gv-rd') === !!s.roads, { dec: ck('.gv-b[data-v=""]'), obs: ck('.gv-b[data-v="obs"]'), chg: pr('.gv-chg'), dif: pr('.gv-dif'), sub: pr('.gv-sub'), tree: pr('.gv-tree'), rel: pr('.gv-relief') });
    /* the legend carries one block per overlay on, in z-order: profile head, change, (subsidy / relief appended), trees */
    /* the legend rides on the card: a floating (desktop) card stays away until a pick, so nothing is picked ⇒ no card, no legend; docked / phone cards always carry it */
    const lgDue = (s.full || subVis) && (s.picked || !s.floating || s.info);
    /* …unless the in-view card is up (;info / the ⓘ note bottom-right): then the floating card IS the legend, the note steps away while it is open and returns when it closes */
    if ((s.full || subVis) && !lgDue && !s.info) want(P + ' legend waits for a pick (floating card)', !G.legend() && !s.cardOn, { legend: G.legend().slice(0, 50), cardOn: s.cardOn });
    if (s.full && s.floating && !s.picked) { { const until = Date.now() + 6000; while (!(s.info ? G.legend() : G.state().infoNote) && Date.now() < until) { await sleep(150); s = G.state(); } }
      if (s.info) want(P + ' in-view card up (;info)', s.cardOn && G.legend().length > 10 && !G.state().infoNote, { cardOn: s.cardOn, note: G.state().infoNote, legend: G.legend().slice(0, 40) });
      else want(P + ' in-view note after the load (ⓘ)', G.state().infoNote && !s.cardOn, { note: G.state().infoNote, cardOn: s.cardOn, hint: (document.querySelector('.gt-n') || {}).innerText });
      if (!s.info && e.infoTap !== false) { G.info(true); await sleep(500); want(P + ' ⓘ tap → in-view card', G.state().info && G.state().cardOn && G.legend().length > 10 && !G.state().infoNote && /;info/.test(location.hash), { st: G.state().info, cardOn: G.state().cardOn, hash: location.hash.slice(-40) });
        G.info(false); await sleep(500); want(P + ' × → note back', !G.state().info && !G.state().cardOn && G.state().infoNote && !/;info/.test(location.hash), { st: G.state().info, cardOn: G.state().cardOn, note: G.state().infoNote }); s = G.state(); } }
    /* docked (phones, ;below): the sheet's resting state is the hint line + the in-view legend with the chevron — the phone's ⓘ. Unpinning a cell must land back on it (not on the bare hint, which has no way back), the chevron folds it to its header line and unfolds it */
    if (s.full && !s.floating && !s.picked && e.sheetTap !== false) { { const until = Date.now() + 6000; while (G.legend().length < 10 && Date.now() < until) { await sleep(150); } }
      const tip = document.querySelector('.glyph-tip'), mn = document.querySelector('.glyph-mn'), mnOn = () => mn && getComputedStyle(mn).display !== 'none';
      want(P + ' sheet rests on the in-view legend', s.cardOn && G.legend().length > 10 && mnOn() && !tip.classList.contains('x'), { legend: G.legend().slice(0, 40), mn: mnOn(), cls: tip.className });
      let cen; { const vb = G.state().vb; cen = G.lonlat(vb[0] + vb[2] / 2, vb[1] + vb[3] / 2); const cg = await fetch(`/api/v1/ne/glyph/cell?geom=1&lon=${cen[0]}&lat=${cen[1]}`, { credentials: 'omit' }).then(r => r.ok ? r.json() : null).catch(() => null); if (cg && cg.lon) cen = [cg.lon, cg.lat]; } /* vb is [x,y,w,h]; pin at the cell's centre, never at an edge (see the pin=server cell step) */ G.pin(cen[0], cen[1]); { const until = Date.now() + 8000; while (!G.state().pin && Date.now() < until) await sleep(150); }
      if (G.state().pin) { want(P + ' sheet pick → card', G.state().picked && tip.classList.contains('x'), tip.className); G.pin(cen[0], cen[1]); await sleep(900); /* same cell again = unpin */
        want(P + ' sheet unpin → legend back', !G.state().pin && !G.state().picked && G.legend().length > 10 && mnOn() && !tip.classList.contains('x') && !tip.classList.contains('min'), { pin: G.state().pin, legend: G.legend().slice(0, 40), mn: mnOn(), cls: tip.className }); }
      else X.warn.push(P + ' sheet pick did not land (no cell under the centre)');
      if (!tip.classList.contains('min')) { mn.click(); await sleep(500); const lg = G.legend().toLowerCase(); want(P + ' chevron folds the sheet to its header', tip.classList.contains('min') && mnOn() && lg.indexOf('in view · ' + (s.view === 'obs' ? 'observed' : 'declared')) >= 0 && /;min/.test(location.hash), { cls: tip.className, lg: lg.slice(0, 40), hash: location.hash.slice(-30) });
        mn.click(); await sleep(500); want(P + ' chevron unfolds it', !tip.classList.contains('min') && G.legend().length > 10 && !/;min/.test(location.hash), { cls: tip.className }); }
      s = G.state(); }
    if (lgDue && s.full) { { const until = Date.now() + 8000, need = () => !G.legend() || (subUp && s.subsidy && !document.querySelector('.glyph-tip .lg12 [data-b="sub"]')); while (need() && Date.now() < until) await sleep(150); } /* the legend lands after the last tile (debounced), after a long cold settle it may be a beat behind; the subsidy block is appended when the peer answers (hiLegend coalesced) */
      /* every layer that is on has its place in the legend: a section headed by the layer ([data-b] on the head), or — nothing of it here — its words in the closing sentence (.nn [data-b]) */
      const lg = G.legend().toLowerCase(), headOK = lg.indexOf(s.view === 'obs' ? 'in view · observed' : 'in view · declared') >= 0, bl = [...document.querySelectorAll('.glyph-tip .lg12 [data-b]')], ix = (k, sec) => bl.findIndex(e => e.dataset.b === k && (!sec || e.classList.contains('sh'))), ci = ix('chg'), di = ix('dif'), ti = ix('tr'), si = ix('sub'), cs = ix('chg', 1), ds = ix('dif', 1), ts = ix('tr', 1);
      want(P + ' legend blocks', headOK && (ci >= 0) === !!s.change && (di >= 0) === !!s.diff && (cs < 0 || ds < 0 || cs < ds) && (ti >= 0) === !!(s.trees && (!s.avail || s.avail.trees)) /* trees come from HI_TREE: toggled on farther out, the block waits with them */ && (!subUp || (si >= 0) === !!s.subsidy) && (cs < 0 || ts < 0 || cs < ts), { headOK, change: ci, diff: di, trees: ti, subsidy: si, legend: lg.slice(0, 80) }); }
    if (document.querySelector('svg.glyph .hi .ov-rel')) want(P + ' ov-rel shown⇔relief', (disp('.ov-rel') !== 'none') === !!s.relief, disp('.ov-rel'));
    if (document.querySelector('svg.glyph .hi .ov-ortho')) { want(P + ' ov-ortho shown⇔ortho', (disp('.ov-ortho') !== 'none') === !!s.ortho, disp('.ov-ortho')); want(P + ' ov-ortho under the base', document.querySelector('svg.glyph .hi').firstElementChild.classList.contains('ov-ortho'), document.querySelector('svg.glyph .hi').firstElementChild.className.baseVal); }
    if (lgDue) want(P + ' legend photo line⇔ortho', (G.legend().toLowerCase().indexOf('photo') >= 0) === !!s.ortho, G.legend().slice(-80));
    if (lgDue) want(P + ' legend roads line⇔roads', /\nroads /.test(G.legend()) === !!s.roads, G.legend().slice(-80));
    if (lgDue) want(P + ' legend', G.legend().length > 10, G.legend().slice(0, 50)); /* the legend is a full-res (or subsidy) thing; the overview has none */
    /* paint budget (docs/ne-glyph.md §paint budget): once the LOD in use is complete, no tile of another LOD is painted under it;
       every <image> left in the SVG is one of the cached tiles; the decode queue is drained; the cache holds the budget (+ what is on screen) */
    if (s.mem && !s.full) { /* full off: hiOff keeps the lod-2 bitmaps in the faded-out group as the backdrop for the way back; the lod 0/1 groups are emptied */ }
    else if (s.mem) {
      const other = s.tiles.filter(t => t.on && t.ok && t.k.split('/')[1] !== String(s.lod));
      if (s.full && base.length) want(P + ' under-lod hidden', s.mem.under && other.every(t => t.hid), { under: s.mem.under, miss: s.mem.underMiss, left: s.left, painted: other.filter(t => !t.hid).map(t => t.v + '/' + t.k).slice(0, 6) });
      want(P + ' decode drained', s.mem.decQ === 0 && s.mem.decN === 0, { q: s.mem.decQ, n: s.mem.decN });
      want(P + ' no leaked <image>', s.mem.images <= s.tiles.length, { images: s.mem.images, tiles: s.tiles.length });
      want(P + ' painted = on-screen & not hidden', s.mem.shown <= s.tiles.filter(t => t.on && !t.hid && t.ok).length, { shown: s.mem.shown, painted: s.tiles.filter(t => t.on && !t.hid && t.ok).length });
      /* the budget is in tile-cost units (a ds=2 tile costs ¼): compare state().mem.load, not the tile count — same rule as stress() */
      const onN = s.tiles.filter(t => t.on).length, load = s.mem.load != null ? s.mem.load : s.tiles.length, onLoad = s.mem.load != null ? onN * load / Math.max(1, s.tiles.length) : onN;
      want(P + ' cache ≤ budget', load <= Math.max(s.mem.keep, onLoad) + 0.01, { load, tiles: s.tiles.length, keep: s.mem.keep, on: onN });
    } else X.warn.push(P + ' state().mem missing — stale page script');
    /* hash carries the state */
    const h = ';' + s.hash.replace(/^#/, ''); want(P + ' hash tokens', (s.view ? h.indexOf(';v=' + s.view) >= 0 : !/;v=(obs|chg)/.test(h) /* v=lu is the land use's place in the order of the looks */) && /;change/.test(h) === !!s.change && /;diff(=raw)?(;|$)/.test(h) === !!s.diff && /;full/.test(h) === s.full && /;trees/.test(h) === !!s.trees && /;relief/.test(h) === !!s.relief && /;ortho(=[\d.]+)?(;|$)/.test(h) === !!s.ortho && /;roads(=[\d.]+)?(;|$)/.test(h) === !!s.roads && /;subsidy/.test(h) === !!s.subsidy, h);
  }
}

/* ── stress(kg, o): the long-session path — pan a lod-1 window over the KG with observed + subsidy on until the tile cache has turned
   over more than its budget; after every stop: budget held, left=0, under-lod hidden, decode queue drained, no JS error; one string ── */
export async function stress(kg, o) {
  o = o || {}; kg = kg || '63330'; const G = window.neGlyph; if (!G) return 'FAIL no window.neGlyph — run on the landing page /';
  const t0 = Date.now(), R = { ok: 0, fail: 0, lines: [] }, SET = o.settle || 20000, P = (o.P || '') + 'stress ';
  const want = o._want || ((k, cond, d) => { if (cond) { R.ok++; if (o.verbose) R.lines.push('ok ' + k); } else { R.fail++; R.lines.push('FAIL ' + k + (d != null ? ': ' + str(d) : '')); } return !!cond; });
  const h0 = location.hash; G.logReset();
  await G.go('#kg=' + kg + ';v=obs;full;z=400'); let s = await G.settled(SET);
  if (!s.mem) return 'stress SKIP state().mem missing — stale page script';
  /* the budget counts tile COST (a ds=2 tile is ¼), not tiles; the walk lowers it to 24 (G.keep) so eight stops cross it — the eviction path is the same at any budget, only the real one takes minutes */
  const keep0 = s.mem.keep, keep = G.keep ? G.keep(Math.min(keep0, o.keep || 24)) : keep0, steps = o.steps || Math.ceil(keep / 6) + 4, c = s.vb.slice(), w = c[2], hh = c[3];
  let peak = 0, peakLoad = 0, maxLeft = 0, ev0 = s.mem.evicted, shownMax = 0;
  /* the walk goes on (≤ 12 more stops) until the cache has turned over once: kg44107 seed 7 ended a walk at load 24 = keep exactly, nothing to evict, and the check below failed on a healthy page */
  try { for (let i = 0; i < steps || (i < steps + 12 && s.mem.evicted === ev0); i++) {
    // spiral of lod-1 windows, alternating zoom so lod 0 and lod 1 both fill the cache; the view alternates too
    const k = i + 1, ang = k * 2.4, r = 0.9 * Math.sqrt(k), x = c[0] + c[2] / 2 + Math.cos(ang) * r * w - w / 2, y = c[1] + c[3] / 2 + Math.sin(ang) * r * hh - hh / 2, z = i % 4 === 3 ? 200 : 400, v = i % 3 === 2 ? ';change' : ';v=obs';
    await G.go('#kg=' + kg + v + ';full;at=' + Math.round(x + w / 2) + ',' + Math.round(y + hh / 2) + ',' + z);
    s = await G.settled(SET);
    const onN = s.tiles.filter(t => t.on).length, load = s.mem.load != null ? s.mem.load : s.tiles.length, onLoad = s.mem.load != null ? onN * load / Math.max(1, s.tiles.length) : onN;
    peak = Math.max(peak, s.tiles.length); peakLoad = Math.max(peakLoad, load); maxLeft = Math.max(maxLeft, s.left); shownMax = Math.max(shownMax, s.mem.shown);
    if (load > Math.max(keep, onLoad) + 0.01) want(P + 'budget held @' + i, false, { load, tiles: s.tiles.length, keep, on: onN });
    if (s.left !== 0) want(P + 'left=0 @' + i, false, s.left);
    const under = s.tiles.filter(t => t.on && t.ok && t.k.split('/')[1] !== String(s.lod) && !t.hid);
    if (under.length) want(P + 'under-lod hidden @' + i, false, under.map(t => t.v + '/' + t.k).slice(0, 5));
    if (s.mem.decQ || s.mem.decN) want(P + 'decode drained @' + i, false, { q: s.mem.decQ, n: s.mem.decN });
  } } finally { if (G.keep) G.keep(keep0); }
  const L = G.log(), ev = G.state().mem.evicted - ev0;
  want(P + 'walked past the budget', peakLoad >= keep * 0.8 || ev > 0, { peak, peakLoad, keep, evicted: ev, steps });
  want(P + 'eviction ran', ev > 0 || peakLoad <= keep + 0.01, { evicted: ev, peak, peakLoad, keep });
  want(P + 'no JS error', L.errors.length === 0, L.errors.slice(0, 3));
  want(P + 'no stuck tile', G.state().tiles.filter(t => !t.ok).length === 0, G.state().tiles.filter(t => !t.ok).map(t => t.k).slice(0, 5));
  await G.go(h0 || '#');
  if (o._want) return null;
  return `stress ${kg} ${R.fail ? 'FAIL' : 'PASS'} ${R.ok + R.fail} checks, ${R.fail} failed · ${((Date.now() - t0) / 1000).toFixed(1)}s · keep ${keep} peak ${peak} evicted ${ev} shownMax ${shownMax} maxLeft ${maxLeft} · fetch ${str(L.fetch)}` + (R.lines.length ? '\n' + R.lines.join('\n') : '');
}

/* ── matrix(kg, o): every profile × overlay combination by share link, each through layersOf — the view-model contract
   (docs/ne-glyph.md §view model). lods: [1] default (z=400); 2 (z=20) and 0 (z=200) add the change/subsidy combos only (trees need
   the near tiles, relief fades past 300×). One line per failing combo; `verbose` lists each combo as it passes. ── */
/* jump: a zoom-OUT in one step (a link, back, the find box) from deep in, with fades running — the page must keep its animation frames.
   Chromium composites a fading SVG group as a layer rastered at the scale of the moment; carried across a 16×–167× jump out, the compositor
   draws millions of missing-tile quads and the page gets no frame for minutes (setVB → vbJump switches transitions and animations off for
   the frame of the jump, svg.jmp). Each case: go deep, start fades, jump without settling, count frames. ~8 s. run() includes it ({jump:false} skips). */
export async function jump(kg, o) {
  o = o || {}; kg = kg || '63330'; const G = window.neGlyph; if (!G) return 'FAIL no window.neGlyph — run on the landing page /';
  const t0 = Date.now(), R = { ok: 0, fail: 0, lines: [] }, SET = o.settle || 20000, P = (o.P || '') + 'jump ';
  const want = o._want || ((k, cond, d) => { if (cond) { R.ok++; if (o.verbose) R.lines.push('ok ' + k); } else { R.fail++; R.lines.push('FAIL ' + k + (d != null ? ': ' + str(d) : '')); } return !!cond; });
  const h0 = location.hash, svg = document.querySelector('svg.glyph'), seen = [];
  const cases = [
    ['street level with tree heights → the KG card', ['#kg=' + kg + ';full;trees=h;z=4000'], '#kg=' + kg + ';open'],
    ['z 400 with overlays still fading in → the KG card', ['#kg=' + kg + ';full;z=400', '!#kg=' + kg + ';v=obs;change;full;subsidy;z=400'], '#kg=' + kg + ';open'],
    ['street level, observed + change → Austria', ['#kg=' + kg + ';v=obs;change;full;z=4000'], '#z=1' /* a bare # is no view at all: the page stays where it is */],
    ['z 400 → the KG card (settled)', ['#kg=' + kg + ';full;z=400'], '#kg=' + kg + ';open'],
    ['z 300 with the view still fading → street level (zoom-in)', ['#kg=' + kg + ';v=obs;full;trees;z=300', '!#kg=' + kg + ';full;trees;subsidy;z=300'], '#kg=' + kg + ';full;trees=h;z=4000'],
    ['Austria → street level (zoom-in)', ['#z=1'], '#kg=' + kg + ';full;v=obs;z=4000'],
  ];
  for (const [name, pre, to] of cases) {
    for (const h of pre) { if (h[0] === '!') await G.go(h.slice(1)); /* not settled: its fades are what the jump must not carry */ else { await G.go(h); await G.settled(SET); } }
    /* the invariant itself, not only its symptom: the write that changes the scale sets .jmp, and with it set nothing inside the map is mid-fade */
    const z0 = G.state().z, inv = { jmp: false, run: [] }, mo = new MutationObserver(() => { if (inv.jmp || !svg.classList.contains('jmp')) return; inv.jmp = true; inv.run = document.getAnimations().filter(a => a.playState === 'running' && a.effect && a.effect.target && svg.contains(a.effect.target)).map(a => (a.transitionProperty || a.animationName || '?') + ' ' + (a.effect.target.getAttribute('class') || a.effect.target.tagName)); });
    mo.observe(svg, { attributes: true, attributeFilter: ['class'] }); await G.go(to); await sleep(0); mo.disconnect();
    want(P + name + ': the scale change switched the fades off (.jmp set, no animation running in the map)', inv.jmp && !inv.run.length, inv);
    const n = await framesIn(1500); seen.push(n);
    if (!want(P + name + ': frames keep coming', n >= 5, { frames_in_1500ms: n, z_from: z0, z_to: G.state().z, /* what to bisect: every animation running anywhere + the classes of the moment (docs/ne-glyph.md §No frames: scripts/glyph_stall_rate.sh) */ svg: svg.getAttribute('class'), main: svg.parentNode.className, running: document.getAnimations().filter(a => a.playState === 'running' && a.effect && a.effect.target).map(a => (a.transitionProperty || a.animationName || '?') + ' ' + a.effect.target.tagName.toLowerCase() + '.' + String(a.effect.target.getAttribute('class') || '').split(' ')[0]).slice(0, 12), repro: "go('" + pre[pre.length - 1].replace(/^!/, '') + "') → G.go('" + to + "')" })) { const w = await framesBack(240000); R.lines.push('  frames ' + (w < 0 ? 'still gone after 240 s' : 'back after ' + w + ' ms')); }
    await G.settled(SET); await sleep(100);
    want(P + name + ': the jump class is gone once it has landed', !svg.classList.contains('jmp'), svg.getAttribute('class'));
  }
  /* the same stall without any jump: a GROUP inside the map that fades (opacity) at street level is a composited layer in user units. The point marker did, a second after a link landed — it fades by paint now. Rule + symptom: the marker comes and goes at z 4000, its group never transitions opacity, frames keep coming */
  { const ll = G.locate().center || [16.24589, 48.00721], hp = '#pt=' + ll[0].toFixed(5) + ',' + ll[1].toFixed(5) + ';pn=soak;full;trees=h;z=4000';
    await G.go(hp); await G.settled(SET); const g = svg.querySelector('g.pt'), cs = g ? getComputedStyle(g) : null, tp = cs ? cs.transitionProperty + ' ' + cs.transitionDuration + ' opacity ' + cs.opacity : ''; /* the default 'all 0s' is no fade */
    want(P + 'marker: its group does not fade as a layer (no timed transition, opacity 1 on g.pt)', !!cs && !/[1-9]/.test(cs.transitionDuration) && cs.opacity === '1', tp);
    /* THE DEPTH RULE, checked itself (deterministic — the stall it causes is a rate, 1 run in 3 to 1 in 12): at street level nothing inside the map runs a transition or animation of opacity / transform (compositor layers in user units; --ga / paint properties instead). Sampled every frame through the toggles: selection veil, tile fade-in, ping, marker, tree rings all pass by here */
    const bad = {}, deepSee = () => { if (!svg.classList.contains('z-nr') && !svg.classList.contains('hi')) return; for (const a of document.getAnimations()) { const t = a.effect && a.effect.target; if (!t || a.playState !== 'running' || !(t === svg || svg.contains(t))) continue; const ps = a.transitionProperty ? [a.transitionProperty] : Object.keys((a.effect.getKeyframes()[0]) || {}); for (const q of ps) if (/^(opacity|transform|scale|rotate|translate|filter)$/.test(q)) bad[q + ' ' + t.tagName.toLowerCase() + '.' + String(t.getAttribute('class') || '').replace(/ /g, '.')] = 1; } };
    let seeOn = true; (async () => { while (seeOn) { deepSee(); await new Promise(r => requestAnimationFrame(r)); } })();
    let lo = 99; for (let i = 0; i < 3; i++) { G.go('#kg=' + kg + ';full;trees=h;z=4000'); await sleep(120); G.go(hp); const n = await framesIn(1000); lo = Math.min(lo, n); }
    /* the same at mid depth: overlays switched on and off at z 250 (before the rule: an Overlap layer of 500 000 px) */ G.go('#kg=' + kg + ';v=obs;full;relief;ortho;trees;z=250'); await sleep(900); G.go('#kg=' + kg + ';v=chg;full;z=250'); await sleep(700); G.go(hp); await sleep(300);
    seeOn = false; want(P + 'deep: nothing in the map animates opacity/transform at full resolution', !Object.keys(bad).length, Object.keys(bad).slice(0, 8));
    seen.push(lo); if (!want(P + 'marker toggled at street level: frames keep coming', lo >= 4, { frames_in_1000ms: lo })) { const w = await framesBack(240000); R.lines.push('  frames ' + (w < 0 ? 'still gone after 240 s' : 'back after ' + w + ' ms')); } await G.settled(SET); }
  await G.go(h0 || '#'); await G.settled(SET);
  if (o._want) return null;
  return `jump ${kg} ${R.fail ? 'FAIL' : 'PASS'} ${R.ok + R.fail} checks, ${R.fail} failed · ${((Date.now() - t0) / 1000).toFixed(1)}s · frames in 1.5 s after each jump: ${seen.join(' ')}` + (R.lines.length ? '\n' + R.lines.join('\n') : '');
}

export async function matrix(kg, o) {
  o = o || {}; kg = kg || '63330'; const G = window.neGlyph; if (!G) return 'FAIL no window.neGlyph — run on the landing page /';
  const t0 = Date.now(), R = { ok: 0, fail: 0, lines: [], warn: [] }, SET = o.settle || 20000, P = (o.P || '') + 'matrix ';
  const want = o._want || ((k, cond, d) => { if (cond) { R.ok++; if (o.verbose) R.lines.push('ok ' + k); } else { R.fail++; R.lines.push('FAIL ' + k + (d != null ? ': ' + str(d) : '')); } return !!cond; });
  let subUp = false; if (o.subsidy !== false) { const r = await fetch('/api/v1/ne/glyph/sub', { credentials: 'omit' }); subUp = r.status === 200; if (!subUp) R.warn.push('subsidy peer down (' + r.status + ')'); }
  const h0 = location.hash, lods = o.lods || [1], Z = { 0: 200, 1: 400, 2: 20 }, combos = [];
  for (const lod of lods) for (const v of ['', 'obs']) for (let m = 0; m < 128; m++) {
    const c = { v, change: !!(m & 1), sub: !!(m & 2), trees: !!(m & 4), relief: !!(m & 8), diff: !!(m & 16), ortho: !!(m & 32), roads: !!(m & 64), lod };
    if (c.roads && (o.roads === false || lod === 0 || (lod === 2 && (m & 63)) || (m & 63) > 1 && (m & 63) !== 4 && (m & 63) !== 8 && (m & 63) !== 32 && (m & 63) !== 2)) continue; /* roads: alone, with change, with subsidy, with trees, with relief, with photo */
    if (c.ortho && (o.ortho === false || lod === 0 || (lod === 2 && (m & 31)) || (m & 31) > 1 && (m & 31) !== 4 && (m & 31) !== 8)) continue; /* photo: alone, with change, with trees, with relief */
    if (lod === 0 && (c.trees || c.relief)) continue;
    if (lod === 2 && (c.relief || (c.trees && (m & 11)) || (c.diff && (m & 15) !== 16))) continue; /* lod 2: trees alone / with diff, diff alone, photo alone, roads alone */
    if (c.diff && (o.diff === false || (m & 15) > 1 && (m & 15) !== 4 && (m & 15) !== 8)) continue; /* diff: alone, with change, with trees, with relief — the view-model shape, not every product */
    if ((o.trees === false && c.trees) || (o.relief === false && c.relief) || (o.subsidy === false && c.sub)) continue;
    combos.push(c);
  }
  let n = 0;
  for (const c of combos) {
    const h = '#kg=' + kg + (c.v ? ';v=' + c.v : '') + (c.change ? ';change' : '') + (c.diff ? ';diff' : '') + (c.sub ? ';subsidy' : '') + (c.trees ? ';trees' : '') + (c.relief ? ';relief' : '') + (c.ortho ? ';ortho' : '') + (c.roads ? ';roads' : '') + ';full;z=' + Z[c.lod];
    const name = P + (c.v || 'declared') + (c.change ? '+change' : '') + (c.diff ? '+diff' : '') + (c.sub ? '+subsidy' : '') + (c.trees ? '+trees' : '') + (c.relief ? '+relief' : '') + (c.ortho ? '+photo' : '') + (c.roads ? '+roads' : '') + '/' + Z[c.lod];
    if (G.logReset) G.logReset();
    const tg = performance.now(); await G.go(h); await sleep(150); let s = await G.settled(SET);
    const until = Date.now() + SET; while ((s.reliefLeft > 0 || s.orthoLeft > 0 || (s.subsidy && !s.subsidyLoaded && subUp)) && Date.now() < until) { await sleep(150); s = G.state(); }
    if (o._states) o._states.push([h, Math.round(performance.now() - tg), 0]);
    const f0 = R.fail; await layersOf({ want, G, subUp, warn: R.warn }, name, s, { view: c.v, change: c.change, diff: c.diff, sub: c.sub, trees: c.trees, relief: c.relief, ortho: c.ortho, roads: c.roads, lod: c.lod });
    const L = G.log ? G.log() : { errors: [] }; want(name + ' no js errors', L.errors.length === 0, L.errors.map(x => x.m + ' @' + x.at));
    if (o.verbose && R.fail === f0) R.lines.push('ok ' + name); n++;
  }
  if (!o._want) await G.go(h0 || '#');
  if (o._want) return R.lines.length ? R.lines.join('\n') : null;
  return `matrix ${kg} ${R.fail ? 'FAIL' : 'PASS'} ${n} combos, ${R.ok + R.fail} checks, ${R.fail} failed · ${((Date.now() - t0) / 1000).toFixed(0)}s` + (R.warn.length ? ' · warn: ' + R.warn.join('; ') : '') + (R.lines.length ? '\n' + R.lines.join('\n') : '');
}

/* ── pack(hash, o): the take-along (ne_glyph_offline.go, docs/ne-glyph.md §Take-along) end to end ────────────────────────────
   chooser (frame, cancel = nothing changed, keep = the framed box) → the pack loads while the map stays usable → the network goes
   away → every layer, zoom and the finder (walk, tree in sight, tallest in range) inside the box must paint from the pack with no
   failed picture, no JS error, no busy button → resize, release → the page is live again. Every wait is bounded. */
export async function pack(hash, o) {
  o = o || {}; const G = window.neGlyph; if (!G) return 'FAIL no window.neGlyph — run on the landing page /';
  if (!G.offline || !G.fault) return 'FAIL neGlyph.offline missing — stale page script, reload';
  const t0 = Date.now(), R = { ok: 0, fail: 0, lines: [], warn: o._warn || [] }, SET = o.settle || 15000;
  const want = o._want || ((k, cond, d) => { if (cond) { R.ok++; if (o.verbose) R.lines.push('ok ' + k); } else { R.fail++; R.lines.push('FAIL ' + k + (d != null ? ': ' + str(d) : '')); } return !!cond; });
  const h = hash || '#pt=16.24589,48.00721;pn=position;full;trees=h;sight;at=5861,1320,4000', h0 = location.hash;
  const m = /pt=([\d.]+),([\d.]+)/.exec(h), fig = document.querySelector('figure.glyph');
  const cap = (p, ms) => Promise.race([p, sleep(ms)]);
  const had = G.offline().on; if (had) { G.offline(false); await sleep(300); } /* an area already held (the whole soak run on a pack): the step starts from none and takes it back at the end */
  const settle = async (ms) => { await sleep(200); await cap(G.settled(SET), SET + 500); const until = Date.now() + 5000; let s = G.state(); while ((s.reliefLeft > 0 || s.orthoLeft > 0) && Date.now() < until) { await sleep(150); s = G.state(); } if (ms) await sleep(ms); return G.state(); };
  const busy = () => Array.from(document.querySelectorAll('.glyph-view .busy, .gt-d.busy')).map(e => e.className.replace(/\s+/g, ' ').trim());
  const stuck = s => s.tiles.filter(t => t.on && !t.ok).map(t => t.k + (t.v ? ':' + t.v : ''));
  { let n = 0, on = true; const f = () => { n++; if (on) requestAnimationFrame(f); }; requestAnimationFrame(f); await sleep(600); on = false; if (n < 5) return 'FAIL pack: this tab gets no animation frames (' + n + ' in 0.6 s) — a throttled or hidden tab cannot zoom; bring it to the front / restart the browser'; }
  await cap(G.go(h), 8000); let s = await settle(300);
  let lon = m ? +m[1] : 0, lat = m ? +m[2] : 0; if (!m) { const ll = G.lonlat(s.vb[0] + s.vb[2] / 2, s.vb[1] + s.vb[3] / 2); lon = ll[0]; lat = ll[1]; }
  /* pinned like a hand would: off, a fix, the second tap (a link's pt= is a place, not the reader) */
  G.locate(false); await sleep(500); G.locate({ lon, lat, acc: 6 }); await sleep(700); G.locate(true); await sleep(2200); G.locate({ heading: 40 }); await settle(600);
  want('pack the finder is on (pinned, ;sight)', G.sight().want === true && /;sight/.test(location.hash), { sg: G.sight(), hash: location.hash });
  const P = 'pack ';
  if (!want(P + 'full resolution at the spot', G.state().full, pickState(G.state()))) return done();

  /* 1 · the chooser: frame + veil, a size, cancel changes nothing */
  const z0 = G.state().z, fs0 = fig.classList.contains('fs'); G.offline('pick'); await sleep(1400); let f = G.offline();
  want(P + 'chooser: the view did not move (no zoom, no full screen), frame holds the spot, size told', Math.abs(G.state().z - z0) < z0 * .001 && fs0 === fig.classList.contains('fs') && !!f.pick && !!f.pick.box && f.pick.box[0] < lon && lon < f.pick.box[2] && f.pick.box[1] < lat && lat < f.pick.box[3] && /km .* needs about \d+ of \d+/.test(f.pick.text) && fig.classList.contains('of-pk') && !!document.querySelector('.glyph-ofp .f'), f.pick);
  want(P + 'chooser: nothing fetched yet', !f.on && f.held === 0, f);
  G.offline('cancel'); await sleep(900); f = G.offline();
  want(P + 'chooser cancel: off, view and link as before', !f.on && !f.pick && !fig.classList.contains('of-pk') && !document.querySelector('.glyph-ofp') && !/offline/.test(location.hash) && Math.abs(G.state().z - z0) < z0 * .05, { f, z: G.state().z, z0, hash: location.hash });

  /* 2 · keep: loads while the map stays live */
  /* the frame is the map as it is: the reader zooms out to the area of a walk (~1.2 km wide here), the page never does */
  { const v = G.state().vb; await cap(G.go(location.hash.replace(/;at=[^;]*/, '') + ';at=' + (v[0] + v[2] / 2).toFixed(0) + ',' + (v[1] + v[3] / 2).toFixed(0) + ',480'), 6000); await settle(300); }
  want(P + 'an area can be chosen at this zoom (row offered)', G.offline().fit === true, G.offline().fit);
  G.logReset(); G.offline('pick'); await sleep(1400); const pb = G.offline().pick; want(P + 'chooser: keep is open', !!pb && !pb.no, pb); G.offline('keep'); await sleep(700); f = G.offline();
  want(P + 'keep: on, the framed box, ;offline=WxH in the link', f.on && !!f.box && !!pb && Math.abs(f.box[0] - pb.box[0]) < 2e-4 && Math.abs(f.box[3] - pb.box[3]) < 2e-4 && /;offline=\d+x\d+/.test(location.hash) && f.total > 50, { f: { on: f.on, box: f.box, total: f.total }, pb, hash: location.hash });
  let gap = 0, last = performance.now(), live = true; const tick = () => { const n = performance.now(); if (n - last > gap) gap = n - last; last = n; if (live) requestAnimationFrame(tick); }; requestAnimationFrame(tick);
  const c = G.state().vb; await cap(G.go(location.hash.replace(/;at=[^;]*/, '') + ';at=' + (c[0] + c[2] * .5 + 3).toFixed(0) + ',' + (c[1] + c[3] * .5).toFixed(0) + ',2500'), 6000); /* the reader carries on meanwhile */
  let said = 0, seen = 0; const until = Date.now() + (o.load || 120000); while (Date.now() < until && G.offline().st === 'load') { seen++; if (/offline area/.test((document.querySelector('.gt-n.n') || { textContent: '' }).textContent)) said++; await sleep(400); } live = false; f = G.offline();
  want(P + 'the status note named the pack while it loaded', said > 0 || seen < 4 /* in before anybody could read it */, { said, seen });
  want(P + 'ready, nothing failed, inside the budget', f.st === 'ready' && f.bad === 0 && f.bytes <= f.cap && f.held > 50, { st: f.st, n: f.n, total: f.total, bad: f.bad, left: f.left, mb: (f.bytes / 1048576).toFixed(1), cap: f.cap / 1048576 });
  want(P + 'the finder\'s photo is in the pack', f.by && f.by.photo > 50, f.by);
  want(P + 'map stayed live while loading (longest frame gap < 400 ms)', gap < 400, Math.round(gap));
  want(P + 'progress line + outline', /km/.test(f.line) && !!document.querySelector('figure.glyph .ofb') && fig.classList.contains('of-on'), { line: f.line, cls: fig.className });
  let L = G.log(); want(P + 'load: no js error', L.errors.length === 0, L.errors.map(x => x.m + ' @' + x.at));
  R.lines.push(`  pack: ${f.w}×${f.h} m · ${f.held} answers · ${(f.air / 1048576).toFixed(1)} MB air · ${(f.bytes / 1048576).toFixed(1)} of ${Math.round(f.cap / 1048576)} MB · ${((Date.now() - t0) / 1000).toFixed(0)} s · ${Object.keys(f.by || {}).sort().map(k => k + ' ' + f.by[k]).join(', ')}`);

  /* 3 · no network: every layer, every zoom, the finder */
  G.fault('offline'); G.logReset(); const hit0 = f.hit + f.alt, mh0 = f.missHard, asked = {};
  const base = location.hash.replace(/;at=[^;]*/, '').replace(/;to=[^;]*/, ''), xy = G.xy(lon, lat), at = z => ';at=' + xy[0].toFixed(0) + ',' + xy[1].toFixed(0) + ',' + z;
  const look = async (k) => { s = await settle(300); want(P + 'offline ' + k + ': left=0, no picture failed', s.left === 0 && stuck(s).length === 0, { left: s.left, stuck: stuck(s) }); want(P + 'offline ' + k + ': no busy button', busy().length === 0, busy());
    /* whole: no point of the view without a shown picture (declared at any level, photo and relief when on), and nothing asked that can only fail */
    const o = G.offline(), g = o.gaps; o.missed.forEach(u => { if (/glyph\/tile\?|\.jpeg|\.png|\.avif|\.webp|\/trees\/bbox/.test(u)) asked[u] = k; });
    want(P + 'offline ' + k + ': the view is whole (picture, photo, relief)', !!g && g.pic === 0 && g.photo === 0 && g.relief === 0 && !g.ground, { gaps: g, z: s.z, lod: s.lod, underMiss: s.mem && s.mem.underMiss }); };
  G.ortho(true); await sleep(200);
  /* from street level out to the last zoom of the near levels (112 = just inside HI_LOD0): past the area the coarser level stands in */
  for (const z of [4000, 1500, 600, 300, 150, 112]) { await cap(G.go(base + at(z)), 6000); await look('z=' + z); }
  G.relief(true); for (const z of [112, 300, 1500]) { await cap(G.go(base + at(z)), 6000); await look('relief z=' + z); } G.relief(false);
  await cap(G.go(base + at(2500)), 6000); await settle(200);
  G.view('obs'); await look('observed'); G.view(''); await look('declared');
  G.change(true); await look('change'); G.change(false);
  /* the relief's looks: each has its own squares at the peer */
  if (G.offline().all) for (const m of ['shade', 'ground', 'traces', 'slope', 'height']) for (const z of [300, 2500]) { await cap(G.go(base + at(z)), 6000); G.relief(true, m); await look('relief ' + m + ' z=' + z); }
  G.relief(true, 'shade'); await look('relief'); G.relief(false);
  G.roads(true); await look('roads'); G.roads(false);
  G.ortho(false); await look('photo off'); G.ortho(true); await look('photo on');
  /* a walk of 240 m to the north-east, turning: follow + tree in sight from the pack */
  if (!G.sight().want) { G.locate(true); await sleep(400); } want(P + 'offline: the finder is still on', G.sight().want === true, G.sight());
  let named = 0; for (let i = 1; i <= 6; i++) { G.locate({ lon: lon + i * 0.00038, lat: lat + i * 0.00026, acc: 6 }); G.locate({ heading: (40 + i * 50) % 360 }); await sleep(900); if (G.sight().tree) named++; }
  await look('walk'); want(P + 'offline walk: a tree in sight was named', named > 0, G.sight());
  /* a card whose sources cannot answer stands still: no fade per failed request, nothing asked in a loop (it was fail → repaint → ask, five times a second, the finder's line blank most of the time) */
  { const inr = document.querySelector('.glyph-tip').firstElementChild, nf = () => { const q = G.log().fetch, c = k => (q[k] || {}); return (c('api').err || 0) + (c('api').off || 0) + (c('peer').err || 0) + (c('peer').off || 0); }; let fades = 0, gone = 0; const mo = new MutationObserver(() => { if (inr.style.opacity === '0') fades++; }); mo.observe(inr, { attributes: true, attributeFilter: ['style'] });
    G.locate(false); await sleep(400); G.locate({ lon, lat, acc: 6 }); await sleep(500); G.locate(true); await sleep(2500); const n0 = nf(); fades = 0;
    for (let i = 0; i < 16; i++) { G.locate({ heading: (40 + i * 7) % 360 }); await sleep(250); if (inr.style.opacity === '0' || !inr.querySelector('.tsh.sg')) gone++; } mo.disconnect();
    want(P + 'offline, pinned without network: the card stands still (no fade, line there, no request loop)', fades <= 1 && gone <= 1 && nf() - n0 <= 6, { fades, gone, asked: nf() - n0 }); }
  const g = G.guide('tallest'); await sleep(700); const sg = G.sight();
  want(P + 'offline: tallest in range found and led to', !!sg.guide && sg.guide.h > 0 && /tall/.test(sg.text), { g, sg });
  G.guide(null); await sleep(200);
  G.trees(false); await sleep(200); G.trees(true); await look('trees again');
  f = G.offline(); L = G.log();
  want(P + 'offline: served from the pack', f.hit + f.alt - hit0 > 20, { hit: f.hit, alt: f.alt, hit0 });
  want(P + 'offline: nothing was asked that the pack does not hold (no picture, photo, relief or crown request that can only fail)', f.missHard === mh0, { n: f.missHard - mh0, asked });
  want(P + 'offline: no js error', L.errors.length === 0, L.errors.map(x => x.m + ' @' + x.at));

  /* 4 · smaller, then released; the page is live again */
  G.locate({ lon, lat, acc: 6 }); const b1 = f.bytes; G.offline({ w: 500, h: 500 }); await sleep(900); f = G.offline();
  want(P + 'resize: 500 × 500 m, trimmed, link follows', f.on && f.w === 500 && f.h === 500 && f.bytes <= b1 && /;offline=500x500/.test(location.hash), { w: f.w, h: f.h, bytes: f.bytes, b1, hash: location.hash });
  G.fault(null); G.offline(false); await sleep(600); f = G.offline();
  want(P + 'release: off, empty, no token, no outline', !f.on && f.held === 0 && f.bytes === 0 && !/offline/.test(location.hash) && !fig.classList.contains('of-on'), { f, hash: location.hash });
  await sleep(2600); G.logReset(); await cap(G.go(location.hash.replace(/;at=[^;]*/, '') + at(3000)), 6000); s = await settle(600); L = G.log();
  want(P + 'live again: tiles complete, no error', stuck(s).length === 0 && s.left === 0 && L.errors.length === 0, { stuck: stuck(s), left: s.left, e: L.errors.map(x => x.m) });
  if (had) G.offline(true);
  return done();
  function done() { G.fault(null); try { if (G.offline().pick) G.offline('cancel'); if (G.offline().on) G.offline(false); } catch (e) { }
    if (o._want) return R.lines.length ? R.lines.join('\n') : null;
    const head = `pack ${R.fail ? 'FAIL' : 'PASS'} ${R.ok + R.fail} checks, ${R.fail} failed · ${((Date.now() - t0) / 1000).toFixed(1)}s` + (R.warn.length ? ' · warn: ' + R.warn.join('; ') : '');
    if (!o._want) cap(G.go(h0 || '#'), 5000); return [head].concat(R.lines).join('\n'); }
}

/* ── check(hash, o): one state in one call — expectations read off the hash itself ──────── */
/* fail-soft under faults: every fetch class (tiles, cell docs, kgs, obs peer, sub peer, relief) must fail without an uncaught promise
   or a stuck busy button, the card must carry the muted offline row, and the next interaction after the fault is lifted must heal. */
export async function offline(hash, o) {
  o = o || {}; const G = window.neGlyph; if (!G) return 'FAIL no window.neGlyph — run on the landing page /';
  if (!G.fault) return 'FAIL neGlyph.fault missing — stale page script, reload';
  const t0 = Date.now(), R = { ok: 0, fail: 0, lines: [], warn: o._warn || [] }, SET = o.settle || 20000;
  const want = o._want || ((k, cond, d) => { if (cond) { R.ok++; if (o.verbose) R.lines.push('ok ' + k); } else { R.fail++; R.lines.push('FAIL ' + k + (d != null ? ': ' + str(d) : '')); } return !!cond; });
  const h = hash || '#kg=63330;full;v=obs;trees;z=300', h0 = location.hash, E = expectOf(h);
  const pin = async (lon, lat) => { if (G.state().pin) { G.pin(lon, lat); await sleep(250); } G.pin(lon, lat); };
  const busy = () => Array.from(document.querySelectorAll('.glyph-view .busy, .gt-d.busy')).map(e => e.className.replace(/\s+/g, ' ').trim());
  const offRow = () => !!document.querySelector('.glyph-tip .rw.off');
  const nudge = async (f) => { const c = G.state().vb; await G.go(h.replace(/;z=\d+/, '') + ';at=' + (c[0] + c[2] * f).toFixed(0) + ',' + (c[1] + c[3] * f).toFixed(0) + ',300'); };
  const settle = async (ms) => { await sleep(150); let s = await G.settled(SET); const until = Date.now() + 4000; while ((s.reliefLeft > 0 || s.orthoLeft > 0) && Date.now() < until) { await sleep(150); s = G.state(); } if (ms) await sleep(ms); return G.state(); };
  await G.go(h); await settle(300);
  const c0 = G.state().vb, ll = G.lonlat(c0[0] + c0[2] / 2, c0[1] + c0[3] / 2);
  for (const mode of ['offline', '5xx', 'peer']) {
    const P = 'offline/' + mode + ' ';
    G.logReset(); G.fault(mode);
    let seenOff = null; const offPoll = setInterval(() => { const x = G.net(); if (x.offline && !seenOff) seenOff = x; }, 300); /* the offline mark prunes 12 s after the last failed answer; a slow settle under load would outlive it — remember the first sighting */
    // interact through every fetch class: cell doc + obs peer (pin), change stats + tiles (view), apex peer (trees), sub peer, relief, pan
    await pin(ll[0], ll[1]); await sleep(500);
    G.view(E.view === 'obs' ? '' : 'obs'); G.change(!E.change); await sleep(250); G.view(E.view); G.change(!!E.change); if (E.trees) { G.trees(false); await sleep(100); G.trees(true); }
    G.subsidy(true); await sleep(300); G.relief(true); G.ortho(true); G.roads(true); await nudge(0.3);
    let s = await settle(900);
    clearInterval(offPoll); const L = G.log(), n1 = G.net(), n = n1.offline ? n1 : (seenOff || n1);
    want(P + 'no uncaught error', L.errors.length === 0, L.errors.map(x => x.m + ' @' + x.at));
    want(P + 'no busy button', busy().length === 0, busy());
    want(P + 'left=0', s.left === 0, s.left);
    want(P + 'no tile stuck ok=false', s.tiles.filter(t => !t.ok).length === 0, s.tiles.filter(t => !t.ok).map(t => t.k));
    const failed = Object.keys(L.fetch).filter(c => L.fetch[c].err || L.fetch[c]['503']);
    if (!failed.length) R.warn.push(P + 'nothing was asked (all cached) — offline row not checked');
    else {
      want(P + 'offline noted', n.offline && Object.keys(n.what).length > 0, n);
      want(P + 'card offline row', offRow(), (G.card() || '').slice(0, 120));
      if (mode === 'peer') want(P + 'faults reached a peer', failed.indexOf('peer') >= 0 || failed.indexOf('relief') >= 0 || failed.indexOf('ortho') >= 0, L.fetch);
      else if (E.full) want(P + 'faults reached tiles', failed.indexOf('tile') >= 0, L.fetch);
    }
    if (mode === 'peer') want(P + 'own tiles unaffected', !(L.fetch.tile && (L.fetch.tile.err || L.fetch.tile['503'])), L.fetch.tile);
    // lift the fault: the next interaction heals, nothing failed stays cached
    G.fault(null); G.subsidy(false); G.relief(false); G.ortho(false); G.roads(false); await sleep(2700);
    G.logReset(); await nudge(0.5); await settle(200); G.subsidy(true); await settle(1500); G.subsidy(false); await pin(ll[0], ll[1]); s = await settle(2200);
    const L2 = G.log(), n2 = G.net();
    want(P + 'recovered: tiles complete', s.tiles.filter(t => t.on && !t.ok).length === 0 && (!E.full || s.tiles.filter(t => t.on).length > 0), s.tiles.filter(t => t.on && !t.ok).map(t => t.k));
    if (E.trees) want(P + 'recovered: apex tiles', s.tiles.filter(t => t.v === 'apex' && t.on && t.ok).length > 0, s.tiles.filter(t => t.v === 'apex').length);
    want(P + 'recovered: no offline row', !offRow() && !n2.offline, { net: n2, now: Date.now(), card: (G.card() || '').slice(0, 120) });
    want(P + 'recovered: a real card', E.full ? /res 12/.test(G.card() || '') : !/^offline/.test(G.card() || ''), (G.card() || '').slice(0, 120));
    want(P + 'recovered: no busy', busy().length === 0, busy());
    want(P + 'recovered: no js errors', L2.errors.length === 0, L2.errors.map(x => x.m + ' @' + x.at));
  }
  G.fault(null); if (!o._want) await G.go(h0 || '#');
  if (o._want) return R.lines.length ? R.lines.join('\n') : null;
  const head = `offline ${R.fail ? 'FAIL' : 'PASS'} ${R.ok + R.fail} checks, ${R.fail} failed · ${((Date.now() - t0) / 1000).toFixed(1)}s`;
  return [head].concat(R.lines).join('\n');
}

/* ux(o) — the reader-facing improvements of 2026-12-04…07 (docs/ne-glyph.md §Where the matches are, §Long counts, row EXPORT), on a fixed
   scenario: a Gemeinde × a tree-height filter. One result for selection × filter (page = /glyph/area = /stats/unit, cell for cell), the where
   line and the spike map (;spots: floor, levels, walk, order, labels, hand-over to the veil), place names (;names on the roads button), a long
   count that says how long it takes instead of “…” (a Bezirk; {long:false} skips), a giant that asks for a key, the export menu (links carry
   the selection × filter, never a key), the first press on a card control + the card's corner ({press:false} skips) and full screen (× reachable, height scale clear of the card). run() includes it unless {ux:false}.
   o.adm (61630), o.bezirk (616), o.land (6), o.f ('ht>=50') pick other units. */
export async function ux(o) {
  o = o || {}; const G = window.neGlyph; if (!G) return 'FAIL no window.neGlyph — run on the landing page /';
  const t0 = Date.now(), R = { ok: 0, fail: 0, lines: [], warn: [] }, SET = o.settle || 20000, P = 'ux ', warn = o._warn || R.warn;
  const want = o._want || ((k, cond, d) => { if (cond) { R.ok++; if (o.verbose) R.lines.push('ok ' + k); } else { R.fail++; R.lines.push('FAIL ' + k + (d != null ? ': ' + str(d) : '')); } return !!cond; });
  const q = s => document.querySelector(s), qa = s => Array.from(document.querySelectorAll(s)), enc = encodeURIComponent, hNow = () => { try { return decodeURIComponent(location.hash); } catch (e) { return location.hash; } };
  const A = 'adm=' + (o.adm || '61630'), TF = o.f || 'ht>=50', h0 = location.hash;
  const until = async (fn, ms) => { const t = Date.now() + (ms || 8000); let v; while (!(v = fn()) && Date.now() < t) await sleep(150); return v; };
  const go = async h => { await G.go(h); await sleep(200); return G.settled(SET); };
  /* the selection's own count has landed: no bin pending, no “…” at the end of the readout */
  const fw = async (spots) => { await until(() => { const f = G.filter(); return !(f.pending > 0 || (f.bins === 0 && f.f) || /\u2026/.test(f.readout.split(/ \u00b7 (?=[^\u00b7]*\bin view\b)/)[0] /* the selection's / frame's line; the view's follows as “… cells in view · …” */)) && (!spots || G.spots().loaded); }, 60000); await sleep(300); return G.filter(); };
  const J = async u => { const r = await fetch(u, { credentials: 'omit', cache: 'no-cache' }); let j = null; try { j = await r.json(); } catch (e) { } return { s: r.status, j }; };
  const hw = () => q('.lg12 .rw.hw'), hwT = () => { const e = hw(); return e ? e.innerText.replace(/\s+/g, ' ').trim() : ''; }, hb = k => { const e = hw(); return e ? e.querySelector('button[data-hot="' + k + '"]') : null; };
  const lead = s => { const m = /^\s*([\d\u202f\u00a0 ]+)(?: of |\/)/.exec(s || ''); return m ? +m[1].replace(/\D/g, '') : null; }; /* “31 of 272 k cells …” → 31; a rounded “5.8 k” → null */
  if (G.logReset) G.logReset(); G.filter('');
  /* the finder of an earlier section (pack ends pinned) folds every card it shows (sgFold): the fold checks below start from a card that is the reader's */
  try { if (G.locate && G.locate().on) { G.locate(false); await sleep(300); } } catch (e) { }

  /* ── 1. one result: selection × filter ── */
  let s = await go(`#${A};full;f=${TF}`), F = await fw();
  let ar; for (let t = Date.now() + 60000; ;) { ar = await J(`/api/v1/ne/glyph/area?u=${enc(A)}&f=${enc(TF)}`); if (!(ar.j && ar.j.pending) || Date.now() > t) break; await sleep(Math.min(3000, ar.j.job && ar.j.job.retry_ms || 1000)); }
  F = await fw(); /* the view's own count (cold filter bins: fw waits for the selection's part only) */ await until(() => !/\u2026/.test(G.filter().readout), 45000); F = G.filter(); const un = await J(`/api/v1/ne/stats/unit?${A}&f=${enc(TF)}`);
  const nA = ar.j && ar.j.figures ? ar.j.figures.cells_n : null, nU = un.j && un.j.unit ? un.j.unit.cells_n : null, nP = lead(F.readout);
  want(P + 'result block: one set of figures, no “…” left', !!q('.lg12 .rsb') && /(of |\/).* cells/.test(F.readout) && !/\u2026/.test(F.readout) && !/counting/.test(G.legend()), { readout: F.readout, legend: G.legend().slice(0, 120) });
  want(P + 'count: /glyph/area = /stats/unit (same cells, invariant 7b)', ar.s === 200 && un.s === 200 && ar.j.pending === false && nA > 0 && nA === nU && ar.j.figures.unit_cells_n > nA, { area: ar.j && ar.j.figures, unit: un.j && un.j.unit && un.j.unit.cells_n });
  if (nP != null) want(P + 'count: the page says the server figure', nP === nA, { page: F.readout, api: nA });
  /* the unit's tree total is the count's own (unit_trees_n: the trees of the cells it walked) — exact with the count, so the selection's line carries no ≈ once it is, and never two in one pair */
  if (ar.j && ar.j.figures && ar.j.figures.trees_n > 0) { const fg = ar.j.figures, sl = (q('.gf-n.two .sl') || {}).textContent || '', tp = (/[·\u00b7][^·\u00b7]*trees/.exec(sl) || [''])[0];
    want(P + 'count: the unit\u2019s tree total comes with the count', fg.unit_trees_n >= fg.trees_n, { trees_n: fg.trees_n, unit_trees_n: fg.unit_trees_n });
    if (tp) want(P + 'filter row: tree pair \u2014 exact count has no \u2248, an estimate one', (tp.match(/\u2248/g) || []).length <= (ar.j.approx ? 1 : 0), { trees: tp, approx: ar.j.approx }); }
  /* one home per figure: under a filter the ROW says them — the selection's line, then the view's, the same shape (count of total · scope · area of total · trees of total) — and no corner note repeats one; the note steps away while the unit's card is open */
  { const ls = qa('.gf-n.two .sl, .gf-n.two .vw').map(e => e.textContent), nt = q('.gt-n.iv.n'), ch = q('.glyph-trn.on'), st = G.state();
    want(P + 'filter row: selection line + view line, each with its totals', ls.length === 2 && /(of |\/).*selected/.test(ls[0]) && /(of |\/).*in view/.test(ls[1]) && !/selected|in frame/.test(ls[1]), ls);
    want(P + 'corner: no filtered figure beside the row', !q('.gt-n.n .fi') && !(ch && /\d/.test(ch.textContent)) && !(nt && /\d/.test(nt.textContent)), { note: nt && nt.textContent, chip: ch && ch.textContent });
    if (st.cardOn && st.floating && st.picked) want(P + 'corner note away while the unit card is open', !nt && !ch, { note: nt && nt.textContent, chip: ch && ch.textContent });
    const fn = q('.gf-n.two'); if (fn && fn.classList.contains('cut')) { fn.click(); await sleep(150); const open = fn.classList.contains('xp') && qa('.gf-n.two .sl, .gf-n.two .vw').every(e => e.scrollWidth <= e.clientWidth + 1); fn.click(); await sleep(150); want(P + 'filter row: a cut line unfolds on a tap and folds back', open && !fn.classList.contains('xp'), { open, cls: fn.className }); } }
  /* async figures: while the view's veil / tree tiles land, the view line holds ONE estimate (≈ … “…”) and a held place for the tree total (“of …”) — no sum counting up tile by tile, no partial total (22k of 1.6M beside a frame of 19M) — and then settles by itself */
  { const t0 = G.state().trees, h1 = location.hash, c = G.state().vb, vw = () => { const e = q('.gf-n.two .vw') || q('.gf-n.two .sl'); return e ? e.textContent : ''; }, tot = t => { const m = /[·\u00b7]\s*[\u2248\s]*[\d.,\s\u202f]+[kM]?\s*(?:of |\/)\s*\u2248?\s*([\d.,\u202f\s]+[kM]?)\s*trees/.exec(t); return m ? m[1].replace(/\s/g, '') : ''; }, lead = t => (/^[\s·\u00b7]*(\u2248?\s*[\d.,\u202f]+\s*[kM]?)/.exec(t) || [])[1] || '';
    if (!t0) G.trees(true);
    await G.go(h1.replace(/;at=[^;]*/, '') + ';at=' + (c[0] + c[2] * .5 + c[2] * .9).toFixed(0) + ',' + (c[1] + c[3] * .5).toFixed(0));
    const seen = [], pendLead = new Set(), tots = new Set(); for (let t = Date.now() + 20000; Date.now() < t;) { const v = vw(); if (v && seen[seen.length - 1] !== v) { seen.push(v); if (/\u2026\s*$/.test(v)) { if (lead(v)) pendLead.add(lead(v)); } const tt = tot(v); if (tt) tots.add(tt); } if (v && !/\u2026/.test(v) && !(G.filter().pending > 0)) { await sleep(700); if (vw() === v) break; } await sleep(100); }
    const fin = vw();
    want(P + 'async row: the view line settles (no “…” left)', !!fin && !/\u2026/.test(fin), seen.slice(-4));
    want(P + 'async row: one tree total only — never a partial sum', tots.size <= 1, { tots: [...tots], seen: seen.slice(-6) });
    want(P + 'async row: while loading the cells are one estimate, not a running sum', pendLead.size <= 3 && [...pendLead].filter(x => !/\u2248/.test(x)).length <= (pendLead.size > 1 ? 1 : 3), { pending: [...pendLead].slice(0, 8) });
    if (!t0) G.trees(false); await go(h1); F = await fw(); }
  want(P + 'where line offers the map (“show on map”, off)', !!hb('t') && /show on map/.test(hb('t').textContent) && hb('t').getAttribute('aria-pressed') === 'false' && !/where\s*where/i.test(hwT()), hwT());

  /* the in-view part folds under the result block (every card the same handle); the link carries ;fold */
  { const tp = q('.glyph-tip'), ib = () => q('.glyph-tip .lg12 > .ivc-h .ivc-b'), was = tp.classList.contains('ivc');
    if (ib()) { if (tp.classList.contains('min')) { q('.glyph-mn').click(); await sleep(500); } if (was) { ib().click(); await sleep(400); }
      const rows = () => [...tp.querySelectorAll('.lg12 > .ivc-h ~ *')].filter(e => e.offsetParent).length, n0 = rows(); ib().click(); await sleep(400);
      want(P + 'in view folds: rows gone, result block stays, ;fold in the link', tp.classList.contains('ivc') && rows() === 0 && n0 > 0 && !!q('.lg12 .rsb') && ib().getAttribute('aria-expanded') === 'false' && /;fold(;|$)/.test(location.hash), { n0, rows: rows(), hash: location.hash });
      ib().click(); await sleep(400); want(P + 'in view unfolds again', !tp.classList.contains('ivc') && rows() === n0 && !/;fold/.test(location.hash) && ib().getAttribute('aria-expanded') === 'true', { rows: rows(), hash: location.hash });
      if (was) { ib().click(); await sleep(300); }
      /* the window chevron: one line (name · kind · funnel count), and the controls that stay do not move */
      const mnB = q('.glyph-mn'), xB = q('.glyph-x'), at = e => { const r = e.getBoundingClientRect(); return e.offsetParent ? Math.round(r.left) + ',' + Math.round(r.top) : ''; };
      if (mnB && mnB.offsetParent && !tp.classList.contains('min')) { const p0 = [at(mnB), at(xB), at(tp).split(',')[1]]; mnB.click(); await sleep(600);
        const mc = q('.glyph-tip .mnx .mc'), p1 = [at(mnB), at(xB), at(tp).split(',')[1]];
        want(P + 'folded card: one line with the count, × and chevron where they were', tp.classList.contains('min') && !!mc && /\d.* of \d/.test(mc.textContent) && tp.offsetHeight < 60 && p0.join() === p1.join() && /;min(;|$)/.test(location.hash), { p0, p1, h: tp.offsetHeight, line: mc && mc.textContent, hash: location.hash });
        mnB.click(); await sleep(600); want(P + 'folded card unfolds in place', !tp.classList.contains('min') && [at(mnB), at(xB)].join() === p0.slice(0, 2).join(), { p0, now: [at(mnB), at(xB)] }); } }
    else want(P + 'in view heading carries the fold handle', false, G.legend().slice(0, 120)); }

  /* ── 2. ;spots — the spike map of the finished count ── */
  const tree0 = G.state().trees; if (hb('t')) hb('t').click(); F = await fw(true); await sleep(500); let sp = G.spots(); s = G.state();
  const hov = q('svg.glyph-hov'), spk = () => hov ? hov.querySelectorAll('g.hot path.sr').length /* one per spike; the group also holds the shadows, the sheen and the outline */ : 0, lv = sp.levels, nSt = lv.length ? lv[lv.length - 1][1] : 0;
  want(P + 'spots on: ;spots in the link, exact list, levels res 5→10 never shrinking', sp.on && sp.loaded && sp.exact && /;spots(;|$)/.test(hNow()) && lv.length >= 2 && lv.every((l, i) => !i || (l[0] > lv[i - 1][0] && l[1] >= lv[i - 1][1])), { sp, hash: hNow() });
  want(P + 'spots drawn in their own sheet above the map (not in the map\u2019s SVG)', !!hov && !hov.closest('svg.glyph') && spk() > 0 && (sp.drawn > 0 || sp.paths > 0) && !sp.faded, { paths: spk(), sp });
  want(P + 'spots of a tree filter bring the tree sheet as their floor', tree0 || s.trees === true, { tree0, trees: s.trees });
  want(P + 'where line: N stands = the finest level, × to switch off', new RegExp('\\b' + nSt + '\\s+(stand|place)s?\\b').test(hwT().replace(/[\u202f\u00a0]/g, '')) && !!hw().querySelector('button.hotb.x[data-hot="t"]'), { line: hwT(), nSt });
  const sj = await J(`/api/v1/ne/glyph/spots?u=${enc(A)}&f=${enc(TF)}`), SL = sj.j && sj.j.levels || [];
  want(P + '/glyph/spots: every level holds the count\u2019s cells', sj.s === 200 && sj.j.exact === true && sj.j.cells_n === nA && SL.length === lv.length && SL.every(l => l.x.length === l.y.length && l.x.length === l.n.length && l.n.reduce((a, b) => a + b, 0) === nA), { s: sj.s, cells_n: sj.j && sj.j.cells_n, nA, sums: SL.map(l => l.n.reduce((a, b) => a + b, 0)) });
  const hm = /^ht>=(\d+)$/.exec(TF); if (hm) {
    want(P + '/glyph/spots: heights per place, none under the term', SL.every(l => l.h && l.h.length === l.n.length && l.h.every(h => h >= +hm[1])), SL.map(l => l.h && Math.min.apply(null, l.h)));
    if (nSt > 1) want(P + 'heights at hand: the strip of stands + “tallest ›”', sp.heights === true && !!hw().querySelector('svg.hsp rect') && !!hb('h') && !!hb('n'), { heights: sp.heights, line: hwT() });
  }
  if (nSt > 1) { /* the walk: largest first, says its order; the order word is a switch; labels have their own */
    const z0 = G.state().z; hb('n').click(); await until(() => G.spots().i === 0 && Math.abs(G.state().z / z0 - 1) > 0.05, 6000); await sleep(900); await G.settled(SET); await sleep(600); sp = G.spots();
    want(P + 'walk: “stand 1 / N”, by size, the link keeps ;spots', sp.i === 0 && sp.by === 'n' && new RegExp('1\\s*/\\s*' + nSt).test(hwT().replace(/[\u202f\u00a0\u2009]/g, ' ')) && /;spots(;|$)/.test(hNow()) && !!hb('p') && !!hb('n'), { sp, line: hwT(), hash: hNow() });
    if (hm) { want(P + 'walk: where crowns are drawn each passing tree has its spike', G.state().z < 100 || (spk() > 0 && !G.spots().faded && G.apices().some(a => a.h >= +hm[1]) && spk() <= G.apices().filter(a => a.h >= +hm[1]).length), { z: G.state().z, paths: spk(), ap: G.apices().length, low: G.apices().filter(a => a.h < +hm[1]).length });
      if (hb('o')) { hb('o').click(); await sleep(500); want(P + 'walk order switch: by height', G.spots().by === 'h' && /by height/.test(hwT()), { by: G.spots().by, line: hwT() }); hb('o').click(); await sleep(400); want(P + 'walk order switch: back to by size', G.spots().by === 'n' && /by size/.test(hwT()), hwT()); } }
    const l0 = G.spots().labels; if (hb('l')) { hb('l').click(); await sleep(400); const l1 = G.spots().labels, pr = hb('l') && hb('l').getAttribute('aria-pressed'); hb('l').click(); await sleep(500); want(P + 'labels switch: off takes the words, on brings them back', l0 > 0 && l1 === 0 && pr === 'false' && G.spots().labels > 0, { l0, l1, pr, l2: G.spots().labels }); }
  }
  { const x = hw() && hw().querySelector('button.hotb.x[data-hot="t"]'); if (x) x.click(); await until(() => !/;spots/.test(hNow()), 5000); await sleep(500); sp = G.spots();
    want(P + 'spots off: no token, no spike, the floor goes if the spikes brought it, the line offers the map again', !sp.on && !/;spots/.test(hNow()) && spk() === 0 && (tree0 || G.state().trees === false) && !!hb('t') && /show on map/.test(hb('t').textContent), { sp, hash: hNow(), trees: G.state().trees, line: hwT() }); }
  /* a filter that is not about trees: no floor, no heights; where the cell-exact veil shows the cells the spikes hand over */
  s = await go(`#${A};full;spots;f=sl>=40;z=12`); F = await fw(true); await sleep(500); sp = G.spots();
  if (sp.loaded && sp.levels.length) {
    want(P + 'spots of a terrain filter: spikes far out, no tree floor, no height walk', sp.on && sp.drawn > 0 && spk() > 0 && G.state().trees === false && !sp.heights && !hb('h'), { sp, trees: G.state().trees });
    s = await go(`#${A};full;spots;f=sl>=40;z=400`); await fw(true); await until(() => G.spots().out, 4000); await sleep(500); sp = G.spots();
    want(P + 'spots hand over to the cell-exact veil close in', sp.on && sp.out && spk() === 0 && !!q('svg.glyph .hi .ov-flt image.in') && /;spots(;|$)/.test(hNow()), { sp, hash: hNow() });
  } else warn.push('ux: no cell of ' + A + ' passes sl>=40 — terrain spots skipped');
  G.spots(false); G.filter(''); await sleep(300);

  /* ── 3. ;names — roads, the look with names, a tap takes both off ── */
  s = await go(`#${A};full;roads;z=30`); const rb = q('.gv-rd');
  want(P + 'roads button says what a tap does', G.state().roads && !rb.classList.contains('nm') && /take the roads off/.test(rb.title), rb.className + '|' + rb.title);
  G.spots(undefined, true); /* the look *names* of the panel (a hold on the button) */ await until(() => G.spots().nameN > 0, 8000); await sleep(400); sp = G.spots(); const nt = qa('svg.glyph g.tnm text');
  want(P + 'names on: ;names in the link, signpost state, names inside the selection', sp.names && rb.classList.contains('nm') && /roads and names off/.test(rb.title) && /;names(;|$)/.test(hNow()) && /;roads(;|$)/.test(hNow()) && sp.nameN > 0 && nt.length > 0, { sp, cls: rb.className, hash: hNow() });
  want(P + 'names: toponyms italic, administrative names upright', nt.every(t => (getComputedStyle(t).fontStyle === 'italic') === !!t.getAttribute('class') || /\bg\b/.test(t.getAttribute('class') || '')) && sp.nameT === nt.filter(t => t.getAttribute('class') && !/\bg\b/.test(t.getAttribute('class'))).length, nt.slice(0, 8).map(t => (t.getAttribute('class') || '-') + ':' + getComputedStyle(t).fontStyle + ':' + t.textContent));
  { const g = G.geo ? G.geo() : null, tv = await J('/api/v1/toponyms/view?bbox=14.9,47.0,15.2,47.3'); want(P + '/toponyms/view answers a bounded list', tv.s === 200 && tv.j && JSON.stringify(tv.j).length > 50 && JSON.stringify(tv.j).length < 200000, tv.s); }
  s = await go(`#${A};roads;names;z=1`); await sleep(600); sp = G.spots();
  want(P + 'names far out: token kept, the button on, a handful of names at most', /;names(;|$)/.test(hNow()) && sp.names && sp.nameN <= 12 && !rb.classList.contains('off'), { sp, cls: rb.className, hash: hNow() });
  s = await go(`#${A};full;roads;names;z=30`); await until(() => G.spots().nameN > 0, 8000); rb.click(); await until(() => !/;names|;roads/.test(hNow()), 5000); await sleep(300);
  want(P + 'a tap: roads and names off', !G.state().roads && !G.spots().names && !/;names|;roads/.test(hNow()) && !rb.classList.contains('nm') && G.spots().nameN === 0, { hash: hNow(), cls: rb.className, sp: G.spots() });

  /* ── 3b. a link to a note (;note=N): the card says the note alone, its place is marked once and lies beside the card, the spikes' frame with it ── */
  if (o.note !== false) {
    const nl = await J('/api/v1/notes?bbox=14.5,47.5,14.8,47.7'), ns = nl.s === 200 && nl.j && nl.j.data && nl.j.data.notes || [];
    const box = e => { const r = e && e.getBoundingClientRect(); return r && r.width ? [r.left, r.top, r.right, r.bottom].map(Math.round) : null; }, over = (a, b) => a && b && a[0] < b[2] && a[2] > b[0] && a[1] < b[3] && a[3] > b[1];
    const look = () => { const t = q('.glyph-tip'), r = box(q('g.nbg circle.nsel')), m = box(q('svg.glyph')); return { only: !!t.querySelector('.ntk'), pn: qa('.glyph-tip .pn').length, rest: qa('.glyph-tip .ntk~:not(.pn)').filter(e => e.getBoundingClientRect().height > 0).length, min: t.classList.contains('min'), ring: r, tip: box(t), map: m, clear: !!r && !over(r, box(t)) && !!over(r, m), hash: hNow() }; };
    const said = nm => qa('g.nbt text,g.tnm text,g.hotl text').filter(t => t.textContent.replace(/[\u2022\u25b4\u202f]/g, '').trim() === nm && t.getBoundingClientRect().width > 0).length;
    for (const [kind, n] of [['named', ns.find(x => x.id && x.name.length < 24)], ['bare', ns.find(x => !x.id)]]) {
      if (!n) { warn.push('ux: no ' + kind + ' note in the box \u2014 its link was not checked'); continue; }
      const T = P + 'note link (' + kind + ', ' + n.n + '): ';
      await go('#note=' + n.n); await until(() => look().ring, 8000); await sleep(1900); let k = look();
      want(T + 'the note alone, unfolded, the rest of the card waits', k.only && k.pn === 1 && k.rest === 0 && !k.min, k);
      want(T + 'its place is ringed and lies beside the card', k.clear, k);
      want(T + 'full resolution, h3= and note= in the link', G.state().full && /^#h3=[0-9a-f]{15};note=/.test(k.hash) && k.hash.indexOf('note=' + n.n + ';') > 0, k.hash);
      if (kind === 'named') { await until(() => said(n.name) > 0, 6000); want(T + 'its name stands on the map, once', said(n.name) === 1, said(n.name)); }
      const h1 = k.hash, v1 = G.state().vb.slice(); await go(h1); await until(() => look().ring, 8000); await sleep(1700); k = look(); const v2 = G.state().vb;
      want(T + 'its own link brings the same view and card', k.only && k.hash === h1 && Math.abs(v1[2] - v2[2]) / v1[2] < .01 && Math.abs(v1[0] - v2[0]) < .7 /* at= is in whole units */, { h1, h2: k.hash, v1, v2 });
      /* as a reader does it: the link opened into this tab, in full screen (popstate + hashchange), then the same note once more by another link */
      location.hash = '#note=' + n.n + ';screen;z=90'; await sleep(300); await until(() => look().ring && look().only, 8000); await sleep(1900); k = look(); want(T + 'opened over itself, full screen: still up', k.only && k.pn === 1 && !!k.ring && !!k.tip && q('.glyph-tip').classList.contains('on'), k);
      location.hash = '#note=' + n.n + ';screen;relief'; await sleep(300); await until(() => look().ring && look().only, 8000); await sleep(1900); k = look(); want(T + 'and once more from full screen', k.only && k.pn === 1 && !!k.ring && q('.glyph-tip').classList.contains('on'), k); await go(h1); await until(() => look().ring, 8000); await sleep(900);
      q('.glyph-more').click(); await sleep(500); k = look(); want(T + 'the chevron brings the rest of the card', !k.only && k.pn >= 1 && qa('.glyph-tip .rw,.glyph-tip .lg12').some(e => e.getBoundingClientRect().height > 0), k);
    }
    const n = ns.find(x => x.id); if (n) { const f4 = v => v.toFixed(4), fb = [n.lon - .012, n.lat + .002, n.lon + .008, n.lat + .014].map(f4).join();
      await go('#note=' + n.n + ';f=' + TF.replace('50', '30') + ';spots=' + fb + ';box=' + fb); await until(() => G.spots().loaded && look().ring, 20000); await sleep(1900); const k = look(), fr = box(q('.hotfr'));
      want(P + 'note link with a frame: spikes on, the place beside the card', G.spots().on && k.only && k.clear && k.hash.indexOf('spots=' + fb) > 0, { k, fr, sp: G.spots().on }); }
    await go('#note=9999999'); await sleep(600); want(P + 'note link, unknown number: said, and the map is there', /not published/.test((q('.glyph-hint,.gt-h') || {}).textContent || document.body.innerText) && !/note=/.test(hNow()) && !look().only, hNow());
  }

  /* ── 4. long counts: a Bezirk × a filter says how long instead of “…”; a Land asks for a key ── */
  if (o.long !== false) {
    const B = 'adm=' + (o.bezirk || '616'), bj = await J(`/api/v1/ne/glyph/area?u=${enc(B)}&f=${enc(TF)}`), jb = bj.j && bj.j.job;
    want(P + '/glyph/area of a Bezirk: figures, or — pending — a job with stage, pace and ETA or the sample\u2019s estimate', bj.s === 200 && bj.j && typeof bj.j.words === 'string' && (bj.j.pending ? (jb ? typeof jb.stage === 'string' && jb.retry_ms >= 500 && jb.eta_s >= 0 : bj.j.approx === true && !!bj.j.figures) : bj.j.figures && bj.j.figures.cells_n >= 0), bj.j && { pending: bj.j.pending, approx: bj.j.approx, job: jb, cells_n: bj.j.cells_n });
    const t1 = Date.now(); await G.go(`#${B};f=${TF}`); let bare = 0, worst = 0, seenJob = false, done = false;
    while (Date.now() - t1 < (o.longWait || 45000)) { await sleep(500); const f = G.filter(), bar = q('.jb[role="progressbar"], .jbc[role="progressbar"]'); if (bar) seenJob = true;
      if (/\u2026/.test(f.readout) && !bar && !/^\s*\u2248\s*\d/.test(f.readout)) { bare += 500; worst = Math.max(worst, bare); } else bare = 0;
      if (!bar && !/\u2026/.test(f.readout) && /(of |\/).* cells/.test(f.readout) && Date.now() - t1 > 2500) { done = true; break; } }
    want(P + 'long count: never a bare “…” for long (the sample\u2019s estimate or a bar with stage and time left stands in)', worst <= 6000, { worst_ms: worst, seenJob, done, readout: G.filter().readout });
    if (done) want(P + 'long count: the result block carries the figures', !!q('.lg12 .rsb') && !/counting/.test(G.legend()) && lead(G.filter().readout) !== 0 || /(of |\/).* cells/.test(G.filter().readout), { readout: G.filter().readout, legend: G.legend().slice(0, 100) });
    else { let W = []; try { W = JSON.parse(localStorage.getItem('neg-jobs') || '[]'); } catch (e) { } want(P + 'long count still running: bar on the page, the count joined the watch list', seenJob && W.some(w => w.u === B && w.f === TF), { seenJob, W }); warn.push('ux: the count of ' + B + ' × ' + TF + ' was still running after ' + Math.round((Date.now() - t1) / 1000) + ' s (cold) — it is kept for 24 h, the next run reads it'); }
    const L = 'adm=' + (o.land || '6'), keyed = !!(function () { try { return localStorage.getItem('ne.key'); } catch (e) { return ''; } })();
    if (!keyed) { const lj = await J(`/api/v1/ne/glyph/area?u=${enc(L)}&f=${enc(TF)}`); const kept = !!(lj.j && lj.j.figures && lj.j.approx === false && lj.j.complete === true && !lj.j.exact) /* a keyed reader's finished count of this very Land × filter is in the 24 h store: it is served to everyone (nothing is read for it) and the page says "every cell counted" — seed 7 met one on 2026-12-07 */;
      want(P + '/glyph/area of a Land without a key: exact:"key", never a job — at most the sample\u2019s estimate (or a kept finished count)', lj.s === 200 && lj.j && lj.j.pending === false && !lj.j.job && (kept || lj.j.exact === 'key' && (lj.j.figures ? lj.j.approx === true : lj.j.giant === true)), lj.j && { exact: lj.j.exact, giant: lj.j.giant, approx: lj.j.approx, pending: lj.j.pending, cells_n: lj.j.cells_n });
      await G.go(`#${L};f=${TF}`); const rs = () => { const e = q('.lg12 .rsb'), n = q('.glyph-lim[data-h="key"]'); return (e ? e.innerText : '') + ' ' + (n ? n.innerText : ''); };
      /* wait for the result BLOCK, not the key note: the note is set at once, the block follows on the legend's next pass (50–300 ms) — the note's own 'counted with a key' ended this wait while the block still read 'counting…' (seed 7, 2026-12-09) */
      await until(() => { const e = q('.lg12 .rsb'); return !!e && /count exactly|counted with a key|every cell counted/.test(e.innerText) && !/counting/.test(e.innerText); }, 12000); const tx = rs().replace(/\s+/g, ' ');
      want(P + 'giant selection: an estimate that says it is one (≈, sample) and offers the exact count — or one quiet key note; never “counting…”', (/count exactly/.test(tx) && /\u2248/.test(tx) && /sample/.test(tx) || /counted with a key/.test(tx) || kept && /every cell counted/.test(tx)) && !/counting/.test(tx), tx.slice(0, 260));
    } else warn.push('ux: a key is held in this browser — the giant-without-key note was not checked');
    G.filter(''); await sleep(200);
  }

  /* ── 5. export menu: every link is the selection × filter, the box is the link to this view, no key anywhere ── */
  s = await go(`#${A};full;f=${TF};z=12`); await fw(); const kx = q('.gt-kx'), xm = q('.gt-xm');
  if (want(P + 'export menu present', !!kx && !!xm, null)) {
    kx.click(); await until(() => !xm.hidden && /;export(;|$)/.test(hNow()), 4000); await sleep(300);
    const r = xm.getBoundingClientRect(), ln = Array.from(xm.querySelectorAll('a[href]')).map(a => [a.dataset.f, a.getAttribute('href')]), by = f => (ln.find(l => l[0] === f) || [])[1] || '', dec = u => { try { return decodeURIComponent(decodeURIComponent(u)); } catch (e) { return u; } };
    want(P + 'export menu opens inside the window, ;export in the link', !xm.hidden && kx.getAttribute('aria-expanded') === 'true' && r.left >= 0 && r.right <= innerWidth + 1 && r.width > 100 && /;export(;|$)/.test(hNow()), { r: [r.left, r.right, r.top, r.bottom], vw: innerWidth, hash: hNow() });
    want(P + 'export links: JSON, CSV, flat, .qgs, PMTiles — all of the selection × filter, marked src=glyph', ['json', 'csv', 'flat'].every(f => /\/ne\/stats\/unit\?share=/.test(by(f)) && /src=glyph/.test(by(f)) && dec(by(f)).indexOf(A) > 0 && dec(by(f)).indexOf('f=' + TF) > 0) && /mvt\.qgs\?share=/.test(by('qgs')) && /\/ne\/pmtiles\?/.test(by('pmtiles')) && dec(by('qgs')).indexOf(A) > 0, ln.map(l => l[0] + ' ' + l[1].slice(0, 110)));
    want(P + 'no key in any link of the menu (invariant 7d)', ln.every(l => !/[?&#](key|k|x-export-key)=/i.test(l[1])), ln.filter(l => /[?&#](key|k)=/i.test(l[1])));
    const ub = xm.querySelector('.url'); want(P + 'the box is the link to this view', !!ub && /link to this view/.test(ub.innerText) && ub.innerText.replace(/\s+/g, '').indexOf(A + ';') > 0, ub && ub.innerText);
    const ej = await J(by('json').replace(location.origin, '')); want(P + 'the export says the card\u2019s figure', ej.s === 200 && ej.j && ej.j.schema === 'stats-envelope/1' && ej.j.unit.cells_n === nA && ej.j.filter && ej.j.filter.f === TF, ej.j ? { cells_n: ej.j.unit && ej.j.unit.cells_n, nA, f: ej.j.filter } : ej.s);
    kx.click(); await until(() => xm.hidden && !/;export/.test(hNow()), 4000); want(P + 'export menu closes, token gone', xm.hidden && !/;export/.test(hNow()), hNow());
  }

  /* ── 6. full screen: the × is reachable, the height scale stands clear of the card ── */
  s = await go(`#${A};full;trees=h;screen;z=200`); await sleep(900); const fig = q('figure.glyph'), fx = q('.glyph-fsx');
  if (want(P + 'full screen: figure.fs + the × shown', fig.classList.contains('fs') && !!fx && getComputedStyle(fx).display !== 'none', fig.className)) {
    const r = fx.getBoundingClientRect(), el = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
    want(P + 'full screen ×: on screen and the top-most thing under the pointer', r.width >= 24 && r.top >= 0 && r.right <= innerWidth + 1 && !!el && (el === fx || fx.contains(el)), { r: [r.left, r.top, r.width], el: el && (el.className.baseVal || el.className) });
    const ts = await until(() => q('.glyph-ts.on'), 6000), tip = q('.glyph-tip'), fr = fig.getBoundingClientRect();
    if (want(P + 'full screen: the tree-height scale is shown', !!ts && +getComputedStyle(ts).opacity > 0.5, ts ? getComputedStyle(ts).opacity : 'no .glyph-ts.on')) {
      await sleep(500); const a = ts.getBoundingClientRect(), b = tip && tip.classList.contains('on') && getComputedStyle(tip).display !== 'none' ? tip.getBoundingClientRect() : null, hit = b && a.left < b.right && a.right > b.left && a.top < b.bottom && a.bottom > b.top;
      want(P + 'full screen: the scale is inside the picture and not under the card', a.width > 60 && a.top >= fr.top - 1 && a.bottom <= fr.bottom + 1 && a.left >= fr.left - 1 && !hit, { scale: [a.left, a.top, a.right, a.bottom], card: b && [b.left, b.top, b.right, b.bottom], fig: [fr.top, fr.bottom] }); }
    fx.click(); await until(() => !fig.classList.contains('fs'), 4000); await sleep(300);
    want(P + 'full screen × leaves it: no fs, no ;screen', !fig.classList.contains('fs') && !/;screen/.test(hNow()), { cls: fig.className, hash: hNow() });
  }
  /* ── 6b. the map comes first (docs/ne-glyph.md): in full screen on a phone the conditions rest as one pill and the card of a link's place as one line; the pill opens in place, a fold brings the line back ── */
  if (matchMedia('(max-width:640px),(hover:none) and (pointer:coarse)').matches && innerHeight > innerWidth && innerWidth <= 640) {
    s = await go(`#${A};full;screen;z=200;f=d=wald+gruen,sl>=10,rd>=100,bench<=20`); await sleep(900);
    const fr = q('.glyph-filt'), sv = q('svg.glyph'), tp = q('.glyph-tip'), H = el => el.getBoundingClientRect().height, box = () => ({ cls: fr.className, row: H(fr), map: H(sv), fig: H(q('figure.glyph')), tip: H(tp), tipc: tp.className });
    want(P + 'map first: conditions on one line, chips still in the DOM', fr.classList.contains('fd') && H(q('.gf-s')) > 20 && H(q('.gf-s')) < 50 && document.querySelectorAll('.gf-c').length === 4, { ...box(), pill: H(q('.gf-s')), chips: document.querySelectorAll('.gf-c').length });
    want(P + 'map first: the map has more than half the screen', H(sv) > H(q('figure.glyph')) * .55, box());
    want(P + 'map first: the card of the place waits as one line, the link does not say ;min', tp.classList.contains('min') && !/;min/.test(hNow()), { ...box(), hash: hNow() });
    const v0 = window.neGlyph.state().vb.slice(0, 3), m0 = H(sv); q('.gf-s').click(); await sleep(500); const v1 = window.neGlyph.state().vb.slice(0, 3);
    want(P + 'map first: the pill opens the chips, the picture stays where it was', !fr.classList.contains('fd') && H(q('.gf-chips')) > 30 && H(sv) < m0 && v0.every((x, i) => Math.abs(x - v1[i]) < v0[2] * .002), { ...box(), v0, v1 });
    q('.glyph-mn').click(); await sleep(600); want(P + 'map first: an open card leaves half the map free', !tp.classList.contains('min') && H(tp) <= Math.max(97, H(sv) / 2 + 1), box());
    q('.gf-fd').click(); await sleep(500); want(P + 'map first: the chevron folds the row again', fr.classList.contains('fd') && Math.abs(H(sv) - m0) < 2, box());
    q('.glyph-fsx').click(); await until(() => !q('figure.glyph').classList.contains('fs'), 4000); await sleep(300);
  }

  /* ── press: a control of the card answers the FIRST press, and the card holds still (2026-12-08) ──
     A field trace (Safari) showed pointerdown + pointerup on “show on map” and no click: the card had been redrawn in between. (a) a press whose
     control is replaced mid-press is carried out on its twin, once; (b) a press that does get its click is not carried out twice; (c) a drag off
     the control, a long hold and a pointercancel do nothing; (d) the floating in-view card keeps its bottom edge while the view loads and after
     (the status note stands over it, never under it). Synthetic pointer events: the net reads pointerdown/up of any origin, clicks only trusted. */
  if (o.press !== false) {
    await go(`#${A};full;f=${TF}`); await fw();
    const tipE = q('.glyph-tip'), inr = tipE.firstElementChild, on = () => G.spots().on;
    const pe = (t, el, x, y) => el.dispatchEvent(new PointerEvent(t, { bubbles: true, cancelable: true, composed: true, pointerId: 7, pointerType: 'touch', isPrimary: true, button: 0, buttons: t === 'pointerdown' ? 1 : 0, clientX: x, clientY: y }));
    const ctr = () => { const b = hb('t'); if (!b) return null; b.scrollIntoView({ block: 'nearest' }); const r = b.getBoundingClientRect(); return { b, x: r.left + Math.min(20, r.width / 2), y: r.top + r.height / 2 }; };
    const redraw = () => { inr.innerHTML = inr.innerHTML; }; /* what a legend pass does: same markup, new nodes */
    if (want(P + 'press: the switch is there and off', !!ctr() && !on(), { btn: !!hb('t'), on: on() })) {
      let c = ctr(), o0 = on(); pe('pointerdown', c.b, c.x, c.y); redraw(); const twin = hb('t'); pe('pointerup', document.body, c.x, c.y); await sleep(350);
      const hit = document.elementFromPoint(c.x, c.y);
      want(P + 'press: control replaced mid-press → carried out on its twin, once', twin !== c.b && !c.b.isConnected && on() === !o0, { on: on(), was: o0, under: hit && (hit.className.baseVal || hit.className || hit.tagName) });
      await fw(true); await sleep(400);
      c = ctr(); o0 = on(); if (c) { pe('pointerdown', c.b, c.x, c.y); pe('pointerup', c.b, c.x, c.y); c.b.click(); await sleep(350); }
      want(P + 'press: an ordinary press + click acts once (the net adds no second one)', !!c && on() === !o0, { on: on(), was: o0 });
      await fw(); await sleep(400);
      c = ctr(); o0 = on(); if (c) { pe('pointerdown', c.b, c.x, c.y); redraw(); pe('pointerup', document.body, c.x + 40, c.y + 30); await sleep(350); }
      want(P + 'press: dragged off the control → nothing', !!c && on() === o0, { on: on(), was: o0 });
      c = ctr(); if (c) { pe('pointerdown', c.b, c.x, c.y); redraw(); pe('pointercancel', document.body, c.x, c.y); pe('pointerup', document.body, c.x, c.y); await sleep(350); }
      want(P + 'press: cancelled (the page scrolled) → nothing', !!c && on() === o0, { on: on(), was: o0 });
      c = ctr(); if (c) { pe('pointerdown', c.b, c.x, c.y); redraw(); await sleep(1000); pe('pointerup', document.body, c.x, c.y); await sleep(350); }
      want(P + 'press: held a second → nothing', !!c && on() === o0, { on: on(), was: o0 });
      if (on()) { G.spots(false); await sleep(300); }
    }
    /* (d) the card's corner, floating cards only (a docked sheet has no corner to lose) */
    const fl = getComputedStyle(tipE).getPropertyValue('--float').trim() !== '0';
    if (fl) {
      await G.go('#v=obs;full;info;z=2600'); const seen = [], nt = q('.gt-n'); let under = 0, t1 = Date.now() + 9000, quiet = 0;
      while (Date.now() < t1 && quiet < 12) { await new Promise(r => requestAnimationFrame(r)); if (!(tipE.classList.contains('on') && tipE.classList.contains('iv'))) continue;
        /* where the card is PLACED (its transform's target + its height), not where its 5-frame ease-in has got to */ const r = tipE.getBoundingClientRect(), ty = /,\s*(-?[\d.]+)px\)/.exec(tipE.style.transform || ''), b = ty ? Math.round(+ty[1] + tipE.offsetHeight) : Math.round(r.bottom); if (!seen.length || seen[seen.length - 1] !== b) seen.push(b);
        if (nt && nt.classList.contains('n') && !nt.classList.contains('iv')) { const n = nt.getBoundingClientRect(); if (n.top >= r.bottom - 1) under++; }
        const st = G.state(); quiet = st.left === 0 && !(nt && nt.classList.contains('n')) ? quiet + 1 : 0; }
      if (seen.length) { want(P + 'card: the in-view card keeps its bottom edge through the load', seen.length === 1, seen);
        want(P + 'card: the status note never sits under the card', under === 0, under); }
      else warn.push('press: no in-view card at ;info (nothing in view?) — corner check skipped');
      /* (e) focus leaves the map at the press (Safari does not focus a pressed button: the map blurs, hide() ran, the card lost its × class and with it
         pointer-events and the fold — it slid from under the pointer and the click went to the map; second field trace 2026-12-08). (f) the tree-height
         scale keeps the lower-left baseline while the note stands over the card (it read the lifted note as its baseline and rode up with it). */
      await go('#v=obs;full;trees;info;z=2600'); await sleep(600); /* ux has no settle() — that is run()'s */ const mainE = q('.glyph-main');
      if (tipE.classList.contains('on') && tipE.classList.contains('iv')) {
        const r0 = tipE.getBoundingClientRect(), x0 = tipE.classList.contains('x'); mainE.focus({ preventScroll: true }); await sleep(60); mainE.blur(); await sleep(400);
        const r1 = tipE.getBoundingClientRect(), xb = tipE.querySelector('.glyph-x'), xr = xb && xb.getBoundingClientRect(), hit = xr && document.elementFromPoint(xr.left + xr.width / 2, xr.top + xr.height / 2);
        want(P + 'card: the map losing focus leaves the in-view card as it is (×, size, place)', x0 && tipE.classList.contains('x') && Math.abs(r1.top - r0.top) < 1 && Math.abs(r1.bottom - r0.bottom) < 1 && getComputedStyle(tipE).pointerEvents !== 'none', { x0, cls: tipE.className, r0: [Math.round(r0.top), Math.round(r0.bottom)], r1: [Math.round(r1.top), Math.round(r1.bottom)] });
        want(P + 'card: its controls still take the pointer after the blur', !!hit && tipE.contains(hit), hit && (hit.className.baseVal || hit.className || hit.tagName));
        const tsE = q('.glyph-ts'), mr = mainE.getBoundingClientRect();
        if (tsE && tsE.classList.contains('on')) { const seenT = []; for (let i = 0; i < 20; i++) { await sleep(150); seenT.push(Math.round(mr.bottom - tsE.getBoundingClientRect().bottom)); }
          want(P + 'card: the tree-height scale stays on the lower-left baseline beside the in-view card', Math.max.apply(null, seenT) <= 40 && Math.min.apply(null, seenT) >= 0, seenT); }
        else warn.push('press: no tree-height scale at ;trees;info — baseline check skipped');
        /* (g) fold, dock, float, dock again — third field trace 2026-12-08: the folded in-view card sprang open at the next redraw (the blur's),
           the undocked one stood at the map's top left and flew to its corner, the resting sheet lost its dock button with its × */
        { const mnE = q('.glyph-mn'), dkE = q('.glyph-dk'), shown = e => { const c = getComputedStyle(e); return c.display !== 'none' && c.visibility !== 'hidden' && +c.opacity > 0.3 && e.getBoundingClientRect().width > 0; }, rc = () => { const r = tipE.getBoundingClientRect(); return [Math.round(r.left), Math.round(r.top)]; };
          { const mnV = shown(mnE);
            if (mnV || mnE) { mnE.click(); await sleep(80); mainE.focus({ preventScroll: true }); mainE.blur(); await sleep(700);
              want(P + 'card: the folded in-view card stays folded through a redraw', tipE.classList.contains('min') && tipE.classList.contains('iv') && tipE.offsetHeight < 60 && /;min/.test(location.hash), { cls: tipE.className, h: tipE.offsetHeight, hash: location.hash });
              mnE.click(); await sleep(500); want(P + 'card: … and unfolds by the same chevron', !tipE.classList.contains('min') && tipE.offsetHeight > 60, tipE.className); } }
          const c0 = rc(); dkE.click(); await sleep(500);
          /* a folded in-view part: a redraw of the docked sheet must not grow to the unfolded height and snap back (the fold's class came after the swap's measurement) */
          { const ib = q('.glyph-tip .ivc-b'); if (ib && !tipE.classList.contains('ivc')) { ib.click(); await sleep(400); const hF = tipE.offsetHeight; let hM = hF; G.recard && G.recard(); window.dispatchEvent(new Event('resize')); mainE.focus({ preventScroll: true }); mainE.blur(); for (let i = 0; i < 16; i++) { await sleep(50); hM = Math.max(hM, tipE.offsetHeight); }
              want(P + 'dock: folded in-view part keeps its height through a redraw', tipE.classList.contains('ivc') && hM <= hF + 2, { hF, hM }); q('.glyph-tip .ivc-b').click(); await sleep(400); } }
          want(P + 'dock: the in-view card rests as the sheet — no ×, dock button and chevron shown', tipE.classList.contains('dock') && !tipE.classList.contains('x') && !tipE.classList.contains('iv') && shown(dkE) && shown(mnE) && !!q('.glyph-tip .lg12') && !/;info/.test(location.hash), { cls: tipE.className, dk: shown(dkE), mn: shown(mnE) });
          mainE.focus({ preventScroll: true }); mainE.blur(); await sleep(500); want(P + 'dock: the dock button stays after the map lost focus', shown(dkE) && dkE.getBoundingClientRect().right <= mnE.getBoundingClientRect().left + 1, tipE.className);
          dkE.click(); await sleep(40); const c1 = rc(); await sleep(700); const c2 = rc();
          want(P + 'float: the in-view card is back in its corner at once (no flight)', tipE.classList.contains('iv') && tipE.classList.contains('x') && !tipE.classList.contains('dock') && c1.join() === c2.join() && c2.join() === c0.join(), { c0, c1, c2, cls: tipE.className });
          dkE.click(); await sleep(500); want(P + 'dock again: same sheet, dock button shown', tipE.classList.contains('dock') && !tipE.classList.contains('x') && shown(dkE), tipE.className);
          mnE.click(); await sleep(500); want(P + 'docked sheet folds to its header, dock button stays', tipE.classList.contains('min') && shown(dkE) && tipE.offsetHeight < 60, { cls: tipE.className, h: tipE.offsetHeight });
          dkE.click(); await sleep(700); want(P + 'float from the folded sheet: the in-view card, unfolded, in its corner', tipE.classList.contains('iv') && !tipE.classList.contains('min') && rc().join() === c0.join(), { c0, now: rc(), cls: tipE.className }); }
      } else warn.push('press: no in-view card at ;trees;info — blur check skipped');
    } else warn.push('press: docked sheet — the corner check needs a floating card (viewport ≥ desktop width)');
  }

  /* ── the page stayed whole ── */
  const Lg = G.log ? G.log() : { errors: [], fetch: {} }; want(P + 'no js errors', Lg.errors.length === 0, Lg.errors.map(x => x.m + ' @' + x.at).slice(0, 6));
  const bad = {}; for (const c in Lg.fetch) for (const k in Lg.fetch[c]) if (k !== '200' && !(c === 'probe' && k === '404') && k !== 'abort' && k !== 'busy' && k !== '204' && !(c === 'ortho' && k === '404')) bad[c + ':' + k] = Lg.fetch[c][k];
  want(P + 'fetches ok', Object.keys(bad).length === 0, bad);
  /* the tile queue (hiGo): nothing left waiting once the view is whole, never more requests out than its cap; a 'busy' answer is its normal traffic on a cold view (counted as such above) */
  if (G.queue) { const q = G.queue(); want(P + 'tile queue drained, never past its cap', q.fresh === 0 && q.waiting === 0 && q.peak <= q.cap, q); }
  want(P + 'frames alive', await frameAlive(2500), null);
  G.filter(''); if (!o._want) await G.go(h0 || '#');
  if (o._want) return null;
  return [`ux ${R.fail ? 'FAIL' : 'PASS'} ${R.ok + R.fail} checks, ${R.fail} failed · ${((Date.now() - t0) / 1000).toFixed(1)}s` + (R.warn.length ? ' · warn: ' + R.warn.join('; ') : '')].concat(R.lines).join('\n');
}
export async function check(hash, o) {
  o = o || {}; const G = window.neGlyph; if (!G) return 'FAIL no window.neGlyph — run on the landing page /';
  const t0 = Date.now(), R = { ok: 0, fail: 0, lines: [], warn: [] };
  const want = (k, cond, d) => { if (cond) { R.ok++; if (o.verbose) R.lines.push('ok ' + k); } else { R.fail++; R.lines.push('FAIL ' + k + (d != null ? ': ' + str(d) : '')); } return !!cond; };
  const e = expectOf(hash); if (o.expect) Object.assign(e, o.expect);
  let subUp = false; if (e.sub) { const r = await fetch('/api/v1/ne/glyph/sub', { credentials: 'omit' }); subUp = r.status === 200; if (!subUp) R.warn.push('subsidy peer down (' + r.status + ')'); }
  if (G.logReset) G.logReset();
  await G.go(hash); await sleep(200); let s = await G.settled(o.settle || 20000);
  const until = Date.now() + (o.settle || 20000); while ((s.reliefLeft > 0 || s.orthoLeft > 0 || (s.subsidy && !s.subsidyLoaded && subUp)) && Date.now() < until) { await sleep(150); s = G.state(); }
  await layersOf({ want, G, subUp, warn: R.warn }, 'state', s, e);
  const L = G.log ? G.log() : { errors: [], fetch: {} };
  want('no js errors', L.errors.length === 0, L.errors.map(x => x.m + ' @' + x.at));
  /* the two traps that took the glyph down once (docs/ne-glyph.md §Phone load triage): a helper nested inside the previous function
     (ReferenceError at the first tile) and an <image> that never got its load event (WebKit: href set while detached → opacity 0 forever) */
  if (G.scope) { const sc = G.scope(), miss = Object.keys(sc).filter(k => sc[k] !== 'function'); want('helpers at script scope', miss.length === 0, miss); }
  if (G.imgs) { await sleep(800); const im = G.imgs(); want('every image shown', im.notin.length === 0, im.notin.slice(0, 8)); want('no missed image load event', im.missed === 0, im.missed); if (e.relief && !s.reliefLeft) want('relief squares shown', im.rel > 0 && im.relin === im.rel, { rel: im.rel, relin: im.relin }); }
  const bad = {}; for (const c in L.fetch) for (const k in L.fetch[c]) if (k !== '200' && !(c === 'probe' && k === '404') && k !== 'abort' && k !== 'busy' && !(c === 'tile' && k === '204' && !subUp) && !(c === 'relief' && k === '204') && !(c === 'ortho' && k === '404')) bad[c + ':' + k] = L.fetch[c][k];
  want('fetches ok', Object.keys(bad).length === 0, bad);
  if (G.queue) { const q = G.queue(); want('tile queue drained, never past its cap', q.fresh === 0 && q.waiting === 0 && q.peak <= q.cap, q); }
  const head = `check ${hash} ${R.fail ? 'FAIL' : 'PASS'} ${R.ok + R.fail} checks, ${R.fail} failed · ${((Date.now() - t0) / 1000).toFixed(1)}s · lod ${s.lod} z ${Math.round(s.z)} · fetch ${str(L.fetch)}` + (R.warn.length ? ' · warn: ' + R.warn.join('; ') : '');
  const out = [head].concat(R.lines).join('\n'); window.neGlyphSoak = window.neGlyphSoak || {}; window.neGlyphSoak.lastCheck = { R, state: s, log: L }; return out;
}
function expectOf(h) { const tok = String(h || '').replace(/^#/, '').split(';'); const has = t => tok.indexOf(t) >= 0; let view = (tok.find(t => /^v=/.test(t)) || '').slice(2), change = has('change'); if (view === 'chg') { view = ''; change = true; } const time = (tok.find(t => /^t=/.test(t)) || '').slice(2); if (time) change = true; return { view, change, time, diff: has('diff') || has('diff=raw'), full: has('full') || tok.some(t => /^h3=/.test(t)) ? true : null, lod: null, trees: has('trees') || has('trees=h'), treeHeights: has('trees=h'), relief: has('relief'), ortho: tok.some(t => /^ortho(=[\d.]+)?$/.test(t)), roads: tok.some(t => /^roads(=[\d.]+)?$/.test(t)), sub: has('subsidy') }; }

/* ── tile / snap / diff: a tile's meta + bytes + pixels, before and after a change ──────── */
const LODDEG = [0.025, 0.01, 0.1];
function specKey(sp) { /* 'lod/i/j[/v]' | 'v/lod/i/j' | {lod,i,j,v} | {lon,lat,lod,v} → 'lod/i/j/v' */
  if (typeof sp === 'string') { const p = sp.split('/'); if (p.length === 4 && !/^\d$/.test(p[0])) return `${p[1]}/${p[2]}/${p[3]}/${p[0]}`; return `${p[0]}/${p[1]}/${p[2]}/${p[3] || ''}`; }
  if (sp.lon != null) { const L = LODDEG[sp.lod]; return `${sp.lod}/${Math.floor(sp.lon / L)}/${Math.floor(sp.lat / L)}/${sp.v || ''}`; }
  return `${sp.lod}/${sp.i}/${sp.j}/${sp.v || ''}`;
}
function specURL(k) { const [lod, i, j, v] = k.split('/'); return `/api/v1/ne/glyph/tile?lod=${lod}&i=${i}&j=${j}${v ? '&v=' + v : ''}`; }
async function sha(b) { if (crypto.subtle) return Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256', b))).map(x => x.toString(16).padStart(2, '0')).join('').slice(0, 16); let h = 2166136261; for (const x of new Uint8Array(b)) { h ^= x; h = Math.imul(h, 16777619); } return (h >>> 0).toString(16); }
async function tileOf(r) { const m = parseMeta(r.headers.get('X-NE-Tile') || ''); delete m.ms; const b = r.status === 200 ? await r.arrayBuffer() : new ArrayBuffer(0); const u = new Uint8Array(b); const png = u.length > 24 && u[0] === 0x89 && u[1] === 0x50; return { s: r.status, m, bytes: u.length, png, w: png ? (u[16] << 24 | u[17] << 16 | u[18] << 8 | u[19]) >>> 0 : 0, h: png ? (u[20] << 24 | u[21] << 16 | u[22] << 8 | u[23]) >>> 0 : 0, sha: u.length ? await sha(b) : '', buf: b }; }
export async function tile(spec) { const k = specKey(spec); const r = await fetch(specURL(k), { credentials: 'omit', cache: 'no-cache' }); const t = await tileOf(r); delete t.buf; t.k = k; return t; }
function onScreen() { const s = window.neGlyph.state(); return s.tiles.filter(t => t.on && t.v !== 'apex' && t.k.split('/')[1] === String(s.lod)).map(t => t.k.replace(/~f$/, '')); } /* state() keys are 'v/lod/i/j[~f]' */
export async function snap(name, specs) {
  const c = await caches.open('neglyph-snap'); const keys = (specs || onScreen()).map(specKey); const out = [];
  for (const k of keys) { const r = await fetch(specURL(k), { credentials: 'omit', cache: 'no-cache' }); await c.put('/snap/' + name + '/' + k, r.clone()); const t = await tileOf(r); out.push(`${k} ${t.s} ${t.w}x${t.h} ${t.sha} n=${t.m.n || 0}`); }
  await c.put('/snap/' + name, new Response(JSON.stringify({ keys, at: new Date().toISOString() })));
  return `snap ${name}: ${keys.length} tiles\n` + out.join('\n');
}
export async function diff(name, specs) {
  const c = await caches.open('neglyph-snap'); let keys = specs && specs.map(specKey);
  if (!keys) { const ix = await c.match('/snap/' + name); if (!ix) return `FAIL no snap '${name}'`; keys = (await ix.json()).keys; }
  const lines = []; let changed = 0, missing = 0;
  for (const k of keys) {
    const o = await c.match('/snap/' + name + '/' + k); if (!o) { missing++; lines.push(`${k} no snapshot`); continue; }
    const [a, b] = await Promise.all([tileOf(o), fetch(specURL(k), { credentials: 'omit', cache: 'no-cache' }).then(tileOf)]);
    const d = []; if (a.s !== b.s) d.push(`status ${a.s}→${b.s}`); if (a.w !== b.w || a.h !== b.h) d.push(`size ${a.w}x${a.h}→${b.w}x${b.h}`);
    for (const key of new Set([...Object.keys(a.m), ...Object.keys(b.m)])) if (a.m[key] !== b.m[key]) d.push(`${key} ${a.m[key]}→${b.m[key]}`);
    if (a.sha !== b.sha) { let px = ''; if (a.png && b.png && a.w === b.w && a.h === b.h) { const p = await pixdiff(a.buf, b.buf, a.w, a.h); px = ` px ${p.n}/${a.w * a.h} (${(100 * p.n / (a.w * a.h)).toFixed(2)}%)` + (p.n ? ` bbox ${p.bb.join(',')}` : ''); } d.push(`bytes ${a.bytes}→${b.bytes}${px}`); }
    if (d.length) { changed++; lines.push(`${k} CHANGED ${d.join(' · ')}`); } else lines.push(`${k} same`);
  }
  const out = `diff ${name}: ${keys.length} tiles, ${changed} changed, ${missing} missing\n` + lines.join('\n'); window.neGlyphSoak = window.neGlyphSoak || {}; window.neGlyphSoak.lastDiff = out; return out;
}
async function pixdiff(a, b, w, h) {
  const img = async (buf) => { const bm = await createImageBitmap(new Blob([buf], { type: 'image/png' })); const cv = typeof OffscreenCanvas !== 'undefined' ? new OffscreenCanvas(w, h) : Object.assign(document.createElement('canvas'), { width: w, height: h }); const cx = cv.getContext('2d'); cx.drawImage(bm, 0, 0); return cx.getImageData(0, 0, w, h).data; };
  const A = await img(a), B = await img(b); let n = 0, x0 = w, y0 = h, x1 = -1, y1 = -1;
  for (let i = 0; i < A.length; i += 4) if (A[i] !== B[i] || A[i + 1] !== B[i + 1] || A[i + 2] !== B[i + 2] || A[i + 3] !== B[i + 3]) { n++; const p = i >> 2, x = p % w, y = (p / w) | 0; if (x < x0) x0 = x; if (x > x1) x1 = x; if (y < y0) y0 = y; if (y > y1) y1 = y; }
  return { n, bb: n ? [x0, y0, x1, y1] : [] };
}
window.neGlyphSoak = Object.assign(window.neGlyphSoak || {}, { run, check, tile, snap, diff, matrix, stress, offline, pack });
function parseMeta(h) { const m = {}; h.split(';').forEach(kv => { const p = kv.indexOf('='); if (p > 0) m[kv.slice(0, p)] = kv.slice(p + 1); }); return m; }
function pickState(s) { return { view: s.view, change: s.change, full: s.full, trees: s.trees, relief: s.relief, ortho: s.ortho, orthoOp: s.orthoOp, roads: s.roads, roadsOp: s.roadsOp, subsidy: s.subsidy, z: Math.round(s.z), pin: s.pin }; }
function str(x) { try { return typeof x === 'string' ? x : JSON.stringify(x); } catch (e) { return String(x); } }
function sleep(ms) { return new Promise(r => setTimeout(r, ms)); }
/* frames: how many animation frames the page gets in ms. None = the compositor is not drawing (docs/ne-glyph.md §Soak "No frames"):
   image decodes and the tile queue stand still behind it, so every tile check that follows would fail for the wrong reason. */
function framesIn(ms) { return new Promise(r => { let n = 0, on = true; const f = () => { n++; if (on) requestAnimationFrame(f); }; requestAnimationFrame(f); setTimeout(() => { on = false; r(n); }, ms); }); }
function frameAlive(ms) { return new Promise(r => { let ok = false; requestAnimationFrame(() => { ok = true; r(true); }); setTimeout(() => ok || r(false), ms); }); }
async function framesBack(max) { const t = performance.now(); while (performance.now() - t < max) { if (await framesIn(500) >= 2) return Math.round(performance.now() - t); } return -1; }
/* one line instead of twenty: no frame within 2.5 s of a step → FAIL 'frames …' naming the state, then wait (≤ 4 min) until they are back so the checks after it test tiles again */
async function framesGuard(want, at) { if (await frameAlive(2500)) return true; const w = await framesBack(240000); want('frames · the page got no animation frame at ' + at, false, (w < 0 ? 'none for 240 s' : 'back after ' + w + ' ms') + ' — a compositor stall, not a tile bug: node scripts/glyph_soak_probe.js names it'); return false; }
function mulberry(a) { return function () { a |= 0; a = a + 0x6D2B79F5 | 0; let t = Math.imul(a ^ a >>> 15, 1 | a); t = t + Math.imul(t ^ t >>> 7, 61 | t) ^ t; return ((t ^ t >>> 14) >>> 0) / 4294967296; }; }
