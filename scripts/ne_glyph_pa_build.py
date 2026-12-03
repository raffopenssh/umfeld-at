#!/usr/bin/env python3
"""Add the protected areas ('pa' collection) to data/ne_glyph_admin.json.gz.

Source: WDPA country download for Austria (protectedplanet.net/country/AUT, file geodatabase),
converted once with (needs shapely 2 and h3 4)
    ogr2ogr -f GeoJSONSeq poly.jsonl WDPA_WDOECM_<Mon><Year>_Public_AUT.gdb WDPA_WDOECM_poly_<Mon><Year>_AUT
    python3 scripts/ne_glyph_pa_build.py poly.jsonl "December 2026"
The raw download is never committed. Rewrites only the 'pa' key. Needs shapely 2.

What it does to the 1 680 WDPA rows, so that the find box shows one row per thing a person
would name:
  1. Natura 2000 rows (Birds / Habitats Directive) are dropped — the 'n2k' collection already
     holds them from the EEA file. A remaining area that coincides with a Natura 2000 site
     (IoU >= .9) carries its SITECODE in x2: the client shows ONE row ("also Natura 2000").
  2. Names: register prefixes ("Naturschutzgebiete (NSG) - NSG …") go, transliterated umlauts
     of those rows come back, a national / biosphere / nature park is called one.
  3. PARKS (the table below): the rows of a national / biosphere park or wilderness area — WDPA
     lists a park as one row per zone and per Land — become ONE park (union) with children:
     its zones, its Land parts ("… (Salzburg)") and zone x Land (p = parent code, z = the short
     label under the parent; p2/z2 = the second parent, the Land part). Zone labels are WDPA's
     where the row names one; where two rows of a park carry the same name the zone is told
     from the published zone areas (comment per park). The script stops when a listed SITE_ID
     is gone or a national park row is not in the table.
     Vienna's "X, Teil A, …" rows become the area X with its parts the same way.
  4. Same designation, same name, < 3 km apart = one area in several rows -> merged.
  5. Twins: two designations over the same ground (IoU >= .9, e.g. Naturpark Pöllauer Tal and
     the Landschaftsschutzgebiet of that name) -> one row, the other designation in x ("also …").
  6. 'in' = the smallest park that holds >= 85 % of an area ("in Biosphärenpark Wienerwald").
  7. Areas under 0.2 ha (a handful of res-12 cells) are left out.
  8. NO WDPA GEOMETRY IS WRITTEN. 'r' is the edge of the area's H3 res-10 cell mask (cells whose
     centre lies inside; ~1.5 ha each), bbox is the mask's. WDPA terms: no redistribution of the
     data, also not through a web service or map — see MASK_RES below.

Row: {c, n, t, ha, bl, p?, z?, p2?, z2?, zk?, in?, x?, x2?, bbox, r}   (zk = 'l': a Land part)
  c   PA<SITE_ID> (merged rows: the smallest) · PG<smallest SITE_ID of the park>[zone letter][Land digit | n] · …L<Land digit> a Land part
  t   kind key -> PA_KINDS (label, rank), mirrored in ne_glyph.go PA_T
  bl  Bundesland digits the area touches (>= 3 % of it), e.g. "257"
"""
import json, gzip, os, re, sys, collections
from shapely.geometry import shape, Polygon
from shapely.ops import unary_union
from shapely import STRtree, make_valid

src = sys.argv[1]
version = sys.argv[2] if len(sys.argv) > 2 else ''
MIN_HA = 0.2

# kind key: (WDPA DESIG, priority — lower wins a twin)
KINDS = {
    'np': ('Nationalpark', 0), 'bsp': ('Biosphärenpark', 1), 'wild': ('Wildnisgebiet', 2), 'nup': ('Naturpark', 3),
    'nsg': ('Naturschutzgebiet', 4), 'ssg': ('Sonderschutzgebiete', 5), 'ram': ('Wetland of International Importance (Ramsar Site)', 6),
    'ruh': ('Ruhegebiet', 7), 'lnsg': ('Landschafts- und Naturschutzgebiet', 8), 'lsg': ('Landschaftsschutzgebiet', 9),
    'pfl': ('Pflanzenschutzgebiet', 10), 'glt': ('Geschützter Landschaftsteil', 11),
    'loc': (None, 12),  # the small local designations: Geschützte Biotope, Örtliche Schutzgebiete, …
}
LABEL = {'np': 'Nationalpark', 'bsp': 'Biosphärenpark', 'wild': 'Wildnisgebiet', 'nup': 'Naturpark', 'nsg': 'Naturschutzgebiet',
         'ssg': 'Sonderschutzgebiet', 'ram': 'Ramsar-Gebiet', 'ruh': 'Ruhegebiet', 'lnsg': 'Landschafts- und Naturschutzgebiet',
         'lsg': 'Landschaftsschutzgebiet', 'pfl': 'Pflanzenschutzgebiet', 'glt': 'Geschützter Landschaftsteil', 'loc': 'Schutzgebiet'}
BY_DESIG = {v[0]: k for k, v in KINDS.items() if v[0]}
PRIO = {k: v[1] for k, v in KINDS.items()}
BLN = {"1": "Burgenland", "2": "Kärnten", "3": "Niederösterreich", "4": "Oberösterreich", "5": "Salzburg",
       "6": "Steiermark", "7": "Tirol", "8": "Vorarlberg", "9": "Wien"}

# A park = its WDPA rows, each with the zone it is and the Land it lies in (WDPA lists a park per
# zone and per Land). From them: the park (union) · its zones across the Länder · its Land parts
# ("Nationalpark Hohe Tauern (Salzburg)") · zone x Land (child of both: p = zone, p2 = Land part).
# row = (zone letter, Land digit, SITE_IDs[, own name]) — rows with a name are named pieces of
# their zone (the Sonderschutzgebiete). by_land: the zoning differs per Land (or exists in one
# only), so zones hang under the Land part and there is no park-wide zone.
# land_names: a Land part that has a name of its own.
PARKS = [
    # Kärnten (2011) and Tirol (1991) rows name their zone. Salzburg's two rows are both "Hohe Tauern":
    # 465 km² + the Sonderschutzgebiete (Sulzbachtäler 67 km², Piffkar, Wandl) = the published
    # Kernzone of ~538 km², the 268 km² row is the Außenzone (published 266 km²).
    dict(n='Nationalpark Hohe Tauern', t='np',
         zones={'K': 'Kernzone', 'A': 'Außenzone', 'S': 'Sonderschutzgebiete', 'W': 'Wildnisgebiet Sulzbachtäler'},
         rows=[('K', '2', [555596207]), ('K', '5', [555597901]), ('K', '7', [555597928]),
               ('A', '2', [555596208]), ('A', '5', [555597902]), ('A', '7', [555596205]),
               ('S', '2', [555596206], 'Gamsgrube'), ('S', '2', [555596209], 'Großglockner-Pasterze'),
               ('S', '5', [555632993, 555632994, 555632995], 'Piffkar'), ('S', '5', [555633828], 'Wandl'),
               ('W', '5', [555643517])]),
    # Naturzone 89 % of the park (published) = the 186 km² row
    dict(n='Nationalpark Kalkalpen', t='np', zones={'N': 'Naturzone', 'B': 'Bewahrungszone'},
         rows=[('N', '4', [555640715]), ('B', '4', [555632989])]),
    # Naturzone 86 % (published) = the 95 km² row
    dict(n='Nationalpark Gesäuse', t='np', zones={'N': 'Naturzone', 'B': 'Bewahrungszone'},
         rows=[('N', '6', [555597880]), ('B', '6', [555597879])]),
    # the Naturzone is the one block at the south end of the lake (2 parts), the Bewahrungszone
    # the ~400 pieces from the Zitzmannsdorfer Wiesen to the Hanság
    dict(n='Nationalpark Neusiedler See – Seewinkel', t='np', zones={'N': 'Naturzone', 'B': 'Bewahrungszone'},
         rows=[('N', '1', [555632992]), ('B', '1', [555632991])]),
    # WDPA zones only the Vienna part
    dict(n='Nationalpark Donau-Auen', t='np', by_land=True,
         zones={'N': 'Naturzone', 'M': 'Naturzone mit Management', 'A': 'Außenzone'},
         rows=[('', '3', [169109]), ('N', '9', [555632996]), ('M', '9', [555632997]),
               ('A', '9', [555632998, 555632999, 555633000, 555633001])]),
    dict(n='Nationalpark Thayatal', t='np', zones={}, rows=[('', '3', [169111])]),
    # Lower Austria: Dürrenstein (unzoned in WDPA); Styria: Lassingtal, filed as two Naturschutzgebiete
    dict(n='Wildnisgebiet Dürrenstein-Lassingtal', t='wild', by_land=True,
         zones={'N': 'Naturzone', 'M': 'Managementzone'},
         rows=[('', '3', [555595109]), ('N', '6', [555774236]), ('M', '6', [555774237])]),
    dict(n='Biosphärenpark Wienerwald', t='bsp', by_land=True,
         zones={'K': 'Kernzone', 'P': 'Pflegezone', 'E': 'Entwicklungszone'},
         rows=[('', '3', [555513780]), ('K', '9', [555633002]), ('P', '9', [555633003]), ('E', '9', [555633004])]),
    # ONE UNESCO biosphere reserve over two Länder, each with its own zoning law and words.
    # Lungau: three rows of one name — core 5 % · buffer 38 % · transition 57 % of the park.
    dict(n='Biosphärenpark Salzburger Lungau und Kärntner Nockberge', t='bsp', by_land=True,
         land_names={'5': 'Biosphärenpark Salzburger Lungau', '2': 'Biosphärenpark Kärntner Nockberge'},
         zones={'K': 'Kernzone', 'N': 'Naturzone', 'P': 'Pflegezone', 'E': 'Entwicklungszone'},
         rows=[('K', '5', [555692290]), ('P', '5', [555692291]), ('E', '5', [555692292]),
               ('N', '2', [555597926]), ('P', '2', [555597925]), ('E', '2', [555597924])]),
]
# WDPA files this Naturpark under Biosphärenpark
RECLASS = {555701520: 'nup'}

def clean(name, t, sub_loc_k):
    n = re.sub(r'\s+', ' ', name.replace('_', ' ').replace('ˮ', '"')).strip(' .')
    m = re.match(r'^(Naturschutzgebiete \(NSG\) - NSG|Landschaftsschutzgebiet \(LSG\) - LSG|Naturparks -) (.+)$', n)
    if m:
        n = m.group(2)
        # these (Kärnten) rows spell umlauts out; "ue" after a vowel or q is not one (Auen, Quelle)
        n = re.sub(r'(?<![aeiouäöüqAEIOUQ])ue', 'ü', n)
        n = re.sub(r'(?<![aeiouäöüAEIOU])oe', 'ö', n)
        n = re.sub(r'(?<![aeiouäöüAEIOU])ae', 'ä', n)
    n = re.sub(r'^(Naturschutzgebiet|Landschaftsschutzgebiet|[Gg]eschützter Landschaftsteil|NSG|LSG|GLT) (?=\S)', '', n) if t in ('nsg', 'lsg', 'glt') else n
    if t == 'nup':
        n = re.sub(r'^Teilbereich ', '', n)
        if 'naturpark' not in n.lower(): n = 'Naturpark ' + n
    n = re.sub(r'^UNESCO-', '', n)
    if t == 'bsp' and 'biosphärenpark' not in n.lower(): n = 'Biosphärenpark ' + n
    return n[0].upper() + n[1:]

def km2(g):  # deg² -> km² at the area's latitude
    import math
    return g.area * 111.32 * 110.95 * math.cos(math.radians(g.centroid.y))

rows = {}
for l in open(src):
    f = json.loads(l); p = f['properties']
    if 'Directive' in p['DESIG']: continue
    t = RECLASS.get(p['SITE_ID']) or BY_DESIG.get(p['DESIG'], 'loc')
    rows[p['SITE_ID']] = {'id': p['SITE_ID'], 't': t, 'raw': p['NAME'], 'n': clean(p['NAME'], t, None),
                          'g': make_valid(shape(f['geometry'])).buffer(0), 'x': set(), 'desig': p['DESIG']}
print(len(rows), 'rows without Natura 2000')

adm = json.load(gzip.open('data/ne_glyph_admin.json.gz'))
def ringpoly(u):
    g = None
    for r in u['r']:
        q = Polygon(r).buffer(0); g = q if g is None else g.symmetric_difference(q)
    return g
BL = {u['c']: ringpoly(u) for u in adm['bl']}
def lands(g):
    s = ''.join(c for c, b in sorted(BL.items()) if b.intersects(g) and b.intersection(g).area > 0.03 * g.area)
    if not s:  # a small area on the generalised state border
        d, c = min((b.distance(g), c) for c, b in BL.items())
        if d < 0.01: s = c
    return s

units = []  # {c, n, t, g, p, z, p2, z2, x:set}
used = set()
def take(i):
    if i not in rows: sys.exit('PARKS: SITE_ID %d is not in this WDPA release — revise the table' % i)
    if i in used: sys.exit('PARKS: SITE_ID %d listed twice' % i)
    used.add(i); return rows[i]
def U(c, n, t, gs, **kw):
    u = {'c': c, 'n': n, 't': t, 'g': unary_union(gs), 'x': set()}; u.update({k: v for k, v in kw.items() if v}); units.append(u); return u
for P in PARKS:
    pn, pt, zn = P['n'], P['t'], P['zones']
    prow = [(r[0], r[1], unary_union([take(i)['g'] for i in r[2]]), r[3] if len(r) > 3 else None) for r in P['rows']]
    code = 'PG%d' % min(i for r in P['rows'] for i in r[2])
    U(code, pn, pt, [r[2] for r in prow])
    lands_ = sorted({r[1] for r in prow}); multi = len(lands_) > 1; by_land = P.get('by_land')
    lcode = {}
    for d in lands_:
        if not multi: break
        lcode[d] = code + 'L' + d
        U(lcode[d], (P.get('land_names') or {}).get(d) or pn + ' (' + BLN[d] + ')', pt, [r[2] for r in prow if r[1] == d], p=code, z=BLN[d], zk='l')
    for z, zl in zn.items():
        zr = [r for r in prow if r[0] == z]; zlands = sorted({r[1] for r in zr})
        if by_land and multi:  # the zone belongs to its Land part
            for d in zlands:
                U(code + z + d, lcode[d] and units[[u['c'] for u in units].index(lcode[d])]['n'] + ' – ' + zl, pt, [r[2] for r in zr if r[1] == d], p=lcode[d], z=zl)
            continue
        one = len(zr) == 1
        U(code + z, pn + ' – ' + zl, pt, [r[2] for r in zr], p=code, z=zl,
          p2=lcode.get(zr[0][1]) if one and multi else None, z2=zl if one and multi else None)
        if one: continue
        if zr[0][3]:  # named pieces
            sing = zl[:-1] if zl.endswith('gebiete') else zl
            for k, r in enumerate(zr):
                U(code + z + str(k + 1), pn + ' – ' + sing + ' ' + r[3], pt, [r[2]], p=code + z, z=r[3], p2=lcode.get(r[1]), z2=sing + ' ' + r[3])
        elif len(zlands) > 1:
            for d in zlands:
                U(code + z + d, pn + ' – ' + zl + ' (' + BLN[d] + ')', pt, [r[2] for r in zr if r[1] == d], p=code + z, z=BLN[d], p2=lcode[d], z2=zl)

# "Döbling, Teil A, Wienerwald": Vienna's Landschaftsschutzgebiete are one per Bezirk in lettered parts
# -> the area as one unit, the parts under it
teil = collections.defaultdict(list)
for i, r in rows.items():
    m = re.match(r'^(.+?), Teil ([A-Z])(?:, (.+))?$', r['n'])
    if m and i not in used: teil[(r['t'], m.group(1))].append((m.group(2), m.group(3), r))
for (t, name), ps in sorted(teil.items()):
    if len(ps) < 2: continue
    ps.sort(key=lambda x: x[0]); code = 'PG%d' % min(x[2]['id'] for x in ps)
    name = LABEL[t] + ' ' + name
    U(code, name, t, [x[2]['g'] for x in ps])
    for L, desc, r in ps:
        used.add(r['id'])
        U('PA%d' % r['id'], name + ' – Teil ' + L + (' · ' + desc if desc else ''), t, [r['g']], p=code, z='Teil ' + L + (' · ' + desc if desc else ''))
left = [r for i, r in rows.items() if i not in used]
stray = [r['raw'] for r in left if r['t'] in ('np', 'wild') or (r['t'] == 'bsp' and 'Walsertal' not in r['raw'])]
if stray: sys.exit('national park rows not in PARKS: %s' % stray)

# 4. same designation + same name + close together = one area
grp = collections.defaultdict(list)
for r in left: grp[(r['t'], r['n'].lower())].append(r)
merged = []
for (t, _), rs in grp.items():
    rs.sort(key=lambda r: r['id'])
    while rs:
        a = rs.pop(0); g = a['g']; rest = []
        for b in rs:
            if g.distance(b['g']) < 0.03: g = unary_union([g, b['g']])
            else: rest.append(b)
        rs = rest
        merged.append({'c': 'PA%d' % a['id'], 'n': a['n'], 't': t, 'g': g, 'x': set()})
print(len(left), 'rows ->', len(merged), 'areas after same-name merge;', len(units), 'park units')
units += merged

# 5. twins (IoU >= .9): the higher designation stays. A park's zones and its union are never dropped.
def iou(a, b):
    i = a.intersection(b).area
    return i / (a.area + b.area - i) if i else 0
gs = [u['g'] for u in units]; tree = STRtree(gs)
drop = set()
order = sorted(range(len(units)), key=lambda i: (0 if units[i]['c'].startswith('PG') else 1, PRIO[units[i]['t']], -units[i]['g'].area))
for i in order:
    if i in drop: continue
    u = units[i]
    for j in tree.query(u['g']):
        j = int(j)
        if j == i or j in drop or units[j]['c'].startswith('PG') or 'p' in units[j]: continue
        v = units[j]
        if iou(u['g'], v['g']) >= 0.9:
            drop.add(j)
            if v['t'] != u['t']: u['x'].add(v['t'])
            u['x'] |= v['x']
            print('  twin: %s [%s] <- %s [%s]' % (u['n'], u['t'], v['n'], v['t']))
units = [u for i, u in enumerate(units) if i not in drop]

# a row that lies outside the Länder outlines is a misplaced duplicate (Ramsar "Güssing Fishponds")
out_of = [u['n'] for u in units if not lands(u['g'])]
units = [u for u in units if lands(u['g'])]
print('outside Austria, dropped:', out_of)

# 7a. size floor
small = [u for u in units if km2(u['g']) * 100 < MIN_HA]
units = [u for u in units if km2(u['g']) * 100 >= MIN_HA]
print(len(small), 'areas under', MIN_HA, 'ha left out;', len(units), 'units')

# 6. in = the smallest park holding >= 85 %
parks = [u for u in units if u['t'] in ('np', 'bsp', 'nup', 'wild') and 'p' not in u]
ptree = STRtree([u['g'] for u in parks])
for u in units:
    if 'p' in u: continue
    best = None
    for j in ptree.query(u['g']):
        q = parks[int(j)]
        if q is u or q['g'].area <= u['g'].area * 1.2: continue
        if u['g'].intersection(q['g']).area >= 0.85 * u['g'].area and (best is None or q['g'].area < best['g'].area): best = q
    if best is not None: u['in'] = best['c']

# 1b. Natura 2000 twins
n2 = json.load(gzip.open('data/natura2000_at.geojson.gz'))
n2g = [(f['properties']['SITECODE'], shape(f['geometry']).buffer(0)) for f in n2['features']]
ntree = STRtree([g for _, g in n2g])
for u in units:
    for j in ntree.query(u['g']):
        if iou(u['g'], n2g[int(j)][1]) >= 0.9: u['x2'] = n2g[int(j)][0]; break

# 7b. MASK, not outline. The WDPA terms forbid passing the data on (downloads, web services, web
# maps), so no WDPA vertex leaves this script: an area is written as the H3 cells (res MASK_RES,
# ~1.5 ha, edge ~66 m) whose centre lies inside it, dissolved into rings that run along cell edges.
# An area too small or too thin to hold a centre gets the cell under its representative point.
# Every consumer (veil, card, unit stats) tests res-12 cell centres against these rings, so they
# all count the same cells. Never raise MASK_RES towards 12: that would redraw the outline.
MASK_RES = 10
import h3
def mask_cells(g):
    cells = set()
    for p in ([g] if g.geom_type == 'Polygon' else [q for q in g.geoms if q.geom_type == 'Polygon']):
        if p.is_empty: continue
        ext = [(y, x) for x, y in p.exterior.coords]
        holes = [[(y, x) for x, y in i.coords] for i in p.interiors]
        cells.update(h3.polygon_to_cells(h3.LatLngPoly(ext, *holes), MASK_RES))
    if not cells:
        q = g.representative_point(); cells.add(h3.latlng_to_cell(q.y, q.x, MASK_RES))
    return cells
def rings(cells):
    out = []
    for poly in h3.cells_to_h3shape(cells, tight=False).polys if len(cells) else []:
        for r in [poly.outer] + list(poly.holes):
            c = [[round(lng, 5), round(lat, 5)] for lat, lng in r]
            if c and c[0] != c[-1]: c.append(c[0])
            if len(c) >= 4: out.append(c)
    return out
out = []; codes = set()
ORD = {t: i for i, t in enumerate(KINDS)}
for u in sorted(units, key=lambda u: (ORD[u['t']], u['c'])):
    assert u['c'] not in codes, u['c']; codes.add(u['c'])
    a = km2(u['g']); rr = rings(mask_cells(u['g']))
    xs = [q[0] for r in rr for q in r]; ys = [q[1] for r in rr for q in r]
    e = {'c': u['c'], 'n': u['n'], 't': u['t'], 'ha': round(a * 100, 1) if a < 0.1 else round(a * 100), 'bl': lands(u['g']),
         'bbox': [min(xs), min(ys), max(xs), max(ys)], 'r': rr}
    for k in ('p', 'z', 'p2', 'z2', 'zk', 'in', 'x2'):
        if u.get(k): e[k] = u[k]
    if u['x']: e['x'] = ' · '.join(LABEL[t] for t in sorted(u['x'], key=ORD.get))
    out.append(e)
adm['pa'] = out
adm['pa_version'] = version
s = json.dumps(adm, separators=(',', ':'), ensure_ascii=False)
gzip.open('data/ne_glyph_admin.json.gz', 'wb', 9).write(s.encode())
print(len(out), 'pa units', sum(len(r) for x in out for r in x['r']), 'verts', collections.Counter(x['t'] for x in out),
      sum('in' in x for x in out), 'in a park', sum('x2' in x for x in out), 'Natura twins', os.path.getsize('data/ne_glyph_admin.json.gz') >> 10, 'KB gz')
