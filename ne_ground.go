// ne_ground.go — what the ground itself shows, as filter columns (docs/ne-filter.md §10):
//
//	bench   % of the cell on level strips in steep ground (tracks, terraces)
//	ditch   % of the cell in long narrow hollows (ditches, sunken ways)
//	hollow  % of the cell in low ground without outflow (closed hollows; in plains mostly NOT pits)
//	micro   roughness of the ground within 9 m, cm
//
// The observed-layer peer measures them from the 1 m terrain model, per res-12 cell. Like the height
// mosaic they are laid over a decoded bin and over the national sample, never stored in either: a new
// generation at the peer rebuilds nothing.
//
// They switch themselves on: /cells/dict of the peer is asked every hour, and once it lists a column,
// says how it is coded and the national sample carries it with sane values, the field enters the
// catalogue and the parser. Until then the name is unknown to everybody and debug/inflight →
// ne_ground says what is missing.
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/uber/h3-go/v4"
)

const (
	neGndUnk       = 65535 // our own coding: u16 × 0.1, so a whole percent and a tenth both stay exact
	neGndNeedKnown = 0.5   // share of the national sample that must carry a value before a field is shown
	neGndBlockMB   = 48
	neGndBlockPark = 30 * time.Second
	neGndRecheck   = 2 * time.Minute // a block the peer marked as its previous generation
	neGndPoll      = time.Hour
	neGndSrc       = "observed layer, from the 1 m terrain model (docs/ne-filter.md §10): "
)

var neGndFields = []neFiltField{
	{ID: "bench", Label: "level strips in steep ground", Kind: nfNum, Unit: "%", Plane: "gnd", Dtype: "u16", Scale: 0.1, Nodata: neGndUnk, Min: 0, Max: 100, Source: neGndSrc + "strips 2.5–12 m wide under 10° where the surroundings are over 15°", Group: "terrain"},
	{ID: "ditch", Label: "long narrow hollows", Kind: nfNum, Unit: "%", Plane: "gnd", Dtype: "u16", Scale: 0.1, Nodata: neGndUnk, Min: 0, Max: 100, Source: neGndSrc + "at least 0.3 m deep and 25 m long, at most 8 m wide", Group: "terrain"},
	{ID: "hollow", Label: "low ground without outflow", Kind: nfNum, Unit: "%", Plane: "gnd", Dtype: "u16", Scale: 0.1, Nodata: neGndUnk, Min: 0, Max: 100, Source: neGndSrc + "the part of a closed hollow that is at least 0.3 m deep", Group: "terrain"},
	{ID: "micro", Label: "ground roughness", Kind: nfNum, Unit: "cm", Plane: "gnd", Dtype: "u16", Scale: 0.1, Nodata: neGndUnk, Min: 0, Max: 500, Source: neGndSrc + "RMS of the height against its mean within 9 m", Group: "terrain"},
}

// neGndPeer — the peer's column behind each field.
var neGndPeer = [4]string{"bench_pct", "ditch_pct", "hollow_pct", "micro_cm"}

func neGndIdx(id string) int {
	for i := range neGndFields {
		if neGndFields[i].ID == id {
			return i
		}
	}
	return -1
}

// ── how the peer codes a column ──────────────────────────────────────────────

type neGndCode struct {
	Dtype  string  `json:"dtype"`
	Mul    float64 `json:"mul"` // value = stored × Mul, in % or cm
	Nodata int     `json:"nodata"`
}

var (
	neGndReDiv  = regexp.MustCompile(`/\s*(\d+)`)
	neGndReMul  = regexp.MustCompile(`[×x*]\s*(\d+(?:\.\d+)?)`)
	neGndReUnit = regexp.MustCompile(`[%\pL]`)
)

// neGndCodeOf reads the peer's dictionary entry. Its unit strings come in three forms: `/255` (a share of one),
// `×0.5 m` (stored × 0.5 = value) and `m ×10` (the value times ten is stored).
func neGndCodeOf(pct bool, dtype, unit string, nodata *float64) (neGndCode, error) {
	c := neGndCode{Dtype: dtype, Mul: 1}
	switch dtype {
	case "u8":
		c.Nodata = 255
	case "u16":
		c.Nodata = 65535
	default:
		return c, fmt.Errorf("dtype %q", dtype)
	}
	if nodata != nil {
		c.Nodata = int(*nodata)
	}
	u := strings.ToLower(unit)
	if i := strings.Index(u, "columns:"); i >= 0 { // "fraction (columns: u8 /255)": the stored form is what counts
		u = u[i+len("columns:"):]
		u = strings.TrimLeft(u, " ")
		u = strings.TrimPrefix(strings.TrimPrefix(u, "u16"), "u8")
	}
	if i := strings.IndexByte(u, ','); i >= 0 {
		u = u[:i]
	}
	if m := neGndReDiv.FindStringSubmatch(u); m != nil {
		n, _ := strconv.ParseFloat(m[1], 64)
		if n == 0 {
			return c, fmt.Errorf("unit %q", unit)
		}
		c.Mul = 1 / n
		if pct && n >= 200 { // a share of one
			c.Mul *= 100
		}
		return c, nil
	}
	if m := neGndReMul.FindStringSubmatchIndex(u); m != nil {
		n, _ := strconv.ParseFloat(u[m[2]:m[3]], 64)
		if n == 0 {
			return c, fmt.Errorf("unit %q", unit)
		}
		if n > 1 && neGndReUnit.MatchString(u[:m[0]]) {
			c.Mul = 1 / n
		} else {
			c.Mul = n
		}
		return c, nil
	}
	if strings.Contains(u, "fraction") || u == "m" || u == "mm" {
		return c, fmt.Errorf("unit %q", unit)
	}
	return c, nil
}

// recode — a peer column in our coding.
func (c neGndCode) recode(src []byte, n int) ([]byte, error) {
	sz := 1
	if c.Dtype == "u16" {
		sz = 2
	}
	if len(src) != sz*n {
		return nil, fmt.Errorf("%d bytes for %d rows of %s", len(src), n, c.Dtype)
	}
	out := make([]byte, 2*n)
	c.into(out, src, n)
	return out, nil
}

func (c neGndCode) into(out, src []byte, n int) {
	for k := 0; k < n; k++ {
		v := 0
		if c.Dtype == "u16" {
			v = int(binary.LittleEndian.Uint16(src[2*k:]))
		} else {
			v = int(src[k])
		}
		r := neGndUnk
		if v != c.Nodata {
			r = min(int(math.Round(float64(v)*c.Mul*10)), neGndUnk-1)
		}
		binary.LittleEndian.PutUint16(out[2*k:], uint16(r))
	}
}

// ── state ────────────────────────────────────────────────────────────────────

// neGndNat — one usable state: which fields are live and how each is coded. The national sample itself stays on
// disk (90 MB in memory otherwise) and is read again when a reader asks far out (neSamp.gndLay).
type neGndNat struct {
	codes [4]*neGndCode // nil = this field is not shown
	why   [4]string     // and why not
	rows  int           // sampled cells
	hash  string        // of the values, not of the peer's tag: an unchanged build turns no cache over
}

func (t *neGndNat) live() (n int) {
	if t != nil {
		for _, c := range t.codes {
			if c != nil {
				n++
			}
		}
	}
	return
}

var (
	neGndCur     atomic.Pointer[neGndNat]
	neGndMu      sync.Mutex
	neGndNote    string
	neGndChecked time.Time
)

func neGndSay(s string) {
	neGndMu.Lock()
	if s != neGndNote && s != "" {
		log.Printf("ground columns: %s", s)
	}
	neGndNote, neGndChecked = s, time.Now()
	neGndMu.Unlock()
}

// neFiltFieldOf — the field a reader may name; nil for a ground column that is not served yet.
func neFiltFieldOf(id string) *neFiltField {
	fd := neFiltByID[id]
	if fd != nil && fd.Plane == "gnd" && !neGndLive(id) {
		return nil
	}
	return fd
}

func neGndLive(id string) bool {
	t, i := neGndCur.Load(), neGndIdx(id)
	return t != nil && i >= 0 && t.codes[i] != nil
}

func neFiltNeedsGnd(e *neFiltExpr) bool {
	if e == nil || neGndCur.Load() == nil {
		return false
	}
	for _, g := range e.Groups {
		for _, t := range g {
			if neGndIdx(t.F) >= 0 {
				return true
			}
		}
	}
	return false
}

func neGndKey() string {
	if t := neGndCur.Load(); t != nil {
		return "~g" + t.hash
	}
	return "~g0"
}

// neFiltNeedsLay — does the expression read columns that are laid over a bin from per-block bodies of the peer?
func neFiltNeedsLay(e *neFiltExpr) bool { return neFiltNeedsHM(e) || neFiltNeedsGnd(e) }

// neLayWarm — ask for what such an expression needs under a lon/lat box and wait up to `wait`; false = not all here.
func neLayWarm(ex *neFiltExpr, w, s, e, n float64, wait time.Duration) bool {
	hm, gnd := true, true
	var wg sync.WaitGroup
	if neFiltNeedsHM(ex) {
		wg.Add(1)
		go func() { defer wg.Done(); hm = neHMWarm(w, s, e, n, wait) }()
	}
	if neFiltNeedsGnd(ex) {
		gnd = neGndWarm(w, s, e, n, wait)
	}
	wg.Wait()
	return hm && gnd
}

// ── the loop: dictionary → sample → live ─────────────────────────────────────

func neGndDictPath() string { return nePMTDir + "/samp_gnd.dict" }

type neGndDictEntry struct {
	Dtype  string   `json:"dtype"`
	Unit   string   `json:"unit"`
	Nodata *float64 `json:"nodata"`
}

// neGndDictRead — our four columns out of the peer's /cells/dict.
func neGndDictRead(b []byte) (map[string]neGndDictEntry, error) {
	var d struct {
		Bins struct {
			Fields map[string]json.RawMessage `json:"fields"`
		} `json:"bins"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	out := map[string]neGndDictEntry{}
	for _, p := range neGndPeer {
		if raw, ok := d.Bins.Fields[p]; ok {
			var e neGndDictEntry
			if err := json.Unmarshal(raw, &e); err != nil {
				return nil, fmt.Errorf("%s: %w", p, err)
			}
			out[p] = e
		}
	}
	return out, nil
}

// neGndBuild — dictionary + sample body → the state and the sample rows (ids, columns in our coding by field id). An error = nothing can be shown.
func neGndBuild(dict map[string]neGndDictEntry, body []byte) (*neGndNat, *neFidxSrtm, error) {
	s := neFidxSrtmParseQuiet(body)
	if s == nil || len(s.ids) == 0 {
		return nil, nil, errors.New("sample unreadable")
	}
	raw := make(map[string][]byte, 4)
	for _, p := range neGndPeer {
		raw[p] = s.cols[p]
	}
	s.cols = raw
	neSampNormIDs(s.ids, s.cols) // a peer may list the res-10 cell: its centre child, like the other samples
	n := len(s.ids)
	t, out := &neGndNat{rows: n}, &neFidxSrtm{ids: s.ids, cols: map[string][]byte{}}
	h := fnv.New64a()
	for i, p := range neGndPeer {
		e, ok := dict[p]
		if !ok {
			t.why[i] = "not in the dictionary"
			continue
		}
		c, err := neGndCodeOf(i < 3, e.Dtype, e.Unit, e.Nodata)
		if err != nil {
			t.why[i] = err.Error()
			continue
		}
		if raw[p] == nil {
			t.why[i] = "not in the sample"
			continue
		}
		col, err := c.recode(raw[p], n)
		if err != nil {
			t.why[i] = err.Error()
			continue
		}
		known, top, set := 0, 0, 0
		for k := 0; k < n; k++ {
			if v := int(binary.LittleEndian.Uint16(col[2*k:])); v != neGndUnk {
				known++
				top = max(top, v)
				if v > 0 {
					set++
				}
			}
		}
		switch {
		case float64(known) < neGndNeedKnown*float64(n):
			t.why[i] = fmt.Sprintf("only %d of %d sampled cells have a value", known, n)
		case set == 0:
			t.why[i] = "all values are 0"
		case i < 3 && top > 1005:
			t.why[i] = fmt.Sprintf("coding misread: up to %.1f %%", float64(top)/10)
		default:
			t.codes[i] = &c
			out.cols[neGndFields[i].ID] = col
			fmt.Fprintf(h, "%s/%s/%g/%d;", p, c.Dtype, c.Mul, c.Nodata)
			_, _ = h.Write(col)
		}
	}
	if t.live() == 0 {
		return nil, nil, errors.New(strings.Join(t.why[:], " · "))
	}
	t.hash = strconv.FormatUint(h.Sum64(), 36)
	return t, out, nil
}

func neGndSwap(t *neGndNat) {
	old := neGndCur.Load()
	if old != nil && old.hash == t.hash {
		return
	}
	neGndCur.Store(t)
	var on []string
	for i, c := range t.codes {
		if c != nil {
			on = append(on, fmt.Sprintf("%s (%s ×%g)", neGndFields[i].ID, c.Dtype, c.Mul))
		} else {
			on = append(on, fmt.Sprintf("%s off: %s", neGndFields[i].ID, t.why[i]))
		}
	}
	log.Printf("ground columns live: %s · %d sampled cells, values %s", strings.Join(on, ", "), t.rows, t.hash)
}

func neGndRead() (*neGndNat, *neFidxSrtm, error) {
	db, err := os.ReadFile(neGndDictPath())
	if err != nil {
		return nil, nil, err
	}
	dict, err := neGndDictRead(db)
	if err != nil {
		return nil, nil, err
	}
	body := neSampPeerRead("gnd")
	if body == nil {
		return nil, nil, errors.New("no sample on disk")
	}
	return neGndBuild(dict, body)
}

func neGndFromDisk() error {
	neGndSampMu.Lock() // a reader joining the sample sees the files and the state of one generation
	defer neGndSampMu.Unlock()
	return neGndFromDiskLocked()
}

func neGndFromDiskLocked() error {
	t, _, err := neGndRead()
	if err != nil {
		neGndCur.Store(nil) // what was live rests on the sample on disk: gone, or not to be trusted
		return err
	}
	neGndSwap(t)
	return nil
}

func neGndGet(url string) ([]byte, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "umfeld-at/ground (+"+publicURL()+")")
	resp, err := neAlsClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

// neGndRefresh — one look at the peer.
func neGndRefresh() {
	db, err := neGndGet(peers().ObsAPI + "/api/v1/cells/dict")
	if err != nil {
		neGndSay("dictionary: " + err.Error())
		return
	}
	dict, err := neGndDictRead(db)
	if err != nil {
		neGndSay("dictionary: " + err.Error())
		return
	}
	var have []string
	for _, p := range neGndPeer {
		if _, ok := dict[p]; ok {
			have = append(have, p)
		}
	}
	if len(have) == 0 {
		neGndSay("the peer does not list them yet") // what is live stays: a dictionary without them is a peer mid-deploy
		return
	}
	changed := neSampPeerFetch("gnd", peers().ObsAPI+"/api/v1/cells/sample?res=10&format=bin&fields="+strings.Join(have, ","))
	old, _ := os.ReadFile(neGndDictPath())
	slim, _ := json.Marshal(map[string]interface{}{"bins": map[string]interface{}{"fields": dict}})
	if !changed && bytes.Equal(old, slim) && neGndCur.Load() != nil {
		neGndSay("")
		return
	}
	_ = os.MkdirAll(nePMTDir, 0o755)
	_ = os.WriteFile(neGndDictPath(), slim, 0o644)
	if err := neGndFromDisk(); err != nil {
		neGndSay("listed by the peer, not shown: " + err.Error())
		return
	}
	neGndSay("")
}

func neGndLoop() {
	if err := neGndFromDisk(); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("ground columns: on disk: %v", err)
	}
	if peers().ObsAPI == "" {
		return
	}
	time.Sleep(40 * time.Second)
	for {
		neGndRefresh()
		time.Sleep(neGndPoll)
	}
}

// ── the cells of a 0.1° block ────────────────────────────────────────────────

type neGndBlock struct {
	hash string // of the state it was read under
	bins map[string]*neFidxSrtm
	size int
	old  bool // the peer's previous generation: asked for again after neGndRecheck
	at   time.Time
}

func (b *neGndBlock) fresh(t *neGndNat) bool {
	return b.hash == t.hash && (!b.old || time.Since(b.at) < neGndRecheck)
}

// final — its values may be kept under the state's key.
func (b *neGndBlock) final(t *neGndNat) bool {
	return b != nil && t != nil && b.hash == t.hash && !b.old
}

var (
	neGndBMu     sync.Mutex
	neGndLRU     = map[[2]int]*neGndBlock{}
	neGndOrder   [][2]int
	neGndBytes   int
	neGndFlight  = map[[2]int]chan struct{}{}
	neGndPark    = map[[2]int]time.Time{}
	neGndSem     = make(chan struct{}, 3)
	neGndFetches atomic.Int64
	neGndDiskHit atomic.Int64
	neGndBinLRU  = newNELRU(24 << 20) // the four columns laid over an index bin (~130 KB each)
)

// neGndBlockGet — the block's cells; nil = not at hand within wait.
func neGndBlockGet(bi, bj int, wait time.Duration) *neGndBlock {
	t := neGndCur.Load()
	if t == nil {
		return nil
	}
	if !neTrsInAustria(bi, bj) {
		return &neGndBlock{hash: t.hash}
	}
	k := [2]int{bi, bj}
	neGndBMu.Lock()
	have := neGndLRU[k]
	if have != nil {
		for q, o := range neGndOrder {
			if o == k {
				neGndOrder = append(append(neGndOrder[:q:q], neGndOrder[q+1:]...), k)
				break
			}
		}
		if have.fresh(t) {
			neGndBMu.Unlock()
			return have
		}
	}
	if have != nil && have.hash != t.hash {
		have = nil // read under another coding or set of fields: not comparable
	}
	if time.Now().Before(neGndPark[k]) {
		neGndBMu.Unlock()
		return have
	}
	ch := neGndFlight[k]
	if ch == nil {
		ch = make(chan struct{})
		neGndFlight[k] = ch
		go func() {
			b := neGndDiskGet(t, bi, bj)
			park := neGndBlockPark
			if b == nil {
				neGndSem <- struct{}{}
				b, park = neGndFetch(t, bi, bj)
				<-neGndSem
			}
			neGndBMu.Lock()
			if b != nil {
				neGndPutLocked(k, b)
				delete(neGndPark, k)
			} else {
				if len(neGndPark) > 4096 {
					neGndPark = map[[2]int]time.Time{}
				}
				neGndPark[k] = time.Now().Add(park)
			}
			delete(neGndFlight, k)
			neGndBMu.Unlock()
			close(ch)
		}()
	}
	neGndBMu.Unlock()
	if have != nil {
		return have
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
	neGndBMu.Lock()
	defer neGndBMu.Unlock()
	if b := neGndLRU[k]; b != nil && b.hash == t.hash {
		return b
	}
	return nil
}

func neGndPutLocked(k [2]int, b *neGndBlock) {
	if old := neGndLRU[k]; old != nil {
		neGndBytes -= old.size
		delete(neGndLRU, k)
		for q, o := range neGndOrder {
			if o == k {
				neGndOrder = append(neGndOrder[:q:q], neGndOrder[q+1:]...)
				break
			}
		}
	}
	neGndOrder = append(neGndOrder, k)
	neGndLRU[k] = b
	neGndBytes += b.size
	for neGndBytes > neGndBlockMB<<20 && len(neGndOrder) > 1 {
		neGndBytes -= neGndLRU[neGndOrder[0]].size
		delete(neGndLRU, neGndOrder[0])
		neGndOrder = neGndOrder[1:]
	}
}

func (t *neGndNat) peerFields() string {
	var f []string
	for i, c := range t.codes {
		if c != nil {
			f = append(f, neGndPeer[i])
		}
	}
	return strings.Join(f, ",")
}

// neGndFetch — one block body from the peer; nil + how long to leave it alone.
func neGndFetch(t *neGndNat, bi, bj int) (*neGndBlock, time.Duration) {
	w, s := float64(bi)*0.1, float64(bj)*0.1
	url := fmt.Sprintf("%s/api/v1/cells?bbox=%.3f,%.3f,%.3f,%.3f&format=bin&block=1&fields=%s", peers().ObsAPI, w, s, w+0.1, s+0.1, t.peerFields())
	for _, ids := range []string{"", "&ids=1"} { // ids=1: the form with ids, when the short one fails its checksum
		req, err := http.NewRequest("GET", url+ids, nil)
		if err != nil {
			return nil, neGndBlockPark
		}
		req.Header.Set("User-Agent", "umfeld-at/ground (+"+publicURL()+")")
		resp, err := neFidxClient.Do(req)
		if err != nil {
			return nil, neGndBlockPark
		}
		neGndFetches.Add(1)
		body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		switch {
		case resp.StatusCode == 404 && !strings.Contains(strings.ToLower(string(body[:min(len(body), 4096)])), "block"):
			return &neGndBlock{hash: t.hash, at: time.Now()}, 0 // no cells here
		case resp.StatusCode == 503:
			return nil, max(5*time.Second, neFidxRetryAfter(resp.Header.Get("Retry-After"), false))
		case resp.StatusCode != 200 || err != nil:
			return nil, neGndBlockPark
		}
		b := neGndBlockBuild(t, body, bi, bj)
		if b == nil {
			continue
		}
		b.old = resp.Header.Get("X-Cells-Stale") == "1"
		if !b.old {
			neHMDiskPutBody(neGndDiskKey(t, bi, bj), body)
		}
		return b, 0
	}
	log.Printf("ground columns: block %d/%d unreadable", bi, bj)
	return nil, 10 * time.Minute
}

func neGndBlockBuild(t *neGndNat, body []byte, bi, bj int) *neGndBlock {
	if len(body) < 8 || string(body[:4]) != "NEXB" {
		return nil
	}
	bins, _, ok := neFidxBlockParse(body, "-", bi, bj)
	if !ok {
		return nil
	}
	b := &neGndBlock{hash: t.hash, at: time.Now(), bins: map[string]*neFidxSrtm{}}
	for k, v := range bins {
		o := &neFidxSrtm{ids: v.ids, cols: map[string][]byte{}}
		for i, c := range t.codes {
			if c == nil || len(v.ids) == 0 {
				continue
			}
			col, err := c.recode(v.cols[neGndPeer[i]], len(v.ids))
			if err != nil {
				return nil
			}
			o.cols[neGndFields[i].ID] = col
			b.size += len(col)
		}
		b.size += 8*len(v.ids) + 200
		b.bins[k] = o
	}
	return b
}

func neGndDiskKey(t *neGndNat, bi, bj int) string {
	return fmt.Sprintf("gndblk/1/%d/%d/%s", bi, bj, t.hash)
}

func neGndDiskGet(t *neGndNat, bi, bj int) *neGndBlock {
	body := neHMDiskGetBody(neGndDiskKey(t, bi, bj))
	if body == nil {
		return nil
	}
	b := neGndBlockBuild(t, body, bi, bj)
	if b != nil {
		neGndDiskHit.Add(1)
	}
	return b
}

// neGndWarm — ask for the blocks under a box and wait up to `wait` for them; false = one is missing or not final.
func neGndWarm(w, s, e, n float64, wait time.Duration) bool {
	a, z := neHMBlockOf(w, s), neHMBlockOf(e, n)
	var wg sync.WaitGroup
	var miss atomic.Bool
	for bi := a[0]; bi <= z[0]; bi++ {
		for bj := a[1]; bj <= z[1]; bj++ {
			wg.Add(1)
			go func(bi, bj int) {
				defer wg.Done()
				if !neGndBlockGet(bi, bj, wait).final(neGndCur.Load()) {
					miss.Store(true)
				}
			}(bi, bj)
		}
	}
	wg.Wait()
	return !miss.Load()
}

// ── laid over a bin ──────────────────────────────────────────────────────────

// neGndCols — four u16 columns over n cells in one allocation.
type neGndCols struct {
	data []byte
	n    int
	late bool // a block was not at hand: its cells read as unknown for now
}

func neGndColsNew(n int) *neGndCols {
	c := &neGndCols{data: make([]byte, 8*n), n: n}
	for k := range c.data {
		c.data[k] = 0xff
	}
	return c
}

func (c *neGndCols) col(i int) []byte {
	if c == nil {
		return nil
	}
	return c.data[2*i*c.n : 2*(i+1)*c.n : 2*(i+1)*c.n]
}

// row — copies row q of a peer bin (our coding) to row k.
func (c *neGndCols) row(k int, s *neFidxSrtm, q int) {
	for i := range neGndFields {
		if src := s.cols[neGndFields[i].ID]; src != nil {
			copy(c.data[2*(i*c.n+k):2*(i*c.n+k)+2], src[2*q:2*q+2])
		}
	}
}

// gndLay — the columns over this bin. wait: how long a missing block is waited for (0 = take what is at hand).
func (b *neFidxBin) gndLay(wait time.Duration) *neGndCols {
	t := neGndCur.Load()
	if b.gnd != nil && (!b.gnd.late || wait <= 0) {
		return b.gnd
	}
	if t == nil || b.Hdr.Origin == "" || b.N == 0 {
		return nil
	}
	h := fnv.New64a()
	var tmp [4]byte
	for _, v := range b.IJ {
		binary.LittleEndian.PutUint32(tmp[:], uint32(v))
		_, _ = h.Write(tmp[:])
	}
	key := b.Hdr.Origin + "/" + strconv.FormatUint(h.Sum64(), 36) + "~g" + t.hash
	if d, ok := neGndBinLRU.get(key); ok && len(d) == 8*b.N {
		b.gnd = &neGndCols{data: d, n: b.N}
		return b.gnd
	}
	o, err := strconv.ParseUint(b.Hdr.Origin, 16, 64)
	if err != nil {
		return nil
	}
	oij, err := h3.CellToLocalIJ(h3.Cell(o), h3.Cell(o))
	if err != nil {
		return nil
	}
	c := neGndColsNew(b.N)
	end := time.Now().Add(wait)
	blocks := map[[2]int]*neGndBlock{}
	for k := 0; k < b.N; k++ {
		cell, err := h3.LocalIJToCell(h3.Cell(o), h3.CoordIJ{I: int(b.IJ[2*k]) + oij.I, J: int(b.IJ[2*k+1]) + oij.J})
		if err != nil {
			continue
		}
		lon, lat := neCellCentre(uint64(cell))
		i, j := int(math.Floor(lon/neFidxBinDeg)), int(math.Floor(lat/neFidxBinDeg))
		bk := [2]int{i >> 2, j >> 2}
		bl, ok := blocks[bk]
		if !ok {
			bl = neGndBlockGet(bk[0], bk[1], max(0, time.Until(end)))
			blocks[bk] = bl
			c.late = c.late || !bl.final(t)
		}
		if bl == nil || bl.hash != t.hash {
			continue
		}
		if s := bl.bins[fmt.Sprintf("%d/%d", i, j)]; s != nil {
			if q := s.find(uint64(cell)); q >= 0 {
				c.row(k, s, q)
			}
		}
	}
	if !c.late {
		neGndBinLRU.put(key, c.data)
	}
	b.gnd = c
	return c
}

// gndPlane — glyph/fidx?p=gnd: the lattice and the live columns.
func (b *neFidxBin) gndPlane(c *neGndCols) []byte {
	cols, flds := map[string][]byte{}, []neFiltField{}
	for i, f := range neGndFields {
		if neGndLive(f.ID) {
			cols[f.ID] = c.col(i)
			flds = append(flds, f)
		}
	}
	o := &neFidxBin{Hdr: b.Hdr, N: b.N, IJ: b.IJ, Cols: cols}
	return o.encodeOf("gnd", flds)
}

// neGndServePlane — the answer to p=gnd. Cells still on their way: 503 + Retry-After, the Worker asks again.
func neGndServePlane(w http.ResponseWriter, r *http.Request, full []byte, st string) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Expose-Headers", "ETag, X-NE-Fidx-State")
	h.Set("X-NE-Fidx-State", st)
	h.Set("X-NE-Notice", NENotice())
	h.Set("X-Data-Attribution", asciiFold(neFidxAttribution))
	if neGndCur.Load() == nil {
		h.Set("Cache-Control", "no-store")
		apiError(w, "no such plane", 404)
		return
	}
	etag := `"` + st + "-gnd" + neGndKey() + `"`
	b, err := neFidxDecode(full)
	if err != nil {
		apiError(w, "index corrupt", 500)
		return
	}
	c := neGndColsNew(0)
	if b.N > 0 {
		c = b.gndLay(6 * time.Second)
	}
	if c == nil || c.late {
		h.Set("Cache-Control", "no-store")
		h.Set("Retry-After", "5")
		apiError(w, "the ground columns are being loaded", 503)
		return
	}
	h.Set("Cache-Control", "public, max-age=3600")
	h.Set("ETag", etag)
	if m := r.Header.Get("If-None-Match"); m != "" && etagMatches(m, etag) {
		w.WriteHeader(304)
		return
	}
	out := b.gndPlane(c)
	h.Set("Content-Type", "application/vnd.ne-fidx")
	h.Set("Content-Length", strconv.Itoa(len(out)))
	_, _ = w.Write(out)
}

// ── laid over the national sample ────────────────────────────────────────────

type neGndSamp struct {
	*neGndCols
	samp *neSamp
	nat  *neGndNat
}

var (
	neGndSampMu  sync.Mutex
	neGndSampCur atomic.Pointer[neGndSamp]
)

// gndLay — our sample rows joined to the peer's by id; once per generation, mapped outside the heap (8 B a row).
func (s *neSamp) gndLay() *neGndCols {
	t := neGndCur.Load()
	if t == nil {
		return nil
	}
	if c := neGndSampCur.Load(); c != nil && c.samp == s && c.nat == t {
		return c.neGndCols
	}
	neGndSampMu.Lock()
	defer neGndSampMu.Unlock()
	old := neGndSampCur.Load()
	if old != nil && old.samp == s && old.nat == t {
		return old.neGndCols
	}
	now, src, err := neGndRead()
	if err != nil || now.hash != t.hash { // the files moved on a moment ago: the new state follows at once
		return nil
	}
	n := s.Hdr.N
	d, err := neSampAnon(8 * n)
	if err != nil {
		return nil
	}
	for k := range d {
		d[k] = 0xff
	}
	c, ids, q := &neGndCols{data: d, n: n}, src.ids, 0
	for i, p9 := range s.ids9 {
		for k := int(s.start9[i]); k < int(s.start9[i+1]); k++ {
			id := neSampRowID(p9, s.d10[k])
			for q > 0 && ids[q-1] >= id { // the order within a parent is the store's own
				q--
			}
			for q < len(ids) && ids[q] < id {
				q++
			}
			if q < len(ids) && ids[q] == id {
				c.row(k, src, q)
			}
		}
	}
	neGndSampCur.Store(&neGndSamp{neGndCols: c, samp: s, nat: t})
	if old != nil {
		go func(b []byte) { time.Sleep(2 * time.Minute); _ = syscall.Munmap(b) }(old.data)
	}
	return c
}

// NEGndStats — debug/inflight line.
func NEGndStats() map[string]interface{} {
	neGndMu.Lock()
	o := map[string]interface{}{"state": neGndNote, "bound": fmt.Sprintf("blocks %d MB, bins 24 MB, the national sample 8 B a row, mapped, once asked for", neGndBlockMB)}
	if !neGndChecked.IsZero() {
		o["checked"] = neGndChecked.UTC().Format(time.RFC3339)
	}
	neGndMu.Unlock()
	if t := neGndCur.Load(); t != nil {
		f := map[string]interface{}{}
		for i := range neGndFields {
			if t.codes[i] != nil {
				f[neGndFields[i].ID] = t.codes[i]
			} else {
				f[neGndFields[i].ID] = "off: " + t.why[i]
			}
		}
		o["fields"], o["hash"], o["rows"], o["sample_bytes_mmap_max"] = f, t.hash, t.rows, 8*t.rows
	}
	neGndBMu.Lock()
	o["blocks"], o["block_bytes"], o["in_flight"], o["parked"] = len(neGndLRU), neGndBytes, len(neGndFlight), len(neGndPark)
	neGndBMu.Unlock()
	o["block_fetches"], o["disk_hits"], o["bin_lru"] = neGndFetches.Load(), neGndDiskHit.Load(), neGndBinLRU.stats()
	return o
}
