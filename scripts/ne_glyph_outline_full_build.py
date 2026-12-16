#!/usr/bin/env python3
"""Build the full-resolution outlines behind /api/v1/ne/glyph/admin/outline?c=…&format=geojson&detail=full
(ne_glyph_outline_full.go) and the Gemeinde lists of the sites in the names export.

  data/ne_glyph_outline_full.bin       one gzip member per unit: the MultiPolygon "coordinates" JSON
  data/ne_glyph_outline_full.json.gz   {v, built, units:{code:[offset, length, raw bytes, vertices, tolerance_m, [w,s,e,n]]},
                                        g:{site code:[Gemeinde codes]}}

  gem       Statistik Austria "Gliederung Österreichs in Gemeinden" (OGD, CC BY 4.0, MGI Lambert) at full
            resolution — NOT the coarse data/gemeinden_v2.geojson.gz the glyph is built from:
              curl -L -o g.zip 'https://www.statistik.gv.at/gs-open/GEODATA/ows?service=WFS&version=1.0.0&request=GetFeature&typeName=GEODATA:STATISTIK_AUSTRIA_GEM_<YYYY>0101&outputFormat=SHAPE-ZIP&format_options=CHARSET:UTF-8'
              unzip g.zip && ogr2ogr -f GeoJSONSeq gem.jsonl STATISTIK_AUSTRIA_GEM_<YYYY>0101.shp -lco RS=NO
              python3 scripts/ne_glyph_outline_full_build.py gem.jsonl
            tolerance 1.5 m (the datum shift to WGS 84). The download is not kept.
  bz / bl   dissolved from them (parts and holes under 0.1 ha dropped)
  n2k       EEA Natura 2000 polygons as they are in data/natura2000_at.geojson.gz (tolerance 0)
  at        OSM relation 16239 as it is in data/osm_austria_boundary.geojson.gz (tolerance 0)
  pa        NOT here: a protected area is published as its H3 res-12 cell set only (the glyph file's rings)

Every geometry: made valid, snapped to 1e-6° (valid output), shells counter-clockwise, holes clockwise
(RFC 7946). A unit whose JSON would pass CAP bytes is simplified just enough (tolerance in the index).
g = the Gemeinden whose Statistik Austria outline shares at least one cell's area (307 m²) with the
site (n2k: the EEA polygon; pa: the cell-set rings of data/ne_glyph_admin.json.gz).
Needs shapely 2, ogr2ogr. ~10 min. The two files are built locally and never committed (~40 MB). Rerun after ne_glyph_admin_build.py / ne_glyph_pa_build.py."""
import json, gzip, os, sys, math, collections, datetime
import shapely
from shapely.geometry import shape, Polygon, MultiPolygon
from shapely.geometry.polygon import orient
from shapely.ops import unary_union
from shapely import STRtree, make_valid

CAP = 8 << 20
SRC = sys.argv[1] if len(sys.argv) > 1 else '/tmp/sagem/gem.jsonl'
CELL_M2 = 307.0

def polys(g):
    if g.is_empty: return []
    if g.geom_type == 'Polygon': return [g]
    if g.geom_type == 'MultiPolygon': return list(g.geoms)
    return [p for x in getattr(g, 'geoms', []) for p in polys(x)]

def clean(g):
    g = MultiPolygon(polys(make_valid(g)))
    g = shapely.set_precision(g, 1e-6)
    ps = [orient(p, 1.0) for p in polys(g) if p.area > 0]
    ps.sort(key=lambda p: (-p.area, p.bounds))
    return MultiPolygon(ps)

def coords(g):
    out, n = [], 0
    for p in g.geoms:
        rs = []
        for r in [p.exterior] + list(p.interiors):
            c = [[round(x, 6), round(y, 6)] for x, y in r.coords]
            n += len(c); rs.append(c)
        out.append(rs)
    return json.dumps(out, separators=(',', ':')), n

def m_per_deg(g):
    return 111320.0 * math.cos(math.radians(g.centroid.y))

units, blob, G = {}, bytearray(), {}
def put(code, g, tol_m=0.0):
    g = clean(g)
    s, n = coords(g)
    tol = 0.0
    while len(s) > CAP:  # simplify just enough
        tol = max(1e-5, tol * 1.6)
        g2 = clean(g.simplify(tol, preserve_topology=True))
        s, n = coords(g2)
        tol_m = max(tol_m, round(tol * 111320, 1))
    z = gzip.compress(s.encode(), 9, mtime=0)
    units[code] = [len(blob), len(z), len(s), n, tol_m, [round(v, 6) for v in g.bounds]]
    blob.extend(z)
    return g

DATUM_M = 1.5  # MGI → WGS 84 by the file's own 7 parameters
gem = {}
bz = collections.defaultdict(list); bl = collections.defaultdict(list)
feats = sorted((json.loads(l) for l in open(SRC)), key=lambda f: f['properties']['g_id'])
for f in feats:
    c = f['properties']['g_id']
    gem[c] = put(c, shape(f['geometry']), DATUM_M)
    bz[c[:3]].append(gem[c]); bl[c[0]].append(gem[c])
del feats
# Gemeinden of the glyph file that the current Statistik Austria file no longer has (merged since):
# the coarse polygon the glyph was built from, tolerance stated
old = json.load(gzip.open('data/gemeinden_v2.geojson.gz'))
for f in old['features']:
    c = f['properties']['id']
    if c not in gem: put(c, shape(f['geometry']), 100.0); print('coarse fallback', c)
def dissolve(gs):
    u = unary_union(gs)
    out, dropped = [], 0
    for p in polys(u):
        k = m_per_deg(p) * 111320.0
        if p.area * k < 1000: dropped += 1; continue
        keep = [i for i in p.interiors if Polygon(i).area * k >= 1000]
        dropped += len(p.interiors) - len(keep)
        out.append(Polygon(p.exterior, keep))
    return MultiPolygon(out), dropped
for c, gs in sorted(bz.items()):
    u, n = dissolve(gs); put(c, u, DATUM_M)
    if n: print('bz', c, 'slivers dropped', n)
for c, gs in sorted(bl.items()):
    u, n = dissolve(gs); put(c, u, DATUM_M)
    if n: print('bl', c, 'slivers dropped', n)
gcodes = sorted(gem); tree = STRtree([gem[c] for c in gcodes])
def touched(g):
    out, best = [], (0.0, '')
    for i in tree.query(g, predicate='intersects'):
        a = gem[gcodes[i]].intersection(g)
        if a.is_empty: continue
        best = max(best, (a.area, gcodes[i]))
        if a.area * m_per_deg(a) * 111320.0 >= CELL_M2: out.append(gcodes[i])
    if not out and best[1]: out = [best[1]]  # a site smaller than a cell: the Gemeinde it lies in
    return sorted(out)
n2 = json.load(gzip.open('data/natura2000_at.geojson.gz'))
for f in sorted(n2['features'], key=lambda f: f['properties']['SITECODE']):
    c = f['properties']['SITECODE']
    G[c] = touched(put(c, shape(f['geometry'])))
at = json.load(gzip.open('data/osm_austria_boundary.geojson.gz'))
put('AT', shape(at['geometry']))
a = json.load(gzip.open('data/ne_glyph_admin.json.gz'))
for u in a['pa']:
    g = None
    for r in u['r']:  # even-odd rings
        p = make_valid(Polygon(r)); g = p if g is None else g.symmetric_difference(p)
    G[u['c']] = touched(g)
open('data/ne_glyph_outline_full.bin', 'wb').write(blob)
idx = {'v': 1, 'built': datetime.date.today().isoformat(), 'units': units, 'g': G}
gzip.open('data/ne_glyph_outline_full.json.gz', 'wb', 9).write(json.dumps(idx, separators=(',', ':')).encode())
big = max(units.items(), key=lambda kv: kv[1][2])
big_all = sorted(units.items(), key=lambda kv: -kv[1][2])[:5]
print([(k, v[2] >> 10, v[1] >> 10, v[3], v[4]) for k, v in big_all])
print(len(units), 'units', len(blob) >> 10, 'KB bin', sum(v[3] for v in units.values()), 'verts; largest', big[0], big[1][2] >> 10, 'KB raw',
      big[1][1] >> 10, 'KB gz; simplified:', [(k, v[4]) for k, v in units.items() if v[4] > 2], '; no g:', [k for k, v in G.items() if not v][:20])
for c in ('AT2205000', '40101', '4', '901', 'AT'): print(c, units[c][1:], G.get(c))
print('PG555596205', G.get('PG555596205'))
