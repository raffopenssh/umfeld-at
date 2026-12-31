// ne_mvt_marks.go — the map's two annotation sheets as layers for a GIS: the spike map of a
// selection × filter result (the page's ;spots, ne_glyph_hot.go) and the place names (;names).
//
//	GET /api/v1/ne/mvt/spots.geojson?u=<selection>&f=<expr>   every level of the fold as points (one fetch, ≤ ~20 k)
//	GET /api/v1/ne/mvt/spots/{z}/{x}/{y}.pbf?u=&f=            the level of that zoom, layer "spots" (z 5–14)
//	GET /api/v1/ne/mvt/places.geojson?bbox=w,s,e,n[&r=0..8]   the names a map of that box prints, as points
//	GET /api/v1/ne/mvt/places/{z}/{x}/{y}.pbf                 the names of that zoom, layer "places" (z 6–14)
//
// and, in a PMTiles archive (ne_mvt_jobs.go), the layers "places" and — for a selection × filter —
// "spots" beside the cells of every tile (neMarksTileExtra).
//
// spots — neHotFold's levels, unrounded: a mark is a group of stands (res 5…9) or one stand
// (matching cells that touch), at the centroid of its cells. Fields: cells, area_ha, h_max (m, when the
// filter has a height term), res, stand, rank (1 = the fullest of its level), rel (0…1, the page's spike
// height: (cells / fullest)^0.7), name (nearest settlement of the mark's own Gemeinde, else the Gemeinde). The GeoJSON holds every
// level; from_scale / to_scale say between which map scales the page shows that level, so ONE rule
// (`@map_scale <= from_scale AND @map_scale > to_scale`) reproduces the hand-over. Like the page's
// route these read the count's kept cell list; the GeoJSON makes the plain count when nothing is held
// (never the long pass, never a giant).
//
// places — toponyms ranked and thinned like /toponyms/view (kind "toponym", class settlement · summit ·
// area · water · glacier · field, rank 0…8, elev) plus the Gemeinde and KG names of the map's frame
// (kind "gemeinde" / "kg", code). Points only; a GIS labels them.
//
// Gate, accounting and caches: as every companion layer (ne_mvt_layers.go).
package main

import (
	"bytes"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/uber/h3-go/v4"
)

const (
	neSpotsMinZ     = 5
	nePlacesMinZ    = 6
	neMarksMaxZ     = 14
	nePlacesTileMax = 40  // names per tile below the deepest zoom
	neSpotNameTop   = 400 // marks per level that get a name
	neSpotSetMax    = 8   // folded results kept
)

type nePlace struct {
	lon, lat                float64
	name, kind, class, code string
	rank, elev              int
}

var nePlaceClass = map[string]string{"s": "settlement", "p": "summit", "a": "area", "w": "water", "g": "glacier", "r": "field"}

// nePlacesAdm — the Gemeinde and KG names of the map's frame: each at the mean of the res-7 cells it
// leads (as the page's names sheet places them), keyed by code so two places of one name stay two.
var nePlacesAdm struct {
	sync.Mutex
	g       *neGlyph
	gem, kg []nePlace
}

func nePlacesAdmin() (gem, kg []nePlace) {
	g := neGlyphCurrent()
	if g == nil {
		return nil, nil
	}
	nePlacesAdm.Lock()
	defer nePlacesAdm.Unlock()
	if nePlacesAdm.g == g {
		return nePlacesAdm.gem, nePlacesAdm.kg
	}
	fr := &neGlyphFrame
	rowOf := map[string]*kgNameRow{}
	names := kgNameSnapshot()
	for i := range names {
		rowOf[names[i].code] = &names[i]
	}
	type acc struct {
		lon, lat float64
		n        int
		name     string
	}
	G, K := map[string]*acc{}, map[string]*acc{}
	add := func(m map[string]*acc, code, name string, lon, lat float64) {
		if code == "" || name == "" {
			return
		}
		a := m[code]
		if a == nil {
			a = &acc{name: name}
			m[code] = a
		}
		a.lon, a.lat, a.n = a.lon+lon, a.lat+lat, a.n+1
	}
	for i := range g.Rows {
		r := &g.Rows[i]
		if r.KG < 0 || int(r.KG) >= len(g.KGCodes) || i >= len(fr.cells) {
			continue
		}
		row := rowOf[g.KGCodes[r.KG]]
		if row == nil {
			continue
		}
		c := fr.cells[i]
		add(K, row.code, row.kgName, c.lon, c.lat)
		add(G, row.gemeindeCode, row.gemeindeName, c.lon, c.lat)
	}
	out := func(m map[string]*acc, kind string, rank int) []nePlace {
		ps := make([]nePlace, 0, len(m))
		for code, a := range m {
			ps = append(ps, nePlace{lon: a.lon / float64(a.n), lat: a.lat / float64(a.n), name: a.name, kind: kind, code: code, rank: rank})
		}
		sort.Slice(ps, func(i, j int) bool { return ps[i].code < ps[j].code })
		return ps
	}
	nePlacesAdm.g, nePlacesAdm.gem, nePlacesAdm.kg = g, out(G, "gemeinde", 3), out(K, "kg", 6)
	return nePlacesAdm.gem, nePlacesAdm.kg
}

// nePlacesDepth — the deepest toponym rank a tile zoom prints (toponymViewDepth of a screen of such tiles);
// the deepest zoom holds every name, a GIS overzooms it.
func nePlacesDepth(z int) int {
	switch {
	case z <= 8:
		return 0
	case z >= neMarksMaxZ:
		return 8
	}
	return [...]int{1, 2, 2, 3, 4}[z-9] // a tile is drawn over ~500 px: one step shallower than the page at the same zoom
}

// nePlacesIn — the names of a box: toponyms to depth (ranked, grid-thinned, ≤ max), Gemeinden from
// depth 1, KGs from depth 4; a KG or Gemeinde called like a toponym of the box gives way to it.
func nePlacesIn(b [4]float64, depth, max int) []nePlace {
	var out []nePlace
	seen := map[string]bool{}
	if idx, db, _, ready := toponymsSnapshot(); ready {
		hits := idx.viewPick(b, depth, max)
		ids := make([]uint32, len(hits))
		for i, h := range hits {
			ids[i] = h.e.rowid
		}
		names, _ := toponymViewNames(db, ids)
		for _, h := range hits {
			n := names[h.e.rowid]
			if n == "" {
				continue
			}
			seen[strings.ToLower(n)] = true
			out = append(out, nePlace{lon: float64(h.e.lon), lat: float64(h.e.lat), name: n, kind: "toponym", class: nePlaceClass[h.cls], rank: h.rank, elev: int(h.e.elev)})
		}
	}
	gem, kg := nePlacesAdmin()
	in := func(ps []nePlace) {
		for _, p := range ps {
			if p.lon < b[0] || p.lon >= b[2] || p.lat < b[1] || p.lat >= b[3] || seen[strings.ToLower(p.name)] {
				continue
			}
			out = append(out, p)
		}
	}
	if depth >= 1 {
		in(gem)
	}
	if depth >= 4 {
		for _, p := range out {
			seen[strings.ToLower(p.name)] = true // a KG called like its Gemeinde: the Gemeinde says it
		}
		in(kg)
	}
	return out
}

func nePlacesLayer(z, x, y int) *mvtLayer {
	w, s, e, n := mvtTileBox(z, x, y)
	max := nePlacesTileMax
	if z >= neMarksMaxZ {
		max = 400
	}
	l := newMVTLayer("places")
	for i, p := range nePlacesIn([4]float64{w, s, e, n}, nePlacesDepth(z), max) {
		px, py := mvtProject(z, x, y, p.lon, p.lat)
		f := l.feature(uint64(i + 1))
		f.geom = append(f.geom, 1<<3|1, zz32(int32(math.Round(px))), zz32(int32(math.Round(py))))
		f.str("name", p.name)
		f.str("kind", p.kind)
		if p.class != "" {
			f.str("class", p.class)
		}
		f.i64("rank", int64(p.rank))
		if p.elev > 0 {
			f.i64("elev", int64(p.elev))
		}
		if p.code != "" {
			f.str("code", p.code)
		}
		f.donePoint()
	}
	return l
}

// nePlacesTile — gzip'd, cached; empty = no name in the tile.
func nePlacesTile(z, x, y int) []byte {
	key := fmt.Sprintf("places/%d/%d/%d", z, x, y)
	if b, ok := neLayerLRU.get(key); ok {
		return b
	}
	var gz []byte
	if l := nePlacesLayer(z, x, y); l.n > 0 {
		gz = pmtGzip(mvtEncode(l))
	}
	if gz == nil {
		gz = []byte{}
	}
	neLayerLRU.put(key, gz)
	return gz
}

func jsonStr(s string) string { return strconv.Quote(strings.ToValidUTF8(s, "")) }

// handleNELayerPlacesGeoJSON — GET /api/v1/ne/mvt/places.geojson?bbox=w,s,e,n[&r=0..8]
func handleNELayerPlacesGeoJSON(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	box, msg := neMVTParseBox(q.Get("bbox"))
	if msg != "" {
		apiError(w, msg, 400)
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if _, ok := neMVTGate(w, r, 1, box[0], box[1], box[2], box[3]); !ok {
		return
	}
	depth := toponymViewDepth(box[2] - box[0])
	if v, err := strconv.Atoi(q.Get("r")); err == nil && v >= 0 && v <= 8 {
		depth = v
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, `{"type":"FeatureCollection","name":"places","depth":%d,"attribution":%s,"features":[`, depth, jsonStr(BEVNotice()+" (DLM Geographische Namen)"))
	for i, p := range nePlacesIn(box, depth, 400) {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"type":"Feature","geometry":{"type":"Point","coordinates":[%.6f,%.6f]},"properties":{"name":%s,"kind":%q,"class":%q,"rank":%d,"elev":`, p.lon, p.lat, jsonStr(p.name), p.kind, p.class, p.rank)
		if p.elev > 0 {
			b.WriteString(strconv.Itoa(p.elev))
		} else {
			b.WriteString("null")
		}
		fmt.Fprintf(&b, `,"code":%q}}`, p.code)
	}
	b.WriteString("]}\n")
	neLayerServed[4].Add(1)
	w.Header().Set("Content-Type", "application/geo+json")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Write(b.Bytes())
	exportAccountFor(r, b.Len())
}

// ── spots ──

type neSpot struct {
	lon, lat float64
	n        int
	h        float64
	rel      float64
	rank     int
	name     string
}

type neSpotLevel struct {
	res      int
	stand    bool
	from, to int // map scale denominators the level is shown between (to < scale ≤ from)
	pts      []neSpot
}

type neSpotSet struct {
	sig, canon, words, unit string
	exact, hasH             bool
	scale, cells            int
	box                     [4]float64
	levels                  []neSpotLevel
	at                      time.Time
}

var neSpotSets struct {
	sync.Mutex
	m map[string]*neSpotSet
}

// neSpotUpper — the scale (denominator) from which a level of that resolution is fine enough: a hexagon
// of it is the page's HOT_PX wide on a 96 dpi map (hotPlan's rule, said in map scale).
var neSpotUpper = map[int]int{6: 3100000, 7: 1180000, 8: 445000, 9: 168000, 10: 64000}

// neSpotTopo — the settlements on a 0.05° grid, for naming a mark (one index per toponym load).
var neSpotTopo struct {
	sync.Mutex
	idx  *toponymIndex
	grid map[[2]int32][]int32
}

// own (optional) says whether a settlement at lon, lat is of the mark's own Gemeinde: a town of the next
// Gemeinde is never the mark's name (the page's hotName / hotGm rule).
func neSpotNear(idx *toponymIndex, lon, lat float64, maxRank int, reach float64, own func(lon, lat float64) bool) (rowid uint32, ok bool) {
	neSpotTopo.Lock()
	if neSpotTopo.idx != idx {
		g := map[[2]int32][]int32{}
		for i := range idx.entries {
			e := &idx.entries[i]
			if _, cls := toponymViewRank(e.fcode); cls != "s" || e.abandoned {
				continue
			}
			k := [2]int32{int32(math.Floor(float64(e.lon) / 0.05)), int32(math.Floor(float64(e.lat) / 0.05))}
			g[k] = append(g[k], int32(i))
		}
		neSpotTopo.idx, neSpotTopo.grid = idx, g
	}
	g := neSpotTopo.grid
	neSpotTopo.Unlock()
	cx, cy := int32(math.Floor(lon/0.05)), int32(math.Floor(lat/0.05))
	best := reach * reach
	kx := math.Cos(lat * math.Pi / 180)
	for dx := int32(-2); dx <= 2; dx++ {
		for dy := int32(-2); dy <= 2; dy++ {
			for _, i := range g[[2]int32{cx + dx, cy + dy}] {
				e := &idx.entries[i]
				if rk, _ := toponymViewRank(e.fcode); rk > maxRank {
					continue
				}
				ax, ay := (float64(e.lon)-lon)*kx, float64(e.lat)-lat
				if d := ax*ax + ay*ay; d < best {
					if own != nil && !own(float64(e.lon), float64(e.lat)) {
						continue
					}
					best, rowid, ok = d, e.rowid, true
				}
			}
		}
	}
	return
}

// neSpotGemAt — the Gemeinde the map's frame names at a position ("" = unknown).
func neSpotGemAt() func(lon, lat float64) string {
	fr, g := &neGlyphFrame, neGlyphCurrent()
	gemOf := map[string]string{}
	for _, r := range kgNameSnapshot() {
		gemOf[r.code] = r.gemeindeName
	}
	return func(lon, lat float64) string {
		if cell, err := h3.LatLngToCell(h3.NewLatLng(lat, lon), neGlyphRes); err == nil && g != nil {
			if j, ok := fr.index[uint64(cell)]; ok && int(j) < len(g.Rows) {
				if k := g.Rows[j].KG; k >= 0 && int(k) < len(g.KGCodes) {
					return gemOf[g.KGCodes[k]]
				}
			}
		}
		return ""
	}
}

// neSpotsFor — the folded result of a selection × filter. set nil + msg "" = nothing held (pending).
// count: make the plain count when nothing is held (never for a giant).
func neSpotsFor(tok, fs string, count bool) (set *neSpotSet, msg string, code int) {
	if len(tok) > 4096 || len(fs) > 1024 {
		return nil, "too long", 400
	}
	expr := neFiltParse(fs)
	if expr == nil || expr.empty() {
		return nil, "f= a filter expression (grammar: /api/v1/ne/filter/fields)", 400
	}
	if strings.TrimSpace(tok) == "" {
		return nil, "u= a selection (kg=… · adm=… · the unit of a share link)", 400
	}
	units, umsg, ucode := neStatsUnitsG(url.Values{"share": {strings.TrimPrefix(tok, "#")}}, true)
	if umsg != "" {
		return nil, umsg, ucode
	}
	if len(units) != 1 {
		return nil, "one selection per call", 400
	}
	u := units[0]
	if err := neGlyphLoadFrame(); err != nil {
		return nil, "frame unavailable", 503
	}
	var c *neStatsCells
	exact := false
	if match, only := neChgOnly(expr); only && count {
		// a few cells in a hundred thousand: from the change table, never from the sample
		c, _, exact, _ = neChgCountFlight(u, expr, match, neAreaWait)
	} else {
		c, exact = neHotCells(u, expr)
		if !exact && count && u.win == nil { // (asks for the cell-exact pass where there is only an estimate)
			neStatsOwn(u, expr)
			c, exact = neHotCells(u, expr)
		}
	}
	if c == nil {
		return nil, "", 0
	}
	sig := fmt.Sprintf("%s|%d|%d|%d|%v", neStatsOwnKey(u, expr), len(c.body), c.n, c.scale, exact)
	neSpotSets.Lock()
	if s := neSpotSets.m[sig]; s != nil {
		s.at = time.Now()
		neSpotSets.Unlock()
		return s, "", 0
	}
	neSpotSets.Unlock()
	ids := neHotIDs(c)
	scale := c.scale
	if scale < 1 {
		scale = 1
	}
	set = &neSpotSet{sig: sig, canon: expr.Canonical(), words: expr.Words(), unit: u.name, exact: exact, scale: scale, cells: len(ids) * scale, box: u.bbox, at: time.Now()}
	fr := &neGlyphFrame
	g := neGlyphCurrent()
	gemAt := neSpotGemAt()
	idx, db, _, topo := toponymsSnapshot()
	lvs := neHotFold(ids, c.ht, scale, neHotMax)
	for li, lv := range lvs {
		sl := neSpotLevel{res: lv.Res, stand: lv.Stand, from: 1000000000, pts: make([]neSpot, len(lv.N))}
		if li > 0 {
			sl.from = neSpotUpper[lv.Res]
		}
		if li+1 < len(lvs) {
			sl.to = neSpotUpper[lvs[li+1].Res]
		}
		nmax := 1
		for _, n := range lv.N {
			nmax = max(nmax, n)
		}
		order := make([]int, len(lv.N))
		for i := range lv.N {
			order[i] = i
			p := &sl.pts[i]
			p.lon = ((lv.xf[i]-neGlyphPad)/fr.scale + fr.minx) / fr.kx
			p.lat = -((lv.yf[i]-neGlyphPad)/fr.scale + fr.miny)
			p.n = lv.N[i]
			p.rel = math.Round(math.Pow(float64(p.n)/float64(nmax), 0.7)*1000) / 1000
			if len(lv.H) == len(lv.N) {
				p.h = lv.H[i]
				set.hasH = set.hasH || p.h > 0
			}
		}
		sort.SliceStable(order, func(a, b int) bool { return lv.N[order[a]] > lv.N[order[b]] })
		var want []uint32
		rowOf := map[int]uint32{}
		for rk, i := range order {
			p := &sl.pts[i]
			p.rank = rk + 1
			if rk >= neSpotNameTop {
				continue
			}
			if topo {
				// a group of stands far out is named by the village (≤ ~9 km), a stand by whatever settlement is near (a farm too, ≤ ~4 km)
				mr, reach := 7, 0.035
				if lv.Res <= 8 {
					mr, reach = 4, 0.08
				}
				gm := gemAt(p.lon, p.lat)
				var own func(lon, lat float64) bool
				if gm != "" {
					own = func(lon, lat float64) bool { o := gemAt(lon, lat); return o == "" || o == gm }
				}
				if id, ok := neSpotNear(idx, p.lon, p.lat, mr, reach, own); ok {
					rowOf[i] = id
					want = append(want, id)
					continue
				}
			}
			// no settlement near: the Gemeinde of the frame cell
			p.name = gemAt(p.lon, p.lat)
		}
		if len(want) > 0 {
			names, _ := toponymViewNames(db, want)
			for i, id := range rowOf {
				sl.pts[i].name = names[id]
			}
		}
		set.levels = append(set.levels, sl)
	}
	if !topo || g == nil {
		return set, "", 0 // the names are still loading (just after a start): serve it, do not keep it
	}
	neSpotSets.Lock()
	if neSpotSets.m == nil {
		neSpotSets.m = map[string]*neSpotSet{}
	}
	for len(neSpotSets.m) >= neSpotSetMax {
		old := ""
		for k, s := range neSpotSets.m {
			if old == "" || s.at.Before(neSpotSets.m[old].at) {
				old = k
			}
		}
		delete(neSpotSets.m, old)
	}
	neSpotSets.m[sig] = set
	neSpotSets.Unlock()
	return set, "", 0
}

// NEMarksStats — the inflight line `ne_mvt.layers.marks`.
func NEMarksStats() map[string]interface{} {
	neSpotSets.Lock()
	n, pts := len(neSpotSets.m), 0
	for _, s := range neSpotSets.m {
		for _, l := range s.levels {
			pts += len(l.pts)
		}
	}
	neSpotSets.Unlock()
	nePlacesAdm.Lock()
	adm := len(nePlacesAdm.gem) + len(nePlacesAdm.kg)
	nePlacesAdm.Unlock()
	return map[string]interface{}{"spot_sets": n, "spot_sets_max": neSpotSetMax, "spot_points": pts, "admin_names": adm,
		"spots_geojson": neLayerServed[5].Load(), "spots_tiles": neLayerServed[6].Load(), "places_geojson": neLayerServed[4].Load(), "places_tiles": neLayerServed[7].Load()}
}

// level — the level a tile zoom shows (256 px tiles, 96 dpi, Austria's latitude).
func (s *neSpotSet) level(z int) *neSpotLevel {
	sc := int(377.6e6 / math.Exp2(float64(z)))
	for i := range s.levels {
		if l := &s.levels[i]; sc <= l.from && sc > l.to {
			return l
		}
	}
	if len(s.levels) == 0 {
		return nil
	}
	return &s.levels[len(s.levels)-1]
}

func neSpotAreaHa(p *neSpot) float64 {
	c, err := h3.LatLngToCell(h3.NewLatLng(p.lat, p.lon), 12)
	if err != nil {
		return 0
	}
	a, err := h3.CellAreaM2(c)
	if err != nil {
		return 0
	}
	return math.Round(a*float64(p.n)/100) / 100
}

func (s *neSpotSet) layer(z, x, y int) *mvtLayer {
	l := newMVTLayer("spots")
	lv := s.level(z)
	if lv == nil {
		return l
	}
	w, so, e, n := mvtTileBox(z, x, y)
	for i := range lv.pts {
		p := &lv.pts[i]
		if p.lon < w || p.lon >= e || p.lat <= so || p.lat > n {
			continue
		}
		px, py := mvtProject(z, x, y, p.lon, p.lat)
		f := l.feature(uint64(i + 1))
		f.geom = append(f.geom, 1<<3|1, zz32(int32(math.Round(px))), zz32(int32(math.Round(py))))
		f.i64("cells", int64(p.n))
		f.num("area_ha", neSpotAreaHa(p))
		if p.h > 0 {
			f.num("h_max", p.h)
		}
		f.i64("res", int64(lv.res))
		f.flag("stand", lv.stand)
		f.i64("rank", int64(p.rank))
		f.num("rel", p.rel)
		if p.name != "" {
			f.str("name", p.name)
		}
		f.flag("exact", s.exact)
		f.donePoint()
	}
	return l
}

// neSpotsTile — gzip'd; held=false: no count is held for this selection × filter (not cacheable).
func neSpotsTile(z, x, y int, tok, fs string) (gz []byte, held bool, msg string, code int) {
	set, msg, code := neSpotsFor(tok, fs, false)
	if msg != "" {
		return nil, false, msg, code
	}
	if set == nil {
		return nil, false, "", 0
	}
	key := fmt.Sprintf("spots/%s/%d/%d/%d", set.sig, z, x, y)
	if b, ok := neLayerLRU.get(key); ok {
		return b, true, "", 0
	}
	gz = []byte{}
	if l := set.layer(z, x, y); l.n > 0 {
		gz = pmtGzip(mvtEncode(l))
	}
	neLayerLRU.put(key, gz)
	return gz, true, "", 0
}

// neSpotsCounting — is the cell-exact pass of this selection × filter queued or running?
func neSpotsCounting(tok, fs string) bool {
	us, msg, _ := neStatsUnitsG(url.Values{"share": {strings.TrimPrefix(tok, "#")}}, true)
	if msg != "" || len(us) != 1 {
		return false
	}
	key := neStatsOwnKey(us[0], neFiltParse(fs))
	neStatsExactMu.Lock()
	defer neStatsExactMu.Unlock()
	return neStatsExactWait[key] != nil
}

// handleNELayerSpotsGeoJSON — GET /api/v1/ne/mvt/spots.geojson?u=<selection>&f=<expr> | ?share=<hash>
func handleNELayerSpotsGeoJSON(w http.ResponseWriter, r *http.Request) {
	q := neQuery(r)
	tok, fs := q.Get("u"), q.Get("f")
	if sh := q.Get("share"); sh != "" && tok == "" {
		qq := url.Values{"share": {sh}}
		if us, umsg, _ := neStatsUnits(qq); umsg == "" && len(us) == 1 {
			tok = neStatsUnitToken(us[0])
		}
		if fs == "" {
			_, _, fs = neStatsParseShare(sh)
		}
	}
	w.Header().Set("Access-Control-Allow-Origin", "*")
	// counted before anything is read or counted, for the selection's box (the whole frame while it is unknown)
	gbox := neMVTAustria
	if us, umsg, _ := neStatsUnitsG(url.Values{"share": {strings.TrimPrefix(tok, "#")}}, true); umsg == "" && len(us) == 1 && tok != "" {
		gbox = us[0].bbox
	}
	if _, ok := neMVTGate(w, r, 1, gbox[0], gbox[1], gbox[2], gbox[3]); !ok {
		return
	}
	set, msg, code := neSpotsFor(tok, fs, true)
	pending := false
	if set != nil && !set.exact {
		if pending = neSpotsCounting(tok, fs); !pending { // the pass may have landed between the two looks
			set, msg, code = neSpotsFor(tok, fs, true)
		}
	}
	if msg != "" {
		apiError(w, msg, code)
		return
	}
	var b bytes.Buffer
	if set == nil {
		// nothing held and nothing this route may count: an empty, valid layer that says so
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/geo+json")
		w.Write([]byte(`{"type":"FeatureCollection","name":"spots","pending":true,"hint":"no finished count is held yet for this selection × filter — ask again shortly; if it stays pending, open it on the map (or ask /api/v1/ne/stats/unit) and reload the layer","features":[]}` + "\n"))
		return
	}
	// a finished count, or pending. An estimate that found nothing is no zero: cells_n null.
	cellsN, note := strconv.Itoa(set.cells), ""
	if !set.exact {
		note = fmt.Sprintf("estimated from the national 1-in-%d sample", neSampK)
		if set.cells == 0 {
			cellsN = "null"
			note += ", which holds no match here: too rare for the sample, or none"
		}
		if pending {
			note += "; the cells are being counted — ask again in a minute"
		} else {
			note += "; no cell-exact count for a selection of this size — ask for smaller areas"
		}
		note = `"note":` + jsonStr(note) + `,`
	}
	fmt.Fprintf(&b, `{"type":"FeatureCollection","name":"spots","pending":%v,"exact":%v,%s"scale":%d,"cells_n":%s,"filter":%s,"words":%s,"selection":%s,"attribution":%s,"features":[`,
		pending, set.exact, note, set.scale, cellsN, jsonStr(set.canon), jsonStr(set.words), jsonStr(set.unit), jsonStr(BEVNotice()+" · "+peers().ObsName))
	first := true
	for li := range set.levels {
		lv := &set.levels[li]
		for i := range lv.pts {
			p := &lv.pts[i]
			if !first {
				b.WriteByte(',')
			}
			first = false
			fmt.Fprintf(&b, `{"type":"Feature","geometry":{"type":"Point","coordinates":[%.6f,%.6f]},"properties":{"cells":%d,"area_ha":%g,"h_max":`, p.lon, p.lat, p.n, neSpotAreaHa(p))
			if p.h > 0 {
				fmt.Fprintf(&b, "%g", p.h)
			} else {
				b.WriteString("null")
			}
			fmt.Fprintf(&b, `,"res":%d,"stand":%v,"rank":%d,"rel":%g,"name":`, lv.res, lv.stand, p.rank, p.rel)
			if p.name != "" {
				b.WriteString(jsonStr(p.name))
			} else {
				b.WriteString("null")
			}
			fmt.Fprintf(&b, `,"from_scale":%d,"to_scale":%d,"exact":%v}}`, lv.from, lv.to, set.exact)
		}
	}
	b.WriteString("]}\n")
	neLayerServed[5].Add(1)
	w.Header().Set("Content-Type", "application/geo+json")
	if set.exact {
		w.Header().Set("Cache-Control", "public, max-age=600")
	} else {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.Write(b.Bytes())
	exportAccountFor(r, b.Len())
}

// neMarksTileExtra — the annotation layers of one archive tile, as raw MVT layers to append to the
// cells' tile (a tile is a sequence of layers): the names of that zoom and, with a result, its marks.
func neMarksTileExtra(z, x, y int, set *neSpotSet) []byte {
	var ls []*mvtLayer
	if z >= nePlacesMinZ {
		if l := nePlacesLayer(z, x, y); l.n > 0 {
			ls = append(ls, l)
		}
	}
	if set != nil {
		if l := set.layer(z, x, y); l.n > 0 {
			ls = append(ls, l)
		}
	}
	if len(ls) == 0 {
		return nil
	}
	return mvtEncode(ls...)
}

// neMarksVectorLayers — the archive metadata's entries for them (GDAL lists a layer by these).
func neMarksVectorLayers(minZ, maxZ int, spots bool) []map[string]interface{} {
	out := []map[string]interface{}{{"id": "places", "minzoom": max(minZ, nePlacesMinZ), "maxzoom": maxZ, "description": "place names of the zoom: toponyms (BEV), Gemeinde and KG names",
		"fields": map[string]string{"name": "String", "kind": "String", "class": "String", "rank": "Number", "elev": "Number", "code": "String"}}}
	if spots {
		out = append(out, map[string]interface{}{"id": "spots", "minzoom": minZ, "maxzoom": maxZ, "description": "where the selection × filter matches: stands, grouped by zoom",
			"fields": map[string]string{"cells": "Number", "area_ha": "Number", "h_max": "Number", "res": "Number", "stand": "Boolean", "rank": "Number", "rel": "Number", "name": "String", "exact": "Boolean"}})
	}
	return out
}
