// api_toponyms_view.go — the names a MAP shows for a box: GET /api/v1/toponyms/view?bbox=w,s,e,n[&r=0..8][&n=]
//
// /toponyms/search answers a word, /toponyms/near a point; neither can label a view — a box of the Alps
// holds thousands of names and a map wants the forty that matter, spread over the sheet. This route ranks
// by what a cartographer prints first (viewRank: cities, ranges and the great lakes → markets → summits →
// villages, valleys, passes → … → field names), admits a rank by the width of the box (or r=), and thins
// on a grid so one valley cannot take every slot; within a rank the higher summit wins.
//
// Rows are compact arrays [lon, lat, name, class, elevation_m, row, notes] (row: /toponyms/{row} until the next
// import; notes: published notes on the place, place_notes.go): class s settlement · p summit · a range,
// area, valley, pass · w water · g glacier · r field name (Ried) ·
// o another named object, printed only when it has a note. Read off the in-memory index, one batched
// name lookup. The page's names switch (ne_glyph_hot.go, tn) is the first client. docs/toponyms.md §view.
package main

import (
	"database/sql"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

const (
	toponymViewMax  = 160
	toponymViewCols = 10
	toponymViewRows = 8
)

// toponymViewRank — print order of an f_code (0 first), its class letter; rank < 0 = never on a map.
func toponymViewRank(fcode uint16) (int, string) {
	switch fcode {
	case 7101:
		return 0, "s"
	case 7301, 7201:
		return 0, "a"
	case 7511, 7501:
		return 1, "w"
	case 7401:
		return 1, "g"
	case 7102:
		return 2, "s"
	case 7512:
		return 2, "w"
	case 7202:
		return 2, "a"
	case 7402:
		return 2, "g"
	case 7302:
		return 3, "p"
	case 7103, 7104:
		return 4, "s"
	case 7502:
		return 4, "w"
	case 7203, 7305, 7304:
		return 4, "a"
	case 7513:
		return 5, "w"
	case 7403:
		return 5, "g"
	case 7303, 7204:
		return 5, "a"
	case 7503, 7504, 7521:
		return 6, "w"
	case 7111:
		return 7, "s"
	case 7701:
		return 8, "r"
	}
	return -1, ""
}

// toponymViewDepth — the deepest rank a box this wide (degrees of longitude) prints.
func toponymViewDepth(wDeg float64) int {
	for i, t := range []float64{2.5, 1.2, 0.5, 0.2, 0.08, 0.04, 0.02, 0.008} {
		if wDeg > t {
			return i
		}
	}
	return 8
}

type toponymViewHit struct {
	e    *toponymEntry
	rank int
	cls  string
}

// toponymViewPick — ranked, grid-thinned entries of a box; pure over the index.
// noted (optional): rowid → published notes (place_notes.go); such a name comes first within its rank, and one
// that no map prints otherwise — an object name, a field name — is printed from rank 7 on, because it has a story.
func (idx *toponymIndex) viewPick(b [4]float64, depth, max int, noted ...map[uint32]uint8) []toponymViewHit {
	var nt map[uint32]uint8
	if len(noted) > 0 {
		nt = noted[0]
	}
	less := func(a, c toponymViewHit) bool {
		if a.rank != c.rank {
			return a.rank < c.rank
		}
		if x, y := nt[a.e.rowid] > 0, nt[c.e.rowid] > 0; x != y {
			return x
		}
		if a.e.elev != c.e.elev {
			return a.e.elev > c.e.elev
		}
		return a.e.rowid < c.e.rowid
	}
	const per = 3
	var grid [toponymViewCols * toponymViewRows][]toponymViewHit
	for i := range idx.entries {
		e := &idx.entries[i]
		lon, lat := float64(e.lon), float64(e.lat)
		if lon < b[0] || lon > b[2] || lat < b[1] || lat > b[3] || e.abandoned {
			continue
		}
		rk, cls := toponymViewRank(e.fcode)
		if (rk < 0 || rk > 7) && nt[e.rowid] > 0 {
			if rk = 7; cls == "" {
				cls = "o"
			}
		}
		if rk < 0 || rk > depth {
			continue
		}
		cx := int((lon - b[0]) / (b[2] - b[0]) * toponymViewCols)
		cy := int((lat - b[1]) / (b[3] - b[1]) * toponymViewRows)
		if cx >= toponymViewCols {
			cx = toponymViewCols - 1
		}
		if cy >= toponymViewRows {
			cy = toponymViewRows - 1
		}
		h := toponymViewHit{e, rk, cls}
		g := grid[cy*toponymViewCols+cx]
		// insertion into the cell's best few
		j := len(g)
		for j > 0 && less(h, g[j-1]) {
			j--
		}
		if j >= per {
			continue
		}
		if len(g) < per {
			g = append(g, toponymViewHit{})
		}
		copy(g[j+1:], g[j:])
		g[j] = h
		grid[cy*toponymViewCols+cx] = g
	}
	// first of every cell, then the seconds, … — each round in print order
	var out []toponymViewHit
	for k := 0; k < per && len(out) < max; k++ {
		var round []toponymViewHit
		for _, g := range grid {
			if len(g) > k {
				round = append(round, g[k])
			}
		}
		sort.Slice(round, func(i, j int) bool { return less(round[i], round[j]) })
		out = append(out, round...)
	}
	if len(out) > max {
		out = out[:max]
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].rank < out[j].rank })
	return out
}

// toponymViewNames — the names of picked entries, one batched lookup.
func toponymViewNames(db *sql.DB, ids []uint32) (map[uint32]string, error) {
	names := map[uint32]string{}
	if len(ids) == 0 {
		return names, nil
	}
	var sb strings.Builder
	sb.WriteString("SELECT rowid, name FROM toponyms WHERE rowid IN (")
	for i, id := range ids {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(strconv.FormatUint(uint64(id), 10))
	}
	sb.WriteByte(')')
	rows, err := db.Query(sb.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uint32
		var n string
		if rows.Scan(&id, &n) == nil {
			names[id] = n
		}
	}
	return names, nil
}

// handleToponymView — GET /api/v1/toponyms/view?bbox=w,s,e,n
func handleToponymView(w http.ResponseWriter, r *http.Request) {
	idx, db, _, ready := toponymsSnapshot()
	if !ready {
		toponymsUnavailable(w)
		return
	}
	q := r.URL.Query()
	var b [4]float64
	ps := strings.Split(q.Get("bbox"), ",")
	if len(ps) != 4 {
		apiError(w, "bbox=west,south,east,north (WGS84)", 400)
		return
	}
	for i, p := range ps {
		v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil || v < -180 || v > 180 {
			apiError(w, "bbox=west,south,east,north (WGS84)", 400)
			return
		}
		b[i] = v
	}
	if b[2] <= b[0] || b[3] <= b[1] {
		apiError(w, "bbox: east > west, north > south", 400)
		return
	}
	depth := toponymViewDepth(b[2] - b[0])
	if v, err := strconv.Atoi(q.Get("r")); err == nil && v >= 0 && v <= 8 {
		depth = v
	}
	max := toponymViewMax
	if v, err := strconv.Atoi(q.Get("n")); err == nil && v > 0 && v < max {
		max = v
	}
	noted, topics := placeNoted(), placeNotedTopics()
	hits := idx.viewPick(b, depth, max, noted)
	ids := make([]uint32, len(hits))
	for i, h := range hits {
		ids[i] = h.e.rowid
	}
	names, err := toponymViewNames(db, ids)
	if err != nil {
		apiError(w, err.Error(), 500)
		return
	}
	out := make([][]interface{}, 0, len(hits))
	for _, h := range hits {
		n := names[h.e.rowid]
		if n == "" {
			continue
		}
		out = append(out, []interface{}{round5(float64(h.e.lon)), round5(float64(h.e.lat)), n, h.cls, int(h.e.elev), h.e.rowid, int(noted[h.e.rowid]), int(topics[h.e.rowid])})
	}
	apiResponse(w, r, map[string]interface{}{
		"depth":  depth,
		"fields": []string{"lon", "lat", "name", "class", "elevation_m", "row", "notes", "topics"},
		"names":  out,
	}, Meta{License: toponymLicenseMeta()})
}

func round5(v float64) float64 { return math.Round(v*1e5) / 1e5 }
