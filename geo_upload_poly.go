// geo_upload_poly.go — an uploaded set (polygons, lines, points; WGS 84) → ONE area as
// even-odd rings, the shape every consumer of an outline works on (veil, cell membership,
// unit stats).
//
//	polygons          kept (rings cleaned)
//	lines             joined end to end where their ends meet (≤ 1 m); a line that closes —
//	                  exactly, or a walked track that ends within 2 % of its length (≤ 50 m)
//	                  of its start — is the area it encloses; an open line is a 10 m corridor
//	points            a 10 m disc
//	overlapping parts merged (polyclip, per cluster of touching boxes, under a deadline) —
//	                  even-odd would otherwise cut the overlap out
//	detail            Douglas–Peucker at 0.5 m, coarser only when the outline would exceed
//	                  guMaxVerts
//
// Work happens in a local metric frame (equirectangular around the box centre: exact enough
// for metres over a country the size of Austria's parts, and the result is rounded to 1e-7°).
package main

import (
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/ctessum/polyclip-go"
)

const (
	guBufM       = 10.0  // corridor half-width / disc radius
	guSimplifyM  = 0.5   // outline tolerance
	guMaxVerts   = 12000 // vertices of the stored outline
	guMaxPieces  = 5000  // separate parts
	guMaxCapsule = 4000  // line segments turned into corridors
	guUnionVerts = 40000 // vertices handed to one merge
	guUnionTime  = 8 * time.Second
)

// guArea — the stored result.
type guArea struct {
	Rings [][]guPt
	BBox  [4]float64
	Ha    float64
	Parts int
	Note  string
}

var guUnionSem = make(chan struct{}, 2)

type guFrame struct{ lon0, lat0, kx, ky float64 }

func (f guFrame) to(p guPt) guPt { return guPt{(p[0] - f.lon0) * f.kx, (p[1] - f.lat0) * f.ky} }
func (f guFrame) from(p guPt) guPt {
	return guPt{math.Round((p[0]/f.kx+f.lon0)*1e7) / 1e7, math.Round((p[1]/f.ky+f.lat0)*1e7) / 1e7}
}

func guRingArea(r []guPt) float64 {
	a := 0.0
	for i, j := 0, len(r)-1; i < len(r); j, i = i, i+1 {
		a += (r[j][0] - r[i][0]) * (r[j][1] + r[i][1])
	}
	return a / 2
}

func guInRing(r []guPt, x, y float64) bool {
	in := false
	for i, j := 0, len(r)-1; i < len(r); j, i = i, i+1 {
		if (r[i][1] > y) != (r[j][1] > y) && x < (r[j][0]-r[i][0])*(y-r[i][1])/(r[j][1]-r[i][1])+r[i][0] {
			in = !in
		}
	}
	return in
}

// guEOArea — area of a ring set under the even-odd rule (a ring nested an odd number of
// times is a hole).
func guEOArea(rings [][]guPt) float64 {
	sum := 0.0
	for i, r := range rings {
		depth := 0
		for j, o := range rings {
			if i != j && guInRing(o, r[0][0], r[0][1]) {
				depth++
			}
		}
		a := math.Abs(guRingArea(r))
		if depth%2 == 1 {
			a = -a
		}
		sum += a
	}
	return sum
}

// guClean — a metric ring without repeats, mm-rounded, open (no closing copy); nil when it
// encloses nothing.
func guClean(r []guPt) []guPt {
	out := make([]guPt, 0, len(r))
	for _, p := range r {
		p = guPt{math.Round(p[0]*1000) / 1000, math.Round(p[1]*1000) / 1000}
		if n := len(out); n > 0 && out[n-1] == p {
			continue
		}
		out = append(out, p)
	}
	for len(out) > 1 && out[0] == out[len(out)-1] {
		out = out[:len(out)-1]
	}
	if len(out) < 3 || math.Abs(guRingArea(out)) < 0.25 {
		return nil
	}
	return out
}

// guDP — Douglas–Peucker on an open polyline (iterative).
func guDP(l []guPt, tol float64) []guPt {
	if len(l) < 3 {
		return l
	}
	keep := make([]bool, len(l))
	keep[0], keep[len(l)-1] = true, true
	stack := [][2]int{{0, len(l) - 1}}
	for len(stack) > 0 {
		a, b := stack[len(stack)-1][0], stack[len(stack)-1][1]
		stack = stack[:len(stack)-1]
		if b-a < 2 {
			continue
		}
		ax, ay, dx, dy := l[a][0], l[a][1], l[b][0]-l[a][0], l[b][1]-l[a][1]
		d2 := dx*dx + dy*dy
		best, bi := -1.0, -1
		for i := a + 1; i < b; i++ {
			px, py := l[i][0]-ax, l[i][1]-ay
			var d float64
			if d2 == 0 {
				d = px*px + py*py
			} else {
				t := math.Max(0, math.Min(1, (px*dx+py*dy)/d2))
				ex, ey := px-t*dx, py-t*dy
				d = ex*ex + ey*ey
			}
			if d > best {
				best, bi = d, i
			}
		}
		if best > tol*tol {
			keep[bi] = true
			stack = append(stack, [2]int{a, bi}, [2]int{bi, b})
		}
	}
	out := make([]guPt, 0, len(l))
	for i, k := range keep {
		if k {
			out = append(out, l[i])
		}
	}
	return out
}

// guDPRing — a ring: split at the vertex farthest from the first, simplify both halves.
func guDPRing(r []guPt, tol float64) []guPt {
	if len(r) < 5 {
		return r
	}
	far, fd := 0, -1.0
	for i, p := range r {
		if d := (p[0]-r[0][0])*(p[0]-r[0][0]) + (p[1]-r[0][1])*(p[1]-r[0][1]); d > fd {
			far, fd = i, d
		}
	}
	a := guDP(r[:far+1], tol)
	b := guDP(append(append([]guPt{}, r[far:]...), r[0]), tol)
	out := append(a[:len(a):len(a)], b[1:len(b)-1]...)
	if len(out) < 3 {
		return nil
	}
	return out
}

func guCapsule(a, b guPt, r float64) []guPt {
	dx, dy := b[0]-a[0], b[1]-a[1]
	ang := math.Atan2(dy, dx)
	const n = 6
	out := make([]guPt, 0, 2*n+2)
	for i := 0; i <= n; i++ {
		t := ang - math.Pi/2 + math.Pi*float64(i)/n
		out = append(out, guPt{b[0] + r*math.Cos(t), b[1] + r*math.Sin(t)})
	}
	for i := 0; i <= n; i++ {
		t := ang + math.Pi/2 + math.Pi*float64(i)/n
		out = append(out, guPt{a[0] + r*math.Cos(t), a[1] + r*math.Sin(t)})
	}
	return out
}

func guDisc(c guPt, r float64) []guPt {
	const n = 16
	out := make([]guPt, n)
	for i := range out {
		t := 2 * math.Pi * float64(i) / n
		out[i] = guPt{c[0] + r*math.Cos(t), c[1] + r*math.Sin(t)}
	}
	return out
}

// guJoin — lines whose ends meet (same millimetre-rounded metre cell) become one line.
func guJoin(lines [][]guPt) [][]guPt {
	if len(lines) < 2 || len(lines) > 20000 {
		return lines
	}
	type key [2]int64
	k := func(p guPt) key { return key{int64(math.Round(p[0])), int64(math.Round(p[1]))} }
	ends := map[key][]int{}
	for i, l := range lines {
		ends[k(l[0])] = append(ends[k(l[0])], i)
		ends[k(l[len(l)-1])] = append(ends[k(l[len(l)-1])], i)
	}
	used := make([]bool, len(lines))
	next := func(p guPt) (int, bool) {
		for _, i := range ends[k(p)] {
			if !used[i] {
				return i, k(lines[i][0]) != k(p)
			}
		}
		return -1, false
	}
	rev := func(l []guPt) []guPt {
		o := make([]guPt, len(l))
		for i, p := range l {
			o[len(l)-1-i] = p
		}
		return o
	}
	var out [][]guPt
	for i := range lines {
		if used[i] {
			continue
		}
		used[i] = true
		cur := append([]guPt{}, lines[i]...)
		for k(cur[0]) != k(cur[len(cur)-1]) {
			j, r := next(cur[len(cur)-1])
			if j < 0 {
				break
			}
			used[j] = true
			l := lines[j]
			if r {
				l = rev(l)
			}
			cur = append(cur, l[1:]...)
		}
		for k(cur[0]) != k(cur[len(cur)-1]) {
			j, r := next(cur[0])
			if j < 0 {
				break
			}
			used[j] = true
			l := lines[j]
			if !r {
				l = rev(l)
			}
			cur = append(append([]guPt{}, l[:len(l)-1]...), cur...)
		}
		out = append(out, cur)
	}
	return out
}

func guLineLen(l []guPt) float64 {
	d := 0.0
	for i := 1; i < len(l); i++ {
		d += math.Hypot(l[i][0]-l[i-1][0], l[i][1]-l[i-1][1])
	}
	return d
}

type guPiece struct {
	rings [][]guPt
	box   [4]float64
}

func guBox(rings [][]guPt) [4]float64 {
	b := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, r := range rings {
		for _, p := range r {
			b[0], b[1], b[2], b[3] = math.Min(b[0], p[0]), math.Min(b[1], p[1]), math.Max(b[2], p[0]), math.Max(b[3], p[1])
		}
	}
	return b
}

func guToClip(rings [][]guPt) polyclip.Polygon {
	out := make(polyclip.Polygon, 0, len(rings))
	for _, r := range rings {
		c := make(polyclip.Contour, len(r))
		for i, p := range r {
			c[i] = polyclip.Point{X: p[0], Y: p[1]}
		}
		out = append(out, c)
	}
	return out
}

// guUnion — the pieces of one cluster merged; error when the merge fails its checks.
func guUnion(ps []guPiece) (rings [][]guPt, err error) {
	nv, maxA, sumA := 0, 0.0, 0.0
	polys := make([]polyclip.Polygon, len(ps))
	for i, p := range ps {
		for _, r := range p.rings {
			nv += len(r)
		}
		a := guEOArea(p.rings)
		maxA, sumA = math.Max(maxA, a), sumA+a
		polys[i] = guToClip(p.rings)
	}
	if nv > guUnionVerts {
		return nil, guE(422, "overlapping parts with too much detail to merge (%d vertices) — dissolve the layer first", nv)
	}
	select {
	case guUnionSem <- struct{}{}:
	case <-time.After(5 * time.Second):
		return nil, guE(503, "busy merging other uploads — try again in a moment")
	}
	type res struct {
		p  polyclip.Polygon
		ok bool
	}
	ch := make(chan res, 1)
	go func() {
		defer func() { <-guUnionSem }()
		defer func() {
			if recover() != nil {
				ch <- res{}
			}
		}()
		for len(polys) > 1 { // pairwise rounds: every merge sees inputs of similar size
			var nx []polyclip.Polygon
			for i := 0; i+1 < len(polys); i += 2 {
				nx = append(nx, polys[i].Construct(polyclip.UNION, polys[i+1]))
			}
			if len(polys)%2 == 1 {
				nx = append(nx, polys[len(polys)-1])
			}
			polys = nx
		}
		ch <- res{polys[0], true}
	}()
	var r res
	select {
	case r = <-ch:
	case <-time.After(guUnionTime):
	}
	fail := guE(422, "the overlapping parts could not be merged — dissolve the layer into one polygon first")
	if !r.ok {
		return nil, fail
	}
	for _, c := range r.p {
		ring := make([]guPt, len(c))
		for i, p := range c {
			ring[i] = guPt{p.X, p.Y}
		}
		if ring = guClean(ring); ring != nil {
			rings = append(rings, ring)
		}
	}
	if len(rings) == 0 {
		return nil, fail
	}
	if a := guEOArea(rings); a < maxA*0.98-1 || a > sumA*1.02+1 {
		return nil, fail
	}
	return rings, nil
}

// guBuild — the set (WGS 84) → the area.
func guBuild(s *guSet) (*guArea, error) {
	b := s.bbox()
	if b[2] < guAT[0] || b[0] > guAT[2] || b[3] < guAT[1] || b[1] > guAT[3] {
		return nil, guE(422, "the geometry lies outside Austria (%.3f, %.3f) — this map covers Austria only", (b[0]+b[2])/2, (b[1]+b[3])/2)
	}
	if !guInBox(guATWide, b[0], b[1]) || !guInBox(guATWide, b[2], b[3]) {
		return nil, guE(422, "the geometry reaches far beyond Austria — cut it to the part inside first")
	}
	lat0 := (b[1] + b[3]) / 2
	fr := guFrame{(b[0] + b[2]) / 2, lat0, 111320 * math.Cos(lat0*math.Pi/180), 110574}
	conv := func(l []guPt) []guPt {
		o := make([]guPt, len(l))
		for i, p := range l {
			o[i] = fr.to(p)
		}
		return o
	}
	var pieces []guPiece
	add := func(rings [][]guPt) {
		var keep [][]guPt
		for _, r := range rings {
			if c := guClean(r); c != nil {
				keep = append(keep, c)
			}
		}
		if len(keep) > 0 {
			pieces = append(pieces, guPiece{keep, guBox(keep)})
		}
	}
	for _, pl := range s.polys {
		rs := make([][]guPt, len(pl))
		for i, r := range pl {
			rs[i] = conv(r)
		}
		add(rs)
	}
	var notes []string
	var lines [][]guPt
	for _, l := range s.lines {
		lines = append(lines, conv(l))
	}
	closed, corridors, caps := 0, 0, 0
	var buf []guPiece
	for _, l := range guJoin(lines) {
		gap := math.Hypot(l[0][0]-l[len(l)-1][0], l[0][1]-l[len(l)-1][1])
		if n := guLineLen(l); len(l) >= 4 && (gap <= 1 || (gap <= 50 && gap <= 0.02*n)) {
			if c := guClean(l); c != nil {
				pieces = append(pieces, guPiece{[][]guPt{c}, guBox([][]guPt{c})})
				closed++
				continue
			}
		}
		l = guDP(l, 1)
		corridors++
		for i := 1; i < len(l); i++ {
			if l[i] == l[i-1] {
				continue
			}
			if caps++; caps > guMaxCapsule {
				return nil, guE(422, "open lines with too many segments to turn into a corridor — upload polygons, or lines that close")
			}
			c := [][]guPt{guCapsule(l[i-1], l[i], guBufM)}
			buf = append(buf, guPiece{c, guBox(c)})
		}
	}
	if len(s.points) > guMaxCapsule {
		return nil, guE(422, "too many points (%d) — upload the area they mark as a polygon", len(s.points))
	}
	for _, p := range s.points {
		c := [][]guPt{guDisc(fr.to(p), guBufM)}
		buf = append(buf, guPiece{c, guBox(c)})
	}
	if closed > 0 {
		notes = append(notes, plural(closed, "closed line")+" read as area")
	}
	if corridors > 0 {
		notes = append(notes, plural(corridors, "open line")+" widened to a 20 m corridor")
	}
	if len(s.points) > 0 {
		notes = append(notes, plural(len(s.points), "point")+" drawn as 10 m discs")
	}
	pieces = append(pieces, buf...)
	if len(pieces) == 0 {
		return nil, guE(422, "the geometry encloses no area")
	}
	if len(pieces) > guMaxPieces {
		return nil, guE(422, "too many separate parts (%d) — dissolve or select first", len(pieces))
	}
	// clusters of pieces whose boxes touch (sweep over x, union-find)
	par := make([]int, len(pieces))
	for i := range par {
		par[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		for par[i] != i {
			par[i] = par[par[i]]
			i = par[i]
		}
		return i
	}
	order := make([]int, len(pieces))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool { return pieces[order[a]].box[0] < pieces[order[b]].box[0] })
	for oi, i := range order {
		bi := pieces[i].box
		for _, j := range order[oi+1:] {
			bj := pieces[j].box
			if bj[0] > bi[2] {
				break
			}
			if bj[1] <= bi[3] && bj[3] >= bi[1] {
				par[find(i)] = find(j)
			}
		}
	}
	groups := map[int][]guPiece{}
	var roots []int
	for i, p := range pieces {
		r := find(i)
		if _, ok := groups[r]; !ok {
			roots = append(roots, r)
		}
		groups[r] = append(groups[r], p)
	}
	var rings [][]guPt
	for _, r := range roots {
		g := groups[r]
		if len(g) == 1 {
			rings = append(rings, g[0].rings...)
			continue
		}
		u, err := guUnion(g)
		if err != nil {
			return nil, err
		}
		rings = append(rings, u...)
	}
	// detail
	tol := guSimplifyM
	var out [][]guPt
	for it := 0; ; it++ {
		out = out[:0]
		n := 0
		for _, r := range rings {
			if q := guClean(guDPRing(r, tol)); q != nil {
				out = append(out, q)
				n += len(q) + 1
			}
		}
		if n <= guMaxVerts {
			break
		}
		if it >= 12 {
			return nil, guE(422, "the outline is too detailed (%d vertices after simplifying) — generalise it first", n)
		}
		tol *= 2
	}
	if len(out) == 0 {
		return nil, guE(422, "the geometry encloses no area")
	}
	if tol > guSimplifyM {
		notes = append(notes, "outline simplified to "+strconv.FormatFloat(tol, 'f', -1, 64)+" m")
	}
	a := &guArea{Parts: len(roots), Ha: math.Round(guEOArea(out)/100) / 100}
	a.BBox = [4]float64{180, 90, -180, -90}
	for _, r := range out {
		ll := make([]guPt, len(r)+1)
		for i, p := range r {
			q := fr.from(p)
			ll[i] = q
			a.BBox[0], a.BBox[1], a.BBox[2], a.BBox[3] = math.Min(a.BBox[0], q[0]), math.Min(a.BBox[1], q[1]), math.Max(a.BBox[2], q[0]), math.Max(a.BBox[3], q[1])
		}
		ll[len(r)] = ll[0]
		a.Rings = append(a.Rings, ll)
	}
	for i, n := range notes {
		if i > 0 {
			a.Note += " · "
		}
		a.Note += n
	}
	return a, nil
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return strconv.Itoa(n) + " " + w + "s"
}
