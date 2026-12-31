package main

// GET /api/v1/ne/ahead?adm=|sel=|kg=|gemeinde= [&near=0..15000][&state=][&limit=][&cursor=]
//
// Announced land use change in or near an area, and whether the declared layer shows it
// yet. PRIVATE tier, and /contrib for the named readers (neLUReader), only while
// ne_landuse.go is switched on; else the 404 of an unknown path. One row per matter (its documents share `matter`).
//
//   - Place: a site sent as exact is a point in a plot; the plot is read from the live
//     cadastre tiles (ne_landuse_place.go) and joined by its cells. Distance runs from them, not from the item's one point. The rest is listed as place_not_exact.
//   - expects: what the documents, read from the latest back, let one expect in the
//     declared layer (expect below): building_gain, building_loss or null.
//   - paper day: doc_date, else posted_from; never the day an item was first seen, never
//     a day in the future. A matter has its earliest one; without one it never arrives.
//   - state, the first that fits:
//     arrived    the expected change, CONFIRMED, first seen at least the minimum lag after
//                the paper day (neAheadLag). It lies between the digest before and that
//                sighting, so the lag is a span.
//     next_date  a hearing or a deadline is ahead
//     too_early  the expected change is there, but before the paper day or inside that lag
//     other      nothing is expected in the building figures
//     waiting    the rest
//   - one register change (touching cells first seen the same day), several matters: the one
//     with the fewest plots, then the earliest paper, keeps it. The others carry
//     same_change_as, are counted in same_change_n and not in by_state.arrived.
//   - fit: strong = every site ≤ 3 000 m²; weak = a larger or a rough one, more sites than
//     sent, or a plot of another size than announced.
//
// Nothing here is kept: the only flight holds the outline of the area, which has nothing
// of an item in it. A deleted item is gone with the next request.

import (
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/uber/h3-go/v4"
)

const (
	neAheadPath    = "/api/v1/ne/ahead"
	neAheadSmall   = 3000    // m²: a site up to this is one plot
	neAheadSizeOff = 0.25    // a plot off by more than this share of the announced size …
	neAheadSizeMin = 100     // … and more than this many m² is another size
	neAheadGain    = 9       // m² of building per cell: below it is rounding
	neAheadRough   = 200     // place_not_exact rows
	neAheadTodayN  = 200_000 // cells looked up per answer
	neAheadPlots   = 4000    // plots read per answer
	neAheadDraw    = 400     // shapes per sketch
	neAheadNote    = "Most entries are applications, not permits. No entry does not mean that nothing is planned. `arrived` = the declared layer gained (or lost) building area at this place long enough after the first document: it fits, it does not say that one caused the other."
	neAheadTall    = "ht>=20" // named word tall-trees
	neAheadOrg     = "bio"    // organic farmland
	neAheadN2K     = "n2k"    // Natura 2000
)

// neAheadLag — days between the paper and the first sighting below which a change is
// too early to be the one announced. One place for all three.
var neAheadLag = map[string]uint32{"rezoning": 365, "building": 120, "loss": 60}

// neAheadBuildings — object types that would show as building area.
var neAheadBuildings = map[string]bool{"wohngebaeude": true, "gewerbebau": true, "nebengebaeude": true, "landwirtschaftsbau": true, "handel": true,
	"oeffentlicher_bau": true, "tourismusbau": true, "tierhaltung": true, "industrieanlage": true, "heizwerk_fernwaerme": true, "sport_freizeit": true, "umspannwerk": true}

const (
	neAheadExpGain = "building_gain"
	neAheadExpLoss = "building_loss"
)

// neAheadStates — goes with every answer: the public guide has no word of this route.
var neAheadStates = map[string]string{
	"arrived":   "the expected change is confirmed in the register and was first seen at least min_lag_days after the first document",
	"next_date": "a hearing or a deadline is ahead",
	"too_early": "the expected change is there, but from before the first document or inside min_lag_days",
	"other":     "would not show as a building in the register",
	"waiting":   "the expected change is not in the register yet",
}

var neAheadBuf = map[string]float64{"klein": 250, "mittel": 1000, "gross": 5000}

type neAheadMatter struct {
	id     string
	items  []*neLUItem
	rep    *neLUItem // the latest document
	exact  []*neLUSite
	rough  int
	buf    float64
	paper  uint32 // day of the first document
	last   uint32 // of the latest
	next   uint32
	nextK  string
	dist   float64
	inside int
	cells  []uint64         // res 12, sorted, each once: share >= 128, or the fullest of a small plot
	share  map[uint64]uint8 // every cell the plots touch
	sent   bool             // some extent is still the sender's
	area   float64
	big    float64 // largest site
	shrunk bool    // a plot is far smaller now than announced
	resize bool    // a plot has another size than announced
	cut    bool    // a document has more sites than were sent
	plots  int     // distinct points named

	expects string // neAheadExpGain, neAheadExpLoss or ""
	lag     uint32 // the least days for it

	// judge
	state               string
	hit, early, changed map[string]interface{}
	got                 []uint64       // the cells of the arrival
	same                *neAheadMatter // who keeps the register change this one shares
}

func neAheadAllowed(r *http.Request) bool {
	t := r.Header.Get(tierHeader) // "contrib" gets here only past neLUReader (tierMiddleware)
	return neLUOn() && (t == "private" || t == "contrib") && r.Method == http.MethodGet
}

func neAheadDay(s string) uint32 {
	if s == "" {
		return 0
	}
	return neChgTime(s) / 86400 * 86400
}

// neAheadPaper — the day of a document; 0 = none stated.
func neAheadPaper(it *neLUItem, today uint32) uint32 {
	for _, s := range []string{it.DocDate, it.PostedFrom} {
		if d := neAheadDay(s); d > 0 && d <= today {
			return d
		}
	}
	return 0
}

// expect — the latest document that says something decides.
func (m *neAheadMatter) expect() (what string, lag uint32) {
	for i := len(m.items) - 1; i >= 0; i-- {
		it := m.items[i]
		switch it.Change {
		case "remove":
			return neAheadExpLoss, neAheadLag["loss"]
		case "new", "extend":
			if neAheadBuildings[it.ObjectType] {
				return neAheadExpGain, neAheadLag["building"]
			}
			return "", 0
		case "status":
			if it.FromClass == "" || it.ToClass == "" {
				continue // not stated: an older document may
			}
			if strings.HasPrefix(it.ToClass, "bauland") && !strings.HasPrefix(it.FromClass, "bauland") {
				return neAheadExpGain, neAheadLag["rezoning"]
			}
			return "", 0
		}
	}
	return "", 0
}

// neAheadMatters — grouped by matter; today = start of the day.
func neAheadMatters(items []*neLUItem, today uint32) []*neAheadMatter {
	by := map[string]*neAheadMatter{}
	for _, it := range items {
		m := by[it.Matter]
		if m == nil {
			m = &neAheadMatter{id: it.Matter}
			by[it.Matter] = m
		}
		m.items = append(m.items, it)
	}
	out := make([]*neAheadMatter, 0, len(by))
	for _, m := range by {
		day := func(it *neLUItem) uint32 { return neAheadPaper(it, today) } // undated = the oldest
		sort.Slice(m.items, func(a, b int) bool {
			if x, y := day(m.items[a]), day(m.items[b]); x != y {
				return x < y
			}
			if x, y := neAheadDay(m.items[a].FirstSeen), neAheadDay(m.items[b].FirstSeen); x != y { // for the order only
				return x < y
			}
			return m.items[a].ID < m.items[b].ID
		})
		m.expects, m.lag = m.expect()
		pts := map[neLUPt]bool{}
		m.rep = m.items[len(m.items)-1]
		m.last = day(m.rep)
		for _, it := range m.items {
			if d := day(it); d > 0 && (m.paper == 0 || d < m.paper) {
				m.paper = d
			}
			m.buf = max(m.buf, neAheadBuf[it.Scale])
			for _, x := range [2][2]string{{"hearing", it.HearingAt}, {"deadline", it.Deadline}} {
				if d := neAheadDay(x[1]); d >= today && (m.next == 0 || d < m.next) {
					m.next, m.nextK = d, x[0]
				}
			}
			m.cut = m.cut || it.Truncated
			for i := range it.Sites {
				pts[neLUPtOf(it.Sites[i].Lon, it.Sites[i].Lat)] = true
				if it.Sites[i].Exact {
					m.exact = append(m.exact, &it.Sites[i])
				} else {
					m.rough++
				}
			}
		}
		m.plots = len(pts)
		if m.buf == 0 {
			m.buf = neAheadBuf["klein"]
		}
		out = append(out, m)
	}
	return out
}

// neAheadReach — how far a plot may reach from its point: three times the side of a square.
func neAheadReach(area float64) float64 { return 60 + 3*math.Sqrt(max(area, 900)) }

// close — could an exact site come within lim of the outline? By the points alone.
func (m *neAheadMatter) close(o *neChgOutline, lim float64) bool {
	for _, s := range m.exact {
		if o.inside(s.Lon, s.Lat) || !math.IsInf(o.dist(s.Lon, s.Lat, lim+neAheadReach(s.Area)), 1) {
			return true
		}
	}
	return false
}

// place — the cells of the plots and their distance to the outline. ready = false: an
// extent is still being read. hit = false: beyond lim, or no plot left with an extent.
func (m *neAheadMatter) place(o *neChgOutline, lim float64, ext map[neLUPt]*neLUExt) (hit, ready bool) {
	seen := map[neLUPt]bool{} // the documents of a matter mostly name the same sites
	m.share = map[uint64]uint8{}
	set := map[uint64]bool{}
	said := map[neLUPt]float64{} // the size announced last
	for _, s := range m.exact {
		if s.Area > 0 {
			said[neLUPtOf(s.Lon, s.Lat)] = s.Area
		}
	}
	for _, s := range m.exact {
		k := neLUPtOf(s.Lon, s.Lat)
		if seen[k] {
			continue
		}
		seen[k] = true
		e, live := ext[k], true
		if (e == nil || e.area == 0 && e.retry) && len(s.Cells) > 0 {
			e = neLUExtOf(s.Cells, s.Share)
			m.sent, live = true, false
		}
		if e == nil {
			return false, false
		}
		if e.area == 0 {
			m.rough++
			continue
		}
		if was := said[k]; live && was > 0 {
			m.shrunk = m.shrunk || was > 2*e.area
			m.resize = m.resize || math.Abs(e.area-was) > max(neAheadSizeOff*was, neAheadSizeMin)
		}
		var kids []h3.Cell
		if len(e.full) > 0 { // h3 panics on an empty list
			var err error
			if kids, err = h3.UncompactCells(e.full, neCellRes); err != nil {
				m.rough++
				continue
			}
		}
		if len(kids) > 0 && m.share[uint64(kids[0])] == 255 || len(kids) == 0 && set[uint64(e.fullest())] { // two points in one plot
			continue
		}
		for _, k := range kids {
			m.share[uint64(k)] = 255
			set[uint64(k)] = true
		}
		for _, x := range e.edge {
			id := uint64(x.id)
			if m.share[id] = uint8(min(255, int(m.share[id])+int(x.share))); m.share[id] >= 128 {
				set[id] = true
			}
		}
		if len(kids) == 0 {
			set[uint64(e.fullest())] = true
		}
		a := e.area
		m.area += a
		m.big = max(m.big, a)
	}
	best := math.Inf(1)
	m.cells = make([]uint64, 0, len(set))
	for id := range set {
		m.cells = append(m.cells, id)
		lon, lat := neCellCentre(id)
		if o.inside(lon, lat) {
			m.inside++
			best = 0
		} else if best > 0 && lim > 0 {
			best = min(best, o.dist(lon, lat, min(best, lim)))
		}
	}
	sortU64(m.cells)
	if m.dist = math.Round(best); m.inside == 0 && m.dist == 0 {
		m.dist = 1
	}
	return !math.IsInf(best, 1), true
}

func (e *neLUExt) fullest() h3.Cell {
	var c h3.Cell
	best := uint8(0)
	for _, x := range e.edge {
		if x.share > best || x.share == best && x.id < c {
			c, best = x.id, x.share
		}
	}
	return c
}

func (x *neChgIdx) at(id uint64) *neChgCell {
	i := sort.Search(len(x.uniq), func(k int) bool { return x.cells[x.uniq[k]].id >= id })
	if i < len(x.uniq) && x.cells[x.uniq[i]].id == id {
		return &x.cells[x.uniq[i]]
	}
	return nil
}

func neAheadDate(t uint32) interface{} {
	if t == 0 {
		return nil
	}
	return time.Unix(int64(t), 0).UTC().Format("2006-01-02")
}

// judge — what the declared layer shows on the matter's cells, and the state.
func (m *neAheadMatter) judge(x *neChgIdx) {
	type sum struct {
		n, m2 int
		first *neChgCell
		last  uint32
	}
	add := func(s *sum, c *neChgCell, d int) {
		s.n++
		s.m2 += d
		s.last = max(s.last, c.first)
		if s.first == nil || c.first < s.first.first {
			s.first = c
		}
	}
	var hit, early sum
	n, cand := 0, 0
	m.got = nil
	for _, id := range m.cells {
		c := x.at(id)
		if c == nil {
			continue
		}
		n++
		if c.flags&neChgConf == 0 {
			cand++
			continue
		}
		d := int(c.dlu[0])
		if m.expects == neAheadExpLoss {
			d = -d
		}
		if m.expects == "" || m.paper == 0 || d < neAheadGain || c.flags&neChgUnknown != 0 {
			continue
		}
		if c.first < m.paper+m.lag*86400 {
			add(&early, c, d)
			continue
		}
		add(&hit, c, d)
		m.got = append(m.got, id)
	}
	days := func(t uint32) int64 { return int64(math.Floor((float64(t) - float64(m.paper)) / 86400)) }
	out := func(s sum) map[string]interface{} {
		if s.first == nil {
			return nil
		}
		return map[string]interface{}{"cells_n": s.n, m.expects + "_m2": s.m2, "first_seen": neChgStamp(s.first.first), "last_first_seen": neChgStamp(s.last), "seen_before": neChgStamp(s.first.prev)}
	}
	m.changed = map[string]interface{}{"cells_n": n, "candidate_n": cand}
	m.hit, m.early = out(hit), out(early)
	if m.hit != nil {
		m.hit["lag_days"] = []int64{max(0, days(hit.first.prev)), days(hit.first.first)}
	}
	if m.early != nil {
		m.early["days_after_paper"] = days(early.first.first)
	}
	switch {
	case m.hit != nil:
		m.state = "arrived"
	case m.next > 0:
		m.state = "next_date"
	case m.early != nil:
		m.state = "too_early"
	case m.expects == "":
		m.state = "other"
	default:
		m.state = "waiting"
	}
}

// before — who keeps a register change: fewest plots, then the earliest paper.
func (m *neAheadMatter) before(o *neAheadMatter) bool {
	switch {
	case m.cut != o.cut:
		return o.cut
	case m.plots != o.plots:
		return m.plots < o.plots
	case m.paper != o.paper:
		return m.paper < o.paper
	}
	return m.id < o.id
}

// neAheadSame — one register change is one arrival. A change = the cells of a run first
// seen the same day, one direction; who keeps none of his has the change of another.
func neAheadSame(x *neChgIdx, ms []*neAheadMatter) {
	type key struct {
		run  int
		day  uint32
		loss bool
	}
	want := map[uint64][]*neAheadMatter{}
	n := 0
	for _, m := range ms {
		if m.state == "arrived" {
			n++
			for _, id := range m.got {
				want[id] = append(want[id], m)
			}
		}
	}
	if n < 2 {
		return
	}
	owner, has := map[key]*neAheadMatter{}, map[*neAheadMatter]map[key]bool{}
	for i := range x.runs {
		r := &x.runs[i]
		for _, k := range x.runCells[r.at : r.at+r.n] {
			c := &x.cells[k]
			for _, m := range want[c.id] {
				q := key{i, c.first / 86400, m.expects == neAheadExpLoss}
				if has[m] == nil {
					has[m] = map[key]bool{}
				}
				has[m][q] = true
				if o := owner[q]; o == nil || m.before(o) {
					owner[q] = m
				}
			}
		}
	}
	for m, qs := range has {
		var best *neAheadMatter
		for q := range qs {
			if o := owner[q]; o == m {
				best = nil
				break
			} else if best == nil || o.before(best) {
				best = o
			}
		}
		m.same = best
	}
}

func (m *neAheadMatter) fit() string {
	if m.rough > 0 || m.cut || m.resize || m.shrunk || m.big > neAheadSmall || m.big == 0 {
		return "weak"
	}
	return "strong"
}

// neAheadSaid — null = not stated.
func neAheadSaid(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

func (m *neAheadMatter) head() map[string]interface{} {
	r := m.rep
	docs := make([]map[string]interface{}, 0, len(m.items))
	for _, it := range m.items[max(0, len(m.items)-20):] {
		docs = append(docs, map[string]interface{}{"id": it.ID, "title": neAheadSaid(it.Title), "link": it.Link, "phase": it.Phase, "stage": it.Stage, "doc_date": it.DocDate})
	}
	out := map[string]interface{}{"matter": m.id, "title": neAheadSaid(r.Title), "link": r.Link, "phase": r.Phase, "change": r.Change, "scale": r.Scale, "category": r.Category,
		"object_type": r.ObjectType, "documents_n": len(m.items), "documents": docs, "first_document": neAheadDate(m.paper), "last_document": neAheadDate(m.last), "expects": nil,
		"zone_from_class": neAheadSaid(r.FromClass), "zone_to_class": neAheadSaid(r.ToClass)}
	if m.expects != "" {
		out["expects"], out["min_lag_days"] = m.expects, m.lag
	}
	if m.cut {
		out["truncated"] = true
	}
	if r.ZoneFrom != "" || r.ZoneTo != "" {
		out["zone_from"], out["zone_to"] = r.ZoneFrom, r.ZoneTo
	}
	if m.next > 0 {
		out["next"] = map[string]interface{}{"kind": m.nextK, "date": neAheadDate(m.next)}
	}
	return out
}

func (m *neAheadMatter) row(x *neChgIdx, sketch, cells bool) map[string]interface{} {
	out := m.head()
	out["state"], out["changed"], out["fit"] = m.state, m.changed, m.fit()
	if m.hit != nil {
		out["arrived"] = m.hit
	}
	if m.early != nil {
		out["too_early"] = m.early
	}
	if m.same != nil {
		out["same_change_as"] = m.same.id
	}
	out["distance_m"], out["cells_n"], out["cells_inside"] = m.dist, len(m.cells), m.inside
	out["sites_area_m2"], out["sites_not_exact"] = math.Round(m.area), m.rough
	own := 0.0
	for _, it := range m.items {
		own = max(own, it.Area)
	}
	if own > 0 {
		out["area_m2"] = own
		if own < m.area/2 {
			out["part"] = "part of a larger parcel"
		}
	}
	if m.shrunk {
		out["plot"] = "smaller now than announced"
	} else if m.resize {
		out["plot"] = "another size than announced"
	}
	out["place_from"] = "live cadastre"
	if m.sent {
		out["place_from"] = "sender, live cadastre being read"
	}
	if cells { // the columns of the NE rows
		ids := make([]uint64, 0, len(m.share))
		for id := range m.share {
			ids = append(ids, id)
		}
		sortU64(ids)
		hx, sh := make([]string, len(ids)), make(neLUU8s, len(ids))
		for i, id := range ids {
			hx[i], sh[i] = neCellHex(id), m.share[id]
		}
		out["cells"] = map[string]interface{}{"ids": hx, "share": sh}
	}
	if sketch {
		out["sketch"] = m.sketch(x)
	}
	return out
}

// sketch — the matter's cells and the changed cells around them, metres from the frame's
// top left. Compacted cells draw as the larger hexagon they stand for.
func (m *neAheadMatter) sketch(x *neChgIdx) map[string]interface{} {
	b := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, id := range m.cells {
		lon, lat := neCellCentre(id)
		b = [4]float64{min(b[0], lon), min(b[1], lat), max(b[2], lon), max(b[3], lat)}
	}
	kx := neChgMetresLat * math.Cos((b[1]+b[3])/2*math.Pi/180)
	b = [4]float64{b[0] - 60/kx, b[1] - 60/neChgMetresLat, b[2] + 60/kx, b[3] + 60/neChgMetresLat}
	poly := func(id h3.Cell) []int {
		bd, err := id.Boundary()
		if err != nil {
			return nil
		}
		p := make([]int, 0, 12)
		for _, v := range bd {
			p = append(p, int(math.Round((v.Lng-b[0])*kx)), int(math.Round((b[3]-v.Lat)*neChgMetresLat)))
		}
		return p
	}
	ids := make([]h3.Cell, len(m.cells))
	for i, c := range m.cells {
		ids[i] = h3.Cell(c)
	}
	if len(ids) == 0 {
		return nil
	}
	if c, err := h3.CompactCells(ids); err == nil {
		ids = c
	}
	sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })
	ann, conf, cand := [][]int{}, [][]int{}, [][]int{}
	cut := len(ids) > neAheadDraw
	for _, id := range ids[:min(len(ids), neAheadDraw)] {
		ann = append(ann, poly(id))
	}
	for i := range x.runs {
		r := &x.runs[i]
		if float64(r.box[2])/1e6 < b[0] || float64(r.box[0])/1e6 > b[2] || float64(r.box[3])/1e6 < b[1] || float64(r.box[1])/1e6 > b[3] {
			continue
		}
		for _, k := range x.runCells[r.at : r.at+r.n] {
			c := &x.cells[k]
			lon, lat := c.pos()
			if lon < b[0] || lon > b[2] || lat < b[1] || lat > b[3] {
				continue
			}
			if len(conf)+len(cand) >= neAheadDraw {
				cut = true
				break
			}
			if c.flags&neChgConf != 0 {
				conf = append(conf, poly(h3.Cell(c.id)))
			} else {
				cand = append(cand, poly(h3.Cell(c.id)))
			}
		}
	}
	return map[string]interface{}{"w": math.Round((b[2] - b[0]) * kx), "h": math.Round((b[3] - b[1]) * neChgMetresLat), "unit": "m", "announced": ann, "confirmed": conf, "candidate": cand, "cut": cut}
}

type neAheadToday struct{ n, known, tall, org, n2k int }

// neAheadGround — what stands on the cells today, from the filter index at hand; a bin
// that is not there is queued and the answer says pending. ok = false: some are missing.
func neAheadGround(ms []*neAheadMatter) (map[*neAheadMatter]*neAheadToday, bool) {
	out := map[*neAheadMatter]*neAheadToday{}
	who := map[[2]int]map[uint64][]*neAheadToday{}
	n := 0
	for _, m := range ms {
		if n += len(m.cells); n > neAheadTodayN {
			break
		}
		t := &neAheadToday{n: len(m.cells)}
		out[m] = t
		for _, id := range m.cells {
			lon, lat := neCellCentre(id)
			k := [2]int{int(math.Floor(lon / neFidxBinDeg)), int(math.Floor(lat / neFidxBinDeg))}
			if who[k] == nil {
				who[k] = map[uint64][]*neAheadToday{}
			}
			who[k][id] = append(who[k][id], t)
		}
	}
	ok, stamp := true, time.Now().UnixNano()
	for ij, want := range who {
		full, _, have := neFidxPeek(ij[0], ij[1], stamp)
		if !have {
			ok = false
			continue
		}
		if full == nil {
			continue
		}
		b, err := neFidxDecode(full)
		if err != nil {
			continue
		}
		b.hmNow = true
		oid, _, err := neParseCell(b.Hdr.Origin)
		if err != nil {
			continue
		}
		tall, org, n2k := b.eval(neFiltParse(neAheadTall)), b.eval(neFiltParse(neAheadOrg)), b.eval(neFiltParse(neAheadN2K))
		for k := 0; k < b.N; k++ {
			id, in := b.cell(h3.Cell(oid), k)
			if !in {
				continue
			}
			for _, t := range want[id] {
				t.known++
				t.tall += int(b2u(tall[k] != 0))
				t.org += int(b2u(org[k] != 0))
				t.n2k += int(b2u(n2k[k] != 0))
			}
		}
	}
	return out, ok
}

func handleNEAhead(w http.ResponseWriter, r *http.Request) {
	if !neAheadAllowed(r) {
		tierNotFound(w)
		return
	}
	neUpPrivate(w)
	q := r.URL.Query()
	for k := range q {
		switch k {
		case "adm", "sel", "kg", "gemeinde", "near", "state", "limit", "cursor", "sketch", "cells", "token":
		default:
			apiError(w, "unknown parameter: takes "+neChgAccepted+", near= state= limit= cursor= sketch=1 cells=1", 400)
			return
		}
	}
	tok, at, msg, code := neChgAreaTok(q)
	msg = strings.TrimSuffix(msg, neChgOrAll) // not offered here
	if at {
		msg, code = "this route takes an area, not the whole country", 400
	}
	if msg != "" {
		apiError(w, msg, code)
		return
	}
	near := -1
	if s := q.Get("near"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil || v < 0 || v > neChgNearMax {
			apiError(w, fmt.Sprintf("near= takes a whole number 0..%d", neChgNearMax), 400)
			return
		}
		near = v
	}
	limit := 50
	if s := q.Get("limit"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil || v < 1 || v > 200 {
			apiError(w, "limit= takes a whole number 1..200", 400)
			return
		}
		limit = v
	}
	want := q.Get("state")
	switch want {
	case "", "arrived", "next_date", "too_early", "other", "waiting":
	default:
		apiError(w, "state= arrived | next_date | too_early | other | waiting", 400)
		return
	}
	curD, curID := -1.0, ""
	if s := q.Get("cursor"); s != "" {
		a, b, ok := strings.Cut(s, ".")
		v, err := strconv.Atoi(a)
		if !ok || err != nil || v < 0 {
			apiError(w, "cursor= is the next_cursor of an answer", 400)
			return
		}
		curD, curID = float64(v), b
	}
	ans := neChgFlight(w, r, "outline/"+tok, func(p *neProg) *neAreaAnswer {
		o, m := neChgOutlineOf(tok)
		if o == nil {
			return &neAreaAnswer{code: 404, msg: m}
		}
		return &neAreaAnswer{code: 200, out: map[string]interface{}{"o": o, "x": neChgGet(p)}} // waited for here, read below
	})
	if ans == nil {
		return
	}
	o, x := ans.out["o"].(*neChgOutline), neChgGet(nil) // the outline may be minutes old, the table is the current one
	items, err := neLU.all()
	if err != nil {
		w.Header().Set("Retry-After", "60")
		apiError(w, "store not readable", 503)
		return
	}
	now := uint32(time.Now().Unix()) / 86400 * 86400
	var hits []*neAheadMatter
	rough, roughN := []map[string]interface{}{}, 0
	by := map[string]int{"arrived": 0, "next_date": 0, "too_early": 0, "other": 0, "waiting": 0}
	limOf := func(m *neAheadMatter) float64 {
		if near >= 0 {
			return float64(near)
		}
		return m.buf
	}
	asRough := func(m *neAheadMatter) {
		d := 0.0
		if !o.inside(m.rep.Lon, m.rep.Lat) {
			if d = o.dist(m.rep.Lon, m.rep.Lat, max(limOf(m), 1)); math.IsInf(d, 1) {
				return
			}
		}
		if roughN++; len(rough) < neAheadRough {
			h := m.head()
			h["precision"], h["point_distance_m"], h["place"] = m.rep.Precision, math.Round(d), "place not exact"
			rough = append(rough, h)
		}
	}
	var cands []*neAheadMatter
	var pts, sent []neLUPt // sent: the sender gave cells, nobody waits for these
	for _, m := range neAheadMatters(items, now) {
		if len(m.exact) == 0 {
			asRough(m)
		} else if m.close(o, limOf(m)) {
			cands = append(cands, m)
			for _, s := range m.exact {
				if k := neLUPtOf(s.Lon, s.Lat); len(s.Cells) > 0 {
					sent = append(sent, k)
				} else {
					pts = append(pts, k)
				}
			}
		}
	}
	if n := len(pts) + len(sent); n > neAheadPlots {
		apiError(w, fmt.Sprintf("%d plots to read here, %d at most: take a smaller area or a smaller near=", n, neAheadPlots), 413)
		return
	}
	ext, missing := neLUPlace.wait(r.Context(), pts, neAreaWait)
	live, refreshing := neLUPlace.get(sent)
	for k, e := range live {
		ext[k] = e
	}
	judged := cands[:0]
	for _, m := range cands {
		hit, ready := m.place(o, limOf(m), ext)
		if !ready {
			continue // counted in places_pending
		}
		if len(m.cells) == 0 {
			asRough(m)
		}
		if !hit {
			continue
		}
		m.judge(x)
		judged = append(judged, m)
	}
	neAheadSame(x, judged)
	same := 0
	for _, m := range judged {
		if m.same != nil { // listed, not counted: its register change is another's arrival
			same++
		} else {
			by[m.state]++
		}
		if want == "" || m.state == want && m.same == nil {
			hits = append(hits, m)
		}
	}
	sort.Slice(rough, func(a, b int) bool { return rough[a]["matter"].(string) < rough[b]["matter"].(string) })
	sort.Slice(hits, func(a, b int) bool {
		if hits[a].dist != hits[b].dist {
			return hits[a].dist < hits[b].dist
		}
		return hits[a].id < hits[b].id
	})
	total, next := len(hits), ""
	i := sort.Search(len(hits), func(i int) bool { return hits[i].dist > curD || hits[i].dist == curD && hits[i].id > curID })
	if hits = hits[i:]; len(hits) > limit {
		hits = hits[:limit]
		next = fmt.Sprintf("%.0f.%s", hits[limit-1].dist, hits[limit-1].id)
	}
	today, done := neAheadGround(hits)
	rows := make([]map[string]interface{}, 0, len(hits))
	for _, m := range hits {
		row := m.row(x, q.Get("sketch") == "1", q.Get("cells") == "1")
		row["today"] = nil
		if t := today[m]; t != nil && t.known > 0 {
			row["today"] = map[string]int{"cells_n": t.n, "cells_known": t.known, "tall_trees_cells": t.tall, "organic_cells": t.org, "natura2000_cells": t.n2k}
		}
		rows = append(rows, row)
	}
	out := map[string]interface{}{"pending": !done || missing > 0 || refreshing > 0, "places_pending": missing, "places_refreshing": refreshing, "total": total, "count": len(rows), "by_state": by, "same_change_n": same, "states": neAheadStates, "min_lag_days": neAheadLag, "matters": rows, "place_not_exact": rough, "place_not_exact_n": roughN,
		"as_of": neChgStamp(x.asOf), "note": neAheadNote, "dates": neChgSeenNote, "notice": NENotice(), "places": BEVNotice()}
	if near >= 0 {
		out["near_m"] = near
	} else {
		out["near_m"] = neAheadBuf
	}
	if next != "" {
		out["next_cursor"] = next
	}
	writeJSON(w, 200, out)
}

// neAheadLLM — llm.txt's part about this route, for who may use it.
func neAheadLLM(r *http.Request) string {
	if !neAheadAllowed(r) {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n## Announced land use change (private)\nGET %s?adm=|sel=|kg=|gemeinde=[&near=0..%d][&state=][&limit=][&cursor=][&sketch=1][&cells=1]   one row per matter; pending:true → ask again\nstate, the first that fits:\n", tierPrefixFor(r)+neAheadPath, neChgNearMax)
	for _, k := range []string{"arrived", "next_date", "too_early", "other", "waiting"} {
		fmt.Fprintf(&b, "  %-10s %s\n", k, neAheadStates[k])
	}
	fmt.Fprintf(&b, "min_lag_days: rezoning to building land %d, building %d, removal %d. Paper day = doc_date, else posted_from; none = never arrived.\n", neAheadLag["rezoning"], neAheadLag["building"], neAheadLag["loss"])
	b.WriteString("same_change_as = another matter keeps this register change; such rows are in same_change_n, not in by_state. It fits, it does not say that one caused the other.\n")
	return b.String()
}
