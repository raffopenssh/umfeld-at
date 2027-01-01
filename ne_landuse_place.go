package main

// ── the extent of a site, from the live cadastre tiles, in RAM only ───────────
//
// An item says where a plot is by one point. Its outline is read when somebody asks:
// the BEV vector tile (CC BY 4.0) under the point, the parcel that holds the point,
// its pieces in the neighbouring tiles, and the res-12 cells it covers, each with the
// share of it that lies in the plot: u8 in 1/255, the kg_share of the NE rows, by 49 sample points. No outline and no parcel
// number is stored or taken from the sender.
//
// How long the RAM copy lives: a day; for neLUExtKeep it still answers while it is read
// again behind (places_refreshing, not places_pending), and a tile that does not answer
// leaves it in place. It goes earlier when an item at the point is deleted or moved, when
// neLUExtMax or neLUExtCells is reached (the longest unused first), and with a restart:
// then it is read anew, neLUTileGap a tile. A tile that failed is asked again after neLUExtRetry.
//
// For speed a sender may give the cells with a site in the form of the NE reports
// (cells[] ascending res-12 ids, share[] u8 1/255; share absent = whole, then coarser ids are fine): they
// answer at once, and the live extent takes their place as soon as it is read.
//
// "Now" cuts both ways: a plot divided since it was announced resolves to the part that
// holds the point. The caller compares the size with the one announced and says so.
//
// Two workers, neLUTileGap between two tiles, never on a request: a caller waits
// neAreaWait and answers pending with what is still missing.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/paulmach/orb"
	"github.com/paulmach/orb/encoding/mvt"
	"github.com/uber/h3-go/v4"
)

const (
	neLUTileZ     = 16
	neLUTileGap   = 100 * time.Millisecond
	neLUTileMax   = 24 // decoded tiles held
	neLUTileFor   = time.Hour
	neLUTilesPer  = 25 // tiles one parcel may span
	neLUExtFor    = 24 * time.Hour
	neLUExtKeep   = 7 * 24 * time.Hour
	neLUExtRetry  = 10 * time.Minute
	neLUExtMax    = 30_000    // extents held
	neLUExtCells  = 6_000_000 // compacted ids held (8 B each)
	neLUExtentMax = 50_000    // res-12 cells of one site (≈ 15 km²): beyond it the place counts as not exact
	neLUQueueMax  = 5000
)

var (
	neLUTileURL    = "https://kataster.bev.gv.at/tiles/kataster/%d/%d/%d.pbf"
	neLUTileClient = &http.Client{Timeout: 30 * time.Second}
	errNELUNone    = errors.New("no parcel at the point")
)

type neLUPt [2]int32 // 1e-7 degree

func neLUPtOf(lon, lat float64) neLUPt {
	return neLUPt{int32(math.Round(lon * 1e7)), int32(math.Round(lat * 1e7))}
}

type neLUExt struct {
	full  []h3.Cell   // cells wholly inside, compacted
	edge  []neLUShare // the others
	area  float64     // m², by the shares; 0 = no extent
	kg    string      // the plot's, to ask when it was read (ne_landuse_read.go); "" = the sender's cells
	at    time.Time
	tried time.Time // a later reading that failed
	used  time.Time // under neLUPlace.mu only
	retry bool      // the tile did not answer: asked again after neLUExtRetry
}

type neLUShare struct {
	id    h3.Cell
	share uint8 // 1..254
}

func (e *neLUExt) size() int { return len(e.full) + 2*len(e.edge) }

// neLUExtOf — from cells and shares (res 12, or coarser when whole).
func neLUExtOf(cells []h3.Cell, share []uint8) *neLUExt {
	e := &neLUExt{at: time.Now()}
	var full []h3.Cell
	for i, c := range cells {
		p := uint8(255)
		if i < len(share) {
			p = share[i]
		}
		if p == 0 {
			continue
		}
		a, _ := h3.CellAreaM2(c)
		e.area += a * float64(p) / 255
		if p == 255 || c.Resolution() < neCellRes {
			full = append(full, c)
		} else {
			e.edge = append(e.edge, neLUShare{c, p})
		}
	}
	e.full = full
	if len(full) == 0 { // h3.CompactCells panics on an empty list
		return e
	}
	if c, err := h3.CompactCells(full); err == nil {
		e.full = append(make([]h3.Cell, 0, len(c)), c...)
	}
	return e
}

// neLUCellsN — res-12 cells under a compacted id.
func neLUCellsN(c h3.Cell) int {
	n := 1
	for r := c.Resolution(); r < neCellRes; r++ {
		n *= 7
	}
	return n
}

type neLUParcel struct {
	key   string // KG and number, to find the pieces next door; dies with the tile
	in    func(x, y float64) bool
	box   [4]float64
	edges [4]bool // touches the tile's west, north, east, south side
}

type neLUTile struct {
	at time.Time
	p  []neLUParcel
}

type neLUPlaceT struct {
	mu      sync.Mutex
	ext     map[neLUPt]*neLUExt
	nCells  int
	want    map[neLUPt]bool // queued or being read; a forgotten point leaves it and its result is dropped
	queue   []neLUPt
	workers int
	tiles   map[[2]int]*neLUTile
	gapMu   sync.Mutex
	last    time.Time
	fetched int64
	failed  int64
}

var neLUPlace = &neLUPlaceT{}

func (e *neLUExt) fresh() bool {
	if e.retry {
		return time.Since(e.at) < neLUExtRetry
	}
	return time.Since(e.at) < neLUExtFor
}

// get — the extents at hand; the rest is queued. missing = still to come, behind = at
// hand, but older than neLUExtFor.
func (p *neLUPlaceT) get(pts []neLUPt) (out map[neLUPt]*neLUExt, missing, behind int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ext == nil {
		p.ext, p.want, p.tiles = map[neLUPt]*neLUExt{}, map[neLUPt]bool{}, map[[2]int]*neLUTile{}
	}
	out = map[neLUPt]*neLUExt{}
	for _, k := range pts {
		e := p.ext[k]
		if e != nil {
			e.used = time.Now()
		}
		if e != nil && e.fresh() {
			out[k] = e
			continue
		}
		if e != nil && !e.retry && time.Since(e.at) < neLUExtKeep {
			out[k] = e // and read again behind
			behind++
			if time.Since(e.tried) < neLUExtRetry {
				continue
			}
		} else {
			missing++
		}
		if !p.want[k] && len(p.queue) < neLUQueueMax {
			p.want[k] = true
			p.queue = append(p.queue, k)
		}
	}
	for p.workers < 2 && p.workers < len(p.queue) {
		p.workers++
		go p.work()
	}
	return out, missing, behind
}

// wait — get, asked again for up to d.
func (p *neLUPlaceT) wait(ctx context.Context, pts []neLUPt, d time.Duration) (map[neLUPt]*neLUExt, int, int) {
	end := time.Now().Add(d)
	for {
		out, n, behind := p.get(pts)
		if n == 0 || time.Now().After(end) || ctx.Err() != nil {
			return out, n, behind
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (p *neLUPlaceT) work() {
	for {
		p.mu.Lock()
		if len(p.queue) == 0 {
			p.workers--
			p.mu.Unlock()
			return
		}
		k := p.queue[0]
		p.queue = p.queue[1:]
		wanted := p.want[k]
		p.mu.Unlock()
		if !wanted {
			continue
		}
		e := p.resolve(float64(k[0])/1e7, float64(k[1])/1e7)
		p.mu.Lock()
		if p.want[k] { // else: forgotten while it was read
			delete(p.want, k)
			if was := p.ext[k]; was != nil && e.retry && !was.retry && time.Since(was.at) < neLUExtKeep {
				x := *was // readers hold the old one
				x.tried = time.Now()
				e = &x
			}
			p.drop(k)
			p.room(e.size())
			e.used = time.Now()
			p.ext[k] = e
			p.nCells += e.size()
		}
		p.mu.Unlock()
	}
}

// room — for n more ids, held mu: the longest unused go, a tenth at once.
func (p *neLUPlaceT) room(n int) {
	if len(p.ext) < neLUExtMax && p.nCells+n <= neLUExtCells {
		return
	}
	l := make([]neLUPt, 0, len(p.ext))
	for k := range p.ext {
		l = append(l, k)
	}
	sort.Slice(l, func(a, b int) bool { return p.ext[l[a]].used.Before(p.ext[l[b]].used) })
	for _, k := range l {
		if len(p.ext) < neLUExtMax*9/10 && p.nCells+n <= neLUExtCells*9/10 {
			return
		}
		p.drop(k)
	}
}

func (p *neLUPlaceT) drop(k neLUPt) {
	if e := p.ext[k]; e != nil {
		p.nCells -= e.size()
		delete(p.ext, k)
	}
}

// forget — a deleted item's points: extent, queue place, a result under way, and the
// tiles at hand (which would tell where somebody looked).
func (p *neLUPlaceT) forget(pts []neLUPt) {
	p.mu.Lock()
	defer p.mu.Unlock()
	gone := map[neLUPt]bool{}
	for _, k := range pts {
		p.drop(k)
		delete(p.want, k)
		gone[k] = true
	}
	q := make([]neLUPt, 0, len(p.queue))
	for _, k := range p.queue {
		if !gone[k] {
			q = append(q, k)
		}
	}
	p.queue = q
	clear(p.tiles)
}

func (p *neLUPlaceT) resolve(lon, lat float64) *neLUExt {
	cells, share, kg, err := p.cells(lon, lat)
	if err != nil {
		return &neLUExt{at: time.Now(), retry: !errors.Is(err, errNELUNone)}
	}
	e := neLUExtOf(cells, share)
	e.kg = kg
	return e
}

func neLUTileXY(lon, lat float64) (x, y float64) {
	n := float64(int(1) << neLUTileZ)
	return (lon + 180) / 360 * n, (1 - math.Asinh(math.Tan(lat*math.Pi/180))/math.Pi) / 2 * n
}

func (p *neLUPlaceT) cells(lon, lat float64) (out []h3.Cell, share []uint8, kg string, err error) {
	fx, fy := neLUTileXY(lon, lat)
	at := [2]int{int(fx), int(fy)}
	t, err := p.tile(at)
	if err != nil {
		return nil, nil, "", err
	}
	key := ""
	for i := range t.p {
		if q := &t.p[i]; lon >= q.box[0] && lon <= q.box[2] && lat >= q.box[1] && lat <= q.box[3] && q.in(lon, lat) {
			key = q.key
			break
		}
	}
	if key == "" {
		return nil, nil, "", errNELUNone
	}
	var parts []neLUParcel
	seen, todo := map[[2]int]bool{at: true}, [][2]int{at}
	for len(todo) > 0 {
		k := todo[0]
		todo = todo[1:]
		if t, err = p.tile(k); err != nil {
			return nil, nil, "", err
		}
		for i := range t.p {
			q := &t.p[i]
			if q.key != key {
				continue
			}
			parts = append(parts, *q)
			for s, d := range [4][2]int{{-1, 0}, {0, -1}, {1, 0}, {0, 1}} {
				if nb := [2]int{k[0] + d[0], k[1] + d[1]}; q.edges[s] && !seen[nb] {
					if len(seen) >= neLUTilesPer {
						return nil, nil, "", errNELUNone // larger than the bound: no exact extent
					}
					seen[nb] = true
					todo = append(todo, nb)
				}
			}
		}
	}
	c0, err := h3.LatLngToCell(h3.NewLatLng(lat, lon), neCellRes)
	if err != nil {
		return nil, nil, "", errNELUNone
	}
	set := map[uint64]bool{uint64(c0): true}
	py := 14.0 / neChgMetresLat // a cell's centre may lie this far outside and the cell still reach in
	px := py / math.Cos(lat*math.Pi/180)
	for i := range parts {
		q := &parts[i]
		if (q.box[2]-q.box[0])*(q.box[3]-q.box[1])*neChgMetresLat*neChgMetresLat*math.Cos(lat*math.Pi/180) > 8*307*neLUExtentMax {
			return nil, nil, "", errNELUNone
		}
		for _, id := range neBBoxCells(q.box[0]-px, q.box[1]-py, q.box[2]+px, q.box[3]+py) {
			set[id] = true
		}
	}
	for id := range set {
		kids, err := h3.Cell(id).Children(neCellRes + 2)
		if err != nil {
			continue
		}
		n := 0
		for _, k := range kids {
			x, y := neCellCentre(uint64(k))
			for i := range parts {
				if q := &parts[i]; x >= q.box[0] && x <= q.box[2] && y >= q.box[1] && y <= q.box[3] && q.in(x, y) {
					n++
					break
				}
			}
		}
		if n == 0 && id == uint64(c0) {
			n = 1
		}
		if n > 0 {
			out = append(out, h3.Cell(id))
			share = append(share, uint8(max(1, math.Round(255*float64(n)/float64(len(kids))))))
		}
	}
	if len(out) > neLUExtentMax {
		return nil, nil, "", errNELUNone
	}
	return out, share, neLUKGOf(key), nil
}

func (p *neLUPlaceT) tile(k [2]int) (*neLUTile, error) {
	p.mu.Lock()
	t := p.tiles[k]
	p.mu.Unlock()
	if t != nil && time.Since(t.at) < neLUTileFor {
		return t, nil
	}
	p.gapMu.Lock()
	time.Sleep(time.Until(p.last.Add(neLUTileGap)))
	p.last = time.Now()
	p.gapMu.Unlock()
	t, err := neLUTileRead(k)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.fetched++
	if err != nil {
		p.failed++
		return nil, err
	}
	for len(p.tiles) >= neLUTileMax {
		var old [2]int
		var o *neLUTile
		for q, v := range p.tiles {
			if o == nil || v.at.Before(o.at) {
				old, o = q, v
			}
		}
		delete(p.tiles, old)
	}
	p.tiles[k] = t
	return t, nil
}

func neLUTileRead(k [2]int) (*neLUTile, error) {
	req, err := http.NewRequest("GET", fmt.Sprintf(neLUTileURL, neLUTileZ, k[0], k[1]), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "umfeld-at/place (+"+publicURL()+")")
	resp, err := neLUTileClient.Do(req)
	if err != nil {
		return nil, errors.New("tile not read") // the error text would name the place
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 || resp.StatusCode == 204 {
		return &neLUTile{at: time.Now()}, nil
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("tile: HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, errors.New("tile not read")
	}
	return neLUTileParse(b, k)
}

func neLUTileParse(b []byte, k [2]int) (*neLUTile, error) {
	un := mvt.Unmarshal
	if len(b) > 2 && b[0] == 0x1f && b[1] == 0x8b {
		un = mvt.UnmarshalGzipped
	}
	ls, err := un(b)
	if err != nil {
		return nil, errors.New("tile not understood")
	}
	t := &neLUTile{at: time.Now()}
	n := float64(int(1) << neLUTileZ)
	for _, l := range ls {
		if l.Name != "gst" || l.Extent == 0 {
			continue
		}
		ext := float64(l.Extent)
		for _, f := range l.Features {
			var polys []orb.Polygon
			switch g := f.Geometry.(type) {
			case orb.Polygon:
				polys = []orb.Polygon{g}
			case orb.MultiPolygon:
				polys = g
			default:
				continue
			}
			q := neLUParcel{key: fmt.Sprint(f.Properties["kg"], "/", f.Properties["gnr"]), box: [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}}
			var rings [][][2]float64
			for _, pg := range polys {
				for _, r := range pg {
					ring := make([][2]float64, len(r))
					for i, v := range r {
						q.edges[0] = q.edges[0] || v[0] <= 0
						q.edges[1] = q.edges[1] || v[1] <= 0
						q.edges[2] = q.edges[2] || v[0] >= ext
						q.edges[3] = q.edges[3] || v[1] >= ext
						lon := (float64(k[0])+v[0]/ext)/n*360 - 180
						lat := math.Atan(math.Sinh(math.Pi*(1-2*(float64(k[1])+v[1]/ext)/n))) * 180 / math.Pi
						ring[i] = [2]float64{lon, lat}
						q.box = [4]float64{min(q.box[0], lon), min(q.box[1], lat), max(q.box[2], lon), max(q.box[3], lat)}
					}
					rings = append(rings, ring)
				}
			}
			if len(rings) > 0 {
				q.in = neRingsIn(rings)
				t.p = append(t.p, q)
			}
		}
	}
	return t, nil
}

func (p *neLUPlaceT) stats() map[string]interface{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	return map[string]interface{}{"extents": len(p.ext), "max_extents": neLUExtMax, "cells": p.nCells, "bytes": len(p.ext)*240 + p.nCells*8, "queued": len(p.queue), "tiles": len(p.tiles), "max_tiles": neLUTileMax, "tiles_read": p.fetched, "tiles_failed": p.failed}
}
