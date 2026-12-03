#!/usr/bin/env python3
"""data/protected_areas_h3mask.geojson — the 43 protected areas behind /api/v1/search/protected_area
and /api/v1/context, WITHOUT any WDPA geometry.

    python3 scripts/protected_areas_mask_build.py <WDPA polygons>.geojson

Each area is written as its H3 res-12 MEMBERSHIP (the product's cells whose centre lies inside,
~307 m² each; the straightened edge of that cell set, scripts/pa_h3mask.py) and only the
attributes the endpoints answer with. The input (a WDPA extract with lower-case property names)
is never committed. Same rule as scripts/ne_glyph_pa_build.py. Needs shapely 2 and h3 4.
"""
import json, os, sys
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
from pa_h3mask import mask_polys, RES as MASK_RES
from shapely.geometry import shape
from shapely import make_valid

KEEP = ('site_id', 'name', 'desig', 'desig_eng', 'desig_type', 'iucn_cat', 'rep_area', 'gis_area', 'realm')
out = []
for f in json.load(open(sys.argv[1]))['features']:
    g = make_valid(shape(f['geometry'])).buffer(0)
    polys = mask_polys(g)
    pr = {k: f['properties'].get(k) for k in KEEP}
    pr['gis_area'] = round(pr['gis_area'], 2) if pr.get('gis_area') else pr.get('gis_area')
    out.append({'type': 'Feature', 'properties': pr, 'geometry': {'type': 'MultiPolygon', 'coordinates': polys}})
json.dump({'type': 'FeatureCollection', 'name': 'protected_areas_h3mask',
           'note': 'H3 res-%d cell membership (cells whose centre lies inside), not WDPA boundaries. Source: UNEP-WCMC and IUCN, Protected Planet: The World Database on Protected Areas (WDPA), www.protectedplanet.net; non-commercial use (WDPA terms).' % MASK_RES,
           'features': out}, open('data/protected_areas_h3mask.geojson', 'w'), separators=(',', ':'), ensure_ascii=False)
print(len(out), 'areas', sum(len(r) for f in out for p in f['geometry']['coordinates'] for r in p), 'verts')
