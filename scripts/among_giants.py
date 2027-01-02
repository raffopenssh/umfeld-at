#!/usr/bin/env python3
"""Among Giants: roadless forests where giants stand beside small trees, ranked. Austria or any box in it.

Everything comes from public sources: the cells of this service (no key needed) and the
OpenStreetMap extract of Geofabrik. Method, limits and how to check a result: docs/among-giants.md.

    pip install numpy scipy pyogrio
    export UMFELD_URL=https://…                                        # public address of the service (or --base)
    python3 scripts/among_giants.py --bbox 14.45,47.50,14.80,47.65     # a valley: about 20 MB of cells, minutes
    python3 scripts/among_giants.py                                    # Austria: about 2.5 GB, hours (fair use)

Steps (all by default, or name some): squares get roads raster stands rank. Each leaves its files in
--dir and `get` goes on where it stopped. The road extract (0.8 GB) is fetched once; --pbf takes your own.
Austria needs about 5 GB of memory and 8 GB of disk.

Result: giants.json and giants.csv in --dir, best first, each with a link that opens the forest on the map.
They are never committed: most such forests have no protection (docs/among-giants.md, "Before you publish a list").
"""
import argparse, collections, concurrent.futures, csv, gzip, json, math, os, struct, sys, time, urllib.error, urllib.parse, urllib.request
import numpy as np

# ---- the rules (docs/among-giants.md explains each) ----
MIX = 140            # height mosaic, % of what is usual at that altitude and stand height
HREL = 100           # tallest tree, % of the 95th percentile at its altitude
WOODED = 30          # crown cover of a wooded cell, %
STAND_TALL = .8      # stand height against the usual 95th percentile, for a cell that carries a stand
STAND_MIXED = .6     # share of such cells in the window
STAND_WOODED = .75   # share of wooded cells in the window
STAND_LOSS = .1      # at most this share with recorded forest loss, in a wider window
MIN_HA = 5           # stands and pieces
ROAD_M = 60          # cells closer to a road are taken out
STRIP_RUN_M = 150    # a level strip in steep ground counts as a road when it runs on this far
LINK_M = 45          # gaps a piece may bridge
STRIP = ([12, 17, 20, 25, 30, 40], [60, 25, 14, 7, 4, 3])   # slope in degrees -> bench in % from which a cell is a strip
SAMPLE_MIN = 10      # matching sample cells (1 in 49) in a res-9 cell and its ring: the square is read
ROADS = ('track', 'service', 'unclassified', 'residential', 'tertiary', 'secondary', 'primary', 'living_street', 'tertiary_link', 'trunk', 'motorway', 'road')

# height of a tree measured on a slope: median excess in m; the 95th percentile of the corrected height by altitude
EXCESS = ([5, 15, 25, 35, 45, 55], [.5, 1, 1.5, 2.2, 3, 4.5])
TALL = ([400, 600, 800, 1000, 1200, 1400, 1600, 1800, 2000], [34.0, 35.4, 36.1, 36.1, 35.2, 33.7, 32.4, 30.3, 27.2])
# 95th percentile of the stand height by altitude
STAND95 = (list(range(200, 2101, 100)), [33.14, 34.21, 36.04, 37.55, 38.27, 38.4, 38.34, 38.4, 38.56, 38.52, 37.96, 36.99, 36.09, 35.49, 34.9, 33.97, 32.7, 31.36, 30.44, 30.15])

AUSTRIA = (9.4, 46.3, 17.3, 49.1)
PBF = 'https://download.geofabrik.de/europe/austria-latest.osm.pbf'
STEP = .025                     # a square of the cell index, degrees
PLANES = ('core', 'ext', 'hm', 'gnd')
UNIT_M = 1000 / 12.1            # one unit of the map frame in frame metres
TRUE = 1.044                    # frame metres -> metres on the ground, middle of Austria
PX = 25.                        # raster, frame metres
CELL_HA = .0307
UA = 'among-giants/1 (+https://github.com/raffopenssh/umfeld-at)'


def frame(lon, lat):
    """lon/lat -> frame metres (the frame the cell index is in)."""
    return ((np.asarray(lon, float) * .67430239 - 6.4393282) * 1289.16 + 40) * UNIT_M, ((48.999889 - np.asarray(lat, float)) * 1289.16 + 40) * UNIT_M


def lonlat(x, y):
    return ((np.asarray(x, float) / UNIT_M - 40) / 1289.16 + 6.4393282) / .67430239, 48.999889 - (np.asarray(y, float) / UNIT_M - 40) / 1289.16


def fetch(url, tries=10):
    """-> (body, headers); None when there is nothing (404). Waits as long as the service asks."""
    h = {'User-Agent': UA, 'Accept-Encoding': 'gzip'}
    if os.environ.get('UMFELD_KEY') and url.startswith(a.base):
        h['X-Export-Key'] = os.environ['UMFELD_KEY']
    for t in range(tries):
        try:
            with urllib.request.urlopen(urllib.request.Request(url, headers=h), timeout=120) as r:
                b = r.read()
                return (gzip.decompress(b) if r.headers.get('Content-Encoding') == 'gzip' else b), r.headers
        except urllib.error.HTTPError as e:
            if e.code == 404:
                return None
            if e.code not in (202, 429, 500, 502, 503, 504):
                sys.exit('%s: %s %s' % (url, e.code, e.read()[:300].decode('utf8', 'replace')))
            s = e.headers.get('Retry-After', '')
            w = float(s) if s.isdigit() else 4 * (t + 1)
            if w > 30:
                print('  asked to wait %d s' % w, flush=True)
            time.sleep(min(w, 3600))
        except (urllib.error.URLError, OSError):
            time.sleep(4 * (t + 1))
    raise RuntimeError('no answer: ' + url)


def api(path, **q):
    r = fetch(a.base + path + '?' + urllib.parse.urlencode(q))
    return r and json.loads(r[0])


# ---- squares: where the national sample shows mixed tall forest ----
def squares():
    from scipy.spatial import cKDTree
    f = 'mix>=%d,sth>=%d,canopy>=%d,loss=unk' % (MIX, int(STAND_TALL * min(STAND95[1])), WOODED)
    w, s, e, n = a.bbox
    P = []
    for x in np.arange(w - .02, e + .02, 2):
        for y in np.arange(s - .02, n + .02, 1.5):
            r = fetch(a.base + '/api/v1/ne/glyph/fnat?' + urllib.parse.urlencode(dict(res=9, bbox='%.3f,%.3f,%.3f,%.3f' % (x, y, min(x + 2, e + .02), min(y + 1.5, n + .02)), f=f)))
            b = r[0]
            if b[:4] != b'NSF9':
                sys.exit('unexpected answer: %r' % b[:200])
            k = struct.unpack_from('<I', b, 4)[0]
            P.append(np.c_[9 + np.frombuffer(b, '<u2', k, 8) / 65535 * 9, 46 + np.frombuffer(b, '<u2', k, 8 + 2 * k) / 65535 * 4, np.frombuffer(b, 'u1', k, 8 + 4 * k)])
    P = np.unique(np.concatenate(P), axis=0)
    if not len(P):
        sys.exit('no forest of this kind in the box')
    xy = np.c_[P[:, 0] * 75.5, P[:, 1] * 111.2]
    near = cKDTree(xy).query(xy, 8, distance_upper_bound=.42)[1]
    hit = P[np.r_[P[:, 2], 0][near].sum(1) >= SAMPLE_MIN]
    S = set()
    for dx in (-.003, 0, .003):
        for dy in (-.002, 0, .002):
            i, j = np.floor((hit[:, 0] + dx) / STEP).astype(int), np.floor((hit[:, 1] + dy) / STEP).astype(int)
            S |= set(zip(i.tolist(), j.tolist()))
    S = sorted((i, j) for i, j in S if (i + 1) * STEP > w and i * STEP < e and (j + 1) * STEP > s and j * STEP < n)
    json.dump(S, open('squares.json', 'w'))
    print(len(S), 'squares, about %d MB' % (len(S) * .3))


def path(i, j, p):
    return 'cells/%d_%d_%s.gz' % (i, j, p)


def get():
    os.makedirs('cells', exist_ok=True)
    J = [(i, j, p) for i, j in json.load(open('squares.json')) for p in PLANES if not os.path.exists(path(i, j, p))]
    print(len(J), 'files to fetch', flush=True)
    part = []

    def one(t):
        i, j, p = t
        for n in range(8):
            r = fetch(a.base + '/api/v1/ne/glyph/fidx?i=%d&j=%d&p=%s' % t)
            if r is None or r[1].get('Cache-Control') != 'no-store':
                break
            time.sleep(4 + 3 * n)       # the square is still being put together
        else:
            part.append(t)              # not kept: the next run asks again
            return
        f = path(*t)
        open(f + '.t', 'wb').write(gzip.compress(r[0], 3) if r else b'')
        os.rename(f + '.t', f)

    with concurrent.futures.ThreadPoolExecutor(4) as ex:
        for n, _ in enumerate(ex.map(one, J), 1):
            if n % 400 == 0:
                print(time.strftime('%H:%M:%S'), n, '/', len(J), flush=True)
    if part:
        sys.exit('%d files were not complete yet: run `get` again later' % len(part))


# ---- one file of the cell index (layout: /api/v1/docs/ne.md, glyph/fidx) ----
def load(f):
    b = open(f, 'rb').read() if os.path.exists(f) else b''
    b = gzip.decompress(b) if b else b''
    if len(b) < 15:
        return None
    _, _, n, hl = struct.unpack('<BHII', b[4:15])
    H, p = json.loads(b[15:15 + hl]), 15 + hl
    if not n:
        return None
    rows, I, J = struct.unpack_from('<H', b, p)[0], [], []
    p += 2
    for _ in range(rows):
        j, k = struct.unpack_from('<hH', b, p)
        p += 4
        for _ in range(k):
            i0, l = struct.unpack_from('<hH', b, p)
            p += 4
            I.append(np.arange(i0, i0 + l))
            J.append(np.full(l, j))
    i, j, o = np.concatenate(I).astype(float), np.concatenate(J).astype(float), {}
    for c in H['cols']:
        t = np.dtype({'u8': 'u1', 'i8': 'i1', 'u16': '<u2'}[c['dt']])
        o[c['id']] = np.frombuffer(b, t, n, p)
        p += t.itemsize * n
    q = H['a']
    T = [np.ones(n), i, j] + ([i * i, i * j, j * j] if len(q) >= 12 else [])
    o['x'] = sum(k * t for k, t in zip(q, T)) * UNIT_M
    o['y'] = sum(k * t for k, t in zip(q[len(T):], T)) * UNIT_M
    return o


def cells(i, j):
    c, e, h, g = (load(path(i, j, p)) for p in PLANES)
    if c is None or e is None or h is None:
        return None
    n = len(c['x'])
    if any(len(q['x']) != n for q in (e, h, g) if q):
        print('planes of different age, left out:', i, j, '(delete its files and run `get`)')
        return None
    num = lambda v, no, k=1.: np.where(v == no, np.nan, v * k)
    ht, el = num(c['ht'], 255, .5), num(c['el'], 65535)
    top = ht - np.interp(c['sl90'], *EXCESS)
    hrel = 100 * top / np.interp(np.nan_to_num(el), *TALL)
    hrel[~(top >= 5) | (c['sl'] >= 55) | (c['sl90'] >= 58) | ~((el >= 100) & (el <= 2100))] = np.nan
    return dict(x=c['x'], y=c['y'], sl=c['sl'].astype(float), el=el, ht=ht, hrel=hrel, mix=num(h['mix'], 65535), sth=num(h['sth'], 255, .25),
                canopy=num(e['canopy'], 255, 100 / 254), loss=(e['loss'] > 0) & (e['loss'] < 255),
                bench=num(g['bench'], 65535, .1) if g else np.full(n, np.nan))


# ---- rasters of 25 m over the squares ----
def grid():
    S = np.array(json.load(open('squares.json')))
    (x0, x1), (y1, y0) = frame([S[:, 0].min() * STEP - .01, (S[:, 0].max() + 1) * STEP + .01], [S[:, 1].min() * STEP - .01, (S[:, 1].max() + 1) * STEP + .01])
    X, Y = frame(AUSTRIA[0], AUSTRIA[3])      # the pixels lie the same whatever the box: a stand does not change with it
    x0, y0 = X + math.floor((x0 - X) / PX) * PX, Y + math.floor((y0 - Y) / PX) * PX
    return x0, y0, int((x1 - x0) / PX) + 1, int((y1 - y0) / PX) + 1, [tuple(s) for s in S.tolist()]


def pixel(x, y, G):
    return ((y - G[1]) / PX).astype(np.int64) * G[2] + ((x - G[0]) / PX).astype(np.int64)


def roads():
    """Every OSM road and track as 25 m pixels."""
    import pyogrio.raw
    f = a.pbf or 'austria.osm.pbf'
    if not os.path.exists(f):
        print('fetching', PBF, flush=True)
        urllib.request.urlretrieve(PBF, f + '.t')
        os.rename(f + '.t', f)
    G = grid()
    x0, y0, W, H, _ = G
    m = np.zeros(W * H, bool)
    lo, la = lonlat([x0, x0 + W * PX], [y0 + H * PX, y0])
    os.environ.setdefault('OSM_MAX_TMPFILE_SIZE', '1000')
    _, _, geo, _ = pyogrio.raw.read(f, layer='lines', columns=['highway'], bbox=(lo[0], la[0], lo[1], la[1]), where='highway IN (%s)' % ','.join("'%s'" % r for r in ROADS))
    n = 0
    for b in geo:
        if b is None:
            continue
        p = np.frombuffer(b, '<f8', offset=9).reshape(struct.unpack_from('<I', b, 5)[0], -1)
        x, y = frame(p[:, 0], p[:, 1])
        c = np.r_[0, np.cumsum(np.hypot(np.diff(x), np.diff(y)))]
        if c[-1] < 10:
            continue
        t = np.arange(0, c[-1], 20.)
        x, y = np.interp(t, c, x), np.interp(t, c, y)
        k = (x >= x0) & (x < x0 + W * PX) & (y >= y0) & (y < y0 + H * PX)
        m[pixel(x[k], y[k], G)] = True
        n += 1
    if not n:
        sys.exit('no roads read from ' + f)
    np.save('osm.npy', np.packbits(m))
    print(n, 'roads and tracks')


LAYERS = ('all', 'tall', 'wooded', 'loss', 'strip')


def raster():
    G = grid()
    R = {q: np.zeros(G[2] * G[3], np.uint8) for q in LAYERS}
    miss = 0
    for n, (i, j) in enumerate(G[4]):
        d = cells(i, j)
        if d is None:
            miss += 1
            continue
        w = (d['canopy'] >= WOODED) & np.isfinite(d['ht'])
        tall = w & (d['mix'] >= MIX) & (d['sth'] >= STAND_TALL * np.interp(np.nan_to_num(d['el']), *STAND95)) & np.isfinite(d['el'])
        p = pixel(d['x'], d['y'], G)
        for q, v in zip(LAYERS, (np.ones(len(p), bool), tall, w, d['loss'], d['bench'] >= np.interp(d['sl'], *STRIP))):
            np.add.at(R[q], p[v], 1)
        if n % 500 == 0:
            print(n, '/', len(G[4]), flush=True)
    for q, v in R.items():
        np.save('r_%s.npy' % q, v)
    print('squares without data:', miss)


def stands():
    from scipy import ndimage as nd
    _, _, W, H, _ = grid()
    Z = {q: np.load('r_%s.npy' % q, mmap_mode='r').reshape(H, W) for q in LAYERS}
    g = np.zeros((H, W), bool)
    for s in range(0, H, 2000):          # bands with a margin: memory
        u, e, t = max(0, s - 12), min(H, s + 2012), min(H, s + 2000)
        r = lambda q: Z[q][u:e].astype('f4')
        win = lambda v, k: nd.uniform_filter(v, k, mode='constant')
        N = r('all')
        w = win(N, 7)
        ok = (N > 0) & (win(r('tall'), 7) >= STAND_MIXED * w) & (win(r('wooded'), 7) >= STAND_WOODED * w) & (win(r('loss'), 9) / np.maximum(win(N, 9), 1e-6) <= STAND_LOSS)
        g[s:t] = nd.binary_opening(ok, np.ones((3, 3)))[s - u:t - u]
    lab, n = nd.label(g)
    np.save('stands.npy', lab.astype(np.int32))
    print('stands of any size:', n)
    del lab, g
    l, n = nd.label(np.asarray(Z['strip']) > 0, np.ones((3, 3)))
    run = np.array([0] + [math.hypot(o[0].stop - o[0].start, o[1].stop - o[1].start) * PX for o in nd.find_objects(l)])
    road = (run >= STRIP_RUN_M)[l]
    print('level strips that run on:', int((run >= STRIP_RUN_M).sum()))
    del l
    road |= np.unpackbits(np.load('osm.npy'), count=W * H).reshape(H, W).astype(bool)
    o = np.zeros((H, W), np.uint8)       # distance to the nearest road, quarter pixels, capped at 60 pixels
    for s in range(0, H, 1500):
        u, e = max(0, s - 60), min(H, s + 1560)
        if road[u:e].any():
            o[s:s + 1500] = (np.minimum(nd.distance_transform_edt(~road[u:e]), 60) * 4)[s - u:s - u + 1500]
        else:
            o[s:s + 1500] = 240
    np.save('road_m.npy', o)


def rank():
    from scipy.sparse import coo_matrix
    from scipy.sparse.csgraph import connected_components
    from scipy.spatial import cKDTree
    G = grid()
    lab, dist, P = np.load('stands.npy', mmap_mode='r').ravel(), np.load('road_m.npy', mmap_mode='r').ravel(), []
    for i, j in G[4]:
        d = cells(i, j)
        if d is None:
            continue
        p = pixel(d['x'], d['y'], G)
        l = lab[p]
        m = l > 0
        if m.any():
            d.update(stand=l, road=dist[p] * (PX / 4 * TRUE), giant=(d['mix'] >= MIX) & (d['hrel'] >= HREL) & ~d['loss'])
            P.append({q: d[q][m] if q in ('stand', 'giant') else d[q][m].astype('f4' if q not in 'xy' else 'f8') for q in ('x', 'y', 'stand', 'giant', 'road', 'mix', 'sth', 'ht', 'el', 'sl')})
    if not P:
        sys.exit('no stands')
    C = {q: np.concatenate([p[q] for p in P]) for q in P[0]}
    del P
    keep = (np.bincount(C['stand'])[C['stand']] * CELL_HA >= MIN_HA) & (C['road'] > ROAD_M)
    C = {q: v[keep] for q, v in C.items()}
    if not keep.any():
        sys.exit('no stand of %d ha away from roads' % MIN_HA)
    xy = np.c_[C['x'], C['y']] * TRUE
    e = cKDTree(xy).query_pairs(LINK_M, output_type='ndarray')
    e = e[C['stand'][e[:, 0]] == C['stand'][e[:, 1]]]
    c = connected_components(coo_matrix((np.ones(len(e), 'i1'), (e[:, 0], e[:, 1])), shape=(len(xy),) * 2), directed=False)[1]
    o = np.argsort(c, kind='stable')
    first = np.r_[0, np.flatnonzero(np.diff(c[o])) + 1, len(o)]
    out = []
    checked = [(float(r['lon']), float(r['lat']), r.get('why') or 'left out') for r in csv.DictReader(open(a.leave_out))] if a.leave_out else []
    for s, t in zip(first, first[1:]):
        if (t - s) * CELL_HA < MIN_HA:
            continue
        k = o[s:t]
        v = {q: C[q][k] for q in C}
        q = int(np.argmin(np.hypot(v['x'] - np.median(v['x']), v['y'] - np.median(v['y']))))
        (w, E), (S, N) = lonlat([v['x'].min(), v['x'].max()], [v['y'].max(), v['y'].min()])
        lo, la = lonlat(v['x'][q], v['y'][q])
        why = [z for X, Y, z in checked if w <= X <= E and S <= Y <= N and np.hypot(*(np.c_[v['x'], v['y']] - np.array(frame(X, Y)).ravel()).T).min() < 40]
        md = lambda f: float(np.nanmedian(v[f]))
        out.append(dict(giant_ha=round(float(v['giant'].sum()) * CELL_HA, 2), ha=round(len(k) * CELL_HA, 1), lon=round(float(lo), 5), lat=round(float(la), 5), elev_m=round(md('el')), slope_deg=round(md('sl')),
                        stand_m=round(md('sth'), 1), tallest_m=round(float(np.nanmax(v['ht'])), 1), mix=round(md('mix')), flat=bool((v['sl'] < 12).mean() >= .5 or md('sl') < 14),
                        stand=int(v['stand'][0]), box=[round(float(z), 5) for z in (w, S, E, N)], left_out=why[0] if why else None))
    out.sort(key=lambda r: -r['giant_ha'])
    seen, L, n = set(), [], collections.Counter()
    for r in out:                        # one piece per stand
        if r['left_out'] or r['stand'] in seen:
            n['left out' if r['left_out'] else 'second piece of a stand'] += 1
            continue
        seen.add(r['stand'])
        L.append(r)
        if len(L) == a.top:
            break
    for i, r in enumerate(L, 1):
        r.update(rank=i, place=None, note=None)
        del r['left_out']
        d = (api('/api/v1/context', lon=r['lon'], lat=r['lat'], include='municipality') or {}).get('data') or {}
        r['place'] = (d.get('municipality') or {}).get('name') or (d.get('municipality') or {}).get('municipality_name')
        w, S, E, N = r['box']
        r['note'], r['url'] = link(r, w, S, E, N)
        r['stand'] = int(r['stand'])
    json.dump(L, open('giants.json', 'w'), ensure_ascii=False, indent=1)
    F = ['rank', 'giant_ha', 'ha', 'place', 'lon', 'lat', 'elev_m', 'slope_deg', 'stand_m', 'tallest_m', 'mix', 'flat', 'note', 'url']
    with open('giants.csv', 'w', newline='') as f:
        c = csv.DictWriter(f, F, extrasaction='ignore')
        c.writeheader()
        c.writerows(L)
    print(len(out), 'pieces of %d ha or more; %d listed' % (MIN_HA, len(L)), dict(n) or '', '-> %s' % os.path.abspath('giants.csv'))


def link(r, w, s, e, n):
    """The forest on the map: spikes on, relief, and the nearest published note within a kilometre open."""
    p = lambda k: '%.4f,%.4f,%.4f,%.4f' % (w - k / 75.5, s - k / 111.2, e + k / 75.5, n + k / 111.2)
    d = (api('/api/v1/notes', bbox=p(1)) or {}).get('data') or {}
    far = lambda q: math.hypot(max(w - q['lon'], 0, q['lon'] - e) * 75.5, max(s - q['lat'], 0, q['lat'] - n) * 111.2)
    c = sorted((far(q), t['n']) for t in d.get('notes') or [] for q in (t.get('places') or [t]) if q.get('lon') is not None)
    head = 'note=%d' % c[0][1] if c and c[0][0] <= 1 else 'pt=%.5f,%.5f' % (r['lon'], r['lat'])
    f = 'mix%%3E=%d,hrel%%3E=%d,loss=unk,rd%%3E=100,bench%%3C=20' % (MIX, HREL)
    return (c[0][1] if head[0] == 'n' else None), '%s/#%s;full;trees=m;relief;f=%s;spots=%s;fn=%s;screen;box=%s' % (a.base, head, f, p(.15), urllib.parse.quote(r['place'] or 'forest'), p(.3))


STEPS = dict(squares=squares, get=get, roads=roads, raster=raster, stands=stands, rank=rank)
if __name__ == '__main__':
    P = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    P.add_argument('steps', nargs='*', metavar='step', help=' '.join(STEPS))
    P.add_argument('--bbox', default=AUSTRIA, type=lambda s: tuple(map(float, s.split(','))), help='west,south,east,north (default: Austria)')
    P.add_argument('--dir', default='among_giants_out', help='working directory')
    P.add_argument('--base', default=os.environ.get('UMFELD_URL', ''), help='public address of the service (or UMFELD_URL)')
    P.add_argument('--pbf', type=os.path.abspath, help='an OpenStreetMap extract you already have')
    P.add_argument('--top', type=int, default=100)
    P.add_argument('--leave-out', type=os.path.abspath, help='CSV lon,lat,why: pieces you ruled out by eye')
    a = P.parse_args()
    a.base = a.base.rstrip('/')
    if not a.base.startswith('http'):
        P.error('give the address of the service: --base https://… or UMFELD_URL')
    bad = [s for s in a.steps if s not in STEPS]
    if bad or len(a.bbox) != 4:
        P.error('unknown step ' + bad[0] if bad else '--bbox takes west,south,east,north')
    os.makedirs(a.dir, exist_ok=True)
    os.chdir(a.dir)
    for s in a.steps or STEPS:
        print('==', s, time.strftime('%H:%M:%S'), flush=True)
        STEPS[s]()
