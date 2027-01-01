package main

// GET /api/v1/ne/ahead?adm=|sel=|kg=|gemeinde= [&near=0..15000][&state=][&limit=][&cursor=]
//
// Announced land use change in or near an area, and whether the declared layer shows it
// yet. PRIVATE tier, and /contrib for the named readers (neLUReader), only while
// ne_landuse.go is switched on; else the 404 of an unknown path. One row per matter (its documents share `matter`).
//
//   - Which papers are one matter is the sender's word alone, across Gemeinden too: the
//     board is never part of the key. title and link are of the paper to show (shown);
//     phase, change and the other codes are of the latest one.
//   - Place: a site sent as exact is a point in a plot; the plot is read from the live
//     cadastre tiles (ne_landuse_place.go) and joined by its cells. Distance runs from them, not from the item's one point. The rest is listed as place_not_exact,
//     with the distance of its point.
//   - Nothing expected on any plot (a fish pass, a solar field, a fence): the announced
//     point gives the distance and no plot is read, so these do not count against
//     neAheadPlots. cells=1 and sketch=1 read the plots of the page. place_from says which.
//   - enclosure: a fence or an enclosure is named. Alone it is no building and expects
//     nothing; it is marked, as land closed off is a change of its own.
//   - expects: per PLOT, what the documents, read from the latest back, let one expect in
//     the declared layer (neAheadRead: the whole rule). A matter may expect different things
//     on different plots; a cell is judged by the plot that holds most of it.
//   - paper day: doc_date, else posted_from; never the day an item was first seen, never
//     a day in the future. A matter has its earliest one; without one it never arrives.
//   - state, the first that fits:
//     arrived    the expected change, CONFIRMED, first seen at least the minimum lag after
//                the paper day (neAheadLag). It lies between the digest before and that
//                sighting, so the lag is a span.
//     next_date  a hearing or a deadline is ahead
//     too_early  the expected change is there, but before the paper day or inside that lag
//     other      cannot be checked: nothing is expected in the building figures, the
//                documents do not say, or none has a day (not_checked says which)
//     not_compared  the register was not read on two different days at half of the cells
//                that count (ne_landuse_read.go): a change could not show
//     waiting    the rest
//   - hearing_at: the latest of all documents, also when the one shown has none: a hearing
//     moved or called off comes without its date. deadline: of the latest document with one
//     ahead, else the latest that has one. next = the hearing if it is ahead, else the deadline: that is mostly the day before.
//   - one register change (touching cells first seen the same day), several matters: the one
//     with the fewest plots, then the earliest paper, keeps it. The others carry
//     same_change_as, are counted in same_change_n and not in by_state.arrived.
//   - fit: strong = every plot that is to change is ≤ 3 000 m² and of the size announced;
//     weak = a larger one, a rough one, more sites than sent, another size, a size that could not be
//     checked (an address), or a gain larger than the part said to change. The area_m2 of a document is shown and not used.
//   - by_kind counts dated matters only and leaves removals out: too few for a figure.
//
//   - live: what the sender holds and does not push is asked for with the request and
//     goes through the same rules (ne_landuse_live.go).
//
// Nothing here is kept: the only flight holds the outline of the area, which has nothing
// of an item in it. A deleted item is gone with the next request.

import (
	"cmp"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"slices"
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
	neAheadPlotAll = "`today` counts the cells of the whole plot, not of the building site: tall trees on most of them do not mean that trees are felled."
	neAheadReadBy  = "`register_compared` = first and latest day the register was read at these cells; null = not read on two different days, so no change could show. Changes since `to` are not known yet."
	neAheadAround  = "`register_around` = confirmed changed cells in the cadastral municipality of the plots since our first read, building_cells_n of them with building area gained or lost. None or next to none = the register itself hardly moved there although it was read: waiting then says little about what is built."
	neAheadFrom    = "`place_from`: live cadastre = cells of the plot as it is today; announced point = nothing expected here, distance_m is from the point and no plot was read (cells=1 or sketch=1 reads it)."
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

// neAheadKinds — what a plot may expect. A release is building land by its zoning already,
// but was not open to building: never told as farmland to building land.
var neAheadKinds = map[string]struct {
	expects, lag, label string
}{
	"rezoning": {neAheadExpGain, "rezoning", "Umwidmung in Bauland"},
	"release":  {neAheadExpGain, "rezoning", "zur Bebauung freigegeben"},
	"building": {neAheadExpGain, "building", "Neubau oder Zubau"},
	"loss":     {neAheadExpLoss, "loss", "Abbruch"},
}

// neAheadZoning — object types that say nothing of what is built, or too little.
var neAheadZoning = map[string]bool{"": true, "widmung": true, "bebauungsplan": true, "entwicklungskonzept": true, "sonstiges": true, "abbruch": true}

var (
	neAheadFenceRe = regexp.MustCompile(`gehege|gatter|einfried|umzäun|einzäun|umzaun|einzaun|pferch|zaunanlage|zaunbau|schutzzaun|(^|[^a-zäöü])(wild)?(zaun|zäune?n?)([^a-zäöü]|$)`)
	neAheadHouseRe = regexp.MustCompile(`haus|häus|gebäude|stall|ställe|halle|garage|carport|hütte|schuppen|dach|dächer|unterstand|scheune|stadel|silo|lager|raum|räume|werkstatt|büro|zubau|umbau|neubau|wohn|terrasse|pavillon|container`)
)

// neAheadFence — a fence or an enclosure is named; alone = and no building beside it.
func neAheadFence(it *neLUItem) (named, alone bool) {
	t := strings.ToLower(it.Title)
	named = neAheadFenceRe.MatchString(t)
	switch it.ObjectType {
	case "tierhaltung", "nebengebaeude", "landwirtschaftsbau":
		alone = named && !neAheadHouseRe.MatchString(t)
	}
	return named, alone
}

// neAheadShows — would it show as building area. Keeping animals under forest or farm
// law is an enclosure or a feeding place; a stable comes under building law.
func neAheadShows(it *neLUItem) bool {
	_, fence := neAheadFence(it)
	return neAheadBuildings[it.ObjectType] && !fence && !(it.ObjectType == "tierhaltung" && it.Category == "land_forst")
}

// neAheadOther — about something known that is neither a building nor zoning.
func neAheadOther(it *neLUItem) bool { return !neAheadZoning[it.ObjectType] && !neAheadShows(it) }

var neAheadLabels = map[string]map[string]string{
	"kind": {"rezoning": neAheadKinds["rezoning"].label, "release": neAheadKinds["release"].label, "building": neAheadKinds["building"].label, "loss": neAheadKinds["loss"].label},
	"zone": {"bauland": "Bauland, Nutzung nicht genannt", "vorbehalt": "Aufschließungsgebiet oder Vorbehalt"},
}

// neAheadStands — phases by which something is decided; the other known ones only announce.
// Shown beside the state, which never hangs on it.
var neAheadStands = map[string]string{"announced": "announced", "applied": "announced", "plan_draft": "announced", "plan_set": "decided", "decided": "decided", "permitted": "decided"}

// neAheadStates — goes with every answer: the public guide has no word of this route.
var neAheadStates = map[string]string{
	"arrived":      "the expected change is confirmed in the register and was first seen at least min_lag_days after the first document",
	"next_date":    "a hearing or a deadline is ahead",
	"too_early":    "the expected change is there, but from before the first document or inside min_lag_days",
	"not_compared": "the register was read only once at this place so far: a change could not show",
	"other":        "cannot be checked: would not show as a building in the register, not stated, or no document has a day (not_checked)",
	"waiting":      "the expected change is not in the register yet",
}

// neAheadRule — neAheadRead in words, for the private guide.
const neAheadRule = `What is expected, plot by plot. Read the documents of the matter from the latest back; the first that says something about the plot decides.
  1. A document speaks of the plots it names exactly; one that names none exactly speaks of the whole matter.
  2. change=remove → loss. change=new|extend → building if object_type is a building, else nothing. alter, owner, unknown → next document.
     A fence or an enclosure without a building is no building, whatever its object_type (enclosure:true).
  3. change=status, and some site of the document has a role or a class: only this plot's own two classes count.
     One or both missing (or two that contradict) → not stated: next document, where the item's pair no longer counts for this plot.
  4. change=status, and no site has a role or a class: the item's pair; one missing → next document.
  5. A pair: to bauland* from vorbehalt → release; to bauland* from any other class but bauland* → rezoning; all else → nothing.
  No document left → nothing, if all of them were about something that is neither a building nor zoning; else not stated.
A release and a rezoning expect a building gain, with the same min_lag_days.
`

var neAheadBuf = map[string]float64{"klein": 250, "mittel": 1000, "gross": 5000}

type neAheadMatter struct {
	id               string
	items            []*neLUItem
	rep              *neLUItem // the latest document
	exact            []*neLUSite
	rough            int
	buf              float64
	paper            uint32 // day of the first document
	last             uint32 // of the latest
	next             uint32
	nextK            string
	hear             string // as sent: local time
	dead             string
	light            bool // nothing expected: placed by its points
	seenN, seenOf    int  // cells read on two days, of those that count
	seenFrom, seenTo uint32
	around           map[string]interface{} // nil = the KG is not known
	dist             float64
	inside           int
	cells            []uint64         // res 12, sorted, each once: share >= 128, or the fullest of a small plot
	share            map[uint64]uint8 // every cell the plots touch
	sent             bool             // some extent is still the sender's
	area             float64
	cut              bool // a document has more sites than were sent
	plots            int  // distinct points named

	on []*neAheadPlot // each plot once
	at map[uint64]int // cell → the plot in `on` that holds most of it

	// judge
	state               string
	hit, early, changed map[string]interface{}
	got                 []uint64       // the cells of the arrival
	same                *neAheadMatter // who keeps the register change this one shares
}

// neAheadSay — what is expected of a plot. said = false: not stated.
type neAheadSay struct {
	kind, from, to string // kind: neAheadKinds or "" = nothing that shows
	said           bool
}

type neAheadPlot struct {
	neAheadSay
	was, part  float64 // as announced; 0 = not stated
	area       float64
	live       bool
	kg         string // "" = not known
	got        int    // m² arrived, in the direction expected
	hit, early bool
}

func (p *neAheadPlot) shrunk() bool { return p.live && p.was > 2*p.area }
func (p *neAheadPlot) resized() bool {
	return p.live && p.was > 0 && neAheadOff(math.Abs(p.area-p.was), p.was)
}

// over — more was built than the part that may change.
func (p *neAheadPlot) over() bool {
	return p.part > 0 && neAheadKinds[p.kind].expects == neAheadExpGain && neAheadOff(float64(p.got)-p.part, p.part)
}

func neAheadOff(d, of float64) bool { return d > max(neAheadSizeOff*of, neAheadSizeMin) }

func neAheadZones(from, to string) neAheadSay {
	o := neAheadSay{from: from, to: to, said: true}
	switch {
	case !strings.HasPrefix(to, "bauland") || strings.HasPrefix(from, "bauland"):
	case from == "vorbehalt":
		o.kind = "release"
	default:
		o.kind = "rezoning"
	}
	return o
}

// neAheadRead — the rule (neAheadRule has it in words) for one plot; nil = a matter
// without an exact place. items: the oldest first.
func neAheadRead(items []*neLUItem, plot *neLUPt) neAheadSay {
	other, vague := false, false
	open := false // a later document went plot by plot and left this one open
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		exact, each := false, false
		var here []*neLUSite
		for j := range it.Sites {
			s := &it.Sites[j]
			exact = exact || s.Exact
			each = each || s.Role != "" || s.From != "" || s.To != ""
			if s.Exact && plot != nil && neLUPtOf(s.Lon, s.Lat) == *plot {
				here = append(here, s)
			}
		}
		if exact && len(here) == 0 {
			continue // speaks of other plots
		}
		switch it.Change {
		case "remove":
			return neAheadSay{kind: "loss", said: true}
		case "new", "extend":
			if neAheadShows(it) {
				return neAheadSay{kind: "building", said: true}
			}
			return neAheadSay{said: true}
		case "status":
			if !each {
				if open || it.FromClass == "" || it.ToClass == "" {
					other, vague = other || neAheadOther(it), vague || !neAheadOther(it)
					continue
				}
				return neAheadZones(it.FromClass, it.ToClass)
			}
			var o neAheadSay
			clash := false
			for _, s := range here {
				if s.From == "" || s.To == "" {
					continue
				}
				x := neAheadZones(s.From, s.To)
				clash = clash || o.said && o.kind != x.kind
				o = x
			}
			if o.said && !clash {
				return o
			}
			open, vague = true, true
		default:
			other, vague = other || neAheadOther(it), vague || !neAheadOther(it)
		}
	}
	return neAheadSay{said: other && !vague}
}

// read — the plots before their extents are known, one per point.
func (m *neAheadMatter) read() (out []*neAheadPlot, pts []neLUPt) {
	at := map[neLUPt]*neAheadPlot{}
	for _, s := range m.exact { // the oldest document first: the size stated last stays
		k := neLUPtOf(s.Lon, s.Lat)
		p := at[k]
		if p == nil {
			p = &neAheadPlot{neAheadSay: neAheadRead(m.items, &k)}
			at[k], out, pts = p, append(out, p), append(pts, k)
		}
		if s.Area > 0 {
			p.was = s.Area
		}
		if s.Part > 0 {
			p.part = s.Part
		}
	}
	return out, pts
}

// kinds — expected on some plot.
func (m *neAheadMatter) kinds() map[string]bool {
	o := map[string]bool{}
	for _, p := range m.on {
		if p.kind != "" {
			o[p.kind] = true
		}
	}
	return o
}

// kindState — the state of one kind of a matter.
func (m *neAheadMatter) kindState(k string) string {
	hit, early := false, false
	for _, p := range m.on {
		if p.kind == k {
			hit, early = hit || p.hit, early || p.early
		}
	}
	return m.stateOf(hit, early, true)
}

func (m *neAheadMatter) stateOf(hit, early, expects bool) string {
	switch {
	case hit:
		return "arrived"
	case m.next > 0:
		return "next_date"
	case early:
		return "too_early"
	case !expects || m.paper == 0:
		return "other"
	case !m.compared():
		return "not_compared"
	}
	return "waiting"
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
		pts := map[neLUPt]bool{}
		m.rep = m.items[len(m.items)-1]
		m.last = day(m.rep)
		for _, it := range m.items {
			if d := day(it); d > 0 && (m.paper == 0 || d < m.paper) {
				m.paper = d
			}
			m.buf = max(m.buf, neAheadBuf[it.Scale])
			later := func(was *string, s string) { // the oldest document first
				if d := neAheadDay(s); d > 0 && (d >= today || neAheadDay(*was) < today) {
					*was = s
				}
			}
			if a, b := neAheadDay(it.HearingAt), neAheadDay(m.hear); a > b || a > 0 && a == b && it.HearingAt > m.hear {
				m.hear = it.HearingAt
			}
			later(&m.dead, it.Deadline)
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
		if d := neAheadDay(m.hear); d >= today {
			m.next, m.nextK = d, "hearing"
		} else if d := neAheadDay(m.dead); d >= today {
			m.next, m.nextK = d, "deadline"
		}
		m.plots = len(pts)
		if m.buf == 0 {
			m.buf = neAheadBuf["klein"]
		}
		out = append(out, m)
	}
	return out
}

// shown — the paper whose title and link stand for the matter: the sender's lead; without
// one a pushed paper on the board of the Gemeinde it lies in, then the earliest posted,
// then the smallest id. Chosen per request, so another one follows a removed paper.
func (m *neAheadMatter) shown() *neLUItem {
	rank := func(it *neLUItem) int {
		switch {
		case it.lead:
			return 0
		case it.Gkz != "" && it.Gkz == it.ID[:5]:
			return 1
		}
		return 2
	}
	posted := func(it *neLUItem) uint32 { return neAheadDay(it.PostedFrom) - 1 } // none = the last
	return slices.MinFunc(m.items, func(a, b *neLUItem) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(posted(a), posted(b)), cmp.Compare(a.ID, b.ID))
	})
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

// point — metres from a point to the outline: 0 = inside, +Inf = beyond lim.
func (o *neChgOutline) point(lon, lat, lim float64) float64 {
	if o.inside(lon, lat) {
		return 0
	}
	return max(1, math.Round(o.dist(lon, lat, max(lim, 1))))
}

// nothing — every plot is known to expect nothing.
func (m *neAheadMatter) nothing() bool {
	on, _ := m.read()
	return len(on) > 0 && !slices.ContainsFunc(on, func(p *neAheadPlot) bool { return !p.said || p.kind != "" })
}

// placeLight — by the announced points alone; false = beyond lim.
func (m *neAheadMatter) placeLight(o *neChgOutline, lim float64) bool {
	m.light, m.dist = true, math.Inf(1)
	for _, s := range m.exact {
		m.dist = min(m.dist, o.point(s.Lon, s.Lat, lim))
	}
	m.state = m.stateOf(false, false, false)
	return !math.IsInf(m.dist, 1)
}

// place — the cells of the plots and their distance to the outline. ready = false: an
// extent is still being read. hit = false: beyond lim, or no plot left with an extent.
func (m *neAheadMatter) place(o *neChgOutline, lim float64, ext map[neLUPt]*neLUExt) (hit, ready bool) {
	m.share, m.at = map[uint64]uint8{}, map[uint64]int{}
	set, most := map[uint64]bool{}, map[uint64]uint8{}
	give := func(id uint64, share uint8, i int) {
		if share > most[id] {
			most[id], m.at[id] = share, i
		}
	}
	type sig struct { // a plot too small to hold a whole cell
		c    h3.Cell
		n    int
		area float64
	}
	small, sent := map[sig]int{}, map[neLUPt]*neLUSite{}
	for _, s := range m.exact {
		if len(s.Cells) > 0 {
			sent[neLUPtOf(s.Lon, s.Lat)] = s
		}
	}
	m.on = nil
	plots, pts := m.read()
	for j, p := range plots {
		e, s := ext[pts[j]], sent[pts[j]]
		p.live = true
		if (e == nil || e.area == 0 && e.retry) && s != nil {
			e = neLUExtOf(s.Cells, s.Share)
			m.sent, p.live = true, false
		}
		if e == nil {
			return false, false
		}
		if e.area == 0 {
			m.rough++
			continue
		}
		p.area, p.kg = e.area, e.kg
		var kids []h3.Cell
		if len(e.full) > 0 { // h3 panics on an empty list
			var err error
			if kids, err = h3.UncompactCells(e.full, neCellRes); err != nil {
				m.rough++
				continue
			}
		}
		g := sig{e.fullest(), len(e.edge), math.Round(e.area)}
		i, twice := small[g]
		if len(kids) > 0 {
			twice = m.share[uint64(kids[0])] == 255
			i = m.at[uint64(kids[0])]
		}
		if twice { // two points in one plot
			m.on[i].join(p)
			continue
		}
		i = len(m.on)
		m.on = append(m.on, p)
		if len(kids) == 0 {
			small[g] = i
		}
		for _, k := range kids {
			m.share[uint64(k)] = 255
			set[uint64(k)] = true
			give(uint64(k), 255, i)
		}
		for _, x := range e.edge {
			id := uint64(x.id)
			if m.share[id] = uint8(min(255, int(m.share[id])+int(x.share))); m.share[id] >= 128 {
				set[id] = true
			}
			give(id, x.share, i)
		}
		if len(kids) == 0 {
			set[uint64(e.fullest())] = true
		}
		m.area += e.area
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

// join — another point in the same plot.
func (p *neAheadPlot) join(q *neAheadPlot) {
	switch {
	case !p.said:
		p.neAheadSay = q.neAheadSay
	case q.said && q.kind != p.kind:
		p.neAheadSay = neAheadSay{}
	}
	if p.was == 0 {
		p.was = q.was
	}
	p.part = max(p.part, q.part)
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
		n     int
		m2    map[string]int
		first *neChgCell
		last  uint32
	}
	hit, early := sum{m2: map[string]int{}}, sum{m2: map[string]int{}}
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
		p := m.on[m.at[id]]
		k := neAheadKinds[p.kind]
		d := int(c.dlu[0])
		if k.expects == neAheadExpLoss {
			d = -d
		}
		if k.expects == "" || m.paper == 0 || d < neAheadGain || c.flags&neChgUnknown != 0 {
			continue
		}
		s := &hit
		if c.first < m.paper+neAheadLag[k.lag]*86400 {
			s, p.early = &early, true
		} else {
			p.hit = true
			p.got += d
			m.got = append(m.got, id)
		}
		s.n++
		s.m2[k.expects] += d
		s.last = max(s.last, c.first)
		if s.first == nil || c.first < s.first.first {
			s.first = c
		}
	}
	days := func(t uint32) int64 { return int64(math.Floor((float64(t) - float64(m.paper)) / 86400)) }
	out := func(s sum) map[string]interface{} {
		if s.first == nil {
			return nil
		}
		o := map[string]interface{}{"cells_n": s.n, "first_seen": neChgStamp(s.first.first), "last_first_seen": neChgStamp(s.last), "seen_before": neChgStamp(s.first.prev)}
		for k, v := range s.m2 {
			o[k+"_m2"] = v
		}
		return o
	}
	m.changed = map[string]interface{}{"cells_n": n, "candidate_n": cand}
	m.hit, m.early = out(hit), out(early)
	if m.hit != nil {
		m.hit["lag_days"] = []int64{max(0, days(hit.first.prev)), days(hit.first.first)}
	}
	if m.early != nil {
		m.early["days_after_paper"] = days(early.first.first)
	}
	m.state = m.stateOf(m.hit != nil, m.early != nil, len(m.kinds()) > 0)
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
				q := key{i, c.first / 86400, m.on[m.at[c.id]].kind == "loss"}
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

// judged — the plots that are to change; without one, all.
func (m *neAheadMatter) judged() (out []*neAheadPlot) {
	for _, p := range m.on {
		if p.kind != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return m.on
	}
	return out
}

func (m *neAheadMatter) fit() string {
	l := m.judged()
	if m.rough > 0 || m.cut || len(l) == 0 {
		return "weak"
	}
	for _, p := range l {
		if p.was == 0 || p.area > neAheadSmall || p.shrunk() || p.resized() || p.over() {
			return "weak"
		}
	}
	return "strong"
}

// expected — into a row: one entry per kind and pair of classes, the largest first.
func (m *neAheadMatter) expected(out map[string]interface{}) {
	on := m.on
	if len(on) == 0 {
		if on, _ = m.read(); len(on) == 0 {
			on = []*neAheadPlot{{neAheadSay: neAheadRead(m.items, nil)}}
		}
	}
	by, order := map[neAheadSay][]*neAheadPlot{}, []neAheadSay{}
	what, lags, unsaid := map[string]bool{}, map[uint32]bool{}, false
	for _, p := range on {
		if by[p.neAheadSay] == nil {
			order = append(order, p.neAheadSay)
		}
		by[p.neAheadSay] = append(by[p.neAheadSay], p)
		unsaid = unsaid || !p.said
		if k := neAheadKinds[p.kind]; k.expects != "" {
			what[k.expects], lags[neAheadLag[k.lag]] = true, true
		}
	}
	sort.SliceStable(order, func(a, b int) bool { return len(by[order[a]]) > len(by[order[b]]) })
	rows := make([]map[string]interface{}, 0, len(order))
	for _, s := range order {
		k := neAheadKinds[s.kind]
		r := map[string]interface{}{"kind": neAheadSaid(s.kind), "expects": neAheadSaid(k.expects), "stated": s.said, "zone_from_class": neAheadSaid(s.from), "zone_to_class": neAheadSaid(s.to)}
		if s.kind != "" {
			r["min_lag_days"], r["label"] = neAheadLag[k.lag], k.label
		}
		if len(m.exact) > 0 {
			area, part, partN := 0.0, 0.0, 0
			for _, p := range by[s] {
				area += p.area
				if part += p.part; p.part > 0 {
					partN++
				}
			}
			r["plots_n"], r["area_m2"] = len(by[s]), neAheadM2(area)
			if partN > 0 {
				r["part_m2"], r["part_known_n"] = math.Round(part), partN
			}
		}
		rows = append(rows, r)
	}
	out["expected"], out["expects"] = rows, nil
	for k := range what {
		if out["expects"] = k; len(what) > 1 {
			out["expects"] = "mixed"
		}
	}
	for d := range lags {
		if len(lags) == 1 { // else per kind, in expected
			out["min_lag_days"] = d
		}
	}
	switch {
	case len(what) > 0 && m.paper == 0:
		out["not_checked"] = "no day"
	case len(what) == 0 && unsaid:
		out["not_checked"] = "not stated"
	case len(what) == 0:
		out["not_checked"] = "nothing expected"
	}
}

func neAheadM2(a float64) interface{} {
	if a == 0 {
		return nil // no extent read
	}
	return math.Round(a)
}

// standing — announced or decided, by the phases of all documents; "" = they do not say.
func (m *neAheadMatter) standing() string {
	o := ""
	for _, it := range m.items {
		if s := neAheadStands[it.Phase]; o != "decided" && s != "" {
			o = s
		}
	}
	return o
}

// neAheadSaid — null = not stated.
func neAheadSaid(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

func (m *neAheadMatter) head() map[string]interface{} {
	r, show := m.rep, m.shown()
	docs := make([]map[string]interface{}, 0, len(m.items))
	for _, it := range m.items {
		d := map[string]interface{}{"id": it.ID, "title": neAheadSaid(it.Title), "link": it.Link, "phase": it.Phase, "stage": it.Stage, "doc_date": it.DocDate, "hearing_at": neAheadSaid(it.HearingAt)}
		if it == show {
			d["shown"] = true
		}
		docs = append(docs, d)
	}
	out := map[string]interface{}{"matter": m.id, "title": neAheadSaid(show.Title), "link": show.Link, "phase": r.Phase, "change": r.Change, "scale": r.Scale, "category": r.Category,
		"object_type": r.ObjectType, "documents_n": len(m.items), "documents": docs, "first_document": neAheadDate(m.paper), "last_document": neAheadDate(m.last), "standing": neAheadSaid(m.standing()),
		"zone_from_class": neAheadSaid(r.FromClass), "zone_to_class": neAheadSaid(r.ToClass)}
	m.expected(out)
	if m.cut {
		out["truncated"] = true
	}
	if r.ZoneFrom != "" || r.ZoneTo != "" {
		out["zone_from"], out["zone_to"] = r.ZoneFrom, r.ZoneTo
	}
	if slices.ContainsFunc(m.items, func(it *neLUItem) bool { n, _ := neAheadFence(it); return n }) {
		out["enclosure"] = true
	}
	if slices.ContainsFunc(m.items, func(it *neLUItem) bool { return it.live }) {
		out["live"] = true
	}
	out["hearing_at"], out["deadline"] = neAheadSaid(m.hear), neAheadSaid(m.dead)
	if m.next > 0 {
		out["next"] = map[string]interface{}{"kind": m.nextK, "date": neAheadDate(m.next)}
	}
	return out
}

func (m *neAheadMatter) row(x *neChgIdx, sketch, cells bool) map[string]interface{} {
	out := m.head()
	out["state"], out["changed"], out["fit"] = m.state, m.changed, nil
	if !m.light {
		out["fit"] = m.fit()
	}
	out["register_around"] = nil
	if m.around != nil {
		out["register_around"] = m.around
	}
	out["register_compared"] = nil
	if m.compared() {
		out["register_compared"] = map[string]interface{}{"from": neAheadDate(m.seenFrom), "to": neAheadDate(m.seenTo), "cells_compared": m.seenN, "cells_of": m.seenOf}
	}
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
	if m.light && len(m.cells) == 0 { // not read, which is not none
		out["cells_n"], out["cells_inside"], out["sites_area_m2"] = nil, nil, nil
	}
	own := 0.0
	for _, it := range m.items {
		own = max(own, it.Area)
	}
	if own > 0 {
		out["area_m2"] = own // as the document has it: maybe the whole plan's
	}
	l := m.judged()
	if m.light {
		l = nil
	}
	some := func(f func(*neAheadPlot) bool) bool { return slices.ContainsFunc(l, f) }
	switch {
	case some((*neAheadPlot).shrunk):
		out["plot"] = "smaller now than announced"
	case some((*neAheadPlot).resized):
		out["plot"] = "another size than announced"
	case some(func(p *neAheadPlot) bool { return p.was == 0 }):
		out["plot"] = "size not checked"
	}
	if some(func(p *neAheadPlot) bool { return p.part > 0 && p.part < p.area/2 }) {
		out["part"] = "part of a larger parcel"
	}
	if some((*neAheadPlot).over) {
		out["more_than_part"] = true
	}
	out["place_from"] = "live cadastre"
	if m.sent {
		out["place_from"] = "sender, live cadastre being read"
	}
	if m.light {
		out["place_from"] = "announced point"
		if cells = cells && len(m.cells) > 0; len(m.cells) > 0 {
			out["place_from"] = "announced point, cells from the live cadastre"
		}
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
		case "adm", "sel", "kg", "gemeinde", "near", "state", "limit", "cursor", "sketch", "cells", "live", "token":
		default:
			apiError(w, "unknown parameter: takes "+neChgAccepted+", near= state= limit= cursor= sketch=1 cells=1 live=0", 400)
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
	case "", "arrived", "next_date", "too_early", "other", "not_compared", "waiting":
	default:
		apiError(w, "state= arrived | next_date | too_early | other | not_compared | waiting", 400)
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
	var live *neLULiveAns
	if q.Get("live") != "0" {
		live = neLULookup(r, o.box, tok, near)
		items = neLULiveJoin(items, live)
	}
	now := uint32(time.Now().Unix()) / 86400 * 86400
	var hits []*neAheadMatter
	rough, roughN := []map[string]interface{}{}, 0
	by := map[string]int{"arrived": 0, "next_date": 0, "too_early": 0, "other": 0, "not_compared": 0, "waiting": 0}
	limOf := func(m *neAheadMatter) float64 {
		if near >= 0 {
			return float64(near)
		}
		return m.buf
	}
	asRough := func(m *neAheadMatter) {
		d, at := math.Inf(1), m.rep // its papers may lie apart: the nearest counts
		for i := len(m.items) - 1; i >= 0; i-- {
			if x := o.point(m.items[i].Lon, m.items[i].Lat, limOf(m)); x < d {
				d, at = x, m.items[i]
			}
		}
		if math.IsInf(d, 1) {
			return
		}
		if roughN++; len(rough) < neAheadRough {
			h := m.head()
			h["precision"], h["distance_m"], h["place"] = at.Precision, d, "place not exact"
			rough = append(rough, h)
		}
	}
	var cands, lights []*neAheadMatter
	var pts, sent []neLUPt // sent: the sender gave cells, nobody waits for these
	for _, m := range neAheadMatters(items, now) {
		if len(m.exact) == 0 {
			asRough(m)
		} else if !m.close(o, limOf(m)) {
			continue
		} else if m.nothing() {
			if m.placeLight(o, limOf(m)) {
				lights = append(lights, m)
			}
		} else {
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
	neLULend(cands)
	ext, missing, refreshing := neLUPlace.wait(r.Context(), pts, neAreaWait)
	had, n, behind := neLUPlace.get(sent)
	refreshing += n + behind
	for k, e := range had {
		ext[k] = e
	}
	judged, look, perKG := cands[:0], newNELULook(), x.perKG()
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
		m.compare(look)
		m.around = neAheadAroundOf(m, perKG)
		m.judge(x)
		judged = append(judged, m)
	}
	neAheadSame(x, judged)
	judged = append(judged, lights...)
	same, undated := 0, 0
	kinds := map[string]map[string]int{}
	for k := range neAheadKinds {
		if k != "loss" {
			kinds[k] = map[string]int{"arrived": 0, "next_date": 0, "too_early": 0, "not_compared": 0, "waiting": 0}
		}
	}
	for _, m := range judged {
		if m.same != nil { // listed, not counted: its register change is another's arrival
			same++
		} else {
			by[m.state]++
			for k := range m.kinds() {
				if m.paper == 0 {
					undated++
					break
				}
				if kinds[k] != nil {
					kinds[k][m.kindState(k)]++
				}
			}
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
	if q.Get("sketch") == "1" || q.Get("cells") == "1" {
		n, behind, err := neAheadLightPlots(r, o, hits)
		if err != nil {
			apiError(w, err.Error(), 413)
			return
		}
		missing, refreshing = missing+n, refreshing+behind
	}
	rows := make([]map[string]interface{}, 0, len(hits))
	for _, m := range hits {
		row := m.row(x, q.Get("sketch") == "1", q.Get("cells") == "1")
		row["today"] = nil
		if t := today[m]; t != nil && t.known > 0 {
			row["today"] = map[string]int{"cells_n": t.n, "cells_known": t.known, "tall_trees_cells": t.tall, "organic_cells": t.org, "natura2000_cells": t.n2k}
		}
		rows = append(rows, row)
	}
	out := map[string]interface{}{"pending": !done || missing > 0 || refreshing > 0, "places_pending": missing, "places_refreshing": refreshing, "total": total, "count": len(rows), "by_state": by, "by_kind": kinds, "undated_n": undated, "same_change_n": same, "labels": neAheadLabels, "states": neAheadStates, "min_lag_days": neAheadLag, "matters": rows, "place_not_exact": rough, "place_not_exact_n": roughN,
		"as_of": neChgStamp(x.asOf), "note": neAheadNote, "notes": []string{neAheadPlotAll, neAheadReadBy, neAheadAround, neAheadFrom}, "dates": neChgSeenNote, "notice": NENotice(), "places": BEVNotice()}
	if live != nil {
		out["live"] = live
		out["notes"] = append(out["notes"].([]string), neLULiveNote)
	}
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

// neAheadLightPlots — for the sketch and the cells of a page: the plots of the matters
// placed by their point. The distance stays the point's.
func neAheadLightPlots(r *http.Request, o *neChgOutline, hits []*neAheadMatter) (missing, behind int, err error) {
	var pts []neLUPt
	for _, m := range hits {
		if m.light {
			_, p := m.read()
			pts = append(pts, p...)
		}
	}
	if len(pts) == 0 {
		return 0, 0, nil
	}
	if len(pts) > neAheadPlots {
		return 0, 0, fmt.Errorf("%d plots to read for this page, %d at most: take a smaller limit=", len(pts), neAheadPlots)
	}
	neLULend(hits)
	ext, missing, behind := neLUPlace.wait(r.Context(), pts, neAreaWait)
	for _, m := range hits {
		if m.light {
			d := m.dist
			if _, ready := m.place(o, 0, ext); !ready {
				m.cells, m.share, m.on, m.area, m.sent = nil, nil, nil, 0, false
			}
			m.dist = d
		}
	}
	return missing, behind, nil
}

// neAheadLLM — llm.txt's part about this route, for who may use it.
func neAheadLLM(r *http.Request) string {
	if !neAheadAllowed(r) {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n## Announced land use change (private)\nGET %s?adm=|sel=|kg=|gemeinde=[&near=0..%d][&state=][&limit=][&cursor=][&sketch=1][&cells=1][&live=0]   one row per matter; pending:true → ask again\nstate, the first that fits:\n", tierPrefixFor(r)+neAheadPath, neChgNearMax)
	for _, k := range []string{"arrived", "next_date", "too_early", "other", "not_compared", "waiting"} {
		fmt.Fprintf(&b, "  %-12s %s\n", k, neAheadStates[k])
	}
	fmt.Fprintf(&b, "min_lag_days: rezoning to building land %d, building %d, removal %d. Paper day = doc_date, else posted_from; none = never arrived.\n", neAheadLag["rezoning"], neAheadLag["building"], neAheadLag["loss"])
	b.WriteString(neAheadRule)
	b.WriteString("One matter = all papers the sender puts together, boards of several Gemeinden included: count matters, not papers, and key nothing by `matter` alone: when two turn out to be one, the older id stays. title and link are of the paper with shown:true in documents[], phase and the codes of the latest one; documents_n = papers in this answer.\nhearing_at (local time) = the latest of all papers, each has its own in documents[]; one called off is not given. deadline as announced; next = the hearing if it is ahead, else the deadline.\n")
	for _, s := range []string{neAheadPlotAll, neAheadReadBy, neAheadAround, neAheadFrom, neLULiveNote} {
		b.WriteString(s + "\n")
	}
	fmt.Fprintf(&b, "Plots read stay in memory for %d h, then answer up to %d days while they are read again (places_refreshing); a restart, or a deleted or moved matter, drops them: places_pending rises and falls again within minutes.\n", int(neLUExtFor.Hours()), int(neLUExtKeep.Hours())/24)
	b.WriteString("by_kind counts dated matters, one with two kinds under both; removals are listed, not counted: too few. standing = announced | decided, no state hangs on it.\n")
	b.WriteString("same_change_as = another matter keeps this register change; such rows are in same_change_n, not in by_state. It fits, it does not say that one caused the other.\n")
	return b.String()
}
