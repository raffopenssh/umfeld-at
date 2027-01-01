// ne_tree_mosaic.go — the height mosaic (docs/ne-height-mosaic.md): do tall and short
// trees stand side by side, or are neighbours equally tall? The observed-layer peer
// measures it (height difference between trees < 8 m apart over the height variance of
// the stand, ~8 ha); the comparison with what is USUAL there is made here.
//
// It describes structure. It is never an age, a naturalness or a quality.
//
//	usual    median log2(mosaic) at that altitude and stand height (neHMUsual)
//	mix      mosaic in % of the usual value: 100 = usual, 50 = half, 200 = double
//	tall     stand height less the median stand height at that altitude (neHMUsualH)
//
// ONE pair of tables for every zoom, and only the server has it: tiles, filter columns,
// cards and exports all read neHMRow, so no two of them can disagree.
//
// Sources: three national tables (res 8, 9, 10), one conditional GET each per
// neHMEvery, folded with the altitude into one file mapped read-only (no heap); and
// res-11 cells (~50 m) per 0.1° block, fetched when a reader looks (LRU + tile disk
// store). A cell without a row has NO VALUE and is drawn by nobody; 0.00 is a value.
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/uber/h3-go/v4"
)

// ── what is usual ────────────────────────────────────────────────────────────

const (
	neHMModel  = "hm-1"
	neHMFloor  = 0.02 // the comparison reads max(mosaic, this)
	neHMElev0  = 200.0
	neHMElevD  = 200.0
	neHMStand0 = 7.5
	neHMStandD = 2.5
	neHMUnk    = 65535 // mix: no value
	neHMAlike  = -0.4  // log2 against usual: below = neighbours more alike than usual
	neHMMixed  = 0.4
	neHMFar    = 1.0 // half / double the usual value: about the outer tenths of Austria
)

// neHMMed — median log2(max(mosaic, 0.02)) ×100 by altitude (rows, 200…2200 m) and stand
// height (columns, 7.5…45 m), from the 2.45 M res-10 cells of Austria with share ≥ 0.25
// (table gen 6625f1fa). Nodes with fewer than 60 cells take the nearest height at that altitude.
var neHMMed = [11][16]int16{
	{-75, -110, -145, -170, -195, -225, -254, -290, -320, -340, -350, -375, -395, -409, -409, -409},
	{-100, -114, -150, -220, -240, -260, -290, -315, -340, -355, -370, -375, -380, -380, -370, -370},
	{-245, -245, -245, -254, -270, -270, -280, -290, -310, -330, -345, -360, -375, -385, -390, -375},
	{-265, -265, -265, -275, -270, -268, -270, -285, -305, -325, -340, -355, -370, -380, -390, -405},
	{-185, -185, -235, -260, -254, -254, -260, -275, -295, -315, -335, -350, -365, -380, -390, -390},
	{-190, -190, -220, -245, -250, -245, -245, -265, -290, -310, -325, -340, -350, -360, -370, -370},
	{-233, -233, -233, -250, -240, -229, -235, -254, -280, -295, -305, -315, -325, -330, -330, -330},
	{-200, -200, -200, -204, -190, -185, -200, -225, -245, -260, -275, -285, -290, -285, -285, -285},
	{-165, -165, -165, -160, -160, -165, -185, -204, -225, -235, -245, -254, -270, -270, -270, -270},
	{-162, -162, -162, -155, -165, -175, -190, -200, -210, -220, -225, -225, -225, -225, -225, -225},
	{-180, -180, -180, -180, -185, -190, -190, -229, -240, -240, -240, -240, -240, -240, -240, -240},
}

// neHMStandMed — median stand height ×100 m at the same altitudes.
var neHMStandMed = [11]int16{2350, 2900, 3075, 3125, 3100, 3000, 2850, 2725, 2550, 2375, 2025}

func neHMNode(v, v0, d float64, n int) (int, float64) {
	t := math.Max(0, math.Min((v-v0)/d, float64(n-1)))
	i := min(int(t), n-2)
	return i, t - float64(i)
}

// neHMUsual — the usual log2(mosaic) at an altitude and stand height, bilinear: no altitude lines.
func neHMUsual(elev, stand float64) float64 {
	i, a := neHMNode(elev, neHMElev0, neHMElevD, len(neHMMed))
	j, b := neHMNode(stand, neHMStand0, neHMStandD, len(neHMMed[0]))
	at := func(i, j int) float64 { return float64(neHMMed[i][j]) / 100 }
	return (at(i, j)*(1-a)+at(i+1, j)*a)*(1-b) + (at(i, j+1)*(1-a)+at(i+1, j+1)*a)*b
}

// neHMUsualH — the usual stand height (m) at an altitude.
func neHMUsualH(elev float64) float64 {
	i, a := neHMNode(elev, neHMElev0, neHMElevD, len(neHMStandMed))
	return (float64(neHMStandMed[i])*(1-a) + float64(neHMStandMed[i+1])*a) / 100
}

// neHMRow — one hexagon as measured. ok = it has a value.
type neHMRow struct {
	ok    bool
	lg    float64 // log2(max(mosaic, 0.02))
	mos   float64
	stand float64 // m
	share float64 // of its res-11 children with a value (1 at res 11)
	year  int     // newest flight, 0 = unknown
	elev  float64 // m, NaN = unknown: no comparison

	folded  bool // coarser than res 8: the mean of the children's comparisons, not a comparison of their means
	foldDev float64
}

func (r *neHMRow) known() bool { return r.ok && !math.IsNaN(r.elev) }

// dev — log2 against usual (+1 = twice as mixed as usual); tall — m against the usual stand height there.
func (r *neHMRow) dev() float64 {
	if r.folded {
		return r.foldDev
	}
	return r.lg - neHMUsual(r.elev, r.stand)
}
func (r *neHMRow) tall() float64 { return r.stand - neHMUsualH(r.elev) }

// mix — the mosaic in % of the usual value; neHMUnk without one.
func (r *neHMRow) mix() int {
	if !r.known() {
		return neHMUnk
	}
	return neHMPct(r.dev())
}

func neHMPct(dev float64) int { return min(int(math.Round(100*math.Exp2(dev))), 9999) }

// neHMClass — 0 much more alike · 1 more alike · 2 usual · 3 more mixed · 4 much more mixed.
func neHMClass(dev float64) int {
	switch {
	case dev <= -neHMFar:
		return 0
	case dev < neHMAlike:
		return 1
	case dev <= neHMMixed:
		return 2
	case dev < neHMFar:
		return 3
	}
	return 4
}

var neHMClassLabels = [5]string{"neighbours much more alike than usual", "neighbours more alike than usual", "usual", "neighbours more mixed than usual", "neighbours much more mixed than usual"}

const neHMWhat = "Height mosaic shows whether tall and short trees stand side by side or neighbours are equally tall. It describes the structure of a forest, not its age."
const neHMSurvey = "It depends on how the trees were detected: a sharp straight edge, above all in and southwest of the Wienerwald and near Wiener Neustadt, is probably the border of two survey flights."
const neHMLow = "A low value does not mean a uniform forest: separate blocks of different height read low too."

// ── the national tables ──────────────────────────────────────────────────────
//
//	"NHM1" | u32 header_len | header JSON | pad to 8 |
//	per level (res 10, 9, 8): n × u64 ids ascending | n × u16 altitude m (65535 unknown) |
//	  n × i8 log2 ×0.05 | n × u8 stand ×0.25 m | n × u8 share/254 | n × u8 year−2000 (0 unknown) | pad to 8

const (
	neHMMagic    = "NHM1"
	neHMEvery    = 3 * time.Hour
	neHMMaxBody  = 128 << 20
	neHMElevMiss = 200 // one row in this many may lack an altitude before the sample is fetched again
)

type neHMNatHdr struct {
	Gen   string    `json:"gen"`
	ETag  [3]string `json:"etag"`
	Built string    `json:"built_at"`
	Elev  string    `json:"elev_gen"`
	N     [3]int    `json:"n"` // rows at res 10, 9, 8
}

type neHMNat struct {
	neHMNatHdr
	data []byte // the mapped file
	lv   [3]neHMLevel
}

type neHMLevel struct {
	n                          int
	ids, el, lg, st, share, yr []byte
}

var neHMState struct {
	cur             atomic.Pointer[neHMNat]
	mu              sync.Mutex
	checked, loaded time.Time
	err             string
	fetches, elevs  int
	bytes           int64
	poke            chan struct{}
}

func init() { neHMState.poke = make(chan struct{}, 1) }

// var: tests point them at a stub
var neHMBase = func() string { return peers().ObsAPI + "/api/v1/trees/mosaic" }
var neHMElevURL = func() string { return peers().ObsAPI + "/api/v1/cells/sample?res=10&format=bin&fields=elev_m" }

func neHMPath() string { return filepath.Join(nePMTDir, "nat_mosaic.bin") }

func neHMGet() *neHMNat { return neHMState.cur.Load() }

// neHMKey — what a picture or figure that reads the mosaic is keyed on besides its own state.
func neHMKey() string {
	if t := neHMGet(); t != nil {
		return "~m" + neHMModel + t.Gen[:min(len(t.Gen), 10)]
	}
	return "~m-"
}

func (l *neHMLevel) id(q int) uint64 { return binary.LittleEndian.Uint64(l.ids[8*q:]) }

func (l *neHMLevel) find(id uint64) int {
	q := sort.Search(l.n, func(i int) bool { return l.id(i) >= id })
	if q == l.n || l.id(q) != id {
		return -1
	}
	return q
}

// under — the rows [a, b) of a res-10 level that lie under hexagon id of resolution res (children are contiguous).
func (l *neHMLevel) under(id uint64, res int) (a, b int) {
	lo := id&^(uint64(15)<<52) | 10<<52
	hi := lo
	for r := res + 1; r <= 10; r++ {
		s := uint(3 * (15 - r))
		lo &^= 7 << s
		hi = hi&^(7<<s) | 6<<s
	}
	a = sort.Search(l.n, func(i int) bool { return l.id(i) >= lo })
	b = a + sort.Search(l.n-a, func(i int) bool { return l.id(a+i) > hi })
	return
}

func (l *neHMLevel) row(q int) neHMRow {
	if q < 0 {
		return neHMRow{elev: math.NaN()}
	}
	r := neHMRow{ok: true, lg: float64(int8(l.lg[q])) * 0.05, stand: float64(l.st[q]) / 4, share: math.Min(float64(l.share[q])/254, 1), elev: math.NaN()}
	if e := binary.LittleEndian.Uint16(l.el[2*q:]); e != 65535 {
		r.elev = float64(e)
	}
	r.mos = math.Exp2(r.lg)
	if y := int(l.yr[q]); y > 0 && y < 255 {
		r.year = 2000 + y
	}
	return r
}

// at — the row of hexagon id at res 8, 9 or 10.
func (t *neHMNat) at(id uint64) neHMRow {
	res := neCellRes0(id)
	if t == nil || res < 8 || res > 10 {
		return neHMRow{elev: math.NaN()}
	}
	l := &t.lv[10-res]
	return l.row(l.find(id))
}

func neHMLevelBytes(n int) int { return (14*n + 7) &^ 7 }

func neHMNatOpen(path string) (*neHMNat, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() < 16 {
		return nil, errors.New("short file")
	}
	data, err := syscall.Mmap(int(f.Fd()), 0, int(st.Size()), syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		return nil, err
	}
	t := &neHMNat{data: data}
	bad := func(m string) (*neHMNat, error) { syscall.Munmap(data); return nil, errors.New(m) }
	hl := int(binary.LittleEndian.Uint32(data[4:]))
	if string(data[:4]) != neHMMagic || hl <= 0 || 8+hl > len(data) || json.Unmarshal(data[8:8+hl], &t.neHMNatHdr) != nil {
		return bad("header")
	}
	o := (8 + hl + 7) &^ 7
	for i, n := range t.N {
		if n < 0 || o+neHMLevelBytes(n) > len(data) {
			return bad("length")
		}
		l := &t.lv[i]
		l.n = n
		p := o
		cut := func(sz int) []byte { b := data[p : p+sz*n : p+sz*n]; p += sz * n; return b }
		l.ids, l.el, l.lg, l.st, l.share, l.yr = cut(8), cut(2), cut(1), cut(1), cut(1), cut(1)
		o += neHMLevelBytes(n)
	}
	if o != len(data) {
		return bad("length")
	}
	return t, nil
}

// neHMTable — one NEX1 body of the peer: ids and the columns asked for, by name.
type neHMTable struct {
	Kind   string `json:"kind"`
	N      int    `json:"n"`
	Res    int    `json:"res"`
	Gen    string `json:"gen"`
	Built  string `json:"built_at"`
	IDs    string `json:"ids"`
	ColsIn []struct {
		Name  string  `json:"name"`
		Dtype string  `json:"dtype"`
		Bytes int     `json:"bytes"`
		Scale float64 `json:"scale"`
	} `json:"columns"`
	ids  []uint64
	cols map[string][]byte
}

// neHMParse — want: column → "dtype@scale"; anything else in its place is refused, never read as something it is not.
func neHMParse(body []byte, want map[string]string) (*neHMTable, error) {
	if len(body) < 8 || string(body[:4]) != "NEX1" {
		return nil, errors.New("not NEX1")
	}
	hl := int(binary.LittleEndian.Uint32(body[4:]))
	if hl <= 0 || 8+hl > len(body) {
		return nil, errors.New("header length")
	}
	t := &neHMTable{cols: map[string][]byte{}}
	if err := json.Unmarshal(body[8:8+hl], t); err != nil {
		return nil, err
	}
	o := 8 + hl
	for _, c := range t.ColsIn {
		if c.Bytes < 0 || o+c.Bytes > len(body) {
			return nil, errors.New("column beyond body")
		}
		seg := body[o : o+c.Bytes]
		o += c.Bytes
		if c.Name == "id" {
			if c.Dtype != "u64" || c.Bytes != 8*t.N {
				return nil, errors.New("ids")
			}
			t.ids = make([]uint64, t.N)
			var id uint64
			for k := range t.ids {
				v := binary.LittleEndian.Uint64(seg[8*k:])
				if t.IDs == "delta_u64" {
					id += v
				} else {
					id = v
				}
				if k > 0 && id <= t.ids[k-1] {
					return nil, errors.New("ids not ascending")
				}
				t.ids[k] = id
			}
			continue
		}
		w, ok := want[c.Name]
		if !ok {
			continue
		}
		sc := c.Scale
		if sc == 0 {
			sc = 1
		}
		if got := fmt.Sprintf("%s@%.4g", c.Dtype, sc); got != w || c.Bytes != t.N*neFidxColSize(c.Dtype) {
			return nil, fmt.Errorf("column %s is %s, wanted %s", c.Name, got, w)
		}
		t.cols[c.Name] = seg
	}
	if t.ids == nil {
		return nil, errors.New("no ids")
	}
	for n := range want {
		if t.cols[n] == nil {
			return nil, fmt.Errorf("column %s missing", n)
		}
	}
	return t, nil
}

var neHMNatCols = map[string]string{"share": "u8@0.003937", "mosaic_log2": "i8@0.05", "stand_h": "u8@0.25", "als_year": "u8@1"}
var neHMCellCols = map[string]string{"mosaic": "u8@0.01", "stand_h": "u8@0.25", "als_year": "u8@1"}

// neHMHTTP — conditional GET: (nil, "", nil) = 304.
func neHMHTTP(ctx context.Context, url, etag string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, "", err
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 304 {
		return nil, "", nil
	}
	if resp.StatusCode != 200 {
		return nil, "", fmt.Errorf("peer HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, neHMMaxBody+1))
	if err == nil && len(b) > neHMMaxBody {
		err = errors.New("answer too large")
	}
	if err != nil {
		return nil, "", err
	}
	return b, resp.Header.Get("ETag"), nil
}

// neHMRefresh — ask for res 10 with the ETag at hand; when it moved, take res 9 and 8 of the SAME gen and write the file.
func neHMRefresh() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cur, t0 := neHMGet(), time.Now()
	hdr := neHMNatHdr{}
	var tabs [3]*neHMTable
	for i, res := range []int{10, 9, 8} {
		etag := ""
		if cur != nil && i == 0 {
			etag = cur.ETag[0]
		}
		body, tag, err := neHMHTTP(ctx, fmt.Sprintf("%s?res=%d&format=bin", neHMBase(), res), etag)
		if err != nil {
			return err
		}
		if body == nil {
			return nil // 304
		}
		t, err := neHMParse(body, neHMNatCols)
		if err != nil {
			return err
		}
		if t.Kind != "height_mosaic" || t.Res != res || t.N == 0 || t.Gen == "" {
			return fmt.Errorf("unexpected table: kind %q, res %d, n %d", t.Kind, t.Res, t.N)
		}
		if i > 0 && t.Gen != hdr.Gen {
			return errors.New("the peer changed generation between two tables")
		}
		hdr.Gen, hdr.Built, hdr.ETag[i], tabs[i] = t.Gen, t.Built, tag, t
		if i == 0 && cur != nil && t.N < cur.N[0]/2 { // a table that lost its forest is the peer's accident, not news
			return fmt.Errorf("only %d hexagons, had %d", t.N, cur.N[0])
		}
	}
	el10, eg, err := neHMElev(ctx, tabs[0].ids, cur)
	if err != nil {
		return fmt.Errorf("altitude: %w", err)
	}
	hdr.Elev = eg
	if err := neHMNatWrite(neHMPath(), &hdr, tabs, el10); err != nil {
		return err
	}
	t, err := neHMNatOpen(neHMPath())
	if err != nil {
		return err
	}
	neHMSwap(t)
	neHMState.mu.Lock()
	neHMState.fetches++
	neHMState.mu.Unlock()
	log.Printf("🌲 height mosaic: gen %s, %d res-10 · %d res-9 · %d res-8 hexagons, %.1f s", t.Gen, t.N[0], t.N[1], t.N[2], time.Since(t0).Seconds())
	return nil
}

// neHMElev — the altitude of every res-10 row. The ground does not move with the trees: a new generation takes it
// from the file at hand and the peer's sample (7 MB) is asked again only when too many rows are new.
func neHMElev(ctx context.Context, ids []uint64, cur *neHMNat) ([]uint16, string, error) {
	out := make([]uint16, len(ids))
	fill := func(n int, id func(int) uint64, el func(int) uint16) (miss int) {
		q := 0
		for k, want := range ids {
			for q < n && id(q) < want {
				q++
			}
			out[k] = 65535
			if q < n && id(q) == want {
				out[k] = el(q)
			}
			if out[k] == 65535 {
				miss++
			}
		}
		return
	}
	if cur != nil && cur.N[0] > 0 {
		l := &cur.lv[0]
		if miss := fill(l.n, l.id, func(q int) uint16 { return binary.LittleEndian.Uint16(l.el[2*q:]) }); miss*neHMElevMiss <= len(ids) {
			return out, cur.Elev, nil
		}
	}
	body, _, err := neHMHTTP(ctx, neHMElevURL(), "")
	if err != nil {
		return nil, "", err
	}
	t, err := neHMParse(body, map[string]string{"elev_m": "u16@1"})
	if err != nil {
		return nil, "", err
	}
	neHMState.mu.Lock()
	neHMState.elevs++
	neHMState.mu.Unlock()
	fill(t.N, func(q int) uint64 { return neH3ParentFast(t.ids[q], 10) }, func(q int) uint16 { return binary.LittleEndian.Uint16(t.cols["elev_m"][2*q:]) })
	return out, t.Gen, nil
}

// neHMNatWrite — the three levels; res 9 and 8 take the mean altitude of their res-10 rows.
func neHMNatWrite(path string, hdr *neHMNatHdr, tabs [3]*neHMTable, el10 []uint16) error {
	for i, t := range tabs {
		hdr.N[i] = t.N
	}
	hj, _ := json.Marshal(hdr)
	head := make([]byte, (8+len(hj)+7)&^7)
	copy(head, neHMMagic)
	binary.LittleEndian.PutUint32(head[4:], uint32(len(hj)))
	copy(head[8:], hj)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "nat_mosaic-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := f.Write(head); err != nil {
		return err
	}
	for i, t := range tabs {
		el := el10
		if i > 0 {
			el = make([]uint16, t.N)
			q, sum, n := 0, 0, 0
			res := 10 - i
			for k, id := range t.ids {
				el[k], sum, n = 65535, 0, 0
				for q < len(tabs[0].ids) && neH3ParentFast(tabs[0].ids[q], res) < id {
					q++
				}
				for ; q < len(tabs[0].ids) && neH3ParentFast(tabs[0].ids[q], res) == id; q++ {
					if el10[q] != 65535 {
						sum += int(el10[q])
						n++
					}
				}
				if n > 0 {
					el[k] = uint16((sum + n/2) / n)
				}
			}
		}
		buf := make([]byte, 0, neHMLevelBytes(t.N))
		for _, id := range t.ids {
			buf = binary.LittleEndian.AppendUint64(buf, id)
		}
		for _, e := range el {
			buf = binary.LittleEndian.AppendUint16(buf, e)
		}
		for _, c := range []string{"mosaic_log2", "stand_h", "share", "als_year"} {
			buf = append(buf, t.cols[c]...)
		}
		if _, err := f.Write(buf[:neHMLevelBytes(t.N)]); err != nil {
			return err
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func neHMSwap(t *neHMNat) {
	old := neHMState.cur.Swap(t)
	neHMState.mu.Lock()
	neHMState.loaded = time.Now()
	neHMState.mu.Unlock()
	if old != nil {
		go func(b []byte) { time.Sleep(2 * time.Minute); syscall.Munmap(b) }(old.data)
	}
}

// neHMPoke — a block arrived in a generation the tables do not have: ask now, not in three hours.
func neHMPoke() {
	select {
	case neHMState.poke <- struct{}{}:
	default:
	}
}

// neHMLoop — background: the file at hand first, then the peer.
func neHMLoop() {
	if t, err := neHMNatOpen(neHMPath()); err == nil {
		neHMSwap(t)
	} else if !errors.Is(err, os.ErrNotExist) {
		log.Printf("height mosaic: %v (fetching again)", err)
	}
	if peers().ObsAPI == "" {
		return
	}
	if neHMGet() != nil {
		time.Sleep(25 * time.Second)
	} else {
		time.Sleep(3 * time.Second)
	}
	for {
		err := neHMRefresh()
		neHMState.mu.Lock()
		neHMState.checked, neHMState.err = time.Now(), ""
		if err != nil {
			neHMState.err = err.Error()
		}
		neHMState.mu.Unlock()
		if err != nil {
			log.Printf("height mosaic: %v", err)
			time.Sleep(15 * time.Minute)
			continue
		}
		time.Sleep(5 * time.Minute) // a poke is heard at most this often
		select {
		case <-neHMState.poke:
		case <-time.After(neHMEvery):
		}
	}
}

// ── the res-11 cells, per 0.1° block ─────────────────────────────────────────

const (
	neHMBlockMB   = 48
	neHMBlockPark = 30 * time.Second
	neHMCellWait  = 8 * time.Second // a figure (stats, export, card) waits this long for its cells, then reads res 10
)

type neHMBlock struct {
	gen    string
	at     time.Time
	ids    []uint64
	x, y   []float32 // frame position
	mos    []uint8   // ×0.01
	st     []uint8   // ×0.25 m
	yr     []uint8   // −2000, 255 unknown
	el     []uint16
	hex    [6][2]float64 // hexagon offsets in frame units
	hasNat bool          // the altitudes are in
	nat    *neHMNat
	wood   atomic.Pointer[[]bool]
}

// wooded — which hexagons hold a tree top of their own, from the tree sheet's block; nil while that is not at hand.
// A value is the stand's (~8 ha), so a clearing has one too: it is not drawn. A hexagon at the block's edge, whose
// trees may be booked next door, stays.
func (b *neHMBlock) wooded(bi, bj int) []bool {
	if w := b.wood.Load(); w != nil {
		return *w
	}
	t := neTrsGet(bi, bj, 0)
	if t == nil || len(b.ids) == 0 {
		return nil
	}
	x0, y0 := neGlyphProj(float64(bi)*0.1, float64(bj+1)*0.1)
	x1, y1 := neGlyphProj(float64(bi+1)*0.1, float64(bj)*0.1)
	r := 0.0 // a hexagon's outer radius
	for _, h := range b.hex {
		r = math.Max(r, math.Hypot(h[0], h[1]))
	}
	at := make(map[[2]int32][]int32, len(b.ids))
	w := make([]bool, len(b.ids))
	for q := range b.ids {
		x, y := float64(b.x[q]), float64(b.y[q])
		w[q] = x < x0+r || x > x1-r || y < y0+r || y > y1-r
		k := [2]int32{int32(math.Floor(x / r)), int32(math.Floor(y / r))}
		at[k] = append(at[k], int32(q))
	}
	for c := range t.x {
		x, y := t.ox+float64(t.x[c])/neTrsQ, t.oy+float64(t.y[c])/neTrsQ
		kx, ky, best, bd := int32(math.Floor(x/r)), int32(math.Floor(y/r)), int32(-1), r*r
		for i := kx - 1; i <= kx+1; i++ {
			for j := ky - 1; j <= ky+1; j++ {
				for _, q := range at[[2]int32{i, j}] {
					dx, dy := float64(b.x[q])-x, float64(b.y[q])-y
					if d := dx*dx + dy*dy; d < bd {
						best, bd = q, d
					}
				}
			}
		}
		if best >= 0 {
			w[best] = true
		}
	}
	b.wood.Store(&w)
	return w
}

func (b *neHMBlock) bytes() int { return 200 + 21*len(b.ids) }

func (b *neHMBlock) row(k int) neHMRow {
	r := neHMRow{ok: true, mos: float64(b.mos[k]) / 100, stand: float64(b.st[k]) / 4, share: 1, elev: math.NaN()}
	r.lg = math.Log2(math.Max(r.mos, neHMFloor))
	if b.el[k] != 65535 {
		r.elev = float64(b.el[k])
	}
	if b.yr[k] != 255 && b.yr[k] != 0 {
		r.year = 2000 + int(b.yr[k])
	}
	return r
}

func (b *neHMBlock) find(id uint64) int {
	k := sort.Search(len(b.ids), func(i int) bool { return b.ids[i] >= id })
	if k == len(b.ids) || b.ids[k] != id {
		return -1
	}
	return k
}

var (
	neHMMu      sync.Mutex
	neHMLRU     = map[[2]int]*neHMBlock{}
	neHMOrder   [][2]int // least recently used first
	neHMBytes   int
	neHMFlight  = map[[2]int]chan struct{}{}
	neHMPark    = map[[2]int]time.Time{} // not before
	neHMSem     = make(chan struct{}, 6)
	neHMFetches atomic.Int64
	neHMDiskHit atomic.Int64
	neHMWire    atomic.Int64
	neHMClient  = &http.Client{Timeout: 12 * time.Second}
	neHMBinLRU  = newNELRU(12 << 20) // the filter columns laid over an index bin (~15 KB each)
)

// fresh — read with the tables at hand and of their generation. While the peer changes over, a block can still come in
// the other generation: it stands for two minutes, then it is asked for again.
func (b *neHMBlock) fresh(t *neHMNat) bool {
	return t == nil || b.nat == t && b.gen == t.Gen || time.Since(b.at) < 2*time.Minute
}

// current — of the generation of the tables at hand. Any other block is shown while the new one is on its way, but
// what is made from it counts as unfinished: pictures and figures are kept under the tables' generation.
func (b *neHMBlock) current(t *neHMNat) bool {
	return t == nil || b.gen == t.Gen || b.gen == "" && len(b.ids) == 0
}

// neHMBlockGet — the block's cells; nil = not at hand within wait.
func neHMBlockGet(bi, bj int, wait time.Duration) *neHMBlock {
	if !neTrsInAustria(bi, bj) {
		return &neHMBlock{}
	}
	t := neHMGet()
	if t == nil {
		return nil // no altitude, nothing to compare with
	}
	k := [2]int{bi, bj}
	neHMMu.Lock()
	old := neHMLRU[k]
	if old != nil {
		for q, o := range neHMOrder {
			if o == k {
				neHMOrder = append(append(neHMOrder[:q:q], neHMOrder[q+1:]...), k)
				break
			}
		}
		if old.fresh(t) {
			neHMMu.Unlock()
			return old
		}
	}
	if time.Now().Before(neHMPark[k]) {
		neHMMu.Unlock()
		return old
	}
	ch := neHMFlight[k]
	if ch == nil {
		ch = make(chan struct{})
		neHMFlight[k] = ch
		go func() {
			b := neHMDiskGet(t, bi, bj)
			if b == nil {
				neHMSem <- struct{}{}
				b = neHMFetch(t, bi, bj)
				<-neHMSem
			}
			neHMMu.Lock()
			if b != nil {
				neHMPutLocked(k, b)
				delete(neHMPark, k)
			} else {
				if len(neHMPark) > 4096 {
					neHMPark = map[[2]int]time.Time{}
				}
				neHMPark[k] = time.Now().Add(neHMBlockPark)
			}
			delete(neHMFlight, k)
			neHMMu.Unlock()
			close(ch)
		}()
	}
	neHMMu.Unlock()
	if old != nil {
		return old // the previous generation stands while the new one is on its way
	}
	if wait <= 0 {
		select {
		case <-ch:
		default:
			return nil
		}
	} else {
		tm := time.NewTimer(wait)
		defer tm.Stop()
		select {
		case <-ch:
		case <-tm.C:
			return nil
		}
	}
	neHMMu.Lock()
	defer neHMMu.Unlock()
	return neHMLRU[k]
}

func neHMPutLocked(k [2]int, b *neHMBlock) {
	if old := neHMLRU[k]; old != nil {
		neHMBytes -= old.bytes()
	} else {
		neHMOrder = append(neHMOrder, k)
	}
	neHMLRU[k] = b
	neHMBytes += b.bytes()
	for neHMBytes > neHMBlockMB<<20 && len(neHMOrder) > 1 && neHMOrder[0] != k {
		neHMBytes -= neHMLRU[neHMOrder[0]].bytes()
		delete(neHMLRU, neHMOrder[0])
		neHMOrder = neHMOrder[1:]
	}
}

func neHMFetch(t *neHMNat, bi, bj int) *neHMBlock {
	w, s := float64(bi)*0.1, float64(bj)*0.1
	req, _ := http.NewRequest("GET", fmt.Sprintf("%s?bbox=%.1f,%.1f,%.1f,%.1f&format=bin", neHMBase(), w, s, w+0.1, s+0.1), nil)
	req.Header.Set("User-Agent", "umfeld-at/height-mosaic (+"+publicURL()+")")
	resp, err := neHMClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	neHMFetches.Add(1)
	if resp.StatusCode != 200 {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil
	}
	b, err := neHMBuild(body, t)
	if err != nil {
		log.Printf("height mosaic block %d/%d: %v", bi, bj, err)
		return nil
	}
	if b.gen != t.Gen {
		neHMPoke()
		return b
	}
	neHMDiskPut(t, bi, bj, body)
	return b
}

func neHMBuild(body []byte, nat *neHMNat) (*neHMBlock, error) {
	t, err := neHMParse(body, neHMCellCols)
	if err != nil {
		return nil, err
	}
	if t.Res != 11 && t.N > 0 {
		return nil, fmt.Errorf("res %d", t.Res)
	}
	b := &neHMBlock{gen: t.Gen, at: time.Now(), ids: t.ids, nat: nat,
		mos: bytes.Clone(t.cols["mosaic"]), st: bytes.Clone(t.cols["stand_h"]), yr: bytes.Clone(t.cols["als_year"]),
		x: make([]float32, t.N), y: make([]float32, t.N), el: make([]uint16, t.N)}
	l, last, q := &nat.lv[0], uint64(0), -1
	for k, id := range t.ids {
		x, y := neGlyphProj(neCellCentre(id))
		b.x[k], b.y[k], b.el[k] = float32(x), float32(y), 65535
		if p := neH3ParentFast(id, 10); p != last {
			last, q = p, l.find(p)
		}
		if q >= 0 {
			b.el[k] = binary.LittleEndian.Uint16(l.el[2*q:])
		}
	}
	if t.N > 0 {
		b.hex = neHMHex(t.ids[t.N/2])
	}
	return b, nil
}

// neHMHex — a hexagon's corners off its centre, frame units (one shape does for a block).
func neHMHex(id uint64) (out [6][2]float64) {
	bd, err := h3.Cell(id).Boundary()
	if err != nil || len(bd) != 6 {
		return
	}
	cx, cy := neGlyphProj(neCellCentre(id))
	for v := range out {
		x, y := neGlyphProj(bd[v].Lng, bd[v].Lat)
		out[v] = [2]float64{x - cx, y - cy}
	}
	return
}

// The peer's own body, gzipped, in the tile disk store (same bounds, same sweep): ~40 KB a block.
// Keyed by the national table's generation and res-10 ETag: the peer can add a column to the same generation, and
// then only the ETag moves. Without an ETag the generation alone. Not part of neHMKey: the values drawn stay the same.
func neHMDiskKey(bi, bj int, t *neHMNat) string {
	k := fmt.Sprintf("hmblk/1/%d/%d/%s", bi, bj, t.Gen)
	if t.ETag[0] != "" {
		k += "/" + neGlyphTileHash(t.ETag[0])[:12]
	}
	return k
}

func neHMDiskPut(t *neHMNat, bi, bj int, body []byte) {
	neHMDiskPutBody(neHMDiskKey(bi, bj, t), body)
}

func neHMDiskPutBody(key string, body []byte) {
	neGlyphTileDiskInit()
	if !neGlyphTileDiskOn {
		return
	}
	var z bytes.Buffer
	z.WriteString("HMB1")
	gw := gzip.NewWriter(&z)
	_, _ = gw.Write(body)
	_ = gw.Close()
	neHMWire.Add(int64(z.Len()))
	select {
	case neGlyphTileDiskQ <- [2]string{neGlyphTileHash(key), z.String()}:
	default:
	}
}

func neHMDiskGet(t *neHMNat, bi, bj int) *neHMBlock {
	body := neHMDiskGetBody(neHMDiskKey(bi, bj, t))
	if body == nil {
		return nil
	}
	b, err := neHMBuild(body, t)
	if err != nil {
		return nil
	}
	neHMDiskHit.Add(1)
	return b
}

func neHMDiskGetBody(key string) []byte {
	neGlyphTileDiskInit()
	if !neGlyphTileDiskOn {
		return nil
	}
	p := neGlyphTileDiskPath(neGlyphTileHash(key))
	d, err := os.ReadFile(p)
	if err != nil || len(d) < 8 || string(d[:4]) != neGlyphTileDiskVer || string(d[4:8]) != "HMB1" {
		return nil
	}
	gr, err := gzip.NewReader(bytes.NewReader(d[8:]))
	if err != nil {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(gr, 64<<20))
	if err != nil {
		return nil
	}
	if fi, err := os.Stat(p); err == nil && time.Since(fi.ModTime()) > time.Hour {
		now := time.Now()
		_ = os.Chtimes(p, now, now) // mtime = last use, for the sweep
	}
	return body
}

func neHMBlockOf(lon, lat float64) [2]int {
	return [2]int{int(math.Floor(lon/0.1 + 1e-9)), int(math.Floor(lat/0.1 + 1e-9))}
}

// neHMCell — the mosaic at a res-11 or finer cell. coarse = not final: its block is not at hand and the res-10 value
// stands in, or the block is still of another generation.
func neHMCell(id uint64, wait time.Duration) (r neHMRow, coarse bool) {
	p := neH3ParentFast(id, 11)
	k := neHMBlockOf(neCellCentre(p))
	if b := neHMBlockGet(k[0], k[1], wait); b != nil {
		if q := b.find(p); q >= 0 {
			return b.row(q), !b.current(neHMGet())
		}
		return neHMRow{elev: math.NaN()}, !b.current(neHMGet())
	}
	return neHMGet().at(neH3ParentFast(id, 10)), true
}

// NEHMStats — debug/inflight line.
func NEHMStats() map[string]interface{} {
	neHMMu.Lock()
	o := map[string]interface{}{"blocks": len(neHMLRU), "bytes": neHMBytes, "cap_bytes": neHMBlockMB << 20, "in_flight": len(neHMFlight), "parked": len(neHMPark)}
	neHMMu.Unlock()
	o["tiles"], o["tiles_pend"] = neHMTiles.Load(), neHMTilePend.Load()
	o["block_fetches"], o["disk_hits"], o["disk_put_bytes"], o["bin_lru"] = neHMFetches.Load(), neHMDiskHit.Load(), neHMWire.Load(), neHMBinLRU.stats()
	if t := neHMGet(); t != nil {
		o["gen"], o["built_at"], o["bytes_mmap"], o["rows"] = t.Gen, t.Built, len(t.data), t.N
	}
	if s := neHMSampCur.Load(); s != nil {
		o["sample_bytes_mmap"] = len(s.data)
	}
	neHMState.mu.Lock()
	defer neHMState.mu.Unlock()
	o["table_fetches"], o["altitude_fetches"] = neHMState.fetches, neHMState.elevs
	if !neHMState.checked.IsZero() {
		o["checked_s"] = int(time.Since(neHMState.checked).Seconds())
	}
	if neHMState.err != "" {
		o["err"] = neHMState.err
	}
	return o
}

func neHMMedian(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	sort.Float64s(v)
	return v[len(v)/2]
}
