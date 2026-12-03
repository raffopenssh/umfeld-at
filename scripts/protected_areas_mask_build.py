#!/usr/bin/env python3
"""data/protected_areas_h3mask.geojson — the 43 protected areas behind /api/v1/search/protected_area
and /api/v1/context, WITHOUT any WDPA geometry.

    python3 scripts/protected_areas_mask_build.py <WDPA polygons>.geojson

The WDPA terms forbid passing the data on (downloads, web services, web maps). So each area is
written as the edge of its H3 res-10 cell mask (cells whose centre lies inside, ~1.5 ha each) and
only the attributes the endpoints answer with. The input (a WDPA extract with lower-case property
names) is never committed. Same rule as scripts/ne_glyph_pa_build.py (MASK_RES) — never raise it
towards 12: that would redraw the outline. Needs shapely 2 and h3 4.
"""
import json, sys, h3
from shapely.geometry import shape
from shapely import make_valid

MASK_RES = 10
KEEP = ('site_id', 'name', 'desig', 'desig_eng', 'desig_type', 'iucn_cat', 'rep_area', 'gis_area', 'realm')
out = []
for f in json.load(open(sys.argv[1]))['features']:
    g = make_valid(shape(f['geometry'])).buffer(0)
    cells = set()
    for p in ([g] if g.geom_type == 'Polygon' else g.geoms):
        ext = [(y, x) for x, y in p.exterior.coords]
        holes = [[(y, x) for x, y in i.coords] for i in p.interiors]
        cells.update(h3.polygon_to_cells(h3.LatLngPoly(ext, *holes), MASK_RES))
    if not cells:
        q = g.representative_point(); cells.add(h3.latlng_to_cell(q.y, q.x, MASK_RES))
    polys = []
    for poly in h3.cells_to_h3shape(cells, tight=False).polys:
        rs = []
        for r in [poly.outer] + list(poly.holes):
            c = [[round(lng, 5), round(lat, 5)] for lat, lng in r]
            if c[0] != c[-1]: c.append(c[0])
            rs.append(c)
        polys.append(rs)
    pr = {k: f['properties'].get(k) for k in KEEP}
    pr['gis_area'] = round(pr['gis_area'], 2) if pr.get('gis_area') else pr.get('gis_area')
    out.append({'type': 'Feature', 'properties': pr, 'geometry': {'type': 'MultiPolygon', 'coordinates': polys}})
json.dump({'type': 'FeatureCollection', 'name': 'protected_areas_h3mask',
           'note': 'H3 res-%d cell masks, not WDPA boundaries. Source: UNEP-WCMC and IUCN, Protected Planet: The World Database on Protected Areas (WDPA), www.protectedplanet.net; non-commercial use (WDPA terms).' % MASK_RES,
           'features': out}, open('data/protected_areas_h3mask.geojson', 'w'), separators=(',', ':'), ensure_ascii=False)
print(len(out), 'areas', sum(len(r) for f in out for p in f['geometry']['coordinates'] for r in p), 'verts')
