// ne_glyph_fidx.go — the glyph filter's index: per 0.025° bin (= LOD-0 tile =
// the peers' aligned bin), every held res-12 cell with ~50 quantised bytes, so
// a client (or /api/v1/ne/filter) evaluates any AND/OR expression locally.
// docs/ne-filter.md §3.
//
//	GET /api/v1/ne/glyph/fidx?i=&j=[&p=core|ext|th|hm|gnd|all][&e=<state>]   application/vnd.ne-fidx
//
// Layout (NFX1, little endian):
//
//	"NFX1" u8 ver  u16 ncol  u32 n  u32 hlen  hdr[hlen] (JSON)
//	u16 nrow, per row: i16 j, u16 nruns, per run: i16 i0, u16 len     ← cells row-major in H3 local IJ
//	cols: ncol × n×size bytes, planar, header order
//
// hdr: {state, bbox, origin, a:[6|12] (i,j → frame x,y), hex:[[dx,dy]×6], cols:[{id,dt}],
//
//	n2k:[codes], sub:{year,release}|null, srtm:{epoch}|null, built_ms, unk}
//
// Cells are addressed by local IJ from a bin-centre origin: row runs replace
// per-cell ids (~1 KB a bin) and give the client adjacency for free. The pixel
// centre is the header polynomial; the server verifies the residual and
// upgrades affine → quadratic when any cell is off by > 0.3 px at LOD 1.
//
// Build: neCollect(lu+obs, bevFirst) of the bin plus a one-cell halo → subsidy
// bin (neSubLRU / peer) → srtm cells bin (one 0.1° block fetch fills 16 bins) → N2K
// membership (rasterised rings, 25 m grid) → road / water distance (OSM rtree,
// chamfer transform on the same grid) → change state (chunk log) → cont / het /
// edge (flood fill over bin + halo) → IJ + polynomial fit.
//
// Caches (both on the debug inflight page): RAM LRU ne_fidx (48 MB, the full
// blob per bin, planes are sliced on the way out), disk data/ne_fidx/<state>/
// <i>_<j>.zst (derived, rebuildable, capped at 8 GB and by age, neFidxDiskSweep),
// single-flight per bin. Immutable when `e=` matches the bin's state.
package main

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/uber/h3-go/v4"
)

const (
	neFidxVer      = 5 // 5: dh / dtm are nodata where the cell was not re-flown (ne_als_gate.go). 4: apex height list tail (ne_tree_h.go). 3: rem column (remoteness grid). 2: bins built before e8d7338 (declared view serving log-only res-9 chunks) lacked those cells and their state hash did not move
	neFidxBinDeg   = 0.025
	neFidxHaloDeg  = 0.0005 // > one res-12 cell (≈ 16 m ≈ 0.0002°)
	neFidxDiskCap  = 8 << 30
	neFidxMaxCells = 1 << 17
	neFidxGridM    = 25.0 // N2K / distance raster
	neFidxSrtmFlds = "bld_h_max,bld_h_p50,stories_max,roof_dom,canopy_h_p90,aspect_deg,slope_mean,slope_p90,elev_mean"
)

var (
	neFidxDiskDir  = "data/ne_fidx" // var: tests point it at a temp dir (neFidxDiskDirSet)
	neFidxLRU      = newNELRU(48 << 20)
	neFidxMu       sync.Mutex
	neFidxFlight   = map[string]*neFidxCall{}
	neFidxBuilt    atomic.Int64
	neFidxBuildMs  atomic.Int64
	neFidxDiskHits atomic.Int64
	neFidxSrtmEp   atomic.Value // string: last X-Cells-Epoch seen (state hash input)
	neFidxSrtmDown atomicTime
	neFidxClient   = &http.Client{Timeout: 20 * time.Second}
	neFidxZEnc, _  = zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault))
	neFidxZDec, _  = zstd.NewReader(nil)
	neFidxDiskN    atomic.Int64 // writes since the last sweep
)

type neFidxCall struct {
	wg  sync.WaitGroup
	b   []byte
	st  string // the state the bytes were filed under (≠ the asked state when it moved during the build)
	err error
}

// NEFidxStats — size line for /api/v1/debug/inflight.
func NEFidxStats() map[string]interface{} {
	m := neFidxLRU.stats()
	m["built"] = neFidxBuilt.Load()
	neFidxMu.Lock()
	m["in_flight"] = len(neFidxFlight) // builds running now; bounded by the callers (0 when idle — anything else idle is a leak)
	neFidxMu.Unlock()
	m["build_ms_sum"] = neFidxBuildMs.Load()
	m["disk_hits"] = neFidxDiskHits.Load()
	m["disk_bytes"] = neFidxDiskSize()
	m["disk_bytes_max"], m["disk_max_age_h"] = int64(neFidxDiskCap), int(neFidxDiskAge.Hours())
	m["disk_sweeps"], m["disk_swept_files"] = neFidxSweepStat[0].Load(), neFidxSweepStat[1].Load()
	m["srtm_epoch"] = neFidxSrtmEpoch()
	m["eff"] = neFidxEffStats()
	m["eff_spared_builds"] = neFidxEffSpared.Load()
	m["tree_h"] = NETreeHStats()
	m["srtm_blk"] = neFidxSrtmBlk.stats()
	m["blocks"] = NEFidxBlocksStats()
	m["warm"] = neFidxWarmStats()
	m["pool"] = neFidxPoolStats()
	return m
}

// neFidxSrtmEpoch — the last srtm cells epoch seen. Persisted in
// data/ne_fidx/srtm_epoch so a restart does not move every bin's state (and
// rebuild every bin on first touch); a new epoch from the peer overwrites it.
func neFidxSrtmEpoch() string {
	if v := neFidxSrtmEp.Load(); v != nil {
		return v.(string)
	}
	ep := ""
	if b, err := os.ReadFile(filepath.Join(neFidxDiskDir, "srtm_epoch")); err == nil {
		ep = strings.TrimSpace(string(b))
	}
	if ep == "None" || ep == "null" {
		ep = ""
	}
	neFidxSrtmEp.Store(ep)
	return ep
}

func neFidxSrtmEpochStore(ep string) {
	// the peer answers 404 (no cells in that box) with `X-Cells-Epoch: None`;
	// that is not an epoch and must not flip every bin's state back and forth
	if ep == "" || ep == "None" || ep == "null" || ep == neFidxSrtmEpoch() {
		return
	}
	neFidxSrtmEp.Store(ep)
	os.MkdirAll(neFidxDiskDir, 0o755)
	os.WriteFile(filepath.Join(neFidxDiskDir, "srtm_epoch"), []byte(ep+"\n"), 0o644)
}

func neFidxDiskDirSet(d string) { neFidxDiskDir = d; neFidxEffReset() }

// ── the bin ──────────────────────────────────────────────────────────────────

type neFidxHdr struct {
	State   string       `json:"state"`
	BBox    [4]float64   `json:"bbox"`
	Origin  string       `json:"origin"`
	A       []float64    `json:"a"`
	Hex     [][2]float64 `json:"hex"`
	Cols    []neFidxCol  `json:"cols"`
	N2K     []string     `json:"n2k"`
	Sub     interface{}  `json:"sub"`
	Srtm    interface{}  `json:"srtm"`
	BuiltMs int64        `json:"built_ms"`
	Unk     int          `json:"unk"`
	ResPx   float64      `json:"res_px"`
	TH      bool         `json:"th,omitempty"` // the blob carries the apex height list tail (planes all and th)
	I, J    int          `json:"-"`
}

type neFidxCol struct {
	ID string `json:"id"`
	DT string `json:"dt"`
}

// neFidxBin — the parsed index of one bin.
type neFidxBin struct {
	Hdr   neFidxHdr
	N     int
	IJ    []int32 // 2n: i, j of cell k
	Cols  map[string][]byte
	TH    *neTreeH // apex height lists (nil: not in this blob / not served yet)
	effC  string   // the effective gens of the peer body it was built from (ne_glyph_fidx_eff.go; never encoded)
	effT  string
	rk    atomic.Pointer[neRisk] // risk(): the height rule laid over this bin
	samp  *neSamp                // a view of the national sample (asBin): its height rule applies
	hm    *neHMCols              // the height mosaic's columns, laid on first use
	gnd   *neGndCols             // ground columns laid over the bin (ne_ground.go); hmNow applies to them too
	hmNow bool                   // a map tile: take the mosaic cells at hand, never wait for the peer under the render gate
	noTH  bool                   // built from the prebuilt peer set while the lists are owed (never encoded; neFidxGet files it under the list-less state)
	idx   map[uint32]int32       // (i<<16|j) → k, built lazily
}

func (b *neFidxBin) col(id string) []byte {
	if i := neHMFieldIdx(id); i >= 0 { // the height mosaic is laid over the bin, never stored in it (ne_tree_mosaic_filt.go)
		if b.samp != nil {
			return b.samp.hmLay().col(i)
		}
		if b.hmNow {
			return b.hmLay(0).col(i)
		}
		return b.hmLay(neHMCellWait).col(i)
	}
	if i := neGndIdx(id); i >= 0 {
		if b.samp != nil {
			return b.samp.gndLay().col(i)
		}
		if b.hmNow {
			return b.gndLay(0).col(i)
		}
		return b.gndLay(neHMCellWait).col(i)
	}
	return b.Cols[id]
}
func (b *neFidxBin) n() int          { return b.N }
func (b *neFidxBin) sites() []string { return b.Hdr.N2K }
func (b *neFidxBin) treeH() *neTreeH { return b.TH }

func ijKey(i, j int32) uint32 { return uint32(uint16(i))<<16 | uint32(uint16(j)) }

func (b *neFidxBin) lattice() map[uint32]int32 {
	if b.idx == nil {
		b.idx = make(map[uint32]int32, b.N)
		for k := 0; k < b.N; k++ {
			b.idx[ijKey(b.IJ[2*k], b.IJ[2*k+1])] = int32(k)
		}
	}
	return b.idx
}

// neFidxNbr — the six IJ neighbours (H3 local IJ axes are 120° apart).
var neFidxNbr = [6][2]int32{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {1, 1}, {-1, -1}}

// eval — the match mask incl. the `k` cluster post-filter.
func (b *neFidxBin) eval(e *neFiltExpr) []uint8 {
	m := neFiltEval(b, e)
	if e.K > 1 {
		neFidxClusterFilter(b, m, e.K)
	}
	return m
}

// neFidxClusterFilter — drop matching cells whose connected match cluster (6-neighbourhood) has fewer than kmin cells.
func neFidxClusterFilter(b *neFidxBin, m []uint8, kmin int) {
	lat := b.lattice()
	seen := make([]uint8, b.N)
	var stack []int32
	for k := 0; k < b.N; k++ {
		if m[k] == 0 || seen[k] != 0 {
			continue
		}
		stack = append(stack[:0], int32(k))
		seen[k] = 1
		var comp []int32
		for len(stack) > 0 {
			c := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			comp = append(comp, c)
			ci, cj := b.IJ[2*c], b.IJ[2*c+1]
			for _, d := range neFidxNbr {
				if q, ok := lat[ijKey(ci+d[0], cj+d[1])]; ok && m[q] != 0 && seen[q] == 0 {
					seen[q] = 1
					stack = append(stack, q)
				}
			}
		}
		if len(comp) < kmin {
			for _, c := range comp {
				m[c] = 0
			}
		}
	}
}

// cell — the H3 id of ordinal k (cgo; used by the agent endpoint only).
func (b *neFidxBin) cell(origin h3.Cell, k int) (uint64, bool) {
	oij, err := h3.CellToLocalIJ(origin, origin)
	if err != nil {
		return 0, false
	}
	c, err := h3.LocalIJToCell(origin, h3.CoordIJ{I: int(b.IJ[2*k]) + oij.I, J: int(b.IJ[2*k+1]) + oij.J})
	if err != nil {
		return 0, false
	}
	return uint64(c), true
}

// pos — frame coordinates of ordinal k from the header polynomial.
func (b *neFidxBin) pos(k int) (x, y float64) {
	i, j := float64(b.IJ[2*k]), float64(b.IJ[2*k+1])
	a := b.Hdr.A
	if len(a) >= 12 {
		return a[0] + a[1]*i + a[2]*j + a[3]*i*i + a[4]*i*j + a[5]*j*j, a[6] + a[7]*i + a[8]*j + a[9]*i*i + a[10]*i*j + a[11]*j*j
	}
	return a[0] + a[1]*i + a[2]*j, a[3] + a[4]*i + a[5]*j
}

// ── encode / decode ──────────────────────────────────────────────────────────

func neFidxColSize(dt string) int {
	if dt == "u16" {
		return 2
	}
	return 1
}

// encode — the blob for one plane ("core" | "ext" | "th" | "all"); cells must be row-major (j, then i).
// "th" carries no column, only the apex height list tail (the Worker fetches it for a ht term with an upper bound).
func (b *neFidxBin) encode(plane string) []byte { return b.encodeOf(plane, neFiltFields) }

func (b *neFidxBin) encodeOf(plane string, fields []neFiltField) []byte {
	hdr := b.Hdr
	hdr.Cols = []neFidxCol{} // never null: the th plane has no column
	hdr.TH = (plane == "all" || plane == "th") && b.TH != nil
	for _, f := range fields {
		if plane == "th" || (plane != "all" && f.Plane != plane) {
			continue
		}
		if b.Cols[f.ID] == nil {
			continue
		}
		hdr.Cols = append(hdr.Cols, neFidxCol{f.ID, f.Dtype})
	}
	hj, _ := json.Marshal(&hdr)
	var buf bytes.Buffer
	buf.Grow(64 + len(hj) + 4*b.N + len(hdr.Cols)*b.N*2)
	buf.WriteString("NFX1")
	buf.WriteByte(neFidxVer)
	var tmp [4]byte
	binary.LittleEndian.PutUint16(tmp[:], uint16(len(hdr.Cols)))
	buf.Write(tmp[:2])
	binary.LittleEndian.PutUint32(tmp[:], uint32(b.N))
	buf.Write(tmp[:4])
	binary.LittleEndian.PutUint32(tmp[:], uint32(len(hj)))
	buf.Write(tmp[:4])
	buf.Write(hj)
	// rows
	type run struct{ i0, n int32 }
	type row struct {
		j    int32
		runs []run
	}
	var rows []row
	for k := 0; k < b.N; k++ {
		i, j := b.IJ[2*k], b.IJ[2*k+1]
		if len(rows) == 0 || rows[len(rows)-1].j != j {
			rows = append(rows, row{j: j})
		}
		r := &rows[len(rows)-1]
		if len(r.runs) > 0 && r.runs[len(r.runs)-1].i0+r.runs[len(r.runs)-1].n == i {
			r.runs[len(r.runs)-1].n++
		} else {
			r.runs = append(r.runs, run{i, 1})
		}
	}
	binary.LittleEndian.PutUint16(tmp[:], uint16(len(rows)))
	buf.Write(tmp[:2])
	for _, r := range rows {
		binary.LittleEndian.PutUint16(tmp[:], uint16(int16(r.j)))
		buf.Write(tmp[:2])
		binary.LittleEndian.PutUint16(tmp[:], uint16(len(r.runs)))
		buf.Write(tmp[:2])
		for _, u := range r.runs {
			binary.LittleEndian.PutUint16(tmp[:], uint16(int16(u.i0)))
			buf.Write(tmp[:2])
			binary.LittleEndian.PutUint16(tmp[:], uint16(u.n))
			buf.Write(tmp[:2])
		}
	}
	for _, c := range hdr.Cols {
		buf.Write(b.Cols[c.ID])
	}
	if hdr.TH {
		// tail: u16 apices per cell, u32 total, the lists (0.5 m units, ascending within a cell)
		buf.Write(b.TH.counts())
		binary.LittleEndian.PutUint32(tmp[:], uint32(len(b.TH.H)))
		buf.Write(tmp[:4])
		buf.Write(b.TH.H)
	}
	return buf.Bytes()
}

// neFidxDecode — parse a blob (any plane).
func neFidxDecode(d []byte) (*neFidxBin, error) {
	if len(d) < 15 || string(d[:4]) != "NFX1" || d[4] != neFidxVer {
		return nil, errors.New("not NFX1")
	}
	ncol := int(binary.LittleEndian.Uint16(d[5:]))
	n := int(binary.LittleEndian.Uint32(d[7:]))
	hl := int(binary.LittleEndian.Uint32(d[11:]))
	if n > neFidxMaxCells || 15+hl > len(d) {
		return nil, errors.New("bad sizes")
	}
	b := &neFidxBin{N: n, Cols: map[string][]byte{}}
	if err := json.Unmarshal(d[15:15+hl], &b.Hdr); err != nil {
		return nil, err
	}
	if len(b.Hdr.Cols) != ncol {
		return nil, errors.New("ncol mismatch")
	}
	o := 15 + hl
	if o+2 > len(d) {
		return nil, errors.New("short rows")
	}
	nrow := int(binary.LittleEndian.Uint16(d[o:]))
	o += 2
	b.IJ = make([]int32, 0, 2*n)
	for r := 0; r < nrow; r++ {
		if o+4 > len(d) {
			return nil, errors.New("short row")
		}
		j := int32(int16(binary.LittleEndian.Uint16(d[o:])))
		nr := int(binary.LittleEndian.Uint16(d[o+2:]))
		o += 4
		for u := 0; u < nr; u++ {
			if o+4 > len(d) {
				return nil, errors.New("short run")
			}
			i0 := int32(int16(binary.LittleEndian.Uint16(d[o:])))
			ln := int(binary.LittleEndian.Uint16(d[o+2:]))
			o += 4
			for q := 0; q < ln; q++ {
				b.IJ = append(b.IJ, i0+int32(q), j)
			}
		}
	}
	if len(b.IJ) != 2*n {
		return nil, fmt.Errorf("runs cover %d cells, n=%d", len(b.IJ)/2, n)
	}
	for _, c := range b.Hdr.Cols {
		sz := neFidxColSize(c.DT) * n
		if o+sz > len(d) {
			return nil, errors.New("short col " + c.ID)
		}
		b.Cols[c.ID] = d[o : o+sz : o+sz]
		o += sz
	}
	if b.Hdr.TH {
		if o+2*n+4 > len(d) {
			return nil, errors.New("short th counts")
		}
		cnt := d[o : o+2*n]
		o += 2 * n
		tl := int(binary.LittleEndian.Uint32(d[o:]))
		o += 4
		if o+tl > len(d) {
			return nil, errors.New("short th lists")
		}
		if b.TH = neTreeHFromCounts(cnt, d[o:o+tl:o+tl]); b.TH == nil {
			return nil, errors.New("th counts do not sum to the lists")
		}
	}
	return b, nil
}

// ── state ────────────────────────────────────────────────────────────────────

func neFidxBox(i, j int) (w, s, e, n float64) {
	return float64(i) * neFidxBinDeg, float64(j) * neFidxBinDeg, float64(i+1) * neFidxBinDeg, float64(j+1) * neFidxBinDeg
}

// neFidxState — sha256[:12] over everything the bin reads: the declared/obs
// state of every KG it touches, the subsidy release, the srtm cells epoch and
// the effective gen of the bin's content at the peer (the block gen under which
// its bytes first appeared, ne_glyph_fidx_eff.go; the block gen itself until the
// block's body was parsed), the layout version.
func neFidxState(i, j int) string { return neFidxStateTHx(i, j, neFidxStateTH()) }

// neFidxStateTHx — the state with a given tree-height suffix ("" | ";th").
func neFidxStateTHx(i, j int, th string) string {
	return neFidxStateBlk(i, j, th, neFidxBinBlk(i, j, th))
}

// neFidxStateBlk — the state with a given ";blk=" part (neFidxGet: the effective gen of the body a bin was built from).
func neFidxStateBlk(i, j int, th, blk string) string {
	w, s, e, n := neFidxBox(i, j)
	h := sha256.New()
	h.Write([]byte("nfx" + strconv.Itoa(neFidxVer) + ";" + neGlyphTileState(KGCodesInBBoxMem(w-neFidxHaloDeg, s-neFidxHaloDeg, e+neFidxHaloDeg, n+neFidxHaloDeg), true)))
	h.Write([]byte(";sub=" + neSubReleaseSeen() + ";srtm=" + neFidxSrtmEpoch() + ";blk=" + blk + th))
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// neFidxTHSfx — the state suffix of a bin that holds its apex lists. ";th2" since 2026-11-22: under ";th" the
// old gate also filed bins built from the prebuilt set (no lists), and nothing told them apart — a height term
// then had no tree figure over them for good. Only complete bins are filed under this suffix now (bin.noTH).
// ";th3" since 2026-12-08: the lists end at neTreeHMax (the stored bins held the peer's saturated bin).
const neFidxTHSfx = ";th3"

// neFidxStateTH — the suffix once the apex lists are asked for, so bins built without them rebuild on their next use.
func neFidxStateTH() string {
	if neTreeHMode() {
		return neFidxTHSfx
	}
	return ""
}

// neFidxBoxState — the same hash for an arbitrary box (a glyph tile of the filter veil, ne_glyph_flt_tile.go).
func neFidxBoxState(w, s, e, n float64) string {
	h := sha256.New()
	h.Write([]byte("nfx" + strconv.Itoa(neFidxVer) + ";" + neGlyphTileState(KGCodesInBBoxMem(w-neFidxHaloDeg, s-neFidxHaloDeg, e+neFidxHaloDeg, n+neFidxHaloDeg), true)))
	h.Write([]byte(";sub=" + neSubReleaseSeen() + ";srtm=" + neFidxSrtmEpoch() + neFidxBoxBlockGens(w, s, e, n, neFidxStateTH()) + neFidxStateTH()))
	h.Write([]byte(";risk=" + neRiskHash())) // painted pictures only: the bins themselves hold the heights as delivered
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// ── get: LRU → disk → build ──────────────────────────────────────────────────

// neFidxGet — the full blob (all columns) of a bin at the current state.
func neFidxGet(i, j int) ([]byte, string, error) {
	st := neFidxState(i, j)
	key := fmt.Sprintf("%d/%d/%s", i, j, st)
	if b, ok := neFidxLRU.get(key); ok {
		return b, st, nil
	}
	if b, stT := neFidxGetTH(i, j, st); b != nil {
		return b, stT, nil
	}
	if neTreeHOwed(i, j) {
		// the block's lists are on their way (or parked): a build now would only repeat the list-less bin on hand
		if b, stP := neFidxGetNoTH(i, j, st); b != nil {
			return b, stP, nil
		}
	}
	neFidxMu.Lock()
	if c := neFidxFlight[key]; c != nil {
		neFidxMu.Unlock()
		c.wg.Wait()
		if c.st != "" {
			return c.b, c.st, c.err
		}
		return c.b, st, c.err
	}
	c := &neFidxCall{}
	c.wg.Add(1)
	// the flight is filed and removed under the key it was STARTED with: `key` is re-pointed below when the
	// state moved during the build, and a deferred delete of the moved key left the entry (and its 1 MB blob)
	// in the map for good — every later neFidxGet of that state returned the finished call's bytes without an
	// LRU or disk entry behind them, so neFidxPeekL kept missing and a veil tile stayed pend>0 for ever
	// (2026-11-25: 'indexing · 44 bins left' that never moved).
	fkey := key
	neFidxFlight[fkey] = c
	neFidxMu.Unlock()
	defer func() {
		neFidxMu.Lock()
		delete(neFidxFlight, fkey)
		neFidxMu.Unlock()
		c.wg.Done()
	}()
	if b := neFidxDiskRead(st, i, j); b != nil {
		neFidxDiskHits.Add(1)
		neFidxLRU.put(key, b)
		c.b = b
		return b, st, nil
	}
	neFidxBuildSem <- struct{}{} // a pool slot: builds never outnumber the workers, whoever asks
	if !neFidxEffCovers(i, j, neFidxStateTH()) {
		// the block's gen is one whose body we never parsed (the manifest moved, or first touch): fetch it
		// BEFORE building. A block rebuilt at the peer to the same bytes for this bin puts the state back on
		// the one we hold — no build, no new file (ne_glyph_fidx_eff.go). The build would fetch it anyway.
		w, s, e, n := neFidxBox(i, j)
		neFidxSrtmFetchFn(w, s, e, n)
		if b, stH := neFidxHave(i, j); b != nil {
			<-neFidxBuildSem
			neFidxEffSpared.Add(1)
			c.b, c.st = b, stH
			return b, stH, nil
		}
	}
	t0 := time.Now()
	bin, err := neFidxBuildFn(i, j, st)
	<-neFidxBuildSem
	if err != nil {
		c.err = err
		return nil, st, err
	}
	bin.Hdr.BuiltMs = time.Since(t0).Milliseconds()
	neFidxBuilt.Add(1)
	neFidxBuildMs.Add(bin.Hdr.BuiltMs)
	b := bin.encode("all")
	// the state may have moved during the build (a srtm epoch learnt on the first fetch): key on what was built
	// — and a block body parsed while this one was building must not label it: the ";blk=" part is the effective
	// gen of the body the bin was built FROM (bin.effC / effT), the table's only when there was no such body.
	th2 := neFidxStateTH()
	if bin.noTH && neTreeHMode() {
		// built from the prebuilt set while the lists are owed: filed under the list-less state, so the `;th`
		// key stays a miss and the bin is rebuilt when the block's lists land (ne_tree_h.go)
		th2 = ""
		neTreeHTriedNote(i, j)
	}
	blk := bin.effC
	if th2 != "" {
		blk = bin.effT
	}
	if blk == "" || neFidxBlockGenOfBin(i, j) == "" {
		// a block the manifest does not list (beyond the border: the peer still answers a body of null rows,
		// with a gen) has no gen in any state hash — neFidxBinBlk is "" for it. Filed under the body's gen the
		// bin was never found again: built on every request, its veil tiles pend>0 for good (2026-11-25,
		// 'indexing · 324 bins left' over a view that reaches across the border).
		blk = neFidxBinBlk(i, j, th2)
	}
	st2 := neFidxStateBlk(i, j, th2, blk)
	if st2 != st {
		bin.Hdr.State = st2
		b = bin.encode("all")
		st = st2
		key = fmt.Sprintf("%d/%d/%s", i, j, st)
	}
	neFidxLRU.put(key, b)
	neFidxDiskWrite(st, i, j, b)
	c.b, c.st = b, st
	return b, st, nil
}

// neFidxBuildFn / neFidxSrtmFetchFn — the build and the peer fetch neFidxGet runs (tests stage a state change inside them).
var (
	neFidxBuildFn     func(i, j int, st string) (*neFidxBin, error)
	neFidxSrtmFetchFn func(w, s, e, n float64) *neFidxSrtm
	neFidxEffSpared   atomic.Int64 // builds not made: the fetched block left the bin on a state we hold
)

func init() { neFidxBuildFn, neFidxSrtmFetchFn = neFidxBuild, neFidxSrtmFetch }

// neFidxHave — the bin at its current state without building: LRU → disk → a superset / list-less twin
// (the same answers neFidxPeekL gives). nil when a build is due.
func neFidxHave(i, j int) ([]byte, string) {
	st := neFidxState(i, j)
	key := fmt.Sprintf("%d/%d/%s", i, j, st)
	if b, ok := neFidxLRU.get(key); ok {
		return b, st
	}
	if b := neFidxDiskRead(st, i, j); b != nil {
		neFidxDiskHits.Add(1)
		neFidxLRU.put(key, b)
		return b, st
	}
	if b, stT := neFidxGetTH(i, j, st); b != nil {
		return b, stT
	}
	if neTreeHOwed(i, j) {
		if b, stP := neFidxGetNoTH(i, j, st); b != nil {
			return b, stP
		}
	}
	return nil, ""
}

// neFidxPlane — slice the stored blob down to one plane (re-encode: cheap, planar copy).
func neFidxPlane(full []byte, plane string) ([]byte, error) {
	if plane == "all" {
		return full, nil
	}
	b, err := neFidxDecode(full)
	if err != nil {
		return nil, err
	}
	return b.encode(plane), nil
}

// ── disk ─────────────────────────────────────────────────────────────────────

func neFidxDiskPath(st string, i, j int) string {
	return filepath.Join(neFidxDiskDir, st, strconv.Itoa(i)+"_"+strconv.Itoa(j)+".zst")
}

func neFidxDiskRead(st string, i, j int) []byte {
	z, err := os.ReadFile(neFidxDiskPath(st, i, j))
	if err != nil {
		return nil
	}
	b, err := neFidxZDec.DecodeAll(z, nil)
	if err != nil || len(b) < 15 {
		return nil
	}
	now := time.Now()
	_ = os.Chtimes(neFidxDiskPath(st, i, j), now, now) // LRU by mtime
	return b
}

func neFidxDiskWrite(st string, i, j int, b []byte) {
	p := neFidxDiskPath(st, i, j)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	z := neFidxZEnc.EncodeAll(b, nil)
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, z, 0o644); err == nil {
		_ = os.Rename(tmp, p)
	}
	if neFidxDiskN.Add(1)%64 == 0 {
		go neFidxDiskSweep()
	}
}

func neFidxDiskSize() int64 {
	var sz int64
	_ = filepath.Walk(neFidxDiskDir, func(_ string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			sz += fi.Size()
		}
		return nil
	})
	return sz
}

// neFidxDiskSweep — keep data/ne_fidx/ in bounds. A bin lives in a directory
// named by its state: when the data under a bin changes, the old file is never
// read again — so age is a bound of its own, not only size:
//
//	*.zst not read or written for neFidxDiskAge   → gone (reads touch the mtime)
//	*.tmp of a write that died (> 10 min)          → gone
//	over neFidxDiskCap, or the volume nearly full  → oldest first, down to 9/10
//	                                                 (resp. until neFidxDiskFree is free)
//
// One walk; one sweep at a time; after every 64th write and once after start.
const (
	neFidxDiskAge  = 14 * 24 * time.Hour
	neFidxDiskFree = 6 << 30 // what the volume keeps free whatever the cap says
)

var (
	neFidxSweepMu   sync.Mutex
	neFidxSweepStat [3]atomic.Int64 // sweeps, files removed, bytes on disk after the last
)

// neFidxDiskSweep's view of the free disk; a variable so the tests do not depend on how full the machine is
var neFidxDiskAvail = func(dir string) (int64, bool) {
	var fs syscall.Statfs_t
	if syscall.Statfs(dir, &fs) != nil {
		return 0, false
	}
	return int64(fs.Bavail) * int64(fs.Bsize), true
}

func neFidxDiskSweep() {
	if !neFidxSweepMu.TryLock() {
		return
	}
	defer neFidxSweepMu.Unlock()
	type f struct {
		p  string
		t  time.Time
		sz int64
	}
	var files []f
	now := time.Now()
	sz, removed := int64(0), int64(0)
	_ = filepath.Walk(neFidxDiskDir, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() {
			return nil
		}
		age := now.Sub(fi.ModTime())
		switch {
		case strings.HasSuffix(p, ".tmp"):
			if age > 10*time.Minute && os.Remove(p) == nil {
				removed++
			} else {
				sz += fi.Size()
			}
		case strings.HasSuffix(p, ".zst"):
			if age > neFidxDiskAge && os.Remove(p) == nil {
				removed++
			} else {
				files = append(files, f{p, fi.ModTime(), fi.Size()})
				sz += fi.Size()
			}
		}
		return nil
	})
	target := int64(-1)
	if sz > neFidxDiskCap {
		target = neFidxDiskCap * 9 / 10
	}
	if free, ok := neFidxDiskAvail(neFidxDiskDir); ok && free < neFidxDiskFree {
		if t := sz - (neFidxDiskFree - free); target < 0 || t < target {
			target = max(t, 0)
		}
	}
	if target >= 0 {
		sort.Slice(files, func(a, b int) bool { return files[a].t.Before(files[b].t) })
		for _, x := range files {
			if sz <= target {
				break
			}
			if os.Remove(x.p) == nil {
				sz -= x.sz
				removed++
			}
		}
	}
	if removed > 0 {
		ents, _ := os.ReadDir(neFidxDiskDir)
		for _, e := range ents {
			if e.IsDir() {
				_ = os.Remove(filepath.Join(neFidxDiskDir, e.Name())) // only succeeds when empty
			}
		}
		log.Printf("ne fidx: disk sweep removed %d files, %d MB held", removed, sz>>20)
	}
	neFidxSweepStat[0].Add(1)
	neFidxSweepStat[1].Add(removed)
	neFidxSweepStat[2].Store(sz)
}

// ── build ────────────────────────────────────────────────────────────────────

type neFidxCell struct {
	id   uint64
	i, j int32
	lon  float64
	lat  float64
	x, y float64 // frame units (neGlyphProj), set by neFidxFit
	halo bool
	lu   []byte
	obs  []byte
}

func neFidxBuild(i, j int, st string) (*neFidxBin, error) {
	w, s, e, n := neFidxBox(i, j)
	if e < 9.4 || w > 17.3 || n < 46.3 || s > 49.1 {
		return nil, errors.New("bin outside Austria")
	}
	if err := neGlyphLoadFrame(); err != nil {
		return nil, err
	}
	ids := neBBoxCells(w-neFidxHaloDeg, s-neFidxHaloDeg, e+neFidxHaloDeg, n+neFidxHaloDeg)
	res := neCollect(nil, ids, []string{"lu", "obs"}, &neReq{public: false, format: "bin", bevFirst: true})
	lay := neObsLayout(res.obsFlds, res.obsRec)
	v41 := len(res.obsFlds) == len(neObsFieldsV41) && neObsLayoutV41(res.obsFlds)
	origin, err := h3.LatLngToCell(h3.NewLatLng((s+n)/2, (w+e)/2), neCellRes)
	if err != nil {
		return nil, err
	}
	// H3 local IJ is anchored at the origin's base cell, not at the origin: the origin itself can sit
	// at (19200, 38832). The bin stores IJ relative to the origin (int16 in the layout, `cell` adds
	// the offset back) — otherwise whole regions (Vorarlberg, Tyrol west) came out as empty bins.
	oij, err := h3.CellToLocalIJ(origin, origin)
	if err != nil {
		return nil, err
	}
	cells := make([]neFidxCell, 0, len(res.ids))
	for k, id := range res.ids {
		lon, lat := neCellCentre(id)
		ij, err := h3.CellToLocalIJ(origin, h3.Cell(id))
		if err != nil {
			continue
		}
		ij.I, ij.J = ij.I-oij.I, ij.J-oij.J
		if ij.I < -30000 || ij.I > 30000 || ij.J < -30000 || ij.J > 30000 {
			continue
		}
		c := neFidxCell{id: id, i: int32(ij.I), j: int32(ij.J), lon: lon, lat: lat, lu: res.lu[k]}
		c.halo = lon < w || lon >= e || lat < s || lat >= n
		if k < len(res.obs) && lay != nil && len(res.obs[k]) == lay.rowBytes {
			c.obs = res.obs[k]
		}
		cells = append(cells, c)
	}
	// row-major in IJ: j, then i
	sort.Slice(cells, func(a, b int) bool {
		if cells[a].j != cells[b].j {
			return cells[a].j < cells[b].j
		}
		return cells[a].i < cells[b].i
	})
	// declared group of every cell (bin + halo) for the derived terms
	dAll := make([]uint8, len(cells))
	for k := range cells {
		dAll[k] = 255
		if lu := cells[k].lu; len(lu) >= 21 {
			best, _, sum := neFidxLUBest(lu[12:21])
			if sum > 0 {
				dAll[k] = uint8(best)
			}
		}
	}
	lat := make(map[uint32]int32, len(cells))
	for k := range cells {
		lat[ijKey(cells[k].i, cells[k].j)] = int32(k)
	}
	// the bin's own cells, in order
	bin := &neFidxBin{Cols: map[string][]byte{}}
	bin.Hdr = neFidxHdr{State: st, BBox: [4]float64{w, s, e, n}, Origin: neCellHex(uint64(origin)), I: i, J: j, N2K: []string{}}
	ord := make([]int, 0, len(cells))
	for k := range cells {
		if !cells[k].halo {
			ord = append(ord, k)
		}
	}
	N := len(ord)
	if N > neFidxMaxCells {
		return nil, errors.New("too many cells")
	}
	bin.N = N
	bin.IJ = make([]int32, 2*N)
	for q, k := range ord {
		bin.IJ[2*q], bin.IJ[2*q+1] = cells[k].i, cells[k].j
	}
	col := func(id string) []byte {
		fd := neFiltByID[id]
		sz := neFidxColSize(fd.Dtype)
		c := make([]byte, N*sz)
		fill := byte(255)
		if fd.Dtype == "i8" {
			fill = 0x80
		}
		if fd.Nodata == 0 {
			fill = 0
		}
		for q := range c {
			c[q] = fill
		}
		bin.Cols[id] = c
		return c
	}
	for _, f := range neFiltFields {
		col(f.ID)
	}
	put16 := func(id string, q int, v uint16) { binary.LittleEndian.PutUint16(bin.Cols[id][2*q:], v) }
	// declared · obs
	unk := 0
	als := neAlsGateGet()
	for q, k := range ord {
		c := &cells[k]
		if len(c.lu) >= 21 {
			best, _, sum := neFidxLUBest(c.lu[12:21])
			if sum > 0 {
				bin.Cols["d"][q] = uint8(best)
				bin.Cols["dsh"][q] = uint8(min(int(c.lu[12+best])*255/sum, 254))
			} else {
				unk++
			}
		}
		if c.obs == nil {
			continue
		}
		ob := c.obs
		best, _, sum := neFidxLUBest(ob[lay.luOff : lay.luOff+9])
		if sum > 0 {
			bin.Cols["o"][q] = uint8(best)
			bin.Cols["osh"][q] = uint8(min(int(ob[lay.luOff+best])*255/sum, 254))
		}
		if !v41 || len(ob) != neObsRecordV41 {
			continue
		}
		for _, m := range neFidxObsMap {
			bin.Cols[m.id][q] = ob[m.off]
		}
		if !als.is(c.id) { // one scan only: 0 there is "not measured again"
			bin.Cols["dh"][q], bin.Cols["dtm"][q] = 0x80, 0x80
		}
		if ob[28] != 0 {
			bin.Cols["als"][q] = ob[28]
		}
		put16("el", q, binary.LittleEndian.Uint16(ob[30:]))
		if ob[39] != 0 {
			bin.Cols["loss"][q] = ob[39]
		}
	}
	bin.Hdr.Unk = unk
	// subsidy (peer bin, from the LRU or one fetch)
	if sb, err := neSubBinFullAt(i, j); err == nil && sb != nil {
		bin.Hdr.Sub = map[string]interface{}{"year": sb.Year, "release": sb.Release}
		for q, k := range ord {
			if x := sb.find(cells[k].id); x >= 0 {
				bin.Cols["sub"][q] = sb.Cls[x] & 7
				bin.Cols["scov"][q] = sb.Cov[x]
				if sb.Bio[x] != 255 {
					bin.Cols["bio"][q] = b2u(sb.Bio[x] >= 128)
				}
				bin.Cols["srel"][q] = b2u(sb.Rel[x] < neSubRelDubious)
				bin.Cols["schg"][q] = uint8(min(int(sb.Chg[x]), 5))
				if sb.Snar != nil {
					put16("snar", q, sb.Snar[x])
					put16("snar2", q, sb.Snar2[x])
					bin.Cols["oepul"][q] = sb.Oepul[x]
					bin.Cols["nutz"][q] = sb.Nutz[x]
				}
			} else {
				// the peer holds the bin and has no row for the cell: not claimed
				bin.Cols["sub"][q], bin.Cols["scov"][q] = 0, 0
				if sb.Snar != nil {
					put16("snar", q, 0)
					put16("snar2", q, 0)
					bin.Cols["oepul"][q], bin.Cols["nutz"][q] = 0, 0
				}
			}
		}
	}
	// srtm cells bin: structure heights, roof, canopy, aspect_deg; terrain for cells without an obs row
	if sr := neFidxSrtmFetch(w, s, e, n); sr != nil {
		srGen := sr.effC // the gen the bin's peer bytes first appeared under: a block rebuilt to the same bytes leaves the blob byte-identical
		if srGen == "" {
			srGen = sr.gen
		}
		bin.Hdr.Srtm = map[string]interface{}{"epoch": sr.epoch, "gen": srGen}
		bin.effC, bin.effT = sr.effC, sr.effT
		var th *neTreeH
		if sr.th != nil {
			th = &neTreeH{Off: make([]uint32, 1, len(ord)+1), H: make([]byte, 0, len(sr.th.H))}
		}
		for q, k := range ord {
			x := sr.find(cells[k].id)
			if th != nil {
				if x >= 0 {
					th.H = append(th.H, sr.th.H[sr.th.Off[x]:sr.th.Off[x+1]]...)
				}
				th.Off = append(th.Off, uint32(len(th.H)))
			}
			if x < 0 {
				continue
			}
			if c := sr.cols["bld_h_max"]; c != nil {
				bin.Cols["hb"][q] = c[x]
			}
			if c := sr.cols["bld_h_p50"]; c != nil {
				bin.Cols["hbm"][q] = c[x]
			}
			if c := sr.cols["stories_max"]; c != nil {
				bin.Cols["stor"][q] = c[x]
			}
			if c := sr.cols["roof_dom"]; c != nil {
				bin.Cols["roof"][q] = c[x]
			}
			if c := sr.cols["canopy_h_p90"]; c != nil {
				bin.Cols["hc"][q] = c[x]
			}
			if c := sr.cols["aspect_deg"]; c != nil {
				if c[x] == 254 {
					bin.Cols["asd"][q] = 255
				} else {
					bin.Cols["asd"][q] = c[x]
				}
			}
			if cells[k].obs == nil {
				if c := sr.cols["slope_mean"]; c != nil {
					bin.Cols["sl"][q] = c[x]
				}
				if c := sr.cols["slope_p90"]; c != nil {
					bin.Cols["sl90"][q] = c[x]
				}
				if c := sr.cols["elev_mean"]; c != nil {
					put16("el", q, binary.LittleEndian.Uint16(c[2*x:]))
				}
				if c := sr.cols["aspect_deg"]; c != nil && c[x] != 255 {
					if c[x] == 254 {
						bin.Cols["as"][q] = 8
					} else {
						bin.Cols["as"][q] = uint8(((int(c[x])*2 + 22) / 45) % 8)
					}
				}
			}
		}
		bin.TH = th
		bin.noTH = th == nil && !sr.thSet && len(sr.ids) > 0
	} else {
		bin.noTH = true // the peer did not answer: whatever it holds for this bin is owed, lists included
	}
	// Natura 2000: rasterised rings on a 25 m grid, one lookup per cell centre
	neFidxN2K(bin, cells, ord, w, s, e, n)
	// distance to roads / water (OSM): chamfer transform on the same grid, 1 km margin
	neFidxDist(bin, cells, ord, w, s, e, n)
	// change state from the chunk log
	for _, kg := range KGCodesInBBoxMem(w, s, e, n) {
		c := neChangeGet(kg)
		if c == nil {
			continue
		}
		d, err := c.deltasOf()
		if err != nil {
			continue
		}
		cum := c.cumWin(d, neChangeWin{})
		if len(cum) == 0 {
			continue
		}
		for q, k := range ord {
			if cu := cum[cells[k].id]; cu != nil && cu.Share >= 128 {
				if cu.Confirmed {
					bin.Cols["chg"][q] = 2
				} else if cu.Candidate && bin.Cols["chg"][q] != 2 {
					bin.Cols["chg"][q] = 1
				}
			}
		}
	}
	for q := 0; q < N; q++ {
		if bin.Cols["chg"][q] == 255 {
			bin.Cols["chg"][q] = 0
		}
	}
	// derived: het / edge (exact, the halo supplies the neighbours), cont (flood fill, bit 7 = touches the halo)
	neFidxDerived(bin, cells, ord, dAll, lat)
	// geometry: polynomial (i, j) → frame, hexagon offsets
	if err := neFidxFit(bin, cells, ord, origin); err != nil {
		return nil, err
	}
	return bin, nil
}

// neFidxObsMap — NEO1 v2.4 (41 B) byte offsets → filter columns, verbatim.
// Shared by the bin builder and the national sample (ne_mvt_samp.go) so both
// read the same byte for the same field. Not in the table: als (28, 0 = unknown),
// el (u16 at 30), loss (39, 0 = unknown), o/osh (the lu block at lay.luOff).
var neFidxObsMap = []struct {
	id  string
	off int
}{{"bcov", 17}, {"bn", 18}, {"hmean", 19}, {"h", 20}, {"hmax", 21}, {"tn", 22}, {"ht", 23}, {"canopy", 24}, {"ndvi", 25}, {"ndva", 26}, {"dh", 27}, {"ver", 29}, {"sl", 32}, {"sl90", 33}, {"as", 34}, {"rough", 35}, {"tri", 36}, {"tpi", 37}, {"dtm", 38}, {"phen", 40}}

func b2u(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

func neFidxLUBest(lu []byte) (best, second, sum int) {
	best, second = -1, -1
	for q := 0; q < 9; q++ {
		v := int(lu[q])
		sum += v
		if best < 0 || v > int(lu[best]) {
			second, best = best, q
		} else if second < 0 || v > int(lu[second]) {
			second = q
		}
	}
	return
}

// neFidxDerived — het, edge, cont over the bin + halo lattice.
func neFidxDerived(bin *neFidxBin, cells []neFidxCell, ord []int, d []uint8, lat map[uint32]int32) {
	comp := make([]int32, len(cells)) // cell → component id+1
	var size []int
	var halo []bool
	var stack []int32
	for q, k := range ord {
		c := &cells[k]
		dk := d[k]
		if dk == 255 {
			continue
		}
		var seen [9]bool
		het, edge := 0, 0
		for _, nb := range neFidxNbr {
			x, ok := lat[ijKey(c.i+nb[0], c.j+nb[1])]
			if !ok || d[x] == 255 {
				continue
			}
			if d[x] != dk {
				edge++
				if !seen[d[x]] {
					seen[d[x]] = true
					het++
				}
			}
		}
		bin.Cols["het"][q] = uint8(het)
		bin.Cols["edge"][q] = uint8(edge)
		if comp[k] == 0 {
			id := int32(len(size) + 1)
			n, touch := 0, false
			stack = append(stack[:0], int32(k))
			comp[k] = id
			for len(stack) > 0 {
				x := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				n++
				if cells[x].halo {
					touch = true
				}
				if n >= 64 && touch {
					continue // enough known
				}
				for _, nb := range neFidxNbr {
					y, ok := lat[ijKey(cells[x].i+nb[0], cells[x].j+nb[1])]
					if ok && comp[y] == 0 && d[y] == dk {
						comp[y] = id
						stack = append(stack, y)
					}
				}
			}
			size = append(size, n)
			halo = append(halo, touch)
		}
		cid := comp[k] - 1
		v := size[cid]
		if v > 64 {
			v = 64
		}
		if halo[cid] {
			v |= 128
		}
		bin.Cols["cont"][q] = uint8(v)
	}
}

// neFidxFit — least squares (i, j) → (x, y) in frame units; quadratic when the
// affine residual exceeds 0.3 px at LOD 1 (100 px per unit).
func neFidxFit(bin *neFidxBin, cells []neFidxCell, ord []int, origin h3.Cell) error {
	if len(ord) == 0 {
		bin.Hdr.A = []float64{0, 0, 0, 0, 0, 0}
		bin.Hdr.Hex = [][2]float64{}
		return nil
	}
	for _, q := range ord {
		c := &cells[q]
		c.x, c.y = neGlyphProj(c.lon, c.lat)
	}
	if err := neFidxFitXY(bin, cells, ord); err != nil {
		// one or two cells, or cells on one lattice line (a sliver of the declared view in
		// the bin): the lattice around the origin carries the fit. Without this the bin never
		// built and every cell-exact pass over it ended partial.
		sup, sord, e2 := neFidxFitSupport(cells, ord, origin)
		if e2 != nil {
			return err
		}
		if e2 = neFidxFitXY(bin, sup, sord); e2 != nil {
			return e2
		}
	}
	// hexagon offsets of the origin cell, frame units
	bd, err := origin.Boundary()
	if err != nil || len(bd) < 6 {
		return errors.New("origin boundary")
	}
	ol, oa := neCellCentre(uint64(origin))
	cx, cy := neGlyphProj(ol, oa)
	bin.Hdr.Hex = make([][2]float64, 0, 6)
	for v := 0; v < len(bd) && v < 6; v++ {
		x, y := neGlyphProj(bd[v].Lng, bd[v].Lat)
		bin.Hdr.Hex = append(bin.Hdr.Hex, [2]float64{math.Round((x-cx)*1e5) / 1e5, math.Round((y-cy)*1e5) / 1e5})
	}
	for k := range bin.Hdr.A {
		bin.Hdr.A[k] = math.Round(bin.Hdr.A[k]*1e9) / 1e9
	}
	return nil
}

// neFidxFitSupport — cells[ord] plus the origin and its lattice neighbours (IJ relative to the
// origin, projected), for a fit over cells that do not span the plane.
func neFidxFitSupport(cells []neFidxCell, ord []int, origin h3.Cell) ([]neFidxCell, []int, error) {
	oij, err := h3.CellToLocalIJ(origin, origin)
	if err != nil {
		return nil, nil, err
	}
	sup := make([]neFidxCell, 0, len(ord)+7)
	for _, q := range ord {
		sup = append(sup, cells[q])
	}
	for _, d := range [][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}, {-1, 0}, {0, -1}, {-1, -1}} {
		c, err := h3.LocalIJToCell(origin, h3.CoordIJ{I: oij.I + d[0], J: oij.J + d[1]})
		if err != nil {
			continue
		}
		lon, lat := neCellCentre(uint64(c))
		x, y := neGlyphProj(lon, lat)
		sup = append(sup, neFidxCell{i: int32(d[0]), j: int32(d[1]), x: x, y: y})
	}
	sord := make([]int, len(sup))
	for k := range sord {
		sord[k] = k
	}
	return sup, sord, nil
}

// neFidxFitXY — the least-squares part of neFidxFit over cells' (x, y): affine, or quadratic when
// the affine residual exceeds 0.3 px at LOD 1 (100 px per unit). Pure; testable without a frame.
func neFidxFitXY(bin *neFidxBin, cells []neFidxCell, ord []int) error {
	n := len(ord)
	if n == 0 {
		bin.Hdr.A = []float64{0, 0, 0, 0, 0, 0}
		return nil
	}
	step := 1
	if n > 2000 {
		step = n / 2000
	}
	fit := func(quad bool) ([]float64, float64) {
		m := 3
		if quad {
			m = 6
		}
		basis := func(i, j float64) []float64 {
			if quad {
				return []float64{1, i, j, i * i, i * j, j * j}
			}
			return []float64{1, i, j}
		}
		var ata [6][6]float64
		var atx, aty [6]float64
		for q := 0; q < n; q += step {
			c := &cells[ord[q]]
			b := basis(float64(c.i), float64(c.j))
			for r := 0; r < m; r++ {
				for s := 0; s < m; s++ {
					ata[r][s] += b[r] * b[s]
				}
				atx[r] += b[r] * c.x
				aty[r] += b[r] * c.y
			}
		}
		ax := neSolve(ata, atx, m)
		ay := neSolve(ata, aty, m)
		if ax == nil || ay == nil {
			return nil, math.Inf(1)
		}
		res := 0.0
		for q := 0; q < n; q += step {
			c := &cells[ord[q]]
			b := basis(float64(c.i), float64(c.j))
			px, py := 0.0, 0.0
			for r := 0; r < m; r++ {
				px += ax[r] * b[r]
				py += ay[r] * b[r]
			}
			if d := math.Hypot(px-c.x, py-c.y); d > res {
				res = d
			}
		}
		return append(ax, ay...), res
	}
	a, res := fit(false)
	if a == nil || res*100 > 0.3 {
		if a2, res2 := fit(true); a2 != nil && res2 < res {
			a, res = a2, res2
		}
	}
	if a == nil {
		return errors.New("fit failed")
	}
	bin.Hdr.A = a
	bin.Hdr.ResPx = math.Round(res*100*1000) / 1000
	return nil
}

// neSolve — Gaussian elimination with partial pivoting, m ≤ 6.
func neSolve(a [6][6]float64, b [6]float64, m int) []float64 {
	for c := 0; c < m; c++ {
		p := c
		for r := c + 1; r < m; r++ {
			if math.Abs(a[r][c]) > math.Abs(a[p][c]) {
				p = r
			}
		}
		if math.Abs(a[p][c]) < 1e-12 {
			return nil
		}
		a[c], a[p] = a[p], a[c]
		b[c], b[p] = b[p], b[c]
		for r := c + 1; r < m; r++ {
			f := a[r][c] / a[c][c]
			for s := c; s < m; s++ {
				a[r][s] -= f * a[c][s]
			}
			b[r] -= f * b[c]
		}
	}
	x := make([]float64, m)
	for r := m - 1; r >= 0; r-- {
		x[r] = b[r]
		for s := r + 1; s < m; s++ {
			x[r] -= a[r][s] * x[s]
		}
		x[r] /= a[r][r]
	}
	return x
}

// ── raster helpers (25 m grid over a lon/lat box) ────────────────────────────

type neGrid struct {
	w, s   float64
	dx, dy float64 // degrees per pixel
	gw, gh int
	v      []uint8
}

func newNEGrid(w, s, e, n float64) *neGrid {
	mLon, mLat := metresPerDeg((s + n) / 2)
	g := &neGrid{w: w, s: s, dx: neFidxGridM / mLon, dy: neFidxGridM / mLat}
	g.gw = int(math.Ceil((e-w)/g.dx)) + 1
	g.gh = int(math.Ceil((n-s)/g.dy)) + 1
	g.v = make([]uint8, g.gw*g.gh)
	return g
}

func (g *neGrid) at(lon, lat float64) (int, int, bool) {
	x, y := int(math.Floor((lon-g.w)/g.dx)), int(math.Floor((lat-g.s)/g.dy))
	return x, y, x >= 0 && y >= 0 && x < g.gw && y < g.gh
}

// fillRings — even-odd scanline fill of a set of rings (lon/lat) with value v.
func (g *neGrid) fillRings(rings [][][]float64, v uint8) {
	var xs []float64
	for y := 0; y < g.gh; y++ {
		cy := g.s + (float64(y)+0.5)*g.dy
		xs = xs[:0]
		for _, r := range rings {
			for k := 0; k < len(r); k++ {
				p, q := r[k], r[(k+1)%len(r)]
				if len(p) < 2 || len(q) < 2 || (p[1] > cy) == (q[1] > cy) {
					continue
				}
				xs = append(xs, p[0]+(cy-p[1])/(q[1]-p[1])*(q[0]-p[0]))
			}
		}
		if len(xs) < 2 {
			continue
		}
		sort.Float64s(xs)
		for k := 0; k+1 < len(xs); k += 2 {
			x0 := int(math.Ceil((xs[k]-g.w)/g.dx - 0.5))
			x1 := int(math.Floor((xs[k+1]-g.w)/g.dx - 0.5))
			if x0 < 0 {
				x0 = 0
			}
			if x1 >= g.gw {
				x1 = g.gw - 1
			}
			for x := x0; x <= x1; x++ {
				g.v[y*g.gw+x] = v
			}
		}
	}
}

// line — Bresenham over a lon/lat segment.
func (g *neGrid) line(x0, y0, x1, y1 float64, v uint8) {
	ax, ay := (x0-g.w)/g.dx, (y0-g.s)/g.dy
	bx, by := (x1-g.w)/g.dx, (y1-g.s)/g.dy
	steps := int(math.Max(math.Abs(bx-ax), math.Abs(by-ay))) + 1
	if steps > 100000 {
		return
	}
	for k := 0; k <= steps; k++ {
		t := float64(k) / float64(steps)
		x, y := int(math.Floor(ax+(bx-ax)*t)), int(math.Floor(ay+(by-ay)*t))
		if x >= 0 && y >= 0 && x < g.gw && y < g.gh {
			g.v[y*g.gw+x] = v
		}
	}
}

// chamfer — distance (in pixels, 3-4 chamfer / 3) to the nearest set pixel; inf = none.
func (g *neGrid) chamfer() []float32 {
	const inf = float32(1e9)
	d := make([]float32, len(g.v))
	for k, v := range g.v {
		if v != 0 {
			d[k] = 0
		} else {
			d[k] = inf
		}
	}
	W := g.gw
	mn := func(a, b float32) float32 {
		if a < b {
			return a
		}
		return b
	}
	for y := 0; y < g.gh; y++ {
		for x := 0; x < W; x++ {
			k := y*W + x
			if x > 0 {
				d[k] = mn(d[k], d[k-1]+1)
			}
			if y > 0 {
				d[k] = mn(d[k], d[k-W]+1)
				if x > 0 {
					d[k] = mn(d[k], d[k-W-1]+1.3333)
				}
				if x+1 < W {
					d[k] = mn(d[k], d[k-W+1]+1.3333)
				}
			}
		}
	}
	for y := g.gh - 1; y >= 0; y-- {
		for x := W - 1; x >= 0; x-- {
			k := y*W + x
			if x+1 < W {
				d[k] = mn(d[k], d[k+1]+1)
			}
			if y+1 < g.gh {
				d[k] = mn(d[k], d[k+W]+1)
				if x+1 < W {
					d[k] = mn(d[k], d[k+W+1]+1.3333)
				}
				if x > 0 {
					d[k] = mn(d[k], d[k+W-1]+1.3333)
				}
			}
		}
	}
	return d
}

// neFidxN2K — n2k (type 1..3 / 0), n2ks (site index into the header list).
func neFidxN2K(bin *neFidxBin, cells []neFidxCell, ord []int, w, s, e, n float64) {
	loadNatura2000()
	for q := range ord {
		bin.Cols["n2k"][q] = 0
		bin.Cols["n2kt"][q] = 0
	}
	if !natura2000Loaded {
		return
	}
	var g *neGrid
	for si := range natura2000Sites {
		st := &natura2000Sites[si]
		if st.MaxLon < w || st.MinLon > e || st.MaxLat < s || st.MinLat > n {
			continue
		}
		if g == nil {
			g = newNEGrid(w, s, e, n)
		} else {
			for k := range g.v {
				g.v[k] = 0
			}
		}
		for _, poly := range st.Polygons {
			g.fillRings(poly, 1)
		}
		idx := -1
		typ := uint8(0)
		switch st.SiteType {
		case "A":
			typ = 1
		case "B":
			typ = 2
		case "C":
			typ = 3
		}
		for q, k := range ord {
			x, y, ok := g.at(cells[k].lon, cells[k].lat)
			if !ok || g.v[y*g.gw+x] == 0 {
				continue
			}
			if idx < 0 {
				idx = len(bin.Hdr.N2K)
				bin.Hdr.N2K = append(bin.Hdr.N2K, st.SiteCode)
			}
			if bin.Cols["n2k"][q] == 0 || typ == 3 {
				bin.Cols["n2k"][q] = 1
				bin.Cols["n2kt"][q] = typ
			}
			if bin.Cols["n2ks"][q] == 255 && idx < 255 {
				bin.Cols["n2ks"][q] = uint8(idx)
			}
		}
	}
}

// neFidxDist — rd / wat distance classes from OSM lines + water areas, 1 km margin.
func neFidxDist(bin *neFidxBin, cells []neFidxCell, ord []int, w, s, e, n float64) {
	if osmDB == nil {
		return
	}
	mLon, mLat := metresPerDeg((s + n) / 2)
	px, py := 1050/mLon, 1050/mLat
	W, S, E, N := w-px, s-py, e+px, n+py
	rd, wt := newNEGrid(W, S, E, N), newNEGrid(W, S, E, N)
	rows, err := osmDB.Query(`
		SELECT l.cat, l.major, l.fclass, l.coords
		FROM osm_lines_rtree rt JOIN osm_lines l ON l.id = rt.id
		WHERE rt.max_lon >= ? AND rt.min_lon <= ? AND rt.max_lat >= ? AND rt.min_lat <= ?
		  AND l.cat IN ('road','water')`, W, E, S, N)
	if err != nil {
		return
	}
	any := false
	for rows.Next() {
		var cat, fclass string
		var major int
		var coords []byte
		if rows.Scan(&cat, &major, &fclass, &coords) != nil {
			continue
		}
		g := wt
		if cat == "road" {
			if cls, ok := neRoadClassOf(cat, major, fclass); !ok || cls == neRoadMinor {
				continue
			}
			g = rd
		}
		pts := unpackCoords(coords)
		for k := 1; k < len(pts); k++ {
			g.line(pts[k-1][0], pts[k-1][1], pts[k][0], pts[k][1], 1)
		}
		any = true
	}
	rows.Close()
	if OSMAreasReady() {
		if areas, _, err := OSMAreasInBBox(W, S, E, N, map[string]bool{"water": true}, false, 2000); err == nil {
			for _, a := range areas {
				for _, poly := range a.Geom {
					rings := make([][][]float64, 0, len(poly))
					for _, r := range poly {
						ring := make([][]float64, len(r))
						for k, p := range r {
							ring[k] = []float64{p[0], p[1]}
						}
						rings = append(rings, ring)
					}
					wt.fillRings(rings, 1)
				}
				any = true
			}
		}
	}
	_ = any
	dr, dw := rd.chamfer(), wt.chamfer()
	bucket := func(d float32) uint8 {
		m := float64(d) * neFidxGridM
		if d >= 1e8 {
			m = 1e9
		}
		return uint8(neFiltBucketOf(neFiltDistEdges, m))
	}
	rg := remoteGridGet()
	for q, k := range ord {
		if x, y, ok := rd.at(cells[k].lon, cells[k].lat); ok {
			bin.Cols["rd"][q] = bucket(dr[y*rd.gw+x])
			bin.Cols["wat"][q] = bucket(dw[y*wt.gw+x])
		}
		if v := rg.At(cells[k].lon, cells[k].lat); v >= 0 {
			bin.Cols["rem"][q] = uint8(v)
		}
	}
}

// ── srtm cells bin ───────────────────────────────────────────────────────────

type neFidxSrtm struct {
	epoch string
	gen   string // X-Cells-Gen of the block body (manifest-checked in neFidxSrtmBlkLRU.get)
	ids   []uint64
	cols  map[string][]byte
	th    *neTreeH // tree_h_n + tree_h when asked for and served
	effC  string   // effective gens (ne_glyph_fidx_eff.go): the block gen under which these fixed columns / these
	effT  string   // columns + lists first appeared — what a bin built from this body is filed under
	stale bool     // the body is the block's previous generation (X-Cells-Stale; ne_glyph_fidx_blocks.go, neFidxPend)
	thSet bool     // the body answered the tree field set (lists present, or no apex in the bin): nothing is owed
}

func (s *neFidxSrtm) find(id uint64) int {
	k := sort.Search(len(s.ids), func(i int) bool { return s.ids[i] >= id })
	if k < len(s.ids) && s.ids[k] == id {
		return k
	}
	return -1
}

// neFidxSrtmFetch — one aligned 0.025° bin from {OBS_NAME}. The peer serves
// a whole 0.1° block (16 bins, NEXB) in one body, so a miss fetches the block
// the bin lies in and fills all 16 per-bin entries of neFidxSrtmBlk (single
// flight per block); the other 15 bins of the same view then cost nothing.
// nil when the peer is down (remembered for 2 min) or the body is not what
// we expect; a peer without block mode (400/404 on &block=1) falls back to
// the single-bin NEX1 request.
func neFidxSrtmFetch(w, s, e, n float64) *neFidxSrtm {
	if time.Since(neFidxSrtmDown.get()) < 2*time.Minute {
		return nil
	}
	i, j := int(math.Floor(w/neFidxBinDeg+0.5)), int(math.Floor(s/neFidxBinDeg+0.5))
	key := fmt.Sprintf("%d/%d", i, j)
	if neFidxBuildingFor(i>>2, j>>2) > 0 {
		return nil // 503 + Retry-After: the peer has nothing stored for the block yet — no request until then
	}
	wantTH := neTreeHMode()
	if v, ok := neFidxSrtmBlk.get(key); ok && (!wantTH || v.thSet || len(v.ids) == 0 || neTreeHOwed(i, j)) {
		neFidxSrtmBlkHits.Add(1)
		return v
	}
	if neFidxSrtmBlockFetch(i, j) {
		if v, ok := neFidxSrtmBlk.get(key); ok {
			return v
		}
	}
	if neFidxBuildingFor(i>>2, j>>2) > 0 {
		return nil
	}
	treeSet := neTreeHMode()
	url := fmt.Sprintf("%s?bbox=%.3f,%.3f,%.3f,%.3f&format=bin&fields=%s", peers().ObsAPI+"/api/v1/cells", w, s, e, n, neTreeHFields())
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", "umfeld-at/fidx (+"+publicURL()+")")
	resp, err := neFidxClient.Do(req)
	if err != nil {
		neFidxSrtmDown.set(time.Now())
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		neFidxSrtmEpochStore(resp.Header.Get("X-Cells-Epoch"))
		return &neFidxSrtm{epoch: resp.Header.Get("X-Cells-Epoch"), cols: map[string][]byte{}}
	}
	if resp.StatusCode != 200 {
		neFidxSrtmDown.set(time.Now())
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil
	}
	out := neFidxSrtmParse(body, resp.Header.Get("X-Cells-Epoch"))
	if out != nil {
		out.thSet = treeSet && (out.th != nil || len(out.ids) == 0)
		neFidxSrtmBlk.put(key, out)
	}
	return out
}

// neFidxSrtmBlk — parsed srtm bins keyed "i/j" (0.025° bin), filled 16 at a
// time by the block fetch. Bounded by count (768 bins ≈ 48 blocks ≈ 60 MB
// parsed — a desktop view at z≈9 spans ~30 blocks plus the ring; 16 blocks
// thrashed), 15 min TTL so a new peer generation is picked up; size on the
// inflight page under ne_fidx.srtm_blk.
var (
	neFidxSrtmBlk         = newNeFidxSrtmBlkLRU(768, 15*time.Minute)
	neFidxSrtmBlkHits     atomic.Int64
	neFidxSrtmBlkFetches  atomic.Int64
	neFidxSrtmBlkFallback atomic.Int64 // v2 bodies that failed their id checksum (re-asked with ids=1)
	neFidxSrtmBlkMu       sync.Mutex
	neFidxSrtmBlkFlight   = map[string]*sync.WaitGroup{}
	neFidxSrtmNoBlock     atomicTime // peer answered 400/404/405 to &block=1 → single bins for 10 min
)

type neFidxSrtmBlkEnt struct {
	v  *neFidxSrtm
	at time.Time
}

type neFidxSrtmBlkLRU struct {
	mu    sync.Mutex
	cap   int
	ttl   time.Duration
	m     map[string]*neFidxSrtmBlkEnt
	order []string
}

func newNeFidxSrtmBlkLRU(cap int, ttl time.Duration) *neFidxSrtmBlkLRU {
	return &neFidxSrtmBlkLRU{cap: cap, ttl: ttl, m: map[string]*neFidxSrtmBlkEnt{}}
}

func (l *neFidxSrtmBlkLRU) get(k string) (*neFidxSrtm, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.m[k]
	if e == nil {
		return nil, false
	}
	if time.Since(e.at) > l.ttl || l.staleGen(k, e.v) {
		delete(l.m, k)
		for p := range l.order {
			if l.order[p] == k {
				l.order = append(l.order[:p], l.order[p+1:]...)
				break
			}
		}
		return nil, false
	}
	// a hit moves the bin to the back: the cache is LRU, not FIFO — a block in use is not the first to go
	for p := len(l.order) - 1; p >= 0; p-- {
		if l.order[p] == k {
			if p < len(l.order)-1 {
				copy(l.order[p:], l.order[p+1:])
				l.order[len(l.order)-1] = k
			}
			break
		}
	}
	return e.v, true
}

// staleGen — the manifest knows the block's gen and the parsed body carries another: a miss (bin key "i/j").
func (l *neFidxSrtmBlkLRU) staleGen(k string, v *neFidxSrtm) bool {
	if v == nil || v.gen == "" {
		return false
	}
	var i, j int
	if _, err := fmt.Sscanf(k, "%d/%d", &i, &j); err != nil {
		return false
	}
	if v.stale {
		return !neFidxPendIs(i>>2, j>>2) // a previous-generation body is good exactly as long as the peer is rebuilding the block
	}
	g := neFidxBlockGenRaw(i>>2, j>>2)
	return g != "" && g != v.gen
}

// drop — forget one bin (a block the manifest says was rebuilt).
func (l *neFidxSrtmBlkLRU) drop(k string) {
	l.mu.Lock()
	delete(l.m, k)
	l.mu.Unlock()
}

// has — is the bin parsed and live? Does not touch the LRU order.
func (l *neFidxSrtmBlkLRU) has(k string) bool {
	l.mu.Lock()
	e := l.m[k]
	l.mu.Unlock()
	return e != nil && time.Since(e.at) <= l.ttl && !l.staleGen(k, e.v)
}

// neFidxSrtmBlkHasBlock — are all 16 bins of block (bi,bj) parsed and live? Only then may a recheck be
// conditional: a 304 leaves the bins on hand standing, and a held block outlives the LRU's TTL by hours.
func neFidxSrtmBlkHasBlock(bi, bj int) bool {
	for a := 0; a < 4; a++ {
		for c := 0; c < 4; c++ {
			if !neFidxSrtmBlk.has(fmt.Sprintf("%d/%d", 4*bi+a, 4*bj+c)) {
				return false
			}
		}
	}
	return true
}

func (l *neFidxSrtmBlkLRU) put(k string, v *neFidxSrtm) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.m[k]; !ok {
		l.order = append(l.order, k)
	}
	l.m[k] = &neFidxSrtmBlkEnt{v: v, at: time.Now()}
	for len(l.order) > l.cap {
		if _, live := l.m[l.order[0]]; live {
			delete(l.m, l.order[0])
		}
		l.order = l.order[1:]
	}
}

func (l *neFidxSrtmBlkLRU) stats() map[string]interface{} {
	l.mu.Lock()
	n, bytes := len(l.m), 0
	for _, e := range l.m {
		bytes += 8 * len(e.v.ids)
		for _, c := range e.v.cols {
			bytes += len(c)
		}
	}
	l.mu.Unlock()
	return map[string]interface{}{"bins": n, "cap": l.cap, "bytes": bytes,
		"hits": neFidxSrtmBlkHits.Load(), "block_fetches": neFidxSrtmBlkFetches.Load(), "block_id_fallback": neFidxSrtmBlkFallback.Load()}
}

// neFidxSrtmBlockFetch — GET the 0.1° block holding bin (i,j) with &block=1
// (NEXB: 'NEXB' u32 hlen header{bins:[{i,j,off,len,n}]} frames…; frame_k is a
// NEX1 body), parse the 16 frames into neFidxSrtmBlk. true when the block was
// fetched (every bin of it is now cached, possibly as an empty bin).
func neFidxSrtmBlockFetch(i, j int) bool {
	if time.Since(neFidxSrtmNoBlock.get()) < 10*time.Minute {
		return false
	}
	bi, bj := int(math.Floor(float64(i)/4)), int(math.Floor(float64(j)/4))
	bkey := fmt.Sprintf("%d/%d", bi, bj)
	neFidxSrtmBlkMu.Lock()
	if wg := neFidxSrtmBlkFlight[bkey]; wg != nil {
		neFidxSrtmBlkMu.Unlock()
		wg.Wait()
		return true
	}
	wg := &sync.WaitGroup{}
	wg.Add(1)
	neFidxSrtmBlkFlight[bkey] = wg
	neFidxSrtmBlkMu.Unlock()
	defer func() {
		neFidxSrtmBlkMu.Lock()
		delete(neFidxSrtmBlkFlight, bkey)
		neFidxSrtmBlkMu.Unlock()
		wg.Done()
	}()
	neTreeHLastBlk.Store(bkey)
	if neTreeHMode() {
		// the tree set runs detached; the foreground gives it the hedge, then goes on with the prebuilt set
		if neTreeHAwait(bi, bj) {
			return true
		}
		if neFidxSrtmBlk.has(fmt.Sprintf("%d/%d", i, j)) {
			return true // the prebuilt block is parsed already: the lists are owed, nothing else to fetch
		}
	}
	ok, _ := neFidxSrtmBlockGet(bi, bj, false)
	return ok
}

// neFidxSrtmBlockGet — one block body into neFidxSrtmBlk. tree = with the apex
// lists (the detached fetch of ne_tree_h.go: its own long deadline, and a
// failure blames nothing but the block — neither "peer down" nor "no block
// mode"); noCol = a 200 whose bins carry cells but no lists.
func neFidxSrtmBlockGet(bi, bj int, tree bool) (ok, noCol bool) {
	w, s := float64(bi)*0.1, float64(bj)*0.1
	flds, cl, ua := neFidxSrtmFlds, neFidxClient, "umfeld-at/fidx"
	if tree {
		flds, cl, ua = neFidxSrtmFlds+","+neTreeHField, neTreeHClient, "umfeld-at/fidx-trees"
	}
	url := fmt.Sprintf("%s?bbox=%.3f,%.3f,%.3f,%.3f&format=bin&block=1&fields=%s", peers().ObsAPI+"/api/v1/cells", w, s, w+0.1, s+0.1, flds)
	t0 := time.Now()
	why := func(what string) {
		if tree {
			log.Printf("fidx srtm block %d/%d +tree_h: %s after %.1fs", bi, bj, what, time.Since(t0).Seconds())
		}
	}
	down := func(what string) {
		why(what)
		if !tree {
			neFidxSrtmDown.set(time.Now())
		}
	}
	noBlock := func(what string) {
		why(what)
		if !tree {
			neFidxSrtmNoBlock.set(time.Now())
		}
	}
	effMoved := false
	put := func(k string, v *neFidxSrtm) {
		v.thSet = tree
		neFidxSrtmPutMu.Lock()
		defer neFidxSrtmPutMu.Unlock()
		var bi2, bj2 int
		if _, err := fmt.Sscanf(k, "%d/%d", &bi2, &bj2); err == nil && neFidxEffNote(bi2, bj2, v) {
			effMoved = true
		}
		if !tree {
			if old, ok := neFidxSrtmBlk.get(k); ok && old.thSet && (old.gen == v.gen || v.stale) {
				return // the tree set won the race after all: never put the list-less twin over it
			}
		}
		neFidxSrtmBlk.put(k, v)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if attempt == 1 {
			url += "&ids=1" // the v2 body failed its id checksum → the peer's v1 frames with ids
			neFidxSrtmBlkFallback.Add(1)
		}
		req, _ := http.NewRequest("GET", url, nil)
		req.Header.Set("User-Agent", ua+" (+"+publicURL()+")")
		if tag := neFidxPendETag(bi, bj, tree); tag != "" && attempt == 0 && neFidxSrtmBlkHasBlock(bi, bj) {
			req.Header.Set("If-None-Match", tag) // a recheck of a block held in its previous generation
		}
		resp, err := cl.Do(req)
		if err != nil {
			down(err.Error())
			return false, false
		}
		neFidxSrtmBlkFetches.Add(1)
		ep, gen := resp.Header.Get("X-Cells-Epoch"), resp.Header.Get("X-Cells-Gen")
		stale, ra := resp.Header.Get("X-Cells-Stale") == "1", neFidxRetryAfter(resp.Header.Get("Retry-After"), resp.Header.Get("X-Cells-Hold") == "1")
		empty := func() (bool, bool) {
			neFidxPendClear(bi, bj)
			neFidxSrtmEpochStore(ep)
			for a := 0; a < 4; a++ {
				for b := 0; b < 4; b++ {
					put(fmt.Sprintf("%d/%d", 4*bi+a, 4*bj+b), &neFidxSrtm{epoch: ep, gen: gen, cols: map[string][]byte{}})
				}
			}
			return true, false
		}
		switch resp.StatusCode {
		case 200:
		case 404:
			// no cells in the whole block — or no block mode; the body tells
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if strings.Contains(strings.ToLower(string(body)), "block") {
				noBlock("404 no block mode")
				return false, false
			}
			return empty()
		case 304:
			resp.Body.Close()
			neFidxPendTouch(bi, bj, ra) // still the previous generation: the bins on hand stand
			return true, false
		case 503:
			// nothing stored for this block and field set yet; the request queued it at the peer
			resp.Body.Close()
			why("503 building, again in " + ra.String())
			neFidxBuildingSet(bi, bj, ra)
			return false, false
		case 400, 405:
			resp.Body.Close()
			noBlock("HTTP " + strconv.Itoa(resp.StatusCode))
			return false, false
		default:
			resp.Body.Close()
			down("HTTP " + strconv.Itoa(resp.StatusCode))
			return false, false
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		if err != nil {
			down("body: " + err.Error()) // a body cut by the deadline is a slow peer, not a peer without block mode
			return false, false
		}
		if len(body) < 8 || string(body[:4]) != "NEXB" {
			noBlock("not a NEXB body")
			return false, false
		}
		bins, ver, ok := neFidxBlockParse(body, ep, bi, bj)
		if !ok {
			if ver == 2 && attempt == 0 {
				log.Printf("fidx srtm block %d/%d: v2 id checksum mismatch → ids=1", bi, bj)
				continue
			}
			return false, false
		}
		if tree {
			for _, v := range bins {
				if len(v.ids) > 0 && v.th == nil {
					return false, true // the peer answered the tree set without the column
				}
			}
		}
		seen := map[string]bool{}
		for k, v := range bins {
			seen[k] = true
			v.gen, v.stale = gen, stale
			put(k, v)
		}
		// bins the header does not list hold no cells
		for a := 0; a < 4; a++ {
			for b := 0; b < 4; b++ {
				if k := fmt.Sprintf("%d/%d", 4*bi+a, 4*bj+b); !seen[k] {
					put(k, &neFidxSrtm{epoch: ep, gen: gen, stale: stale, cols: map[string][]byte{}})
				}
			}
		}
		what := ""
		if tree {
			what = " +tree_h"
		}
		neFidxSrtmEpochStore(ep)
		if effMoved {
			neMVTStateMemoDrop()
		}
		if stale {
			neFidxPendSet(bi, bj, gen, resp.Header.Get("ETag"), tree, ra)
			what += " (previous generation)"
		} else {
			neFidxPendClear(bi, bj)
		}
		log.Printf("fidx srtm block %d/%d%s: v%d %d bins %d KB %.0f ms gen=%s", bi, bj, what, ver, len(bins), len(body)>>10, float64(time.Since(t0).Milliseconds()), gen)
		return true, false
	}
	return false, false
}

var neFidxSrtmPutMu sync.Mutex // put-if-not-better across the tree-set and the prebuilt body of one block

// neFidxBlockParse — one NEXB body → bins (key "i/j"). Two forms (docs/ne-filter.md §8.1):
//
//	v1: header {bins:[{i,j,off,len}]} and one NEX1 frame (with ids) per bin;
//	v2: header {v:2, ids:"bitmap", present_bytes, columns[], bins:[{i,j,n,row0,ids_xor}]},
//	    then a present bitmap over the SHARED ENUMERATION (all res-12 cells whose centre
//	    lies in the half-open bin, ascending H3, bins concatenated in header order) and the
//	    planar columns of the present rows. We rebuild the ids from the enumeration and
//	    verify each bin's XOR checksum; ok=false on any mismatch (the caller re-asks with ids=1).
func neFidxBlockParse(body []byte, ep string, bi, bj int) (map[string]*neFidxSrtm, int, bool) {
	hl := int(binary.LittleEndian.Uint32(body[4:]))
	if 8+hl > len(body) {
		return nil, 0, false
	}
	var hdr struct {
		V            int    `json:"v"`
		IDs          string `json:"ids"`
		PresentBytes int    `json:"present_bytes"`
		Columns      []struct {
			Name   string `json:"name"`
			Dtype  string `json:"dtype"`
			Bytes  int    `json:"bytes"`
			Shape  string `json:"shape"` // "ragged": lists back to back, lengths in the `counts` column
			Counts string `json:"counts"`
		} `json:"columns"`
		Bins []struct {
			I, J   int
			Off    int    `json:"off"`
			Len    int    `json:"len"`
			N      int    `json:"n"`
			Row0   int    `json:"row0"`
			IDsXor string `json:"ids_xor"`
		} `json:"bins"`
	}
	if json.Unmarshal(body[8:8+hl], &hdr) != nil || len(hdr.Bins) == 0 {
		return nil, 0, false
	}
	base := 8 + hl
	out := map[string]*neFidxSrtm{}
	if hdr.V < 2 || hdr.IDs != "bitmap" {
		for _, b := range hdr.Bins {
			o, e := base+b.Off, base+b.Off+b.Len
			if b.Off < 0 || b.Len < 0 || e > len(body) {
				continue
			}
			k := fmt.Sprintf("%d/%d", b.I, b.J)
			if b.Len == 0 {
				out[k] = &neFidxSrtm{epoch: ep, cols: map[string][]byte{}}
				continue
			}
			if v := neFidxSrtmParse(body[o:e], ep); v != nil {
				out[k] = v
			} else {
				out[k] = &neFidxSrtm{epoch: ep, cols: map[string][]byte{}}
			}
		}
		return out, 1, true
	}
	// v2
	if hdr.PresentBytes < 0 || base+hdr.PresentBytes > len(body) {
		return nil, 2, false
	}
	bitmap := body[base : base+hdr.PresentBytes]
	o := base + hdr.PresentBytes
	cols := map[string][]byte{}
	rowsTotal := 0
	for _, c := range hdr.Columns {
		if c.Bytes < 0 || o+c.Bytes > len(body) {
			return nil, 2, false
		}
		cols[c.Name] = body[o : o+c.Bytes]
		o += c.Bytes
		if c.Name == "id" || c.Shape == "ragged" {
			continue
		}
		sz := 1
		if c.Dtype == "u16" || c.Dtype == "i16" {
			sz = 2
		}
		if r := c.Bytes / sz; rowsTotal == 0 || r < rowsTotal {
			rowsTotal = r
		}
	}
	// the ragged tree lists: offsets over all rows from the counts column
	var thAll *neTreeH
	if cnt, th := cols["tree_h_n"], cols["tree_h"]; cnt != nil && th != nil && len(cnt) == 2*rowsTotal {
		thAll = neTreeHFromCounts(cnt, th)
	}
	bit, row := 0, 0
	for _, b := range hdr.Bins {
		k := fmt.Sprintf("%d/%d", b.I, b.J)
		w, s := float64(b.I)*neFidxBinDeg, float64(b.J)*neFidxBinDeg
		enum := neBBoxCells(w, s, w+neFidxBinDeg, s+neFidxBinDeg)
		if b.N != len(enum) {
			// n = present rows of a sparse bin? only the all-present form is defined; anything else → ids
			if b.N > len(enum) || (bit+len(enum)+7)/8 > len(bitmap) {
				return nil, 2, false
			}
		}
		if (bit+len(enum)+7)/8 > len(bitmap) {
			return nil, 2, false
		}
		v := &neFidxSrtm{epoch: ep, cols: map[string][]byte{}}
		var xor uint64
		r0 := row
		for q, id := range enum {
			if bitmap[(bit+q)>>3]&(1<<uint((bit+q)&7)) != 0 {
				v.ids = append(v.ids, id)
				xor ^= id
				row++
			}
		}
		bit += len(enum)
		if row > rowsTotal || len(v.ids) != b.N || fmt.Sprintf("%016x", xor) != strings.ToLower(b.IDsXor) {
			return nil, 2, false
		}
		for _, c := range hdr.Columns {
			if c.Name == "id" || c.Shape == "ragged" {
				continue
			}
			sz := 1
			if c.Dtype == "u16" || c.Dtype == "i16" {
				sz = 2
			}
			v.cols[c.Name] = cols[c.Name][r0*sz : row*sz]
		}
		if thAll != nil {
			a := thAll.Off[r0]
			off := make([]uint32, row-r0+1)
			for q := range off {
				off[q] = thAll.Off[r0+q] - a
			}
			v.th = &neTreeH{Off: off, H: thAll.H[a:thAll.Off[row]]}
		}
		out[k] = v
	}
	return out, 2, true
}

// neFidxSrtmParse — one NEX1 body (header JSON with columns[], ids as u64
// deltas, then planar columns) → rows sorted by id. nil when malformed.
func neFidxSrtmParse(body []byte, ep string) *neFidxSrtm {
	return neFidxSrtmParse2(body, ep, neFidxSrtmEpochStore)
}

// neFidxSrtmParseQuiet — the same without touching the index's epoch (columns that are no part of the index).
func neFidxSrtmParseQuiet(body []byte) *neFidxSrtm {
	return neFidxSrtmParse2(body, "", func(string) {})
}

func neFidxSrtmParse2(body []byte, ep string, epoch func(string)) *neFidxSrtm {
	if len(body) < 8 || string(body[:4]) != "NEX1" {
		return nil
	}
	hl := int(binary.LittleEndian.Uint32(body[4:]))
	if 8+hl > len(body) {
		return nil
	}
	var hdr struct {
		N       int    `json:"n"`
		Epoch   string `json:"epoch"`
		IDs     string `json:"ids"`
		Columns []struct {
			Name  string `json:"name"`
			Dtype string `json:"dtype"`
			Bytes int    `json:"bytes"`
			Shape string `json:"shape"`
		} `json:"columns"`
	}
	if json.Unmarshal(body[8:8+hl], &hdr) != nil {
		return nil
	}
	var ragged []byte
	if ep == "" {
		ep = hdr.Epoch
	}
	epoch(ep)
	out := &neFidxSrtm{epoch: ep, cols: map[string][]byte{}}
	o := 8 + hl
	for _, c := range hdr.Columns {
		if c.Bytes < 0 || o+c.Bytes > len(body) {
			return nil
		}
		seg := body[o : o+c.Bytes]
		o += c.Bytes
		if c.Name == "id" {
			out.ids = make([]uint64, hdr.N)
			var acc uint64
			if strings.Contains(hdr.IDs, "varint") {
				// delta-coded LEB128 (the national sample)
				p := 0
				for k := 0; k < hdr.N; k++ {
					v, w := binary.Uvarint(seg[p:])
					if w <= 0 {
						return nil
					}
					p += w
					acc += v
					out.ids[k] = acc
				}
				continue
			}
			if c.Bytes != 8*hdr.N {
				return nil
			}
			for k := 0; k < hdr.N; k++ {
				v := binary.LittleEndian.Uint64(seg[8*k:])
				if k == 0 || hdr.IDs != "delta_u64" {
					acc = v
				} else {
					acc += v
				}
				out.ids[k] = acc
			}
			continue
		}
		if c.Shape == "ragged" || c.Name == "tree_h" {
			if c.Name == "tree_h" {
				ragged = seg
			}
			continue
		}
		sz := 1
		if c.Dtype == "u16" || c.Dtype == "i16" {
			sz = 2
		}
		if c.Bytes != sz*hdr.N {
			continue
		}
		out.cols[c.Name] = seg
	}
	if cnt := out.cols["tree_h_n"]; cnt != nil && ragged != nil {
		out.th = neTreeHFromCounts(cnt, ragged)
	}
	if out.ids == nil || !sort.SliceIsSorted(out.ids, func(a, b int) bool { return out.ids[a] < out.ids[b] }) {
		if out.ids == nil {
			return nil
		}
		// sort rows by id (keep the columns aligned)
		perm := make([]int, len(out.ids))
		for k := range perm {
			perm[k] = k
		}
		sort.Slice(perm, func(a, b int) bool { return out.ids[perm[a]] < out.ids[perm[b]] })
		ids := make([]uint64, len(perm))
		for k, p := range perm {
			ids[k] = out.ids[p]
		}
		out.ids = ids
		for name, c := range out.cols {
			sz := len(c) / len(perm)
			nc := make([]byte, len(c))
			for k, p := range perm {
				copy(nc[k*sz:(k+1)*sz], c[p*sz:(p+1)*sz])
			}
			out.cols[name] = nc
		}
		if out.th != nil {
			out.th = out.th.reorder(perm)
		}
	}
	return out
}

// ── handler ──────────────────────────────────────────────────────────────────

// handleNEGlyphFidx — GET /api/v1/ne/glyph/fidx?i=&j=[&p=core|ext|th|hm|gnd|all][&e=]
func handleNEGlyphFidx(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	i, e1 := strconv.Atoi(q.Get("i"))
	j, e2 := strconv.Atoi(q.Get("j"))
	if e1 != nil || e2 != nil {
		apiError(w, "i=&j= required (0.025° bin: w = i·0.025, s = j·0.025)", 400)
		return
	}
	plane := q.Get("p")
	if plane == "" {
		plane = "core"
	}
	if plane != "core" && plane != "ext" && plane != "th" && plane != "hm" && plane != "gnd" && plane != "all" {
		apiError(w, "p=core|ext|th|hm|gnd|all", 400)
		return
	}
	if bw, bs, be, bn := neFidxBox(i, j); be < 9.4 || bw > 17.3 || bn < 46.3 || bs > 49.1 {
		apiError(w, "bin outside Austria", 404)
		return
	}
	neFidxWarmNote(i, j)
	full, st, err := neFidxGet(i, j)
	if err != nil {
		apiError(w, "index unavailable: "+err.Error(), 503)
		return
	}
	if plane == "hm" {
		neHMServePlane(w, r, full, st)
		return
	}
	if plane == "gnd" {
		neGndServePlane(w, r, full, st)
		return
	}
	etag := `"` + st + "-" + plane + `"`
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Expose-Headers", "ETag, X-NE-Fidx, X-NE-Fidx-State")
	w.Header().Set("ETag", etag)
	w.Header().Set("X-NE-Fidx-State", st)
	w.Header().Set("X-NE-Notice", NENotice())
	w.Header().Set("X-Data-Attribution", asciiFold(neFidxAttribution))
	if q.Get("e") == st {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=300")
	}
	if m := r.Header.Get("If-None-Match"); m != "" && strings.Contains(m, etag) {
		w.WriteHeader(304)
		return
	}
	b, err := neFidxPlane(full, plane)
	if err != nil {
		apiError(w, "index corrupt", 500)
		return
	}
	bin, _ := neFidxDecode(full)
	if bin != nil {
		w.Header().Set("X-NE-Fidx", fmt.Sprintf("n=%d;unk=%d;srtm=%d;sub=%d;n2k=%d;built_ms=%d;res_px=%g", bin.N, bin.Hdr.Unk, b2u(bin.Hdr.Srtm != nil), b2u(bin.Hdr.Sub != nil), len(bin.Hdr.N2K), bin.Hdr.BuiltMs, bin.Hdr.ResPx))
	}
	w.Header().Set("Content-Type", "application/vnd.ne-fidx")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	_, _ = w.Write(b)
}

var neFidxAttribution = peerText("declared: © BEV (CC BY 4.0) via peers' bevdirect builds · observed: {OBS_NAME} (CC BY 4.0) · subsidy: INVEKOS © AMA / BML (CC BY 4.0) via {SUB_NAME} · Natura 2000: EEA · roads/water: © OpenStreetMap contributors (ODbL)")

// ── warm-behind-tiles ────────────────────────────────────────────────────────
//
// Bins of the last 24 h of LOD 0/1 tile requests are prebuilt by one
// low-priority goroutine while no request is in flight (NE_FIDX_WARM=0 turns
// it off). Bounded by the caches; one bin at a time.

var (
	neFidxWarmMu   sync.Mutex
	neFidxWarmSeen = map[[2]int]time.Time{}
	neFidxWarmDone atomic.Int64
)

func neFidxWarmNote(i, j int) {
	neFidxWarmMu.Lock()
	if len(neFidxWarmSeen) < 4096 {
		neFidxWarmSeen[[2]int{i, j}] = time.Now()
	}
	neFidxWarmMu.Unlock()
}

// neFidxWarmNoteTile — called from the tile handler (LOD 0 or 1).
func neFidxWarmNoteTile(lod, i, j int) {
	if lod == 1 {
		i, j = int(math.Floor(float64(i)*0.01/neFidxBinDeg)), int(math.Floor(float64(j)*0.01/neFidxBinDeg))
	} else if lod != 0 {
		return
	}
	neFidxWarmNote(i, j)
}

func neFidxWarmStats() map[string]interface{} {
	neFidxWarmMu.Lock()
	n := len(neFidxWarmSeen)
	neFidxWarmMu.Unlock()
	return map[string]interface{}{"noted": n, "built": neFidxWarmDone.Load(), "on": os.Getenv("NE_FIDX_WARM") != "0"}
}

func neFidxWarmLoop() {
	if os.Getenv("NE_FIDX_WARM") == "0" {
		return
	}
	for {
		time.Sleep(20 * time.Second)
		inflightMu.Lock()
		busy := len(inflight) > 0
		inflightMu.Unlock()
		if busy {
			continue
		}
		var pick [2]int
		found := false
		neFidxWarmMu.Lock()
		for k, t := range neFidxWarmSeen {
			if time.Since(t) > 24*time.Hour {
				delete(neFidxWarmSeen, k)
				continue
			}
			st := neFidxState(k[0], k[1])
			if _, ok := neFidxLRU.get(fmt.Sprintf("%d/%d/%s", k[0], k[1], st)); ok {
				continue
			}
			if _, err := os.Stat(neFidxDiskPath(st, k[0], k[1])); err == nil {
				continue
			}
			pick, found = k, true
			break
		}
		neFidxWarmMu.Unlock()
		if !found {
			continue
		}
		if _, _, err := neFidxGet(pick[0], pick[1]); err == nil {
			neFidxWarmDone.Add(1)
		} else {
			log.Printf("fidx warm %d/%d: %v", pick[0], pick[1], err)
			neFidxWarmMu.Lock() // never retry a bin that cannot build (outside Austria, no frame): the pick would jam the warmer
			delete(neFidxWarmSeen, pick)
			neFidxWarmMu.Unlock()
		}
	}
}

// neGlyphFilterJS — the filter Worker (ne_glyph_filter.js), served at
// /api/v1/ne/glyph/filter.js with a content ETag (cacheMiddleware), gzip.
//
//go:embed ne_glyph_filter.js
var neGlyphFilterJS []byte

func handleNEGlyphFilterJS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	_, _ = w.Write(neGlyphFilterJS)
}

// ── build pool ───────────────────────────────────────────────────────────────
//
// Every bin build runs on one of neFidxPoolN workers (NumCPU+1: one is usually
// waiting on the observed-layer peer while the others compute), newest request
// first, bins of one 0.1° block adjacent — so a peer block is consumed whole
// right after it lands (no refetch of a block the FIFO cache dropped) and the
// box never runs 20 tile renders × 16 builds at once. The veil tile does not
// wait for a build: `neFidxPeek` answers from the LRU / disk or queues the bin
// and reports it pending (the tile paints that bin from the national sample
// and is re-asked by the client, docs/ne-filter.md §11). Direct readers
// (`/glyph/fidx`, `/ne/filter`) still block in neFidxGet, but the build itself
// takes a pool slot (neFidxBuildSem), so the CPU bound holds for every path.

var (
	neFidxPoolN = func() int {
		n := runtime.NumCPU() + 1
		if n < 2 {
			n = 2
		}
		return n
	}()
	neFidxPoolMu   sync.Mutex
	neFidxPoolCond = sync.NewCond(&neFidxPoolMu)
	neFidxPoolQ    = map[[2]int]int64{} // bin → request stamp (ns); the newest is built first
	neFidxPoolBusy int
	neFidxPoolDone atomic.Int64
	neFidxPoolSkip atomic.Int64 // queued bins nobody asked for in the last minute
	neFidxBuildSem = make(chan struct{}, neFidxPoolN)
	neFidxPoolOnce sync.Once
	neFidxPoolFail = map[[2]int]time.Time{} // bins whose build failed: not pending for 5 min (a tile would ask forever)
)

const neFidxPoolMax = 4096

func neFidxPoolStart() {
	neFidxPoolOnce.Do(func() {
		for n := 0; n < neFidxPoolN; n++ {
			go neFidxPoolWorker()
		}
	})
}

// neFidxQueue — ask for a bin to be built in the background; stamp orders the queue (newest first).
func neFidxQueue(i, j int, stamp int64) {
	neFidxPoolStart()
	neFidxPoolMu.Lock()
	if old, ok := neFidxPoolQ[[2]int{i, j}]; ok {
		if stamp > old {
			neFidxPoolQ[[2]int{i, j}] = stamp
		}
	} else if len(neFidxPoolQ) < neFidxPoolMax {
		neFidxPoolQ[[2]int{i, j}] = stamp
	}
	neFidxPoolMu.Unlock()
	neFidxPoolCond.Signal()
}

func neFidxPoolWorker() {
	for {
		neFidxPoolMu.Lock()
		for len(neFidxPoolQ) == 0 && (len(neFidxRefreshQ) == 0 || neFidxRefreshBusy) {
			neFidxPoolCond.Wait()
		}
		if len(neFidxPoolQ) == 0 {
			// nothing live: one worker refreshes a bin of a block the peer rebuilt (ne_glyph_fidx_blocks.go)
			rp, ok := neFidxRefreshPick()
			neFidxPoolMu.Unlock()
			if ok {
				neRenderYield()
				if _, _, err := neFidxGet(rp[0], rp[1]); err != nil {
					log.Printf("fidx refresh %d/%d: %v", rp[0], rp[1], err)
				}
				neFidxBlocksRefDone.Add(1)
				neFidxPoolMu.Lock()
				neFidxRefreshBusy = false
				neFidxPoolMu.Unlock()
				neFidxPoolCond.Signal()
			}
			continue
		}
		var pick [2]int
		var best int64 = -1
		cached := false
		for k, st := range neFidxPoolQ {
			// a bin whose peer block is already parsed (any stamp, not stale) beats every other: the block is
			// consumed whole before the next one is fetched. Before this the newest stamp won outright, and a
			// view of 30 blocks over a 16-block cache refetched every block 3–6 times (210 fetches for 72
			// blocks, 600 MB from the peer, 2026-11-04). Then newest stamp; equal stamps → by block, then bin.
			c := neFidxSrtmBlk.has(fmt.Sprintf("%d/%d", k[0], k[1])) && time.Since(time.Unix(0, st)) <= time.Minute
			if c != cached {
				if c {
					best, pick, cached = st, k, true
				}
				continue
			}
			if st > best || (st == best && (k[0]>>2 < pick[0]>>2 || (k[0]>>2 == pick[0]>>2 && (k[1]>>2 < pick[1]>>2 || (k[1]>>2 == pick[1]>>2 && (k[0] < pick[0] || (k[0] == pick[0] && k[1] < pick[1]))))))) {
				best, pick = st, k
			}
		}
		delete(neFidxPoolQ, pick)
		stale := time.Since(time.Unix(0, best)) > time.Minute
		if !stale {
			neFidxPoolBusy++
		}
		neFidxPoolMu.Unlock()
		if stale {
			neFidxPoolSkip.Add(1)
			continue
		}
		neRenderYield()
		if _, _, err := neFidxGet(pick[0], pick[1]); err != nil {
			log.Printf("fidx pool %d/%d: %v", pick[0], pick[1], err)
			neFidxPoolMu.Lock()
			if len(neFidxPoolFail) > 1024 {
				neFidxPoolFail = map[[2]int]time.Time{}
			}
			neFidxPoolFail[pick] = time.Now()
			neFidxPoolMu.Unlock()
		}
		neFidxPoolDone.Add(1)
		neFidxPoolMu.Lock()
		neFidxPoolBusy--
		neFidxPoolMu.Unlock()
	}
}

func neFidxPoolStats() map[string]interface{} {
	neFidxPoolMu.Lock()
	defer neFidxPoolMu.Unlock()
	q, b := len(neFidxPoolQ), neFidxPoolBusy
	return map[string]interface{}{"workers": neFidxPoolN, "queued": q, "busy": b, "done": neFidxPoolDone.Load(), "stale_skipped": neFidxPoolSkip.Load(), "refresh_pending": len(neFidxRefreshQ)}
}

// neFidxPeek — the bin from the LRU or disk, never built here: a miss queues
// the build (stamp = the request's time) and returns ok=false. A bin outside
// Austria or one whose build failed lately is ok with nil bytes (nothing to paint, nothing pending).
func neFidxPeek(i, j int, stamp int64) ([]byte, string, bool) {
	b, st, ok, _ := neFidxPeekL(i, j, stamp)
	return b, st, ok
}

// neFidxPeekL — neFidxPeek + late: the bin on hand was built without the apex
// lists and they are owed (queued, on their way from the peer, or parked) — a
// picture that reads the lists must not be cached on it.
func neFidxPeekL(i, j int, stamp int64) ([]byte, string, bool, bool) {
	if bw, bs, be, bn := neFidxBox(i, j); be < 9.4 || bw > 17.3 || bn < 46.3 || bs > 49.1 {
		return nil, "", true, false
	}
	neFidxPoolMu.Lock()
	failed := time.Since(neFidxPoolFail[[2]int{i, j}]) < 5*time.Minute
	neFidxPoolMu.Unlock()
	if failed {
		return nil, "", true, false
	}
	st := neFidxState(i, j)
	key := fmt.Sprintf("%d/%d/%s", i, j, st)
	if b, ok := neFidxLRU.get(key); ok {
		return b, st, true, false
	}
	if b := neFidxDiskRead(st, i, j); b != nil {
		neFidxDiskHits.Add(1)
		neFidxLRU.put(key, b)
		return b, st, true, false
	}
	if b, stT := neFidxGetTH(i, j, st); b != nil {
		return b, stT, true, false
	}
	if neTreeHOwed(i, j) {
		if b, stP := neFidxGetNoTH(i, j, st); b != nil {
			neTreeHWantNote(i, j)
			return b, stP, true, true // nothing to build until the block's lists land (they queue the rebuild themselves)
		}
	}
	neFidxQueue(i, j, stamp)
	if b, stP := neFidxGetNoTH(i, j, st); b != nil {
		neTreeHWantNote(i, j)
		return b, stP, true, true // stale-while-revalidate: the whole-cell bin paints now, the apex lists land on the next poll
	}
	return nil, st, false, false
}

// neFidxGetNoTH — tree-height mode just came on: the bin built WITHOUT the apex
// lists still answers everything but `ht` cell-exactly (`ht` falls back to the
// `tree_h_max` floor, ne-filter.md §9a). Served from the LRU / disk while the
// `;th` build is queued, so a flip never leaves the veil pending for a minute.
func neFidxGetNoTH(i, j int, st string) ([]byte, string) {
	if neFidxStateTH() == "" {
		return nil, ""
	}
	stP := neFidxStateTHx(i, j, "")
	if stP == st {
		return nil, ""
	}
	keyP := fmt.Sprintf("%d/%d/%s", i, j, stP)
	if b, ok := neFidxLRU.get(keyP); ok {
		return b, stP
	}
	if b := neFidxDiskRead(stP, i, j); b != nil {
		neFidxDiskHits.Add(1)
		neFidxLRU.put(keyP, b)
		return b, stP
	}
	return nil, ""
}

// neFidxGetTH — tree-height mode off (a slow peer fetch parks it for an hour,
// ne_tree_h.go): a bin built WITH the apex lists is a superset and stays valid
// — serve it from the LRU / disk instead of rebuilding every bin twice per flap
// (the apex column is simply not read). nil when mode is on or no such bin.
func neFidxGetTH(i, j int, st string) ([]byte, string) {
	if neFidxStateTH() != "" {
		return nil, ""
	}
	stT := neFidxStateTHx(i, j, neFidxTHSfx)
	if stT == st {
		return nil, ""
	}
	keyT := fmt.Sprintf("%d/%d/%s", i, j, stT)
	if b, ok := neFidxLRU.get(keyT); ok {
		return b, stT
	}
	if b := neFidxDiskRead(stT, i, j); b != nil {
		neFidxDiskHits.Add(1)
		neFidxLRU.put(keyT, b)
		return b, stT
	}
	return nil, ""
}

// neFidxPurgeEmpty — one-off at start: bins written before the IJ-offset fix
// (H3 local IJ anchored at the base cell) came out with N = 0 wherever the
// origin's own coordinates exceeded the int16 range — whole western regions.
// Every N = 0 bin on disk is dropped once (`.purged-v1` marks the pass); a
// truly empty bin is rebuilt in milliseconds when asked.
func neFidxPurgeEmpty() {
	mark := filepath.Join(neFidxDiskDir, ".purged-v1")
	if _, err := os.Stat(mark); err == nil {
		return
	}
	n, dropped := 0, 0
	_ = filepath.WalkDir(neFidxDiskDir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".zst") {
			return nil
		}
		n++
		z, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		b, err := neFidxZDec.DecodeAll(z, nil)
		if err != nil || len(b) < 15 || binary.LittleEndian.Uint32(b[7:]) == 0 {
			_ = os.Remove(p)
			dropped++
		}
		return nil
	})
	_ = os.WriteFile(mark, []byte(time.Now().Format(time.RFC3339)+"\n"), 0o644)
	log.Printf("fidx purge: %d bins scanned, %d empty dropped", n, dropped)
}
