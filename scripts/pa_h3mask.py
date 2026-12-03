"""H3 membership mask of a polygon, as rings — shared by ne_glyph_pa_build.py and
protected_areas_mask_build.py.

What is published about a protected area is WHICH H3 res-12 cells (the product's own cells,
~307 m², centre inside the area) belong to it — a membership list, not the source outline.
mask_rings(g) returns that list as rings: the edge of the cell set, straightened.

Cheap on purpose (all of Austria's ~1 200 areas in a few minutes, < 1 GB):
  band      only the cells within BAND_M of the area's edge are enumerated (the area minus its
            inward buffer), never the interior: cost follows the perimeter, not the area.
  rings     the band's cell-set outline (along hexagon edges); the rings that belong to the
            band's inner side are dropped (they lie ~BAND_M inside the area).
  straight  Douglas-Peucker in local metres with TOL_M < the cell apothem (8.1 m): the line
            never reaches a cell centre, so the SAME cells are inside — and the hexagon zigzag
            (2 vertices per cell) is gone: ~2-3x fewer vertices on disk and on the wire.
  verify    every band cell centre must be inside the rings and every outside neighbour's centre
            outside (exact, vectorised); a ring set that fails is redone with half the tolerance.
"""
import math
import h3, shapely
from shapely.geometry import Polygon, LineString, MultiPolygon
from shapely.affinity import scale as _scale

RES = 12
BAND_M = 60.0   # > 3 cell diameters
TOL_M = 6.5     # < apothem of a res-12 cell (8.1 m at 47° N), with room for the rounding
DEC = 5         # ~1 m; the verification runs on the rounded rings

def _polys(g):
    return [g] if g.geom_type == 'Polygon' else [q for q in getattr(g, 'geoms', []) if q.geom_type == 'Polygon']

def _fill(g):
    cells = set()
    for p in _polys(g):
        if p.is_empty: continue
        ext = [(y, x) for x, y in p.exterior.coords]
        holes = [[(y, x) for x, y in i.coords] for i in p.interiors]
        cells.update(h3.polygon_to_cells(h3.LatLngPoly(ext, *holes), RES))
    return cells

def mask_rings(g, tol=TOL_M):
    """g: shapely (Multi)Polygon in lon/lat. -> (rings [[lon,lat],…] closed, evenodd; n boundary cells)"""
    lat0 = g.centroid.y; kx = math.cos(math.radians(lat0)) * 111320.0; ky = 111320.0
    gm = _scale(g, kx, ky, origin=(0, 0))                       # local metres
    core = gm.buffer(-BAND_M, join_style=2)
    band = g if core.is_empty else _scale(gm.difference(core).buffer(0), 1 / kx, 1 / ky, origin=(0, 0))
    cells = _fill(band)
    if not cells:                                               # too small or thin to hold a centre
        q = g.representative_point(); cells = {h3.latlng_to_cell(q.y, q.x, RES)}
        core = Polygon()
    raw = []
    for poly in h3.cells_to_h3shape(cells, tight=False).polys:
        for r in [poly.outer] + list(poly.holes):
            raw.append([(lng * kx, lat * ky) for lat, lng in r])
    if not core.is_empty:                                       # the band's inner edge is not the area's
        edge = gm.boundary
        shapely.prepare(edge)
        raw = [r for r in raw if edge.distance(shapely.Point(r[0])) < BAND_M / 2]
    # verification sets: band cells (inside) and their neighbours that are not in the area
    ins = list(cells); out = set()
    for c in ins:
        for n in h3.grid_ring(c, 1):
            if n not in cells: out.add(n)
    out = list(out)
    ip = [h3.cell_to_latlng(c) for c in ins]; op = [h3.cell_to_latlng(c) for c in out]
    if not core.is_empty and op:                                # neighbours past the inner edge are inside the area
        m = shapely.contains_xy(gm, [p[1] * kx for p in op], [p[0] * ky for p in op])
        deep = [p for p, k in zip(op, m) if k]; op = [p for p, k in zip(op, m) if not k]
    else: deep = []
    while True:
        rings = []
        for r in raw:
            ls = LineString(r + [r[0]])
            s = list(ls.simplify(tol, preserve_topology=False).coords) if tol > 0 else list(ls.coords)
            if len(s) < 4: s = list(ls.coords)
            rings.append([(round(x / kx, DEC) * kx, round(y / ky, DEC) * ky) for x, y in s])
        P = None
        for r in rings:                                         # evenodd
            q = Polygon(r).buffer(0)
            P = q if P is None else P.symmetric_difference(q)
        ok = P is not None and not P.is_empty
        if ok:
            a = shapely.contains_xy(P, [p[1] * kx for p in ip + deep], [p[0] * ky for p in ip + deep])
            b = shapely.contains_xy(P, [p[1] * kx for p in op], [p[0] * ky for p in op]) if op else []
            ok = bool(all(a)) and not any(b)
        if ok or tol <= 0: break
        tol = tol / 2 if tol > 0.5 else 0
    assert ok, 'mask rings do not reproduce the cell set'
    return [[[round(x / kx, DEC), round(y / ky, DEC)] for x, y in r] for r in rings], len(ins)

def mask_polys(g):
    """The same membership as GeoJSON MultiPolygon coordinates (outer ring first, then holes)."""
    P = None
    for r in mask_rings(g)[0]:
        q = Polygon(r).buffer(0)
        P = q if P is None else P.symmetric_difference(q)
    rd = lambda ring: [[round(x, DEC), round(y, DEC)] for x, y in ring.coords]
    return [[rd(p.exterior)] + [rd(i) for i in p.interiors] for p in _polys(P)]
